"""Job gates, evaluated by GitHub's own expression evaluator (go-ci-actions'
lib/expressions.py, which make tools-check puts on the import path). A gate
without a status function runs only after every job it needs succeeded. One
that calls always(), cancelled(), failure() or success() can run after a job
it needs failed or was skipped, so each such gate is listed here with the
upstream results it runs after. Two step conditions call one, each on a step
for a database server its job started: always() on the step that stops it, so
no server outlives a failed job on the runner's docker, and failure() on the
step before that prints how it ended. Each is listed too, and no other
condition calls one."""
from pathlib import Path
import itertools
import json
import re
import unittest

import expressions
import workflow_jobs
import workflow_outline

ROOT = Path(__file__).resolve().parents[1]
TEXTS = {path.name: workflow_outline.read_file(path) for path in sorted((ROOT / ".github/workflows").glob("*.yml"))}
WORKFLOWS = {name: workflow_jobs.Workflow(text) for name, text in TEXTS.items()}
ACTIONS = {str(path.relative_to(ROOT)): workflow_outline.read_file(path) for path in sorted((ROOT / ".github/actions").glob("*/action.yml"))}
CI = WORKFLOWS["ci.yml"]
NEXT = WORKFLOWS["go-next.yml"]
RELEASE = WORKFLOWS["release-please.yml"]
RELEASE_PR = WORKFLOWS["release-pr.yml"]
RELEASE_NOTES = WORKFLOWS["release-notes.yml"]
OWNER = "4212452"
# dependabot[bot]'s account.
DEPENDABOT = "49699333"
REPOSITORY = "ashtonian/quarry"
MAIN = "refs/heads/main"
# make release-merge's push of a release PR's merge commit, ahead of main's.
STAGED = "refs/heads/release-merge/36"
# The ci.yml runs whose accepted job records: a pull request's, a dispatch's
# and a staged release merge's push, each with its github.ref.
RECORDING_RUNS = (("pull_request", "refs/pull/36/merge"), ("workflow_dispatch", "refs/heads/feature"), ("push", STAGED))

# The gates that run after a failed or skipped upstream job, by design.
STATUS_GATES = {
    ("ci.yml", "accepted"),
    ("release-please.yml", "release-sums"),
    ("release-please.yml", "ci"),
    ("release-please.yml", "publish"),
    ("release-please.yml", "unpublished"),
    ("release-please.yml", "published"),
}
RESULTS = ("success", "failure", "cancelled", "skipped")
# GitHub's evaluator, one process for this module's tests (setUpModule).
EVALUATOR = None

# The steps that run whatever the steps before them did: each stops a
# database server its job started (tools/db-up.sh, through make).
STOP_STEPS = {
    ("ci.yml", "quarry-cockroach", "quarry-cockroach-down"),
    ("ci.yml", "quarry-example", "quarry-postgres-down"),
    ("ci.yml", "quarry-example", "quarry-cockroach-down"),
    ("ci.yml", "quarry-benchmarks", "quarry-cockroach-down"),
}

# The steps that run only once a step before them failed: each prints how a
# database server its job started ended (tools/db-report.sh, through make).
REPORT_STEPS = {
    ("ci.yml", "quarry-cockroach", "quarry-cockroach-report"),
    ("ci.yml", "quarry-example", "quarry-cockroach-report"),
    ("ci.yml", "quarry-benchmarks", "quarry-cockroach-report"),
}


def setUpModule():
    global EVALUATOR
    EVALUATOR = expressions.Evaluator()
    unittest.addModuleCleanup(EVALUATOR.close)


def server_steps(workflow, condition, suffix):
    """The (job, make target) of each step that runs on condition and does
    nothing but make one target of a database server, ending in suffix."""
    step = re.compile(rf"^ +if: {re.escape(condition)}\n +run: make (\S+{re.escape(suffix)})$", re.M)
    found = set()
    for name in workflow.jobs():
        for target in step.findall(workflow.text(name)):
            found.add((name, target))
    return found


