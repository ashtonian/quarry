# quarry/quarryopenapi

Quarry's HTTP routes as an [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.1) document. `Build` reads the route tables an application mounts ([`exchange.Routes`](../exchange/README.md), `exchange.SchemaRoutes`) and the schema documents its registry holds, and returns a `Document` describing every route: its parameters, request bodies, answers, header fields and the problem codes each status answers. A client generator, a gateway or a validator reads the contract from it without quarry's SDKs. `Handler` serves it.

The document is read from the same tables the routes serve, never restated by hand: a route the table holds is described, and a route the document describes is one the table holds. Its Schema Objects are JSON Schema draft 2020-12, OpenAPI 3.1's dialect.

## Quick start

```go
info := quarryopenapi.Info{Title: "Catalog API", Version: "1"}
doc, err := quarryopenapi.Build(info, registry,
	quarryopenapi.Resource("/api/products", products, productRoutes),
	quarryopenapi.Schemas("/api", schemaRoutes),
	quarryopenapi.Refusals(
		quarryopenapi.Refusal{Status: http.StatusUnauthorized, Code: quarryerr.CodeUnauthenticated.String(), Message: "a bearer token is required"},
	),
)
// …
doc.Components.SecuritySchemes = map[string]*quarryopenapi.SecurityScheme{
	"bearer": {Type: "http", Scheme: "bearer"},
}
doc.Security = []quarryopenapi.SecurityRequirement{{"bearer": {}}}
openAPI, err := quarryopenapi.Handler(doc)
// …
mux.Handle("GET /openapi.json", openAPI)
```

