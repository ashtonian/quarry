#!/usr/bin/env python3
"""Name the newest pre-release of Go's next release, for go-next.yml.

go.dev lists every Go release, each marked stable or not. The candidate is the
newest one that is not stable and belongs to a later Go 1.N than the newest
stable release: go1.28rc1 while go1.27.5 is the newest release, and none from
the day go1.28 is out until go1.29's first. It is written as go.dev names it,
which the Go setup action installs as it is.
"""
import json
import os
import re
import sys
import time
import urllib.request

# Every release: the default listing holds the stable ones alone.
RELEASES = "https://go.dev/dl/?mode=json&include=all"
VERSION = re.compile(r"^go(\d+)\.(\d+)(?:\.(\d+)|(beta|rc)(\d+))?$")
# A release's betas come before its candidates.
PRE_RELEASES = {"beta": 0, "rc": 1}
ATTEMPTS = 3
TIMEOUT_SECONDS = 30
RETRY_SECONDS = 10


def candidate(releases):
    """The newest pre-release of a Go 1.N later than the newest stable
    release's, as go.dev names it, or "" when there is none. A name that is
    not a Go release's, which go.dev's oldest entries hold, is passed over."""
    stable = []
    pre_releases = []
    for release in releases:
        match = VERSION.match(release["version"])
        if match is None:
            continue
        line = (int(match[1]), int(match[2]))
        if release["stable"]:
            stable.append(line)
        elif match[4]:
            pre_releases.append((line, PRE_RELEASES[match[4]], int(match[5]), release["version"]))
    if not stable:
        raise ValueError("the release list names no stable Go release")
    newest = max(stable)
    later = [pre_release for pre_release in pre_releases if pre_release[0] > newest]
    if not later:
        return ""
    return max(later)[3]


def fetched(url):
    """What url answers one request with, decoded."""
    with urllib.request.urlopen(url, timeout=TIMEOUT_SECONDS) as response:
        return json.load(response)


def listed(fetch=fetched, wait=time.sleep):
    """go.dev's release list. A request that fails is made again, ATTEMPTS in
    all; the last one's failure is the caller's."""
    for _ in range(ATTEMPTS - 1):
        try:
            return fetch(RELEASES)
        except (OSError, ValueError) as error:
            print(f"reading {RELEASES}: {error}; trying again", file=sys.stderr)
            wait(RETRY_SECONDS)
    return fetch(RELEASES)


def main():
    version = candidate(listed())
    message = "Go's next release candidate: " + (version or "none, so nothing runs")
    print(message)
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        output.write(f"version={version}\n")
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a") as output:
            output.write(message + "\n")


if __name__ == "__main__":
    main()
