# PostgreSQL errors

Errors and symptoms of the PostgreSQL provider, each with its cause and what to do. For the on-call engineer. Errors every provider shares are in [server errors](server-errors.md), and the catalog check's in [the catalog check](catalog-check.md#when-the-catalog-read-fails).

## Troubleshooting

- `quarrypgx: dsn: a sqlite connection string` or `quarrypgx: dsn: a cockroachdb connection string; open CockroachDB with quarrycrdb` names a DSN of another database, and `quarrypgx: the server is CockroachDB, not PostgreSQL; open it with quarrycrdb` a `postgres://` DSN that reaches a CockroachDB cluster: configure [`quarrycrdb`](../../quarrycrdb/README.md) for it.
- `quarrypgx: dsn: not a PostgreSQL connection string pgx reads` is a malformed DSN (a port that is no number, an unclosed quote), which the error does not quote: check it by hand.
- `quarrypgx: dsn: pool_max_conns: set it with the max_conns setting`, or another key: remove it from the DSN and use the setting it names ([DSN keys](../../quarrypgx/README.md#dsn-keys)). `quarrypgx: dsn: connect_timeout: …` may come from a service file or `PGCONNECT_TIMEOUT` instead.
- `quarrypgx: collation pg_c_utf8: …`: the database lacks the collation. Check `SHOW server_encoding`, which must be `UTF8`, and `SHOW server_version`: the provider runs on PostgreSQL 19, and a release before 17 has no `pg_c_utf8`.
- `quarrypgx: reading the server's version: failed to connect to …`: the server is unreachable within `connect_timeout`, or refused the credentials; `quarrypgx: reader: …` is the same of the reader's server (`reader.dsn`, `reader.connect_timeout`), and `quarrypgx: reader: the server is CockroachDB, …` a reader DSN that reaches a CockroachDB cluster.
- `quarrypgx: reader.dsn: …` and `quarrypgx: reader.max_conns: …` name the reader's settings as the pool's are named.
- A read that misses a write the caller just made is a replica behind the primary: read it with `quarry.Primary()` ([read replicas](../reference/postgresql.md#read-replicas)).
- A `quarry.ErrCommitUnknown` means the `COMMIT` went unanswered: look for a dropped connection, a server restart or failover, or a commit slower than the settle timeout (synchronous replication waiting on a standby); the update may have been applied, so read before retrying.
- A `quarry.ErrProviderMismatch` means a resource was given a transaction another provider began or of another kind (`In`), or related to a target built on another provider; build every resource of the database on its one provider.
- A `*quarryerr.StatementError`'s `Table` and `Statement` say which statement failed; log them as attributes.
- A `quarry.ErrUpdateBatchTargets` means a batch named a key that is missing, deleted, another tenant's, outside the policy or at another revision; nothing was written.
- A `55P03` or a lock wait on an update is another transaction holding the target rows (`Current`, `Lock` and relation-only owners lock them); keep those transactions short.
- `no such savepoint` / `25P01` on `quarrypgx_update`: the transaction the resource runs in ended under the update (a `COMMIT` or `ROLLBACK` from another goroutine on the same transaction).
- A `42703` (undefined column) means the table and the columns `T`'s fields compile to (the column tag, else the column convention over the JSON name) disagree.
- A `42804` `collations are not supported by type <name>` is a string field or key held in an enum column where quarry orders strings by code point (`COLLATE pg_c_utf8`). It does so in a sort, a range comparison, a keyset, an include's owners or targets, the key order an update of several rows locks in.
- Equality, `$in` and writes take an enum's labels; to order them, hold them in a text column with a `CHECK`, or a domain over text.
- A list whose total, facets or includes disagree with its page under load is the per-statement snapshot; list with `quarry.OneSnapshot()`.
- A `quarry.ErrSnapshotIsolation` is that list in a `READ COMMITTED` transaction: run it outside the transaction, or begin the transaction `REPEATABLE READ`.
- `does not support a write behind PgBouncer in statement pooling mode`, or `one snapshot (quarry.OneSnapshot)` in place of `a write`, is a transaction behind PgBouncer in statement mode, which the provider detects from PgBouncer 1.26 on and refuses before it sends anything. Behind an older one, which reports no pooling mode, PgBouncer refuses it: `transaction blocks not allowed in statement pooling mode`. For either, use transaction mode or a direct connection; a list also runs without `OneSnapshot`.
- A `22021` (`invalid byte sequence for encoding "UTF8"`) or `22P05` (`unsupported Unicode escape sequence`) is text holding invalid UTF-8 or U+0000 that quarry never read as request text. quarry refuses both in request values, keys and patches (`corevalue.CheckText`), so look at the values the server supplies, such as a policy constraint, a stamp or an `AcceptParams` parameter the handler binds itself.

## Failure modes

### Open and New refusals

- `quarrypgx.Open`:
  - A setting out of its range, an empty DSN, one of another database (a `cockroach://`, `cockroachdb://` or `crdb://` URL is refused naming [`quarrycrdb`](../../quarrycrdb/README.md), CockroachDB's provider), one pgx does not read, one that carries a key a setting holds ([DSN keys](../../quarrypgx/README.md#dsn-keys)), and `sslmode=disable` beside `quarrypgx.TLSConfig` are refused before connecting. The refusal names the setting and never quotes the DSN: `quarrypgx: dsn: empty`, `quarrypgx: max_conns: 0: must be at least 1`.
  - A pool configuration pgx refuses is `quarrypgx: opening the pool: …`, which the checks before it leave for a rule a later pgx adds; pgx opens connections lazily, so an unreachable server is `quarrypgx.New`'s.
  - Then whatever `New` refuses, with the pool closed.
- `New`:
  - A nil pool, or a settle or catalog timeout that is not positive, is refused before any statement.
  - A CockroachDB server, which answers PostgreSQL's protocol and would run the provider's SQL with other results, is `quarrypgx: the server is CockroachDB, not PostgreSQL; open it with quarrycrdb`.
  - A database without the collation is `quarrypgx: collation pg_c_utf8: …; the provider runs on PostgreSQL 19, in a database encoded UTF8`.
  - An unreachable one is `quarrypgx: reading the server's version: …`.

### Catalog check refusals

- A resource's first request reads the catalog on a pool connection of its own, inside a transaction too. On a pool whose last connection the application's transactions hold, that read waits for a connection for up to `catalog_timeout` and then fails at `acquire` (`quarry: <table>: acquire: context deadline exceeded`). Call `Provider.Check` at startup so no request has to read the catalog.
- A declaration the schema contradicts, which `Provider.Check`, or the resource's first request, refuses:
  - A column PostgreSQL declares an enum (directly or through a domain) that the resource declares none of, an enum the resource declares of a column that is none, and an enum of other labels or another order: each a `*quarryerr.EnumMismatchError`, cached for the resource's life. For example `quarry: devices.level: enum labels (low, high) differ from the database's device_level (low, medium, high) in members or order`.
  - A key that does not hold every column of the primary key, or of a valid unique index over every row of `NOT NULL` columns: a `*quarryerr.DeclarationError` naming the table's unique indexes ([a key the schema holds unique](../guides/keys.md#a-key-the-schema-holds-unique)), cached alike.
  - A declared `quarry.Unique` no unique index of the table holds, under its name and over its columns, without a predicate or an expression: a `*quarryerr.DeclarationError`, cached alike. For example `quarry: gadgets: declares Unique("gadgets_sku_key", "sku"), which table gadgets does not hold: its unique index gadgets_sku_key is over (sku, name)`.
  - A table the catalog lacks is `quarry.ErrTableNotFound`, and a column the resource's statements name that its table lacks `quarry.ErrColumnNotFound` (`quarry: devices: table devices: column version: the table has no such column`, the name compared exactly, as statements quote it), neither cached.
- A read of the catalog that fails is the `catalog` or `constraints` statement's, or its `acquire`'s, error below, and is read again by the next `Check` or request.

### Statement and constraint failures

- A statement error: a `*quarryerr.StatementError` naming the table and the statement (`quarry: devices: owner: …`); `errors.As` reaches it and the pgx/PostgreSQL error under it (`*pgconn.PgError`). In pgx's default mode a batch prepares every statement first, so a bad column fails there. The statement's name is the failed stage's ([stage names](observability.md#stage-names)).
- Invalid or lossy stored JSON: the decoding or key-validation error, inside the statement's `quarryerr.StatementError` with the column it names.
  - No partial page or returned row slice is exposed, and a write's error means nothing it wrote is kept, unless it is `quarry.ErrCommitUnknown`. A write whose returned row fails to scan is one: its `COMMIT` was sent with its last statement. Under a savepoint it is rolled back.
  - A document's `json` or `text` column holding text that is not JSON also fails an update's change predicate (`SkipUnchanged`), which reads the column as `jsonb`, with `invalid input syntax for type json` (`22P02`), and so does a merge or member write into it. An update that writes the document whole without skipping unchanged rows replaces it.
  - A document number outside `numeric`'s range in such a column, stored or written (`1e200000`), fails the same way with `value overflows numeric format` (`22003`), as a value its column cannot hold, below.
- A write a constraint refuses: a `*quarryerr.ConstraintError` under the statement's `*quarryerr.StatementError`. PostgreSQL reports no row of a statement of several: a create's is found by a read after the rollback for a unique constraint ([what a conflict returns](../guides/write-rules.md#what-a-conflict-returns)) and by its values for one its column cannot hold, and `Index` is `-1` otherwise. Nothing the write wrote is kept, and a transaction it runs in stays usable. It is classified by SQLSTATE:
  - `23505` a unique constraint or the key (`quarryerr.ConstraintUnique`, matching `quarry.ErrConflict`), named by the declared `quarry.Unique` whose name PostgreSQL reports, or as the key by the key's constraint the catalog check read. `Members` holds the members whose values are held.
  - `23503` a foreign key (`quarryerr.ConstraintReference`) and `23514` a check (`quarryerr.ConstraintCheck`), named as PostgreSQL names them. A foreign key of the resource's table or of a pair table it writes has its `Columns` and `Members` too, from the constraints the catalog check read; one of another table, which a delete is refused by, or of a provider opened with `SkipCatalogCheck`, has its name alone.
  - `23502` a column that takes no `NULL` (`quarryerr.ConstraintNotNull`), its `Columns` the column PostgreSQL reports and its `Members` the member a body of the write gives that column's value by, which `exchange.Coded` answers E2124 ([a member without a value](../guides/creates.md#a-member-without-a-value)).
  - `22001` a string longer than its column's length, `22026` a bit string of another length, and `22003` a number outside its column's range (`quarryerr.ConstraintRange`). PostgreSQL names no column or row for these: `Columns`, `Members` and `Index` are the value quarry finds its column cannot hold ([a value its column cannot hold](../guides/creates.md#a-value-its-column-cannot-hold)).
    - Members named: the request's, answered 422 E2138. Compare the column's type with what clients send, and declare the field's `maxlen`.
    - No member: the server's, answered 500. Check the value the server fills `Columns` with. With no column either, look for a version or counter at the end of its type (`smallint`, `integer`) and widen it.
  - `54000` a value too long for an index entry, a row or a text search vector, by the routine PostgreSQL names as its source (`quarryerr.ConstraintRange`). `Members` are told by their length ([a value past a size limit](../guides/creates.md#a-value-past-a-size-limit)).
    - Answered 422 E2138: declare the field's `maxlen`, or index a prefix or a hash of the column (`left(body, 500)`, `md5(body)`) where no query needs the whole value.
    - From a search, which is a read and no violation: a stored text is past the vector's limit and no index refused it ([search](../reference/postgresql.md#search)).
    - From any other source, such as transaction IDs running out, it is the server's failure and no `ConstraintError`.
  - A `DEFERRABLE` constraint PostgreSQL checks at the `COMMIT` is classified there as at a statement, under the commit's `*quarryerr.StatementError`: a stored key is `quarry.ErrConflict` and 409 E2093 either way.
    - The error names the resource whose write it was, and the row for a create of one.
    - A transaction the caller holds may have written several resources. Its `Commit` names the table and the constraint as PostgreSQL does.
- Any failure inside a write (`Create`, `Replace`, `Update`, `UpdateBatch`, `Delete`, `Restore`), a cancellation included: the transaction (or savepoint) rolls back everything the write wrote, and a transaction the resource runs in stays usable.

### Unknown commits and serialization

- A `COMMIT` whose outcome is unknown is `quarry: devices: commit: commit outcome unknown: …`, which matches `quarry.ErrCommitUnknown` (`errors.Is`), and the update may have been applied. Read the rows back before retrying a write that is not idempotent. The cases:
  - The connection lost, or the settle timeout run out (or, for the application's transaction, `Tx`, the context of its `Commit` ended), while it was in flight. A write's `COMMIT` is sent with its last statement, so that covers a connection lost while the statement runs.
  - A `FATAL` that ended the session.
  - A row the write returned that could not be read, its `COMMIT` already sent: the write is most likely applied, and the read's error is under `quarry.ErrCommitUnknown`.
  - An answer of `40003` (statement completion unknown).
- A one-snapshot list's (`quarry.OneSnapshot`) `COMMIT`, which ends its last batch, is marked the same way, but the list wrote nothing: only its reads went unconfirmed, and running it again as it is is sound.
- A `COMMIT` PostgreSQL refused with any other `ERROR`, or one pgx never sent, rolled back and kept nothing:
  - A deferred constraint's is its `*quarryerr.ConstraintError`, as at a statement.
  - A serialization failure is `quarry.ErrSerialization`.
  - `57014`, from a cancel request during its deferred triggers, is an ordinary error.
- A serialization failure (`40001`, under `REPEATABLE READ` or `SERIALIZABLE`) or a deadlock (`40P01`), at a statement or at `COMMIT`, also matches `quarry.ErrSerialization`: nothing was kept, and running the whole transaction again may succeed.
  - By default the provider runs nothing again itself (`max_attempts` 1).
  - Given a retry policy (`Retries`, `max_attempts` above 1) it runs a write or a one-snapshot list in a transaction of its own, and a `Provider.Transact` function, again from its start, and the last attempt's failure is `quarrypgx: 3 attempts: quarry: devices: …`, which still matches `quarry.ErrSerialization` ([retries](../reference/postgresql.md#retries)).

### Panics and cancelled contexts

- A panic while the update runs — a type's own `UnmarshalJSON` as a row is read: the rest of the batch is read and the panic goes on to the caller, leaving the connection idle and a transaction the resource runs in usable. The transaction (or savepoint) rolls back, unless the batch was the write's last and held its `COMMIT`, which then ran.
- A batch chunk whose targets are not exactly its keys: `quarry.ErrUpdateBatchTargets`, before any owner statement; the transaction rolls back.
- Context cancelled or past its deadline: pgx's context error; nothing is retried.
  - A write whose context ends while its last batch runs has the database cancel the statement, and fails with the context's error and nothing kept. Once its statements have been answered, the write commits (or releases its savepoint) whatever the context does since, and reports success.
  - A cancel can also reach a `COMMIT` that is already running ([the last batch](../internals/pgx-transport.md#the-last-batch)): PostgreSQL rolls the write back and says so, and CockroachDB's answer leaves it `quarry.ErrCommitUnknown`.
  - Each settling statement sent alone — `COMMIT`, `ROLLBACK`, `RELEASE SAVEPOINT`, `ROLLBACK TO SAVEPOINT` — runs under the context's values without its cancellation, bounded by the settle timeout. So do the `COMMIT` and `ROLLBACK` of a transaction the provider began (`Provider.Begin`, `Provider.Transact`): once its `Commit` is called, or its `Transact` function returns, it commits whatever the context does since.
  - The application's transaction (`Tx`) commits and rolls back under the context its call is given.
