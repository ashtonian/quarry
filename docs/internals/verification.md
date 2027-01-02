# Verification

Which commands run which tests, how to get profiles, and what each test source proves. For anyone checking a change. [Make targets](make-targets.md) lists every target, and [the SQL test matrix](sql-matrix.md) how to start the database servers.

## Run the tests

From the repository root, which is the quarry module's directory:

```bash
go test -tags=unit -race ./...
go test -tags=integration -race ./...
go test -tags=unit -run '^$' -bench . ./...
```

The module and its released dependencies resolve independently of the repository workspace. No local replacements are required.

`./...` stops at modules of their own:

- Each provider module ([`quarrysql`](../../quarrysql/), [`quarrypgx`](../../quarrypgx/), [`quarrycrdb`](../../quarrycrdb/)).
- The transport they share ([`internal/pgxconn`](../../internal/pgxconn/)).
- Each observer ([`quarryslog`](../../quarryslog/), [`quarryprom`](../../quarryprom/), [`quarryotel`](../../quarryotel/)), and [`internal/observertest`](../../internal/observertest/), which holds them to the providers.
- The examples ([server](../../examples/server/), [sqlc](../../examples/sqlc/)).

For those modules:

- **The providers:** run the same commands from each provider's directory. Or run `make test-quarry-unit`, `make test-quarry-race` and `make test-quarry-integration` from the repository root for every quarry module but `quarrycrdb`, whose integration tests `make test-quarry-cockroach` runs.
- **The examples** are modules outside the workspace that replace quarry with this working tree. `make quarry-example-check` tests both, or run each one's own checks ([server](../../examples/server/README.md#tests), [sqlc](../../examples/sqlc/README.md#tests)).
- **The sqlc example's generated code:** `make quarry-sqlc-generate-check` checks it against its SQL.

### The quick race check

`go test -tags=concurrency -race ./...` builds only the tests that run quarry code on several goroutines (files tagged `concurrency`).

- Quarry's one goroutine of its own is the catalog check's read (`check.go`), which a request that finds its resource unchecked starts and every request waiting on it synchronizes with as the read ends.
- The tests that share a read among several callers (`check_internal_test.go`) carry the tag.
- Another unit test that starts a read waits for it as one caller does, so the race detector can fail it only for a race in the read itself, which the tagged tests exercise.
- The nightly run races every quarry test.

### The TypeScript SDK

Run `make test-quarry-sdk` from the repository root, which first checks the pinned pnpm. Or, from `sdk/ts`, run `pnpm install --frozen-lockfile`, `pnpm run check`, `pnpm run check:compat`, `pnpm run lint`, `pnpm test`, and `pnpm run build`.

