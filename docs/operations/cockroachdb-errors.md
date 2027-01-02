# CockroachDB errors

Errors and symptoms of the CockroachDB provider, each with its cause and what to do. For the on-call engineer. Errors every provider shares are in [server errors](server-errors.md), and the catalog check's in [the catalog check](catalog-check.md#when-the-catalog-read-fails).

## Troubleshooting

- `quarrycrdb: dsn: a sqlite connection string` or `quarrycrdb: dsn: quarry: unsupported DSN: scheme "mysql": …` names a DSN of another database; `quarrycrdb: dsn: not a PostgreSQL connection string pgx reads` is a malformed one, which the error does not quote: check it by hand. `quarrycrdb: dsn: pool_max_conns: set it with the max_conns setting`, or another key: remove it from the DSN and use the setting it names ([DSN keys](../../quarrycrdb/README.md#dsn-keys)). `quarrycrdb: dsn: connect_timeout: …` may come from a service file or `PGCONNECT_TIMEOUT` instead.
- `quarrycrdb: the server is PostgreSQL, not CockroachDB; open it with quarrypgx`: the DSN reaches a PostgreSQL server; configure `quarrypgx` for it, or point the DSN at the cluster. `quarrycrdb: reader: the server is …` is the same of `reader.dsn`.
- `quarrycrdb: reader.dsn: …` and `quarrycrdb: reader.max_conns: …` name the reader's settings as the pool's are named; `quarrycrdb: reader: reading the server's version: …` is the reader's cluster unreachable within `reader.connect_timeout`.
- A read that misses a write the caller just made, on a provider with a reader: the reader is behind the cluster; read it with `quarry.Primary()` ([reader](../reference/cockroachdb.md#reader)).
- `quarrycrdb: reading the server's version: failed to connect to …`: the cluster is unreachable within `connect_timeout`, or refused the credentials (an insecure cluster's user is `root`, with `sslmode=disable`).
- `quarrycrdb: 5 attempts: … transaction aborted to keep transactions serializable`: every attempt conflicted. Look for long transactions, or many writers of the same rows; CockroachDB's contention insights (the DB Console's Insights page) name the transactions that conflicted.
- `quarry.ErrSerialization` from a write in a `Tx`, with `cannot rollback to savepoint after a transaction restart`: the transaction is aborted; roll it back and run it again from its start. Without that text, the write was the transaction's first statement and the transaction is still usable.
- `quarrycrdb: the server is "<product>", not CockroachDB`: the DSN reaches a server that answers the PostgreSQL protocol but is neither PostgreSQL nor CockroachDB (`SELECT version()` names it); point the DSN at the cluster.
- `quarrycrdb: opening the pool: …`: pgx refused the pool configuration `quarrycrdb.Open` built; the text after it is pgx's, naming the rule. Connection failures are never this error: they are `reading the server's version`.
- `quarrycrdb: follower read: …`: the follower read's `BEGIN` failed; the text after it is pgx's or CockroachDB's, a connection failure as for `reading the server's version`.
- A follower read's list failing with `batch timestamp … must be after replica GC threshold …` (`XXUUU`): the snapshot is older than what the table keeps (`gc.ttlseconds`, `SHOW ZONE CONFIGURATION FROM TABLE …`); lower `follower_read_staleness` well below it.
- `quarry.ErrSnapshotIsolation` (`snapshot: the transaction takes a snapshot per statement, not one for the list (READ COMMITTED)`): a one-snapshot list in a `READ COMMITTED` transaction. List outside it, where the list reads in a transaction of its own, or begin the transaction `SERIALIZABLE` (the session's `default_transaction_isolation`, or `pgx.TxOptions`).
- Many `acquire` stages that take long, beside fast statements: the pool is saturated; raise `max_conns`, or find the requests that hold connections (long transactions, a slow `Provider.Begin` caller).
- `quarry.ErrCommitUnknown` with `result is ambiguous` (`40003`): a node failed or a range moved while the commit was in flight; the update may have been applied, so read before retrying. From a one-snapshot list, which the provider runs again on it, it is under `quarrycrdb: <n> attempts:` and means the last attempt's `COMMIT` went unanswered too: look for a failing node or network between the client and the cluster.
- `quarry.ErrCommitUnknown` with `query execution canceled due to statement timeout` or `query execution canceled due to transaction timeout` (`57014`): the `COMMIT` outlasted the session's `statement_timeout`, or the transaction its `transaction_timeout`, and CockroachDB does not say whether it committed; the update may have been applied, so read before retrying. A `COMMIT` that keeps outlasting `statement_timeout` points at contention or an overloaded cluster: check the cluster's transaction latency and contention before raising the timeout. With `context canceled` beside it, the request's context ended as its `COMMIT` ran.
- `the cockroachdb provider does not support the facets the schema declares: facet <name>: float32 values …`: declare the field `float64`, or drop `facet` from it.
- `the cockroachdb provider does not support writes in a follower read`: run the write on the pool or in a `Tx`, not in a `FollowerRead`.
- A list in a follower read failing with `42P01` (relation does not exist) or `3D000` (database does not exist): the snapshot predates the table or its database; lower the staleness, or read after they are older than it.
- A list reading every row its filter selects on each page (`EXPLAIN` shows a `top-k` over a scan, `spans: FULL SCAN`): its sort includes an expression key, or more than nine segments' worth of nullable, float or decimal keys, which no CockroachDB index serves ([sort indexes](../reference/cockroachdb.md#differences-from-postgresql)). Sort by fewer such keys, or narrow the filter.
- A segmented page (`union all` of limited scans) that still scans whole: no index leads with the sort's columns after the filter's equalities; add one ending in the key.

## Failure modes

### Open and New refusals

- `Open`:
  - A setting out of its range, an empty DSN, a SQLite DSN or a URL of another scheme, one pgx does not read, one that carries a key a setting holds ([DSN keys](../../quarrycrdb/README.md#dsn-keys)), and `sslmode=disable` beside `quarrycrdb.TLSConfig` are refused before connecting. The refusal names the setting and never quotes the DSN: `quarrycrdb: dsn: empty`, `quarrycrdb: max_attempts: 0: must be at least 1`.
  - A pool configuration pgx refuses is `quarrycrdb: opening the pool: …`, which the checks before it leave for a rule a later pgx adds; pgx opens connections lazily, so an unreachable server is `quarrycrdb.New`'s.
  - Then whatever `New` refuses, with the pool closed.
- `New`:
  - A nil pool, a settle or catalog timeout that is not positive or a retry policy out of range is refused before any statement (`quarrycrdb: retry backoff max 1ms: must be at least the backoff (1s)`).
  - A PostgreSQL server is `quarrycrdb: the server is PostgreSQL, not CockroachDB; open it with quarrypgx`.
  - A server of any other product is `quarrycrdb: the server is "<product>", not CockroachDB` (`version()`'s first word).
  - An unreachable one is `quarrycrdb: reading the server's version: …`.
- A resource whose schema declares a terms facet of `float32` values: `New` refuses it with a `*quarryerr.UnsupportedError` (`the cockroachdb provider does not support the facets the schema declares`), naming the field ([float32 facets](../reference/cockroachdb.md#differences-from-postgresql)).

### Catalog and statement failures

- A resource's first request reads the catalog on a pool connection of its own, inside a transaction too, as on [PostgreSQL](../reference/postgresql.md#how-a-request-runs). On a pool whose last connection the application's transactions hold, that read waits for a connection for up to `catalog_timeout` and then fails at `acquire`. Call `Provider.Check` at startup so no request has to read the catalog.
- A declaration the schema contradicts:
  - An enum column, or a domain over an enum, the resource declares no enum of, an enum declared of a column that is none, or other labels or another order: `Provider.Check`, or the resource's first request, refuses it with a `*quarryerr.EnumMismatchError`, cached for the resource's life, as on [PostgreSQL](../reference/postgresql.md#how-a-request-runs).
  - A declared `quarry.Unique` no unique index holds is a `*quarryerr.DeclarationError`, cached alike (a `UNIQUE` column's index is named `<table>_<column>_key`, the key's `<table>_pkey`).
  - A table the catalog lacks is `quarry.ErrTableNotFound`, and a column the resource's statements name that its table lacks `quarry.ErrColumnNotFound`, neither cached.
- A statement error: a `*quarryerr.StatementError` naming the table and the statement, with the pgx error under it (`*pgconn.PgError`), as on [PostgreSQL](../reference/postgresql.md#how-a-request-runs). A constraint's violation is a `*quarryerr.ConstraintError` under it, classified by SQLSTATE as on PostgreSQL:
  - `23505` matching `quarry.ErrConflict`, with the members and the row of a create's batch [as on PostgreSQL](postgresql-errors.md#statement-and-constraint-failures).
  - `23503` a foreign key. The error has no table field, so its constraint is taken for one of the resource's table, or of a pair table the write inserts into, that has its name.
  - `23502` a column that takes no `NULL`, which CockroachDB names in its message alone. The error has no column or table field, so the column is read from the message and taken for the resource's own, including one of that name in another table the statement writes, such as a trigger's.
  - `22001`, `22003` and `22026` a value its column cannot hold (`quarryerr.ConstraintRange`), found and answered [as on PostgreSQL](postgresql-errors.md#statement-and-constraint-failures).

### Serialization failures and retries

- A write (a create, replace, update, delete or restore, or a batch) in a transaction of its own that CockroachDB aborts to keep transactions serializable (`40001`, at a statement or at `COMMIT`):
  - It is run again from its start, a create's rows composed once before the first attempt, so its `KeyGenerator` and `DefaultFunc`s are not called again, up to `max_attempts` attempts.
  - The last one's failure is `quarrycrdb: 5 attempts: quarry: devices: <statement>: transaction aborted to keep transactions serializable: …`, which matches `quarry.ErrSerialization`.
  - Nothing an aborted attempt wrote is kept, and the result is the committed attempt's alone.
- A one-snapshot list on the pool (`quarry.OneSnapshot`) that CockroachDB aborts, as it may abort a read-only `SERIALIZABLE` transaction, at any of its statements or at its `COMMIT`:
  - It is run again the same way, and its page is the committed attempt's: a `SERIALIZABLE` read holds only once its `COMMIT` succeeds, so an attempt aborted there is discarded whole.
  - One whose every attempt is aborted fails as an update does, with no page.
- A one-snapshot list in a transaction at `READ COMMITTED`, the application's or one `Provider.Begin` began on sessions that default to it: refused before any row reaches the page, `quarry: devices: snapshot: the transaction takes a snapshot per statement, not one for the list (READ COMMITTED)`, which matches `quarry.ErrSnapshotIsolation`. The transaction stays usable.
- A write in a transaction the resource runs in (`Tx`, `Provider.Begin`) that CockroachDB aborts: returned at once, never retried, matching `quarry.ErrSerialization`.
  - Once the transaction has read or written, CockroachDB has aborted it whole, which its savepoint cannot recover: the error joins `quarry: devices: rollback to savepoint: … cannot rollback to savepoint after a transaction restart (SQLSTATE 40001)`. Roll the transaction back and run it again from its start.
  - A write that is the transaction's first statement is the exception: the rollback to its savepoint succeeds, the error joins no refusal, and the transaction stays usable ([transactions](../reference/cockroachdb.md#transactions-and-retries)).

### Unknown commits and follower reads

- A `COMMIT` whose outcome is unknown is `quarry: devices: commit: commit outcome unknown: …`, which matches `quarry.ErrCommitUnknown`. Those are:
  - CockroachDB's ambiguous result (`40003`).
  - A `COMMIT` its `statement_timeout`, its `transaction_timeout` or a cancel request cut short (`57014`), which CockroachDB answers whether or not the commit took ([server-side bounds](limits.md#server-side-bounds)).
  - The connection lost or the settle timeout run out (or, for the application's transaction, `Tx`, the context of its `Commit` ended) while it was in flight. A write's `COMMIT` is sent with its last statement, so that covers a connection lost while the statement runs.
  - A `FATAL` that ended the session.
  - A row the write returned that could not be read, its `COMMIT` already sent: the write is most likely applied, and the read's error is under `quarry.ErrCommitUnknown`.
- A write's unknown `COMMIT` is never retried, since the write may have been applied, even when the error matches `quarry.ErrSerialization` too. A one-snapshot list's is retried as a serialization failure is: the list wrote nothing, so another attempt applies nothing twice, and only its reads went unconfirmed.
- A write in a follower read (a create, replace, update, delete or restore, or a batch): refused before anything is sent with a `*quarryerr.UnsupportedError` (`quarry: devices: the cockroachdb provider does not support writes in a follower read`), which matches `quarry.ErrUnsupported`.
- A follower read whose `BEGIN` fails, the pool unable to connect among other causes: `quarrycrdb: follower read: …`. One whose snapshot is older than the table's garbage-collection threshold (`gc.ttlseconds`, 4h by default) begins, and its first statement fails with CockroachDB's `batch timestamp … must be after replica GC threshold …` (SQLSTATE `XXUUU`), a `*quarryerr.StatementError`.
- A context done before a retry's wait: `quarrycrdb: waiting to retry after attempt 2: context canceled: …`, the serialization failure under it, and a context cancelled during the wait the same; no further attempt runs.