def context(event, results, outputs=None, actor=OWNER, payload=None, ref=None, inputs=None):
    outputs = outputs or {}
    return {
        "github": {"actor_id": actor, "event_name": event, "event": payload or {}, "repository": REPOSITORY, "ref": ref},
        "needs": {name: {"result": result, "outputs": outputs.get(name, {})} for name, result in results.items()},
        "inputs": inputs or {},
        "vars": {},
    }


def opened_by(author, repository=REPOSITORY):
    """A pull_request event's payload: who opened it, and the repository its branch is in."""
    return {"pull_request": {"user": {"id": int(author)}, "head": {"repo": {"full_name": repository}}}}


def simulate(workflow, event, outcomes=None, cancelled=False, **kwargs):
    """Each job's result in a run of the workflow, in the order the jobs
    need each other: a job that runs ends with its outcome (success unless
    outcomes says otherwise), and one whose gate is false is skipped."""
    results, pending = {}, list(workflow.jobs())
    while pending:
        name = next(name for name in pending if all(other in results for other in workflow.needs(name)))
        pending.remove(name)
        ancestors = {other: results[other] for other in workflow.upstream(name)}
        direct = {other: results[other] for other in workflow.needs(name)}
        ran = EVALUATOR.job_runs(workflow.gate(name), context(event, direct, **kwargs), ancestors, cancelled)
        results[name] = (outcomes or {}).get(name, "success") if ran else "skipped"
    return results


def runs(workflow, name, event, results, cancelled=False, **kwargs):
    """Whether the job runs, given each upstream job's result (missing:
    success) and the event."""
    ancestors = {other: results.get(other, "success") for other in workflow.upstream(name)}
    direct = {other: ancestors[other] for other in workflow.needs(name)}
    return EVALUATOR.job_runs(workflow.gate(name), context(event, direct, **kwargs), ancestors, cancelled)


class StatusFunctions(unittest.TestCase):
    def test_only_the_listed_gates_call_a_status_function(self):
        calling = {
            (file, name)
            for file, workflow in WORKFLOWS.items()
            for name in workflow.jobs()
            if workflow.gate(name) is not None and EVALUATOR.calls_status(workflow.gate(name))
        }
        self.assertEqual(calling, STATUS_GATES)
        # Nor does any step's, in a workflow or a composite action, but the
        # always() of each step that stops a server and the failure() of each
        # that reports on one.
        stops = {(file, name, target) for file, workflow in WORKFLOWS.items() for name, target in server_steps(workflow, "always()", "-down")}
        self.assertEqual(stops, STOP_STEPS)
        reports = {(file, name, target) for file, workflow in WORKFLOWS.items() for name, target in server_steps(workflow, "failure()", "-report")}
        self.assertEqual(reports, REPORT_STEPS)
        job_gates = {WORKFLOWS[file].gate(name) for file, name in STATUS_GATES}
        for file, text in {**TEXTS, **ACTIONS}.items():
            calling = [condition for condition in workflow_jobs.conditions(text) if condition not in job_gates and EVALUATOR.calls_status(condition)]
            with self.subTest(file=file):
                listed = ["always()" for step in STOP_STEPS if step[0] == file] + ["failure()" for step in REPORT_STEPS if step[0] == file]
                self.assertEqual(sorted(calling), sorted(listed))

    def test_every_other_job_needs_every_upstream_success(self):
        for file, workflow in WORKFLOWS.items():
            for name in workflow.jobs():
                if (file, name) in STATUS_GATES or not workflow.upstream(name):
                    continue
                for other, result in itertools.product(workflow.upstream(name), ("failure", "cancelled", "skipped")):
                    with self.subTest(file=file, job=name, upstream=other, result=result):
                        for event in ("push", "pull_request", "workflow_dispatch"):
                            self.assertFalse(runs(workflow, name, event, {other: result}))


