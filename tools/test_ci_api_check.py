"""The API check holds a module at v1 or above to its last release, reads that
release from the tags main holds, and runs where its inputs change."""
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

import ci_api_check as api
import ci_release_checks as ci
from test_ci_release_checks import job

ROOT = Path(__file__).resolve().parents[1]
MAKEFILE = (ROOT / "Makefile").read_text()
# A fixture repository reads no configuration of the machine's.
GIT_ENV = {**os.environ, "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull}
LIB = "example.com/lib"
REMOVAL = ["- example.com/lib: F: removed"]


def git(repo, *arguments):
    command = ["git", "-C", str(repo), "-c", "user.name=fixture", "-c", "user.email=fixture@example.com", *arguments]
    subprocess.run(command, env=GIT_ENV, capture_output=True, check=True, timeout=60)


def write(root, files):
    for name, content in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)


def commit(repo, files, *tags):
    """Commit files and tag the commit."""
    write(repo, files)
    git(repo, "add", "--all")
    git(repo, "commit", "--quiet", "--message", "fixture")
    for tag in tags:
        git(repo, "tag", tag)


def module(directory, path, source):
    """A module's files: its go.mod and the one file the comparisons read."""
    prefix = "" if directory == "." else directory + "/"
    return {f"{prefix}go.mod": f"module {path}\n\ngo 1.21\n", f"{prefix}api.go": source}


class Comparison:
    """Stands in for apidiff: what it reports per module, and the trees it was given."""

    def __init__(self, found):
        self.found = found
        self.calls = []

    def __call__(self, old, new, name):
        self.calls.append((name, (old / "api.go").read_text(), (new / "api.go").read_text()))
        return self.found.get(name, [])


