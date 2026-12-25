"""The commands in the repository's Markdown name directories that exist.

A go command's ./dir argument resolves from the repository root or from the
document's own directory, the two places the guides run commands in, and a
/src/ path in a container command resolves in the repository it mounts there.
The root is the quarry module itself, so quarry/ names no directory. The
documentation check reads identifiers and links, not commands.
"""
from pathlib import Path, PurePosixPath
import re
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]
GO_COMMAND = re.compile(r"\bgo (?:build|doc|generate|list|run|test|vet)\b")
# A placeholder, as in ./internal/<name>, ends the path: what precedes it is held.
PACKAGE = re.compile(r"(?<![\w./-])\./([\w./-]*)")
MOUNTED = re.compile(r"(?<![\w./-])/src/([\w./-]+)")
MODULE_DIRECTORY = re.compile(r"(?<![\w./-])quarry/(?![\w.])")


def code(markdown):
    """Each line of a fenced block and each code span outside one."""
    fenced = False
    for line in markdown.replace("\\\n", " ").splitlines():
        if line.lstrip().startswith("```"):
            fenced = not fenced
        elif fenced:
            yield line
        else:
            yield from re.findall(r"`([^`]+)`", line)


def unresolved(document, markdown):
    """The paths of a document's commands that name no directory."""
    found = []
    for text in code(markdown):
        found += [match[0] for match in MODULE_DIRECTORY.finditer(text)]
        found += [match[0] for match in MOUNTED.finditer(text) if not (ROOT / match[1]).is_dir()]
        if GO_COMMAND.search(text) is None:
            continue
        for match in PACKAGE.finditer(text):
            directory = match[1].removesuffix("...")
            if not any((base / directory).is_dir() for base in (ROOT, ROOT / PurePosixPath(document).parent)):
                found.append(match[0])
    return found


class DocumentedCommands(unittest.TestCase):
    def test_every_command_names_directories_that_exist(self):
        tracked = subprocess.check_output(["git", "ls-files", "-z", "--", "*.md"], cwd=ROOT).decode().split("\0")[:-1]
        # A changelog keeps the commands of the releases it records.
        documents = [path for path in tracked if PurePosixPath(path).name != "CHANGELOG.md"]
        self.assertIn("docs/internals/verification.md", documents)
        for document in documents:
            with self.subTest(document=document):
                self.assertEqual(unresolved(document, (ROOT / document).read_text()), [],
                                 "write the path from the repository root or the document's directory")

    def test_a_command_outside_the_tree_is_found_wherever_markdown_holds_it(self):
        for markdown, want in (
            ("```sh\ngo test ./quarry/quarrysql   # and ./quarry/quarrypgx\n```\n", ["./quarry/quarrysql", "./quarry/quarrypgx"]),
            ("```sh\ngo test -tags=unit \\\n  ./quarry/...\n```\n", ["./quarry/..."]),
            ("```sh\nmake test   # go test ./quarry/...\n```\n", ["./quarry/..."]),
            ("| `x.json` | `go test ./quarry/ -update` |\n", ["./quarry/"]),
            ("```sh\n# from quarry/, for each provider\n```\n", ["quarry/"]),
            ("From the module directory (`quarry/`):\n", ["quarry/"]),
            ("`docker run -w /src/quarry/quarrysql image`\n", ["/src/quarry/quarrysql"]),
        ):
            with self.subTest(markdown=markdown):
                self.assertEqual(unresolved("docs/internals/verification.md", markdown), want)

    def test_what_names_no_missing_directory_is_left_alone(self):
        for document, markdown in (
            ("docs/internals/verification.md", "`go test ./...` and `go test ./quarrysql/ -run X`\n"),
            ("docs/internals/verification.md", "`go test ./<provider>/` and `go doc ./internal/<name>`\n"),
            ("examples/server/README.md", "`go generate ./internal/productsapi`\n"),
            # Not packages: a built binary, a database file.
            ("examples/server/README.md", "```sh\n./server --addr 127.0.0.1:8080\nDSN=./products.db\n```\n"),
            # Packages by their short name and their import path.
            ("README.md", "`quarry/client` is `github.com/ashtonian/quarry/client`, and quarry/ in prose is not code\n"),
        ):
            with self.subTest(markdown=markdown):
                self.assertEqual(unresolved(document, markdown), [])


if __name__ == "__main__":
    unittest.main()
