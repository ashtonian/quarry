"""Every push to main runs one pipeline, release-please.yml: its release-please
job tags what the push released, one run's job at a time, then its ci job runs
ci.yml on the push. A commit's go.mod files can require the versions its
release tags, so no CI on main runs before the tags exist, and none knows a
release commit by its subject. ci.yml runs on pull requests itself, and every
run fetches the repository's own modules from their tags, since the module
proxy and checksum database may still answer a version requested before its
tag existed as not found. A push publishes the Quarry release tagged at its
commit; one no run can publish fails the push's run."""
from pathlib import Path
import posixpath
import re
import unittest

import expressions
import workflow_jobs
import workflow_outline

from test_ci_release_checks import scope_input

ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / ".github/workflows"
CI = workflow_outline.read_file(WORKFLOWS / "ci.yml")
RELEASE = workflow_outline.read_file(WORKFLOWS / "release-please.yml")
RELEASE_PR = workflow_outline.read_file(WORKFLOWS / "release-pr.yml")
# Each workflow's jobs, read by go-ci-actions' reader (make tools-check puts it on the import path).
CI_JOBS = workflow_jobs.Workflow(CI)
RELEASE_JOBS = workflow_jobs.Workflow(RELEASE)
RELEASE_PR_JOBS = workflow_jobs.Workflow(RELEASE_PR)
ACTIONLINT = (ROOT / ".github/actionlint.yaml").read_text()
# The jobs and the step select-publication finds a run's state by, as the
# release-please action names them.
RUN_JOBS = ("release-please", "release-sums", "sdk-release", "publish")
SELECTED_STEP = "Selected a release to publish"
ACTION = re.compile(r"uses: ashtonian/go-ci-actions/release-please@(\S+ # v\S+)\n        with:\n((?:          .+\n?)+)")


def workflow_run(workflow):
    """The workflow_run trigger's keys, each a list."""
    block = workflow.split("\n  workflow_run:\n", 1)[1].split("\n\n", 1)[0]
    return {key: [item.strip() for item in items.split(",")] for key, items in re.findall(r"^    ([a-z_]+): \[(.+)\]$", block, re.M)}


def workflow_env(workflow):
    """The workflow-level env block's lines."""
    return workflow.split("\nenv:\n", 1)[1].split("\njobs:\n", 1)[0]


def triggers(workflow):
    """The events a workflow's on: block names."""
    block = workflow.split("\non:\n", 1)[1].split("\n\n", 1)[0]
    return re.findall(r"^  ([a-z_]+):", block, re.M)


def workspace_modules():
    """The module path of each module go.work uses."""
    work = (ROOT / "go.work").read_text()
    dirs = re.findall(r"^\s+(\.\S*)$", work.split("use (", 1)[1].split(")", 1)[0], re.M)
    return [re.search(r"^module\s+(\S+)$", (ROOT / d / "go.mod").read_text(), re.M)[1] for d in dirs]


def permissions(text):
    """The permissions block directly under a workflow (indent 0) or a job (4)."""
    block = re.search(r"^( *)permissions:\n((?:\1  [a-z-]+: [a-z]+\n)+)", text, re.M)
    return dict(line.strip().split(": ") for line in block[2].splitlines())


def concurrency(text):
    """A job's concurrency block (indent 4), each key's value."""
    block = re.search(r"^    concurrency:\n((?:      [a-z-]+: .+\n)+)", text, re.M)
    return None if block is None else dict(line.strip().split(": ", 1) for line in block[1].splitlines())


def step(text, uses):
    """A job's step that uses an action, from its uses: line on."""
    return re.split(r"\n      - ", text.split(f"    uses: {uses}", 1)[1], maxsplit=1)[0]


def release_tool(text):
    """The inputs of a job's one release-please action step."""
    found = ACTION.findall(text)
    if len(found) != 1:
        raise AssertionError(f"{len(found)} release-please steps; one is expected")
    return dict(line.strip().split(": ", 1) for line in found[0][1].splitlines())


