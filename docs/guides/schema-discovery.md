# Schema discovery

How a server publishes each resource's schema document for clients to discover: registering resources, what the document says of typed document members, revisions and caching, and a schema that differs per request.

`exchange.NewSchemaRegistry` holds the schemas discovery serves, one entry per name.

- Register each `Resource` with `exchange.RegisterResource(registry, resource)`: its filter schema (relations included), patch, sort and search schemas, under its table; `exchange.RegisterResources` registers every resource a model bound.
- A name is registered once: a second registration under it, such as a second resource over the same table, is `exchange.ErrRegistered` and leaves the first in place, and a `WithPaths` view is not registered.
- `SchemaFor(name)` returns an independent snapshot of discovery metadata.
- `FilterSchema`, `PatchSchema`, `SortSchema` and `SearchSchema` return copies of one name's schemas.
- `ResourceNames` lists registrations.
- The registry does not execute queries or install your resource handlers.

## Typed document member rules

Each `create`, `replace` and `patch` section describes a typed document's members by what a whole write of its own write does with them (`client.ValueSchema.Members`): every member that holds a rule on the write, or holds members that do, at any depth, through a list's `element` and a map's `values`.

Each lists its value's type and constraints (`enum_values`, the bounds), and what the write does with it left out, or sent as a `null` its type holds none of:

- `required` where the write refuses it:
  - By its `required` tag.
  - By a type that writes no zero value (`rowtype.Date`).
  - By a struct held by value whose own members would be required, or a fixed-size array of such structs.
  - By a zero value its constraints refuse (`min:"1"` on an `int`).
- `default` where the write gives it more than its zero value, as its type writes it: its `default` tag's value on the write, or the object, or the fixed-size array of objects, its own members' rules fill.

More on those sections:

- In `patch` they are the rules of an object a patch writes whole: a merge into a column that holds no document, and a JSON Patch `add` or `replace` of an object or an element.
- A member's `nullable` says the write takes a `null` for it: its type holds one, and it is no list held to a `minitems` above zero that its type writes as `null`.
- A value whose type is a fixed-size array (`[2]int`) states how many elements it holds as `exact_items` (`client.ValueSchema.ExactItems`), on a path, a member, an `element` or a `values`. A write sends it exactly that many (E2077 otherwise, [typed documents](typed-documents.md#what-each-input-does)), and a member that is one, or holds one at any depth, is listed for it.
- A member that holds no rule is not listed.
- A type that holds itself is described once, and where it recurs below itself its value holds `repeats` instead of its rules. `repeats` is how many levels up the document (a member, an `element` or a `values` each one) the value stands that states them, so the rules hold at any depth.

Two members say what a refusal of a left-out or an empty member names:

- `required_at` lists the members a write refuses in place of one it requires for their sake, each as its JSON Pointer below it: those of a struct held by value (`["/city", "/zip"]`), and those of a fixed-size array of structs at each element (`["/0/sku", "/1/sku"]`). Without it the refusal names the member itself.
- `refuses_empty` marks a member whose type writes it when it is empty, so its constraints hold for `""`, `0` and an empty list too. Without it the member's `omitempty` or `omitzero` leaves an empty value out before a create or a replace judges it, and a client leaves one that breaks a constraint to the server.

The clients read these rules to [check a write before it is sent](patch-validation.md#checking-a-write-before-it-is-sent).

```json
"create": {"fields": {"profile": {"data_type": "object", "nullable": true, "members": {
  "name":   {"data_type": "string", "required": true},
  "status": {"data_type": "string", "default": "draft"},
  "home":   {"data_type": "object", "default": {"city": "", "zip": "00000"},
             "members": {"zip": {"data_type": "string", "default": "00000"}}}
}}}}
```

## Document revisions and caching

Every document carries a `revision`: the first 128 bits of the SHA-256 of its JSON with the revision empty, in hex. A document's `resource` and `revision` are its identity, the key a client caches it by; the same schemas give the same revision on every replica that runs the same code, and any change to what the document says changes it.

The registry builds, hashes and encodes each document once, on its first request: nothing changes a resource's schemas once it is bound.

- `SchemaRegistry.EncodedSchemaForContext(ctx, name)` returns that encoding, a read-only `exchange.EncodedSchema` with its `Revision`, its `ETag` (the revision quoted) and its JSON (`Len`, `WriteTo`); it is what the schema routes write, so a discovery request costs the view function and one write.
- `SchemaFor` and `SchemaForContext` build a document of the caller's own on each call and take its revision from the cache.
- The cache holds one document per resource or view the application holds, so its size is bounded by them, never by requests.

## Per-request views

A resource whose grammar differs per request, such as a tenant's declared custom fields ([per-request paths](json-documents.md#json-paths)), is registered with `exchange.RegisterResourceViews(registry, resource, view)`, where `view`, an `exchange.ViewFunc[T]`, returns the view a request sees: the resource itself, or one of its `WithPaths` views.

`SchemaForContext(ctx, name)` is the document a request with `ctx` sees, the one the schema routes serve; `SchemaFor(name)` stays the resource's own. Serve the resource's routes with the same function (`exchange.WithViews`), so each request is parsed and run with the view its schema document describes, and discovery and parsing name the same fields:

```go
func tenantView(ctx context.Context) (*quarry.Resource[Item], error) {
	paths, err := tenantFields(ctx) // the tenant's PathDecls, from the application's store
	if err != nil {
		return nil, err
	}
	return items.WithPaths(paths...)
}

err := exchange.RegisterResourceViews(registry, items, tenantView)
// …
schemas, err := exchange.SchemaRoutes(registry)
// …
routes, err := exchange.Routes(items, scopeOf, exchange.WithViews(tenantView))
// …
err = binding.Mount(mux, "/api", schemas)     // GET /api/schemas/items: the tenant's document
// …
err = binding.Mount(mux, "/api/items", routes) // each request parsed and run with the tenant's view
```

The function runs on every discovery request and every request of the resource's routes, concurrently, so it must be safe for concurrent use.

## View caching and errors

A view's document is cached with the view value:

- A function that builds a view on every request, as above, builds, hashes and encodes its document on every request, as it parses.
- One that holds a view per set of declarations, built again only when the declarations change, serves its cached document.
- A view of the same paths has the same revision for every tenant that declares them.

The function's error fails the request:

- A `*quarryerr.Error` is answered as it is (an unknown tenant as 404/E2078, say).
- Any other is 500/E2121 from a schema route ([schema routes](../reference/schema-routes.md)) and left to the application by the resource's routes, as a scope function's error is.
- A resource the function returns that is neither the registered one nor a view of it is an error too.

`HasViews(name)` reports a resource registered with views; the schema routes keep every answer for one out of shared caches (`Cache-Control: private, no-cache`, [schema routes](../reference/schema-routes.md#resources-with-views)).

See [schema routes](../reference/schema-routes.md) for mounting them and [validate requests with the TypeScript SDK](typescript-validation.md) for consuming the schema.
