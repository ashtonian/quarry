#!/usr/bin/env python3
"""Hold each published Go module's exported API to its last release.

Go gives a module one import path per major version. From v1 on, a release
may not change the module's exported API incompatibly, and a change that has
to break it is a new module at a new path (/v2). For every module the release
manifest lists, this compares the working tree with the module's last release
of a major version its path can carry, read from that release's tag, and
fails when a module at v1 or above differs incompatibly. A module at v0
promises no compatibility yet, so its incompatible changes are listed and
fail nothing.

The comparison is apidiff's, at the version the Makefile pins (APIDIFF), of
one package at a time: each package of the module an application can import,
which leaves out a package under an internal/ directory, a command, and the
packages of a module nested in the module's directory. apidiff's own module
mode takes every package whose path the module's begins, a nested module's
among them. A package the working tree no longer has is an incompatible
change too.

apidiff compares a type of another package by its name alone, so on its own
it passes a change to a type of an internal package that the API exports
through an alias, a signature or a field. ci_api_surface.go lists those
types as the release exported them, and each internal package holding one is
compared as well, for the changes to those types alone.

apidiff exits 0 whatever it finds, and this reads its report. So before it
compares a module it compares two trees of a module written for the purpose
(CANARY), and fails unless the result is exactly what the second lacks: a
version of apidiff or of go whose output this cannot read does not pass
every module unseen.

A module under an internal/ directory is skipped: only quarry's own modules
can import it, and they release with it at one version.

It exits 1 when a module breaks the policy and 2 when it could not compare.
"""
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys
import tempfile

