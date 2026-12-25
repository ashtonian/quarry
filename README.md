# github.com/ashtonian/quarry

Quarry parses resource API filters, sorts, pagination, search, facets, relations, patches, and create and replace bodies from Go struct tags, runs a resource's lists, gets, creates, replaces, updates, deletes and restores on the database the application's configuration names, and serves them as one HTTP contract ([`exchange`](exchange/README.md), bound to `net/http` by [`quarryhttp`](quarryhttp/README.md)) that a Go and a TypeScript client call: SQLite ([`quarrysql`](quarrysql/README.md)), PostgreSQL ([`quarrypgx`](quarrypgx/README.md)) or CockroachDB ([`quarrycrdb`](quarrycrdb/README.md)), one API on each, selected at startup ([`quarryprovider`](quarryprovider/README.md), [choosing a provider](docs/providers.md)). Requests compile to parameterized SQL in the provider's dialect; supported patches also apply to Go values. Your application owns its schema, authorization, the scope each request runs under, and any transaction it shares with quarry.

## Architecture

```mermaid
flowchart LR
    app["Application"] -->|"Open(config)"| selector["quarry/quarryprovider"]
    selector -->|"quarrysql.New / quarrypgx.New / quarrycrdb.New"| provider["quarry.Provider"]
    app -->|"ParseList / List / Get / Create / Replace / Update / Delete / Restore / In(tx)"| resource["quarry.Resource"]
    app -->|"Routes / SchemaRoutes"| exchange["quarry/exchange"]
    binding["quarry/quarryhttp"] -->|"Read, Serve, Send"| exchange
    openapi["quarry/quarryopenapi"] -->|"route tables, schema documents"| exchange
    exchange -->|"Parse*, verbs, Tag"| resource
    resource -->|"Composed requests, row sinks"| provider
    provider -->|"SQL executor: compile, send, hand rows back"| db[("SQLite, PostgreSQL or CockroachDB")]
    resource -->|"Walk fields"| core["quarry/core"]
    resource -->|"Normalize, compare and key values"| corevalue["quarry/core/corevalue"]
    resource -->|"Compose lists / cursors"| filter["quarry/filter"]
    resource -->|"Validate patches"| patch["quarry/patch"]
```

