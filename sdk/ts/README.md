# @ashtonian/quarry

TypeScript client for APIs built on the Go `quarry` package:

- Type-safe filter and sort builders.
- Schema discovery, and client-side validation for the shared schema contract.
- Cursor pagination and facets.
- The reads and writes of a row (get, create, replace, JSON Merge Patch updates, delete, restore) with the `ETag` that holds a write to the state it read.
- One typed request method for the routes a server serves beside quarry's.

Its request and response shapes are the server's wire format, verified against fixtures the Go package emits. A generated SDK keeps its types and a thin binding and takes the rest from here: [generated SDKs](../../docs/guides/generate-a-typescript-sdk.md).

Zero runtime dependencies. Runs wherever `fetch` and `AbortSignal.any` exist: Node.js 22.13 or later (the `engines` floor, which CI tests exactly), current browsers, Deno and edge runtimes. The package is an ES module; its exports' `default` condition also serves `require`, which loads ES modules on every Node.js the `engines` floor admits.

## Install

Install the published package:

```bash
npm install @ashtonian/quarry
```

To build and package a local checkout from this directory:

```bash
pnpm install --frozen-lockfile
pnpm run build
pnpm pack
```

Install the resulting tarball in the consuming project with `npm install /path/to/tarball.tgz`, or use your workspace package setup. The import name is `@ashtonian/quarry` for both registry and local installations.

The tarball's README names this repository's pages absolutely, at the tag of the package's version ([the packed README](../../docs/internals/sdk-publication.md#the-packed-readme)).

## Quick start

```typescript
import { createClient, filter } from "@ashtonian/quarry";

interface Product {
  id: string;
  name: string;
  category: string;
  price: number;
  labels: Record<string, string>;
}

const client = createClient({ baseURL: "https://api.example.com/api", validateBeforeSend: true });
const products = client.resource<Product>("products");

const page = await products.list({
  filter: filter<Product>().where("category", "books").where("price", { $lt: 20 }).build(),
  sort: "-price,name",
  pageSize: 25,
  includeTotal: "exact",
});
console.log(page.items, page.page_info.total_count, page.page_info.end_cursor);
```

## Where to start

