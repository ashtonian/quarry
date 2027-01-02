# Operate quarry on PostgreSQL

How to run quarry on PostgreSQL in production: health and shutdown, timeouts and cancellation, the bounds to set on the server, how concurrent updates lock, and what the provider reports. For whoever is on call for it.

- **Error messages and symptoms** are in [PostgreSQL errors](postgresql-errors.md).
- **What each request does to the database** is in the [PostgreSQL provider reference](../reference/postgresql.md).

## Health

`Database.Ping` for readiness, which pings the reader's pool too when one is open (`quarrypgx: pinging the reader: …`): a reader that is down fails every read outside a transaction while writes succeed. The pools' health checks close expired connections every `health_check_period` and `reader.health_check_period`.

An explicit `quarrypgx.Reader` overrides `reader.dsn`. `Open` still validates the configuration and skips opening the configured reader. `Database.Reader` returns the pool used for reads.

## Shutdown

Drain the HTTP server, then call `Database.Close`. It waits for checked-out connections and closes the pools it opened. Close a supplied reader yourself, including if startup fails.

## Timeouts

Every statement of a list, and of a write up to its settle, takes the caller's context, as does `Begin`'s wait for a pool's connection and, under a retry policy, each wait between attempts; give the request a deadline that covers `max_attempts` attempts.

- The settle, and the `COMMIT` or `ROLLBACK` of a transaction the provider began, run past the caller's cancellation, each statement bounded by `SettleTimeout` (default `10s`). A `COMMIT` sent with a write's last statement is bounded by it from the moment only the `COMMIT` is left, or the caller's context ends.
- The application's transaction (`Tx`) settles under the context it gives.
- Pool limits and lifetimes are `Config`'s, or with `quarrypgx.New` the application's `pgxpool.Config`'s.

## Cancellation

A call whose context is cancelled, or whose deadline passes, mid-statement returns an error that `errors.Is` matches to `context.Canceled` or `context.DeadlineExceeded`. Under pgx's default context handling the connection is closed, once pgx has sent the server a cancel request for its statement, so an update's transaction rolls back and writes none of its rows or memberships; the pool opens a new connection for the next call.

A write's last batch holds its `COMMIT`, so it is not cut off with its connection: the provider sends the cancel requests itself, waits up to `SettleTimeout` for the server to say what became of the write, and then closes the connection.

## Server-side bounds

A request's deadline bounds the client, not the server.

- The cancel request is best effort, and a server it never reaches runs the statement on, and keeps an idle transaction's locks, until it notices the connection is gone.
- Set `StatementTimeout` and `IdleInTransactionSessionTimeout`, which each connection sets as it starts, and `client_connection_check_interval` in the DSN (`postgres://…?client_connection_check_interval=2s`), so the server ends what the client gave up on: `StatementTimeout` at or just above the longest request deadline. Behind PgBouncer set each on the role.
- Set `LockTimeout` below `StatementTimeout` where requests queue behind each other's row locks, and `TransactionTimeout` above the longest transaction a handler holds ([what each does](limits.md#server-side-bounds)).
- PostgreSQL disables `statement_timeout` before it commits, so a `COMMIT` is bounded by `SettleTimeout` alone ([server-side bounds](limits.md#server-side-bounds)).

## Concurrent updates

- Updates of one owner's relations serialize on the owner's row lock, taken by the owner statement before any membership change, so two replacements of one owner's set leave exactly one of them.
- Every update of a target that can hold several rows (`ByIDs`, `ByKeys`, `ByFilter`) locks them in key order before it writes one. What locks them: `Current` when the plan has one, else `Lock` ahead of a plain `UPDATE`, which would otherwise lock rows in the order its plan reads them; a relation-only patch's owner; and every batch's `Current`.
- Two updates over overlapping rows therefore cannot deadlock on each other, whatever order they name the keys in or their plans read the rows in.
- A `40P01` that remains involves another writer of those rows that locks in its own order; PostgreSQL aborts one, and it is safe to run again, which a retry policy does ([retries](../reference/postgresql.md#retries)).

## Observability

The package emits no metrics or logs of its own.

- `Observer` reports each statement as a stage under its name and relation, whose `Statement()` is the name its failure carries, with its parameters' types, the rows it read or changed and its error ([observe stages](observability.md)).
- The stages of a batch of several statements start as it is sent and end as each result is read, and its statements run under the request's context. A batch of one statement, and a `BEGIN`, `COMMIT` or `ROLLBACK` sent alone, run under their stage's, so a span the observer starts there is the parent of the tracer's.
- A statement whose result was never read, because another statement of its batch failed or pgx refused the batch before sending it, ends with `observe.ErrStageNotRun`; a refused batch fails at the statement whose SQL pgx's refusal names (`pgx.ErrPreprocessingBatch.SQL()`).
- The pool's wait for a connection is the `acquire` stage, and in no other: one for each batch a request sends outside a transaction, and one for the life of an update, a one-snapshot list or a `Provider.Begin` transaction, so pool saturation shows there.
- A `COMMIT` whose outcome is unknown ends its stage with `quarry.ErrCommitUnknown`, as the caller's error wraps it.
- The `COMMIT` and `ROLLBACK` of the application's own transaction (`Tx`) are not reported.
- For the wire, instrument the pool with a pgx `QueryTracer` / `BatchTracer` (for example an OpenTelemetry tracer on `ConnConfig.Tracer`). Each list is one batch, or more where it expands a path or counts a small estimate (a one-snapshot list's `BEGIN` and `COMMIT`, or in a transaction its isolation check, ride in them), each update a transaction of one batch, or of two where the application judges its rows or a relation changes.
- The batch of a `SkipUnchanged` plan, and of a plain update of a target that can hold several rows (`Lock`, then the `UPDATE`), holds two statements; a batch plan is two batches in a transaction.
