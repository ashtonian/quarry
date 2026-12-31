# Operate the Go client

What the Go client modules keep, retry and report, and what to do when a call fails or the client and a server disagree. For whoever runs a service that calls a quarry server through [`quarryclient`](../../client/quarryclient/README.md) or [`quarry/client`](../../client/README.md).

## State, retries and telemetry

The module logs nothing and keeps no state beyond its configuration and, under `WithWriteChecks`, one schema document per collection; a `Client` and an `API` are safe for concurrent use, as the `*http.Client` is.

Retries are the transport's: httpx's `retry.Transport` retries the GETs, PUTs and DELETEs, a list's QUERY, and its POST to `{collection}/query`, which the client declares safe to replay. It sends a create, a patch and a restore once, as POST and PATCH, unless the caller's transport opts every request in (`retry.WithNonIdempotent`).

Metrics, logs and traces of each request come from the `*http.Client` (`httpx.WithMetrics` and `httpx.WithLogging` hooks).

## When a call fails

- `*client.Error` with a code: the server refused the request ([error codes](../reference/error-codes.md)). A 422 names the field or operator; compare the request with the server's schema document (`Collection.Schema`).
- `*client.Error` with a failure's code: the server failed the request, and no request is to blame ([failures](http-binding.md#failures-no-route-answers)).
  - A 503 E2128 is a transaction the database aborted, which kept nothing: httpx's `retry.Transport` waits the `Retry-After` and sends again the requests it may replay, and a create, a patch or a restore is the caller's to send again, after the error's `RetryAfter`.
  - A 500 E2129 is a commit whose outcome is unknown: read the rows before sending a write again.
  - A 504 E2127 is the server's own deadline, which `retry.Transport` retries as it does a 503.
  - A 500 E2130 is a fault of the server; its log holds the cause.
- `*client.Error` with a code and no `Status`: the client refused the request before sending it, under `WithWriteChecks` a write its schema document refuses. Its `Path` names the member; the server would answer the same code.
- `*client.Error` without a code: the body was neither quarry's nor a coded problem. Its `Status` is the proxy's, load balancer's or handler's; check `BaseURL` and the route. A `Problem` on it is an `about:blank` problem without a `code` extension: the server's problem writer does not map quarry's codes ([RFC 9457 problem details](../guides/error-handling.md#rfc-9457-problem-details)).
- `*ResponseError`, "the body is not JSON" or a member missing: the URL reached something other than a quarry route. Check `BaseURL`, `SchemaPrefix` and the collection path; its `URL` is the one sent.
- A 414 or 431 without a code on a long list alone: a proxy takes a shorter URL than `max_url_length` (8,000 bytes by default). Set it below the proxy's limit.
- A 405 or 501 without a code on a long list alone: something on the way does not take QUERY. Set `list_body_method` to `POST`. If it is `POST` already, the server routes no list body: route `POST {collection}/query`, or set `max_url_length` to `-1`.
- `*ResponseError`, "a 301 redirect was followed as a GET without the QUERY's body": the `*http.Client`'s `CheckRedirect` let net/http change the request, which a build with a Go before 1.28 does after a 301 or 302. Point `BaseURL` at the address redirected to, or call `httpx.CheckQueryRedirect` in that policy.
- `*ResponseError` wrapping `httpx.ErrResponseTooLarge`: lower the page size, narrow a field mask, or raise `max_response_bytes`.
- `*SchemaResourceError`: the schema route answered another resource; set `WithSchemaName` to the registry name, or fix `SchemaPrefix`.
- "a path has no \"..\" segment" (or `"."`, or their escape, `%2e`) from `NewAPI`, `NewClient` or `Do`: a proxy, router or browser would resolve the segment and send the request to another path (`items/../admin` is `/admin`). A dynamic segment that may be one cannot be sent below a path; `url.PathEscape` leaves dots as they are.
- "a path holds no control character" from `NewAPI`, `NewClient` or `Do`: the path text carries a raw byte below 0x20 or 0x7f, often a newline from configuration or input read with its line ending. Trim it, or escape a segment that holds one with `url.PathEscape`.
- A `*ResponseError` from `Pages` about the cursor: the server's keyset pagination is broken; the walk stopped instead of repeating a page.
- A context deadline or an httpx error (`breaker.ErrOpen`, `limit.ErrRateLimited`): the transport stopped the request; see httpx's [failure handling](https://github.com/ashtonian/pkg/blob/main/httpx/docs/resilience.md#failure-handling-and-failover).

## When the client and the server disagree

The module builds requests and decodes answers, and sends nothing ([`quarry/client/quarryclient`](../../client/quarryclient/README.md) sends them): the caller's `http.Client` carries the timeouts, retries and connection limits, so give it a `Timeout` or each request a context deadline. A request the server refuses answers its E-code ([error codes](../reference/error-codes.md)); `DecodeErrorResponse` reads it. When the client and a server disagree:

- A request the server refuses that it should take: compare the request the client built with `testdata/sdk_wire.json`'s record of the same request.
- An answer that fails to decode: a `*SchemaVersionError` means the server serves another schema document version (upgrade the client); a JSON type error names the member whose shape changed, so compare the answer with the recorded one.
- An `*Error` with no `Code`: the body was neither quarry's nor a coded problem (a proxy, a load balancer, an application handler of its own, an `about:blank` problem without a `code` extension); its `Status` is the HTTP status, and `Problem`, when set, holds the document.
- An `*Error` whose `Code` is a URI: the server answered a problem without a `code` extension, so its `Type` is the code. Branch on it, or have the server send quarry's code in the extension ([RFC 9457 problem details](../guides/error-handling.md#rfc-9457-problem-details)).
