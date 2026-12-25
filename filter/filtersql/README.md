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

## Usage and configuration

| Guide | Contents |
|---|---|
| [Operators, list queries, examples, and every builder option](../../docs/queries.md) | Consumer guide |
| [Relation filters and includes](../../docs/relations.md) | Consumer guide |
| [Pair tables, include queries](../../docs/pair-tables.md) | Consumer guide |
| [Providers and their dialects](../../docs/providers.md) | Consumer guide |

Each builder takes its own functional options (`ListOption`, `SQLBuilderOption`, `BuildFacetQueryOption`, `IncludeQueryOption`), every one tabled with its default in the query guide's [configuration](../../docs/queries.md#configuration).

For `quarry.Resource`, start with the [runnable package example](../../README.md#quick-start). The focused [builder examples](example_test.go), a filter compiled to a WHERE clause and a list query to its statement, are compiled and output-checked in the unit suite.

## API reference

### Dialects

- `Postgres`: the PostgreSQL dialect as a `PostgresConfig` configures it: `Collation`, `ContainmentMaxValues`, `DefaultContainmentMaxValues`.
- `Cockroach`: the CockroachDB dialect as a `CockroachConfig` configures it ([the CockroachDB dialect](#the-cockroachdb-dialect)).
- `SQLite`.
- `Kind` and `KindOf`: the database a dialect compiles for, `KindPostgres`, `KindCockroach` or `KindSQLite`, which application SQL that differs between databases switches on.
- `CheckFacets`: a schema's facets a dialect cannot key, refused as a resource is built: `float32` terms on CockroachDB.
- `CheckKeys`: a schema's key a dialect does not order as the others do, refused as a resource is built: an inet or cidr key on CockroachDB.

The three dialects are the only ones, and the set is sealed:

- `Dialect` has unexported methods, its element table, facet keys and search among them.
- A type that embeds one of the three to override a method is not a dialect quarry supports, since the built-in methods call their own receiver's.

### What a dialect renders

Every piece of SQL whose form differs between databases is a method. `Dialect`'s:

- `Condition`.
- `ReadColumn`: how a statement reads a column of a declared `core.SQLType`.
- `DecimalValue` / `DecimalOrder`: a decimal operand (`DecimalColumn`, `DecimalMember` or `DecimalParam`, a `DecimalOperand`) as the dialect's exact decimal and as what orders it, each read from the operand itself.
  - SQLite's call the functions `quarrysql` registers, whose names the constants [below](#names-in-a-sqlite-schema) hold.
  - An operand naming nothing to read, the zero `DecimalOperand` among them, is `ErrDecimalOperandInvalid`.
- `TwoValuedCondition`: a rendering an index serves, exact where an even number of `$not`, usually none, enclose the condition.
- `MarshalValue`: a composite value bound as the driver takes it, SQLite's the form a row stores it (`corevalue.StorageValue`).
- `WithCatalog`: the dialect binding the parameters its database cannot type itself as a `core.Catalog`, the database's own catalog, declares their columns.
  - The SQL providers compile every request for it (`quarry.Provider.Check` reads the catalog).
  - An application compiling for the CockroachDB dialect itself reads the catalog with `quarrycrdb.ReadCatalog`. It and the PostgreSQL dialect also write a document as the `json` or text the catalog declares its column ([json and text columns](../../docs/schema-configuration.md#documents-in-json-and-text-columns)).
  - SQLite's is the dialect itself.
- `Typed`: whether the dialect binds a statement over the tables given as its database takes them in every execution mode.
  - A CockroachDB dialect does only once its catalog holds each table, refusing the others with `core.ErrCatalogUnchecked`.
  - The SQL providers ask before they compile any statement over a resource's tables.
- `KeyIn` / `KeyOperand`: key columns of any scalar type as a row `IN` a set of keys bound as one parameter, each column compared as a filter compares its type. It is the comparison relation joins, key sets, includes, facets, memberships and `patch.RenderRelationOp` share.
- `EquatedKey`: a key column as a statement reads it where it equates it with another, before `KeyOperand`.
  - The key column is a `core.KeyColumn`: its table and column as the catalog knows them, and the SQL reading it.
  - Relation joins, includes, expansions, relation facets, memberships (including nested policy lookups and tuple projections) and a membership change's delete and held-pair check read both sides through it.
  - It reads the column as it is, but on CockroachDB a `CITEXT` column equated with one of another type as a `STRING`, PostgreSQL's `citext = text`.
- `StoredKeyValue`: a key value as the database holds it, a PostgreSQL timestamp at microseconds.
- `StoresAsText`: the values the database stores as text a row scan decodes, a timestamp's canonical text or a document's or an array's JSON (`quarryplan.RowScanner`, which refuses a dialect that reports another type).

An interval compares by value on every dialect, as PostgreSQL's `=` does, a month as 30 days and a day as 24 hours. It does so through the unexported `intervalOrder`, which renders both sides of an interval's equality, its sets and its key ([interval equality](../../docs/schema-configuration.md#interval-equality)):

- PostgreSQL's bare column against `$1::interval` and `$1::text[]::interval[]`.
- CockroachDB's `DECIMAL`.
- SQLite's `parse_interval_key`.

A row still reads back the fields it stores (`ReadColumn`).

### The write contract

- The SQL a write renders, a patch's, a membership change's and an insert's, is a method of each dialect too. It is an internal contract (`internal/sqlwrite`) that `patch.BuildPatchSQL` and the relation renderers reach through the `Dialect` they are given, refusing a dialect that does not implement it.
- So a new SQL provider is one type implementing `Dialect` and that contract.
- The dialects' exported write methods (`AssignedParam`, `ChangedCondition`, `InsertRows` and the rest) are that contract's provider plumbing, exported because Go needs exported names to satisfy an interface declared in another package.
- They stay outside `Dialect`'s contract and carry no compatibility promise. A type that embeds a dialect has `Dialect`'s methods alone, so a write refuses it.

### The CockroachDB dialect

`Cockroach` is the CockroachDB dialect as a `CockroachConfig` configures it (`ContainmentMaxValues`). It renders PostgreSQL's SQL where CockroachDB answers alike, and where it does not SQL that answers as PostgreSQL does:

- Code-point string order through `CodePointOrder`.
- NaN ordered last.
- A list's page read as the segments its indexes order where a sort has NULLs or NaNs (`ListResult.Fragment`).
- Documents compared in canonical number form.
- MAC addresses as canonical text.
- Intervals by value as an exact `DECIMAL` of seconds, since CockroachDB's own interval `=` disagrees with PostgreSQL's on fields of mixed signs: `(v)::DECIMAL = $1::INTERVAL::DECIMAL`, a set `= ANY($1::STRING[]::INTERVAL[]::DECIMAL[])`, an array `(tags)::DECIMAL[] @> …`.
- Geo predicates in exact arithmetic.

Typed by a catalog (`WithCatalog`), it casts the parameters CockroachDB types otherwise to the type the catalog declares:

- An array compared with a `CITEXT` column's values, or a `CITEXT[]` column, to `CITEXT[]`.
- A value written whole to a domain-typed column to the domain's base type, so every pgx execution mode runs them.
- An append to a `CITEXT[]` column made as `STRING[]`, which CockroachDB appends to through no function.
- A `CITEXT` key equated with a key column of another type read as a `STRING` (`EquatedKey`), since CockroachDB compares no `CITEXT` with a `STRING`.

Which renders need the catalog:

- The renders that may need one of those casts are an array of text compared with a column's values, a value written whole, an append, and two text key columns equated. Over a table its catalog lacks, or with no catalog at all, each returns an error wrapping `core.ErrCatalogUnchecked` rather than bind a parameter CockroachDB would type itself.
- Every render that needs no column's type, a scalar comparison or a set of numbers among them, needs no catalog.
- Compiling for it outside a provider, read the tables' catalog with `quarrycrdb.ReadCatalog` and type the dialect with `WithCatalog`.

### Filters

- `NewSQLBuilder`: `SQLBuilder.Build` returns a `filter.SQLResult`, whose `Where` is a selection predicate.
- A `$in` / `$nin` set binds as one parameter whatever its size.

### Lists

- `NewListQuery`: `Build`, `WithFilterConfig`, `WithSearchSchema`.
  - A typed key is required, of no interval (`core.ErrIntervalKey`), nor of a type its dialect does not order as the others do (`CheckKeys`).
  - An inet or cidr key pages in PostgreSQL's network order, `corevalue.NetworkKey`.
  - `ListQuery.Compose` is the request composed without a dialect, then `ComposedList.Compile` for one, which `Build` is.
- `ComposedList`: a composed list, read only, for a backend that evaluates rows itself: `Filter` with the policy merged in, `Sort`, `Keys`, `Cursor`, `Plan`, `Limit`, `Search`, `SearchSchema`, `Count`, `Facets`, `RelationScope`, `Now`, `Schema`.
- `ListResult`.
- `KeyOrder`: the ORDER BY term that reads a key column in the keyset's order, its type's one order `corevalue.CompareCanonical`, which `filter.KeyValueOrder` sorts by in Go:
  - NULL greatest, numbers exactly, timestamps by instant, strings by code point.
  - An interval or network value by its canonical text.
  - A database enum's label by its position (`filter.CursorKey.Enum` / `filter.FieldSchema.Enum` / `filter.SortFieldSchema.Enum`): the column on PostgreSQL and CockroachDB, a `CASE` of the labels on SQLite.
- `OrderByKeys` and `SeekPredicate`: a keyset's ORDER BY and the predicate that seeks past a cursor, for a statement composed without `ListQuery`.
- `OrderBy`: a `filter.SortResult`'s ORDER BY as the keyset orders.

### Search

- `SearchesLanguage(Dialect)`: whether a dialect compiles stemmed search: PostgreSQL and CockroachDB.
- A list renders a `filter.SearchSchema`'s condition (`ListSearch`).

### Groups and aggregates

- `ListGroups`: a list's `filter.Grouping`, composed beside its page as `ListResult.Groups`.
- `GroupQuery`: the one `GROUP BY` statement, its arguments and `Scan`.
- `CheckGroups`: a schema's groupable and aggregatable fields a dialect does not key as the others do.
- `SQLiteSumFunc`, `SQLiteMinFunc`, `SQLiteMaxFunc`, `SQLiteAverageFunc`, `SQLiteBucketFunc`: the functions `SQLite`'s group statements call, which `quarrysql` registers.

### Facets

- `FacetRequest`: a field to count and its optional limit.
- `BuildFacetQueryOption`.
- `BuildFacetQuery`:
  - It refuses a facet generation would: terms on a type with no common key, range off a number field, malformed ranges.
  - Rows come in a fixed order: request order; terms by count, ties by value for numbers and by code point otherwise; ranges as declared.
  - Declared relations count visible related keys.
  - `WithFacetFrom` reads the rows of an aliased table or a join.
- `ScanFacetUnion`.
- `DefaultTermsLimit`: a terms facet's bucket cap, 50, when neither the request nor the schema sets one.
- `CheckFacets`.

### Includes and expansions

- `IncludeQueryOption`, `ParseIncludes`, `Rows`.
- `DefaultMaxIncludePerRelation`: the ids an include carries per owner when the relation sets no cap.
- `MaxIncludes`: includes and expansions together.
- `BuildIncludeQuery`:
  - Declared relations read visible related rows.
  - Text keys use code-point order before deduplication/capping.
  - `WithIncludeOwner` for a row tenant.
- `IncludeQuery.Scan` → `filter.IncludeRows` (IDs, owners `Truncated` at the cap), which `filter.SetInclude` projects.
- `BuildExpandQuery` → `ExpandQuery`, one statement:
  - The pairs an include keeps, ranked once, with the related rows they name.
  - Each row leads with its owner key, related key and whether the owner has more, then the `ExpandColumn`s read of the rows of `Table`, each a name and its SQL term, computed as the target's own statements compute them.
  - On PostgreSQL every relation's rows are read once, where its pairs are, a many-to-many's and a belongs-to's through the join that names each pair.
  - It is refused for keys paired with no target table, no columns, or a column named under `ComputedColumnPrefix`.
- `ComputedColumnPrefix`: `quarry__`, which names every column those statements compute and which no column an expansion reads, nor a table column, may begin with.
- `ExpandPairs` (`ExpandQuery.Pairs`): each row's pair scanned beside its related row, `Include` the keys in rank order, the owners cut at the cap truncated. `filter.SetExpanded` carries an expansion's rows.

### Relations

- `ErrRelatedPolicyRequired`.
- `ErrRelationTenantRequired`: a tenant-scoped pair table joined under a scope with no tenant.
- `RelationScope`:
  - A bound tenant, or for rows of several tenants each owner row's tenant column, as a governed list's `filter.ComposeConstraints`.
  - The related tables' policies.
  - `KeyText`: the text a statement held to the scope names a related row by.
- One option per builder: `WithRelationScope`, `ListRelationScope`, `WithFacetRelationScope`, `WithIncludeRelationScope`.

### Policy

- `VisibleRelated`: the condition a related row's visibility adds to a statement another package numbers, such as a membership patch's guarded insert. It reads a `RelationScope`'s tenant, related policies and instant.

### JSON paths

- `FieldExpr`: a field's value expression in a dialect.
- `Dialect.PathExpr`.

### Errors

- `ErrRelationTenantRequired`, `ErrRelatedPolicyRequired`.
- `ErrDecimalOperandInvalid`: `Dialect.DecimalValue` / `DecimalOrder` of an operand naming nothing to read.
- `ErrUnsupportedDialect`: what a builder wraps for a declaration its dialect has no rendering for, and what application SQL, such as a computed column's expression, returns for a dialect it does not serve.

## Names in a SQLite schema

A SQLite table's own expressions (generated columns, CHECK constraints, indexes) call the functions and the collation `quarrysql` registers. [Its README](../../quarrysql/README.md#exact-decimals) says what each does. A program that writes such a schema without opening a database takes their names from here, and links no driver:

| Constant | SQL name |
|---|---|
| `SQLiteDecimalFunc` | `parse_decimal` |
| `SQLiteDecimalKeyFunc` | `parse_decimal_key` |
| `SQLiteDecimalAddFunc` | `quarry_decimal_add` |
| `SQLiteDecimalSubFunc` | `quarry_decimal_sub` |
| `SQLiteDecimalMulFunc` | `quarry_decimal_mul` |
| `SQLiteDecimalDivFunc` | `quarry_decimal_div` |
| `SQLiteDecimalAbsFunc` | `quarry_decimal_abs` |
| `SQLiteDecimalRoundFunc` | `quarry_decimal_round` |
| `SQLiteDecimalTruncFunc` | `quarry_decimal_trunc` |
| `SQLiteDecimalCeilFunc` | `quarry_decimal_ceil` |
| `SQLiteDecimalFloorFunc` | `quarry_decimal_floor` |
| `SQLiteDecimalFloatFunc` | `quarry_decimal_float` |
| `SQLiteDecimalFitsFunc` | `quarry_decimal_fits` |
| `SQLiteDecimalCollation` | `quarry_decimal` |

## Code map

| File | Responsibility |
|------|----------------|
| `sql.go` | `Dialect`, `SQLBuilder` (negation tracking), set rendering, relation `EXISTS`, junction tenancy (a bound tenant or the owner row's) |
| `sql_postgres.go` / `sql_sqlite.go` | Dialect predicates (strings, decimals, intervals, documents, arrays, sets, geo); PostgreSQL path containment; how each binds a value |
| `sql_cockroach.go` | `Cockroach` and its dialect: what it shares with PostgreSQL's (`postgresFamily`) and what it renders differently, with the SQL a patch writes |
| `kind.go` | `Kind` and `KindOf`: the database a dialect compiles for |
| `column_sql.go` | The SQL that reads a field's column: a table-qualified, quoted column, a computed or mapped expression, and the stored column a field compares |
| `computed.go` | A statement's view of a schema's computed columns: each field, key and search field that reads one, reading its expression |
| `sqlite_decimals.go` | The names of the SQLite functions and collation a table's own decimal expressions use, which `quarrysql` registers |
| `stored_integers.go` | An integer operand or key above int64, which no provider stores, refused as E2073 |
| `write_insert.go` | An insert's rows as each dialect binds them |
| `write_postgres.go` / `write_sqlite.go` | The SQL a patch writes (the module's internal `sqlwrite.Dialect`, which `patch` and the providers' statement plans consume) |
| `path_sql.go` | `FieldExpr` and each dialect's `PathExpr`, a path's SQL |
| `list.go` | `ListQuery`, `ListOption`s (`ListWithTotal`, `ListCountUpTo`), `ComposedList` (`Compose`, `Compile`), `ListResult` |
| `keyset.go` | A keyset's SQL: `OrderByKeys`, `OrderBy`, `SeekPredicate` and each key's value as the dialect orders it |
| `sort_segments.go` | A page read as the segments a dialect's indexes order (CockroachDB's NULLs and NaNs apart from a key's values): the segments, each one's seek past the cursor, and the `IN` of their keys `ListResult.Fragment` holds |
| `aliases.go` | The names a statement reads its own rows by — subquery, CTE and join aliases — chosen apart from the tables it reads (`statementNames`, `readableTables`) |
| `facet_check.go` | `CheckFacets`: a schema's facets a dialect cannot key |
| `group.go` / `sqlite_group.go` | The group statement and its scan; the names of SQLite's functions for it |
| `facet_union.go` / `facet_buckets.go` | The single facet query (`BuildFacetQuery`, `ScanFacetUnion`) and a range facet's buckets |
| `relation_sql.go` | Relation predicates: one correlated EXISTS per predicate with per-depth aliases |
| `elements_sql.go` | One EXISTS over the elements per `$some` / `$none` / `$every`; PostgreSQL element containment; array path NULL tests; array `$contains` as a count over its list bound as one set (`containsAll`) |
| `membership_sql.go` | Lookups' SQL subqueries |
| `search_sql.go` | `SearchesLanguage` and the search condition: substring search through each dialect's `$ilike` (SQLite's `quarry_fold`), stemmed search through `to_tsvector` |
| `include.go` | `include` relation projections and `expand` rows |
| `include_sql.go` | The include's and expansion's statements per dialect; the computed columns' names |
| `include_cockroach.go` | CockroachDB includes and expansions: a correlated capped array of native SQL tuples per owner, materialized once and unpacked with ordinality; one array per owner-key column and shared scope parameters, with statement text independent of owner count |
| `key_set.go` | A key constraint's SQL: a row-value `IN` over a set bound as one parameter, through `Dialect.KeyIn` |
| `key_compare.go` | One comparison rule for keys of every scalar type |
| `related_policy.go` | Related tables' policies (`RelationScope.Related`) compiled at one instant per statement |
| `geo_sql.go` | A polygon's WKT |
| `rows.go` | `Rows` |
| `estimate.go` | `ScanEstimate`: the row estimate `ListResult.EstimateSQL` reads, from a PostgreSQL plan's top node |
| `written_text.go` | The refusal of a list's element conditions and facets where its column's type writes its own text and the catalog declares no native array |

What the longer files hold:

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
- **`write_insert.go`**
  - PostgreSQL and CockroachDB bind one JSON array per batch. Ordinary columns use the table's row type.
  - When a batch includes columns declared JSON, by the resource (`ColumnType`) or by the catalog (`json` or `jsonb`), each row carries a separate object for those columns.
  - The `->` operator preserves a JSON string, which CockroachDB's row type would read as the text of a document, and a JSON null, and returns SQL NULL for a missing member.
  - A column only the catalog declares JSON leaves a JSON null out, so it is SQL NULL, as every other write stores it.
  - SQLite binds one parameter per stored value.
- **`write_postgres.go` / `write_sqlite.go`**
  - A changed column's condition.
  - An RFC 7396 merge.
  - An array append.
  - A document member's read, set, removal and preconditions.
  - The rows a pair table's insert reads without a target table.
- **`aliases.go`**
  - The tables it reads are every table a filter or a policy may reach through relations, compared in any case, and on CockroachDB the catalog's tables.
  - A CTE's name begins with `quarry__` ([table names](../../docs/providers.md#table-names)).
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

## Build, run and test

From the repository root:

```bash
go test -tags=unit ./filter/filtersql/...               # the SQL builders' statements and their refusals
go test -tags=integration ./filter/...                  # the conformance families on SQLite; PostgreSQL and PostGIS with QUARRY_POSTGRES_DSN / QUARRY_POSTGIS_DSN
```

## Operations

filtersql builds SQL with its arguments. It runs no statement, so it holds no connection and has no health check, metrics or logs of its own. Its failures:

- A `*quarryerr.Error` is the request's fault, with its code ([error catalog](../../docs/http-errors.md#error-codes)): what the grammar refuses as it parses, a list refuses as it composes.
- SQLite's `LIKE or GLOB pattern too complex` from a list means a pattern reached it unbounded: a server policy's operand, or an AST built without the parser.
- A sentinel error is the server's, raised by a builder. Match them with `errors.Is`; none is the client's to fix.
  - `ErrRelationTenantRequired`: a tenant-scoped relation table joined with no tenant, `RelationScope.Tenant` nil or an empty string. Bind one, or opt out with `RelationScope.Unscoped`.
  - `ErrRelatedPolicyRequired`: a policy-scoped relation built without its target's policy in `RelationScope.Related`.
  - `ErrDecimalOperandInvalid`: a decimal operand naming nothing to read.
  - `ErrUnsupportedDialect`: a key, a terms facet or a language search the dialect cannot render as the others do, or application SQL with no rendering for the dialect. Declare the resource otherwise for that provider.
  - An error wrapping `core.ErrCatalogUnchecked`: a CockroachDB render that needs a column's type over a table its catalog lacks. Read the catalog with `quarrycrdb.ReadCatalog`.
  - The grammar's `filter.ErrRelationUnresolvable` and `filter.ErrPolicyInvalid`.

## Security

- SQL identifiers come only from the schema and are quoted by the dialect.
- A request's field names are looked up in the schema, and its values bind as parameters.
- A `FieldSchema.Expr` and a computed column are trusted application SQL.
- A server policy (`ListPolicy`, `Scope`) is ANDed with the request's filter, so a request narrows what the server admits and never widens it.
- Tenant-scoped relations refuse to build without a tenant.
- A cursor is a position, not a permission: authorization and tenant scope apply to every page.

See [trust boundaries](../../docs/operations.md#trust-boundaries).

## Dependencies

- *Imports*: `quarry/filter`, `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/dialect`, `quarry/internal/canonical`, `quarry/internal/decimals`, `quarry/internal/geo`, `quarry/internal/filterbase`, `quarry/internal/filterkit` (the refusals and operand readings it shares with `filtermem`), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in errors)
- *Imported by*: `quarry`, `quarry/patch`, `quarry/exchange`, `quarry/quarryplan`, `quarry/quarrysql`, `quarry/quarrypgx`, `quarry/quarrycrdb`, the example server, and servers that compile lists themselves
- *Package boundary*: standalone Quarry module; it does not import `filtermem`, nor `filtermem` it, which the layout test holds (`TestLayout_FilterBackendsStandOnTheGrammar`)

## References

[Package overview](../../README.md) · [The grammar](../README.md) · [Integration recipes](../../docs/integrations.md)
