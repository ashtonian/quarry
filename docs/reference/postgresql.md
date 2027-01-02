# PostgreSQL provider

How [`quarrypgx`](../../quarrypgx/README.md) runs a resource's requests on PostgreSQL: the batches and transactions each request takes, what a list's parts agree on, when a transaction runs again, where reads go with a replica, and how it binds values, searches and estimates totals. Read it to know what a request does to the database.

- **Settings** are in [`quarrypgx`'s configuration](../../quarrypgx/README.md#configuration).
- **Running it** is in [Operate quarry on PostgreSQL](../operations/postgresql.md), and its errors in [PostgreSQL errors](../operations/postgresql-errors.md).
- **CockroachDB** runs over the same pgx transport: the [CockroachDB provider](cockroachdb.md).

## Supported PostgreSQL

The CI job `quarry-postgres` runs the integration tests and the corpus on PostgreSQL 19 with PostGIS 3.7, the release `make quarry-postgres-up` pins by digest, directly and through PgBouncer in transaction and in statement pool mode. No other release is tested.

The database must be encoded UTF8. String sorts, keyset seeks and string ranges compile under its `pg_c_utf8` collation, which orders by code point, and `quarrypgx.New` refuses a database without it ([Open and New refusals](../operations/postgresql-errors.md#open-and-new-refusals)). Index a sorted text column under the same collation ([index and query design](../operations/indexes.md)).

## How a request runs

```mermaid
sequenceDiagram
    participant H as HTTP handler
    participant R as quarry.Resource (on the provider)
    participant E as SQL executor (quarry/internal/sqlexec)
    participant P as quarrypgx provider
    participant PG as PostgreSQL (pgx pool)
    H->>R: ParseList(query), List(ctx, req, Scope)
    R->>E: the composed list, with its sink
    E->>P: Send: page, count, facets
    P->>PG: one batch
    PG-->>P: rows, total, facet rows (batch closed)
    P-->>R: rows scanned through the row contract, into the sink
    E->>R: the page's keys (sink)
    E->>P: Send: one include read per relation, for the page's keys
    P->>PG: one batch
    PG-->>P: (owner, target) pairs
    R-->>H: *filter.Page[T]: items, page_info, _relations, facets
```

### Statements and rows

- Statements to the pool through `SendBatch`, and for a write through `Begin` (a transaction of its own) or `Exec` of a savepoint (in a transaction the resource runs in). Statement text and arguments come only from the resource's plans.
- Rows scan through the resource's row contract (`quarryplan.RowScanner`): each column into the field the resource compiled it from — the column tag `core.WithColumnTag` names (default `db`), else the column convention over the field's JSON name, with embedded structs promoted as encoding/json promotes them and nil embedded pointers allocated.
  - Columns omitted by `quarry.ReadColumns` stay zero.
  - A `quarry.ReadExpr` column scans its expression's value under its column name.
  - Declared JSON storage, the columns PostgreSQL types json or jsonb (`quarryplan.ScanJSON`, from the result's type OIDs) and, for a resource's own reads, a document pgx reads from no text in a column it types text use the checked JSON decoder described below ([json and text columns](value-model.md#documents-in-json-and-text-columns)).
  - A `timestamptz`, which pgx reads in the process's local zone, lands in UTC, in a nullable wrapper such as `sql.NullTime` and in an array too ([timestamps](value-types.md#timestamps)).

### An idle connection

The pool pings a connection that has been idle for longer than `ping_idle_time`, 1 second by default, before it gives it to a request. The ping is a round trip of its own, so a list or an update that takes one round trip on a connection just used takes two there, whatever its statements. A service that serves less than a request a second on each connection pays it on most requests.

It finds a connection the server or a proxy closed while it sat idle, which the pool then replaces before a request fails on it. [`ping_idle_time`](../../quarrypgx/README.md#configuration) says when to raise it. A pool the application builds for `New` has pgx's default, also 1 second, unless it sets `ShouldPing`.

## List consistency

The page, count (or estimate) and facet statements run in one batch, one round trip. The page's statement also reads its rows' includes and expansions, so they agree with the page ([a page and its relations](../internals/pgx-transport.md#a-page-and-its-relations)). On a pool each statement sees its own snapshot, so a write that commits between two can make the total or a facet disagree with the page.

Three things take a second round trip, on the connection the first took:

- The rows of a longer path (`commands.receipts`), one for each relation past the first, once the rows that own them are read.
- The count that follows a small estimate ([estimated totals](#estimated-totals)).
- The includes and expansions of a get that locks its rows (`quarry.ForUpdate`), read once the locks are held, so they hold what was committed while it waited. So do those of a resource whose key column and the relation's are of types that do not compare alike, such as a `uuid` key paired in a `text` column.

`devices.List(ctx, req, scope, quarry.OneSnapshot())` reads every part from one snapshot. On the pool it reads in a `REPEATABLE READ READ ONLY` transaction whose `BEGIN` leads the first batch and whose `COMMIT` ends the last, so it costs no extra round trip (an empty page that asks for includes sends the `COMMIT` alone). The connection is held from the first batch to the last.

A list whose batch fails — the first, the last or the only one — rolls its transaction back under the settle timeout before the connection returns to the pool; a connection whose rollback goes unconfirmed is discarded by the pool, which ends the transaction with the server's backend.

A cancelled list ends its transaction either way pgx handles a cancellation:

- Under pgx's default the connection closes, and the pool discards it.
- Under `pgconn.CancelRequestContextWatcherHandler` the server cancels the statement (`57014`, which the error carries rather than `context.Canceled`), and the transaction is rolled back and the connection kept.

In a transaction the resource runs in (`In`):

- It reads there when the transaction is `REPEATABLE READ` or `SERIALIZABLE`, whose snapshot is the transaction's own.
- At `READ COMMITTED`, which `Provider.Begin` and pgx's `Begin` give, it is refused with `quarry.ErrSnapshotIsolation` (`quarry: devices: snapshot: the transaction takes a snapshot per statement, not one for the list (READ COMMITTED)`) before any row is returned, and the transaction stays usable.

The isolation check (`SELECT current_setting('transaction_isolation')`) leads the list's first batch. `TestList_OneSnapshot` holds it: a writer that deletes a row and adds a label between the list's total and its facets changes the facets and the includes without the option, and nothing with it.

## How a write runs

`Update` returns a `quarry.UpdateResult`:

- `Changed`, the target rows whose columns the update wrote, stamped and counted.
- `Unchanged`, the target rows it left — every row of a plan that assigns no column (an empty patch reads its targets, a relation-only patch locks them) and, under `SkipUnchanged`, the rows the patch already described.
- `Missing`, the target's keys that named no row the update reaches.
- `RelationRows`, the junction rows its membership changes deleted and inserted, zero when none changed.

Emit a per-row event for `Changed` and a membership event when `RelationRows` is not zero.

Every write runs:

- In a transaction of its own on a pool or connection: `BEGIN` leads its first batch and `COMMIT` ends its last, so an update of columns alone is one round trip.
- Under a savepoint (`quarrypgx_update`) in a transaction the resource runs in (`In`), so that transaction can still roll it back. The `SAVEPOINT` leads its first batch and the release ends its last, once the connection has prepared the write's statements.

A write changes the relation memberships of the rows the owner statement returned only (changed, then unchanged), never the requested keys.

For a resource with [computed columns](../guides/response-fields.md#computed-columns) it then reads those rows again, in the batch that changes the memberships and after the changes, so a column over a relation's pairs returns them as the update left them rather than as the owner statement read them. Each row keeps its side of the split.

A [`SkipUnchanged`](../guides/updates.md#skipping-unchanged-rows) plan sends `plan.Current` and then the guarded `UPDATE` in one batch of the update's transaction: `Current` locks every target first, the update writes only the rows it changes, and the rows `Current` read and the update did not return are exactly `Unchanged`.

`UpdateBatch` runs in one transaction (a savepoint in a transaction the resource runs in): `BEGIN` and every chunk's `Current` in one batch, locking its targets in key order, each checked against its keys; then every one of `Owners` in a second batch. `Changed` are the rows the owners wrote, in key order; `Unchanged` the locked rows a `SkipUnchanged` owner left.

What runs, in what order, and what the result holds is the SQL executor's (`quarry/internal/sqlexec`), shared with [`quarrysql`](../../quarrysql/README.md); the resource composes each request and scans the rows it gets back.

What is pgx's — the batches the statements are pipelined in, the rows' JSON column types, the transaction or savepoint and how each is settled, and which failures are `quarry.ErrSerialization` or `quarry.ErrCommitUnknown` — is [`quarry/internal/pgxconn`](../../internal/pgxconn/README.md), shared with [`quarrycrdb`](../../quarrycrdb/README.md). This package holds PostgreSQL's dialect and settings, and the server and collation checks.

## Retries

PostgreSQL aborts a transaction it cannot order among concurrent ones with `40001` (`could not serialize access`), which only `REPEATABLE READ` and `SERIALIZABLE` raise, and one it chooses to break a deadlock with `40P01`, at a statement or at `COMMIT`. Either kept nothing, and quarry marks both `quarry.ErrSerialization`.

Under `READ COMMITTED`, PostgreSQL's default, quarry's own writes lock the rows they target in key order and do not deadlock on each other ([operations](../operations/postgresql.md)). An abort that remains involves:

- A writer that locks rows in its own order.
- A trigger that raises one.
- Sessions whose `default_transaction_isolation` (the DSN, the pool's `RuntimeParams`, the role's or the database's) is stricter, under which `40001` is routine.

By default the provider runs each transaction once (`DefaultMaxAttempts`, `max_attempts` 1) and returns the abort, so the caller decides: served through `quarryhttp`, it is answered `503` E2128 with `Retry-After` ([failures](../operations/http-binding.md#failures-no-route-answers)). One attempt is the default because a later one runs an application's `Provider.Transact` function again from its start, with whatever it does outside the transaction. Given a retry policy (`Retries`, or `max_attempts` above 1, with `retry_backoff` and `retry_backoff_max`) it runs the transaction again as [`quarrycrdb`](cockroachdb.md#transactions-and-retries) does by default, through the pgx transport they share:

| Where it runs | With a retry policy | What is kept | Tested by |
|---|---|---|---|
| A write in a transaction of its own (`Create`, `Replace`, `Update`, `UpdateBatch`, `Delete`, `Restore`, on a pool) | Run again from its `acquire`, on a connection and in a transaction of its own, after `40001` or `40P01` at any statement or at its `COMMIT`, up to `max_attempts`, after a jittered wait; never after a `COMMIT` whose outcome is unknown, as the write may have been applied | Nothing of an aborted attempt | [`TestRetries_RunAnAbortedWriteAgainToSuccess`, `TestRetries_StopAtTheirBound`, `TestOpen_TakesTheRetryPolicyFromItsConfig`](../../quarrypgx/retry_integration_test.go) |
| A one-snapshot list on a pool (`List` with `quarry.OneSnapshot`) | Run again after an abort at any statement or its `COMMIT`, and after a `COMMIT` whose outcome is unknown, which leaves only its reads unconfirmed | Nothing: the list writes nothing, and the next attempt reads into an empty page | The transport's verdicts ([`TestDB_AttemptsReportWhetherEachMayRunAgain`](../../internal/pgxconn/again_test.go)); the retry on CockroachDB ([`TestList_OneSnapshotRetriesSerializationFailures`](../../quarrycrdb/snapshot_integration_test.go)) |
| An application's function run by `quarry.Provider.Transact` | Run again whole, from its `begin`, in a new transaction, whether quarry's statement was aborted or the application's own (`quarrypgx.StatementsIn`) | Nothing of an aborted run: the function must do nothing outside its transaction that another run would repeat | [`TestRetries_RunTheApplicationsTransactionWholeOrNotAtAll`](../../quarrypgx/retry_integration_test.go) |
| A write in a transaction the application holds (`Tx`, `Provider.Begin`) | Returned at once as `quarry.ErrSerialization`; never run again | The application's transaction is the unit to roll back and run again | [`TestRetries_RunTheApplicationsTransactionWholeOrNotAtAll`](../../quarrypgx/retry_integration_test.go) |

On the first row the result is the committed attempt's, and an observer sees each attempt's stages under its number. Once the attempts run out the error says how many ran (`quarrypgx: 3 attempts: …`).

Without a policy, `TestRetries_ByDefaultAnAbortedTransactionRunsOnce` holds the default: one attempt of a write and of a `Transact` function, the abort returned, and the write sent again by the caller succeeding. The tests raise the aborts from triggers, the first few times each fires: a `BEFORE UPDATE` trigger at the statement, a deferred constraint trigger at `COMMIT`.

Turn a policy on where aborts are expected: sessions at `REPEATABLE READ` or `SERIALIZABLE`, or tables other writers lock out of key order. Give each request a deadline that covers `max_attempts` attempts and their waits; a request whose context ends runs no further attempt (`quarrypgx: waiting to retry after attempt 2: …`). A write that exhausts its attempts is contended on the same rows: shorten the competing transactions, or make them lock in key order, before raising `max_attempts`.

## Read replicas

A provider opened with a reader (`Reader`, or `reader.dsn` through `quarrypgx.Open`) runs every read outside a transaction on the reader's pool, and everything else on the pool `quarrypgx.New` was given. [Reader handles](providers.md#reader-handles) lists which request goes where.

- A one-snapshot list's transaction (`quarry.OneSnapshot`) is `REPEATABLE READ READ ONLY`, which a hot standby serves.
- A write is never sent to the reader, whose sessions may refuse every write (`default_transaction_read_only`), as a standby's do.

A replica applies the primary's commits after they return, so a read on it may miss a write committed a moment before, the caller's own included. Read what must follow a write with `quarry.Primary()` (`devices.Get(ctx, req, key, scope, quarry.Primary())`), or in the write's transaction. The reader's lag is the replica's (`pg_stat_replication.replay_lag` on the primary); quarry neither measures nor bounds it.

A long read on a hot standby can be cancelled by the replay of a change its snapshot still needs: `canceling statement due to conflict with recovery` (SQLSTATE `40001`, which the error carries as `quarry.ErrSerialization`). Turn on `hot_standby_feedback` on the standby, or raise `max_standby_streaming_delay`, or read that request with `quarry.Primary()`.

Every stage run on the reader reports `observe.Stage.Reader`, its `acquire` included, so the reader's pool saturation and failures are told apart from the writer's ([observe stages](../operations/observability.md)).

`TestCorpus/Reader_ServesReadsOutsideATransaction` holds the split on a reader whose sessions refuse every write; `TestOpen_OpensTheReadersPool`, `Open`'s pools and their limits.

## Execution modes

Every argument that carries a field's value binds as a `string`, but a `bytea` column's bytes and the typed arrays of [a batch or a key set](#sets-and-key-sets):

- Its canonical text, or for a set or an array one array literal of its elements' canonical text.
- An array literal is written as PostgreSQL writes an array (`{a,"b c","d\"e"}`: an element quoted where it is empty, spells NULL or holds a delimiter, a brace, a quote, a backslash or white space).
- The string is typed by the column it is compared with or written to, or by the cast the statement gives it where no column types it (`::jsonb` for a document, `::numeric` for a decimal path or a range facet's bound, `::double precision` for a geo coordinate), and as a wider type where [its column is narrower than its field](providers.md#a-number-past-a-narrower-column).

pgx sends a string in the text format, which every type reads, without trying the binary format first: a `[]string` bound to an array of another type (`bigint[]`, `uuid[]`) it would encode in binary, fail, and format the whole slice into the error it discards before sending the text.

Under the simple protocol the literal is written into the statement untyped, so an update's change predicate (`SkipUnchanged`) compares a text array column's text with the literal's own, which is the column's when it holds those elements.

So every pgx `QueryExecMode` runs them, and the column's own input reads each value as `$eq` and a write bind it in every mode:

- A date or an integer a text column holds is found and written as its text.
- A float as the shortest text that reads back as the same float64.
- NaN and the infinities as `float8` spells them.
- A timestamp at the microsecond PostgreSQL rounds its text to.

A row reads the same in every mode too. Where the server sends binary values (`cache_statement`, the default, `cache_describe` and `describe_exec`), a UUID, a decimal, and a date, time, interval, network or MAC address of [`rowtype`](value-types.md#time-interval-and-network-values) is read from the binary value, without its text. In `exec` and `simple_protocol` the server sends text, which the field's `Scan` parses: several allocations a value more.

Tested by:

- `TestEveryExecMode` runs a list walk and an update in each.
- `TestListPartial_WalksInEveryExecMode` runs a list under a field mask.
- `TestBatchWrites_StoreTimesAsSingleWritesDo` holds a batch's dates, times, timestamps, intervals and lists to what single creates store.
- `TestCorpus/TypedColumns_ReadAlike` reads a value of each type, NULL and what a field refuses among them.
- `TestTypedValues_EveryExecMode` runs an update writing a column of each type, a date into a text column among them, which `$eq` and `$in` then find as they find an integer a text column holds, and a walk over a float key whose cursors carry NaN and the infinities. It sends every statement again through database/sql.

### Sets and key sets

- A set (`$in`, `$nin`, a lookup's `WhereIn`) and a key set of one column bind as one array, which `= ANY` types as the column's array: a set its members' canonical text, and a key set a `uuid[]` or `bigint[]` for a UUID or an integer column and its keys' canonical text for any other.
- A create's and an update batch's rows bind one array per column, typed as the column. Integers, doubles, booleans, dates, times, timestamps, intervals, UUIDs and bytes in columns of those types are sent in binary (as text under the simple protocol, which has no other form), and any other value as its canonical text, cast to the column's type.
- A key set of several columns, an include's or an expansion's owners and a pair table's insert without a target table bind each key column as one array typed as the column (`COALESCE($n, ARRAY[(NULL::<table>).<column>])`). An enum's, a domain's or citext's array is among them, which pgx holds no codec for and sends as text: each key binds as its canonical text, which the column reads.

`TestKeyTypes_EveryExecMode` runs:

- Each relation kind's include and expansion, pair writes with and without a target table, and an update by keys of two columns writing their pairs, which a list includes, over uuid, uuid NOT NULL domain, citext, varchar and int2 keys in each mode.
- The pair writes and an update by one key over enum keys, which a list or an include refuses to order (see Troubleshooting).
- Every statement it sent again through database/sql (pgx's `stdlib`).

### Choosing an execution mode

A list under a field mask (`ListPartial`) selects the columns that mask needs, so each set of masked columns is a statement text of its own. Under the two caching modes each is one more prepared statement or description in the connection's cache, which `statement_cache_capacity` and `description_cache_capacity` bound (512 by default), evicting the least recently used.

A list's page size and offset are written into its statement too, so each value of either is another text: one more round trip the first time a connection runs it, and one more entry in its cache. They are not bound, because the plan depends on them:

- **A bound offset can slow shallow pages.** PostgreSQL costs a generic plan as if the offset skipped a tenth of the rows. After a few deep pages that plan looks the cheaper, and the connection keeps it for every later offset. With the filter and the sort on an index each, 2,000,000 rows and 20,000 of them matching, the page at offset 25 took 3.8 ms before seven pages from offset 9,000 and 66 ms after them. Written, it took 3.1 ms.
- **A bound page size costs planning on every first page.** In the list measured, PostgreSQL planned it on each of 20 runs, where it reused a generic plan for the written one after five. A page by cursor was planned on every run either way.
- **What it costs.** A walk of 100 offsets on one connection took 200 round trips the first time and 100 after that. One of 600 offsets overran the cache, and walking it again took three round trips a page. A client that reads that far pages by cursor, whose values are bound. One that must use offsets needs a larger `statement_cache_capacity`.

CockroachDB prepares them alike. SQLite has no round trip to save, and each value is an entry in [its statement cache](../operations/sqlite.md#statement-cache).

`default_query_exec_mode` chooses the mode `Open`'s pools run every statement in, the reader's with the writer's ([settings](../../quarrypgx/README.md#configuration)). A pool the application builds for `New` has it as pgx's `ConnConfig.DefaultQueryExecMode`.

| `default_query_exec_mode` | pgx's constant | Use |
|---|---|---|
| `cache_statement` (default) | `QueryExecModeCacheStatement` | Recommended: prepared once per connection, binary protocol |
| `cache_describe` | `QueryExecModeCacheDescribe` | Behind PgBouncer in transaction mode with statement caching off |
| `describe_exec` | `QueryExecModeDescribeExec` | No cache; one extra round trip per statement |
| `exec`, `simple_protocol` | `QueryExecModeExec`, `QueryExecModeSimpleProtocol` | Poolers or proxies that cannot prepare; text encoding |

### Poolers and PgBouncer

What each path needs of the connection, and so of a pooler between the provider and the server:

| Path | Runs as | Needs | PgBouncer statement mode |
|---|---|---|---|
| `List`, `ListPartial`, `Facets`, `quarryplan.QueryStatement` | One batch, and a second for what [takes another round trip](#list-consistency); no transaction | Nothing: each statement reads its own snapshot | Runs |
| `List` with `quarry.OneSnapshot()` | `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY` leading the first batch, `COMMIT` ending the last | One server connection for the transaction | Refused before anything is sent (`quarry.ErrUnsupported`) |
| `Create`, `Replace`, `Update`, `UpdateBatch`, `Delete`, `Restore` | `BEGIN` leading the first batch, `COMMIT` ending the last | One server connection for the transaction: an update's `Current` and a delete's `lock` hold every target through the later sends, which keeps an update's changed and unchanged split exact | Refused before anything is sent (`quarry.ErrUnsupported`) |

Use a direct connection or a pooler in transaction (or session) mode for the second and third rows; PgBouncer in transaction mode runs all three in every execution mode, prepared statements included. PgBouncer in statement mode holds a server connection only until the end of a batch, so neither path can run behind it, and nothing is written:

- The provider refuses a write and a one-snapshot list before it sends anything: `quarry: devices: the postgres provider does not support a write behind PgBouncer in statement pooling mode`, and `one snapshot (quarry.OneSnapshot)` in place of `a write` for the list. `errors.Is` matches either to `quarry.ErrUnsupported`.
- It reads the mode PgBouncer 1.26 and later report to each connection at login (`pgbouncer.pool_mode`), so it detects statement mode only on those.
- An older PgBouncer reports none. It refuses the `BEGIN` of a write, or of a list in one snapshot that takes a second batch, and closes the client connection (`FATAL: transaction blocks not allowed in statement pooling mode (SQLSTATE 08P01)`), which the pool discards. A list of one batch, which holds its `BEGIN` and `COMMIT`, runs in one snapshot.

`TestPgBouncer_TransactionModeRunsEveryPath` and `TestPgBouncer_StatementModeRefusesTransactions` run these against PgBouncer 1.26.2 in each mode (`QUARRY_PGBOUNCER_TRANSACTION_DSN`, `QUARRY_PGBOUNCER_STATEMENT_DSN`; [build, run and test](../../quarrypgx/README.md#tests)). `TestUpdate_CurrentLocksHoldToItsEnd` holds the update's requirement: while a guarded update's membership changes wait, the target its owner statement left unchanged is still locked by `Current`.

`pgx.NamedArgs` rewrites whole statements and cannot compose with the plans' positional placeholders; it is not used.

## JSON storage

Declared JSON columns and inferred PostgreSQL JSON/JSONB results decode as typed Go values: a stored JSON string becomes a Go string, and JSON-encoded bytes become the decoded byte slice. Native text, bytea and array columns retain pgx's normal codecs.

SQL NULL leaves the destination field zero. A present JSON document decodes into its field once the row's scan has returned, with custom JSON decoders called once, and its canonical map keys and recognized struct-member names are checked. pgx hands the column's bytes over without copying them first (`pgtype.BytesScanner`), and the scan holds them in a buffer it reuses from row to row.

Lossy spellings such as `{"01":1}` into `map[int]int` are rejected. Custom JSON subtrees, interfaces and `json.RawMessage` retain their documented opaque representation.

A present JSON `null` cannot be represented by a nil map, slice, pointer or interface without losing its distinction from SQL NULL; use `json.RawMessage` to retain that document. A row whose document fails to decode or its key check is not returned: the read fails with an error naming the column. Lists, empty-patch reads and update results use the same decoding boundary.

## Search

A resource searches its `quarry:"search"` fields by substring unless it is built with `quarry.SearchLanguage` ([search and facets](../guides/search-and-facets.md)).

- **Substring**, the default: each field compiles as `$ilike` compiles, `"products"."name" ILIKE $2 ESCAPE '\'` with the query escaped between `%` signs, the fields ORed. `ILIKE` lower-cases by the column's collation, the database's default unless the column declares one ([search folds](capabilities.md#search-folds)):
  - Under `en_US.utf8` and `pg_c_utf8` it finds what every other provider finds.
  - Under `"C"` it folds ASCII letters alone, so `éclair` misses `Éclair`.
  - Under an ICU collation it folds by Unicode's full mapping.

  A trigram index on each searched field serves it, the fields' indexes combined for the OR (`BitmapOr` in the plan):

  ```sql
  CREATE EXTENSION IF NOT EXISTS pg_trgm;
  CREATE INDEX products_name_trgm ON products USING gin (name gin_trgm_ops);
  ```

  Without one, a search reads every row its filter leaves.
- **Stemmed full text**, `quarry.SearchLanguage("english")`: `to_tsvector('english', coalesce("products"."name", '') || ' ' || coalesce("products"."description", '')) @@ plainto_tsquery('english', $2)`, the fields in the order the struct declares them. One GIN index on that expression serves it, written as the statement writes it, with the configuration and the fields in that order:

  ```sql
  CREATE INDEX products_search ON products USING gin (to_tsvector('english', coalesce(name, '') || ' ' || coalesce(description, '')));
  ```

  PostgreSQL limits a row's `tsvector`, which is of all the search fields together, to 1,048,575 bytes: about 110,000 distinct words.
  - **With the index**, it refuses the write of a longer text, [answered E2138](../guides/creates.md#a-value-past-a-size-limit), so every search keeps answering.
  - **Without it**, the text is stored, and every search that reads its row fails with `string is too long for tsvector` (`54000`), whatever it looks for ([`SearchLanguage_BesideATextPastItsLimit`](../../internal/corpus/reads/search_limit.go)). Create the index wherever a text that long can be stored, by quarry or by another writer. `CREATE INDEX` fails while such a row is there: shorten or remove it first.

## Estimated totals

`include_total=estimated` ([totals](../guides/lists.md#totals)) sends `EXPLAIN (FORMAT JSON) SELECT 1 FROM <table> WHERE …`, the count's `WHERE` with its bound values, in the page's batch, in the count's place, and reads the top plan node's `Plan Rows`.

- An estimate at or above the resource's `EstimateThreshold` (10,000 by default) is the page's `total_count`, flagged `total_count_estimated`.
- Below it the count runs in the next batch, beside the includes when the list has any, and the total is exact.

`EXPLAIN` plans the statement without running it, so the estimate costs one planning, whatever the table holds. It runs wherever the count does: in every execution mode and behind PgBouncer in either pooling mode (`TestEveryExecMode`, `TestPgBouncer_StatementModeRefusesTransactions`), and, reading nothing, on a reader.

The planner estimates from the table's statistics, which `ANALYZE` gathers and autovacuum refreshes once enough of the table has changed (`autovacuum_analyze_scale_factor`, 10% of its rows by default).

- *After a bulk load*, run `ANALYZE <table>`: until then the estimate can be far off, and a table never analyzed is estimated from its size on disk alone.
- *A stale estimate* is an estimated total that drifts from `SELECT COUNT(*)` over the same filter by more than the share of rows changed since the last analyze. Check `pg_stat_user_tables` (`last_analyze`, `last_autoanalyze`, `n_mod_since_analyze`) for the table, and analyze it, or lower its `autovacuum_analyze_scale_factor`, if it changes faster than autovacuum keeps up.
- *Correlated conditions* (`category` and `brand`, where one implies the other) multiply their selectivities and underestimate; `CREATE STATISTICS … (dependencies) ON category, brand FROM products` and an `ANALYZE` correct that. A condition the planner has no statistics for (a JSON path, a function of a column, a relation's `EXISTS`) takes a default selectivity, so its estimate tells the order of magnitude at best.

The estimate is never a count: show it as one ("about 1.2M"), and ask for `exact` where a client compares totals.

## Dialect settings

| Field | Type | Default | Description |
|---|---|---|---|
| `PostgresConfig.ContainmentMaxValues` (a resource's: `quarrypgx.ContainmentMaxValues`) | int | `0` (`DefaultContainmentMaxValues`, 256) | Largest `$in` set a jsonb path compares by containment, one GIN probe per member; a larger set joins its members unnested. Negative compares no set by containment (`$eq` still does) |
