# Serve over HTTP

How to serve a resource over HTTP: the routes `exchange.Routes` builds and `quarryhttp` mounts, what each reads and answers, and how to use another router or another encoding.

`exchange.Routes(devices, scopeOf)` builds the routes of every verb the resource declares (`quarry.Operations`), each run under the scope `scopeOf` gives the request, and a binding mounts them: `quarryhttp` on a `ServeMux` ([HTTP routes](../reference/http-routes.md)). Each route is the steps below, which a handler of the application's own takes the same way.

## Who may do what

`scopeOf` runs before a route reads anything else of its request, and decides three things: who the request is from, whether they may use its verb, and which rows it reaches.

```go
func scopeOf(ctx context.Context, req exchange.Request) (quarry.Scope, error) {
	p, ok := principalOf(ctx)
	if !ok {
		return quarry.Scope{}, exchange.Unauthenticated(`Bearer realm="devices"`, errNoToken) // 401 E2139
	}
	if !p.may(req.Operation) {
		return quarry.Scope{}, exchange.Forbidden(errRole) // 403 E2140
	}
	scope := quarry.Scope{Tenant: p.Tenant}
	return scope, nil
}
```

- **`req.Operation`** is the route's (`quarry.OperationList`, `quarry.OperationCreate` and the rest). Decide by it and not by the method: a create and a list sent as a body are both a `POST`.
- **The challenge** is the 401's `WWW-Authenticate`, which HTTP requires. Say in it what a client may act on, such as `error="invalid_token"`.
- **The cause** stays on the server. The client reads the code's message alone, so log the cause where you return it.
- **A write's fields** are a policy's to refuse, not a verb's: give it with `exchange.WithPatchOptions`, whose function is told the operation too and may return `Forbidden`.
- **Middleware** that authenticates before any route answers the same way: `binding.Fail(w, r, exchange.Unauthenticated(challenge, err))`.

The schema routes call no scope function: guard them with middleware where a schema is not public.

## Serving lists

