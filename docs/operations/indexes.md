# Index and query design

The indexes quarry's statements need: for keyset pages and sorts, filters, sets and JSON, keys of special types, field masks and totals, and the reads behind includes and expansions. For whoever writes the migrations.

## Keyset and sort indexes

- Match indexes to frequently filtered columns and the stable sort plus unique tie-breaker used by keyset pagination.
- Tag a filterable field `indexed:"true"` once an index serves it, so the [cost estimate](limits.md#parser-cost) prices it so. The key's columns and the column a declared `quarry.Unique` leads with, after the tenant's, count without the tag; a `quarry.LiveUnique`'s do not.
  - A keyset whose keys all walk one direction and none is nullable seeks with a row value on both dialects, `("price", "id") < (?1, ?2)`. An index on the sort columns and then the key serves it as a search from the cursor (on SQLite, `EXPLAIN QUERY PLAN` shows `SEARCH … USING INDEX`).
  - SQLite seeks a row value only from a bare leading column. So a seek led by an expression also bounds that key on its own on both dialects, `parse_decimal_key("amount") >= parse_decimal_key(?1) AND (…) > (…)`. Such an expression is a decimal key's `parse_decimal_key("amount")` on SQLite, a `ColumnMapper`'s or computed column's expression, or a path. An index on the expression and then the remaining keys serves it (`CREATE INDEX … (parse_decimal_key(amount), id)`); PostgreSQL's index condition takes both.
  - A sort of mixed directions, or with a nullable key, may have no single comparison for the rows after a cursor. It reads them as ranges of one index, at most a page from each, and takes the first page of those. After a cursor in `name,-created_at` the ranges are the rest of the cursor's name and time, the rest of its name, and the names after it; after one in a nullable `rating` they are the ratings after it, then the rows with none.
    - An index on the sort's columns in the sort's directions, then the key, serves every range: `CREATE INDEX … (name, created_at DESC, id)`. So a page deep in the list reads as few rows as the first. On PostgreSQL leave a nullable column's NULL order at its default, which is the order quarry walks.
    - With no such index each range reads and sorts the rows the filter leaves, where a sort of one direction reads them once. A page past a cursor by one nullable key reads them twice.
    - A seek of more than nine ranges, a sort of many keys that turn direction or are nullable, filters the index from the first key's boundary instead.
  - Text keys walk by code point: SQLite collates the cursor's value BINARY, so a text sort column's index serves the seek only when it is BINARY-collated (the default; a column declared `COLLATE NOCASE` needs `CREATE INDEX … ("name" COLLATE BINARY, "id")`).
  - A key read through an expression (`ColumnMapper`, a computed `CursorKey.Expr`) is collated BINARY on the expression instead, which an index on that expression serves.

## Filter, set and JSON indexes

- Index junction owner/target columns and the tenant scope used by the emitted correlated queries.
- On CockroachDB an index orders a nullable key's NULLs first and a float's or decimal's NaN before every number, and has no `NULLS LAST` index.
  - So a list sorted by such a key reads its page as the segments an index does order, a page from each, through an index on the sort's columns and then the key, as on PostgreSQL.
  - A sort with an expression key, which no index orders there, or of more than nine segments sorts every row the filter selects on each page ([`quarrycrdb` sort indexes](../reference/cockroachdb.md#differences-from-postgresql)).
  - A path's `$eq`, its `$in` and an array path's `$some` of elements there are served by an inverted index (`CREATE INVERTED INDEX … (doc)`), for sets of at most `quarrycrdb.ContainmentMaxValues` members.
- PostgreSQL JSON containment can use GIN indexes; choose an index/operator class for the predicates actually issued. Path `$eq` and `$in` sets of at most `quarrypgx.ContainmentMaxValues` members (256 by default) on `jsonb` columns compile to containment outside `$not`, so `GIN (doc jsonb_path_ops)` serves them.
- An element filter on an array column, `$some` or `$none` with `$eq` or a `$in` of at most 32 members, compiles to `@>` or `&&` on PostgreSQL and CockroachDB: `GIN (tags)` on PostgreSQL and `CREATE INVERTED INDEX … (tags)` on CockroachDB serve a `$some`. A `$none` reads the rows its filter leaves, as does an element filter of another operator.
- A `$in` / `$nin` set, and a lookup's `WhereIn` list, binds as one parameter. On PostgreSQL a column's set compares with `= ANY($1)`: index columns that large sets filter, since under a generic plan an unindexed column probes the array member by member for each row. A path's set joins its members unnested, which a hash serves in any plan.
- SQLite JSON comparisons traverse document structure; measure representative document sizes and filter complexity.

## Decimal key indexes

- SQLite compares and orders decimals through `parse_decimal_key` ([`quarrysql`](../reference/sqlite-functions.md)), one Go call per row and expression: equality, `$ne`, `$in` and `$nin` compare the column's key with each operand's, as ranges, sorts and keyset seeks do.
  - One expression index, the key and then the keyset's tiebreaker, serves them all: `CREATE INDEX prices_amount_key ON prices (parse_decimal_key(amount), id)`, if every connection that writes the table has the functions registered, since the index's maintenance calls them.
  - Two keys are equal exactly where the canonical texts `parse_decimal` returns are, for every value a column holds (`TestDecimalKey_EqualExactlyWhereTextIsEqual`).
  - A decimal path's key is `parse_decimal_key(doc -> '$.price')`.
  - Facet terms key decimal and float values through `parse_decimal` (a `float32` field's through `parse_decimal_float32`), one call per row.
  - An int or float path's member is a number only within 1000 digits in plain notation: a literal of at most 1000 characters with no exponent is, without a call, and `parse_decimal` reads any other, one call per such member.

## Network, interval and enum keys

- A resource keyed by an inet or cidr column pages in PostgreSQL's network order ([network keys](../guides/keys.md#network-keys)).
  - PostgreSQL orders and seeks by the column itself, so the primary key's index serves each page, forwards and backwards (`TestKeyPlans_NetworkKeysReadThePrimaryKey` in `quarrypgx`).
  - SQLite orders and seeks by `parse_network_key(key)`, one Go call per row it compares, which the TEXT primary key's index does not hold. `CREATE INDEX hosts_key ON hosts (parse_network_key(key))` serves the pages, under the same registration rule as a decimal key's index, and equality on the key still compares its text through the primary key (`KeysetSeek_SQLiteNetworkKeySearchesItsIndex`).
- An interval filter compares by value ([interval equality](../reference/value-types.md#interval-equality)), each provider through its own expression, which is what to index:
  - PostgreSQL the column, `CREATE INDEX events_retention ON events (retention)` and `CREATE INDEX events_spans ON events USING GIN (spans)` for an array.
  - CockroachDB the exact `DECIMAL`, `CREATE INDEX events_retention ON events ((retention::DECIMAL))` and `CREATE INVERTED INDEX events_spans ON events ((spans::DECIMAL[]))`, which an index on the bare column does not serve.
  - SQLite `CREATE INDEX events_retention ON events (parse_interval_key(retention))`, under the same registration rule as a decimal key's index.

  Each serves `$eq` and `$in`, and on PostgreSQL and CockroachDB an array's `$contains`, custom and generic. The exception is CockroachDB's generic plan of `$in` and `$contains` under `plan_cache_mode = force_generic_plan`, which reads the table whole (`IntervalPlans`, [quarrycrdb](../reference/cockroachdb.md#intervals)).
- A [database enum](../reference/value-types.md#database-enums) orders by its label's position. PostgreSQL and CockroachDB order and seek by the column itself, so an index on the column and then the keyset's tiebreaker serves a sort by it, and a key's primary key index each of its pages, forwards and backwards (`TestKeyPlans_EnumKeysReadThePrimaryKey` in `quarrypgx`). On SQLite:
  - It holds the label as text and orders and seeks by a `CASE` that names the labels, in the tag's order from position 0, one Go-free expression per row, which no index on the text holds.
  - One expression index, the `CASE` as quarry writes it and then the keyset's tiebreaker, serves the sorts and keyset seeks: `CREATE INDEX tickets_priority_order ON tickets (CASE priority WHEN 'low' THEN 0 WHEN 'medium' THEN 1 WHEN 'high' THEN 2 END, id)`. An enum key's index is the `CASE` alone.
  - The index calls no function, so it needs no registration.
  - A label added to or moved in the tag changes the `CASE`, and the index must be recreated with it, or the sort reads the table and sorts it.
  - Equality and sets compare the column's text, which an index on the column serves (`KeysetSeek_SQLiteEnumOrderSearchesItsIndex`).

## Geo indexes

- A JSONB `{lat, lon}` point on PostgreSQL is filtered through an expression that reads a member holding no coordinate as NULL, so an index has to hold the same expression. For a column `loc` of `places` with the default member names, `$near` reads:

  ```sql
  CREATE INDEX places_near ON places USING GIST ((ST_SetSRID(ST_MakePoint(
    CASE WHEN jsonb_path_exists(loc->'lon', 'strict $.double()', '{}', true) THEN (loc->>'lon')::float8
         WHEN (loc->>'lon') ~* '^[ \t\n\v\f\r]*[+-]?(nan(\([0-9a-z_]*\))?|inf(inity)?)[ \t\n\v\f\r]*$' THEN 'NaN'::float8 END,
    CASE WHEN jsonb_path_exists(loc->'lat', 'strict $.double()', '{}', true) THEN (loc->>'lat')::float8
         WHEN (loc->>'lat') ~* '^[ \t\n\v\f\r]*[+-]?(nan(\([0-9a-z_]*\))?|inf(inity)?)[ \t\n\v\f\r]*$' THEN 'NaN'::float8 END
  ), 4326)::geography));
  ```

  - `$within` and `$intersects` compare the geometry: the same statement without `::geography`.
  - Name the members as `geo_lat` and `geo_lon` do, and the longitude first.
  - An index on `(loc->>'lat')::float8` and its like serves no geo filter, and fails the write of a point whose member is no number.
  - `GeoPointIndexes` in the SQL providers' corpus holds both indexes, with custom and with generic plans.
- A GiST index on a native `geography` column serves `$near`, and one on a native `geometry` column `$within` and `$intersects`. The other operators read the column cast to the other type, so they need an index on that cast.
- CockroachDB and SQLite decide a JSONB point row by row, and no index serves it: filter by another indexed column beside it.

## Field masks and totals

- A list under a field mask (`ListPartial`) reads only the masked columns and the page's own: the key and the sort's columns. On a wide row the read, decode and copy of the columns a mask leaves out is most of a list's cost.
  - On a 100-row page of rows of about 3 KiB, sixteen fields masked to two (`BenchmarkListPartial` in `quarrysql` and `quarrypgx`, an Apple M2 Pro):
  - On in-memory SQLite `ListPartial` took 0.62 ms and 145 KiB where `List` with its items masked after took 4.84 ms and 831 KiB.
  - On a local PostgreSQL `ListPartial` took 0.71 ms and 142 KiB where `List` with its items masked after took 2.31 ms and 817 KiB.
  - What remains of the masked list is fixed per statement. On SQLite most of its CPU samples are thread wakeups for the goroutine the driver starts to watch each call's context and the channel it closes. On PostgreSQL the process is idle two thirds of the time, waiting on the round trip.
  - The saving shrinks as the mask widens toward the whole row, and a row of small columns saves little.
  - An unmasked `ListPartial` measures as `List` does.
- Facets and exact counts can scan a much larger population than the returned page. Request them only when needed. `quarry.TotalsUpTo` and `quarry.MaxAggregatedRows` set how many rows each may read, and `quarry.EstimatedTotalsOnly` refuses exact totals ([totals](../guides/lists.md#totals)).
- Includes cap targets per owner, but the caller still executes and assembles them. Avoid loading an unbounded related object graph.

## Include and expansion reads

- An include and an expansion are each one statement after the page. Each owner's pairs are read through the relation's index in key order and the read stops one past the owner's cap:
  - A `LATERAL` subquery with a `LIMIT` per owner on PostgreSQL.
  - A correlated capped tuple array per owner on CockroachDB.
  - A correlated `LIMIT` list per owner on SQLite.
- SQLite, which has no `LATERAL`, reads the list of an include or expansion of a relation's rows row by row through `json_each`, after the owners and before the rows it names (`CROSS JOIN`, whose order SQLite keeps). So each owner's list runs once and each row it names is a search of the related table's key.
  - A correlated `IN` list there would leave the order to SQLite's planner, which scans a related table of a page or two and runs each owner's list again for every row it reads. On an Apple M2 Pro that is 2.7 ms for an include of 25 owners over a tag table of 80 rows, where the search takes 0.23 ms.
  - `IncludeReads_SmallTablesByKey` in the SQL providers' corpus holds the search on tables of 8 to 50 rows.
- CockroachDB plans the same `LATERAL` subquery as a window over a lookup join of every pair the page's owners have, so there each owner's pairs are read in full before the cap ([differences from PostgreSQL](../reference/cockroachdb.md#differences-from-postgresql)).
- On PostgreSQL an expansion reads each related row once, where the subquery reads the pairs:
  - A has-many's pairs are rows of the related table.
  - A many-to-many's, and a belongs-to's, whose pair is the owner's own row, join there the row each pair names, the join that names the pair by the row's key and holds it to the visible rows.

  Every expansion on SQLite then reads each kept pair's related row by its primary key.
- A statement's reads grow with the page's owners times the cap, not with the owners' relations: an owner with a million related rows costs what one with the cap does.
  - That holds only where an index orders each owner's pairs as the include orders them: a has-many's foreign key then the related key, a junction's owner columns then the target key, and a string key in code-point order.
  - On PostgreSQL that is `COLLATE pg_c_utf8` on a text key column of the index, for example `CREATE INDEX commands_device ON commands (device_id, id COLLATE pg_c_utf8)`; a UUID or integer key orders natively, and SQLite's default `BINARY` collation is code-point order.
  - Without such an index each owner's pairs are read in full and sorted.
  - `IncludeReads_StopAtTheCapPerOwner` holds that plan bound on PostgreSQL and SQLite.
  - CockroachDB's `IncludeReads_WorkBudget` holds it under custom and forced-generic plans with an indexed non-null foreign key, including a page with an owner of 2,000 pairs and ordinary pages of 50 and 200 owners. Its [read bounds and costs](../reference/cockroachdb.md#capped-relation-reads) describe the scan prefetch and visibility conditions: the cap bounds visible distinct rows, while rejecting candidates can require more index reads.

## Per-owner read cost

- The per-owner read costs one index descent per owner, where one scan of every owner's entries would serve a page whose owners have few related rows.
  - On PostgreSQL the expansion's per-owner ranking (`ROW_NUMBER()` and `LEAD()`, which marks a cut list) runs over each owner's at most cap+1 pairs in the index's order, so it sorts nothing.
  - CockroachDB materializes and orders only the capped arrays, at most owners × (cap+1) rows.
  - SQLite's statement has no window function.
- On a page of 50 owners with five 250-byte children each (`BenchmarkListExpand` in `quarrysql` and `quarrypgx`, an Apple M2 Pro):
  - Expanding the children took 0.85 ms on in-memory SQLite and 1.54 ms on a local PostgreSQL 18.
  - Including their keys took 0.47 ms and 0.99 ms.
  - Listing the page and then the children by `owner_id` `$in`, which caps the children per page rather than per owner, took 0.50 ms and 0.89 ms.
  - The PostgreSQL expansion reads 156 buffers (`EXPLAIN (ANALYZE, BUFFERS)`), the owners' children read once through the foreign-key index; joining each child back to its row by primary key read 906, five in six of them that key's index.
  - With an owner of 100,000 children in the page it reads 206 buffers where the join read 1,226, and on a vacuumed table, whose index-only scans skip the heap, 206 where the join read 1,171.
  - SQLite's expansion still reads each kept row by its primary key; the B-tree seeks of all its statements together, those lookups among them, are about 5% of the expansion's CPU on Linux, where executing its statements is about a third.
  - A mask on the related rows (`fields[relation]`) shrinks the page's encoding, here from 74 KiB to 12 KiB, more than its time.
- A related row several owners name is read once per owner and encoded once.

Inspect real query plans and benchmark with production-like cardinalities. The package does not choose indexes, pool connections, or promise a throughput figure. Prepared statements are kept per connection, and with them their plans: on SQLite by `quarrysql` for the next run of the same SQL ([statement cache](sqlite.md#statement-cache)), on PostgreSQL and CockroachDB by pgx under its default execution mode ([execution modes](../reference/postgresql.md#execution-modes)).
