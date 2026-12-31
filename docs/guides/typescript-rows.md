# Read and write rows with the TypeScript SDK

How to get, create, replace, patch, delete and restore rows with the [TypeScript SDK](../../sdk/ts/README.md), hold a write to the state it read, and call the routes a server serves beside quarry's.

## Reads and writes of a row

A handle reads and writes one row by its key, as `patch` names it, and creates and deletes rows in batches. Each one-row answer of routes that tag rows (Go `exchange.WithTagger`) carries the row's state in its `ETag` field, and the client returns it as `etag`. A write names the state it was decided on with `ifMatch`, and the server writes it only while the row is still in that state, under the row's lock.

```typescript
// POST /api/products: one row; members it leaves out take their default, or NULL.
const made = await products.create({ id: "p14", name: "Linen Shirt", category: "clothing", price: 35 });
console.log(made.created[0], made.location); // the row as created, "/api/products/p14"

// GET /api/products/p14?fields=id,name,price: the members in item, the row's state in etag.
const { item, etag } = await products.get("p14", { fields: ["id", "name", "price"] });

// PUT /api/products/p14 under If-Match: the row whole, as a get read it (no mask), changed.
const whole = await products.get("p14");
if (whole.etag === undefined) throw new Error("the products routes tag no rows");
const replaced = await products.replace("p14", { ...whole.item, price: 32 }, { ifMatch: whole.etag });

// The tag the replace moved past is 412 E2094, and nothing is written.
try {
  await products.patch("p14", { price: 30 }, { ifMatch: whole.etag });
} catch (err) {
  if (!(err instanceof ApiError) || err.code !== Code.PreconditionFailed) throw err;
}

// DELETE /api/products/p14, then POST /api/products/p14/restore, on a resource with a deleted column.
await products.delete("p14", replaced.etag === undefined ? undefined : { ifMatch: replaced.etag });
await products.restore("p14");

// Batches: a POST of an array, all rows or none; DELETE ?id[]=p15&id[]=p99, a key that reached no row in failed.
await products.createMany([{ id: "p15", name: "Kettle", category: "home", price: 25 }]);
const { deleted, failed } = await products.deleteMany(["p15", "p99"]);
console.log(item, etag, deleted, failed);
```

### Get and create rows

`get(key, opts)` takes the projection a list takes of its items, `include`, `fields`, `expand` and `expandFields`, typed by the handle's declaration ([typed resources](typescript-queries.md#typed-resources)) and, under `validateBeforeSend`, validated as a list's. It resolves a `Row<T>`: the row's members in `item`, and `_relations`, `_truncated` and `_expanded` beside it, as a page carries them of its items, with an expanded path's keys and cut owners in `_path_relations` and `_path_truncated`.

A row the caller's scope does not reach, deleted or never written, is an `ApiError` of 404 (E2101).

`create(body)` sends one row:

