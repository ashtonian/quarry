# Verification

From the Quarry module directory, the repository root:

```bash
go test -tags=unit -race ./...
go test -tags=integration -race ./...
go test -tags=unit -run '^$' -bench . ./...
```

`./...` stops at modules of their own:

- Each provider module ([`quarrysql`](../../quarrysql/), [`quarrypgx`](../../quarrypgx/), [`quarrycrdb`](../../quarrycrdb/)).
- The transport they share ([`internal/pgxconn`](../../internal/pgxconn/)).
- The examples ([server](../../examples/server/), [sqlc](../../examples/sqlc/)).

For those modules:

- Run the same commands from each provider's directory.
- Or run `make test-quarry-unit`, `make test-quarry-race` and `make test-quarry-integration` from the repository root for every quarry module but `quarrycrdb`, whose integration tests `make test-quarry-cockroach` runs.
- `make quarry-example-check` tests both examples against this working tree.
- `make quarry-sqlc-generate-check` checks the sqlc example's generated code against its SQL.

`go test` writes a CPU or memory profile for one package at a time. From the repository root, `tools/bench-quarry.sh <dir>` runs each package's benchmarks on its own and writes `benchmarks.txt`, `cpu.pprof` and `allocs.pprof`:

- Under `<dir>/<package directory>/` for the unit-tagged benchmarks.
- Under `<dir>/integration/<package directory>/` for the integration-tagged ones, the [database workload](database-workload.md) on every provider, beside the plans it judged (`plans/`), as the nightly workflow does.

`BENCH_COUNT` and `BENCH_TIME` set `-count` (default 3) and `-benchtime` (default 1s). The integration lane reads the servers `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` name. With `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1`, as CI sets them, a missing one fails its provider instead of skipping it.

`go test -tags=concurrency -race ./...` is the quick race check: it builds only the tests that run quarry code on several goroutines (files tagged `concurrency`).

- Quarry's one goroutine of its own is the catalog check's read (`check.go`), which a request that finds its resource unchecked starts and every request waiting on it synchronizes with as the read ends.
- The tests that share a read among several callers (`check_internal_test.go`) carry the tag.
- Another unit test that starts a read waits for it as one caller does, so the race detector can fail it only for a race in the read itself, which the tagged tests exercise.
- The nightly run races every quarry test.

Where each engine's tests run:

- SQLite cases run locally.
- PostgreSQL and PostGIS tests run against the servers `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN` name, each a URL or keyword/value DSN as pgx reads it, and skip when the variable is unset; see [database test helpers](../../internal/dbtest/).
- From a repository checkout, `make quarry-postgres-up` starts one PostGIS server that serves both, and a PgBouncer in transaction and one in statement pool mode in front of it for `quarrypgx`'s pooler tests (`QUARRY_PGBOUNCER_TRANSACTION_DSN`, `QUARRY_PGBOUNCER_STATEMENT_DSN`), and prints the four exports.
- A named server that is unavailable fails the test within `QUARRY_TEST_TIMEOUT` of the first fixture call: a Go duration, 30 seconds by default, that also bounds each PostgreSQL test of `quarrypgx`; raise it on a contended host.
- CockroachDB tests run against `QUARRY_COCKROACH_DSN`, which `make quarry-cockroach-up` exports for a single insecure node it starts.

Skipped backend tests are not a backend verification result:

- With `QUARRY_REQUIRE_PG=1` an unset variable fails each test that asks for its server instead, which is how CI's PostgreSQL jobs run.
- `QUARRY_REQUIRE_PGBOUNCER=1` does the same for the PgBouncer variables.
- `QUARRY_REQUIRE_COCKROACH=1` fails the CockroachDB tests when `QUARRY_COCKROACH_DSN` is unset, as CI's CockroachDB job runs them ([`quarrycrdb` tests](../../quarrycrdb/README.md#build-run-and-test)).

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

- quarrypgx retries, under a policy: run again to success, each attempt's stages observed under its number, stopped at the bound, a write in the application's transaction never run again, and `Open` taking `max_attempts`.
- quarrycrdb one-snapshot lists:
  - One snapshot per list on the pool, on sessions at `READ COMMITTED`, in a `SERIALIZABLE` transaction and in a follower read.
  - Refused at `READ COMMITTED`.
  - Retried on injected `40001`s, at a statement or at `COMMIT`, with the committed attempt's page.
  - Failing with `ErrSerialization` once every attempt is aborted.
- sqlc example: a write and its audit entry kept together, rolled back together when the database refuses the entry, tenants isolated through both layers, sqlc's rows mapped to the resource's type, and sqlc's tagged model as the resource's type.
- Compile cost per row type: three are bounded.
  - A resource an application binds and serves ([`internal/stencilprobe`](../../internal/stencilprobe/), `maxStencilsPerRowType`, 154).
  - A catalog written by hand with one handle of every type ([`internal/stencilprobe/handles`](../../internal/stencilprobe/handles/), `maxHandleStencilsPerRowType`, 359).
  - An SDK's client of a resource ([`client/quarryclient/internal/stencilprobe`](../../client/quarryclient/internal/stencilprobe/), in [the module's own test](../../client/quarryclient/stencil_test.go), 74).
  - A generic method or helper that could run without `T` fails its bound until it moves to code of no row type or the bound is raised deliberately ([generic code](../../CONTRIBUTING.md#generic-code)).
- Database corpus: executor contract, observed stages (on CockroachDB, each attempt of a retried one-snapshot list and update too), lists, keysets, facets, filters, keys, values, updates, policies, relations, expansions, tenancy, reserved identifiers, SQLite query plans, filter's builders on the database, patch SQL, string literals, PostGIS geo measures.

For the SDK, run `make test-quarry-sdk` from the repository root, which first checks the pinned pnpm, or run `pnpm install --frozen-lockfile`, `pnpm run check`, `pnpm run check:compat`, `pnpm run lint`, `pnpm test`, and `pnpm run build` from `sdk/ts`. Regenerate shared fixtures only when the contract change is intentional; the [SDK guide](../../sdk/ts/README.md#testing) lists the commands.

## Verification

```bash
go test -tags=unit -race ./...
go test -tags=integration -race ./...
```

Database setup, targeted examples, SDK checks, and benchmarks are in [Operations](verification.md). The module and its released dependencies resolve independently of the repository workspace. No local replacements are required.

The [server example](../../examples/server/README.md) and the [sqlc example](../../examples/sqlc/README.md) are modules outside the workspace that replace quarry with this working tree. Run `make quarry-example-check` from the repository root, or each one's own checks ([server](../../examples/server/README.md#verification), [sqlc](../../examples/sqlc/README.md#build-run-and-test)).
