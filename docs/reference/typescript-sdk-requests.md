# TypeScript SDK requests and answers

What the [TypeScript SDK](../../sdk/ts/README.md) sends for each option of a call and what it reads back: resource paths, list options, expansion, search, groups, and the answers of a list and a patch. For whoever needs the exact behaviour of a call.

The request each method sends is the [server contract](../../sdk/ts/README.md#server-contract) table of the README.

## Resource paths and schema names

`client.resource<T>(path, { schema? })` is a collection at `{baseURL}/{path}`. Its schema document is `{baseURL}/{schemaPrefix}/schemas/{name}`, where `name` is the resource's registry name (Go: its table, the document's `resource`): `schema` when given, else the path's last segment.

Relation targets are fetched by registry name too, and the [schema cache](../guides/typescript-validation.md#the-schema-cache) is keyed by it, so `schemas()` followed by any handle's `schema()` sends nothing while the documents are fresh. A collection served under another name than its table, `/api/work-orders` over `work_orders`, is `client.resource("work-orders", { schema: "work_orders" })`.

A schema document for another resource than the one requested is `SchemaResourceError`. An empty path, and one a [`request` path](../guides/typescript-rows.md#call-a-servers-own-routes) may not be, throw `RangeError`.

## List options

`listAll` sends nothing until its first page is asked for.

Members a list leaves zero (an empty `sort`, `include`, `facets`, `groupBy`, `aggregate`, `groupSort`, `fields`, `expand` or `expandFields` mask, `pageSize: 0`) are not sent, so the server applies its defaults; a name list whose names join to nothing (`[""]`) is sent on neither transport.

A list for no rows (`noRows`) throws the server's refusal before sending, whatever `validateBeforeSend`, in two cases:

- Beside a member that shapes rows (`pageSize`, `cursor`, `sort`, `include`, `fields`, `expand` or `expandFields`, the first in that order).
- With none of `facets`, `groupBy`, `aggregate` and `includeTotal`.

The refusal is a `SchemaValidationError` of E2067 naming the parameter (`page_size` for one asking for nothing).

A GET joins a name list's elements by commas and the server splits them, so an element listing names apart by commas (`expand: ["a,b"]`) is those names: a POST body sends them split and `validateBeforeSend` checks them split, so both transports are the same request and the same verdict.

`fields` is the response field mask, the members each item carries; the schema document lists the names it may hold (`mask.fields`), and `validateBeforeSend` refuses any other with E2071, as the server does. A server that reads the list with `Resource.ListPartial` selects only the columns the mask and the page need.

## Expansion

`expand` names relations whose schema field is `expandable`: the page carries their keys in `_relations` and their rows, one hop away, in `_expanded`. `expandFields` is each expanded relation's own mask, sent as `fields[<relation>]`, names of the target resource's `mask.fields`; `validateBeforeSend` fetches the target's schema to check them, and refuses an unknown relation (E2071), one that is not expandable (E2083) and a mask of a relation the list does not expand (E2067).

The server caps the rows per item and per page, and the schema states both: each expandable field's `expand_limit` (the relation's `ExpandLimit`) and the document's `list` bounds (`default_page_size`, `max_page_size`, and `max_expand_rows`, shared evenly among a page's expansions).

Those page sizes are the resource's. An endpoint may set its own (`quarry.PageBounds`), which the document does not state, so `validateBeforeSend` does not judge the page size: a page too large to carry one row of each expansion per item is the server's to refuse, an `ApiError` of E2067 on `page_size`.

`v.expandPerItem(relation, expand, pageSize)` computes the most rows each item carries under the resource's page sizes (0 is the default, a larger one is clamped to the maximum); pass the rows of the page the endpoint reads for the server's answer there. It throws the refusal of `expand` in the server's order: a name of no field (E2071) or of no expandable relation (E2083), then a page too large (E2067).

More than three relations included and expanded together (E2083) is the server's to refuse, and it refuses them before a page too large.

A document whose `list` bounds no page, a page size or `max_expand_rows` that is not a positive integer or a default page size past the maximum, is refused with a `RangeError` as it is fetched and by `new SchemaValidator`.

## Search

`search` is matched in the resource's search mode, which its schema document states (`search.mode`, typed `SearchMode`):