**Entry points:** a provider (`quarryprovider.Open`, or `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` on a database the application opened); `Define` declares a resource with no provider and `Definition.Bind` builds it on one, `New` doing both; a `Model` relates definitions and `Model.Bind` builds them together; `ParseList`, `List`, `ListPartial`, `Facets`, `ParseGet`, `Get`, `GetPartial`, `GetMany`, `ParseCreateRequest`, `ServerCreate`, `Create`, `ParseReplaceRequest`, `ServerReplace`, `Replace`, `ParsePatchRequest`, `Update`, `UpdateBatch`, `Delete`, `Restore`, `quarryplan.QueryStatement` and the filter/patch methods serve requests; `In` runs a resource in a transaction (`Provider.Begin`, or the application's own through `quarrysql.Tx` / `quarrypgx.Tx` / `quarrycrdb.Tx`). Over HTTP, `exchange.Routes` and `exchange.SchemaRoutes` build a resource's route table and the discovery routes, which a binding (`quarryhttp` on `net/http`) mounts ([HTTP contract](docs/http-errors.md)).

**Exit points:** Pages, rows, create, update and delete results and parsed values; the plans behind them, one for every verb a SQL provider runs (`quarryplan.List`, `quarryplan.Facets`, `quarryplan.Get`, `quarryplan.Count`, `quarryplan.Exists`, `quarryplan.Create`, `quarryplan.Replace`, `quarryplan.Update`, `quarryplan.UpdateBatch`, `quarryplan.Delete`, `quarryplan.Restore`), for an application that composes their SQL with its own.

**Failure modes:** Invalid declarations fail construction, a computed column whose expression the provider's dialect refuses included; request validation returns `quarryerr.Error` with its code and path (patch failures can be joined); missing tenant scope (no `Scope.Tenant`, and for a list no `Scope.Governance`) returns `ErrTenantRequired`, a tenant on a resource that declares neither `TenantColumn` nor `Global` `ErrTenantUnbound` before any statement (500 E2122, [tenancy](#dependencies-and-security)), and a tenant a reached tenant column cannot hold `ErrTenantInvalid`; a provider opened to require tenancy (each provider package's `RequireTenancy`) refuses to bind a resource that declares neither (`ErrTenancyUndeclared`, from `Bind`, `Model.Bind` and `New`); `Define` refuses `Global` with `TenantColumn`; `NewModel` refuses a relation that would make one request bind its tenant to a string or UUID column and an integer one, an enforced belongs-to whose referenced columns are neither the target's key nor a `Unique` it declares, and a belongs-to and the has-many over its columns that disagree on whether a foreign key holds them; a declaration the PostgreSQL or CockroachDB catalog contradicts, an enum column declared as none or with other labels, is an `*quarryerr.EnumMismatchError` from `Provider.Check` or the resource's first request, a key (`PrimaryKey`) the table does not hold unique, a declared unique constraint (`Unique`) no unique index of the table holds, a has-many's `OnDelete` no foreign key of the related table carries out, or a belongs-to's reference its table's foreign keys contradict (`Unenforced`), a `*quarryerr.DeclarationError` on every SQL provider, and a table the catalog lacks `ErrTableNotFound` and a column a table lacks that the resource's statements name `ErrColumnNotFound`, so a schema behind the code fails startup rather than every request ([the catalog check](docs/operations.md#the-catalog-check)); a write of a resource declared `UnverifiedKey` is `ErrKeyUnverified` before any statement; a write a unique constraint or the key refuses is `ErrConflict`, under a `*quarryerr.ConstraintError` naming the declared constraint ([unique constraints](docs/schema-configuration.md#unique-constraints)), and a create's `OnConflict` target the resource does not declare `ErrConflictTarget`, one that reaches past the tenant E2103 and one holding a column the server fills E2104 ([resolving conflicts](docs/writes.md#resolving-conflicts)), and a hard delete a has-many's related rows restrict a `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintReference` ([deletes](docs/writes.md#deletes)), as is a write naming a row a belongs-to's target lacks, or another tenant's, and a hard delete of a row one names, on every provider ([references](docs/writes.md#references)); a statement the database fails is a `*quarryerr.StatementError` naming the table and the statement; a `COMMIT` whose outcome is unknown is `ErrCommitUnknown` (an update's may have been applied; a one-snapshot list's wrote nothing); an operation the provider does not support is refused before anything runs (`ErrUnsupported`, an `*quarryerr.UnsupportedError` naming the provider and the operation).

**Dependencies:** `Resource` composes each request through `core`, `filter` and `patch` (the floor, policy, keyset, cursor and target merged in, at one instant), hands it to the executor of the provider it was built on, and scans the rows the executor hands back into `T`. The providers share one executor, which compiles the composed request to the provider's dialect and sends the statements; the public builders (`quarryplan.List`, `quarryplan.Update`, …) return the same compiled statements. The compiler packages import no application code; the application owns the database handle under the provider, its schema, authorization and scope.

## Quick start

Open a provider, declare each resource on it once, then serve each request under the server's scope. This complete program runs on an in-memory SQLite database and needs no server. Requires Go 1.27 or later. Install quarry with the module of the provider it runs on: `go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrysql@latest` (PostgreSQL: `quarry/quarrypgx`).

```go
package main

import (
	"context"
	"fmt"
	"net/url"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrysql"
)

type Device struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
	Status   string `json:"status"    db:"status"    quarry:"filter,patch" enum:"active,offline"`
}

func main() {
	ctx := context.Background()
	db, err := quarrysql.Open(ctx, quarrysql.Config{DSN: ":memory:"})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	_, err = db.DB().ExecContext(ctx, `CREATE TABLE devices (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL);
		INSERT INTO devices VALUES ('d1', 't1', 'switch', 'active'), ('d2', 't1', 'router', 'active'),
			('d3', 't1', 'spare', 'active'), ('d4', 't1', 'desk', 'offline'), ('d5', 't2', 'core', 'active')`)
	if err != nil {
		fmt.Println(err)
		return
	}

	devices := quarry.MustNew[Device](db.Provider(), "devices", quarry.TenantColumn("tenant_id"), quarry.PageSize(25, 100))
	// Once every resource is built, before serving: PostgreSQL's and
	// CockroachDB's providers refuse a declaration their catalog contradicts.
	err = db.Provider().Check(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	scope := quarry.Scope{Tenant: "t1"}

	q, _ := url.ParseQuery(`status=active&filter={"name":{"$ne":"spare"}}&sort=name&page_size=10`)
	req, err := devices.Table().ParseList(q)
	if err != nil {
		fmt.Println(err)
		return
	}
	page, err := devices.List(ctx, req, scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, d := range page.Items {
		fmt.Println(d.ID, d.Name)
	}

	patch, err := devices.Table().ParseMergePatch([]byte(`{"status":"offline"}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := devices.Update(ctx, patch, quarry.ByID("d1"), scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Changed[0].ID, res.Changed[0].Status)

	// d5 is another tenant's: the scope does not reach it, so it is not found.
	other, err := devices.Update(ctx, patch, quarry.ByID("d5"), scope)
	fmt.Println(len(other.Changed)+len(other.Unchanged), err)
}
```

<!-- output of quarrysql.Example_quickStart -->
```text
d2 router
d1 switch
d1 offline
0 <nil>
```

`quarry.Scope` carries what the server decides — tenant, authorization policy, governance, deleted-row visibility — and never comes from the request: the list and the update reach the tenant's live rows alone, so another tenant's `d5` is not found. `List` reads the page with its cursors and, when the request asks, its total, facets, includes and expanded related rows; `Update` applies a patch with its relation changes in one transaction and reports the rows it changed apart from the rows it left (`UpdateResult`; [Resource updates](docs/patches.md#resource-updates)). Answer a request error with `exchange.Problem`. `Provider.Check`, called once the resources are built, checks what they declare of their tables, columns and unique constraints against the database's catalog, as `database/sql`'s `Ping` checks a connection, so a declaration the schema contradicts fails startup rather than a request ([the catalog check](docs/operations.md#the-catalog-check)). The program is quarrysql's `Example_quickStart`, checked by its unit lane.

A setting the `Config` leaves zero takes its default ([quarrysql's configuration](quarrysql/README.md#configuration)), so the DSN is all the quick start sets; a service loads the same `Config` with [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md), whose tag defaults are those defaults. One that runs on any of them, chosen by its configuration, links each provider module and opens the one named: `quarryprovider.Open(ctx, cfg.Provider, quarrysql.Choice(cfg.SQLite), quarrypgx.Choice(cfg.Postgres), quarrycrdb.Choice(cfg.CockroachDB))`, and nothing else changes ([choosing a provider](docs/providers.md), [quarryprovider](quarryprovider/README.md)). A binary carries the drivers of the providers it passes, and no other. The SQL a request compiles to is the provider's dialect's (`quarryplan.List(devices.Table(), req, scope)` returns it without running it; `quarryplan`'s `ExampleList`). See the [complete HTTP server](examples/server/README.md): one declaration of its resources, an authenticated tenant scope, and the list, facet and patch handlers, on whichever provider its settings name.

## Choose the feature

Each table names the entry points for a need and the guide that covers it; the [code map](#api-and-code-map) says where each lives.

### Open the database and declare resources

| Need | Entry point | Guide |
|---|---|---|
| Open the database the configuration names | `quarrysql.Open` / `quarrypgx.Open` / `quarrycrdb.Open` from the provider's `Config`; `quarryprovider.Open` with `quarrysql.Choice` / `quarrypgx.Choice` / `quarrycrdb.Choice` to open the one the configuration names among those the binary links; or `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` on a handle the application opened | [Choosing a provider](docs/providers.md), [Providers](quarryprovider/README.md), [PostgreSQL](docs/integrations.md#postgresql), [CockroachDB](docs/integrations.md#cockroachdb), [SQLite](docs/integrations.md#sqlite) |
| Declare a resource without a database, and how its rows are written: who writes each field, created rows' keys, lifecycle columns, defaults, unique constraints, row bounds, served verbs; read back the column of each role | `Define`, `MustDefine`, `Definition.Bind` with its `BindOption`s (`WithKeyGenerator`, `WithDefaultFunc`, `WithClock`), `Definition.Declaration` with its `Declaration.Schema`, `Declaration.UpdatedAtColumnName` and the other role columns; the `patch`, `create`, `server` and `required` tag words; `ClientKeys`, `GeneratedKeys`, `DatabaseKeys`, `CreatedAt`, `UpdatedAt`, `Version`, `Default`, `GeneratedDefault`, `DatabaseDefault`, `Unique`, `WriteLimits`, `Operations` | [Definitions and writes](docs/schema-configuration.md#definitions-and-writes) |
| Declare a row type's fields in code, for a type the application does not own or to have the compiler check the fields | `quarry.Fields` with a row and `quarryfield.Of` for each field | [Declaring fields in code](docs/schema-configuration.md#declaring-fields-in-code) |
| Relate resources declared in different packages, and read their relations with no database | `NewModel`, `MustModel`, `Related`, `Model.Schema`, `Model.FilterSchema`, `Model.Bind` with `For`, `Of`, `exchange.RegisterResources` | [Declare relations](docs/relations.md#declare-relations) |

### Read

| Need | Entry point | Guide |
|---|---|---|
| Serve a list endpoint: parse, scope, read the page | `New[T](provider, …)`, `ParseList` (or `ParseListInput` off HTTP), `List` | [List queries](docs/queries.md#lists-and-keyset-pagination) |
| Serve an item endpoint: read a row, or several, by key in a list's scope, with its includes and expansions | `ParseGet` (or `ParseGetInput` off HTTP), `ParseKey`, `Get`, `GetPartial`, `GetMany`, `Row`, `quarryplan.Get` (`quarryplan.GetPlan`) | [Gets](docs/queries.md#gets) |
| Read only the columns a request's `fields` mask needs, and answer the masked items | `ListPartial`, `Partial`; the list route reads a masked list this way | [Field mask](docs/queries.md#field-mask) |
| Count the rows a list would match, all of them or up to a bound, or tell whether a key's row exists, reading no row | `Count` (`RowCount`, `UpTo`, `ExactBelow`, `CountOption`), `quarryplan.Count`, `Exists` (`ExistsOption`), `quarryplan.Exists` | [Counts and existence](docs/queries.md#counts-and-existence) |
| Build a filter or a sort in Go whose fields the compiler checks against the resource's row | `quarry/client`'s handles (`client.NewField[Row, V]` and the rest), a `Cond[Row]` combined with `client.And`, `client.Or` and `client.Not`; `Resource.Query` lists by them | [Go client](docs/integrations.md#go-client) |
| Filter by related rows' attributes (has-many, belongs-to, many-to-many) | A `Model` (`Related`) with `HasMany`, `BelongsTo`, `ManyToMany`; `$some`, `$none`, `$every`, `$is`, `$is_not` | [Relations](docs/relations.md#declare-relations) |
| Match related IDs or return relation memberships | Relation tags, `filtersql.BuildIncludeQuery` | [Pair tables](docs/pair-tables.md) |
| Filter, sort and facet typed members of JSON documents | `paths` / `storage` tags, struct member tags, `Resource.WithPaths` (per request: custom fields) | [JSON paths](docs/queries.md#json-paths) |
| Filter JSON arrays by their elements, every predicate on one element | `elements` tag or a slice-of-struct document; `$some`, `$none`, `$every` | [Array elements](docs/queries.md#array-elements) |
| Serve a list too large for a URL | `ParseListBody`, `ParseListRequest` (`QUERY {collection}` and `POST {collection}/query`), `WithMaxListBodySize`, `ListParams.Body` in `quarry/client`, the clients' opt-in `MaxURLLength`, `maxURLLength` and the `QUERY` or `POST` past it | [HTTP contract](docs/http-errors.md#the-same-request-as-a-post-body) |
| Serve lists, facets and gets from a read replica, or a read-only pool of a SQLite file, and read what must follow a write on the writer | `quarrypgx.Reader` / `quarrycrdb.Reader` (`reader.dsn`), `quarrysql.Reader` (`reader_max_open_conns`); `quarry.Primary` | [Reader handles](docs/providers.md#reader-handles) |
| Parse an HTTP filter alone, including flat parameters | `Table.ParseRequestFilter` | [Queries](docs/queries.md) |
| Parse a stored/server-policy filter with a per-call cost budget | `Table.ParseFilterWithCost` | [Parser configuration](docs/schema-configuration.md#parser-and-generator-options) |

### Write

| Need | Entry point | Guide |
|---|---|---|
| Serve a create endpoint: one row or a batch, composed with its defaults, key, tenant, stamps and relation pairs, held to the scope's policy | `ParseCreateRequest` (`ParseCreate`, `ParseCreateBatch`), `ServerCreate`, `ServerCreateMap`, `Create` (`CreateResult`), `quarryplan.Create` | [Creates](docs/writes.md#creates) |
| Upsert: a create whose rows that conflict on the key or a declared unique constraint are written into the existing rows, each member they name whole, or left as they stand, each row's outcome reported, under the scope the create's other rows are | `OnConflict`, `KeyConflict`, `SkipExisting`, `MergeExisting` (`MergeMembers`, `Revive`), `CreateResult.Updated`, `Existing` and `Indexes`; `?on_conflict=&resolution=` on the create route | [Resolving conflicts](docs/writes.md#resolving-conflicts) |
| Serve an update endpoint: patch rows scoped to tenant, live rows and policy | `ParsePatchRequest`, `ParseMergePatch` / `ParsePatch`, `Update` (`UpdateResult`) | [Resource updates](docs/patches.md#resource-updates) |
| Write a row whole from a `PUT` body | `ParseReplaceRequest`, `Resource.Replace`, `ServerReplace`, `ServerReplaceMap`, `quarryplan.Replace` (`quarryplan.ReplacePlan`) | [Replaces](docs/writes.md#replaces) |
| Delete rows by key or filter, soft or hard, with their pairs and what a has-many does to its related rows; bring soft-deleted rows back | `Resource.Delete`, `Hard`, `RequireAll`, `OnDelete`, `Resource.Restore`, `quarryplan.Delete`, `quarryplan.Restore` | [Deletes](docs/writes.md#deletes), [Restores](docs/writes.md#restores) |
| Hold the rows a belongs-to names to exist, in the writer's tenant, on every provider, or declare one no foreign key holds | `BelongsTo`, `Unenforced`, `quarryerr.ConstraintError` | [References](docs/writes.md#references) |
| Write, stamp and count only the rows a patch changes, and tell unchanged from not found | `SkipUnchanged`, `UpdateResult.Changed` / `Unchanged` | [Skipping unchanged rows](docs/patches.md#skipping-unchanged-rows) |
| Validate the rows an update would leave, under their locks and before anything is written, and report every constraint a patch breaks and every member it would leave a typed document without | `Judge` (`JudgedRow`), `WithPatchFindings`, `ParsedPatch.Findings` | [Judging rows](docs/patches.md#judging-rows), [keeping broken constraints](docs/patches.md#keeping-broken-constraints) |
| Apply distinct column patches with per-key revision/policy fences in one transaction | `UpdateBatch`, `RowUpdate`, `WriteLimits`, `WithLimits` | [Varied update batches](docs/operations.md#varied-native-update-batches) |
| Merge fields or replace a JSON document | `ParseMergePatch`, `ParsePatch`, `patch.BuildPatchSQL` | [Patches](docs/patches.md) |
| Build a patch in code instead of a JSON body | `MergePatchMap`, `ServerMergePatchMap`, `ValidateOperations`, `ValidateServerOperations` | [Patches](docs/patches.md) |
| Apply a patch to an existing Go value | `ApplyValidatedPatch`, `ApplyPatch` | [Typed documents](docs/patches.md#typed-document-behavior) |
| Apply a patch to rows a store holds itself, deciding and refusing what the SQL update does | `patch.ComposePatch`, `ComposedPatch.Apply`, `corevalue.StorageValue` | [Composed updates](docs/patches.md#composed-updates) |

### Transactions and concurrency

| Need | Entry point | Guide |
|---|---|---|
| Run quarry's statements in the application's transaction | `Provider.Begin`, `quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`, `Resource.In` | [Transactions](docs/integrations.md#transactions) |
| Read, decide and write without losing a concurrent writer's work | `Provider.Transact`, `ForUpdate`, `VersionColumn` | [Concurrency](docs/writes.md#concurrency) |
| Use sqlc's generated queries beside quarry on one database: sqlc for the queries the application fixes, quarry for the ones a client shapes, one transaction where a write needs both | `quarrypgx.Tx` / `quarrysql.Tx` on the transaction sqlc's `New(tx)` runs on, `Resource.In`, commit through quarry's `Tx` | [sqlc](docs/sqlc.md), [sqlc example](examples/sqlc/README.md) |

### Serve over HTTP

| Need | Entry point | Guide |
|---|---|---|
| Serve a resource over HTTP: every verb it declares, entity-tags and conditional writes, `Prefer`, encodings beside JSON | `exchange.Routes` (`WithTagger` with `rowtag.Version` or `rowtag.Digest`, `RequirePreconditions`, `WithViews`, `WithPatchOptions`, `WithUpdateOptions`, `WithListOptions`), `quarryhttp.New`, `Binding.Mount`, `WithCodec`, `WithJSONEncoder` | [HTTP contract](docs/http-errors.md), [exchange](exchange/README.md), [quarryhttp](quarryhttp/README.md) |
| Answer a request error | `exchange.Problem` (`exchange.Coded`, `exchange.Status`), sent with `quarryhttp`'s `Send` | [HTTP and errors](docs/http-errors.md) |
| Advertise capabilities to a UI/client | `exchange.NewSchemaRegistry`, `exchange.RegisterResource`, `exchange.SchemaRoutes`; each document's `revision` and `ETag` | [HTTP and errors](docs/http-errors.md) |
| Advertise a request's view (a tenant's custom fields) | `exchange.RegisterResourceViews(registry, res, view)`, `SchemaForContext`, `exchange.WithViews(view)`: the resource's routes parse each request in its view, and the schema routes serve the document of the view `view` picks for the request, encoded once per resource or view (`EncodedSchemaForContext`) | [Schema discovery](docs/schema-configuration.md#schema-discovery) |
| Describe the routes as an OpenAPI 3.1 document, for client generators, gateways and validators | `quarryopenapi.Build` (`Resource`, `Schemas`, `Refusals`), `quarryopenapi.Handler` | [quarryopenapi](quarryopenapi/README.md), [example](examples/server/README.md#openapi) |
| Hold a binding for another router, or another encoding, to the contract | `exchangetest.Check`, `Record`, `Router`, `Handler`, `HexJSON` | [exchangetest](exchange/exchangetest/README.md) |

### Run the SQL yourself

| Need | Entry point | Guide |
|---|---|---|
| Compile a request into the SQL its provider would run, without running it, to run it in a transaction of the application's own beside its own statements | `quarryplan.List`, `quarryplan.Get`, `quarryplan.Create`, `quarryplan.Update` and the other verbs, each a plan of `quarryplan.Statement`s (`SQL`, `Args`) composed as the resource's own method composes them | [quarryplan](quarryplan/README.md), [Integrations](docs/integrations.md#row-contract) |
| Read rows of the application's own statement through the row contract | `quarryplan.QueryStatement`, `quarryplan.Columns`, `quarryplan.NewRowScanner`, `quarryplan.NewKeyScanner` (a write plan's `Lock` rows, the keys alone) | [Integrations](docs/integrations.md#row-contract), [locked targets](docs/patches.md#locked-targets) |
| Compose list fragments over a declared resource | `quarryplan.ListQuery`, then `Build` (the primary key joins every keyset), or `quarryplan.ListPlan.Fragment` | [List queries](docs/queries.md#lists-and-keyset-pagination) |
| Compile only a predicate for existing SQL | `filtersql.NewSQLBuilder` | [Query composition](docs/queries.md#configuration) |

### Errors and observability

| Need | Entry point | Guide |
|---|---|---|
| Tell a failure's cause and whose it is: the request's, a refusal of the store, a statement the database failed, a declaration the schema contradicts | `errors.Is` with this package's sentinels (`ErrNotFound`, `ErrConflict`, `ErrTenantRequired` and the rest); `errors.As` with `quarryerr.Error`, a request's, and the types of the failures that are not (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.UnsupportedError`) | [Server errors](docs/operations.md#server-errors), [error codes](docs/http-errors.md#error-codes) |
| Log, trace or time each statement a request runs, and describe a plan without its values | `quarrysql.Observer` / `quarrypgx.Observer` / `quarrycrdb.Observer` with an `observe.Observer`; `quarryplan.ListPlan.Describe` (a list's or a count's), `quarryplan.UpdatePlan.Describe`, `quarryplan.UpdateBatchPlan.Describe`, `quarryplan.DeletePlan.Describe` | [Observing stages](docs/operations.md#observing-stages) |

### Clients

| Need | Entry point | Guide |
|---|---|---|
| Call the API from TypeScript | `createClient` in `sdk/ts` | [Client integration](docs/integrations.md#typescript-client) |
| Call the API from Go: typed filters, sorts, list parameters, merge and JSON patches; the reads and writes of a row with their ETags; pages, answers, coded errors and schema documents decoded | `quarry/client`, a standard-library module of its own; `quarry/client/quarryclient` sends them over httpx | [Go client](docs/integrations.md#go-client) |
| Generate an SDK for a quarry-based API: types and a thin binding per operation over the shared runtime | `createClient` and `request` in `sdk/ts`; `quarry/client` and `quarryclient.NewClient` in `quarry/client/quarryclient` | [Generated TypeScript SDKs](sdk/ts/docs/generated-sdks.md), [generated Go SDKs](client/README.md#for-generated-sdks) |

Use this package when a resource API needs validated, user-controlled queries and writes. Keep hand-written SQL for workflows that require a different query model; the lower-level AST, schemas, and SQL fragments can be composed independently.

## Providers and boundaries

A resource runs on one provider: the database an application selects at startup, with one API on each. They are alternatives for different runtime requirements, never layered, nested or run side by side: nothing moves data between them ([choosing a provider](docs/providers.md): the requirement each serves and each one's capabilities).

| Provider | Opened by | Important differences |
|---|---|---|
| SQLite (`sqlite`) | The `quarrysql` module: `quarrysql.Open(ctx, quarrysql.Config)`, or `quarrysql.New(ctx, *sql.DB)` on modernc.org/sqlite with quarry's functions registered (`quarrysql.Register`) | In-process, a file or `:memory:`; JSON text and JSON functions; timestamps stored as canonical UTC text ([timestamps](docs/schema-configuration.md#timestamps)); substring search and `$ilike` folding as the other providers fold (`quarry_fold`: [string operators](docs/queries.md#type-capabilities)), no stemmed search; geo predicates on JSONB points through `quarrysql`'s functions, no native geometry storage; one writer at a time |
| PostgreSQL (`postgres`) | The `quarrypgx` module: `quarrypgx.Open(ctx, quarrypgx.Config)`, or `quarrypgx.New(ctx, *pgxpool.Pool)` | Native arrays/JSONB, stemmed full-text search (`quarry.SearchLanguage`), row locks; geo predicates require PostGIS; batches send a request's statements in one round trip |
| CockroachDB (`cockroachdb`) | The `quarrycrdb` module: `quarrycrdb.Open(ctx, quarrycrdb.Config)`, or `quarrycrdb.New(ctx, *pgxpool.Pool)` | PostgreSQL's SQL on a distributed cluster, rendered to answer as PostgreSQL does where CockroachDB differs, or refused (`float32` terms facets, native geo storage); `SERIALIZABLE` transactions, a write in a transaction of its own run again after a serialization failure, one in the application's returning `ErrSerialization` with the transaction aborted; geo predicates in exact SQL, no spatial extension; follower reads (`quarrycrdb.FollowerRead`) ([differences](quarrycrdb/README.md#differences-from-postgresql)) |
| Go values | `ApplyValidatedPatch` | Supports allowed nested paths, `test`, `copy`, and `move`; persist the result yourself |

String ordering uses PostgreSQL's `pg_c_utf8` collation (PostgreSQL 17+; `filtersql.CollationC` for 14–16), CockroachDB's byte order of a plain `STRING` and SQLite binary ordering, each the code-point order. A flat parameter naming no filterable field is refused (E2071) on every entry point unless the endpoint accepts it, and so is a facet, include, expand or `fields` name that names no field it can serve. Under a `fields` mask `ListPartial` selects only the columns the mask names and the ones the page needs (its key and sort columns), and its items carry the masked fields alone; `List` reads every column the resource reads, and the service drops the members the mask leaves out ([field mask](docs/queries.md#field-mask)). Documents filter whole or by declared typed members (`{"attrs.color": "red"}`, [JSON paths](docs/queries.md#json-paths)); related rows filter by their own attributes through declared relations (`{"commands": {"$some": {"status": "pending"}}}`, [Relations](docs/relations.md)). SQL patch compilation rejects unsupported operations rather than skipping them. [Backend details](docs/queries.md#type-capabilities) · [Patch limits](docs/patches.md)

## Configuration

- **Declaring and binding:** `Define` checks a resource without a database, `Definition.Bind` builds it on a provider, and `New` does both ([definitions and writes](docs/schema-configuration.md#definitions-and-writes)).
- **Options:** every option of the root package, by the call that takes it, with its default ([options reference](docs/reference/options.md)).
- **Struct tags:** what a field's tags declare ([struct tags](docs/schema-configuration.md#struct-tags)).
- **Parser limits:** the bounds every filter and patch is parsed under ([parser and generator options](docs/schema-configuration.md#parser-and-generator-options)).
- **Providers:** each provider's `Config` ([quarrysql](quarrysql/README.md#configuration), [quarrypgx](quarrypgx/README.md#configuration), [quarrycrdb](quarrycrdb/README.md#configuration)).
- **Reserved names:** columns beginning with `quarry__` ([reserved column names](docs/providers.md#reserved-column-names)).

## Documentation

| Guide | Covers |
|---|---|
| [Schema and configuration](docs/schema-configuration.md) | Tags, options, storage types, schema discovery |
| [Options](docs/reference/options.md) | Every option of the root package by the call that takes it: its default, its summary and its guide |
| [Queries](docs/queries.md) | Operators, SQL examples, sort/cursors, search, facets, geography |
| [Relations](docs/relations.md) | Relations between resources: filters on related rows, includes, expanded related rows, facets, membership writes, tenant scope |
| [Pair tables](docs/pair-tables.md) | The `relation` struct tag: pair tables compared by key, include queries, junction statements |
| [Writes](docs/writes.md) | Creates: reading a create body, how a row is composed, batches, relation pairs, conflicts, the scope's policy, `quarryplan.Create` |
| [Patches and JSON](docs/patches.md) | JSON Patch/Merge Patch, typed documents, policy, SQL limits |
| [HTTP and errors](docs/http-errors.md) | Request/response contract, schema routes, E-code catalog |
| [Choosing a provider](docs/providers.md) | The runtime requirement each provider serves, and how each runs what a request asks |
| [Capability matrix](docs/capabilities.md) | Each capability against each provider (filters by type, lists, gets, creates, replaces, deletes, restores, updates, scopes, transactions, application SQL and database-filled columns), every cell linking the corpus cases that execute it |
| [Integrations](docs/integrations.md) | Providers, transactions, the row contract, TypeScript, custom schemas |
| [Operations](docs/operations.md) | Security, concurrency, indexing, query costs, verification |
| [Mapping from PostgREST, django-filter, ent and sqlc](docs/grammar-mapping.md) | Each operator, list parameter, sort, paging, relation and patch form against its counterparts, the semantic differences and the gaps on both sides |
| [sqlc](docs/sqlc.md) | sqlc's generated queries beside quarry: who owns which query, one pool and one transaction, typing a resource, timestamps on each database, keeping the generated code current |

## Typed queries in Go

Generate field handles from your definitions with [quarrygen](quarrygen/README.md). A resource's Query builds immutable requests with those handles. Where combines conditions, OrderBy appends sort keys, Take sets the page size, After advances a cursor, and Offset skips rows of a resource that offers [offset paging](docs/queries.md#offset-paging). Request calls the resource's list parser on the client vocabulary's encoded values. Page executes the sealed request under the supplied scope. First returns a row, a found flag and an error. All yields rows and errors through a cursor iterator. Each iteration resolves relative filter operands once, and each page rechecks time-dependent scope policies. Count counts the full matching population with an exact total and a zero-row page, and returns a `RowCount` whose `AtLeast` reports a count the resource's `TotalsUpTo` stopped at. First, Count and Facet validate any supplied page size and cursor before narrowing or counting the query. Typed reads accept list options, including Primary for read-after-write consistency and OneSnapshot for a consistent page with its related rows. A walk opens a snapshot per page when requested.

Include and Expand take generated relation handles. Facet takes a facetable handle and returns typed buckets in the provider's order. Into takes a projection struct type and selects the columns for its JSON members through the resource's field mask. Matching uses a nonempty query filter as a write target. It refuses a cursor, offset or page size, since filter writes affect the full scoped population. The resource's write limits still apply. Typed reads and their totals follow the resource's tenant declaration, including Global and ErrTenantUnbound. Merge encodes the generated Patch value for the destination's merge-patch parser.

## API and code map

| Package / file | Responsibility |
|---|---|
| [`definition.go`](definition.go) | `Definition[T]`, `Define`, `MustDefine`, `Bind`, and `Declaration`, everything a definition declares that names no row type, which `Definition.Declaration` returns: `Table`, `RowType`, `StructFields`, `Schema`, `FilterSchema`, the role columns it names (`TenantColumnName`, `DeletedColumnName`, `CreatedAtColumnName`, `UpdatedAtColumnName`, `VersionColumnName`, [role columns](docs/schema-configuration.md#role-columns)); `AnyDefinition` (a definition of any row type, read through its `Declaration`: a relation's target, a model's member): a resource's declaration apart from any provider and any dependency, checked without a database and immutable; each `Bind` builds a resource with schemas and dependencies of its own on a provider and runs the checks the provider decides. What `Bind` takes beside a definition: `BindOption` and `WithKeyGenerator`, `WithDefaultFunc` (a `DefaultFunc`) and `WithClock`; `WriteTime`, the instant a write's `DefaultFunc` and `KeyGenerator` calls read from their context; `Option`, `New`'s option, a `ResourceOption` or a `BindOption`. `Define` hands the engine `T` as a `reflect.Type`, which the schemas and the patch applier are built from, and the two functions that need `T` itself: the partial row, and the one that makes a `*Resource[T]` from an engine core |
| [`resource.go`](resource.go) | `Resource[T]`, a resource typed by its row, and `Table`, everything about it that names no row type: `Table` holds the engine's handle and declares the methods that need no `T`, and `Resource.Table` returns it. Go compiles a generic type's whole method set, promoted methods included, once for each type argument, so `Resource[T]` does not embed `Table`: each row type compiles `Resource[T]`'s typed methods alone, and `Table`'s methods and the engine compile once (`TestStencilsPerRowType` bounds the count) — `New[T]` (`Define` with its `ResourceOption`s, then `Bind` with its `BindOption`s), `MustNew`; on `Table`, schema access (`FilterSchema`, `PatchSchema`, `ServerPatchSchema`, `SortSchema`, `SearchSchema`: deep copies), identity (`Name`, `PrimaryKeyColumns`, `Key`, a row's key), the role columns, `Provider`, and `Operations`, the verbs the resource serves a client; on `Resource[T]`, `In` (a view in a transaction, joined by the provider's database), `WithPaths` (a request's view with declared JSON paths), `IsViewOf` (whether a resource is another or a view of it) |
| [`options.go`](options.go) | `ResourceOption` and the resource options: `Fields`, `PrimaryKey`, `UnverifiedKey`, `TenantColumn`, `Global`, `DeletedColumn`, `PageSize`, `EstimateThreshold` (`DefaultEstimateThreshold`), `EstimatedTotalsOnly`, `TotalsUpTo`, `OffsetPaging` (`DefaultMaxOffset`), `MaxGroups`, `MaxAggregates`, `MaxExpandRows` (`DefaultMaxExpandRows`), `ExpandDepth` (`DefaultExpandDepth`), `ReadColumns`, `QueryOnlyColumns`, `ColumnType`, `ParserOptions`, `AcceptParams`, `SearchSubstring`, `SearchLanguage`, `Schemas`, `CustomizeSchemas`; the write declaration: `CreatedAt`, `UpdatedAt`, `VersionColumn`; `Tenancy`, `TenancyTenant`, `TenancyGlobal`, `TenancyNone` (whose rows a resource holds, as the document names it); `KeySource` (`KeySourceClient` … `KeySourceDatabase`), `KeyGenerator`, `ClientKeys`, `GeneratedKeys`, `ClientOrGeneratedKeys`, `DatabaseKeys`; `Default`, `GeneratedDefault`, `DefaultOption`, `DefaultOn`, `DatabaseDefault`; `Unique`, `LiveUnique`; `Limits`, `DefaultMaxRows`, `DefaultMaxPairs`, `WriteLimits`; `Operations`; computed columns: `ReadExpr`, `ColumnExpr`, `SQL`; `DefaultExpandLimit` |
| [`relation.go`](relation.go) | `Relation`, `RelationOption`, `HasMany`, `BelongsTo`, `ManyToMany` (`KeyColumns`: one column or a key of several), `Junction` / `Through`, `Indexed`, `Includable`, `Expandable`, `ExpandLimit`, `Facetable`, `Writable`, `PolicyScoped`, `References`, `OnDelete` with `DeleteRule` (`Restrict`, `Cascade`, `SetNull`, `Orphan`), `Unenforced`, `Describe` |
| [`model.go`](model.go) | `Model`, `NewModel`, `MustModel`, `Related` (a `ModelRelation`): relations declared over definitions with no provider, checked as declared, each member's document and filter schema with its relations (`Model.Schema`, `Model.FilterSchema`, `Declarations`); `Model.Bind` with `ModelBindOption`s (every member's `BindOption`s, and `For` a member's own), which binds every member on one provider into complete `Resources`; `Of`, a member's `*Resource[T]` |
| [`scope.go`](scope.go) | `Scope`, the rows a request reaches (its `Tenant`, `Governance`, `Policy`, `Related` policies and `IncludeDeleted`), a struct whose fields the engine's own `Scope` repeats, which it converts to; `Key` (a row's key: a value per key column, `core.Key`); `Operation` and the eight operations a resource serves a client (`OperationList` … `OperationRestore`, `observe`'s), which `Operations` takes |
| [`parse.go`](parse.go) | A request parsed into the sealed values a resource runs, by `Table`'s parsers. Lists: `ListInput`, `ParseListInput`, `ListRequest` (sealed: read through methods, `WithFilter`), `ParseList`, `ListParseOption` (`PageBounds`: an endpoint's page sizes); the filter and sort entry points (`ParseFilter`, `ParseFilterWithCost`, `ParseRequestFilter`, `ParseFilterMap`, `ParseSort`); `ParseFacets`, a facets request, refusing the parameters that shape a page. Bodies, bounded before they are read: `ParseListBody`, a list request as one JSON document, `ParseListRequest` for QUERY and POST, and the `ParseListPost` compatibility wrapper; `Accepts`. Gets: `GetInput`, `ParseGetInput`, `GetRequest` (sealed: a list request of one row's mask, includes and expansions), `ParseGet`. Writes: `CreateRequest` (sealed: a resource's own; `Members`, what its create writes, as JSON), `ParseCreate`, `ParseCreateBatch`, `ParseCreateRequest`, `ServerCreateMap`; `ReplaceRequest` (`Members`), `ParseReplace`, `ParseReplaceRequest`, `ServerReplaceMap`. Keys: `ParseKey`, a key read from its columns' texts, and `KeyTexts`, a key's column texts, an item path's segments |
| [`patch.go`](patch.go) | Patches, parsed by `Table`: `ParsePatchRequest`, a patch request's body, bounded before it is read, in the grammar its media type names (`MediaTypeMergePatch`, `MediaTypeJSONPatch`, `application/json`); the patch entry points (`Merge`, `ParsePatch`, `ParseMergePatch`, `ParseServerMergePatch`, `MergePatchMap`, `ServerMergePatchMap`, `ValidateOperations`, `ValidateServerOperations`, `PatchOption`, `WithPatchConstraints`, `WithPatchValidators`, `WithPatchFindings`) and `Resource[T]`'s typed patch application (`ApplyPatch`, `ApplyValidatedPatch`) through `patch.Applier` |
| [`query.go`](query.go) | `Query`, held as the `*Query[T]` `Resource.Query` and each refining method return, a copy that leaves the query it was called on as it was; `Where`, `OrderBy`, `Take`, `After`, `Request`, `Page`, `First`, `All`, `Count` and `Matching`; the expression a query holds names no `T`, so what refines, parses and runs it compiles once; `Facet` and its `Bucket`, `Include` and `Expand`; `Into` and the masked `Projection` page |
| [`read.go`](read.go) | What a resource reads on its provider: `List` (with `ListOption`; `ExactBelow`, a `TotalOption` a count takes too; `OneSnapshot`, a `ReadOption` a get, a count and an existence check take too, reads every part of the list from one snapshot; `Primary`, another, reads on the provider's writer rather than its reader), `ListPartial` (the list under its field mask, reading the mask's columns and the page's own), `Table.Facets` (with a list's `ListOption`s, reading where the list would); `Get`, `GetPartial` and `GetMany` (with `GetOption`: `ForUpdate`, which locks the rows a get reads, and `IncludeKeys`, which reads a relation's related keys beside the row, one clients may not include among them), `Row`, `GetResult`; `Table.Count` (with `CountOption`; `UpTo`), `RowCount`, `Table.Exists` (with `ExistsOption`); `ExpandedRows` and `ExpandedRowsOf` (a page's or a get's expanded rows); `Partial[T]`, a `ListPartial` page's item: the row as its selected columns hold it and the fields its mask names (`Has`, `Fields`), encoded as those fields' members alone |
| [`write.go`](write.go) | What a resource writes: `Create`, `CreateResult`, `ServerCreate`; `Replace`, `ServerReplace`; `Update`, `UpdateBatch`, `UpdateResult`, `RowUpdate`, `Target` (`ByID`, `ByIDs` for a one-column key, `ByKey`, `ByKeys` for keys of any length, `ByFilter`); `Delete`, `Restore`, `DeleteResult`, `Hard`, `RequireAll`; `Judge` and `JudgedRow`, the functions an update holds its target rows to; a create's conflicts: `OnConflict`, `KeyConflict`, `ConflictResolution` (`SkipExisting`, `MergeExisting` and its `MergeOption`s, `MergeMembers` and `Revive`), `CreateIndexes`; the per-verb option interfaces (`CreateOption`, `UpdateOption`, `DeleteOption`, `WriteOption`) and the options: `Stamp`, `StampSQL`, `WithLimits`, `Increment`, `SkipUnchanged` |
| [`provider.go`](provider.go) | `Provider` (the database a resource runs on: `Name`, `Begin`, `Transact`, which runs a function in a transaction of its own and runs it again after a serialization failure under the provider's retry policy, `Provider.Check` ([the catalog check](docs/operations.md#the-catalog-check)), and the operations it supports, refused otherwise with `ErrUnsupported`), `Tx` (`Commit`, `Rollback`). Only quarry's provider packages open one: they call the engine's `NewProvider` and `NewTx` with the internal `sqlexec` types and convert the result. The SQL providers' default bounds (`core.DefaultSettleTimeout`, `core.DefaultCatalogTimeout`) are `core`'s |
| [`errors.go`](errors.go) | every sentinel a caller branches on — `ErrNoSuchKey` (a key text no key column can hold, the request's), `ErrTenantRequired`, `ErrTenantInvalid`, `ErrTenantUnbound` (a tenant on a resource that declares no tenancy, coded 500 E2122), `ErrTenancyUndeclared` (a resource that declares no tenancy, bound on a provider that requires tenancy), `ErrNoTarget`, `ErrKeyInvalid` (a target key of another length than the key, or one a key column cannot hold, the server's), `ErrKeyUnverified` (a write of a resource declared `UnverifiedKey`), `ErrKeyRepeated` (a get of a key more than one row has), `ErrNotFound` (a get's key the scope reaches no row for, the request's), `ErrForeign` (a request value another resource parsed, or one built by hand), `ErrUnjudged` (patch's: a patch with findings given to a write without `Judge`), `ErrWriteScope` (a write's scope that reaches past the rows it writes: `Governance`, or `IncludeDeleted` on a create, an update or a soft delete), `ErrUpdateBatchTargets`, `ErrTooManyRows` (a multi-row write that reaches more rows than its `Limits.MaxRows`), `ErrConflictTarget` (an `OnConflict` target that names neither the key nor a declared `Unique`), `ErrCommitUnknown` (the one update error after which its writes may have been applied; a one-snapshot list's, which wrote nothing, may be run again), `ErrSerialization` (a transaction the database aborted for a concurrent one, which may be run again whole), `ErrNoTransaction` (a get with `ForUpdate` outside a transaction), `ErrProviderMismatch`, `ErrBindOptionMissing` and `ErrBindOptionUndeclared` (a `Bind` not given a dependency its definition needs, or given one it does not declare), `ErrUnsupported` (quarryerr's: an operation the provider does not support, under a `*quarryerr.UnsupportedError` naming the provider and the operation), `ErrSnapshotIsolation` (a one-snapshot list in a transaction that takes a snapshot per statement), `ErrTableNotFound` (a table the database's catalog lacks), `ErrColumnNotFound` (a column a resource's statements name that its table lacks), `ErrConflict` (quarryerr's: a write a unique constraint or the key refused, under a `*quarryerr.ConstraintError`); `ErrCatalogUnchecked` (core's), a SQL builder called on CockroachDB before `Provider.Check` has read the resource's tables; each is the engine's value, so `errors.Is` matches what the engine returns, and `ErrCommitUnknown`, `ErrSerialization` and `ErrSnapshotIsolation` are `internal/backend`'s, where the transports raise them. The error types these come under (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.CatalogPanicError`, `quarryerr.UnsupportedError`, `quarryerr.BodyReadError`) and the error catalog (`quarryerr.Code`, `quarryerr.Error`, `quarryerr.Codes`) are `core`'s |
| [`cmd/quarrygen/main.go`](cmd/quarrygen/main.go) | Generate query handles from served schema documents |
| [`quarryplan`](quarryplan/README.md) | A resource's requests compiled into the statements its provider would run, without running them, for an application that runs them itself: `List`, `Count`, `Facets`, `Get`, `Exists`, `Create`, `Replace`, `Update`, `UpdateBatch`, `Delete` and `Restore`, each over a `Resource`; their plans (`ListPlan`, `GetPlan`, `CreatePlan`, `ReplacePlan`, `UpdatePlan`, `UpdateBatchPlan`, `DeletePlan`), each with `Describe`; `Page`, `PagePointers`, `IncludeQueries` and `ListQuery`; the row scanners (`RowScanner`, `KeyScanner`, `ScanJSON`), the columns a statement selects (`Columns`, `ColumnNames`, `ColumnSQLType`) and `QueryStatement` |
| [`exchange`](exchange/README.md) | quarry's HTTP contract with no HTTP stack: `Routes`, a resource's route table, one route per verb it declares; `SchemaRoutes`, the discovery routes, and the `SchemaRegistry` they serve (`RegisterResource`, `RegisterResources`, `RegisterResourceViews`); `Found` and `Problem`, the answers to a read and an error for a route of the application's own, `Coded`, an error as the coded error a client is answered with, a parse error as it is and each store refusal as its code, `Status`, entity-tags and conditional writes (`Tagger`, `Tag`, `Conditional`), `Prefer`, `ParseQuery`, views (`WithViews`) |
| [`exchange/rowtag`](exchange/rowtag/README.md) | `Version` and `Digest`: the taggers that name a row's state for `ETag` and conditional writes |
| [`exchange/exchangetest`](exchange/exchangetest/README.md) | `Record`, `Check`, `Router`, `Handler`, `HexJSON`: recorded exchanges replayed through any binding, in any encoding |
| [`quarryhttp`](quarryhttp/README.md) | quarry's `net/http` binding: `New`, `Mount` and `Handler`, exchange's routes on a `ServeMux`; `Read` and `Send`, one request and its answer for a handler of the application's own; `Fail`, the answer to an error no route answers, a failure no request is to blame for among them; `WithCodec`, encodings beside JSON; `WithJSONEncoder`, what writes JSON; `WithErrorHandler` and `WithReporter` |
| [`quarryopenapi`](quarryopenapi/README.md) | `Build`, `Handler`: the routes `exchange` builds as an OpenAPI 3.1 document, read from the route tables and the registry's schema documents, with the application's own refusals; served with its `ETag` |
| [`quarryprovider`](quarryprovider/README.md) | `Open`, `Choice`, `Database`: the one provider the application's configuration names, opened among the choices `main` passes; it imports no provider, so a binary carries only the drivers of the providers it links |
| [`quarrypgx`](quarrypgx/README.md) | A module of its own (`github.com/ashtonian/quarry/quarrypgx`), released with quarry at one version: `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `Collation`, `ContainmentMaxValues`, `SettleTimeout`, `Retries`, `DefaultMaxAttempts`, `Observer`: the PostgreSQL provider on a pgx pool, which sends a request's statements in pgx batches, and runs a transaction PostgreSQL aborts once unless given a `core.RetryPolicy` |
| [`quarrycrdb`](quarrycrdb/README.md) | A module of its own (`github.com/ashtonian/quarry/quarrycrdb`), released with quarry at one version: `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `FollowerRead`, `ContainmentMaxValues`, `SettleTimeout`, `Retries`, `DefaultMaxAttempts`, `Observer`: the CockroachDB provider on a pgx pool, which runs a write or a one-snapshot list in a transaction of its own again after a serialization failure, and the list after a `COMMIT` whose outcome is unknown too |
| [`quarrysql`](quarrysql/README.md) | A module of its own (`github.com/ashtonian/quarry/quarrysql`), released with quarry at one version: `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `SettleTimeout`, `Observer`, `MinSQLiteVersion`, `CheckVersion`, `Register`, `RegisterOn`, `Functions`: the SQLite provider on a `database/sql` database, and the SQL functions plans compare decimals, bound an int or float path's number members and decide geo predicates through, registered with `modernc.org/sqlite` |
| [`core`](core/README.md) | The type model and its configuration: field and SQL types, schema generation, the field walk every schema shares (embedded structs promoted as encoding/json promotes them; a field promoted through an unexported embedded pointer is neither scanned nor patched: [fields and embedding](docs/schema-configuration.md#fields-and-embedding)), the parser limits, pointers, the transaction retry policy (`RetryPolicy`) and the providers' default bounds (`DefaultRetryBackoff`, `DefaultRetryBackoffMax`, `DefaultSettleTimeout`, `DefaultCatalogTimeout`) |
| [`core/corevalue`](core/corevalue/README.md) | The rules every backend agrees on for a column's value: `NormalizeScalar` and `NormalizeKey` (a request value's canonical form), `CanonicalText` and `KeyText`, `CompareCanonical` (the one order), `Scalar` (a key type's value unboxed), `StoredValue` and `StorageValue` (a Go value as the database holds and stores it), `FormatTimestamp`, `CheckText`; it imports `core` and `rowtype`, and neither imports it |
| [`quarryfield`](quarryfield/README.md) | `Of`, which declares one field of a row in code, and the options that say what each struct tag does (`Filter`, `Patch`, `MaxLen`, `Paths`, `Relation` with a `Junction`, …) |
| [`rowtype`](rowtype/README.md) | The types a row field is declared with for SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns: `Date`, `LocalTime`, `Interval`, `Inet`, `CIDR`, `MACAddr` and their parsers, each with one canonical text in JSON, text, SQL parameters and cursors; it imports no other quarry package |
| [`quarryerr`](quarryerr/README.md) | The errors quarry returns and the codes it names them by: the catalog (`Code`, `Codes`), a refused request's `Error` and `NewError`, a write's constraint violation (`ConstraintError`, `ErrConflict`) and the failures that are no request error (`StatementError`, `DeclarationError`, `EnumMismatchError`, `CatalogPanicError`, `UnsupportedError`, `BodyReadError`); it imports nothing of the type model |
| [`observe`](observe/README.md) | What a provider reports of each stage it runs: `Observer`, `Stage`, `StageDescription`, `StageEnd`, `Operation` and its constants, `StageName` and its constants, `ErrStageNotRun`, `ErrStagePanicked`; it imports no other quarry package |
| [`filter`](filter/README.md) | The query grammar: filter AST, sorts, cursors and pages, facets, search, relation predicates, policy constraints; `filter.SetInclude` owns the page projection |
| [`filter/filtersql`](filter/filtersql/README.md) | The SQL builders: dialects, list plans, facet, include and expansion queries |
| [`filter/filtermem`](filter/filtermem/README.md) | The reference evaluator (`filtermem.Evaluate`) for rows held in memory, with the document reader (`filtermem.Document`) |
| [`patch`](patch/README.md) | Patch validation, SET clauses, relation statements, patch policy |
| [`client`](client/README.md) | A module of its own (`github.com/ashtonian/quarry/client`), standard library only: Go request builders (typed catalog fields, filters, sorts, list parameters, merge and JSON patches) and the answers' types (pages, patch answers, coded errors, the schema document), held to the filter and patch corpora and the recorded wire |
| [`client/quarryclient`](client/quarryclient/README.md) | A module of its own (`github.com/ashtonian/quarry/client/quarryclient`) over `quarry/client` at its own version and the released `httpx`: the Go resource client that sends those requests and decodes their answers (lists with a POST fallback, page walks, facets, patches, schemas, coded errors, the application's own routes through `Do`), held to the recorded wire and the example server |
| [`sdk/ts`](sdk/ts/README.md) | TypeScript builders, HTTP client, schema validation |
| [`examples/server`](examples/server/README.md) | A runnable, tenant-scoped product API serving every route the SDK calls, on SQLite, PostgreSQL or CockroachDB as its settings name, with a walkthrough its tests run on each and Prometheus metrics of its stages and pools; a module of its own, run against this working tree |
| [`examples/sqlc`](examples/sqlc/README.md) | quarry and sqlc in one application: a tenant's devices quarry serves, and an audit trail sqlc's generated queries write in the same transaction and report on, on SQLite and PostgreSQL; a module of its own, run against this working tree |
| [`filter/filtertest`](filter/filtertest/README.md) | The conformance fixture every filter backend runs: operators, paths, sets, memberships, policies |
| [`internal/`](internal/README.md) | quarry's implementation, which no code outside the module imports: the engine the root package forwards to, the SQL planner, writer and executor, the providers' shared transport and the test corpora. [Its code map](internal/README.md#code-map) lists each package, and [the engine's](internal/README.md#engine-code-map) each file |
| [`tools/ci_api_surface.go`](tools/ci_api_surface.go) | A program of its own, part of no package, that `make api-check` runs: the types of internal packages that a module's importable packages export, which the check holds to the module's last release with the packages themselves ([Compatibility](CONTRIBUTING.md#compatibility)) |

Patch parsers collect independent invalid values in order. Each declared enum/bounds failure carries `*patch.ConstraintError` with `Constraint` and `Limit`; `errors.As` still finds the first `*quarryerr.Error`. See [the complete patch error contract](docs/patches.md#validation).

`quarryerr.Codes() []quarryerr.Code` exposes the application-independent error catalog, sorted, as [the error table](docs/http-errors.md#error-codes) lists it (E2067 is a malformed list parameter, E2078 an unregistered resource answered 404, E2120 a schema document that could not be encoded, E2121 a view function that failed). `*quarryerr.Error` carries the string code, path/index context, cause and HTTP status. A `Code` is an `errors.Is` target; Consumers map catalog metadata into their own error conventions. [Error handling and complete catalog](docs/http-errors.md#error-codes)

## Operations

quarry is a library: it writes no logs or metrics, and the one goroutine it starts is the catalog check's read, one per read and bounded by the catalog timeout, which runs apart from the request that started it so that it answers every request waiting on it ([the catalog check](docs/operations.md#the-catalog-check)). A provider opened with an observer (`quarrysql.Observer`, `quarrypgx.Observer`, `quarrycrdb.Observer`) reports each statement it runs, and each that begins or settles a transaction, as a stage, under its operation, its name and its relation (closed sets of constants, and the schema's relation fields), whose `Statement()` is the name a failure of it carries, with its parameters' types and never their values, the rows it read or changed and its error ([observing stages](docs/operations.md#observing-stages)). A provider runs on the database handle the application or the provider's `Open` opened, under the request's context, so deadlines, pool limits and tracing are the application's ([quarrysql operations](quarrysql/README.md#operations), [quarrypgx operations](quarrypgx/README.md#operations), [quarrycrdb operations](quarrycrdb/README.md#operations), [quarryprovider operations](quarryprovider/README.md#operations)). Its errors say whose fault a failure is:

- A `*quarryerr.Error` is the request's, and so are the store's refusals `exchange.Coded` codes (E2093, E2098–E2101): answer its code's status (`exchange.Status`) with its body ([error catalog](docs/http-errors.md#error-codes)); `exchange.Problem` does, and every route of `exchange.Routes` answers through it. `ErrTenantUnbound` is coded too, as the server's failure: 500 E2122 with the catalog message alone, which `exchange.Problem` answers while returning the error beside the answer for the binding's reporter.
- A sentinel error is the server's: `ErrTenantRequired` (a tenant-scoped resource's plan built without `Scope.Tenant`), `ErrTenantUnbound` (a `Scope.Tenant` on a resource that declares neither `TenantColumn` nor `Global`), `ErrTenancyUndeclared` (a resource that declares neither, bound on a provider opened with `RequireTenancy`), `ErrTenantInvalid` (a `Scope.Tenant` the tenant column cannot hold), `ErrNoTarget` and `ErrKeyInvalid` (an update, a delete or a restore whose target names no key and no filter, or a key the key column cannot hold), `ErrKeyUnverified` (a write of a resource declared `UnverifiedKey`), `ErrKeyRepeated` (a get of a key more than one row has, where nothing holds the key unique), `ErrWriteScope` (an update or a create built with `Governance` or `IncludeDeleted`), `ErrForeign` (a request another resource parsed), `ErrUnjudged` (a patch parsed with `WithPatchFindings` that breaks constraints, given to a write without `Judge`), `ErrUpdateBatchTargets` (a batch whose locked rows did not match every key), `ErrCommitUnknown` (a `COMMIT` whose outcome is unknown: an update's may have been applied, so read before retrying; a one-snapshot list's wrote nothing, so the list may be run again as it is), `ErrSerialization` (a transaction the database aborted to keep transactions serializable: nothing was kept, and the whole transaction may be run again), `ErrProviderMismatch` (a transaction or relation target of another provider), `exchange.ErrRegistered` (a schema name registered twice), `ErrUnsupported` (an operation the provider, or the resource's declaration, does not support: a `*quarryerr.UnsupportedError` names the provider and the operation where the provider is what refuses it), `ErrSnapshotIsolation` (a list that asks for one snapshot, `OneSnapshot`, in a transaction at `READ COMMITTED`), `ErrNoTransaction` (a locking get, `ForUpdate`, outside a transaction), and those of [filter](filter/README.md#operations) and [patch](patch/README.md#operations). Match them with `errors.Is`; none is the client's to fix, so a server answers them as its own failures: `exchange.Failure`, which a `quarryhttp` binding answers every error no route answers by, reads `ErrCommitUnknown` as 500 E2129, `ErrSerialization` as 503 E2128 with `Retry-After`, and the rest as 500 E2130, each with its catalog message alone ([failures](docs/http-errors.md#failures)). Two sentinels are the request's, and each answers 404: `ErrNoSuchKey`, an item route's text that no key column can hold, which `ParseKey` read, so no row has that key; and `ErrNotFound`, a get whose scope reaches no row with the key, which it does not tell from a key no row has.
- A `*quarryerr.StatementError` is a statement the database failed, or whose rows did not scan: `Table` and `Statement` (`page`, `count`, `facets`, `include <field>`, `expand <field>`, `query`, `current`, `conflict`, `lock`, `owner`, `relations`, `touch`, `reread`, `insert`, `delete`, the reads of the catalog `catalog` and `constraints`, the wait for a pool's connection `acquire`, `begin`, `snapshot`, `savepoint`, `release savepoint`, `rollback to savepoint`, `rollback`, `commit`) name it, for a log attribute or a metric label; the driver's error is its cause. `snapshot` is the check a one-snapshot list (`OneSnapshot`) makes that the transaction it runs in holds one snapshot.
- Every request is bounded by the [parser limits](docs/schema-configuration.md#parser-and-generator-options) and its cost by `MaxCost` ([query costs](docs/operations.md#query-costs-and-limits)).

Open the provider and build each resource on it once, at startup, and share them ([concurrency and ownership](docs/operations.md#concurrency-and-ownership)); close the database after the server has drained.

## Verification

```bash
go test -tags=unit -race ./...
go test -tags=integration -race ./...
```

Database setup, targeted examples, SDK checks, and benchmarks are in [Operations](docs/operations.md#verification). The module and its released dependencies resolve independently of the repository workspace; no local replacements are required. The [server example](examples/server/README.md) and the [sqlc example](examples/sqlc/README.md) are modules outside the workspace that replace quarry with this working tree: run `make quarry-example-check` from the repository root, or each one's own checks ([server](examples/server/README.md#verification), [sqlc](examples/sqlc/README.md#build-run-and-test)).

## Dependencies and security

The module uses MIT licensing and requires Go 1.27. Runtime dependencies are the released `pkg/gowalker` module, [`quarry/client`](client/README.md), `github.com/evanphx/json-patch/v5` (JSON Patch application) and `github.com/vmihailenco/msgpack/v5` (the cursor envelope); UUIDs are the standard library's. The PostgreSQL and CockroachDB providers use pgx, the SQLite provider and functions `modernc.org/sqlite`, and the conformance fixture `filter/filtertest` `github.com/shopspring/decimal`; a program links only the providers it imports. The runnable [server example](examples/server/README.md) is a module of its own, so its CLI and configuration requirements (Kong and the released config and Kong provider modules) are not quarry's. So is the [sqlc example](examples/sqlc/README.md): sqlc is a build tool there, run at a pinned release, and its generated code needs only pgx and `database/sql`. The Go client and the published TypeScript SDK have no third-party runtime dependencies.

[`quarry/client`](client/README.md) is a module of its own, `github.com/ashtonian/quarry/client`, that requires nothing: a program that imports it lists that module alone in its module graph and links the standard library and that package (its release check fails on anything else). It imports no quarry package; this module requires it, and builds its typed queries (`Resource.Query`) and its schema documents with its types. The two release together, at one version, and across releases the wire holds them together. The client's tests replay `testdata/sdk_wire.json`, the exchanges this module's handlers answered on every engine (the corpus's `SDKWire` case, `internal/corpus/wire/wire.go`; regenerate with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`): every answer decodes into the client's types and encodes back to the recorded JSON, and every request the client builds is the recorded one. `TestWireEnvelopes_MatchTheirBaseline` holds each envelope those exchanges show, its members and their JSON types, to `testdata/wire_envelopes.json`; a regeneration that adds a member records it with `go test -tags=unit -run TestWireEnvelopes ./internal/apitest/wire -update`. They record what the client builds for the filter and patch corpora in `testdata/client_requests.json`, which [`internal/apitest/wire/conformance_test.go`](internal/apitest/wire/conformance_test.go) reads as the server. A change to either side that alters the wire fails the other side's tests in the same commit. [`quarry/client/quarryclient`](client/quarryclient/README.md), the Go client that sends those requests, is a module of its own too, requiring the released `quarry/client` and `httpx` and no quarry server module (its release check fails on one): its tests replay the same exchanges as a server, and the example server's tests drive it on every provider. Of the library packages only `quarryhttp` imports `net/http`: `quarry`, `core`, `filter`, `patch` and the providers link no HTTP stack, so a server on another transport carries neither `net/http` nor `crypto/tls` for them (`TestTransportFreePackages_ImportNoNetHTTP` holds the first four).

Before v1, minor releases may change the Go API or grammar; patch releases retain the published contract. Schema documents carry their own version, independent of module versions. The default PostgreSQL collation requires 17+; the test matrix targets PostgreSQL 17/18 and SQLite at the release [supported SQLite](quarrysql/README.md#supported-sqlite) names, which `quarrysql.New` checks when it opens a provider, and CockroachDB at the release [`quarrycrdb`'s versions](quarrycrdb/README.md#versions) name. `CollationC` can compile for PostgreSQL 14–16, with matching index collation, but those versions are outside the CI matrix.

A scope's tenant is never dropped. Each resource declares whose rows it holds, and each declaration answers each scope one way, on every verb and builder, before any statement runs; the schema document states the declaration as `tenancy` ([tenancy](docs/schema-configuration.md#tenancy)):

| Resource | Scope names a tenant | Scope names none |
|---|---|---|
| `TenantColumn(c)` (`tenant`) | Held to the tenant | `ErrTenantRequired`, unless `Scope.Governance` |
| `Global()` (`global`) | Every row; the tenant binds where relations reach tenant columns | Every row |
| Neither (`none`) | `ErrTenantUnbound` (500 E2122), unless `Scope.Governance` | Every row |

A single-tenant application passes no tenant and declares neither. A multi-tenant one declares every resource, so one that leaves out `TenantColumn` fails its first scoped request instead of reaching every tenant's rows. Opened with `RequireTenancy()`, which each provider package has, its provider fails that resource at startup instead: `Bind`, `Model.Bind` and `New` refuse a resource that declares neither (`ErrTenancyUndeclared`).

Applications own authenticated scope and trusted SQL expressions. Cursors are opaque positions, not authorization credentials. Bound request size and complexity, propagate context deadlines through execution, and follow the [operations guide](docs/operations.md) and [security policy](SECURITY.md).
