# List and page rows

How a list endpoint reads a request and answers a page: parsing the parameters, running the list under the server's scope, page sizes, offset paging, totals, and how non-finite numbers order. The SQL builder behind it is [the list query builder](../reference/list-query.md).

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

Off HTTP — an RPC, a message, a saved view — build a `ListInput` (the filter, `FieldFilters` keyed `field` or `field_<op>`, sort, cursor, offset, page size, flags and name lists) and call `ParseListInput`. `ParseList` is that call behind a query-string adapter, with the same limits and codes; a `ListInput` page size of zero is the default and a negative one E2067.

A `ListInput` takes its filter in any of these forms, and ANDs those it is given:

- `Filter`, a document in the JSON grammar.
- `FilterMap`, the same document as a map, for code that holds values: `map[string]any{"status": "active", "id": map[string]any{"$in": ids}}`, where `ids` is a slice of any type the field takes.
- `ParsedFilter`, a filter the resource parsed (`ParseFilter`, `ListRequest.Filter`). It was held to the limits of the call that parsed it, and is held to no others here.
- `FieldFilters`, flat filters as text.

## The server's own lists

A list the server builds for itself goes through `ParseServerList` with the same `ListInput`, or through a [typed query](typed-queries.md). Its filter is the server's code, so it is trusted as a policy is:

```go
req, err := devices.Table().ParseServerList(quarry.ListInput{
	FilterMap: map[string]any{"id": map[string]any{"$in": ids}}, // any number of them
	PageSize:  500,
})
// …
page, err := devices.List(ctx, req, scope)
```

