"""Release checks follow the module trees a change touches, and the scope's
configuration in ci.yml stays in step with the Makefile and the tests."""
import contextlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import ci_release_checks as ci
import make_dry_run

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = (ROOT / ".github/workflows/ci.yml").read_text()
NIGHTLY = (ROOT / ".github/workflows/nightly.yml").read_text()
MAKEFILE = (ROOT / "Makefile").read_text()
MODULE_PATH = "github.com/ashtonian/quarry"


def job(name):
    """The text of one ci.yml job."""
    return re.split(r"\n  (?=[a-z-]+:\n)", WORKFLOW.split(f"\n  {name}:\n", 1)[1], maxsplit=1)[0]


def scope_input(name):
    """A scope step input: a block scalar's lines, or a plain scalar."""
    step = job("scope").split("uses: ashtonian/go-ci-actions/scope@", 1)[1]
    match = re.search(rf"^          {name}: (.*)$", step, re.M)
    if match[1] != "|":
        return match[1]
    lines = []
    for line in step[match.end() + 1:].split("\n"):
        if not line.startswith("            "):
            break
        lines.append(line.strip())
    return "\n".join(lines)


def make_list(name):
    words = MAKEFILE.split(f"\n{name} := ", 1)[1].split("\n", 1)[0].split()
    return [w for v in words for w in (make_list(v[2:-1]) if v.startswith("$(") else [v])]


def glob(pattern):
    """go-ci-actions scope's glob: ** as a whole segment spans directories."""
    parts = pattern.split("/")
    source = "".join(("(?:[^/]+/)*" if i < len(parts) - 1 else ".*") if part == "**"
                     else re.escape(part).replace(r"\*", "[^/]*").replace(r"\?", "[^/]") + ("/" if i < len(parts) - 1 else "")
                     for i, part in enumerate(parts))
    return re.compile(f"^{source}$")


def selects(globs, path):
    """Whether a scope path list selects path: a glob matches it and no "!" glob does."""
    excluded = [g[1:] for g in globs if g.startswith("!")]
    included = [g for g in globs if not g.startswith("!")]
    return any(glob(g).match(path) for g in included) and not any(glob(g).match(path) for g in excluded)


def ignored(path):
    return any(glob(pattern).match(path) for pattern in scope_input("go-ignore").split("\n"))


def tracked_dirs(name):
    """The directories holding a tracked file of this name, outside those
    doccheck's walk skips: test fixtures, vendored code, node_modules, and
    hidden or _-prefixed directories."""
    tracked = subprocess.check_output(["git", "ls-files", "-z", "--", f"*{name}"], cwd=ROOT).decode().split("\0")
    dirs = [PurePosixPath(p).parent for p in tracked if PurePosixPath(p).name == name]
    skipped = ("testdata", "vendor", "node_modules")
    return [d for d in dirs if not any(part in skipped or part[0] in "._" for part in d.parts)]


SCOPE_JOBS = json.loads(scope_input("jobs"))
OWNERS = json.loads(scope_input("go-owners"))


