# TypeScript and Go clients

The two clients quarry ships for calling a quarry server, the TypeScript SDK and the Go client modules: what each is, what both leave to the server, and where each one's documentation is. For whoever writes an application against a quarry API.

## What both clients share

- **Both need a server that serves quarry's routes** ([HTTP routes](../reference/http-routes.md), [HTTP requests](../reference/http-requests.md)). Neither turns arbitrary endpoints into that contract.
- **Both type a request by its row,** so a misspelt field or a wrongly typed value does not compile: the TypeScript client by a row interface and the resource's capabilities, the Go client by a catalog of typed fields.
- **Both leave the verdict to the server.** A client's validation is a convenience, never authorization: the server validates every request against the schema document it serves, and its authorization and runtime constraints are its own.
- **Both read one error contract.** A refusal carries quarry's code, which TypeScript matches against `Code`'s constants and Go against `client.Code` ([handle errors](error-handling.md)).
- **Both are held to the same recorded exchanges and corpora** as the server's parsers ([the wire tests](../internals/wire.md)).

## TypeScript client

Start with the [SDK overview](../../sdk/README.md) for the available packages and their documentation.

The [TypeScript SDK](../../sdk/ts/README.md) (`@ashtonian/quarry`) builds, validates and sends requests through `fetch`: `createClient`, `filter`, schema discovery, validation before sending, cursor pagination, facets, the reads and writes of a row with their ETags, and a typed `request` for a server's own routes. It does not retry: a caller's `fetch` wrapper decides.

JavaScript numbers hold no integer past 2^53 exactly, which bears on numeric identifiers and payloads. A member the server declares `json:",string"` travels as a string and is checked exactly ([what patch validation checks](typescript-validation.md#what-patch-validation-checks)), and a 64-bit key is passed as a bigint or a string ([row keys](typescript-rows.md#row-keys-for-patches)).

- **Install and a first request:** [the SDK's README](../../sdk/ts/README.md#quick-start).
- **Filters, lists, pages and facets:** [query with the TypeScript SDK](typescript-queries.md), with [typed resources](typescript-queries.md#typed-resources) for a handle that compiles only what the schema document declares.
- **Gets, creates, replaces, patches and deletes:** [read and write rows](typescript-rows.md#reads-and-writes-of-a-row), and [a server's own routes](typescript-rows.md#call-a-servers-own-routes).
- **Validation before sending and the schema cache:** [validate requests](typescript-validation.md).
- **Every request, answer and error:** [requests and answers](../reference/typescript-sdk-requests.md), [errors](../reference/typescript-sdk-errors.md).
- **Deadlines, retries and what to check when a call fails:** [operate the TypeScript SDK](../operations/typescript-sdk.md).
- **A generated SDK,** which keeps its types and a binding per operation and takes the rest from the package: [generate a TypeScript SDK](generate-a-typescript-sdk.md).

## Go client

The Go client is two modules, so an application takes only what it needs:

- **[`quarry/client`](../../client/README.md) builds requests and decodes answers, and sends nothing.** It requires nothing beyond the standard library, so a Go SDK built on it carries no server code. Server code builds its conditions with the same types.
- **[`quarry/client/quarryclient`](../../client/quarryclient/README.md) sends them** over an `*http.Client` built with [`httpx`](https://github.com/ashtonian/pkg/blob/main/httpx/README.md), which carries the credentials, retries and deadlines. A `quarryclient.Client` is one collection.

Where each part is documented:

- **Install and a first request:** [`quarry/client`'s quick start](../../client/README.md#quick-start) and [`quarryclient`'s](../../client/quarryclient/README.md#quick-start).
- **The catalog of typed fields:** [Go client field types](../reference/go-client-fields.md). [quarrygen](../../quarrygen/README.md) writes one from a schema document, and [what a row type costs to compile](../reference/go-client-fields.md#what-a-row-type-costs-to-compile) says why to generate it.
- **Requests, patches, answers and errors:** [Go client requests and answers](../reference/go-client-wire.md).
- **A collection's calls, `If-Match` and the application's own routes:** [Go resource client](../reference/go-resource-client.md).
- **Retries, telemetry and what to check when a call fails:** [operate the Go client](../operations/go-client.md).
- **A generated SDK:** [generate a Go SDK](generate-a-go-sdk.md).
