# SQLite errors

Errors and symptoms of the SQLite provider, each with its cause and what to do. For the on-call engineer. Errors every provider shares are in [server errors](server-errors.md), and the catalog check's in [the catalog check](catalog-check.md#when-the-catalog-read-fails).

## Troubleshooting

### Opening the database

- `quarrysql: SQLite 3.x.y is older than 3.47.0`: the driver links, or with mattn's `libsqlite3` tag loads, an older SQLite. Move to a driver release that bundles a newer one, or upgrade the system library; `SELECT sqlite_version()` shows what it runs.
- `quarrysql: dsn: …`, `quarrysql: max_open_conns: …`, `quarrysql: settle_timeout: …`, `quarrysql: catalog_timeout: …`, `quarrysql: reader_max_open_conns: …`, `quarrysql: journal_mode: …`, `quarrysql: synchronous: …`, `quarrysql: cache_size: …`, `quarrysql: mmap_size: …`, `quarrysql: temp_store: …`, `quarrysql: wal_autocheckpoint: …`: `quarrysql.Open` refused that setting; the message says why, and never quotes the DSN.
- `quarrysql: setting up a connection: PRAGMA journal_mode = wal: SQLite keeps this database in delete`: SQLite cannot give this database the mode `journal_mode` names, as a temporary database has no write-ahead log. Put the database in a file on a local disk, or leave the setting out.
- `quarrysql: setting up a connection: PRAGMA journal_mode = …: database is locked (5)`: another connection, of any process, was in the way as `Open` changed the file's journal mode. Leaving WAL mode needs every other connection closed, and fails at once whatever `busy_timeout` is. Entering it needs no other transaction open. Stop what else has the file open, then start again.
- `quarrysql: reader: its main database is not the writer's file` or `quarrysql: reader: the writer's database is in memory, …`: the `*sql.DB` given to `Reader` opens another file than `quarrysql.New`'s, or `New`'s is in memory; open the reader on the writer's file path, or open no reader. Neither quotes a path: compare `SELECT file FROM pragma_database_list WHERE name = 'main'` on both.
- `quarrysql: reader: SQLite …` and `quarrysql: reader: reading …` are the version check's and the file read's, on the reader.
- A type assertion on `sql.Conn.Raw`'s connection that fails (`NewBackup`, `DBStatus`) on `Open`'s database: the connection is the statement cache's wrapper; take the driver's from its `Unwrap()` ([statement cache](sqlite.md#statement-cache)).
- `Statements()` showing `Misses` and `Evictions` that keep rising together: the connections run more distinct statements than `statement_cache_size` keeps, and each compiles its SQL again; raise the size. Steady `Busy`: the same SQL runs nested on one connection (a read inside another's rows), each nested run compiled afresh.
- `attempt to write a readonly database (8)` from the application's own statement on `Database.Reader()`: the reader is `query_only`; write on `DB()`.
- A `-wal` file that keeps growing: a transaction stays open, often a read on the reader that is never ended, and the checkpoint cannot move past it; end it.

### Catalog check failures

- `quarry: items: table items: the database has no such table` (`quarry.ErrTableNotFound`): the catalog check found no schema holding the resource's table. Run the migrations, or fix the table's name (`main.items` names its schema); the next request reads again.
- `quarry: items: table items: column version: the table has no such column` (`quarry.ErrColumnNotFound`): the table predates a column the resource declares, or the tag misnames it. `PRAGMA table_xinfo(items)` lists what the table has; add the column in a migration (`ALTER TABLE items ADD COLUMN …`), or fix the tag; the next request reads again.
- `quarry: owners: declares OnDelete(Restrict) of relation "kids" (the default), which table kids does not hold: …` (`*quarryerr.DeclarationError`): the has-many's rule is not what the related table's foreign keys do. `PRAGMA foreign_key_list(kids)` shows what the table holds. What follows the colon is one of the next three entries.
- `no foreign key of its references …`: add the foreign key in a migration, or declare `quarry.OnDelete(quarry.Orphan)` when the rows are meant to outlive their owner.
- `the connection enforces no foreign key`: `Open` was given `no_foreign_keys`, or the application opened the database without `_pragma=foreign_keys(1)`.
- `its foreign key (…) … ON DELETE X`: declare the rule the key carries out, or change the key's `ON DELETE`.
- `quarry: items: declares PrimaryKey("id") (the default), which table items does not hold: …` (`*quarryerr.DeclarationError`): the key is neither the table's primary key nor held by a unique index of `NOT NULL` columns over every row. Declare the columns of an index the message lists with `quarry.PrimaryKey`, add the constraint in a migration, or declare `quarry.UnverifiedKey()` for a view, which only reads ([a key the schema holds unique](../guides/keys.md#a-key-the-schema-holds-unique)).
- `quarry: items: declares Unique("items_sku", "sku"), which table items does not hold: …` (`*quarryerr.DeclarationError`): no unique index over the declared columns, or a `CREATE UNIQUE INDEX` of another name. `PRAGMA index_list(items)` and `PRAGMA index_info(<index>)` show what the table holds; make the migration and the declaration agree, and restart: the refusal holds for the resource's life.
- `quarry: items: catalog: context deadline exceeded`: the read waited past `catalog_timeout` for a connection transactions held (outside a transaction, or in one on a pool of more than one); raise `max_open_conns` on a WAL database, or call `Provider.Check` before serving.
- `quarry: items: owner: database is locked (517)` (`SQLITE_BUSY_SNAPSHOT`) from a write-only update in a `DEFERRED` transaction: on a pool of one, the resource's first request in it read the catalog there, which began the transaction's snapshot, and another process committed before the update wrote. Call `Provider.Check` before serving, or begin the transaction `IMMEDIATE` (`_txlock=immediate`, as `Open`'s database does).

### Connection and lock errors

- `quarrysql: reading sqlite_version(): …`: `New` could not reach the database: the DSN names a path the process cannot open, or the driver is not registered under the name `sql.Open` used.
- `begin: database is locked (5)` / `SQLITE_BUSY`: another writer held the write lock past the busy timeout. Check the busy timeout (`busy_timeout`; `_busy_timeout` on a database the application opened, which modernc.org/sqlite leaves at 0), then what holds the lock: a long batch, or a transaction the application left open.
- `commit: database is locked (5)`: the database is in rollback-journal mode and a reader's transaction held it past the busy timeout. Nothing was kept. Open it in WAL mode (`Open`'s `journal_mode: wal`, or `_journal_mode=WAL` in the DSN of a database the application opens).
- `owner: database is locked (517)` (`SQLITE_BUSY_SNAPSHOT`): a write in the application's own transaction, begun `DEFERRED`, read and then lost the race to write to another writer, whatever the busy timeout. Begin the application's transactions `IMMEDIATE` (`_txlock=immediate`, as `Open` does) and retry after a rollback ([transaction mode](sqlite.md#transaction-mode)).
- A call that hangs where it should have panicked (a goroutine dump shows it in `(*sql.Rows).close`): the panic came from inside `rows.Scan` — an `sql.Scanner` field's own `Scan` — where `database/sql` holds the rows' lock without releasing it. So closing the rows as the panic unwinds waits forever and the connection is lost. Fix the scanner. A panic anywhere else, a document's `UnmarshalJSON` included, rolls the update back and frees the connection.
- `quarry.ErrTransactionRolledBack` (`the database rolled the transaction back: …`): a statement ended the whole transaction as it failed, and nothing the transaction wrote was kept. The cause after the colon says which.
  - `constraint failed: … (1811)`: a trigger's `RAISE(ROLLBACK)`. Use `RAISE(ABORT)` for a refusal that should leave the transaction usable.
  - `context canceled` or `context deadline exceeded`: SQLite interrupted a write. Give the transaction's writes the transaction's own deadline, not a shorter one each.
  - `database or disk is full (13)`: free space, or raise `max_page_count`.
  - `no transaction is open: a statement the application sent in it ended it`: one of the application's own statements on the `*sql.Tx` failed that way, or was a `COMMIT` or `ROLLBACK`. Its own error, where the application ran it, says why.

### Batch and column errors

- `quarry.ErrUpdateBatchTargets`: a batch named a key that is missing, deleted, another tenant's, outside the policy or at another revision; nothing was written.
- `quarry.ErrProviderMismatch` from `In`: the transaction is another provider's (a `quarrypgx.Tx`); scope the resource to a transaction on its own provider.
- `no such column` means the table and the columns `T`'s fields compile to disagree.
- `JSON scan source must be string or []byte` means a document column holds a number or a blob: store JSON text.
- `timestamp text` errors mean a timestamp column holds text quarry did not write; write `corevalue.FormatTimestamp` or declare the column `DATETIME` for a driver that parses it.
- `no such function: parse_decimal` means `Register` ran after a database the application opened itself opened a connection, or not at all; `Open` registers first.
- A build that fails at `contract.go`: quarry and this module are at different releases ([versions](../reference/providers.md#versions)).

## When a function fails

- A connection opened before `Register`, or a database whose driver never registered the functions. quarry never falls back to a rounded comparison or key, a spherical distance, or a comparison of stored text. These fail with SQLite's error:
  - Every statement on a decimal field or an int or float path, and every facet of a number, with `no such function: parse_decimal` (or `parse_decimal_key`, `parse_decimal_float32`).
  - Every geo filter with `no such function: parse_geo_near` (or `parse_geo_in_box`, `parse_geo_covered_by`).
  - Every list of a resource keyed by an inet or cidr with `no such function: parse_network_key`.
  - Every interval filter with `no such function: parse_interval_key`.
  - Every search and `$ilike` filter with `no such function: quarry_fold`.
  - Every update of a resource that declares `UpdatedAt` with `no such function: quarry_stamp`.
  - An update that merges into a document, writes its members or appends to an array, or that skips unchanged rows (`SkipUnchanged`) and writes a column [compared by value](../reference/sqlite-functions.md#change-comparison), with `no such function: parse_canonical`.
- `Register` failing: `quarrysql: registering parse_decimal: a function named "parse_decimal" is already registered` means another package registered that name with modernc.org/sqlite first. The functions before the taken name in `Functions()` are registered and the rest, the collation last, are not, so fix the conflict rather than retrying: `Register` returns its first result on every call. `RegisterOn` fails the same way on a driver that already has a name, and is not memoized: call it once per driver.
- A value that holds no decimal (a JSON boolean, a string with an exponent, text that is no number, a BLOB): NULL from `parse_decimal` and `parse_decimal_key`, so a filter treats it as missing, as `filter.PathValue` does.
- `quarry_decimal_…: want a decimal, got … that holds none`, `… division by zero`, `… digits`: a table's [own expression](../reference/sqlite-functions.md#exact-decimals) met a value it cannot compute, and the statement wrote nothing. Find rows stored before the CHECK with `SELECT … WHERE col IS NOT NULL AND parse_decimal(col) IS NOT col COLLATE BINARY`.
- An interval column's value that holds no interval's ISO 8601 text (PostgreSQL's `1 mon`, a number, a BLOB, `infinity`): `parse_interval_key` is NULL, so no interval filter matches the row, `$ne` and `$nin` included, as for a NULL. Find such rows with `SELECT … WHERE col IS NOT NULL AND parse_interval_key(col) IS NULL` and store each value's canonical text (`rowtype.Interval`'s `String`).
- `parse_network_key: invalid inet "…"` or `parse_network_key: want an inet or cidr value's text, got …`: a list of a resource keyed by an inet or cidr met a key another writer stored as something other than a network value's text, and failed.
  - The function never reads such a key as NULL, which would order its row apart from PostgreSQL.
  - Find the rows by the text the error quotes, or with `SELECT key FROM t WHERE typeof(key) <> 'text'`, and store each value's text.
- A point member that holds no coordinate (missing, JSON `null`, a boolean, an object or array, text float8 rejects such as `1_0`, a value beyond float8's range): the point is NULL, so the geo filter is unknown and `$not` does not select the row.
  - PostgreSQL and CockroachDB read it the same way. Find such rows by the member's stored text and correct it.
  - A member holding `NaN` or `Infinity` is a coordinate, and its point is near, in and on nothing.
- `parse_canonical: want the comparison kind as text, got …` or `parse_canonical: no comparison kind "…"`: hand-written SQL called the function with a kind `filtersql.SQLite` never passes; the error comes on the first row.
- `parse_canonical: document: decoding the stored document: …` (or `array:<type>: …`): a merge, a member write, an append or a statement with the change predicate (`SkipUnchanged`, `patchsql.WithChangePredicate`) met a row whose document or array column another writer filled with text that is not JSON, or not valid UTF-8. Nothing was written.
  - A resource's update that skips unchanged rows of an untyped document usually fails first, reading its targets (`quarry: <table>: current: column <col>: …`).
  - Find the rows with `SELECT … WHERE json_valid(col) = 0`, then repair the value, or write it with an update that does not skip unchanged rows, which replaces it.
  - PostgreSQL fails the same statement with `invalid input syntax for type json`.
- `parse_geo_near: geo: decode point: …`: the stored point is not JSON (`json()` in the plan reports malformed JSON first).
- `want the point's member names as text`, `want the point as JSON text`, `want a number for operand n`, `parse_geo_covered_by: want the polygon as a WKB blob` or `geo: want a little-endian one-ring polygon WKB`: hand-written SQL called a geo function with arguments `filtersql.SQLite` never binds.
  - The operands are checked before the point, so the error comes on the first row, a NULL point's included.
  - The dialect passes `json(column)`, the member names as text, numbers, and the polygon `geo.AppendPolygonWKB` writes.

## Statement names

A statement's failure is a `*quarryerr.StatementError` naming it, wrapped once with the table: `quarry: devices: owner: …`, `quarry: devices: include tags: …`. The name is the failed stage's ([stage names](observability.md#stage-names)), on every provider. `errors.As` reaches it and the driver's error under it.
