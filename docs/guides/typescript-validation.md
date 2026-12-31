# Validate requests with the TypeScript SDK

How the [TypeScript SDK](../../sdk/ts/README.md) reads a resource's schema document, refuses a request the server would refuse before sending it, and caches the documents it reads.

## Read a resource's schema

```typescript
const v = await products.validator();
v.filterableFields();       // ["category", "id", "labels", "name", "price"]
v.operatorsFor("price");    // ["eq", "ne", "gt", "gte", "lt", "lte", "in", "nin"]
v.enumValuesFor("category");
v.includableFields();       // relation fields a list can `include`
v.expandableFields();       // relation fields a list can `expand`
v.relationTarget("reviews"); // the resource whose rows an expansion of reviews returns
v.expandPerItem("reviews", ["reviews"], 50); // the most reviews each item of a 50-row page carries, under the resource's page sizes
v.maskableFields();         // the names a `fields` mask may hold
v.keyColumns();             // ["id"]: the key columns, in key order
v.serves("facets");         // whether the document's operations serve facets
```

The document lists every name the server's filter accepts, the resource's key included whether or not it is tagged, and for each the operators the server takes on it: a field that declares one NULL test (`null`, `not_null`, `exists`) lists all three. `filterableFields()` and `operatorsFor()` read them as listed.

### How rows are written

The document also says how the resource's rows are written:

