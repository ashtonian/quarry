"""tools/db-report.sh, which CI runs when a job that used a CockroachDB
server fails, against a fake docker: it names the fatal error, which a node
that ends itself writes hundreds of lines above the end of its log, and a
missing container is no error."""
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "tools" / "db-report.sh"

FAKE_DOCKER = """\
#!/usr/bin/env bash
case "$1" in
container)
    [ -n "$FAKE_DOCKER_LOG" ] || exit 1
    echo "status=exited exit=7"
    ;;
logs) cat "$FAKE_DOCKER_LOG" ;;
esac
"""
ENTRY = "270101 19:55:33.518341 3437 storage/pebble.go:1700  [n1,s1,pebble] 250 "
FATAL = "F" + ENTRY + " disk stall detected: write on file 000006.log has been ongoing for 21.1s"


class DBReport(unittest.TestCase):
    def report(self, log, *args):
        with tempfile.TemporaryDirectory() as tmp:
            docker = Path(tmp, "docker")
            docker.write_text(FAKE_DOCKER)
            docker.chmod(0o755)
            path = ""
            if log is not None:
                path = str(Path(tmp, "log"))
                Path(path).write_text("".join(line + "\n" for line in log))
            env = dict(os.environ, PATH=f"{tmp}{os.pathsep}{os.environ['PATH']}", FAKE_DOCKER_LOG=path)
            result = subprocess.run(["bash", str(SCRIPT), "db", *args], env=env, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        return result.stderr.splitlines()

    def test_names_the_fatal_error_far_above_the_end(self):
        stacks = ["F" + ENTRY + mark + f"goroutine {n} [select]:" for n in range(150) for mark in "+!"]
        lines = self.report(["I" + ENTRY + " started", FATAL, *stacks], "2")
        self.assertEqual(lines, ["--- db state", "status=exited exit=7", "--- db fatal errors", FATAL,
                                 "--- db log, its last 2 lines", *stacks[-2:]])

    def test_names_what_gos_runtime_ends_a_node_with(self):
        for fatal in ("panic: a test", "fatal error: concurrent map writes"):
            with self.subTest(fatal=fatal):
                lines = self.report([fatal, "", "goroutine 1 [running]:"], "1")
                self.assertEqual(lines[2:4], ["--- db fatal errors", fatal])

    def test_reports_a_node_that_runs(self):
        lines = self.report(["I" + ENTRY + " started"])
        self.assertEqual(lines[2:], ["--- db fatal errors", "--- db log, its last 40 lines", "I" + ENTRY + " started"])

    def test_a_missing_container_is_no_error(self):
        self.assertEqual(self.report(None), ["db: no such container"])


if __name__ == "__main__":
    unittest.main()
