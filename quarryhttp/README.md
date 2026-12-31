# quarry/quarryhttp

Quarry's `net/http` binding. It mounts the routes [`quarry/exchange`](../exchange/README.md) builds on a router (`Mount`), and, for a handler an application writes itself, reads one request into exchange's values and sends exchange's answer (`Read`, `Send`).

It owns the bytes: the encodings a client sends and accepts (JSON, and any codec added with `WithCodec`), what writes JSON (`WithJSONEncoder`), each answer encoded before anything is written and sent with its `Content-Length`. What an answer says — its status, its contract header fields, its document — is exchange's.

## Quick start

```go
binding, err := quarryhttp.New(
	quarryhttp.WithQueryDiscovery(),
	quarryhttp.WithCodec(msgpack.Codec), // github.com/ashtonian/pkg/httpx/codec/msgpack
	quarryhttp.WithErrorHandler(s.shuttingDown),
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

A route answers every request it refuses. An error it returns instead is answered by `Fail`: the application's error handler first, for the errors that are its own, and then the binding, as the failure it is ([failures](../docs/operations/http-binding.md#failures-no-route-answers)). A scope function's `exchange.Unauthenticated` and `exchange.Forbidden` need no handler: the binding answers them 401 and 403.

The handler reports whether it answered, so it names its own errors and declines the rest; a binding without one answers them all. Each failure the binding answers goes to the reporter under its code, with its cause, for the application to log as loudly as it matters:

```go
// shuttingDown answers a request the server ended itself as it stopped, the
// application's own error, and declines every other.
func (s *server) shuttingDown(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(context.Cause(r.Context()), errShuttingDown) {
		return false
	}
	body := client.Error{Code: "E5030", Message: "the server is shutting down"}
	s.binding.Send(w, r, exchange.Response{Status: http.StatusServiceUnavailable, Body: body})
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

## Where to start

- **Guides:** [serve over HTTP](../docs/guides/serve-over-http.md), [handle errors](../docs/guides/error-handling.md).
- **Reference:** [HTTP routes](../docs/reference/http-routes.md), [HTTP requests](../docs/reference/http-requests.md), [encodings](../docs/reference/http-encodings.md), [conditional requests and preferences](../docs/reference/conditional-requests.md).
- **Operations:** [operate the HTTP binding](../docs/operations/http-binding.md): failures, what the reporter receives, troubleshooting, the cost of a request.
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryhttp). Every exported name's rules are in its doc comment.
- **Beside it:** [`exchange`](../exchange/README.md), which builds the routes and decides what each answer says.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Mount a route table on a router | `New`, `Binding.Mount`, `Router` | [Serve over HTTP](../docs/guides/serve-over-http.md) |
| Serve one route in a handler of your own | `Binding.Handler`, `Binding.Read`, `Binding.Send` | [Another router](../docs/guides/serve-over-http.md#another-router) |
| Answer an error no route answers | `Binding.Fail`, `WithErrorHandler`, `WithReporter` | [Failures no route answers](../docs/operations/http-binding.md#failures-no-route-answers) |
| Speak another encoding beside JSON | `WithCodec`, `Codec` | [Codecs](../docs/reference/http-encodings.md#codecs) |
| Write JSON with another library | `WithJSONEncoder`, `JSONEncoder` | [Another JSON encoder](../docs/reference/http-encodings.md#another-json-encoder) |
| Advertise QUERY on `OPTIONS` | `WithQueryDiscovery` | [Discovery](../docs/reference/http-requests.md#discovery) |

## Configuration

`quarryhttp` reads no environment. `New` takes `...Option`; a binding holds its codecs and hooks and is safe for concurrent use.

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithCodec(c)` | `Codec` | none: JSON alone | Adds an encoding beside JSON ([encodings](../docs/reference/http-encodings.md)). `New` rejects missing, wildcard or overlapping media types, including JSON and derived patch types |
| `WithJSONEncoder(enc)` | `JSONEncoder` | `encoding/json`, as `json.Encoder` writes a value | Writes every answer sent in JSON, problems included ([another JSON encoder](../docs/reference/http-encodings.md#another-json-encoder)). `New` refuses nil |
| `WithQueryDiscovery()` | `Option` | off | Register collection `OPTIONS` for [QUERY discovery](../docs/reference/http-requests.md#discovery) |
| `WithErrorHandler(fn)` | `func(http.ResponseWriter, *http.Request, error) bool` | none: the binding answers every failure ([failures](../docs/operations/http-binding.md#failures-no-route-answers)) | Lets the application answer its own errors among those no route answers, its scope function's among them. Without it, `exchange.Unauthenticated` is 401 and `exchange.Forbidden` 403. `fn` returns true once it wrote the whole response, and false, nothing written, for an error that is not its own, which the binding then answers |
| `WithReporter(fn)` | `func(*http.Request, error)` | none: dropped, the answers are the same | Reports what an answer could not carry. It runs on the request's goroutine, so it must be safe for concurrent use |

The limits a request is read under are the routes': each `exchange.Route` states its `BodyLimit` from the resource's (`core.WithMaxListBodySize`, `core.WithMaxInputSize`; [parser options](../docs/reference/parser-options.md)).

## When it fails

- **An error no route answers** goes to the application's error handler first, then the binding answers it by its code and hands the cause to the reporter ([failures no route answers](../docs/operations/http-binding.md#failures-no-route-answers)).
- **What the reporter receives,** and the level to log each at, is in [what the reporter receives](../docs/operations/http-binding.md#what-the-reporter-receives). A binding with no `WithReporter` drops it all.
- **Symptoms and their causes** are in [troubleshooting](../docs/operations/http-binding.md#troubleshooting).
- **Sentinels:** `ErrNoPathValue` (a request whose route holds no value for a route parameter), `ErrUnencodableDetails` (a problem's details left out of its answer) and `ErrCodecRefused` (an answer a codec refused, sent in another encoding).

## Security

- `Read` passes only the route's path values, the decoded query, the header and the body; every value is the route's to validate, and exchange's routes refuse any text a key column cannot hold before a statement binds it.
- A body is never read past the route's limit plus one byte.
- A failure is answered with its code's catalog message alone, since an error may name what a client should not learn, and the error goes to the reporter; a problem body describes the request, never the database.
- Nothing here authenticates or authorizes: the routes' scope function does.
- A route cannot set a header field outside the contract (`exchange.ResponseHeader`), so `Content-Type`, `Content-Length` and the transfer fields are the binding's alone.

## Code map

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

### Dependencies and tests

- **Runtime dependencies:** none beyond `net/http`, the quarry module and `gowalker` (type text in errors). A codec and another JSON encoder are the application's.
- **Imports:** `quarry/exchange`, `quarry/client`, `quarry/quarryerr`, `quarry/filter`, `quarry/internal/httpjson`, `quarry/internal/reqbody` (the bounded read of a request body), `gowalker`, standard library.
- **Imported by:** `quarry/examples/server`, the corpus (`internal/corpus`).
- **Standards:** RFC 9110 §12.5.1 (`Accept`).
- **Tests:** unit tests over `httptest`, which need no database.

  ```sh
  make test-quarry-unit   # includes go test -tags=unit ./quarryhttp
  ```

  The binding is also held to every recorded exchange of `testdata/sdk_wire.json`, in JSON and in a second encoding, on SQLite, PostgreSQL and CockroachDB (`go test -tags=integration -run TestCorpus/SDKWire ./quarrysql`).
