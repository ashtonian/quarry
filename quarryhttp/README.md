# quarry/quarryhttp

Quarry's `net/http` binding. It mounts the routes [`quarry/exchange`](../exchange/README.md) builds on a router (`Mount`), and, for a handler an application writes itself, reads one request into exchange's values and sends exchange's answer (`Read`, `Send`).

It owns the bytes: the encodings a client sends and accepts (JSON, and any codec added with `WithCodec`), what writes JSON (`WithJSONEncoder`), each answer encoded before anything is written and sent with its `Content-Length`. What an answer says — its status, its contract header fields, its document — is exchange's.

## Quick Start

```go
binding, err := quarryhttp.New(
	quarryhttp.WithQueryDiscovery(),
	quarryhttp.WithCodec(msgpack.Codec), // github.com/ashtonian/pkg/httpx/codec/msgpack
	quarryhttp.WithErrorHandler(s.unauthenticated),
	quarryhttp.WithReporter(s.report),
)
// …
routes, err := exchange.Routes(products, scopeOf)
// …
err = binding.Mount(mux, "/api/products", routes)
// …
schemas, err := exchange.SchemaRoutes(registry)
// …
err = binding.Mount(mux, "/api", schemas)
```

A route answers every request it refuses. An error it returns instead is answered by `Fail`: the application's error handler first, for the errors that are its own, and then the binding, as the failure it is ([failures](#failures)).

The handler reports whether it answered, so it names its own errors and declines the rest; a binding without one answers them all. Each failure the binding answers goes to the reporter under its code, with its cause, for the application to log as loudly as it matters:

```go
// unauthenticated answers the scope function's error, the application's
// own, and declines every other.
func (s *server) unauthenticated(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, errUnauthenticated) {
		return false
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	body := client.Error{Code: "E4010", Message: "authentication required"}
	s.binding.Send(w, r, exchange.Response{Status: http.StatusUnauthorized, Body: body})
	return true
}

func (s *server) report(r *http.Request, err error) {
	level := slog.LevelWarn
	switch {
	case errors.Is(err, quarryerr.CodeCommitUnknown), errors.Is(err, quarryerr.CodeInternal):
		level = slog.LevelError
	case errors.Is(err, quarryerr.CodeRequestCanceled):
		level = slog.LevelDebug
	}
	s.log.Log(r.Context(), level, "request failed", slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
}
```

Put the request's deadline on its context (`r.WithContext`) before the binding's handler runs, so every query runs under it; the [server example](../examples/server) does this for every route, and is a complete server built this way.

## Configuration