class Admission(unittest.TestCase):
    """Who a pull request's or a staged release merge's run takes a
    self-hosted runner for. The Actions policy starts no run for any actor
    but the owner; past it, ci.yml's scope job is the gate every other job
    needs, and release-notes.yml repeats it."""
    # Every job, selected: a job the gate refuses must be skipped through the
    # scope it needs, not for want of a selection.
    EVERY = {"scope": {"jobs": json.dumps(CI.jobs())}}
    # Only the nightly runs these.
    NIGHTLY = {"quarry-benchmarks", "vulncheck"}
    ADMITTED = {
        "the owner's push to their own pull request": (OWNER, opened_by(OWNER)),
        "the owner's push to a Dependabot pull request": (OWNER, opened_by(DEPENDABOT)),
    }
    REFUSED = {
        "Dependabot's push to its own pull request": (DEPENDABOT, opened_by(DEPENDABOT)),
        "the owner's push to another author's pull request": (OWNER, opened_by("1")),
        "the owner's push to their pull request from a fork": (OWNER, opened_by(OWNER, "someone/quarry")),
        "the owner's push to a Dependabot pull request from a fork": (OWNER, opened_by(DEPENDABOT, "someone/quarry")),
        "another actor's push to their own pull request": ("1", opened_by("1")),
    }

    def ran(self, actor, payload):
        run = simulate(CI, "pull_request", outputs=self.EVERY, actor=actor, payload=payload)
        return {job for job, result in run.items() if result != "skipped"}

    def test_an_admitted_pull_request_runs_every_job(self):
        for case, (actor, payload) in self.ADMITTED.items():
            with self.subTest(case):
                self.assertEqual(self.ran(actor, payload), set(CI.jobs()) - self.NIGHTLY)
                self.assertTrue(runs(RELEASE_NOTES, "commits", "pull_request", {}, actor=actor, payload=payload))

    def test_any_other_pull_request_runs_only_the_refusal(self):
        # accepted then takes a runner of GitHub's and fails the required check
        # (AcceptanceGate).
        for case, (actor, payload) in self.REFUSED.items():
            with self.subTest(case):
                self.assertEqual(self.ran(actor, payload), {"accepted"})
                self.assertFalse(runs(RELEASE_NOTES, "commits", "pull_request", {}, actor=actor, payload=payload))

    def test_the_owners_staged_release_merge_runs_every_job(self):
        run = simulate(CI, "push", outputs=self.EVERY, ref=STAGED)
        self.assertEqual({job for job, result in run.items() if result != "skipped"}, set(CI.jobs()) - self.NIGHTLY)
        # The Actions policy refuses another actor's push before any job runs;
        # past it, only the refusal would.
        refused = simulate(CI, "push", outputs=self.EVERY, actor="1", ref=STAGED)
        self.assertEqual({job for job, result in refused.items() if result != "skipped"}, {"accepted"})

    def test_both_workflows_admit_the_same_runs(self):
        self.assertEqual(RELEASE_NOTES.gate("commits"), CI.gate("scope"))


