# SQLite functions

The SQL functions and the collation [`quarrysql`](../../quarrysql/README.md) registers on a SQLite connection. quarry's statements call them, and a schema's own expressions may. Read it to index, constrain or compute a decimal column, to register the functions on another driver, or to read a statement quarry sent.

SQLite has no exact decimal type: a `NUMERIC` column converts text past 64-bit integers to a double, and `json_extract` reads a JSON number as one. `filtersql.SQLite` therefore reads every decimal column and decimal path member through deterministic functions this package registers, so equality, sets, ranges, sorts, keyset seeks and facets on SQLite agree with PostgreSQL's `numeric` and with `filtermem.Evaluate` to `core.MaxDecimalDigits` (1000) digits. A numeric facet keys its values through them too, as canonical decimal text.

SQLite has no geometry either: geo filters on a JSONB point call functions that decide them as PostGIS does, `$near` by the WGS 84 geodesic distance and `$within` / `$intersects` a box or polygon with its boundary, so SQLite, PostgreSQL with PostGIS and `filtermem.Evaluate` select the same rows.

A missing or failing function is in [SQLite errors](../operations/sqlite-errors.md#when-a-function-fails).

## Decimals and keys

The constants `AverageFunc`, `BucketFunc`, `SumFunc`, `MinFunc`, `MaxFunc`, `DecimalFunc`, `DecimalKeyFunc`, `DecimalFloat32Func`, `NetworkKeyFunc`, `IntervalKeyFunc`, `GeoNearFunc`, `GeoInBoxFunc`, `GeoCoveredByFunc` and `CanonicalFunc` hold the SQL names below, as `filtersql.SQLite` calls them. A program that writes a schema's SQL without opening a database, such as a generator, takes the decimal functions' names and the collation's from [`filter`](../../filter/README.md) (`filtersql.SQLiteDecimalFunc`, `filtersql.SQLiteDecimalCollation`), which links no driver.

| SQL | Returns | Used for |
|---|---|---|
| `parse_decimal(x)` | `x`'s canonical decimal text (`core.DecimalText`): plain notation, no exponent, no leading or trailing zeros, `0` for either zero; NULL when `x` holds no decimal | facet terms, a decimal field's value as a statement reads it (`filtersql.FieldExpr`), whether an int or float path's member written with an exponent or more than 1000 characters is a number member |
| `parse_decimal_key(x)` | a BLOB whose bytes order as `x`'s value, equal exactly where the values are; NULL exactly where `parse_decimal(x)` is | equality, `$ne`, `$in` / `$nin` against each member's key, ranges, `ORDER BY`, keyset seeks, range facets |
| `parse_decimal_float32(x)` | the canonical decimal text of `x` rounded to float32 (an INTEGER, a REAL or TEXT holding a JSON number literal); NULL for anything else or a value beyond float32's range | facet terms of a `float32` field, whose REAL column holds the double of the float32 (`0.10000000149011612` for `0.1`) |
| `parse_network_key(x)` | for `x` the text of an inet or cidr value, a BLOB whose bytes order as PostgreSQL orders the values (`corevalue.NetworkKey`); equal exactly where the values are; NULL for NULL; an error for anything else | `ORDER BY` and keyset seeks of a resource keyed by an inet or cidr column |
| `parse_interval_key(x)` | for `x` an interval's ISO 8601 text, a 16-byte BLOB (`corevalue.IntervalKey`) equal exactly where PostgreSQL holds the intervals equal and ordered bytewise as PostgreSQL orders them; NULL for NULL and for anything that holds no interval's text | an interval's `$eq`, `$ne`, `$in` / `$nin` against each member's key, and an interval array's element conditions ([interval equality](value-types.md#interval-equality)) |

`x` is read as:

| SQLite value | Decimal |
|---|---|
| INTEGER | its digits |
| REAL | its shortest decimal form |
| TEXT holding a JSON number literal (`10.50`, `1.05e1`) | its value: a `TEXT` column's exact decimal, or a document member's number as `->` returns it |
| TEXT holding a JSON string literal (`"9.50"`) | its content, if it is a decimal in plain notation of at most 1000 characters: a document member's string, as `filter.PathValue` reads a decimal member |
| anything else (NULL, a BLOB, JSON `null` / `true` / an object, other text) | none: NULL |

The key is a sign byte (negative, zero, positive), then for a nonzero value `0.d₁…dₙ × 10^e` the exponent `e` biased to two big-endian bytes and the digits; a negative's exponent and digits are complemented and end with `0xFF`, so a greater magnitude orders lower.

More on the other two keys:

- `parse_network_key`'s bytes order by the family (IPv4 first; an IPv4-mapped IPv6 address is IPv6), the network address, the prefix length, then the address, so `10.0.0.0/8` comes before `10.0.0.0/16` and `9.255.0.0/16` before `10.0.0.0/7`.
- `parse_interval_key`'s key is equal where PostgreSQL holds the intervals equal, a month as 30 days and a day as 24 hours: `P1M`, `P30D` and `PT720H` share one. Its bytes are the whole days (months·30 + days + ⌊µs/86400e6⌋) as a big-endian int64 with its sign bit flipped, then the microseconds within the day.

## Exact decimals

A `TEXT` column holds every decimal exactly, but SQLite's own operators don't treat it as one: they compare and sort its text (`10` before `9`), and `+`, `*` and `round()` read it as a double. The collation and the functions below are for the expressions a table declares: its columns' order and uniqueness, generated columns, CHECK constraints and index predicates. quarry's statements call none of them.

```sql
CREATE TABLE prices (
    id     TEXT PRIMARY KEY,
    amount TEXT COLLATE quarry_decimal UNIQUE
           CHECK (parse_decimal(amount) IS amount COLLATE BINARY AND quarry_decimal_fits(amount, 20, 2)),
    total  TEXT COLLATE quarry_decimal GENERATED ALWAYS AS (quarry_decimal_mul(amount, 3)) STORED
);
CREATE INDEX prices_amount_key ON prices (parse_decimal_key(amount), id);
```

In that table:

- `COLLATE quarry_decimal` (`DecimalCollation`) compares two TEXT values by the decimals they hold, in `parse_decimal_key`'s order and equal exactly where its keys are; text that holds no decimal sorts after every decimal, by its bytes. It gives the column's `UNIQUE`, `ORDER BY`, `min`, `max` and `DISTINCT` the values' order.
- The CHECK keeps one spelling per value (`10`, never `10.00` or `1e1`) and refuses text that holds no decimal and a BLOB.
- quarry's filters, sorts and seeks still go through `parse_decimal_key`, so they need the expression index: one on the column alone serves none of them ([index design](../operations/indexes.md)).

A comparison in a table's own expression takes the collation only against TEXT: against a column of INTEGER affinity, SQLite converts the decimal's text to a number first and loses its digits. Compare the keys instead: `CHECK (parse_decimal_key(amount) <= parse_decimal_key(quantity))`.

| SQL | Returns |
|---|---|
| `quarry_decimal_add(x, y)`, `quarry_decimal_sub(x, y)`, `quarry_decimal_mul(x, y)` | the exact sum, difference and product |
| `quarry_decimal_div(x, y, scale)` | the quotient PostgreSQL's `numeric` gives operands that show at most `scale` digits after the point (the larger of two `numeric(p,s)` columns' scales, 0 for whole numbers): at least 16 significant digits, the last rounded half away from zero; an error when `y` is zero |
| `quarry_decimal_round(x, n)`, `quarry_decimal_trunc(x, n)` | `x` with `n` digits after the point, rounded half away from zero or cut; a negative `n` drops digits before the point |
| `quarry_decimal_ceil(x)`, `quarry_decimal_floor(x)`, `quarry_decimal_abs(x)` | the whole number at or above `x`, the one at or below it, and `x` without its sign |
| `quarry_decimal_float(x)` | the double nearest `x`, a REAL; an error beyond a double's range, or for a nonzero `x` whose double is zero |
| `quarry_decimal_fits(x, precision, scale)` | 1 when a `numeric(precision, scale)` column holds `x` without rounding it, 0 when it does not or `x` holds no decimal |