`quarryhttp` reads no environment. `New` takes `...Option`; a binding holds its codecs and hooks and is safe for concurrent use.

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithCodec(c)` | `Codec` | none: JSON alone | Adds an encoding beside JSON ([encodings](#encodings)). `New` rejects missing, wildcard or overlapping media types, including JSON and derived patch types |
| `WithJSONEncoder(enc)` | `JSONEncoder` | `encoding/json`, as `json.Encoder` writes a value | Writes every answer sent in JSON, problems included ([another JSON encoder](#another-json-encoder)). `New` refuses nil |
| `WithQueryDiscovery()` | `Option` | off | Register collection `OPTIONS` for [QUERY discovery](#query-discovery) |
| `WithErrorHandler(fn)` | `func(http.ResponseWriter, *http.Request, error) bool` | none: the binding answers every failure ([failures](#failures)) | Lets the application answer its own errors among those no route answers, such as its scope function's (an unauthenticated request, 401). `fn` returns true once it wrote the whole response, and false, nothing written, for an error that is not its own, which the binding then answers |
| `WithReporter(fn)` | `func(*http.Request, error)` | none: dropped, the answers are the same | Reports what an answer could not carry. It runs on the request's goroutine, so it must be safe for concurrent use |

What `WithReporter` reports:

- A problem's details that do not encode (`ErrUnencodableDetails`).
- An answer a codec refused, sent in another encoding ([encodings](#encodings); `ErrCodecRefused`).
- A server failure a route answered without disclosing it (a schema document that does not encode, 500 E2120; a view function that failed, 500 E2121; a tenant on a resource that declares no tenancy, 500 E2122).
- Each failure the binding answered ([failures](#failures)), as an error matching its code (`errors.Is`) that wraps the cause.
- A `Write` that fails once the status is sent.

The limits a request is read under are the routes': each `exchange.Route` states its `BodyLimit` from the resource's (`core.WithMaxListBodySize`, `core.WithMaxInputSize`; [parser options](../docs/reference/parser-options.md)).

## Failures

`Fail` answers an error of a request that no route answers:

- `Handler` calls it for an error a route returns unanswered and for a body read that failed.
- `Send` answers the same way an answer that does not encode in JSON or has no HTTP status, as a fault of the server whatever has ended the request since.
- A handler an application writes around `Read` and `Send` calls it for its own errors.

The application's error handler (`WithErrorHandler`) has the first word. What it declines, and every such error of a binding without one, the binding answers as `exchange.Failure` reads it, in this order:

| The error | Answer | Client |
|-----------|--------|--------|
| A COMMIT whose outcome is unknown (`quarry.ErrCommitUnknown`) | 500 E2129 | What the request wrote may have been applied: read before sending a write again |
| A transaction the database aborted to serialize it or to break a deadlock (`quarry.ErrSerialization`) | 503 E2128, `Retry-After: 1` | Nothing was kept: send the request again |
| Any error of a request whose context was cancelled, as when its client left | 499 E2126 | None reads it; the status is for the request log and an intermediary |
| Any error of a request past its context's deadline | 504 E2127 | The server gave up at the request's deadline |
| A body that was not received whole (`*quarryerr.BodyReadError`) | 400 E2125 | Send the whole body |
| Any other error | 500 E2130 | A fault of the server |

An error quarry codes, in a chain the error handler declined, is answered as its problem (`exchange.Problem`).

The database's verdict comes first because it holds whatever else ended the request. A COMMIT settles past the request's deadline and its client's leaving (the provider's `settle_timeout`), so a commit whose outcome is unknown often ends after the deadline, and answering it as a timeout would invite a client to repeat a write that may have been applied.

Why work stopped is read from the request's context, not from the error's text, which differs by driver: put the request's deadline on its context before the binding's handler runs.

Each answer carries its code's catalog message and nothing of the error, which may name what a client should not learn. The reporter (`WithReporter`) receives the failure instead: an error that matches its code, wraps the cause and names both in its text. That includes the two a client causes (E2125, E2126), so the reporter picks a level by the code.

A failure whose own body does not encode, as under a JSON encoder that refuses it, is answered with its status alone, and both errors are reported.

A cancelled request is answered, though its client is gone, because `net/http` answers for a handler that wrote nothing with an empty 200, which is what a request log would then record. A server that cancels its requests' contexts itself, such as one whose `BaseContext` ends at shutdown, answers 499 to clients that are still there; its error handler can answer first, with a 503 of its own while the server shuts down.

## Encodings

JSON is always spoken. `WithCodec` adds another encoding, whose `Codec` carries the JSON data model: `Encode` writes what `encoding/json` writes for a value (its members, field masks, `json:"-"` and `MarshalJSON` alike), and `Decode` into a `*json.RawMessage` gives a document's JSON text. `httpx/codec/msgpack`'s `Codec` is one; quarry imports no codec.

- **Requests.** A body whose `Content-Type` is a codec's media type is read whole, to one byte past the route's `BodyLimit` (E2063 past it, measured on the bytes that arrived), and carried to JSON text, which the route reads as it reads JSON. A body that does not decode is E2086.
  - A codec of type `application/x` also carries the patch media types: `application/merge-patch+x` is read as `application/merge-patch+json`, and `application/json-patch+x` as `application/json-patch+json`.
  - A body of any other type, JSON's among them, is passed to the route as it arrived, for the route to read in the type it names or to refuse (415 E2123); an empty body is passed with the type its request names.
  - A 415's `Accept`, and its `Accept-Patch` or `Accept-Post`, list the route's types and then each codec's type that carries to one of them ([body media types](../docs/reference/http-requests.md#body-media-types)).
  - A codec body that could not be read to its end reaches the route as a body whose read fails, so the route reports it as it reports a JSON body's (`*quarryerr.BodyReadError`).
- **Answers.** An answer is written in the encoding the request's `Accept` prefers (RFC 9110 §12.5.1): the most specific matching range sets each encoding's quality. Media parameters must match the response. More matching parameters win at equal type specificity. JSON wins a quality tie. When none match, QUERY pages return 406. Other answers fall back to JSON. QUERY always varies on `Accept`, as does every answer when codecs are enabled.
- **Answers a codec refuses.** An encoding may hold fewer values than JSON, and an untyped document may hold any of JSON's.
  - `httpx/codec/msgpack` writes an integer within 64 bits exactly and a decimal as the nearest float64, and refuses an integer beyond 64 bits (`123456789012345678901234567890`), one written with a fraction or exponent that no float64 holds (`9007199254740993.0`), and a number beyond float64's range (`1e400`).
  - A codec whose `Encode` fails is passed over for that answer, which is then in the encoding `Accept` prefers of the others, or in JSON when it accepts none: the same status, `ETag` and `Vary`, with the `Content-Type` of the encoding it is in. So one such row does not fail a page that holds it, and a write that was stored is not answered as a failure.
  - A QUERY whose `Accept` leaves only codecs that refuse the page is 406, as for an `Accept` that names no encoding at all.
  - A client that accepts a codec reads each answer by its `Content-Type`.
  - Each refusal goes to the reporter as `ErrCodecRefused`, naming the codec and its reason.
  - An answer that JSON does not encode either goes to the error handler.
- **Holding a codec to the contract.** `exchangetest.Check` replays recorded exchanges through a binding in a codec and compares each answer with the recorded JSON, numbers digit for digit; quarry runs it for every recorded exchange through quarryhttp with a second encoding. A codec that encodes Go values as they are (field names, `json:"-"` fields) fails it.

### Another JSON encoder

Answers in JSON are written by `encoding/json`. `WithJSONEncoder(enc)` has another library write them, `Encode(v)` returning the body as it is sent.

It must write the JSON `encoding/json` writes: the same members under the same names, `json:"-"`, `omitempty` and field masks alike, each type's own `MarshalJSON` called, every number's digits kept. White space, the order of a map's members and which characters are escaped are its own. A schema document is JSON text already and is sent as it is; a codec's answers are the codec's.

Before deploying one:

1. **Hold it to recorded answers.** No check at startup can tell that an encoder writes every type an application answers with as `encoding/json` does. Record exchanges of the application's own routes through the default encoder (`exchangetest.Record`), and replay them through a binding built with the new one (`exchangetest.Check`): [`json_library_integration_test.go`](../examples/server/json_library_integration_test.go) does so with `github.com/goccy/go-json`.
2. **Measure it on the application's routes.** A get's row (`quarry.Row`) and a masked list's items (`quarry.Partial`) write themselves with `encoding/json`, whichever encoder calls them, so there a library that is faster on plain structs can be slower. An unmasked list's items are the application's own rows.

A row's and a schema document's `ETag` stay as they are: a tag names a state, not the bytes of an answer ([rowtag](../exchange/rowtag/README.md)). A [QUERY](../docs/reference/http-requests.md#http-query) page's tag hashes the bytes sent, so a change of encoder changes it, and an encoder that orders a map's members anew each time gives a page no tag that matches. Request bodies are read by the resource's decoder, a setting of its own ([another JSON library](../docs/reference/value-model.md#another-json-library)).

## QUERY discovery

`WithQueryDiscovery()` lets `Mount` register `OPTIONS` on [QUERY](../docs/reference/http-requests.md#http-query) collections unless the route table supplies it. `Allow` lists the mounted collection methods, including HEAD for GET. ServeMux also lists them on 405. `Accept-Query` on OPTIONS, QUERY results and QUERY media refusals lists JSON and the enabled codecs. A codec needs a concrete media type.

Leave discovery off when the application handles OPTIONS, including catch-all preflights. If you enable discovery, handle browser preflights in middleware before routing and authentication. The binding sets no CORS policy.

## API Reference

- `New(opts ...Option) (*Binding, error)` — the binding of the options given.
- `(*Binding).Mount(router Router, path string, routes []exchange.Route) error` — registers each route on `router` as `"METHOD path/route.Path"` (`"PATCH /api/stock/{warehouse_id}/{sku}"`), each answered by `Handler`. `path` is the collection's (`"/api/devices"`) or where the schema routes sit (`"/api"`, or `""` for the root); a path that is neither `""` nor absolute, or ends in `/`, is refused, and a pattern that conflicts with one the router holds panics, as `ServeMux.Handle` does. A `GET` route answers `HEAD` too, as `ServeMux` routes it.
- `(*Binding).Handler(route exchange.Route) http.Handler` — `Read`, then `route.Serve`, then `Send`. A request `Read` or the route refuses is answered with its problem; an error neither answers is answered by `Fail`; a server failure the route answered goes to the reporter beside its answer.
- `(*Binding).Read(r *http.Request, route exchange.Route) (exchange.Request, error)` — `r` as exchange reads it. A route parameter with no path value is `ErrNoPathValue`.
  - The method.
  - The collection's path, `r`'s escaped path less the route's own segments.
  - The path parameters (`r.PathValue`), as `ServeMux` unescaped them.
  - The query decoded whole or refused as E2067 (`exchange.ParseQuery`).
  - The header fields.
  - For a route that reads a body, the body as JSON text ([encodings](#encodings)).
- `(*Binding).Send(w http.ResponseWriter, r *http.Request, res exchange.Response)` — writes `res`: its header fields, then its status, then its body in the encoding `r` prefers of those that carry it ([encodings](#encodings)), with its `Content-Type` and `Content-Length`.
  - The body is encoded before a header field is set or anything is written; JSON text already (`exchange.JSONText`, a schema document) is written as it is in JSON, its length known.
  - Header fields add to what the application set before: `Vary`'s values join its own, and a `Cache-Control` it set is kept.
  - A problem whose details do not encode is answered without them and reported.
  - Any other body that does not encode in JSON, and an answer with no HTTP status, is answered as `Fail` answers a fault of the server (the error handler first, then 500 E2130) with nothing written and the header as the application left it. That answer carries no `ETag`, `Location`, `Vary` or `Cache-Control` of the one that failed.
- `Codec` — `ContentType`, `Encode`, `Decode`: `httpx.Codec`'s shape.
- `(*Binding).Fail(w http.ResponseWriter, r *http.Request, err error)` — answers an error no route answers: the application's error handler first, then the binding's own answer, reported ([failures](#failures)). A handler an application writes around `Read` and `Send` calls it for its own errors.

- `Router` — `Handle(pattern string, handler http.Handler)`; `*http.ServeMux` is one.
- `JSONEncoder` — `Encode`: what writes answers in JSON ([another JSON encoder](#another-json-encoder)).
- `Option`, `WithCodec`, `WithJSONEncoder`, `WithQueryDiscovery`, `WithErrorHandler`, `WithReporter` — [configuration](#configuration).
- `ErrNoPathValue` — a request whose route holds no value for a route parameter: a handler registered on a pattern without the route's wildcards, or a router that matched an empty segment. Behind `Mount` it never happens, so there it is a server defect.
- `ErrUnencodableDetails` — reported for a problem's details left out of its answer.

The cost of a request through the binding, on an Apple M2 Max (`go test -tags=unit -bench . ./quarryhttp`, each request starting with no response header):

- A schema document 0.54 µs and 9 allocations, the conditional GET answered 304 0.55 µs and 8, the list of every document 0.62 µs and 13 (`BenchmarkSchemaRoutes`) — the header field values `net/http` allocates, the request's path parameters and query, and the boxed answer.
- A 100-item page of eight members 54 µs and 406 allocations (`BenchmarkSendPage`), all but a handful of them `encoding/json` encoding the items.

## External Dependencies

None at runtime: `net/http`, the quarry module and `gowalker` (type text in errors). A codec and another JSON encoder are the application's.

## Build, Run, Test

```sh
make test-quarry-unit   # includes go test -tags=unit ./quarryhttp
```

The tests are unit tests over `httptest`; they need no database. The binding is also held to every recorded exchange of `testdata/sdk_wire.json`, in JSON and in a second encoding, on SQLite, PostgreSQL and CockroachDB (`go test -tags=integration -run TestCorpus/SDKWire ./quarrysql`).

## Operations

- **What reaches the error handler** is every error no route answers, before the binding answers it. Answer the application's own, such as the scope function's, and return false for the rest; a handler that returns true for an error it did not write an answer to leaves the client an empty 200.
- **Failures in the reporter.** Each carries its code: check with `errors.Is(err, quarryerr.CodeCommitUnknown)` and the like.
  - E2129 (a COMMIT whose outcome is unknown) may have been applied: log it at `ERROR` and alert on any.
  - E2130 is a failure no request is to blame for, such as a database that is gone or a policy that does not compile: log it at `ERROR` and read its cause in the entry.
  - E2128 (an aborted transaction) and E2127 (a deadline) are load or contention: log them at `WARN` and alert on their rate.
  - E2125 (a body cut short) and E2126 (a cancelled request) are the client's: `WARN` and `DEBUG`.
- **What reaches the reporter.**
  - `ErrCodecRefused` is an answer a client asked for in a codec and got in another encoding, since the codec's holds no such number: the client was answered, unless it was a QUERY that accepts nothing else (406). A row that causes it causes it on every read: find it by the request's path and store the number as a string, or in a field of a type the codec holds.
  - `ErrUnencodableDetails`, or a 500 E2120, is a defect in this server (a `Details` value, or a schema document type, that does not encode): alert on it.
  - A 500 E2121 wraps the error a view function returned (`exchange.RegisterResourceViews`), such as a tenant's field declarations that did not load: alert on its rate.
  - A 500 E2122 is `quarry.ErrTenantUnbound`, naming a resource that declares neither `TenantColumn` nor `Global` under a scope with a tenant: a deployment defect, so alert on any.
  - A failed `Write` means the client left or a middleware writer failed; the status was already sent, so nothing changed for the client. Log it at `WARN`.
- **Reporting a failed write is best effort.** `net/http` buffers a response of up to about 6 KiB and sends it after the handler returns, so a client that disconnects in that window is not reported.
- **A 500 E2130** is a failure no request is to blame for. Its answer says nothing of the cause; the reporter's entry does. A binding with no `WithReporter` drops it: add one.
- **A status with no body** where a failure was expected is a failure whose own body did not encode, as under a `WithJSONEncoder` that refuses `client.Error`: the reporter received both errors.
- **A 499 in the request log** is a request whose context was cancelled before it finished, almost always a client that left.
- **`quarryhttp: encoding <type>`** under a 500 E2130 in the reporter is a row or page JSON has no text for: an infinite or `NaN` float in a column, or a field type whose `MarshalJSON` fails. Every read that reaches the row fails so, and a write that answers with it was stored: read the row in the database before sending the write again, then correct the value.
- **`Content-Length` is always set.** Middleware that rewrites the body, such as compression, must drop that header, as it must for `http.ServeContent`.
- **A client in a codec's encoding gets 422 E2063 for a body a JSON client may send**: the limit is measured on the bytes that arrived, and an encoding can be larger than JSON. Raise the resource's limit, or have the client send JSON.
- **A client gets JSON though it asked for a codec**: check its `Accept` names the codec's media type exactly, and that the binding was built with that codec (`WithCodec`).
- **A codec answer differs from the JSON one** (a member missing, a number rounded): the codec does not carry the JSON data model. Hold it to the recorded exchanges with `exchangetest.Check`.
- **An answer in JSON changed shape after `WithJSONEncoder`** (a member renamed, missing or present where it was omitted, a number rounded): the encoder does not write what `encoding/json` does for that type. Remove the option, then hold the encoder to exchanges that answer with the type ([another JSON encoder](#another-json-encoder)).
- **A plain-text 404 from `ServeMux` on an item URL** means the path has another number of segments than the key has columns; check the client sends a value per key column, each escaped on its own.
- **`ErrNoPathValue` from `Read`** means a handler serves a route on a pattern that lacks one of its wildcards: register the route through `Mount`.

## Security

- `Read` passes only the route's path values, the decoded query, the header and the body; every value is the route's to validate, and exchange's routes refuse any text a key column cannot hold before a statement binds it.
- A body is never read past the route's limit plus one byte.
- A failure is answered with its code's catalog message alone, since an error may name what a client should not learn, and the error goes to the reporter; a problem body describes the request, never the database.
- Nothing here authenticates or authorizes: the routes' scope function does.
- A route cannot set a header field outside the contract (`exchange.ResponseHeader`), so `Content-Type`, `Content-Length` and the transfer fields are the binding's alone.

## Code Map

| File | Responsibility |
|------|----------------|
| `quarryhttp.go` | `Codec`, `JSONEncoder`, `Router`, `Option`, `WithCodec`, `WithJSONEncoder`, `WithQueryDiscovery`, `WithErrorHandler`, `WithReporter`, `New`, `Binding`: a codec's media types, the patch types it carries |
| `mount.go` | `Mount`, `Handler`: routes registered in `ServeMux` syntax, each request read, served and sent |
| `read.go` | `Read`, `ErrNoPathValue`: path values, the query, the collection's path, a codec's body carried to JSON text, a failed read passed to the route |
| `send.go` | `Send`, `Fail`, `ErrUnencodableDetails`: the contract's header fields over the application's, the encoding `Accept` prefers (`exchange.Negotiate`), JSON text written as it is, problems without the details that do not encode |
| `mount_test.go` | `Mount` patterns and refusals; `Handler` reading each part of a request and answering each outcome |
| `send_test.go` | `Send`: problems and their `Content-Length`, details that do not encode, failed writes, what goes to the error handler, the header merge, the configured JSON encoder, codec refusals |
| `fail_test.go` | `Fail`: each failure's answer and report, the error handler answering its own errors and declining the rest, a failure whose body does not encode |
| `codec_test.go` | Encodings: bodies carried to JSON text and patch media types, other types passed as they are, `Accept` negotiation, a codec body's failed read reaching the route as a `*quarryerr.BodyReadError` |
| `schema_test.go` | The schema routes through the binding: documents, 404 E2078, a codec's client, write errors, views and their revisions, 304, `Cache-Control`, a view function that fails |
| `bench_test.go` | `BenchmarkSendPage`, `BenchmarkSchemaRoutes` |
| `provider_test.go` | The provider the tests' resources compile for |

## Dependencies

- *Imports*: `quarry/exchange`, `quarry/client`, `quarry/quarryerr`, `quarry/filter`, `quarry/internal/httpjson`, `quarry/internal/reqbody` (the bounded read of a request body), `gowalker`, standard library
- *Imported by*: `quarry/examples/server`, the corpus (`internal/corpus`)
- *Package boundary*: the quarry module

## References

- [exchange](../exchange/README.md) · [Package overview](../README.md) · [HTTP and errors](../docs/reference/http-requests.md) · RFC 9110 §12.5.1 (Accept)
