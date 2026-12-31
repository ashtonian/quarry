# SQLite provider

How [`quarrysql`](../../quarrysql/README.md) runs a resource's requests on SQLite: the release it needs, the statements and transactions each request takes, how rows are read, how a constraint violation is named and what a write stores. Read it to know what a request does to the database.

- **Settings** are in [`quarrysql`'s configuration](../../quarrysql/README.md#configuration).
- **The SQL functions** its statements call are in [SQLite functions](sqlite-functions.md).
- **Running it** is in [Operate quarry on SQLite](../operations/sqlite.md), and its error messages in [SQLite errors](../operations/sqlite-errors.md).

## Supported SQLite

The oldest release quarry's SQLite statements run on is `MinSQLiteVersion`, which [`quarrysql`'s README](../../quarrysql/README.md) states. They need SQLite's JSON functions, which are built in unless a build omits them, and those functions decide the release:

- From 3.45.0 they compare a path's label with a member's name as decoded, so a member encoding/json wrote escaped (`"a<b"`) is the one `$."a<b"` names, where an older release finds none and `json_set` appends a second member.
- From 3.47.0 they read an escaped double quote inside a quoted label, where an older release ends the label there: `$."x\".y"` reads as the members `x\` and `y"`, and `json_set` creates them.

The statements also use:

