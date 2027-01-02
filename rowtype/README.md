# quarry/rowtype

The value types a row field is declared with for six SQL types. Each has one canonical text, which its JSON, its text form (`encoding.TextMarshaler`) and its SQL parameter (`driver.Valuer`) all use, so a value has one spelling wherever it is written.

```go
type Booking struct {
	ID     string            `json:"id" db:"id"`
	Day    rowtype.Date      `json:"day" db:"day" quarry:"filter,sort"`
	Opens  rowtype.LocalTime `json:"opens" db:"opens"`
	Notice *rowtype.Interval `json:"notice" db:"notice"`
}

day, err := rowtype.ParseDate("2026-03-01")
```

- **[Value types](../docs/reference/value-types.md#civil-dates)** says how a resource declares each type's column, what each type's text admits and which filter operators it takes.
- **The [example](example_test.go)** parses each type, and is compiled and output-checked in the unit suite.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/rowtype). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## The types

| Type | SQL type | Canonical text | Zero value |
|---|---|---|---|
| `Date` | DATE | Exactly `YYYY-MM-DD` | Invalid |
| `LocalTime` | TIME | `HH:MM:SS`, then `.` and one to six fractional digits without trailing zeros | Invalid |
| `Interval` | INTERVAL | The ISO 8601 duration PostgreSQL's `iso_8601` IntervalStyle writes (`P1Y2M3DT4H5M6.5S`, `P1DT-1H`, `PT0S`) | `PT0S` |
| `Inet` | INET | The address as `net/netip` writes it, with `/bits` only when the prefix is shorter than the address | Invalid |
| `CIDR` | CIDR | `address/bits`, the length always present | Invalid |
| `MACAddr` | MACADDR | Six lowercase hexadecimal octets separated by colons | Invalid |

Every type implements `fmt.Stringer`, `encoding.TextMarshaler` and `TextUnmarshaler`, `json.Marshaler` and `Unmarshaler`, `driver.Valuer` and `sql.Scanner`. No type holds NULL: JSON `null` and a SQL NULL are refused by the value type and read by its pointer.

- **`Date`** is a Gregorian calendar date, independent of timezone or time of day.
  - `ParseDate` validates one without reading it as an instant.
  - `DateOf` is the date a `time.Time` holds as a driver scans a SQL DATE into one, midnight in its own location. A time of day is an error, never truncated.
  - `Date.Time` is its midnight in UTC, or an error for a value that is no date.
- **`LocalTime`** is a time of day without a date or a timezone. Its text order is chronological.
  - `ParseLocalTime` reads up to nine fractional digits when those past the sixth are zeros, and refuses an offset, `24:00:00` and a leap second.
  - `LocalTimeOf` is a `time.Time`'s wall clock as written, its location not applied. A fraction finer than a microsecond is an error.
- **`Interval`** (`Months`, `Days`, `Microseconds`) is a SQL INTERVAL as PostgreSQL holds one: three independent fields, so `1 mon`, `30 days` and `720:00:00` are three values a column stores and reads back as written.
  - `==` compares the fields, while filters compare intervals as PostgreSQL does, by one total ([interval equality](../docs/reference/value-types.md#interval-equality)).
  - `ParseInterval` reads the designator format `P[nY][nM][nW][nD][T[nH][nM][nS]]`.
  - `Interval.Check` refuses the two field combinations PostgreSQL reserves for an infinite interval, which an `Interval` built from its fields can hold and no parser returns.
  - `Scan` also reads the text PostgreSQL and CockroachDB write under every other IntervalStyle, and pgx's.
- **`Inet`** is an IPv4 or IPv6 host address with an optional prefix length, host bits kept. A zone is refused. `ParseInet`, `InetFromAddr` and `InetFromPrefix` build one; `Prefix`, `Addr` and `IsValid` read it.
- **`CIDR`** is a network: an address prefix with no host bits set. `ParseCIDR` and `CIDRFromPrefix` build one; `Prefix` and `IsValid` read it.
- **`MACAddr`** is a 48-bit hardware address. `ParseMACAddr` reads the six-octet forms `net.ParseMAC` reads. `HardwareAddr` is its `net.HardwareAddr`, or an error for a value that is no address.

## When a value is refused

- **A scan fails with `scanning <type> as …: unsupported source type`:** the driver handed the type a Go value it does not read, which the error names. `<nil>` is a SQL NULL: declare the field as a pointer. For any other type, declare the column's SQL type so the provider binds and reads the type's text ([declare a resource](../docs/guides/declare-a-resource.md)).
- **A scan into a `Date` fails with `SQL date contains a time of day`** (the driver returned a `time.Time`) **or `expected YYYY-MM-DD`** (it returned text): the column holds a timestamp, not a date. `Date` never truncates one.
- **A request value is refused with a message that quotes it** (`invalid civil date "…": expected YYYY-MM-DD`, `invalid ISO 8601 duration "…"`, `invalid inet "…"`): the text is no spelling the type's parser reads. A parser accepts more than the canonical spelling (a time's trailing fraction zeros, a hyphenated MAC address, an interval's weeks) and returns the canonical one.
- **A decode fails with `cannot be null; use *T`:** the JSON held `null` for a non-pointer field. Declare the field as a pointer for a nullable column.

## Security

The types hold request text only after their parser accepted it. A parser's error quotes the text it refused: it is the caller's own input, so it is safe to return to that caller, and should be length-bounded by the request limits (`core.ParserConfig`) before it reaches a log. Nothing here reads a file, the network or the environment.

## Code map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`date.go`](date.go) | `Date`: SQL DATE, `YYYY-MM-DD`; `DateOf` |
| [`localtime.go`](localtime.go) | `LocalTime`: SQL TIME, `HH:MM:SS[.ffffff]` without trailing zeros; `LocalTimeOf`; the JSON string decode the types share |
| [`interval.go`](interval.go) | `Interval`: SQL INTERVAL as months, days and microseconds; its ISO 8601 text, as PostgreSQL's `iso_8601` style writes it; the scan of the text a driver returns under the `postgres` style and pgx's; `Interval.Check` |
| [`inet.go`](inet.go) | `Inet` and `CIDR`: SQL INET and CIDR over `netip.Prefix` |
| [`macaddr.go`](macaddr.go) | `MACAddr`: SQL MACADDR, lowercase colon-separated octets |
| [`example_test.go`](example_test.go) | The output-checked example: each type parsed, its canonical text, and a CIDR with host bits refused |
| [`date_test.go`](date_test.go) | `Date`'s grammar, JSON and SQL forms |
| [`sql_text_values_test.go`](sql_text_values_test.go) | The other five types: accepted spellings, canonical text and its JSON and SQL forms; what `LocalTime`, `Interval` and `Inet` scan from a driver; `LocalTime`'s text order |

- **Dependencies.** The package imports no other package of quarry: `quarry/core` reads the six types to type a column by its Go type, and `quarry/core/corevalue` normalizes and compares their values. Its one import is `github.com/ashtonian/pkg/gowalker`, which writes the Go type a `Scan` was handed and cannot read, without its struct tags.
- **Tests elsewhere.** The integration suites read and write every type through each provider (`internal/corpus`), and `internal/intervalgrid` holds interval comparison to PostgreSQL's.
