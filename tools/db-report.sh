#!/usr/bin/env bash
# Print what is known of a CockroachDB container tools/db-up.sh started, to
# stderr: whether it runs and how it ended, and the end of its output and of
# each of the node's log files. make quarry-cockroach-report runs it, and CI
# does when a job that used the server fails, before the container and its
# logs are removed.
#
#   tools/db-report.sh NAME [LINES]
#
# At most LINES lines (40) of each log are printed. A container that stopped
# is read as one that runs is. A missing one is reported, and is no error.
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

echo "--- $name output"
docker logs --tail "$lines" "$name" 2>&1

# The node writes its log, its memory statistics and a crash's stack to
# files, which a stopped container still holds.
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
if ! docker cp "$name:/cockroach/cockroach-data/logs" "$scratch/logs" >/dev/null; then
	echo "$name: no log files"
	exit 0
fi
# Each log's name without a host and a time is a link to its latest file.
for log in "$scratch"/logs/*.log; do
	[ -L "$log" ] && [ -s "$log" ] || continue
	echo "--- $name $(basename "$log")"
	tail -n "$lines" "$log"
done
