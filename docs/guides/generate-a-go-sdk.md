# Generate a Go SDK

What a generator emits for each resource from its schema document, and how the generated SDK binds the resource to [`quarryclient`](../../client/quarryclient/README.md) instead of sending requests itself. For people writing a generator of Go SDKs.

A TypeScript generator has its own page: [generate a TypeScript SDK](generate-a-typescript-sdk.md).

## What a generator emits

A generator emits, per resource, from its schema document (`Schema`):

- **A catalog** of fields, one per `filter.fields` entry, each of the resource's row type (`NewField[Row, V]`):
  - A `relation` is a `Relation` (`has_many`, `many_to_many`) or a `Reference` (`belongs_to`) to its target resource's row type (`Relation[Row, Target, K]`).
  - A `data_type` of `geo` is a `Geo`, of `array` one of the array types by its `element`, of `json` or `object` a `Document`, or an `Elements` when the entry lists `elements`, with an element type whose catalog holds the element members (`Elements[Row, Element, V]`).
  - Otherwise `gt`…`lte` among its `operators` make it `Ordered`, `like` makes it `Text`, and the rest are a `Field`.
  - `wire: "string"` wraps the value type in `Quoted`.
  - A `sort.fields` entry makes the field its `Sortable` variant, or a `SortKey` when it sorts and does not filter.
- **The row type** the get, list and write answers decode into (`Row[Row]`, `Page[Row]`, `CreateAnswer[Row]`, `PatchAnswer[Row]`, `DeleteAnswer[Row]`), with `json:",string"` on the members the schema marks `wire: "string"`; a replace sends it whole.
- **A create struct** of the `create` section's members:
  - A `required` member as its value, the key's members among them when `key_source` is `client`.
  - Every other one a `Nullable` tagged `omitzero`, so a member left out takes its `default`. Under `client_or_generated` the key's members are so too, a create that leaves them out taking the key the server makes.
- **A merge-patch struct** of `Nullable` members tagged `omitzero`, one per `patch.paths` entry; `client.Relation.Add`, `Remove` and `Replace` for membership paths (`relation: true`), with `Quoted` keys where `key` or `wire` says `string`.
- **The key**: `ItemPath` takes a value per `key` column, in order.

The routes are those `quarry/exchange` builds ([routes](../reference/http-routes.md)). Send:

- `client.ListQuery.Values` (a list's `ListParams.Untyped` is its `ListQuery`) on a GET of the collection's path, or `client.ListQuery.Body` as a POST to the collection's `/query` or a [QUERY](../reference/http-requests.md#http-query) of the collection's path when the URL would be too long.
- The facets as a list with `NoRows`.
- A one-row get (with `GetParams.Values`), replace, patch, delete or restore to the collection's path, a slash and `ItemPath`.
- A create to the collection's path.

Decode a 2xx answer into its type and any other with `DecodeErrorResponse`, given the answer's `Content-Type` and URL.

[`quarry/client/quarryclient`](../../client/quarryclient/README.md) does all of that over an httpx client, so a generated SDK binds each resource to a `quarryclient.Client` instead of sending requests itself ([its generator notes](#bind-each-resource-to-a-client)). The generated code then re-declares no wire type and imports no quarry server package.

The module releases with quarry, at quarry's version, as `quarry/client/quarryclient` does: a client and the server it was generated against share a release. What holds them together across releases is the wire, which both sides' tests pin to the exchanges quarry records, and the schema document's `version`: regenerate when it changes.

The generator reads `RangeFacet` to distinguish range labels from terms, and `NumberKind` to preserve integer widths and unsigned values. Catalogs expose a `FacetField`, `IncludeField` or `ExpandField` only where the schema declares that capability.

A groupable field's handle has `Group`, its term of `ListParams.GroupBy`, and `Bucket` for a number's width (`Bucket("100")`) or a timestamp's or date's `TimeUnit` (`Bucket(client.UnitDay)`). A field has `Count`, `Sum`, `Avg`, `Min` and `Max` where its schema lists the function, each its member of `Aggregate` and, `-` before it for descending, of `GroupSort`:

```go
params := client.ListParams[model.Sale]{
	NoRows:    true,
	GroupBy:   []string{salesq.SoldAt.Bucket(client.UnitMonth)},
	Aggregate: []string{salesq.Price.Sum()},
	GroupSort: []string{"-" + salesq.Price.Sum()},
}
```

## Bind each resource to a client

A generator emits, per resource, the types [`quarry/client`'s generator notes](#what-a-generator-emits) list (the catalog, the row type, the merge-patch struct and the key's columns) and a binding over this module:

- **A create struct** per resource, from the schema document's `create` section, a member per entry:
  - A `required` one (the key's members among them when `key_source` is `client`) as its value.
  - Every other one a `client.Nullable` tagged `omitzero`, so a member left out takes its `default`. Under `client_or_generated` the key's members are such, a create that leaves them out taking the key the server makes.
  - A typed document's `members` say the same of the document's own members on a create, at any depth: one marked `required` the create refuses to leave out, and one with a `default` takes it when left out.
- **A constructor** per resource: `quarryclient.NewClient[Row, RowCreate, RowPatch](api, path)`, with `WithSchemaName` when the collection's path does not end in its registry name.
- **Typed calls** that forward to the `Client`: `List`, `Pages`, `Facets`, and `ListInto` and `PagesInto` where the SDK offers a projection of the row, `Get`, `Create` and `CreateMany` (with their `CreateOption`s), `Replace`, `Patch`, `PatchMany`, `PatchOps`, `PatchManyOps`, `Delete`, `DeleteMany`, `Restore` and `Schema`. They are keyed by `Key` in the schema document's `key` order, for the verbs the schema document's `operations` lists.
- **Typed expansions**: for each relation the schema document marks `expandable`, and each path of `list.expand_paths`, a reader of a page's rows over `client.ExpandedRows`, typed by the target resource's row type, or by a narrower type when the SDK offers the relation's mask (`ExpandFields`).
- **The application's routes** through `Collection.Do` and `API.Do`, which keeps their encoding, error decoding and transport the same as quarry's.

The SDK takes the `Config` and `*http.Client` from its caller, so the application keeps the base URL in its configuration and the credentials, retries and limits in its transport.
