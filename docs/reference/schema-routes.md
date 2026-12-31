# Schema routes

The schema routes and the document they serve: how to mount them, what the document says of a resource's reads and writes, revisions and ETags, and resources whose schema differs per request.

`exchange.SchemaRoutes(registry)` builds the schema discovery routes, `GET schemas/{resource}` and `GET schemas`, which a binding mounts where the API sits. They sit apart from every collection, so no schema path is an item path. With `quarryhttp`, one `WithReporter` hook receives, with the request, whatever an answer could not carry:

```go
binding, err := quarryhttp.New(quarryhttp.WithReporter(func(r *http.Request, err error) {
	level := slog.LevelWarn // the response could not be written
	if errors.Is(err, quarryerr.CodeSchemaEncodingFailed) || errors.Is(err, quarryhttp.ErrUnencodableDetails) {
		level = slog.LevelError // a document or details that cannot be encoded: a server defect
	}
	if errors.Is(err, quarryerr.CodeSchemaViewFailed) {
		level = slog.LevelError // a view function that failed, its error wrapped
	}
	logger.Log(r.Context(), level, "writing response", slog.String("path", r.URL.Path), slog.Any("error", err))
}))
// …
schemas, err := exchange.SchemaRoutes(registry)
// …
err = binding.Mount(mux, "/api", schemas) // GET /api/schemas/{resource}, GET /api/schemas
```

## What the document says about reads

The schema document advertises what each resource reads:

