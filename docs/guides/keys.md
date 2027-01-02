# Keys

How a resource's key is declared and how it appears in routes, requests, cursors and SQL, for a key of one column or of several. Also what the database must hold unique, and how keys compare, those of a network type among them.

A resource's key is the columns `quarry.PrimaryKey` names, in key order: `"id"` alone unless it names others. The columns must be unique together among the table's rows, and the schema must hold them so ([a key the schema holds unique](#a-key-the-schema-holds-unique)): columns two rows share page one of them out of every list and let an update by key change both. A key of several columns, such as a stock table's `("warehouse_id", "sku")`, serves wherever a one-column key does:

| Where | One column | Several columns |
|---|---|---|
| Lists | The keyset ends on the key column, unless the sort names it | The keyset ends on each key column the sort does not name, in key order and in the sort's direction, so pages are stable under every sort; a cursor minted under another key is refused (E2082) |
| Requests | The key column is a request field, tagged or not, the `TenantColumn` of a table with one row per tenant included, taking `eq`, the ranges and `in` as its type does (`filter.KeyOperators`: no range on a boolean, network or [database enum](../reference/value-types.md#database-enums) key) | Every key column is a request field, each taking its own type's, but the `TenantColumn`: the scope names the tenant, so a filter on it is refused (E2071) unless its field is tagged `quarry:"filter"` |
| A row's key | `Table.Key(item)` is a `quarry.Key` of one value | A `quarry.Key` of a value per column, in key order |
| Updates | `ByID(id)`, `ByIDs(ids...)`, or `ByKey` / `ByKeys` with one-value keys | `ByKey(k)`, `ByKeys(ks...)`; a key of another length than the key is `ErrKeyInvalid`, naming both lengths. One key compiles to the AND of its columns' equalities, a set of keys to the row value of the columns `IN` the set, bound as one parameter whatever its size |
| Update batches | `RowUpdate.Key`: one-value keys | `RowUpdate.Key`: a value per column; rows lock in key order, column by column |
| Keys the server makes | `quarrybind.UUIDv7(rand.Reader)` makes a text or UUID key that orders as its writes do, and `quarrybind.UUIDv4(rand.Reader)` a random one ([which generator fits which database](write-rules.md#which-generator-fits-which-database)), a key beside the tenant column among them | The application's own `quarry.KeyGenerator`: `NewKey` returns a value for each key column but the tenant column |
| Relations | Each correlation is one column | Each correlation pairs a column with each key column, by position ([keys of several columns](relations.md#keys-of-several-columns)); a request names a related row by its key without the tenant column ([keys that hold the tenant](relations.md#keys-that-hold-the-tenant)) |
| Schema document | `"key": ["id"]` | `"key": ["warehouse_id", "sku"]` |

A key column is of any scalar type (`core.IsKeyType`) but an interval: a string, UUID, integer, float, decimal, boolean, date, time of day, timestamp or network value. A document, array, geometry or opaque column has no equality to identify a row by, and `New` refuses it as a key column, naming it.

An interval names no row alike on every backend: a filter compares intervals by value ([interval equality](../reference/value-types.md#interval-equality)), but a key names its row by what the row stores, and `1 mon` and `30 days` are stored as two values.

- A PostgreSQL primary key, which compares by value, holds one of them.
- CockroachDB's index on the bare column holds both, and a lookup of `30 days` finds one row through the index and both by a scan.
- The canonical text Go tells keys apart by holds both (`P1M`, `P30D`).

`New` and `filtersql.NewListQuery` refuse an interval key column (`core.ErrIntervalKey`); key such a table by another column.

Wherever a key is compared it compares as a filter compares its type, one rule for every statement and for Go:

| Where | How a key compares |
|---|---|
| Updates by key, key sets (`ByKeys`, a relation's `$in`), relation joins, include and facet owner sets, membership lookups | Each column through the operand a filter's equality on its type uses: a decimal by value (`parse_decimal_key` on SQLite, `numeric` on PostgreSQL), so a stored `"1.50"` is the key `1.5` and two 20-digit keys one apart stay apart; a date by its day; a timestamp at its instant |
| Include and facet keys | The key's canonical text (`corevalue.KeyTextOf`), which the statement writes per row: `1.5` for a stored `1.50`, a timestamp as its fixed-width UTC text, a key of several columns as the JSON array of its columns' texts |
| Go identity (an update batch's duplicate check and the check that each part read its own targets, include grouping) | `corevalue.KeyTextOf` of the normalized key: equal exactly when the database holds the keys equal; `-0` is `0`, NaN and the infinities are no key |
| Update batch lock order | `filtersql.KeyOrder`, which `corevalue.CompareCanonical` mirrors in Go: decimals and numbers by value, timestamps by instant, strings by code point; a network value, which no sort orders, in PostgreSQL's network order ([network keys](#network-keys)); a database enum's label by its position ([database enums](../reference/value-types.md#database-enums)) |

In the first row's statements a set binds as one parameter.

## A key the schema holds unique

`Provider.Check`, or the resource's first request, refuses a key the table's own constraints do not hold unique ([the catalog check](../operations/catalog-check.md)). A key is held when it has every column, in any order and perhaps with others, of one of these:

- the table's primary key;
- a unique constraint or unique index over every row, all of whose columns are `NOT NULL`.

| The table has | The key it holds |
|---|---|
| `PRIMARY KEY (id)` | `"id"`, the default; also `"tenant_id", "id"`, or any key with `id` in it |
| `PRIMARY KEY (tenant_id, id)` | `"tenant_id", "id"`; `"id"` alone is refused, a `TenantColumn` declared or not: two tenants may hold one id |
| `PRIMARY KEY (id, at)`, as a table partitioned by `at` must have | `"id", "at"`; `"id"` alone is refused: two partitions may hold one id |
| `UNIQUE (sku)`, `sku` `NOT NULL` | `"sku"` |
| `UNIQUE (sku)`, `sku` nullable | None: two rows may hold `NULL` |
| A partial unique index, or one over an expression such as `lower(sku)` | None: it says nothing of the other rows, or of the column's own values |
| None, or a view | None |

What each database vouches for is read from its catalog:

- PostgreSQL's index must be valid (one a failed `CREATE INDEX CONCURRENTLY` left, or `ON ONLY` a partitioned table whose partitions lack it, is not), and a `NOT NULL` added `NOT VALID` counts once it is validated.
- CockroachDB's own columns in a hash-sharded or `REGIONAL BY ROW` index do not count, as it holds the declared ones unique alone.
- SQLite's `INTEGER PRIMARY KEY` is the table's rowid, a key with no index; any other `PRIMARY KEY` column of an ordinary SQLite table may hold `NULL` unless it is declared `NOT NULL`.
  - The check takes such a key all the same, since `id TEXT PRIMARY KEY` is how SQLite tables are commonly declared.
  - Declare it `NOT NULL` too, as a row without a key is refused when a write reads it.
- A key column of a PostgreSQL domain is nullable here unless the column itself is `NOT NULL`.
- A `DEFERRABLE` PostgreSQL constraint holds a key: PostgreSQL has checked it by `COMMIT` at the latest.

A held key is not always one a create can [resolve a conflict](creates.md#refused-conflict-targets) on. The database takes a constraint over exactly the key's columns, and PostgreSQL none that is `DEFERRABLE`. A create with `OnConflict` on another key is E2131 before any statement:

- Drop `DEFERRABLE` from the constraint, when no transaction needs it checked late.
- Or declare the key as the constraint's own columns, or add a constraint over the key's.

The refusal is a `*quarryerr.DeclarationError` that names the key and every unique index found:

```text
quarry: events: declares PrimaryKey("id") (the default), which table events does not hold: no primary key or unique constraint of its holds (id) unique; it holds events_pkey (id, at), the key; declare a key it holds unique, or UnverifiedKey for a resource that only reads
```

Declare the columns of a constraint it lists (`quarry.PrimaryKey("id", "at")`), or add the constraint in a migration.

`quarry.UnverifiedKey()` declares that the schema holds no such key, as of a view or a materialized view, whose columns no database declares `NOT NULL`. The key is then not judged, and the resource only reads.

- It serves `list`, its counts, `facets` and `get`.
- `Define` refuses [`Operations`](declare-a-resource.md#served-operations) naming a write, and every write and write builder called from Go is `quarry.ErrKeyUnverified` before any statement.

The option makes the key no more unique than the rows are, so where two rows share one:

- Paging can skip rows: a list whose page ends between them continues after the key and never returns the second.
- A get of that key, alone or among others (`GetMany`), is `quarry.ErrKeyRepeated`, naming the resource and the key, and never one of the rows; `Exists` is true.

No relation to the resource can be `Expandable`, since an expansion names each related row by its key, and `NewModel` refuses one. A provider opened with `SkipCatalogCheck` judges no key either, and writes by the key as declared.

## How keys compare

A key names the row whose key columns hold it equal, by each column's own type and collation. Under a case-insensitive column `abc` names the row `ABC`, and every call that takes keys answers for that row under the key you gave:

- `GetMany` finds it, in the place of the key that named it, and an update, a replace or a delete writes it. None reports it missing.
- Two spellings of one key are one key: `GetMany` returns the row once, and a batch route writes it once and lists neither spelling under `failed`. `UpdateBatch`, whose every row has a patch of its own, refuses them with `ErrUpdateBatchTargets`.
- The row carries its key as stored, `ABC`. A replace's body may carry either: the key as stored, or as the replace is addressed.

| Database | Key columns that compare more loosely than their text |
|---|---|
| PostgreSQL | `citext`, a nondeterministic ICU collation, `char(n)`, and a domain over one |
| CockroachDB | `CITEXT` and a domain over it, a collated `STRING` |
| SQLite | `COLLATE NOCASE`; a column of numeric affinity, which reads `007` as `7` |

Some columns also store a text in a form of their own: `char(5)` holds `ABC` as `ABC  `, a SQLite column of numeric affinity holds `011` as `11`, and a `uuid` column under a string field holds its text in lower case. A create returns such a row at its request's position, with its key as stored.

The [catalog check](../operations/catalog-check.md#keys-not-held-unique) refuses a key whose comparison quarry cannot pair with its rows, naming the column:

- A SQLite column under `RTRIM`, or under a collation the application registers. `BINARY`, `NOCASE` and `quarrysql.DecimalCollation` are the ones it takes.
- A column whose only unique index compares more finely than the column does, so one key could select two rows: `UNIQUE (code COLLATE BINARY)` over a `NOCASE` column, or a PostgreSQL index of a deterministic collation, or of `text_ops`, over a nondeterministic or `citext` one.

Go cannot reproduce a collation, so where a request names several keys and one has no row under its exact text, quarry asks the database which of the texts it holds equal (the stage `keys`): one statement for each such key column, which reads no row. A create of several rows asks the same where a row comes back under another text than its request gave, an update where a pair it moved spells its row's key otherwise, and one that [resolves conflicts](creates.md#resolving-conflicts) asks it of its target before it inserts. A text column that compares byte for byte, as the catalog says, is never asked about.

## Network keys

A key column of inet or cidr values pages in PostgreSQL's order of them, on every provider but CockroachDB, which refuses it: by family (IPv4 first; an IPv4-mapped IPv6 address such as `::ffff:10.0.0.1` is IPv6), then the network address, then the prefix length, then the address. So `9.255.0.0/16` comes before `10.0.0.0/7`, whose network starts at `10.0.0.0`, `10.0.0.0/8` before `10.0.0.0/16`, and `10.0.0.128/24` before the host `10.0.0.1`.

One encoding of that order, `corevalue.NetworkKey` (bytes that compare as the values do), is the order everywhere quarry holds it:

| Provider | A network key's order |
|---|---|
| PostgreSQL | The column's own (`ORDER BY key`), so the primary key's index serves each page, forwards and backwards, with no sort |
| SQLite | `parse_network_key(key)`, the key's `corevalue.NetworkKey`, which [`quarrysql`](../reference/sqlite-functions.md) registers; an expression index on it serves the pages ([index design](../operations/indexes.md)) |
| CockroachDB | Refused: CockroachDB orders an `INET` by its prefix length before its address (`10.0.0.0/8` before `9.255.0.0/16`, every /31 before every host), and has no `network()` to order by. `New` and `filtersql.NewListQuery` with the dialect fail with `filtersql.ErrUnsupportedDialect` (under `quarry.ErrUnsupported` from `New`) naming the column; key such a table by another column |

A key normalizes by one rule wherever it binds, `corevalue.NormalizeKey`: a value per key column, each read as the database holds it (`corevalue.StoredValue`: a `driver.Valuer` stands for the value it writes) and normalized as its column's type.

- An update's targets (`ByKey`, `ByKeys`, `RowUpdate.Key`), `ParseKey`, the owner keys relation statements and includes bind, a relation's members, and key sets all go through it.
- A policy's key constraint (`filter.PolicyConstraint.Fields`) reads each position the same way.
- So a key whose Go value is a codec names the row the driver stored, in each, and a negated key constraint excludes it.

PostgreSQL holds a timestamp at microseconds and rounds a finer one, half to even, as it reads it. An update batch's keys are held at that precision (`Dialect.StoredKeyValue`), so a key a few nanoseconds off names the row there, and SQLite, which holds the canonical text as written, names no row by it.

The tenant column may be a key column, as `("tenant_id", "sku")`; the soft-delete column may not.

<!-- output of ExamplePrimaryKey -->
```text
SELECT "stock"."warehouse_id", "stock"."sku", "stock"."qty" FROM "stock" WHERE "stock"."qty" > $1 ORDER BY "stock"."qty" DESC, "stock"."warehouse_id" COLLATE pg_c_utf8 DESC, "stock"."sku" COLLATE pg_c_utf8 DESC LIMIT 3
[0]
UPDATE "stock" SET "qty" = $1 WHERE ("stock"."warehouse_id" = $2 AND "stock"."sku" = $3) RETURNING "stock"."warehouse_id", "stock"."sku", "stock"."qty"
[7 w1 a]
UPDATE "stock" SET "qty" = $1 WHERE ("stock"."warehouse_id", "stock"."sku") IN (SELECT "k"."warehouse_id", "k"."sku" FROM unnest(COALESCE($2, ARRAY[(NULL::"stock")."warehouse_id"]), COALESCE($3, ARRAY[(NULL::"stock")."sku"])) AS "k"("warehouse_id", "sku")) AND ("stock"."warehouse_id", "stock"."sku") IN (SELECT "k"."warehouse_id", "k"."sku" FROM unnest(COALESCE($4, ARRAY[(NULL::"stock")."warehouse_id"]), COALESCE($5, ARRAY[(NULL::"stock")."sku"])) AS "k"("warehouse_id", "sku")) RETURNING "stock"."warehouse_id", "stock"."sku", "stock"."qty"
[7 {w1,w2} {a,a} {w1,w2} {a,a}]
```

In that output:

- The list sorts by `qty` and ends its keyset on both key columns.
- The first update reaches one row by its whole key.
- The second reaches a set of keys bound as a parameter per key column, however many keys it holds, and, as `plan.Owner` renders it for the rows its `Lock` locked, those rows' keys as a second set ([locked targets](updates.md#locked-targets)).

How each database reads the set:

- PostgreSQL reads the set as rows of the key columns alone (`unnest`), each array typed as its column (`ARRAY[(NULL::"stock")."sku"]`) and each key bound as its canonical text, which the column reads whatever its type.
  - A key of a uuid, citext or domain column compares as that column ([how keys compare](#how-keys-compare)).
  - A date key a text column holds binds as that text.
  - No other column of the table is read.
- SQLite reads the set as one JSON parameter with `json_each`, each column by position (`json_extract(value, '$[0]')`).
