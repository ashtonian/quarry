# Operate the HTTP binding

What `quarryhttp` does with an error no route answers, what its reporter receives and how loudly to log each, and the symptoms an operator sees with their causes. For whoever wires a server's error handler and reporter, and whoever is on call for it.

- **The client's side of each failure** is in [handle errors](../guides/error-handling.md#failures), and the sentinels behind them in [server errors](server-errors.md).
- **The options named here** are in [`quarryhttp`'s configuration](../../quarryhttp/README.md#configuration).

## Failures no route answers

A route answers every request it refuses. `quarryhttp.Binding.Fail` answers an error of a request that no route answers:

- `Handler` calls it for an error a route returns unanswered and for a body read that failed.
- `Send` answers the same way an answer that does not encode in JSON or has no HTTP status, as a fault of the server whatever has ended the request since.
- A handler an application writes around `Read` and `Send` calls it for its own errors.

The application's error handler (`quarryhttp.WithErrorHandler`) has the first word. What it declines, and every such error of a binding without one, the binding answers as `exchange.Failure` reads it, in this order:

| The error | Answer |
|-----------|--------|
| A COMMIT whose outcome is unknown (`quarry.ErrCommitUnknown`) | 500 E2129 |
| A transaction the database aborted to serialize it or to break a deadlock (`quarry.ErrSerialization`) | 503 E2128, `Retry-After: 1` |
| Any error of a request whose context was cancelled, as when its client left | 499 E2126 |
| Any error of a request past its context's deadline | 504 E2127 |
| A body that was not received whole (`*quarryerr.BodyReadError`) | 400 E2125 |
| Any other error | 500 E2130 |

What a client does with each is in [handle errors](../guides/error-handling.md#failures). An error quarry codes, in a chain the error handler declined, is answered as its problem (`exchange.Problem`). A scope function's `exchange.Unauthenticated` is 401 E2139 with its challenge as `WWW-Authenticate`, and its `exchange.Forbidden` 403 E2140. Neither is reported, since the request is to blame: a server that watches them logs them where it returns them.

- **The database's verdict comes first** because it holds whatever else ended the request. A COMMIT settles past the request's deadline and its client's leaving (the provider's `settle_timeout`), so a commit whose outcome is unknown often ends after the deadline, and answering it as a timeout would invite a client to repeat a write that may have been applied.
- **Why work stopped is read from the request's context,** not from the error's text, which differs by driver: put the request's deadline on its context before the binding's handler runs.
- **Each answer carries its code's catalog message** and nothing of the error, which may name what a client should not learn. The reporter (`quarryhttp.WithReporter`) receives the failure instead: an error that matches its code, wraps the cause and names both in its text. That includes the two a client causes (E2125, E2126), so the reporter picks a level by the code.
- **A failure whose own body does not encode,** as under a JSON encoder that refuses it, is answered with its status alone, and both errors are reported.
- **A cancelled request is answered, though its client is gone,** because `net/http` answers for a handler that wrote nothing with an empty 200, which is what a request log would then record.
  - No client reads the 499: the status is for the request log and an intermediary.
  - A server that cancels its requests' contexts itself, such as one whose `BaseContext` ends at shutdown, answers 499 to clients that are still there. Its error handler can answer first, with a 503 of its own while the server shuts down.

## What the error handler receives

Every error no route answers, before the binding answers it. Answer the application's own and return false for the rest. The scope function's come here first too, `exchange.Unauthenticated` and `exchange.Forbidden` among them, for an application that writes those answers itself. A handler that returns true for an error it did not write an answer to leaves the client an empty 200.

## What the reporter receives

The reporter runs on the request's goroutine. A binding with no `quarryhttp.WithReporter` drops all of these, and the answers are the same.

- **Each failure the binding answered,** as an error matching its code that wraps the cause: check with `errors.Is(err, quarryerr.CodeCommitUnknown)` and the like.
  - E2129 (a COMMIT whose outcome is unknown) may have been applied: log it at `ERROR` and alert on any.
  - E2130 is a failure no request is to blame for, such as a database that is gone or a policy that does not compile: log it at `ERROR` and read its cause in the entry.
  - E2128 (an aborted transaction) and E2127 (a deadline) are load or contention: log them at `WARN` and alert on their rate.
  - E2125 (a body cut short) and E2126 (a cancelled request) are the client's: `WARN` and `DEBUG`.
- **`quarryhttp.ErrCodecRefused`** is an answer a client asked for in a codec and got in another encoding, since the codec's holds no such number ([codecs](../reference/http-encodings.md#codecs)). The client was answered, unless it was a QUERY that accepts nothing else (406). A row that causes it causes it on every read: find it by the request's path and store the number as a string, or in a field of a type the codec holds.
- **`quarryhttp.ErrUnencodableDetails`, or a 500 E2120,** is a defect in this server: a problem's `Details` value, left out of its answer, or a schema document type, that does not encode. Alert on it.
- **An error holding `exchange: tagging a row`** is the tagger's (`exchange.WithTagger`), beside a 500 E2130.
  - On a one-row write nothing was written: the row is tagged in the write's transaction before it commits, and the failure undid it.
  - On a get the stored row is one the tagger cannot name: a batch wrote it, which sends no tag, or a writer outside these routes.
  - Either is a defect in the tagger or in that row. Alert on it, since no client can read the row or hold a write to its state until a write leaves it in a state the tagger names.
- **A 500 E2121** wraps the error a view function returned (`exchange.RegisterResourceViews`), such as a tenant's field declarations that did not load: alert on its rate.
- **A 500 E2122** is `quarry.ErrTenantUnbound`, naming a resource that declares neither `TenantColumn` nor `Global` under a scope with a tenant: a deployment defect, so alert on any.
- **A failed `Write`** once the status is sent means the client left or a middleware writer failed. The status was already sent, so nothing changed for the client: log it at `WARN`. Reporting it is best effort: `net/http` buffers a response of up to about 6 KiB and sends it after the handler returns, so a client that disconnects in that window is not reported.

E2120, E2121 and E2122 are server failures a route answered without disclosing them; the reporter receives each beside its answer.

## Troubleshooting

- **A 500 E2130** is a failure no request is to blame for. Its answer says nothing of the cause; the reporter's entry does. A binding with no `WithReporter` drops it: add one.
- **A status with no body** where a failure was expected is a failure whose own body did not encode, as under a `WithJSONEncoder` that refuses `client.Error`: the reporter received both errors.
- **A 499 in the request log** is a request whose context was cancelled before it finished, almost always a client that left.
- **`quarryhttp: encoding <type>`** under a 500 E2130 in the reporter is a row or page JSON has no text for: an infinite or `NaN` float in a column, or a field type whose `MarshalJSON` fails. Every read that reaches the row fails so, and a write that answers with it was stored: read the row in the database before sending the write again, then correct the value.
- **`Content-Length` is always set.** Middleware that rewrites the body, such as compression, must drop that header, as it must for `http.ServeContent`.
- **A client in a codec's encoding gets 413 E2136 for a body a JSON client may send**: the limit is measured on the bytes that arrived, and an encoding can be larger than JSON. Raise the resource's limit, or have the client send JSON.
- **A client gets JSON though it asked for a codec**: check its `Accept` names the codec's media type exactly, and that the binding was built with that codec (`WithCodec`).
- **A codec answer differs from the JSON one** (a member missing, a number rounded): the codec does not carry the JSON data model. Hold it to the recorded exchanges with `exchangetest.Check`. A number `httpx/codec/cbor` rounds means it was built without `cbor.WithExactNumbers()`.
- **A time in CBOR lacks its last three digits, or a value is binary in one answer and text in another**: both are [the encoding's own forms](../reference/http-encodings.md#values-in-an-encodings-own-form). A client reads either, and `cbor.WithTextForms()` writes text alone.
- **A `QUERY` page in a codec is never 304**: its tag hashes the bytes sent, and the codec orders a map's members anew each time ([entity-tags](../reference/http-encodings.md#values-in-an-encodings-own-form)).
- **An answer in JSON changed shape after `WithJSONEncoder`** (a member renamed, missing or present where it was omitted, a number rounded): the encoder does not write what `encoding/json` does for that type. Remove the option, then hold the encoder to exchanges that answer with the type ([another JSON encoder](../reference/http-encodings.md#another-json-encoder)).
- **A plain-text 404 from `ServeMux` on an item URL** means the path has another number of segments than the key has columns; check the client sends a value per key column, each escaped on its own.
- **`quarryhttp.ErrNoPathValue` from `Read`** means a handler serves a route on a pattern that lacks one of its wildcards: register the route through `Mount`. Behind `Mount` it never happens, so there it is a server defect.

## Cost of a request

Measured through the binding on an Apple M2 Max (`go test -tags=unit -bench . ./quarryhttp`, each request starting with no response header):

- **A schema document** costs 0.54 µs and 9 allocations, the conditional GET answered 304 0.55 µs and 8, and the list of every document 0.62 µs and 13 (`BenchmarkSchemaRoutes`). The allocations are the header field values `net/http` allocates, the request's path parameters and query, and the boxed answer.
- **A 100-item page of eight members** costs 54 µs and 406 allocations (`BenchmarkSendPage`), all but a handful of them `encoding/json` encoding the items.
