# quarry/sdk

Client SDKs for APIs built on `quarry`. Each speaks the server's wire contract — the `filter.Param*` list parameters, `filter.Page` responses, the `{code, message, details}` error body or an RFC 9457 problem document — and performs client-side validation backed by shared fixtures. The server remains authoritative for validation and authorization.

| SDK | Language | Package |
|---|---|---|
| [TypeScript SDK](ts/README.md) | TypeScript and JavaScript | `@ashtonian/quarry` |

The Go client is a module of its own, outside this directory: [`quarry/client`](../client/README.md) and [`quarry/client/quarryclient`](../client/quarryclient/README.md).

## Where to start

- **Choose a client:** [TypeScript and Go clients](../docs/guides/clients.md).
- **The contract each SDK speaks:** [HTTP requests](../docs/reference/http-requests.md) and [error codes](../docs/reference/error-codes.md).
- **What holds an SDK to the server:** [what every SDK is held to](../docs/internals/wire.md#what-every-sdk-is-held-to), the fixtures Go emits and each SDK's tests replay.
- **Everything else:** the [documentation index](../docs/README.md).