`productRoutes` and `schemaRoutes` are the tables the application mounts (`quarryhttp.Binding.Mount`) at the same paths, and `registry` holds every described resource's schema document and every relation target's. The [server example](../docs/guides/example-server.md#openapi) serves its document this way, validates every exchange of its integration tests against it, and generates a Go client from it with oapi-codegen.

## Where to start

- **Reference:** [the OpenAPI document](../docs/reference/openapi-document.md): what it describes, how application types are named, and where it says less than the server.
- **The routes it reads:** [HTTP routes](../docs/reference/http-routes.md), built by [`exchange`](../exchange/README.md) and mounted by [`quarryhttp`](../quarryhttp/README.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryopenapi). Every exported name's rules are in its doc comment.
- **A complete server:** the [server example](../docs/guides/example-server.md#openapi) serves its document, validates its exchanges against it and generates a Go client from it.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from |
|---|---|
| Describe the mounted routes | `Build`, `Info`, `Resource`, `Schemas` |
| Name a resource's components and operation IDs | `Named` |
| Name the component of a type the rows' documents hold | `TypeName` |
| Document the application's own refusals | `Refusals`, `Refusal` |
| Extend the document before serving it | `Document`, `Components`, `SecurityScheme`, `SecurityRequirement`, `Server`, `Tag`, `PathItem`, `Operation`, `Schema`, `RefTo`, `Boolean` |
| Emit OpenAPI 3.2 with a native `query` field | `Document.UseOpenAPI32` |
| Serve it | `Handler`, `DocumentMediaType` |

## Configuration

`quarryopenapi` reads no environment. `Build(info, reg, parts...)` takes:

| Input | Type | Default | Description |
|-------|------|---------|-------------|
| `info` | `Info` | required | The document's `info`: `Title` and `Version` are required (`ErrBuild` otherwise); `Summary` and `Description` optional |
| `reg` | `*exchange.SchemaRegistry` | required | Holds the schema document of every resource a `Resource` part names and of every relation's target, whose filter a relation's condition refers to. A resource registered with views (`exchange.RegisterResourceViews`) is described open |
| `Resource(path, res, routes, opts...)` | `Part` | none | `res`'s routes as `exchange.Routes` built them, mounted at `path`. Each resource is described once |
| `Named(name)` | `ResourceOption` | the row type's name, or the table's when the type has none an identifier holds | The stem of the resource's component names and operation IDs: `Product`, `ProductFilter`, `listProduct`. `Build` rejects duplicate component names and operation IDs. Use `Named` to give one resource a different stem |
| `Schemas(path, routes)` | `Part` | none | The schema routes as `exchange.SchemaRoutes` built them, mounted at `path`. At most once |
| `Refusals(refusals...)` | `Part` | none | The application's own refusals, which every described operation may answer beside quarry's: what its scope function, error handler and middleware answer (`exchange.Unauthenticated`, `exchange.Forbidden`, a rate limit, a readiness it reports itself) |
| `TypeName[T](name)` | `Part` | the Go type's name | The stem of the components of `T`, a type the rows' documents hold: `name`, `nameCreate`, `nameReplace` ([application types](../docs/reference/openapi-document.md#application-types)). A pointer names the type it points to. Give it where `Build` refuses two names that meet, or to keep a component's name when the Go type is renamed |

More on two of those inputs:

- `reg`: a resource registered with views is described open: its filter admits members the base document does not declare, and its `sort`, `facets` and `fields` parameters any name.
- `Refusals`: the failures the binding answers are quarry's, and documented without it ([what the document describes](../docs/reference/openapi-document.md#what-the-document-describes)). Each `Refusal` is a `Status` from 400 to 599, a `Code` of `E` and four digits, a `Message` for the documentation and the `Headers` it sends (`WWW-Authenticate`, `Retry-After`).

`Handler(doc)` encodes the document once; it takes no options.

## When it fails

- **`Build` runs once, at startup.** Build the document beside the routes, from the same tables, and fail startup on its error: an error is a defect in the wiring (a resource missing from the registry, two resources with one name), never a request's.
- **A client generator produced types that do not match the answers**: check the document was built from the tables the server mounts, at the paths it mounts them. A route mounted under another path than its `Resource` part names is described at the wrong path.
- **A refusal code a client sees is missing from the document**: the application's error handler or middleware answered it. Add it with `Refusals`.
- **A generated client has a `499` response on every resource operation**: it is E2126, the answer to a request whose context was cancelled, which a client reads only from a server that cancels requests itself.
- **`TestRouteKinds_DocumentEveryCodeTheirRoutesRaise` fails**: a route answered a code its kind's list in `routes.go` (`routeKind.codes`) lacks, or the list names a code no request in `routes_test.go` provokes. Add the code to the list with the request that provokes it, or remove it; a code a route answers only once it has read rows is stated there with why, since the test's providers hold none.
- **`Build` refuses with "answers N with other codes than another … route"**: two routes of one verb disagree on a status's codes, which the shared response component cannot describe. This is a defect in quarry's code tables; report it.
- **Clients refetch the document**: they should send `If-None-Match` with the `ETag`; the handler answers 304. The tag changes only when the encoded document does.
- **A validator refuses an answer of a resource with views**: check the resource is registered with `exchange.RegisterResourceViews`, which `Build` reads to describe it open.

## Security

- The document describes the API's shape, not its data: no row, tenant or credential is in it.
- It does list every route, parameter, field, relation and error code the described resources serve, so serve it where that disclosure is acceptable; a server that mounts it without authentication (as the example does) publishes the API's surface to anyone who can reach it.
- Field-level hiding is the resources': a field the schema document does not expose is absent from this one too.
- The application states its own security schemes and requirements (`Components.SecuritySchemes`, `Document.Security`); `Build` states none.

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | The package documentation |
| `openapi.go` | `Document`, `UseOpenAPI32` and the OpenAPI objects (`Info`, `Server`, `Tag`, `SecurityRequirement`, `PathItem`, `Operation`, `Parameter`, `RequestBody`, `MediaType`, `Response`, `Header`, `Components`, `SecurityScheme`, `Schema`, `Types`), their encoding and decoding, `Boolean`, `RefTo`, `Version` |
| `build.go` | `Build`, `Part`, `Resource`, `Named`, `Schemas`, `Refusals`, `Refusal`, `ErrBuild`: parts read, components named, paths joined |
| `routes.go` | Each route's kind from exchange's table, its operation ID, the quarry codes it answers and the failures a binding answers for it |
| `operations.go` | Each operation: parameters, bodies, answers, header fields, and its refusals as shared component responses |
| `components.go` | The shared components and each resource's: read shape and `x-quarry`, row, page, bodies, patches, answers |
| `filter.go` | The filter grammar as JSON Schema: each field's operators and operands, logical and relation conditions, array elements, geo operands |
| `values.go` | A schema document field's value as JSON Schema: scalar types, quoted numbers, decimals, documents, arrays |
| `shapes.go` | A row type's members as JSON Schema, from its Go types, each named type a component |
| `types.go` | `TypeName`, the names application types take as components, and whose each component name is |
| `handler.go` | `Handler`, `DocumentMediaType`: the document served with its `ETag` |
| `oas_test.go` | Validation against the OAS 3.1 schema and dialect in `testdata/oas3.1` |
| `document_test.go` | Every route described, refusals and their statuses, the application's refusals, what `Build` refuses, `Handler` |
| `routes_test.go` | Each kind of route's codes held to what its routes answer, each code provoked through a route |
| `bodies_test.go` | Body schemas held to the create, replace and patch conformance corpora |
| `filter_test.go` | Filter schemas held to the filter conformance corpus |
| `shapes_test.go` | Where a shape admits null, and the schema document's components held to its golden document at every depth |
| `types_test.go` | Application types described once, held to their rules at every depth, and named; the names `Build` refuses |
| `wire_integration_test.go` | The SDK wire fixture's document, `testdata/sdk_wire_openapi.json` |
| `testdata/oas3.1/` | The OpenAPI Initiative's OAS 3.1 schema, base schema, dialect and meta-schema |

### Dependencies and tests

- **Runtime dependencies:** none beyond the quarry module, `gowalker` and the standard library.
- **Imports:** `quarry`, `quarry/exchange`, `quarry/client`, `quarry/core`, `quarry/quarryerr`, `quarry/filter`, `quarry/patch`, `gowalker`, standard library.
- **Imported by:** `quarry/examples/server`.
- **Standards:** [OpenAPI 3.1.1](https://spec.openapis.org/oas/v3.1.1), [JSON Schema 2020-12](https://json-schema.org/draft/2020-12).
- **Test dependencies:** the tests validate documents with `github.com/santhosh-tekuri/jsonschema/v6` against the OpenAPI Initiative's published OAS 3.1 schemas, vendored in `testdata/oas3.1` as published at their `$id`s (`https://spec.openapis.org/oas/3.1/schema/2026-11-05`, `schema-base/2026-11-05`, `dialect/2024-11-10`, `meta/2024-11-10`) under the Apache License 2.0 of the [OpenAPI Specification repository](https://github.com/OAI/OpenAPI-Specification). A newer published revision replaces the files in the same change that updates their names.

```sh
go test -tags=unit ./quarryopenapi                 # documents, handler, refusals and each route's codes, body and filter schemas
go test -tags=integration ./quarryopenapi          # the SDK wire fixture's document
go test -tags=integration -run TestWireDocument ./quarryopenapi -update   # rewrite testdata/sdk_wire_openapi.json
```

The unit tests:

- Hold every built document to the OAS 3.1 schema and its JSON Schema dialect.
- Hold each kind of route's codes (`routes.go`) to what its routes answer.
- Hold the body and filter schemas to quarry's conformance corpora: every body and filter the parsers accept validates, and every one they refuse for its shape does not.

The integration test renders the document of the routes `testdata/sdk_wire.json` was recorded through to `testdata/sdk_wire_openapi.json`. The [server example](../docs/guides/example-server.md#openapi):

- Replays every recorded exchange against that document with an independent validator (libopenapi-validator).
- Validates each exchange of its own integration tests against the document it serves.
- Fails when its generated client (`make quarry-openapi-client-check`) is stale.
