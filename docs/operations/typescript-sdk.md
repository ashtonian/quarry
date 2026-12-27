# Operate the TypeScript SDK

What the [TypeScript SDK](../../sdk/ts/README.md) does under failure and load: what to check for each error, deadlines and retries, connections, memory, encoding and schema requests. For whoever runs an application built on it.

## Troubleshooting

- A `ResponseError` is a 2xx without the JSON the call reads, usually a proxy or a route that is not quarry's.
- A `ResponseTooLargeError` is a body past `maxResponseBytes`: lower the page size, narrow a field mask, or raise the bound.
- A `SchemaResourceError` means `schemaPrefix` or the resource's registry name points at another resource's document.
- A 414 from a proxy on a long filter means the list needs `maxURLLength` set, so it goes as a body.
- A 405 or 501 without a code on a `QUERY`, or in a browser a `TypeError`, means something on the way does not take the method: allow it there ([large filters](../guides/typescript-queries.md#large-filters)), or set `listBodyMethod` to `"POST"`.
- An `UnencodableValueError` names the member (`err.pointer`): for a `NonFiniteNumberError`, find the arithmetic that produced `NaN` or an infinity; for an invalid `Date`, the text it was parsed from; send `null` where a removal is meant.
- A `ResponseError` from `listAll` naming `end_cursor` is a server whose cursors do not advance.
- A validating call refused for a field the server has just added to the view: check that the server's schema route serves the view the list route parses with (one view function for both), and that the client's requests carry what picks it. A client whose user or tenant changed needs `invalidateSchemas()`.
- A 412 E2094 is a row another write moved since its tag was read: get it again, reapply the change and send the new `etag`.
- A 428 E2095 is a server that requires `If-Match` on every write of an existing row. Send the row's tag as `ifMatch`. `patchMany` and `deleteMany` name no one row's state, so give them `ifMatch: "*"` to write the rows whatever their state, or write each row by its key with its tag.
- An `etag` or `location` absent in a browser though the server sends it: the server's CORS policy does not list `ETag` and `Location` in `Access-Control-Expose-Headers`.
- A write with `ifMatch` refused at its preflight: `Access-Control-Allow-Headers` does not name `If-Match`.
- A `ResponseError` with status 204 from `request` means the route answers no body: pass `response: "none"` and type the call `request<undefined>`.
- A `request` that reaches the wrong URL: compare `ResponseError.url` or the 404's route with the binding's `path` and `key`; a dynamic segment of `path` needs `encodeURIComponent`, which the `key` segments already have.
- A `RangeError` naming a segment `".."` or `"%2e%2e"`: the path would resolve above its target; a value that may be a dot segment cannot be sent as a path segment at all.

## Deadlines and retries

Every request runs under `timeout` (30 s by default), combined with the call's `AbortSignal`. The client does not retry; a caller that retries decides which failures are safe to repeat, in a wrapper passed as `fetch`:

- A list and a get are.
- A write under `ifMatch` never lands twice, since a repeat after it landed is 412 E2094.
- A create of a key the client gives is 409 E2093 once it landed, while one of a key the server generates creates a second row.
- A patch without `ifMatch` is not, unless the server makes it so.
- A `request` is as its method and route are.
- Of the server's failures ([failures](http-binding.md#failures-no-route-answers)), a 503 E2128 kept nothing and says when to send the request again in `Retry-After`, a 500 E2129 may have been applied, so read before sending a write again, and a 504 E2127 is the server's own deadline.

## Connections

A `request` with `response: "none"` cancels the body of a 2xx it does not read, so the connection is released at once rather than when the response is collected.

## Memory

Every response body, an error body included, is read up to `maxResponseBytes` (10 MiB by default); past it the client stops reading and cancels the body, so one answer holds at most that much, beside the last chunk the platform delivered.

## Encoding

A JSON payload without `null` is written by `JSON.stringify` alone. One holding `null` (a removal, a NULL filter) may hide a value written as `null`, so it is written again with a replacer that checks every member, several times `JSON.stringify`'s cost on that payload: microseconds for a patch, tens of microseconds for a 1000-element document.

## Schema requests

A resource's document is fetched on first use and cached by registry name for `schemaMaxAge` ([the schema cache](../guides/typescript-validation.md#the-schema-cache)); concurrent calls share one request, and a failed fetch is not cached.

- Each fetch after the first is one schema request per resource per `schemaMaxAge` in use, plus one per request a cached document refuses under `validateBeforeSend`; while the schema route fails, one per validating call past `schemaMaxAge`, each in the background and at most one in flight per resource.
- A document fetched again with its revision unchanged keeps its object and validator.
- A server whose schemas change is read within `schemaMaxAge`, at once by `invalidateSchemas()` or `schemas()`.
- A cached document is frozen (`Object.freeze`, all the way down): `schema()` and `schemas()` hand out the document validation reads, so changing it throws `TypeError` rather than changing what later requests are validated against.