Regenerate shared fixtures only when the contract change is intentional; the [SDK guide](../../sdk/ts/README.md#tests) lists the commands.

## Where each engine's tests run

- **SQLite** cases run locally.
- **PostgreSQL and PostGIS** tests run against the servers `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN` name, and skip when the variable is unset ([database test helpers](../../internal/dbtest/)).
- **PgBouncer** tests, `quarrypgx`'s pooler tests, run against `QUARRY_PGBOUNCER_TRANSACTION_DSN` and `QUARRY_PGBOUNCER_STATEMENT_DSN`.
- **CockroachDB** tests run against `QUARRY_COCKROACH_DSN`.

A named server that is unavailable fails the test within `QUARRY_TEST_TIMEOUT` of the first fixture call. [The SQL test matrix](sql-matrix.md) covers starting the servers and every variable.

Skipped backend tests are not a backend verification result:

- With `QUARRY_REQUIRE_PG=1` an unset variable fails each test that asks for its server instead, which is how CI's PostgreSQL jobs run.
- `QUARRY_REQUIRE_PGBOUNCER=1` does the same for the PgBouncer variables.
- `QUARRY_REQUIRE_COCKROACH=1` fails the CockroachDB tests when `QUARRY_COCKROACH_DSN` is unset, as CI's CockroachDB job runs them ([`quarrycrdb` tests](../../quarrycrdb/README.md#tests)).

## Benchmarks and profiles

`go test` writes a CPU or memory profile for one package at a time. From the repository root, `tools/bench-quarry.sh <dir>` runs each package's benchmarks on its own and writes `benchmarks.txt`, `cpu.pprof` and `allocs.pprof`:

- **Unit-tagged benchmarks:** under `<dir>/<package directory>/`.
- **Integration-tagged ones:** under `<dir>/integration/<package directory>/`. They are the [database workload](database-workload.md) on every provider, beside the plans it judged (`plans/`), as the nightly workflow does.

`BENCH_COUNT` and `BENCH_TIME` set `-count` (default 3) and `-benchtime` (default 1s). The integration lane reads the servers `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` name. With `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1`, as CI sets them, a missing one fails its provider instead of skipping it.

The TypeScript client's calls have a benchmark of their own, `pnpm run bench` in `sdk/ts`: the time and the bytes each call allocates, in `go test`'s format, so `benchstat` reads it. [The SDK guide](../../sdk/ts/README.md#tests) says what it runs.

## What each source exercises

| Source | What it exercises |
|---|---|
| [Main example](../../example_test.go) | Public typed parser/list/patch flow |
| [SQL examples](../../example_guides_test.go) | Request-to-SQL examples across dialects |
| [quarrypgx suite](../../quarrypgx/quarrypgx_integration_test.go) | Page walks with totals, facets and includes; tenancy; every pgx exec mode; snapshots, one-snapshot lists beside a committing writer and in each isolation; update rollback; guarded updates |
| [quarrypgx retries](../../quarrypgx/retry_integration_test.go) | Writes and `Transact` functions PostgreSQL aborts with `40001` or `40P01`, at a statement and at `COMMIT`: run once by default, and again under a policy |
| [quarrypgx cancellation](../../quarrypgx/cancel_integration_test.go) | Concurrent relation updates of one owner; lists and updates cancelled or past their deadline mid-statement |
| [Change predicate cases](../../internal/corpus/updates/patch.go) | `SkipUnchanged`'s comparisons per column kind, executed on SQLite, PostgreSQL and CockroachDB |
| [Composed update cases](../../internal/corpus/updates/patch_storage.go) | `ComposedPatch.Apply` over a row's stored values against each engine's `UPDATE`: the values written, the change verdict and the refusals, for every operation kind and column type |
| [quarrycrdb retries](../../quarrycrdb/retry_integration_test.go) | Owned updates and batches retrying injected `40001`s to success, at a statement and at `COMMIT`, each attempt's stages observed under its number; the attempt bound; the application's transaction returning `ErrSerialization`, aborted |
| [quarrycrdb one-snapshot lists](../../quarrycrdb/snapshot_integration_test.go) | One snapshot per list beside a write committed between its batches |
| [quarrycrdb follower reads](../../quarrycrdb/open_integration_test.go) | One snapshot per follower read, its staleness, writes in one refused |
| [HTTP server](../../examples/server/) | The complete HTTP recipe on SQLite, PostgreSQL and CockroachDB: its README's walkthrough (`TestWalkthrough`), relation filters, pagination, facets, patching, and refused requests (no credential, another tenant, a role's policy) |
| [sqlc example](../../examples/sqlc/) | quarry and sqlc's generated queries in one transaction on SQLite and PostgreSQL ([sqlc guide](../guides/sqlc.md)) |
| [Compile cost per row type](../../internal/apitest/build/stencil_test.go) | `TestStencilsPerRowType`: the functions the compiler stencils for one more row type, the difference between the archives of a probe's `one` and `two` packages |
| [Filter conformance](../../filter/filtertest/) | Shared operator/type behavior for backend implementers |
| [Database corpus](../../internal/corpus/) | Every database-backed case, run by `quarrysql`'s, `quarrypgx`'s and `quarrycrdb`'s `TestCorpus` on their engine |
| [Observers](../../internal/observertest/) | The corpus' observed requests on SQLite and PostgreSQL through all three observers: each stage logged, counted and traced once, each attempt of a retried transaction, spans under the request's, and metric labels that do not grow with the requests |
| [Database workload](../../internal/corpus/plans/workload.go) | A seeded catalog's list, facet, include, patch and create requests on every provider (`TestWorkload`, `BenchmarkWorkload`): answers against `testdata/workload.json` and hand-written SQL, every statement's plan against its structural budget, and each request's allocations, round trips and pool acquires against its budgets ([database workload](database-workload.md)) |
| [SDK fixtures](../../testdata/) | Go-to-TypeScript schema/filter/page contracts; the bodies and patches both clients check as the server does ([checking a write before it is sent](../guides/patch-validation.md#checking-a-write-before-it-is-sent)); `sdk_wire.json`'s recorded exchanges, expanded lists included |

More on five of those sources:

- **quarrypgx retries**, under a policy: run again to success, each attempt's stages observed under its number, stopped at the bound, a write in the application's transaction never run again, and `Open` taking `max_attempts`.
- **quarrycrdb one-snapshot lists:**
  - One snapshot per list on the pool, on sessions at `READ COMMITTED`, in a `SERIALIZABLE` transaction and in a follower read.
  - Refused at `READ COMMITTED`.
  - Retried on injected `40001`s, at a statement or at `COMMIT`, with the committed attempt's page.
  - Failing with `ErrSerialization` once every attempt is aborted.
- **sqlc example:** a write and its audit entry kept together, rolled back together when the database refuses the entry, tenants isolated through both layers, sqlc's rows mapped to the resource's type, and sqlc's tagged model as the resource's type.
- **Compile cost per row type:** three are bounded.
  - A resource an application binds and serves ([`internal/stencilprobe`](../../internal/stencilprobe/), `maxStencilsPerRowType`, 154).
  - A catalog written by hand with one handle of every type ([`internal/stencilprobe/handles`](../../internal/stencilprobe/handles/), `maxHandleStencilsPerRowType`, 359).
  - An SDK's client of a resource ([`client/quarryclient/internal/stencilprobe`](../../client/quarryclient/internal/stencilprobe/), in [the module's own test](../../client/quarryclient/stencil_test.go), 74).
  - A generic method or helper that could run without `T` fails its bound until it moves to code of no row type or the bound is raised deliberately ([generic code](compile-memory.md#generic-code)).
- **Database corpus:** executor contract, observed stages (on CockroachDB, each attempt of a retried one-snapshot list and update too), lists, keysets, facets, filters, keys, values, updates, policies, relations, expansions, tenancy, reserved identifiers, SQLite query plans, filter's builders on the database, patch SQL, string literals, PostGIS geo measures.

## The example server's tests

The integration checks run every case on in-memory SQLite and, when `QUARRY_POSTGRES_DSN` names a PostgreSQL 19 server and `QUARRY_COCKROACH_DSN` a CockroachDB cluster, again on each, every test on a schema or database of its own that it drops after. Without a variable its subtests skip, and `QUARRY_REQUIRE_PG=1` or `QUARRY_REQUIRE_COCKROACH=1` fails them instead.

### The walkthrough test

`TestWalkthrough` runs the [walkthrough](../../examples/server/README.md#walkthrough) as this README writes it on each database:

- The setup's server through `run`, the binary's entry point, on the database the environment names.
- Its tokens through the `token` command.
- Then each step's curl command, its variables substituted, held to the step's status and body.

A setup line or a curl flag it does not run fails it, so the walkthrough cannot drift from what it runs.

### Configuration, logging and token checks

The unit checks cover:

- Explicit flags over environment values, omitted-flag precedence, the settings file beneath both, rejection of an unbounded shutdown and of an unknown log level, a reload changing the log level live.
- The startup entry at any level, the TRACE level's name, the request entry at each level with its request ID, schema discovery at trace.
- Each endpoint's bound address logged after binding both, a port in use, the API's or the metrics', failing before either `listening` and releasing the other, the shutdown entry, and the request timeout on every request's context.
- The database settings' defaults (in-memory SQLite), the environment selecting PostgreSQL, the refusal of an unknown provider, the database having no flags, the DSNs and the signing key redacted from the startup entry.
- The tokens: one minted verifies to its principal. A token past its expiry, signed with another key, altered, of another version or format, holding an unknown claim or an invalid tenant, user or role, or longer than its bound is refused, as is a signing key that is short or not hex.

### Route and authorization checks

The integration checks request every route of the Routes table, on each database, each request authenticated as `acme`'s editor. They send the same routes through the Go resource client with that credential: page walks over GET and POST, facets, merge patches and JSON Patches of a product and a batch, the schema routes, coded errors, the readiness probe through its `Do`, and its `Config` loaded through `pkg/config`. They also hold that:

- A request with no token, an invalid one or an expired one is 401 `E2139` with its challenge, on every authenticated route, and `GET /readyz` needs none.
- Another tenant reaches none of `acme`'s products, by list, facet, relation filter or patch.
- The `pricing` role writes the price and nothing else.
- The request entry names the tenant, user and role.

The checks hold as well that:

- `run` serves on the database the settings select (with none set, in-memory SQLite) to the holders of tokens its `token` command prints, and closes it after the drain.
- The seed keeps a persisted database's changes and holds each row once.
- The readiness probe follows the database's ping.
- A list answers in MessagePack where `Accept` prefers it, and a list body and a merge patch sent in MessagePack read as their JSON, a document that does not decode 400 `E2137`.
- A list under a field mask, over GET and POST, answers only the masked members of each product, with the unmasked list's cursors, total and facets, a cursor that continues the walk, `[]` for no match and 422 `E2071` for a name that is no field.

### Failure and metrics checks

The integration checks include an expired deadline (504 `E2127`, no ERROR entry) and a cancelled request (499 `E2126`, a DEBUG entry) on every route that reaches the database. On PostgreSQL they include a patch whose transaction a trigger aborts with `40001`: 503 `E2128` with `Retry-After`, a WARN entry and nothing kept, then the same route succeeding.

The unit checks hold each failure to its answer and its log entry:

- A serialization failure 503 `E2128` at WARN.
- An unanswered COMMIT 500 `E2129` at ERROR.
- Any other failure 500 `E2130` at ERROR.
- A deadline 504 `E2127` and a body cut short 400 `E2125` at WARN.
- A client that left 499 `E2126` at DEBUG.
- No answer carrying the cause's text, every entry carrying it, and each of the first two counted once.

After one list on SQLite the metrics endpoint serves its `page` stage, timed on the metrics' clock, the pool's `go_sql_*` statistics, the statement cache's counts and both verdicts at zero. The integration checks serve the `acquire` stage and the `quarry_example_pgxpool_*` statistics after one list on PostgreSQL and CockroachDB, and `run` serves the stages of its requests on its metrics address.

## The TypeScript SDK's checks

CI runs `make test-quarry-sdk`, the registry checks and the packed consumer on Node.js 22.13.0, exactly the `engines` floor, and on the newest LTS; that job fails when the floor leg's version and `engines.node` differ, so raise both together.

`make test-quarry-sdk`, which CI and the release workflow run, starts with the repository's pnpm contract, `tools/check-pnpm.mjs`. It fails:

- When the pnpm on `PATH` is not the pinned release (`npm install --global pnpm@X.Y.Z` installs it into the active Node.js).
- When the repository's pnpm projects pin different releases.
- When `pmOnFail: ignore` is missing.
- When `pnpm-lock.yaml` has YAML document markers. pnpm keeps a leading `packageManagerDependencies` document once written, so delete it by hand (from the first `---` line through the second).

Builds use TypeScript 7 through `@typescript/native`; typed ESLint uses the supported TypeScript 6 API through the `typescript` alias, Microsoft's `@typescript/typescript6` package, whose compiler command is `tsc6`. These are development dependencies; the published client has no runtime dependencies.

The tarball includes compiled output and original library source for declaration-map navigation; test sources stay out. JavaScript maps include their source text.

From the repository root, `make quarry-sdk-release-check` packs the SDK as a publication does, installs the tarball in a fresh consumer and verifies both TypeScript compilers, runtime subpath imports, packaged sourcemaps and [the packed README's links](sdk-publication.md#the-packed-readme).

### Verifying a published release

To verify an existing public release, run `bash tools/check-quarry-sdk-release.sh --registry X.Y.Z`:

- It requires the SDK's development dependencies.
- It installs that exact version from the public npm registry with a fresh pnpm store and cache, retrying for up to `QUARRY_SDK_REGISTRY_RETRY_SECONDS` (300) while the registry does not show the version yet.
- It then checks that the integrity pnpm locked matches the registry's own version document.
- Its consumer program exercises this SDK's API, so an older release is checked with its tag's own script.

`QUARRY_SDK_DIR` selects an alternate SDK source directory, including its compiler dependencies. See [the release procedure](sdk-publication.md) for publication and authentication setup.
