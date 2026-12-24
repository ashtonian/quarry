#!/usr/bin/env python3
"""Hold every compile and link of quarry's packages and tests to a peak of memory.

The compiler writes a generic function once for each shape of type a package
instantiates it with, and a method of a generic type twice, so what a compile
takes grows with the row types a package declares quarry's resources for:
about 330 functions and over 20 MiB each. A package declaring a few hundred
takes several GiB, which a runner building several packages at once does not
have.

This builds the test binary of every package the patterns name, each package
compiled afresh (go's -a, which no build cache answers), and runs every tool
the go command starts under this file as its -toolexec, which records the
tool's peak resident memory. It reports the largest and fails when one
exceeds the limit: a package whose compile does is to be split into
several, as internal/corpus is, and so are the tests whose binary's link
does, so that each binary links a part of the packages they import.

usage:
  ci_compile_memory.py --limit-mib N --tags TAGS PATTERN...
  ci_compile_memory.py --record LOG TOOL ARGUMENT...

It exits 1 when a tool exceeded the limit and 2 when it could not measure.
"""
import argparse
import os
from pathlib import Path
import resource
import shlex
import subprocess
import sys
import tempfile

# The option this file takes as the go command's -toolexec.
RECORD = "--record"
# Seconds the build may take: every package of the workspace and of the
# standard library, compiled once.
TIMEOUT = 1800
MIB = 1 << 20
# How many of the largest tools the report lists.
LISTED = 10
# What the go command asks a tool for to identify it, which runs no build.
IDENTIFY = ["-V=full"]
# The tool whose absence from the log means the build compiled nothing.
COMPILE = "compile"


class Failure(Exception):
    """The check could not measure."""


def resident_bytes(maxrss, platform):
    """getrusage's peak resident set size in bytes: Darwin reports bytes, Linux kilobytes."""
    if platform == "darwin":
        return maxrss
    return maxrss * 1024


def subject(arguments):
    """What a tool run builds: the package a compile names, or the file a link writes."""
    for flag in ("-p", "-o"):
        if flag not in arguments:
            continue
        at = arguments.index(flag) + 1
        if at < len(arguments):
            return Path(arguments[at]).name if flag == "-o" else arguments[at]
    return ""


def record(log, tool, arguments):
    """Run tool as the go command would, append its peak to log and return its status."""
    status = subprocess.call([tool, *arguments])
    if arguments != IDENTIFY:
        peak = resident_bytes(resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss, sys.platform)
        line = f"{peak}\t{Path(tool).name}\t{subject(arguments)}\n"
        # One write to a file opened for appending: the go command runs tools
        # side by side, and their lines must not interleave.
        descriptor = os.open(log, os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o644)
        try:
            os.write(descriptor, line.encode())
        finally:
            os.close(descriptor)
    if status < 0:
        # Ended by a signal, which an exit status reports as 128 more.
        return 128 - status
    return status


def peaks(log):
    """The tool runs a log records, the largest first: (bytes, tool, subject)."""
    found = []
    for line in log.splitlines():
        fields = line.split("\t")
        if len(fields) != 3 or not fields[0].isdigit():
            raise Failure(f"the log holds a line this does not read: {line!r}")
        found.append((int(fields[0]), fields[1], fields[2]))
    if not any(tool == COMPILE for _, tool, _ in found):
        raise Failure("the build compiled nothing under the wrapper, so there is nothing to hold")
    return sorted(found, reverse=True)


def over(found, limit):
    """The tool runs whose peak exceeds limit bytes."""
    return [run for run in found if run[0] > limit]


def described(run):
    peak, tool, built = run
    return f"{peak // MIB:6d} MiB  {tool} {built}".rstrip()


def build(root, tags, patterns, log):
    """Build the patterns' test binaries afresh under the wrapper, which appends to log."""
    wrapper = shlex.join([sys.executable, "-B", str(Path(__file__).resolve()), RECORD, str(log)])
    command = ["go", "test", "-a", "-c", "-o", os.devnull, f"-tags={tags}", f"-toolexec={wrapper}", *patterns]
    # Nothing is read from a cache, and what is compiled is what any build of
    # the same source writes, so a remote cache is sent none of it.
    env = {name: value for name, value in os.environ.items() if name != "GOCACHEPROG"}
    try:
        built = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=TIMEOUT, check=False)
    except subprocess.TimeoutExpired as expired:
        raise Failure(f"the build took over {TIMEOUT} s") from expired
    if built.returncode != 0:
        raise Failure(f"the build failed with status {built.returncode}:\n{built.stdout}{built.stderr}")


def check(found, limit, out):
    """Report the largest tool runs to out and return those over limit bytes."""
    print(f"compile-memory: {len(found)} tool runs; the largest, each held to {limit // MIB} MiB:", file=out)
    for run in found[:LISTED]:
        print(described(run), file=out)
    return over(found, limit)


def main():
    if sys.argv[1:2] == [RECORD]:
        if len(sys.argv) < 4:
            print(f"compile-memory: {RECORD} takes a log and a tool", file=sys.stderr)
            return 2
        return record(sys.argv[2], sys.argv[3], sys.argv[4:])
    parser = argparse.ArgumentParser(description="Hold every compile and link to a peak of memory.")
    parser.add_argument("--limit-mib", type=int, required=True, help="the most resident memory a tool may take")
    parser.add_argument("--tags", required=True, help="the build tags, as go's -tags takes them")
    parser.add_argument("patterns", nargs="+", help="the packages whose test binaries are built")
    options = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    try:
        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / "tools.log"
            log.touch()
            build(root, options.tags, options.patterns, log)
            found = peaks(log.read_text())
    except Failure as failure:
        print(f"compile-memory: {failure}", file=sys.stderr)
        return 2
    exceeding = check(found, options.limit_mib * MIB, sys.stdout)
    if exceeding:
        print(f"compile-memory: {len(exceeding)} over {options.limit_mib} MiB; CONTRIBUTING.md, Compile memory, "
              "says what to split:", file=sys.stderr)
        for run in exceeding:
            print(described(run), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
