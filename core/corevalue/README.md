# quarry/core/corevalue

## Overview

The rules every backend agrees on for a value of a column, over the types [`quarry/core`](../README.md) models: normalizing a request value, a value's one canonical text, comparison and order, key text, and the stored and storage forms. quarry's parsers (`filter`, `patch`), its engine and the SQLite provider's functions all read values through these rules, so a filter evaluated in Go, a keyset cursor, a facet and a SQL statement agree on which values are equal and which come first.

Most applications reach them through `quarry`, `filter` and `patch`. Import the package to hold a store of your own to the same rules, or to write a timestamp as quarry does:

```go
stamp := corevalue.FormatTimestamp(time.Now())

decimal := core.TypeInfo{Type: core.FieldTypeDecimal}
order, err := corevalue.CompareCanonical(decimal, "1.50", "1.5") // 0: equal by value
```

The focused [example](example_test.go) is compiled and output-checked in the unit suite. The guides cover each rule where a request meets it: [values and types](../../docs/guides/declare-a-resource.md), [queries](../../docs/guides/lists.md) and [patches](../../docs/guides/patches.md).

## Configuration

None. The limits a request's values are held to are the parsers' (`core.ParserConfig`, [parser and generator options](../../docs/reference/parser-options.md)); the rules here take the column's type (a `core.TypeInfo`, or its `core.FieldType` where that alone decides) and the value.

## External Dependencies

`github.com/ashtonian/pkg/gowalker`, which writes the Go type an error names, without its struct tags. No service, file or environment variable is read.

## API

Order:

- `CompareCanonical`: two values of a column's type in the order the SQL dialects give it. It is the one order filters, keysets, keys, patch policies and untyped lookups compare by. A value the type cannot hold, a float's NaN outside a float column or an unordered type is an error.
  - NULL last.
  - Numbers and decimals by value.
  - A float column's NaN after `+Inf` and equal to NaN, as PostgreSQL orders float8.
  - A decimal column's `NaN` and infinity texts as PostgreSQL orders numeric.
  - A float32 column's finite values at float32 precision.
  - Strings by code point.
  - A database enum's labels by their position (`core.TypeInfo.Enum`).
  - Inet and cidr values in PostgreSQL's network order (`NetworkKey`).
  - Intervals by value as PostgreSQL compares them (`IntervalKey`: `P1M`, `P30D` and `PT720H` are equal).
  - Other text types by canonical text.
  - False before true.