- **Guides:** [query](../../docs/guides/typescript-queries.md), [read and write rows](../../docs/guides/typescript-rows.md), [validate requests](../../docs/guides/typescript-validation.md) and [generate a TypeScript SDK](../../docs/guides/generate-a-typescript-sdk.md).
- **Reference:** [requests and answers](../../docs/reference/typescript-sdk-requests.md), [errors](../../docs/reference/typescript-sdk-errors.md), and the server's [error codes](../../docs/reference/error-codes.md) and [HTTP requests](../../docs/reference/http-requests.md).
- **Operations:** [operate the TypeScript SDK](../../docs/operations/typescript-sdk.md).
- **What the client leaves to the server:** [TypeScript and Go clients](../../docs/guides/clients.md#typescript-client), with JavaScript's numeric limits.
- **A server to call:** the [example server](../../examples/server/README.md).
- **Everything else:** the [documentation index](../../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Create a client and a handle on a collection | `createClient`, `client.resource` | [Configuration](#configuration), [resource paths and schema names](../../docs/reference/typescript-sdk-requests.md#resource-paths-and-schema-names) |
| Build a filter and a sort | `filter`, `and`, `or`, `not`, `sort` | [Filtering](../../docs/guides/typescript-queries.md#filtering) |
| Have the compiler refuse what the server would | `ResourceCapabilities`, `resource<T, K, C>` | [Typed resources](../../docs/guides/typescript-queries.md#typed-resources) |
| List a page, or walk every page | `list`, `listAll` | [List options](../../docs/reference/typescript-sdk-requests.md#list-options), [a list's answer](../../docs/reference/typescript-sdk-requests.md#a-lists-answer) |
| Expand relations, search, group and aggregate | `expand`, `search`, `groupBy`, `aggregate` | [Expansion](../../docs/reference/typescript-sdk-requests.md#expansion), [search](../../docs/reference/typescript-sdk-requests.md#search), [groups and aggregates](../../docs/reference/typescript-sdk-requests.md#groups-and-aggregates) |
| Count facets | `facets` | [Facets](../../docs/guides/typescript-queries.md#facets) |
| Send a filter too long for a URL | `maxURLLength`, `listBodyMethod` | [Large filters](../../docs/guides/typescript-queries.md#large-filters) |
| Read, create, replace, delete and restore rows | `get`, `create`, `createMany`, `replace`, `delete`, `deleteMany`, `restore` | [Reads and writes of a row](../../docs/guides/typescript-rows.md#reads-and-writes-of-a-row) |
| Patch rows | `patch`, `patchMany` | [Patching](../../docs/guides/typescript-rows.md#patching) |
| Call the routes a server serves beside quarry's | `request` | [Call a server's own routes](../../docs/guides/typescript-rows.md#call-a-servers-own-routes) |
| Refuse a request before sending it | `validateBeforeSend`, `validator`, `schema`, `schemas`, `invalidateSchemas` | [Validate requests](../../docs/guides/typescript-validation.md) |
| Handle a failed call | `ApiError`, `Code`, `ResponseError`, `SchemaValidationError` | [Errors](../../docs/reference/typescript-sdk-errors.md) |
| Generate an SDK over it | Its types and a binding per operation | [Generate a TypeScript SDK](../../docs/guides/generate-a-typescript-sdk.md) |

## Configuration

`createClient(cfg: ClientConfig)`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `baseURL` | string | — (required) | API origin and prefix (`https://api.example.com/api`); a resource's path and its schema are below it. A trailing slash is ignored |
| `headers` | `Record<string, string>` | none | Headers sent with every request (e.g. `Authorization`). Names are case-insensitive: a request's own `headers` replace them, and a `content-type` replaces the default rather than joining it |
| `fetch` | `typeof fetch` | `globalThis.fetch` | Fetch implementation every request goes through: the place for an authentication or retry wrapper ([generated SDKs](../../docs/guides/generate-a-typescript-sdk.md#authentication-and-retry)). It is given `redirect: "manual"`, which a wrapper passes on ([redirects](../../docs/operations/typescript-sdk.md#redirects)) |
| `schemaPrefix` | string | none: schemas beside the collections | Path below `baseURL` of the schema endpoints, for a server that mounts them elsewhere: `{schemaPrefix}/schemas/{name}`, `{schemaPrefix}/schemas`. Slashes at either end are ignored; `createClient` throws `RangeError` for a prefix a [`request` path](../../docs/guides/typescript-rows.md#call-a-servers-own-routes) may not be |
| `validateBeforeSend` | boolean | `false` | Validate filters, sorts, includes, expansions and their masks, facets, field masks, search, patches, create and replace bodies and the number of a key's values against the server schema before sending |
| `timeout` | positive integer (ms), at most 2^31 - 1 | `30000` | Per-request deadline, combined with any caller `AbortSignal`. `createClient` throws `RangeError` for any other value, `0` included |
| `maxURLLength` | positive integer or `Infinity` | `8000` | The longest URL, in characters, `list`, `listAll` and `facets` send as a GET. Past it the same request is sent as a JSON body by `listBodyMethod` ([large filters](../../docs/guides/typescript-queries.md#large-filters)); `Infinity` sends every list as a GET. `createClient` throws `RangeError` for any other value |
| `listBodyMethod` | `"POST"` or `"QUERY"` | `"POST"` | The method of a list past `maxURLLength`: `POST /{resource}/query`, or `QUERY /{resource}` ([RFC 10008](https://www.rfc-editor.org/rfc/rfc10008.html)), which a browser's preflight and every proxy on the way must allow ([large filters](../../docs/guides/typescript-queries.md#large-filters)). `createClient` throws `RangeError` for any other value |
| `schemaMaxAge` | non-negative integer (ms), or `Infinity` | `60000` | How long a cached schema document is fresh ([the schema cache](../../docs/guides/typescript-validation.md#the-schema-cache)); `0` fetches it again on every use, `Infinity` keeps it until `invalidateSchemas`. `createClient` throws `RangeError` for any other value |
| `maxResponseBytes` | positive integer | `10485760` (10 MiB) | The most bytes of a response body the client reads, as Go `quarryclient`'s `max_response_bytes`: past it the client reads no more and cancels the body. `createClient` throws `RangeError` for any other value |
| `exactIntegers` | boolean | `false` | Read every member a schema document types as a 64-bit integer as a `bigint`, whatever its magnitude ([integers past 2^53](../../docs/guides/typescript-rows.md#integers-past-253)). Off, a number a JavaScript number would round is an `InexactNumberError` |

More on two of those options:

- `schemaMaxAge`: past it, `schema()` and `validator()` fetch the document again and wait, and a validating call validates against it while it is fetched again in the background.
- `maxResponseBytes`: past it a 2xx is `ResponseTooLargeError`, and a refused request an `ApiError` of its status alone whose `cause` is that error.

## Server Contract

The client calls the routes Go `exchange.Routes` and `exchange.SchemaRoutes` build, which `quarryhttp` mounts on a `net/http` router; the [example server](../../examples/server/) serves every one, with `baseURL` set to its origin and `/api`. `request` sends to the server's own routes, and to quarry's with a header field the typed methods do not send ([other routes](../../docs/guides/typescript-rows.md#call-a-servers-own-routes)). Every public method has a row:

| Client call | Request | Served in Go by |
|---|---|---|
| `list(opts)` | `GET /{resource}?filter=&sort=&cursor=&offset=&page_size=&include_total=&include_deleted=&search=&include=&facets=&group_by=&aggregate=&group_sort=&group_limit=&fields=&expand=&fields[<relation>]=` | The list route: `Table.ParseList`, then `Resource.List` (`Resource.ListPartial` under a `fields` mask) |
| `list(opts, { method: "POST" })`, or a list URL past `maxURLLength` | `POST /{resource}/query` with `{"filter": {…}, "sort", "cursor", "offset", "page_size", "include_total", "include_deleted", "search", "include": […], "facets": […], "group_by": […], "aggregate": […], "group_sort": […], "group_limit", "fields": […], "expand": […], "fields[<relation>]": […]}` as `application/json` ([HTTP contract](../../docs/reference/http-requests.md#the-same-request-as-a-post-body)) | The query route: `Table.ParseListRequest`, then as the GET; each transport's cursors continue the others' |
| `list(opts, { method: "QUERY" })`, or a list URL past `maxURLLength` with `listBodyMethod: "QUERY"` | `QUERY /{resource}` with the POST's body and media type ([HTTP QUERY](../../docs/reference/http-requests.md#http-query)) | The list route's path: `Table.ParseListRequest`, then as the GET |
| `listAll(opts)` | `list` repeated with `cursor = page_info.end_cursor` while `page_info.has_next_page`, an `offset` going with the first request alone, each page on the transport `list` would take; a next page without an `end_cursor`, or with the cursor just sent, is a `ResponseError` | The list route |
| `get(key, opts)` | `GET /{resource}/{value}/…?include=&fields=&expand=&fields[<relation>]=`, the key as `patch` sends it → the row, its `_relations`, `_truncated`, `_path_relations`, `_path_truncated` and `_expanded` split off into `Row<T>`, and the answer's `ETag` | The item route: `Table.ParseKey`, `Table.ParseGet`, then `Resource.Get` (`GetPartial` under a mask); 304 for an `If-None-Match` naming the tag, a key that names no row 404 E2101, any other parameter E2067 |
| `create(body)` | `POST /{resource}` with one row's body (`application/json`) → `{ created }`, with the answer's `ETag` and `Location` | The collection's create route: `Table.ParseCreateRequest`, then `Resource.Create`, answered 201; a key or unique value another row holds is 409 E2093, a reference that names no row 409 E2099 |
| `createMany(bodies)` | `POST /{resource}` with an array of row bodies → `{ created }` in the array's order, with no `ETag` or `Location` | The same route, all rows or none; past `write.max_rows` E2096, rows sharing a key E2097, a refusal naming its row by `index` |
| `create(body, { onConflict })`, `createMany(bodies, { onConflict })` | `POST /{resource}?on_conflict=<target>&resolution=merge\|skip` → `{ created, updated, existing, indexes }` | The create route with `quarry.OnConflict`: a row that conflicts on the target is written into the existing row, each member it names whole, or left as it stands; 201 when every row was created, else 200 |
| `replace(key, row, { ifMatch })` | `PUT /{resource}/{value}/…` with the row whole (`application/json`), under `If-Match` when given → `{ updated }` and the answer's `ETag` | The item route: `Table.ParseReplaceRequest`, then `Resource.Replace` under the row's lock; a held member of another value 409 E2092, a stale `If-Match` 412 E2094, a server that requires preconditions 428 E2095 without one |
| `patch(key, input, { ifMatch })` | `PATCH /{resource}/{value}/…` with a JSON Merge Patch body (`application/json`), under `If-Match` when given: a path segment per key column, in key order, each escaped on its own with `encodeURIComponent` → `{ updated }` and the answer's `ETag` | The item route, a path parameter per key column: `Table.ParseKey` reads each segment as its column's text, `Table.ParsePatchRequest` the patch, then `Resource.Update(…, quarry.ByKey(key), …)`; a key that names no row is 404 E2101, a stale `If-Match` 412 E2094 |
| `patchMany(ids, input)` | `PATCH /{resource}?id[]=…&id[]=…` with a JSON Merge Patch body (`application/json`), each `id[]` the one value of a key of one column | The batch route: `Table.ParseKey` per `id[]`, `Table.ParsePatchRequest`, `Resource.Update(…, quarry.ByKeys(…), …)`; a key that updated no row is an item of `failed` (E2101) |
| `delete(key, { ifMatch })` | `DELETE /{resource}/{value}/…`, under `If-Match` when given → `{ deleted }`, the row as it stood | The item route: `Resource.Delete(…, quarry.ByKey(key), …)`, a soft delete on a resource with a deleted column; a key that names no row 404 E2101, a stale `If-Match` 412 E2094 |
| `deleteMany(ids)` | `DELETE /{resource}?id[]=…&id[]=…`, each `id[]` the one value of a key of one column → `{ deleted, failed? }` | The batch route: `Table.ParseKey` per `id[]`, `Resource.Delete(…, quarry.ByKeys(…), …)`; a key that deleted no row is an item of `failed` (E2101) |
| `restore(key)` | `POST /{resource}/{value}/…/restore`, no body → `{ updated }` and the answer's `ETag` | The restore route of a resource with a deleted column: `Resource.Restore(…, quarry.ByKey(key), …)`; a key that names no row, deleted or not, 404 E2101 |
| `facets(fields, opts)` | `GET /{resource}?page_size=0&facets=a,b&filter=`, a list for no rows, or the same list's body on the transports `list` takes, with `"page_size": 0` → the page's `facets` | The list route, the page empty: `cursor`, `sort`, `include`, `expand`, `fields` or `fields[<relation>]` beside `page_size=0` is E2067, as are facets of a resource whose `operations` list no `facets`; the client refuses facets of no field as the server does, before sending |
| `schema()` | `GET /{schemaPrefix}/schemas/{name}` | `exchange.SchemaRoutes`'s document route: the document with its `ETag`, or 404 E2078 |
| `schemas()` | `GET /{schemaPrefix}/schemas` → `{ schemas: […] }` | `exchange.SchemaRoutes`'s list route |
| `validator()` | `schema()`'s request; one validator per cached document | The schema route |
| `invalidateSchemas(name?)` on the client | Nothing: the next use of the document, or of every document, sends `schema()`'s request | — |
| `resource(path, opts)` | Nothing: a handle whose calls send the requests above | — |
| `request(method, path, opts)` on the client | `{method} /{path}?{query}`, below `baseURL`, with `opts.body` as `application/json` when set | The route it names: one of `exchange.Routes`'s, or the server's own |
| `request(method, { key, path, query, body })` on a handle | `{method} /{resource}/{value}/…/{path}?{query}`: the collection, or the row `key` names with a path segment per key value as `patch` sends it, then `path` below either | The route it names: the server's own (an action on a row), or one of `exchange.Routes`'s sent with header fields of the caller's (`Prefer: return=minimal`) |

## When it fails

- **`ApiError`.** The server refused the request, or failed it: its `code` says which ([error codes](../../docs/reference/error-codes.md)).
- **`SchemaValidationError`.** The client refused the request before sending it, under `validateBeforeSend`.
- **`ResponseError`.** A 2xx without the JSON the call reads, usually a proxy or a route that is not quarry's.
- **`ResponseTooLargeError`.** A body past `maxResponseBytes`: lower the page size or narrow the field mask.
- **`InexactNumberError`.** An answer holds an integer or decimal a JavaScript number would round. Set `exactIntegers`, or declare the server's field `json:",string"` so that it travels as a string.
- **A 414 on a long filter.** A proxy takes a shorter URL than `maxURLLength`: lower it, so that the list goes as a body ([large filters](../../docs/guides/typescript-queries.md#large-filters)).
- **A 412 `E2094`.** Another write moved the row since its tag was read: get it again, reapply the change and send it.

Each of these, with the rest, is in [troubleshooting](../../docs/operations/typescript-sdk.md#troubleshooting). The client retries nothing: what is safe to send again is in [deadlines and retries](../../docs/operations/typescript-sdk.md#deadlines-and-retries).

## Security

- Credentials go in `headers` (`Authorization`), sent with every request to `baseURL`'s origin and to no other. The client follows a redirect itself, within that origin alone; one that leads elsewhere is a `ResponseError`, with no header and no body sent there ([redirects](../../docs/operations/typescript-sdk.md#redirects)). A `fetch` of your own that follows redirects takes that over.
- A response body is read to `maxResponseBytes` at most, so a server or proxy answering an unbounded body cannot exhaust the client's memory.
- Filters, sorts, patch values, create and replace bodies and `request` bodies and queries are encoded as JSON and query parameters with `URLSearchParams`, and each key value is escaped into its own path segment, so a value never changes a request's structure. A number JSON cannot carry is refused rather than sent as `null`, so it never changes a request's meaning.
- A `request` path is sent as given: a binding that builds one from caller text escapes it. A path that would resolve to another target (a `.` or `..` segment, escaped or not, a `\`, a space at the end) or change the URL's structure (a query, a fragment, a control character) is refused before sending.
- The server validates every request; these refusals are a convenience, not a control.
- `validateBeforeSend` checks a request against the server's schema before it leaves; the server validates it again whatever the client does, so client-side validation is a convenience, not a control.
- `ApiError.message` is the server's text: whether to show it to a user is the application's decision.
- An `etag` and a `location` are the server's text too, sent back as given: `ifMatch` puts a tag in `If-Match` and nowhere else, and the client never requests the `location` a create returns.

## Code map

| File | Responsibility |
|---|---|
| `src/client.ts` | `createClient` — requests, schema cache, pagination, the reads and writes of a row with their `etag` and `ifMatch`, facets, and `request` for the server's own routes |
| `src/exact.ts` | Where an answer holds the 64-bit integers a schema document types, which `exactIntegers` reads as bigints |
| `src/rows.ts` | The row types: `GetOptions`, `Row`, `CreateResult`, `DeleteResult` |
| `src/validate.ts` | `SchemaValidator` — validation + schema introspection per resource |
| `src/filter/builder.ts` | `FilterBuilder` (immutable field conjunctions), `and` / `or` / `not`, `SortBuilder` |
| `src/filter/validate.ts` | `validateFilter` / `validateSort`, mirroring the Go parser |
| `src/filter/types.ts` | Filter, list, page, facet and search schema wire types (`SearchSchema`, `SearchMode`) |
| `src/filter/capabilities.ts` | `ResourceCapabilities`, `FieldCapability` and `WriteCapability`, the declarations of [typed resources](../../docs/guides/typescript-queries.md#typed-resources), and the filter, sort, include, facet, mask and expand types and the create and replace bodies (`CreateInput`, `ReplaceInput`) each `X` derives, row type or declaration |
| `src/patch/validate.ts` | `validatePatch` — merge-patch semantics (null = remove) |
| `src/patch/document.ts` | A typed document held to the member rules its section states, written whole or merged |
| `src/patch/value.ts` | One value's type, constraints and element counts, and a relation's keys |
| `src/patch/body.ts` | `validateCreateBody` / `validateReplaceBody`, a create or replace body judged as the Go parser judges it |
| `src/patch/pattern.ts` | Patch path lookup: exact key, else the most specific `*` / `**` pattern, as `quarry/patch` resolves it |
| `src/patch/types.ts` | Patch schema, result and input types: `PatchInput`, and the merge documents of JSON object fields (`MergeDocument`, `MergeValue`); `ValueSchema`, what a patch path's or a body member's value must be, and the create and replace bodies (`BodySchema`, `BodyFieldSchema`) |
| `src/schema.ts` | `ResourceSchema` (the schema document), `SCHEMA_VERSION`, `KEY_CONFLICT`, `KeySource`, `UniqueSchema` |
| `src/core/codes.ts` | `Code`, the codes quarry answers by name, held to the server's catalog (`testdata/error_codes.json`) |
| `src/core/errors.ts` | `ApiError`, `ResponseError`, `ResponseTooLargeError`, `InexactNumberError`, `UnencodableValueError`, `NonFiniteNumberError`, `SchemaResourceError`, `SchemaValidationError`, `SchemaValidationErrors`, `SchemaVersionError` |
| `src/core/json.ts` | `encodeJSON`, the one encoder of every JSON payload the client sends, which writes a bigint as a number and refuses every value it would write as `null` that is not `null`; `decodeJSON`, the reader of every response, which finds the numbers `JSON.parse` rounds; RFC 6901 pointer tokens |
| `src/core/decimal.ts` | Decimals and integers compared exactly, and whether a JavaScript number holds one |
| `src/core/problem.ts` | RFC 9457 `Problem` and `FieldError`: recognition and normalization |
| `src/core/wire.ts` | `Wire` and `fromWire`, a string-wire operand's value as Go's `core.FromWire` reads it; `trimSpace`, text trimmed as the server's `strings.TrimSpace` trims an include, expand or fields name and a search (U+0085 trimmed, U+FEFF kept, unlike `String.prototype.trim`) |
| `src/core/types.ts` | Shared types: `ErrorBody`, `FieldType`, `KeyValue`, `ResourceKey`, `RequestOptions`, `ListRequestOptions`, `WriteRequestOptions` (a write's `ifMatch`), `SendOptions` and `ResourceSendOptions` (a `request`'s query, body and response), `ResourceOperation` and `WriteOperation` (the verbs a schema document names) |
| `scripts/pack-readme.js` | The README a tarball carries: `prepack` names each relative link at the release's tag and `postpack` restores the file ([the packed README](../../docs/internals/sdk-publication.md#the-packed-readme)) |

### What each import holds

| Import | Contents |
|---|---|
| `@ashtonian/quarry` | `createClient`, `SchemaValidator`, `SCHEMA_VERSION`, `KEY_CONFLICT`, builders and combinators, validators, all types, the row types (`GetOptions`, `Row`, `CreateResult`, `CreateIndexes`, `DeleteResult`) and the create options (`CreateRequestOptions`, `ConflictOptions`) among them |
| `@ashtonian/quarry/core` | `Code`, `ApiError`, `ResponseError`, `ResponseTooLargeError`, `InexactNumberError`, `UnencodableValueError`, `NonFiniteNumberError`, `SchemaResourceError`, `SchemaValidationError`, `SchemaValidationErrors`, `SchemaVersionError`, `ConstraintName`, `ConstraintFailure`, `ErrorBody`, `Payload`, `Problem`, `FieldError`, `FieldType`, `KeyValue`, `ResourceKey`, `RequestOptions`, `ListRequestOptions`, `WriteRequestOptions`, `SendOptions`, `ResourceSendOptions`, `ResourceOperation`, `WriteOperation` |
| `@ashtonian/quarry/filter` | `filter`, `and`, `or`, `not`, `sort`, `validateFilter`, `validateSort`, list / facet / schema types, `ResourceCapabilities`, `FieldCapability`, `WriteCapability`, `BodyCapabilities`, `ReplaceCapabilities` and the types they derive, `CreateInput` and `ReplaceInput` among them |
| `@ashtonian/quarry/patch` | `validatePatch`, `validateCreateBody`, `validateReplaceBody`, patch schema and result types, `PatchInput`, `MergeDocument`, `MergeValue`, `ValueSchema`, `BodySchema`, `BodyFieldSchema` |

### Tests

```bash
pnpm install --frozen-lockfile
pnpm run check        # TypeScript 7 native build-mode check over sources and tests
pnpm run check:compat # TypeScript 6 tooling API compatibility (tsc6)
pnpm run lint         # eslint, typescript-eslint strict type-checked
pnpm test             # vitest
pnpm run build        # emits dist/
pnpm run bench        # time and heap bytes of each operation, in go test -bench's form
```

Development requires Node.js 22.13 or later and pnpm 12 at the version `packageManager` pins; CI installs that version. `pnpm-workspace.yaml` sets `pmOnFail: ignore`, so another local pnpm runs as itself instead of switching: pinning would make pnpm write a second YAML document into `pnpm-lock.yaml`, which GitHub's dependency graph, its SBOM export and Dependabot alerts do not read.

What CI and the release check run is in [the TypeScript SDK's checks](../../docs/internals/verification.md#the-typescript-sdks-checks), and the fixtures that hold the client to the server in [the TypeScript SDK's fixtures](../../docs/internals/wire.md#the-typescript-sdks-fixtures).
