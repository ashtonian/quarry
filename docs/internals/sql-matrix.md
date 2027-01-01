# The SQL test matrix

Which servers the tests run on, how to start them locally, the variables that point the tests at them, and what to do when a server does not start. For anyone running the integration tests.

## What the matrix covers

CI runs all of it ([continuous integration](ci.md)):

- **Unit tests.** Every one under the race detector with `make test-quarry-race-all`; the ones tagged `concurrency` with `make test-quarry-race`.
- **SQLite and PostgreSQL integration**, under the race detector: SQLite beside PostgreSQL 19 with PostGIS 3.7, with PgBouncer in transaction and in statement pool mode in front of the server.
- **CockroachDB.** The CockroachDB provider's integration tests and corpus on a single node, also under the race detector.
- **Cross-server tests** of the pgx providers.
- **Both examples** on every server.
- **The TypeScript SDK's shared corpora.** The SDK release check installs its tarball in a fresh consumer and checks public declarations, runtime subpaths and self-contained JavaScript sourcemaps. The SDK package version follows quarry's.
- **Benchmarks.** `tools/bench-quarry.sh` records the benchmark text, CPU profile and allocation profile of every quarry package with benchmarks ([verification](verification.md)).

`make quarry-release-check` verifies a candidate archive independently of the workspace, and clears the DSN variables and both requirements below. Publication additionally requires clean public-proxy installation of the immutable release.

## PostgreSQL and PgBouncer

```bash
eval "$(make -s quarry-postgres-up)"
make test-quarry-integration
make quarry-postgres-down
```

- **`quarry-postgres-up`** starts PostGIS 3.7 on PostgreSQL 19 in Docker and two PgBouncer servers in front of it, one in transaction and one in statement pool mode. It waits until each accepts connections.
- **It exports** `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN`, pointing at the server, and `QUARRY_PGBOUNCER_TRANSACTION_DSN` and `QUARRY_PGBOUNCER_STATEMENT_DSN`, pointing at the PgBouncers.
- **`quarry-postgres-down`** removes all three and their network.
- **An existing server:** set the variables yourself. A PgBouncer must pool that same server and serve every database on it under its own name (a `*` entry in `[databases]`).

### How a case is isolated

Each case gets a fresh schema, first on the search path of every connection it opens. A PgBouncer case gets a fresh database instead, so its isolation does not rest on the pooler tracking `search_path`.

### Skipping and requiring

- **A requested server that is unavailable fails.**
- **An unrequested PostgreSQL case skips**, unless `QUARRY_REQUIRE_PG=1`. A run that must cover PostgreSQL sets it, as CI's jobs do, so that a missing variable fails rather than skipping its PostgreSQL coverage.
- **An unrequested PgBouncer case skips**, unless `QUARRY_REQUIRE_PGBOUNCER=1`.

### PostgreSQL variables

| Variable | Default | Description |
|---|---|---|
| `QUARRY_POSTGRES_DSN` | unset | The PostgreSQL server the integration tests run against, in either form pgx reads: a URL (`postgres://quarry:quarry@127.0.0.1:55432/quarry?sslmode=disable`) or keyword/value pairs (`host=127.0.0.1 port=55432 user=quarry password=quarry dbname=quarry sslmode=disable`). Unset, its tests skip |
| `QUARRY_POSTGIS_DSN` | unset | The PostGIS server of the geo tests, in either form; the fixture enables the extension in its `public` schema |
| `QUARRY_REQUIRE_PG` | unset | `1` fails a test whose server's variable is unset instead of skipping it |
| `QUARRY_PGBOUNCER_TRANSACTION_DSN` | unset | A PgBouncer in `pool_mode = transaction` in front of `QUARRY_POSTGRES_DSN`'s server, in either form; the test replaces its database with the one it creates. Unset, its tests skip |
| `QUARRY_PGBOUNCER_STATEMENT_DSN` | unset | The same in `pool_mode = statement` |
| `QUARRY_REQUIRE_PGBOUNCER` | unset | `1` fails a PgBouncer test whose variable is unset instead of skipping it |
| `QUARRY_TEST_TIMEOUT` | `30s` | A Go duration bounding the fixture's statements, connecting included, and each `quarrypgx` PostgreSQL test; raise it on a contended host |
| `QUARRY_PG_IMAGE` | `postgis/postgis:19-3.7@sha256:be72…` | Make variable: the image `quarry-postgres-up` runs, pinned by digest, as `linux/amd64`; postgis/postgis publishes no arm64 image, so arm64 hosts emulate it |
| `QUARRY_PG_NAME` | `quarry-postgres` | Make variable: the container's name, which `quarry-postgres-down` removes |
| `QUARRY_PG_PORT` | `55432` | Make variable: the server's port on 127.0.0.1 |
| `QUARRY_PG_READY_SECONDS` | `180` | Make variable: how many seconds from a container's start `quarry-postgres-up` waits for its server to accept connections, the PostgreSQL server's and each PgBouncer's. A server that stops before then, or is not ready by then, fails the target |
| `QUARRY_PGBOUNCER_IMAGE` | `edoburu/pgbouncer:v1.26.2-p0@sha256:001ba8507c02529935f25116d7ca678b95a1112c7b1d8b682f6d986b8c76f28c` | Make variable: the PgBouncer image, pinned by digest (PgBouncer 1.26.2); multi-arch |
| `QUARRY_PGBOUNCER_TRANSACTION_PORT` | `56432` | Make variable: the transaction-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-transaction` |
| `QUARRY_PGBOUNCER_STATEMENT_PORT` | `56433` | Make variable: the statement-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-statement` |