class ReleaseTools(unittest.TestCase):
    """The release-please action's steps, in every workflow."""

    def test_every_workflow_pins_one_commit(self):
        # make release-tools takes the commit from release-please.yml, so the
        # checks run locally are the workflows'.
        pins = {pin for path in WORKFLOWS.glob("*.yml") for pin, _ in ACTION.findall(path.read_text())}
        self.assertEqual(len(pins), 1, pins)
        self.assertRegex(pins.pop(), r"^[0-9a-f]{40} # v\d+\.\d+\.\d+$")

    def test_no_release_tool_runs_on_a_checkout_that_kept_its_credentials(self):
        for path in sorted(WORKFLOWS.glob("*.yml")):
            text = path.read_text()
            with self.subTest(workflow=path.name):
                self.assertEqual(text.count("uses: actions/checkout@"), text.count("persist-credentials: false"))

    def test_the_release_is_quarrys(self):
        # The path whose releases publish the SDK is the repository root's,
        # tagged v<version>.
        for name, command in (("sdk-release", "select-publication"), ("published", "check-published")):
            with self.subTest(job=name):
                inputs = release_tool(RELEASE_JOBS.text(name))
                self.assertEqual((inputs["command"], inputs["release-path"]), (command, "."))


class OnePushPipeline(unittest.TestCase):
    def test_ci_runs_on_pull_requests_staged_release_merges_and_main_only_through_the_pipeline(self):
        self.assertEqual(triggers(CI), ["pull_request", "workflow_dispatch", "push", "workflow_call"])
        # make release-merge stages the merge commit on release-merge/<number>.
        self.assertIn("  push:\n    branches: ['release-merge/**']\n", CI)
        self.assertEqual(triggers(RELEASE), ["push", "workflow_dispatch"])
        self.assertIn("  push:\n    branches: [main]\n", RELEASE)

    def test_the_release_pr_is_rebuilt_once_each_run_of_the_pipeline_on_main_finishes(self):
        # workflow_run names a workflow by its name:, not its file, and fires
        # once the run has finished, whatever it concluded.
        self.assertEqual(triggers(RELEASE_PR), ["workflow_run"])
        name = re.search(r"^name: (.+)$", RELEASE, re.M)[1]
        self.assertEqual(workflow_run(RELEASE_PR), {"workflows": [name], "types": ["completed"], "branches": ["main"]})
        self.assertEqual(RELEASE_PR_JOBS.jobs(), ["release-pr"])
        release_pr = RELEASE_PR_JOBS.text("release-pr")
        self.assertEqual(permissions(RELEASE_PR), {"contents": "read"})
        self.assertEqual(permissions(release_pr), {"contents": "write", "pull-requests": "write"})
        # One at a time; a newer push's pending run replaces an older one's.
        self.assertEqual(concurrency(release_pr), {"group": "release-please-pr", "cancel-in-progress": "false"})
        self.assertIn("          fetch-depth: 0\n", release_pr)
        # It builds the release PR, then checks the build is release-please's,
        # with the account release-please's commits are authored by.
        self.assertEqual(release_tool(release_pr), {
            "command": "release-pr",
            "token": "${{ secrets.RELEASE_PLEASE_TOKEN || github.token }}",
            "release-please-author": "${{ vars.RELEASE_PLEASE_AUTHOR }}",
        })
        # The pipeline only tags, with the same token.
        self.assertEqual(release_tool(RELEASE_JOBS.text("release-please")),
                         {"command": "release", "token": "${{ secrets.RELEASE_PLEASE_TOKEN || github.token }}"})

    def test_every_push_runs_ci_once_its_releases_are_tagged(self):
        # The release job creates the tags; a go.work.sum release-sums finds
        # wrong would fail every build on its checksum; sdk-release says
        # whether publish waits for this run. test_ci_job_gates.py runs the
        # gate and the publishes input.
        self.assertEqual(RELEASE_JOBS.needs("ci"), ["release-please", "release-sums", "sdk-release"])
        ci = RELEASE_JOBS.text("ci")
        self.assertIn("    uses: ./.github/workflows/ci.yml\n", ci)
        self.assertEqual(permissions(ci), permissions(CI))
        declared = re.findall(r"^      ([A-Z_]+):\n        required: true$", CI, re.M)
        self.assertTrue(declared)
        for secret in declared:
            with self.subTest(secret=secret):
                self.assertIn(f"      {secret}: ${{{{ secrets.{secret} }}}}\n", ci)

    def test_every_ci_job_declares_its_own_permissions(self):
        # A job without a block inherits the workflow's, the union of what its
        # jobs need: an OIDC token and the Actions API among them.
        for name in CI_JOBS.jobs():
            with self.subTest(job=name):
                self.assertRegex(CI_JOBS.text(name), r"(?m)^    permissions:\n      contents: read$")
        # The SDK job runs its npm dependencies' code and stores nothing.
        self.assertEqual(permissions(CI_JOBS.text("quarry-sdk")), {"contents": "read"})

    def test_no_workflow_knows_a_release_commit_by_its_subject(self):
        for path in sorted(WORKFLOWS.glob("*.yml")):
            with self.subTest(workflow=path.name):
                self.assertNotIn("head_commit", path.read_text())

    def test_release_please_jobs_run_one_at_a_time_and_none_is_cancelled(self):
        # Job level: a run's other jobs, ci among them, never wait on another
        # run's. queue: max keeps every waiting job, where single would
        # cancel one, and with it its push's ci and publication.
        self.assertNotIn("\nconcurrency:", RELEASE)
        self.assertEqual(concurrency(RELEASE_JOBS.text("release-please")), {"group": "release-please-tags", "cancel-in-progress": "false", "queue": "max"})
        self.assertEqual(RELEASE_JOBS.needs("release-please"), [])
        # The ignore is for that key in that file alone.
        ignore = "paths:\n  .github/workflows/release-please.yml:\n    ignore:\n      - 'unexpected key \"queue\" for \"concurrency\" section'\n"
        self.assertTrue(ACTIONLINT.endswith(ignore))
        self.assertEqual(ACTIONLINT.count("ignore:"), 1)
        self.assertIn("https://github.com/rhysd/actionlint/pull/654", ACTIONLINT)
        for path in sorted(WORKFLOWS.glob("*.yml")):
            with self.subTest(workflow=path.name):
                self.assertEqual("queue:" in path.read_text(), path.name == "release-please.yml")

    def test_a_publishing_pushs_ci_is_never_replaced_by_a_newer_one(self):
        group = re.search(r"^  group: (.+)$", CI, re.M)[1]
        self.assertEqual(group, "ci-${{ github.event_name }}-${{ (github.event_name == 'workflow_dispatch' || inputs.publishes) && github.run_id || github.ref }}")
        # A newer merge staged on a release-merge branch supersedes the older.
        self.assertEqual(re.search(r"^  cancel-in-progress: (.+)$", CI, re.M)[1], "${{ github.event_name == 'pull_request' || startsWith(github.ref, 'refs/heads/release-merge/') }}")
        publishes = CI.split("\n      publishes:\n", 1)[1].split("\n    secrets:\n", 1)[0]
        self.assertIn("type: boolean", publishes)
        self.assertIn("default: false", publishes)

    def test_a_newer_push_replaces_no_job_of_the_pipeline_but_a_non_publishing_ci(self):
        # A replaced job leaves its run cancelled, no base for later pushes.
        # Every job-level group keeps its waiting jobs, and ci's, the called
        # workflow's group, replaces only a push's ci that publishes nothing.
        for name in RELEASE_JOBS.jobs():
            with self.subTest(job=name):
                group = concurrency(RELEASE_JOBS.text(name))
                self.assertTrue(group is None or group.get("queue") == "max", group)
        self.assertEqual([name for name in RELEASE_JOBS.jobs() if "uses: ./.github/workflows/" in RELEASE_JOBS.text(name)], ["ci"])

    def test_a_push_is_measured_from_the_pipelines_last_green_run(self):
        # The scope's base and acceptance's green base are release-please.yml
        # runs whose ci job passed, so a publication that fails after it
        # leaves the commit a base; the jobs and the receipts are ci.yml's.
        self.assertEqual(scope_input("workflow"), "release-please.yml")
        self.assertEqual(scope_input("jobs-workflow"), "ci.yml")
        self.assertEqual(scope_input("history-jobs"), "ci")
        verify = step(CI_JOBS.text("scope"), "ashtonian/go-ci-actions/acceptance@")
        self.assertIn("          mode: verify\n", verify)
        self.assertIn("          workflow: ci.yml\n", verify)
        self.assertIn("          history-workflow: release-please.yml\n", verify)
        self.assertIn("          history-jobs: ci\n", verify)

    def test_release_please_checks_the_release_commits_go_work_sum_after_tagging(self):
        # After the tags, so a wrong go.work.sum never holds them back, and
        # whatever release-please's result: on every push, by what the push
        # changed rather than its subject, and on what release-please tagged.
        sums = RELEASE_JOBS.text("release-sums")
        self.assertEqual(RELEASE_JOBS.needs("release-sums"), ["release-please"])
        self.assertEqual(permissions(sums), {"contents": "read"})
        self.assertIn("      release-shas: ${{ steps.release.outputs.release-shas }}\n", RELEASE_JOBS.text("release-please"))
        self.assertIn("          fetch-depth: 0\n", sums)
        self.assertEqual(release_tool(sums), {
            "command": "check-release-sums",
            "release-shas": "${{ needs.release-please.outputs.release-shas }}",
        })

    def test_a_push_selects_the_quarry_release_tagged_at_its_commit(self):
        release = RELEASE_JOBS.text("sdk-release")
        self.assertEqual(RELEASE_JOBS.needs("sdk-release"), ["release-please"])
        # actions: read for the runs on the commits of releases an earlier
        # push brought, which the run's release-please job tagged.
        self.assertEqual(permissions(release), {"actions": "read", "contents": "read"})
        # A checkout after the tagging, with every tag.
        self.assertIn("          fetch-depth: 0\n", release)
        self.assertEqual(release_tool(release), {
            "command": "select-publication",
            "release-path": ".",
            "release-shas": "${{ needs.release-please.outputs.release-shas }}",
        })
        for output in ("tag", "refusals"):
            with self.subTest(output=output):
                self.assertIn(f"      {output}: ${{{{ steps.select.outputs.{output} }}}}\n", release)

    def test_the_run_state_lookup_reads_this_workflows_jobs_by_their_api_names(self):
        # The action finds a run's jobs by the names the jobs API gives them:
        # the job's id when it sets no name.
        for name in RUN_JOBS:
            with self.subTest(job=name):
                self.assertIn(name, RELEASE_JOBS.jobs())
                self.assertNotRegex(RELEASE_JOBS.text(name), r"(?m)^    name:")
        # And whether sdk-release selected a release by its marker step,
        # which runs after the selection exactly when it output a tag.
        release = RELEASE_JOBS.text("sdk-release")
        steps = re.split(r"\n      - ", release.split("\n    steps:\n", 1)[1])
        named = [index for index, text in enumerate(steps) if re.match(rf"(- )?name: {re.escape(SELECTED_STEP)}\n", text)]
        self.assertEqual(len(named), 1, SELECTED_STEP)
        self.assertEqual(named[0], len(steps) - 1)
        self.assertRegex(steps[named[0] - 1], r"^id: select\n")
        condition = re.search(r"^        if: (.+)$", steps[named[0]], re.M)[1]
        with expressions.Evaluator() as evaluator:
            for tag, want in (("v1.2.3", True), ("", False)):
                with self.subTest(tag=tag):
                    self.assertIs(evaluator.evaluate(condition, {"steps": {"select": {"outputs": {"tag": tag}}}}), want)

    def test_a_quarry_release_no_run_publishes_fails_the_push(self):
        refused = RELEASE_JOBS.text("unpublished")
        self.assertEqual(RELEASE_JOBS.needs("unpublished"), ["sdk-release"])
        self.assertIn("          REFUSALS: ${{ needs.sdk-release.outputs.refusals }}\n", refused)
        self.assertIn("          exit 1\n", refused)

    def test_a_push_publishes_the_sdk_only_after_its_ci_passed(self):
        self.assertEqual(RELEASE_JOBS.needs("publish"), ["sdk-release", "ci"])
        self.assertIn("      RELEASE_TAG: ${{ inputs.tag || needs.sdk-release.outputs.tag }}\n", RELEASE_JOBS.text("publish"))
        self.assertEqual(set(RELEASE_JOBS.jobs()), {"release-please", "release-sums", "sdk-release", "ci", "publish", "unpublished", "published"})

    def test_the_publication_alone_names_the_environment_npm_trusts(self):
        # Every job with id-token: write mints a token from this repository;
        # npm tells the publication's by its environment.
        named = {}
        for path in sorted(WORKFLOWS.glob("*.yml")):
            workflow = workflow_jobs.Workflow(workflow_outline.read_file(path))
            for name in workflow.jobs():
                found = re.findall(r"^ *environment:.*$", workflow.text(name), re.M)
                if found:
                    named[(path.name, name)] = found
        self.assertEqual(named, {("release-please.yml", "publish"): ["    environment: npm"]})

    def test_every_push_checks_the_release_at_its_commit_is_published(self):
        published = RELEASE_JOBS.text("published")
        self.assertEqual(permissions(published), {"contents": "read"})
        # The configuration at the push's commit: the tags come from the
        # remote, the version from the registry.
        self.assertNotIn("fetch-depth", published)
        # The package publish checks its identity against.
        identity = re.search(r"assert\.equal\(pkg\.name, '(.+)'\);", RELEASE_JOBS.text("publish"))[1]
        self.assertEqual(release_tool(published), {
            "command": "check-published",
            "release-path": ".",
            "package": f"'{identity}'",
            "publish-result": "${{ needs.publish.result }}",
        })

    def test_publications_run_one_at_a_time_each_under_the_dist_tag_it_chose(self):
        # Each publication chooses its dist-tag from the registry's latest, so
        # none may read it while another publishes, and none is cancelled.
        publish = RELEASE_JOBS.text("publish")
        self.assertEqual(concurrency(publish), {"group": "quarry-sdk-publish", "cancel-in-progress": "false", "queue": "max"})
        self.assertIn(
            "        run: node tooling/tools/check-quarry-sdk-registry.mjs dist-tag artifacts/pack.json >> \"$GITHUB_OUTPUT\"\n", publish)
        self.assertIn("          DIST_TAG: ${{ steps.dist-tag.outputs.tag }}\n", publish)
        publishes = re.findall(r"^ *pnpm publish .*$", publish, re.M)
        self.assertEqual(len(publishes), 1, publishes)
        self.assertIn(' --tag "$DIST_TAG" ', publishes[0])
        # The tag is chosen under the same condition as the publication, so a
        # publication never runs without one.
        guard = "        if: steps.registry.outputs.publish == 'true' && (github.event_name == 'push' || inputs.publish)\n"
        chosen = publish.split("        id: dist-tag\n", 1)[1].split("\n      - ", 1)[0]
        published = publish.split("      - name: Publish with npm trusted publishing\n", 1)[1].split("\n      - ", 1)[0]
        self.assertIn(guard, chosen)
        self.assertIn(guard, published)

    def test_every_publication_runs_cis_sdk_checks_at_the_release_first(self):
        # One composite action holds the checks: CI's quarry-sdk job and the
        # publish job, at the release's own checkout, run the same steps.
        action = (ROOT / ".github/actions/quarry-sdk-checks/action.yml").read_text()
        self.assertRegex(CI_JOBS.text("quarry-sdk"), r"(?m)^      - uses: \./\.github/actions/quarry-sdk-checks$")
        publish = RELEASE_JOBS.text("publish")
        checks = publish.index("        uses: ./tooling/.github/actions/quarry-sdk-checks\n        with:\n          root: source\n")
        self.assertLess(publish.index("      - name: Check out the immutable release\n"), checks)
        self.assertLess(checks, publish.index("      - name: Pack and verify the released SDK\n"))
        # Both Node.js legs, in order, and nothing that needs Go.
        floor, lts = action.split("        node-version: 'lts/*'\n", 1)
        self.assertIn("        node-version: '22.13.0'\n", floor)
        for goal in ("test-quarry-sdk", "quarry-sdk-registry-check", "quarry-sdk-release-check"):
            with self.subTest(leg="floor", goal=goal):
                self.assertIn(f'make -C "${{{{ inputs.root }}}}" {goal}\n', floor)
        self.assertIn("      run: pnpm test\n", lts)
        self.assertIn('make -C "${{ inputs.root }}" quarry-sdk-release-check\n', lts)
        self.assertNotRegex(action, r"\bgo (test|build|vet|run)\b|setup-go")
        # The SDK's steps live in the action alone.
        for workflow in (CI, RELEASE):
            self.assertNotIn("test-quarry-sdk", workflow)

    def test_every_run_fetches_the_repositorys_own_modules_from_their_tags(self):
        # GOPRIVATE implies GONOPROXY and GONOSUMDB. It is the path every
        # module of the repository's workspace is below, and nothing else, so
        # every other module still goes through the module proxy and checksum
        # database.
        self.assertEqual(posixpath.commonpath(workspace_modules()), "github.com/ashtonian/quarry")
        self.assertIn("  GOPRIVATE: github.com/ashtonian/quarry\n", workflow_env(CI))
        # Every job inherits the workflow's env. Nothing sets it again, for a
        # job, a step or a later step's environment, in a workflow or an
        # action a job uses; nothing sets what it implies, which would take
        # precedence over it; and nothing changes where the go command
        # fetches modules from or how it verifies them.
        settings = r"\bGO(?:PRIVATE|NOPROXY|NOSUMDB|SUMDB|PROXY|INSECURE|FLAGS)\b[:=]"
        found = {
            str(path.relative_to(ROOT)): re.findall(settings, path.read_text())
            for path in sorted([*WORKFLOWS.glob("*.yml"), *(ROOT / ".github/actions").glob("**/*.yml")])
        }
        self.assertEqual({path: names for path, names in found.items() if names}, {".github/workflows/ci.yml": ["GOPRIVATE:"]})


if __name__ == "__main__":
    unittest.main()