class NextGo(unittest.TestCase):
    """A run on a Go release its caller names (inputs.go-version): go-next.yml's
    of Go's next release candidate, and a dispatch of ci.yml that names one."""
    CANDIDATE = {"go-version": "go1.28rc1"}
    EVERY = {"scope": {"jobs": json.dumps(CI.jobs())}}
    # lint's Go is pinned, quarry-sdk runs none, and accepted records only
    # the runs a merge may reuse.
    LEFT_OUT = {"lint", "quarry-sdk", "accepted"}
    # The jobs whose Go is theirs whatever the caller names: the scope reads
    # the package graph and builds nothing.
    OWN = {"scope": "'1.27.x'", "lint": "'1.27.0'"}

    @staticmethod
    def go_versions(name):
        """The go-version of each Go setup in a ci.yml job."""
        return re.findall(r"^          go-version: (.+)$", CI.text(name), re.M)

    def test_it_runs_every_go_job_but_lint_and_records_nothing(self):
        for event in ("schedule", "workflow_dispatch"):
            with self.subTest(event=event):
                run = simulate(CI, event, outputs=self.EVERY, inputs=self.CANDIDATE, ref=MAIN)
                ran = {name for name, result in run.items() if result != "skipped"}
                self.assertEqual(ran, set(CI.jobs()) - Admission.NIGHTLY - self.LEFT_OUT)
        # Without the input the same dispatch runs and records them all.
        run = simulate(CI, "workflow_dispatch", outputs=self.EVERY, ref=MAIN)
        self.assertEqual({name for name, result in run.items() if result != "skipped"}, set(CI.jobs()) - Admission.NIGHTLY)

    def test_each_job_sets_up_the_callers_go_in_place_of_its_own(self):
        for name in CI.jobs():
            versions = self.go_versions(name)
            with self.subTest(job=name):
                if name in self.OWN:
                    self.assertEqual(versions, [self.OWN[name]])
                    continue
                if name in self.LEFT_OUT:
                    self.assertEqual(versions, [])
                    continue
                self.assertEqual(len(versions), 1)
                own = EVALUATOR.evaluate(versions[0], context("pull_request", {}))
                self.assertIn(own, ("1.27.x", "stable"))
                self.assertEqual(EVALUATOR.evaluate(versions[0], context("schedule", {}, inputs=self.CANDIDATE)), "go1.28rc1")

    def test_both_callers_can_name_the_release(self):
        # A dispatch's inputs and a call's are read alike, as inputs.go-version.
        ci_text = TEXTS["ci.yml"]
        dispatched = ci_text.split("\n  workflow_dispatch:\n", 1)[1].split("\n  push:\n", 1)[0]
        called = ci_text.split("\n  workflow_call:\n", 1)[1].split("\n    secrets:\n", 1)[0]
        for inputs in (dispatched, called):
            declared = inputs.split("\n      go-version:\n", 1)[1]
            self.assertTrue(declared.split("\n        type: ", 1)[1].startswith("string\n        default: ''\n"))

    def test_go_next_runs_ci_on_the_candidate_only_while_there_is_one(self):
        self.assertEqual(NEXT.gate("candidate"), f"github.actor_id == '{OWNER}'")
        self.assertIn("      version: ${{ steps.newest.outputs.version }}\n", NEXT.text("candidate"))
        self.assertIn("      - id: newest\n        uses: ashtonian/go-ci-actions/next-go@", NEXT.text("candidate"))
        self.assertEqual(NEXT.needs("ci"), ["candidate"])
        ci = NEXT.text("ci")
        self.assertIn("    uses: ./.github/workflows/ci.yml\n", ci)
        self.assertIn("      go-version: ${{ needs.candidate.outputs.version }}\n", ci)
        # Not the nightly's run: its benchmarks would be recorded under the
        # commit's name beside the stable release's.
        self.assertNotIn("nightly:", ci)
        for version, want in (("go1.28rc1", True), ("", False)):
            with self.subTest(version=version):
                found = {"candidate": {"version": version}}
                for event in ("schedule", "workflow_dispatch"):
                    self.assertIs(runs(NEXT, "ci", event, {}, outputs=found), want)
        self.assertFalse(runs(NEXT, "candidate", "schedule", {}, actor="1"))


