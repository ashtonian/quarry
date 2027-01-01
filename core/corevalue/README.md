# quarry/core/corevalue

The rules every backend agrees on for a value of a column, over the types [`quarry/core`](../README.md) models: normalizing a request value, a value's one canonical text, comparison and order, key text, and the stored and storage forms. quarry's parsers (`filter`, `patch`), its engine and the SQLite provider's functions all read values through these rules, so a filter evaluated in Go, a keyset cursor, a facet and a SQL statement agree on which values are equal and which come first.

Most applications reach them through `quarry`, `filter` and `patch`. Import the package to hold a store of your own to the same rules, or to write a timestamp as quarry does:

```go
stamp := corevalue.FormatTimestamp(time.Now())

decimal := core.TypeInfo{Type: core.FieldTypeDecimal}
order, err := corevalue.CompareCanonical(decimal, "1.50", "1.5") // 0: equal by value
```

- **The guides** cover each rule where a request meets it: [values and types](../../docs/guides/declare-a-resource.md), [lists](../../docs/guides/lists.md) and [patches](../../docs/guides/patches.md).
- **The [example](example_test.go)** is compiled and output-checked in the unit suite.
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/core/corevalue). Every rule is stated in its function's doc comment.
- **Configuration:** none. The limits a request's values are held to are the parsers' (`core.ParserConfig`, [parser and generator options](../../docs/reference/parser-options.md)). The rules here take the column's type (a `core.TypeInfo`, or its `core.FieldType` where that alone decides) and the value.
- **Everything else:** the [documentation index](../../docs/README.md).

## What it holds

| Rule | Start from |
|---|---|
| One order for a column's values, as the SQL dialects order it | `CompareCanonical`, `CompareCanonicalTexts`, `TextOrdered` |
| PostgreSQL's order of network values and equality of intervals, as bytes | `NetworkKey`, `IsNetworkType`, `IntervalKey` |
| A value held unboxed, compared and keyed without an interface | `Scalar`, `ScalarOf`, `StoredScalarOf`, `CompareScalars`, `OrderScalars`, `ScalarSet` |
| A request value normalized to its column's canonical form | `NormalizeScalar`, `NormalizeInt`, `NormalizeUint`, `NormalizeFloat`, `NormalizeJSON`, `CheckText`, `CheckValueText` |
| A Go value as the database holds it, and as a row stores it | `StoredValue`, `StoredScalar`, `NormalizeStored`, `StorageValue`, `StoredInteger` |
| Canonical timestamps and the stamp a write leaves | `FormatTimestamp`, `TimestampLayout`, `MicrosecondTime`, `MicrosecondTimestamp`, `StampAfter` |
| One key rule and a key's text | `NormalizeKey`, `KeyText`, `KeyTextOf`, `NormalizedKeyText`, `CanonicalText`, `CanonicalValue` |
| Document and number comparison | `JSONEqual`, `CompareNumbers`, `IsNumber`, `PortableDecimal`, `NonFinite` |
| Text folding for `$ilike` and substring search | `FoldText` |

## When it fails

The package does no I/O, starts no goroutines and holds no state, so it has no health check, metrics or logs. Its failures are values:

