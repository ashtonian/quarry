# The pgx transport

How [`internal/pgxconn`](../../internal/pgxconn/README.md) runs a resource's statements on a pgx pool for both pgx providers: batches and their stages, write transactions and savepoints, one-snapshot lists, transactions run again, how a failure is classified, the catalog read, and how a provider is assembled. For people changing the transport or a pgx provider.

What an application sees of it is in the [PostgreSQL provider](../reference/postgresql.md) and [CockroachDB provider](../reference/cockroachdb.md) references.

## Batches and stages

The statements of one step go in one pgx batch, one round trip, and every result is read through its step, even past a step or an observer that panics, so the connection is left idle (`send`, `batchRead`).

Every statement is a stage of the request it serves, reported to the provider's observer (`backend.Request`).

- Each step's stage starts as its batch is sent and ends as its result is read.
- A step whose result was never read, because another of its batch failed or pgx refused the batch before sending it, ends with `observe.ErrStageNotRun`, and one a panic ran in with `observe.ErrStagePanicked`.
- A batch of one step is sent under its stage's context, so a span the observer starts there parents pgx's tracer's.

The pool's wait for a connection is the `acquire` stage, and in no other: once for each batch a request sends outside a transaction (`pgxconn.DB.Send`), and once for each attempt of a write or a one-snapshot list, and for the life of a `Provider.Begin` transaction. A connection the observer's panic keeps from the caller goes back to the pool as the panic unwinds.

## Reading a row

A scan hands the transport a pointer to each field (`RowScan.Row`), and `rows.Scan` chooses how each column gets there. pgx knows a field that is not one of its own types only as an `sql.Scanner`: it writes the binary value as text, which the field's `Scan` parses again. For the types below the transport puts a reader in the field's place, which takes the value as it came:

| Field | Reader takes | Allocates |
|---|---|---|
| A UUID type (`core.IsUUIDType`) | The 16 bytes | Nothing |
| `rowtype.Interval`, `rowtype.Inet`, `rowtype.CIDR` | pgx's interval or `netip.Prefix` | Nothing |
| `rowtype.Date`, `rowtype.LocalTime`, `rowtype.MACAddr` | pgx's date, time or text | The text the field holds |
| A decimal type (`core.IsDecimalType`) | The numeric's digits (`decimalReader`) | The decimal's own number |

A pointer to one of these, and a nullable wrapper of one (`core.NullWrapperOf`), read the same way. A pointer allocates what it points to.

- **Chosen once a result** (`rows.plan`), from each field's type and its column's, and again should a caller change the types it scans into. Every other column is pgx's to scan.
- **Binary values alone.** In the `exec` and `simple_protocol` modes the server sends text, which the field's `Scan` reads. So does a column whose type the application registered a codec of its own for, where that codec does not decode into the reader.
- **The same value, or the same refusal, as from text.** A reader checks what the field's `Scan` checks: an infinite date or interval, `24:00:00`, NaN and a NULL no field can hold fail in every mode. `TestCorpus/TypedColumns_ReadAlike` reads each type in all five modes.
- **A type's own layout is asked, not assumed.** A UUID type whose `Scan` stores the bytes in another order (`scansUUIDInOrder`), and a decimal type that does not read the binary form of `github.com/shopspring/decimal` as it reads text (`scansDecimalForm`), keep their `Scan`.

An interval is selected as the column itself where its field is a `rowtype.Interval`, so in the text modes it arrives in the session's `IntervalStyle`, every one of which `Interval.Scan` reads (`TestCorpus/IntervalStyles_ReadAlike`). A `string` field selects the ISO 8601 text (`Dialect.ReadColumn`).

`BenchmarkTypedReads`, in both pgx providers, lists 100 rows of each type and reports what a list allocates.

## Writes

A write (a create, replace, update, delete or restore, or a batch) runs in a transaction of its own (`pgxconn.DB.Transact`): `BEGIN` leads its first batch, and `COMMIT` is sent alone once every returned row has scanned.

- Behind PgBouncer in statement pooling mode it is refused before anything is sent (`refuseStatementPooled`).

- In a transaction the caller began, it runs under a savepoint the provider names, released once the write succeeds and rolled back to otherwise (`transaction.Transact`).
- Each settling statement runs under `sqlexec.Settle`, past the caller's cancellation and bounded by the provider's settle timeout, as a settle stage of the request (`backend.Request.Settle`).