class ReleaseGates(unittest.TestCase):
    TAGGED = {"sdk-release": {"tag": "v1.2.3", "refusals": ""}}
    REFUSED = {"sdk-release": {"tag": "", "refusals": "v1.2.2 is not published: …"}}

    def push(self, outcomes=None, outputs=TAGGED, cancelled=False):
        return simulate(RELEASE, "push", outcomes, cancelled, outputs=outputs)

    def test_a_push_job_runs_on_the_owners_pushes_alone(self):
        for name in RELEASE.jobs():
            with self.subTest(job=name):
                self.assertFalse(runs(RELEASE, name, "push", {}, actor="1", outputs=self.REFUSED))
                if name != "publish":
                    self.assertFalse(runs(RELEASE, name, "workflow_dispatch", {}, outputs=self.REFUSED))

    def test_release_sums_runs_after_release_please_whatever_its_result(self):
        for outcome in ("success", "failure"):
            with self.subTest(outcome=outcome):
                self.assertEqual(self.push({"release-please": outcome})["release-sums"], "success")
        self.assertEqual(self.push(cancelled=True)["release-sums"], "skipped")
        self.assertEqual(simulate(RELEASE, "workflow_dispatch")["release-sums"], "skipped")

    def test_every_push_runs_ci_after_its_tags_and_go_work_sum(self):
        self.assertEqual(self.push()["ci"], "success")
        self.assertEqual(self.push(outputs={})["ci"], "success")
        for name, result in itertools.product(("release-please", "release-sums"), ("failure", "cancelled")):
            with self.subTest(upstream=name, result=result):
                self.assertFalse(runs(RELEASE, "ci", "push", {name: result}))
        self.assertFalse(runs(RELEASE, "ci", "push", {}, cancelled=True))

    def test_a_failed_selection_runs_ci_as_a_push_that_publishes_nothing(self):
        self.assertEqual(self.push({"sdk-release": "failure"}, outputs={})["ci"], "success")
        publishes = re.search(r"^      publishes: (.+)$", RELEASE.text("ci"), re.M)[1]
        for outputs, want in ((self.TAGGED, True), ({}, False), (self.REFUSED, False)):
            with self.subTest(outputs=outputs):
                self.assertIs(EVALUATOR.evaluate(publishes, context("push", {"sdk-release": "success"}, outputs)), want)

    def test_a_push_publishes_only_after_its_selection_and_its_ci_passed(self):
        self.assertEqual(self.push()["publish"], "success")
        self.assertEqual(self.push(outputs={"sdk-release": {"tag": ""}})["publish"], "skipped")
        for name in ("release-please", "release-sums", "sdk-release", "ci"):
            with self.subTest(failed=name):
                self.assertEqual(self.push({name: "failure"})["publish"], "skipped")
        # ci replaced by a newer push's ends cancelled while cancelled()
        # stays false here (runs 46199840458 and 46199840477), so its result
        # skips it; the run cancelled by hand makes cancelled() true.
        for cancelled in (False, True):
            self.assertFalse(runs(RELEASE, "publish", "push", {"ci": "cancelled"}, cancelled, outputs=self.TAGGED))
        self.assertFalse(runs(RELEASE, "publish", "push", {}, cancelled=True, outputs=self.TAGGED))

    def test_a_release_no_run_publishes_fails_the_push_whatever_else_the_run_did(self):
        run = self.push(outputs={"sdk-release": {"tag": "v1.2.4", "refusals": "v1.2.3 is not published: …"}})
        self.assertEqual((run["unpublished"], run["publish"]), ("success", "success"))
        self.assertEqual(self.push()["unpublished"], "skipped")
        self.assertEqual(self.push({"sdk-release": "failure"}, outputs=self.REFUSED)["unpublished"], "skipped")
        # Once sdk-release has refused one, neither a job cancelled elsewhere
        # in the run, which leaves cancelled() false, nor the run cancelled
        # by hand, which makes it true, hides the refusal.
        for cancelled in (False, True):
            with self.subTest(cancelled=cancelled):
                self.assertTrue(runs(RELEASE, "unpublished", "push", {"sdk-release": "success"}, cancelled, outputs=self.REFUSED))

    def test_every_push_ends_with_its_releases_last_word_after_everything_that_publishes(self):
        self.assertEqual(set(RELEASE.upstream("published")), set(RELEASE.jobs()) - {"published", "unpublished"})
        for name, result, cancelled in itertools.product(RELEASE.upstream("published"), RESULTS, (False, True)):
            with self.subTest(upstream=name, result=result, cancelled=cancelled):
                self.assertTrue(runs(RELEASE, "published", "push", {name: result}, cancelled))
        self.assertEqual(self.push(cancelled=True)["published"], "success")

    def test_a_dispatch_publishes_a_released_tag_without_the_push_jobs(self):
        run = simulate(RELEASE, "workflow_dispatch")
        self.assertEqual({name for name, result in run.items() if result != "skipped"}, {"publish"})
        self.assertEqual(simulate(RELEASE, "workflow_dispatch", cancelled=True)["publish"], "skipped")


