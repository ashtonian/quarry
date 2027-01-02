# Concurrent writes

Four tools keep concurrent writers from losing each other's work, each on every provider.

## Version columns

`quarry.VersionColumn(column)` declares a lifecycle column quarry moves on every write that changes a row: 1 on create, one more on each update, batch row or replace that writes the row's columns or moves its memberships ([membership writes](updates.md#membership-writes)).

- A write that changes both moves it once.
- A row a `SkipUnchanged` write leaves, and a membership write that moves no membership, keep their version.
- The column is an integer that holds no NULL, and no call increments or stamps it (`Increment` and `Stamp` of it are refused).

A write that expects the version its client read ([expected values](#expected-values)) is refused once another writer has moved it, instead of overwriting the newer row. Over HTTP the item routes do this for an `If-Match`, with `rowtag.Version` naming each row's state by its version ([conditional requests](../reference/conditional-requests.md)).

A membership is part of that state: a write that adds or removes one moves the row's version and its `UpdatedAt` stamp, by the strictly increasing rule a column write stamps by ([update stamps](lifecycle-columns.md#update-stamps)). So a client that read the row before another writer moved its memberships is refused too, whichever column its ETag reads.

## Expected values

`quarry.ExpectVersion(version)` holds a write of one key to the version its caller read, and `quarry.Expect(column, value)` to the value of any column the resource reads. The comparison is part of the write's own `WHERE`, so a row that matches is written by the statements the write sends without it, and no other writer comes between the two:

```go
_, err := devices.Update(ctx, patch, quarry.ByID(id), scope, quarry.ExpectVersion(read.Version))
if errors.Is(err, quarryerr.CodePreconditionFailed) {
	// another writer changed the row: read it again, and decide again
}
```

- **What takes one.** `Update`, `Replace`, `Restore` and `Delete`, soft or hard, take expectations as options, and `UpdateBatch` takes each row's in `RowUpdate.Expect`. A write takes several, and its row must hold them all.
- **A row that holds something else** is E2094 (`quarryerr.CodePreconditionFailed`, an `*quarryerr.Error`), and nothing is written. A batch's names the rows by their position in the call, in `Details[quarryerr.DetailRows]`.
- **A key the scope reaches no row of** is reported as it is without an expectation: absent, another tenant's or refused by `Scope.Policy`, it is never E2094. A batch with such a key is `ErrUpdateBatchTargets`, whatever its other rows hold.
- **Its cost.** Nothing while the row matches. A write that reached no row reads the key once more, in the same transaction (the `stale` stage), to tell the two apart.
- **NULL.** `Expect(column, nil)` expects a column without a value, as a claim of a row nobody owns does.
- **Refused before any statement:** an expectation on a filter's target, on a target of several keys or among an `UpdateBatch`'s own options; `ExpectVersion` on a resource without a version column; a column the resource does not read.

Use an expectation when what the caller read decides the write. When the write must read the row to decide, such as a patch computed from its current value, lock it first (below).

## Locking reads

`quarry.ForUpdate()` locks the rows a get reads until the transaction the resource runs in ends, so no other transaction writes them first: read with `ForUpdate`, decide, write, in one transaction. PostgreSQL and CockroachDB take the lock with `SELECT … FOR UPDATE` on the resource's rows alone, not its includes' or expansions'; SQLite's write transaction already holds every other writer off. A get outside a transaction, whose lock would end with its statement, is `quarry.ErrNoTransaction` before anything runs.

The owner row is the lock unit of its memberships: every write that changes a row's memberships takes that row's lock first, as a column write does. A membership-only patch's `owner` statement is a `SELECT … FOR UPDATE` of the owners, a column write's `UPDATE` locks them, a replace rides the update, and a create's pairs follow its own `INSERT`. A locked read of a row therefore sees memberships no concurrent writer can change.

## Transactions run again

`Provider.Transact(ctx, fn)` runs `fn` in a transaction of its own and commits it. `fn` scopes each resource to the transaction (`Resource.In`), and none of its writes is kept unless all are:

```go
err := p.Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
	in, err := devices.In(tx)
	if err != nil {
		return err
	}
	row, err := in.Get(ctx, nil, quarry.Key{id}, scope, quarry.ForUpdate())
	if err != nil {
		return err
	}
	patch, err := devices.Table().ParseMergePatch(renamed(row.Item))
	if err != nil {
		return err
	}
	_, err = in.Update(ctx, patch, quarry.ByID(id), scope)
	return err
})
```

- An error `fn` returns rolls the transaction back and is `Transact`'s, the rollback's failure joined when it fails too; so is a failed commit. A panic in `fn` rolls it back and panics on.
- Once `fn` returns, the transaction settles past `ctx`'s cancellation: a deadline that ends after `fn`'s last statement neither discards what `fn` wrote nor leaves the commit's outcome unknown.
  - On PostgreSQL and CockroachDB the `COMMIT` or `ROLLBACK` is bounded by the settle timeout (`settle_timeout`, default `10s`), and one still in flight when it runs out is `quarry.ErrCommitUnknown`.
  - On SQLite it takes no deadline, and the busy timeout bounds its wait for a lock.
  - A transaction from `Provider.Begin` settles the same way when the handler calls `Commit` or `Rollback` ([transactions](transactions.md)).
- When the database aborts the transaction to keep transactions serializable or to break a deadlock (`quarry.ErrSerialization`, SQLSTATE 40001 or 40P01), at any statement or at the commit, `Transact` runs `fn` again from its start in a new transaction, as far as the provider's `core.RetryPolicy` allows:
  - CockroachDB's runs up to 5 attempts by default (`quarrycrdb.Retries`, `max_attempts`).
  - PostgreSQL's runs one unless the application allows more (`quarrypgx.Retries`, `max_attempts`).
  - `fn` must do nothing outside the transaction that another run would repeat.
  - A commit whose outcome is unknown (`quarry.ErrCommitUnknown`) is never run again.
- `quarry.ErrCommitUnknown` is a `COMMIT` whose outcome the provider cannot know, a write's own or a transaction's, so what it wrote may have been applied: read the rows back before sending it again.
  - On PostgreSQL it is a `COMMIT` still in flight when the connection failed or the settle timeout ran out (or, for a wrapped `Tx`, the context of its `Commit` ended), a `FATAL` that ended the session, or an answer of `40003` (statement completion unknown). A write of its own sends its `COMMIT` with its last statement, so it is also a write whose returned rows could not be read.
  - A `COMMIT` PostgreSQL refused with any other `ERROR`, `57014` from a cancel request during its deferred triggers among them, rolled back and kept nothing.
  - On CockroachDB it is any of those, `40003` being its ambiguous result, and `57014`, which CockroachDB answers whether or not the commit took when its `statement_timeout`, its `transaction_timeout` or a cancel request cuts a `COMMIT` short ([server-side bounds](../operations/limits.md#server-side-bounds)).
  - SQLite's commit always answers.
- PostgreSQL's transactions run at `READ COMMITTED` and are not aborted for serializability, so `Transact` runs `fn` once there; a read-modify-write takes `ForUpdate`. SQLite runs it once: its writer holds every other writer off.
