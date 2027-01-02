# The list query builder

`filtersql.ListQuery` composes a list's SQL for an application that runs the statements itself: what `Build` returns, its options, how a page and its cursor are made, and how to page a statement the builder does not write. A list quarry runs needs none of it: `Resource.List` does the same work ([list and page rows](../guides/lists.md)).

## What ListQuery.Build returns

`NewListQuery(filterSchema, sortSchema, dialect)` returns a `*ListQuery` (or the [key](#the-primary-key-in-a-keyset) error), whose `Build(opts...)` returns a `*ListResult`:

| Field | Content |
|---|---|
| `Fragment` | `WHERE … ORDER BY … LIMIT n` to append to `SELECT … FROM <table>`, the schema's `Name`, which may join other tables or lock its rows |
| `From` | `FROM … ORDER BY … LIMIT n` to append to a SELECT list of the table's own columns. It answers as `Fragment` does, and on SQLite and PostgreSQL reads each row once |
| `Where`, `OrderBy`, `Args` | The parts, for custom composition: the page's predicate and order alone, on every dialect, so a statement composed from them reads more rows than the page where `Fragment` and `From` read segments. `Args` bind them all |
| `FetchLimit` / `Limit` | Rows to fetch (limit + 1) / the requested page size |
| `Cursor` | The keyset plan `NewPage` needs |
| `CountSQL`, `CountArgs` | `SELECT COUNT(*)` with the same WHERE (`ListWithTotal`); under `ListCountUpTo(n)`, `SELECT COUNT(*) FROM (SELECT 1 … LIMIT n) AS bounded` |
| `EstimateSQL`, `EstimateArgs` | `EXPLAIN (FORMAT JSON) SELECT 1` with the same WHERE and arguments, for `ListWithTotal(TotalEstimated)` on a dialect that estimates (`Dialect.EstimateRows`: PostgreSQL); scan with `ScanEstimate` |
| `Facets` | One `WITH quarry__base AS … UNION ALL` facet query (`ListFacets`); scan with `ScanFacetUnion` |
| `Sort` | The parsed sort |

Where no one index range holds the page in order, `Fragment` and `From` read it as segments that each are one, at most a page of rows from each:

- **Past a cursor**, in a sort of mixed directions or with a nullable key, on SQLite and PostgreSQL ([keyset and sort indexes](../operations/indexes.md#keyset-and-sort-indexes)).
- **On every page on CockroachDB**, in a sort by a nullable, float or decimal key ([sort indexes](cockroachdb.md#differences-from-postgresql)).

`From` names the segments' rows as the table, with the table's columns and no others. A SELECT list that reads a system column (`xmin`, `rowid`) or passes the whole row to a function appends `Fragment`.

## List query options

`ListOption`s for `ListQuery.Build`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `ListFilter(json)` | string | none | JSON filter, parsed with the query's config |
| `ListFilterAST(ast)` | `*FilterAST` | none | A parsed filter (e.g. from `QueryParamParser`) |
| `ListSort(param)` | string | schema default | `-price,name` |
| `ListSortResult(sr)` | `*SortResult` | none | A parsed sort |
| `ListCursor(c)` | string | none | Resume after a cursor |
| `ListReadBack(columns...)` | `...string` | none | The key columns the caller reads a row back by, so that a cursor too long for its row's sort values carries them short ([reading a row back](#reading-a-row-back)) |
| `ListLimit(n)` | int | `50` (`DefaultListLimit`) | Page size |
| `ListMaxLimit(n)` | int | `1000` (`MaxListLimit`) | Upper bound on `ListLimit` |
| `ListWithTotal(t)` | `Total` | `TotalNone` | `TotalExact` builds `CountSQL`; `TotalEstimated` builds `EstimateSQL` beside it where the dialect estimates. Another value is an error from `Build` |
| `ListMaxAggregatedRows(n)` | `int64` | 0, every row | The facet statement and the group statement each read at most n of the matched rows and one more. Past n, `ScanFacetUnion` and `GroupQuery.Scan` return E2061 and no counts. An n below 1 or of `math.MaxInt64` is an error from `Compose` |
| `ListCountUpTo(n)` | `int64` | 0, every row | `CountSQL` reads at most n of the matched rows (`ComposedList.CountUpTo`), so a population of n or more counts n, which `ComposedList.CountAtLeast` reports and `PageInfo.TotalCountAtLeast` carries. An n below 1, or no total, is an error from `Compose` |
| `ListFacets(fields...)` | `...string` | none | Build the facet query |
| `ListSearch(q)` | string | none | Search predicate in the schema's mode: substring, or stemmed full text when `SearchSchema.Language` is set (WHERE only, order unchanged); a query `CheckSearchQuery` refuses under the `ListQuery`'s filter config is the composition's error |
| `ListPolicy(pc)` | `*PolicyConstraints` | none | Server-side constraints ANDed with the filter; each names a [policy field](../guides/policies.md#policy-fields) |
| `ListNow(t)` | `time.Time` | one reading of the config's clock | The instant the `ListFilter` JSON, the policy and the related policies resolve relative tokens against: the request's |
| `ListRelationScope(s)` | `RelationScope` | none | How the filter, count and facets reach related rows ([relation scope](../guides/related-rows.md#relation-scope)) |
| `ListStartParam(n)` | int | `0` | Offset the main fragment after `n` earlier arguments; standalone count/facet statements keep independent numbering. Negative is an error from `Build` |

`ListCountUpTo(n)` needs a total: under `TotalEstimated` it bounds `CountSQL` alone, and `EstimateSQL` plans the whole population.

## Builder and parameter options

`SQLBuilderOption`s for `NewSQLBuilder`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithStartParam(n)` | int | `0` | First placeholder is `n+1` (e.g. after an UPDATE's SET arguments); negative is an error from `Build` |
| `WithTableAlias(name)` | string | the table's name | The name the statement reads the table by: `FROM "items" AS x` takes `"x"`. A filter that holds raw SQL or a computed column is an error from `Build` under one |
| `WithRelationScope(s)` | `RelationScope` | none | How the filter reaches related rows ([relation scope](../guides/related-rows.md#relation-scope)) |

Facet, include, and flat-query options:

| Option | Type | Default | Description |
|---|---|---|---|
| `WithFacetRelationScope(s)` | `RelationScope` | none | How relation facets reach related rows; a `RowTenant` is projected beside the owner's keys. Each relation facet joins its junction on its own relation's owner key (`RelationSchema.OwnerKey`), each distinct key projected once |
| `WithFacetFrom(from)` | string | the schema's table | The facets' base rows: an aliased table or a join whose columns the filter and the fields name. A relation facet still reads the owner's key as `Name.<pk>` |
| `WithIncludeRelationScope(s)` | `RelationScope` | none | How the include reads related rows; a `RowTenant` joins the owner's table, which `WithIncludeOwner` names |
| `WithIncludeOwner(owner)` | `*ResourceSchema` | none | The owner's schema, whose table a `RowTenant` reads |
| `WithPageOwners(page)` | `*PageRead` | none | Reads the related rows of a page's rows in its own statement, in place of owner keys given; PostgreSQL and CockroachDB alone |
| `WithMaxIncludePerRelation(n)` | int | `100` | Targets per owner, distinct keys capped in SQL. The cap must leave room for the truncation sentinel |
| `QueryParamAccept(names...)` | `...string` | none | Parameters the endpoint reads itself; left alone like the list parameters. `NewQueryParamParser` refuses a name that is a list parameter or a flat filter on a request field, suffix forms included (`filter.CheckAcceptedParam`): the parser would skip that filter |
| `QueryParamFieldsOnly()` | — | off | Read every parameter as a field filter, for values that hold nothing else: the list parameters (`Param*`) are not skipped, so a field named like one is filtered on, and any other name that is no filterable field is E2071 |
| `QueryParamConfig(cfg)` | `*core.ParserConfig` | `core.DefaultConfig()` | Limits and value configuration for flat filters |
| `ListQuery.WithFilterConfig(cfg)` | `*core.ParserConfig` | default parser config | Configure JSON filter parsing before using the builder |
| `ListQuery.WithSearchSchema(schema)` | `*SearchSchema` | nil | Supply searchable fields for `ListSearch`; `quarryplan.ListQuery` does this automatically |

A relation that declares a `tenant_col` fails the build unless a tenant is bound or an unscoped option is given — junction rows of other tenants never match.

A flat parameter that is neither a list parameter (`filter.Param*`), an accepted name nor a filterable field is E2071 on every entry point — `Table.ParseList` (`AcceptParams`), `Table.ParseRequestFilter` and `filter.NewQueryParamParser` (`QueryParamAccept`) — so a misspelt filter cannot return every row.

## The primary key in a keyset

A `quarry.Resource` declares its primary key once with `quarry.PrimaryKey` (default `id`): one column or several, unique together ([keys](../guides/keys.md)).

- Every list, including `quarryplan.ListQuery`, appends the key columns the sort does not order by, in key order and in the sort's primary direction (`filter.Keyset(sort, keys...)`), so a uniform-direction walk keeps the row-value seek.
- A hand-built filter schema declares `ResourceSchema.PrimaryKey` before constructing a `ListQuery`, naming typed columns of the sort schema, its `Fields` or its `SystemFields`.
- `NewListQuery` returns an error for a schema without one, for a key column that is listed twice, is no field, declares no type or is computed, and for a nil schema, since a keyset that does not end on unique typed columns skips or repeats rows.
- A cursor minted under another key fails `ValidateCursor` (E2082).
- `GenerateFilterSchema` declares no key: the resource does.
- The key is schema metadata, never a request option.

## Building a page

`NewPage(rows, res.Limit, res.Cursor, value)` truncates the fetched rows, restores presentation order after a backward seek, sets `has_next_page` / `has_prev_page`, and mints `start_cursor` / `end_cursor` (only toward pages that exist): a flag is set exactly when its cursor is.

- An empty page, whether the query returned nil rows or none, has `items` `[]`, never `null`, and sets neither flag, even after a seek. A cursor replayed after the rows on its side were deleted, or under another filter, has no row to mint a cursor from, so the client starts again from the first page.
- A limit below 1 is an error, whatever the rows.
- `value(row, column)` resolves a key column; `CursorValueByTag(row, "db", column)` does it by struct tag.
- A key of a scalar type reads the value as its column's stored value (`corevalue.StoredScalar`), whatever Go value the driver scanned: a DATE that pgx scans into a `time.Time` mints its date, a numeric's text its number, SQLite's 0 or 1 a boolean. So the next request accepts every cursor a page mints.

## Sort keys and cursor versions

The keys:

- Keys are the sort fields plus the primary key declared on the resource; NULL sorts greatest (`NULLS LAST` ascending, `NULLS FIRST` descending) and seeks are NULL-aware.
- A sort key is nullable when its field's type holds NULL (`core.IsNullableType`): a pointer, slice, map or interface, or a type whose zero value scans NULL and writes it back, such as `sql.NullInt64`, `sql.NullTime`, `sql.Null[T]`, `uuid.NullUUID` or `decimal.NullDecimal`.
- A UUID or decimal type is not, though it is an `sql.Scanner`: it scans NULL as a value it writes (the nil UUID) or refuses it, so its keyset carries no NULL branches.
- Cursors carry a generation and are capped at 4 KiB; a token from another sort or generation fails with E2082.

A release reads cursors of its own generation only.

- A token of another generation is E2082 with the message `unsupported cursor version`, whatever it holds.
- A malformed one, including a token of this generation with a member the format does not define, is E2082 `invalid cursor data`.
- Any change to what a token carries, a member or the form of a member's value, comes with a new generation. So during a rolling deploy across two generations each replica answers the other release's cursors with `unsupported cursor version`, and the client starts again from the first page.

## Reading a row back

A cursor over 4 KiB is E2065, unless whoever runs the list can read a row by its key. `List` does; a backend that runs a `ComposedList` itself does it in three steps:

1. Compose the list with `ListReadBack` and the key's columns. `ComposedList.Plan` then mints a cursor whose long values are short (`filter.ShortValue`), and `Compose` takes one.
2. When `ComposedList.Cursor().Short()`, read the row of the token's key, under the scope the list is read in, and make its token with `CursorPlan.Token`.
3. Compile `ComposedList.Resume(token)`, with nil for a row that is not there. Compiling a list whose cursor is still short is E2082.

## Cursor validation

Schema-backed cursor keys validate type, numeric range, and nullability before SQL construction (E2082).

- Manually constructed schemas need `CursorKey.NumberKind` / `SortFieldSchema.NumberKind` for numeric bounds.
- A `ListQuery`'s key is always typed; a keyset composed by hand (`Keyset`, `ValidateCursor`) with a key that declares no type validates canonical non-null scalars only.
- A decimal key carries its canonical text and orders by value on every backend ([decimals](value-types.md#decimals)).
- Other pointer-receiver `driver.Valuer` / text-marshaler scalar keys can supply canonical values, but the package cannot infer a custom database scalar's ordering from its Go encoding. Declare such a column with the scalar it holds (`storage:"scalar:decimal"`), or choose keys with a known consistent SQL/Go representation.

Cursors carry sort metadata, not authorization: reapply server policy on every page.

## Paging your own statements

A statement the list builder does not write, such as a search ordered by a computed rank, pages the same way from its own keys. Each `filter.CursorKey` names the key, what it orders by (`Column` of `Table`, which the dialect quotes, a computed `Expr`, or a document member's `Path`), the result column a token reads it from (`Column`), its type and direction, and whether it can be NULL.

- `filtersql.OrderByKeys(dialect, keys, reverse)` renders the `ORDER BY`.
- `filtersql.SeekPredicate(dialect, keys, token, bind)` checks the token against the keys (`ValidateCursor`, E2082 for a token minted under other keys), normalizes its values and renders the rows strictly after it, binding every value through `bind`.
- `CursorPlan{Keys: keys}.Token` mints the next token from a page's last row.
- `filter.EncodeCursor` turns a token into the opaque cursor a client sends back, and `filter.DecodeCursor` reads that cursor into the token `SeekPredicate` takes.

Keys may mix directions; NULL placement and seeks follow the rules above.
