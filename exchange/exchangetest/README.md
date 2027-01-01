# quarry/exchange/exchangetest

Holds a binding to quarry's HTTP contract. Use it to test a binding for another router, or one that speaks another encoding, against what [`quarry/exchange`](../README.md) answers.

An exchange is a request as a client sends it and the answer it got, in the form `testdata/sdk_wire.json` records them. `Record` records one through a binding. `Check` replays a sequence of them through a binding in one encoding and compares each answer with the recorded one.

```go
func TestMyBinding(t *testing.T) {
	recorded := loadExchanges(t) // []exchangetest.Exchange, in the order they were sent
	srv := newServer(t, freshDatabase(t), mybinding.WithCodec(exchangetest.HexJSON))
	binding := exchangetest.Handler(srv)

	require.NoError(t, exchangetest.Check(t.Context(), binding, recorded, exchangetest.JSON))
	require.NoError(t, exchangetest.Check(t.Context(), binding, recorded, exchangetest.HexJSON))
}
```

Exchanges run on state like the recording's. The binding starts from the data the recording started from, and the sequence runs in the order it was recorded, since a write changes what the exchanges after it read. Give each `Check` a database of its own.

quarry runs `Check` over every recorded exchange of `testdata/sdk_wire.json` on SQLite, PostgreSQL and CockroachDB, through `Router`, quarryhttp in JSON with the default encoder and with another, and quarryhttp with `HexJSON` in both encodings.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/exchange/exchangetest). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## What Check compares

For each exchange, in order, in the encoding given:

