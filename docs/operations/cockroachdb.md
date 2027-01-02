# Operate quarry on CockroachDB

How to run quarry on CockroachDB in production: health and shutdown, timeouts, the bounds to set on the cluster, what the retries cost, and what the provider reports. For whoever is on call for it.

- **Error messages and symptoms** are in [CockroachDB errors](cockroachdb-errors.md).
- **What each request does to the cluster** is in the [CockroachDB provider reference](../reference/cockroachdb.md).

## Health

`Database.Ping` for readiness, which pings the reader's pool too when one is open (`quarrycrdb: pinging the reader: …`): a reader that is down fails every read outside a transaction while writes succeed. The pools' health checks close expired connections every `health_check_period` and `reader.health_check_period`.

An explicit `quarrycrdb.Reader` overrides `reader.dsn`. `Open` still validates the configuration and skips opening the configured reader. `Database.Reader` returns the pool used for reads.

## Shutdown

Drain the HTTP server, then call `Database.Close`. It waits for checked-out connections and closes the pools it opened. Close a supplied reader yourself, including if startup fails.

## Timeouts

Every statement of a list, and of a write up to its settle, takes the caller's context, as does each retry's wait and each wait for a pool connection; give the request a deadline that covers `max_attempts` attempts and their waits.

- The settle, and the `COMMIT` or `ROLLBACK` of a transaction the provider began (`Provider.Begin`, `Provider.Transact`), run past the caller's cancellation, each statement bounded by `SettleTimeout` (default `10s`): once its `Commit` is called, or its `Transact` function returns, it commits whatever the context does since. A `COMMIT` sent with a write's last statement is bounded by it from the moment only the `COMMIT` is left, or the caller's context ends.
- The application's transaction (`Tx`) settles under the context it gives.

## Server-side bounds

A request's deadline bounds the client, not the cluster.

- On cancellation pgx closes the connection once it has sent CockroachDB a cancel request for the statement, which is best effort (CockroachDB refuses cancel requests after too many unsuccessful ones). A cluster it never reaches runs the statement on, and keeps an idle transaction's locks, until it notices the connection is gone.
- A write's last batch holds its `COMMIT`, so it is not cut off with its connection: the provider sends the cancel requests itself, waits up to `SettleTimeout` for CockroachDB to say what became of the write, and then closes the connection.
- Set `StatementTimeout` and `IdleInTransactionSessionTimeout`, which each connection sets as session variables as it starts, so the cluster ends what the client gave up on: `StatementTimeout` at or just above the longest request deadline.
- Set `LockTimeout` below `StatementTimeout` where requests queue behind each other's row locks, and `TransactionTimeout` above the longest transaction a handler holds ([what each does](limits.md#server-side-bounds)).
- CockroachDB times a `COMMIT` by `statement_timeout` too, and answers one it cuts short with `57014` whether or not the commit took effect, which the provider reports as `quarry.ErrCommitUnknown`, as it reports a `COMMIT` `SettleTimeout` cuts short. Whichever of the two is shorter ends a slow `COMMIT`, and the caller reads the rows back before sending the write again.
- CockroachDB has no `client_connection_check_interval` ([server-side bounds](limits.md#server-side-bounds)).

## Retries

At the defaults a write, a one-snapshot list or a `Provider.Transact` function runs at most 5 times and waits at most 10ms, 20ms, 40ms and 80ms (each a random fraction) between attempts. A workload that exhausts its attempts is contended on the same rows: shorten its transactions, or spread its keys, before raising `max_attempts`.

## Observability

The package emits no metrics or logs of its own.

- Open the provider with `Observer` for a stage per statement, per transaction settle and per pool wait ([observe stages](observability.md)): a retried attempt's stages carry its number (`observe.Stage.Attempt`), the aborted attempt's last one ending with `quarry.ErrSerialization`, and pool saturation shows in the `acquire` stage alone.
- A pgx `QueryTracer` / `BatchTracer` on the pool sees a statement sent alone, and a batch of one, under its stage's context, so a span the observer starts is its parent; a batch of several runs under the request's.
- Count `quarry.ErrSerialization` errors returned to handlers as the retries that ran out.