## One-snapshot lists

A one-snapshot list reads on one connection in a `REPEATABLE READ READ ONLY` transaction whose `BEGIN` leads its first batch and whose `COMMIT` ends its last (`pgxconn.DB.Snapshot`), rolled back where a failure leaves it open.

- Behind PgBouncer in statement pooling mode it is refused before anything is sent (`refuseStatementPooled`).
- In a caller's transaction the list reads there when the transaction holds one snapshot for its life, an isolation check leading its first batch (`transaction.Snapshot`), and is refused with `quarry.ErrSnapshotIsolation` at `READ COMMITTED`.

## Transactions run again

A provider that runs a transaction of its own again (`pgxconn.Config.Retry`) runs each attempt of a write or a one-snapshot list from its acquire to its settle, on a connection and in a transaction of its own. The attempt's request carries its number (`backend.Request.Attempt`), which its stages report and from which the executor discards what an earlier attempt kept.

- Which failures may run again is the transport's to say, since it knows what the transaction does (`Attempt`'s `again`).
- A write's may run again after `quarry.ErrSerialization` alone, never after `quarry.ErrCommitUnknown`, as it may have been applied (`writeAgain`).
- A one-snapshot list's may run again after `quarry.ErrSerialization` at any statement, its `COMMIT` included, since its reads hold only once it commits, and after `quarry.ErrCommitUnknown` too, as a read-only transaction has nothing to apply twice (`snapshotAgain`).
- How often and how soon is the `Retry`'s.
- `pgxconn.DB.Attempts` runs an application's whole transaction, from its begin to its settle, under the same `Retry`, with the attempt's number handed to it for the transaction's begin and every request in it; the caller says which failures may run again.
- A transaction the caller began itself (`Provider.Begin`) is never run again.

## Constraint violations

A statement's constraint violation is classified by SQLSTATE for the executor to name (`violation`, `backend.Violation`):

- `23505` a unique constraint or the key, `23503` a foreign key, `23514` a check, each with the constraint the error names.
- `23502` a column that takes no `NULL` (`notNull`): the column and its table from the error's own fields, which PostgreSQL fills, and on CockroachDB, which fills neither, the column its message quotes and no table.

## Failures and their sentinels

Every failure is reported as the stage it is (`backend.StatementFailed`), marked with the quarry sentinel its SQLSTATE means.