MANIFEST = ".release-please-manifest.json"
# What the manifest records for a module no release has shipped.
UNRELEASED = "0.0.0"
# A module path's major version suffix: none for v0 and v1, /vN from v2.
SUFFIX = re.compile(r"/v([2-9]|[1-9][0-9]+)$")
# A release tag's version; a pre-release is no release to hold a module to.
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
# The first major version whose API a later release keeps.
STABLE = 1
# Seconds one git, tar or go command may take: a comparison type-checks one
# package, in seconds once the build cache holds its dependencies.
TIMEOUT = 900
# go list's line per package: the module it belongs to, its name and its path.
LISTING = "{{.Module.Path}}\t{{.Name}}\t{{.ImportPath}}"
# What an incompatible change's line begins with, in apidiff's report and in this check's.
CHANGE = "- "
# Lists the types of internal packages that packages export.
SURFACE = Path(__file__).with_name("ci_api_surface.go")
# The type an apidiff change of a package is about: what its subject begins
# with, a method's receiver in parentheses when it is a pointer.
SUBJECT = re.compile(r"\(?\*?([^\W\d]\w*)")
CANARY_MODULE = "example.com/canary"
CANARY_HIDDEN = f"{CANARY_MODULE}/internal/hidden"
CANARY_MOVED = f"{CANARY_MODULE}/internal/moved"
# A module the canary requires, from a directory of its own tree.
CANARY_REQUIRED = "example.com/required"
CANARY_GO_MOD = f"""module {CANARY_MODULE}

go 1.21

require {CANARY_REQUIRED} v0.0.0

replace {CANARY_REQUIRED} => ./required
"""
CANARY_REQUIRED_FILES = {
    "required/go.mod": f"module {CANARY_REQUIRED}\n\ngo 1.21\n",
    "required/required.go": f"""package required

import "{CANARY_REQUIRED}/internal/part"

type T struct{{ Part part.Part }}
""",
}
# What both trees' package of the module declares: internal types under an
# alias, in a field, embedded, as a type argument, as a result, as the
# constraint of a type's and of a function's type parameter, as a term of a
# constraint and, one with no exported name, as a variable's; and a type of
# the required module, which holds an internal type of that module.
CANARY_API = f"""
func Kept() {{}}

func Use(required.T) {{}}

type Aliased = hidden.Aliased

type Holder struct {{
	hidden.Embedded
	Field hidden.Field
}}

type Box[T any] struct{{ Value T }}

func New(Box[hidden.Argument]) *hidden.Returned {{ return nil }}

type Set[T hidden.Bound] struct{{}}

func Zero[T hidden.Limit]() {{}}

type Number interface{{ ~int | hidden.Term }}

var Default = hidden.Open()
"""
# Two trees of one module. The second lacks a package, a function, a member
# of each internal type the first exports, one of them reached only through
# another's method, and the internal package of one more, and its two
# constraints ask a method more. All of that is the report. It also lacks a
# command, a function of an internal package, a field of an internal type
# nothing exports and a field of the required module's internal type, which
# are no part of it: the last is that module's API.
CANARY = {
    "old": {
        "canary.go": f"""package canary

import (
	"{CANARY_HIDDEN}"
	"{CANARY_MOVED}"
	"{CANARY_REQUIRED}"
)

func Removed() {{}}

type Moved = moved.Moved
{CANARY_API}""",
        **CANARY_REQUIRED_FILES,
        "required/internal/part/part.go": "package part\n\ntype Part struct{ X int }\n",
        "gone/gone.go": "package gone\n\nfunc F() {}\n",
        "cmd/tool/main.go": "package main\n\nfunc main() {}\n",
        "internal/moved/moved.go": "package moved\n\ntype Moved struct{ X int }\n",
        "internal/hidden/hidden.go": """package hidden

type Aliased struct{}

func (Aliased) M() {}

func (Aliased) Next() Reached { return Reached{} }

type Reached struct{ X int }

type Embedded struct{ X int }

type Field struct{ X int }

type Argument struct{ X int }

type Returned struct{ X int }

type Bound interface{ A() }

type Limit interface{ A() }

type Term struct{ X int }

type Unexported struct{ X int }

func F() {}

type handle struct{}

func (handle) Close() {}

func Open() handle { return handle{} }
""",
    },
    "new": {
        "canary.go": f"""package canary

import (
	"{CANARY_HIDDEN}"
	"{CANARY_REQUIRED}"
)

type Moved = hidden.Moved
{CANARY_API}""",
        **CANARY_REQUIRED_FILES,
        "required/internal/part/part.go": "package part\n\ntype Part struct{}\n",
        "internal/hidden/hidden.go": """package hidden

type Aliased struct{}

func (Aliased) Next() Reached { return Reached{} }

type Reached struct{}

type Embedded struct{}

type Field struct{}

type Argument struct{}

type Returned struct{}

type Bound interface {
	A()
	B()
}

type Limit interface {
	A()
	B()
}

type Term struct{}

type Unexported struct{}

type Moved struct{ X int }

type handle struct{}

func Open() handle { return handle{} }
""",
    },
}
CANARY_REPORT = [
    f"- package {CANARY_MODULE}/gone: removed",
    f"- {CANARY_MODULE}: Holder.X: removed",
    f"- {CANARY_MODULE}: Moved: changed from {CANARY_MOVED}.Moved to {CANARY_HIDDEN}.Moved",
    f"- {CANARY_MODULE}: Removed: removed",
    f"- {CANARY_HIDDEN}: Aliased.M: removed",
    f"- {CANARY_HIDDEN}: Argument.X: removed",
    f"- {CANARY_HIDDEN}: Bound.B: added",
    f"- {CANARY_HIDDEN}: Embedded.X: removed",
    f"- {CANARY_HIDDEN}: Field.X: removed",
    f"- {CANARY_HIDDEN}: Limit.B: added",
    f"- {CANARY_HIDDEN}: Reached.X: removed",
    f"- {CANARY_HIDDEN}: Returned.X: removed",
    f"- {CANARY_HIDDEN}: Term.X: removed",
    f"- {CANARY_HIDDEN}: handle.Close: removed",
    f"- {CANARY_MOVED}: Moved: removed",
]


class Failure(Exception):
    """The check could not compare."""


def published(manifest):
    """The directories of the modules an application can import, in the manifest's order."""
    return [directory for directory in manifest if "internal" not in PurePosixPath(directory).parts]


def module_path(go_mod):
    """The module path a go.mod declares."""
    match = re.search(r"^module\s+(\S+)", go_mod, re.M)
    if match is None:
        raise Failure("go.mod declares no module path")
    return match[1]


def majors(module):
    """The major versions a module path can carry: v0 and v1 without a suffix, vN with /vN."""
    match = SUFFIX.search(module)
    if match is None:
        return (0, 1)
    return (int(match[1]),)


def tag_prefix(directory):
    """What precedes the version in a module's release tags: its directory, and nothing at the root."""
    if directory == ".":
        return ""
    return directory + "/"