class CancelledJob(unittest.TestCase):
    """A job that a newer run replaces in its concurrency group ends
    cancelled while cancelled() stays false in the rest of its run, whether
    the group is the job's or a workflow it calls (the second probe,
    2026-11-28: runs 46199840458 and 46199840477). A gate that calls always()
    or !cancelled() then runs unless it reads that job's result, so each gate
    is held to what it does after any job of its run ends so."""

    # A push whose head is tagged and whose run refuses an earlier release.
    OUTPUTS = {"sdk-release": {"tag": "v1.2.3", "refusals": "v1.2.2 is not published: …"}}
    # For each job ending cancelled, the jobs a push's run then skips.
    SKIPPED = {
        "release-please": {"sdk-release", "ci", "publish", "unpublished"},
        # The release commits' go.work.sum was not checked: no ci, so no publish.
        "release-sums": {"ci", "publish"},
        # ci runs as a push that publishes nothing, as after a failed selection.
        "sdk-release": {"publish", "unpublished"},
        # A replaced ci: nothing publishes, and the refusal and the last word stand.
        "ci": {"publish"},
        "publish": set(),
        "unpublished": set(),
        "published": set(),
    }

    def test_each_release_gate_reads_the_result_of_a_cancelled_job_it_depends_on(self):
        self.assertEqual(set(self.SKIPPED), set(RELEASE.jobs()))
        for name, skipped in self.SKIPPED.items():
            with self.subTest(cancelled=name):
                run = simulate(RELEASE, "push", {name: "cancelled"}, outputs=self.OUTPUTS)
                self.assertEqual({job for job, result in run.items() if result == "skipped"}, skipped)
                self.assertEqual(run["published"], "success" if name != "published" else "cancelled")

    def test_a_cancelled_ci_job_leaves_the_others_and_the_required_check_running(self):
        # ci.yml's jobs share its workflow-level group, which replaces or
        # cancels a run whole; any of them can still end cancelled alone.
        every = {"scope": {"jobs": json.dumps(CI.jobs())}}
        owners = opened_by(OWNER)
        # Only the nightly workflow requests profiles and vulnerability scans.
        idle = {"quarry-benchmarks", "vulncheck"}
        for event, ref in RECORDING_RUNS:
            ran = simulate(CI, event, outputs=every, payload=owners, ref=ref)
            self.assertEqual({job for job, result in ran.items() if result == "skipped"}, idle, event)
            for name in set(CI.jobs()) - idle - {"accepted"}:
                with self.subTest(event=event, cancelled=name):
                    run = simulate(CI, event, {name: "cancelled"}, outputs=every, payload=owners, ref=ref)
                    skipped = {job for job, result in run.items() if result == "skipped"} - idle
                    if name == "scope":
                        self.assertEqual(skipped, set(CI.jobs()) - idle - {"scope", "accepted"})
                    else:
                        self.assertEqual(skipped, set())

    def test_a_replaced_release_pr_leaves_every_other_job_alone(self):
        # Its run holds it alone; release-please.yml's runs do not hold it.
        self.assertEqual((RELEASE_PR.jobs(), RELEASE_PR.needs("release-pr")), (["release-pr"], []))
        self.assertNotIn("release-pr", RELEASE.jobs())