class ReleaseChecks(unittest.TestCase):
    def test_archive_examples_remain_required_for_prose(self):
        self.assertEqual(ci.release_checks(["docs/guides/lists.md"]), ["quarry-release-check", "docs-check"])
        modules = job("modules")
        self.assertIn("contains(needs.scope.outputs.jobs, '\"modules\"')", modules)
        self.assertIn("needs.scope.outputs.checks", modules)
        self.assertIn('make "${checks[@]}"', modules)
        for check in ci.CHECKS:
            with self.subTest(check=check):
                self.assertIn(f"\n{check}:", MAKEFILE)
        listed = MAKEFILE.split("\nRELEASE_CHECKS := ", 1)[1].split("\n", 1)[0].split()
        self.assertEqual(listed, [c for c in ci.CHECKS if c.endswith("-release-check")])

    def test_release_checks_follow_the_changed_modules(self):
        manifest = ["release-config-check", "quarry-release-check", "docs-check"]
        cases = {
            # The API check reads the published modules' Go source and
            # requirements, and nothing else of their trees.
            ("internal/dialect/dialect.go",): ["quarry-release-check", "docs-check", "api-check"],
            ("sdk/ts/src/client.ts", "README.md"): ["quarry-release-check", "docs-check"],
            ("quarrypgx/open.go", "internal/pgxconn/pool.go"): ["quarry-release-check", "docs-check", "api-check"],
            ("tools/ci_api_check.py", "tools/ci_api_surface.go"): ["api-check"],
            # The compile-memory check builds everything afresh, so a change
            # to quarry's source leaves it to the runs at full scope.
            ("tools/ci_compile_memory.py",): ["compile-memory"],
            # client is a module of its own, which quarry and the resource
            # client require at the version they release at: their checks
            # archive it beside their own.
            ("client/page.go",): ["quarry-release-check", "quarry-client-release-check", "quarryclient-release-check", "docs-check",
                                  "api-check"],
            ("tools/check-quarry-client-release.sh",): ["quarry-client-release-check"],
            # The resource client is a module of its own, nested in the
            # client's, requiring the client's release.
            ("client/quarryclient/client.go",): ["quarryclient-release-check", "docs-check", "api-check"],
            ("tools/check-quarryclient-release.sh",): ["quarryclient-release-check"],
            ("tools/check-quarry-release.sh",): ["quarry-release-check"],
            ("testdata/client_requests.json",): ["quarry-release-check", "docs-check"],
            # The examples' checks run in a job of their own (quarry-example).
            ("examples/server/server.go", "examples/sqlc/fleet/fleet.go"): ["docs-check"],
            # What a release writes a version into.
            ("go.mod",): [*manifest, "api-check"],
            ("internal/backend/release.go",): [*manifest, "api-check"],
            ("sdk/ts/package.json",): manifest,
            ("examples/server/go.mod",): ["release-config-check", "docs-check"],
            ("release-please-config.json",): ["release-config-check"],
            (".doccheck.json",): ["docs-check"],
            ("CONTRIBUTING.md", "SECURITY.md"): ["docs-check"],
            ("tools/check-quarry-sdk-release.sh", "tools/check-pnpm.mjs", "tools/check-pnpm.test.mjs", "tools/db-up.sh"): [],
            (): [],
        }
        for paths, want in cases.items():
            with self.subTest(paths=paths):
                self.assertEqual(ci.release_checks(list(paths)), want)

    def test_the_documentation_check_reads_every_module(self):
        # doccheck reads every go.mod's module outside the directories it
        # skips, in the workspace or not; a change to any of them runs it.
        for module in tracked_dirs("go.mod"):
            with self.subTest(module=module):
                self.assertTrue(ci.reads("docs-check", str(module / "README.md")))

    def test_the_configuration_check_reads_what_a_release_writes(self):
        # release-please writes each package's extra files, and the examples'
        # and every module's go.mod requirements.
        config = json.loads((ROOT / "release-please-config.json").read_text())
        written = {str(module / "go.mod") for module in tracked_dirs("go.mod")}
        for package, settings in config["packages"].items():
            for extra in settings.get("extra-files", []):
                name = extra if isinstance(extra, str) else extra["path"]
                written.add(name[1:] if name.startswith("/") else str(PurePosixPath(package, name)))
        # go.work is a shared input: it runs every check.
        self.assertIn("go.work", written)
        self.assertEqual(written - {"go.work"}, set(ci.CHECKS["release-config-check"]) - {"release-please-config.json"})
        step = job("modules").split("        if: needs.scope.outputs.config-check == 'true'\n", 1)[1].split("\n      - ", 1)[0]
        self.assertRegex(step, r"^        uses: ashtonian/go-ci-actions/release-please@[0-9a-f]{40} # v[0-9.]+\n")
        self.assertIn("          command: check-config\n", step + "\n")

    def test_a_module_in_another_modules_tree_is_not_in_its_archive(self):
        # quarry's providers are archived beside it, the client through ARCHIVED.
        nested = {str(m) + "/" for m in tracked_dirs("go.mod")} - {"./"} - {m + "/" for m in make_list("QUARRY_MODULES")}
        kept = {tree for tree in ci.NESTED["quarry-release-check"] if tree.endswith("/")}
        for module in nested:
            with self.subTest(module=module):
                self.assertTrue(module.startswith(tuple(kept)), "add the module to NESTED")
        self.assertLessEqual(kept, nested)

    def test_shared_unknown_or_unavailable_inputs_run_every_release_check(self):
        every = list(ci.CHECKS)
        for path in ("Makefile", "go.work", "go.work.sum", ".github/workflows/ci.yml", "tools/ci_release_checks.py",
                     ".release-please-manifest.json", "tools/new-tool.sh"):
            with self.subTest(path=path):
                self.assertEqual(ci.release_checks(["list.go", path]), every)
        self.assertEqual(ci.release_checks(None), every)

    def test_lint_configuration_runs_every_lint(self):
        # Every package's lint (the scope selects lint by its own paths, so
        # "all") and the examples' (quarry-example); no release check lints,
        # so the modules job does not run.
        paths = [".lint-overlay.json", ".lint-toolchain.lock.json", "tools/lint-toolchain"]
        self.assertCountEqual(ci.LINT_CONFIG, paths)
        # And the Go programs in tools/, which make lint reads as files: no
        # package pattern selects the job for one.
        self.assertCountEqual(SCOPE_JOBS["lint"]["paths"], [*paths, "tools/*.go"])
        self.assertTrue(selects(SCOPE_JOBS["lint"]["paths"], "tools/ci_api_surface.go"))
        self.assertFalse(selects(SCOPE_JOBS["lint"]["paths"], "tools/ci_api_check.py"))
        for path in paths:
            with self.subTest(path=path):
                self.assertTrue(ignored(path))
                self.assertTrue(selects(SCOPE_JOBS["quarry-example"], path))
                jobs, checks = ci.plan(["modules", "lint", "quarry-example"], [path])
                self.assertEqual((jobs, checks), (["quarry-example", "lint"], []))
        # new-from-merge-base needs main's history in the lint job's checkout.
        self.assertIn("fetch-depth: 0", job("lint"))

    def test_the_modules_kept_out_of_the_workspace_lint_every_issue(self):
        # Their job fetches no merge base, so each target reports every issue.
        every = "GOLANGCI_LINT_EVERY := GOTOOLCHAIN=go1.27.4 $(LINT_TOOLCHAIN) run --new-from-merge-base=\n"
        self.assertIn(every, MAKEFILE)
        for target, module, tags in (("quarry-server-example-check", "$(QUARRY_EXAMPLE)", " --build-tags=unit,integration"),
                                     ("quarry-sqlc-example-check", "$(QUARRY_SQLC_EXAMPLE)", " --build-tags=integration")):
            with self.subTest(target=target):
                recipe = re.split(rf"\n{target}:[^\n]*\n\t", MAKEFILE, maxsplit=1)[1].split("\n", 1)[0]
                self.assertTrue(recipe.startswith(f"cd {module} && "), recipe)
                self.assertIn(f" && GOWORK=off $(GOLANGCI_LINT_EVERY){tags} ./...", recipe)
        # Each job that runs them installs the pinned toolchain first, so a
        # failed download fails a step of its own, from the lock's release.
        lock = json.loads((ROOT / ".lint-toolchain.lock.json").read_text())
        pin = job("lint").split("uses: ashtonian/golangci-lint@", 1)[1].split("\n", 1)[0]
        self.assertTrue(pin.endswith(f" # {lock['version']}"), pin)
        self.assertIn(f"uses: ashtonian/golangci-lint@{pin}\n", job("quarry-example"))