def last_release(tags, prefix, allowed):
    """The module's highest release among tags at one of the allowed majors, as (version, tag), or None."""
    releases = []
    for tag in tags:
        if not tag.startswith(prefix):
            continue
        match = VERSION.fullmatch(tag[len(prefix):])
        if match is None:
            continue
        version = tuple(int(part) for part in match.groups())
        if version[0] in allowed:
            releases.append((version, tag))
    if not releases:
        return None
    return max(releases)


def changes(report):
    """The incompatible changes in an apidiff -incompatible report, each without the mark its line begins with."""
    found = []
    for line in report.splitlines():
        if not line.strip():
            continue
        if not line.startswith(CHANGE):
            raise Failure(f"apidiff printed a line this check does not read: {line!r}")
        found.append(line[len(CHANGE):])
    return found


def importable(listing, module):
    """The packages of module an application can import, from go list's LISTING lines."""
    found = []
    for line in listing.splitlines():
        owner, name, path = line.split("\t")
        if owner != module or name == "main" or "internal" in path.split("/"):
            continue
        found.append(path)
    return found


def removed(before, after):
    """The packages of before that after lacks, in before's order."""
    kept = set(after)
    return [package for package in before if package not in kept]


def exported(listing):
    """The types ci_api_surface.go lists, by their package."""
    found = {}
    for line in listing.splitlines():
        package, name = line.split("\t")
        found.setdefault(package, set()).add(name)
    return found


def about(change, names):
    """Whether an apidiff change of a package is about one of the types named.

    A subject that begins with no name is kept: better a change reported
    that an application cannot reach than one it can that is not.
    """
    match = SUBJECT.match(change)
    return match is None or match[1] in names


def breaks(version, found):
    """Whether incompatible changes since a release at version break the policy."""
    return version[0] >= STABLE and bool(found)


def run(command, cwd):
    """A command's standard output; a Failure carrying its standard error when it fails or outlasts TIMEOUT."""
    text = " ".join(str(part) for part in command)
    try:
        result = subprocess.run(command, cwd=cwd, text=True, capture_output=True, check=False, timeout=TIMEOUT)
    except subprocess.TimeoutExpired as expired:
        raise Failure(f"{text} in {cwd}: no result after {TIMEOUT} s") from expired
    if result.returncode != 0:
        raise Failure(f"{text} in {cwd}: exit {result.returncode}\n{result.stderr}")
    return result.stdout


def packages(tree, module):
    """The packages of module an application can import, as the module's tree at tree builds them."""
    listing = run(["go", "list", "-f", LISTING, "./..."], tree)
    return importable(listing, module)


def differences(tool, export, old, new, package, *flags):
    """apidiff's incompatible changes of one package from the tree at old to the tree at new."""
    run(["go", "run", tool, *flags, "-w", str(export), package], old)
    report = run(["go", "run", tool, *flags, "-incompatible", str(export), package], new)
    return changes(report)


def has(tree, package):
    """Whether the tree at tree has the package."""
    listing = run(["go", "list", "-e", "-f", "{{if not .Error}}{{.ImportPath}}{{end}}", package], tree)
    return listing.strip() == package


def compare(tool, export, old, new, module):
    """The incompatible changes of module from its tree at old to its tree at new, each named by its package."""
    before = packages(old, module)
    gone = removed(before, packages(new, module))
    kept = [package for package in before if package not in gone]
    found = [f"{CHANGE}package {package}: removed" for package in gone]
    for package in kept:
        differing = differences(tool, export, old, new, package)
        found.extend(f"{CHANGE}{package}: {change}" for change in differing)
    listing = run(["go", "run", str(SURFACE), *kept], old)
    for package, names in sorted(exported(listing).items()):
        if not has(new, package):
            found.extend(f"{CHANGE}{package}: {name}: removed" for name in sorted(names))
            continue
        differing = differences(tool, export, old, new, package, "-allow-internal")
        found.extend(f"{CHANGE}{package}: {change}" for change in differing if about(change, names))
    return found


