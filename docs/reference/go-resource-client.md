# Go resource client

The request [`quarry/client/quarryclient`](../../client/quarryclient/README.md) sends for each call, how it sends a list too long for a URL, and the errors a call returns. For people calling a quarry server from Go.

Its settings are in [the module's configuration](../../client/quarryclient/README.md#configuration), and what to do when a call fails in [operate the Go client](../operations/go-client.md).

## The request each call sends

A collection's path is below `quarryclient.Config.BaseURL`: `NewClient(api, "devices")`, or `"tenants/t1/work-orders"` for a nested one. The schema routes are below `quarryclient.Config.SchemaPrefix` under the same base, beside the collections when it is empty.

| Call | Request | Answer |
|---|---|---|
| `Client.List` | `GET {collection}?{ListParams.Values}`; once that URL is longer than `quarryclient.Config.MaxURLLength`, `ListParams.Body` as `application/json` by `quarryclient.Config.ListBodyMethod`: `POST {collection}/query`, declared safe to replay (`retry.WithReplaySafe`) since it reads as the GET does, or `QUERY {collection}`, safe by its method ([large lists](#large-lists)) | `client.Page[T]` |
| `Client.ListInto[U]` | As `List` | `client.Page[U]`: the items decoded into `U`, a projection such as a field mask's |
| `Client.Pages` | `List`, then `List` again with each page's `end_cursor` as the cursor, and no `Offset`, while `has_next_page` is true | `iter.Seq2[client.Page[T], error]` |
| `Client.PagesInto[U]` | As `Pages` | `iter.Seq2[client.Page[U], error]` |
| `Client.Facets` | `List` of `{facets, filter, search, include_deleted}` with `NoRows` (`page_size=0`), sent as `List` sends it | `client.FacetsAnswer` |
| `Client.Get` | `GET {collection}/{client.ItemPath(key…)}?{GetParams.Values}` | `client.Row[T]`, its `ETag` from the answer's |
| `Client.Create` | `POST {collection}`, one JSON object, checked before sending | `client.CreateAnswer[T]`, its `ETag` and `Location` from the answer's |
| `Client.CreateMany` | `POST {collection}`, the bodies as a JSON array | `client.CreateAnswer[T]`, the rows in the request's order, with the single-row headers when one row is sent |
| `Client.Create` or `CreateMany` with `OnConflict(target, Merge\|Skip)` | `POST {collection}?on_conflict={target}&resolution=merge\|skip` | `client.CreateAnswer[T]` with `Updated`, `Existing` and `Indexes`; one row's `ETag`, and its `Location` only when created |
| `Client.Replace` | `PUT {collection}/{client.ItemPath(key…)}`, the row as `application/json` | `client.PatchAnswer[T]`, its `ETag` |
| `Client.Patch` | `PATCH {collection}/{client.ItemPath(key…)}`, the merge patch as `application/json` | `client.PatchAnswer[T]`, its `ETag` |
| `Client.PatchOps` | The same path, the JSON Patch as `application/json-patch+json` | `client.PatchAnswer[T]`, its `ETag` |
| `Client.PatchMany` | `PATCH {collection}?id[]=…&id[]=…`, the merge patch as `application/json` | `client.PatchAnswer[T]`, its `Failed` the ids that updated no row |
| `Client.PatchManyOps` | The same query, the JSON Patch as `application/json-patch+json` | `client.PatchAnswer[T]` |
| `Client.Delete` | `DELETE {collection}/{client.ItemPath(key…)}` | `client.DeleteAnswer[T]` |
| `Client.DeleteMany` | `DELETE {collection}?id[]=…&id[]=…` | `client.DeleteAnswer[T]`, its `Failed` the ids that reached no row |
| `Client.Restore` | `POST {collection}/{client.ItemPath(key…)}/restore` | `client.PatchAnswer[T]`, its `ETag` |
| `Collection.Schema` | `GET {SchemaPrefix}/schemas/{schema name}` | `client.Schema` |
| `API.Schemas` | `GET {SchemaPrefix}/schemas` | `client.SchemaList` |
| `Collection.Do` | Any method to `Call.Path` below the collection, or below a row when the key is not nil; `Call.Query`; `Call.Header`; `Call.Body` as `application/json` | Decoded into `out`; `out` nil reads no body |
| `API.Do` | Any method to `Call.Path` below the base URL | As `Collection.Do` |

### If-Match preconditions

`Replace`, `Patch`, `PatchOps` and `Delete` take `IfMatch(etag)`, which sends `If-Match` with the tag as the server sent it.

- The write is made only while the row holds that state, and is refused 412 (`client.CodePreconditionFailed`) with nothing written otherwise; `IfMatch("*")` asserts only that the row exists.
- Given more than once it names several states, any of which the write holds to.
- `PatchMany`, `PatchManyOps` and `DeleteMany` take it too, and hold only under `IfMatch("*")`: one tag names one row's state, so a batch under a tag is refused 412.
- A server that requires preconditions (`exchange.RequirePreconditions`) answers a write of an existing row without one 428 (`client.CodePreconditionRequired`). A create that merges is such a write: send it with `Collection.Do` and `If-Match: *` in `Call.Header`.
- A row read from routes that tag no rows has no `ETag`, and `IfMatch("")` is `ErrNoETag` before anything is sent.
- `Restore` takes none: no response carries a deleted row's tag, so no tag a client holds names its state.

### Bodies, keys and schema names

`Replace` sends `T` whole, as a get answers it: read the row whole, not under a field mask, since a member the type holds is written as it holds it and one the body leaves out is reset. A row type holding a member the service fills, which no column stores, cannot be sent whole: the server refuses the member (`client.CodeMemberNotWritable`), so such a resource is replaced through `Do` with a body of its own.

Every request carries `Accept: application/json, application/problem+json`: a 2xx answer is JSON, and a refused request's answer is quarry's error body or an RFC 9457 problem document. A merge patch travels as `application/json`, which quarry's patch route reads as a merge patch beside `application/merge-patch+json` (`Table.ParsePatchRequest`), as the TypeScript SDK sends it and quarry records it.

A key value is one path segment, escaped on its own: `Key{"w1", "a/b"}` is `{collection}/w1/a%2Fb`. A batch's ids (`PatchMany`, `DeleteMany`) travel as `id[]` parameters in the URL whatever `quarryclient.Config.MaxURLLength` says, as the route has no body form for them, and each id is the value of a key of one column. A batch of no ids, or a `CreateMany` of no rows, is refused before anything is sent.

Under a `Prefer: return=minimal` the `*http.Client`'s transport adds, a batch's answer leaves its rows out: `Updated` or `Deleted` is empty whatever the batch wrote, and `Failed` still holds the ids that reached no row ([preferences](conditional-requests.md#preferences)). A one-row write's 204 under it holds no row to return, so its call returns a `*ResponseError`: send that request with `Do`.

The schema name is the path's last segment unless `WithSchemaName` names it, for a collection served under a path other than its registry name.

A list's includes and expansions (`ListParams.Include`, `Expand`, `ExpandFields`) travel with its other parameters, in the query or the body, naming the same names on either: an element listing names apart by commas is those names, as the query's reading has it ([`ListParams`](../../client/README.md)).

The page answers them in `Relations`, `Truncated` and `Expanded`: `page.Relations[relation][owner]` names an item's related keys (a path's name, `commands.receipts`, stands where a relation's does), and `client.ExpandedRows[U](page, relation)` decodes the expanded rows by those keys into `U`, the target's row type or a narrower one for the relation's mask. A get's (`GetParams`) come back on the row: `row.Relations[relation]` (a path's in `row.PathRelations[path][owner]`) and `client.ExpandedRowsOf[U](row.Expanded, relation)`.

`Client.Collection()` is the client apart from its row types, a `*Collection`: the two requests that name none, `Schema` and `Do`, are its methods (`devices.Collection().Schema(ctx)`), and every request a `Client` sends is built and checked there.

`Collection` is not generic, so that code compiles once however many resources an SDK declares, and a `Client[T, C, P]` costs each resource the 74 functions of its own typed methods and their answers, about 5 MiB of the compiler's memory (`TestStencilsPerRowType`).

`Collection.Schema` reads the whole document on each call and keeps none, so it sends no `If-None-Match`; a caller that caches documents keys them by `Resource` and `Revision`. A server whose grammar differs per request (quarry/exchange's `RegisterResourceViews`) answers the document of the view the request picks, by what the `*http.Client`'s transport sends (its credentials, a tenant header), and parses the same client's lists against that view.

`Pages` sends nothing until its first iteration. Each range over the sequence it returns is a walk of its own from the cursor it was given, so the sequence can be ranged again, and from several goroutines at once.

A walk ends after a failed call, when the loop breaks, and at the last page. It fails with a `*ResponseError` rather than loop when a page says it has a next page but gives no `end_cursor`, or gives back the cursor it was asked with.

A number an `any` receives in an answer, a row's `map[string]any` among them, is a `json.Number` of the digits the server sent ([Numbers in an answer](go-client-wire.md#numbers-in-an-answer)), in what `Do` decodes for the application's own routes too. Sent back, it is the same number.

### Large lists

Proxies and load balancers cap URL length, commonly at 8 or 16 KB, below what a filter may hold. Past `quarryclient.Config.MaxURLLength`, 8,000 bytes by default, a list, a page of a walk or a facets request is its JSON body instead, by `quarryclient.Config.ListBodyMethod`:

- `POST {collection}/query`, the default, passes what passes any POST.
- `QUERY {collection}` is safe and idempotent by its method, so httpx's `retry.Transport` sends it again as it does a GET. Every proxy on the way must pass the method and its body, so try it on your deployment first ([HTTP QUERY](http-requests.md#http-query)).

Each answers the page the GET does, and a cursor from one continues on another, so a walk may change transports between its pages. A QUERY that is refused, a 405 or 501 included, is the call's error: the client does not send it again as a POST.

For a list POST, including a walk or facet request, a same-origin 307 or 308 preserves the method and body. The client returns a 301, 302 or 303 as an error because following it as a GET would discard the query. The caller's `CheckRedirect` can refuse a hop. This policy applies only to list POSTs.

Before Go 1.28, net/http follows a 301 or 302 to a QUERY with a GET that has no body, which would list every row; from Go 1.28 it sends the QUERY on with its body, to another origin too.

The client follows a QUERY's redirect by `httpx.CheckQueryRedirect` instead, whether the `*http.Client` was built by httpx or not:

- A 301, 302, 307 or 308 to the same origin gets the QUERY with its body.
- A 303 is read by GET.
- A redirect to another origin is returned as the call's `*client.Error`.

A `CheckRedirect` of the caller's own is kept; one that lets net/http drop the body, as a build with a Go before 1.28 does after a 301 or 302, makes the call a `*ResponseError`.

## The errors a call returns

| Error | When | Match with |
|---|---|---|
| `*client.Error` | The server answered a status outside 2xx: its status and quarry's error body or RFC 9457 problem document (`client.DecodeErrorResponse`), or only the status when the body is neither (a proxy, a load balancer). With no `Status`, nothing was sent | `errors.As`; its code with `errors.Is(err, client.CodeUnknownField)` |
| `*ResponseError` | A 2xx answer the call cannot read | `errors.As`; the cause with `errors.Is` / `errors.As` on its `Err` |
| `*SchemaResourceError` | The schema route answered the document of another resource than the one asked for: `WithSchemaName` or `quarryclient.Config.SchemaPrefix` points at another route | `errors.As` |
| `*client.SchemaVersionError` | A schema document in a format version `quarry/client` does not read, inside a `*ResponseError` | `errors.As` |
| `client.ErrKeyValue`, the filter and operation errors | What `quarry/client` refuses to build (`client.Cond.Err`, `client.Operation.Err`, a key value with no path text); nothing is sent | `errors.Is` |
| `ErrNoETag` | `IfMatch("")`: the row was read from routes that tag no rows; nothing is sent | `errors.Is` |
| The transport's error | The `*http.Client` failed the request: a dial or TLS failure, the context's deadline, an httpx layer's error (`breaker.ErrOpen`, `limit.ErrRateLimited`) | `errors.Is` |

Every error names the call's method and URL without its query: the query holds filter and search text, and the URL errors of `net/http` that would repeat it are unwrapped to their cause.

More on `*client.Error`:

- The RFC 9457 problem document is the one a server whose envelope is one answers, with its `Problem` and `FieldErrors` and its code from the `code` extension. Relative problem URIs resolve against the URL that answered, without its query.
- With no `Status`, `quarry/client` refused a write against the schema document (`WithWriteChecks`), or a list for no rows as the server would (`Facets` of no field, or `client.ListParams.NoRows` beside a parameter that shapes rows), with the server's code and parameter.

The writes' codes:

- `CodeNotFound` (404, a key the scope reaches no row with).
- `CodeConflict` (409, a key or a unique value another row holds; `Details["constraint"]` names a declared constraint).
- `CodePreconditionFailed` (412).
- `CodePreconditionRequired` (428, a write of an existing row without `IfMatch` where the server requires one).
- `CodeRequiredMember` and `CodeMemberNotWritable` (a create or replace body the resource refuses).
- `CodeStoredValueDiffers` (a replace changing a member it does not write).
- `CodeTooManyCreateRows` and `CodeDuplicateBatchRows` (a batch create; `Index` names the row).

A 2xx answer the call cannot read (`*ResponseError`) is:

- No body where it reads one (a 204 included).
- A body past `quarryclient.Config.MaxResponseBytes` (its `Err` is `httpx.ErrResponseTooLarge`).
- A body that is not JSON.
- A document without the members the call reads (a page's `items` and `page_info.has_next_page`, a patch answer's `updated`, a facets answer's `facets` object, a schema list's `schemas`).
- One that does not decode into the call's type.
- A walk whose cursors would not advance.
