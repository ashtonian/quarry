# TypeScript and Go clients

## TypeScript client

The [TypeScript SDK](../../sdk/ts/README.md) provides `createClient`, `filter`, schema discovery, client-side validation, cursor pagination, facets, the reads and writes of a row (get, create, replace, Merge Patch, delete, restore, and their batches) with their ETags, and a typed request method for a server's own routes. See its README for package setup, every client option, endpoints, and complete examples.

```typescript
import { createClient, filter } from "@ashtonian/quarry";

interface Product {
  id: string;
  name: string;
  price: number;
}

const products = createClient({
  baseURL: "https://api.example.com",
  validateBeforeSend: true,
}).resource<Product>("products");

const page = await products.list({
  filter: filter<Product>().where("price", { $lt: 20 }).build(),
  sort: "name",
  pageSize: 25,
});
console.log(page.items);
```

The client needs a server that implements the [HTTP contract](../reference/http-requests.md). It does not turn arbitrary endpoints into that contract.

- Schema validation is a convenience, never authorization: the Go server remains authoritative.
- Client patch validation covers the advertised path, value, enum, bounds, numeric-kind, relation and element metadata. Server authorization and runtime constraints remain authoritative; JavaScript validation does not replace backend execution contracts.
- JavaScript numbers cannot represent every Go integer exactly; keep that limitation in mind when designing numeric identifiers and payloads.
- A `NaN` or infinite number anywhere in a patch or filter, a JSON document's members included, is refused before sending (`NonFiniteNumberError`, naming the member), as Go's `encoding/json` refuses one, rather than sent as the `null` a merge patch reads as a removal.

`patch(key, input)` takes a row's key: one value, or for a key of several columns a tuple of a value per column in key order, the handle typed `resource<Stock, [string, string]>("stock")` so a key of another arity does not compile. It sends `PATCH /stock/w1/a%2Fb`, the wire form the item routes read (`Table.ParseKey`). `patchMany`'s `id[]` holds one value per row, so it addresses only a key of one column.

A row type types a filter by its members, any operator on any member. A handle given the resource's capabilities as well is `resource<Product, string, Products>("products")`, with `Products` a `ResourceCapabilities` declaration emitted from the schema document. It compiles only ([typed resources](../../sdk/ts/README.md#typed-resources)):

- The operators each field declares.
- The sortable fields, the includable relations and the facetable fields.
- The field mask's names.
- The create and replace bodies the document's `create` and `replace` sections state.

A refusal is an `ApiError` matched by its code against `Code`'s constants, as the Go client's errors are matched against `client.Code`. The declaration is a compile-time copy of the document; the server validates every request against the document it serves.

The SDK binds every route `exchange.Routes` and `exchange.SchemaRoutes` build.

