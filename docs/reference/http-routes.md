# HTTP routes

The routes `exchange.Routes` builds for a resource: each one's method, path, body and answer, and the rules they share. Read it to write a client, to mount the routes on a router of your own, or to trace a status back to its rule.

- **Request parameters and bodies** are in [HTTP requests](http-requests.md), and each code's status in [error codes](error-codes.md).
- **Tags, `If-Match` and `Prefer`** are in [conditional requests and preferences](conditional-requests.md).
- **The schema routes,** `GET schemas/{resource}` and `GET schemas`, are in [schema routes](schema-routes.md).
- **Mounting them** is in [serve over HTTP](../guides/serve-over-http.md).

## The route table

`exchange.Routes` serves only the operations the resource declares (`quarry.Operations`). A route of an operation it does not declare is not in the table, so a router answers it 404 or 405 as it answers any unknown route. A resource that declares none, registered for its schema document alone (`quarry.Operations()`), has no routes to build and is refused.

`{item}` is a path segment per key column, in key order, each named for its column: `{id}`, or `{warehouse_id}/{sku}`. Each value is escaped on its own, so the key `("w1", "a/b")` is `/stock/w1/a%2Fb`.

| Method | Path | Operation | Body | Answer |
|--------|------|-----------|------|--------|
| `GET` | `{collection}` | list | none | 200, a `filter.Page` |
| `QUERY` | `{collection}` | list | the list document (`quarry.Table.ParseListRequest`) | 200, a `filter.Page` with an ETag, or 304 |
| `POST` | `{collection}/query` | list | same list document | 200, a `filter.Page` |
| `GET` | `{collection}/{item}` | get | none | 200, the row; 304 for an `If-None-Match` naming its tag |
| `POST` | `{collection}` | create | an object, or an array of them | 201, `{"created": [...]}`; one row's `Location` and `ETag`; 200 for an empty array, which creates nothing. Under `on_conflict`, 201 when every row was created and 200 otherwise, `{"created", "updated", "existing", "indexes"}` |
| `PUT` | `{collection}/{item}` | replace | the row whole | 200, `{"updated": [...]}`; its `ETag` |
| `PATCH` | `{collection}/{item}` | update | a merge patch or a JSON Patch, by `Content-Type` | 200, `{"updated": [...]}`; its `ETag` |
| `PATCH` | `{collection}?id[]=…` | update | one patch for every row named | 200, `{"updated": [...], "failed": [...]}` |
| `DELETE` | `{collection}/{item}` | delete | none | 200, `{"deleted": [...]}` |
| `DELETE` | `{collection}?id[]=…` | delete | none | 200, `{"deleted": [...], "failed": [...]}` |
| `POST` | `{collection}/{item}/restore` | restore | none | 200, `{"updated": [...]}` |

## Rules the routes share

