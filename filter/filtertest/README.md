# quarry/filter/filtertest

The filter conformance fixture. Each family of cases is an entity with a field of every type it covers, its rows, and the rows a backend must return for each filter, each server policy, each facet and each sort.

The SQL dialects, through PostgreSQL and SQLite, and the in-memory evaluator (`filtermem.Evaluate`) run the same cases, so an operator, a policy and an order mean one thing on every backend. A backend for quarry's filter grammar, in this module or outside it, is conformant when it passes every family.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/filter/filtertest). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## Run a backend against it

A backend is one of two functions:

- **`Backend`:** from a parsed filter to the IDs it matches over the family's rows.
- **`PolicyBackend`:** the same from a `PolicyQuery`, which holds the parsed request filter, the policy and the search.

Each family's `Run*` function parses each case and asks the backend for the IDs it matches. `RunPolicy` skips the cases a memory backend cannot evaluate (raw SQL, a membership, search) unless it is told the backend is SQL.

The fixture holds fixed data and reads no environment. Its parsers pin the clock to `Now`, an offset from `Base`, so relative-time tokens resolve the same on every run.

## The families

A family is its rows, its schema, its cases and a `Run*` function:

| Family | Rows | Schema | Cases and expectations | Run |
|---|---|---|---|---|
| Every operator on every type | `Record`, `Records` | `Schema`, `Parser` | `Cases`, each a `Case`: a filter and the IDs it matches, or `ParseErr`, the E-code the parser refuses it with | `Run` |
| Decimals | `DecimalRecord`, `DecimalRecords` | `DecimalSchema` | `DecimalCases`; `DecimalOrders`, `DecimalFacets`, `DecimalFacetOrders` | `RunDecimals` |
| Arrays | `ArrayRecord` (with its float8[] column's `FloatsPastPrecision`, whose JSON text spells each element past float64 precision), `ArrayRecords` | `ArraySchema` | `ArrayCases`; `ArrayFacets`, `ArrayFacetOrders` | `RunArrays` |
| Declared JSON paths | `PathRecord` (with the typed document `Settings` and its `Window`), `PathRecords` | `PathSchema`, `PathParser` | `PathCases`; `PathOrders`, `PathFacets`, `PathFacetOrders` | `RunPaths` |
| `$in` / `$nin` sets | `Records`, `PathRecords` | `Schema`, `PathSchema` with `SetConfig` | `SetCases`, `PathSetCases`, over `SetSizes` | `RunSets`, `RunPathSets` |
| Geo | `GeoRecord`, `GeoRecords` | `GeoSchema` | `GeoCases` | `RunGeo` |
| Quoted identifiers | `QuotedRecord`, `QuotedRecords` | `QuotedSchema` | `QuotedCases` | `RunQuoted` |
| `$ilike` case | `FoldRecord`, `FoldRecords` | `FoldSchema` | `FoldCases`, which every backend answers alike; `FoldUnicodeCases`, which lower-case a non-ASCII letter of the value or the pattern, for every backend but a PostgreSQL column declared `COLLATE "C"` | `RunFold`, the Unicode cases with `unicode` set |
| Number keys | `NumberKeyRecord`, `NumberKeyRecords` | `NumberKeySchema` | `NumberKeyFacets` | the caller's facet and keyset tests |
| Timestamps | `TimestampRecord`, `TimestampRecords` | `TimestampSchema` | `TimestampFilters`, `TimestampOrders`, `TimestampFacets` | the caller's filter, sort and facet tests |
| Memberships | `Records` and the lookup tables `LookupTables` (`LookupTable`, `LookupColumn`) | `Schema` | `MembershipCases`, each a `MembershipCase` | `RunMembership`, for a SQL backend: `filtermem.Evaluate` holds a membership `Unknown` |
| Server policies | `Records`, `LookupTables` | `Schema`, `SearchSchema` | `PolicyCases`, each a `PolicyCase`: a request filter, a policy, an optional search, and the IDs or the error | `RunPolicy` |

- **`SetConfig`** is the parser configuration the set cases need: `$in` / `$nin` sets of every size in `SetSizes`, up to an authorized-ID set of 100 000 members.
- **A `FacetOrder`** is a facet's expected bucket order under a limit.

## When a family fails

A family failing on one backend and passing on the others is a disagreement between that backend and quarry's semantics. The subtest names the family and the case, and the message gives the IDs the backend returned against the IDs every backend must.

Check the backend's rendering of the operator in the case first, then the case's rows. A case is never changed to fit a backend.

## Security

The fixture is test data: it holds no credentials and opens no connection. The policy family is where a backend proves it applies a server policy, tenant floors and soft-delete masking included, exactly as the SQL builder does. A backend that skips it can return rows a policy forbids.

## Code map

| File | Responsibility |
|---|---|
| `filtertest.go` | `Record`, `Records`, `Base`, `Now`, `Case`, `Backend`, `Parser`, `Schema`, `Run` |
| `cases.go` | `Cases`: the operator × type matrix |
| `decimals.go` | The decimal family |
| `arrays.go` | The array family |
| `paths.go` | The declared JSON path family |
| `sets.go` | The `$in` / `$nin` set family, `SetSizes`, `SetConfig` |
| `geo.go` | The geo family |
| `quoted.go` | The quoted-identifier family |
| `fold.go` | The `$ilike` case family |
| `numbers.go` | Number keys |
| `timestamps.go` | Timestamps |
| `membership.go` | Lookup tables, `MembershipCases`, `RunMembership` |
| `policy.go` | `PolicyCases`, `PolicyQuery`, `PolicyBackend`, `SearchSchema`, `RunPolicy` |
| `facets.go` | `FacetOrder` |

- **Dependencies:** `quarry/core` and `quarry/filter`; the standard library's `testing`, through which every `Run*` function reports; `github.com/shopspring/decimal` for the decimal family's rows. A backend brings its own database.
- **Tests.** The fixture has no tests of its own beyond `arrays_test.go`; the suites that run it exercise it:

  ```bash
  go test -tags=unit ./filter/...                  # Evaluate against every family but memberships
  go test -tags=unit ./internal/apitest/wire       # the SQL each family compiles to
  go test -tags=integration ./...                   # PostgreSQL and SQLite: see docs/internals/sql-matrix.md
  ```