class Plan(unittest.TestCase):
    def test_the_modules_job_runs_only_with_a_release_check(self):
        self.assertEqual(ci.plan(["test", "modules"], ["tools/bench-quarry.sh"]), (["test"], []))
        checks = ["quarry-release-check", "docs-check", "api-check"]
        self.assertEqual(ci.plan(["test", "modules"], ["list.go"]), (["test", "modules"], checks))

    def test_a_full_run_makes_every_check(self):
        jobs, checks = ci.plan(list(ci.JOBS), None)
        self.assertEqual((jobs, checks), (list(ci.JOBS), list(ci.CHECKS)))

    def test_an_unknown_job_fails(self):
        with self.assertRaises(ValueError):
            ci.plan(["deploy"], [])

    def test_main_reads_the_scope_and_writes_jobs_for_acceptance(self):
        filters, client = f"{MODULE_PATH}/filter", f"{MODULE_PATH}/client/quarryclient"
        with tempfile.TemporaryDirectory() as directory:
            files, parent_files, output = Path(directory, "files"), Path(directory, "parent"), Path(directory, "output")
            files.write_text("filter/schema.go\nclient/quarryclient/go.mod\n")
            parent_files.write_text("filter/schema.go\n")
            env = {"SCOPE_JOBS": '["test","modules"]', "SCOPE_FULL": "false",
                   "SCOPE_FILES": str(files), "GITHUB_OUTPUT": str(output),
                   "SCOPE_SELECTIONS": json.dumps({"test": [filters, client], "modules": "all"}),
                   "SCOPE_PARENT_SELECTIONS": json.dumps({"test": [filters], "modules": "all"}),
                   "SCOPE_PARENT_FILES": str(parent_files)}
            with patch.dict(os.environ, env, clear=True), contextlib.redirect_stdout(io.StringIO()):
                ci.main()
            values = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(json.loads(values["jobs"]), ["test", "modules"])
            # The configuration check is an action's step, not a make target;
            # acceptance still compares it.
            self.assertEqual(values["checks"], "quarry-release-check quarryclient-release-check docs-check api-check")
            self.assertEqual(values["config-check"], "true")
            self.assertEqual(json.loads(values["selections"])["modules"],
                             ["release-config-check", "quarry-release-check", "quarryclient-release-check", "docs-check",
                              "api-check"])
            # The pull request's run, measured from the merge's first parent,
            # made only quarry's release check: it does not cover this push's.
            self.assertEqual(json.loads(values["parent-selections"]),
                             {"test": [filters], "modules": ["quarry-release-check", "docs-check", "api-check"]})
            for full, listing in (("true", str(files)), ("false", "")):
                with self.subTest(full=full, listing=listing):
                    self.assertIsNone(ci.changed_paths({"SCOPE_FULL": full, "SCOPE_FILES": listing}))

    def test_main_measures_what_a_pull_request_run_checked_before_main_moved(self):
        filters = f"{MODULE_PATH}/filter"
        with tempfile.TemporaryDirectory() as directory:
            files, differs, since, output = (Path(directory, name) for name in ("files", "differs", "since", "output"))
            files.write_text("filter/schema.go\n")
            # Another merge landed first, in quarryclient's tree.
            differs.write_text("client/quarryclient/client.go\n")
            since.write_text("filter/schema.go\nclient/quarryclient/client.go\n")
            env = {"SCOPE_JOBS": '["test","modules"]', "SCOPE_FULL": "false", "SCOPE_FILES": str(files),
                   "GITHUB_OUTPUT": str(output), "SCOPE_SELECTIONS": json.dumps({"test": [filters], "modules": "all"}),
                   "SCOPE_TESTED_SELECTIONS": json.dumps({"modules": "all"}), "SCOPE_TESTED_FILES": str(differs),
                   "SCOPE_TESTED_PARENT_SELECTIONS": json.dumps({"test": [filters], "modules": "all"}),
                   "SCOPE_TESTED_PARENT_FILES": str(since)}
            with patch.dict(os.environ, env, clear=True), contextlib.redirect_stdout(io.StringIO()):
                ci.main()
            values = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(json.loads(values["tested-selections"]),
                             {"modules": ["quarryclient-release-check", "docs-check", "api-check"]})
            self.assertEqual(json.loads(values["tested-parent-selections"]),
                             {"test": [filters], "modules": ["quarry-release-check", "quarryclient-release-check",
                                                             "docs-check", "api-check"]})
            self.assertEqual(values["parent-selections"], "")

    def test_without_a_parent_measurement_main_writes_no_parent_selections(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory, "output")
            env = {"SCOPE_JOBS": '["modules"]', "SCOPE_FULL": "true", "SCOPE_FILES": "",
                   "SCOPE_SELECTIONS": '{"modules":"all"}', "GITHUB_OUTPUT": str(output)}
            with patch.dict(os.environ, env, clear=True), contextlib.redirect_stdout(io.StringIO()):
                ci.main()
            values = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(values["parent-selections"], "")
            self.assertEqual(values["tested-selections"], "")
            self.assertEqual(values["tested-parent-selections"], "")
            self.assertEqual(json.loads(values["selections"]), {"modules": list(ci.CHECKS)})


