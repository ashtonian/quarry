# quarry/filter/filtersql

Parameterized PostgreSQL, CockroachDB and SQLite statements for what [`filter`](../README.md) parses: a filter's WHERE clause, sorts and keyset pagination, search, facets, relation memberships, includes and expansions.

Use `quarry.Resource`, built on a provider, for the common struct-tag path. Use these lower-level builders to integrate with existing SQL.

## Quick start

Parse a JSON filter against a schema generated from struct tags, then compile its `WHERE` for PostgreSQL and for SQLite.

```go
type Device struct {
	ID     string         `json:"id"     db:"id"     quarry:"filter"`
	Status string         `json:"status" db:"status" quarry:"filter" enum:"active,offline"`
	Labels map[string]any `json:"labels" db:"labels" quarry:"filter" indexed:"true"`
}
schema, err := filter.GenerateFilterSchema[Device](core.NewSchemaGenerator())
if err != nil {
	panic(err)
}
ast, err := filter.NewFilterParser(schema, nil).Parse(
	`{"status":{"$in":["active"]},"labels":{"$contains":{"env":"prod"}}}`)
if err != nil {
	panic(err)
}
pg, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
if err != nil {
	panic(err)
}
fmt.Println(pg.Where, pg.Args)
lite, err := filtersql.NewSQLBuilder(schema, filtersql.SQLite()).Build(ast)
if err != nil {
	panic(err)
}
fmt.Println(len(lite.Args), "SQLite args")
```

<!-- output of filter/filtersql.Example -->
```text
("devices"."labels" @> $1::jsonb AND "devices"."status" = ANY($2)) [{"env":"prod"} {active}]
3 SQLite args
```

The first line is PostgreSQL's `WHERE` with its arguments, and the second counts SQLite's. The program is this package's `Example`, checked by its unit lane.

## Where to start

