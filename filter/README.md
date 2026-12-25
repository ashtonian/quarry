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

## Usage and configuration

| Guide | Contents |
|---|---|
| [Operators, list queries, examples, and every builder option](../docs/queries.md) | Consumer guide |
| [Relation filters and includes](../docs/relations.md) | Consumer guide |
| [Pair tables, include queries](../docs/pair-tables.md) | Consumer guide |
| [HTTP parameters and errors](../docs/http-errors.md) | Consumer guide |

Parsers read their limits from `core.ParserConfig`. The flat-parameter parser takes its own functional options (`QueryParamOption`), each tabled with its default in the query guide's [configuration](../docs/queries.md#configuration) beside the SQL builders' options.

For `quarry.Resource`, start with the [runnable package example](../README.md#quick-start). More examples are compiled and output-checked in the unit suite:

- The focused [grammar examples](example_test.go), which parse a request and print the statement `filtersql` builds for it.
- The [SQL builder examples](filtersql/example_test.go).
- The [evaluator example](filtermem/example_test.go).

## API reference

### Schemas

- `GenerateFilterSchema[T]`, `GenerateSortSchema[T]`, `GenerateSearchSchema[T]`, and each for a row type held as a `reflect.Type`, which the type argument's forward to: `GenerateFilterSchemaFor`, `GenerateSortSchemaFor`, `GenerateSearchSchemaFor`.
- `GenerateSearchSchema` gives a `SearchSchema` searching by substring. Its `Mode()` is a `SearchMode`: `SearchModeSubstring`, or `SearchModeLanguage` once `Language` is set, which `CheckSearchLanguage` holds to a text search configuration name.
- `CheckSearchQuery` refuses a search term that is not text or is longer than `MaxPatternLength` characters, E2073 naming the search parameter. `filtersql.ListQuery.Compose` runs it, and a quarry resource's `ParseList` before it.
- `OperatorsFor`.
- `ScalarStorage` is the scalar type a document field's `storage:"scalar:<type>"` tag declares, "" for a document.
- `KeyOperators(core.TypeInfo)` is a key column's operators: `eq`, the ranges and `in`, those its type takes; a database enum's `eq` and `in`.
- `FieldOperators` is the operators a field may declare:
  - its type's;
  - a relation's without `$contains`;
  - a database enum's equality, sets and NULL tests alone;
  - the NULL tests alone for a document whose column holds the text its `driver.Valuer` type writes, not declared JSON ([types that write themselves](../docs/queries.md#types-that-write-themselves)).
- `CheckOperators` refuses a field operator the field does not take (`FieldOperators`). Generation and `quarry.New` run it over every field, system fields included.
- `DefaultFilterOps`.
- `ResourceSchema`:
  - `FacetField`: the facetable field a list's facets name, E2071 for any other name, saying why for a member path withheld below a column whose type writes itself.
  - `PrimaryKey`: the key's columns in key order, each a request field but the tenant's, unique together and ending every keyset.
  - `TenantColumn`: the column holding the rows' tenant, a request field only where `Fields` declares it.
  - `Computed`: `ComputedColumn`s, each a column every statement reads through its `SQL`: filters, sort keys, search, facets and relation targets, the cursor still reading the row's column. The `SQL` is trusted application SQL in the dialect the schema's statements compile for (`quarry.ReadExpr` resolves it once, for its provider's dialect). `ComputedSQL` reads them parenthesized, by column. `filtersql.NewListQuery` refuses a computed key.
  - `Clone`: a deep copy of the schema graph, relation targets and elements included.
  - `CloneSchemas`: several schemas copied as one graph, so the copies relate to each other as the schemas do, as a model's bound resources do.
- `FieldSchema`, `SortSchema`, `SearchSchema` (its `Language` set for stemmed search, as `quarry.SearchLanguage` sets it; both `Clone`).
- `FieldSchema.RowColumn`, `SortFieldSchema.RowColumn` and `SearchField.RowColumn` name the row column each reads (`Column`, which generation sets even under a column mapper).

### Operators

- `FilterOperator` and its `Op*` constants (`OpEq`, `OpILike`, `OpSome`, …): one per operator of the grammar, logical ones included.
- `Operators`: every operator a field may declare, in the documented order.
- `OperatorKeys`: every operator key the JSON grammar reads (`"$gte"`), logical and relation operators included. An object holding one is an operator object, never a document a JSON field equals.

### Parsing

- `NewFilterParser`: `Parse`, `ParseBytes`, `ParseMap`; `And`, filters parsed apart, combined and bounded as one; `At`, the instant every relative-time token resolves against, which each parse otherwise reads once.
- `ParseSort`.
- `NewQueryParamParser` (`At`) refuses an accepted name the parser reads itself.
- `CheckAcceptedParam` and its `AcceptedParamError`: a parameter an endpoint means to read itself that is a list parameter or a flat filter on a field.
- `FlatParamFields`.
- `FlatParam`: the flat parameter that applies an operator to a field (`price_gte`), none for an operator no flat parameter applies.
- `ParsedFilter` (`AST`, a `FilterNode` tree; `EstimatedCost`, `ConditionCount`, `ParsedFor`: read through methods).
- `SortField`: one parsed sort key, a field and its `SortDirection`, `SortAsc` or `SortDesc`.
- `NewParsedFilter`: parsed for no schema, for evaluators and resolvers.
- `NewParsedFilterFor`: parsed for the schema its parser read, which a resource's builders check.

### Statement parts

- `SQLResult`: a compiled filter's `Where` and its arguments, which `filtersql.SQLBuilder.Build` returns. `Where` is a selection predicate.
- `ColumnRef` (`FieldSchema.ColumnRef`): the stored column a field reads, by which `filtermem.ColumnRow` looks a value up.

### Pages and cursors

- `NewPage`, `Page[T]`, `CursorValueByTag`.
- `Keyset`: a sort's keyset, ended by the tie-breakers it does not name, in key order (`Keyset(sort, keys...)`).
- `CursorKey`, `CursorPlan`, `EncodeCursor`, `DecodeCursor`, `ValidateCursor`.
- `PageToken`: a decoded cursor. It holds its `CursorField`s, one per keyset component, and whether it seeks backward. Each value is canonical, a float's NaN and infinities included since a page may end on one ([non-finite numbers](../docs/queries.md#non-finite-numbers)).
- `KeyValueOrder` / `NewKeyValueOrder`: one key compiled once (its column or path member, its value type, a scalar's or a codec's), which cursors and a backend that walks rows in Go read keys through.
  - A key whose type has no order, a document's or an array's, is refused. So is an interval key, which no list keys by (`core.ErrIntervalKey`).
  - `Read` reads a row's value straight into the `corevalue.Scalar` it compares as, a column's through `corevalue.StoredScalarOf`. So whatever the driver scanned reads as its type's value, a DATE's `time.Time` included, and a value held in its canonical form is neither normalized nor boxed.
  - `ReadCursor` reads a validated cursor's. Each is a `SortValue` (`Null`).
  - `Compare` compares two with `corevalue.CompareScalars`, NULL greatest.
  - `Value` is a `SortValue` as a token carries it, which `CursorPlan.Token` mints and `ValidateCursor` accepts.

### Facets and includes

- `ValidateFacetTag`: a `facet` struct tag checked as schema generation parses it, for code that writes a row type.
- `FacetType`: `FacetTerms`, `FacetTypeRange`.
- `FacetRange`: a range bucket's bounds.
- `FacetQuery`: a facet statement and its arguments, which `filtersql.BuildFacetQuery` returns.
- `FacetResult`: one field's buckets, each a `FacetBucket` (`Key`, `Count`).
- `FacetMap`: results keyed by field, as `Page.Facets` carries them.
- `FacetBuckets`: the order `filtersql.BuildFacetQuery` returns a field's buckets in, for a backend counting in Go, given the field. A list facet counts each distinct element once per row.
- `IncludeRows`: what an include query scans: IDs, owners `Truncated` at the cap.
- `SetInclude` (canonical page projection; empty results omitted) and `SetExpanded` (an expansion's rows, `Page.Expanded`; empty results omitted): functions of a page, compiled where they are called and not for every item type a program lists.

### Groups and aggregates

- `ParseGrouping`: a `GroupingRequest`'s `group_by`, `aggregate`, `group_sort` and `group_limit` against a schema, under `GroupingBounds`, `MaxGroupTerms`, `DefaultMaxAggregates` and `DefaultMaxGroups`.
- `Grouping`:
  - `Clone`.
  - Its `GroupTerm`s with their `TimeUnit`: `UnitHour`, `UnitDay`, `UnitWeek`, `UnitMonth`, `UnitQuarter`, `UnitYear`.
  - Its `Aggregate`s and its `GroupSort`s, `SortCount`.
- `CheckGroupingCost`.
- `Groups` and `Group`: the answer, `Page.Groups`.
- `AggregateFunc`:
  - `AggregateCount`, `AggregateSum`, `AggregateAvg`, `AggregateMin`, `AggregateMax`.
  - `AggregateFuncs`: the functions a type takes.
  - `ValidateAggregateTag`: an `aggregate` struct tag checked as schema generation parses it.
- `CheckGroupable` and `CheckAggregatable`: the fields `FieldSchema.Groupable` and `FieldSchema.Aggregates` may mark.

### Policy

- `ErrPolicyInvalid`: a policy the schema cannot compile. It is a plain error and never a `*quarryerr.Error`: policy is the server's.
- `PolicyConstraints`:
  - `Merge`.
  - `LookupTables`: every table its memberships' lookups read at any depth, sorted, for `quarry.Provider.Check` to read the catalog of where a SQL builder on CockroachDB needs it.
- `PolicyConstraint`:
  - `Fields`: a key constraint over a key's columns. It is one `core.Key` under `OpEq`, or a set of them under `OpIn`. The set compiles to `OpKeyIn` over a `KeySet` and binds as one row-value parameter, an empty set admitting no row. A key of several columns names stored columns only, and a computed one (`ResourceSchema.Computed`) is `ErrPolicyInvalid`.
  - `UnknownIfInvalid`: a value that does not apply to the field compiles to SQL's unknown (no row satisfies it, nor its negation) instead of an error.
- `UnknownConstraint`: that unknown, stated.
- `ApplyPolicyConstraints` normalizes values as request values, without request limits. Each Go value (an operand, a set's member, a key's position) is first read as the database holds it (`corevalue.StoredValue`), so a `driver.Valuer` stands for the value it writes. Relative-time tokens resolve at one reading of the wall clock.
- `ApplyPolicyConstraintsAt` does so at an instant the caller read once, so several statements of one request admit the same rows.
- `ResourceSchema.PolicyField` is what a constraint's `Field` names: a system field, or exactly one of a request field by name, a field without `filter` by external name, or any field by its column, hidden ones included. `ResourceSchema.PolicyFields` holds those requests never reach.
- `ErrAmbiguousPolicyField`: a name that designates more than one field, whichever is declared first. A field a filter field could not type returns its own error instead ([policy fields](../docs/queries.md#policy-fields)).
- `BuildBaseConstraints`: the tenant in the tenant column's type. Without one, nil or `""`, the floor is `UnknownConstraint` and admits no row.
- `RepositoryScope`: a repository read's floor: the request tenant, and soft-delete masking.
- `ComposeConstraints`: a repository read's tree on every backend, under a new root that modifies neither input. It holds a non-empty governance tree in place of the tenant floor, soft-delete masking, then authorization. A non-empty tree is one with a constraint at some depth (`PolicyConstraints.IsEmpty`).

### Memberships

- `PolicyConstraint.Member` (`*Lookup`): the field is among the values a lookup table or view projects: a closure's descendants, granted ids, a pair relation's resources.
- `LookupCond`: `WhereEq`, `WhereIn`, `WhereNull`, `WhereAll`, `WhereAny`. A leaf's comparison is a `LookupOp`, one of the `LookupOp*` constants.
- SQL compiles a membership to a subquery, and `filtermem.Evaluate` holds it `filtermem.Unknown`.

### Relations

- `FieldSchema.Related`: the target's schema.
- `FieldSchema.RelatedBy`: the owner's correlation fields, one per owner key column, in key order.
- `OpSome` / `OpNone`: `$some`, `$none`. `$every` parses to `OpNone` of `OpIsNotTrue`, its filter's SQL `IS NOT TRUE`. `$is` and `$is_not` parse to them.
- `MaxRelationDepth`, `MaxRelationPredicates`.

### Array elements

- `FieldSchema.Elements`: a JSON array of objects' element paths, from slice-of-struct members or the `elements` tag.
- `FieldSchema.Element`: a scalar array's element, whose operators (`Elem`'s but the NULL tests) the conditions of `$some` / `$none` take.
- `$some` / `$none` on either.
- `PathDecl.Elem` declares an array path (`tags:[]string`).

### Lookups

- `Lookup`: `Project`, or `ProjectKey` for a key of several columns, each answer a `core.Key`; `ProjectText` for text tested against UUID or integer keys; `Where`, `Filter`.
- `LookupCond` (`Types`): the compared columns' types, each comparison then made as a filter compares the type.
- `WhereEq` / `WhereIn` / `WhereNull` / `WhereMember` / `WhereKeyMember` / `WhereAll` / `WhereAny`.

### JSON paths

- `JSONPath`, `JSONStorage` (`StorageJSONB`, `StorageJSON`, `StorageText`), `PathDecl`.
- `ResourceSchema.WithPaths`: a request's copy-on-write view. `SortSchema.WithPaths`: its sort keys.
- `PathValue`: the reference value rule a memory backend evaluates. An int or float member is a number member: a JSON number of at most `core.MaxDecimalDigits` digits in plain notation, read as a `json.Number` of its canonical decimal text and compared exactly, as PostgreSQL's `numeric` compares it.
- `SortFieldSchema.Path` / `CursorKey.Path`, `PathDecl.Facet`, `PathDecl.Enum`.
- `MaxPathDepth`, `MaxPathMemberLen` (a member is 1 to 64 of `[A-Za-z0-9_-]`).

### Rules for a backend that reads the tree itself

Each one is the rule `filtersql`'s builders and `filtermem.Evaluate` apply ([grammar rules for a backend](../docs/queries.md#grammar-rules-for-a-backend)).

- `FilterOperator.IsNullTest`, `FilterOperator.IsGeo`.
- `TypeTakes`: whether a data type takes an operator (`OperatorsFor` without its copy).
- `ValidateGeoValue`, `FieldSchema.IsScalarArray`.
- `ElementOf`: a scalar array's element field.
- `RelatedShorthand`: a key comparison on a relation as the predicate it abbreviates.
- `FieldSchema.FacetConfig`, `CheckFacet`, `CheckFacetKeys`, `FacetValueType`.
- `Lookup.ValidateProjecting`, `Lookup.Projected`, `ResourceSchema.Computes`, `CursorKey.NumberPath`, `SearchSchema.TermError`.
- `ApplyPolicyConstraintsAnchored`: a policy merged at an instant already read, a zero one too.

### Reference semantics

- `EscapeLike`: a literal as a LIKE pattern; append `%` for a prefix.
- `PathValue`.
- The evaluator's are `filtermem`'s.

### Geo

- `GeoStorageType` (`GeoStorage*`): how a column holds a point: JSONB, PostGIS geometry or geography.
- `GeoPoint`, `GeoDistance`, `GeoBoundingBox`, `GeoPolygon`, `GeoFieldConfig`.

### Errors

- `Codes`: the codes of filter and list operations, each a `quarryerr.Code*`.

## Code map

| File | Responsibility |
|------|----------------|
| `parse.go` | `FilterParser`, `NewFilterParser`: the JSON grammar into a `FilterNode` tree; `NewParsedFilter`, `NewParsedFilterFor` |
| `values.go` | Operands normalized by the field's type and wire form, enum values checked, a pattern or substring held to `MaxPatternLength` characters (`checkPatternLength`) |
| `limits.go` | Depth, condition, relation and cost limits on a parsed tree |
| `sort.go` | `ParseSort`, `SortResult` |
| `clone.go` | `Clone` and `CloneSchemas`: deep copies of a schema graph, relation targets and elements included |
| `schema.go` | Operators, `ResourceSchema`, `FieldSchema`, sort schema types, `SQLResult`; `ColumnRef`, the stored column a field reads |
| `computed.go` | `ComputedColumn`, `ResourceSchema.ComputedSQL`: the computed columns' SQL each statement reads |
| `operators.go` | `OperatorsFor` and `TypeTakes` — the operator × type table; `FieldOperators`, `KeyOperators`, `CheckOperators`, `OperatorKeys` |
| `generate.go` | Schema generation from struct tags; default operators |
| `like.go` | `EscapeLike`, which forwards to the LIKE patterns of `internal/filterbase` |
| `path.go` | `JSONPath`, `PathValue` |
| `path_declare.go` | Path declaration: `paths` / `storage` tags, struct members, `PathDecl`, `WithPaths` |
| `page.go` | Resource `Cursor` and `PageInfo` wire types; `Total`, what the `include_total` parameter asks for |
| `keyset.go` | Keyset plan, cursors, `NewPage`, `Page[T]` (items, page info, `Relations`, `Truncated`, `Expanded`, `Facets`), `KeyValueOrder` |
| `group.go` / `aggregate.go` | A list's grouping and its parser, the groups it answers, and the aggregate functions a field takes |
| `facet.go` | Facet schema, `ValidateFacetTag`, the facet statement and result types, and for a backend counting in Go `FacetBuckets` (the buckets' order) |
| `relation_parse.go` | Relation predicates: target filters and key shorthand |
| `elements.go` | Element paths of JSON arrays and scalar arrays' elements |
| `membership.go` | Lookups |
| `search.go` | Search schema and modes; the search term's check (`CheckSearchQuery`) |
| `include.go` | What an include and an expansion give a page: `IncludeRows`, `SetInclude`, `SetExpanded` |
| `policy.go` | Policy constraints |
| `key_set.go` | Key constraints (`PolicyConstraint.Fields`): `KeySet`, `OpKeyIn` |
| `policy_compose.go` | `RepositoryScope`, `BuildBaseConstraints`, `ComposeConstraints`, `PolicyConstraints.Merge`: a repository read's tree |
| `policy_fields.go` | Policy field names: `ResourceSchema.PolicyField`, the generated `PolicyFields` index, `ErrAmbiguousPolicyField` and fields kept with their typing error |
| `queryparam.go` | Flat query parameters: `QueryParamParser` (`QueryParamAccept`, `QueryParamFieldsOnly`), `IsListParam`, `FlatParamFields`, `FlatParam` (the parameter of a field and operator), `CheckAcceptedParam` |
| `params.go` | `Param*` list request parameters; `ExpandFieldsParam` / `ExpandFieldsRelation`, an expanded relation's mask parameter `fields[relation]` |
| `geo.go` | Geo types, validation, tag parsing |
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

The conformance fixture's cases:

- The operator × type cases (`Run`).
- The membership cases with their lookup tables (`RunMembership`, `LookupTables`).
- The policy trees with their search (`RunPolicy`, `PolicyCases`, `SearchSchema`).
- The JSON path cases (`RunPaths`, `PathRecords`, `PathSchema`).
- The exact-decimal cases (`RunDecimals`).
- The scalar-array cases (`RunArrays`, `ArrayRecords`, `ArraySchema`, `ArrayFacets`).
- The stored-point geo cases (`RunGeo`, `GeoRecords`, `GeoSchema`).
- The numeric facet keys (`NumberKeyRecords`, `NumberKeyFacets`).
- A timestamp column written in several offsets (`TimestampRecords`, `TimestampSchema`, `TimestampFacets`, `TimestampOrders`, `TimestampFilters`).
- The quoted-integer cases (`RunQuoted`, `QuotedRecords`, `QuotedSchema`).
- The `$ilike` case cases (`RunFold`, `FoldRecords`, `FoldSchema`; `FoldUnicodeCases` on PostgreSQL under `pg_c_utf8`, on CockroachDB and in memory only).

## Build, run and test

From the repository root:

```bash
go test -tags=unit ./filter/...                         # parser, SQL builders, Evaluate, the conformance families in memory
go test -tags=integration ./filter/...                  # the same on SQLite; PostgreSQL and PostGIS with QUARRY_POSTGRES_DSN / QUARRY_POSTGIS_DSN
```

## Operations

filter parses requests; it builds no statement and runs none, so it holds no connection and has no health check, metrics or logs of its own. Its failures:

- A `*quarryerr.Error` is the request's fault, with its code ([error catalog](../docs/http-errors.md#error-codes)). A filter's estimated cost is checked against `MaxCost` before SQL is built (E2061). [Query costs](../docs/operations.md#query-costs-and-limits) explains the estimate.
- An E2073 whose message reads `text of N characters exceeds maximum M` is `MaxPatternLength`: a `$like`, `$ilike` or `$contains` operand (naming the field) or a search term (naming the search parameter) longer than the bound. Raise it with `core.WithMaxPatternLength` if legitimate clients need longer patterns. It is at most 12,500, the longest SQLite matches.
- `DecodeCursor` answers E2082 with one of two messages ([cursor generations](../docs/queries.md#lists-and-keyset-pagination)):
  - `unsupported cursor version` is a well-formed cursor of another generation, minted by another release during a rolling deploy or held by a client across one. The client starts again from the first page, and the server has nothing to fix.
  - `invalid cursor data` is a malformed or altered token.
- A sentinel error is the server's. Match them with `errors.Is`; none is the client's to fix. The SQL builders' sentinels are in [`filtersql`'s operations](filtersql/README.md#operations).
  - `ErrRelationUnresolvable`: a relation declared or wired so it cannot be evaluated: no target resource or target key field, a declaration that does not check, a policy-scoped relation without a target schema, or a relation predicate given to `filtermem.Evaluate`, which only SQL evaluates.
  - `ErrPolicyInvalid`: a policy constraint the schema cannot compile.
  - `ErrAmbiguousPolicyField`: a policy constraint whose field names more than one field.

## Security

- A request's field names are looked up in the schema and its values are normalized to the field's type. Neither reaches a statement as text.
- A `FieldSchema.Expr` and a computed column are trusted application SQL.
- A server policy (`ApplyPolicyConstraints`, `ComposeConstraints`) is ANDed with the request's filter, so a request narrows what the server admits and never widens it.
- A cursor is a position, not a permission: authorization and tenant scope apply to every page.

See [trust boundaries](../docs/operations.md#trust-boundaries).

## Dependencies

- *Imports*: `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/cursor`, `quarry/internal/jsondoc` (the document reader), `quarry/internal/filterbase` (LIKE patterns, quarry's own state on a field schema and a path, and the errors and value readings that name no grammar type), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in schema generation's errors), stdlib `uuid`
- *Imported by*: `quarry`, `quarry/filter/filtersql`, `quarry/filter/filtermem`, `quarry/filter/filtertest`, `quarry/exchange`, `quarry/quarryhttp`, `quarry/quarryopenapi`, `quarry/quarryplan`, the example server, and servers that compile lists themselves
- *Package boundary*: standalone Quarry module; it imports neither backend, which the layout test holds (`TestLayout_FilterBackendsStandOnTheGrammar`)

## References

[Package overview](../README.md) · [SQL builders](filtersql/README.md) · [Reference evaluator](filtermem/README.md) · [Integration recipes](../docs/integrations.md)
