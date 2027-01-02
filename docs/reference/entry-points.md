# Find the entry point

Each table names the entry points for a need and the guide that covers it. The [code map](../internals/code-map.md) says where each lives.

## Open the database and declare resources

| Need | Entry point | Guide |
|---|---|---|
| Open the database the configuration names | `quarrysql.Open` / `quarrypgx.Open` / `quarrycrdb.Open` from the provider's `Config` | [Choosing a provider](providers.md), [PostgreSQL](../guides/integrate.md#postgresql), [CockroachDB](../guides/integrate.md#cockroachdb), [SQLite](../guides/integrate.md#sqlite) |
| Open the one the configuration names among those the binary links | `quarryprovider.Open` with `quarrysql.Choice` / `quarrypgx.Choice` / `quarrycrdb.Choice` | [Choosing a provider](providers.md), [Providers](../../quarryprovider/README.md) |
| Build a provider on a handle the application opened | `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` | [PostgreSQL](../guides/integrate.md#postgresql), [CockroachDB](../guides/integrate.md#cockroachdb), [SQLite](../guides/integrate.md#sqlite) |
| Declare a resource without a database | `Define`, `MustDefine`, `Definition.Bind` with its `BindOption`s (`WithKeyGenerator`, `WithDefaultFunc`, `WithClock`) | [Rules for writes](../guides/write-rules.md) |
| Read back the column of each role | `Definition.Declaration` with its `Declaration.Schema`, `Declaration.UpdatedAtColumnName` and the other role columns | [Rules for writes](../guides/write-rules.md) |
| Declare who writes each field | The `patch`, `create`, `server` and `required` tag words | [Rules for writes](../guides/write-rules.md) |
| Declare created rows' keys | `ClientKeys`, `GeneratedKeys` with `quarrybind.UUIDv7` or `quarrybind.UUIDv4`, `DatabaseKeys` | [Rules for writes](../guides/write-rules.md) |
| Declare lifecycle columns | `CreatedAt`, `UpdatedAt`, `VersionColumn` | [Rules for writes](../guides/write-rules.md) |
| Declare defaults | `Default`, `GeneratedDefault` with `quarrybind.WriteTime`, `DatabaseDefault` | [Rules for writes](../guides/write-rules.md) |
| Declare unique constraints | `Unique` | [Rules for writes](../guides/write-rules.md) |
| Declare row bounds | `WriteLimits` | [Rules for writes](../guides/write-rules.md) |
| Declare the served verbs | `Operations` | [Rules for writes](../guides/write-rules.md) |
| Declare a row type's fields in code, for a type the application does not own or to have the compiler check the fields | `quarry.Fields` with a row and `quarryfield.Of` for each field | [Declaring fields in code](../guides/declare-a-resource.md#declaring-fields-in-code) |
| Relate resources declared in different packages, and read their relations with no database | `NewModel`, `MustModel`, `Related`, `Model.Schema`, `Model.FilterSchema`, `Model.Bind` with `For`, `Of`, `exchange.RegisterResources` | [Declare relations](../guides/relations.md) |

## Read

| Need | Entry point | Guide |
|---|---|---|
| Serve a list endpoint: parse, scope, read the page | `New[T](provider, …)`, `ParseList` (or `ParseListInput` off HTTP), `List` | [List and page rows](../guides/lists.md) |
| Serve an item endpoint: read a row, or several, by key in a list's scope, with its includes and expansions | `ParseGet` (or `ParseGetInput` off HTTP), `ParseKey`, `Get`, `GetPartial`, `GetMany`, `Row`, `quarryplan.Get` (`quarryplan.GetPlan`) | [Gets](../guides/gets.md#gets) |
| Read only the columns a request's `fields` mask needs, and answer the masked items | `ListPartial`, `Partial`; the list route reads a masked list this way | [Field mask](../guides/response-fields.md#field-mask) |
| Count the rows a list would match, all of them or up to a bound, or tell whether a key's row exists, reading no row | `Count` (`RowCount`, `UpTo`, `ExactBelow`, `CountOption`), `quarryplan.Count`, `Exists` (`ExistsOption`), `quarryplan.Exists` | [Counts and existence](../guides/gets.md#counts-and-existence) |
| Build a filter or a sort in Go whose fields the compiler checks against the resource's row | `quarry/client`'s handles (`client.NewField[Row, V]` and the rest), a `Cond[Row]` combined with `client.And`, `client.Or` and `client.Not`; `Resource.Query` lists by them | [Go client](../guides/clients.md#go-client) |
| Filter by related rows' attributes (has-many, belongs-to, many-to-many) | A `Model` (`Related`) with `HasMany`, `BelongsTo`, `ManyToMany`; `$some`, `$none`, `$every`, `$is`, `$is_not` | [Relations](../guides/relations.md) |
| Match related IDs or return relation memberships | Relation tags, `filtersql.BuildIncludeQuery` | [Pair tables](../guides/pair-tables.md) |
| Filter, sort and facet typed members of JSON documents | `paths` / `storage` tags, struct member tags, `Resource.WithPaths` (per request: custom fields) | [JSON paths](../guides/json-documents.md#json-paths) |
| Filter JSON arrays by their elements, every predicate on one element | `elements` tag or a slice-of-struct document; `$some`, `$none`, `$every` | [Array elements](../guides/json-documents.md#array-elements) |
| Serve a list too large for a URL | `ParseListBody`, `ParseListRequest` (`QUERY {collection}` and `POST {collection}/query`), `WithMaxListBodySize`, `ListParams.Body` in `quarry/client`, the clients' `MaxURLLength`, `maxURLLength` and the `POST` or `QUERY` past it | [The same request as a POST body](http-requests.md#the-same-request-as-a-post-body) |
| Serve lists, facets and gets from a read replica, or a read-only pool of a SQLite file, and read what must follow a write on the writer | `quarrypgx.Reader` / `quarrycrdb.Reader` (`reader.dsn`), `quarrysql.Reader` (`reader_max_open_conns`); `quarry.Primary` | [Reader handles](providers.md#reader-handles) |
| Parse an HTTP filter alone, including flat parameters | `Table.ParseRequestFilter` | [List and page rows](../guides/lists.md) |
| List rows for the server itself: a filter of any size, as a map or a typed query | `ParseServerList` with a `ListInput`, `Resource.Query` | [The server's own lists](../guides/lists.md#the-servers-own-lists) |
| Read a parsed filter: visit its nodes, or list the fields it reads and the relations it names | `filter.FilterAST.Walk`, `ParsedFilter.Fields`, `ParsedFilter.Relations` | [Filters outside SQL](../guides/filter-outside-sql.md#read-the-tree-yourself) |
| Build a policy in Go | `filter.PolicyEq` and the other constructors, `filter.PolicyAll`, `filter.PolicyAny`, `filter.PolicyNot` | [Server policies](../guides/policies.md#policy-constraints) |
| Parse a stored/server-policy filter with a per-call cost budget | `Table.ParseFilterWithCost` | [Parser and generator options](parser-options.md) |

## Write

| Need | Entry point | Guide |
|---|---|---|
| Serve a create endpoint: one row or a batch, composed with its defaults, key, tenant, stamps and relation pairs, held to the scope's policy | `ParseCreateRequest` (`ParseCreate`, `ParseCreateBatch`), `ServerCreate`, `ServerCreateMap`, `ServerCreateStruct`, `Create` (`CreateResult`), `quarryplan.Create` | [Creates](../guides/creates.md) |
| Upsert: write a create's rows that conflict on the key or a declared unique constraint into the existing rows, each member they name whole, or leave them as they stand. Each row's outcome is reported, under the scope the create's other rows are | `OnConflict`, `KeyConflict`, `SkipExisting`, `MergeExisting` (`MergeMembers`, `Revive`), `CreateResult.Updated`, `Existing` and `Indexes`; `?on_conflict=&resolution=` on the create route | [Resolving conflicts](../guides/creates.md#resolving-conflicts) |
| Serve an update endpoint: patch rows scoped to tenant, live rows and policy | `ParsePatchRequest`, `ParseMergePatch` / `ParsePatch`, `Update` (`UpdateResult`), `RequireAll` | [Update rows](../guides/updates.md) |
| Update, delete or restore more of a filter's rows than one write takes, a committed group at a time | `Resource.Groups` (`Groups.Update`, `Groups.Delete`, `Groups.Restore`, `Groups.After`) | [Targets past the bound](../guides/updates.md#targets-past-the-bound) |
| Write a row whole from a `PUT` body | `ParseReplaceRequest`, `Resource.Replace`, `ServerReplace`, `ServerReplaceMap`, `quarryplan.Replace` (`quarryplan.ReplacePlan`) | [Replaces](../guides/replaces.md) |
| Delete rows by key or filter, soft or hard, with their pairs and what a has-many does to its related rows; bring soft-deleted rows back | `Resource.Delete`, `Hard`, `RequireAll`, `OnDelete`, `Resource.Restore`, `quarryplan.Delete`, `quarryplan.Restore` | [Deletes](../guides/deletes.md#deletes), [Restores](../guides/deletes.md#restores) |
| Hold the rows a belongs-to names to exist, in the writer's tenant, on every provider, or declare one no foreign key holds | `BelongsTo`, `Unenforced`, `quarryerr.ConstraintError` | [References](../guides/relations.md#references) |
| Write, stamp and count only the rows a patch changes, and tell unchanged from not found | `SkipUnchanged`, `UpdateResult.Changed` / `Unchanged` / `Missing` | [Skipping unchanged rows](../guides/updates.md#skipping-unchanged-rows) |
| Validate the rows an update would leave, under their locks and before anything is written, and report every constraint a patch breaks and every member it would leave a typed document without | `Judge` (`JudgedRow`), `WithPatchFindings`, `ParsedPatch.Findings` | [Judging rows](../guides/updates.md#judging-rows), [keeping broken constraints](../guides/patch-validation.md#keeping-broken-constraints) |
| Write a row only while it holds the version, or the values, the caller read | `ExpectVersion`, `Expect` (`Expectation`) | [Expected values](../guides/write-concurrency.md#expected-values) |
| Apply distinct column patches with per-key revision/policy fences in one transaction | `UpdateBatch` (`UpdateResult.Indexes`), `RowUpdate`, `WriteLimits`, `WithLimits` | [Varied update batches](../operations/concurrency.md#varied-native-update-batches) |
| Merge fields or replace a JSON document | `ParseMergePatch`, `ParsePatch`, `patch.ComposePatch`, `patchsql.Render` | [Patches](../guides/patches.md) |
| Build a patch in code instead of a JSON body | `MergePatchMap`, `ServerMergePatchMap`, `ServerPatchMap`, `ValidateOperations`, `ValidateServerOperations` | [Patches](../guides/patches.md) |
| Apply a patch to an existing Go value | `ApplyValidatedPatch`, `ApplyPatch` | [Typed documents](../guides/typed-documents.md) |
| Apply a patch to rows a store holds itself, deciding and refusing what the SQL update does | `patch.ComposePatch`, `ComposedPatch.Apply`, `corevalue.StorageValue` | [Composed updates](patch-sql.md#composed-updates) |

## Transactions and concurrency

| Need | Entry point | Guide |
|---|---|---|
| Run quarry's statements in the application's transaction | `Provider.Begin`, `quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`, `Resource.In` | [Transactions](../guides/transactions.md) |
| Send the application's own statements in a transaction quarry writes in | `quarrysql.StatementsIn`, `quarrypgx.StatementsIn`, `quarrycrdb.StatementsIn` | [Transactions](../guides/transactions.md#the-applications-own-statements) |
| Read, decide and write without losing a concurrent writer's work | `Provider.Transact`, `ForUpdate`, `VersionColumn` | [Concurrent writes](../guides/write-concurrency.md) |
| Use sqlc's generated queries beside quarry on one database: sqlc for the queries the application fixes, quarry for the ones a client shapes, one transaction where a write needs both | `StatementsIn(tx)` for sqlc's `New` in a transaction quarry began, or `quarrypgx.Tx` / `quarrysql.Tx` on the one sqlc's `New(tx)` runs on and `Resource.In`; commit through quarry's `Tx` | [sqlc](../guides/sqlc.md), [sqlc example](../../examples/sqlc/README.md) |

## Serve over HTTP

| Need | Entry point | Guide |
|---|---|---|
| Serve a resource over HTTP: every verb it declares, entity-tags and conditional writes, `Prefer`, encodings beside JSON | `exchange.Routes` (`WithTagger` with `rowtag.Version` or `rowtag.Digest`, `RequirePreconditions`, `WithViews`, `WithTransaction`, `WithPatchOptions`, `WithUpdateOptions`, `WithListOptions`), `quarryhttp.New`, `Binding.Mount`, `WithCodec`, `WithJSONEncoder` | [Serve over HTTP](../guides/serve-over-http.md), [HTTP routes](http-routes.md), [exchange](../../exchange/README.md), [quarryhttp](../../quarryhttp/README.md) |
| Answer a request error | `exchange.Problem` (`exchange.Coded`, `exchange.Status`), sent with `quarryhttp`'s `Send` | [Handle errors](../guides/error-handling.md), [error codes](error-codes.md) |
| Advertise capabilities to a UI/client | `exchange.NewSchemaRegistry`, `exchange.RegisterResource`, `exchange.SchemaRoutes`; each document's `revision` and `ETag` | [Schema routes](schema-routes.md), [schema discovery](../guides/schema-discovery.md) |
| Commit an outbox or an audit row with each write a route makes | `exchange.WithTransaction`, `exchange.Written`, the provider's `StatementsIn` | [Serve over HTTP](../guides/serve-over-http.md#a-row-of-your-own-with-each-write) |
| Write in a handler of your own and answer as the routes do | `exchange.Conditional`, `Tag`, `Created`, `Updated`, `Deleted`, `CheckPreferences` | [In a handler of your own](conditional-requests.md#in-a-handler-of-your-own) |
| Advertise a request's view (a tenant's custom fields) | `exchange.RegisterResourceViews(registry, res, view)`, `SchemaForContext`, `exchange.WithViews(view)`, `EncodedSchemaForContext` | [Schema discovery](../guides/schema-discovery.md) |
| Describe the routes as an OpenAPI 3.1 document, for client generators, gateways and validators | `quarryopenapi.Build` (`Resource`, `Schemas`, `Refusals`), `quarryopenapi.Handler` | [quarryopenapi](../../quarryopenapi/README.md), [example](../guides/example-server.md#openapi) |
| Hold a binding for another router, or another encoding, to the contract | `exchangetest.Check`, `Record`, `Router`, `Handler`, `HexJSON` | [exchangetest](../../exchange/exchangetest/README.md) |

With `exchange.WithViews(view)`, the resource's routes parse each request in its view. The schema routes serve the document of the view `view` picks for the request, encoded once per resource or view (`EncodedSchemaForContext`).

## Run the SQL yourself

| Need | Entry point | Guide |
|---|---|---|
| Compile a request into the SQL its provider would run, without running it, to run it in a transaction of the application's own beside its own statements | `quarryplan.List`, `quarryplan.Get`, `quarryplan.Create`, `quarryplan.Update` and the other verbs, each a plan of `quarryplan.Statement`s (`SQL`, `Args`) composed as the resource's own method composes them | [quarryplan](../../quarryplan/README.md), [Integrations](../guides/integrate.md#row-contract) |
| Read rows of the application's own statement through the row contract | `quarryplan.QueryStatement`, `quarryplan.Columns`, `quarryplan.NewRowScanner`, `quarryplan.NewKeyScanner` (a write plan's `Lock` rows, the keys alone) | [Integrations](../guides/integrate.md#row-contract), [locked targets](../guides/updates.md#locked-targets) |
| Compose list fragments over a declared resource | `quarryplan.ListQuery`, then `Build` (the primary key joins every keyset), or `quarryplan.ListPlan.Fragment` | [List and page rows](../guides/lists.md) |
| Hold a statement of the application's own to the rows a scope reaches | `quarryplan.Predicate` (`PredicateStartParam`, `PredicateAlias`) | [A statement of your own](../guides/sqlc.md#a-statement-of-your-own-held-to-a-scope) |
| Compile only a predicate for existing SQL | `filtersql.NewSQLBuilder` | [The list query builder](list-query.md#builder-and-parameter-options) |

## Errors and observability

| Need | Entry point | Guide |
|---|---|---|
| Tell a failure's cause and whose it is: the request's, a refusal of the store, a statement the database failed, a declaration the schema contradicts | `errors.Is` with this package's sentinels (`ErrNotFound`, `ErrConflict`, `ErrTenantRequired` and the rest). `errors.As` with `quarryerr.Error`, a request's, and the types of the failures that are not (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.UnsupportedError`) | [Server errors](../operations/server-errors.md), [error codes](error-codes.md) |
| Log, trace or time each statement a request runs, and describe a plan without its values | `quarrysql.Observer` / `quarrypgx.Observer` / `quarrycrdb.Observer` with `quarryslog.New`, `quarryprom.New`, `quarryotel.New`, several of them (`observe.Multi`) or an `observe.Observer` of your own; `quarryplan.ListPlan.Describe` (a list's or a count's), `quarryplan.UpdatePlan.Describe`, `quarryplan.UpdateBatchPlan.Describe`, `quarryplan.DeletePlan.Describe` | [Observe stages](../operations/observability.md) |

## Clients

| Need | Entry point | Guide |
|---|---|---|
| Call the API from TypeScript | `createClient` in `sdk/ts` | [Client integration](../guides/clients.md#typescript-client) |
| Call the API from Go: typed filters, sorts, list parameters, merge and JSON patches; the reads and writes of a row with their ETags; pages, answers, coded errors and schema documents decoded | `quarry/client`, a standard-library module of its own; `quarry/client/quarryclient` sends them over httpx | [Go client](../guides/clients.md#go-client) |
| Generate an SDK for a quarry-based API: types and a thin binding per operation over the shared runtime | `createClient` and `request` in `sdk/ts`; `quarry/client` and `quarryclient.NewClient` in `quarry/client/quarryclient` | [Generate a TypeScript SDK](../guides/generate-a-typescript-sdk.md), [generated Go SDKs](../guides/generate-a-go-sdk.md#what-a-generator-emits) |

Use this package when a resource API needs validated, user-controlled queries and writes. Keep hand-written SQL for workflows that require a different query model. The lower-level AST, schemas, and SQL fragments can be composed independently.
