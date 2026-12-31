# Value model

How quarry decodes request JSON and brings each value to one canonical form before comparing or storing it: the decoder, the normalization and comparison functions, and how numbers and documents keep their value in storage.

Request documents (JSON filters, JSON Patch and merge patch bodies) decode with `core.StdlibJSON`: the standard library's JSON on `encoding/json/v2` with encoding/json's data model, refusing a member named twice, invalid UTF-8 and data after the document (E2137 in a body, E2086 in a filter), and keeping every number's literal (`json.Number`).

## Another JSON library

`core.WithJSONDecoder(d)` has a resource read requests with another JSON library. `Decode(data, v)` must read what `StdlibJSON` reads, because a decoder that is looser selects other rows than the client named: one that rounds `9007199254740993` filters on the record beside it. `Define` runs `core.CheckJSONDecoder(d)` and refuses, naming each breach and the document that showed it, a decoder that

- accepts a member named twice, at any depth;
- changes a number: in an `any` it is a `json.Number` of its text;
- stores another integer than the one sent, as 1 for `1.5` or a wrapped value for one out of the type's range;
- accepts invalid UTF-8, or an escape that is half a surrogate pair;
- accepts text after the value;
- reads another document than the one sent into an `any` or a `json.RawMessage`, or refuses one nested the 1,000 levels a column may store;
- reads a document nested more than 10,000 levels, where `encoding/json` stops. A decoder with no limit recurses as deeply as a request asks it to, and a Go process whose stack overflows ends, with no panic to recover.

