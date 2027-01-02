# Transactions

A resource runs each `List`, `Facets`, `Get` and `quarryplan.QueryStatement` in its own statements and each write (`Create`, `Replace`, `Update`, `UpdateBatch`, `Delete`, `Restore`) in a transaction of its own. To commit quarry's writes with the application's, run the resource in one transaction:

```go
tx, err := db.Provider().Begin(ctx) // or quarrysql.Tx(sqlTx), quarrypgx.Tx(pgxTx), quarrycrdb.Tx(pgxTx): the application's own
defer tx.Rollback(ctx)              // nil once committed
scoped, err := devices.In(tx)
res, err := scoped.Update(ctx, patch, quarry.ByID(id), scope)
statements, err := quarrypgx.StatementsIn(tx) // or quarrysql.StatementsIn, quarrycrdb.StatementsIn
_, err = statements.Exec(ctx, `INSERT INTO outbox (kind, device_id) VALUES ('renamed', $1)`, id)
err = tx.Commit(ctx)
```

`In` returns a view of the resource for the transaction's life: it parses and builds as the resource does, and declares no relation.

A write in it runs under a savepoint, so a failed write leaves the transaction as it was and usable, with an exception on each database.

On SQLite, a statement can end the whole transaction as it fails: a trigger's `RAISE(ROLLBACK)`, a write its context cancels, or `SQLITE_FULL`. SQLite would then keep each later statement on its own. So the write, every later request in the transaction and its `Commit` fail with `quarry.ErrTransactionRolledBack`, the statement's failure its cause, and nothing the transaction wrote is kept. `Provider.Transact` returns it whether its function returns the write's error or nil. Give a write a deadline of its own only where losing the whole transaction to it is acceptable.

On CockroachDB, `quarry.ErrSerialization` in a transaction that has read or written before the write means the database aborted the whole transaction, and refuses the rollback to the savepoint, which the error joins. So roll the transaction back and run it again from its start. A write that is the transaction's first statement leaves it usable there too ([`quarrycrdb` transactions](../reference/cockroachdb.md#transactions-and-retries)).

On PostgreSQL and CockroachDB, a write that fails in Go once the database has run it leaves the transaction aborted: a stored value a field cannot hold, or a type's own decoder or an observer that panics. The savepoint was released in the same round trip as the write, so it cannot be rolled back to, and the error says so. Nothing the transaction wrote is kept: roll it back. A write the database refuses, or one that reached no row, leaves it usable.

No provider runs a write in the application's transaction again itself. `Provider.Transact` runs the application's whole transaction again instead, under the provider's retry policy ([transactions run again](write-concurrency.md#transactions-run-again)).

A transaction another provider began, or a wrapped one of another kind of provider, is `quarry.ErrProviderMismatch`. A wrapped transaction of the right kind must be on the provider's database, which a SQL driver cannot tell.

`Provider.Begin` waits under the context for what the transaction runs on, so the wait keeps the context's deadline:

- On `quarrypgx` and `quarrycrdb`, a pool connection and its `BEGIN`.
- On `quarrysql`, a connection. It then begins `BEGIN IMMEDIATE` past the context's cancellation, the busy timeout bounding its wait for the write lock ([SQLite configuration](../operations/sqlite.md#database-settings)).

On every provider the transaction, once begun, is not bound to the context's cancellation. It lasts until `Commit` or `Rollback`, so the handler that settles it decides what it keeps, and each statement in it runs under the context its own call is given.

`Provider.Begin`'s `Commit` and `Rollback` settle as a write's own transaction does, past the cancellation of the context each is given. So a deadline that ends as the handler settles neither discards what it decided to keep nor leaves the outcome unknown. The settle is bounded by the settle timeout on `quarrypgx` and `quarrycrdb`, and is without a deadline on `quarrysql`, whose busy timeout bounds the wait for a lock.

A constraint the database checks at the `COMMIT` (a deferred one, on PostgreSQL and SQLite) can refuse it. `Commit` then fails with the `*quarryerr.ConstraintError` a statement would, naming what the database reports rather than a resource, and nothing the transaction wrote is kept.

The application's own transaction, wrapped, commits and rolls back under the context its call is given, through quarry's `Tx` as through the driver's.

## The application's own statements

Each provider package's `StatementsIn(tx)` sends the application's statements in a transaction quarry runs in, whether the provider began it (`Provider.Begin`, `Provider.Transact`) or the application wrapped its own. Its `Statements` has the driver's methods that send one (`*sql.Tx`'s on SQLite, `pgx.Tx`'s on PostgreSQL and CockroachDB, batches and `COPY` included) and neither `Commit` nor `Rollback`: settle the transaction through its `quarry.Tx`. A transaction of another provider is `quarry.ErrProviderMismatch`.

A statement of the application's fails as the database has it fail:

- **PostgreSQL and CockroachDB** abort the whole transaction: quarry's savepoints hold its own writes alone. Return the error, so the transaction rolls back. After a serialization failure or a deadlock, `Provider.Transact` runs its function again, as after one of quarry's own statements ([transactions run again](write-concurrency.md#transactions-run-again)).
- **SQLite** undoes the statement alone, unless its failure ended the whole transaction: that is `quarry.ErrTransactionRolledBack`, for the statement and for everything after it.
  - A commit closes the rows the application left unread. Those of a statement it prepared it must close itself, or the commit waits for them.

The handler of a route writes this way through [`exchange.WithTransaction`](serve-over-http.md#a-row-of-your-own-with-each-write).

Generated query code joins the same way: sqlc's `New` takes a `Statements`, or the `pgx.Tx` or `*sql.Tx` the application wrapped, so its statements and the resource's run on one connection and commit together. Commit through quarry's `Tx`: on PostgreSQL and CockroachDB its `Commit` reports a COMMIT that went unanswered as `quarry.ErrCommitUnknown`, where pgx's own returns the driver's error alone. The [sqlc guide](sqlc.md#one-pool-one-transaction) covers the composition, and the [sqlc example](../../examples/sqlc/README.md) runs it on PostgreSQL and SQLite.