- `40001` and `40P01` are `quarry.ErrSerialization` (`classify`).
- A `COMMIT` that may have taken is `quarry.ErrCommitUnknown` (`commitOutcome`), whether it was sent alone or ends a one-snapshot list's batch (`mark`).
- A `COMMIT` that may have taken is one with `40003` (statement completion unknown, CockroachDB's ambiguous result), a SQLSTATE the provider names as leaving a `COMMIT`'s outcome unknown on its database (`pgxconn.Config.CommitUnknown`: CockroachDB's `57014`), a lost connection, a settle timeout or a `FATAL` while it was in flight.
- A stage's end carries the cause, not the `*quarryerr.StatementError`, so an observer sees the outcome as the caller's error wraps it.

## The catalog read

`pgxconn.DB.ReadCatalog` reads what the catalog declares of the tables the resources name, and of a policy's lookup tables, for `quarry.Provider.Check` and a resource's first request ([the catalog check](../operations/catalog-check.md)). It is one statement over `pg_attribute`, `pg_type` and `pg_enum` for every table at once (`pgxconn.Config.Columns`), and in the same batch one of their constraints (`pgxconn.Config.Constraints`, unless `pgxconn.Config.SkipConstraints`). It reads:

- Over `pg_index` and `pg_class`, their unique indexes without a predicate or an expression, each index's name, key columns in order and whether it is the primary key.
- Over `pg_constraint`, their foreign keys, each one's name, columns in order, the table it references (named as quarry names it where quarry names it), the columns it references and its `ON DELETE` action.
- Each table found as quarry names it (each part of the name quoted on its own, `pgx.Identifier`, so `authz.grants` is schema-qualified and a bare name is found on the search path). It is found by `to_regclass` on PostgreSQL, and on CockroachDB in one pass of `pg_class`: there `to_regclass` walks every table for each name on a release with the regression v26.3.0 introduced and v26.4.3 fixed.
- Each column's type with the base type a domain, or a domain over a domain, is over.
- An enum's labels in their order.
- Whether the database fills the column when an insert leaves it out: a default of its own (`atthasdef`, a generation expression's included) or of a domain it is (`typdefault`), or an identity (`attidentity`).

The two statements are the `catalog` and `constraints` stages of operation `check`, after their own `acquire`, bounded by the catalog timeout alone (`sqlexec.Config.CatalogTimeout`, which the executor sets on the read's context). One read answers every request waiting on it, so quarry runs it under the starting caller's context without its cancellation (`context.WithoutCancel`), keeping its values. A table the catalog lacks is absent from the result, for quarry to refuse.

`QueryCatalog` is the columns' statement and decoding sent on an application's pool, connection or transaction (`Querier`), reporting no stage and bounded by its context alone, which `quarrycrdb.ReadCatalog` exports.

## Settings and assembly

`quarryconfig.PoolSettings` is the pool's settings, held once and embedded in both providers' `Config` (`config:",squash"`), so they are keys of each provider's configuration.

- `PoolConfig` reads a DSN into a `pgxpool.Config` with them, and with the session timeouts of `quarryconfig.ProviderConfig` among its startup parameters. It refuses a setting out of range and a DSN that sets one itself (`pool_*`, or a session timeout, by its name or among `options`), and never quotes the DSN.
- `PoolDefaults` and `ProviderDefaults` put each zero setting at its default, which each provider's `Open` does before it checks them, so a `Config` built in code with its DSN alone opens as one configuration loads.

`Assemble` is what both providers' `New` open a provider from (`sqlexec.Config`, which `engine.NewProvider` takes):

- The shared options (`Settings`) checked before any statement: a nil pool, a timeout that is not positive (`sqlexec.Config.Validate`), the retry policy and the reader's pool.
- Then the server of the pool and of the reader's (`CheckServer` and `pgxconn.Spec.CheckServer`: PostgreSQL's collation, CockroachDB's product).
- And the pool and the reader's as the provider runs them (`pgxconn.Spec.Transport`).

A provider supplies only what differs (`Spec`): its name, savepoint and `COMMIT` SQLSTATEs, its server product, its dialect and its own checks.

`quarryconfig.ProviderConfig` is the configuration both providers' `Config` embed (`config:",squash"`): `settle_timeout`, `catalog_timeout`, `skip_catalog_check`, `retry_backoff`, `retry_backoff_max`, `statement_timeout` and `idle_in_transaction_session_timeout`, refused out of range by key with the provider's `max_attempts` (`CheckConfig`). All but the two session timeouts, which are the connections' own, are passed to `New` as `Settings` (`pgxconn.Settings.Configure`). `skip_catalog_check` reads the columns and enums and no constraint on both, where `quarrysql`'s reads no catalog.

`Open` opens the pool and a provider on it, closing the pool if the provider refuses it, as both providers' `Open` returns it (`Database`: `Provider`, `Pool`, `Ping`, `Close`).

`CheckServer` reads the database product a pool's server runs (`ServerProduct`: `ProductPostgreSQL`, `ProductCockroachDB`) and refuses the other pgx provider's, naming the package that opens it, so each provider refuses the other's server when it opens.

## Failure modes

- A statement error is a `*quarryerr.StatementError` naming the table and the stage (`acquire`, `page`, `owner`, `begin`, `snapshot`, `savepoint`, `release savepoint`, `rollback to savepoint`, `rollback`, `commit`, `catalog`, `constraints`, `insert`, `delete`, …), the pgx error under it, and a constraint's violation a `*quarryerr.ConstraintError` under that.
- A catalog read past `CatalogTimeout` fails at `acquire` (no connection came free) or `catalog` or `constraints` (the statement ran past it), each with `context.DeadlineExceeded`.
- A role that may not read `pg_catalog` fails at `catalog`, or at `constraints` for `pg_index` and `pg_class`, with SQLSTATE `42501` (the providers' `SkipCatalogCheck` sends no `constraints`).
- A transaction the database aborted whole (`quarry.ErrSerialization` on CockroachDB) refuses the rollback to the savepoint too, and the error joins that refusal: the caller's transaction must then be rolled back.
- A panic while rows are read, or in the observer, leaves the batch read to its end, the transaction rolled back, or in a transaction the savepoint rolled back to unless its release has run, and the connection released, and goes on to the caller. A connection still in a transaction (a rollback that failed) goes back to the pool, which discards it.