- Its body type is `CreateInput<C, T>`: on a handle whose declaration states its `create` section ([typed resources](typescript-queries.md#typed-resources)) the members that section writes, each required one required, and `Partial<T>` otherwise.
- It resolves `{ created }` with the answer's `etag` and `location`, the created row's URL as the server sent it.
- An array is `RangeError` before sending.

`createMany(bodies)` sends an array, written all or none, and its answer carries no `etag` or `location`, since no one row is its subject. An empty batch is `RangeError` too.

A key or unique value another row holds is 409 E2093, two rows of the batch sharing one 422 E2097, a batch past the document's `write.max_rows` 422 E2096; a refusal of one row names it by `index`.

### Resolve create conflicts

`onConflict: { target, action }` makes either resolve a row that conflicts on `target` rather than fail ([resolving conflicts](creates.md#resolving-conflicts)):

- `target` is a unique constraint the document lists in `unique` or `KEY_CONFLICT` (`"$key"`) for the key.
- `action` is `"merge"` or `"skip"`:
  - `"merge"` writes each of the row's members into the existing row whole, as a replace writes it, keeps the members the row does not name, and needs the resource's `update` operation.
  - `"skip"` leaves the existing row as it stands.

The answer holds:

- The rows created in `created`.
- The existing rows the merge changed, as it left them, in `updated`.
- Those left as they stood in `existing`.
- In `indexes` each one's position among the bodies, so `indexes.updated[i]` is the body `updated[i]` came from.

A create of one row carries its `etag` whatever its outcome, and its `location` only when it was created. An empty target or another action is `RangeError` before sending. A row that conflicts with a row the caller's scope does not reach is 409 E2093, as without `onConflict`, so the answer tells nothing of rows outside the scope.

```ts
const res = await devices.createMany(rows, { onConflict: { target: "devices_serial", action: "merge" } });
// res.created, res.updated, res.existing; res.indexes?.created …
```

### Replace a row

`replace(key, row)` writes the row whole: each member the replace writes takes `row`'s value, and one `row` leaves out its default, or NULL.

- Its body type is `ReplaceInput<C, T>`, the declaration's `replace` section, or the row type `T` without one.
- Send the row as a get read it, changed.
- A member the replace does not write, the key or a create-only, server or read-only field (the document's `replace.held`), is compared with the stored value, and another value is 409 E2092.
- A row read under a `fields` mask would reset every member the mask left out, so read it whole.

### Delete and restore rows

`delete(key)` resolves `{ deleted }`, the row as it stood; on a resource with a deleted column it is a soft delete, which `restore(key)` reverses.

`deleteMany(ids)` names each row by one `id[]` value and refuses a tuple as `patchMany` does; each key that deleted no row is an item of `failed`, with its code (E2101).

Under `{ headers: { Prefer: "return=minimal" } }` a batch's answer leaves its rows out: `updated` or `deleted` is empty whatever the batch wrote, and `failed` still lists the keys that matched no row ([preferences](../reference/conditional-requests.md#preferences)). A one-row write under it answers no row, so send it through `request`, below, with `response: "none"`.

A restore takes no precondition: no response carries a deleted row's tag, so no tag a client holds names its state.

### Conditional writes with ifMatch

`ifMatch` is the tag a get or a write of the row answered, or an array of them, any of which may hold: `replace`, `patch` and `delete` send it as `If-Match`, the tags joined by `", "` as the server sent each.

- A tag the row no longer has is an `ApiError` of 412 (E2094) with nothing written, so read the row again, reapply the change and send the new tag.
- On routes built with `exchange.RequirePreconditions` a write without one is 428 (E2095).
- `ifMatch: "*"` writes a row whatever its state. It is the only `ifMatch` that holds for `patchMany` and `deleteMany`, whose rows no one tag names (a tag is 412), and so what those routes need of them. A create that merges needs it there too, as `If-Match` in the call's `headers`.
- An empty tag, an empty array, or `ifMatch` together with an `If-Match` in the call's `headers` is `RangeError` before sending.
- Each `etag` is absent from routes that tag no rows.

### Validation before sending

Under `validateBeforeSend`, `create` and `createMany` validate each body against the document's `create` section and `replace` against its `replace` section, as the server parses them (`validateCreate`, `validateCreateMany`, `validateReplace` on `SchemaValidator`):

- A member the body must name and leaves out is E2090.
- A member the body does not write is E2091.
- A member no field has is E2076.
- Each value is held to its field's type, enum and bounds, and a list, a column of structs included, to its element counts (E2077).
- A typed document is held to the rules its `members` state for the write, at any depth, through a list's `element` and a map's `values`, and through a type that holds itself.
  - Each member the write requires and the document leaves out, each fixed-size array of another length than its `exact_items`, each member sent under two names that differ only in case, and each member that breaks its constraints, is E2077 on the field, its `path` the member's JSON Pointer; several throw `SchemaValidationErrors`.
  - No default is filled in, and [what the document does not state](patch-validation.md#checking-a-write-before-it-is-sent), such as a member of the wrong type, is the server's to judge.

`onConflict` is validated against the document too (`validateConflict`): a target neither `KEY_CONFLICT` nor in `unique` is E2067 on `on_conflict`, and `merge` where `operations` lists no `update` E2067 on `resolution`. A key of another number of values than the document's `key` columns is `RangeError`, as for `patch`.

In a browser, `ETag` and `Location` are not CORS-safelisted response headers: a cross-origin page reads them, and so `etag` and `location`, only when the server lists them in `Access-Control-Expose-Headers`. A write with `ifMatch` sends a header that is not safelisted either, so the preflight's `Access-Control-Allow-Headers` must name `If-Match`.

## Patching

`patch` sends a JSON Merge Patch (RFC 7396): a field set to a value replaces it (objects merge recursively, their `null` members delete keys), a field set to `null` removes it.

```typescript
await products.patch("prod-123", { name: "Updated", labels: { tier: "gold", legacy: null } });
await products.patchMany(["id1", "id2"], { category: "archive" });

// prefs: { city: string; units: string; label?: string }: the city changes, units keeps its stored value.
await accounts.patch("one", { prefs: { city: "Bath" } }); // body {"prefs":{"city":"Bath"}}

// A key of several columns: the schema's key is ["warehouse_id", "sku"].
const stock = client.resource<Stock, [string, string]>("stock");
await stock.patch(["w1", "a/b"], { qty: 3 }); // PATCH /stock/w1/a%2Fb
```

The input type, `PatchInput<T>` (shared by `patch` and `patchMany`), takes any subset of the row's fields, and types a JSON object field as a merge document, `MergeDocument<T>`: any subset of its members at every depth. So a caller names only the members to change and never supplies a sibling's value just to satisfy the compiler (a value that, sent, would overwrite whatever another writer stored there).

- Each member keeps its leaf type (`MergeValue<T>`).
- An array replaces the stored array whole, so its elements need their full type.
- A value with `toJSON` (a `Date`) replaces as itself.
- A complete object is still a valid merge document, as long as it holds no `null` for a member the type always carries (below).

The body is the input as given; the server merges it into the stored document, leaving the members it does not name.

### Removing values with null

`null` follows the server's rules for removal:

- On a field of the row it clears the field, which the server takes where the schema marks the path `nullable`, its `allowed_ops` list `remove` and it is not marked `required`, a field required on patch, whose `null` is E2064 (checked by `validateBeforeSend`).
- Within a document it removes a member, and compiles only on a member the type says may be absent: one declared optional (`label?: string`, a Go member with `omitempty`) or an index-signature entry (`Record<string, V>`, a Go map's key).
- A member the type always carries (`units: string`, even when typed `string | null`) is one the server's Go type writes back on every encode, so the server refuses its removal (E2077) and the type takes no `null` for it.
- A merge into an optional member or a map entry the stored document lacks must carry every member that type requires, which only the server can judge (E2077) ([typed document behavior](typed-documents.md)).

### Row keys for patches

`patch` takes the row's key: one value for a key of one column, a tuple of a value per column, in key order, for a key of several (the schema document's `key`). The handle's second type parameter is the key's type (`ResourceKey`), one value (`KeyValue`) by default, so a key of another arity does not compile.

A key value is a string, a finite number, a bigint or a boolean, sent as its text: the server reads each segment as its column's text (Go `Table.ParseKey`), an integer column's as decimal digits, so pass a 64-bit integer past 2^53 as a bigint or a string ([integers past 2^53](#integers-past-253)).

With `validateBeforeSend`, a key of another number of values than the schema's `key` columns throws `RangeError` before sending, since the server's item route has a segment per column and would not route it.

`patchMany` names each row by one `id[]` value, which has no form for a key of several columns: a tuple throws `RangeError`, as does, with `validateBeforeSend`, any `patchMany` on a resource whose schema `key` has several columns, and the handle's type takes no tuple. Patch such rows one by one with `patch`.

### Values JSON cannot carry

`JSON.stringify` writes some values that are not `null` as `null`:

- `NaN`, `Infinity` and `-Infinity`.
- An invalid `Date` (its `toJSON` is `null`) and any other `toJSON` that returns `null`.
- `undefined`, a function or a symbol in an array.

A merge patch reads `null` as removing the member: `{ score: NaN }` or `{ seen: new Date("") }` would clear a nullable field exactly as `null` does, and inside a JSON document the server cannot tell it from an intended deletion; in a filter it is a NULL comparison.

The client encodes every JSON payload it sends (a patch body, a list's or a facet request's filter, a POST list body, a `request` body) through one encoder that refuses such a value with `UnencodableValueError` before anything is sent. It refuses whether or not `validateBeforeSend` is set and before any schema fetch, as Go's `encoding/json` refuses one; a number is its subclass `NonFiniteNumberError`.

- Its `pointer` is the member's JSON Pointer within the payload (`/prefs/readings/2`).
- Its `payload` is which payload (`"patch"`, `"filter"`, `"list body"` or `"request body"`).
- Its `value` is the value as passed.

Explicit `null`, finite numbers and every other JSON value are sent as `JSON.stringify` writes them; an object member that is `undefined` is left out, as `JSON.stringify` leaves it. A caller that used `NaN` to clear a field sends `null` instead.

## Integers past 2^53

A JavaScript `number` holds every integer up to 2^53 - 1 and rounds most past it. The client never hands over a rounded one: a 64-bit integer is refused, or read as a `bigint` if the client asks for that.

**By default** a number in an answer that a `number` would round throws `InexactNumberError`, whose `pointer` is its place in the body (`/items/0/counter`) and whose `text` is the number as sent.

- It holds for every answer, a `request`'s included, and needs no schema document.
- It covers a decimal sent as a number with more digits than a double holds. A float the server wrote always reads back as itself.
- A write whose answer is refused was performed: get the row rather than sending the write again.

**With `exactIntegers`** every member the schema document types as a 64-bit integer is a `bigint`, a small value too, so its type never depends on its value. Declare such members `bigint` in the row type:

```typescript
interface Reading {
  id: bigint;
  counter: bigint;
  ratio: number;
}

const exact = createClient({ baseURL: "https://api.example.com/api", exactIntegers: true });
const readings = exact.resource<Reading, bigint>("readings");

const { item } = await readings.get(9007199254740993n);
await readings.patch(item.id, { counter: item.counter + 1n });
const later = await readings.list({ filter: { counter: { $gt: item.counter } } });
```

- It covers a list's items, a get's row, the rows either expands and a write's answer: a column, a list of integers, and a member of a JSON document that the schema document names.
- A member no schema document lists, and a `request`'s answer, follow the default.
- Facet and group keys, aggregates and related ids are text in both modes, exact as sent.
- The client fetches the schema documents it needs before the request, and [caches them](typescript-validation.md#the-schema-cache). A call whose document cannot be fetched fails unsent.
- `JSON.stringify` throws for a `bigint`, so convert one before logging or storing the row as JSON.

**In a request** a `bigint` is sent as the number it is, in either mode: a filter's operand, a create, replace or patch body, a `request` body and a key.

**On the server**, `json:",string"` on a scalar field carries it as a JSON string in both directions, which any JavaScript client reads exactly: declare it `string` ([struct tags](../reference/struct-tags.md)).

## Call a server's own routes

quarry's routes are the handle's methods. A server serves its own routes beside them (an action on a row, a report), and `request` sends to them with the client's own transport: its base URL, headers, timeout and `fetch`, the payload encoder, and the error decoding of the resource methods.

`request` is how a generated SDK binds those routes without a second HTTP client. It also sends to quarry's routes with a header field the methods do not set, such as `Prefer: return=minimal`.

```typescript
interface Archive {
  reason: string;
}

// POST /api/products/prod-123/archive with a body
const archived = await products.request<Product, Archive>("POST", { key: "prod-123", path: "archive", body: { reason: "discontinued" } });
// POST /api/stock/w1/a%2Fb/recount, answered 204
await stock.request<undefined>("POST", { key: ["w1", "a/b"], path: "recount", response: "none" });
// PATCH /api/products/prod-123 with Prefer: return=minimal, answered 204
await products.request<undefined>("PATCH", { key: "prod-123", body: { price: 30 }, response: "none" }, { headers: { Prefer: "return=minimal" } });
// Any path below baseURL
const status = await client.request<{ status: string }>("GET", "status");
```

### Request paths and bodies

`client.request(method, path, opts?, reqOpts?)` sends to `path` below `baseURL`, slashes at either end ignored. A handle's `request(method, opts?, reqOpts?)` sends to its collection, or to the row `opts.key` names, with `opts.path` below either. The key is a path segment per key value, in key order, written, escaped and refused as `patch` does it (a key of no value, or a value spelt `""`, `"."` or `".."`, is `RangeError` before sending).

A `path` is sent as given, so escape a dynamic segment of it with `encodeURIComponent`, which leaves `.` and `..` as they are. A path with any of these is `RangeError` before sending:

- A query or fragment.
- An empty segment.
- A `.` or `..` segment, spelt with dots or escaped (`%2e`).
- A `\`, which URL parsing reads as a `/`, or a space at the end, which it drops: `items\..\admin` and `items/.. ` would be dot segments there. `encodeURIComponent` escapes both.
- An ASCII control character.
- A `%` that escapes no byte.

URL parsing in the client, a proxy or the server's router resolves a dot segment, so `items/../admin` would reach `/admin`. Go's `quarryclient` refuses the same paths in `Call.Path`, and both hold to `testdata/request_paths.json`.

Query parameters go in `opts.query`, a `URLSearchParams` or a record of strings. `opts.body` is the JSON body, sent as `application/json`; unset, the request has no body and no `Content-Type` (`null` is a body). `reqOpts` carries the call's `headers` and `signal`, as for every method, and the method is sent as given.

### What a request resolves

`R` is the response type and `B` the body's, both stated by the caller and checked by nothing at run time. A request never reads the schema, so `validateBeforeSend` changes nothing it sends; a handle's key type `K` still holds a key's arity at compile time. What a call resolves follows `opts.response`:

| `response` | 2xx with a JSON body | 204, empty or non-JSON 2xx | Non-2xx |
|---|---|---|---|
| `"json"` (default) | The body, as `R` | `ResponseError`, as `list` and `patch` read it | `ApiError`, as the resource methods read it: quarry's error body, an RFC 9457 problem, or the status |
| `"none"` | `undefined`; the body is discarded | `undefined` | The same `ApiError` |

`"none"` compiles only for an `R` that `undefined` is (`undefined`, `void`, or the default `unknown`), so a call that resolves nothing is typed so; a route answered 204 takes `"none"`. A body holding a value JSON would write as `null` (`NaN`, an invalid `Date`) is `UnencodableValueError` (`payload` `"request body"`) before anything is sent. Like every method, `request` does not read its receiver: a binding may destructure it.
