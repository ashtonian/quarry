# quarry/exchange

Quarry's HTTP contract without an HTTP stack. `Routes` builds a resource's route table, one entry per verb its `quarry.Operations` names: a method, a path below where it is mounted, and a function from a `Request` to a `Response`. `SchemaRoutes` builds the schema discovery routes.

Each route's answer carries the status, the contract's header fields and the document a client reads, and `Found` and `Problem` give a route of the application's own the same answers to a read and to an error.

A binding (`quarry/quarryhttp` for `net/http`, or the application's own) registers the routes on its router, reads each request into a `Request`, and sends the `Response` in the encoding the client accepts. exchange decides what an answer says; the binding owns the bytes it travels as.

The contract it holds every binding to: the status of every error code (`Status`), the problem body (`client.Error`), entity-tags and conditional requests (`Tagger`, `Conditional`; RFC 9110 §13), preferences (`Prefer`, RFC 7240), the query string decoded whole or refused (`ParseQuery`), and item paths with a segment per key column. It imports no `net/http`; a test holds it, the grammar and the store to that.

## Quick start

A tenant's resource served over `net/http`, and one list of it:

```go
type Product struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
}

// tenantKey is the context key of the tenant a request acts for.
type tenantKey struct{}

var errNoTenant = errors.New("the request names no tenant")

func main() {
	ctx := context.Background()
	db, err := quarrysql.Open(ctx, quarrysql.Config{DSN: ":memory:"})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	_, err = db.DB().ExecContext(ctx, `CREATE TABLE products (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL);
		INSERT INTO products VALUES ('p1', 't1', 'lamp'), ('p2', 't2', 'desk')`)
	if err != nil {
		fmt.Println(err)
		return
	}

	products, err := quarry.New[Product](db.Provider(), "products",
		quarry.TenantColumn("tenant_id"),
		quarry.Operations(quarry.OperationList, quarry.OperationGet, quarry.OperationUpdate),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The scope is the server's to decide: here the tenant its middleware put
	// in the request's context.
	scopeOf := func(ctx context.Context, _ exchange.Request) (quarry.Scope, error) {
		tenant, ok := ctx.Value(tenantKey{}).(string)
		if !ok {
			refused := exchange.Unauthenticated(`Bearer realm="products"`, errNoTenant)
			return quarry.Scope{}, refused
		}
		scope := quarry.Scope{Tenant: tenant}
		return scope, nil
	}
	routes, err := exchange.Routes(products, scopeOf)
	if err != nil {
		fmt.Println(err)
		return
	}
	binding, err := quarryhttp.New()
	if err != nil {
		fmt.Println(err)
		return
	}
	mux := http.NewServeMux()
	err = binding.Mount(mux, "/api/products", routes)
	if err != nil {
		fmt.Println(err)
		return
	}

	// One request, as the tenant t1.
	request := httptest.NewRequestWithContext(context.WithValue(ctx, tenantKey{}, "t1"), http.MethodGet, "/api/products?fields=id,name", http.NoBody)
	answer := httptest.NewRecorder()
	mux.ServeHTTP(answer, request)
	fmt.Println(answer.Code, strings.TrimSpace(answer.Body.String()))
}
```

<!-- output of quarrysql.Example_exchangeQuickStart -->
```text
200 {"items":[{"id":"p1","name":"lamp"}],"page_info":{"has_next_page":false,"has_prev_page":false}}
```

A server adds what its API promises: entity-tags, the options its writes run under, the discovery routes, and the answers to its own errors.

```go
digest, err := rowtag.Digest(products)
// …
routes, err := exchange.Routes(products, scopeOf,
	exchange.WithTagger(digest),
	exchange.WithPatchOptions(patchOptions),
	exchange.WithUpdateOptions(updateOptions),
)
// …
schemas, err := exchange.SchemaRoutes(registry)
// …
binding, err := quarryhttp.New(quarryhttp.WithReporter(report))
// …
err = binding.Mount(mux, "/api", schemas)
```

`scopeOf` is where the application authorizes a request too: `req.Operation` names the verb it asks for, and `Forbidden` is answered 403, as `Unauthenticated` is 401 with its challenge:

```go
func scopeOf(ctx context.Context, req exchange.Request) (quarry.Scope, error) {
	p, ok := principalOf(ctx)
	if !ok {
		return quarry.Scope{}, exchange.Unauthenticated(`Bearer realm="products"`, errNoToken)
	}
	if req.Operation == quarry.OperationDelete && p.Role != roleAdmin {
		return quarry.Scope{}, exchange.Forbidden(errNotAdmin)
	}
	scope := quarry.Scope{Tenant: p.Tenant}
	return scope, nil
}
```

The [server example](../examples/server) is a complete server built this way.

## Where to start

- **Guides:** [serve over HTTP](../docs/guides/serve-over-http.md), [schema discovery](../docs/guides/schema-discovery.md), [error handling](../docs/guides/error-handling.md).
- **Reference:** [HTTP routes](../docs/reference/http-routes.md), [conditional requests and preferences](../docs/reference/conditional-requests.md), [HTTP requests](../docs/reference/http-requests.md), [schema routes](../docs/reference/schema-routes.md), [error codes](../docs/reference/error-codes.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/exchange). Every exported name's rules are in its doc comment.
- **Beside it:** [`quarryhttp`](../quarryhttp/README.md), the `net/http` binding; [`rowtag`](rowtag/README.md), two taggers; [`exchangetest`](exchangetest/README.md), which replays recorded exchanges through any binding; [`quarryopenapi`](../quarryopenapi/README.md), which describes the route table as an OpenAPI document.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Build a resource's route table | `Routes`, `Route`, `ScopeFunc` | [HTTP routes](../docs/reference/http-routes.md) |
| Authenticate a request, and allow or refuse its verb | `ScopeFunc`, `Request.Operation`, `Unauthenticated`, `Forbidden` | [Who may do what](../docs/guides/serve-over-http.md#who-may-do-what) |
| Serve schema discovery | `NewSchemaRegistry`, `RegisterResource`, `RegisterResources`, `RegisterResourceViews`, `SchemaRoutes` | [Schema discovery](../docs/guides/schema-discovery.md), [schema routes](../docs/reference/schema-routes.md) |
| Commit a row of your own with each write a route makes | `WithTransaction`, `TransactFunc`, `WriteFunc`, `Written` | [A row of your own with each write](../docs/guides/serve-over-http.md#a-row-of-your-own-with-each-write) |
| Name a row's state and hold a write to it | `WithTagger`, `Tagger`, `TagFunc`, `Tag`, `Conditional` | [Conditional requests](../docs/reference/conditional-requests.md) |
| Read a request and send an answer in a binding of your own | `Request`, `Response`, `ResponseHeader`, `ParseQuery`, `Negotiate`, `JSONText` | [Another router](../docs/guides/serve-over-http.md#another-router) |
| Answer a read or an error in a route of your own | `Found`, `Problem`, `Failure`, `Coded`, `Status` | [Error handling](../docs/guides/error-handling.md) |
| Write in a route of your own, and answer it as the table's | `Conditional`, `Tag`, `Created`, `Updated`, `Deleted`, `CheckPreferences` | [In a handler of your own](../docs/reference/conditional-requests.md#in-a-handler-of-your-own) |
| Serve each request the view its schema document describes | `WithViews`, `ViewFunc` | [Schema discovery](../docs/guides/schema-discovery.md) |

## Configuration

`exchange` reads no environment and holds no state beyond the route table. `Routes` takes `...Option`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithTagger(t)` | `Tagger[T]` | none: no `ETag`, and `If-Match` naming a tag is 412 | Names each row's state for `ETag`, 304 and conditional writes. A tagger of another row type is refused |
| `RequirePreconditions()` | — | off | Every write of an existing row carries `If-Match`, or is 428 E2095: the row's tag, or `*` for any state, the only form a batch and a create that merges take. A restore is exempt. Refused without a tagger |
| `WithPatchOptions(fn)` | `PatchOptionsFunc` | none | The options each create, replace and patch body is parsed with for its request: request-scoped validators and policies (`quarry.WithPatchConstraints`, `quarry.WithPatchValidators`), and `quarry.WithPatchFindings`, which needs a `quarry.Judge` in `WithUpdateOptions` |
| `WithUpdateOptions(fn)` | `UpdateOptionsFunc` | none | The options each update, replace and restore runs with for its request, such as the application's judgment of the rows it would leave (`quarry.Judge`, [judging rows](../docs/guides/updates.md#judging-rows)). A `quarryerr.Error` its function returns is answered as a problem, any other error returned to the application |
| `WithListOptions(opts...)` | `...quarry.ListParseOption` | none: the resource's page sizes | The options every list is parsed with, over GET, QUERY and POST alike (`quarry.PageBounds(def, max)`). Refused when the bounds are none, or the resource serves no list |
| `WithViews(fn)` | `ViewFunc[T]` | none: every request is served by the resource itself | Picks the view of the resource each request is parsed and run with, after its scope: the function the resource was registered with (`RegisterResourceViews`), so a request names what its schema document advertises (a tenant's declared fields). A function of another row type is refused |
| `WithTransaction(fn)` | `TransactFunc[T]` | none: a write runs in a transaction quarry begins and commits | Runs each write in a transaction `fn` begins and commits, with the application's own statements beside it. A nil function and one of another row type are refused |

More on three of those options:

- `WithListOptions`: `quarry.PageBounds(def, max)` gives these routes' lists a default page size of their own, above or below the resource's, and may lower its maximum; the lists the server reads for itself keep the resource's sizes.
- `WithTransaction`: `fn` must call the write it is given and commit. A write that fails keeps nothing, and is answered with its error though `fn` drops it and commits what it wrote beside it. A `fn` that returns nil without calling the write fails the request. `Provider.Transact` may run its function more than once.
- `WithViews`: the function runs on every request. Its parse error is answered as its problem; any other error, and a resource that is not the routes' nor a view of it, is left to the application.

The body limits are the resource's: a list body's `core.WithMaxListBodySize`, a write body's `core.WithMaxInputSize`; each route states its own as `Route.BodyLimit`. A batch's row cap is the resource's `quarry.WriteLimits` `MaxRows`.

## When it fails

- **A 500 E2130** is a failure no request is to blame for, which a route returned unanswered and the binding answered (`Failure`). Its answer says nothing of the cause: the binding's reporter received the failure, so check its log entry.
  - A 499 E2126 is a request whose context was cancelled, a client that left, and a 504 E2127 one past its deadline; neither is a fault.
  - A 500 E2129 is the exception to both: a `COMMIT` settles past the request's cancellation and deadline, so its unknown outcome is the database's verdict whatever the context says, and the write may have been applied.
- **A route answers 404 for a row the client can read elsewhere**: E2101 covers a row outside the request's scope as well as one that does not exist. Check the scope `scopeOf` gives the request (the tenant), and the key's text: an integer column reads decimal digits only.
- **Every conditional write is 412**: the client's `If-Match` names a tag the tagger no longer gives. A tagger whose encoding changed (`rowtag.Digest` across a release that changes what it covers) changes every tag once; clients read the row again. A tagger that reads a relation cut at its cap gives no tag (`ErrNoTag`), so its rows send no `ETag` and `If-Match` holds only as `*`: raise `rowtag.WithMaxKeys`.
- **A write fails with `WithTransaction: the function returned without running the write`**: the application's function returned nil and never called `write`, so nothing was written, and the request is a 500 E2130. Return the error that kept it from writing.
- **A batch is 422 E2098**: it names more rows than `quarry.WriteLimits` `MaxRows` allows; split it, or raise the limit. An E2098 with `details.count`, `details.limit` and `details.field`, the relation whose changes pass the bound, is the membership bound instead: the batch's rows times the keys its patch's relation operations name, or a create's relation members over its rows, pass `MaxPairs`; split the batch or the keys, or raise `MaxPairs`.
- **A batch is 422 E2067 naming a parameter**: the client sent a filter beside `id[]`; a batch reads `id[]` alone.
- **A list that names facets is 422 E2067 "serves no facets"**: the resource does not declare `quarry.OperationFacets`.
- **A request is 415 E2123**: its `Content-Type` names a type the route does not read, or none; the answer's `Accept` lists those it reads. A client of the bundled SDKs never sends one; check a proxy or client that rewrites or drops `Content-Type`.
- **A request is 400 E2102**: the client sent `Prefer: handling=strict` with a preference the route does not apply, named in `details.tokens`.
- **A 500 E2120 or E2121 from a schema route**: a document that does not encode (a `CustomizeSchemas` hook or a custom type) or a view function that failed; the binding's reporter receives the cause.
- **A 500 E2122 from a resource's route**: `scopeOf` named a tenant and the resource declares neither `quarry.TenantColumn` nor `quarry.Global`; nothing ran, and the binding's reporter receives `quarry.ErrTenantUnbound` naming the table. Declare the resource's tenancy, or leave `Scope.Tenant` empty in a single-tenant server ([tenancy](../docs/guides/tenancy.md)). A provider opened with `RequireTenancy()` refuses such a resource at startup.

## Security

- Nothing here authenticates. `scopeOf` decides who a request is from, which verbs it may use and what it reaches; a route runs every verb under the scope it returns, and nothing when it returns an error.
- An `Unauthenticated` or `Forbidden` error's cause never reaches the client: the answer is the code's catalog message, and for a 401 the challenge the application wrote.
- A problem body describes the request, never the database: a store's refusal names only what the request named (the key or a declared unique constraint, the batch row), never a reference's or a check's constraint, nor the store's error under it. An error no request is to blame for is never answered by a route.
- E2101 does not tell a row outside the scope from one that does not exist, so a client cannot probe another tenant's keys.
- Every request value is untrusted: path parameters are read by `Table.ParseKey`, which refuses text its column cannot hold before a statement binds it; the query is decoded whole or refused; bodies are bounded by the route's `BodyLimit`.
- A batch reads `id[]` alone, so a filter cannot widen it, and it is capped by `MaxRows`, and its membership changes by `MaxPairs`, before any statement runs.
- A schema document for a resource registered with views is the request's own (a tenant's declared fields), so it carries `Cache-Control: private, no-cache` and no shared cache serves it to another tenant.
- `Conditional`, and a route under `WithTransaction`, hold the row's lock from the comparison to the write, so no lost update passes an `If-Match`.
- `Written` holds every column of the rows, those a client never reads (`quarry:"server"` fields) included: choose what an outbox message carries.

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | The package documentation |
| `request.go` | `Request`, `Header`, `QueryResult`, `Response`, `ResponseHeader` and `All`, `ParseQuery` |
| `routes.go` | `Routes`, its options, `ScopeFunc`, `PatchOptionsFunc`, `UpdateOptionsFunc`, `ViewFunc`, `Route`, `JSONText`: the route table and each verb's route, each request's view, item paths, batches, failures, one-row writes' parameter refusal; the query parameters a conflict-resolving create and a batch read (`ParamOnConflict`, `ParamResolution` and its values `ResolutionMerge` and `ResolutionSkip`, `ParamIDs`) |
| `refusal.go` | `Unauthenticated`, `Forbidden`: what a scope function refuses a request with, and a 401's challenge |
| `answer.go` | `Found`, `Created`, `Updated`, `Deleted` and each verb's answer under preconditions and preferences; a write's result between its typed form and the engine's |
| `transaction.go` | `WithTransaction`, `TransactFunc`, `WriteFunc`, `Written`, `Conditional`: a write in the application's transaction or one of its own, held to the row's tag under its lock |
| `schema.go` | `SchemaRoutes`: the documents as JSON text, their `ETag` and 304, `Cache-Control` for views, E2078, E2120, E2121 |
| `registry.go` | `SchemaRegistry`, `NewSchemaRegistry`, `RegisterResource`, `RegisterResources`, `RegisterResourceViews`, `ErrRegistered`, `EncodedSchema`: the registry over the engine's, and what it refuses to register |
| `problem.go` | `Problem`, `ErrNoError`, the contract's codes and their errors |
| `failure.go` | `Failure`: the answer to an error no route answers, by the database's verdict, the request's context and the error |
| `coded.go` | `Coded`: a parse error as it is and each store refusal as its code, disclosing no more than the request named |
| `status.go` | `Status` and the status table, the module's one table of each code's HTTP status |
| `tag.go` | `Tagger`, `TagFunc`, `Tag`, `ErrNoTag`: a row's tag, and its comparison with a request's preconditions |
| `etag.go` | Entity-tags and preconditions: `If-Match` and `If-None-Match` read and evaluated as RFC 9110 §13.2.2 orders them, `ErrPrecondition` |
| `prefer.go` | `CheckPreferences`, and the `Prefer` grammar (RFC 7240 §2: a name lower-cased, a value unquoted, one the grammar does not read malformed and never dropped), what a route applies, refuses and reports |
| `negotiate.go` | `Negotiate`: `Accept`'s media ranges, their specificity, parameters and qualities, held to the offers |
| `codes_test.go` | Every catalog code raised through a route or the store and answered with its status; the catalog is the grammars', the verbs', discovery's and the contract's codes |
| `status_test.go` | A status for every code the catalog defines, and none for another |
| `problem_test.go` | Problems: a parse error's members, a patch error's path and index, a store refusal's disclosure, other errors left to the caller |
| `failure_test.go` | Failures: the verdict before why the request stopped, each answer's status and catalog message, the failure returned to report |
| `etag_test.go` | Entity-tags sent strong, preconditions evaluated in order, a malformed `If-Match` refused |
| `prefer_test.go` | The `Prefer` grammar, and what a route applies, refuses and reports |
| `transaction_test.go` | `WithTransaction`'s refusals and a write that never ran; what `Created`, `Updated` and `Deleted` answer; `CheckPreferences`; a result's every field kept between its two forms |
| `negotiate_test.go` | `Negotiate`'s choice for each form of `Accept`, and `ExampleNegotiate` |
| `example_test.go` | `ExampleSchemaRegistry`: a registered resource's document |
| `views_test.go` | `WithViews`: a request parsed in its view, the view function's refusals, a resource that is no view, a function of another type |
| `params_test.go` | Every write route's refusal of a query parameter it does not read |
| `exchangetest/` | [`exchangetest`](exchangetest/README.md): recording and replaying exchanges through any binding |
| `rowtag/` | [`rowtag`](rowtag/README.md): the `Version` and `Digest` taggers |

### Dependencies and tests

- **Runtime dependencies:** none beyond the quarry module and the standard library. It imports no `net/http`.
- **Imports:** `quarry`, `quarry/client`, `quarry/core`, `quarry/quarryerr`, `quarry/filter`, `quarry/patch` (patch schemas, operations and policy constraints), `quarry/internal/engine` (the schema registry, and the engine a resource holds), `quarry/internal/httpjson` (the JSON a response is written as), `quarry/internal/jsonmask`, standard library.
- **Imported by:** `quarry/quarryhttp`, `quarry/exchange/rowtag`, `quarry/exchange/exchangetest`, `quarry/examples/server`.
- **Standards:** RFC 9110 §8.8.3 and §13 (entity-tags, conditional requests), RFC 7240 (`Prefer`).

```sh
make test-quarry-unit                                     # go test -tags=unit ./... includes ./exchange
go test -tags=integration -run 'TestCorpus/(SDKWire|Conditional|RowTags|WithTransaction)' ./quarrysql   # every route on SQLite
```

The unit tests need no database:

- `codes_test.go` raises every code of the catalog through a route or the store and holds it to its status.
- `etag_test.go`, `prefer_test.go` and `negotiate_test.go` hold the precondition, preference and `Accept` grammars to their RFCs.
- `params_test.go` holds each write route to the query parameters it reads.

The routes themselves are recorded on SQLite, PostgreSQL and CockroachDB by the corpus (`internal/corpus/wire/wire.go`, `testdata/sdk_wire.json`), which both SDKs replay, and replayed through the bare routes and quarryhttp in two encodings (`quarry/exchange/exchangetest`).

On every engine, the corpus (`internal/corpus/updates/conditional.go`) holds `Conditional` to:

- one writer of many under one `If-Match`;
- refusing a tag the row has left, whether another writer changed its columns or its memberships alone;
- the routes' `If-Match` and `If-None-Match`, with `Digest`, with an application's tagger and with none.

It holds every write route under `WithTransaction` (`internal/corpus/updates/application_transaction.go`) to:

- keeping the application's row and the write together or neither, in the provider's transaction and in the driver's own;
- giving the application the operation, the scope and the rows, whatever `Prefer` asks;
- running the application's function again for each attempt, and keeping the last attempt's rows alone.
