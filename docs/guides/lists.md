# List and page rows

A list endpoint declares its resource once, on the application's provider — `quarry.New[T](provider, table, PrimaryKey, TenantColumn, DeletedColumn, PageSize, AcceptParams, ParserOptions)` — and serves each request in two calls, `ParseList` and `List`, which runs the next two steps on the provider:

1. `ParseList(url.Values)` reads every `filter.Param*` parameter into a `*ListRequest`:
   - The JSON filter ANDed with the flat field parameters and bounded as one expression.
   - Sort and cursor.
   - `offset` (on a resource that offers [offset paging](#offset-paging)).
   - Page size (missing: the default; above the maximum: clamped; `0`: no rows, for the facets, the groups or the total alone, [totals](#totals); malformed or negative: E2067).
   - `include_total` (`exact` or `estimated`, [totals](#totals); anything else is E2067, `true` included, and so is `exact` on a resource that answers estimated totals alone).
   - `include_deleted` (a boolean; anything else is E2067, as is `true` on a resource that keeps no deleted rows, which its schema document's `list.deleted_rows` states).
   - Search (`search`, or the parameter the resource advertises with `core.WithSearchParam`, [given once](../reference/http-requests.md#search-parameter); E2067 on a resource without search fields).
   - Facets (unknown or not facetable: E2071).
   - [Groups and aggregates](groups-and-aggregates.md) (`group_by`, `aggregate`, `group_sort`, `group_limit`).
   - Includes (unknown: E2071; not an includable relation: E2083).
   - Expansions and their masks `fields[relation]` ([expand related rows](related-rows.md#expand-related-rows)). Unknown, a second hop or a mask name that is no field of the target: E2071. Not an expandable relation, or more than `filtersql.MaxIncludes` relations included and expanded: E2083. A mask of a relation not expanded, or a page too large for the expansions' share of `MaxExpandRows`: E2067.
   - The [field mask](response-fields.md#field-mask) (a name that is no field of the response: E2071).
   - A parameter that is none of these, not a filterable field and not accepted with `AcceptParams` is E2071, so a misspelt filter cannot return an unfiltered list.
2. `List(ctx, req, quarry.Scope{Tenant, Governance, Policy, IncludeDeleted})` compiles it under the server's decisions (`quarryplan.List(res.Table(), req, scope)`, which returns the plan without running it), in the provider's dialect.
   - It compiles only a request the same resource parsed. A `ListRequest` holds its fields behind methods (`Filter()`, `Sort()`, `PageSize()`, `Fields()` and the rest) and the schema that parsed it, and another resource's request, a `WithPaths` view's or its base's included, is `quarry.ErrForeign`.
   - It applies the tenant floor (or governance in its place), soft-delete masking unless `IncludeDeleted`, and the policy, ANDed with the request.
   - It applies the key as the final keyset column; the count, the estimate and the facets when asked; [computed columns](response-fields.md#computed-columns) as the provider's dialect's expressions.
   - A tenant-scoped resource without `Scope.Tenant` or `Scope.Governance` is `ErrTenantRequired`; a governed list holds each row's relations to the row's own tenant instead ([Governed lists](relations.md#governed-lists)).
   - `Scope.Tenant` is the tenant key's text, normalized once and bound as one value at every tenant column the resource reaches, its relations' at any depth included ([Tenant key](relations.md#tenant-key)). It is a string, a UUID's canonical text, or an integer from its decimal digits with an optional minus sign (`"44"`), range-checked against every integer column's Go kind.
   - Text one of those columns cannot hold is `ErrTenantInvalid`, the server's mistake rather than the request's.
3. `List` then runs `Page`, `Count` and `Facets` together, builds the page from the rows (`quarryplan.Page(res, rows, plan)`), and runs the include statements for the page's keys (`quarryplan.IncludeQueries(res.Table(), plan, keys)`), tenant-scoped as the list was, each read with its `Scan` into `Page.Relations` (and `Page.Truncated` for owners cut at the cap).
   - An expansion reads its relation's include and then the target's rows those keys name, into `Page.Expanded` ([expand related rows](related-rows.md#expand-related-rows)); `quarryplan.List` refuses a request that expands, since its plan holds no statement for the rows.
   - On a SQL provider each of those statements reads the database as it finds it; `List(ctx, req, scope, quarry.OneSnapshot())` reads them all from one snapshot, so the total, facets and includes describe the state the page was read from ([Providers](integrate.md#providers)).
   - A list composed into the application's own SQL builds its page with `quarryplan.Page` (or `quarryplan.PagePointers`) the same way.

Off HTTP — an RPC, a message, a saved view — build a `ListInput` (the JSON filter, `FieldFilters` keyed `field` or `field_<op>`, sort, cursor, offset, page size, flags and name lists) and call `ParseListInput`. `ParseList` is that call behind a query-string adapter, with the same limits and codes; a `ListInput` page size of zero is the default and a negative one E2067.

An endpoint with page sizes of its own gives them where it reads the request, in every form of it:

- `ParseList(query, quarry.PageBounds(25, 100))`, and the same option to `ParseListInput`, `ParseListBody`, `ParseListRequest` and `ParseListPost`.
- `exchange.WithListOptions(quarry.PageBounds(25, 100))` gives it to every list a resource's routes serve.

In `PageBounds(def, max)`:

- `def` is the page of a request that names no size. It replaces the default of the resource's `PageSize`, smaller or larger, since a client may ask for any page up to the maximum anyway.
- `max` only lowers the resource's maximum, a size above the lower of the two is clamped to it, and `def` is held to it too.
- Of several `PageBounds` the least `def` and the least `max` hold, in any order.
- Lists the server reads for itself keep the resource's sizes, and so does the schema document, which describes the resource rather than one endpoint.
- Bounds that are no bounds (a default that is not positive, or above the maximum) fail the parse with a plain error, the server's.

The `*quarryplan.ListPlan` holds:

- `Page`, the full `SELECT` of the resource's `Columns`.
- `Fragment`, its `WHERE … ORDER BY … LIMIT` alone, for a caller's own projection, bound with `Page`'s `Args`. A value the table holds in no column is usually better declared with `quarry.ReadExpr`, which `Page` then selects.
- `Count`, `Estimate` and `EstimateThreshold` ([totals](#totals)).
- `Facets`, `Include` and `Keyset`.

## Offset paging

A list pages by keyset. A resource may offer offset paging beside it, for a screen that jumps to a position:

```go
orders, err := quarry.New[Order](provider, "orders",
	quarry.PrimaryKey("id"), quarry.TenantColumn("tenant_id"), quarry.OffsetPaging(0))
```

```
GET /orders?sort=-placed_at&offset=100&page_size=25
```

- **Per resource, off by default.** `quarry.OffsetPaging(maxOffset)` turns it on for every list the resource's parsers read. `0` takes `quarry.DefaultMaxOffset`, 10,000; `New` refuses a negative bound and one above `math.MaxInt32`. The bound is what a list costs at worst, so it is the resource's, stated in its schema document, rather than one endpoint's.
- **`offset` is the rows skipped**, in the sort's order; `0` is the same as none. There is no `page` parameter: page n is `offset=(n-1)*page_size`, and a server-side page number would have to be defined against a `page_size` it may clamp.
- **Refusals.** Each is E2067 on `offset`: a resource that does not offer it, a value that is negative or no integer, one above the bound (the problem's `limit` detail carries it), one beside a `cursor`, and one beside `page_size=0`.
- **`page_info` is unchanged.** A page past the first row has `has_prev_page` and `start_cursor`, and `end_cursor` when rows follow, so a client jumps once and goes on by cursor. A page whose offset is past the last row is empty and reports neither direction.
- **No total is required.** A pager that shows a page count asks `include_total` for one; under [`TotalsUpTo`](#totals) it may be "at least".
- **Cost.** The database reads and discards the rows an offset skips, so a page at offset n reads about n rows more than the first, up to the bound. `MaxCost` does not price it.
- **Not a walk.** Rows inserted or deleted between two requests shift what an offset names, so a client that must see every row once follows cursors. `Query.All`, `quarryclient.PagesInto` and the TypeScript `listAll` send an offset with the first request only.
- **The name.** A resource that offers it cannot also filter by a flat parameter named `offset`, and `New` refuses a field, search parameter or `AcceptParams` name that would take it. Every other resource treats `offset` as any other name.

A list body carries it as `"offset": 100`, `ListInput` and `client.ListParams` as `Offset`, a `Query[T]` as `Offset(n)` and the TypeScript client as `offset`. The schema document's `list.max_offset` states the bound and is absent without the option; the OpenAPI document has the parameter only where it is offered.

## Totals

`include_total` asks for the size of the population the list matches: its filter, policy, search and tenant, without its cursor, which `page_info.total_count` carries.

- **`exact`** counts it: `SELECT COUNT(*)` over the same `WHERE`, which on a large table reads every matching row.
- **`estimated`** asks PostgreSQL's planner instead: `EXPLAIN (FORMAT JSON) SELECT 1 FROM <table> WHERE <the count's WHERE>` with the count's bound values, read from the top plan node's `Plan Rows` (`filtersql.ScanEstimate`).
  - It plans the rows behind the count rather than the count, whose top node is its aggregate, estimated at one row.
  - An estimate at or above the resource's threshold is the total, and the page says so with `page_info.total_count_estimated: true`.
  - Below it the provider counts, in the next round trip, and the member is left out: a small population is where the planner errs most against the truth and where a count costs least.
  - Every other provider counts an estimated total exactly and leaves the member out: SQLite's plan holds no row estimate, and CockroachDB's `EXPLAIN` has no JSON form and its text carries no format promise.

The threshold is `quarry.EstimateThreshold(n)` on the resource, `quarry.DefaultEstimateThreshold` (10,000) by default; 0 answers every estimated total with the estimate, and a negative one is refused by `New`. `List(ctx, req, scope, quarry.ExactBelow(n))` overrides it for one list, a choice the server makes and no request can.

- An estimate is only as good as the table's statistics: [estimated totals](../reference/postgresql.md#estimated-totals) covers `ANALYZE` and what a stale estimate looks like.
- Under `OneSnapshot` the estimate and the count below the threshold run in the list's snapshot, as the count does.
- The stage observer reports the estimate as `observe.StageEstimate` (`estimate`), and `quarryplan.ListPlan.Describe` describes it, and the count after it, whether the count runs or not.
- Facets are always counted.

Two resource options govern the totals a request may ask for.

`quarry.TotalsUpTo(n)` bounds the count behind every total at n rows, n at least 1: an exact total, and the count an estimated total runs in the estimate's place, below the threshold on PostgreSQL and always on SQLite and CockroachDB, which do not estimate.

- The count is `SELECT COUNT(*) FROM (SELECT 1 FROM <table> WHERE … LIMIT n) AS bounded`, so a population of n rows or more counts n, and the page flags that total `page_info.total_count_at_least`: the list matches n rows or more.
- A population of exactly n counts n flagged too, since the bounded read cannot tell it from a larger one.
- An estimate at or above the threshold is the planner's and unbounded, and never flagged.

`quarry.EstimatedTotalsOnly()` refuses `include_total=exact` with E2067 on `include_total`, from a query string, a list body and a `ListInput` alike, and answers `estimated` as without it. On SQLite and CockroachDB an estimated total is a count, so it costs what an exact one does unless `TotalsUpTo` bounds it too.

Both hold every request the resource's parsers read: a list, a list for its total alone (`page_size=0`), `Count` of a parsed request, and `Query.Count`, which `EstimatedTotalsOnly` refuses.

- `Count` of a nil request counts every row, and `Count`'s `UpTo` replaces the bound for one count: those are the server's own counts, which no request asks for.
- The schema document's `list` section states both: `totals`, the `include_total` values a request may give, and `totals_up_to`, the bound, absent when a count reads every row.
- The OpenAPI document's `include_total` enum is `totals`, and its description states the bound ([quarryopenapi](../../quarryopenapi/README.md)).

Without either option every total a request asks for is answered and counts every matching row.

**What totals and facets cost.** `MaxCost` ([query costs](../operations/limits.md)) prices a filter's conditions alone. Neither a total nor a facet counts against it, and a list for no rows (`page_size=0`) asks for them without reading a page.

- An exact total reads every row the filter, policy, search and tenant match, unless `TotalsUpTo` bounds it.
- A facets request reads the same population once, into the facet statement's `quarry__base`, and then aggregates every row of it once per facet:
  - A terms facet groups the rows' values and orders the groups by count.
  - A list facet groups each row's elements.
  - A range facet buckets each row's number.
  - A relation facet joins each row to its junction pairs.
- A terms facet's limit (`terms:20`) bounds the buckets it returns, not the rows it reads.
- A request naming k facets, at most the resource's facetable fields since repeats are dropped, over a population of N rows reads N rows and aggregates N rows k times, more for list and relation facets, and no option bounds N.

Serve facets (`quarry.OperationFacets`) on a resource whose filtered population the database can afford to read, and index the filters that narrow it.

## Non-finite numbers

A float or decimal column may hold values no request carries:

- PostgreSQL's `float8` stores `NaN`, `Infinity` and `-Infinity`, and so does its `numeric` from PostgreSQL 14.
- SQLite stores a float's infinities, turns a NaN it is given into NULL, and has no decimal NaN or infinity at all.

They order as the database orders them, ascending: `-Infinity`, the finite values, `Infinity`, then on PostgreSQL `NaN`, every NaN equal, before NULL.

- On CockroachDB they order likewise, though it orders NaN first itself: quarry orders by `(x = 'NaN', x)` there, and ranges and seeks hold NaN above every number ([differences](../reference/cockroachdb.md#differences-from-postgresql)).
- On SQLite a float's NaN row is a NULL row.

A page may end on any of them: the cursor carries a float as it is and a decimal as the text `numeric` writes it (`NaN`, `Infinity`, `-Infinity`), and the next page, forwards or backwards, seeks from it in that order.

- On SQLite a float's NaN boundary, which only a database that stores NaN mints, seeks as a NULL one, and so does a decimal's NaN or infinity.
- A decimal column there holds a number literal, `parse_decimal` reads that text, which only a table written outside quarry holds, as NULL, and the rows page as the NULL rows the statement orders them as.

Filters compare them alike: `score > 5` holds for `Infinity` on both databases and for `NaN` on PostgreSQL.

- `filtermem.Evaluate` reads a row's NaN and infinities as PostgreSQL compares them (`corevalue.NormalizeStored`, `corevalue.CompareCanonical`) — so over a SQLite decimal column holding that text it answers as PostgreSQL would, where SQLite reads NULL.
- A terms facet keys none of them (`corevalue.NonFinite`), and a filter value, set member, patch value or key holding one is still refused.

## Cursor validation

Schema-backed cursor keys validate type, numeric range, and nullability before SQL construction (E2082).

- Manually constructed schemas need `CursorKey.NumberKind` / `SortFieldSchema.NumberKind` for numeric bounds.
- A `ListQuery`'s key is always typed; a keyset composed by hand (`Keyset`, `ValidateCursor`) with a key that declares no type validates canonical non-null scalars only.
- A decimal key carries its canonical text and orders by value on every backend ([decimals](../reference/value-types.md#decimals)).
- Other pointer-receiver `driver.Valuer` / text-marshaler scalar keys can supply canonical values, but the package cannot infer a custom database scalar's ordering from its Go encoding. Declare such a column with the scalar it holds (`storage:"scalar:decimal"`), or choose keys with a known consistent SQL/Go representation.

Cursors carry sort metadata, not authorization: reapply server policy on every page.

[HTTP parameters](../reference/http-requests.md) · [Patching JSON documents](patches.md#json-documents) · [Relations](relations.md)

## Configuration

A `quarry.Resource` declares its primary key once with `quarry.PrimaryKey` (default `id`): one column or several, unique together ([keys](keys.md)).

- Every list, including `quarryplan.ListQuery`, appends the key columns the sort does not name, in key order and in the sort's primary direction (`filter.Keyset(sort, keys...)`), so a uniform-direction walk keeps the row-value seek.
- A hand-built filter schema declares `ResourceSchema.PrimaryKey` before constructing a `ListQuery`, naming typed columns of the sort schema, its `Fields` or its `SystemFields`.
- `NewListQuery` returns an error for a schema without one, for a key column that is listed twice, is no field, declares no type or is computed, and for a nil schema, since a keyset that does not end on unique typed columns skips or repeats rows.
- A cursor minted under another key fails `ValidateCursor` (E2082).
- `GenerateFilterSchema` declares no key: the resource does.
- The key is schema metadata, never a request option.

`ListOption`s for `ListQuery.Build`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `ListFilter(json)` | string | none | JSON filter, parsed with the query's config |
| `ListFilterAST(ast)` | `*FilterAST` | none | A parsed filter (e.g. from `QueryParamParser`) |
| `ListSort(param)` | string | schema default | `-price,name` |
| `ListSortResult(sr)` | `*SortResult` | none | A parsed sort |
| `ListCursor(c)` | string | none | Resume after a cursor |
| `ListLimit(n)` | int | `50` (`DefaultListLimit`) | Page size |
| `ListMaxLimit(n)` | int | `1000` (`MaxListLimit`) | Upper bound on `ListLimit` |
| `ListWithTotal(t)` | `Total` | `TotalNone` | `TotalExact` builds `CountSQL`; `TotalEstimated` builds `EstimateSQL` beside it where the dialect estimates. Another value is an error from `Build` |
| `ListCountUpTo(n)` | `int64` | 0, every row | `CountSQL` reads at most n of the matched rows (`ComposedList.CountUpTo`), so a population of n or more counts n, which `ComposedList.CountAtLeast` reports and `PageInfo.TotalCountAtLeast` carries. An n below 1, or no total, is an error from `Compose` |
| `ListFacets(fields...)` | `...string` | none | Build the facet query |
| `ListSearch(q)` | string | none | Search predicate in the schema's mode: substring, or stemmed full text when `SearchSchema.Language` is set (WHERE only, order unchanged); a query `CheckSearchQuery` refuses under the `ListQuery`'s filter config is the composition's error |
| `ListPolicy(pc)` | `*PolicyConstraints` | none | Server-side constraints ANDed with the filter; each names a [policy field](policies.md#policy-fields) |
| `ListNow(t)` | `time.Time` | one reading of the config's clock | The instant the `ListFilter` JSON, the policy and the related policies resolve relative tokens against: the request's |
| `ListRelationScope(s)` | `RelationScope` | none | How the filter, count and facets reach related rows ([relation scope](related-rows.md#relation-scope)) |
| `ListStartParam(n)` | int | `0` | Offset the main fragment after `n` earlier arguments; standalone count/facet statements keep independent numbering. Negative is an error from `Build` |

`ListCountUpTo(n)` needs a total: under `TotalEstimated` it bounds `CountSQL` alone, and `EstimateSQL` plans the whole population.