### How the servers start

`quarry-postgres-up` runs [`tools/db-up.sh`](../../tools/db-up.sh), as `quarry-cockroach-up` does without PgBouncer.

- **Output.** It writes the exports alone to stdout and everything else to stderr.
- **The PgBouncers** reach the server over the docker network `<QUARRY_PG_NAME>-net`, as `DB_HOST=<QUARRY_PG_NAME>` with SCRAM authentication. A PgBouncer is ready once a query through it reaches the server.
- **On a failure** it prints the logs of the containers it created and removes them, so a rerun starts cleanly. It removes only a container it created.
- **Tests.** `tools/test_ci_db_up.py` holds that behaviour against a fake docker (`make test-ci`).

### When a PostgreSQL server does not start

- **`<name>: stopped while starting: exited (exit code N)`**, then the log: the server exited, and the log says why. Correct the cause and rerun.
- **`<name>: not ready after Ns`**, then the log: the server was still starting. An arm64 host emulates the image and starts it slower, more so under load: raise `QUARRY_PG_READY_SECONDS`.
- **`Conflict. The container name "/quarry-postgres" is already in use`**, then `<name>: docker run failed`: a server of that name is up, perhaps one other work shares, and the target leaves it running. Use it (with its exports), or choose another `QUARRY_PG_NAME` and `QUARRY_PG_PORT`; `make quarry-postgres-down` removes it. A server an earlier `quarry-postgres-up` started without PgBouncer is the same case: remove it and rerun for the PgBouncers.
- **`<name>-pgbouncer-<mode>: not ready after Ns`**, then its log: no query reached the server through it. `DNS lookup failed` in the log means the server container is not on `<QUARRY_PG_NAME>-net` (`docker network inspect <QUARRY_PG_NAME>-net`); `server login failed` means the server refused the user the target passes. Run `make quarry-postgres-down` and rerun.
- **`port is already allocated`**, then `<name>: docker run failed`: another process holds `QUARRY_PG_PORT`; choose another.

## CockroachDB

```bash
eval "$(make -s quarry-cockroach-up)"
make test-quarry-cockroach
make quarry-cockroach-down
```

- **`quarry-cockroach-up`** starts a single insecure CockroachDB node in Docker, waits until it serves SQL, creates the `quarry` database, and exports `QUARRY_COCKROACH_DSN` pointing at it.
- **`test-quarry-cockroach`** runs the CockroachDB provider's integration tests and the corpus on CockroachDB. Each case gets a fresh schema, as on PostgreSQL.
- **`quarry-cockroach-report`** prints whether the node runs or how it ended, with its exit status, whether the kernel killed it for memory, the fatal error its log names and the end of that log. CI runs it when a job that uses the node fails. When tests fail with `unexpected EOF` or `connection reset by peer`, run it before `quarry-cockroach-down`, which removes the log.
- **An unrequested CockroachDB case skips**, unless `QUARRY_REQUIRE_COCKROACH=1`.
- **Nothing on disk.** The node's data is in memory and its log is the container's output (`docker logs`), capped at two files of 64 MB. CockroachDB ends itself when a write to its store or to a log file hangs for 20 seconds (`disk stall detected`), so on disk it would not outlive a stall of the host's. Its data is gone once it stops.
- **Memory.** The container's memory is bounded, at most 40% of it the node's data and a quarter its SQL memory, so it fits a host whose Docker VM others share. The whole suite takes about 2.5 GiB.
- **No diagnostics.** The node starts with `COCKROACH_SKIP_ENABLING_DIAGNOSTIC_REPORTING=true`, so it sends no usage reports or update checks, and makes no cloud metadata requests (to `169.254.169.254`, `instance-data.ec2.internal` and `metadata.google.internal`) to fill them in. Without it, a host whose network blocks link-local metadata logs a dropped connection for each such request as the node starts. Its `diagnostics.reporting.enabled` setting reads `false`.

