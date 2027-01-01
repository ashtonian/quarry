# HTTP encodings

How `quarryhttp` reads a request body and writes an answer in an encoding other than JSON (`quarryhttp.WithCodec`), and how another library writes its JSON (`quarryhttp.WithJSONEncoder`). Read it before adding a codec or a JSON encoder to a server, or to trace a 406, a 415 or an answer that came back in another encoding.

- **Adding a codec to a server** is in [serve over HTTP](../guides/serve-over-http.md#another-encoding).
- **The media types a route reads** are in [HTTP requests](http-requests.md#body-media-types).
- **What the reporter receives when a codec refuses an answer** is in [operate the HTTP binding](../operations/http-binding.md#what-the-reporter-receives).

## Codecs

JSON is always spoken. `quarryhttp.WithCodec` adds another encoding, whose `quarryhttp.Codec` carries the JSON data model: `Encode` writes the members `encoding/json` writes for a value (field masks, `json:"-"` and `MarshalJSON` alike), and `Decode` into a `*json.RawMessage` gives a document's JSON text. `httpx/codec/msgpack`'s `Codec` is one, and `httpx/codec/cbor`'s another, which also writes values [in CBOR's own forms](#values-in-an-encodings-own-form). quarry imports no codec.

- **Requests.** A body whose `Content-Type` is a codec's media type is read whole, to one byte past the route's `BodyLimit` (413 E2136 past it, measured on the bytes that arrived), and carried to JSON text, which the route reads as it reads JSON. A body that does not decode is 400 E2137.
  - A codec of type `application/x` also carries the patch media types: `application/merge-patch+x` is read as `application/merge-patch+json`, and `application/json-patch+x` as `application/json-patch+json`.
  - A body of any other type, JSON's among them, is passed to the route as it arrived, for the route to read in the type it names or to refuse (415 E2123); an empty body is passed with the type its request names.
  - A 415's `Accept`, and its `Accept-Patch` or `Accept-Post`, list the route's types and then each codec's type that carries to one of them ([body media types](http-requests.md#body-media-types)).
  - A codec body that could not be read to its end reaches the route as a body whose read fails, so the route reports it as it reports a JSON body's (`*quarryerr.BodyReadError`).
- **Answers.** An answer is written in the encoding the request's `Accept` prefers (RFC 9110 §12.5.1): the most specific matching range sets each encoding's quality. Media parameters must match the response. More matching parameters win at equal type specificity. JSON wins a quality tie. When none match, QUERY pages return 406. Other answers fall back to JSON. QUERY always varies on `Accept`, as does every answer when codecs are enabled.
- **Answers a codec refuses.** An encoding may hold fewer values than JSON, and an untyped document may hold any of JSON's.
  - `httpx/codec/msgpack` writes an integer within 64 bits exactly and a decimal as the nearest float64, and refuses an integer beyond 64 bits (`123456789012345678901234567890`), one written with a fraction or exponent that no float64 holds (`9007199254740993.0`), and a number beyond float64's range (`1e400`).
  - `httpx/codec/cbor` writes an integer of any width. Build it with `cbor.WithExactNumbers()`, which refuses a decimal no float64 holds (`0.10000000000000000001`) and a number beyond float64's range. Without the option it rounds the decimal, and the answer is not the row's.
  - A codec whose `Encode` fails is passed over for that answer, which is then in the encoding `Accept` prefers of the others, or in JSON when it accepts none: the same status, `ETag` and `Vary`, with the `Content-Type` of the encoding it is in. So one such row does not fail a page that holds it, and a write that was stored is not answered as a failure.
  - A QUERY whose `Accept` leaves only codecs that refuse the page is 406, as for an `Accept` that names no encoding at all.
  - A client that accepts a codec reads each answer by its `Content-Type`.
  - Each refusal goes to the reporter as `quarryhttp.ErrCodecRefused`, naming the codec and its reason.
  - An answer that JSON does not encode either goes to the error handler.
- **Holding a codec to the contract.** `exchangetest.Check` replays recorded exchanges through a binding in a codec and compares each answer with the recorded JSON, numbers digit for digit; quarry runs it for every recorded exchange through quarryhttp with a second encoding. A codec that encodes Go values as they are (field names, `json:"-"` fields) fails it.

### Values in an encoding's own form

A codec may write a value in a form its encoding has for it instead of JSON's text, as long as `Decode` gives JSON's form back. `httpx/codec/cbor` writes a `time.Time`, a UUID and a `[]byte` in binary; its README lists [the forms](https://pkg.go.dev/github.com/ashtonian/pkg/httpx/codec/cbor#readme-value-forms) and what else in a value turns them back to text.

- **In a request,** a filter, a patch or a row may hold such a value. The route reads the JSON its codec gives, so the value means what it means in JSON.
- **In an answer,** the form depends on what the route hands the codec, so a client uses a decoder that reads both:
  - A list read without a field mask holds the application's own rows, whose values take the encoding's forms.
  - A list under a field mask (`quarry.Partial`), a single row (`quarry.Row`) and a write's answer (`client.CreateAnswer` and its kin) write themselves as JSON, which the codec converts. There a time and a UUID are text, and bytes are base64.
- **Times.** CBOR's form is exact to the microsecond, as PostgreSQL's and CockroachDB's columns are. SQLite holds nanoseconds, so a list rounds a finer time, and so does a request that sends one. `cbor.WithTextForms()` writes times and UUIDs as text, every digit kept.
- **Size.** The binary forms make an unmasked list smaller. Converted JSON gains little, and a masked list can be larger than its JSON once both are compressed, so measure the application's own routes.
- **Entity-tags.** A [QUERY](http-requests.md#http-query) page's tag hashes the bytes sent. `httpx/codec/cbor` v0.3.1 writes a map's members in a new order each time ([ashtonian/pkg#916](https://github.com/ashtonian/pkg/issues/916)), so a page in CBOR that holds a map of several members (a document column, facets, related keys) has a tag that no later request matches. Such a request is answered with the page again, never with a wrong 304. A row's tag names its state and is the same in every encoding.

## Another JSON encoder

Answers in JSON are written by `encoding/json`. `quarryhttp.WithJSONEncoder(enc)` has another library write them, `Encode(v)` returning the body as it is sent.

It must write the JSON `encoding/json` writes: the same members under the same names, `json:"-"`, `omitempty` and field masks alike, each type's own `MarshalJSON` called, every number's digits kept. White space, the order of a map's members and which characters are escaped are its own. A schema document is JSON text already and is sent as it is; a codec's answers are the codec's.

Before deploying one:

1. **Hold it to recorded answers.** No check at startup can tell that an encoder writes every type an application answers with as `encoding/json` does. Record exchanges of the application's own routes through the default encoder (`exchangetest.Record`), and replay them through a binding built with the new one (`exchangetest.Check`): [`json_library_integration_test.go`](../../examples/server/json_library_integration_test.go) does so with `github.com/goccy/go-json`.
2. **Measure it on the application's routes.** A get's row (`quarry.Row`) and a masked list's items (`quarry.Partial`) write themselves with `encoding/json`, whichever encoder calls them, so there a library that is faster on plain structs can be slower. An unmasked list's items are the application's own rows.

A row's and a schema document's `ETag` stay as they are: a tag names a state, not the bytes of an answer ([rowtag](../../exchange/rowtag/README.md)). A [QUERY](http-requests.md#http-query) page's tag hashes the bytes sent, so a change of encoder changes it, and an encoder that orders a map's members anew each time gives a page no tag that matches. Request bodies are read by the resource's decoder, a setting of its own ([another JSON library](value-model.md#another-json-library)).