It is not held to these [parser limits](../reference/parser-options.md#parser-limits), so a resource needs none of them raised for the server's reads:

- `WithMaxArraySize`, the values in a set.
- `WithMaxConditions` and `WithMaxCost`, the conditions and what they cost, a grouping's among them.
- `WithMaxInputSize`, the filter's bytes.

It is held to everything else a request is:

- The schema: a field, operator, value type, sort, include or expansion it does not take is refused with the same code.
- `WithMaxDepth` and `WithMaxPatternLength`.
- The page: a `PageSize` above the resource's maximum is clamped to it, so check `PageInfo.HasNextPage`, walk the pages with a typed query's `All`, or read rows by their keys with [`GetMany`](gets.md#gets), which takes any number.
- The caps on included and expanded rows, on groups, and on the rows facets and groups aggregate (`quarry.MaxAggregatedRows`).

Never pass on a filter a client sent: `ParseListInput` is the call for one. `ParseList`, `ParseListBody` and `ParseListRequest` keep every limit, and nothing in a query or a body selects the server's form.

## Endpoint page sizes

An endpoint with page sizes of its own gives them where it reads the request, in every form of it:

- `ParseList(query, quarry.PageBounds(25, 100))`, and the same option to `ParseListInput`, `ParseListBody` and `ParseListRequest`.
- `exchange.WithListOptions(quarry.PageBounds(25, 100))` gives it to every list a resource's routes serve.

In `PageBounds(def, max)`:

- `def` is the page of a request that names no size. It replaces the default of the resource's `PageSize`, smaller or larger, since a client may ask for any page up to the maximum anyway.
- `max` only lowers the resource's maximum, a size above the lower of the two is clamped to it, and `def` is held to it too.
- Of several `PageBounds` the least `def` and the least `max` hold, in any order.
- Lists the server reads for itself keep the resource's sizes, and so does the schema document, which describes the resource rather than one endpoint.
- Bounds that are no bounds (a default that is not positive, or above the maximum) fail the parse with a plain error, the server's.

## What a list plan holds

The `*quarryplan.ListPlan` holds:

- `Page`, the full `SELECT` of the resource's `Columns`.
- `Fragment`, the `WHERE … ORDER BY … LIMIT` that selects the same rows, for a caller's own projection of the table, bound with `Page`'s `Args`. A value the table holds in no column is usually better declared with `quarry.ReadExpr`, which `Page` then selects.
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
- **Cost.** The database reads and discards the rows an offset skips, so a page at offset n reads about n rows more than the first, up to the bound. `MaxCost` does not price it. Each offset is also [a statement of its own to prepare](../reference/postgresql.md#choosing-an-execution-mode), as each page size is.
- **Not a walk.** Rows inserted or deleted between two requests shift what an offset names, so a client that must see every row once follows cursors. `Query.All`, `quarryclient.PagesInto` and the TypeScript `listAll` send an offset with the first request only.
- **The name.** A resource that offers it cannot also filter by a flat parameter named `offset`, and `New` refuses a field, search parameter or `AcceptParams` name that would take it. Every other resource treats `offset` as any other name.

A list body carries it as `"offset": 100`, `ListInput` and `client.ListParams` as `Offset`, a `Query[T]` as `Offset(n)` and the TypeScript client as `offset`. The schema document's `list.max_offset` states the bound and is absent without the option; the OpenAPI document has the parameter only where it is offered.

## Totals

`include_total` asks for the size of the population the list matches: its filter, policy, search and tenant, without its cursor, which `page_info.total_count` carries.

- **`exact`** counts it over the same `WHERE`, up to [the resource's bound](#bounding-and-refusing-totals): 10,000 rows by default.
- **`estimated`** asks PostgreSQL's planner instead: `EXPLAIN (FORMAT JSON) SELECT 1 FROM <table> WHERE <the count's WHERE>` with the count's bound values, read from the top plan node's `Plan Rows` (`filtersql.ScanEstimate`).
  - It plans the rows behind the count rather than the count, whose top node is its aggregate, estimated at one row.
  - An estimate at or above the resource's threshold is the total, and the page says so with `page_info.total_count_estimated: true`.
  - Below it the provider counts, in the next round trip, and the member is left out: a small population is where the planner errs most against the truth and where a count costs least.
  - Every other provider counts an estimated total as an exact one and leaves the member out: SQLite's plan holds no row estimate, and CockroachDB's `EXPLAIN` has no JSON form and its text carries no format promise.

The threshold is `quarry.EstimateThreshold(n)` on the resource, `quarry.DefaultEstimateThreshold` (10,000) by default; 0 answers every estimated total with the estimate, and a negative one is refused by `New`. `List(ctx, req, scope, quarry.ExactBelow(n))` overrides it for one list, a choice the server makes and no request can.

- An estimate is only as good as the table's statistics: [estimated totals](../reference/postgresql.md#estimated-totals) covers `ANALYZE` and what a stale estimate looks like.
- Under `OneSnapshot` the estimate and the count below the threshold run in the list's snapshot, as the count does.
- The stage observer reports the estimate as `observe.StageEstimate` (`estimate`), and `quarryplan.ListPlan.Describe` describes it, and the count after it, whether the count runs or not.
- Facets are always counted, never estimated.

### Bounding and refusing totals

Three resource options govern the totals a request may ask for.

`quarry.TotalsUpTo(n)` bounds the count behind every total at n rows, n at least 1, and `quarry.DefaultTotalsUpTo` (10,000) without it: an exact total, and the count an estimated total runs in the estimate's place, below the threshold on PostgreSQL and always on SQLite and CockroachDB, which do not estimate.

- The count is `SELECT COUNT(*) FROM (SELECT 1 FROM <table> WHERE … LIMIT n) AS bounded`, so a population of n rows or more counts n, and the page flags that total `page_info.total_count_at_least`: the list matches n rows or more.
- A population of exactly n counts n flagged too, since the bounded read cannot tell it from a larger one.
- An estimate at or above the threshold is the planner's and unbounded, and never flagged.
- The default bound and the default threshold are the same number. A threshold raised above the bound has the populations between the two counted, and answered as the bound or more, so raise `TotalsUpTo` with it.

`quarry.TotalsUnbounded()` takes the bound away: every total counts every matching row, however many, so any client that may list may ask for a count of the largest population its scope reaches on every request.

`quarry.EstimatedTotalsOnly()` refuses `include_total=exact` with E2067 on `include_total`, from a query string, a list body and a `ListInput` alike, and answers `estimated` as without it. On SQLite and CockroachDB an estimated total is a count, so it costs what an exact one does.

They hold every request the resource's parsers read: a list, a list for its total alone (`page_size=0`), `Count` of a parsed request, and `Query.Count`, which `EstimatedTotalsOnly` refuses.

- `Count` of a nil request counts every row, and `Count`'s `UpTo` replaces the bound for one count, `UpTo(math.MaxInt64)` with none: those are the server's own counts, which no request asks for.
- The schema document's `list` section states them: `totals`, the `include_total` values a request may give, and `totals_up_to`, the bound, absent when a count reads every row.
- The OpenAPI document's `include_total` enum is `totals`, and its description states the bound ([quarryopenapi](../../quarryopenapi/README.md)).

### Cost of totals and facets

**What totals and facets cost.** `MaxCost` ([query costs](../operations/limits.md)) prices a filter's conditions alone. Neither a total nor a facet counts against it, and a list for no rows (`page_size=0`) asks for them without reading a page.

- A total's count reads at most the resource's bound of the rows the filter, policy, search and tenant match, and every one of them under `TotalsUnbounded`.
- A facets request reads the same population once, into the facet statement's `quarry__base`, and then aggregates every row of it once per facet:
  - A terms facet groups the rows' values and orders the groups by count.
  - A list facet groups each row's elements.
  - A range facet buckets each row's number.
  - A relation facet joins each row to its junction pairs.
- A terms facet's limit (`terms:20`) bounds the buckets it returns, not the rows it reads.
- A request naming k facets, at most the resource's facetable fields since repeats are dropped, over a population of N rows reads N rows and aggregates N rows k times, more for list and relation facets.
- A request's [groups](groups-and-aggregates.md) read the population once more.

**The bound on them.** `quarry.MaxAggregatedRows(n)` bounds the matched rows a list's facets, and its groups, aggregate: `quarry.DefaultMaxAggregatedRows` (100,000) without it.

- Each statement reads at most n matched rows and one more, whatever the population. A list that matches more is refused with E2061, whose `parameter` detail names `facets`, `group_by` or `aggregate` and whose `limit` detail is n. It is never answered with the counts of some of its rows.
- The client narrows its filter and asks again. A list without facets or groups is not held to it.
- It holds the server's own lists and typed queries, `Query.Facet` and `quarryplan`'s statements too: a server that aggregates a larger population declares a larger n.
- The schema document's `list.max_aggregated_rows` states n on a resource with a facetable, groupable or aggregatable field, and the OpenAPI document's `facets`, `group_by` and `aggregate` descriptions do.

Set n to a population the database can afford to aggregate on every request, and index the filters that narrow a list to it.

## Long sort values

A cursor holds the sort values of the row its page ends on, in at most 4 KiB. `List` and `ListPartial` page past a row whose values are longer, whatever its length: a text column, a decimal, or a document's member.

- **What the cursor carries.** The row's key whole, and of each value over 128 bytes its start and a digest.
- **What the next page reads.** The row, by its key and under the request's own scope, for the values the cursor left out: one more `get` in the [metrics](../operations/observability.md), for such a cursor alone.
- **A row deleted or changed in between.** The page starts where the value's start does. It passes over no row, and may repeat rows whose values share those 128 bytes. A decimal's start places nothing, so a walk that lost one starts again from the first page.
- **The key is what must fit.** A row whose key makes its cursor longer than 4 KiB is E2065, on any sort. A text key of up to 2,000 bytes fits beside three sort fields, the default most; hold a text key to that with `maxlen`.
- **Pages built outside `List`.** A `quarryplan.List` plan, and a page of [your own statement](../reference/list-query.md#paging-your-own-statements), read no row back: a sort value too long is E2065 there, and a cursor that carries one short is E2082. Sort those by a bounded field.

## Non-finite numbers

A float or decimal column may hold values no request carries:

- PostgreSQL's `float8` stores `NaN`, `Infinity` and `-Infinity`, and so does its `numeric`.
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