Each reads `x` and `y` as `parse_decimal` does, returns canonical text unless the table says otherwise, and gives NULL for a NULL argument. Any other value that holds no decimal, and a result of more than `core.MaxDecimalDigits` (1000) digits, is an error that fails the statement: a NULL would pass the CHECK that computed it. The corpus holds each to a PostgreSQL server over the same operands (`DecimalArithmetic_MatchesPostgreSQL`).

A database that declares the collation or the functions needs them on every connection that touches the table. Another program, the `sqlite3` shell included, reads its rows and copies it with `.backup` and `.dump`, but fails a statement that writes, compares or sorts the column (`no such collation sequence: quarry_decimal`, `no such function: …`).

## Geo functions

| SQL | Returns | Used for |
|---|---|---|
| `parse_geo_near(point, latKey, lonKey, lat, lon, meters)` | 1 when the stored point lies within `meters` of `(lat, lon)` by the geodesic distance on the WGS 84 ellipsoid, as PostGIS's `ST_DWithin` measures geography (Karney's algorithm, to nanometres), else 0; a stored latitude beyond a pole is coerced as geography coerces it; NULL when the point is | `$near` |
| `parse_geo_in_box(point, latKey, lonKey, south, north, west, east)` | 1 when the stored point lies in the box or on its edge, else 0; NULL when the point is | `$within` and `$intersects` a box |
| `parse_geo_covered_by(point, latKey, lonKey, polygon)` | 1 when the stored point lies in the polygon or on its boundary (the ring's winding number, as PostGIS's point-in-polygon test), else 0; NULL when the point is. `polygon` is a little-endian one-ring polygon WKB in lon/lat order | `$within` and `$intersects` a polygon |