1. The route decodes the query string (`exchange.ParseQuery`). For GET it calls `devices.Table().ParseList`. For QUERY on the collection and POST to `{collection}/query` it calls `devices.Table().ParseListRequest` with the query, content type and body. Both paths validate filters, sort, cursor, page size, total, facets and includes.
2. `devices.List(ctx, req, quarry.Scope{Tenant: tenant})` runs it:
   - It compiles it under the server's tenant, policy and deleted-row decision (`quarryplan.List`).
   - It sends the page, count, facet and group statements together — one `pgx.Batch` on PostgreSQL.
   - It scans the rows through the [row contract](integrate.md#row-contract) and builds the page with its cursors.
   - It then reads the includes for the page's keys through `filter.SetInclude`.

   The page carries `page_info.total_count`, `facets` and `_relations` as the request asked. A list for no rows (`page_size=0`) answers its facets and total alone, reading no page; on the server, `devices.Table().Facets(ctx, req, scope)` counts a facets request (`ParseFacets`) the same way.

Each statement reads its own snapshot, so a write that commits between them can make the total, a facet or an include disagree with the page. When they must describe exactly the page's rows, list with `devices.List(ctx, req, scope, quarry.OneSnapshot())`, which reads every part from one snapshot:

- On PostgreSQL, a `REPEATABLE READ READ ONLY` transaction whose `BEGIN` and `COMMIT` ride in the list's own batches.
- On SQLite, a read transaction on one connection.

In a transaction ([Transactions](transactions.md)) it reads there when the transaction holds one snapshot for its life — any SQLite transaction, a PostgreSQL one at `REPEATABLE READ` or `SERIALIZABLE`. It is refused with `quarry.ErrSnapshotIsolation` at PostgreSQL's `READ COMMITTED`, which `Provider.Begin` gives, before any row returns. Give the request context a deadline.

## Serving updates

For updates, the item route is `PATCH /api/devices/{id}`, a wildcard per key column in key order (`{warehouse_id}/{sku}` for a key of two).

An item URL carries a path segment per key value, each escaped on its own (`/stock/w1/a%2Fb` for the key `("w1", "a/b")`), as `client.ItemPath(key...)` writes it. The route reads each, unescaped, as its column's text (`devices.Table().ParseKey(texts...)`). A text its column cannot hold is `quarry.ErrNoSuchKey`, a row not found (404 E2101). The batch route reads each `id[]` the same way and targets the rows with `quarry.ByKeys(keys...)`.

Then `devices.Table().ParsePatchRequest(contentType, body)` reads the patch (the body bounded, its grammar named by its `Content-Type`: [reading a patch request](patches.md#reading-a-patch-request)), and `devices.Update(ctx, patch, quarry.ByKey(key), scope)` applies the scoped `UPDATE … RETURNING`.

Its `quarry.UpdateResult` holds the target rows as the update left them:

- `Changed`: the rows whose columns it wrote.
- `Unchanged`: the rows it left — every row of an empty or relation-only patch, and under `quarry.SkipUnchanged()` the rows the patch already described ([Skipping unchanged rows](updates.md#skipping-unchanged-rows)).
- `Missing`: the target's keys that reached no row, which the route answers 404, or a batch under `failed`.

A patch that changes relations runs the owner statement and the membership changes for the rows it matched in one transaction (a savepoint in the resource's transaction, under `In`), and `RelationRows` counts the junction rows they deleted and inserted. `devices.UpdateBatch(ctx, rows, scope, limits)` applies a [varied batch](../operations/concurrency.md#varied-native-update-batches) in one transaction.

## Create, replace, delete and restore

The other write routes read their body as the update route does, bounded by the resource's `PatchBodyLimit` (`WithMaxInputSize`: [parser options](../reference/parser-options.md)) and named by its `Content-Type`, and run under the same scope ([create rows](creates.md)):

- **Create**, `POST /api/devices` with one object or an array: `devices.Table().ParseCreateRequest(contentType, body)`, then `devices.Create(ctx, reqs, scope)`, which composes each row with its defaults, key, tenant and stamps and inserts them in one transaction, all or none. One row's answer carries its `Location`, and its `ETag` under a tagger.
- **Replace**, `PUT /api/devices/{id}` with the row whole: `devices.Table().ParseReplaceRequest(contentType, body)`, then `devices.Replace(ctx, req, key, scope)`, which writes every member the body writes and resets every member it leaves out. A member the replace holds (the key, the lifecycle columns, a read-only or create-only field) may be left out, or carry its stored value; another value is 409 E2092.
- **Delete**, `DELETE /api/devices/{id}` or the batch's `id[]`: `devices.Delete(ctx, target, scope)`, which stamps the deleted column on a resource that declares `DeletedColumn` and removes the rows otherwise, with their pairs.
- **Restore**, `POST /api/devices/{id}/restore`: `devices.Restore(ctx, quarry.ByKey(key), scope)`, which clears the deleted column.

## A row of your own with each write

`exchange.WithTransaction(fn)` runs every write of a resource's routes in a transaction `fn` begins, so an outbox or an audit row commits with the rows it tells of, or not at all. `fn` is given the request and the write, calls the write in its transaction, and adds its own statements before it commits:

```go
routes, err := exchange.Routes(devices, scopeOf,
	exchange.WithTagger(digest),
	exchange.WithTransaction(func(ctx context.Context, req exchange.Request, write exchange.WriteFunc[Device]) error {
		return provider.Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
			written, err := write(ctx, tx)
			if err != nil {
				return err
			}
			statements, err := quarrypgx.StatementsIn(tx)
			if err != nil {
				return err
			}
			return insertOutbox(ctx, statements, written)
		})
	}))
```

- **What `fn` is given.** `exchange.Written` holds the operation, the scope and the rows the verb returns (`Create`, `Update` or `Delete`), whatever the client's `Prefer` asks the answer to hold. A batch is one write with all of its rows and its missing keys.
- **What runs in it.** The comparison of `If-Match` under the row's lock, the write, the read that tags the row it leaves and `fn`'s statements share the one transaction. No write of the routes begins another. A request refused before it writes, and a read, call no `fn`.
- **An error keeps nothing.** One quarry codes is answered as its problem (a `quarryerr.NewError(quarryerr.CodeForbidden, "")` is a 403), and any other goes to the application as every route's does ([failures](../operations/http-binding.md#failures-no-route-answers)). The client reads a success only once `fn` returned nil.
- **It may run more than once.** `Provider.Transact` runs its function again after a serialization failure: on CockroachDB by default, on PostgreSQL under `quarrypgx.Retries`. Each run is given the rows that run wrote. Send no message from inside it: send it from the outbox, or once `Transact` has returned.
- **A transaction of the driver's.** `fn` may begin its own instead, wrap it (`quarrypgx.Tx`, `quarrysql.Tx`, `quarrycrdb.Tx`) and commit it. Nothing runs that one again.

A handler outside the route table writes the same way with `exchange.Conditional`, which gives its function the transaction and the resource bound to it, and answers as the routes do with `exchange.Created`, `Updated` and `Deleted` ([in a handler of your own](../reference/conditional-requests.md#in-a-handler-of-your-own)).

## Errors from failed statements

A failed statement is a `*quarryerr.StatementError` naming the resource's table and the statement (`page`, `owner`, `commit`, …) with the driver's error as its cause.

A write's error means nothing it wrote is kept, except `quarry.ErrCommitUnknown`: the `COMMIT`'s outcome is unknown and it may have been applied, so read before retrying ([which commits](write-concurrency.md#transactions-run-again)). `quarry.ErrSerialization` is a transaction the database aborted to keep transactions serializable (PostgreSQL's and CockroachDB's `40001`, PostgreSQL's deadlock `40P01`): nothing was kept, and running the whole transaction again may succeed.

A route returns each unanswered, and the binding answers the request for it ([failures](../operations/http-binding.md#failures-no-route-answers)):

- 500 E2129 for the unknown commit.
- 503 E2128 with `Retry-After` for the abort.
- 500 E2130 for a statement that failed otherwise.

## Another router

`exchange.Routes` and `exchange.SchemaRoutes` hold the contract without an HTTP stack. Each `exchange.Route` is:

- A method.
- A path below where it is mounted (`{id}`, `{warehouse_id}/{sku}/restore`).
- Its parameters' names in order.
- The most body bytes it reads.
- `Serve`, a function from an `exchange.Request` to an `exchange.Response`.

`quarryhttp`'s `Binding.Mount` registers them on any router with `ServeMux`'s `Handle(pattern, handler)` and pattern syntax. A binding for another router registers each route under that router's syntax and, per request, does what `quarryhttp` does:

1. Read the request into `exchange.Request`:
   - The method.
   - The collection's path as the client spelled it.
   - Each path parameter unescaped on its own.
   - The query through `exchange.ParseQuery` (refused whole as E2067, never partly dropped).
   - The header fields.
   - The body, read to one byte past `Route.BodyLimit` so the route refuses a longer one, as JSON text with its JSON media type. An empty body keeps the media type its request names, so the route refuses it as that type rather than 415 E2123 ([body media types](../reference/http-requests.md#body-media-types)).

   Send a 415's `ResponseHeader.Accepted` as `All` yields it, with the types your encodings read as the route's added to `Media`.
2. Call `route.Serve`:
   - An answer with no error is sent.
   - An error with no answer is one no route answers. The application answers its own, and `exchange.Failure(ctx, err)` answers the rest, a scope function's `Unauthenticated` and `Forbidden` among them, returning the failure to report beside its answer.
   - An answer and an error is a server failure the route answered without disclosing it, to send and report.
3. Encode the body, as `encoding/json` writes it, or as it is for `exchange.JSONText`. One that does not encode is the application's failure to answer, with none of the response's header fields. Then send the `exchange.Response`: the contract's header fields (`ResponseHeader.All()`), the status and the body.
   - A binding that offers several encodings picks the one `Accept` prefers with `exchange.Negotiate`.
   - Another encoder of the same JSON is the binding's to offer, as `quarryhttp.WithJSONEncoder` is ([another JSON encoder](../reference/http-encodings.md#another-json-encoder)).

`exchangetest.Check` replays the recorded exchanges of `testdata/sdk_wire.json` through the binding and compares each status, contract header field and decoded body with the recording; `exchangetest.Router` is the reference binding with no HTTP stack, and `exchangetest.Handler` adapts any `net/http` handler for it ([exchangetest](../../exchange/exchangetest/README.md)).

## Another encoding

JSON is always spoken. `quarryhttp.WithCodec(codec)` adds an encoding whose codec carries the JSON data model: `Encode` writes the members `encoding/json` writes for a value, field masks and `json:"-"` included, and decoding into a `*json.RawMessage` gives the document's JSON text.

- A request body in the codec's media type is carried to JSON text before the route reads it, `application/merge-patch+<subtype>` and `application/json-patch+<subtype>` with it.
- An answer is written in the encoding the request's `Accept` prefers of those that carry it, JSON winning a tie, with `Vary: Accept`, so a client reads an answer by its `Content-Type` ([encodings](../reference/http-encodings.md)).

- A codec may write times, UUIDs and bytes in its encoding's binary form, which makes an unmasked list smaller ([where the forms apply](../reference/http-encodings.md#values-in-an-encodings-own-form)).

`httpx/codec/msgpack` and `httpx/codec/cbor` are such codecs, and the [example server](../../examples/server/README.md) speaks both. Build the CBOR one with `cbor.WithExactNumbers()`, so that a number it would round is answered in JSON. `exchangetest.Check` in the codec holds it to the contract: a codec that reflects over Go structs, or carries a number through `float64`, fails it.

## Entity-tags

`exchange.WithTagger(tagger)` names each row's state:

- A get and a one-row create, replace, patch or restore send it as the `ETag`.
- A get whose `If-None-Match` names it is 304. The tag of a get with `include` or `expand` also names the related rows it answers, so it is 304 only while those are unchanged too, with no work of the tagger's ([answers](../reference/conditional-requests.md#conditional-requests)).
- A one-row replace, patch or delete under `If-Match` writes the row only while it holds the tag, 412 E2094 otherwise ([conditional requests](../reference/conditional-requests.md)). Under `rowtag.Version` the write's own statement holds the version the tag names; under any other tagger the row is read under its lock and compared first.

`exchange.RequirePreconditions()` has every write of an existing row carry `If-Match`, and refuses one without it (428 E2095): the row's tag, or `*` to write it whatever its state. A batch and a create that merges name no one row's state, so they take only `*`. A restore needs none ([required preconditions](../reference/conditional-requests.md#conditional-requests)).

The taggers:

- `rowtag.Version(res)` tags a row by its `quarry.VersionColumn`, which every write that changes the row or its memberships counts, reading nothing beside the row. A key deleted and created again starts again at 1, so where keys are reused tag with `rowtag.Digest`.
- `rowtag.Digest(res, opts...)` tags a row by a digest of every column a get answers and of the keys each `Writable` many-to-many relation relates it to, read beside the row, and needs no column of its own. A row relating more than `rowtag.WithMaxKeys` keys of a relation has no tag. `rowtag.ExcludeServerFields()` leaves `quarry:"server"` fields out, for responses that leave them out too; behind exchange's routes, which send them, a change confined to them would answer 304 for a changed body.
- A tagger of the application's own implements `exchange.Tagger[T]`:
  - `Reads`: the get options a row is read with for the tag to name it (none for the columns alone).
  - `Tag(row)`: the same text for every read of one state and another for another state, or `exchange.ErrNoTag` when the read does not hold what the tag needs.
  - `exchange.TagFunc[T]` adapts a function of the row's columns.
  - An application that already tags its rows returns its own, so the tags its clients and caches hold stay valid.