- `get` resolves the row with its `etag`, the answer's `ETag`, and `replace`, `patch` and `delete` take it back as `ifMatch`, so a write lands only on the state it was decided on (412 otherwise).
- `create` and `replace` bodies are validated against the document's `create` and `replace` sections under `validateBeforeSend`, held to the same corpora as the Go parsers ([reads and writes of a row](../../sdk/ts/README.md#reads-and-writes-of-a-row)).
- A server's own routes, an action on a row among them, are reached with `request`, through the client's transport, payload encoder and error decoding ([other routes](../../sdk/ts/README.md#other-routes)):
  - `client.request(method, path, opts)` sends to any path below `baseURL`.
  - A handle's `request(method, { key, path, query, body })` sends to its collection or to a row's path, a segment per key value as `patch` writes it.
  - The caller states the response and body types, and `response: "none"` reads a 204 as `undefined`.

A generated TypeScript SDK keeps its types and a binding per operation and takes the client, the resource methods, `request`, the errors, iteration and validation from the package: [generated SDKs](../../sdk/ts/docs/generated-sdks.md). A generated Go SDK's split is in `quarry/client`'s README, [For generated SDKs](../../client/README.md#for-generated-sdks).

## Go client

[`quarry/client`](../../client/README.md) builds requests from Go and decodes their answers. It is a module of its own (`go get github.com/ashtonian/quarry/client@latest`) that requires nothing beyond the standard library, so a Go SDK built on it carries no server code. A catalog of typed fields per resource, usually generated, fixes each field's name, operand type and row type, so a misspelt field, a wrongly typed value and a condition on another resource's field do not compile:

```go
var Products = struct {
	Name  *client.SortableText[Product]
	Price *client.SortableOrdered[Product, float64]
	Tags  *client.Relation[Product, Tag, string]
}{client.NewSortableText[Product]("name"), client.NewSortableOrdered[Product, float64]("price"), client.NewRelation[Product, Tag, string]("tags")}

q, err := client.ListParams[Product]{
	Filter:   client.And(Products.Price.Lt(20), Products.Tags.In("sale")),
	Sort:     client.Sort[Product]{Products.Name.Asc()},
	PageSize: 25,
}.Untyped().Values()
```

A handle builds conditions of its row, `client.Cond[Product]`; a relation's `Some` and `None` take conditions of its target's row (`Tag`), and an array's take conditions on its element. Server code builds its conditions with the same types, such as those `Resource.Query` takes, so it builds the value the Go client sends. A catalog written by hand costs each row type its handle types' methods to compile, and one [quarrygen](../../quarrygen/README.md) writes does not ([what a row type costs to compile](../../client/README.md#what-a-row-type-costs-to-compile)).

Patches are a struct of `client.Nullable` members with the `omitzero` option (a merge patch), or a `[]client.Operation` (a JSON Patch, which also adds and removes relation members). The client sends only what the grammar can express and leaves every other check to the server; its tests hold it to the same filter and patch corpora as the TypeScript SDK.

The answers decode into the client's types, generic over the row type:

- `client.Page[Product]` for a list.
- `client.FacetsAnswer` for its facets.
- `client.Row[Product]` for a get.
- `client.CreateAnswer[Product]`, `client.PatchAnswer[Product]` and `client.DeleteAnswer[Product]` for the writes of one row or a batch.
- `client.Schema` for the schema document.

A number of an untyped document is a `json.Number` in them, as it is [on the server](../reference/value-model.md#numbers-in-a-stored-document). A refused request reads with `client.DecodeError(status, body)`, an `*client.Error` matched with `errors.As` whose code is an `errors.Is` target (`client.CodeUnknownField`).

The client's tests decode every answer this package's handlers recorded on every engine (`testdata/sdk_wire.json`, regenerated with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`) and encode it back unchanged. The client README's [For generated SDKs](../../client/README.md#for-generated-sdks) says what a generator emits per resource.

[`quarry/client/quarryclient`](../../client/quarryclient/README.md) sends those requests and decodes the answers (`go get github.com/ashtonian/quarry/client/quarryclient@latest`), over an `*http.Client` built with [`httpx`](https://github.com/ashtonian/pkg/blob/main/httpx/README.md), which carries the credentials, retries and deadlines.

A `quarryclient.Client[Product, ProductCreate, ProductPatch]` is one collection:

- `List`: a GET, or the same request as a JSON body once the URL passes `quarryclient.Config`'s `MaxURLLength`: a POST, or a QUERY by its `ListBodyMethod`.
- `Pages`: an iterator that follows the cursors.
- `ListInto` and `PagesInto`: the same lists with the items decoded into a projection of the row, such as a field mask's.
- `Facets`, `Get`, `Create`, `CreateMany`, `Replace`, `Patch`, `PatchOps`, `PatchMany`, `PatchManyOps`, `Delete`, `DeleteMany`, `Restore` and `Schema`.
- `Do`: for the routes the application serves beside quarry's, as the TypeScript client's `request` is.

A write of one row takes `quarryclient.IfMatch(etag)`, the `ETag` its get or last write answered, and is refused with `client.CodePreconditionFailed` once another writer has changed the row. `quarryclient.Config` carries `pkg/config` tags, so the base URL and the bounds load with the application's settings.

A refused request is the same `*client.Error`; a 2xx answer that is not quarry's is a `*quarryclient.ResponseError`. The example server's tests drive it on every provider.

```go
api, err := quarryclient.NewAPI(quarryclient.Config{BaseURL: "https://api.example.com/api"}, httpClient)
products, err := quarryclient.NewClient[Product, ProductCreate, ProductPatch](api, "products")
for page, err := range products.Pages(ctx, client.ListParams[Product]{Filter: Products.Price.Lt(20), PageSize: 25}) {
	// page.Items are []Product.
}
p, err := products.Get(ctx, quarryclient.Key{"p01"}, client.GetParams{})
answer, err := products.Patch(ctx, quarryclient.Key{"p01"}, ProductPatch{Price: client.Set(19.99)}, quarryclient.IfMatch(p.ETag))
```