- **Facets** are the list with `page_size=0`: `GET {collection}?page_size=0&facets=category` answers a page of no items with its `facets` (and its total under `include_total=exact` or `estimated`), filtered as the list is. The `facets` parameter needs the facets operation; a list without it that names facets is 422 E2067.
- **Groups** ride the list too: `GET {collection}?group_by=region&aggregate=price:sum` answers `groups` beside the page, or alone with `page_size=0` ([groups and aggregates](../guides/groups-and-aggregates.md)). They need the list operation alone.
- **A count** is the list with `page_size=0` and a total alone: `GET {collection}?page_size=0&include_total=exact` answers a page of no items whose `total_count` is `quarry.Table.Count`'s, the statement a list's total runs and no page, and `total_count_estimated` under `include_total=estimated` as a list's. A resource's `quarry.TotalsUpTo` bounds that count as a list's, flagging a total it stopped at `total_count_at_least`, and `quarry.EstimatedTotalsOnly` refuses `include_total=exact` with 422 E2067.
- **A batch** names its rows by `id[]`, one key column's text each, so it is served only for a key of one column.
  - Any other query parameter is 422 E2067 (a filter meant to narrow it would otherwise widen it), as is a batch that names no `id[]`.
  - A batch that reaches more rows than the resource's `WriteLimits` `MaxRows` is 422 E2098, refused before any statement runs.
  - On routes built with `exchange.RequirePreconditions` it needs `If-Match: *`, and is 428 E2095 without it: a batch names no one row's state ([required preconditions](conditional-requests.md#conditional-requests)).
  - Each id that names no row the scope reaches is a `failed` entry, `{"id": "…", "code": "E2101", "message": "the scope reaches no row with key …"}`, and the rest are written. The answer holds those entries under [`Prefer: return=minimal`](conditional-requests.md#preferences) too.
- **A create and a one-row write** (replace, update, delete, restore) refuse a query parameter (422 E2067), but a create's two below: each reads none, and one meant to narrow it would be ignored.
- **A body in another media type**, or one whose request names none, is 415 E2123 on every route that reads a body, unread. `details.accept` lists the types the route reads, sent too as `Accept` and as `Accept-Patch` to a `PATCH` or `Accept-Post` to a `POST` or `Accept-Query` to a `QUERY` ([body media types](http-requests.md#body-media-types)).
- **A create that resolves conflicts** names its target and resolution together, once each: `POST {collection}?on_conflict=<name|$key>&resolution=merge|skip` (`quarry.OnConflict` with `quarry.MergeExisting()` or `quarry.SkipExisting()`, [resolving conflicts](../guides/creates.md#resolving-conflicts)).
  - `on_conflict` is a unique constraint the schema document lists in `unique`, or `$key`.
  - A row that conflicts is merged into the existing row, as a merge patch of its members would be, or left as it stands.
  - The answer holds the rows `created`, those merged into that the merge changed (`updated`), those left as they stood (`existing`), and `indexes`, each one's position among the request's rows. It is 201 when every row was created and 200 otherwise; for one row it carries the row's `ETag`, and its `Location` only when the row was created.
  - Only one of the two parameters, a repeated one, another resolution, `merge` on a resource that serves no update, or a target the resource does not declare is 422 E2067 naming the parameter.
  - `merge` on routes built with `exchange.RequirePreconditions` needs `If-Match: *`, and is 428 E2095 without it: it writes the existing row whatever its state.
  - A target of a tenant-scoped resource without the tenant column is 422 E2103, and one holding a column the server fills 422 E2104. One the database resolves no conflict on is 422 E2131 naming `on_conflict` ([refused conflict targets](../guides/creates.md#refused-conflict-targets)).
- **A key no row has** — not in the scope, not stored, or text no key column holds (letters for an integer key) — is 404 E2101 "the scope reaches no row with this key". The answer does not tell a row outside the scope from one that does not exist.
- **The get route** reads `fields`, `include` and `expand` as a list does (`quarry.Table.ParseGet`); a masked row is the masked members alone.
- **Views.** A resource registered with views (`exchange.RegisterResourceViews`) is served with `exchange.WithViews` and the same function, so each request is parsed and run with the view its schema document describes: a tenant's declared field filters, sorts and facets its lists.
- **A route's errors.** A request the grammar, the store or the contract refuses is answered with its problem: the code's status (`exchange.Status`) and `client.Error`. The scope function's error, `exchange.Unauthenticated` (401 E2139) and `exchange.Forbidden` (403 E2140) among them, and an error no request is to blame for (a context that ended, a database gone), come back from `exchange.Route.Serve` with no `exchange.Response`, for the binding to answer: the application's error handler first, and the rest as `exchange.Failure` reads them.
- **The operation.** Each route sets `exchange.Request.Operation` to its own before it calls the scope function and the functions that give a write's options, so one function decides per verb: a create and a list sent as a body are both a `POST` to one collection. A route per row and its batch are one operation, and tell apart by `Request.Params`.
