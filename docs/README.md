# Documentation

Every page of quarry's documentation, grouped by what you are doing. New to quarry? Start with the [quick start](../README.md#quick-start), then [declare a resource](guides/declare-a-resource.md).

API reference is on [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry). Each package's README says what the package is for and maps its files.

## Guides

One task per page.

### Declare

| Page | Covers |
| --- | --- |
| [Declare a resource](guides/declare-a-resource.md) | `Define`, `Bind` and `New`; declaring fields in code; the operations a resource serves |
| [Keys](guides/keys.md) | Primary keys of one or several columns, the uniqueness the schema must hold, network keys |
| [Rules for writes](guides/write-rules.md) | Who writes a field, required fields, keys of created rows, defaults, unique constraints, write limits |
| [Tenancy](guides/tenancy.md) | The tenant column and how every statement is held to it |
| [Lifecycle and role columns](guides/lifecycle-columns.md) | Created, updated and deleted stamps, soft delete, role columns |
| [Schema discovery](guides/schema-discovery.md) | Serving each resource's schema document to clients |

### Read

| Page | Covers |
| --- | --- |
| [List and page rows](guides/lists.md) | Lists, keyset and offset paging, totals, cursors |
| [Get, count and check rows](guides/gets.md) | One row by key, counts and existence |
| [Choose response fields](guides/response-fields.md) | Field masks and computed columns |
| [Query JSON documents](guides/json-documents.md) | Filtering and sorting by document members, paths and array elements |
| [Search and facets](guides/search-and-facets.md) | Text search and facet counts |
| [Groups and aggregates](guides/groups-and-aggregates.md) | Grouped rows and aggregate values |
| [Evaluate filters outside SQL](guides/filter-outside-sql.md) | Running a parsed filter in memory or on another backend |

### Write

| Page | Covers |
| --- | --- |
| [Create rows](guides/creates.md) | Create bodies, client and server keys, batches, resolving conflicts |
| [Replace rows](guides/replaces.md) | Replace bodies and how a replace runs |
| [Patch rows](guides/patches.md) | Choosing JSON Patch or merge patch, patches built in code, patch options |
| [Validate a patch](guides/patch-validation.md) | What a patch may write, constraints, checking a write before it is sent |
| [Typed documents in patches](guides/typed-documents.md) | Patching a document column that has a declared shape |
| [Update rows](guides/updates.md) | Updates by key or filter, locked targets, membership writes, skipping unchanged rows |
| [Delete and restore rows](guides/deletes.md) | Soft and hard deletes, referenced rows, restores |
| [Concurrent writes](guides/write-concurrency.md) | Version columns, locking reads, transactions run again |
| [Transactions](guides/transactions.md) | Running quarry's statements in your transaction |

### Relate

| Page | Covers |
| --- | --- |
| [Declare relations](guides/relations.md) | Has-many, belongs-to and many-to-many; tenant keys; composite keys; references |
| [Filter, include and expand related rows](guides/related-rows.md) | Relation predicates, included keys, expanded rows, membership changes, relation scope |
| [Pair tables](guides/pair-tables.md) | Membership by a `relation` struct tag |

### Secure

| Page | Covers |
| --- | --- |
| [Server policies](guides/policies.md) | Fields and constraints a request cannot override, and policies on patches |

### Serve and call

| Page | Covers |
| --- | --- |
| [Serve over HTTP](guides/serve-over-http.md) | `net/http`, another router, another encoding, entity-tags |
| [Handle errors](guides/error-handling.md) | How refusals and failures are answered, RFC 9457 problem details |
| [TypeScript and Go clients](guides/clients.md) | Calling a quarry server from the SDK and from `quarry/client` |
| [Typed queries in Go](guides/typed-queries.md) | Building lists and writes from generated field handles |

### Integrate

| Page | Covers |
| --- | --- |
| [Integrate quarry into an application](guides/integrate.md) | What quarry owns and what the application owns, opening a provider, the row contract |
| [Use quarry beside sqlc](guides/sqlc.md) | One pool and one transaction, shared types, what each tool owns |

## Reference

Looked up, not read through.

