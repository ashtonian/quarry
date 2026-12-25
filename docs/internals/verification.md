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
- The examples ([server](../../examples/server/), [sqlc](../../examples/sqlc/)).

For those modules:

- **The providers:** run the same commands from each provider's directory. Or run `make test-quarry-unit`, `make test-quarry-race` and `make test-quarry-integration` from the repository root for every quarry module but `quarrycrdb`, whose integration tests `make test-quarry-cockroach` runs.
- **The examples** are modules outside the workspace that replace quarry with this working tree. `make quarry-example-check` tests both, or run each one's own checks ([server](../../examples/server/README.md#verification), [sqlc](../../examples/sqlc/README.md#build-run-and-test)).
- **The sqlc example's generated code:** `make quarry-sqlc-generate-check` checks it against its SQL.

### The quick race check

`go test -tags=concurrency -race ./...` builds only the tests that run quarry code on several goroutines (files tagged `concurrency`).

- Quarry's one goroutine of its own is the catalog check's read (`check.go`), which a request that finds its resource unchecked starts and every request waiting on it synchronizes with as the read ends.
- The tests that share a read among several callers (`check_internal_test.go`) carry the tag.
- Another unit test that starts a read waits for it as one caller does, so the race detector can fail it only for a race in the read itself, which the tagged tests exercise.
- The nightly run races every quarry test.

### The TypeScript SDK

Run `make test-quarry-sdk` from the repository root, which first checks the pinned pnpm. Or, from `sdk/ts`, run `pnpm install --frozen-lockfile`, `pnpm run check`, `pnpm run check:compat`, `pnpm run lint`, `pnpm test`, and `pnpm run build`.

Regenerate shared fixtures only when the contract change is intentional; the [SDK guide](../../sdk/ts/README.md#testing) lists the commands.

## Where each engine's tests run

- **SQLite** cases run locally.
- **PostgreSQL and PostGIS** tests run against the servers `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN` name, and skip when the variable is unset ([database test helpers](../../internal/dbtest/)).
- **PgBouncer** tests, `quarrypgx`'s pooler tests, run against `QUARRY_PGBOUNCER_TRANSACTION_DSN` and `QUARRY_PGBOUNCER_STATEMENT_DSN`.
- **CockroachDB** tests run against `QUARRY_COCKROACH_DSN`.

A named server that is unavailable fails the test within `QUARRY_TEST_TIMEOUT` of the first fixture call. [The SQL test matrix](sql-matrix.md) covers starting the servers and every variable.

Skipped backend tests are not a backend verification result:

- With `QUARRY_REQUIRE_PG=1` an unset variable fails each test that asks for its server instead, which is how CI's PostgreSQL jobs run.
- `QUARRY_REQUIRE_PGBOUNCER=1` does the same for the PgBouncer variables.
- `QUARRY_REQUIRE_COCKROACH=1` fails the CockroachDB tests when `QUARRY_COCKROACH_DSN` is unset, as CI's CockroachDB job runs them ([`quarrycrdb` tests](../../quarrycrdb/README.md#build-run-and-test)).

## Benchmarks and profiles

`go test` writes a CPU or memory profile for one package at a time. From the repository root, `tools/bench-quarry.sh <dir>` runs each package's benchmarks on its own and writes `benchmarks.txt`, `cpu.pprof` and `allocs.pprof`:

- **Unit-tagged benchmarks:** under `<dir>/<package directory>/`.
- **Integration-tagged ones:** under `<dir>/integration/<package directory>/`. They are the [database workload](database-workload.md) on every provider, beside the plans it judged (`plans/`), as the nightly workflow does.

`BENCH_COUNT` and `BENCH_TIME` set `-count` (default 3) and `-benchtime` (default 1s). The integration lane reads the servers `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` name. With `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1`, as CI sets them, a missing one fails its provider instead of skipping it.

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
| [Database workload](../../internal/corpus/plans/workload.go) | A seeded catalog's list, facet, include and patch requests on every provider (`TestWorkload`, `BenchmarkWorkload`): answers against `testdata/workload.json` and hand-written SQL, every statement's plan against its structural budget, and each request's allocations against its allocation budget ([database workload](database-workload.md)) |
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
