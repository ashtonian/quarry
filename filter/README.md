# quarry/filter

The query grammar of a resource: validated filter ASTs, sorts, keyset cursors and pages, search, facets, relation predicates, memberships and policy constraints, parsed against schemas generated from struct tags.

It renders no SQL and reads no row:

- [`filter/filtersql`](filtersql/README.md) compiles what it parses to parameterized PostgreSQL, CockroachDB and SQLite statements.
- [`filter/filtermem`](filtermem/README.md) evaluates it on rows held in memory.

Use `quarry.Resource`, built on a provider, for the common struct-tag path. Use this package with either backend to integrate with existing SQL or to serve rows from memory.

## Quick start

Parse a query string against a schema generated from struct tags, then build the `WHERE` of a statement of your own. This is the entry point for an application that does not use `quarry.Resource`.

```go
type Device struct {
	ID     string  `json:"id"     db:"id"     quarry:"filter"`
	Status string  `json:"status" db:"status" quarry:"filter" enum:"active,offline"`
	Price  float64 `json:"price"  db:"price"  quarry:"filter"`
}
schema, err := filter.GenerateFilterSchema[Device](core.NewSchemaGenerator())
if err != nil {
	panic(err)
}
parser, err := filter.NewQueryParamParser(schema)
if err != nil {
	panic(err)
}

query, err := url.ParseQuery("status=active&price_gte=50")
if err != nil {
	panic(err)
}
parsed, err := parser.Parse(query)
if err != nil {
	panic(err)
}

dialect := filtersql.Postgres(filtersql.PostgresConfig{})
builder := filtersql.NewSQLBuilder(schema, dialect)
where, err := builder.Build(parsed)
if err != nil {
	panic(err)
}
fmt.Println("SELECT id FROM devices WHERE " + where.Where)
fmt.Println(where.Args)
```

<!-- output of filter.Example -->
```text
SELECT id FROM devices WHERE ("devices"."price" >= $1 AND "devices"."status" = $2)
[50 active]
```

The program is this package's `Example`, checked by its unit lane. A request never reaches the statement as text: the field names are looked up in the schema, and the values are bound as arguments.

## Where to start

