# quarry/examples/server

Serve a seeded, tenant-scoped product API from the database its settings name: an in-memory SQLite database by default, PostgreSQL or CockroachDB.

The example exercises:

- Resource lists over each transport (a GET query string, or, for a filter too large for a URL, the same request as a JSON body in a POST to the collection's `/query` or a QUERY of the collection), relation filters (`{"supplier":{"$is":{"country":"DE"}}}`), keyset pages, schema discovery and facets.
- Get, replace, Merge Patch, soft delete and restore for one product. Live rows carry an `ETag` for conditional writes. See [restore](#walkthrough) for the deleted row's precondition.
- The create, Merge Patch and delete of one product or a batch.

Each request is held to the tenant its bearer token names, and each create, replace and patch body to its holder's role.

[`quarryprovider`](../../quarryprovider/README.md) opens the provider the `db` settings name, once at startup, among the three the binary links ([`quarrysql`](../../quarrysql/README.md) for SQLite, [`quarrypgx`](../../quarrypgx/README.md) for PostgreSQL, [`quarrycrdb`](../../quarrycrdb/README.md) for CockroachDB), and the resources run every request on it. The handlers, the resources and the answers are the same on each.

The example serves every route the TypeScript SDK calls ([server contract](../../sdk/ts/README.md#server-contract)) and the Go resource client [`quarry/client/quarryclient`](../../client/quarryclient/README.md) sends, a readiness probe, and the API's [OpenAPI 3.1 document](../../docs/guides/example-server.md#openapi), from which a client in any language is generated.

It is also the complete recipe for serving a quarry resource over `net/http`: shared resource definitions (`internal/catalogmodel`) and their provider binding (`catalog.go`), an authenticated tenant scope (`auth.go`), and the routes [`quarry/exchange`](../../exchange/README.md) builds from them, mounted by [`quarryhttp`](../../quarryhttp/README.md) behind the bearer token check, with the application's error handling (`server.go`). The example writes no handler of its own but the readiness probe. Its [walkthrough](#walkthrough) is the README's and the tests' alike: `TestWalkthrough` runs every step on every provider.

## Quick start

From this directory (`examples/server` in a repository checkout), a module outside the repository's Go workspace, so with `GOWORK=off`. Every `/api` route takes a bearer token, which the server signs with `auth.signing_key` and its `token` command prints:

```bash
GOWORK=off go build -o server .
export QUARRY_SERVER_AUTH_SIGNING_KEY=$(openssl rand -hex 32)
./server --addr 127.0.0.1:8080 &
TOKEN=$(./server token --tenant acme --user ana --role editor)
curl -H "Authorization: Bearer $TOKEN" 'http://127.0.0.1:8080/api/products?category=books&sort=-price&page_size=2'
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"filter":{"category":"books"},"sort":"-price","page_size":2}' \
  http://127.0.0.1:8080/api/products/query
```

The second request sends the same list as a POST body. The equivalent [QUERY](../../docs/reference/http-requests.md#http-query) goes to the collection directly.

```sh
curl -X QUERY -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"filter":{"category":"books"},"sort":"-price","page_size":2}' \
  http://127.0.0.1:8080/api/products
```

On PostgreSQL 19, the database selected by the environment (the `db` and `auth` settings have no flags, so a DSN's password and the signing key stay out of the process list and shell history):

```bash
docker run -d --name quarry-example-pg -e POSTGRES_PASSWORD=example -p 127.0.0.1:5432:5432 postgres:19
QUARRY_SERVER_DB_PROVIDER=postgres \
QUARRY_SERVER_DB_POSTGRES_DSN='postgres://postgres:example@127.0.0.1:5432/postgres?sslmode=disable' \
QUARRY_SERVER_DB_POSTGRES_STATEMENT_TIMEOUT=6s \
QUARRY_SERVER_DB_POSTGRES_IDLE_IN_TRANSACTION_SESSION_TIMEOUT=6s \
./server --addr 127.0.0.1:8080
```

On CockroachDB, one insecure node for a local trial:

```bash
docker run -d --name quarry-example-crdb -p 127.0.0.1:26257:26257 cockroachdb/cockroach:v26.4.3 start-single-node --insecure
QUARRY_SERVER_DB_PROVIDER=cockroachdb \
QUARRY_SERVER_DB_COCKROACHDB_DSN='postgresql://root@127.0.0.1:26257/defaultdb?sslmode=disable' \
QUARRY_SERVER_DB_COCKROACHDB_STATEMENT_TIMEOUT=6s \
QUARRY_SERVER_DB_COCKROACHDB_IDLE_IN_TRANSACTION_SESSION_TIMEOUT=6s \
./server --addr 127.0.0.1:8080
```

The two timeouts bound the server's side of a request just above `request_timeout` (`5s`) ([server-side bounds](../../docs/operations/limits.md#server-side-bounds)):

- `statement_timeout` ends a statement the server is still running for a request the client has given up on.
- `idle_in_transaction_session_timeout` ends a session left in an open transaction, releasing its locks.

Raise them with `request_timeout`.

The settle timeout (`settle_timeout`, `10s`) bounds each `COMMIT` on both databases. PostgreSQL lifts `statement_timeout` before it commits, so it never cuts a `COMMIT` short.

CockroachDB times a `COMMIT` by `statement_timeout` too and answers one it cuts short with `57014` whether or not the commit took effect. The server answers that as `E2129` (the outcome unknown), as it answers a `COMMIT` the settle timeout cuts short: the client reads the rows back before it sends the request again.

Startup creates the `suppliers` and `products` tables when they are missing, with indexes that lead with the tenant (on PostgreSQL a GIN index and on CockroachDB an inverted index on `labels`, the index its `indexed` tag declares).

It checks the resources against the tables (`Provider.Check`), and then inserts the demonstration rows they do not hold. So a database that persists — PostgreSQL, CockroachDB, or SQLite at a file path such as `QUARRY_SERVER_DB_SQLITE_DSN=./products.db` — keeps the changes made to them across restarts.

Startup alters no table it finds. A `products` table from before the `version`, `deleted_at` or `parts` column stops startup, before any row is written, with `quarry: products: table products: column parts: the table has no such column` for each it lacks (`quarry.ErrColumnNotFound`). Drop the table, or add the columns, and start again.

The seed holds two tenants. `acme` has ten products from three suppliers: `s01` in Germany (`p01`, `p03`, `p05`, `p09`), `s02` in France and `s03` in the United States. `globex` has three products, `p11` to `p13`, from a German and a Japanese supplier; no request of `acme`'s reaches them.

## Where to start

- **Try the API.** Follow the [walkthrough](#walkthrough). The test builds HTTP requests from the curl examples and checks the responses. The [route table](#routes) covers the full API.
- **The routes it serves:** [routes](#routes).
- **How it is built:** [how the example server is built](../../docs/guides/example-server.md): its parts, the path of a request, authentication and authorization, typed queries and the OpenAPI document.
- **Operate it:** [operate the example server](../../docs/operations/example-server.md): troubleshooting, failure modes, logging and shutdown, metrics.
- **Build your own:** [integrate quarry](../../docs/guides/integrate.md), the [HTTP routes](../../docs/reference/http-routes.md) and the [Operate the HTTP binding](../../docs/operations/http-binding.md).
- **Call it:** the [TypeScript SDK](../../sdk/ts/README.md) and the [Go resource client](../../client/quarryclient/README.md).
- **Everything else:** the [documentation index](../../docs/README.md).

## Walkthrough

A session against a fresh server, the same on every database: `TestWalkthrough` reads this section and runs it, the setup through the server's own entry point and token command, then every step in order, holding each answer to the status in the step's comment and the body below it. A step changes what the next ones see. Add `-i` to a command to see its status line and headers.

```bash
GOWORK=off go build -o server .
export QUARRY_SERVER_AUTH_SIGNING_KEY=$(openssl rand -hex 32)
./server --addr 127.0.0.1:8080 &
API=http://127.0.0.1:8080
ACME_EDITOR=$(./server token --tenant acme --user ana --role editor)
ACME_PRICING=$(./server token --tenant acme --user pat --role pricing)
GLOBEX_EDITOR=$(./server token --tenant globex --user gus --role editor)
```

**A relation filter, with facets and the total.** `acme`'s products from German suppliers, two to a page, newest first (the `created_at` default). The `supplier` relation filters by the supplier's own fields; globex's German supplier is not `acme`'s, so its products are not among them. The facets count the whole match, not the page.

```bash
curl -sS -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/json' \
  -d '{"filter":{"supplier":{"$is":{"country":"DE"}}},"facets":["category"],"include_total":"exact","page_size":2}' \
  "$API/api/products/query" # 200
```

```json
{
  "items": [
    {"id": "p09", "supplier_id": "s01", "name": "Desk Lamp", "category": "home", "price": 55, "labels": {}, "created_at": "2026-01-01T08:00:00Z", "version": 1, "deleted_at": null},
    {"id": "p05", "supplier_id": "s01", "name": "Running Shoes", "category": "clothing", "price": 120, "labels": {"sizes": [40, 41, 42]}, "created_at": "2026-01-01T04:00:00Z", "version": 1, "deleted_at": null}
  ],
  "page_info": {
    "has_next_page": true,
    "has_prev_page": false,
    "end_cursor": "gqFnzgAAAAShcIGhZpKDoW6qY3JlYXRlZF9hdKF2vjIwMjYtMDEtMDFUMDQ6MDA6MDAuMDAwMDAwMDAwWqFkpGRlc2ODoW6iaWShdqNwMDWhZKRkZXNj",
    "total_count": 4
  },
  "facets": {
    "category": [
      {"key": "electronics", "count": 2},
      {"key": "clothing", "count": 1},
      {"key": "home", "count": 1}
    ]
  }
}
```

**The next page.** The same filter and the page's `end_cursor`: a keyset seek past `p05`, the same on every database, so the cursor above is the one each answers.

```bash
curl -sS -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/json' \
  -d '{"filter":{"supplier":{"$is":{"country":"DE"}}},"page_size":2,"cursor":"gqFnzgAAAAShcIGhZpKDoW6qY3JlYXRlZF9hdKF2vjIwMjYtMDEtMDFUMDQ6MDA6MDAuMDAwMDAwMDAwWqFkpGRlc2ODoW6iaWShdqNwMDWhZKRkZXNj"}' \
  "$API/api/products/query" # 200
```

```json
{
  "items": [
    {"id": "p03", "supplier_id": "s01", "name": "USB-C Hub", "category": "electronics", "price": 45, "labels": {"brand": "volt"}, "created_at": "2026-01-01T02:00:00Z", "version": 1, "deleted_at": null},
    {"id": "p01", "supplier_id": "s01", "name": "Gaming Laptop", "category": "electronics", "price": 1299.99, "labels": {"brand": "zephyr", "refurb": false}, "created_at": "2026-01-01T00:00:00Z", "version": 1, "deleted_at": null}
  ],
  "page_info": {
    "has_next_page": false,
    "has_prev_page": true,
    "start_cursor": "gqFnzgAAAAShcIKhZpKDoW6qY3JlYXRlZF9hdKF2vjIwMjYtMDEtMDFUMDI6MDA6MDAuMDAwMDAwMDAwWqFkpGRlc2ODoW6iaWShdqNwMDOhZKRkZXNjoXLD"
  }
}
```

**Facets alone.** A list for no rows, `page_size=0`, counts without reading a page: its `items` are empty. A belongs-to relation facets through its foreign key: `acme`'s products by supplier.

```bash
curl -sS -H "Authorization: Bearer $ACME_EDITOR" "$API/api/products?facets=supplier_id&page_size=0" # 200
```

```json
{
  "items": [],
  "page_info": {"has_next_page": false, "has_prev_page": false},
  "facets": {
    "supplier_id": [
      {"key": "s01", "count": 4},
      {"key": "s02", "count": 3},
      {"key": "s03", "count": 3}
    ]
  }
}
```

**A patch.** The `pricing` role writes a price; the answer is the product as the update left it, one version on.

```bash
curl -sS -X PATCH -H "Authorization: Bearer $ACME_PRICING" -H 'Content-Type: application/merge-patch+json' \
  -d '{"price":17.5}' "$API/api/products/p04" # 200
```

```json
{
  "updated": [
    {"id": "p04", "supplier_id": "s02", "name": "Cotton T-Shirt", "category": "clothing", "price": 17.5, "labels": {}, "created_at": "2026-01-01T03:00:00Z", "version": 2, "deleted_at": null}
  ]
}
```

**A value the field refuses.** `category` is an enum; the patch is refused before any statement runs.

```bash
curl -sS -X PATCH -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/merge-patch+json' \
  -d '{"category":"toys"}' "$API/api/products/p04" # 422
```

```json
{
  "code": "E2077",
  "message": "invalid value for path '/category': value \"toys\" is not one of: electronics, clothing, books, home",
  "path": "/category",
  "details": {"field": "category"}
}
```

**No credential.** Every `/api` route needs a bearer token; the answer carries `WWW-Authenticate: Bearer realm="quarry-example"`.

```bash
curl -sS "$API/api/products" # 401
```

```json
{"code": "E2139", "message": "the request is not authenticated"}
```

**Another tenant's product.** `globex`'s editor names `acme`'s `p04`: the tenant floor reaches no such row, so it is not found, as a product that does not exist; the answer names neither tenant.

```bash
curl -sS -X PATCH -H "Authorization: Bearer $GLOBEX_EDITOR" -H 'Content-Type: application/merge-patch+json' \
  -d '{"price":1}' "$API/api/products/p04" # 404
```

```json
{"code": "E2101", "message": "the scope reaches no row with this key"}
```

**A path the role may not write.** The `pricing` role's policy forbids every path but `/price`.

```bash
curl -sS -X PATCH -H "Authorization: Bearer $ACME_PRICING" -H 'Content-Type: application/merge-patch+json' \
  -d '{"name":"Linen Shirt"}' "$API/api/products/p04" # 422
```

```json
{
  "code": "E2084",
  "message": "path '/name' is forbidden by policy",
  "path": "/name",
  "details": {"field": "name"}
}
```

**A product created.** The body names the key, the supplier, set once, and every required member; the labels it leaves out take their default. Quarry writes the creation time from the server's clock (the test runs the walkthrough at `2026-06-01T12:00:00Z`, so a session of your own answers its own time here and in the deletion below), the first version and the live row's NULL deletion time. The answer's `Location` is `/api/products/p14` and its `ETag` `"1"`, the product's version.

```bash
curl -sS -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/json' \
  -d '{"id":"p14","supplier_id":"s02","name":"Linen Shirt","category":"clothing","price":35}' \
  "$API/api/products" # 201
```

```json
{
  "created": [
    {"id": "p14", "supplier_id": "s02", "name": "Linen Shirt", "category": "clothing", "price": 35, "labels": {}, "created_at": "2026-06-01T12:00:00Z", "version": 1, "deleted_at": null}
  ]
}
```

**A replace that names the state it read.** The product written whole: every member a replace writes takes the body's value, and one it leaves out its default. The members it does not write, the key, the supplier and those quarry writes, may be left out, as here, or carry the stored values, so a row a get answered can be put back as it was read with one value changed.

`If-Match` holds the write to version 1; the answer's `ETag` is `"2"`.

```bash
curl -sS -X PUT -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/json' -H 'If-Match: "1"' \
  -d '{"name":"Linen Shirt","category":"clothing","price":32}' \
  "$API/api/products/p14" # 200
```

```json
{
  "updated": [
    {"id": "p14", "supplier_id": "s02", "name": "Linen Shirt", "category": "clothing", "price": 32, "labels": {}, "created_at": "2026-06-01T12:00:00Z", "version": 2, "deleted_at": null}
  ]
}
```

**A write of a state the product has left.** The same `If-Match` again: the product is at version 2, so the patch is refused under the row's lock and nothing is written.

```bash
curl -sS -X PATCH -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/merge-patch+json' -H 'If-Match: "1"' \
  -d '{"price":30}' "$API/api/products/p14" # 412
```

```json
{"code": "E2094", "message": "a precondition the request names does not hold for the target's state"}
```

**A supplier set once.** A replace naming another supplier than the stored one is refused, naming the member.

```bash
curl -sS -X PUT -H "Authorization: Bearer $ACME_EDITOR" -H 'Content-Type: application/json' \
  -d '{"supplier_id":"s01","name":"Linen Shirt","category":"clothing","price":32}' \
  "$API/api/products/p14" # 409
```

```json
{
  "code": "E2092",
  "message": "member \"supplier_id\" is not written by a replace, and its value is not the stored one",
  "path": "/supplier_id",
  "details": {"field": "supplier_id"}
}
```

**A soft delete.** The answer is the product as the delete left it: its deletion time stamped, one version on. Lists and gets no longer reach it.

```bash
curl -sS -X DELETE -H "Authorization: Bearer $ACME_EDITOR" -H 'If-Match: "2"' "$API/api/products/p14" # 200
```

```json
{
  "deleted": [
    {"id": "p14", "supplier_id": "s02", "name": "Linen Shirt", "category": "clothing", "price": 32, "labels": {}, "created_at": "2026-06-01T12:00:00Z", "version": 3, "deleted_at": "2026-06-01T12:00:00Z"}
  ]
}
```

```bash
curl -sS -H "Authorization: Bearer $ACME_EDITOR" "$API/api/products/p14" # 404
```

```json
{"code": "E2101", "message": "the scope reaches no row with this key"}
```

**A restore.** The soft delete returned no `ETag`. To restore the product, omit `If-Match` or send `If-Match: *`. A specific version fails with 412. The restored product has a new tag.

```bash
curl -sS -X POST -H "Authorization: Bearer $ACME_EDITOR" "$API/api/products/p14/restore" # 200
```

```json
{
  "updated": [
    {"id": "p14", "supplier_id": "s02", "name": "Linen Shirt", "category": "clothing", "price": 32, "labels": {}, "created_at": "2026-06-01T12:00:00Z", "version": 4, "deleted_at": null}
  ]
}
```

Stop the server with `kill %1`.

## Routes

Every route but `GET /readyz` and `GET /openapi.json` takes `Authorization: Bearer <token>` and serves the tenant the token names alone; without a token that verifies, it is 401 `E2139`.

`quarryhttp.Binding.Mount` mounts `exchange.Routes` at `/api/products`. The server enables OPTIONS discovery with `quarryhttp.WithQueryDiscovery()`. It mounts `exchange.SchemaRoutes` at `/api`.

The binding speaks JSON, CBOR and MessagePack (`quarryhttp.WithCodec` with httpx's two codecs, which carry the JSON data model):

- An answer is CBOR or MessagePack where `Accept` prefers `application/cbor` or `application/msgpack` (`Vary: Accept`), but JSON, by its `Content-Type`, where it holds a number the encoding does not (in `labels`, an integer beyond 64 bits for MessagePack, or a decimal no float64 holds for CBOR; [encodings](../../docs/reference/http-encodings.md)).
- A list without a `fields` mask has its `created_at` and `deleted_at` in CBOR's binary form. Every other answer has them as text ([why](../../docs/reference/http-encodings.md#values-in-an-encodings-own-form)).
- A body may be sent as `application/cbor`, `application/merge-patch+cbor` or `application/json-patch+cbor`, and as their `msgpack` counterparts, read as the JSON it carries. One the codec does not decode is 400 `E2137`.

| Route | SDK call | Served by |
|---|---|---|
| `GET /api/products` | `list` | `Table.ParseList`, then `Resource.List` under the principal's tenant: the page, with the count and facets when asked; under a `fields` mask `Resource.ListPartial` selects only the masked columns and the page's own, and each product carries the masked members ([field mask](../../docs/guides/response-fields.md#field-mask)) |
| `QUERY /api/products` | `list` with the `QUERY` method | `Table.ParseListRequest` with the GET scope and cursors. Send `If-None-Match` with the page ETag to revalidate |
| `OPTIONS /api/products` | none | 204 with `Allow` and `Accept-Query` for JSON, CBOR and MessagePack |
| `POST /api/products/query` | `list` with the `POST` method | Same document and page as QUERY |
| `GET /api/products?page_size=0&facets=…` | `facets` | The list for no rows: a page with `"items": []` and the facets of the whole match (the total too with `include_total`); `cursor`, `sort`, `fields` or another page parameter beside it is 422 `E2067`, and so is `page_size=0` without facets or the total |
| `GET /api/products/{id}` | `get` | A path parameter per key column; `Table.ParseKey` reads the key, then `Resource.Get` under the principal's tenant: the product, its `ETag` its version, 304 for an `If-None-Match` that names it, or 404 `E2101` for a key that names no live product of the tenant |
| `POST /api/products` | `create` | `Table.ParseCreate` reads one product's body under the role's write policy, then `Resource.Create`: 201 `{"created": [product]}`, its `ETag` and its `Location`, `/api/products/{id}`; a required member left out is 422 `E2090`, a member quarry writes 422 `E2091`, a key another product holds 409 `E2093` |
| `POST /api/products` | `createMany` | The same route given an array: 1 to 100 products created together, or none, 201 `{"created": [...]}` in the body's order with no `ETag` or `Location`; a refusal names its row by `index`, and more than 100 rows is 422 `E2096` |
| `PUT /api/products/{id}` | `replace` | `Table.ParseReplace` reads the product written whole under the role's write policy, then `Resource.Replace(…, key, …)` under the `If-Match` the request names, held to the version under the row's lock: `{"updated": [product]}` and its `ETag` |
| `PATCH /api/products/{id}` | `patch` | `Table.ParseKey` reads the key, `Table.ParsePatchRequest` the patch under the role's write policy, then `Resource.Update(…, quarry.ByKey(key), …)` under the request's `If-Match`: `{"updated": [product]}` and its `ETag`, or 404 `E2101` for a key that names no product of the tenant, one its columns cannot hold included |
| `PATCH /api/products?id[]=…` | `patchMany` | `Table.ParseKey` per `id[]`, `Table.ParsePatchRequest`, `Resource.Update(…, quarry.ByKeys(…), …)` for 1 to 100 keys: `{"updated": [...], "failed": [{"id", "code": "E2101", "message"}]}`; no key is 422 `E2067`, more than 100 422 `E2098` |
| `DELETE /api/products/{id}` | `delete` | `Resource.Delete(…, quarry.ByKey(key), …)` under the request's `If-Match`: the soft delete stamps `deleted_at` and moves the version, `{"deleted": [product]}` as it left the row, which lists and gets no longer reach |
| `DELETE /api/products?id[]=…` | `deleteMany` | `Table.ParseKey` per `id[]`, `Resource.Delete(…, quarry.ByKeys(…), …)` for 1 to 100 keys: `{"deleted": [...], "failed": [{"id", "code": "E2101", "message"}]}`; no key is 422 `E2067`, more than 100 422 `E2098` |
| `POST /api/products/{id}/restore` | `restore` | `Resource.Restore(…, quarry.ByKey(key), …)`: the soft-deleted product live again as the delete left it, `{"updated": [product]}` and its `ETag`; a live product is answered as it is, and a key no product of the tenant holds, deleted or live, is 404 `E2101` |
| `GET /api/schemas/{resource}` | `schema` | The document of `products` or `suppliers`, the relation's target, with its `ETag`, 304 for an `If-None-Match` that names it, or 404 `E2078` |
| `GET /api/schemas` | `schemas` | `{"schemas": [...]}`, every registered resource's document |
| `GET /openapi.json` | none: the API's description | `quarryopenapi.Handler` serving the document `quarryopenapi.Build` describes the routes above by ([OpenAPI](../../docs/guides/example-server.md#openapi)), with no credential: `application/vnd.oai.openapi+json;version=3.1`, its `ETag`, and 304 for an `If-None-Match` that names it |
| `GET /readyz` | none: the readiness probe | The opened provider's `Ping` (`quarryprovider.Database`), its reader's too when one is configured, under the request timeout, with no credential: 200 `{"status": "ready"}`, or 503 `E5003` while the database does not answer |

More on two of those routes:

- `GET /api/products/{id}`: `Resource.Get` runs with the row's `include`, `fields`, `expand` and `fields[<relation>]` as a list's items take them.
- `PUT /api/products/{id}`: a member the replace does not write (the key, the supplier, those quarry writes) may be left out or carry the stored value, and is 409 `E2092` with another. A stale `If-Match` is 412 `E2094`.

The write routes read no query parameter but a batch's `id[]`, and answer any other with 422 `E2067`: a parameter a write ignored, a filter meant to narrow it, would let it write rows the client did not mean to. A get reads only the projection parameters a list's items take.

The item route derives from the resource's key: products, keyed by `id`, are `/api/products/{id}`, and a resource keyed by several columns, `quarry.PrimaryKey("warehouse_id", "sku")`, would be `/api/stock/{warehouse_id}/{sku}` from the same code.

Each key value is a path segment escaped on its own, so the SKU `a/b` travels as `a%2Fb` and stays in its segment: `PATCH /api/stock/w1/a%2Fb`, as the TypeScript SDK's `patch(["w1", "a/b"], …)` sends it, and so on for the get, replace, delete and restore of the row. The binding unescapes each segment, and the route reads it as its column's text (`Table.ParseKey`, an integer column's as decimal digits).

A batch's `id[]` holds one value per row, so `exchange.Routes` builds the batch route only for a key of one column.

Suppliers have no route: they are registered for schema discovery, so a client reads the relation target's fields to build a `supplier` filter, and declare `quarry.Operations()`, so their document offers no verb.

`E5003` (the database does not answer the readiness probe) is the example's own code: whether the process is ready is the application's to say. Every other code is quarry's, the 401 `E2139` its middleware answers through the binding (`exchange.Unauthenticated`) among them ([error codes](../../docs/reference/error-codes.md)).

## Configuration

`pkg/config` owns defaults, the settings file, environment decoding, validation and reloads; Kong supplies explicit command-line overrides. Each source sits above the one before: defaults, the `--config` file, the environment, then the flags given. An omitted flag preserves the environment value.

Environment variables use the `QUARRY_SERVER_` prefix. The file's keys are the settings' names below the prefix, lowercased, the `db` and `auth` settings nested under theirs: `log_level: debug`, `db: {provider: postgres}`.

A `QUARRY_SERVER_` variable that names no setting fails the start, and the error suggests the nearest one; a key of the file that names none fails it too. A variable set to nothing sets nothing: the setting keeps the file's value or its default.

With no settings at all the server listens on `127.0.0.1:8080` over an in-memory SQLite database, and refuses every `/api` request until `auth.signing_key` is set.

### Flags and their environment variables

| Flag | Environment | Type | Default | Purpose |
|---|---|---|---|---|
| `--config` | none | path | none | Settings file, YAML (`.yaml`, `.yml`) or JSON (`.json`); it must exist when named. A change to it, or SIGHUP, reloads the settings, and `log_level` applies live |
| `--log-level` | `QUARRY_SERVER_LOG_LEVEL` | string | `warn` | Minimum log level: `trace`, `debug`, `info`, `warn` or `error`; the `starting` and `log level changed` entries are written at any level |
| `--addr` | `QUARRY_SERVER_ADDR` | string | `127.0.0.1:8080` | HTTP listen address |
| `--metrics-addr` | `QUARRY_SERVER_METRICS_ADDR` | string | `127.0.0.1:2112` | Listen address of the Prometheus metrics endpoint (`GET /metrics`), a listener apart from the API's ([Metrics](../../docs/operations/example-server.md#metrics)) |
| `--request-timeout` | `QUARRY_SERVER_REQUEST_TIMEOUT` | duration, positive | `5s` | Deadline on each request's context, which its database work runs under; a request that outlives it is 504 `E2127`, unless the database answered its transaction first. It bounds the client's wait: set the database's `statement_timeout` just above it in the DSN, as the [Quick Start](#quick-start)'s DSNs do |
| `--shutdown-grace` | `QUARRY_SERVER_SHUTDOWN_GRACE` | duration, positive | `10s` | Drain active requests before forced connection closure |
| `--read-header-timeout` | `QUARRY_SERVER_READ_HEADER_TIMEOUT` | duration, positive | `5s` | Bound header reads |
| `--read-timeout` | `QUARRY_SERVER_READ_TIMEOUT` | duration, positive | `10s` | Bound request reads |
| `--write-timeout` | `QUARRY_SERVER_WRITE_TIMEOUT` | duration, positive | `10s` | Bound response writes |
| `--idle-timeout` | `QUARRY_SERVER_IDLE_TIMEOUT` | duration, positive | `60s` | Bound idle keep-alive connections |
| `--max-header-bytes` | `QUARRY_SERVER_MAX_HEADER_BYTES` | integer, positive | `65536` | Bound a request's line and headers together, its URL among them; a longer one is 431 before any handler runs ([list bounds](../../docs/operations/limits.md#a-list-in-a-url)) |

Past `--request-timeout` the database's verdict still wins: when the database answered the request's transaction first, a commit whose outcome is unknown is still 500 `E2129`, and an abort to keep transactions serializable 503 `E2128`, since a COMMIT settles past the deadline (`settle_timeout`).

### Authentication and database settings

The authentication and database settings have no flags: set them in the environment or the settings file. Each takes a restart.

| Setting | Environment | Type | Default | Purpose |
|---|---|---|---|---|
| `auth.signing_key` | `QUARRY_SERVER_AUTH_SIGNING_KEY` | string, secret | none | HMAC-SHA256 key bearer tokens are signed and verified with, as hex: at least 32 bytes (64 digits), as `openssl rand -hex 32` prints. Unset, the server starts and refuses every `/api` request, and `token` refuses to mint. Redacted in the startup entry |

The database settings sit under `db`: the provider's name, then each provider's own settings, `quarrysql.Config` under `db.sqlite`, `quarrypgx.Config` under `db.postgres`, and `quarrycrdb.Config` under `db.cockroachdb`. Only the named provider's settings are used, so a DSN with no default may stay unset on another provider. The provider checks its settings again at startup and names the one it refuses.

| Setting | Environment | Type | Default | Purpose |
|---|---|---|---|---|
| `db.provider` | `QUARRY_SERVER_DB_PROVIDER` | string | `sqlite` | The database quarry runs on: `sqlite`, `postgres` or `cockroachdb` |
| `db.sqlite.dsn` | `QUARRY_SERVER_DB_SQLITE_DSN` | string, secret | `:memory:` | A file path (absolute, `./` or `../`, ending `.db`, `.sqlite` or `.sqlite3`), a `file:` URI or `:memory:`, without [the parameters `Open` sets](../../docs/operations/sqlite.md#dsn-parameters-open-refuses). Redacted in the startup entry |
| `db.sqlite.settle_timeout` | `QUARRY_SERVER_DB_SQLITE_SETTLE_TIMEOUT` | duration, positive | `10s` | Bound on each statement that settles an update in a transaction the application holds: savepoint release and rollback |
| `db.sqlite.max_open_conns` | `QUARRY_SERVER_DB_SQLITE_MAX_OPEN_CONNS` | int, at least 1 | `1` | Connections the SQLite database holds open, never recycled; an in-memory database without `cache=shared` needs 1 |
| `db.sqlite.busy_timeout` | `QUARRY_SERVER_DB_SQLITE_BUSY_TIMEOUT` | duration | `5s` | How long a SQLite statement waits for another connection's write lock before `SQLITE_BUSY`; 0 takes the default, negative fails at once |
| `db.sqlite.catalog_timeout` | `QUARRY_SERVER_DB_SQLITE_CATALOG_TIMEOUT` | duration, positive | `5s` | Bound on the startup read of the catalog that checks the resources' tables, unique constraints and has-many rules |
| `db.sqlite.skip_catalog_check` | `QUARRY_SERVER_DB_SQLITE_SKIP_CATALOG_CHECK` | bool | `false` | Read no catalog: no table, declared unique constraint or has-many rule is checked |
| `db.sqlite.no_foreign_keys` | `QUARRY_SERVER_DB_SQLITE_NO_FOREIGN_KEYS` | bool | `false` | Open connections that enforce no foreign key; the catalog check then refuses every has-many whose `OnDelete` is not `Orphan` |
| `db.sqlite.reader_max_open_conns` | `QUARRY_SERVER_DB_SQLITE_READER_MAX_OPEN_CONNS` | int, at least 0 | `0` | Connections of a read-only pool on the database's file that lists, facets and gets outside a transaction read on; 0 opens none. Pays off on a file in WAL mode; refused for an in-memory database |
| `db.sqlite.statement_cache_size` | `QUARRY_SERVER_DB_SQLITE_STATEMENT_CACHE_SIZE` | int | `128` | Prepared statements each SQLite connection, the writer's and the reader's, keeps for the next run of the same SQL, the least recently run finalized to keep another; 0 takes the default, negative keeps none |
| `db.sqlite.journal_mode` | `QUARRY_SERVER_DB_SQLITE_JOURNAL_MODE` | `wal`, `delete`, `truncate`, `persist` or `memory` | none: the file keeps its mode | Where SQLite keeps what undoes a transaction. `wal` on a file database, so readers and the writer never wait for each other ([journal mode](../../docs/operations/sqlite.md#journal-mode)); refused for an in-memory database |
| `db.sqlite.synchronous` | `QUARRY_SERVER_DB_SQLITE_SYNCHRONOUS` | `off`, `normal`, `full` or `extra` | `full` | When SQLite waits for the disk: what a commit costs and what a power loss can take ([synchronous](../../docs/operations/sqlite.md#synchronous)) |
| `db.sqlite.cache_size` | `QUARRY_SERVER_DB_SQLITE_CACHE_SIZE` | int | `-2000` | Page cache of each SQLite connection: KiB where negative, pages where positive; 0 takes the default |
| `db.sqlite.mmap_size` | `QUARRY_SERVER_DB_SQLITE_MMAP_SIZE` | int, 0 to 2147418112 | `0` | Most bytes of the file each SQLite connection reads through a memory map; 0 maps none |
| `db.sqlite.temp_store` | `QUARRY_SERVER_DB_SQLITE_TEMP_STORE` | `default`, `file` or `memory` | `default` | Where SQLite keeps temporary tables and indexes; `default` is files |
| `db.sqlite.wal_autocheckpoint` | `QUARRY_SERVER_DB_SQLITE_WAL_AUTOCHECKPOINT` | int | `1000` | Pages the write-ahead log holds before a commit copies them back into the database; 0 takes the default, negative never does |
| `db.sqlite.journal_size_limit` | `QUARRY_SERVER_DB_SQLITE_JOURNAL_SIZE_LIMIT` | int | `-1` | Most bytes the write-ahead log's file keeps once its content is no longer needed; 0 takes the default, negative sets no limit |
| `db.postgres.dsn` | `QUARRY_SERVER_DB_POSTGRES_DSN` | string, secret | none | A `postgres://` URL or a keyword/value string, without the keys a setting holds ([DSN keys](../../quarrypgx/README.md#dsn-keys)); required on `postgres`. Redacted in the startup entry |
| `db.postgres.settle_timeout` | `QUARRY_SERVER_DB_POSTGRES_SETTLE_TIMEOUT` | duration, positive | `10s` | Bound on each statement that settles an update's transaction, or a transaction the provider began (`Provider.Begin`, `Provider.Transact`): commit, rollback, savepoint release. PostgreSQL's `statement_timeout` never cuts a `COMMIT` short, so this alone bounds it |
| `db.postgres.catalog_timeout` | `QUARRY_SERVER_DB_POSTGRES_CATALOG_TIMEOUT` | duration, positive | `5s` | Bound on the startup read of the catalog that checks the resources' declared column types, unique constraints and has-many rules, its wait for a connection included |
| `db.postgres.skip_catalog_check` | `QUARRY_SERVER_DB_POSTGRES_SKIP_CATALOG_CHECK` | bool | `false` | Read no constraint, for a role that may not read `pg_index`, `pg_class` or `pg_constraint`: no declared unique constraint or has-many rule is checked |
| `db.postgres.containment_max_values` | `QUARRY_SERVER_DB_POSTGRES_CONTAINMENT_MAX_VALUES` | int | `0` | Largest `$in` set a jsonb path compares by containment; 0 is quarry's default, negative compares none |
| `db.postgres.max_attempts` | `QUARRY_SERVER_DB_POSTGRES_MAX_ATTEMPTS` | int, at least 1 | `1` | Most times a write, one-snapshot list or `Transact` function PostgreSQL aborts (`40001`, `40P01`) runs, its first attempt included; `1` returns the abort, which the server answers `503` E2128 |
| `db.postgres.retry_backoff` | `QUARRY_SERVER_DB_POSTGRES_RETRY_BACKOFF` | duration, positive | `10ms` | Bound on the random wait before a retried write's second attempt; each later bound doubles |
| `db.postgres.retry_backoff_max` | `QUARRY_SERVER_DB_POSTGRES_RETRY_BACKOFF_MAX` | duration, at least `retry_backoff` | `1s` | Largest bound on the wait between a write's attempts |
| `db.postgres.statement_timeout` | `QUARRY_SERVER_DB_POSTGRES_STATEMENT_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long the server runs a statement before it cancels it. Set it just above `request_timeout`, as the [Quick Start](#quick-start) does; it does not bound a `COMMIT`, which `settle_timeout` alone bounds |
| `db.postgres.idle_in_transaction_session_timeout` | `QUARRY_SERVER_DB_POSTGRES_IDLE_IN_TRANSACTION_SESSION_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a session may sit in an open transaction between statements before the server ends it. Set it just above `request_timeout`, as the [Quick Start](#quick-start) does |
| `db.postgres.lock_timeout` | `QUARRY_SERVER_DB_POSTGRES_LOCK_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a statement waits for one lock before the server cancels it. Set it below `statement_timeout` |
| `db.postgres.transaction_timeout` | `QUARRY_SERVER_DB_POSTGRES_TRANSACTION_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a transaction may last before the server ends it. Set it above `statement_timeout` |
| `db.postgres.default_query_exec_mode` | `QUARRY_SERVER_DB_POSTGRES_DEFAULT_QUERY_EXEC_MODE` | `cache_statement`, `cache_describe`, `describe_exec`, `exec` or `simple_protocol` | `cache_statement` | How pgx runs a statement, on the reader's pool too ([choosing one](../../docs/reference/postgresql.md#choosing-an-execution-mode)) |
| `db.postgres.statement_cache_capacity` | `QUARRY_SERVER_DB_POSTGRES_STATEMENT_CACHE_CAPACITY` | int, at least 1 | `512` | Most statements each connection keeps prepared under `cache_statement` |
| `db.postgres.description_cache_capacity` | `QUARRY_SERVER_DB_POSTGRES_DESCRIPTION_CACHE_CAPACITY` | int, at least 1 | `512` | Most statement descriptions each connection keeps under `cache_describe` |
| `db.postgres.max_conns` | `QUARRY_SERVER_DB_POSTGRES_MAX_CONNS` | int, at least 1 | `10` | Most connections the pool opens |
| `db.postgres.min_conns` | `QUARRY_SERVER_DB_POSTGRES_MIN_CONNS` | int, 0 to `max_conns` | `0` | Connections the pool keeps open while idle |
| `db.postgres.min_idle_conns` | `QUARRY_SERVER_DB_POSTGRES_MIN_IDLE_CONNS` | int, 0 to `max_conns` | `0` | Idle connections the pool keeps ready beside those in use |
| `db.postgres.max_conn_lifetime` | `QUARRY_SERVER_DB_POSTGRES_MAX_CONN_LIFETIME` | duration, positive | `1h` | Age at which the pool closes a connection once it is released |
| `db.postgres.max_conn_lifetime_jitter` | `QUARRY_SERVER_DB_POSTGRES_MAX_CONN_LIFETIME_JITTER` | duration | `5m` | Most time the pool adds at random to each connection's age limit, so connections opened together do not all reconnect at once; 0 takes the default, negative adds none |
| `db.postgres.max_conn_idle_time` | `QUARRY_SERVER_DB_POSTGRES_MAX_CONN_IDLE_TIME` | duration, positive | `30m` | Idle time after which the pool closes a connection |
| `db.postgres.health_check_period` | `QUARRY_SERVER_DB_POSTGRES_HEALTH_CHECK_PERIOD` | duration, positive | `1m` | How often the pool checks idle connections |
| `db.postgres.connect_timeout` | `QUARRY_SERVER_DB_POSTGRES_CONNECT_TIMEOUT` | duration, positive | `5s` | Bound on opening one connection, TLS and authentication included |
| `db.postgres.ping_idle_time` | `QUARRY_SERVER_DB_POSTGRES_PING_IDLE_TIME` | duration, positive | `1s` | Idle time past which the pool pings a connection before it gives it to a request |
| `db.postgres.ping_timeout` | `QUARRY_SERVER_DB_POSTGRES_PING_TIMEOUT` | duration, not negative | `0s` | Bound on that ping; 0 leaves it the request's own deadline |
| `db.postgres.reader.dsn` | `QUARRY_SERVER_DB_POSTGRES_READER_DSN` | string, secret | none | A read replica's DSN, or a pooler's that routes to one, read as `dsn` is: lists, facets and gets outside a transaction read there, writes and the reads that must see them on `dsn`; empty opens none. Redacted in the startup entry |
| `db.postgres.reader.max_conns` | `QUARRY_SERVER_DB_POSTGRES_READER_MAX_CONNS` | int, at least 1 | `10` | Most connections the reader's pool opens |
| `db.postgres.reader.min_conns` | `QUARRY_SERVER_DB_POSTGRES_READER_MIN_CONNS` | int, 0 to `reader.max_conns` | `0` | Connections the reader's pool keeps open while idle |
| `db.postgres.reader.min_idle_conns` | `QUARRY_SERVER_DB_POSTGRES_READER_MIN_IDLE_CONNS` | int, 0 to `reader.max_conns` | `0` | Idle connections the reader's pool keeps ready beside those in use |
| `db.postgres.reader.max_conn_lifetime` | `QUARRY_SERVER_DB_POSTGRES_READER_MAX_CONN_LIFETIME` | duration, positive | `1h` | Age at which the reader's pool closes a connection once it is released |
| `db.postgres.reader.max_conn_lifetime_jitter` | `QUARRY_SERVER_DB_POSTGRES_READER_MAX_CONN_LIFETIME_JITTER` | duration | `5m` | Most time the reader's pool adds at random to each connection's age limit; 0 takes the default, negative adds none |
| `db.postgres.reader.max_conn_idle_time` | `QUARRY_SERVER_DB_POSTGRES_READER_MAX_CONN_IDLE_TIME` | duration, positive | `30m` | Idle time after which the reader's pool closes a connection |
| `db.postgres.reader.health_check_period` | `QUARRY_SERVER_DB_POSTGRES_READER_HEALTH_CHECK_PERIOD` | duration, positive | `1m` | How often the reader's pool checks idle connections |
| `db.postgres.reader.connect_timeout` | `QUARRY_SERVER_DB_POSTGRES_READER_CONNECT_TIMEOUT` | duration, positive | `5s` | Bound on opening one of the reader's connections, TLS and authentication included |
| `db.postgres.reader.ping_idle_time` | `QUARRY_SERVER_DB_POSTGRES_READER_PING_IDLE_TIME` | duration, positive | `1s` | Idle time past which the reader's pool pings a connection before it gives it to a request |
| `db.postgres.reader.ping_timeout` | `QUARRY_SERVER_DB_POSTGRES_READER_PING_TIMEOUT` | duration, not negative | `0s` | Bound on that ping; 0 leaves it the request's own deadline |
| `db.cockroachdb.dsn` | `QUARRY_SERVER_DB_COCKROACHDB_DSN` | string, secret | none | A `postgresql://`, `cockroach://`, `cockroachdb://` or `crdb://` URL or a keyword/value string, without the keys a setting holds ([DSN keys](../../quarrycrdb/README.md#dsn-keys)); required on `cockroachdb`. Redacted in the startup entry |
| `db.cockroachdb.settle_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_SETTLE_TIMEOUT` | duration, positive | `10s` | Bound on each statement that settles an update's transaction, or a transaction the provider began (`Provider.Begin`, `Provider.Transact`): commit, rollback, savepoint release. CockroachDB's `statement_timeout` bounds a `COMMIT` too, so whichever of the two is shorter ends a slow `COMMIT`, which is answered `E2129` (the outcome unknown) either way |
| `db.cockroachdb.catalog_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_CATALOG_TIMEOUT` | duration, positive | `5s` | Bound on the startup read of the catalog that checks the resources' declared column types, unique constraints and has-many rules, its wait for a connection included |
| `db.cockroachdb.skip_catalog_check` | `QUARRY_SERVER_DB_COCKROACHDB_SKIP_CATALOG_CHECK` | bool | `false` | Read no constraint, for a role that may not read `pg_index`, `pg_class` or `pg_constraint`: no declared unique constraint or has-many rule is checked |
| `db.cockroachdb.containment_max_values` | `QUARRY_SERVER_DB_COCKROACHDB_CONTAINMENT_MAX_VALUES` | int | `0` | Largest `$in` set a JSONB path compares in a form an inverted index serves; 0 is quarry's default, negative compares none |
| `db.cockroachdb.max_attempts` | `QUARRY_SERVER_DB_COCKROACHDB_MAX_ATTEMPTS` | int, at least 1 | `5` | Most times a write runs after serialization failures (`40001`), its first attempt included; 1 never retries |
| `db.cockroachdb.retry_backoff` | `QUARRY_SERVER_DB_COCKROACHDB_RETRY_BACKOFF` | duration, positive | `10ms` | Bound on the random wait before a write's second attempt; each later bound doubles |
| `db.cockroachdb.retry_backoff_max` | `QUARRY_SERVER_DB_COCKROACHDB_RETRY_BACKOFF_MAX` | duration, at least `retry_backoff` | `1s` | Largest bound on the wait between a write's attempts |
| `db.cockroachdb.statement_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_STATEMENT_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long the server runs a statement before it cancels it. Set it just above `request_timeout`, as the [Quick Start](#quick-start) does |
| `db.cockroachdb.idle_in_transaction_session_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_IDLE_IN_TRANSACTION_SESSION_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a session may sit in an open transaction between statements before the server ends it. Set it just above `request_timeout`, as the [Quick Start](#quick-start) does |
| `db.cockroachdb.lock_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_LOCK_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a statement waits for one lock before the server cancels it. Set it below `statement_timeout` |
| `db.cockroachdb.transaction_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_TRANSACTION_TIMEOUT` | duration, 0 or at least `1ms` | `0s` (the server's own) | How long a transaction may last before the server ends it. Set it above `statement_timeout` |
| `db.cockroachdb.default_query_exec_mode` | `QUARRY_SERVER_DB_COCKROACHDB_DEFAULT_QUERY_EXEC_MODE` | `cache_statement`, `cache_describe`, `describe_exec`, `exec` or `simple_protocol` | `cache_statement` | How pgx runs a statement, on the reader's pool too ([choosing one](../../docs/reference/postgresql.md#choosing-an-execution-mode)) |
| `db.cockroachdb.statement_cache_capacity` | `QUARRY_SERVER_DB_COCKROACHDB_STATEMENT_CACHE_CAPACITY` | int, at least 1 | `512` | Most statements each connection keeps prepared under `cache_statement` |
| `db.cockroachdb.description_cache_capacity` | `QUARRY_SERVER_DB_COCKROACHDB_DESCRIPTION_CACHE_CAPACITY` | int, at least 1 | `512` | Most statement descriptions each connection keeps under `cache_describe` |
| `db.cockroachdb.follower_read_staleness` | `QUARRY_SERVER_DB_COCKROACHDB_FOLLOWER_READ_STALENESS` | duration, not negative | `0s` | How far in the past `quarrycrdb.Database.FollowerRead` reads; the example's routes read the current state and begin no follower read |
| `db.cockroachdb.max_conns` | `QUARRY_SERVER_DB_COCKROACHDB_MAX_CONNS` | int, at least 1 | `10` | Most connections the pool opens |
| `db.cockroachdb.min_conns` | `QUARRY_SERVER_DB_COCKROACHDB_MIN_CONNS` | int, 0 to `max_conns` | `0` | Connections the pool keeps open while idle |
| `db.cockroachdb.min_idle_conns` | `QUARRY_SERVER_DB_COCKROACHDB_MIN_IDLE_CONNS` | int, 0 to `max_conns` | `0` | Idle connections the pool keeps ready beside those in use |
| `db.cockroachdb.max_conn_lifetime` | `QUARRY_SERVER_DB_COCKROACHDB_MAX_CONN_LIFETIME` | duration, positive | `1h` | Age at which the pool closes a connection once it is released; keep it below the load balancer's idle timeout |
| `db.cockroachdb.max_conn_lifetime_jitter` | `QUARRY_SERVER_DB_COCKROACHDB_MAX_CONN_LIFETIME_JITTER` | duration | `5m` | Most time the pool adds at random to each connection's age limit, so connections opened together, as after a rolling restart, do not all reconnect at once; 0 takes the default, negative adds none |
| `db.cockroachdb.max_conn_idle_time` | `QUARRY_SERVER_DB_COCKROACHDB_MAX_CONN_IDLE_TIME` | duration, positive | `30m` | Idle time after which the pool closes a connection |
| `db.cockroachdb.health_check_period` | `QUARRY_SERVER_DB_COCKROACHDB_HEALTH_CHECK_PERIOD` | duration, positive | `1m` | How often the pool checks idle connections |
| `db.cockroachdb.connect_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_CONNECT_TIMEOUT` | duration, positive | `5s` | Bound on opening one connection, TLS and authentication included |
| `db.cockroachdb.ping_idle_time` | `QUARRY_SERVER_DB_COCKROACHDB_PING_IDLE_TIME` | duration, positive | `1s` | Idle time past which the pool pings a connection before it gives it to a request |
| `db.cockroachdb.ping_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_PING_TIMEOUT` | duration, not negative | `0s` | Bound on that ping; 0 leaves it the request's own deadline |
| `db.cockroachdb.reader.dsn` | `QUARRY_SERVER_DB_COCKROACHDB_READER_DSN` | string, secret | none | The DSN of another cluster serving this one's data for reads, read as `dsn` is: lists, facets and gets outside a transaction read there, writes and the reads that must see them on `dsn`; empty opens none. Redacted in the startup entry |
| `db.cockroachdb.reader.max_conns` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MAX_CONNS` | int, at least 1 | `10` | Most connections the reader's pool opens |
| `db.cockroachdb.reader.min_conns` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MIN_CONNS` | int, 0 to `reader.max_conns` | `0` | Connections the reader's pool keeps open while idle |
| `db.cockroachdb.reader.min_idle_conns` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MIN_IDLE_CONNS` | int, 0 to `reader.max_conns` | `0` | Idle connections the reader's pool keeps ready beside those in use |
| `db.cockroachdb.reader.max_conn_lifetime` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MAX_CONN_LIFETIME` | duration, positive | `1h` | Age at which the reader's pool closes a connection once it is released |
| `db.cockroachdb.reader.max_conn_lifetime_jitter` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MAX_CONN_LIFETIME_JITTER` | duration | `5m` | Most time the reader's pool adds at random to each connection's age limit; 0 takes the default, negative adds none |
| `db.cockroachdb.reader.max_conn_idle_time` | `QUARRY_SERVER_DB_COCKROACHDB_READER_MAX_CONN_IDLE_TIME` | duration, positive | `30m` | Idle time after which the reader's pool closes a connection |
| `db.cockroachdb.reader.health_check_period` | `QUARRY_SERVER_DB_COCKROACHDB_READER_HEALTH_CHECK_PERIOD` | duration, positive | `1m` | How often the reader's pool checks idle connections |
| `db.cockroachdb.reader.connect_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_READER_CONNECT_TIMEOUT` | duration, positive | `5s` | Bound on opening one of the reader's connections, TLS and authentication included |
| `db.cockroachdb.reader.ping_idle_time` | `QUARRY_SERVER_DB_COCKROACHDB_READER_PING_IDLE_TIME` | duration, positive | `1s` | Idle time past which the reader's pool pings a connection before it gives it to a request |
| `db.cockroachdb.reader.ping_timeout` | `QUARRY_SERVER_DB_COCKROACHDB_READER_PING_TIMEOUT` | duration, not negative | `0s` | Bound on that ping; 0 leaves it the request's own deadline |

Under `db.cockroachdb.dsn`, CockroachDB's `statement_timeout` bounds a `COMMIT` too, and a `COMMIT` it cuts short is answered `E2129` (the outcome unknown), as one `settle_timeout` cuts short is.

## When it fails

- **The server does not start.** Invalid settings, an address in use, a database that does not answer or that the chosen provider refuses, or a catalog the resources contradict: the error names which ([failure modes](../../docs/operations/example-server.md#failure-modes)).
- **Every `/api` request is 401 `E2139`.** `auth.signing_key` is unset, or the token was signed with another key or has expired ([troubleshooting](../../docs/operations/example-server.md#troubleshooting)).
- **504 `E2127`.** A request outlived `--request-timeout`: check the filter and sort against the indexed fields, then the pool's saturation ([metrics](../../docs/operations/example-server.md#metrics)).
- **503 `E2128`.** The database aborted the transaction to keep transactions serializable; nothing was kept, and the request may be sent again.
- **500 `E2129`.** A COMMIT went unanswered: the write may have been applied, so read before sending it again.
- **`GET /readyz` is 503 `E5003`.** The database does not answer its ping.

What each log entry means and what to check is in [troubleshooting](../../docs/operations/example-server.md#troubleshooting).

## Security

- The default listener is loopback, and the example serves no TLS: put it behind a proxy that terminates TLS before a bearer token crosses a network.
- Every `/api` route is authenticated and tenant-scoped, and create, replace and patch bodies are held to the role's policy ([Authentication and authorization](../../docs/guides/example-server.md#authentication-and-authorization)). The token scheme is an example, without revocation or key rotation, and a service replaces it with its identity provider's.
- With the default DSN the data is in memory and disappears when the process exits.
- The secrets are the DSNs and `auth.signing_key`: set them in the environment or a settings file readable only by the service, never on the command line (they have no flags). They are redacted from the startup entry, the providers' errors name a DSN's setting without quoting it, and no entry carries a token.
- Anyone holding the signing key mints tokens for any tenant.
- `GET /openapi.json` needs no token: it holds no row, tenant or credential, but it lists every route, parameter, field and error code the API serves, so a service that must not publish its surface mounts it behind authentication.
- The metrics endpoint needs no token either: it carries no row, tenant or credential, and only bounded labels, but it shows the API's load and failures, so it listens apart from the API, on loopback by default.

## Code map

| File | Responsibility |
|---|---|
| `go.mod` | The example's own module: Kong, the released config modules, `httpx/codec/cbor` and `httpx/codec/msgpack`, pgx and the Prometheus Go client, quarry, its provider modules, its Prometheus observer and its Go client modules replaced by this working tree; oapi-codegen as a tool and its runtime, and libopenapi-validator and goccy/go-json for the tests |
| `main.go` | The command line (`serve`, the default, and `token`), configuration and its reloads, the live log level, the HTTP lifecycle of the API and metrics endpoints (`serve`), and the database (`openDB`) |
| `cmd/generate/main.go` | The application-owned generator: writes the query catalogs under `internal/catalog` (or `-dir`) from the model the server binds (`quarrygen.WriteModel`), each relation's handle among them, and removes one whose resource has left it. With `-check` it writes nothing and fails on any stale, missing or orphaned catalog, as `make quarry-catalog-check` runs it |
| `internal/catalogmodel/definition.go` | The resources, declared once with no database (`Define`, returning `Definitions`): `Product` and `Supplier`, both tenant-scoped, and the model relating products to their `supplier`; the server binds them and the generator reads them |
| `internal/catalog/productsq/catalog_gen.go`, `internal/catalog/suppliersq/catalog_gen.go` | Generated, not edited: each resource's typed field handles and its `Patch` struct |
| `catalog.go` | `newCatalog`, which binds the model `catalogmodel.Define` declares on a provider with the clock it is given; `Product` and `Supplier` as the server names them, and the batch bound |
| `auth.go` | The bearer token (`tokens`: mint, verify), the principal and its roles, the principal on a request's context (`withPrincipal`, `principalOf`), and each role's write policy (`writePolicies`) |
| `metrics.go` | The metrics: the registry with the Go runtime's and the process's collectors, the stages' metrics the provider's observer (`quarryprom`) feeds, the verdicts `report` counts, the pools' collectors by provider (`registerDatabase`: `pgxpool`'s, `database/sql`'s and the SQLite statement cache's), and the `GET /metrics` handler |
| `log.go` | The JSON logger: the TRACE level, the request's facts (its ID, then its principal) on every entry, entries written past the level |
| `request_log.go` | The request ID and the one entry per request, with its detail by level |
| `server.go` | The routes: the products' and the schema routes `quarry/exchange` builds, the products' tagged by version (`rowtag.Version`), mounted by a `quarryhttp.Binding` behind authentication (`authenticate`, the 401 challenge) |
| `openapi.json` | The OpenAPI document `GET /openapi.json` serves, rendered by `TestOpenAPI_TheDocumentIsRendered` |
| `internal/productsapi/doc.go`, `internal/productsapi/oapi-codegen.yaml` | The generated client's package and its `go:generate` line, and oapi-codegen's configuration: models and a client, generated from `openapi.json` |
| `internal/productsapi/client.gen.go` | Generated, not edited: the client oapi-codegen writes |
| `settings_test.go` | Configuration source precedence, bounded shutdown, the log level, its live change, the database and authentication settings and the startup entry |
| `auth_test.go` | Tokens: minting, verification and every refusal, the signing key's checks, the bearer header |
| `server_test.go` | The request timeout on every request's context, the request log, listening and shutdown |
| `tokens_fixture_test.go` | The test signing key, clock and tokens both lanes share |
| `server_integration_test.go` | Requests against the HTTP server, one per row of the Routes table, on each database, in JSON and MessagePack |
| `cbor_integration_test.go` | The routes in CBOR on each database, the recorded exchanges replayed in it, and a UUID, a time and bytes in its binary forms |
| `writes_integration_test.go` | The writes of one product and of a batch on each database: the `ETag` of a live product and the untagged deletion, `If-None-Match` and a stale `If-Match`, `Location`, the creation and deletion times on the clock, the restore, a batch all or none, and the tenant, role and member refusals |
| `auth_integration_test.go` | Authentication on every route, tenant isolation, the roles' write policies and the principal on the request log, on each database |
| `cors_integration_test.go` | A CORS middleware in front of the server: the preflight of a `QUERY` from an allowed page and from another, and the `QUERY` itself |
| `walkthrough_integration_test.go` | `TestWalkthrough`: requests parsed from the walkthrough and replayed with a separate HTTP client on each database |
| `client_integration_test.go` | The Go resource client against the routes on each database, its requests carrying the editor's bearer token, and its settings loaded through `pkg/config` |
| `json_library_integration_test.go` | Another JSON library held to quarry's checks, `github.com/goccy/go-json`: its decoder refused by default and accepted under strict options (`core.WithJSONDecoder`), and its encoder (`quarryhttp.WithJSONEncoder`) replaying exchanges recorded with the default one |
| `openapi_integration_test.go` | The served document against `openapi.json`; the transport validating JSON exchanges under `/api/` sent through the test server's client, and the proof it refuses what the document does not describe; quarry's recorded wire exchanges replayed against their document, and tampered ones refused |
| `generated_client_integration_test.go` | The client generated from the document against the server on each database: a filtered, paged list, a page by a list body, a create, a merge patch, a get and a 404 |
| `backend_integration_test.go` | The databases the integration checks run on, `run` serving on each, the seed on a persisted database, the readiness probe, the bearer-token HTTP client the Go resource client sends through, its exchanges validated against the served OpenAPI document |

More on five of those files:

- `main.go`:
  - The `db` settings name the provider and hold `quarrysql.Config`, `quarrypgx.Config` and `quarrycrdb.Config`; the `auth` settings hold the signing key.
  - `openDB` opens the database through `quarryprovider.Open`, builds the resources on it, has the seeder create the missing tables in the opened provider's SQL, checks the resources against them (`Provider.Check`), and only then has the seeder insert the rows.
- `internal/catalogmodel/definition.go` also declares who writes each product field, the products' lifecycle columns (creation time, version, soft delete), the labels' default and the batch bound (`MaxBatchRows`).
- `server.go` also holds:
  - The scope and patch policy each route runs under (`scopeOf`, `patchOptions`).
  - The reporter that logs each failure the binding answers and counts the database's verdicts (`report`: a deadline, a cancelled request, a body not finished, a server fault).
  - The readiness probe.
  - The OpenAPI document and the example's refusals it states (`openAPIDocument`, `apiRefusals`).
  - The example's error codes.
- `client_integration_test.go`:
  - Lists and facets by GET, POST and QUERY, a cursor of each continued on the others, and schemas.
  - Each read and write of a row through the typed methods (`Get`, `Create`, `CreateMany`, `Replace` and `Patch` under `IfMatch`, `Delete`, `DeleteMany`, `Restore`), the create body a type of its own (`newProduct`), each refusal matched by its code.
- `backend_integration_test.go`: the databases are in-memory SQLite; PostgreSQL on a fresh schema when `QUARRY_POSTGRES_DSN` is set; CockroachDB on a fresh database when `QUARRY_COCKROACH_DSN` is set.

### Dependencies

The example is a module of its own. It imports:

- Quarry, its provider modules `quarrysql`, `quarrypgx` and `quarrycrdb`, and its Prometheus observer `quarryprom`, each replaced by the working tree it sits in.
- The released `httpx/codec/cbor` and `httpx/codec/msgpack`, the codecs its binding speaks.
- The Go client module `quarry/client`, replaced the same way.
- In its tests, the Go resource client module `quarry/client/quarryclient`, replaced the same way (with the released `httpx` it requires).
- The released `pkg/config` and Kong provider, and Kong.
- pgx for the PostgreSQL and CockroachDB seed and their pools' statistics.
- Prometheus' Go client (`github.com/prometheus/client_golang`) for the metrics endpoint and the metrics beside the stages'.

Through the provider modules it links the pure-Go SQLite driver and pgx's pool. Quarry itself requires no database driver and none of the CLI and configuration modules: a binary that links only `quarrysql` carries no pgx. The bearer token is the standard library's HMAC-SHA256; a service verifies its identity provider's credentials instead.

### Generated files

From this directory, after a change to the model or the routes:

```bash
GOWORK=off go run ./cmd/generate                 # the query catalogs under internal/catalog
GOWORK=off go test -tags=integration -run TestOpenAPI_TheDocumentIsRendered . -update   # openapi.json
GOWORK=off go generate ./internal/productsapi    # the oapi-codegen client, from openapi.json
```

The example's CI job checks the catalogs with `go run ./cmd/generate -check`, and `make quarry-openapi-client-check` from the repository root regenerates the client into a temporary directory and diffs it against the tracked one.

### Tests

From this directory:

```bash
GOWORK=off go test -tags=unit ./...
GOWORK=off go test -tags=integration -race ./...
QUARRY_POSTGRES_DSN='postgres://postgres:example@127.0.0.1:5432/postgres?sslmode=disable' \
QUARRY_COCKROACH_DSN='postgresql://root@127.0.0.1:26257/defaultdb?sslmode=disable' \
  GOWORK=off go test -tags=integration -race ./...
```

`make quarry-example-check` from the repository root runs both tags, after the query catalogs' and the generated OpenAPI client's checks ([OpenAPI](../../docs/guides/example-server.md#openapi)), `go mod tidy -diff`, `go vet`, `go fix -diff`, staticcheck and golangci-lint with the repository's configuration over every issue.

CI's `quarry-example` job runs it whenever quarry, the example or the lint toolchain's configuration changes, with PostgreSQL and CockroachDB servers and `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1`, so the walkthrough runs on all three providers. Locally, `eval "$(make -s quarry-postgres-up)"` and `eval "$(make -s quarry-cockroach-up)"` start the servers and export the variables.

What the tests hold is in [the example server's tests](../../docs/internals/verification.md#the-example-servers-tests).