class ReleasePrGate(unittest.TestCase):
    @staticmethod
    def finished(event="push", actor=int(OWNER), conclusion="success"):
        """A release-please run's workflow_run payload, its actor's id a number."""
        return {"workflow_run": {"event": event, "actor": {"id": actor}, "conclusion": conclusion, "head_branch": "main"}}

    def test_the_release_pr_follows_every_push_run_of_the_pipeline_whatever_it_concluded(self):
        for conclusion in ("success", "failure", "cancelled", "skipped"):
            with self.subTest(conclusion=conclusion):
                self.assertTrue(runs(RELEASE_PR, "release-pr", "workflow_run", {}, payload=self.finished(conclusion=conclusion)))

    def test_a_dispatched_or_another_actors_run_leaves_the_release_pr_alone(self):
        self.assertFalse(runs(RELEASE_PR, "release-pr", "workflow_run", {}, payload=self.finished(event="workflow_dispatch")))
        self.assertFalse(runs(RELEASE_PR, "release-pr", "workflow_run", {}, payload=self.finished(actor=1)))


class AcceptanceGate(unittest.TestCase):
    """GitHub counts a required check whose job was skipped as passed, so the
    job runs whatever the others did and its first step refuses what must not
    merge. On a staged release merge's push it is the check main requires
    of the commit that push then lands."""

    @staticmethod
    def refuses(event, ref, results):
        """Whether the job's first step, the one that fails it, runs."""
        condition = re.search(r"^      - name: .+\n        if: (.+)\n        run: \|\n(?:          .+\n)*          exit 1$", CI.text("accepted"), re.M)[1]
        return bool(EVALUATOR.evaluate(condition, context(event, {name: results.get(name, "success") for name in CI.needs("accepted")}, ref=ref)))

    def test_it_runs_on_every_pull_request_dispatch_and_staged_release_merge_whatever_the_other_jobs_did(self):
        for (event, ref), name, result, cancelled in itertools.product(RECORDING_RUNS, CI.needs("accepted"), RESULTS, (False, True)):
            with self.subTest(event=event, job=name, result=result, cancelled=cancelled):
                self.assertTrue(runs(CI, "accepted", event, {name: result}, cancelled, ref=ref))
        # A stranger's pull request, whose scope does not run, is refused, not skipped.
        self.assertTrue(runs(CI, "accepted", "pull_request", {}, actor="1"))
        # The push to main reuses a recorded run; it records nothing itself.
        self.assertFalse(runs(CI, "accepted", "push", {}, ref=MAIN))

    def test_a_run_whose_scope_was_skipped_takes_no_self_hosted_runner(self):
        runner = re.search(r"^    runs-on: (.+)$", CI.text("accepted"), re.M)[1]
        for result in RESULTS:
            with self.subTest(scope=result):
                want = "ubuntu-latest" if result == "skipped" else "arc-quarry-light"
                self.assertEqual(EVALUATOR.evaluate(runner, context("pull_request", {"scope": result})), want)

    def test_it_refuses_a_run_any_job_of_which_failed_was_cancelled_or_never_started(self):
        first = CI.text("accepted").split("    steps:\n", 1)[1]
        self.assertTrue(first.startswith("      - name: Require the change scope"))
        others = [name for name in CI.needs("accepted") if name != "scope"]
        self.assertTrue(others)
        for event, ref in RECORDING_RUNS:
            with self.subTest(event=event):
                self.assertFalse(self.refuses(event, ref, {}))
                # A job the scope did not select is skipped, and that is a pass.
                self.assertFalse(self.refuses(event, ref, {name: "skipped" for name in others}))
                for name, result in itertools.product(others, ("failure", "cancelled")):
                    self.assertTrue(self.refuses(event, ref, {name: result}), (name, result))
                for result in ("failure", "cancelled", "skipped"):
                    self.assertTrue(self.refuses(event, ref, {"scope": result}), result)


if __name__ == "__main__":
    unittest.main()
