# Operate the TypeScript SDK

What the [TypeScript SDK](../../sdk/ts/README.md) does under failure and load: what to check for each error, deadlines and retries, connections, memory, encoding and schema requests. For whoever runs an application built on it.

## Troubleshooting

- A `ResponseError` is a 2xx without the JSON the call reads, usually a proxy or a route that is not quarry's.
- A `ResponseError` saying "it redirects" names a redirect the client does not follow: to another origin, to a URL with credentials, or, with status 0, any in a browser. Set `baseURL` to where it leads, if that is the API ([redirects](#redirects)).
- A `ResponseTooLargeError` is a body past `maxResponseBytes`: lower the page size, narrow a field mask, or raise the bound.
- An `InexactNumberError` names a number past what a JavaScript number holds (`err.pointer`, `err.text`). Set `exactIntegers` if the schema document types the member as a 64-bit integer; otherwise have the server carry it as a string, `json:",string"` on a scalar field ([integers past 2^53](../guides/typescript-rows.md#integers-past-253)). If the call was a write, it was performed: read the row instead of retrying.
- A `SchemaResourceError` means `schemaPrefix` or the resource's registry name points at another resource's document.
- A 414 or 431 from a proxy on a long filter means the proxy takes a shorter URL than `maxURLLength` (8,000 characters by default): set it below the proxy's limit, so the list goes as a body.
- A 404 or 405 without a code on a long filter alone means the server routes no list body: route `POST {collection}/query`, or set `maxURLLength` to `Infinity`.
- A 405 or 501 without a code on a `QUERY`, or in a browser a `TypeError`, means something on the way does not take the method: allow it there ([large filters](../guides/typescript-queries.md#large-filters)), or set `listBodyMethod` to `"POST"`.
- An `UnencodableValueError` names the member (`err.pointer`): for a `NonFiniteNumberError`, find the arithmetic that produced `NaN` or an infinity; for an invalid `Date`, the text it was parsed from; send `null` where a removal is meant.
- A `ResponseError` from `listAll` naming `end_cursor` is a server whose cursors do not advance.
- A validating call refused for a field the server has just added to the view: check that the server's schema route serves the view the list route parses with (one view function for both), and that the client's requests carry what picks it. A client whose user or tenant changed needs `invalidateSchemas()`.
- A 412 E2094 is a row another write moved since its tag was read: get it again, reapply the change and send the new `etag`.
- A 428 E2095 is a server that requires `If-Match` on every write of an existing row. Send the row's tag as `ifMatch`. `patchMany` and `deleteMany` name no one row's state, so give them `ifMatch: "*"` to write the rows whatever their state, or write each row by its key with its tag.
- An `etag` or `location` absent in a browser though the server sends it: the server's CORS policy does not list `ETag` and `Location` in `Access-Control-Expose-Headers`. An `ApiError.retryAfter` absent there needs `Retry-After`, and `Date`.
- A write with `ifMatch` refused at its preflight: `Access-Control-Allow-Headers` does not name `If-Match`.
- A `ResponseError` with status 204 from `request` means the route answers no body: pass `response: "none"` and type the call `request<undefined>`.
- A `request` that reaches the wrong URL: compare `ResponseError.url` or the 404's route with the binding's `path` and `key`; a dynamic segment of `path` needs `encodeURIComponent`, which the `key` segments already have.
- A `RangeError` naming a segment `".."` or `"%2e%2e"`: the path would resolve above its target; a value that may be a dot segment cannot be sent as a path segment at all.

## Redirects

quarry's own routes answer no redirect; a proxy or gateway in front of them can. The client asks `fetch` for each redirect rather than letting it follow (`redirect: "manual"`), and follows one itself only within the origin of the request:

- **Within the origin**, it sends the request on with its headers, as `fetch` does: a 307 or 308 keeps the method and body, a 303 becomes a GET, and a 301 or 302 makes a POST a GET. A call sends at most 10 requests.
- **To another origin** (another scheme, host or port), the call is a `ResponseError` naming it. No header, `Authorization` or any other, and no body is sent there.
- **A list POST** follows a 307 or 308 alone, since a GET without its body would list every row. Any other redirect is the call's `ApiError`.
- **In a browser**, no redirect is followed: it hides where one leads, so each is a `ResponseError` of status 0. Set `baseURL` to the API's final URL, trailing slash and scheme included.

A `fetch` wrapper passes `init` on, `redirect` included. One that follows redirects itself decides where the headers and the body go, and a list POST it redirected is refused.

## Deadlines and retries

The SDK makes one attempt. A retrying `fetch` wrapper must pass `init.signal` to every attempt and stop its backoff on abort. The caller's signal and `timeout` (30 seconds by default) cover the whole request.

- **Reads.** A get or list can be repeated, including a list sent by POST or QUERY. For `request`, check the method and the route's contract.
- **Conditional writes.** Replay the identical request with its original strong tag only if a successful change consumes that version and the server cannot reuse it, even after deletion and recreation. A repeated request then fails with 412 E2094. The response leaves the identity of the writer unknown. Do not fetch a fresh tag to retry automatically.
- **Wildcard writes.** `If-Match: *` accepts any current version. If a patch sets the price to 32, its reply is lost, and another writer sets 42, repeating the patch with `*` writes 32 again. Treat unconditional writes, wildcard batches and restores as unsafe to replay without an application guarantee.
- **Creates.** Repeating an ordinary insert with the same client key can give 409 E2093 while that key is occupied. Check the stored row against the intended write. A generated key can create a second row. With `onConflict`, merge can update the row again and skip can return an existing row.
- **Unknown outcome.** After a lost reply, a timeout or 500 E2129, read the current state from the primary and reconcile it with the intended change. If the state cannot establish whether a side effect occurred, use an application endpoint that durably deduplicates the operation by an idempotency key and returns its recorded outcome. A header alone provides no such guarantee.
- **Server refusals.** A 503 E2128 means the transaction aborted. Wait `err.retryAfter` milliseconds and send the request again. A 504 E2127 reports the server deadline. See [HTTP failures](http-binding.md#failures-no-route-answers).

## Connections

A `request` with `response: "none"` cancels the body of a 2xx it does not read, so the connection is released at once rather than when the response is collected.

## Memory

Every response body, an error body included, is read up to `maxResponseBytes` (10 MiB by default); past it the client stops reading and cancels the body, so one answer holds at most that much, beside the last chunk the platform delivered.

## Encoding

A JSON payload without `null` or a `bigint` is written by `JSON.stringify` alone. One holding `null` (a removal, a NULL filter) may hide a value written as `null`, and `JSON.stringify` refuses a `bigint`, so the client writes either itself, checking every member. That costs several times what `JSON.stringify` does on that payload: about a microsecond for a patch, tens of microseconds for a 1000-element document.

A response is parsed by `JSON.parse`, and its text is then searched for a number long enough to be rounded. Only a response with one, or any under `exactIntegers`, has its numbers checked one by one, which takes a few times as long as the parse.

## Schema requests

A resource's document is fetched on first use and cached by registry name for `schemaMaxAge` ([the schema cache](../guides/typescript-validation.md#the-schema-cache)); concurrent calls share one request, and a failed fetch is not cached.

- Each fetch after the first is one schema request per resource per `schemaMaxAge` in use, plus one per request a cached document refuses under `validateBeforeSend`; while the schema route fails, one per validating call past `schemaMaxAge`, each in the background and at most one in flight per resource.
- A document fetched again with its revision unchanged keeps its object and validator.
- A server whose schemas change is read within `schemaMaxAge`, at once by `invalidateSchemas()` or `schemas()`.
- A cached document is frozen (`Object.freeze`, all the way down): `schema()` and `schemas()` hand out the document validation reads, so changing it throws `TypeError` rather than changing what later requests are validated against.