class Check(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.repo = Path(directory.name) / "repo"
        self.scratch = Path(directory.name) / "scratch"
        self.repo.mkdir()
        self.scratch.mkdir()
        git(self.repo, "init", "--quiet")

    def release(self, manifest, source="release", tags=None):
        """A repository of the manifest's modules, each tagged at the version the manifest records."""
        files = {api.MANIFEST: json.dumps(manifest)}
        made = []
        for directory, version in manifest.items():
            path = LIB if directory == "." else f"{LIB}/{directory}"
            files.update(module(directory, path, source))
            made.append(api.tag_prefix(directory) + "v" + version)
        commit(self.repo, files, *(made if tags is None else tags))

    def check(self, found, repo=None):
        comparison = Comparison(found)
        out = io.StringIO()
        broken = api.check(repo or self.repo, self.scratch, comparison, out)
        return broken, comparison.calls, out.getvalue()

    def test_a_stable_module_is_held_to_its_release_and_a_v0_module_is_not(self):
        self.release({".": "1.2.0", "client": "0.3.0", "internal/pgxconn": "1.2.0"})
        # The working tree is what is compared, committed or not.
        write(self.repo, {"api.go": "head", "client/api.go": "head", "internal/pgxconn/api.go": "head"})
        broken, calls, out = self.check({LIB: REMOVAL, f"{LIB}/client": REMOVAL, f"{LIB}/internal/pgxconn": REMOVAL})
        self.assertEqual(broken, [LIB])
        # Each published module's release against its working tree; the
        # internal module is not compared.
        self.assertEqual(calls, [(LIB, "release", "head"), (f"{LIB}/client", "release", "head")])
        self.assertIn(f"{LIB}: 1 incompatible change since v1.2.0. A module at v1 or above keeps its API", out)
        self.assertIn(f"{LIB}/client: 1 incompatible change since client/v0.3.0, which v0 allows", out)
        self.assertEqual(out.count(f"\n  {REMOVAL[0]}\n"), 2)
        self.assertNotIn("fetch the tags", out)

    def test_a_module_that_kept_its_api_passes(self):
        self.release({".": "1.2.0", "client": "1.2.0"})
        broken, calls, out = self.check({})
        self.assertEqual(broken, [])
        self.assertEqual([name for name, _, _ in calls], [LIB, f"{LIB}/client"])
        self.assertIn(f"{LIB}: compatible with v1.2.0\n", out)
        self.assertIn(f"{LIB}/client: compatible with client/v1.2.0\n", out)

    def test_the_release_is_the_highest_tag_head_holds(self):
        self.release({".": "1.10.0"}, source="nine", tags=["v1.9.0"])
        commit(self.repo, {"api.go": "ten"}, "v1.10.0")
        # A release of another branch is no release of this one.
        git(self.repo, "checkout", "--quiet", "-b", "other")
        commit(self.repo, {"api.go": "eleven"}, "v1.11.0")
        git(self.repo, "checkout", "--quiet", "-")
        _, calls, out = self.check({})
        self.assertEqual(calls, [(LIB, "ten", "ten")])
        self.assertIn("compatible with v1.10.0\n", out)

    def test_a_release_older_than_the_manifest_records_is_said(self):
        # A release's own change, or a clone whose tags are stale: the two
        # read alike, so the comparison says which release it used.
        self.release({".": "1.3.0"}, tags=["v1.2.0"])
        broken, _, out = self.check({})
        self.assertEqual(broken, [])
        self.assertIn(f"{LIB}: {api.MANIFEST} records v1.3.0 and the newest release tag here is v1.2.0: fetch the tags",
                      out)

    def test_a_shallow_clone_is_refused(self):
        self.release({".": "1.2.0"})
        commit(self.repo, {"api.go": "head"})
        shallow = self.repo.parent / "shallow"
        git(self.repo.parent, "clone", "--quiet", "--depth", "1", self.repo.as_uri(), str(shallow))
        with self.assertRaisesRegex(api.Failure, "the checkout is shallow"):
            self.check({}, repo=shallow)

    def test_a_clone_without_its_tags_is_refused_once_a_release_is_recorded(self):
        self.release({".": "1.2.0"}, tags=[])
        with self.assertRaisesRegex(api.Failure, "no release tag is reachable from HEAD"):
            self.check({})

    def test_modules_no_release_has_shipped_compare_with_nothing(self):
        self.release({".": api.UNRELEASED}, tags=[])
        broken, calls, out = self.check({LIB: REMOVAL})
        self.assertEqual((broken, calls), ([], []))
        self.assertEqual(out, f"{LIB}: no release at v0 or v1 to compare with\n")

    def test_a_manifest_entry_that_is_no_go_module_is_refused(self):
        self.release({".": "1.2.0"})
        write(self.repo, {api.MANIFEST: json.dumps({".": "1.2.0", "sdk/ts": "1.2.0"})})
        with self.assertRaisesRegex(api.Failure, "lists sdk/ts, which holds no go.mod"):
            self.check({})


class Policy(unittest.TestCase):
    def test_internal_modules_are_not_published(self):
        manifest = {".": "1.0.0", "quarrypgx": "1.0.0", "internal/pgxconn": "1.0.0", "client/quarryclient": "1.0.0",
                    "client/internal/wire": "1.0.0", "internals": "1.0.0"}
        self.assertEqual(api.published(manifest), [".", "quarrypgx", "client/quarryclient", "internals"])

    def test_a_module_path_carries_its_major_version(self):
        cases = {
            "example.com/lib": (0, 1),
            "example.com/lib/client": (0, 1),
            "example.com/lib/v2": (2,),
            "example.com/lib/v2/client": (0, 1),
            "example.com/lib/client/v12": (12,),
            # Neither is a major version suffix: a path names v0 and v1 without one.
            "example.com/lib/v1": (0, 1),
            "example.com/lib/v0": (0, 1),
            "example.com/lib/v02": (0, 1),
        }
        for path, want in cases.items():
            with self.subTest(path=path):
                self.assertEqual(api.majors(path), want)
        self.assertEqual(api.module_path("// a comment\nmodule example.com/lib/v2 // moved\n\ngo 1.21\n"),
                         "example.com/lib/v2")
        with self.assertRaisesRegex(api.Failure, "declares no module path"):
            api.module_path("go 1.21\n")

    def test_the_last_release_is_the_modules_own_highest_at_a_major_its_path_carries(self):
        tags = ["v0.10.0", "v0.9.0", "v1.0.0-rc.1", "v1.0.0-rc.1+build", "client/v0.11.0", "client/v0.2.0",
                "client/quarryclient/v0.12.0", "v2.0.0", "release-2024", "v0.10", "xv0.99.0"]
        cases = [
            # Versions order by number, and a module's tags are those of its own directory.
            ("", (0, 1), ((0, 10, 0), "v0.10.0")),
            ("client/", (0, 1), ((0, 11, 0), "client/v0.11.0")),
            ("client/quarryclient/", (0, 1), ((0, 12, 0), "client/quarryclient/v0.12.0")),
            ("", (2,), ((2, 0, 0), "v2.0.0")),
            ("client/", (2,), None),
            ("quarrysql/", (0, 1), None),
        ]
        for prefix, allowed, want in cases:
            with self.subTest(prefix=prefix, allowed=allowed):
                self.assertEqual(api.last_release(tags, prefix, allowed), want)
        self.assertEqual(api.last_release(["v1.0.1", "v0.38.0", "v1.0.0"], "", (0, 1)), ((1, 0, 1), "v1.0.1"))
        self.assertEqual((api.tag_prefix("."), api.tag_prefix("client/quarryclient")), ("", "client/quarryclient/"))

    def test_only_a_stable_modules_incompatible_changes_break(self):
        cases = [((0, 38, 0), REMOVAL, False), ((0, 38, 0), [], False), ((1, 0, 0), [], False),
                 ((1, 0, 0), REMOVAL, True), ((2, 4, 1), REMOVAL, True)]
        for version, found, want in cases:
            with self.subTest(version=version, found=found):
                self.assertIs(api.breaks(version, found), want)

    def test_the_packages_compared_are_the_modules_own_that_an_application_can_import(self):
        listing = "\n".join("\t".join(line) for line in (
            (LIB, "lib", LIB),
            (LIB, "filter", f"{LIB}/filter"),
            (LIB, "engine", f"{LIB}/internal/engine"),
            (LIB, "deep", f"{LIB}/filter/internal/deep"),
            (LIB, "main", f"{LIB}/cmd/tool"),
            (f"{LIB}/client", "client", f"{LIB}/client"),
            (LIB, "internals", f"{LIB}/internals"),
        ))
        self.assertEqual(api.importable(listing, LIB), [LIB, f"{LIB}/filter", f"{LIB}/internals"])
        self.assertEqual(api.importable(listing, f"{LIB}/client"), [f"{LIB}/client"])
        self.assertEqual(api.importable("", LIB), [])
        # A package the new tree lacks is a change of its own; one it adds is none.
        self.assertEqual(api.removed(["a", "b", "c"], ["c", "a", "d"]), ["b"])

    def test_an_internal_package_is_held_to_the_types_the_api_exports(self):
        hidden, moved = f"{LIB}/internal/hidden", f"{LIB}/internal/moved"
        listing = f"{hidden}\tAliased\n{hidden}\thandle\n{moved}\tMoved\n"
        self.assertEqual(api.exported(listing), {hidden: {"Aliased", "handle"}, moved: {"Moved"}})
        self.assertEqual(api.exported(""), {})
        names = {"Aliased", "handle", "Élan"}
        cases = {
            "Aliased: removed": True,
            "Aliased.M: removed": True,
            "(*Aliased).M: changed from func() to func(int)": True,
            "Aliased[T].M: removed": True,
            "(*Aliased[T]).M: removed": True,
            "handle.Close: removed": True,
            "Élan.X: removed": True,
            # Another type, and one whose name one of the types' begins.
            "Unexported.X: removed": False,
            "(*Unexported).M: removed": False,
            "AliasedToo.M: removed": False,
            "Alias: removed": False,
            # A function of the internal package, which no application calls.
            "F: removed": False,
            # A subject that names no type of this package is kept.
            "./child.T.M: removed": True,
        }
        for change, want in cases.items():
            with self.subTest(change=change):
                self.assertIs(api.about(change, names), want)

    def test_a_report_is_its_changes_or_is_not_read(self):
        self.assertEqual(api.changes(""), [])
        self.assertEqual(api.changes("- F: removed\n\n- T.M: changed from func() to func(int)\n"),
                         ["F: removed", "T.M: changed from func() to func(int)"])
        # Anything else is a report this does not know how to read, and a
        # report read as empty would pass every module.
        for report in ("Incompatible changes:\n- F: removed\n", "F: removed\n", "  - F: removed\n"):
            with self.subTest(report=report):
                with self.assertRaisesRegex(api.Failure, "a line this check does not read"):
                    api.changes(report)


class Wiring(unittest.TestCase):
    def test_make_runs_the_check_with_the_pinned_apidiff(self):
        self.assertIn("\napi-check:\n\tpython3 -B tools/ci_api_check.py\n", MAKEFILE)
        # A released version or a commit's pseudo-version, never a branch.
        pin = re.search(r"^export APIDIFF := golang\.org/x/exp/cmd/apidiff@(\S+)$", MAKEFILE, re.M)
        self.assertRegex(pin[1], r"^v\d+\.\d+\.\d+(-\d{14}-[0-9a-f]{12})?$")
        goal = re.search(r"^ci: (.*)$", MAKEFILE, re.M)[1].split()
        self.assertIn("api-check", goal)

    def test_the_modules_job_runs_it_with_the_history_and_the_tags(self):
        self.assertEqual(ci.CHECKS["api-check"], (ci.ROOT, "tools/ci_api_check.py", "tools/ci_api_surface.go"))
        self.assertEqual(api.SURFACE, ROOT / "tools/ci_api_surface.go")
        self.assertTrue(api.SURFACE.is_file())
        self.assertIn("fetch-depth: 0", job("modules"))

    def test_it_runs_for_the_go_source_of_a_published_module(self):
        reads = ["list.go", "go.mod", "go.sum", "internal/dialect/dialect.go", "quarrypgx/open.go", "quarrysql/go.mod",
                 "client/quarryclient/go.sum", "internal/pgxconn/pool.go", "tools/ci_api_check.py",
                 "tools/ci_api_surface.go"]
        skips = ["README.md", "docs/guides/lists.md", "quarrypgx/README.md", "sdk/ts/src/client.ts",
                 "testdata/client_requests.json", "examples/server/server.go", "examples/sqlc/go.mod",
                 "tools/check-quarry-release.sh"]
        for path in reads:
            with self.subTest(path=path):
                self.assertTrue(ci.reads("api-check", path))
        for path in skips:
            with self.subTest(path=path):
                self.assertFalse(ci.reads("api-check", path))
        # Every module the check compares is in a tree it reads.
        manifest = json.loads((ROOT / api.MANIFEST).read_text())
        for directory in api.published(manifest):
            with self.subTest(directory=directory):
                self.assertTrue(ci.reads("api-check", f"{api.tag_prefix(directory)}go.mod"))


if __name__ == "__main__":
    unittest.main()