class Selections(unittest.TestCase):
    """What each job checks, for acceptance to compare a push with its pull request."""

    def test_the_modules_job_checks_its_release_checks(self):
        jobs, checks, chosen = ci.measure(["test", "modules"], ["client/quarryclient/client.go"], {"test": ["x"], "modules": "all"})
        self.assertEqual(chosen, {"test": ["x"], "modules": ["quarryclient-release-check", "docs-check", "api-check"]})


class Scope(unittest.TestCase):
    """ci.yml's scope configuration."""

    def test_scope_names_every_job_and_each_job_follows_it(self):
        self.assertEqual(list(SCOPE_JOBS), [j for j in SCOPE_JOBS if j in ci.JOBS])
        self.assertEqual(set(SCOPE_JOBS), set(ci.JOBS))
        for name in ci.JOBS:
            with self.subTest(job=name):
                self.assertIn(f"contains(needs.scope.outputs.jobs, '\"{name}\"')", job(name))
        self.assertIn("needs: [" + ", ".join(("scope",) + ci.JOBS) + "]", job("accepted"))
        scope = job("scope")
        for line in ("base: ${{ steps.scope.outputs.base }}", "required: ${{ steps.checks.outputs.jobs }}",
                     "selections: ${{ steps.checks.outputs.selections }}",
                     "parent-selections: ${{ steps.checks.outputs.parent-selections }}",
                     "SCOPE_SELECTIONS: ${{ steps.scope.outputs.selections }}",
                     "SCOPE_PARENT_SELECTIONS: ${{ steps.scope.outputs.parent-selections }}",
                     "SCOPE_PARENT_FILES: ${{ steps.scope.outputs.parent-files }}",
                     "tested: ${{ steps.scope.outputs.tested }}",
                     "tested-selections: ${{ steps.checks.outputs.tested-selections }}",
                     "tested-parent-selections: ${{ steps.checks.outputs.tested-parent-selections }}",
                     "SCOPE_TESTED_SELECTIONS: ${{ steps.scope.outputs.tested-selections }}",
                     "SCOPE_TESTED_FILES: ${{ steps.scope.outputs.tested-files }}",
                     "SCOPE_TESTED_PARENT_SELECTIONS: ${{ steps.scope.outputs.tested-parent-selections }}",
                     "SCOPE_TESTED_PARENT_FILES: ${{ steps.scope.outputs.tested-parent-files }}"):
            with self.subTest(line=line):
                self.assertIn(line, scope)

    def test_job_packages_are_the_makefile_modules(self):
        cockroach = make_list("QUARRY_COCKROACH_MODULES")
        self.assertLessEqual(set(cockroach), set(make_list("QUARRY_MODULES")))
        self.assertEqual(SCOPE_JOBS["quarry-cockroach"]["go"], [f"./{module}/..." for module in cockroach])
        # Every module but the client's and the CockroachDB provider's. The
        # root's is every other top-level directory holding a package, since a
        # ./... pattern would select the job for the modules nested in it too.
        tracked = subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z", "--", "*.go"]).decode().split("\0")[:-1]
        top = {PurePosixPath(p).parts[0] for p in tracked if len(PurePosixPath(p).parts) > 1}
        # tools holds programs a check runs, and no package (test_ignored_paths_hold_no_workspace_code).
        apart = {"examples", "testdata", "tools", *(PurePosixPath(m).parts[0] for m in make_list("QUARRY_CLIENT_MODULES")),
                 *cockroach}
        self.assertEqual(SCOPE_JOBS["quarry-postgres"]["go"], ["."] + [f"./{d}/..." for d in sorted(top - apart)])
        for module in set(make_list("QUARRY_MODULES")) - set(cockroach) - {"."}:
            with self.subTest(module=module):
                self.assertIn(PurePosixPath(module).parts[0], top - apart)

    def test_darwin_runs_the_suites_that_need_no_server(self):
        self.assertEqual(SCOPE_JOBS["test-darwin"]["go"], ["./..."])
        self.assertEqual(re.findall(r"run: make (\S+)", job("test-darwin")),
                         ["test-quarry-unit", "test-quarry-integration", "test-quarry-client"])
        # A missing server skips its legs there.
        self.assertNotIn("QUARRY_REQUIRE_", job("test-darwin"))

    def test_quarry_example_runs_its_walkthrough_on_every_makefile_server(self):
        # The example replaces Quarry, every provider, its Go client and the
        # resource client with the working tree, outside the workspace the
        # package graph loads: any file of theirs runs it.
        globs = SCOPE_JOBS["quarry-example"]
        for path in ("examples/server/README.md", "examples/server/go.sum", "examples/sqlc/fleet/fleet.go",
                     "examples/sqlc/sql/postgres/schema.sql", "list.go", "quarrypgx/open.go", "quarrycrdb/open.go",
                     "internal/pgxconn/pool.go", "docs/guides/lists.md", "go.mod", "client/page.go", "client/quarryclient/client.go",
                     "tools/db-up.sh"):
            with self.subTest(path=path):
                self.assertTrue(selects(globs, path))
        for path in ("CONTRIBUTING.md", "release-please-config.json", "sdk/ts/src/client.ts", "tools/check-quarry-release.sh"):
            with self.subTest(path=path):
                self.assertFalse(selects(globs, path))
        example_mod = (ROOT / "examples/server/go.mod").read_text()
        for module in ("client", "client/quarryclient"):
            with self.subTest(module=module):
                self.assertIn(f"{MODULE_PATH}/{module} => ../../{module}\n", example_mod)
        # quarry-example-check checks both examples, the sqlc example's
        # transaction tests on the PostgreSQL server this job starts.
        self.assertIn("\nquarry-example-check: quarry-server-example-check quarry-sqlc-example-check\n", MAKEFILE)
        # Its check runs here alone, on servers the Makefile starts, required.
        self.assertNotIn("quarry-example-check", ci.CHECKS)
        example = job("quarry-example")
        self.assertIn("QUARRY_REQUIRE_PG: '1'", example)
        self.assertIn("QUARRY_REQUIRE_COCKROACH: '1'", example)
        # Both servers are up here alone, so the tests that need both run here.
        self.assertIn('eval "$(make -s quarry-postgres-up)"\n          eval "$(make -s quarry-cockroach-up)"\n'
                      "          make quarry-example-check\n          make test-quarry-cross-server\n", example)
        self.assertIn("if: always()\n        run: make quarry-postgres-down", example)
        self.assertIn("if: always()\n        run: make quarry-cockroach-down", example)
        self.assertNotIn("services:", example)

    def test_quarry_postgres_requires_the_servers_it_starts(self):
        # Without its variable a server's tests skip, and the job passes
        # having run none of them.
        postgres = job("quarry-postgres")
        step = postgres.split("      - name: Quarry SQLite and PostgreSQL integration with race detection\n", 1)[1]
        for line in ("QUARRY_REQUIRE_PG: '1'", "QUARRY_REQUIRE_PGBOUNCER: '1'"):
            with self.subTest(line=line):
                self.assertIn(f"          {line}\n", step)
        for name in ("QUARRY_POSTGRES_DSN", "QUARRY_POSTGIS_DSN", "QUARRY_PGBOUNCER_TRANSACTION_DSN", "QUARRY_PGBOUNCER_STATEMENT_DSN"):
            with self.subTest(variable=name):
                self.assertIn(f"          {name}: postgres://", step)
        self.assertEqual(re.findall(r"run: make (\S+)", postgres), ["test-quarry-integration"])

    def test_every_database_image_is_pinned_by_one_digest(self):
        # A tag moves, and nothing updates the pins: CI's jobs and the
        # Makefile's servers run the same build of each image.
        named = re.findall(r"\b((?:postgis/postgis|edoburu/pgbouncer|cockroachdb/cockroach):[\w.-]+)(@sha256:[0-9a-f]{64}\b)?", WORKFLOW + MAKEFILE)
        self.assertEqual({tag.split(":")[0] for tag, _ in named}, {"postgis/postgis", "edoburu/pgbouncer", "cockroachdb/cockroach"})
        digests = {}
        for tag, digest in named:
            with self.subTest(image=tag):
                self.assertTrue(digest, "name the image's digest")
                self.assertEqual(digests.setdefault(tag, digest), digest)
        # Each leg runs the server its name says it does.
        legs = re.findall(r"^          - postgres: '(\d+)'\n            image: postgis/postgis:(\d+)-", job("quarry-postgres"), re.M)
        self.assertEqual(legs, [("17", "17"), ("18", "18")])
        self.assertIn("        image: ${{ matrix.image }}\n", job("quarry-postgres"))

    def test_quarry_sqlc_regenerates_with_the_pinned_sqlc_when_its_inputs_change(self):
        # The regeneration is path-filtered to what sqlc reads and writes; the
        # example's own code runs quarry-example, never this job.
        globs = SCOPE_JOBS["quarry-sqlc"]
        for path in ("examples/sqlc/sqlc.yaml", "examples/sqlc/sql/postgres/queries.sql",
                     "examples/sqlc/sql/sqlite/schema.sql", "examples/sqlc/internal/pgdb/models.go"):
            with self.subTest(path=path):
                self.assertTrue(selects(globs, path))
        for path in ("examples/sqlc/fleet/fleet.go", "examples/sqlc/README.md", "list.go"):
            with self.subTest(path=path):
                self.assertFalse(selects(globs, path))
        self.assertTrue(ignored("examples/sqlc/fleet/fleet.go"))
        self.assertEqual(re.findall(r"run: make (\S+)", job("quarry-sqlc")), ["quarry-sqlc-generate-check"])
        sqlc = MAKEFILE.split("\nSQLC := ", 1)[1].split("\n", 1)[0]
        self.assertRegex(sqlc, r"^go run github\.com/sqlc-dev/sqlc/cmd/sqlc@v[0-9]+\.[0-9]+\.[0-9]+$")
        recipe = re.split(r"\nquarry-sqlc-generate-check:[^\n]*\n\t", MAKEFILE, maxsplit=1)[1].split("\n", 1)[0]
        self.assertEqual(recipe, "cd $(QUARRY_SQLC_EXAMPLE) && $(SQLC) diff")
        self.assertNotIn("quarry-sqlc-generate-check", ci.CHECKS)

    def test_quarry_cockroach_runs_the_corpus_on_the_makefile_server(self):
        cockroach = job("quarry-cockroach")
        self.assertIn("QUARRY_REQUIRE_COCKROACH: '1'", cockroach)
        self.assertIn('eval "$(make -s quarry-cockroach-up)"\n          make test-quarry-cockroach\n', cockroach)
        self.assertEqual(re.findall(r"run: make (\S+)", cockroach), ["quarry-cockroach-down"])
        self.assertIn("if: always()\n        run: make quarry-cockroach-down", cockroach)
        # The server CI runs is the one the Makefile pins by digest.
        image = MAKEFILE.split("\nQUARRY_CRDB_IMAGE ?= ", 1)[1].split("\n", 1)[0]
        self.assertRegex(image, r"^cockroachdb/cockroach:v[0-9.]+@sha256:[0-9a-f]{64}$")
        self.assertNotIn("cockroachdb/cockroach", WORKFLOW)

    def test_go_jobs_cover_what_the_change_reaches(self):
        for name in ("test", "test-darwin", "quarry-postgres", "quarry-cockroach", "lint"):
            with self.subTest(job=name):
                self.assertIn(f"PACKAGES: ${{{{ contains(needs.scope.outputs.wide-jobs, '\"{name}\"') && 'all' "
                              "|| needs.scope.outputs.go-args }}", job(name))
        # docs-check names the tests it runs, whatever the scope.
        recipes = [line for line in MAKEFILE.replace(re.search(r"\ndocs-check:.*\n(?:\t.*\n)+", MAKEFILE)[0], "\n").splitlines()
                   if line.startswith("\t")]
        self.assertEqual([line for line in recipes if re.match(r"\tgo (test|vet|run)", line)], [])

    def test_the_listing_sees_every_file_ci_compiles(self):
        lanes = set(re.findall(r"-tags=(\w+(?:,\w+)*)", MAKEFILE + WORKFLOW)) | {"-"}
        self.assertLessEqual(lanes, set(scope_input("go-tags").split("\n")))
        builds = scope_input("go-builds").split("\n")
        self.assertEqual(builds, ["GOOS=linux GOARCH=amd64", "GOOS=darwin GOARCH=arm64"])
        self.assertIn("runs-on: macos-latest", job("test-darwin"))

    def test_ignored_paths_hold_no_workspace_code(self):
        used = json.loads(subprocess.check_output(["go", "work", "edit", "-json"], cwd=ROOT))["Use"]
        workspace = {str(PurePosixPath(u["DiskPath"])) for u in used}
        tracked = subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z"]).decode().split("\0")[:-1]
        modules = {str(PurePosixPath(p).parent) for p in tracked if PurePosixPath(p).name == "go.mod"}
        self.assertEqual(workspace, set(make_list("MODULES")))
        for module in sorted(modules - workspace):
            with self.subTest(module=module):
                self.assertTrue(ignored(str(PurePosixPath(module, "main.go"))), "a module outside go.work: add it to go-ignore")
        for module in sorted(workspace):
            with self.subTest(module=module):
                self.assertFalse(ignored(str(PurePosixPath(module, "x.go"))))
        # A Go file in tools/ is a program a check runs by its path, which no
        # build of the workspace compiles, and make lint reads each.
        programs = [p for p in tracked if p.startswith("tools/") and p.endswith(".go")]
        self.assertEqual(sorted(programs), sorted(str(p.relative_to(ROOT)) for p in (ROOT / "tools").glob("*.go")))
        for program in programs:
            with self.subTest(program=program):
                self.assertTrue((ROOT / program).read_text().startswith("//go:build ignore\n"))
        self.assertIn("TOOL_PROGRAMS := $(wildcard tools/*.go)", MAKEFILE)
        self.assertIn("for program in $(TOOL_PROGRAMS); do", MAKEFILE)
        self.assertTrue(ignored("sdk/ts/src/client.ts"))
        # quarry's tests read the guides, the README among them, and the corpora.
        for path in ("README.md", "docs/guides/lists.md", "testdata/sdk_wire.json"):
            with self.subTest(path=path):
                self.assertFalse(ignored(path))

    def test_tests_reading_other_directories_declare_them(self):
        # A test that reads a tracked file outside its package directory and
        # testdata names it in go-owners, or a change to that file skips it.
        tracked = subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z", "--", "*_test.go"]).decode().split("\0")
        missing = []
        for test in (PurePosixPath(p) for p in tracked if p and not ignored(p)):
            source = (ROOT / test).read_text()
            reads = set(re.findall(r'"([\w.-]+(?:/[\w.-]+)+\.\w+)"', source))
            for joined in re.findall(r'filepath\.Join\(((?:"[^"]+",\s*)+"[^"]+")\)', source):
                reads.add("/".join(re.findall(r'"([^"]+)"', joined)))
            for relative in reads:
                path = PurePosixPath(os.path.normpath(test.parent / relative))
                if not (ROOT / path).is_file() or str(path.parent) == str(test.parent):
                    continue
                if path.is_relative_to(test.parent / "testdata"):
                    continue
                owners = [dirs for pattern, dirs in OWNERS.items() if glob(pattern).match(str(path))]
                directory = "." if str(test.parent) == "." else f"./{test.parent}"
                if directory not in [d for dirs in owners for d in dirs]:
                    missing.append(f"{test} reads {path}")
        self.assertEqual(missing, [])

    def test_owned_paths_are_tracked(self):
        # An entry whose path moved selects nothing, so a change to the file
        # at its new path skips the packages that read it.
        tracked = [p for p in subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z"]).decode().split("\0") if p]
        for pattern, dirs in OWNERS.items():
            with self.subTest(pattern=pattern):
                self.assertTrue(any(glob(pattern).match(p) for p in tracked), "no tracked file matches")
                for directory in dirs:
                    self.assertTrue((ROOT / directory).is_dir(), directory)

    def test_ci_scripts_are_shared_inputs(self):
        shared = scope_input("shared").split("\n")
        for script in sorted((ROOT / "tools").glob("*.py")):
            path = f"tools/{script.name}"
            with self.subTest(path=path):
                self.assertTrue(any(glob(pattern).match(path) for pattern in shared))
        for path in (".github/workflows/ci.yml", ".github/workflows/nightly.yml", "Makefile"):
            self.assertTrue(any(glob(pattern).match(path) for pattern in shared), path)

    def test_the_nightly_is_ci_at_full_scope(self):
        # A scheduled run's base is the scope's own: nightly.yml's last green
        # scheduled run, whatever the workflow input names.
        self.assertIn("uses: ./.github/workflows/ci.yml", NIGHTLY)
        self.assertIn("nightly: true", NIGHTLY)
        self.assertIn("  schedule:\n", NIGHTLY)


class PnpmContract(unittest.TestCase):
    """tools/check-pnpm.mjs holds every pnpm project to one pnpm release and a
    one-document lockfile; it runs before each project's install, and a change
    to it runs the jobs that install them."""

    def test_every_pnpm_install_checks_the_contract_first(self):
        tracked = subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z", "--", "*pnpm-lock.yaml"]).decode().split("\0")
        projects = [str(PurePosixPath(p).parent) for p in tracked if PurePosixPath(p).name == "pnpm-lock.yaml"]
        self.assertTrue(projects)
        for project in projects:
            with self.subTest(project=project):
                install = f"cd {project} && pnpm install --frozen-lockfile"
                before = MAKEFILE.split(install, 1)[0]
                target = re.findall(r"^([\w-]+):", before, re.M)[-1]
                commands = make_dry_run.dry_run(target, timeout=30).splitlines()
                installs = [i for i, command in enumerate(commands) if install in command]
                self.assertTrue(installs, target)
                self.assertIn("node tools/check-pnpm.mjs", commands[:installs[0]], target)
        for path in ("tools/check-pnpm.mjs", "tools/check-pnpm.test.mjs"):
            with self.subTest(path=path):
                self.assertTrue(selects(SCOPE_JOBS["quarry-sdk"], path))


class Make(unittest.TestCase):
    def recipe(self, target, packages):
        return make_dry_run.dry_run(target, timeout=30, PACKAGES=packages).strip()

    def test_make_covers_exactly_the_listed_packages(self):
        self.assertEqual(self.recipe("test-quarry-client", "all").split()[-2:], ["./client/...", "./client/quarryclient/..."])
        # A nested module's packages belong to it, not to the module around it.
        listed = f"{MODULE_PATH} {MODULE_PATH}/client/quarryclient {MODULE_PATH}/filter"
        self.assertTrue(self.recipe("test-quarry-client", listed).endswith(f" -tags=unit {MODULE_PATH}/client/quarryclient"))
        self.assertEqual(self.recipe("test-quarry-unit", listed), f"go test -tags=unit {MODULE_PATH} {MODULE_PATH}/filter")
        self.assertEqual(self.recipe("test-quarry-cockroach", listed), 'echo "no covered packages in quarrycrdb"')
        # A full scope lists each module's path/..., and the root's, which as an
        # import path would match every module nested in it, by its directory.
        full = f"{MODULE_PATH}/... {MODULE_PATH}/client/... {MODULE_PATH}/quarrysql/..."
        self.assertEqual(self.recipe("test-quarry-unit", full), f"go test -tags=unit ./... {MODULE_PATH}/quarrysql/...")

    def test_make_drops_a_listed_package_its_tags_exclude(self):
        # Every file of internal/dbtest is tagged unit or integration; go
        # refuses it named under -tags=concurrency, where ./... skips it.
        listed = f"{MODULE_PATH}/internal/dbtest {MODULE_PATH}/core"
        self.assertTrue(self.recipe("test-quarry-race", listed).endswith(f"-tags=concurrency {MODULE_PATH}/core"))
        self.assertTrue(self.recipe("test-quarry-unit", listed).endswith(f"-tags=unit {listed}"))
        self.assertTrue(self.recipe("test-quarry-race", f"{MODULE_PATH}/quarrypgx/...").endswith(f"-tags=concurrency {MODULE_PATH}/quarrypgx/..."))


if __name__ == "__main__":
    unittest.main()
