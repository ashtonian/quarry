# Value types

The row types quarry ships for values Go's standard types do not carry exactly: civil dates, timestamps, bytes, times, intervals, network values, database enums and decimals. Each section says how the type reads, compares and stores. The wire forms here are JSON's. An encoding a binding adds may write a timestamp, a UUID or bytes in [a form of its own](http-encodings.md#values-in-an-encodings-own-form).

## Civil dates

Use `rowtype.Date` (or `*rowtype.Date` for a nullable column) for SQL DATE values. It is a calendar value with exactly `YYYY-MM-DD` text, JSON, filter and cursor representations. It supports equality and ordering without converting the date to an instant. TIMESTAMPTZ fields continue to use `time.Time` and RFC3339 timestamps ([timestamps](#timestamps)).

```go
type Task struct {
    ID string `json:"id" db:"id" quarry:"filter,sort"`
    DueOn *rowtype.Date `json:"due_on" db:"due_on" quarry:"filter,patch,sort"`
    DueAt *time.Time `json:"due_at" db:"due_at" quarry:"filter,patch,sort"`
}
```

`rowtype.ParseDate("2028-02-29")` validates a value. Invalid calendar dates, timestamp strings, relative-time tokens and null for a non-nullable date are refused. A nullable patch can explicitly clear a date; omission leaves it untouched. `Date.Scan` and `Date.Value` provide native database/sql and pgx interoperability; native DATE values retain their calendar components in every session timezone. The zero Date is invalid. `Date.Time()` is an explicit conversion for an internal API that requires UTC-midnight `time.Time`; it does not change the public date representation.

A `rowtype.Date` column needs no `ColumnType`: every provider reads it as it is stored. SQLite holds a date as its `YYYY-MM-DD` text, the one form quarry writes, and filters and sorts on the column itself, so an index on it serves them. A row another writer stored as a timestamp compares as that text. Request values and JSON responses remain date-only.

## Timestamps

A `time.Time` field (`*time.Time` for a nullable column) holds an instant. Its canonical text is `corevalue.FormatTimestamp`: RFC 3339 in UTC with exactly nine fractional digits (`2026-01-02T01:04:05.500000000Z`, `corevalue.TimestampLayout`). Filter values normalize to it, whatever offset a request writes (`2026-01-02T03:04:05.5+02:00` is the same instant), and cursors, patch values, update stamps and facet keys carry it.

A request writes a timestamp in RFC 3339's form exactly: two-digit fields, a fraction of at most nine digits after a dot, and `Z` or an offset within ±23:59; and its instant falls in the UTC years 0001 to 9999, which keeps the canonical text's width fixed. Anything else, a `time.Time` outside those years included, is E2073 in a filter and E2077 in a patch. PostgreSQL and CockroachDB round a timestamp to their column's precision, so a write of one the column would round past the year 9999 (`9999-12-31T23:59:59.9999995Z` in a `TIMESTAMPTZ`) is refused there too, as [a value its column cannot hold](../guides/creates.md#a-value-its-column-cannot-hold) (E2138).

A row's timestamps read back in UTC on every provider, in a nullable wrapper (`sql.NullTime`, `sql.Null[time.Time]`) and in a list (`[]time.Time`) too. The row contract (`quarryplan.RowScanner`) converts each `time.Time` a driver hands over, which pgx reads from a `TIMESTAMPTZ` in the process's local zone, and parses the text SQLite holds, so an answer's `created_at` is the same text whatever time zone the server runs in.

- **PostgreSQL**: declare the column `TIMESTAMPTZ`, which compares instants.
  - A terms facet keys it as its canonical text through `to_char(… AT TIME ZONE 'UTC', …)`, so the keys do not depend on the session's `DateStyle` or `TimeZone`.
  - PostgreSQL holds microseconds, rounding a finer value it is given half to even (`filtersql.Dialect.StoredKeyValue` gives a value as it holds it), so a key's last three fractional digits are zero, and an infinite timestamp has no bucket.
  - A `timestamp` column without a time zone holds no instant: its facet keys would follow the session's `TimeZone`.
- **SQLite** has no timestamp type, so a timestamp column holds the canonical text.
  - The zone is UTC and the width fixed, so text order is time order: ranges, sorts, keyset seeks and facets on the column agree with PostgreSQL for values at whole microseconds, and filters and sorts compare the column itself, with no expression to index.
  - Declare it `DATETIME` or `TIMESTAMP` to scan it into a `time.Time`: modernc.org/sqlite parses the canonical text in a column of either type, and returns a `TEXT` column's as a string.
  - The SQLite dialect's `MarshalValue` writes that text from a `time.Time`, a pointer to one, a `sql.NullTime` or any `driver.Valuer` that writes one, or RFC 3339 text, and each element of a list of timestamps (`[]time.Time`, stored as JSON text) the same way; filters, cursors, patches and stamps bind it.
  - Rows the application writes itself must hold it too: bind `corevalue.FormatTimestamp(t)`, or `MarshalValue`'s result.
  - modernc.org/sqlite stores a `time.Time` bound directly as `t.String()` in the value's own offset, which neither compares nor facets as an instant.

Go compares timestamps at the nanosecond (`corevalue.CompareCanonical`, `corevalue.CanonicalText`, `filtermem.Evaluate`, a patch's `AllowedValues`), as SQLite holds a timestamp column and either database a document's member. A PostgreSQL `TIMESTAMPTZ` column holds a value rounded to the microsecond, so a value finer than that is where the two differ:

- There a filter's `{"at": {"$eq": "2026-01-02T03:04:05.0000004Z"}}` selects the row holding `…05.000000Z`, which `Evaluate` finds unequal.
- A patch's `DeniedValues` refuses a timestamp in the same microsecond as a listed one (`corevalue.MicrosecondTimestamp`), since the column would hold the write as the denied value.
- An update batch holds its keys as PostgreSQL does (`Dialect.StoredKeyValue`), so the rows `Current` returns check against them.
- A value at a whole microsecond, `t.Truncate(time.Microsecond)`, is held as written, and every comparison agrees on it.

To migrate a SQLite database whose timestamps were written another way, rewrite each one as the canonical text of its instant. In Go: read it into a `time.Time` (modernc.org/sqlite parses its own text in a column declared `DATE`, `DATETIME` or `TIMESTAMP`) and write back `corevalue.FormatTimestamp(t)`. Until a column is rewritten, rows written in different offsets compare, sort and facet by their text, not their instant.

## Bytes

A `[]byte` field, or a named slice of bytes, is a `bytes` column (`core.FieldTypeBytes`): `bytea` on PostgreSQL and CockroachDB, a BLOB on SQLite. `*[]byte` and `sql.Null[[]byte]` are nullable ones, and a nil slice is NULL while an empty one is no bytes.

```go
type Upload struct {
    ID     string `json:"id"     db:"id"     quarry:"filter,sort"`
    Digest []byte `json:"digest" db:"digest" quarry:"patch"`
}
```

- **On the wire** a value is standard base64 text with padding, as encoding/json writes a `[]byte`: `{"digest":"AP8Q"}` stores the three bytes `00 FF 10`. Any other value, an array of numbers included, is refused with E2077 before anything is written. OpenAPI documents it as a string whose `contentEncoding` is `base64`.
- **A patch** takes `replace`, and `remove` or a merge null where the column is nullable. A validator receives the decoded `[]byte`, not its text, and a policy's `AllowedValues` and `DeniedValues` list values as a `[]byte` or as base64 text. The `minlen` and `maxlen` tags bound the number of decoded bytes on every write (E2077, as a string's length), and `enum` does not apply.
- **A filter** tests it for NULL only (`$null`, `$not_null`, `$exists`). It is not sortable, facetable or a key.
- **In a `json` or `jsonb` column** on PostgreSQL or CockroachDB, and in one declared JSON with `quarry.ColumnType(column, core.SQLJSONB)` on any provider, it is a JSON string of the base64 text (`"AP8Q"`), which a read decodes. Use `json.RawMessage` for a column whose JSON the field should hold as it is.
- **In a column of text** on PostgreSQL or CockroachDB it is the text the bytes spell; bytes that are not UTF-8 are the write's error. SQLite holds the bytes as a BLOB whatever type the column declares.

These are not `bytes`:

- A byte array (`[32]byte`), which encoding/json writes as an array of numbers and quarry types `any`.
- A `[]byte` type with its own `Value`, `MarshalJSON` or `MarshalText`, such as `net.IP`, which stores what it writes.
- `json.RawMessage`, which is a document.
- A `[]byte` inside a document, which stays the base64 text the document holds.

## Time, interval and network values

Five value types give SQL types that Go would otherwise hold as a `string` one canonical text each, as `rowtype.Date` does for DATE. Request values, patches, JSON, SQL parameters and cursors use the canonical text, so both backends hold the same text and a filter compares the same values on each. Use a pointer for a nullable column.

| SQL type | Go type | Canonical text | Input accepted | Default operators |
|---|---|---|---|---|
| `time` | `rowtype.LocalTime` | `HH:MM:SS`, then `.` and 1–6 digits without trailing zeros (PostgreSQL's output); text order is time order | The same, with up to 9 fractional digits when those past the sixth are zeros. `24:00:00`, a leap second and an offset are refused | `$eq` `$ne` `$gt` `$gte` `$lt` `$lte`; sortable |
| `interval` | `rowtype.Interval` (`Months`, `Days`, `Microseconds`, as PostgreSQL holds it) | ISO 8601, as PostgreSQL's `iso_8601` IntervalStyle writes it: `P1Y2M3DT4H5M6.5S`, `P1DT-1H`, `PT0S` | ISO 8601 designators `P[nY][nM][nW][nD][T[nH][nM][nS]]`, each field signed, a fraction on seconds only | `$eq` `$ne` `$in` `$nin` |
| `inet` | `rowtype.Inet` (a `netip.Prefix`, host bits kept) | The address as `net/netip` writes it, with `/bits` only when shorter than the address | Any address or address/bits `netip` parses; a zone is refused | `$eq` `$ne` `$in` `$nin` |
| `cidr` | `rowtype.CIDR` | `address/bits` | address/bits with no host bits set | `$eq` `$ne` `$in` `$nin` |
| `macaddr` | `rowtype.MACAddr` | Six lowercase colon-separated octets | The six-octet forms `net.ParseMAC` reads | `$eq` `$ne` `$in` `$nin` |

```go
type Session struct {
    ID         string          `json:"id" db:"id" quarry:"filter,sort"`
    StartsAt   *rowtype.LocalTime `json:"starts_at" db:"starts_at" quarry:"filter,patch,sort"`
    Idle       *rowtype.Interval  `json:"idle" db:"idle" quarry:"filter,patch"`
    ClientIP   *rowtype.Inet      `json:"client_ip" db:"client_ip" quarry:"filter,patch"`
    AllowedIPs []rowtype.Inet     `json:"allowed_ips" db:"allowed_ips" quarry:"filter,patch"`
}
```

How the value types compare, sort and facet:

- Equality and sets compare values: `192.168.0.5` and `192.168.0.5/24` are different inet values, as in PostgreSQL.
- The canonical text of an inet, cidr, macaddr or time names its value one-to-one. An interval's does not: an interval filter compares by value, as PostgreSQL does, so `P30D` matches `P1M` ([interval equality](#interval-equality)).
- Text order is not the order of an interval or an address, so interval, inet, cidr and macaddr offer no range operator and cannot be sorted; a key of inet or cidr values pages in PostgreSQL's network order ([network keys](../guides/keys.md#network-keys)).
- An interval, inet or cidr field cannot be a facet: PostgreSQL's text of those values is not the canonical text, so the backends would key its buckets differently. A time or macaddr field can.
- A slice of a value type is a native array (`INET[]`); its element conditions take the element's operators.

Each type's `Scan` reads the text drivers return: PostgreSQL's output, pgx's text (`10:30:00.500000`, an inet host as `/32`, an interval as `14 mon 3 day 04:05:06.500000`), every IntervalStyle and `abbrev()`'s IPv4-compatible dotted form, and the canonical text SQLite holds.

- An `Interval` reads the same under any IntervalStyle, from the binary value and from every style's text, and it implies `ColumnType(column, core.SQLInterval)`. A `string` field whose column declares `core.SQLInterval` reads the ISO 8601 text, which quarry has PostgreSQL and CockroachDB write.
- A column of a value type may declare only the storage that type reads through (`SQLInet` for an `Inet`, `SQLCIDR` for a `CIDR`, `SQLInterval` for an `Interval`, the array types for their slices) or a JSON type.
- An infinite PostgreSQL interval has no ISO 8601 form and is refused on read.

### Interval equality

An interval filter's `$eq`, `$ne`, `$in` and `$nin`, and an interval array's `$contains` and element conditions, compare by value on every provider, as PostgreSQL's own `=` does: by one total of microseconds that counts a month as 30 days and a day as 24 hours (`interval_cmp_value`).

- So `{"retention":"P30D"}` matches a row that stores `1 mon`, `30 days` or `720:00:00`, and `P1DT-1H` matches `PT23H`.
- A column still stores and reads back the fields it was written with: `P30D` reads back as `P30D` and `P1M` as `P1M`.
- A policy's allowed and denied values compare the same way, so denying `P1M` denies `P30D` and `PT720H` ([value constraints](../guides/policies.md#patch-policies)).
- An update that skips unchanged rows compares what the row stores, so writing `P30D` over a stored `P1M` changes the row ([skipping unchanged rows](../guides/updates.md#skipping-unchanged-rows)).

One encoding of the value, `corevalue.IntervalKey` — 16 bytes, the whole days (months·30 + days + ⌊µs/86400e6⌋) as a big-endian int64 with its sign bit flipped, then the microseconds within the day — is the equality everywhere quarry holds it:

| Provider | An interval filter compares | Index that serves it |
|---|---|---|
| PostgreSQL | The column with its own `=`: `v = $1::interval`, `v = ANY($1::text[]::interval[])`, `tags @> $1::text[]::interval[]` | `INDEX (v)`; `GIN (tags)`; custom and generic plans alike |
| CockroachDB | The value as a `DECIMAL` of seconds, which is exact: `(v)::DECIMAL = $1::INTERVAL::DECIMAL`, `= ANY($1::STRING[]::INTERVAL[]::DECIMAL[])`, `(tags)::DECIMAL[] @> …` — CockroachDB's own interval `=` disagrees with PostgreSQL's on fields of mixed signs | `INDEX ((v::DECIMAL))`; `INVERTED INDEX ((tags::DECIMAL[]))` ([quarrycrdb](cockroachdb.md#intervals)) |
| SQLite | `parse_interval_key(v) = parse_interval_key(?)`, the value's `corevalue.IntervalKey`, which [`quarrysql`](sqlite-functions.md) registers | `INDEX (parse_interval_key(v))`; an array is JSON text, which no index reads |

The key orders as the totals do, but no sort, range or key uses that order: an interval has no range operator, cannot be sorted, and is no key column ([keys](../guides/keys.md)).

## Database enums

A string field whose column is a database enum declares it with `storage:"enum"`, and lists the type's labels in its `enum` tag in the order the type declares them. A relation whose one target key column is an enum declares it the same way on its field, and a relation a model declares takes it from the target definition's key:

```go
type Ticket struct {
    ID       int64    `json:"id"       db:"id"       quarry:"filter,sort"`
    Priority string   `json:"priority" db:"priority" quarry:"filter,sort,facet,patch" storage:"enum" enum:"low,medium,high,'it''s urgent'"`
    Levels   []string `json:"levels"   db:"-"        quarry:"filter,include,facet" relation:"ticket_levels,ticket_id,level" storage:"enum" enum:"low,medium,high,'it''s urgent'"`
}
```

```sql
-- PostgreSQL and CockroachDB
CREATE TYPE priority AS ENUM ('low', 'medium', 'high', 'it''s urgent');
-- SQLite: the label as text
CREATE TABLE tickets (id INTEGER PRIMARY KEY, priority TEXT CHECK (priority IN ('low', 'medium', 'high', 'it''s urgent')));
```

Values order by their label's position, not their text, on every provider: `low`, `medium`, `high`, `it's urgent`, where text order puts `high` first. That one order is a sort's and a keyset's, a key's pages and an update batch's lock order, an include's targets for each owner, and the order of a terms facet's buckets of one count.

| Provider | Column | Order |
|---|---|---|
| PostgreSQL | The enum type | The column's own (`ORDER BY priority`): an index on the column serves sorts and seeks, and a key's primary key index its pages, forwards and backwards (`TestKeyPlans_EnumKeysReadThePrimaryKey`) |
| CockroachDB | The enum type | The column's own |
| SQLite | `TEXT` holding the label | `CASE priority WHEN 'low' THEN 0 WHEN 'medium' THEN 1 … END`, the labels in the tag's order, which an index on that expression serves ([index design](../operations/indexes.md)); a text that is no label orders as NULL, so a `CHECK` keeps it out |

Requests on an enum field:

- Filters take equality, sets and the NULL tests of its labels (default `eq ne in nin`; `null` and `not_null` when declared in `filter_ops`).
- A value that is no label is E2087; a range or a pattern in `filter_ops` fails generation, as does `search` on the field, since text order and parts of a label mean nothing to the type.
- A key of the type takes `eq` and `in`, and an update by a key that is no label is `ErrKeyInvalid`.
- A patch writes a label, which the `enum` tag validates (E2077 otherwise); the database binds it as the enum.

The tag must list the type's labels in its order: PostgreSQL and CockroachDB order by the type, SQLite by the tag.

On PostgreSQL and CockroachDB, `Provider.Check` and a resource's first request hold the resource to it ([the catalog check](../operations/catalog-check.md)). Each of these is an `*quarryerr.EnumMismatchError`, the resource refused for the process's life:

- A column whose type is an enum, or a domain over one, without `storage:"enum"`.
- A field declaring an enum of a column that is none.
- Labels that differ from the type's in members or order.

Where the field declares no enum, the error gives the `enum` tag the type's labels make.

A label added to the type goes into the tag, in its place, in the same release, and on SQLite the `CASE` index is recreated with it; the PostgreSQL and CockroachDB providers see it after a restart.

Generation refuses `storage:"enum"`:

- On a field that holds no string.
- On a relation whose target key is not one string column.
- Without labels or with a label listed twice.

`quarry.ColumnType` declares no enum (`core.SQLEnum` is refused there) and no other type for such a column.

## Decimals

A decimal field holds an exact number: PostgreSQL `numeric`, SQLite `NUMERIC` or `REAL`. Its Go type is any named type whose value or pointer has the method set `Coefficient() *big.Int` and `Exponent() int32` (`core.Decimal`) — `github.com/shopspring/decimal`'s `Decimal` and `*Decimal` among them. The type is recognized by that shape, so quarry's core depends on no decimal library. A decimal library type with another method set declares its column `storage:"scalar:decimal"`; a document member declares itself in `paths` (`price:decimal`).

```go
type Invoice struct {
    ID    string           `json:"id"    db:"id"    quarry:"filter,sort"`
    Total decimal.Decimal  `json:"total" db:"total" quarry:"filter,patch,sort"`
    Tip   *decimal.Decimal `json:"tip"   db:"tip"   quarry:"filter,patch,sort"`
}
```

A request writes a decimal as a JSON number or as a string in the JSON number grammar (`"10.50"`, `"1.5e2"`; shopspring marshals a string).

- Hexadecimal, a leading `+` or `.`, a trailing `.`, leading zeros, NaN and infinities are refused: E2073 in a filter, E2077 in a patch.
- Every accepted value normalizes to one canonical text (`core.DecimalText`), so `"10.50"`, `10.5` and `"1.05e1"` are all `"10.5"`.
- A value with more than `core.MaxDecimalDigits` (1000, PostgreSQL's limit on a declared precision) digits in plain notation is refused, so a short exponent literal cannot expand into a million-digit bound value.

Filters take the numeric operators (default `eq ne gt gte lt lte in nin`; the NULL tests when declared in `filter_ops`). Comparison is exact and by value on every backend, never by text:

- SQL compares it as the dialect's exact decimal (`Dialect.DecimalValue` and `DecimalOrder` of a `filtersql.DecimalColumn`, `DecimalMember` or `DecimalParam` operand: `numeric` on PostgreSQL; on SQLite the functions [`quarrysql`](sqlite-functions.md) registers).
- A memory backend compares with `core.CompareDecimals`.
- A keyset cursor carries the canonical text.

So `9.5` sorts and seeks before `10.25`.

A patch replaces a decimal with its canonical text, which the column parses; patch policy `Min`, `Max` and allowed and denied values compare a decimal path by value.

| Backend | Storage and precision |
|---|---|
| PostgreSQL | `numeric` holds every decimal exactly; a declared scale (`numeric(12,4)`) rounds what it stores, as PostgreSQL does, unless the field's `numeric:"12,4"` tag refuses it. Facet terms count by `trim_scale(value)::text`, so `2` and `2.00` share a bucket |
| SQLite | No decimal type, so quarry reads a decimal through two deterministic functions, `parse_decimal_key` and `parse_decimal`. Register them with [`quarrysql.Register`](sqlite-functions.md) before the database opens; a connection without them fails the statement (`no such function: parse_decimal`) rather than rounding |

More on those backends:

- `numeric` also holds `NaN`, `Infinity` and `-Infinity`, which no request writes: they order, page and filter as `numeric` orders them, and no facet keys one ([non-finite numbers](../guides/lists.md#non-finite-numbers)).
- SQLite's two functions:
  - `parse_decimal_key`, a BLOB that orders as the value and is equal exactly where values are, for equality, sets, ranges, sorts, keyset seeks and range facets, so one expression index serves every filter and sort ([index design](../operations/indexes.md)).
  - `parse_decimal`, its canonical text, for facet terms and the value a statement reads.
- SQLite's decimal columns:
  - Declare a decimal column `TEXT` to hold every decimal exactly, with [`COLLATE quarry_decimal` and a CHECK](sqlite-functions.md#exact-decimals) for its order, its uniqueness and its precision: quarry writes the canonical text, and reads a JSON number another writer stored (`10.50`, `1.05e1`) by value.
  - A `NUMERIC` or `REAL` column converts text to REAL beyond 64-bit integers, keeping 15 significant digits: quarry compares exactly what it holds, which the column has already rounded.
- SQLite has no decimal NaN or infinity: `parse_decimal` reads that text, which only a table written outside quarry holds, as NULL, and a page ending on it seeks as a NULL boundary ([non-finite numbers](../guides/lists.md#non-finite-numbers)).

A slice of decimals stays a `json` document: its elements' wire form is a string each, which no native array column holds as numbers. A decimal path member is a JSON number, or a JSON string in plain notation (`"9.50"`, not `"1e3"`) of at most 1000 characters; anything else is absent ([JSON paths](../guides/json-documents.md#json-paths)).
