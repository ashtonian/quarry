# TypeScript SDK errors

Every error the [TypeScript SDK](../../sdk/ts/README.md) throws, when, and the fields it carries. For whoever handles a failed call.

The server's codes are in the [error codes](error-codes.md), and what to do about each failure in [operate the TypeScript SDK](../operations/typescript-sdk.md#troubleshooting).

## The errors a call throws

| Error | When | Fields |
|---|---|---|
| `ApiError` | Non-2xx response | `status` (the response's), `code` (matched against `Code`), `message`, `body` (`{code, message, path?, index?, details?}`), `problem` (the RFC 9457 document, or `undefined`), `errors` (its field errors, or `[]`), `retryAfter` (the milliseconds its `Retry-After` asks to wait, or `undefined`), `cause` (a `ResponseTooLargeError` when the body was past `maxResponseBytes` and so not read; an `InexactNumberError` when it held a number that would be rounded, and `body` then keeps `code` and `message` alone) |
| `ResponseError` (an `ApiError`) | A 2xx without the JSON body the call reads; a body without the members the call reads; and from `listAll`, a page that says it has a next page without an `end_cursor`, or repeats the cursor it was asked with; and a [redirect the client does not follow](../operations/typescript-sdk.md#redirects) | `status`, `url` (without its query, which holds a list's filter and search text), `code` `""`, `message` naming the status, that URL and the reason |
| `ResponseTooLargeError` (a `ResponseError`) | A 2xx body past `maxResponseBytes`; the client read no more of it and cancelled the rest. A refused request's is the `cause` of its `ApiError` | as `ResponseError`, and `limit`, the bound in bytes |
| `InexactNumberError` (a `ResponseError`) | A 2xx body holds a number a JavaScript number would round ([integers past 2^53](../guides/typescript-rows.md#integers-past-253)); a write that answered it was performed. A refused request's is the `cause` of its `ApiError` | as `ResponseError`, `pointer` (the number's JSON Pointer within the body) and `text`, the number as sent |
| `UnencodableValueError` (a `RangeError`) | A payload holds a value `JSON.stringify` would write as `null` though it is not `null` ([above](../guides/typescript-rows.md#patching)); nothing was sent | `payload` (`"patch"`, `"filter"`, `"list body"`, `"create body"`, `"replace body"`, `"request body"`), `pointer` (the member's JSON Pointer within it, `""` for the payload itself), `value` |
| `NonFiniteNumberError` (an `UnencodableValueError`) | The value is `NaN`, `Infinity` or `-Infinity` | as `UnencodableValueError`, `value` a number |
| `SchemaResourceError` | The schema endpoint answered another resource's document than the registry name requested | `requested`, `resource` |
| `SchemaValidationError` | Client-side validation failed: under `validateBeforeSend`, or, whatever it, a list for no rows the server refuses | `code` (the E-code the server would return), `field`, `detail`, optional `constraint` / `limit`, `path`, the JSON Pointer of the member it is about, and `index`, the create batch row it is about, as the server's error names it |
| `SchemaValidationErrors` | Multiple merge-patch members or values failed | `errors` (ordered individual failures); inherited `code`, `field`, `detail` and constraint metadata identify the first |
| `SchemaVersionError` | The server's schema document is in a format version this client does not read | `resource`, `version` (as served), `supported` (`SCHEMA_VERSION`) |
| `RangeError` | A schema document, fetched or passed to `new SchemaValidator`, whose `list` bounds no page: a page size or `max_expand_rows` that is not a positive integer, or a default page size past the maximum | `message` naming the resource and the three bounds |
| `RangeError` | Before sending: a key, a path, an `ifMatch`, a batch or a `create` body the client refuses | `message` naming the call and the reason |

More on three of those errors:

- `ApiError`:
  - In its `body`, `path` is the JSON Pointer of the patch member and `index` the JSON Patch operation a patch error is about.
  - Its `retryAfter` reads `Retry-After` as seconds or as a date, which it measures from the response's `Date`, or from its arrival without one. A browser shows either header of another origin's response only when the server lists it in `Access-Control-Expose-Headers`.
- `ResponseError`:
  - A 2xx without the JSON body the call reads is a 204, an empty 200, a proxy's HTML 200 (a `request` with `response: "none"` reads none).
  - The members the call reads are a page's `items` array and `page_info.has_next_page`, a get's row object, a create answer's `created`, a patch, replace or restore answer's `updated`, a delete answer's `deleted`, a schema's `resource`, a schema list's `schemas`.
- `RangeError` before sending:
  - A key no path segment carries, or under `validateBeforeSend` of another number of values than the schema's `key`.
  - A `request` path, resource path or `schemaPrefix` with a query, a fragment, an empty, `.` or `..` segment, a `\`, a space at the end, a control character or a malformed escape.
  - An `ifMatch` naming no tag, or beside an `If-Match` header.
  - A batch of no row.
  - An array passed to `create`.
  - A tuple in a batch's `id[]`.

`validatePatch` reports every independent member/value failure in sorted member order. Declared rules set `constraint` to `enum`, `minlen`, `maxlen`, `min`, `max`, `numeric`, `minitems` or `maxitems`, and `limit` to the schema bound text (comma-separated enum allowlist). Type failures leave both undefined. Single failures remain `SchemaValidationError`; the aggregate extends that class, so `instanceof SchemaValidationError` and its first field/code remain useful. The Go side joins a patch's errors the same way ([joined patch errors](../guides/error-handling.md#joined-patch-errors)).

### How error bodies are read

`ApiError` reads two error bodies:

- A JSON object with string `code` and `message` is quarry's error body and is kept as `body`.
- An RFC 9457 problem document is kept as `problem`. It is one when sent as `application/problem+json`, and otherwise only when its `type` is an absolute URI or it has a string `title` and an integer HTTP `status`; a lone `status` or a bare-word `type` belongs to other error envelopes.

The problem holds `type`, `title`, `status`, `detail`, `instance` and every other member under `extensions`:

- `type` is resolved against the response URL without its query and fragment, as `instance` is, so a fragment-only reference carries none of a list's filter or search text into `code`; it is `"about:blank"` when absent or empty.
- A standard member of the wrong type is dropped, as RFC 9457 requires; `problem.status` is advisory and never replaces `ApiError.status`.
- A problem that is not also in quarry's shape sets `code` from its `code` extension, else its `type` (`""` for `about:blank`), and `message` from `detail`, else `title`.
- `errors` holds the object entries of the problem's `errors` extension (RFC 9457 §3) as `FieldError`s, with the `pointer`, `detail` and `code` members each sends as strings; everything else stays in `problem.extensions`.

Any other body (an HTML error page, an empty body, other JSON) gives `code` `""` and the status text as `message`.

The client sends `Accept: application/json, application/problem+json`. Go's `quarry/client` reads every body alike (`client.DecodeErrorResponse`): both replay `testdata/error_bodies.json`, so one server's errors carry the same code, message, problem, field errors and wait to either client.

```typescript
try {
  await products.patch("prod-123", { price: -1 });
} catch (err) {
  if (!(err instanceof ApiError)) throw err;
  console.warn(err.status, err.code, err.message, err.problem?.instance);
  for (const field of err.errors) console.warn(field.pointer, field.code, field.detail);
}
```

All of it is server-supplied text; treat it as untrusted.

### Matching errors by code

A condition is matched by its code, not by an error class per condition: `Code` names every code quarry answers, as Go's `client.Code` constants do, without their prefix (its `NotFound` is E2101, `Conflict` E2093, `PreconditionFailed` E2094, `ReferenceViolated` E2099), and its tests hold it to the server's catalog (`testdata/error_codes.json`). `ApiError.code` stays a `string`, since an application may answer codes of its own, and is `""` for an answer that carries none.

```typescript
try {
  await products.create({ id: "p01", name: "Atlas", category: "books", price: 12 });
} catch (err) {
  if (!(err instanceof ApiError)) throw err;
  if (err.code === Code.Conflict) console.warn("p01 exists");
  else throw err;
}
```

### Validation codes

Validation codes match the Go parser:

- E2071: unknown field.
- E2072: operator not allowed.
- E2073: value type mismatch.
- E2062: non-array membership value.
- E2086: malformed `$and` / `$or` / `$not`.
- E2087: value outside the enum.
- E2116: non-string UUID.
- E2079 / E2081: sort field (unknown, or named twice) / count (blank items count toward none).
- E2064 / E2066 / E2076: patch operation / size / path.
- E2086: a create or replace body that is not a JSON object.
- E2090 / E2091: a body that leaves out a member it must name / names one it does not write.
- E2077: a body member's value.
- E2096: a create batch past `write.max_rows`.
- E2118 / E2119: a null relation key / too many relation keys.
- E2067: a search on a resource without one or a mask of a relation the list does not expand.