`encoding/json` as it decodes by default breaks three of these, and so does a library that copies it, so one needs its strict options set. The [example server's tests](../../examples/server/json_library_integration_test.go) hold `github.com/goccy/go-json` v0.12.0 to both settings: its `encoding/json` counterpart is refused, and its `encoding/json/v2` counterpart passes under the options written there.

A program that reads requests with a decoder of its own can run `CheckJSONDecoder` as it starts. The answers are written by the binding's encoder, a setting of its own ([`quarryhttp.WithJSONEncoder`](http-encodings.md#another-json-encoder)).

## Normalization and comparison functions

| Function | Canonical result |
|---|---|
| `NormalizeInt(v, kind)` | `int64` in the signed kind's range (`reflect.Invalid`: the int64 range); `json.Number`, every Go integer kind, and integral floats within ±2^53 accepted; an unsigned kind is an error |
| `NormalizeUint(v, kind)` | `uint64` in the unsigned kind's range (`reflect.Invalid`: the uint64 range), negatives refused; otherwise as `NormalizeInt` |
| `NormalizeFloat(v, kind)` | Finite `float64`; float32 values are range-checked and rounded to the Go destination precision before binding |
| `NormalizeScalar(type, kind, v)` | Per `FieldType`: exact numbers, canonical decimal text, canonical lowercase UUID string, RFC 3339 UTC timestamp of fixed width (UTC years 0001 to 9999), string, bool, and the canonical text of a date, time, interval, inet, cidr or macaddr, and the `[]byte` that base64 text encodes, or a byte slice's own |
| `NormalizeStored(type, kind, v)` | A value a column holds, normalized as `NormalizeScalar` normalizes a request value, with the exceptions below. A cursor's values are validated through it |
| `StoredScalar(type, kind, v)` | A row's value for a column, as a driver scans it or a row field holds it, in its canonical form and `false` for NULL: read through `StoredValue`, a number given as text read as that number, then `NormalizeStored` |
| `StoredValue(v)` / `Deref(v)` | The value the database holds for a Go value, and whether it is NULL: pointers and interfaces followed (`Deref`, which does only that), then a `driver.Valuer` read, again while its value is one, a pointer-receiver Valuer included |
| `NormalizeJSON(v)` | A generic document (`map[string]any`, `[]any`, scalars) with `int64` / `uint64` / `float64` numbers; integers outside the supported range and decimal literals that change on float64 decimal round-trip are rejected |
| `CompareNumbers(a, b)` | Comparison by value without allocating: an integer exactly however it is written (`9007199254740993`, `"9007199254740993.0"`, `"9.007199254740993e15"`), against a float as the float's exact value; a fractional literal, or an integer literal beyond 64 bits, as its nearest float64 |
| `DecimalText(v)` | A decimal's canonical text: plain notation, no exponent, no leading or trailing zeros, `"0"` for either zero; from a JSON number, a numeric string, a Go number, a `core.Decimal` or a decimal text marshaler; at most `MaxDecimalDigits` (1000) digits |
| `CompareDecimals(a, b)` / `CompareDecimalText(x, y)` | Exact decimal order of any two values `DecimalText` accepts; of two texts it returned, with neither parsed |
| `ParsePointer` / `FormatPointer` / `EscapePointerToken` | RFC 6901 paths (`~0`, `~1` escapes) |
| `TypeOf(t)` | `TypeInfo{Type, Elem, NumberKind, SQLType}` — Go-only classification of a column's type; `SQLType` is empty, slices of scalars are arrays, a `[]byte` is bytes, maps/`any`/`json.RawMessage` and other slices are JSON, a nullable wrapper (`NullWrapperOf`) is its value's type, other structs are objects |
| `MemberTypeOf(t)` | `TypeOf`'s classification of a document's member or element: a nullable wrapper is the object encoding/json writes |
| `DocumentTypeOf(t)` | `MemberTypeOf`, with the bytes encoding/json writes as base64 text classified as bytes, so `minlen` and `maxlen` count them |
| `IsKeyType(t)` | Whether a `FieldType` is a scalar and so may be a key: anything but a document, array, geometry or opaque value. Key columns, relation correlation columns and target keys, and membership fields must be one |
| `NormalizeKey(types, key)` | A key with each value read as the database holds it (`StoredValue`) and normalized as its column's type (`NormalizeScalar`): the one key rule |
| `CompareCanonical(t, a, b)` | Two values of a column of type `t` in the order the SQL dialects give the column, each read as the database holds it (`StoredValue`). `filtermem.Evaluate`, key order and patch policies order and equate values through it, and keysets (`filter.KeyValueOrder`) order keys as it does |
| `CompareCanonicalTexts(t, a, b)` | Two canonical texts of values of type `t` in `CompareCanonical`'s order: a number's (a decimal's text, PostgreSQL's NaN and infinities among them) by value, any other type's by code point, which its canonical text orders as. A terms facet's ties (`filter.FacetBuckets`) order by it |
| `NonFinite(t, v)` | A stored value of a column of type `t` that is NaN or an infinity: a float's, or a decimal's as the text `numeric` writes. No request value, canonical text or facet key is one |
| `IsNaN(t, v)` | A stored value of a column of type `t` that is NaN: a float's, or a decimal's `NaN` text |
| `KeyTextOf(types, key)` / `CanonicalText(t, v)` | A key's, or one value's, canonical text, each value normalized as its column's type: equal for two keys a database holds exactly when it holds them equal (`"1.50"` and `1.5`, one instant in two zones, `-0` and `0`, a UUID in any spelling) |
| `SchemaGenerator.FieldType(field)` | Go classification combined with declared physical `SQLType`; JSON scalar/slice fields become documents, typed objects retain members, and native arrays remain arrays |

### Rules for individual functions

- `NormalizeScalar(type, kind, v)`:
  - A `time.Time` at midnight gives a date, and a `time.Time`'s wall clock a time of day, as drivers scan and pgx binds them.
  - A value of a named type reads as its kind's value: a named string (`type Stamp string`) as the string it holds for every type a string spells, timestamps and dates included, as a driver binds it.
  - A float is finite: a request value holding NaN or an infinity is an error.
- `NormalizeStored(type, kind, v)`, the exceptions:
  - A float column's NaN and infinities are kept as `float64`, and a decimal column's as the text PostgreSQL's `numeric` writes (`NaN`, `Infinity`, `-Infinity`; `corevalue.NonFinite`), since a table written outside quarry may hold them.
  - A bool column's integer 0 or 1 is `false` or `true`, as SQLite stores a boolean.
- `StoredScalar(type, kind, v)`: `filtermem.ColumnValue` (the rows `filtermem.Evaluate` reads) and `filter.KeyValueOrder` (the values a cursor is minted from, through `StoredScalarOf`, which reads what `StoredScalar` reads) read rows through it, so a DATE that pgx scans into a `time.Time` mints the date a cursor for the key holds.
- `StoredValue(v)` / `Deref(v)`:
  - `Deref` refuses more than 32 pointers and interfaces in a chain, so a `*any` holding itself is an error rather than a loop, wherever a value is read.
  - A value of a type quarry types by its Go type (`time.Time`, a UUID or decimal type, `Date`, `LocalTime`, `Interval`, `Inet`, `CIDR`, `MACAddr`) is kept as it is: its Valuer writes the canonical text `NormalizeScalar` gives it.
  - Cursors, facets, membership lookups and relation keys read stored values through it, so a scanned `*any`, an `sql.NullString` or a UUID reads alike in each.
- `CompareNumbers(a, b)`: `IsNumber(v)` is true for the same types: `json.Number` and every Go integer or float kind, named types included.
- `IsKeyType(t)`: a tenant column is narrower: a string, UUID or integer, the types `Scope.Tenant`'s text names one value of.
- `NormalizeKey(types, key)`: a key of another length is an error naming both lengths; a value its column cannot hold, NULL, or a column of no scalar type is a `*KeyValueError` naming the value's position.
- `CompareCanonical(t, a, b)` orders:
  - NULL after every value and equal to NULL.
  - Numbers and decimals by exact value.
  - A float column's NaN after `Infinity` and equal to NaN, as PostgreSQL orders float8, and a decimal column's `-Infinity`, `Infinity` and `NaN` texts alike, as it orders numeric.
  - A float32 column's finite values at float32 precision, as `real` holds them (`0.1` and `float32(0.1)` are equal there, and a value beyond float32's range is an error).
  - Strings by code point.
  - UUIDs, timestamps, dates and times by canonical text.
  - Intervals by value, as PostgreSQL compares them, a month as 30 days and a day as 24 hours (`IntervalKey`: `P1M`, `P30D` and `PT720H` are equal; [interval equality](value-types.md#interval-equality)).
  - Inet and cidr values in PostgreSQL's network order, by `NetworkKey` ([network keys](../guides/keys.md#network-keys)).
  - False before true.
  - An object (a scalar codec) by the scalar it reduces to.
  - A value the type cannot hold, a float's NaN outside a float column, and a type with no order (a document, array, geometry or opaque value) are errors, never ordered by another reading.
- `KeyTextOf(types, key)` / `CanonicalText(t, v)`:
  - It is the text includes, facets (`filtermem.FacetKeys`) and typed lookups name the value by, which the statements write too.
  - A timestamp written to PostgreSQL is held at the microsecond (`filtersql.Dialect.StoredKeyValue`), so two texts a fraction of one apart name one value there ([Timestamps](value-types.md#timestamps)).
  - NULL, NaN, the infinities and a document are errors.
  - `NormalizedKeyText(types, key)` is the same text of a key `NormalizeKey` already gave, read without normalizing it again.

## Numbers in a stored document

A row's JSON document decodes as `encoding/json` decodes it into the field's type, but for a number an `any` receives. At any depth of a `map[string]any`, a `[]any`, an `any`, or a struct's member of one of these, it is a `json.Number` of the stored digits, not a `float64`, which would round `9007199254740993` and `0.1234567890123456789`.

So:

- A document read and written back is the document that was stored.
- A [sort](../guides/json-documents.md#json-paths) by a member resumes where its page ended.
- A row patched in Go (`ApplyValidatedPatch`) holds the digits the update stores.

It holds for every row quarry reads: `Get`, `List` and its projections, the rows a write answers with, `Resource.Query` and `quarryplan.RowScanner`. The [Go client](go-client-wire.md#numbers-in-an-answer) decodes its answers the same way.

### Reading a json.Number

A `json.Number` is a string type: `n.Int64()` and `n.Float64()` read its number, `n.String()` its digits, and `encoding/json` writes it as a number. A member the application computes with is better declared, in a struct field of the type it has:

```go
type Reading struct {
	ID    string         `json:"id" db:"id" quarry:"pk"`
	Attrs map[string]any `json:"attrs" db:"attrs"`
}

celsius, ok := reading.Attrs["celsius"].(json.Number)
if !ok {
	return errors.New("the reading has no temperature")
}
degrees, err := celsius.Float64()
```

### How databases spell numbers

Every database keeps the number's value, and its own spelling of it. `1.50` and `1e2` read:

- As `1.50` and `100` from PostgreSQL's `jsonb`.
- As `1.50` and `1E+2` from CockroachDB.
- As `1.5` and `100` from SQLite, which holds [one text per value](sqlite.md#stored-documents-and-arrays).

PostgreSQL's `json` keeps the text that was stored. `Int64` refuses a spelling with a point or an exponent, whole number or not; `Float64` reads every one.

- A document used as a filter's operand is refused (422 E2073) when it holds an integer beyond `int64` or a decimal of more digits than a `float64` keeps, since the databases would compare it differently.
- A type that decodes itself (`UnmarshalJSON`) reads its numbers as it chooses.
- An answer is in JSON where the encoding a client asked for holds no such number ([encodings](http-encodings.md)).

## Documents in json and text columns

A document field's column is `jsonb`, but PostgreSQL and CockroachDB hold it as well in a `json` column or in one of text (`text`, `varchar`, `char` or `citext`), directly or through a domain.

`storage:"json"` and `storage:"text"` ([struct tags](struct-tags.md)) tell its filters so; a read and a write learn the type from the database. On a struct, map or list type that writes itself (`driver.Valuer`) the tag also declares the column JSON, so it holds the value's JSON rather than what `Value` writes ([types that write themselves](struct-tags.md#types-that-write-themselves)).

- **Read.** A map, a slice, a struct or a pointer to one decodes from the column's text as it does from `jsonb`.
  - Text that is no JSON is the read's error, naming the column.
  - The driver itself scans the text into a `json.RawMessage` or another slice of bytes, an `any`, an `sql.Scanner` and a type with pgx's `ScanText` or `ScanBytes`.
  - A `quarryplan.RowScanner` over an application's own rows decodes a text column only when `quarryplan.ScanJSON` names it.
  - A slice of scalars, such as `[]string`, is a native array, so a `text` column that holds one as JSON declares it: `quarry.ColumnType("tags", core.SQLJSON)`.
- **A value written whole.** A create, an upsert and an update store the same text in a column of text:
  - A document's JSON text, so a string keeps its quotes (`"q"`).
  - Exactly the text a struct, map or list type that is a `driver.Valuer` writes, JSON or not, `null` included, unless its storage tag or `ColumnType` declares the column JSON.
  - A document that is the JSON null and whose type is no `driver.Valuer` is SQL NULL on a create there, unless `ColumnType` declares the column JSON.
- **A merge or a member write.** The column stores the text `jsonb` gives the document it makes (`{"a": 2, "b": 1}`), so it can differ from the text of the same document written whole. An update and a batch store a merge's document alike; a batch refuses a member write ([update batches](../operations/concurrency.md#varied-native-update-batches)).

Whole values and merges are written as the column's type only once the catalog check has read it ([the catalog check](../operations/catalog-check.md)), as it has before any request runs. SQL compiled before it, or for a `filtersql.Postgres` dialect given no catalog (`WithCatalog`), takes every document column for `jsonb`:

- A `SET` clause still writes one of `json` or text, but a batch that merges into it fails (`42804` or `42846`).
- An insert stores a JSON string without its quotes and a JSON null as SQL NULL.