- **With `quarry.Resource`:** start from the [runnable package example](../../README.md#quick-start). A provider compiles a resource's statements through this package.
- **Guides:** [lists, sorts and cursors](../../docs/guides/lists.md), [relations](../../docs/guides/relations.md), [pair tables and include queries](../../docs/guides/pair-tables.md), [integration recipes](../../docs/guides/integrate.md).
- **Reference:** [providers and their dialects](../../docs/reference/providers.md), [SQL examples](../../docs/reference/sql-examples.md), [the filter grammar](../../docs/reference/filter-grammar.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/filter/filtersql). Every exported name's rules are in its doc comment.
- **Examples:** the [builder examples](example_test.go), a filter compiled to a WHERE clause and a list query to its statement, are compiled and output-checked in the unit suite.
- **Everything else:** the [documentation index](../../docs/README.md).

## What it builds

| To | Start from | Covered in |
|---|---|---|
| Compile a filter to a `WHERE` | `NewSQLBuilder`, `SQLBuilderOption` | [Filter grammar](../../docs/reference/filter-grammar.md) |
| Compile a list: filter, sort, keyset page, count | `NewListQuery`, `ListOption`, `ComposedList`, `ListResult` | [List and page rows](../../docs/guides/lists.md) |
| Order and seek a keyset in a statement of your own | `OrderByKeys`, `SeekPredicate`, `OrderBy`, `KeyOrder` | [Keys](../../docs/guides/keys.md) |
| Search | `ListSearch`, `SearchesLanguage` | [Search and facets](../../docs/guides/search-and-facets.md) |
| Count facets | `BuildFacetQuery`, `FacetRequest`, `BuildFacetQueryOption`, `ScanFacetUnion`, `CheckFacets` | [Search and facets](../../docs/guides/search-and-facets.md) |
| Group and aggregate | `ListGroups`, `GroupQuery`, `CheckGroups` | [Groups and aggregates](../../docs/guides/groups-and-aggregates.md) |
| Include related keys and expand related rows | `ParseIncludes`, `BuildIncludeQuery`, `IncludeQueryOption`, `BuildExpandQuery`, `ExpandPairs` | [Related rows](../../docs/guides/related-rows.md), [pair tables](../../docs/guides/pair-tables.md) |
| Read them in the page's own statement | `NewPageRead`, `WithPageOwners`, `OwnedByPage` | [A page and its relations](../../docs/internals/pgx-transport.md#a-page-and-its-relations) |
| Scope relations to a tenant and to related policies | `RelationScope`, `VisibleRelated` | [Relations](../../docs/guides/relations.md), [tenancy](../../docs/guides/tenancy.md) |
| Read a field's value expression | `FieldExpr` | [Query JSON documents](../../docs/guides/json-documents.md#json-paths) |

**Configuration.** Each builder takes its own functional options (`ListOption`, `SQLBuilderOption`, `BuildFacetQueryOption`, `IncludeQueryOption`), every one tabled with its default in [the list query builder](../../docs/reference/list-query.md#list-query-options).

## Dialects

`Postgres`, `Cockroach` and `SQLite` return the three dialects, configured by `PostgresConfig` and `CockroachConfig`. Every piece of SQL whose form differs between databases is a method of `Dialect`, so nothing chooses SQL by which dialect it has. `KindOf` tells one from another (`KindPostgres`, `KindCockroach`, `KindSQLite`) for application SQL that differs between databases.

- **The set is sealed.** `Dialect` has unexported methods, its element table, facet keys and search among them. A type that embeds one of the three to override a method is not a dialect quarry supports, since the built-in methods call their own receiver's.
- **What CockroachDB renders differently** is in [CockroachDB's differences from PostgreSQL](../../docs/reference/providers.md#cockroachdbs-differences-from-postgresql), and how every dialect compares an interval in [interval equality](../../docs/reference/value-types.md#interval-equality).
- **CockroachDB needs the catalog** to type some parameters. Compiling for it outside a provider, read the tables' catalog with `quarrycrdb.ReadCatalog` and type the dialect with `Dialect.WithCatalog`. A render that needs a column's type over a table the catalog lacks returns an error wrapping `core.ErrCatalogUnchecked` ([the catalog check](../../docs/operations/catalog-check.md)).
- **A resource is checked as it is built.** `CheckKeys`, `CheckFacets` and `CheckGroups` refuse a key, a facet or a group a dialect does not order or key as the others do.
- **Decimal operands.** `Dialect.DecimalValue` and `Dialect.DecimalOrder` read a `DecimalOperand`: a `DecimalColumn`, a `DecimalMember` or a `DecimalParam`.

### The write contract

The SQL a write renders, a patch's, a membership change's and an insert's, is a method of each dialect too.

- It is an internal contract (`internal/sqlwrite`) that [`patchsql`](../../patch/patchsql/README.md)'s renderers reach through the `Dialect` they are given, refusing a dialect that does not implement it. So a new SQL provider is one type implementing `Dialect` and that contract.
- The dialects' exported write methods (`AssignedParam`, `ChangedCondition`, `InsertRows` and the rest) are that contract's provider plumbing, exported because Go needs exported names to satisfy an interface declared in another package. They stay outside `Dialect`'s contract and carry no compatibility promise.
- A type that embeds a dialect has `Dialect`'s methods alone, so a write refuses it.

### Names in a SQLite schema

A SQLite table's own expressions (generated columns, CHECK constraints, indexes) call the functions and the collation `quarrysql` registers; [its README](../../docs/reference/sqlite-functions.md#exact-decimals) says what each does. A program that writes such a schema without opening a database takes their names from this package's constants, and links no driver:

- `SQLiteDecimal*`: the exact-decimal functions (`SQLiteDecimalFunc` is `parse_decimal`, `SQLiteDecimalKeyFunc` is `parse_decimal_key`) and the collation `SQLiteDecimalCollation` (`quarry_decimal`).
- `SQLiteSumFunc`, `SQLiteMinFunc`, `SQLiteMaxFunc`, `SQLiteAverageFunc`, `SQLiteBucketFunc`: the functions SQLite's group statements call.

## When it fails

filtersql builds SQL with its arguments. It runs no statement, so it holds no connection and has no health check, metrics or logs of its own.

- **A `*quarryerr.Error` is the request's fault,** with its code ([error codes](../../docs/reference/error-codes.md)): what the grammar refuses as it parses, a list refuses as it composes.
- **SQLite's `LIKE or GLOB pattern too complex`** from a list means a pattern reached it unbounded: a server policy's operand, or an AST built without the parser.
- **A sentinel error is the server's,** raised by a builder. Match them with `errors.Is`; none is the client's to fix.
  - `ErrRelationTenantRequired`: a tenant-scoped relation table joined with no tenant, `RelationScope.Tenant` nil or an empty string. Bind one, or opt out with `RelationScope.Unscoped`.
  - `ErrRelatedPolicyRequired`: a policy-scoped relation built without its target's policy in `RelationScope.Related`.
  - `ErrDecimalOperandInvalid`: a decimal operand naming nothing to read.
  - `ErrUnsupportedDialect`: a key, a terms facet or a language search the dialect cannot render as the others do, or application SQL with no rendering for the dialect. Declare the resource otherwise for that provider.
  - An error wrapping `core.ErrCatalogUnchecked`: a CockroachDB render that needs a column's type over a table its catalog lacks. Read the catalog with `quarrycrdb.ReadCatalog`.
  - The grammar's `filter.ErrRelationUnresolvable` and `filter.ErrPolicyInvalid`.

## Security

- **Identifiers.** SQL identifiers come only from the schema and are quoted by the dialect.
- **Names and values.** A request's field names are looked up in the schema, and its values bind as parameters.
- **Trusted SQL.** A `FieldSchema.Expr` and a computed column are trusted application SQL.
- **Policy.** A server policy (`ListPolicy`, a resource's `quarry.Scope`) is ANDed with the request's filter, so a request narrows what the server admits and never widens it.
- **Tenancy.** Tenant-scoped relations refuse to build without a tenant.
- **Cursors.** A cursor is a position, not a permission: authorization and tenant scope apply to every page.

See [trust boundaries](../../docs/operations/trust-boundaries.md).

## Code map

| File | Responsibility |
|------|----------------|
| `sql.go` | `Dialect`, `SQLBuilder` (negation tracking), set rendering, relation `EXISTS`, junction tenancy (a bound tenant or the owner row's) |
| `raw_sql.go` | A constraint's own SQL: its `$N` placeholders bound, and the literals, quoted names, comments and dollar-quoted text it holds passed through |
| `sql_postgres.go` / `sql_sqlite.go` | Dialect predicates (strings, decimals, intervals, documents, arrays, sets, geo); PostgreSQL path containment; how each binds a value |
| `sql_cockroach.go` | `Cockroach` and its dialect: what it shares with PostgreSQL's (`postgresFamily`) and what it renders differently, with the SQL a patch writes |
| `kind.go` | `Kind` and `KindOf`: the database a dialect compiles for |
| `column_sql.go` | The SQL that reads a field's column: a table-qualified, quoted column, a computed or mapped expression, and the stored column a field compares |
| `computed.go` | A statement's view of a schema's computed columns: each field, key and search field that reads one, reading its expression |
| `sqlite_decimals.go` | The names of the SQLite functions and collation a table's own decimal expressions use, which `quarrysql` registers |
| `stored_integers.go` | An integer operand or key above int64, which no provider stores, refused as E2073 |
| `compared_range.go` | A number compared with a column narrower than its field, bound as the widest type of its kind |
| `write_insert.go` / `write_rows.go` | An insert's rows, and those of an update of several, as each dialect binds them: an array per column, or a `VALUES` list |
| `write_postgres.go` / `write_sqlite.go` | The SQL a patch writes (the module's internal `sqlwrite.Dialect`, which `patch` and the providers' statement plans consume) |
| `path_sql.go` | How a typed value is read, for a filter, a facet and a sort alike (`typedValue`, `FieldExpr`), and each dialect's `PathExpr`, a path's SQL |
| `list.go` | `ListQuery`, `ListOption`s (`ListWithTotal`, `ListCountUpTo`, `ListMaxAggregatedRows`), `ComposedList` (`Compose`, `Compile`, `Predicate` where a `Placement` puts it), `ListResult` |
| `keyset.go` | A keyset's SQL: `OrderByKeys`, `OrderBy`, `SeekPredicate` and each key's value as the dialect orders it |
| `sort_segments.go` | A page read as segments an index orders: a seek's ranges past a cursor (`seekRanges` in `keyset.go`), or on CockroachDB a key's NULLs and NaNs apart from its values. The segments, and the `ListResult.From` and the key membership in `ListResult.Fragment` that read them |
| `aliases.go` | The names a statement reads its own rows by — subquery, CTE and join aliases — chosen apart from the tables it reads (`statementNames`, `readableTables`) |
| `facet_check.go` | `CheckFacets`: a schema's facets a dialect cannot key |
| `group.go` / `sqlite_group.go` | The group statement and its scan; the names of SQLite's functions for it |
| `facet_union.go` / `facet_buckets.go` | The single facet query (`BuildFacetQuery`, `ScanFacetUnion`), a terms facet's default bucket cap (`DefaultTermsLimit`) and a range facet's buckets |
| `facet_statement.go` | How that query is built: each facet's plan, what the base rows project for it, and its branch: a field's values, an array's elements, a relation's targets or declared ranges |
| `relation_sql.go` | Relation predicates: one correlated EXISTS per predicate with per-depth aliases |
| `elements_sql.go` | One EXISTS over the elements per `$some` / `$none` / `$every`; PostgreSQL and CockroachDB element containment; array path NULL tests; array `$contains` as a count over its list bound as one set (`containsAll`) |
| `membership_sql.go` | Lookups' SQL subqueries |
| `search_sql.go` | `SearchesLanguage` and the search condition: substring search through each dialect's `$ilike` (SQLite's `quarry_fold`), stemmed search through `to_tsvector` |
| `include.go` | `include` relation projections and `expand` rows (`ExpandQuery`, `ExpandColumn`), capped per owner (`DefaultMaxIncludePerRelation`) and per list (`MaxIncludes`) |
| `include_sql.go` | The include's and expansion's statements per dialect; the computed columns' names |
| `include_cockroach.go` | CockroachDB includes and expansions: a correlated capped array of native SQL tuples per owner, materialized once and unpacked with ordinality; one array per owner-key column and shared scope parameters, with statement text independent of owner count |
| `handed_keys.go` | `HandedKeys`, `NewHandedKeys`: the keys one statement of a transaction leaves in it for the next, on PostgreSQL and CockroachDB |
| `page_read.go` | `PageRead`: one statement that reads a page, then its includes and expansions, on PostgreSQL and CockroachDB |
| `key_set.go` | A key constraint's SQL: a row-value `IN` over a set bound as one parameter, through `Dialect.KeyIn` |
| `key_compare.go` | One comparison rule for keys of every scalar type |
| `key_read.go` | A WHERE that lists its rows by the key or by a unique constraint's columns (`filter.UniqueColumns`), told apart from any other so SQLite looks each one up (`buildWhere`) |
| `plan_hints.go` | What a statement tells SQLite's planner about its conditions (`PlanHints`, `PairHints`, `RowsByKeys`); nothing on PostgreSQL and CockroachDB |
| `related_policy.go` | Related tables' policies (`RelationScope.Related`) compiled at one instant per statement |
| `geo_sql.go` | A polygon's WKT |
| `rows.go` | `Rows` |
| `estimate.go` | `ScanEstimate`: the row estimate `ListResult.EstimateSQL` reads, from a PostgreSQL plan's top node |
| `written_text.go` | The refusal of a list's element conditions and facets where its column's type writes its own text and the catalog declares no native array |

### What the longer files hold

- **`sql_postgres.go` / `sql_sqlite.go`**
  - On PostgreSQL every field value is bound as its text (`pgValueText`: its canonical text, but a float as the shortest text of the float64 it is).
  - On PostgreSQL every array, a set's, an array column's or a path's, is bound as one array literal of its elements' texts, each as the value alone binds (`pgTextArray`).
  - On SQLite a set's and a key set's members are read from `json_each` as expressions of no affinity (`sqliteMember`), as a bound parameter is.
- **`sql_cockroach.go`**
  - What it renders differently: string order, NaN order, the change predicates, MAC addresses, interval equality as `DECIMAL`, key values at microseconds, geo predicates and the `float32` terms facet refusal.
  - The parameters a catalog types (`WithCatalog`, `castArray`, `AssignedParam`) and the `CITEXT` keys it reads as `STRING` against another type (`EquatedKey`), each looked up through one method that refuses a table the catalog lacks (`columnType`).
  - The tables it types only once its catalog holds them, asked through the same lookup (`Typed`, `catalogTable`).
  - The `CITEXT[]` append it tells apart (`ArrayAppend`).
  - Every value it binds is bound as PostgreSQL's is: a path set's members, containment fragments and a polygon's edges as array literals (`pgArray`), and a geo coordinate or distance as its float8 text (`pgFloatParam`).
- **`write_insert.go` / `write_rows.go`**
  - PostgreSQL and CockroachDB insert one row as a `VALUES` list. Several rows, of an insert or of an update (`InsertRows`, `UpdateRows`), bind one array per column, typed as the column and unnested in step, so one statement text writes any number of them and a connection's statement cache holds one entry for them.
  - An array takes its type from the catalog. Where the catalog has not been read, an insert lists its rows in `VALUES` and an update writes each row by its own statement.
  - Integers, doubles, booleans, `timestamptz` timestamps, UUIDs and bytes in columns of those types are bound as arrays of them, which the database reads without parsing a text. On PostgreSQL so are dates, times of day, intervals and timestamps without a time zone; CockroachDB reads those as fast from their texts (`readsTimesInBinary`). Any other value is its canonical text in a `text[]`, cast to its column's type as it is read.
  - A decimal is among the texts: PostgreSQL and CockroachDB both read a `numeric` faster from its text than from `pgx`'s binary form of it.
  - A list is bound as its array literal, written in one pass over its JSON text (`listLiteral`).
  - A JSON value is bound as its document's text, so a JSON string stays a string and a JSON null stays one in a column the resource declares JSON. In a column only the catalog declares JSON, a JSON null is SQL NULL, as every other write stores it.
  - SQLite binds one parameter per stored value, in a `VALUES` list that comes before any other placeholder: an insert's own, and an update's in the statement's `WITH` clause. Its placeholders are `?`, which SQLite numbers as it reads them. It keeps a `?n` as a name and searches the names for each parameter the driver binds, a cost that grows with the square of the parameters.
- **`write_postgres.go` / `write_sqlite.go`**
  - A changed column's condition.
  - An RFC 7396 merge.
  - An array append.
  - A document member's read, set, removal and preconditions.
  - The rows a pair table's insert reads without a target table.
- **`aliases.go`**
  - The tables it reads are every table a filter or a policy may reach through relations, compared in any case, and on CockroachDB the catalog's tables.
  - A CTE's name begins with `quarry__` ([table names](../../docs/reference/providers.md#table-names)).
- **`include.go`**
  - `include` relation projections: `ParseIncludes` / `ParseIncludeNames`, per-owner-capped `BuildIncludeQuery`, `IncludeQuery.Scan`.
  - `expand` rows: `BuildExpandQuery`, `ExpandPairs`.
  - The pairs both read for each owner (`pairRead`, `ownerPairs`), and through a target table with the rows they name for PostgreSQL's expansion (`ownerPairs.targetBody`).
- **`include_sql.go`**
  - Each owner's first pairs as a PostgreSQL `LATERAL` subquery or a SQLite correlated list, which an include or expansion of a relation's rows reads row by row through `json_each` before the rows it names (`sqliteListed`).
  - The owners bound as their key columns alone: a typed array per column through `unnest` on PostgreSQL, one JSON parameter read by `json_each` on SQLite.
  - A PostgreSQL expansion's columns computed in that subquery over the related rows under their table's name, a has-many's table alone and any other relation's target joined to a junction that passes on its key columns alone (`pgExpand`).
  - SQLite's computed beside the pairs over the target joined by key (the SQLite `expandSQL`).
  - A relation with a target table's pairs named by the target row's key, each dialect's way with a pair table spelling a case-insensitive key otherwise than its row (`pairSpelling`). PostgreSQL names each pair through its join. SQLite holds each row an owner pairs to one spelling before the cap (`ownerPairs.firstSpelling`).
- **`key_compare.go`**
  - `keyOperand` (a filter's equality operand: a decimal through `DecimalOrder`, a date by its day), typed correlations, `KeyIn` per dialect, the canonical key text statements project, `KeyOrder`, `StoredKeyValue`.
  - On PostgreSQL a key set is read back as rows of its columns alone, each column's keys one array of their canonical text typed as the column (`pgColumnTyped`), which owners, key sets and pair inserts share.
  - On PostgreSQL a set or a key set of one column is bound as its members' canonical text, which `= ANY` types as the column (`pgSetParam`).

### Dependencies and tests

- **Imports:** `quarry/filter`, `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/dialect`, `quarry/internal/canonical`, `quarry/internal/decimals`, `quarry/internal/geo`, `quarry/internal/filterbase`, `quarry/internal/filterkit` (the refusals and operand readings it shares with `filtermem`), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in errors).
- **Imported by:** `quarry`, `quarry/patch`, `quarry/exchange`, `quarry/quarryplan`, `quarry/quarrysql`, `quarry/quarrypgx`, `quarry/quarrycrdb`, the example server, and servers that compile lists themselves.
- **Boundary:** it does not import `filtermem`, nor `filtermem` it, which the layout test holds (`TestLayout_FilterBackendsStandOnTheGrammar`).
- **Tests:**

  ```bash
  go test -tags=unit ./filter/filtersql/...               # the SQL builders' statements and their refusals
  go test -tags=integration ./filter/...                  # the conformance families on SQLite; PostgreSQL and PostGIS with QUARRY_POSTGRES_DSN / QUARRY_POSTGIS_DSN
  ```