- **With `quarry.Resource`:** start from the [runnable package example](../README.md#quick-start). A resource parses, composes and runs its lists itself ([list and page rows](../docs/guides/lists.md)).
- **Guides:** [lists, sorts and cursors](../docs/guides/lists.md), [relations](../docs/guides/relations.md), [pair tables and include queries](../docs/guides/pair-tables.md), [evaluating filters outside SQL](../docs/guides/filter-outside-sql.md).
- **Reference:** [the filter grammar and its operators](../docs/reference/filter-grammar.md), [HTTP request parameters](../docs/reference/http-requests.md), [error codes](../docs/reference/error-codes.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/filter). Every exported name's rules are in its doc comment.
- **Examples,** compiled and output-checked in the unit suite: the [grammar examples](example_test.go), which parse a request and print the statement `filtersql` builds for it; the [SQL builder examples](filtersql/example_test.go); the [evaluator example](filtermem/example_test.go).
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Generate a schema from struct tags | `GenerateFilterSchema`, `GenerateSortSchema`, `GenerateSearchSchema` | [Declare a resource](../docs/guides/declare-a-resource.md) |
| Parse a JSON filter | `NewFilterParser` | [Filter grammar](../docs/reference/filter-grammar.md) |
| Read a parsed filter: each node, the fields it reads, the relations it names | `FilterAST.Walk`, `ParsedFilter.Fields`, `ParsedFilter.Relations` | [Filters outside SQL](../docs/guides/filter-outside-sql.md#read-the-tree-yourself) |
| Build a server policy | `PolicyEq` and the other `Policy*` constructors, `PolicyAll`, `PolicyAny`, `PolicyNot` | [Server policies](../docs/guides/policies.md#policy-constraints) |
| Parse flat query parameters | `NewQueryParamParser`, `QueryParamOption` | [HTTP requests](../docs/reference/http-requests.md) |
| Sort and page by keyset | `ParseSort`, `Keyset`, `DecodeCursor`, `NewPage` | [List and page rows](../docs/guides/lists.md) |
| Search and count facets | `SearchSchema`, `CheckSearchQuery`, `FacetSchema`, `FacetBuckets` | [Search and facets](../docs/guides/search-and-facets.md) |
| Group rows and aggregate | `ParseGrouping`, `AggregateFuncs` | [Groups and aggregates](../docs/guides/groups-and-aggregates.md) |
| Filter by related rows and include them | `FieldSchema.Relation`, `SetInclude`, `SetExpanded` | [Relations](../docs/guides/relations.md), [related rows](../docs/guides/related-rows.md) |
| Query a JSON document's members | `PathDecl`, `WithPaths`, `JSONPath` | [Query JSON documents](../docs/guides/json-documents.md#json-paths) |
| AND a server policy into a request's filter | `PolicyConstraints`, `ApplyPolicyConstraints`, `ComposeConstraints`, `Lookup` | [Policy constraints](../docs/guides/policies.md#policy-constraints) |
| Read the tree in a backend of your own | `FilterNode`, `TypeTakes`, `ElementOf`, `RelatedShorthand` | [Grammar rules for a backend](../docs/guides/filter-outside-sql.md#grammar-rules-for-a-backend) |

**Configuration.** Parsers read their limits from `core.ParserConfig`. The flat-parameter parser takes its own functional options (`QueryParamOption`), each tabled with its default beside the SQL builders' options ([the list query builder](../docs/reference/list-query.md#builder-and-parameter-options)).

## When it fails

filter parses requests. It builds no statement and runs none, so it holds no connection and has no health check, metrics or logs of its own.

- **A `*quarryerr.Error` is the request's fault,** with its code ([error codes](../docs/reference/error-codes.md)). A filter's estimated cost is checked against `MaxCost` before SQL is built (E2061). [Limits](../docs/operations/limits.md) explains the estimate.
- **An E2073 whose message reads `text of N characters exceeds maximum M`** is `MaxPatternLength`: a `$like`, `$ilike` or `$contains` operand (naming the field) or a search term (naming the search parameter) longer than the bound. Raise it with `core.WithMaxPatternLength` if legitimate clients need longer patterns. It is at most 12,500, the longest SQLite matches.
- **`DecodeCursor` answers E2082** with one of two messages ([cursor generations](../docs/guides/lists.md)):
  - `unsupported cursor version` is a well-formed cursor of another generation, minted by another release during a rolling deploy or held by a client across one. The client starts again from the first page, and the server has nothing to fix.
  - `invalid cursor data` is a malformed or altered token.
- **A sentinel error is the server's.** Match them with `errors.Is`; none is the client's to fix. The SQL builders' sentinels are in [`filtersql`'s failures](filtersql/README.md#when-it-fails).
  - `ErrRelationUnresolvable`: a relation declared or wired so it cannot be evaluated: no target resource or target key field, a declaration that does not check, a policy-scoped relation without a target schema, or a relation predicate given to `filtermem.Evaluate`, which only SQL evaluates.
  - `ErrPolicyInvalid`: a policy constraint the schema cannot compile.
  - `ErrAmbiguousPolicyField`: a policy constraint whose field names more than one field.

## Security

- **Names and values.** A request's field names are looked up in the schema and its values are normalized to the field's type. Neither reaches a statement as text.
- **Trusted SQL.** A `FieldSchema.Expr` and a computed column are trusted application SQL.
- **Policy.** A server policy (`ApplyPolicyConstraints`, `ComposeConstraints`) is ANDed with the request's filter, so a request narrows what the server admits and never widens it.
- **Cursors.** A cursor is a position, not a permission: authorization and tenant scope apply to every page.

See [trust boundaries](../docs/operations/trust-boundaries.md).

## Code map

| File | Responsibility |
|------|----------------|
| `parse.go` | `FilterParser`, `NewFilterParser`: the JSON grammar into a `FilterNode` tree; `NewParsedFilter`, `NewParsedFilterFor` |
| `values.go` | Operands normalized by the field's type and wire form, enum values checked, a pattern or substring held to `MaxPatternLength` characters (`checkPatternLength`) |
| `walk.go` | `FilterAST.Walk` with `ErrSkipChildren` and `ErrStopWalk`; the fields a filter reads and the relations it names |
| `limits.go` | Depth, condition, relation and cost limits on a parsed tree |
| `sort.go` | `ParseSort`, `SortResult` |
| `clone.go` | `Clone` and `CloneSchemas`: deep copies of a schema graph, relation targets and elements included |
| `schema.go` | `FilterOperator` and its `Op*` constants, `ResourceSchema`, `FieldSchema`, the sort schema types (`SortSchema`, `SortFieldSchema`, `SortDirection`: `SortAsc`, `SortDesc`), `SQLResult`; `ColumnRef`, the stored column a field reads |
| `computed.go` | `ComputedColumn`, `ResourceSchema.ComputedSQL`: the computed columns' SQL each statement reads |
| `operators.go` | `OperatorsFor` and `TypeTakes` — the operator × type table; `FieldOperators`, `KeyOperators`, `CheckOperators`, `OperatorKeys` |
| `generate.go` | Schema generation from struct tags (`GenerateFilterSchema`, `GenerateSortSchema`, and each for a row type held as a `reflect.Type`: `GenerateFilterSchemaFor`, `GenerateSortSchemaFor`); default operators (`DefaultFilterOps`) |
| `like.go` | `EscapeLike`, which forwards to the LIKE patterns of `internal/filterbase` |
| `path.go` | `JSONPath`, `PathValue`, `JSONStorage` (how a document column holds its JSON) |
| `path_declare.go` | Path declaration: `paths` / `storage` tags, struct members, `PathDecl`, `WithPaths` |
| `page.go` | Resource `Cursor` and `PageInfo` wire types; `Total`, what the `include_total` parameter asks for |
| `keyset.go` | Keyset plan, cursors (`PageToken`, `CursorField`, `EncodeCursor`, `DecodeCursor`), `NewPage`, `Page[T]` (items, page info, `Relations`, `Truncated`, `Expanded`, `Facets`), `KeyValueOrder` (`NewKeyValueOrder`) and the `SortValue` it reads |
| `cursor_short.go` | A sort value a cursor carries short (`ShortValue`), and the position it resumes from (`CursorPlan.Resume`) |
| `group.go` | A list's grouping (`Grouping`) and its parser (`ParseGrouping`, `GroupingRequest`, `GroupTerm`, `GroupingBounds`, `CheckGroupingCost`), a timestamp's `TimeUnit` (`Unit*`), the groups it answers, and `SortCount`, the `group_sort` name that orders groups by their rows |
| `aggregate.go` | The aggregate functions a field takes: `AggregateFunc` (`Aggregate*`), `AggregateFuncs`, `ValidateAggregateTag`, `CheckAggregatable`, `CheckGroupable` |
| `facet.go` | Facet schema (`FacetSchema`, `FacetType`: `FacetTerms`, `FacetTypeRange`; `FacetRange`), `ValidateFacetTag`, the facet statement and result types (`FacetQuery`, `FacetResult`, `FacetBucket`), and for a backend counting in Go `FacetBuckets` (the buckets' order) |
| `relation_parse.go` | Relation predicates: target filters and key shorthand (`RelatedShorthand`), bounded by `MaxRelationDepth` and `MaxRelationPredicates` |
| `elements.go` | Element paths of JSON arrays and scalar arrays' elements |
| `membership.go` | Lookups: `Lookup`, its conditions (`LookupCond`, built by the `Where*` constructors) and their `LookupOp` (`LookupOp*`) |
| `search.go` | Search schema (`SearchSchema`, `SearchField`, `GenerateSearchSchema`, `GenerateSearchSchemaFor`) and modes (`SearchMode*`); the checks of a search term (`CheckSearchQuery`) and of a text search configuration's name (`CheckSearchLanguage`) |
| `include.go` | What an include and an expansion give a page: `IncludeRows`, `SetInclude`, `SetExpanded` |
| `policy.go` | Policy constraints |
| `policy_build.go` | The constructors a policy is built from (`Policy*`), and the areas its geographic ones take (`GeoArea`) |
| `key_set.go` | Key constraints (`PolicyConstraint.Fields`): `KeySet`, `OpKeyIn`, and a key's membership (`OpKeyMember`) |
| `key_number.go` | The number a document holds under a key (`PolicyConstraint.Key`) |
| `policy_compose.go` | `RepositoryScope`, `BuildBaseConstraints`, `ComposeConstraints`, `PolicyConstraints.Merge`: a repository read's tree |
| `policy_fields.go` | Policy field names: `ResourceSchema.PolicyField`, the generated `PolicyFields` index, `ErrAmbiguousPolicyField` and fields kept with their typing error |
| `queryparam.go` | Flat query parameters: `QueryParamParser` (`QueryParamAccept`, `QueryParamFieldsOnly`), `IsListParam`, `FlatParamFields`, `FlatParam` (the parameter of a field and operator), `CheckAcceptedParam` and its `AcceptedParamError` |
| `params.go` | `Param*` list request parameters; `ExpandFieldsParam` / `ExpandFieldsRelation`, an expanded relation's mask parameter `fields[relation]` |
| `geo.go` | Geo types (`GeoPoint`, `GeoDistance`, `GeoBoundingBox`, `GeoPolygon`, `GeoFieldConfig`), how a column stores a point (`GeoStorageType`, `GeoStorage*`), validation (`ValidateGeoValue`), tag parsing |
| `time_token.go` | Relative-time tokens |
| `written_text.go` | A column whose `driver.Valuer` type writes its own text (`core.TypeInfo.WritesItself`) |
| `errors.go` | `Codes` and `ErrRelationUnresolvable` |
| `filtersql/` | The SQL builders: [`filter/filtersql`](filtersql/README.md) |
| `filtermem/` | The reference evaluator: [`filter/filtermem`](filtermem/README.md) |
| `filtertest/` | Conformance fixture, run on every dialect and `filtermem.Evaluate` |

`CheckAcceptedParam` is the one rule for a parameter the endpoint reads itself. `NewQueryParamParser` runs it, and `quarry.Define`, `quarry.NewModel` and `WithPaths` run it over the schema with the fields they add.

What `written_text.go` holds for a column whose type writes its own text:

- A document's field narrowed to the NULL tests with its member paths withheld.
- A list's element conditions and facets refused at compile where the catalog declares no native array.
- The refusals: a request's says what the database cannot reach (`WrittenText.Reason`), and schema generation's also names the type and the declaration that lets it (`WrittenText.Declaration`).

### Dependencies and tests

- **Imports:** `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/cursor`, `quarry/internal/jsondoc` (the document reader), `quarry/internal/filterbase` (LIKE patterns, quarry's own state on a field schema and a path, and the errors and value readings that name no grammar type), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in schema generation's errors), stdlib `uuid`.
- **Imported by:** `quarry`, `quarry/filter/filtersql`, `quarry/filter/filtermem`, `quarry/filter/filtertest`, `quarry/exchange`, `quarry/quarryhttp`, `quarry/quarryopenapi`, `quarry/quarryplan`, the example server, and servers that compile lists themselves.
- **Boundary:** it imports neither backend, which the layout test holds (`TestLayout_FilterBackendsStandOnTheGrammar`).
- **Tests:**

  ```bash
  go test -tags=unit ./filter/...                         # parser, SQL builders, Evaluate, the conformance families in memory
  go test -tags=integration ./filter/...                  # the same on SQLite; PostgreSQL and PostGIS with QUARRY_POSTGRES_DSN / QUARRY_POSTGIS_DSN
  ```

  The [conformance fixture](filtertest/README.md) lists the families every backend runs.