- Its filterable fields and their operators, its patch paths and its sort fields.
- The names its field mask may hold (`mask.fields`: every field a response carries, sorted; [field mask](../guides/response-fields.md#field-mask)).
- Its list bounds (`list`): `default_page_size`, `max_page_size` and `max_expand_rows`, with each expandable relation's `expand_limit`, from which a client computes the rows an expansion carries per item ([expand related rows](../guides/related-rows.md#expand-related-rows)). An endpoint's own page sizes, `quarry.PageBounds`, are not stated.
- Totals ([totals](../guides/lists.md#totals)):
  - `list.totals`: the `include_total` values a request may give, `exact` refused with E2067 where it is left out.
  - `list.totals_up_to`: the most rows a total's count reads, so a counted `total_count` of that many means at least that many. It is absent when a count reads every row (`quarry.TotalsUnbounded`).
  - `list.max_aggregated_rows`: the most matched rows a list's facets and its groups aggregate; a list that matches more is E2061. It is absent on a resource with no facetable, groupable or aggregatable field.
- `list.max_offset`: the most rows a list's `offset` skips. It is absent when the resource pages by cursor alone ([offset paging](../guides/lists.md#offset-paging)).
- Whether a list may ask for deleted rows (`list.deleted_rows`): true for a resource that declares `DeletedColumn`. It is always sent, so a client refuses `include_deleted` on a resource without deleted rows before it sends, E2067 as the server answers, and tells a document of a server that predates the member by its absence.
- Search:
  - The searched fields.
  - How they are matched (`search.mode`: `substring`, or `language` with its text search configuration in `search.language`; [search and facets](../guides/search-and-facets.md)).
  - The query parameter a `GET` takes the search in (`search.param`) and the body member a `POST` takes it in (`search.member`, always `search`; [search parameter](http-requests.md#search-parameter)).

## What the document says about writes

It states how the resource's rows are written ([rules for writes](../guides/write-rules.md)):

- `operations`: the verbs the server serves a client (`quarry.Operations`), so a client or admin interface offers only those. A field is `facetable` only on a resource whose `operations` include `facets` or list none, as the list route refuses facets elsewhere (E2067).
- `key_source`: where a created row's key comes from (`client`, `generated`, `client_or_generated` or `database`).
- `tenancy`: whose rows the resource holds (`tenant`, `global` or `none`: a scope naming a tenant is held to it, reaches every row, or is refused with E2122; [tenancy](../guides/tenancy.md)).
- `create` and `replace`: the members of a create body and of a replace body, each with its value's schema as a patch path carries it:
  - `required` for a member the body must name (E2090: in a replace, also each member a response carries that holds no NULL and declares no default on replace, which the replace could not reset). A replace under a policy keeps a member the policy forbids, so its body need not name one ([policies](../guides/policies.md#a-replace-under-a-policy)).
  - `default` for the constant an absent member takes on that write (`quarry.Default`, scoped by `quarry.DefaultOn`).
- In `create`, `replace` and `patch`, a typed document's `members` with the rules that write holds each to, at any depth ([schema discovery](../guides/schema-discovery.md)).
- In `patch`, a path required on patch marked `required`, a column's `allowed_ops` without `remove`.
- With those:
  - `refused`, the members a response carries that the body may not name (E2091).
  - `max_relation_values`, the most keys a relation member names (E2119).
  - In `replace`, `held`, those a replace compares with the stored value rather than writes (E2092 for another).
- `write.max_rows`: the most rows one multi-row write names (`quarry.Limits.MaxRows`: E2096 for a create batch, E2098 for a batch patch's or delete's keys).
- `write.max_pairs`: the most junction rows one write's membership changes name (`quarry.Limits.MaxPairs`, E2098).
- `unique`: each declared unique constraint's `name` and the `fields` that hold its values, the tenant column left out, which a create may name as its `on_conflict` target beside `$key` ([resolving conflicts](../guides/creates.md#resolving-conflicts)).
- Each filter field's `writable`: the verbs that take it from a client.

A member a body names that its section neither writes, refuses nor holds is E2076. `create`, `replace` and `writable` describe the declaration, whichever verbs `operations` serves.

## Filter fields and format version

Its filter fields are exactly the names a request filter may name (`ResourceSchema.RequestFields`): the `quarry:"filter"` fields and the key, tagged or not, never the tenant or soft-delete column. Each lists the operators the parser takes on it, so a field that declares one NULL test (`null`, `not_null`, `exists`) lists all three.

A client validating against the document accepts what the server accepts; [`testdata/schema_document.json`](../../testdata/schema_document.json) is one with every member set. In Go it is a `client.Schema` on both sides: the registry's accessors and a definition's `Schema` return the type a Go client decodes it into.

It is a versioned format: `version` is `client.SchemaVersion`, which stays the same when a member is added and increments when one is removed, renamed or redefined. Version 2 removed a field's `immutable`, which `writable` replaces. A client refuses a version it does not read, as the TypeScript SDK does with `SchemaVersionError`.

`GET schemas/{resource}` answers 404 E2078 for a resource the registry lacks. Registration and discovery are separate from the resource's own routes; the [example server](../../examples/server/server.go) shows both.

## Revisions and ETags

Each document carries its `revision`, a hash of its content ([schema discovery](../guides/schema-discovery.md)): a client caches the document by its `resource` and `revision`.

- `GET schemas/{resource}` sends the revision, quoted, as the answer's `ETag`, and answers a request whose `If-None-Match` names it (`*`, or a tag equal by weak comparison, so `W/"…"` too) 304 with the `ETag` and no body.
- The list route carries each document's revision and no `ETag`.

## Resources with views

For a resource registered with views (`exchange.RegisterResourceViews`), every answer of `GET schemas/{resource}` (the document, the 304 and the view function's error) carries `Cache-Control: private, no-cache`, and so does the list route's when any resource has views.

- The answer is the request's own, such as a tenant's declared fields, and a shared cache cannot know what picks the view, so it must not store it.
- A private cache, such as a browser's, revalidates it on every use, by its `ETag` where it has one, so a client whose user or tenant changed is answered for the new one.
- A 304 still saves the body while the view's revision holds.
- The binding adds the header only to a response that has no `Cache-Control`. One the application set before it, such as `private, max-age=60` from a middleware that knows how long a tenant's declarations hold, is kept as it is, on the 304 and the error too, and is then the application's to get right.
- No `Vary` names the view's headers, since the route cannot know which request headers pick the view.

The answers for a resource registered without views carry no `Cache-Control`, which stays the application's.

A resource registered with `exchange.RegisterResourceViews` is served, on both routes, as the request sees it: the document of the view its view function returns for the request's context (`exchange.SchemaRegistry.SchemaForContext`), with that view's revision. So a tenant's declared fields are discoverable and a client that cached another view's document sees a new revision. Serve the resource's own routes with the same function (`exchange.WithViews`), so each request is parsed in the view its document describes.

A view function's `*quarryerr.Error` is answered as its problem. Any other error is answered 500 E2121 with the catalog message only. The error, wrapped and matching `quarryerr.CodeSchemaViewFailed` through `errors.Is`, goes to the binding's reporter alone, since it is the application's and may name what a client should not see. A failing view fails the whole list route.

## Encoding and write failures

Each document is encoded once, when the registry builds it, and answered as that JSON text (`exchange.JSONText`): in JSON the binding writes it as it is, with its `Content-Length`; in another encoding the binding encodes it whole before writing any of it.

- A document that cannot be encoded is answered 500 E2120 with the catalog message only. The encoding error, which names Go types, goes to the reporter alone, matching `quarryerr.CodeSchemaEncodingFailed` through `errors.Is`.
- A `Write` the `ResponseWriter` fails once the status is sent (a body past net/http's buffers going to a client that left, an `http.TimeoutHandler` past its deadline, a middleware writer's own error) reaches the reporter as that error. The status is already sent, so nothing changes for the client.
- Reporting write failures is best effort: net/http buffers a response of up to about 6 KiB and sends it after the handler returns, so a client that disconnects in that window is not reported.

The reporter runs on the request's goroutine and must be safe for concurrent use. Without one, the routes answer the same way and nothing is reported. Every member of the schema document encodes, so E2120 means a defect in quarry or in a `CustomizeSchemas` hook: alert on it, not on write errors.
