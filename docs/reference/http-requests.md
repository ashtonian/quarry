# HTTP requests

Quarry's HTTP contract is one route table per resource and the schema routes. [`quarry/exchange`](../../exchange/README.md) builds them (`exchange.Routes`, `exchange.SchemaRoutes`) with no HTTP stack, and a binding serves them: [`quarry/quarryhttp`](../../quarryhttp/README.md) for `net/http`, or an application's own for another router.

- exchange decides each answer's status, contract header fields (`ETag`, `Location`, `Preference-Applied`, `Vary`, `Cache-Control`) and document.
- The binding owns the bytes, the encodings a client sends and accepts.

Where it is documented, called and served:

- [Routes](http-routes.md) lists every route and its answer.
- [Conditional requests](conditional-requests.md) lists the entity-tags and preconditions, and [preferences](conditional-requests.md#preferences) `Prefer`.
- The TypeScript SDK and `quarry/client` call these routes ([server contract](../../sdk/ts/README.md#server-contract)).
- The [example server](../../examples/server/) serves them, and `exchangetest` holds another binding to them ([`quarry/exchange/exchangetest`](../../exchange/exchangetest/README.md)).
- [`quarry/quarryopenapi`](../../quarryopenapi/README.md) describes the same tables as an OpenAPI 3.1 document, each status a route answers with the codes it may carry, for a client generated in a language quarry has no SDK for.

## List parameters

The list routes read the `filter.Param*` query parameters, the names the TypeScript SDK and `quarry/client` send, and `QueryParamParser` skips them. Every other parameter naming a filterable field is a flat filter (`status=active&price_gte=10`); `Table.ParseRequestFilter` ANDs those with the JSON `filter` parameter.

| Parameter | Constant | Meaning |
|---|---|---|
| `filter` | `ParamFilter` | JSON filter |
| `sort` | `ParamSort` | `-price,name` |
| `cursor` | `ParamCursor` | A `page_info` cursor |
| `offset` | `ParamOffset` | Rows to skip before the page, on a resource that offers [offset paging](../guides/lists.md#offset-paging), up to the schema document's `list.max_offset`; E2067 past it, beside `cursor`, and for any offset above 0 elsewhere |
| `page_size` | `ParamPageSize` | Items per page; `0` asks for no rows, only the facets or the total ([facets](#facets)) |
| `include_total` | `ParamIncludeTotal` | Populate `page_info.total_count`: `exact` counts, `estimated` takes PostgreSQL's estimate of a large population and flags it `page_info.total_count_estimated` ([totals](../guides/lists.md#totals)). A resource may refuse `exact` (E2067) and bound the count, flagging a total the bound stopped at `page_info.total_count_at_least`; the schema document states both (`list.totals`, `list.totals_up_to`) |
| `include_deleted` | `ParamIncludeDeleted` | Include soft-deleted rows |
| `search` | `ParamSearch` | Free-text search. A resource built with `core.WithSearchParam(p)` also reads it from `p`, the parameter its schema document advertises ([search parameter](#search-parameter)) |
| `facets` | `ParamFacets` | Facet fields. A list, on `GET` or over a `POST` body, answers their counts in the page's `facets` beside its items; with `page_size=0`, the counts alone ([facets](#facets)). The resource must declare `quarry.OperationFacets`. A list that matches more than `list.max_aggregated_rows` is E2061 |
| `group_by` | `ParamGroupBy` | Up to 3 fields, or buckets of fields, the matched rows are grouped by, answered in the page's `groups` ([groups and aggregates](../guides/groups-and-aggregates.md)). `list.max_aggregated_rows` holds them as it does facets |
| `aggregate` | `ParamAggregate` | `field:function` names computed over each group, or over every matched row without `group_by` |
| `group_sort` | `ParamGroupSort` | The groups' order: `count`, a term or an aggregate of the request, `-` for descending |
| `group_limit` | `ParamGroupLimit` | The most groups answered, up to the resource's `list.max_groups` |
| `fields` | `ParamFields` | Response field mask: the fields each item returns ([field mask](../guides/response-fields.md#field-mask)) |
| `include` | `ParamInclude` | Relation fields whose related IDs the page carries in `_relations` |
| `expand` | `ParamExpand` | Expandable relation fields whose related IDs the page carries in `_relations` and whose rows it carries in `_expanded` ([expand related rows](../guides/related-rows.md#expand-related-rows)) |
| `fields[<relation>]` | `ExpandFieldsParam(relation)` | The field mask of an expanded relation's rows: names of the target resource's response fields. The bracket names the list's relation, not a type as JSON:API's does; given beside `fields`, which masks the items |

Each list parameter is given once: a repeat is E2067 naming it, from `Table.ParseList` and `ParseRequestFilter` alike, where `q.Get` would otherwise read the first and drop the rest. `facets`, `group_by`, `aggregate`, `group_sort`, `fields`, `include`, `expand` and `fields[<relation>]` take their names comma-separated in one value. A flat field parameter may repeat: `status=a&status=b` is the set `{"status":{"$in":["a","b"]}}`.

A list parameter's name is the list parameter on every resource, one with a filterable field of that name included: `sort=name` sorts by `name` and never filters a field named `sort`.

- Such a field's equality travels in the JSON filter (`filter={"sort":"name"}`, or the `filter` member of a body) or as its set of one (`sort_in=name`).
- Its other flat forms carry a suffix and reach it as any field's do (`sort_ne=name`).
- The OpenAPI document lists no flat parameter for that equality, and `ListInput.FieldFilters`, which holds field filters alone, reads `sort` there as the field.

A binding decodes the query string with `exchange.ParseQuery`, never `url.URL.Query()`. The latter drops a pair that does not decode, an invalid percent-escape or a `;`, and keeps the rest, so `?category=%zz` would list every row and a filter that targets an update would reach rows the client did not name. `ParseQuery` refuses the whole query string as E2067; `quarryhttp` and `exchangetest.Router` read every request through it.

Lists answer with `filter.Page[T]`, each item narrowed to the request's [field mask](../guides/response-fields.md#field-mask) (the list route reads the masked columns alone, as `Resource.ListPartial` does):

`{"items": […], "page_info": {"has_next_page", "has_prev_page", "start_cursor", "end_cursor", "total_count", "total_count_estimated", "total_count_at_least"}, "_relations": {…}, "_truncated": {…}, "_expanded": {…}, "facets": {…}, "groups": {"items": […], "truncated"}}`

Its members:

- `items` is always an array: `[]` for a list that matches nothing, since `filter.NewPage` (and so `quarryplan.Page` and `Resource.List`) never leaves it `null`.
- `start_cursor`, `end_cursor` and `total_count` are present when set (`total_count` with `include_total`).
- `total_count_estimated` is present only as `true`, when the total is an estimate.
- `total_count_at_least` is present only as `true`, when the resource's `list.totals_up_to` stopped the count at `total_count`, so the list matches that many rows or more.
- `_relations` holds, per `include` or `expand` field, each owner's related IDs. It is present when the request asked for includes or expansions.
- `_truncated` holds, per `include` or `expand` field, the owners whose IDs were cut at the per-owner cap. It is present when one was.
- `_expanded` holds, per `expand` field, each related row once by its ID, under the relation's mask `fields[<relation>]`. It is present when one was found.
- `facets` holds, per facet field, its `{"key", "count"}` buckets. It is present when the request asked for facets and the server ran the list plan's facet statement (`Resource.List` does).
- `groups` holds each group's `{"key", "count", "values"}`. It is present when the request grouped or aggregated.

Errors answer `{"code", "message", "path", "index", "details"}` (`client.Error`; `path`, `index` and `details` only when set), or an RFC 9457 problem document ([below](../guides/error-handling.md#rfc-9457-problem-details)).

## Facets

Facet counts alone are a list for no rows: `GET {collection}?page_size=0&facets=category,brand`, or `"page_size": 0` in a [list body](#the-same-request-as-a-post-body). The answer is a page of no items and no cursors, with its `facets` (and its `total_count` under `include_total=exact` or `estimated`), counted over the whole match under the same filter, search, tenant floor, soft-delete masking and policy a page would be. No page is read.

What `page_size=0` takes and refuses:

- It takes `facets`, `group_by`, `aggregate`, `group_sort`, `group_limit`, `include_total`, the filters, `search` and `include_deleted`.
- `cursor`, `offset`, `sort`, `include`, `fields` and `expand` shape rows and are E2067 beside it. The error names the first in that order. A relation mask (`fields[<relation>]`) counts as `expand`.
- So is `page_size=0` asking for no facets, groups or total (on `page_size`).
- Both clients refuse these lists before sending, with the same code, message and parameter (Go `client.ListParams`, TypeScript `noRows`), and both are held to the server's verdict in [`testdata/no_rows_conformance.json`](../../testdata/no_rows_conformance.json).

Beside it:

- A total alone, `GET {collection}?page_size=0&include_total=exact`, is `Table.Count`'s: the list's count statement and no page ([counts and existence](../guides/gets.md#counts-and-existence)).
- A list that names `facets` from a resource that does not declare `quarry.OperationFacets` is E2067 "serves no facets".
- Because facets are a list, they have the list's body form, and a cache or proxy treats them as it treats any `GET`.
- On the server, `Table.ParseFacets` and `Table.Facets` count the same facets with no page to refuse, and `quarryplan.Facets` compiles the statement a page asking for the same facets carries.

## Search parameter

The search's query parameter is `search` unless the resource's generator options name another (`core.WithGeneratorOptions(core.WithSearchParam("q"))` in `quarry.ParserOptions`).

- The schema document advertises it as `search.param`, and `Table.ParseList`, `ParseFacets` and `ParseRequestFilter` read it as a list parameter, never a field filter.
- `search` stays an alias: the bundled clients (`quarry/client`, the TypeScript SDK) always send `search`, so they reach a resource whatever it advertises.
- The search is given once: `q` and `search` in one request, or either twice, is E2067 naming the parameter.
- A list body takes the search in the member `search` whatever the query parameter is, and the schema document states it as `search.member`. A `q` in a POST's query string is E2067, like any list parameter there, and the SDK's switch from `GET` to a body moves its `search` parameter to that member.

`New` refuses a search parameter a request already gives another meaning, naming both: another list parameter (`sort`), a parameter the endpoint reads itself (`AcceptParams`), or a flat filter on a field (`name`, `price_gte`, the key). `NewModel` refuses a relation and `WithPaths` a path whose flat filter the search parameter would be.

## The same request as a POST body

A filter document travels in the URL, and every proxy, CDN and load balancer in front of the server caps URL length, commonly at 8 or 16 KB, below what a filter may hold once an endpoint raises `MaxArraySize`. List routes accept the same request as one JSON document on `QUERY {collection}` or `POST {collection}/query` with the parameters above as members:

- `filter` as the filter document itself (an object).
- `page_size` as a number.
- The flags as booleans.
- `facets`, `include`, `expand`, `fields` and each `fields[<relation>]` (the member named as the parameter) as arrays of names.

Each element is one name, not split at commas as a query's value is: `{"expand":["a,b"]}` names a field `a,b`, which no field is (E2071). quarry's Go and TypeScript clients send an element listing names apart by commas split, so their transports carry the same names.

```json
{"filter": {"status": "active", "id": {"$in": ["…", "…"]}}, "sort": "-price,name", "page_size": 50, "include_total": "exact"}
```

`Table.ParseListBody` validates it as `ParseList` validates a query string, with the same limits and codes.

- An unknown member, or one of the wrong JSON type, is E2067. A body that is not JSON, one naming a member twice included, is 400 E2137, and one that is JSON but no object 422 E2086.
- The `filter` member is bounded by `MaxInputSize`, as the `filter` parameter is.
- The whole body is bounded by `MaxListBodySize` ([`core.WithMaxListBodySize`](parser-options.md)): by default `MaxInputSize` plus 16 KiB for the other members, or 1 MiB when `MaxInputSize` is unlimited. A body over it is 413 E2136, read no further. Its `filter` is bounded by `MaxInputSize`, as a URL's is: 422 E2063.
- Flat field filters don't apply to a body.
- A body that cannot be read to its end is a `*quarryerr.BodyReadError`, not a request error ([reading a patch request](../guides/patches.md#reading-a-patch-request)).
- `client.ListParams.Body` encodes the document from Go.
- An endpoint's own page sizes (`quarry.PageBounds`) hold on every transport ([list requests](../guides/lists.md)).

The query string on either body transport may carry only the parameters the endpoint reads itself (`AcceptParams`), so one request cannot carry two filters. Its body is `application/json`, or a binding codec's media type, which the binding carries to JSON text first.

- A framework that hands its handlers a request's parts calls `Table.ParseListRequest(query, contentType, body)`. `ParseListPost` remains available.
- A cursor from any list transport works on all three.
- `POST {collection}` still creates rows.
- `quarry/client` and the TypeScript SDK send every list and facets request as a `GET` until a client sets its URL bound (`MaxURLLength`, `maxURLLength`), past which the same request goes as a body: a `POST`, or a `QUERY` where the client's `ListBodyMethod` or `listBodyMethod` says so. A TypeScript call can also ask for one of the three ([large filters](../guides/typescript-queries.md#large-filters)).
- A batch's `id[]` keys stay in the URL: the batch routes have no body form for them.

## HTTP QUERY

`QUERY` is case-sensitive, safe and idempotent ([RFC 10008](https://www.rfc-editor.org/rfc/rfc10008.html)). Send one explicit `Content-Type` and no content coding. `Accept-Query` lists supported types on QUERY results and media refusals. Enable `quarryhttp.WithQueryDiscovery()` to advertise them on `OPTIONS {collection}`.

- A missing, repeated or unsupported type is 415 E2123.
- A body that does not parse in its media type is 400 E2137; one that parses as another shape than its request takes is 422 E2086.
- If no encoding that carries the page satisfies `Accept`, the response is 406 with no body. An encoding does not carry a page that holds a number it has no form for ([encodings](http-encodings.md)).

Replay the document with `If-None-Match` to revalidate. Quarry reapplies scope and policy, then tags the selected page using the collection path, tenant, response media type and encoded bytes. A match returns 304 with the same `ETag`, `Vary` and cache policy. A failed `If-Match` returns 412 E2094. The default `Cache-Control: private, no-cache` requires revalidation. Byte ranges are ignored. Use cursors for pagination.

A proxy, gateway, CDN or firewall on the way may refuse a method it does not know, or drop the body. quarry is tested behind none of them, so verify this on your deployment before selecting QUERY. quarry's clients report such a refusal, commonly a 405 or 501, as the call's error and do not send the list again as a `POST`: choose `POST` where QUERY does not get through.

A browser sends a QUERY to another origin only after a preflight `OPTIONS`, whatever its headers, and only when the answer's `Access-Control-Allow-Methods` names `QUERY`. The preflight carries no credentials, so answer it in application CORS middleware, before authentication, and expose the response headers the client reads. For example, for an allowed origin:

```http
Access-Control-Allow-Methods: GET, QUERY, POST
Access-Control-Allow-Headers: Authorization, Content-Type, If-None-Match
Access-Control-Expose-Headers: Accept-Query, ETag
```

[`cors_integration_test.go`](../../examples/server/cors_integration_test.go) holds such a middleware, and the example server behind it, to that exchange.

### Discovery

`quarryhttp.WithQueryDiscovery()` lets `Mount` register `OPTIONS` on QUERY collections unless the route table supplies it.

- `Allow` lists the mounted collection methods, including HEAD for GET. ServeMux also lists them on 405.
- `Accept-Query` on OPTIONS, QUERY results and QUERY media refusals lists JSON and the enabled codecs. A codec needs a concrete media type.
- Leave discovery off when the application handles OPTIONS, including catch-all preflights. If you enable it, handle browser preflights in middleware before routing and authentication. The binding sets no CORS policy.

## One row's URL

One row is `{collection}/{item}`, for its get, replace, patch, delete and restore: a path segment per key column, in the order of the schema document's `key`, each value escaped on its own, so a value holding `/` keeps it, as `%2F`, in its segment.

- A one-column key is one segment, `/api/products/p01`.
- The key `("w1", "a/b")` of a resource keyed `(warehouse_id, sku)` is `/api/stock/w1/a%2Fb`, routed as `/api/stock/{warehouse_id}/{sku}`.

The item routes read each segment, unescaped on its own, as its column's text (`Table.ParseKey`): an integer column's as decimal digits, a float's as a JSON number, a bool's as `strconv.ParseBool` reads it, and any other column's as its value's text.

- A router routes no path of another number of segments.
- A text its column cannot hold is `quarry.ErrNoSuchKey`, answered 404 E2101 as a row the scope does not reach is.
- A value that is empty, `.` or `..` has no URL, since URL parsing drops dot segments, escaped or not. So a client's create naming one is E2077 on its key member ([creates](../guides/creates.md#reading-a-create-body)).

Who builds the path:

- A created row's `Location` is its item URL, built the same way (`Table.KeyTexts`).
- A client builds the path with `client.ItemPath(key...)` in Go and `resource.patch(key, input)` in the TypeScript SDK, each writing a value as `ParseKey` reads it.

A batch's `id[]` holds one value per row, so the batch routes are served for a one-column key only. Each value is read with `ParseKey`, and one that names no row the scope reaches is a `failed` entry with E2101.

An application handler that passes a request's text straight to `quarry.ByIDs` gets the server's error, `quarry.ErrKeyInvalid`, when its column cannot hold it: read keys with `ParseKey` first.

## Body media types

A route reads a body in the media types its `Content-Type` may name:

- A create (`POST {collection}`), a replace (`PUT`) and a list query (`QUERY {collection}` or `POST {collection}/query`) read `application/json`.
- A patch (`PATCH`) reads `application/merge-patch+json` or `application/json` as a merge patch and `application/json-patch+json` as a JSON Patch ([reading a patch request](../guides/patches.md#reading-a-patch-request)).

A body in another type, or one whose request names none, is refused unread with 415 E2123 (RFC 9110 §15.5.16). `details.accept` lists the types the route reads, in the order it prefers them. The answer sends them as `Accept`, and as `Accept-Patch` to a `PATCH` (RFC 5789 §2.2), `Accept-Post` to a `POST` or `Accept-Query` to a `QUERY`:

```
POST /api/products  Content-Type: text/plain
415 Accept: application/json
    Accept-Post: application/json
    {"code":"E2123","message":"a create body is application/json","details":{"accept":["application/json"]}}
```

A binding that carries another encoding to JSON (`quarryhttp.WithCodec`) adds each type it reads as one of the route's to those fields, after the route's; `details.accept` keeps the route's JSON types. An empty body keeps the type its request names, so an empty `application/json` body is refused as JSON (400 E2137), not as a type the route does not read.

A handler of the application's own that calls `ParseCreateRequest`, `ParseReplaceRequest`, `ParsePatchRequest` or `ParseListPost` and answers with `exchange.Problem(err)` gets `Accept`. It sets the answer's `ResponseHeader.Accepted.Method` to the request's method to send `Accept-Patch` or `Accept-Post` too, as the routes do.

## Handler responsibilities

An application that writes its own list handler rather than serving `exchange.Routes` takes on what the list route does.

- `ParseRequestFilter(q)` ANDs the JSON `filter` with flat field parameters and applies limits to the combined filter. It does not parse every list option or execute a query.
- Your handler validates page size/booleans, selects policy from authenticated context, passes sort/search/cursor options, and executes the plan.
- `Table.ParseList` checks every `fields` name, but neither `fields` nor `include_deleted` takes effect by itself. The service drops the members the mask leaves out when it writes the rows ([field mask](../guides/response-fields.md#field-mask)), and grants deleted rows through `Scope.IncludeDeleted`. Neither is an authorization control.

A flat parameter naming no filterable field is E2071 unless it is a list parameter (`Param*`) or one the handler reads itself. Pass those names with `filter.QueryParamAccept(names...)` (to `ParseRequestFilter` or `filter.NewQueryParamParser`) or `quarry.AcceptParams` (to `Table.ParseList`).

Neither takes a name a list request already reads, a list parameter or a flat filter on a field: `New` and `NewQueryParamParser` refuse it with a plain error, the server's mistake rather than the client's. JSON filter fields are schema-checked as well.