- The `->` operator (3.38.0), which reads a document member's JSON text.
- Row values (3.15.0: a keyset seek over several keys, `(a, b) > (?1, ?2)`, and a key set of several columns, `(a, b) IN (SELECT … FROM json_each(?1))`).
- `ON CONFLICT DO NOTHING` (3.24.0).
- Window functions (3.25.0).
- `NULLS FIRST` / `NULLS LAST` (3.30.0).
- A materialized common table expression (`AS MATERIALIZED`, 3.35.0: an include's and an expansion's owners and the rows a list's facets count, read once each).
- `unhex` (3.41.0: a decimal key of an owner's listed pairs, which JSON carries as its hex).

An older SQLite refuses those when it prepares a statement; quarry has no fallback SQL for any of them.

`quarrysql.New` enforces the minimum: it reads `sqlite_version()` once and refuses an older library with a `*VersionError` (`Have`, `Need`; `errors.As`): `quarrysql: SQLite 3.46.1 is older than 3.47.0, the oldest release quarry's plans run on`.

Every connection of a `*sql.DB` comes from one driver, and so from one library, so the one check covers them all, and a statement never meets a library that misreads a member name: a JSON Patch writes any document member, `"` and `\` in its name included. `CheckVersion(version)` is the same check on a release string.

| Driver | SQLite it runs |
|---|---|
| `modernc.org/sqlite` | the release it bundles, at the version this module requires |
| `github.com/mattn/go-sqlite3` | the release it bundles: 3.54.1 in v1.14.53 (`SQLITE_VERSION` in its `sqlite3-binding.c`); built with the `libsqlite3` tag, the system's library, which must meet the minimum itself |

`TestDriver_MeetsTheSQLiteMinimum` opens `modernc.org/sqlite` at the version this module requires, checks that the release above is `MinSQLiteVersion` and that the bundled library passes `CheckVersion`, and runs each construct it lists, a label compared as decoded and one holding an escaped double quote included. `TestNew_RefusesAnOlderSQLite` opens the provider over the bundled library with the release it needs raised past the bundled one, and gets the `*VersionError`. The functions run on any release.

## How a request runs

```mermaid
flowchart LR
    res["quarry.Resource (List / Facets / Get / Query / Create / Update / UpdateBatch)"] -->|"composed request, sink"| exec["SQL executor (quarry/internal/sqlexec)"]
    exec -->|"steps: SQL, args, how to read the rows"| conn["database / transaction (this package)"]
    conn -->|"QueryContext / ExecContext, one statement after another"| db[("*sql.DB / *sql.Tx")]
    db -->|"rows, to the sink"| res
    res --> out["filter.Page[T] / quarry.UpdateResult[T]"]
```

What runs, in what order, and what the result holds is the SQL executor's, `quarry/internal/sqlexec`, the same on both SQL providers ([`quarry` code map](../internals/code-map.md)):

- A list's page, count and facets, then its includes.
- A create's inserts, then its pairs and its reread.
- An update's `Current`, `Conflict`, `Lock` and `Owner`, then its relation statements and rereads.
- A batch's every `Current`, then every `Owner`.

The resource composes each request and scans the rows it gets back. This package supplies what is `database/sql`'s: sending each step's statement, handing its rows back to the executor, and holding the transaction.

### Statements

The statements of one step run one after another on the provider's `*sql.DB` (each on a connection the pool hands out) or on the transaction's connection. A step's failure stops the rest and is reported as that step (`quarryerr.StatementError`). Each runs through `database/sql`'s `QueryContext` or `ExecContext`, never a `*sql.Stmt`: on a database opened through a `Connector`, `quarrysql.Open`'s included, the connection keeps the statement it prepared for the next run of the same SQL ([statement cache](../operations/sqlite.md#statement-cache)).

### Lists

A list's page, count and facets, and its includes and expansions once the page's keys are known, each read the database as they find it. So on a pool a write that commits between them can make the total, a facet, an include or an expansion disagree with the page; an expansion's keys and rows are one statement and agree with each other.

- `devices.List(ctx, req, scope, quarry.OneSnapshot())` reads every part on one connection in a read transaction (`BEGIN DEFERRED`), whose first read takes the snapshot the rest read, committed once every row has been read and rolled back when one fails, both past the caller's cancellation.
- In WAL mode a writer commits beside it, unseen.
- In rollback-journal mode the transaction holds the database's shared lock from its first read to its commit, so a writer's `COMMIT` waits for the whole list, up to the busy timeout, rather than for one statement.
- In a transaction the resource runs in (`In`) the list reads there: any SQLite transaction reads one snapshot.

Held by `TestOnDisk_OneSnapshot`: in WAL mode another writer adds a row and a tag between the list's page and its total, which the total, the facets and the includes read without the option and none of them read with it.

### Writes

A write on the provider (a create, replace, update, delete or restore, or a batch) runs in a transaction of its own, begun on a connection taken under the caller's context, so the wait for one keeps its deadline.

- The provider begins it (`BEGIN IMMEDIATE`) and settles it (`COMMIT`, `ROLLBACK`) itself, each without the context's cancellation, which could report a statement that took effect as failed.
- On a resource scoped to a transaction (`In`) it runs under a savepoint (`quarrysql_update`) of that transaction, released once it succeeds and rolled back to otherwise, so a failed write leaves the caller's transaction as it was and usable, unless its failure ended the transaction.
- Either way it settles only once every returned row has scanned: an error — a failed statement, a row that fails to scan, a cancellation — means nothing the write wrote is kept.
- Once every statement has run the write commits (or releases its savepoint) whatever its context does since, and reports success, so an error never hides an applied write.
- SQLite's commit always answers, so `quarry.ErrCommitUnknown` is `quarrypgx`'s alone.

When the write fails:

- A panic while the write runs — a type's own `UnmarshalJSON` as a row is read — rolls the transaction or savepoint back on its way to the caller, so no transaction stays open on the connection.
- A statement can end the whole transaction itself (a trigger's `RAISE(ROLLBACK)`, `SQLITE_FULL`, an interrupt), leaving nothing to roll back.
  - In a transaction of the write's own, the write reports that statement's error alone, and its connection goes back to the pool outside any transaction, an in-memory database on it intact.
  - In a transaction it is scoped to, the write fails with `quarry.ErrTransactionRolledBack`, that statement's error its cause. So do every later request in the transaction and its `Commit`, none of them sent ([transactions](../guides/transactions.md)).
  - `database/sql` does not say whether a transaction is still open, so after a statement fails in one the provider sends `BEGIN`, which SQLite refuses inside a transaction. In the application's own (`quarrysql.Tx`), and in any the application sends statements of its own in (`quarrysql.StatementsIn`), it does so before each write and the `Commit` too, since a statement the application sent may have ended it. No observer stage reports the `BEGIN`.
- A connection a failed `ROLLBACK` leaves inside a transaction is closed rather than returned holding the write lock.

`Provider.Begin` begins and settles its transaction the same way, on a connection it holds until `Commit` or `Rollback`.

### Write transactions

SQLite has no row lock. A write that reads before it writes (a `SkipUnchanged` plan's `Current`, a batch's preimages, a replace's held members, a delete's `lock`) holds its targets only while it holds the write lock from its read to its write, so no other writer commits between `Current` and `Owner`.

- The transactions the provider begins take the lock as they begin (`BEGIN IMMEDIATE`), whatever the connection string says.
- A `*sql.Tx` of the application's own takes it only on a connection that begins transactions `IMMEDIATE` ([transaction mode](../operations/sqlite.md#transaction-mode)).

### Rows

A statement over a resource reads `quarryplan.Columns(res.Table())`, so every row holds `quarryplan.ColumnNames(res.Table())` in order, scanned with `rows.Scan`:

- Each column lands in the field the resource compiled it from: the column tag `core.WithColumnTag` names (default `db`), else the column convention over the field's JSON name; embedded structs are promoted as encoding/json promotes them, and nil embedded pointers are allocated. A field of a column the resource does not read (`quarry.ReadColumns`) stays zero.
- SQLite stores documents and arrays as JSON text: a document or array field (`core.TypeOf`) whose type is not an `sql.Scanner`, and any column declared JSON (`quarry.ColumnType`), is decoded into its field, its presence and member spelling checked: a row whose document fails either is not returned.
  - The decode runs once `rows.Scan` has returned, so a type's own `UnmarshalJSON` runs outside it.
  - SQL NULL leaves the field zero; a JSON `null` is refused for a field that cannot keep it (use `json.RawMessage`).
- A timestamp is the canonical UTC text quarry writes (`corevalue.FormatTimestamp`), parsed into `time.Time` or `*time.Time`; a driver that reads a `DATETIME` column as a `time.Time` hands that over, converted to UTC as on every provider ([timestamps](value-types.md#timestamps)).
- Every other column, and any `sql.Scanner` field (quarry's value types, decimals, UUIDs, `sql.Null*`), is scanned by the driver; the timestamp a `sql.NullTime` or `sql.Null[time.Time]` holds is then put in UTC.

A row that fails to scan fails its statement, and the call returns no rows; in a write it rolls the write back.

## Constraint violations

A write's violation is classified from the driver's error:

- The kind from the extended result code (`SQLITE_CONSTRAINT_UNIQUE` and `_PRIMARYKEY`, `_FOREIGNKEY`, `_CHECK`, `_NOTNULL`) where the driver reports one, as `modernc.org/sqlite` does, so a trigger's `RAISE` of the same text is no violation, and from SQLite's message otherwise.
- The columns, or the name of an index over an expression or of a check, from the message, without the code the driver appends.

How a violation is named:

- A unique violation is named by the declared `quarry.Unique` over its columns, or as the key, a `*quarryerr.ConstraintError` matching `quarry.ErrConflict`, with the members and the row of a create's batch ([what a conflict returns](../guides/write-rules.md#what-a-conflict-returns)).
- A foreign key violation (`quarryerr.ConstraintReference`) names nothing, since SQLite reports neither the constraint nor its columns.
- A `NOT NULL` violation (`quarryerr.ConstraintNotNull`) names the column SQLite reports as `table.column` in `Columns`, and in `Members` the member a body of the write gives that column's value by, which `exchange.Coded` answers E2124 ([a member without a value](../guides/creates.md#a-member-without-a-value)).

A declared length or integer width is no constraint here: SQLite stores a string past `VARCHAR(5)` and a number past `INT4` whole, where PostgreSQL and CockroachDB [refuse both](../guides/creates.md#a-value-its-column-cannot-hold). Declare the field's bound (`maxlen`, `max`) to refuse them on every provider.

## Stored documents and arrays

SQLite holds a document or an array as JSON text and compares it as text, in a unique index too. Every write quarry makes of one, whether a create, an upsert, a replace, an update of one row or a batch, stores the one text of its value, the `parse_canonical` form above:

- A value written whole is put in it before it binds.
- A merge, member write or append has it as the last step of the column's expression.

Two rows that hold equal documents therefore hold one text, and a `UNIQUE` column refuses the second as a `jsonb` one does ([`UniqueDocuments_RefuseEqualValues`, `Documents_StoreOneText`](../../internal/corpus/documents/document_unique.go)).

- A read returns a document's members in name order and its numbers by value: `1.50` is read back as `1.5` and `1e2` as `100`, where PostgreSQL's `jsonb` keeps the scale (`1.50`). No digit of a number's value is lost, whatever its length. Store a number whose trailing zeros matter as a string.
- A float array's element is stored by its value too, `-0` as `0`, since PostgreSQL's `float8[]` holds the two equal. PostgreSQL and CockroachDB keep the sign and a read there returns it, so writing `-0` over `0` in an array changes the row there and not here ([skipping unchanged rows](../guides/updates.md#skipping-unchanged-rows)).
- An append to a float array stores every element anew as the `float64` it is, as `float8[]` holds it and as a Go read returns it. Digits another writer stored past a `float64`'s are rounded then: `[0.1234567890123456789]` becomes `[0.12345678901234568,2]`. An integer array and a document keep every digit.
- An interval, alone or in an array, keeps the units it was written in, since a read returns them. `P1M` and `P30D`, which PostgreSQL's unique index holds equal, are two texts, and a `UNIQUE` column here takes both ([unique constraints](../guides/write-rules.md#unique-constraints)).
- A struct, map or list type that is a `driver.Valuer`, or whose pointer is, writes its own column value, JSON or not, and the column holds what it wrote: `1.10` stays `1.10`.
  - Two columns are the exception ([types that write themselves](struct-tags.md#types-that-write-themselves)): one declared JSON, by `quarry.ColumnType` or by the field's storage tag written out (`storage:"text"`, `"json"` or `"jsonb"`), holds the value's JSON text, and a list in a column declared a native array (`core.SQLTextArray`) its elements as JSON text.
  - An update that skips unchanged rows compares it as stored.
  - A merge patch into such a column, an operation below it, and a filter, sort or facet that reads inside it are refused before any statement, since the text need not be JSON, even where it is: SQLite would read JSON text as a document or an array.
  - Declare the column JSON (`quarry.ColumnType(column, core.SQLJSONB)`, or `storage:"text"` on the field), or a list a native array (`core.SQLTextArray`), and quarry encodes every write, and merges, member writes and those filters reach it.
- A `quarry.DatabaseDefault` fills the column with the text its DDL spells: spell that default in the form above.
- A row that an earlier release of quarry or another writer stored can hold another spelling, which a unique index holds apart from its equal. It reads and filters as the same document, an update that skips unchanged rows leaves it, and the next write of the column stores the one text. [Rewrite such rows](../operations/sqlite.md#rewriting-documents-and-arrays) before relying on a unique index over the column.
