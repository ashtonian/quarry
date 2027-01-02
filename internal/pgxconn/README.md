# quarry/internal/pgxconn

The pgx transport quarry's two pgx providers share, [`quarrypgx`](../../quarrypgx/README.md) (PostgreSQL) and [`quarrycrdb`](../../quarrycrdb/README.md) (CockroachDB): a pgx pool, or a transaction on one, as the connection the SQL executor ([`internal/sqlexec`](../sqlexec/)) sends a resource's statements on.

The two databases speak one wire protocol and answer these statements alike, so the providers differ only in:

- their dialect;
- their settings;
- whether they run a transaction of their own again (CockroachDB's retries, `Config.Retry`);
- which answers leave a `COMMIT`'s outcome unknown (CockroachDB's `57014`, `Config.CommitUnknown`);
- CockroachDB's follower reads, whose transaction refuses writes.

Everything pgx-specific is here, once.

It is a module of its own because it imports pgx, which quarry's root module must not require, and it is internal: only quarry's provider modules import it. It releases with quarry at one version ([release-please](https://github.com/ashtonian/go-ci-actions)), its `contract.go` refusing another release of quarry as each provider's does.

## Where to start

- **How it works:** [the pgx transport](../../docs/internals/pgx-transport.md): batches and stages, writes, one-snapshot lists, transactions run again, how failures are classified, the catalog read, and how a provider is assembled.
- **What an application sees:** the [PostgreSQL provider](../../docs/reference/postgresql.md) and [CockroachDB provider](../../docs/reference/cockroachdb.md) references, and their errors pages, [PostgreSQL errors](../../docs/operations/postgresql-errors.md) and [CockroachDB errors](../../docs/operations/cockroachdb-errors.md).
- **The catalog read's rules:** [the catalog check](../../docs/operations/catalog-check.md).
- **API reference:** `go doc -all .` from this module's directory. Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Run a pool as a SQL provider's database | `NewDB`, `DB`, `Config` | [Batches and stages](../../docs/internals/pgx-transport.md#batches-and-stages) |
| Run a resource in the application's transaction | `NewTx` | [Writes](../../docs/internals/pgx-transport.md#writes) |
| Run a transaction of the provider's own again | `Retrying`, `Retry`, `Attempt`, `DB.Attempts` | [Transactions run again](../../docs/internals/pgx-transport.md#transactions-run-again) |
| Read the catalog | `DB.ReadCatalog`, `QueryCatalog`, `Querier` | [The catalog read](../../docs/internals/pgx-transport.md#the-catalog-read) |
| Assemble a provider from its options | `Assemble`, `Spec`, `Settings` | [Settings and assembly](../../docs/internals/pgx-transport.md#settings-and-assembly) |
| Share the providers' configuration | `ProviderDefaults`, `PoolDefaults`, `CheckConfig`, `PoolConfig` | [Configuration](#configuration) |
| Open the pools, and the provider on them | `Open`, `Pools`, `ReaderPool` | [Settings and assembly](../../docs/internals/pgx-transport.md#settings-and-assembly) |
| Refuse the other pgx provider's server | `CheckServer`, `ServerProduct` | [Settings and assembly](../../docs/internals/pgx-transport.md#settings-and-assembly) |
| Run a provider's tests on a fresh schema or database | `pgxtest` | [Test support](#test-support) |

## Configuration

None of its own to load. The settle and catalog timeouts, the savepoint's name and the retry are the providers' settings, passed in by `quarrypgx` and `quarrycrdb` (`Settings`, `Spec`). The provider settings are `ProviderConfig` and the pool's `PoolSettings`, which both providers' `Config` embed: [`quarryconfig`](../../quarryconfig/README.md) declares them, their `config` tag keys with them, their defaults and checks are held here once, and each provider's `Config` table documents them.

| Input | Type | Set by | Description |
|---|---|---|---|
| `Config.Provider` (`NewDB`) | string | the provider | The provider's name, which a capability the database refuses names (`quarryerr.UnsupportedError`): `postgres`, `cockroachdb` |
| `Config.Savepoint` (`NewDB`, `NewTx`) | string | the provider | The savepoint a write takes in a caller's transaction: `quarrypgx_update`, `quarrycrdb_update` |
| `Config.CommitUnknown` (`NewDB`, `NewTx`) | `[]string` | the provider: `quarrycrdb`'s `57014`, `quarrypgx`'s none | The SQLSTATEs, besides `40003`, with which the database answers a `COMMIT` whose outcome it does not know, each read as `quarry.ErrCommitUnknown` rather than a refusal |
| `Config.Retry` (`NewDB`) | `Retry` | each provider's `core.RetryPolicy` (`core.RetryPolicy`, `Retrying`): `quarrycrdb`'s `max_attempts` (5), `quarrypgx`'s (1) | Runs each transaction of the database's own, a write's or a one-snapshot list's, and each application transaction `DB.Attempts` runs (`quarry.Provider.Transact`), until an attempt succeeds, fails in a way the transport says may not run again, or the policy's attempts run out; nil runs each once |
| `settle` (`Transact`, `Snapshot`) | `time.Duration` | the provider's `settle_timeout` | Bound on each `COMMIT`, `ROLLBACK`, `RELEASE SAVEPOINT` and `ROLLBACK TO SAVEPOINT`, and on a failed one-snapshot list's `ROLLBACK` |
| `Config.Columns` (`NewDB`) | string | the provider: `PostgreSQLColumns`, `CockroachDBColumns` | The statement the catalog's columns and enums are read with. CockroachDB's finds the tables in one pass of `pg_class`, in the search path's order, since each `to_regclass` walks every table of the database on a release with the regression v26.3.0 introduced and v26.4.3 fixed |
| `Config.Constraints` (`NewDB`) | string | the provider: `PostgreSQLConstraints`, `CockroachDBConstraints` | The statement the catalog's unique indexes and foreign keys are read with. CockroachDB's finds the tables as its columns' does, names the indexes and the tables foreign keys reference from the same pass, and leaves out the columns it adds to a hash-sharded or an implicitly partitioned index |
| `Config.SkipConstraints` (`NewDB`) | bool | the provider's `skip_catalog_check` (`Settings.SkipConstraints`) | Read the columns and enums alone and no unique index or foreign key, so the check judges no declared constraint or has-many rule and the key's constraint is not known |
| `Settings` (`Assemble`) | struct | each provider's `Option`s, defaults `core.DefaultSettleTimeout`, `core.DefaultCatalogTimeout` and the provider's `DefaultMaxAttempts` | The options both providers share: `Settle`, `CatalogTimeout` (each positive), `SkipConstraints`, `RequireTenancy`, `Retry`, `Observer`, and the reader's pool (`Reader`, `ReaderSet`) |
| `quarryconfig.ProviderConfig` (`ProviderDefaults`, `CheckConfig`, `Settings.Configure`) | struct, embedded in each provider's `Config` | `settle_timeout` (`10s`), `catalog_timeout` (`5s`), `skip_catalog_check` (`false`), `retry_backoff` (`10ms`), `retry_backoff_max` (`1s`) | The provider settings both providers' configuration shares, each refused out of range by its configuration key |
| `quarryconfig.PoolSettings` (`PoolDefaults`, `PoolConfig`) | struct, embedded in each provider's `Config` | `max_conns` (`10`), `min_conns` (`0`), `max_conn_lifetime` (`1h`), `max_conn_lifetime_jitter` (`5m`), `max_conn_idle_time` (`30m`), `health_check_period` (`1m`), `connect_timeout` (`5s`) | The pool's settings, each refused out of range by its configuration key |
| `quarryconfig.ReaderSettings` (`PoolConfig` with `ReaderPrefix`) | struct, the `reader` key of each provider's `Config` | `dsn` (none), and `PoolSettings`' defaults | A reader handle's pool: its DSN (sensitive; empty opens none) and its own pool settings, each refused by its key under `reader.` |

`Config.CommitUnknown` exists because CockroachDB answers a `COMMIT` its `statement_timeout` or `transaction_timeout` cut short with `57014` whether or not the commit took, where PostgreSQL's `57014` at `COMMIT` is a cancel during the deferred triggers, which rolled the transaction back.

## When it fails

The package has no health check or metrics of its own: the providers' `Database.Ping`, their `Observer` and a pgx tracer on the pool observe it. What each failure returns is in [failure modes](../../docs/internals/pgx-transport.md#failure-modes). Symptoms and what to do:

- `dsn: not a PostgreSQL connection string pgx reads` replaces pgx's parse error, which can quote the DSN: check the DSN by hand.
- `dsn: pool_max_conns: …`: remove the parameter and use the provider's setting.
- Requests slow at `acquire` are waiting on the pool: raise `max_conns`, or look for transactions held open (`Provider.Begin`, `Tx`).
- A write or a one-snapshot list refused with `behind PgBouncer in statement pooling mode` reaches the database through PgBouncer in statement mode: use transaction mode or a direct connection.

## Security

No error quotes a DSN or a password. Statement text comes only from the executor's plans, every value a bound argument; a stage reports its parameters' types to the observer, never their values. The package reads no environment and holds no credentials; `pgxtest` reads its server's DSN from the variable a provider's tests name.

## Code map

| File | Responsibility |
|------|----------------|
| `pgxconn.go` | `DB`, `NewDB`, `Config`, `Retry`, `Attempt`, `NewTx`: the acquire stage, batches and their stages (`send`, `batchRead`, `failedAt`, `mark`), the transaction and its settle, the savepoint in a transaction, the one-snapshot read and its isolation check, `classify` and `commitOutcome`, a violation's kind and constraint (`violation`) |
| `answer.go` | A statement that answers several steps (`sqlexec.Answer`): each step's `part` of its rows |
| `rows.go` | `rows`: which columns of a result a scan reads through readers, and which are documents |
| `reader.go` | `readerOf` and the readers of UUIDs and `rowtype`'s value types, into a field, a pointer or a nullable wrapper (`slot`) |
| `numeric.go` | `decimalReader`: a numeric's digits into a decimal type |
| `last_batch.go` | `writeTx.SendLast`, a write's last statements with its `COMMIT` in one batch: what its failure leaves unknown (`commitUnread`, `kept`), and the cancel requests and settle timeout that end it in place of the caller's context (`lastBatch`, `settleContext`) |
| `statements_in.go` | `StatementsOf`: the application's own statements in a transaction, for the two providers' `StatementsIn` |
| `catalog.go` | `DB.ReadCatalog` and its statements (`PostgreSQLColumns`, `CockroachDBColumns`; `PostgreSQLConstraints`, `CockroachDBConstraints`): the tables' columns, a domain's base type and an enum's labels, scanned into a `core.Catalog`, and their unique indexes and foreign keys; `QueryCatalog`, the columns' read on a `Querier` |
| `provider.go` | `Assemble`, `Spec`, `Settings`, `ProviderDefaults`, `CheckConfig`: a pgx provider's configuration, its defaults, its checks in their order and the handles it runs on |
| `retry.go` | `Retrying`: the policy's run, its jittered waits (`pause`, `bound`) and the timer they sleep on |
| `pool.go` | `PoolDefaults`, the pool settings' checks, `ReaderPrefix`, `PoolConfig` |
| `database.go` | `Open`, `Database`: the pool, and the reader's when one is opened |
| `server.go` | `ServerProduct`, `CheckServer`, `ReaderPool`, `ProductPostgreSQL`, `ProductCockroachDB` |
| `contract.go` | The compile-time check that the quarry it builds against is its own release |
| `commit_test.go` | Which failed statements are `quarry.ErrSerialization`, and which failed `COMMIT`s `quarry.ErrCommitUnknown`, on each database's `Config.CommitUnknown` |
| `again_test.go` | Which failures a write and a one-snapshot list run again, that the retry hears so from a failed attempt alone, and a batch's `COMMIT` marked by its outcome, a hand-rolled batch standing in for a connection lost while it is in flight |
| `pool_test.go` | A DSN's session parameters, the server-side bounds among them, passed to every connection the pool opens, from a URL and from a keyword/value string |
| `retry_test.go` | The retry's attempts while the transport says each may run again, one attempt retrying nothing, the jitter's waits within each bound, no attempt or wait under a done context, and the bound's doubling to its maximum |
| `settle_test.go` | `TestTransaction_SettlesAsItsOwnerDoes`: a transaction the provider began commits and rolls back past its caller's cancellation, keeping its values, within the settle timeout; the application's under the context it gives |
| `savepoint_test.go` | `TestTransaction_SavepointStages`: the statements a write's savepoint in a transaction sends as the write succeeds, fails or panics, the database refuses a statement, or the observer panics at each of the savepoint's stages, held to the same cases as quarrysql's (`providertest.SavepointStages`) |
| `server_test.go` | Each provider refusing the other's product, and leaving an unknown one to its provider |
| `pgxtest/` | The test servers' fresh schemas and databases, their deadline and their refusals (`pgxtest_test.go`), the pool's close and the corpus's caller transaction |

### What the longer files hold

`pgxconn.go`:

- The transaction's settle is a provider's own past the caller's cancellation within the settle timeout, the application's under its context.
- The savepoint in a transaction is `sqlexec.UnderSavepoint`, which quarrysql takes too.
- It also holds which failures run again (`writeAgain`, `snapshotAgain`) and the json/jsonb columns a result reports.

### Test support

`pgxtest` holds what both providers' tests share, under the build tag `integration`:

- The test servers' environment variables (`PostgresDSNEnv`, `PostGISDSNEnv`, `RequirePostgresEnv`, `CockroachDSNEnv`, `RequireCockroachEnv`), named once for both providers' tests.
- `NewServer(dsnEnv, requireEnv, setup)`: a test server named by an environment variable, skipped while the variable is unset unless `requireEnv` is `1`. Each test is on a fresh schema first on the search path (`Server.Pool`, `Server.PoolConfig`) or on a fresh database (`Server.Database`). The database is for a connection through PgBouncer, and for CockroachDB tests that run in parallel: a schema change versions its database's descriptor, which aborts the transactions of the tests on the database's other schemas.
- `Context` and `Timeout` bound each test by `QUARRY_TEST_TIMEOUT`.
- `ClosePool` closes a pool at cleanup, failing the test after a minute rather than waiting forever on a connection a request kept.
- `CallerTx(wrap)` is the corpus's caller transaction for a provider whose `Tx` is `wrap`, each statement it sends announced to `dbtest.OnStatement`'s hook.
- `SimpleQuery(ctx, conn, query, args)` runs a statement over the simple protocol on a `database/sql` connection of pgx's stdlib driver and returns each row's first column as text. `args` are written into the text as literals or, with none, the text is sent as written, its placeholders left to the server (the corpus's workload reads CockroachDB's plans and every prepared statement's through it).

### Dependencies

- `github.com/jackc/pgx/v5` — the pool, batches, transactions and `*pgconn.PgError`.
- `github.com/ashtonian/quarry` — `core` (`RetryPolicy`, the constraint kinds), `observe` (the stage names, `ErrStageNotRun`, `ErrStagePanicked`) and the internal `backend` (the sentinels and `StatementFailed`, which the root package aliases) and `sqlexec` contracts. It never imports the root package.

### Tests

From this module's directory:

```bash
go test -tags=unit ./...                                                       # classification of failed statements and commits; the retry; the product check
QUARRY_POSTGRES_DSN=postgres://… go test -tags=integration -count=1 ./...       # pgxtest's fixture against PostgreSQL
```

`make test-quarry-unit` and `make test-quarry-integration` run them with quarry's other modules. Every statement this package sends, and every stage it reports, is exercised by the providers' corpora (`TestCorpus` in `quarrypgx` and `quarrycrdb`), whose observer cases hold each request's stages to the ones expected for PostgreSQL ([observe stages](../../docs/operations/observability.md)).
