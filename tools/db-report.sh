#!/usr/bin/env bash
# Print what is known of a CockroachDB container tools/db-up.sh started, to
# stderr: whether it runs and how it ended, the lines of its log that name a
# fatal error, and the log's end. make quarry-cockroach-report runs it, and
# CI does when a job that used the server fails, before the container and its
# log are removed.
#
#   tools/db-report.sh NAME [LINES]
#
# At most 5 fatal lines are printed, and LINES (40) of the end. A container
# that stopped is read as one that runs is. A missing one is reported, and is
# no error.
set -euo pipefail

name=${1:?usage: tools/db-report.sh NAME [LINES]}
lines=${2:-40}
exec >&2

if ! docker container inspect "$name" >/dev/null 2>&1; then
	echo "$name: no such container"
	exit 0
fi

echo "--- $name state"
docker container inspect --format 'status={{.State.Status}} exit={{.State.ExitCode}} oom-killed={{.State.OOMKilled}} memory-limit={{.HostConfig.Memory}} started={{.State.StartedAt}} finished={{.State.FinishedAt}} error={{.State.Error}}' "$name"

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
docker logs "$name" >"$scratch/log" 2>&1

# A node that ends itself writes why, then every goroutine's stack, so the
# reason is hundreds of lines above the end. Its log starts a fatal entry with
# F and the date, and each line that continues one with a + or a ! besides.
echo "--- $name fatal errors"
grep -E '^(F[0-9]{6} |panic: |fatal error: )' "$scratch/log" | grep -vE '^F[^]]*\] [0-9]+ [+!]' | head -n 5 || true

echo "--- $name log, its last $lines lines"
tail -n "$lines" "$scratch/log"
