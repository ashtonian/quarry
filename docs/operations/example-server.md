# Operate the example server

What the [example server](../../examples/server/README.md) does when something fails, what it logs, how it shuts down and what it measures. For whoever runs it, and as the model for a service of your own.

Its settings are in [the README's configuration](../../examples/server/README.md#configuration).

## Troubleshooting

JSON logs report startup at any level, request and response failures at WARN and ERROR, and, at `info`, the database opened, every request and the shutdown. To follow one request, filter the entries by its `request_id`, the `X-Request-ID` of its answer; to follow one tenant or user, by `tenant` or `user_id`.

What to check:

- Every `/api` request answering 401 with the server's own tokens: check that the server started with `auth.signing_key` set (the `auth.signing_key is unset` WARN), then that the token was minted with the same key and has not expired; the `request not authenticated` DEBUG entry says which.
- `request deadline exceeded` (WARN) means a request's queries outlived `--request-timeout`:
  - Match the response's `X-Request-ID` to `request_id` in the warning and the `request` log. The warning's `path` omits the query. At `debug`, `query_params` lists names only. Use the caller's request to reproduce the filter and sort with safe sample values. Check the query plan against the indexes before raising the timeout.
  - A request waiting for a connection spends its deadline too, so check the pool's saturation ([Metrics](#metrics)).
  - On PostgreSQL and CockroachDB, check the `acquire` stage of `quarry_example_stage_duration_seconds` and `quarry_example_pgxpool_canceled_acquires_total`. If the acquired connections sit at `quarry_example_pgxpool_max_connections`, raise `db.postgres.max_conns` or `db.cockroachdb.max_conns` (`reader.max_conns` for `pool="reader"`) or look in the same histogram for the stages holding connections.
  - On SQLite, check `go_sql_wait_duration_seconds_total` and the `begin` stage. If the wait grows, keep writes short or open a reader (`db.sqlite.reader_max_open_conns`) on a file in WAL mode.
- `request failed` (ERROR) is a server fault: its `error` names the table and the statement (`quarry: products: page: …`).
- `transaction aborted to keep transactions serializable` (WARN, answered `503` E2128 with `Retry-After`; the entry has `client_left` when no client was there to read it) is a write the database aborted on every attempt it was given, nothing kept:
  - On CockroachDB all `db.cockroachdb.max_attempts`, which points at hot rows or long transactions writing the same keys.
  - On PostgreSQL `db.postgres.max_attempts`, 1 by default, so look for another writer locking the same rows out of key order, or sessions at `REPEATABLE READ` or `SERIALIZABLE`, and raise it there.
- `commit outcome unknown` (ERROR, `500` E2129) is a `COMMIT` that went unanswered: the write may have been applied, so the client reads before sending it again.
  - It is logged, and answered E2129, even when the request's deadline passed while the `COMMIT` settled, which it does for up to the provider's `settle_timeout`.
  - When the client had already left, the entry has `client_left` and no one read the answer, so the client cannot know whether its write was kept: check the row before acting on a retry from it.
- `server exited` (ERROR) at startup with `environment variables no field of main.serverSettings reads: QUARRY_SERVER_…` is a `QUARRY_SERVER_` variable that names no setting: the error suggests the nearest one, so correct the name or unset the variable. A key of the settings file that names no setting fails the start with `keys no field of main.serverSettings decodes: …`.
- `database not ready` (WARN) is `GET /readyz` failing its ping: check that the database is up and reachable at the provider's DSN (`db.sqlite.dsn`, `db.postgres.dsn`, `db.cockroachdb.dsn`), then the pool's connections.
- `serving metrics` (ERROR) is a collector that failed during a scrape: its metrics are missing from it, and its `error` names it.
- A scrape of `--metrics-addr` that is refused means the endpoint listens on loopback by default: set it to an address the scraper reaches, and keep it off the network the API is published on, since it needs no token.

HTTP and database deadlines bound active work.

## Failure modes

### Startup failures

- Startup fails on:
  - Invalid settings.
  - An API or metrics address already in use, before either listens.
  - A database setting the chosen provider refuses (`quarrysql: <setting>: …`, `quarrypgx: <setting>: …`, `quarrycrdb: <setting>: …`, never quoting the DSN).
  - An `auth.signing_key` that is not hex of at least 32 bytes.
  - A database that does not answer.
  - A SQLite older than 3.47.0.
  - A PostgreSQL database without `pg_c_utf8`: one not encoded UTF8, or on a server older than the provider runs on.
  - A CockroachDB older than the provider supports.
  - Resources the PostgreSQL or CockroachDB catalog contradicts (`*quarryerr.EnumMismatchError`).
  - A table without a column a resource names (`quarry.ErrColumnNotFound`, such as a `products` table from before `version` and `deleted_at`).
  - A catalog read that times out or is denied ([the catalog check](catalog-check.md)).

### Rejected requests

- Without `auth.signing_key` the server starts, logs a WARN, and refuses every `/api` request.
- A request without a bearer token, or with one that does not verify or has expired, is 401 `E4010` with a `WWW-Authenticate: Bearer` challenge.
- Invalid requests return quarry E-codes.
- A create, replace or patch writing a path its role may not is 422 `E2084`.
- A create body that leaves out a required member is 422 `E2090`, and one naming a member quarry writes (`version`, `created_at`, `deleted_at`) 422 `E2091`.
- A create of a key another product holds is 409 `E2093`, and one naming a supplier its tenant does not have 409 `E2099`, refused by the foreign key on SQLite, PostgreSQL and CockroachDB.
- A replace that names another supplier, or another value of a member quarry writes, is 409 `E2092`.
- A write whose `If-Match` names a state the product has left is 412 `E2094`, with nothing written.
- A get, replace, patch, delete or restore of a missing product, another tenant's included, or of a key its columns cannot hold, is 404 `E2101`. A batch's missing keys, and those its column cannot hold, are its `failed` items, each `E2101`.
- A batch patch or delete that names no `id[]` key, or a write given a query parameter its route does not read, is 422 `E2067`.
- A batch create of more than 100 rows is 422 `E2096`, and a batch patch or delete of more than 100 keys 422 `E2098`.

### Server-side failures

- A failure no request is to blame for is answered by the binding with quarry's code ([failures](http-binding.md#failures-no-route-answers)) and logged by the example's reporter (`report`):
  - A request body the client did not finish sending is 400 `E2125`, logged at WARN.
  - A request that outlives `--request-timeout` is 504 `E2127`, logged at WARN.
  - A request whose client left is 499 `E2126`, which no client reads, logged at DEBUG.
  - A request whose transaction the database aborted to keep transactions serializable (`quarry.ErrSerialization`: PostgreSQL's `40001` or deadlock `40P01`, or CockroachDB's `40001` once its retries are spent) is 503 `E2128` with `Retry-After: 1`, logged at WARN: nothing was kept, and it may be sent again.
  - A write whose COMMIT went unanswered (`quarry.ErrCommitUnknown`) is 500 `E2129`, logged at ERROR: it may have been applied, so read before sending it again.
  - Any other database failure is 500 `E2130`, logged at ERROR.
- A database that stops answering makes `GET /readyz` 503 `E5003`, logged at WARN.
- Response failures are observed by the handler.
- An expired shutdown grace forces connections closed.

## Logging and shutdown

The process writes JSON logs to stderr. Its first entry, `starting`, is written at any level: the service, its version, the effective log level and the settings, with secrets redacted (`db.sqlite.dsn`, `db.postgres.dsn` and `db.cockroachdb.dsn`, which may hold a password, and `auth.signing_key`). At the default level, `warn`, a healthy process writes nothing else. Each level below adds detail:

| Level | Adds |
|---|---|
| `warn` | `auth.signing_key is unset: every /api request is refused`, at startup when the key is unset |
| `info` | `database opened` with the `provider`, `listening` for each endpoint, `api` then `metrics` (its `endpoint`), with the address bound, one `request` entry per answered request, `shutting down` and `stopped` |
| `debug` | On each `request` entry: `request_bytes`, `response_bytes`, `client_addr` and the `query_params` names; `request not authenticated` with why (`no bearer token`, `invalid bearer token: signature`, `expired bearer token`, …); a cancelled request's `request cancelled` |
| `trace` | On each `request` entry: the request and response bodies, each capped at 4 KiB with a `…_truncated` flag; the `request` entries of schema discovery (`GET /api/schemas/{resource}`, `GET /api/schemas`), of the OpenAPI document (`GET /openapi.json`) and of the readiness probe (`GET /readyz`), which clients and orchestrators poll |

More on the `info` entries:

- `listening` is logged after binding both endpoints, so a port in use fails startup without either.
- A `request` entry carries `method`, `route` template, `status`, `duration_seconds`, `request_id`, and for an authenticated request its `tenant`, `user_id` and `role`.

What an entry carries:

- Every entry logged while serving a request carries its `request_id`: the `X-Request-ID` header a proxy sent, when it is 1 to 128 letters, digits, `-`, `_` or `.`, or one the server mints. The answer carries it in `X-Request-ID` too.
- Once the request's token verifies, every entry after carries its `tenant`, `user_id` and `role`, the request's own entry included.
- No entry carries a token or the signing key.
- The example's bodies hold no credentials or personal data; a service whose bodies do redacts them before they reach the trace entry.

### Settings reload and shutdown

With `--config`, the settings file is watched, and SIGHUP reloads the settings too: a new `log_level` applies at once and logs `log level changed` at any level.

Every other setting takes a restart: the reloader's `config reloaded` entry (at `info`) lists a change to one under `pending_restart`, and a reload that fails validation logs `config reload failed` at ERROR and keeps the settings it had. At `debug` a reload also logs what it read (`config sources loaded`, and each input a higher source outranks), by key and source and never by value. A flag or environment variable that sets `log_level` pins it, since those sources do not change.

SIGINT or SIGTERM stops new requests and drains active requests for the configured grace period, the API's first and then the metrics endpoint's, so a scrape still reads the drain; a second signal during the drain ends the process at once. Connections close if that deadline expires; the database then closes (a PostgreSQL or CockroachDB pool waits for its connections to be released).

## Metrics

The server serves Prometheus metrics on `GET /metrics` at `--metrics-addr` (`127.0.0.1:2112` by default), a listener of its own, so a scrape needs no token, is never in the request log, and stays off the address the API is published on. Every label takes its values from a bounded set; none names a tenant, user, key or request.

- `quarry_example_stage_duration_seconds` (histogram): each stage the provider runs, timed by the observer it was opened with ([observe stages](observability.md)). The buckets run from 100µs to 10s in half-decades. Its labels:
  - `operation` is the request (`list`, `get`, `update`, `create`, `check`, …).
  - `stage` is the statement (`page`, `count`, `acquire`, `begin`, `commit`, …).
  - `pool` is `writer`, or `reader` for a stage on the provider's reader handle.
  - `outcome` is `ok`, `error`, `not_run` (a statement of a PostgreSQL or CockroachDB batch whose result was never read because another failed) or `panicked`.
- `quarry_example_transaction_verdicts_total` (counter): requests the database answered with `verdict="serialization_failure"` (`503` E2128) or `verdict="commit_unknown"` (`500` E2129), counted whether or not the client was still there to read the answer; both start at 0.
- `quarry_example_pgxpool_*`, on PostgreSQL and CockroachDB: `pgxpool`'s statistics of the writer's pool (`pool="writer"`) and the reader's when one is configured (`pool="reader"`), read at each scrape. Gauges: `acquired_connections`, `idle_connections`, `constructing_connections`, `total_connections` and `max_connections` (`max_conns`). Counters: `acquires_total` and `acquire_seconds_total`; `empty_acquires_total` and `empty_acquire_wait_seconds_total`, the acquires that waited for a connection to be released or opened, none being idle; `canceled_acquires_total`, those whose context ended before a connection was free.
- `go_sql_*`, on SQLite: `database/sql`'s statistics of the writer's pool (`db_name="writer"`) and the reader's when one is open (`db_name="reader"`), from the Prometheus client's `DBStatsCollector`: `go_sql_max_open_connections` (`max_open_conns`), `go_sql_open_connections`, `go_sql_in_use_connections`, `go_sql_idle_connections`, `go_sql_wait_count_total` and `go_sql_wait_duration_seconds_total` (requests that waited because every connection was in use), and the closed-connection counters.
- `quarry_example_sqlite_statements_total` and `quarry_example_sqlite_statement_cache_evictions_total`, on SQLite: how the statement cache served the statements run on both pools' connections (`quarrysql.Database.Statements`), `cache="hit"`, `"miss"` or `"busy"`.
- The Go runtime's `go_*`, the process's `process_*`, and `promhttp_metric_handler_errors_total`, the scrapes a collector failed. A collector that fails is left out of the scrape and logged as `serving metrics` at ERROR, and the rest are served; a scrape is bounded by `--request-timeout`.

Pool saturation shows as follows:

- **PostgreSQL and CockroachDB:** in the `acquire` stage alone, the wait for a pool's connection. Read `histogram_quantile(0.99, sum by (le, pool) (rate(quarry_example_stage_duration_seconds_bucket{stage="acquire"}[5m])))` against `--request-timeout`, with `quarry_example_pgxpool_acquired_connections` at `quarry_example_pgxpool_max_connections` and `rate(quarry_example_pgxpool_canceled_acquires_total[5m])` above zero, requests whose deadline passed waiting.
- **SQLite:** there is no `acquire` stage. The wait for the pool's connection, one by default, is inside `begin` for a write or a one-snapshot list, and inside the statement's own stage for any other read; `rate(go_sql_wait_duration_seconds_total{db_name="writer"}[5m])` is that wait alone.