### CockroachDB variables

| Variable | Default | Description |
|---|---|---|
| `QUARRY_COCKROACH_DSN` | unset | The CockroachDB server of `quarrycrdb`'s integration tests, in either form pgx reads: a URL (`postgresql://root@127.0.0.1:56257/quarry?sslmode=disable`) or keyword/value pairs. Unset, its tests skip |
| `QUARRY_REQUIRE_COCKROACH` | unset | `1` fails a CockroachDB test when `QUARRY_COCKROACH_DSN` is unset instead of skipping it |
| `QUARRY_CRDB_IMAGE` | `cockroachdb/cockroach:v26.4.3@sha256:e65e…` | Make variable: the image `quarry-cockroach-up` runs, pinned by the digest of its amd64 and arm64 index |
| `QUARRY_CRDB_NAME` | `quarry-cockroach` | Make variable: the container's name, which `quarry-cockroach-down` removes |
| `QUARRY_CRDB_PORT` | `56257` | Make variable: the node's SQL port on 127.0.0.1 |
| `QUARRY_CRDB_MEMORY` | `4g` | Make variable: the container's memory limit (docker's `--memory`), at least `1600m` |
| `QUARRY_CRDB_READY_SECONDS` | `120` | Make variable: how many seconds from the container's start `quarry-cockroach-up` waits for the node to serve SQL and hold the database |
| `QUARRY_CRDB_GC_TTL_SECONDS` | `600` | Make variable: retention in seconds (integer, 1–2147483647) for dropped data and descriptors on the node: the default range's, which the test database and the databases the tests create take; applied before the server is reported ready |

### When the CockroachDB node fails

- **`<name>: stopped while starting: exited (exit code 137)`**: the container ran out of memory; raise `QUARRY_CRDB_MEMORY`.
- **`conn closed`, then `connection reset by peer` on every later test, partway through the CockroachDB run**: the node stopped. Run `make quarry-cockroach-report` before removing it. With `oom-killed=true` the kernel killed it at its memory bound: raise `QUARRY_CRDB_MEMORY`. Otherwise the fatal error it prints is the cause.
- **`<name>: not ready after Ns`**, then the log: the node was still starting, or `CREATE DATABASE` failed; the log says which. Raise `QUARRY_CRDB_READY_SECONDS` on a loaded host.
- **A name or port already in use** fails as for PostgreSQL above; choose another `QUARRY_CRDB_NAME` or `QUARRY_CRDB_PORT`.
- **`create schema` or `create database` fails with SQLSTATE `53400`**: the node has reached its cap of about 20,000 descriptors. Dropped schemas and tables hold theirs until garbage collection, and one run of quarrycrdb's tests leaves about 2,400.
  - `quarry-cockroach-up` sets `gc.ttlseconds=600` on the default range, which the test database and every database the tests create take, so descriptors become eligible after ten minutes instead of the four-hour default.
  - On a server started before that setting was applied, run `ALTER RANGE default CONFIGURE ZONE USING gc.ttlseconds = 600`.
  - If the cap is already reached, restart the disposable test container.
  - To retain older follower-read snapshots, raise `QUARRY_CRDB_GC_TTL_SECONDS` before starting it.

## Both servers: the examples and the cross-server tests

With both servers up and `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1` set:

- **`make quarry-example-check`** runs the server example's README walkthrough on all three providers and the sqlc example's tests on SQLite and PostgreSQL.
- **`make test-quarry-cross-server`** runs the tests the single-server suites skip.
