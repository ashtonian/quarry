# The client and the wire

[`quarry/client`](../../client/README.md) is a module of its own, `github.com/ashtonian/quarry/client`, that requires nothing:

- A program that imports it lists that module alone in its module graph and links the standard library and that package (its release check fails on anything else).
- It imports no quarry package. This module requires it, and builds its typed queries (`Resource.Query`) and its schema documents with its types.
- The two release together, at one version, and across releases the wire holds them together.

The tests that hold the wire:

- The client's tests replay `testdata/sdk_wire.json`, the exchanges this module's handlers answered on every engine. Every answer decodes into the client's types and encodes back to the recorded JSON, and every request the client builds is the recorded one.
- Those exchanges are the corpus's `SDKWire` case (`internal/corpus/wire/wire.go`). Regenerate them with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`.
- `TestWireEnvelopes_MatchTheirBaseline` holds each envelope those exchanges show, its members and their JSON types, to `testdata/wire_envelopes.json`. A regeneration that adds a member records it with `go test -tags=unit -run TestWireEnvelopes ./internal/apitest/wire -update`.
- The client's tests record what the client builds for the filter and patch corpora in `testdata/client_requests.json`, which [`internal/apitest/wire/conformance_test.go`](../../internal/apitest/wire/conformance_test.go) reads as the server.

A change to either side that alters the wire fails the other side's tests in the same commit.

[`quarry/client/quarryclient`](../../client/quarryclient/README.md), the Go client that sends those requests, is a module of its own too. It requires the released `quarry/client` and `httpx` and no quarry server module (its release check fails on one). Its tests replay the same exchanges as a server, and the example server's tests drive it on every provider.

Of the library packages only `quarryhttp` imports `net/http`. `quarry`, `core`, `filter`, `patch` and the providers link no HTTP stack, so a server on another transport carries neither `net/http` nor `crypto/tls` for them (`TestTransportFreePackages_ImportNoNetHTTP` holds the first four).