- `operations`, the verbs the server serves (`ResourceOperation`), so a UI offers only those, and `v.serves(operation)` reads them, a document that lists none (one no route of quarry's serves) serving every one.
- `key_source` (`KeySource`: `client`, `generated`, `client_or_generated` or `database`), where a created row's key comes from, the create body's key members optional under `client_or_generated`, where the server makes the key of a body that names none.
- `tenancy` (`Tenancy`: `tenant`, `global` or `none`), whose rows the resource holds, the server refusing a tenant-scoped request to a `none` resource with E2122.
- `create` and `replace` (`BodySchema`), the members of each body, each a `BodyFieldSchema` with its value's `ValueSchema`, `required` and constant `default`.
- In `create`, `replace` and `patch`, a typed document's `members` (`ValueSchema.members`, through a list's `element` and a map's `values`).
  - Each is a `BodyFieldSchema` saying what that section's write does with the member left out: `required` where it refuses to (`required_at` the members that refusal names, where they are not the member itself) and `default` where it gives the member more than its zero value.
  - Each comes with the member's constraints, which hold an empty value where `refuses_empty` says so, `exact_items`, how many elements a fixed-size array holds, and `repeats` in place of the rules of a type below itself.
- In `patch`, a path a patch may not clear marked `required`, its `allowed_ops` without `remove`.
- Each filter field's `writable`, the verbs (`WriteOperation`) that take it from a client.

The schema document carries its format version; the client reads version `SCHEMA_VERSION` and refuses any other with `SchemaVersionError`, so a document whose members changed meaning never validates a request.

## Validate before sending

With `validateBeforeSend: true` the schema is fetched from the [cache](#the-schema-cache) and every filter, sort, include, expansion, facet, field mask, search, `includeTotal`, `includeDeleted` and patch is validated first, by `list` and `facets` alike:

- An `includeTotal` the document's `list.totals` leaves out, `"exact"` on a resource that answers estimated totals alone, throws the server's E2067 on `include_total`; a document without `totals`, from a server that predates it, leaves the parameter to the server.
- `includeDeleted` on a resource whose document says it keeps no deleted rows (`list.deleted_rows: false`) throws the server's E2067 on `include_deleted`; a document without `deleted_rows`, from a server that predates it, leaves the parameter to the server.

A list is checked in the order the server parses it (`include_total`, `include_deleted`, search, the filter, sort, include, facets, the field mask, the expansions), so a list with several faults is refused with the server's first, naming the same field or parameter. `testdata/filter_conformance.json` holds a search beside an unknown filter field, `include_deleted` beside a search and an exact `include_total` beside `include_deleted`, each with what the server's refusal names.

`list` and `facets` encode the filter once. An omitted filter, `null` or an empty object means no filter. A non-null value that encodes as an array or scalar raises E2067 on `filter` before any request, even with schema validation off. This includes the result of a custom `toJSON` method.

Validation and transport use the same JSON.

- A `Date` is checked as the RFC 3339 text it travels as.
- An `undefined` member, which the wire never carries, is neither refused nor counted against `max_operations`.

A search on a resource whose schema has no search enabled is E2067, as the server answers. So are facets of a resource whose `operations` list no `facets` (`validateFacetsServed`), after the list's other checks, as exchange's list route refuses them once the list parses and as its OpenAPI document leaves them out; `facetableFields()` is then empty.

A patch path is looked up as the server looks it up: its exact key, else the most specific `*` / `**` pattern that matches it. A merge patch's typed document is held to the `patch` section's member rules as a [create's](typescript-rows.md#reads-and-writes-of-a-row) is to its own, a null deleting a member and a member it leaves out standing as stored.

A filter's relation predicates (`$some`, `$none`, `$is`, `$is_not` on a field whose `relation.target` names another resource) validate against that resource's schema, which the client fetches the same way, two levels deep. A JSON array of objects' element filters validate against its `elements`, and a scalar array's element conditions (`{"$some": {"$gte": 5, "$lt": 10}}`, typed by `ElementCondition<E>`) against its `element`, as do its `$contains` members.

A membership patch path whose relation targets a key of several columns lists them in `key` (`RelationKeyColumn`: `data_type`, `wire`, `number_kind`), and each of its values is an array of a value per column, in key order, validated as that column, repeats counted once.

`validateFilter` (with an optional `RelatedSchemas` lookup), `relatedTargets`, `validateSort` and `validatePatch` are also exported for direct use.

Concurrent calls that need a resource's schema share one request, sent with the first call's headers. It runs under the client's `timeout`, not any one call's `signal`: a call whose signal aborts rejects with the signal's reason while the others keep waiting, and the request is cancelled once every waiting call has aborted. A call with no signal always waits for the result.

A failed, cancelled or refused fetch is retried by the next call; only a schema the client reads is cached.

## The schema cache

The client caches one document per registry name, with the time the server last served it. A document is fresh for `schemaMaxAge` (a minute by default). After that:

- The next `schema()` or `validator()` fetches it again and waits for the answer.
- A validating call validates against the cached document and fetches it again in the background (stale-while-revalidate), so the request waits on no schema request; when that fetch fails, the cached document stays (stale-if-error) and the next validating call tries again.

A document is fetched once at a time per registry name, whoever asks; a caller that joins a background fetch and aborts does not cancel it.

A document's identity is its `resource` and `revision`, a hash of its content the server computes: a document fetched again with the cached one's revision keeps the cached object, frozen as before, and with it the validator built from it, while another revision replaces both. `schemas()` caches each document it lists the same way, and caches none of a listing it refuses a document of.

A server whose grammar differs per request (Go `exchange.RegisterResourceViews`, a tenant's declared fields) serves each request the document of its view, with that view's revision. The cache holds the documents this client's requests see: a client is one view, its `headers` and its `fetch`'s credentials picking it.

`client.invalidateSchemas(name)` drops one document and `client.invalidateSchemas()` every one, so the next use fetches it; call it when what picks the view changes, such as the user or tenant a `fetch` wrapper authenticates as. A fetch in flight for an invalidated name still answers its callers and caches nothing, and so does a `client.schemas()` in flight at any invalidation, whichever name it is of. Another name's cached document stays. The client keeps nothing of an invalidated name.

A cached document can be out of date: for up to `schemaMaxAge`, and past it until its background fetch brings back the current one. So with `validateBeforeSend`, a request refused against a document the call took from the cache is validated once more against the documents the server serves now, including the targets of expansion field masks on both list and get, fetched again: a field the view has just gained is sent rather than refused.

- The request is refused only when that second pass refuses it too, at the cost of one schema request per refusal.
- The second pass waits for its fetch, joining one in flight.
- When that fetch fails, the request is sent as it is: the server validates every request, so a refusal the cached document had right comes back from the server with the same code, and one it had wrong does not fail a request because the schema route is down.
- A call whose `signal` aborts during the fetch still rejects with the abort's reason and sends nothing.
- A request admitted, or refused against a document the call itself fetched, sends no extra request.

The client sends no `If-None-Match` of its own: in a browser that header would make a cross-origin schema request a preflighted one, which a server's CORS policy may refuse. A browser's HTTP cache that has stored the document revalidates it with the server's `ETag` itself, without a preflight, so a 304 saves the body there; elsewhere each fetch reads the whole document, a few kilobytes once per `schemaMaxAge`.

## What validation is held to

Go-emitted corpora pin client to server:

- `testdata/filter_conformance.json` records the server's verdict and error code on filters, sort strings and list requests.
- `testdata/patch_conformance.json` records them on merge patches.
- `testdata/create_conformance.json` and `testdata/replace_conformance.json` record them on create bodies, create batches and replace bodies (with the batch row a refusal names).

Each comes with the schema documents the registry serves; the client validates every input against those documents and must give the same answer, but for a refusal those documents do not state (`clientJudges: false`), which it leaves to the server.

A schema document without a filter, patch or sort section validates as one with no fields, as the server answers: each name is E2071, E2076 or E2079 (E2078 is the schema route's 404 for a resource the server does not register, read as an `ApiError`).

## What patch validation checks

Patch validation checks what the server checks per path:

- Patchable.
- Null only where `nullable`.
- The value's type.
- An integer within its Go kind (`number_kind`, exactly for kinds of 32 bits or fewer, and for every kind when the value is a `bigint` or the path's `wire` is `"string"`).
- The enum.
- The bounds (`min_length` / `max_length` in code points, or the decoded bytes of a base64 value; `minimum` / `maximum`, exact decimal text compared exactly with an integer or decimal and at the kind's precision with a float).
- An array's element type and element counts (`min_items` / `max_items`, and `exact_items` for a fixed-size array) with each element's enum and bounds.
- A relation's list of keys and their count once repeats are removed (`max_relation_values`, E2119).
- The operation count.

A field or path whose schema `wire` is `"string"` (Go `json:",string"`) takes its value as a JSON string holding it (`"9007199254740993"`, never a bare number), which the client checks as the server reads it; a 64-bit integer is then compared exactly, so declare such fields `string` in generated types.

## What is left to the server

The client does not check:

- Timestamp and UUID spellings.
- 64-bit integer ranges of filter operands.
- Values inside JSON documents.
- The `$contains` members of an array whose schema names no `element`.
- Geo operand shapes in filters.
- Nesting and cost bounds.
- Server-specific policy, a [replace's required members](policies.md#a-replace-under-a-policy) that a policy forbids among it.