`point` is the column's JSON text (`json(column)` in the plan); it is NULL when the column is NULL, is not an object, or lacks a coordinate under `latKey` or `lonKey`. A duplicated member reads its last value, as jsonb keeps it. Each member is read as PostgreSQL reads `(doc->>'lat')::float8`:

| Member | Coordinate |
|---|---|
| a JSON number (`10`, `1e1`) | its value |
| a JSON string float8 accepts: decimal (`"10"`, `" 10 "`, `"1e1"`, `".5"`), hexadecimal (`"0x10"`, `"0x1.8"`, `"0x1p3"`), `"NaN"`, `"Infinity"`, `"-inf"` | its value; a point holding NaN or an infinity is near, in and on nothing |
| missing, JSON `null`, a boolean, an object, an array, a string float8 rejects (`"1_0"`, `"1e"`, `"ten"`), a value beyond float8's range (`1e400`, `"1e-400"`) | none: the point is NULL |

## Change comparison

| SQL | Returns | Used for |
|---|---|---|
| `parse_canonical(x, kind)` | The form two stored values of one value share, as text (`internal/canonical`). NULL when `x` is. `x` itself when it is a scalar that holds no value of `kind`. An error when it is a document or array that holds no JSON value | The change predicate of an update that skips unchanged rows (`SkipUnchanged`, [skipping unchanged rows](../guides/updates.md#skipping-unchanged-rows)): `(col COLLATE BINARY IS NOT ? AND parse_canonical(col, kind) IS NOT parse_canonical(?, kind))`; the SET clause of a merge, member write or append: `col = parse_canonical(json_patch(…), 'document')` |

That form is the one `ComposedPatch.Apply` compares too and quarry [stores documents and arrays in](sqlite.md#stored-documents-and-arrays).

`kind` is the column's comparison kind, as `filtersql.SQLite` passes it from the type the patch's path declares:

| `kind` | Columns | Form of `x` |
|---|---|---|
| `document` | A JSON document, a column declared `json` or `jsonb`, a document whose members a patch writes | The document as `encoding/json` writes one: members sorted by name and unspaced, a duplicated member by its last value, `<`, `>`, `&`, U+2028 and U+2029 escaped, and each number in the one spelling of its value, every significant digit kept |
| `array:<type>`, `array` | A native array of elements of `<type>` (`array:uuid`, `array:float`), or of no scalar type | The array unspaced, each element in its type's canonical value (`corevalue.NormalizeStored`): a UUID in lower case, a timestamp at its instant, a float by its value, `-0` as `0`; an element that holds no value of its type as written; each element of `array` as a `document` |
| `decimal` | A decimal | Its canonical decimal text, as `parse_decimal` reads `x` |
| `uuid`, `timestamp`, `date`, `time`, `interval`, `inet`, `cidr`, `macaddr` | A column of that type | The canonical text of the value `x` holds (`corevalue.NormalizeStored`): `0190a5b4-…` for `{0190A5B4-…}`, `2026-01-01T00:00:00.000000000Z` for `2025-12-31T19:00:00-05:00`; an interval's fields, so `P30D` written over a stored `P1M` is a change, as PostgreSQL's stored text is, though a filter finds them equal |

In a `document`'s form:

- An integer and a fraction are in plain notation (`100` for `1e2` and `100.0`, `0.001` for `1e-3`, `0` for `-0`).
- A fraction below `0.000001`, and an integer ending in more than 100 zeros, take an exponent (`1e-7`, `1e+400`), so the form of a short literal stays short.

A scalar `x` holds no value of its kind when it is a BLOB (as `parse_decimal` reads one) or text that does not parse as the kind, such as a timestamp in a date column. Such an `x` is returned as it is, which no form of another value equals, so the predicate compares it as stored, as `Apply` does, and never reports a false "unchanged": the write stores quarry's text.

A document or array `x` — text or a BLOB — that is not one JSON value, or not valid UTF-8, is an error, which fails the statement: no form decides whether a write changes it, PostgreSQL's cast to `jsonb` refuses a `text` column's alike, and `Apply` refuses it.

Text, an integer, a float and a boolean column compare as stored, with no call.

## Search fold

| SQL | Returns | Used for |
|---|---|---|
| `quarry_fold(x)` | `x`'s text, or a BLOB's bytes read as text, lower-cased by Unicode's simple mapping, one code point to one (`corevalue.FoldText`; `İ` to `i`, `Σ` to `σ`), each byte that is not UTF-8 kept. NULL for NULL. An INTEGER or REAL as it is | `$ilike`: `quarry_fold(<field>) LIKE ? ESCAPE '\'`, and substring search: `instr(quarry_fold(<field>), ?) > 0` for each searched field |

The pattern or query is folded in Go by the same mapping, so each finds on SQLite what it finds on PostgreSQL and CockroachDB, where SQLite's own `lower()` and `LIKE` fold ASCII letters alone ([search folds](capabilities.md#search-folds)).

## Update stamp

| SQL | Returns | Used for |
|---|---|---|
| `quarry_stamp(at, stored, step)` | The later of `at`, the stamp's time, and `stored`, the stamp the row holds, plus `step` microseconds, as canonical text (`corevalue.StampAfter`); `at` for a NULL `stored` | `quarry.UpdatedAt` on every update, batch row, replace, soft delete and restore: `"updated_at" = quarry_stamp(?n, "updated_at", 1)`, so each write of a row stamps it later than the last under SQLite's write lock ([update stamps](../guides/lifecycle-columns.md#update-stamps)) |

A `stored` or `at` that is not RFC 3339 text, or a BLOB of it, and a `step` that is not a positive INTEGER, is an error, which fails the statement.

The newer functions' names take quarry's prefix; the older functions keep `parse_`, the prefix expression indexes in existing databases name them by.

## Groups and aggregates

A [grouped list](../guides/groups-and-aggregates.md) calls these, since SQLite's own `SUM` and `AVG` round to doubles and its `MIN` and `MAX` order decimal text as text.

| SQL | Returns | Used for |
|---|---|---|
| `quarry_sum(x)` | The exact sum of the decimals `x` holds, as canonical text; NULL, and a value that holds no decimal, are skipped; NULL for none | `aggregate=<field>:sum`, and the dividend of `:avg` |
| `quarry_min(x)`, `quarry_max(x)` | The least and greatest of them, by value | `<field>:min` and `:max` of a number |
| `quarry_average(total, count)` | The float64 quotient of `total` over `count` (`quarrysql.Average`); NULL for a NULL total or a zero count | `group_sort=<field>:avg`, the order alone: the average answered is divided exactly, in Go, from `quarry_sum` and the count |
| `quarry_bucket(x, width)` | The greatest multiple of `width` not above `x` (`quarrysql.Bucket`); NULL for a value that holds no decimal | `group_by=<field>:<width>` |

The first three are aggregate functions, which `Register` and `NewDriver` register with the scalar ones.

## A driver of the application's own

What an application registers on modernc.org/sqlite's package, a function, a collation or a connection hook, reaches every SQLite database its process opens. A `sqlite.Driver` of its own keeps them to the databases opened through it. `quarrysql.NewDriver` puts quarry's functions on one:

```go
d := &sqlite.Driver{} // modernc.org/sqlite
d.RegisterConnectionHook(attachArchive)
registered, err := quarrysql.NewDriver(d)
db, err := quarrysql.Open(ctx, cfg, quarrysql.OnDriver(registered))
```

- **`Open` does all it does on the package's driver:** every setting of `Config`, the reader pool and the statement cache. The driver's connection hooks run first, as a connection opens, so a setting of `Open`'s holds over what a hook sets.
- **One driver serves several databases.** Call `NewDriver` once for it, before it opens a connection, and give what it returns to each `Open`. A second call fails, since the names are taken.
- **A database the application opens itself** takes its connector from `registered.NewConnector(dsn, size)`, for `sql.OpenDB` and then `New`.
- **Virtual table modules** registered on modernc.org/sqlite's package still reach every driver.

Held by `TestOnDriver_KeepsTwoDatabasesApart` and `TestOnDriver_TakesEverySettingAndKeepsStatements`.

## Another SQLite driver

`Functions()` is the registration contract for a database the application opens on another driver and hands to `New`: each entry's `Name` is what `filtersql.SQLite` calls, `NArgs` how many arguments it passes, and `Call` the implementation over the `database/sql/driver` values a scalar function receives. Register every entry, as a deterministic function: SQLite uses an index on an expression only when its functions are deterministic. `New` checks the release the database runs ([supported SQLite](sqlite.md#supported-sqlite)).

| Name | Arguments |
|---|---|
| `parse_decimal` | 1 |
| `parse_decimal_key` | 1 |
| `parse_decimal_float32` | 1 |
| `parse_network_key` | 1 |
| `parse_interval_key` | 1 |
| `parse_geo_near` | 6 |
| `parse_geo_in_box` | 7 |
| `parse_geo_covered_by` | 4 |
| `parse_canonical` | 2 |
| `quarry_fold` | 1 |
| `quarry_stamp` | 3 |
| `quarry_decimal_add`, `quarry_decimal_sub`, `quarry_decimal_mul` | 2 |
| `quarry_decimal_div` | 3 |
| `quarry_decimal_abs`, `quarry_decimal_ceil`, `quarry_decimal_floor`, `quarry_decimal_float` | 1 |
| `quarry_decimal_round`, `quarry_decimal_trunc` | 2 |
| `quarry_decimal_fits` | 3 |
| `quarry_average`, `quarry_bucket` | 2 |

`AggregateFunctions()` is the same contract for the aggregate functions, `quarry_sum`, `quarry_min` and `quarry_max`, one argument each: `New` returns the `Accumulator` of one group, whose `Step` takes each row's arguments and whose `Result` is the group's value. Register them too, or a list that sums or takes a minimum fails with `no such function: quarry_sum` (or `quarry_min`, `quarry_max`).

A table that declares `COLLATE quarry_decimal` needs the collation too: register `CompareDecimals` under `DecimalCollation`, for UTF-8 text.

Every interval filter calls `parse_interval_key`, every search and `$ilike` filter `quarry_fold`, and every update of a resource that declares `UpdatedAt` `quarry_stamp`. A program that registers each entry of `Functions()` gets them with the others. One that registers the functions by name must add them, or:

- Each interval filter fails with `no such function: parse_interval_key`.
- Each search and `$ilike` filter fails with `no such function: quarry_fold`.
- Each such update fails with `no such function: quarry_stamp`.

The functions need nothing from modernc.org/sqlite, but this package registers them with it and opens its databases through it, so a program on another driver that imports it links modernc.org/sqlite too.