def canary(tool, scratch):
    """Fail unless comparing CANARY's two trees finds what the second lacks, and nothing else."""
    for name, files in CANARY.items():
        tree = scratch / "canary" / name
        for path, source in {"go.mod": CANARY_GO_MOD, **files}.items():
            file = tree / path
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_text(source)
    found = compare(tool, scratch / "canary.api", scratch / "canary/old", scratch / "canary/new", CANARY_MODULE)
    if found != CANARY_REPORT:
        lines = "\n".join(["found:", *found, "expected:", *CANARY_REPORT])
        raise Failure(f"comparing CANARY's two trees did not find what the second lacks: this check no longer reads "
                      f"its tools' output\n{lines}")


def release_tags(root):
    """The release tags reachable from HEAD, which a clone without its history cannot list."""
    if run(["git", "rev-parse", "--is-shallow-repository"], root).strip() == "true":
        raise Failure("the checkout is shallow, so the release tags cannot be read: fetch the history and the tags "
                      "(fetch-depth: 0)")
    tags = run(["git", "tag", "--merged", "HEAD"], root).split()
    return [tag for tag in tags if VERSION.fullmatch(tag.rpartition("/")[2])]


def release_tree(root, tag, scratch, trees):
    """The repository as tag released it, extracted once per commit: the modules release together, at one commit."""
    commit = run(["git", "rev-parse", "--verify", f"{tag}^{{commit}}"], root).strip()
    if commit not in trees:
        tree = scratch / commit
        tree.mkdir()
        archive = scratch / f"{commit}.tar"
        run(["git", "archive", "--output", str(archive), commit], root)
        run(["tar", "-x", "-f", str(archive), "-C", str(tree)], root)
        archive.unlink()
        trees[commit] = tree
    return trees[commit]


def check(root, scratch, incompatible, out):
    """Compare every published module with its last release, and return the modules that break the policy.

    incompatible(old, new, module) is the incompatible changes of module from
    the tree at old to the tree at new. scratch holds the releases' trees.
    """
    manifest = json.loads((root / MANIFEST).read_text())
    tags = release_tags(root)
    if not tags and any(version != UNRELEASED for version in manifest.values()):
        raise Failure(f"no release tag is reachable from HEAD, though {MANIFEST} records releases: fetch the tags")
    broken = []
    trees = {}
    for directory in published(manifest):
        go_mod = root / directory / "go.mod"
        if not go_mod.is_file():
            raise Failure(f"{MANIFEST} lists {directory}, which holds no go.mod: this check compares Go modules")
        module = module_path(go_mod.read_text())
        allowed = majors(module)
        release = last_release(tags, tag_prefix(directory), allowed)
        if release is None:
            print(f"{module}: no release at v{' or v'.join(str(major) for major in allowed)} to compare with", file=out)
            continue
        version, tag = release
        recorded = manifest[directory]
        if recorded != ".".join(str(part) for part in version):
            # A clone whose tags are stale compares with an older release
            # than the last, and reads the same as the release's own change.
            print(f"{module}: {MANIFEST} records v{recorded} and the newest release tag here is {tag}: fetch the "
                  f"tags, unless v{recorded} is the release this change makes", file=out)
        old = release_tree(root, tag, scratch, trees) / directory
        found = incompatible(old, root / directory, module)
        if not found:
            print(f"{module}: compatible with {tag}", file=out)
            continue
        count = f"{len(found)} incompatible change{'s' if len(found) != 1 else ''} since {tag}"
        if breaks(version, found):
            broken.append(module)
            print(f"{module}: {count}. A module at v{STABLE} or above keeps its API within its major version "
                  "(docs/internals/releases.md, Compatibility): restore it, or release the change as a new major version at a "
                  "/vN module path.", file=out)
        else:
            print(f"{module}: {count}, which v0 allows", file=out)
        for line in found:
            print(f"  {line}", file=out)
    return broken


def main():
    root = Path(__file__).resolve().parents[1]
    tool = os.environ.get("APIDIFF")
    if not tool:
        print("api-check: APIDIFF names no apidiff to run: make api-check sets it from the Makefile's pin",
              file=sys.stderr)
        return 2
    try:
        with tempfile.TemporaryDirectory() as directory:
            scratch = Path(directory)
            canary(tool, scratch)

            def incompatible(old, new, module):
                return compare(tool, scratch / "release.api", old, new, module)

            broken = check(root, scratch, incompatible, sys.stdout)
    except Failure as failure:
        print(f"api-check: {failure}", file=sys.stderr)
        return 2
    if broken:
        print(f"api-check: {len(broken)} of the modules above break their release's API", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