- `CompareCanonicalTexts` (two canonical texts in that order: numbers by value, network values by `NetworkKey`, intervals by `IntervalKey`, a database enum's labels by their position, other types by code point; a terms facet's ties).
- `TextOrdered` (whether a type's canonical texts order by code point as its values do: every key type's but a number's, a network value's and an interval's, so a walk may compare them as text).
- `NetworkKey`: an inet or cidr value's order key.
  - Bytes that order bytewise as PostgreSQL orders the values — the family, IPv4 first, the network address, the prefix length, then the address — and are equal exactly where the values are.
  - The one encoding of that order, which `CompareCanonical` and SQLite's `parse_network_key` share, and a persisted format an index on that function holds.
- `IsNetworkType` (inet or cidr).
- `IntervalKey`: an interval's comparison key from its ISO 8601 text.
  - 16 bytes, the whole days — months·30 + days + ⌊µs/86400e6⌋ — as a big-endian int64 with its sign bit flipped, then the microseconds within the day.
  - So they are equal exactly where PostgreSQL's `interval_cmp_value` is, a month as 30 days and a day as 24 hours, and order bytewise as it orders intervals.
  - The one encoding of interval equality, which `CompareCanonical` and SQLite's `parse_interval_key` share, and a persisted format an index on that function holds.
  - No sort, range or key uses its order: `core.ErrIntervalKey` refuses an interval key column.

Scalars:

- `Scalar`: a key type's value as `CompareCanonical` compares it, held without an interface.
  - It holds a number by value — an integral float within 64 bits as its integer, -0 as 0, every NaN as one — a decimal's canonical text or its NaN or infinity, an interval's `IntervalKey`, any other type's canonical text, a boolean.
  - Each value has one `Scalar`, so `==` holds exactly where `CompareScalars` orders two equal and a map keyed by `Scalar` is a set of values.
  - The zero `Scalar` is no value.
- `ScalarOf` (a value of a column's type as its `Scalar`, read as `StoredValue` reads it; NULL, a value the type cannot hold and an unordered type are errors).
- `StoredScalarOf`: a row's stored value as its `Scalar`, the `Scalar` `ScalarOf` reads from `StoredScalar`'s value, and false for NULL.
  - A value a store holds in its canonical form is read without normalizing or boxing it, for a reader of every row. Such a value is a string column's string, a UUID's or a timestamp's canonical text, a signed 64-bit int column's `int64`, a float64 column's `float64`, a decimal's text, a bool.
  - Any other is normalized once and read from its canonical value, never parsed twice.
  - It is the one reading a filter, a sort key and a memory store's key share.
- `CompareScalars`: two `Scalar`s of one type in `CompareCanonical`'s order. `CompareCanonical` orders a number by the one number order both share, read without its `Scalar`, and any other value as its `Scalar`; ok is false for two of different kinds.
- `OrderScalars`: any two `Scalar`s in a total order, as a tree of keys needs. That is `CompareScalars`' where it orders them, and two of different kinds, which a column of no declared type may hold in two rows, by kind — numbers, decimals, texts, network values, intervals, booleans, enum labels, the zero `Scalar` last.
- `ScalarSet`: a set of `Scalar`s holding a value exactly where `==` finds it, keyed by a text or a `uint64` so a lookup never hashes a `Scalar`; the zero set is empty. `Grow` sizes it for a count of members of one kind before they are added, so a `$in` of thousands allocates its index once.
- `IntScalar`, `UintScalar`, `FloatScalar`.
- `DecimalScalar` (a decimal's canonical text, or PostgreSQL's `NaN` and infinity texts).
- `TextScalar` (a canonical text).
- `NetworkScalar` (an inet's or cidr's canonical text, ordered by its `NetworkKey`).
- `BoolScalar`.
- `Scalar.Text` (the text it holds: a decimal's canonical text, a text or network type's, an enum's label or an interval's `IntervalKey`).
- `Scalar.Bool`.
- `Scalar.Value`: the `Scalar` boxed as a column of a type holds it, the value `StoredScalar` reads, and nil for the zero `Scalar` and an interval's, whose key no one text spells. It allocates, so a reader comparing `Scalar`s boxes one only where a comparison takes a boxed value.
- `Scalar.CanonicalText`: the canonical text of the value a `Scalar` holds as a column of a type holds it.
  - It is the one encoding of a value's text, which `CanonicalText` and `KeyTextOf` write a normalized value through, so a reader holding `Scalar`s — a terms facet counting in Go — keys a value as a statement does without boxing it.
  - A float's or a decimal's NaN or infinity, an interval's and the zero `Scalar` have none.
- `Scalar.NonFinite` (a float's or a decimal's NaN or infinity, as `NonFinite` reports a stored value's).

filter reads a scalar array's elements and a document's typed members as `Scalar`s, so each element comparison, `$contains` and `$in` set compares by this one order without boxing.

Stored values:

- `StoredValue`: the value the database holds for a Go value, and whether it is NULL.
  - Pointers and interfaces followed as `core.Deref` follows them, a `driver.Valuer` read, a type quarry types by its Go type (`core.IsTypedScalar`) kept as it is.
  - The one reduction cursors, facets, memberships and relation keys share.
  - More than 32 pointers and interfaces in a chain, such as a `*any` holding itself, is an error, for this and every reader below that follows them.

Values:

- `NormalizeInt`, `NormalizeUint`, `NormalizeFloat`.
- `NormalizeScalar` (a named string read as the string it holds for every type a string spells).
- `NormalizeStored` (a stored value: `NormalizeScalar`, a float column's NaN and infinities kept, and a decimal column's as `numeric`'s text, a bool column's 0 and 1 read as SQLite stores them).
- `NonFinite` (a stored float's or decimal's NaN or infinity).
- `StoredScalar` (a row's value as a driver scans it, in its column's canonical form: `StoredValue`, then `NormalizeStored`; NULL is absent).
- `StorageValue`: a Go value in the one form a row stores it, which SQLite's dialect binds, a document or an array [in the one text of its value](../../quarrysql/README.md#stored-documents-and-arrays), and a store holding rows itself keeps:
  - NULL for nil, a nil pointer or a nil array.
  - A date and a timestamp as their canonical text.
  - A document, a geo shape or an array as its JSON text, each element of a list of timestamps canonical.
  - A `driver.Valuer` as the value it writes unless the column declares JSON or is a native array.
  - Bytes as themselves, or those the base64 text a request holds them as encodes.
  - Anything else as its `driver.Value`.
  - An integer above int64 refused.
- `StoredInteger` / `ErrIntegerBeyondStorage` (an integer above int64, alone, behind pointers or in a list, which no provider stores; a chain `core.Deref` refuses and lists nested more than 1,000 deep, as a list holding itself is, are errors too — [integer storage](../../docs/reference/providers.md#integer-storage)).
- `NormalizeJSON`.
- `JSONEqual` (document equality as jsonb compares).
- `CompareNumbers`, `IsNumber`.
- `PortableDecimal` (a JSON number literal every backend compares as the same value).
- `AnySlice`.
- `FormatTimestamp` / `TimestampLayout` (canonical timestamp text: UTC, nine fractional digits, fixed width).
- `MicrosecondTimestamp` (that text as a PostgreSQL `TIMESTAMPTZ` column holds it: rounded to the microsecond as PostgreSQL rounds, ties to even).
- `StampAfter` (the stamp a write leaves over a row's stored one: the later of its time and the stored stamp plus a step, as canonical text, which `patch.ComposedPatch.Apply` and SQLite's `quarry_stamp` compute for `quarry.UpdatedAt`).
- `FoldText` (text lower-cased by Unicode's simple mapping, one code point to one: what `$ilike` and substring search compare, and SQLite's `quarry_fold`).
- `CheckText` / `CheckValueText` / `ErrInvalidText` (request text holding U+0000 or invalid UTF-8, which no backend compares as written, refused where request values are read — `CheckValueText` reaches every string of a normalized value, member names included; stored values are not checked).

Keys:

- `NormalizeKey` (the one key rule for a `core.Key`: a value per column, each read as the database holds it and normalized as its column's type; the root package's targets, owners and parsed keys, patch's relation keys and filter's key sets all bind through it).
- `KeyValueError` (the position of the value `NormalizeKey` refused).
- `KeyText` (a key's text, as includes and facets name a row: a one-column key's value, a longer key's compact JSON array of its values' texts, which PostgreSQL's `array_to_json` and SQLite's `json_array` write for the same row).
- `KeyTextOf` / `CanonicalText` (a key's, or one value's, canonical text, each value normalized as its column's type: equal exactly when the database holds two keys equal, and the text includes, facets and typed lookups name a value by).
- `NormalizedKeyText` (`KeyTextOf` of a key `NormalizeKey` already gave, without normalizing it again).
- `CanonicalValue`: the value `CanonicalText` writes out — a string, bool, `int64`, `uint64` or `float64` — `==` exactly when the texts are equal, so a set of values is a map keyed by it. A value already in that form, as a stored value is, is returned as it is, without allocating.

## Build and test

From the repository root:

```bash
go test -tags=unit ./core/corevalue/          # the rules, the example
go test -tags=unit -race ./core/corevalue/    # as the nightly run does
go test -tags=unit -bench . -run '^$' ./core/corevalue/   # the keyset walk benchmarks
```

`internal/ordertest` is the canonical order of every scalar field type, which `CompareCanonical`, `CanonicalText` and each provider's dialect are run against, and `internal/intervalgrid` holds `IntervalKey` to PostgreSQL's comparison of intervals. The integration suites (`internal/corpus`) run the same values through each provider.

## Operations

The package does no I/O, starts no goroutines and holds no state, so it has no health check, metrics or logs. Its failures are values:

- *A request value refused*: `NormalizeScalar`, `NormalizeKey` and the other normalizers return a plain error that says what is wrong with the value (`300 overflows uint8`, `invalid civil date "…"`). The parsers answer it as the request's fault, a `*quarryerr.Error` under a code of the [error catalog](../../docs/reference/error-codes.md); this package imports no error type. `KeyValueError` gives the position of the key value `NormalizeKey` refused.
- *`ErrInvalidText`*: request text holds U+0000 or invalid UTF-8, which PostgreSQL refuses and SQLite compares differently. Check where the value entered the request: `CheckText` and `CheckValueText` are applied where request values are read, never to stored values.
- *`ErrIntegerBeyondStorage`*: an integer above int64, which no provider stores, refused before any statement runs. A `uint64` field holds `0` to `math.MaxInt64` on every provider ([integer storage](../../docs/reference/providers.md#integer-storage)).
- *`ErrDocumentBeyondStorage`*: `StorageValue` refuses a document, array or geo shape whose JSON nests more than 1,000 levels, the deepest SQLite's JSON functions read; patch's SQL builder reports it as the request's E2074 naming the path, before any statement runs. A request reaches it only through a parser configured past `(*core.ParserConfig).Validate` (a `patch.NewParser` given `MaxDocumentDepth` above 1,000), since `MaxDocumentDepth` refuses the value at parse first.
- *Two values incomparable*: `CompareCanonical` returns an error for a value the type cannot hold, a float's NaN outside a float column or an unordered type (a `json` document, an array). The column's declared type and the value's disagree: check the resource's declaration against the table.

`IntervalKey` and `NetworkKey` are persisted formats: an SQLite index on `parse_interval_key` or `parse_network_key` holds their bytes, so a change to either encoding needs those indexes rebuilt.

## Security

- Request text is untrusted. A normalizer reads a value only as its column's type and returns that type's canonical form, so what reaches a SQL parameter, a cursor or a key is that form and never the text as sent; a type the rules do not normalize passes through unchanged.
- `CheckText` refuses the two byte sequences the backends disagree on.
- An error names the value it refused or the Go type it was handed: the value is the caller's own input, safe to return to that caller, and bounded by the parsers' request limits before it is written to a log.
- A Go value that holds itself, through a pointer or a list, is refused past a bounded depth by every rule that follows one, so an application's malformed value is an error and never a hung or crashed process.
- Stored values are trusted as the database returned them and are not checked again.

## Code Map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`value.go`](value.go) | `NormalizeScalar`, `NormalizeStored`, `StoredScalar`, canonical timestamps, `AnySlice`, `CheckText` / `CheckValueText` / `ErrInvalidText`; the row value types' normalization, over `rowtype`'s parsers |
| [`number.go`](number.go) | Exact integer / float normalization and comparison, `NonFinite`; exact integer reading of a number literal in any spelling, over the one number grammar (`internal/corebase`) |
| [`json.go`](json.go) | `NormalizeJSON` — canonical JSON documents |
| [`json_equal.go`](json_equal.go) | `JSONEqual` — document equality, numbers by value |
| [`compare.go`](compare.go) | `CompareCanonical`, `CanonicalText`, `CanonicalValue`, `CompareCanonicalTexts`, `TextOrdered`: a type's one order and canonical text |
| [`scalar.go`](scalar.go) | `Scalar`, `ScalarOf`, `StoredScalarOf`, `CompareScalars`, `OrderScalars`, `ScalarSet` and the `Scalar` constructors: a key type's value unboxed, and the one order `CompareCanonical` shares; an enum label's `Scalar`, its position |
| [`key.go`](key.go) | `NormalizeKey`, `KeyValueError`, `KeyText`, `KeyTextOf`, `NormalizedKeyText` |
| [`network_key.go`](network_key.go) | `NetworkKey`, `IsNetworkType`: PostgreSQL's order of network values as bytes |
| [`interval_key.go`](interval_key.go) | `IntervalKey`: PostgreSQL's interval equality and order (`interval_cmp_value`) as 16 bytes, and an interval's `Scalar` |
| [`stored.go`](stored.go) | `StoredValue`: a Go value as the database holds it, through its `driver.Valuer`s |
| [`storage.go`](storage.go) | `StorageValue`: a Go value in the form a row stores it; `StoredInteger`, the int64 bound every provider stores integers within; `ErrDocumentBeyondStorage`, a document nested past the 1,000 levels SQLite's JSON functions read |
| [`search.go`](search.go) | `FoldText` |
| [`example_test.go`](example_test.go) | The output-checked example: exact request numbers, a canonical timestamp, and a decimal's canonical text and order |
| [`canonical_value_test.go`](canonical_value_test.go) | In-package: `CanonicalValue` holds a value already canonical without allocating; canonical UUID text |
| [`number_test.go`](number_test.go) | In-package: `NormalizeInt`, `NormalizeUint`, `NormalizeFloat`, `CompareNumbers`, `IsNumber` and the number grammar every reader shares |
| [`race_on_test.go`](race_on_test.go), [`race_off_test.go`](race_off_test.go) | Whether the race detector runs, which the in-package tests that count allocations read |
| [`compare_test.go`](compare_test.go) | `CompareCanonical`, `CanonicalText`, `CompareCanonicalTexts` |
| [`scalar_test.go`](scalar_test.go) | `Scalar`, `ScalarOf`, `StoredScalarOf`, `ScalarSet` |
| [`named_scalar_test.go`](named_scalar_test.go) | `NormalizeScalar` of named scalar types and of a pointer `encoding.TextMarshaler` |
| [`key_test.go`](key_test.go) | `NormalizeKey`, `KeyText`, `KeyTextOf` |
| [`interval_key_test.go`](interval_key_test.go) | `IntervalKey` against PostgreSQL's interval comparison |
| [`network_key_test.go`](network_key_test.go) | `NetworkKey` against PostgreSQL's network order |
| [`stored_test.go`](stored_test.go) | `StoredValue` through pointers and `driver.Valuer`s and its chain bound; `StoredScalar`; `StorageValue` and its depth bound |
| [`search_test.go`](search_test.go) | `FoldText` |
| [`text_test.go`](text_test.go) | `CheckText`, `CheckValueText` |
| [`timestamp_test.go`](timestamp_test.go) | `NormalizeScalar`'s canonical timestamps: fixed width, idempotent, RFC 3339 and four-digit years only |
| [`number_bench_test.go`](number_bench_test.go) | Benchmarks of a keyset walk's comparisons over stored key values (`BenchmarkKeysetWalk`, `BenchmarkKeysetWalkCanonical`) |
| [`decimal_test.go`](decimal_test.go) | `NormalizeScalar` for a decimal column |
| [`typeof_test.go`](typeof_test.go) | `StorageValue` of a list that writes itself; `NormalizeJSON` |
| [`uuid_test.go`](uuid_test.go) | UUID values normalize to canonical text |
| [`wire_test.go`](wire_test.go) | `core.FromWire` and `core.ToWire` round a value through `NormalizeScalar` |
| [`sql_text_values_test.go`](sql_text_values_test.go) | `NormalizeScalar` for the row value types |
