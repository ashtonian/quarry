# The client and the wire

How the client modules are kept apart from the server and held to its wire: the modules and their dependencies, the fixtures Go emits, and the tests of each client that replay them.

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

## The Go client's tests

The module's tests read quarry's recorded wire and corpora from `../testdata`, beside it in the repository; a module ZIP does not carry them, so outside the repository those tests skip.

- `wire_test.go` replays `testdata/sdk_wire.json`, the exchanges quarry records from its handlers on every engine (regenerated from quarry with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`):
  - Every answer decodes into its type, refusing a member the type does not hold, and encodes back to the recorded JSON.
  - Every request the client builds (the list parameters, the body of a POST and of a QUERY, a keyset walk following the decoded cursors, the item paths and patch bodies, a list through a request's view) is the recorded one.
  - A schema document's revision is its `ETag`, a view's document has its own, and the conditional GET by the revision is answered 304 with no body.
  - The list parameter names are the server's.
- `error_test.go`:
  - It holds the `Code*` constants to the server's catalog (`testdata/error_codes.json`) and to quarry's core declarations, so a code the server adds fails until it is mirrored.
  - It reads every answer of `testdata/error_bodies.json` (quarry's error body, RFC 9457 problems by media type and by their members, bodies in neither shape, each form of `Retry-After`) as the file says: its code, message, quarry members, problem document, field errors and wait. The TypeScript SDK replays the same file. The file is written by hand: add a case when either client's reading of an error body changes.
- `schema_test.go`:
  - Round-trips every schema document quarry records: `testdata/schema_document.json` and the schemas the filter, patch, create and replace corpora are judged against, so a member the server adds fails to decode until the types hold it.
  - Reads a document's member rules at every depth.
  - Holds `ExpandPerItem`, given the rows of the page the server reads, to its verdict on every case of `testdata/expand_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitExpandConformance ./internal/engine/ -update`), which the TypeScript client reads too.
  - Refuses list bounds no server sends, decoded or built by hand.
- `client_test.go` holds `client.ListQuery.Values` and `Body` to the server's verdict on every case of `testdata/no_rows_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitNoRowsConformance ./internal/apitest/wire -update`). The cases are a list for no rows beside each parameter that shapes rows, with nothing to answer, and the lists it takes, each refusal with the server's code, message and parameter. The TypeScript client reads it too.
- `conformance_test.go` classifies every case of `testdata/filter_conformance.json` and `testdata/patch_conformance.json`: the client builds it, refuses it itself, or cannot express it because its types rule it out. A new corpus case fails until it is classified, and a classification that names no corpus case fails too. A merge patch the client builds equals the corpus input.
- `write_conformance_test.go` does the same for `testdata/create_conformance.json` and `testdata/replace_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitWriteConformance ./internal/apitest/wire -update`). Each create body a generated create struct encodes, and each replace of the row type whole, equals the corpus input, so the server's verdict on it is the corpus's; a body the types cannot say is classified so.
- `check_test.go` holds `CheckCreate`, `CheckReplace`, `CheckMergePatch` and `CheckJSONPatch` to the server's verdict on every case of those corpora and of `testdata/json_patch_conformance.json` (regenerated with `go test -tags=unit -run TestEmitJSONPatchConformance ./internal/apitest/wire -update`): the first refusal's code and index, and the path of each. A case marked `clientJudges: false` is one the schema document does not state.
- `rowtype_test.go` type-checks snippets against the package with `go/types`. It holds the compiler to the guarantee the row types give.
  - Conditions of one row combined, a relation's and a reference's target conditions and an array's element conditions in its `Some` compile.
  - Another row's condition beside them or as a list's filter, another row's sort key, a row's own condition in a relation, and an element condition anywhere but its array's `Some` and `None`, do not.
- `TestClientRequests` records what the client builds in `testdata/client_requests.json` and fails when it builds anything else. Regenerate it after an intentional change to what the client sends: `go test -tags=unit -run TestClientRequests -update ./`.
  - quarry's `internal/apitest/wire/conformance_test.go` reads that file as the server: each filter means what its corpus case means (verdict, code, AST and SQL), the list parameters and body are `ParseList`'s request, every `Operation` constructor's document parses and `quarryplan.Update` compiles or answers its documented code, and the geo filters parse.

This module imports nothing of quarry, which imports its wire types and its decoding (`ExactNumbers`): each side checks the other through those files, in the same commit.

## The resource client's tests

- `wire_test.go` replays `../../testdata/sdk_wire.json`, the exchanges quarry records from its handlers on every engine, as a server: each request the client sends must be a recorded one (method, escaped path, query, content type and JSON body), and each recorded answer decodes into the call's type.
  - It walks the recorded pages through `Pages`.
  - It sends each recorded list (a page with its total, one under a field mask, the second page of a walk, one with expansions, facets alone) by GET, POST and QUERY and reads the page the GET reads.
  - It patches a row of a composite key, and reads the facets, the schemas and the recorded refusals.
  - Through a transport that sends the recorded view header, it reads the view's schema document and a list on its declared path.
  - It decodes the expanded rows with `client.ExpandedRows`.
  - It sends the recorded reads and writes of one row through the typed methods, each answer with the `ETag` and `Location` the method reads. The reads are a get, masked and of a missing row. The writes are creates of one row, of a batch and of a key held already; a replace under the create's `ETag` and under that tag once stale; deletes of one row and of a batch; a restore.
  - A request matches only with the headers the recording names as it names them.
  - Every recorded exchange is sent at least once but the conditional GET, which the client never sends.
  - A module ZIP does not carry quarry's testdata, so outside the repository the test skips.
- `client_test.go` holds the client to what no recorded exchange shows:
  - `../../testdata/schema_document.json`, the document quarry records with every member set, read whole through `Collection.Schema`, the member rules of each section among it.
  - `IfMatch`'s header and `ErrNoETag`.
  - Empty batches.
  - The configuration `NewAPI` refuses.
  - Answers that are not the call's (no body, not JSON, the wrong shape, past the bound, another resource's schema document, an unknown schema version).
  - Refused requests with and without quarry's body and as an RFC 9457 problem (its code, field errors, the `Accept` field asking for it, and its type resolved without the request's query).
  - Walks whose cursors would not advance.
  - What is refused before anything is sent (among it every path of `../../testdata/request_paths.json`, which `Do` sends below the base URL, a collection and a row as the file says or refuses, as the TypeScript SDK's `request` does).
  - The patch bodies and content types.
  - `Do`'s requests.
  - A call ending with its context.
  - The bound past which a list is a body, by each method, its retry behind httpx's `retry.Transport`, where a create is sent once.
- `check_test.go` holds `WithWriteChecks` to its contract: every write method refuses before sending, writes at the same moment share one fetch, and a write the kept document refuses is judged by the server's current one, or sent where that cannot be read.
- `stencil_test.go` bounds what one more resource costs an SDK to compile (`TestStencilsPerRowType`): the functions the compiler stencils for one more `Client[T, C, P]`, counted between the archives of `internal/stencilprobe`'s two packages. A method added to `Client` or to an answer type raises the count, and the bound is raised with it, deliberately. It runs in quarry's workspace, against the `quarry/client` beside this module, and skips elsewhere.
- `../../examples/server/client_integration_test.go` drives the client against the example server on SQLite, PostgreSQL and CockroachDB:
  - Page walks and facets over the three transports, a cursor of each continued on the others.
  - Merge patches and JSON Patches of a row and a batch.
  - The schema routes, coded errors, `Do`, and `Config` loaded through `pkg/config`.

## The TypeScript SDK's fixtures

Seven Go-emitted fixtures keep the client on the server's contract; each fails its Go test when stale:

| Fixture | Consumed by | Regenerate |
|---|---|---|
| `testdata/filter_conformance.json` — `{schemas, cases, sort, list}`: the schema documents of the corpus's resources, and filters, sort strings and list query strings with the server's verdict and E-code | `src/filter/conformance.test.ts`; `src/filter/capabilities.test.ts`, whose declarations must equal its schema documents' operators, sort fields, includable, facetable and expandable fields, `mask.fields` and relation targets | `go test -tags=unit -run TestEmitFilterConformance ./internal/apitest/wire -update` |
| `testdata/schema_document.json` — the schema document quarry's registry builds with every member set, each section's typed document member rules and a path required on patch among them | `src/patch/member_rules.test.ts`, which reads it as a `ResourceSchema`; quarry/client and quarryclient read it too | `go test -tags=unit -run TestSchemaDocument_MatchesItsGoldenSnapshot ./internal/apitest/wire -update` |
| `testdata/patch_conformance.json` — merge patches with the Go parser's verdict, E-code and the path of every failure (`errorPaths`), and the schema document they are checked against | `src/patch/conformance.test.ts` | `go test -tags=unit -run TestEmitPatchConformance ./internal/apitest/wire -update` |
| `testdata/create_conformance.json` and `testdata/replace_conformance.json` — create bodies and batches, and replace bodies, with the Go parsers' verdict, E-code, refused batch row (`errorIndex`) and the path of every failure (`errorPaths`), and the schema document whose `create`, `replace` and `write` sections they are checked against | `src/patch/body.conformance.test.ts` (`validateCreate`, `validateCreateMany`, `validateReplace`); quarry/client's `write_conformance_test.go` and `check_test.go` read them too | `go test -tags=unit -run TestEmitWriteConformance ./internal/apitest/wire -update` |
| `testdata/expand_conformance.json` — `{cases}`: a resource's list bounds and expandable relations, a list's expansions and page size, the endpoint's own page bounds where it has them, and the server's verdict on the GET a client sends of them (an element listing names apart by commas among them) | `src/validation.test.ts` (`expandPerItem`, `validateExpand`); `src/client.test.ts` (which lists `validateBeforeSend` sends); quarry/client's `TestSchema_ExpandPerItem` reads it too | `go test -tags=unit -run TestEmitExpandConformance ./internal/engine/ -update` |
| `testdata/no_rows_conformance.json` — `{cases}`: a list's parameters as a client holds them, a list for no rows beside each parameter that shapes rows, with nothing to answer, and lists the server takes, with its verdict: the refusal's E-code, message and parameter | `src/client.test.ts`, which sends each over GET and POST and must refuse it before sending as the server does; quarry/client's `TestListParams_RefusesAListForNoRowsAsTheServerDoes` reads it too | `go test -tags=unit -run TestEmitNoRowsConformance ./internal/apitest/wire -update` |
| `testdata/sdk_wire.json` — requests as quarry's Go client builds them (`quarry/client`'s tests hold each one equal, and `quarry/client/quarryclient`'s send each one) and the answers `exchange.Routes` and `exchange.SchemaRoutes` gave them through `quarryhttp` | `src/client.test.ts`, which sends each request and must equal the recorded one. `src/filter/capabilities.test.ts` sends the lists, expansions and facets through a typed handle and holds its declarations to the recorded documents. Both replay through `src/wire.testing.ts`, test code the build leaves out | `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update` |

More on two of those fixtures:

- `testdata/expand_conformance.json`: the server's verdict is the rows of the page it reads, and the rows each expanded relation's items carry or the refusal with its E-code, message and field or parameter.
- `testdata/sdk_wire.json` records these exchanges:
  - **Lists:** a keyset walk forward and backward, exact, estimated and at-least totals, a field mask, expansions and a list that matches nothing (`items` `[]`), the same list over GET, POST and QUERY.
  - **Facets and groups,** each as a list for no rows over GET, POST and QUERY.
  - **Creates:** one row, several, a key conflict, a key the server makes when the body leaves it out, and upserts that create, update and find a row.
  - **Gets:** whole, expanded, masked, missing and not modified.
  - **Replaces and patches:** a replace and a stale one; a patch of one row, one answered 204, one of a row keyed by two columns (`/wire_stock/w1/a%2Fb`), and one of several rows with a key that updated none.
  - **Deletes and a restore:** a delete of one row, of a row keyed by two columns and of several rows with a key that deleted none; a restore of a row keyed by two columns.
  - **Refusals:** a 422 parse error and a refused preference.
  - **The schema routes:** the listing, a document, its 404 and 304.
  - **A request's view:** its schema document, with its own revision, and a list on the path it declares.
- Of its requests, `src/client.test.ts` sends the typed gets, creates, replaces, patches, deletes and restore, their `If-Match` and the `etag` and `location` read from the recorded answers, and the same reads and writes through `request`, which holds its key segments, body and answers to the same records.

### Hand-written fixtures

`testdata/error_bodies.json` is written by hand rather than emitted, since no quarry route answers a problem document: `{cases}`, each a refused request's status, `Content-Type`, `Retry-After`, `Date`, URL and body, and the `code`, `message`, quarry members, `problem`, field errors and seconds to wait it reads as. `src/client.test.ts` reads each through a list's error path, and Go's `quarry/client` (`TestDecodeErrorResponse_ReadsTheErrorBodies`) through `DecodeErrorResponse`; httpx (`TestDecodeProblemReadsQuarrysErrorBodies`) reads each `problem` through `DecodeProblem` with `application/json` accepted.

A `message` of `""` is a body that states none, which this client reads as the status text. Add a case when any of their readings of an error body changes.

`testdata/request_paths.json`, also by hand, holds paths below a request's target and the path each sends, or that it is refused before sending: `src/client.test.ts` sends each through `client.request` and a handle's `request`, and Go's `quarryclient` (`TestClient_DoSendsAPathBelowItsTargetOrRefusesIt`) through `Do`.

## What every SDK is held to

An SDK's tests replay [the fixtures above](#the-typescript-sdks-fixtures), which hold it to these:

- **Validation agrees with the Go server** on every case in the filter, patch, create and replace conformance fixtures: validity, E-code and the path of every failure, a typed document's members among them.
  - Each case is validated against the schema documents the corpus records the registry serving.
  - A case a corpus marks `clientJudges: false` is a refusal the schema document does not state, which the client leaves to the server.
- **Expansions and lists for no rows agree with the server** on every case in `testdata/expand_conformance.json` and `testdata/no_rows_conformance.json`, as quarry's Go client does: the rows an expansion carries per item, and each refusal.
- **Every request the client sends equals one `testdata/sdk_wire.json` records** as quarry's Go client builds it, and every answer it reads is one quarry's handlers gave that request.
- **A schema document is cached by its registry name and identified by its `revision`.** [The schema cache](../guides/typescript-validation.md#the-schema-cache) states how long one is fresh, what a call does past that, and the second pass a request refused against a cached document gets.
- **The fixtures are regenerated from Go** (`-update`) and fail their Go tests when stale. Go tests also require the filter corpus to hold a valid and an invalid case for every operator and every filterable type.