- **A request value refused:** `NormalizeScalar`, `NormalizeKey` and the other normalizers return a plain error that says what is wrong with the value (`300 overflows uint8`, `invalid civil date "…"`). The parsers answer it as the request's fault, a `*quarryerr.Error` under a code of the [error codes](../../docs/reference/error-codes.md); this package imports no error type. `KeyValueError` gives the position of the key value `NormalizeKey` refused.
- **`ErrInvalidText`:** request text holds U+0000 or invalid UTF-8, which PostgreSQL refuses and SQLite compares differently. Check where the value entered the request: `CheckText` and `CheckValueText` are applied where request values are read, never to stored values.
- **`ErrIntegerBeyondStorage`:** an integer above int64, which no provider stores, refused before any statement runs. A `uint64` field holds `0` to `math.MaxInt64` on every provider ([integer storage](../../docs/reference/providers.md#integer-storage)).
- **`ErrDocumentBeyondStorage`:** `StorageValue` refuses a document, array or geo shape whose JSON nests more than 1,000 levels, the deepest SQLite's JSON functions read. patch's SQL builder reports it as the request's E2074 naming the path, before any statement runs. A request reaches it only through a parser configured past `(*core.ParserConfig).Validate` (a `patch.NewParser` given `MaxDocumentDepth` above 1,000), since `MaxDocumentDepth` refuses the value at parse first.
- **Two values incomparable:** `CompareCanonical` returns an error for a value the type cannot hold, a float's NaN outside a float column or an unordered type (a `json` document, an array). The column's declared type and the value's disagree: check the resource's declaration against the table.

**Persisted formats.** `IntervalKey` and `NetworkKey` are persisted: an SQLite index on `parse_interval_key` or `parse_network_key` holds their bytes, so a change to either encoding needs those indexes rebuilt.

## Security

- **Request text is untrusted.** A normalizer reads a value only as its column's type and returns that type's canonical form, so what reaches a SQL parameter, a cursor or a key is that form and never the text as sent. A type the rules do not normalize passes through unchanged.
- **`CheckText`** refuses the two byte sequences the backends disagree on.
- **An error names the value it refused or the Go type it was handed.** The value is the caller's own input, safe to return to that caller, and bounded by the parsers' request limits before it is written to a log.
- **A Go value that holds itself**, through a pointer or a list, is refused past a bounded depth by every rule that follows one, so an application's malformed value is an error and never a hung or crashed process.
- **Stored values are trusted** as the database returned them and are not checked again.

## Code map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`value.go`](value.go) | `NormalizeScalar`, `NormalizeStored`, `StoredScalar`, canonical timestamps, `AnySlice`, `CheckText` / `CheckValueText` / `ErrInvalidText`; the row value types' normalization, over `rowtype`'s parsers |
| [`number.go`](number.go) | Exact integer / float normalization and comparison, `NonFinite`; exact integer reading of a number literal in any spelling, over the one number grammar (`internal/corebase`) |
| [`json.go`](json.go) | `NormalizeJSON` — canonical JSON documents |
| [`json_equal.go`](json_equal.go) | `JSONEqual` — document equality, numbers by value |
| [`compare.go`](compare.go) | `CompareCanonical`, `CanonicalText`, `CanonicalValue`, `CompareCanonicalTexts`, `TextOrdered`: a type's one order and canonical text |
| [`scalar.go`](scalar.go) | `Scalar`, `ScalarOf`, `StoredScalarOf`, `CompareScalars`, `OrderScalars`, `ScalarSet` and the `Scalar` constructors (`IntScalar`, `UintScalar`, `FloatScalar`, `DecimalScalar`, `TextScalar`, `NetworkScalar`, `BoolScalar`): a key type's value unboxed, and the one order `CompareCanonical` shares; an enum label's `Scalar`, its position |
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

- **Dependencies.** `github.com/ashtonian/pkg/gowalker`, which writes the Go type an error names, without its struct tags. No service, file or environment variable is read.
- **Tests:**

  ```bash
  go test -tags=unit ./core/corevalue/          # the rules, the example
  go test -tags=unit -race ./core/corevalue/    # as the nightly run does
  go test -tags=unit -bench . -run '^$' ./core/corevalue/   # the keyset walk benchmarks
  ```

- **Tests elsewhere.** `internal/ordertest` is the canonical order of every scalar field type, which `CompareCanonical`, `CanonicalText` and each provider's dialect are run against, and `internal/intervalgrid` holds `IntervalKey` to PostgreSQL's comparison of intervals. The integration suites (`internal/corpus`) run the same values through each provider.