| Page | Covers |
| --- | --- |
| [Find the entry point](reference/entry-points.md) | The function to call for each need, with its guide |
| [Options](reference/options.md) | Every option, its type and default, by what it configures |
| [Struct tags](reference/struct-tags.md) | Every tag, fields and embedding, quoted values, document member rules |
| [Parser and generator options](reference/parser-options.md) | Parser limits, the JSON decoder, the clock, schema generation |
| [Filter grammar and operators](reference/filter-grammar.md) | The filter grammar and the operators each type takes |
| [Value types](reference/value-types.md) | Dates, timestamps, bytes, intervals, network values, enums, decimals |
| [Value model](reference/value-model.md) | How request documents decode, another JSON library, numbers in stored documents |
| [HTTP routes](reference/http-routes.md) | Every route a resource serves: method, path, body, answer, and the rules they share |
| [HTTP requests](reference/http-requests.md) | Request parameters, POST and QUERY bodies, row URLs, media types |
| [Conditional requests and preferences](reference/conditional-requests.md) | Entity-tags, `If-Match`, `If-None-Match` and `Prefer` |
| [HTTP encodings](reference/http-encodings.md) | Codecs beside JSON, and another JSON encoder |
| [Schema routes](reference/schema-routes.md) | The routes that serve schema documents |
| [The OpenAPI document](reference/openapi-document.md) | What `quarryopenapi` describes, how types become components, where it says less than the server |
| [Error codes](reference/error-codes.md) | Every code, its HTTP status and meaning |
| [Capabilities](reference/capabilities.md) | What each provider does with each kind of request |
| [Providers](reference/providers.md) | SQLite, PostgreSQL and CockroachDB compared |
| [How a patch compiles to SQL](reference/patch-sql.md) | The statements a patch becomes, composed updates |
| [Request-to-SQL examples](reference/sql-examples.md) | Requests beside the SQL they compile to |
| [Grammar mapping](reference/grammar-mapping.md) | quarry's grammar beside PostgREST, django-filter, ent and sqlc |

## Operations

Running quarry in production.

| Page | Covers |
| --- | --- |
| [Run quarry in production](operations/overview.md) | Logs and metrics, goroutines, stages, deadlines and pools |
| [Failure modes](operations/failure-modes.md) | What fails at startup, on a request, on a write and when the database fails |
| [Trust boundaries](operations/trust-boundaries.md) | What the server decides and what a caller can influence |
| [Server errors](operations/server-errors.md) | Each server-side error, what causes it and what to do |
| [Operate the HTTP binding](operations/http-binding.md) | How the binding answers a failure, what its reporter receives, troubleshooting, cost of a request |
| [The catalog check](operations/catalog-check.md) | What quarry verifies against the database's catalog at startup |
| [Observe stages](operations/observability.md) | Stage observers, statement names, metrics and logs |
| [Query costs and limits](operations/limits.md) | Request budgets and server-side bounds |
| [Index and query design](operations/indexes.md) | The indexes quarry's statements need |
| [Concurrency and ownership](operations/concurrency.md) | Sharing resources across goroutines, batches |

## Internals

For people changing quarry. [CONTRIBUTING](../CONTRIBUTING.md) is the development loop: set up, run the checks, land a change.

| Page | Covers |
| --- | --- |
| [Architecture](internals/architecture.md) | How a request flows through the packages, entry and exit points |
| [Code map](internals/code-map.md) | What each root file declares and what each package holds |
| [The client and the wire](internals/wire.md) | How the Go client and the server are held to one wire format |
| [Verification](internals/verification.md) | Which commands run which tests, and what each test source proves |
| [Database workload](internals/database-workload.md) | The plan and allocation budgets held against each engine |
| [Make targets and variables](internals/make-targets.md) | Every make target and the variables that change what it runs |
| [The SQL test matrix](internals/sql-matrix.md) | The database servers the tests run on, and how to start them |
| [The test cache](internals/test-cache.md) | When `go test` replays a result, and what a unit test may read |
| [Lint and formatting](internals/lint.md) | The pinned lint toolchain, gofmt and `go fix` |
| [Documentation checks](internals/documentation-checks.md) | Where each kind of page lives and what `make docs-check` holds it to |
| [Continuous integration](internals/ci.md) | The workflows, the change scope, each job, repository settings and dependency updates |
| [Compile memory and generic code](internals/compile-memory.md) | The compile-memory limit and the rules that keep generic code cheap |
| [Releases](internals/releases.md) | Compatibility, the release configuration and merging a release |
| [SDK publication](internals/sdk-publication.md) | How the TypeScript SDK reaches npm |
