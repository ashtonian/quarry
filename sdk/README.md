# quarry/sdk

Client SDKs for APIs built on `quarry`. Each speaks the server's wire contract — the `filter.Param*` list parameters, `filter.Page` responses, the `{code, message, details}` error body or an RFC 9457 problem document — and performs client-side validation backed by shared fixtures. The server remains authoritative for validation and authorization.

## Subpackages

| Package | Language |
|---|---|
| [TypeScript SDK](ts/README.md) | TypeScript / JavaScript (`@ashtonian/quarry`) |

## Invariants

- Filter, sort and list-request validation agrees with the Go server on every case in `testdata/filter_conformance.json`, and patch, create and replace validation on `testdata/patch_conformance.json`, `testdata/create_conformance.json` and `testdata/replace_conformance.json` (validity, E-code, and the path of every failure, a typed document's members among them). Each is validated against the schema documents the corpus records the registry serving.
  - A case a corpus marks `clientJudges: false` is a refusal the schema document does not state, which the client leaves to the server.
- The rows an expansion carries per item, and the refusal of a list's expansions, agree with the server on every case in `testdata/expand_conformance.json`, and the refusal of a list for no rows on every case in `testdata/no_rows_conformance.json`, as quarry's Go client does.
- Every request the client sends equals one `testdata/sdk_wire.json` records as quarry's Go client builds it, and every answer it reads is one quarry's handlers gave that request:
  - Pages forward and backward, a total, a list that matches nothing (`items: []`).
  - Lists over GET, POST and QUERY (a total, a field mask, a walk's second page, expansions, facets alone).
  - Facet counts.
  - A patch of one row and of several with a key that updated none.
  - The schema documents.
  - A request's view (its schema document, with its own revision, and a list on the path it declares).
  - A 404 and a 422 error body.
- A schema document is cached by its registry name and identified by its `revision`: fetched again with the same revision, it keeps the cached object and the validator built from it; a new revision replaces both.
  - A cached document is fresh for `schemaMaxAge` and dropped by `invalidateSchemas`.
  - Past `schemaMaxAge`, `schema()` and `validator()` wait for the document to be fetched again, while a validating call validates against the cached one as it is fetched again in the background, keeping it when that fetch fails.
  - A validating call refused against a cached document is validated once more against the documents the server serves now, and sent for the server to decide when they cannot be fetched.
- The fixtures are regenerated from Go (`-update`) and fail their Go tests when stale; Go tests also require the filter corpus to hold a valid and an invalid case for every operator and every filterable type.

## References

[Package overview](../README.md) · [HTTP contract](../docs/reference/http-requests.md) · [Client limitations](../docs/guides/clients.md#typescript-client)