- **The request.** In `JSON` each request is sent as it was recorded. In another encoding its body is carried to that encoding and its media type with it (`application/json` to the codec's type, `application/merge-patch+json` to `application/merge-patch+<subtype>`, and so for JSON Patch), and the codec's type is accepted.
- **The answer.** It must have:
  - The recorded status.
  - The recorded `ETag`, `Location` and `Preference-Applied`. A `QUERY`'s `ETag` is of the page's encoded bytes, which another encoder writes otherwise, so there an answer has a tag exactly when the record does, whichever tag it is.
  - `Vary`'s recorded members (and `Accept` in an encoding beside JSON, which a binding of several encodings varies by).
  - A body exactly when the record has one, in the encoding's media type, decoding to the recorded document with numbers equal digit for digit.

`Check` returns every mismatch, joined, each naming its exchange.

### A second encoding

`HexJSON` (`application/x-hexjson`, the hex digits of a document's JSON text) is a second encoding for a binding's tests. In it:

- A binding that hands a route the bytes it received, answers without its codec, or carries a number through `float64` fails `Check`.
- An encoder that reflects over Go structs (field names, `json:"-"` fields) cannot pass.

A codec that writes values [in its encoding's own forms](../../docs/reference/http-encodings.md#values-in-an-encodings-own-form) is held to the same records, since each answer is compared as the JSON its `Decode` gives. `Check` encodes the JSON a request was recorded in, so it sends no value in such a form. Test those with a body encoded from Go values, as the example server's [`cbor_integration_test.go`](../../examples/server/cbor_integration_test.go) does.

### Another JSON library

`Check` in `JSON` also holds a JSON library to the one it would replace (`quarryhttp.WithJSONEncoder`). Record the application's own exchanges with the default encoder, then replay them through a binding built with the other, on a database seeded alike. It compares documents, not bytes, so white space and escaping may differ ([another JSON encoder](../../docs/reference/http-encodings.md#another-json-encoder)).

## The types

| Type | What it is |
|---|---|
| `Exchange{Name, Request, Response}` | One request and the answer a server gave it. `Name` names it in a mismatch and is not recorded |
| `Request{Method, Path, Query, Header, ContentType, Body}` | A request as a server receives it: `Path` escaped as it travels (a key segment holding `/` reads `%2F`), every value of each query parameter, the header fields the exchange is about beside `Content-Type`, the body as JSON text |
| `Response{Status, Header, ContentType, Body}` | An answer as a client receives it: the contract's fields (`ContractHeaders`), each field's values joined by `", "`, and the body as JSON text, absent for 204 and 304 |
| `Sent{Method, Path, Query, Header, Body}`, `Received{Status, Header, Body}` | A request on its way to a binding and the answer as a client receives it |
| `Binding` (`RoundTrip(ctx, Sent) (Received, error)`), `BindingFunc` | A server under test. An error is a request it could not answer at all, which fails the exchange |
| `Codec`, `JSON`, `HexJSON` | An encoding in `quarryhttp.Codec`'s shape; the contract's own; the test encoding |

- **`ContractHeaders()`** is `ETag`, `Location`, `Preference-Applied`, `Vary`: the fields exchange sets that a client reads.
- **`Record(ctx, b, req)`** sends `req` through `b` in JSON and returns the answer as an exchange records it. A body that is not JSON is an error.
- **`Handler(h)`** is a `net/http` handler served in the process (`httptest`), as a `Binding`.

### Router

`Router` is a binding over route tables with no HTTP stack, the contract alone: `NewRouter(mounts ...Mount)`, each a `Mount{Prefix, Routes}`. Its mounts are its only input.

- **It routes** by method and path segments, a literal segment before a parameter, as `http.ServeMux` ranks them.
- **It reads a request as a binding must:** each path parameter unescaped on its own, the collection's path as the client spelled it, the header, the body with its `Content-Type`.
- **It answers** the route's `Response` in its `encoding/json` form, in JSON alone.
- **It refuses** a prefix that is not `""` or absolute, or ends in `/`, and two routes of one method and path.
- **Errors:** a request no route serves, an error a route returns unanswered and a failure a route reports.

## When Check fails

- **A status or body mismatch on an exchange after a write:** the binding did not start from the recording's data, or ran exchanges out of order. Give it a fresh database seeded as the recording's, and the sequence in recorded order.
- **It passes in `JSON` and fails in another encoding:** the binding answers without its codec, hands a route the received bytes, or its codec does not carry the JSON data model (a number through `float64`, a struct's Go field names). The mismatch names the exchange and what differs.
- **`Vary` mismatches only in another encoding:** a binding of several encodings must vary by `Accept`.
- **`Router` returns "no route serves the request":** a recorded path whose prefix no mount has, or whose segment count no route matches.

## Code map

| File | Responsibility |
|------|----------------|
| `exchangetest.go` | `Exchange`, `Request`, `Response`, `Sent`, `Received`, `Binding`, `Codec`, `JSON`, `HexJSON`, `ContractHeaders`, `Record`, `Check`: recording, carrying requests to an encoding, and comparing answers, numbers exactly |
| `router.go` | `Router`, `NewRouter`, `Mount`: route tables served with no HTTP stack |
| `handler.go` | `Handler`: a `net/http` handler as a `Binding` |
| `exchangetest_test.go` | The routes, quarryhttp in two encodings and a reflecting codec held to recorded exchanges; each mismatch `Check` reports; `Router`'s routing and refusals |

- **A test package.** Only test binaries link it, and it links `net/http` (`Handler`). It reads no environment, holds no credentials and opens no listener: `Handler` serves in the process.
- **Imports:** `quarry/exchange`, `quarry/internal/httpjson` and the standard library.
- **Imported by:** the corpus (`internal/corpus`) and quarryhttp's tests.
- **Tests:**

  ```sh
  go test -tags=unit ./exchange/exchangetest                              # Router, Check, the encodings
  go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql         # every recorded exchange, every binding
  ```

  The unit tests hold `Router` to `ServeMux`'s routing (precedence, unescaped parameters, unrouted requests), `Check` to each mismatch it reports, quarryhttp in `JSON` and `HexJSON` to recorded exchanges, and a codec that reflects over Go structs to failing `Check`.
