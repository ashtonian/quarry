"""The compile-memory check records each tool's peak as the go command's
-toolexec, holds the largest to a limit, and runs where a build's inputs change."""
import io
from pathlib import Path
import re
import sys
import tempfile
import unittest

import ci_compile_memory as memory
import ci_release_checks as ci
from test_ci_release_checks import job

ROOT = Path(__file__).resolve().parents[1]
MAKEFILE = (ROOT / "Makefile").read_text()
COMPILE = ["-o", "/tmp/b001/_pkg_.a", "-trimpath", "/tmp/b001=>", "-p", "example.com/lib", "-pack", "./lib.go"]
LINK = ["-o", "/tmp/b001/lib.test", "-importcfg", "/tmp/b001/importcfg.link", "/tmp/b001/_pkg_.a"]


def log(*runs):
    lines = "".join(f"{peak}\t{tool}\t{built}\n" for peak, tool, built in runs)
    return lines


class RecordTest(unittest.TestCase):
    def test_getrusage_reports_bytes_on_darwin_and_kilobytes_elsewhere(self):
        self.assertEqual(memory.resident_bytes(4096, "darwin"), 4096)
        self.assertEqual(memory.resident_bytes(4096, "linux"), 4096 * 1024)

    def test_a_compile_is_named_for_its_package_and_a_link_for_its_file(self):
        self.assertEqual(memory.subject(COMPILE), "example.com/lib")
        self.assertEqual(memory.subject(LINK), "lib.test")
        self.assertEqual(memory.subject(["-V=full"]), "")
        self.assertEqual(memory.subject(["-p"]), "")

    def test_a_tool_runs_as_given_and_its_peak_is_appended(self):
        with tempfile.TemporaryDirectory() as directory:
            recorded = Path(directory) / "tools.log"
            marker = Path(directory) / "ran"
            script = "import sys; open(sys.argv[1], 'w').write(sys.argv[3]); sys.exit(7)"
            status = memory.record(str(recorded), sys.executable, ["-c", script, str(marker), "-p", "example.com/lib"])
            self.assertEqual(status, 7)
            self.assertEqual(marker.read_text(), "example.com/lib")
            status = memory.record(str(recorded), sys.executable, ["-c", "pass", "-o", "/tmp/lib.test"])
            self.assertEqual(status, 0)
            found = memory.peaks(recorded.read_text().replace(Path(sys.executable).name, memory.COMPILE))
        self.assertEqual(sorted(built for _, _, built in found), ["example.com/lib", "lib.test"])
        for peak, tool, _ in found:
            self.assertEqual(tool, memory.COMPILE)
            # An interpreter that ran is resident in megabytes, whatever unit the platform reports.
            self.assertGreater(peak, memory.MIB)
            self.assertLess(peak, 1024 * memory.MIB)

    def test_a_tool_asked_to_identify_itself_is_not_recorded(self):
        with tempfile.TemporaryDirectory() as directory:
            recorded = Path(directory) / "tools.log"
            status = memory.record(str(recorded), "/usr/bin/true", memory.IDENTIFY)
            self.assertEqual(status, 0)
            self.assertFalse(recorded.exists())

    def test_a_tool_a_signal_ended_fails_the_build(self):
        with tempfile.TemporaryDirectory() as directory:
            recorded = Path(directory) / "tools.log"
            script = "import os, signal; os.kill(os.getpid(), signal.SIGKILL)"
            status = memory.record(str(recorded), sys.executable, ["-c", script])
        self.assertEqual(status, 128 + 9)


class CheckTest(unittest.TestCase):
    def test_the_log_is_read_largest_first(self):
        found = memory.peaks(log((5, "compile", "a"), (90, "link", "a.test"), (30, "compile", "b"), (7, "asm", "")))
        self.assertEqual(found, [(90, "link", "a.test"), (30, "compile", "b"), (7, "asm", ""), (5, "compile", "a")])

    def test_a_log_it_cannot_read_is_no_measurement(self):
        unread = ["", log((90, "link", "a.test")), "5 compile a\n", "many\tcompile\ta\n", "5\tcompile\n"]
        for text in unread:
            with self.subTest(text=text):
                with self.assertRaises(memory.Failure):
                    memory.peaks(text)

    def test_a_tool_at_the_limit_passes_and_one_past_it_fails(self):
        limit = 2 * memory.MIB
        found = [(limit + 1, "compile", "big"), (limit, "link", "edge.test"), (1, "compile", "small")]
        out = io.StringIO()
        self.assertEqual(memory.check(found, limit, out), [(limit + 1, "compile", "big")])
        self.assertEqual(memory.check(found[1:], limit, io.StringIO()), [])
        report = out.getvalue().splitlines()
        self.assertEqual(report[0], "compile-memory: 3 tool runs; the largest, each held to 2 MiB:")
        self.assertEqual(report[1:], ["     2 MiB  compile big", "     2 MiB  link edge.test", "     0 MiB  compile small"])

    def test_the_report_lists_the_largest_alone(self):
        found = [(n, "compile", f"p{n}") for n in range(memory.LISTED + 5, 0, -1)]
        out = io.StringIO()
        memory.check(found, 1 << 40, out)
        self.assertEqual(len(out.getvalue().splitlines()), 1 + memory.LISTED)


class WiringTest(unittest.TestCase):
    def test_make_builds_every_published_module_under_both_tags(self):
        recipe = re.search(r"^compile-memory:\n\t(.+)$", MAKEFILE, re.MULTILINE).group(1)
        self.assertIn("tools/ci_compile_memory.py", recipe)
        self.assertIn("--limit-mib=$(COMPILE_MEMORY_LIMIT_MIB)", recipe)
        self.assertIn("--tags=$(LINT_TAGS)", recipe)
        self.assertIn("$(foreach m,$(MODULES),$(call module-pattern,$(m)))", recipe)
        self.assertRegex(MAKEFILE, r"(?m)^COMPILE_MEMORY_LIMIT_MIB \?= 2048$")
        self.assertRegex(MAKEFILE, r"(?m)^ci: .*\bcompile-memory\b")

    def test_the_modules_job_runs_it(self):
        self.assertIn("compile-memory", ci.CHECKS)
        self.assertEqual(ci.CHECKS["compile-memory"], (ci.ROOT, "tools/ci_compile_memory.py"))
        self.assertIn('make "${checks[@]}"', job("modules"))

    def test_it_runs_for_what_a_build_reads(self):
        reads = ["list.go", "go.mod", "go.sum", "internal/corpus/kit/backend.go", "quarrypgx/open.go", "quarrysql/go.mod",
                 "client/quarryclient/go.sum", "internal/apitest/declare/key_test.go", "tools/ci_compile_memory.py"]
        skips = ["README.md", "docs/queries.md", "quarrypgx/README.md", "sdk/ts/src/client.ts",
                 "testdata/client_requests.json", "examples/server/server.go", "examples/sqlc/go.mod",
                 "tools/check-quarry-release.sh"]
        for path in reads:
            with self.subTest(path=path):
                self.assertTrue(ci.reads("compile-memory", path))
        for path in skips:
            with self.subTest(path=path):
                self.assertFalse(ci.reads("compile-memory", path))


if __name__ == "__main__":
    unittest.main()