- `"substring"`, a row one of whose searched fields holds the query as one string, each character compared lower-cased, so `CORDLESS` and `rill` find "cordless drill" and `drills` does not.
- `"language"`, stemmed words under the text search configuration `search.language`, every query word required in any order, so `drills` and `drill cordless` find "cordless drill" and `rill` does not.

The client sends the query as written and matches nothing itself.

## Groups and aggregates

`groupBy`, `aggregate`, `groupSort` and `groupLimit` ask for [groups and aggregates](../guides/groups-and-aggregates.md):

- `list({ groupBy: ["region", "sold_at:month"], aggregate: ["price:sum"], groupSort: ["-price:sum"], noRows: true })` answers `groups`, `{ items: [{ key, count, values? }], truncated }`, each key and value canonical text or `null`.
- A typed handle takes the names its declaration's `group` and `aggregate` list.
- `validateBeforeSend` refuses a field that is not groupable or aggregatable (E2071), a function it does not take, more aggregates than `list.max_aggregates`, and a `groupSort` or `groupLimit` no request could satisfy (E2067).

## A list's answer

A list page is `{ items, page_info: { has_next_page, has_prev_page, start_cursor?, end_cursor?, total_count?, total_count_estimated?, total_count_at_least? }, _relations?, _truncated?, _expanded?, facets?, groups? }` — Go `filter.Page`:

- `total_count_estimated` flags a total that is the database's estimate, and `total_count_at_least` one the resource's bound on a count (the schema document's `list.totals_up_to`) stopped at: the list matches `total_count` rows or more. The document's `list.totals` are the `includeTotal` values the resource answers; another is E2067 on `include_total`.
- `facets` and `groups` aggregate at most the document's `list.max_aggregated_rows` matched rows each. A list that matches more is refused with E2061, its `limit` detail that bound: narrow the filter.
- `_relations` carries `include` and `expand` projections: relation field → owner key → related keys (at most 100 per owner by default). Each key is its text: a one-column key's value, a key of several columns the compact JSON array of its columns' texts (`["1","a"]`).
- `_truncated` lists, per relation field, the owners whose ids were cut at that cap (an expansion's cap is the relation's `ExpandLimit`, 20 by default, and the owner's share of the page's `MaxExpandRows`).
- `_expanded` carries, per `expand` relation, each related row once by the key `_relations` names it by, under the relation's mask.
- Where the document offers paths (`list.expand_paths`, up to `list.expand_depth` relations), `expand: ["commands.receipts"]` expands one:
  - The path is a key of `_relations`, `_truncated` and `_expanded` beside the relations, its owners named as the path one relation shorter names its rows.
  - A get of one row carries them in `_path_relations` (path → owner key → keys) and `_path_truncated` (path → owner keys).
  - A typed handle takes the paths its declaration's `expand` names.
- `facets` carries the counts a list's `facets` option asked for, over the matched rows: field → buckets, a terms facet's by count with ties in the field's type order (numbers by value), a range facet's as declared. The list route answers them through `Resource.List`, which runs the list plan's facet statement; `facets(fields, opts)` asks the same route for a list for no rows.

## A patch's answer

A patch returns `{ updated, failed? }`: `failed` lists the keys of a `patchMany` that updated no row, each with the server's `code` (E2101) and `message`.

## Conflict targets and row keys

- `create(body, { onConflict })`, `createMany(bodies, { onConflict })`: an undeclared target, or `merge` on a resource that serves no update, is E2067; a target that reaches past the tenant E2103; one the server fills E2104; one the database resolves no conflict on E2131.
- `patch(key, input, { ifMatch })`: the key `["w1", "a/b"]` is `/stock/w1/a%2Fb` and a one-column key one segment (`/products/p01`).

`patch` throws `RangeError` before sending for a key of no value, and for a value no path segment carries: `""` is no segment, and URL parsing drops `"."` and `".."` from a path, escaped or not, so each would `PATCH` another path than the row's. `patchMany([])` throws `RangeError` too: it would `PATCH` the collection itself. A request carries `Content-Type: application/json` only when it has a body.

## Methods detached from their handle

A handle's methods close over the handle, and the client's over the client, so none reads its receiver (each is declared `this: void`, which typescript-eslint's `unbound-method` accepts). A method destructured from its handle (`const { list, patch } = products`) or passed to a query library, iterator consumer or retry wrapper sends the requests and gives the answers and errors a call through the handle does, with `validateBeforeSend` on or off, sharing the handle's schema fetch.
