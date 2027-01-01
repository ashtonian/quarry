# How the example server is built

How [`examples/server`](../../examples/server/README.md) serves a quarry resource over `net/http`: what each part of it does, the path a request takes, its typed queries, its OpenAPI document, and how it authenticates and authorizes. Read it as the recipe for a service of your own.

Running it is in [the example's README](../../examples/server/README.md#quick-start), and operating it in [operate the example server](../operations/example-server.md).

## The parts of the server

```mermaid
flowchart LR
    client["HTTP client"] -->|"Send a list, schema, read or write request with a bearer token"| server["examples/server [Service]<br/>Resource API on a quarry provider"]
    server -->|"Return JSON, CBOR or MessagePack, or a native error envelope"| client
    server -->|"Parameterized SQL"| db[("SQLite (embedded), PostgreSQL or CockroachDB")]
    scraper["Prometheus"] -->|"Scrape GET /metrics on the metrics address"| server
```

### Entry points


- `main` reads the command line: `serve`, the command run when none is named, loads settings and runs the HTTP server; `token` prints a bearer token.
- `openDB` opens the configured database through `quarryprovider.Open`, handing it `quarrysql.Choice`, `quarrypgx.Choice` and `quarrycrdb.Choice`, each with the metrics' stage observer. It builds the resources on its provider once (`newCatalog` binds the model `catalogmodel.Define` declares: suppliers, and products related to them), creates missing tables and indexes, checks the database catalog (`Provider.Check`), then inserts missing seed rows.
- `newServer` builds the products' routes (`exchange.Routes`, every verb the products serve: list, facets, get, create, replace, update, delete and restore, live products tagged by `rowtag.Version`) and the schema routes (`exchange.SchemaRoutes`). It mounts them through a `quarryhttp.Binding`, each behind the bearer token check (`authenticate`).
- `serve` binds the API's address and the metrics endpoint's (`--metrics-addr`), then serves both ([Metrics](../operations/example-server.md#metrics)).

### Exit points

Parameterized SQL goes to SQLite, PostgreSQL or CockroachDB; JSON pages, schema documents, facets and native error envelopes go to the HTTP client, in CBOR or MessagePack where its `Accept` prefers one; the stages, verdicts and pool statistics go to a Prometheus scrape of `GET /metrics`.

## Request flow

```mermaid
sequenceDiagram
    participant C as HTTP client
    participant H as examples/server
    participant R as quarry.Resource
    participant DB as SQLite, PostgreSQL or CockroachDB
    C->>H: GET /api/products?…, QUERY /api/products or POST /api/products/query with JSON, CBOR or MessagePack, and a bearer token
    H->>H: authenticate: the token's principal (tenant, user, role), or 401 E2139
    H->>R: exchange's list route: ParseList or ParseListRequest
    H->>R: List(ctx, request, Scope{Tenant})
    R->>DB: page, count and facet statements under the tenant floor, then include statements
    DB-->>R: Rows, scanned through the resource's row contract
    R-->>H: Page
    H-->>C: JSON, CBOR or MessagePack page
```

### Request inputs and failures

- **What a request supplies:** An HTTP list request supplies its parameters in a GET's query string or an `application/json`, `application/cbor` or `application/msgpack` body on QUERY or POST; the scope comes from the verified token alone.
- **What it answers:** Database rows become a typed page and cursor metadata.
- **What fails:** A request whose token is missing, invalid or expired is 401 `E2139` before anything is parsed. Query validation returns the native Parse error. Sending list parameters in the query string of a body request gives E2067. An unsupported content type gives 415 E2123. A body over the resource's list body limit (80 KiB at the default limits) is 413 E2136, read no further. Database execution and page construction errors reach the HTTP error boundary.
- **What it runs on:**
  - The request's context, carrying `--request-timeout`, flows to database execution.
  - The Resource compiles the request for its provider's dialect, runs the statements on the provider's database, and owns grammar and page construction.
  - An update runs in one transaction, on SQLite begun IMMEDIATE, as `quarrysql.Open` opens it, and is run again after a serialization failure or deadlock within `db.cockroachdb.max_attempts` on CockroachDB and `db.postgres.max_attempts`, 1 by default, on PostgreSQL.
  - A write of one product runs in one transaction that reads the row under its lock, holds it to the request's `If-Match`, and writes it. A deleted row has no tag. See the [restore example](../../examples/server/README.md#walkthrough) for the precondition.
  - A patch answers every target row it matched: those it wrote and those it left as they were.

## Authentication and authorization

The token is the example's own minimal scheme, there to show how an authenticated identity becomes quarry's `Scope`: the seam, not a product. A real service uses its own authentication, verifying its identity provider's credentials (OIDC tokens, mTLS, API keys) where `authenticate` verifies these, and keeps the rest.

- **The token** is `v1.<claims>.<mac>`: the claims `{"tenant", "sub", "role", "exp"}` as base64url JSON, and the HMAC-SHA256 of `v1.<claims>` under `auth.signing_key`, compared in constant time (`hmac.Equal`). A token is at most 1 KiB; its claims are read strictly, an unknown claim refused; the tenant and user are 1 to 64 of `a-z`, `0-9`, `-` and `_`; it is refused from its `exp` on. `token` prints one, valid for `--ttl` (an hour by default).
- **The tenant** is the token's alone, never the request's:
  - `authenticate` puts the verified principal on the request's context, and every list, facet and patch runs under the `quarry.Scope{Tenant: …}` `scopeOf` reads from it, so no route runs without one.
  - That scope is the tenant floor of both resources (`quarry.TenantColumn("tenant_id")`), the `supplier` relation's included, and a create's tenant column, which the scope fills and no body names.
  - Another tenant's product is not found, for a read and every write alike, and no request names a tenant.
- **The role** decides what a create, replace or patch body may write: `editor` every writable path, `pricing` `/price` alone.
  - It decides through `quarry.WithPatchConstraints`, which `exchange.WithPatchOptions` hands each body, with a policy `patch.PatchPolicyFromWritableFields` builds from the resource's patch schema (`writePolicies`), so a path added to `Product` is forbidden to `pricing` until it is granted.
  - A forbidden path is 422 `E2084`, refused before any statement runs, so `pricing` creates no product. A replace it sends names `price` alone and keeps the rest of the row ([a replace under a policy](policies.md#a-replace-under-a-policy)).
  - A delete and a restore carry no body, and any role sends them.
- **The answer** to a request that is not authenticated is 401 `E2139` with `WWW-Authenticate: Bearer realm="quarry-example"`, adding `error="invalid_token"` when the request carried a token that did not verify (RFC 6750 §3) and `error_description="the token has expired"` when it had expired. `authenticate` hands `exchange.Unauthenticated` to the binding, which writes the answer.

### The token command

The `token` command:

| Flag | Type | Default | Purpose |
|---|---|---|---|
| `--tenant` | string, required | none | Tenant every request with the token is held to |
| `--user` | string, required | none | The token's holder, which the request log names as `user_id` |
| `--role` | `editor` or `pricing` | `editor` | What the holder's create, replace and patch bodies may write |
| `--ttl` | duration, positive | `1h` | How long the token is valid |
| `--config` | path | none | Settings file holding `auth.signing_key`, read beneath the environment |

## Typed server queries

The generator (`cmd/generate`) and the running server use the same product and supplier definitions, so the catalogs the server's queries are written with are generated from the model it binds. [Generated files](../../examples/server/README.md#generated-files) has the command that refreshes them and the check that holds them current.

```go
books := products.Query().Where(productsq.Category.Eq("books")).OrderBy(productsq.Price.Desc())
type Summary struct {
	Name string `json:"name"`
}
page, err := books.Take(2).Into[Summary]().Page(ctx, scope)
```

The integration test runs this projection, exact count, terms and range facets, and an update using the generated patch on each provider. Its supplier predicate uses the generated relation from the same model, for example `productsq.Supplier.Is(suppliersq.Country.Eq("DE"))`.

## OpenAPI

`GET /openapi.json` serves the routes as an OpenAPI 3.1 document, which [`quarryopenapi`](../../quarryopenapi/README.md) builds once at startup from the route tables the server mounts and the registry's schema documents (`openAPIDocument` in `server.go`). It describes:

- The products' routes at `/api/products`.
- The schema routes at `/api`.
- The example's own refusal beside quarry's (`apiRefusals`: 401 `E2139` with its `WWW-Authenticate` challenge), which its authentication answers and no route table states.

The failures the binding answers (400 `E2125`, 499 `E2126`, 500 `E2129` and `E2130`, 503 `E2128` with `Retry-After`, 504 `E2127`) are quarry's, and `quarryopenapi` states them itself. The example adds the bearer security scheme and requires it on every operation; the document is served without one, since it describes the API's shape, which every tenant shares. `openapi.json` in this directory is the document as served.

`internal/productsapi` is a Go client [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) generates from `openapi.json` (`go tool oapi-codegen`, run by the package's `go:generate` line): the client a language quarry has no SDK for gets from the document alone. Its integration test:

- Lists, pages by the query string and by a body, filters by the JSON filter and the flat parameters, creates, merge-patches and gets a product on each database through it.
- Writes and reads back a product's `parts`, whose type holds itself and is one generated type for each use (`Part`, `PartCreate`, `PartReplace`: [application types](../reference/openapi-document.md#application-types)).
- Reads a 404's code from the generated problem type.

The generated client uses POST for body lists. The 3.1 QUERY extension becomes a native operation through `UseOpenAPI32` for exchange validation. Both document versions are validated.

- **The served document is the committed one.** `TestOpenAPI_TheDocumentIsRendered` compares what `GET /openapi.json` serves with `openapi.json`; after a change to the routes, regenerate it and then the client ([generated files](../../examples/server/README.md#generated-files)). `make quarry-openapi-client-check` from the repository root regenerates the client into a temporary directory and fails on any difference.
- **The test server's HTTP client validates JSON exchanges under `/api/`.** Its [validator](https://github.com/pb33f/libopenapi-validator) checks responses and accepted requests against the served document. `TestWalkthrough` uses a separate client to replay the README examples. `TestServer_ServesEveryRouteItsREADMEDocuments` checks the route table.
  - A query parameter or header the document does not declare fails, as does a body or answer its schema refuses.
  - `TestOpenAPI_ValidationRefusesWhatTheDocumentDoesNot` shows the check is not vacuous: the same exchanges fail against a document that types an answer's member otherwise, or leaves out a parameter the server reads.
- **quarry's recorded wire exchanges validate.** Every exchange of quarry's SDK wire fixture (`testdata/sdk_wire.json`), the one its SDKs are held to, validates against the document of the routes it was recorded through (`testdata/sdk_wire_openapi.json`), and a tampered copy of each does not.

The document describes the JSON encoding alone: a CBOR or MessagePack request or answer (`Accept: application/cbor`, `application/msgpack`) is the same data model in another encoding, which neither the document nor the validator covers.
