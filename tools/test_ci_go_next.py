"""Go's next release candidate, as go-next.yml's candidate job finds it
(tools/ci_go_next.py): the newest pre-release of a Go 1.N later than the
newest stable release's, and none once that release is out."""
from pathlib import Path
import contextlib
import io
import unittest

import ci_go_next
from ci_workflows import job

ROOT = Path(__file__).resolve().parents[1]
NEXT = (ROOT / ".github/workflows/go-next.yml").read_text()


def releases(*versions):
    """go.dev's list of the versions: a pre-release is the unstable kind."""
    return [{"version": version, "stable": "rc" not in version and "beta" not in version, "files": []} for version in versions]


class Candidate(unittest.TestCase):
    def test_it_is_the_newest_pre_release_of_the_next_go(self):
        for case, listed, want in (
            ("a first candidate", ("go1.28rc1", "go1.27.5", "go1.27.4", "go1.26.12"), "go1.28rc1"),
            ("a later candidate, listed in any order", ("go1.28rc1", "go1.28rc3", "go1.28rc2", "go1.27.5"), "go1.28rc3"),
            ("two digits", ("go1.28rc9", "go1.28rc10", "go1.27.5"), "go1.28rc10"),
            ("a candidate after a beta", ("go1.28beta2", "go1.28rc1", "go1.27.5"), "go1.28rc1"),
            ("a beta alone", ("go1.28beta1", "go1.27.5"), "go1.28beta1"),
            ("a release without a patch number", ("go1.28rc1", "go1.27"), "go1.28rc1"),
        ):
            with self.subTest(case):
                self.assertEqual(ci_go_next.candidate(releases(*listed)), want)

    def test_there_is_none_once_its_release_is_out(self):
        for case, listed in (
            ("the release", ("go1.28", "go1.28rc1", "go1.27.5")),
            ("a patch of it", ("go1.28.1", "go1.28rc2", "go1.28rc1", "go1.27.6")),
            ("an older release's candidates", ("go1.27.5", "go1.27rc3", "go1.26rc1")),
            ("no pre-release", ("go1.27.5", "go1.26.12")),
        ):
            with self.subTest(case):
                self.assertEqual(ci_go_next.candidate(releases(*listed)), "")

    def test_a_name_that_is_no_go_releases_is_passed_over(self):
        # go.dev's oldest entries: Go 1's, and a candidate of a patch.
        self.assertEqual(ci_go_next.candidate(releases("go1.28rc1", "go1.27.5", "go1", "go1.9.2rc2")), "go1.28rc1")

    def test_a_list_without_a_stable_release_is_an_error(self):
        for listed in ((), ("go1.28rc1",)):
            with self.subTest(listed=listed), self.assertRaisesRegex(ValueError, "no stable Go release"):
                ci_go_next.candidate(releases(*listed))


class Listed(unittest.TestCase):
    """A failed request is made again, without waiting in a test."""

    def reads(self, failures):
        """What listed returns when the first requests fail, the requests it
        made, the waits between them and what it reported."""
        requests, waits = [], []

        def fetch(url):
            requests.append(url)
            if len(requests) <= failures:
                raise OSError("connection reset")
            return releases("go1.27.5")

        with contextlib.redirect_stderr(io.StringIO()) as reported:
            listed = ci_go_next.listed(fetch, waits.append)
        return listed, requests, waits, reported.getvalue().splitlines()

    def test_a_failed_request_is_made_again(self):
        for failures in range(ci_go_next.ATTEMPTS):
            with self.subTest(failures=failures):
                listed, requests, waits, reported = self.reads(failures)
                self.assertEqual(listed, releases("go1.27.5"))
                self.assertEqual(requests, [ci_go_next.RELEASES] * (failures + 1))
                self.assertEqual(waits, [ci_go_next.RETRY_SECONDS] * failures)
                self.assertEqual(reported, [f"reading {ci_go_next.RELEASES}: connection reset; trying again"] * failures)

    def test_the_last_failure_is_the_jobs(self):
        with self.assertRaisesRegex(OSError, "connection reset"):
            self.reads(ci_go_next.ATTEMPTS)

    def test_every_release_is_asked_for(self):
        # The default listing holds the stable releases alone.
        self.assertTrue(ci_go_next.RELEASES.endswith("&include=all"))


class Workflow(unittest.TestCase):
    def test_the_candidate_job_outputs_what_the_script_writes(self):
        candidate = job(NEXT, "candidate")
        self.assertIn("      version: ${{ steps.newest.outputs.version }}\n", candidate)
        self.assertIn("      - id: newest\n", candidate)
        self.assertTrue(candidate.endswith("\n        run: python3 -B tools/ci_go_next.py"))
        script = (ROOT / "tools/ci_go_next.py").read_text()
        self.assertIn('output.write(f"version={version}\\n")', script)


if __name__ == "__main__":
    unittest.main()
