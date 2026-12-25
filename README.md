# github.com/ashtonian/quarry

Quarry does three things for a resource API:

- **Parses** filters, sorts, pagination, search, facets, relations, patches, and create and replace bodies from Go struct tags.
- **Runs** a resource's lists, gets, creates, replaces, updates, deletes and restores on the database the application's configuration names.
- **Serves** them as one HTTP contract that a Go and a TypeScript client call ([`exchange`](exchange/README.md), bound to `net/http` by [`quarryhttp`](quarryhttp/README.md)).

The database is SQLite ([`quarrysql`](quarrysql/README.md)), PostgreSQL ([`quarrypgx`](quarrypgx/README.md)) or CockroachDB ([`quarrycrdb`](quarrycrdb/README.md)): one API on each, selected at startup ([`quarryprovider`](quarryprovider/README.md), [choosing a provider](docs/reference/providers.md)).

Requests compile to parameterized SQL in the provider's dialect. Supported patches also apply to Go values. Your application owns its schema, authorization, the scope each request runs under, and any transaction it shares with quarry.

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

**Entry points:**

- **A provider:** `quarryprovider.Open`, or `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` on a database the application opened.
- **A resource:** `Define` declares a resource with no provider and `Definition.Bind` builds it on one, `New` doing both.
- **Related resources:** a `Model` relates definitions and `Model.Bind` builds them together.
- **Requests:** `ParseList`, `List`, `ListPartial`, `Facets`, `ParseGet`, `Get`, `GetPartial`, `GetMany`, `ParseCreateRequest`, `ServerCreate`, `Create`, `ParseReplaceRequest`, `ServerReplace`, `Replace`, `ParsePatchRequest`, `Update`, `UpdateBatch`, `Delete`, `Restore`, `quarryplan.QueryStatement` and the filter/patch methods serve requests.
- **Transactions:** `In` runs a resource in a transaction (`Provider.Begin`, or the application's own through `quarrysql.Tx` / `quarrypgx.Tx` / `quarrycrdb.Tx`).
- **HTTP:** `exchange.Routes` and `exchange.SchemaRoutes` build a resource's route table and the discovery routes, which a binding (`quarryhttp` on `net/http`) mounts ([HTTP contract](docs/reference/http-requests.md)).

**Exit points:**

- Pages, rows, create, update and delete results and parsed values.
- The plans behind them, for an application that composes their SQL with its own. There is one for every verb a SQL provider runs: `quarryplan.List`, `quarryplan.Facets`, `quarryplan.Get`, `quarryplan.Count`, `quarryplan.Exists`, `quarryplan.Create`, `quarryplan.Replace`, `quarryplan.Update`, `quarryplan.UpdateBatch`, `quarryplan.Delete`, `quarryplan.Restore`.

**Failure modes**, by when each is found.

When a resource is declared and bound:

| Cause | What refuses it |
|---|---|
| An invalid declaration, a computed column whose expression the provider's dialect refuses included | Construction fails |
| `Global` with `TenantColumn` | `Define` |
| A relation that would make one request bind its tenant to a string or UUID column and an integer one | `NewModel` |
| An enforced belongs-to whose referenced columns are neither the target's key nor a `Unique` it declares | `NewModel` |
| A belongs-to and the has-many over its columns that disagree on whether a foreign key holds them | `NewModel` |
| A resource that declares neither `TenantColumn` nor `Global`, bound on a provider opened to require tenancy (each provider package's `RequireTenancy`) | `ErrTenancyUndeclared`, from `Bind`, `Model.Bind` and `New` |

When the database's catalog contradicts a declaration, so a schema behind the code fails startup rather than every request ([the catalog check](docs/operations/catalog-check.md)):

| Cause | Error |
|---|---|
| On PostgreSQL or CockroachDB, an enum column declared as none or with other labels | `*quarryerr.EnumMismatchError`, from `Provider.Check` or the resource's first request |
| A key (`PrimaryKey`) the table does not hold unique | `*quarryerr.DeclarationError`, on every SQL provider |
| A declared unique constraint (`Unique`) no unique index of the table holds | `*quarryerr.DeclarationError`, on every SQL provider |
| A has-many's `OnDelete` no foreign key of the related table carries out | `*quarryerr.DeclarationError`, on every SQL provider |
| A belongs-to's reference its table's foreign keys contradict (`Unenforced`) | `*quarryerr.DeclarationError`, on every SQL provider |
| A table the catalog lacks | `ErrTableNotFound` |
| A column a table lacks that the resource's statements name | `ErrColumnNotFound` |

When a request is served:

| Cause | Error |
|---|---|
| A request that fails validation | `quarryerr.Error` with its code and path (patch failures can be joined) |
| Missing tenant scope: no `Scope.Tenant`, and for a list no `Scope.Governance` | `ErrTenantRequired` |
| A tenant on a resource that declares neither `TenantColumn` nor `Global` | `ErrTenantUnbound` before any statement (500 E2122, [tenancy](#dependencies-and-security)) |
| A tenant a reached tenant column cannot hold | `ErrTenantInvalid` |
| An operation the provider does not support | `ErrUnsupported`, an `*quarryerr.UnsupportedError` naming the provider and the operation, refused before anything runs |

When a write runs:

| Cause | Error |
|---|---|
| A write of a resource declared `UnverifiedKey` | `ErrKeyUnverified` before any statement |
| A write a unique constraint or the key refuses | `ErrConflict`, under a `*quarryerr.ConstraintError` naming the declared constraint ([unique constraints](docs/guides/write-rules.md#unique-constraints)) |
| A create's `OnConflict` target the resource does not declare | `ErrConflictTarget` ([resolving conflicts](docs/guides/creates.md#resolving-conflicts)) |
| A create's `OnConflict` target that reaches past the tenant | E2103 ([resolving conflicts](docs/guides/creates.md#resolving-conflicts)) |
| A create's `OnConflict` target holding a column the server fills | E2104 ([resolving conflicts](docs/guides/creates.md#resolving-conflicts)) |
| A hard delete a has-many's related rows restrict | `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintReference` ([deletes](docs/guides/deletes.md#deletes)) |
| A write naming a row a belongs-to's target lacks, or another tenant's | The same error, on every provider ([references](docs/guides/relations.md#references)) |
| A hard delete of a row a belongs-to names | The same error, on every provider ([references](docs/guides/relations.md#references)) |

When the database fails:

| Cause | Error |
|---|---|
| A statement the database fails | `*quarryerr.StatementError` naming the table and the statement |
| A `COMMIT` whose outcome is unknown | `ErrCommitUnknown`: an update's may have been applied; a one-snapshot list's wrote nothing |

**Dependencies:**

- `Resource` composes each request through `core`, `filter` and `patch`, with the floor, policy, keyset, cursor and target merged in, at one instant. It hands the request to the executor of the provider it was built on, and scans the rows the executor hands back into `T`.
- The providers share one executor, which compiles the composed request to the provider's dialect and sends the statements. The public builders (`quarryplan.List`, `quarryplan.Update`, …) return the same compiled statements.
- The compiler packages import no application code. The application owns the database handle under the provider, its schema, authorization and scope.

## Quick start

Open a provider, declare each resource on it once, then serve each request under the server's scope. This complete program runs on an in-memory SQLite database and needs no server.

Requires Go 1.27 or later. Install quarry with the module of the provider it runs on (PostgreSQL: `quarry/quarrypgx`):

```bash
go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrysql@latest
```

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

What the program shows:

- **`quarry.Scope`** carries what the server decides — tenant, authorization policy, governance, deleted-row visibility — and never comes from the request. The list and the update reach the tenant's live rows alone, so another tenant's `d5` is not found.
- **`List`** reads the page with its cursors and, when the request asks, its total, facets, includes and expanded related rows.
- **`Update`** applies a patch with its relation changes in one transaction. It reports the rows it changed apart from the rows it left (`UpdateResult`; [Resource updates](docs/guides/updates.md)).
- **`exchange.Problem`** answers a request error.
- **`Provider.Check`**, called once the resources are built, checks what they declare of their tables, columns and unique constraints against the database's catalog, as `database/sql`'s `Ping` checks a connection. A declaration the schema contradicts then fails startup rather than a request ([the catalog check](docs/operations/catalog-check.md)).

The program is quarrysql's `Example_quickStart`, checked by its unit lane.

Where to go from here:

- **Configuration.** A setting the `Config` leaves zero takes its default ([quarrysql's configuration](quarrysql/README.md#configuration)), so the DSN is all the quick start sets. A service loads the same `Config` with [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md), whose tag defaults are those defaults.
- **Any provider.** A service that runs on any of them, chosen by its configuration, links each provider module and opens the one named, and nothing else changes ([choosing a provider](docs/reference/providers.md), [quarryprovider](quarryprovider/README.md)). The call is `quarryprovider.Open(ctx, cfg.Provider, quarrysql.Choice(cfg.SQLite), quarrypgx.Choice(cfg.Postgres), quarrycrdb.Choice(cfg.CockroachDB))`. A binary carries the drivers of the providers it passes, and no other.
- **The SQL.** The SQL a request compiles to is the provider's dialect's. `quarryplan.List(devices.Table(), req, scope)` returns it without running it (`quarryplan`'s `ExampleList`).
- **A complete server.** See the [complete HTTP server](examples/server/README.md): one declaration of its resources, an authenticated tenant scope, and the list, facet and patch handlers, on whichever provider its settings name.

## Choose the feature

Each table names the entry points for a need and the guide that covers it. The [code map](#api-and-code-map) says where each lives.

### Open the database and declare resources

| Need | Entry point | Guide |
|---|---|---|
| Open the database the configuration names | `quarrysql.Open` / `quarrypgx.Open` / `quarrycrdb.Open` from the provider's `Config` | [Choosing a provider](docs/reference/providers.md), [PostgreSQL](docs/guides/integrate.md#postgresql), [CockroachDB](docs/guides/integrate.md#cockroachdb), [SQLite](docs/guides/integrate.md#sqlite) |
| Open the one the configuration names among those the binary links | `quarryprovider.Open` with `quarrysql.Choice` / `quarrypgx.Choice` / `quarrycrdb.Choice` | [Choosing a provider](docs/reference/providers.md), [Providers](quarryprovider/README.md) |
| Build a provider on a handle the application opened | `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` | [PostgreSQL](docs/guides/integrate.md#postgresql), [CockroachDB](docs/guides/integrate.md#cockroachdb), [SQLite](docs/guides/integrate.md#sqlite) |
| Declare a resource without a database | `Define`, `MustDefine`, `Definition.Bind` with its `BindOption`s (`WithKeyGenerator`, `WithDefaultFunc`, `WithClock`) | [Definitions and writes](docs/guides/write-rules.md) |
| Read back the column of each role | `Definition.Declaration` with its `Declaration.Schema`, `Declaration.UpdatedAtColumnName` and the other role columns | [Definitions and writes](docs/guides/write-rules.md) |
| Declare who writes each field | The `patch`, `create`, `server` and `required` tag words | [Definitions and writes](docs/guides/write-rules.md) |
| Declare created rows' keys | `ClientKeys`, `GeneratedKeys`, `DatabaseKeys` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare lifecycle columns | `CreatedAt`, `UpdatedAt`, `VersionColumn` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare defaults | `Default`, `GeneratedDefault`, `DatabaseDefault` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare unique constraints | `Unique` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare row bounds | `WriteLimits` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare the served verbs | `Operations` | [Definitions and writes](docs/guides/write-rules.md) |
| Declare a row type's fields in code, for a type the application does not own or to have the compiler check the fields | `quarry.Fields` with a row and `quarryfield.Of` for each field | [Declaring fields in code](docs/guides/declare-a-resource.md#declaring-fields-in-code) |
| Relate resources declared in different packages, and read their relations with no database | `NewModel`, `MustModel`, `Related`, `Model.Schema`, `Model.FilterSchema`, `Model.Bind` with `For`, `Of`, `exchange.RegisterResources` | [Declare relations](docs/guides/relations.md) |

### Read

| Need | Entry point | Guide |
|---|---|---|
| Serve a list endpoint: parse, scope, read the page | `New[T](provider, …)`, `ParseList` (or `ParseListInput` off HTTP), `List` | [List queries](docs/guides/lists.md) |
| Serve an item endpoint: read a row, or several, by key in a list's scope, with its includes and expansions | `ParseGet` (or `ParseGetInput` off HTTP), `ParseKey`, `Get`, `GetPartial`, `GetMany`, `Row`, `quarryplan.Get` (`quarryplan.GetPlan`) | [Gets](docs/guides/gets.md#gets) |
| Read only the columns a request's `fields` mask needs, and answer the masked items | `ListPartial`, `Partial`; the list route reads a masked list this way | [Field mask](docs/guides/response-fields.md#field-mask) |
| Count the rows a list would match, all of them or up to a bound, or tell whether a key's row exists, reading no row | `Count` (`RowCount`, `UpTo`, `ExactBelow`, `CountOption`), `quarryplan.Count`, `Exists` (`ExistsOption`), `quarryplan.Exists` | [Counts and existence](docs/guides/gets.md#counts-and-existence) |
| Build a filter or a sort in Go whose fields the compiler checks against the resource's row | `quarry/client`'s handles (`client.NewField[Row, V]` and the rest), a `Cond[Row]` combined with `client.And`, `client.Or` and `client.Not`; `Resource.Query` lists by them | [Go client](docs/guides/clients.md#go-client) |
| Filter by related rows' attributes (has-many, belongs-to, many-to-many) | A `Model` (`Related`) with `HasMany`, `BelongsTo`, `ManyToMany`; `$some`, `$none`, `$every`, `$is`, `$is_not` | [Relations](docs/guides/relations.md) |
| Match related IDs or return relation memberships | Relation tags, `filtersql.BuildIncludeQuery` | [Pair tables](docs/guides/pair-tables.md) |
| Filter, sort and facet typed members of JSON documents | `paths` / `storage` tags, struct member tags, `Resource.WithPaths` (per request: custom fields) | [JSON paths](docs/guides/json-documents.md#json-paths) |
| Filter JSON arrays by their elements, every predicate on one element | `elements` tag or a slice-of-struct document; `$some`, `$none`, `$every` | [Array elements](docs/guides/json-documents.md#array-elements) |
| Serve a list too large for a URL | `ParseListBody`, `ParseListRequest` (`QUERY {collection}` and `POST {collection}/query`), `WithMaxListBodySize`, `ListParams.Body` in `quarry/client`, the clients' opt-in `MaxURLLength`, `maxURLLength` and the `QUERY` or `POST` past it | [HTTP contract](docs/reference/http-requests.md#the-same-request-as-a-post-body) |
| Serve lists, facets and gets from a read replica, or a read-only pool of a SQLite file, and read what must follow a write on the writer | `quarrypgx.Reader` / `quarrycrdb.Reader` (`reader.dsn`), `quarrysql.Reader` (`reader_max_open_conns`); `quarry.Primary` | [Reader handles](docs/reference/providers.md#reader-handles) |
| Parse an HTTP filter alone, including flat parameters | `Table.ParseRequestFilter` | [Queries](docs/guides/lists.md) |
| Parse a stored/server-policy filter with a per-call cost budget | `Table.ParseFilterWithCost` | [Parser configuration](docs/reference/parser-options.md) |

### Write

| Need | Entry point | Guide |
|---|---|---|
| Serve a create endpoint: one row or a batch, composed with its defaults, key, tenant, stamps and relation pairs, held to the scope's policy | `ParseCreateRequest` (`ParseCreate`, `ParseCreateBatch`), `ServerCreate`, `ServerCreateMap`, `Create` (`CreateResult`), `quarryplan.Create` | [Creates](docs/guides/creates.md) |
| Upsert: write a create's rows that conflict on the key or a declared unique constraint into the existing rows, each member they name whole, or leave them as they stand. Each row's outcome is reported, under the scope the create's other rows are | `OnConflict`, `KeyConflict`, `SkipExisting`, `MergeExisting` (`MergeMembers`, `Revive`), `CreateResult.Updated`, `Existing` and `Indexes`; `?on_conflict=&resolution=` on the create route | [Resolving conflicts](docs/guides/creates.md#resolving-conflicts) |
| Serve an update endpoint: patch rows scoped to tenant, live rows and policy | `ParsePatchRequest`, `ParseMergePatch` / `ParsePatch`, `Update` (`UpdateResult`) | [Resource updates](docs/guides/updates.md) |
| Write a row whole from a `PUT` body | `ParseReplaceRequest`, `Resource.Replace`, `ServerReplace`, `ServerReplaceMap`, `quarryplan.Replace` (`quarryplan.ReplacePlan`) | [Replaces](docs/guides/replaces.md) |
| Delete rows by key or filter, soft or hard, with their pairs and what a has-many does to its related rows; bring soft-deleted rows back | `Resource.Delete`, `Hard`, `RequireAll`, `OnDelete`, `Resource.Restore`, `quarryplan.Delete`, `quarryplan.Restore` | [Deletes](docs/guides/deletes.md#deletes), [Restores](docs/guides/deletes.md#restores) |
| Hold the rows a belongs-to names to exist, in the writer's tenant, on every provider, or declare one no foreign key holds | `BelongsTo`, `Unenforced`, `quarryerr.ConstraintError` | [References](docs/guides/relations.md#references) |
| Write, stamp and count only the rows a patch changes, and tell unchanged from not found | `SkipUnchanged`, `UpdateResult.Changed` / `Unchanged` | [Skipping unchanged rows](docs/guides/updates.md#skipping-unchanged-rows) |
| Validate the rows an update would leave, under their locks and before anything is written, and report every constraint a patch breaks and every member it would leave a typed document without | `Judge` (`JudgedRow`), `WithPatchFindings`, `ParsedPatch.Findings` | [Judging rows](docs/guides/updates.md#judging-rows), [keeping broken constraints](docs/guides/patch-validation.md#keeping-broken-constraints) |
| Apply distinct column patches with per-key revision/policy fences in one transaction | `UpdateBatch`, `RowUpdate`, `WriteLimits`, `WithLimits` | [Varied update batches](docs/operations/concurrency.md#varied-native-update-batches) |
| Merge fields or replace a JSON document | `ParseMergePatch`, `ParsePatch`, `patch.BuildPatchSQL` | [Patches](docs/guides/patches.md) |
| Build a patch in code instead of a JSON body | `MergePatchMap`, `ServerMergePatchMap`, `ValidateOperations`, `ValidateServerOperations` | [Patches](docs/guides/patches.md) |
| Apply a patch to an existing Go value | `ApplyValidatedPatch`, `ApplyPatch` | [Typed documents](docs/guides/typed-documents.md) |
| Apply a patch to rows a store holds itself, deciding and refusing what the SQL update does | `patch.ComposePatch`, `ComposedPatch.Apply`, `corevalue.StorageValue` | [Composed updates](docs/reference/patch-sql.md#composed-updates) |

### Transactions and concurrency

| Need | Entry point | Guide |
|---|---|---|
| Run quarry's statements in the application's transaction | `Provider.Begin`, `quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`, `Resource.In` | [Transactions](docs/guides/transactions.md) |
| Read, decide and write without losing a concurrent writer's work | `Provider.Transact`, `ForUpdate`, `VersionColumn` | [Concurrency](docs/guides/write-concurrency.md) |
| Use sqlc's generated queries beside quarry on one database: sqlc for the queries the application fixes, quarry for the ones a client shapes, one transaction where a write needs both | `quarrypgx.Tx` / `quarrysql.Tx` on the transaction sqlc's `New(tx)` runs on, `Resource.In`, commit through quarry's `Tx` | [sqlc](docs/guides/sqlc.md), [sqlc example](examples/sqlc/README.md) |

### Serve over HTTP

| Need | Entry point | Guide |
|---|---|---|
| Serve a resource over HTTP: every verb it declares, entity-tags and conditional writes, `Prefer`, encodings beside JSON | `exchange.Routes` (`WithTagger` with `rowtag.Version` or `rowtag.Digest`, `RequirePreconditions`, `WithViews`, `WithPatchOptions`, `WithUpdateOptions`, `WithListOptions`), `quarryhttp.New`, `Binding.Mount`, `WithCodec`, `WithJSONEncoder` | [HTTP contract](docs/reference/http-requests.md), [exchange](exchange/README.md), [quarryhttp](quarryhttp/README.md) |
| Answer a request error | `exchange.Problem` (`exchange.Coded`, `exchange.Status`), sent with `quarryhttp`'s `Send` | [HTTP and errors](docs/reference/http-requests.md) |
| Advertise capabilities to a UI/client | `exchange.NewSchemaRegistry`, `exchange.RegisterResource`, `exchange.SchemaRoutes`; each document's `revision` and `ETag` | [HTTP and errors](docs/reference/http-requests.md) |
| Advertise a request's view (a tenant's custom fields) | `exchange.RegisterResourceViews(registry, res, view)`, `SchemaForContext`, `exchange.WithViews(view)`, `EncodedSchemaForContext` | [Schema discovery](docs/guides/schema-discovery.md) |
| Describe the routes as an OpenAPI 3.1 document, for client generators, gateways and validators | `quarryopenapi.Build` (`Resource`, `Schemas`, `Refusals`), `quarryopenapi.Handler` | [quarryopenapi](quarryopenapi/README.md), [example](examples/server/README.md#openapi) |
| Hold a binding for another router, or another encoding, to the contract | `exchangetest.Check`, `Record`, `Router`, `Handler`, `HexJSON` | [exchangetest](exchange/exchangetest/README.md) |

With `exchange.WithViews(view)`, the resource's routes parse each request in its view. The schema routes serve the document of the view `view` picks for the request, encoded once per resource or view (`EncodedSchemaForContext`).

### Run the SQL yourself

| Need | Entry point | Guide |
|---|---|---|
| Compile a request into the SQL its provider would run, without running it, to run it in a transaction of the application's own beside its own statements | `quarryplan.List`, `quarryplan.Get`, `quarryplan.Create`, `quarryplan.Update` and the other verbs, each a plan of `quarryplan.Statement`s (`SQL`, `Args`) composed as the resource's own method composes them | [quarryplan](quarryplan/README.md), [Integrations](docs/guides/integrate.md#row-contract) |
| Read rows of the application's own statement through the row contract | `quarryplan.QueryStatement`, `quarryplan.Columns`, `quarryplan.NewRowScanner`, `quarryplan.NewKeyScanner` (a write plan's `Lock` rows, the keys alone) | [Integrations](docs/guides/integrate.md#row-contract), [locked targets](docs/guides/updates.md#locked-targets) |
| Compose list fragments over a declared resource | `quarryplan.ListQuery`, then `Build` (the primary key joins every keyset), or `quarryplan.ListPlan.Fragment` | [List queries](docs/guides/lists.md) |
| Compile only a predicate for existing SQL | `filtersql.NewSQLBuilder` | [Query composition](docs/guides/lists.md#configuration) |

### Errors and observability

| Need | Entry point | Guide |
|---|---|---|
| Tell a failure's cause and whose it is: the request's, a refusal of the store, a statement the database failed, a declaration the schema contradicts | `errors.Is` with this package's sentinels (`ErrNotFound`, `ErrConflict`, `ErrTenantRequired` and the rest). `errors.As` with `quarryerr.Error`, a request's, and the types of the failures that are not (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.UnsupportedError`) | [Server errors](docs/operations/server-errors.md), [error codes](docs/reference/error-codes.md) |
| Log, trace or time each statement a request runs, and describe a plan without its values | `quarrysql.Observer` / `quarrypgx.Observer` / `quarrycrdb.Observer` with an `observe.Observer`; `quarryplan.ListPlan.Describe` (a list's or a count's), `quarryplan.UpdatePlan.Describe`, `quarryplan.UpdateBatchPlan.Describe`, `quarryplan.DeletePlan.Describe` | [Observing stages](docs/operations/observability.md) |

### Clients

| Need | Entry point | Guide |
|---|---|---|
| Call the API from TypeScript | `createClient` in `sdk/ts` | [Client integration](docs/guides/clients.md#typescript-client) |
| Call the API from Go: typed filters, sorts, list parameters, merge and JSON patches; the reads and writes of a row with their ETags; pages, answers, coded errors and schema documents decoded | `quarry/client`, a standard-library module of its own; `quarry/client/quarryclient` sends them over httpx | [Go client](docs/guides/clients.md#go-client) |
| Generate an SDK for a quarry-based API: types and a thin binding per operation over the shared runtime | `createClient` and `request` in `sdk/ts`; `quarry/client` and `quarryclient.NewClient` in `quarry/client/quarryclient` | [Generated TypeScript SDKs](sdk/ts/docs/generated-sdks.md), [generated Go SDKs](client/README.md#for-generated-sdks) |

Use this package when a resource API needs validated, user-controlled queries and writes. Keep hand-written SQL for workflows that require a different query model. The lower-level AST, schemas, and SQL fragments can be composed independently.

## Providers and boundaries

A resource runs on one provider: the database an application selects at startup, with one API on each. They are alternatives for different runtime requirements, never layered, nested or run side by side: nothing moves data between them. [Choosing a provider](docs/reference/providers.md) covers the requirement each serves and each one's capabilities.

| Provider | Opened by |
|---|---|
| SQLite (`sqlite`) | The `quarrysql` module: `quarrysql.Open(ctx, quarrysql.Config)`, or `quarrysql.New(ctx, *sql.DB)` on modernc.org/sqlite with quarry's functions registered (`quarrysql.Register`) |
| PostgreSQL (`postgres`) | The `quarrypgx` module: `quarrypgx.Open(ctx, quarrypgx.Config)`, or `quarrypgx.New(ctx, *pgxpool.Pool)` |
| CockroachDB (`cockroachdb`) | The `quarrycrdb` module: `quarrycrdb.Open(ctx, quarrycrdb.Config)`, or `quarrycrdb.New(ctx, *pgxpool.Pool)` |
| Go values | `ApplyValidatedPatch` |

Important differences:

- **SQLite**
  - In-process, a file or `:memory:`.
  - JSON text and JSON functions.
  - Timestamps stored as canonical UTC text ([timestamps](docs/reference/value-types.md#timestamps)).
  - Substring search and `$ilike` folding as the other providers fold (`quarry_fold`: [string operators](docs/reference/filter-grammar.md#type-capabilities)). No stemmed search.
  - Geo predicates on JSONB points through `quarrysql`'s functions. No native geometry storage.
  - One writer at a time.
- **PostgreSQL**
  - Native arrays/JSONB, stemmed full-text search (`quarry.SearchLanguage`), row locks.
  - Geo predicates require PostGIS.
  - Batches send a request's statements in one round trip.
- **CockroachDB** ([differences](quarrycrdb/README.md#differences-from-postgresql))
  - PostgreSQL's SQL on a distributed cluster, rendered to answer as PostgreSQL does where CockroachDB differs, or refused (`float32` terms facets, native geo storage).
  - `SERIALIZABLE` transactions. A write in a transaction of its own is run again after a serialization failure. One in the application's returns `ErrSerialization` with the transaction aborted.
  - Geo predicates in exact SQL, no spatial extension.
  - Follower reads (`quarrycrdb.FollowerRead`).
- **Go values**
  - Supports allowed nested paths, `test`, `copy`, and `move`.
  - Persist the result yourself.

What every provider shares:

- **String ordering** uses PostgreSQL's `pg_c_utf8` collation (PostgreSQL 17+; `filtersql.CollationC` for 14–16), CockroachDB's byte order of a plain `STRING` and SQLite binary ordering, each the code-point order.
- **Unknown names.** A flat parameter naming no filterable field is refused (E2071) on every entry point unless the endpoint accepts it. So is a facet, include, expand or `fields` name that names no field it can serve.
- **Field masks.** Under a `fields` mask `ListPartial` selects only the columns the mask names and the ones the page needs (its key and sort columns), and its items carry the masked fields alone. `List` reads every column the resource reads, and the service drops the members the mask leaves out ([field mask](docs/guides/response-fields.md#field-mask)).
- **Documents** filter whole or by declared typed members (`{"attrs.color": "red"}`, [JSON paths](docs/guides/json-documents.md#json-paths)).
- **Related rows** filter by their own attributes through declared relations (`{"commands": {"$some": {"status": "pending"}}}`, [Relations](docs/guides/relations.md)).
- **Patches.** SQL patch compilation rejects unsupported operations rather than skipping them.

[Backend details](docs/reference/filter-grammar.md#type-capabilities) · [Patch limits](docs/guides/patches.md)

## Configuration

- **Declaring and binding:** `Define` checks a resource without a database, `Definition.Bind` builds it on a provider, and `New` does both ([definitions and writes](docs/guides/write-rules.md)).
- **Options:** every option of the root package, by the call that takes it, with its default ([options reference](docs/reference/options.md)).
- **Struct tags:** what a field's tags declare ([struct tags](docs/reference/struct-tags.md)).
- **Parser limits:** the bounds every filter and patch is parsed under ([parser and generator options](docs/reference/parser-options.md)).
- **Providers:** each provider's `Config` ([quarrysql](quarrysql/README.md#configuration), [quarrypgx](quarrypgx/README.md#configuration), [quarrycrdb](quarrycrdb/README.md#configuration)).
- **Reserved names:** columns beginning with `quarry__` ([reserved column names](docs/reference/providers.md#reserved-column-names)).

## Documentation

| Guide | Covers |
|---|---|
| [Schema and configuration](docs/guides/declare-a-resource.md) | Tags, options, storage types, schema discovery |
| [Options](docs/reference/options.md) | Every option of the root package by the call that takes it: its default, its summary and its guide |
| [Queries](docs/guides/lists.md) | Operators, SQL examples, sort/cursors, search, facets, geography |
| [Relations](docs/guides/relations.md) | Relations between resources: filters on related rows, includes, expanded related rows, facets, membership writes, tenant scope |
| [Pair tables](docs/guides/pair-tables.md) | The `relation` struct tag: pair tables compared by key, include queries, junction statements |
| [Writes](docs/guides/creates.md) | Creates: reading a create body, how a row is composed, batches, relation pairs, conflicts, the scope's policy, `quarryplan.Create` |
| [Patches and JSON](docs/guides/patches.md) | JSON Patch/Merge Patch, typed documents, policy, SQL limits |
| [HTTP and errors](docs/reference/http-requests.md) | Request/response contract, schema routes, E-code catalog |
| [Choosing a provider](docs/reference/providers.md) | The runtime requirement each provider serves, and how each runs what a request asks |
| [Capability matrix](docs/reference/capabilities.md) | Each capability against each provider (filters by type, lists, gets, creates, replaces, deletes, restores, updates, scopes, transactions, application SQL and database-filled columns), every cell linking the corpus cases that execute it |
| [Integrations](docs/guides/integrate.md) | Providers, transactions, the row contract, TypeScript, custom schemas |
| [Operations](docs/README.md) | Security, concurrency, indexing, query costs, verification |
| [Mapping from PostgREST, django-filter, ent and sqlc](docs/reference/grammar-mapping.md) | Each operator, list parameter, sort, paging, relation and patch form against its counterparts, the semantic differences and the gaps on both sides |
| [sqlc](docs/guides/sqlc.md) | sqlc's generated queries beside quarry: who owns which query, one pool and one transaction, typing a resource, timestamps on each database, keeping the generated code current |

## Typed queries in Go

Generate field handles from your definitions with [quarrygen](quarrygen/README.md). A resource's Query builds immutable requests with those handles.

A query is refined by:

- **Where** combines conditions.
- **OrderBy** appends sort keys.
- **Take** sets the page size.
- **After** advances a cursor.
- **Offset** skips rows of a resource that offers [offset paging](docs/guides/lists.md#offset-paging).
- **Include** and **Expand** take generated relation handles.

It is read by:

- **Request** calls the resource's list parser on the client vocabulary's encoded values.
- **Page** executes the sealed request under the supplied scope.
- **First** returns a row, a found flag and an error.
- **All** yields rows and errors through a cursor iterator. Each iteration resolves relative filter operands once, and each page rechecks time-dependent scope policies.
- **Count** counts the full matching population with an exact total and a zero-row page. It returns a `RowCount` whose `AtLeast` reports a count the resource's `TotalsUpTo` stopped at.
- **Facet** takes a facetable handle and returns typed buckets in the provider's order.
- **Into** takes a projection struct type and selects the columns for its JSON members through the resource's field mask.

What the reads share:

- First, Count and Facet validate any supplied page size and cursor before narrowing or counting the query.
- Typed reads accept list options, including Primary for read-after-write consistency and OneSnapshot for a consistent page with its related rows. A walk opens a snapshot per page when requested.
- Typed reads and their totals follow the resource's tenant declaration, including Global and ErrTenantUnbound.

It writes through:

- **Matching** uses a nonempty query filter as a write target. It refuses a cursor, offset or page size, since filter writes affect the full scoped population. The resource's write limits still apply.
- **Merge** encodes the generated Patch value for the destination's merge-patch parser.

## API and code map

| Package / file | Responsibility |
|---|---|
| [`definition.go`](definition.go) | `Definition[T]`, `Define`, `MustDefine`, `Bind` and `Declaration`: a resource's declaration apart from any provider and any dependency, checked without a database and immutable |
| [`resource.go`](resource.go) | `Resource[T]`, a resource typed by its row, and `Table`, everything about it that names no row type; `New[T]` and `MustNew` |
| [`options.go`](options.go) | `ResourceOption` and the resource options |
| [`relation.go`](relation.go) | `Relation`, `RelationOption`, `HasMany`, `BelongsTo`, `ManyToMany` (`KeyColumns`: one column or a key of several), `Junction` / `Through`, `Indexed`, `Includable`, `Expandable`, `ExpandLimit`, `Facetable`, `Writable`, `PolicyScoped`, `References`, `OnDelete` with `DeleteRule` (`Restrict`, `Cascade`, `SetNull`, `Orphan`), `Unenforced`, `Describe` |
| [`model.go`](model.go) | `Model`, `NewModel`, `MustModel`, `Related` (a `ModelRelation`): relations declared over definitions with no provider, checked as declared |
| [`scope.go`](scope.go) | `Scope`, the rows a request reaches; `Key`, a row's key; `Operation` and the eight operations a resource serves a client |
| [`parse.go`](parse.go) | A request parsed into the sealed values a resource runs, by `Table`'s parsers |
| [`patch.go`](patch.go) | Patches, parsed by `Table`, and `Resource[T]`'s typed patch application |
| [`query.go`](query.go) | `Query` and its methods ([typed queries](#typed-queries-in-go)) |
| [`read.go`](read.go) | What a resource reads on its provider |
| [`write.go`](write.go) | What a resource writes |
| [`provider.go`](provider.go) | `Provider`, the database a resource runs on, and `Tx` (`Commit`, `Rollback`) |
| [`errors.go`](errors.go) | Every sentinel a caller branches on ([sentinel errors](#sentinel-errors)) |
| [`cmd/quarrygen/main.go`](cmd/quarrygen/main.go) | Generate query handles from served schema documents |
| [`quarryplan`](quarryplan/README.md) | A resource's requests compiled into the statements its provider would run, without running them, for an application that runs them itself |
| [`exchange`](exchange/README.md) | quarry's HTTP contract with no HTTP stack |
| [`exchange/rowtag`](exchange/rowtag/README.md) | `Version` and `Digest`: the taggers that name a row's state for `ETag` and conditional writes |
| [`exchange/exchangetest`](exchange/exchangetest/README.md) | `Record`, `Check`, `Router`, `Handler`, `HexJSON`: recorded exchanges replayed through any binding, in any encoding |
| [`quarryhttp`](quarryhttp/README.md) | quarry's `net/http` binding |
| [`quarryopenapi`](quarryopenapi/README.md) | `Build`, `Handler`: the routes `exchange` builds as an OpenAPI 3.1 document, read from the route tables and the registry's schema documents, with the application's own refusals; served with its `ETag` |
| [`quarryprovider`](quarryprovider/README.md) | `Open`, `Choice`, `Database`: the one provider the application's configuration names, opened among the choices `main` passes. It imports no provider, so a binary carries only the drivers of the providers it links |
| [`quarrypgx`](quarrypgx/README.md) | The PostgreSQL provider on a pgx pool. A module of its own (`github.com/ashtonian/quarry/quarrypgx`), released with quarry at one version |
| [`quarrycrdb`](quarrycrdb/README.md) | The CockroachDB provider on a pgx pool. A module of its own (`github.com/ashtonian/quarry/quarrycrdb`), released with quarry at one version |
| [`quarrysql`](quarrysql/README.md) | The SQLite provider on a `database/sql` database. A module of its own (`github.com/ashtonian/quarry/quarrysql`), released with quarry at one version |
| [`core`](core/README.md) | The type model and its configuration |
| [`core/corevalue`](core/corevalue/README.md) | The rules every backend agrees on for a column's value |
| [`quarryfield`](quarryfield/README.md) | `Of`, which declares one field of a row in code, and the options that say what each struct tag does (`Filter`, `Patch`, `MaxLen`, `Paths`, `Relation` with a `Junction`, …) |
| [`rowtype`](rowtype/README.md) | The types a row field is declared with for SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns |
| [`quarryerr`](quarryerr/README.md) | The errors quarry returns and the codes it names them by |
| [`observe`](observe/README.md) | What a provider reports of each stage it runs: `Observer`, `Stage`, `StageDescription`, `StageEnd`, `Operation` and its constants, `StageName` and its constants, `ErrStageNotRun`, `ErrStagePanicked`. It imports no other quarry package |
| [`filter`](filter/README.md) | The query grammar: filter AST, sorts, cursors and pages, facets, search, relation predicates, policy constraints; `filter.SetInclude` owns the page projection |
| [`filter/filtersql`](filter/filtersql/README.md) | The SQL builders: dialects, list plans, facet, include and expansion queries |
| [`filter/filtermem`](filter/filtermem/README.md) | The reference evaluator (`filtermem.Evaluate`) for rows held in memory, with the document reader (`filtermem.Document`) |
| [`patch`](patch/README.md) | Patch validation, SET clauses, relation statements, patch policy |
| [`client`](client/README.md) | A module of its own (`github.com/ashtonian/quarry/client`), standard library only: Go request builders (typed catalog fields, filters, sorts, list parameters, merge and JSON patches) and the answers' types (pages, patch answers, coded errors, the schema document), held to the filter and patch corpora and the recorded wire |
| [`client/quarryclient`](client/quarryclient/README.md) | The Go resource client that sends those requests and decodes their answers. A module of its own (`github.com/ashtonian/quarry/client/quarryclient`) over `quarry/client` at its own version and the released `httpx` |
| [`sdk/ts`](sdk/ts/README.md) | TypeScript builders, HTTP client, schema validation |
| [`examples/server`](examples/server/README.md) | A runnable, tenant-scoped product API serving every route the SDK calls, on SQLite, PostgreSQL or CockroachDB as its settings name, with a walkthrough its tests run on each and Prometheus metrics of its stages and pools. A module of its own, run against this working tree |
| [`examples/sqlc`](examples/sqlc/README.md) | quarry and sqlc in one application: a tenant's devices quarry serves, and an audit trail sqlc's generated queries write in the same transaction and report on, on SQLite and PostgreSQL. A module of its own, run against this working tree |
| [`filter/filtertest`](filter/filtertest/README.md) | The conformance fixture every filter backend runs: operators, paths, sets, memberships, policies |
| [`internal/`](internal/README.md) | quarry's implementation, which no code outside the module imports: the engine the root package forwards to, the SQL planner, writer and executor, the providers' shared transport and the test corpora. [Its code map](internal/README.md#code-map) lists each package, and [the engine's](internal/README.md#engine-code-map) each file |
| [`tools/ci_api_surface.go`](tools/ci_api_surface.go) | A program of its own, part of no package, that `make api-check` runs: the types of internal packages that a module's importable packages export, which the check holds to the module's last release with the packages themselves ([Compatibility](CONTRIBUTING.md#compatibility)) |

### What each root file declares

- **`definition.go`**
  - `Declaration` is everything a definition declares that names no row type, which `Definition.Declaration` returns: `Table`, `RowType`, `StructFields`, `Schema`, `FilterSchema`, and the role columns it names (`TenantColumnName`, `DeletedColumnName`, `CreatedAtColumnName`, `UpdatedAtColumnName`, `VersionColumnName`, [role columns](docs/guides/lifecycle-columns.md#role-columns)).
  - `AnyDefinition` is a definition of any row type, read through its `Declaration`: a relation's target, a model's member.
  - Each `Bind` builds a resource with schemas and dependencies of its own on a provider and runs the checks the provider decides.
  - What `Bind` takes beside a definition: `BindOption` and `WithKeyGenerator`, `WithDefaultFunc` (a `DefaultFunc`) and `WithClock`.
  - `WriteTime` is the instant a write's `DefaultFunc` and `KeyGenerator` calls read from their context.
  - `Option` is `New`'s option, a `ResourceOption` or a `BindOption`.
  - `Define` hands the engine `T` as a `reflect.Type`, which the schemas and the patch applier are built from, and the two functions that need `T` itself: the partial row, and the one that makes a `*Resource[T]` from an engine core.
- **`resource.go`**
  - `Table` holds the engine's handle and declares the methods that need no `T`, and `Resource.Table` returns it.
  - Go compiles a generic type's whole method set, promoted methods included, once for each type argument, so `Resource[T]` does not embed `Table`. Each row type compiles `Resource[T]`'s typed methods alone, and `Table`'s methods and the engine compile once (`TestStencilsPerRowType` bounds the count).
  - `New[T]` is `Define` with its `ResourceOption`s, then `Bind` with its `BindOption`s.
  - On `Table`: schema access (`FilterSchema`, `PatchSchema`, `ServerPatchSchema`, `SortSchema`, `SearchSchema`: deep copies), identity (`Name`, `PrimaryKeyColumns`, `Key`, a row's key), the role columns, `Provider`, and `Operations`, the verbs the resource serves a client.
  - On `Resource[T]`: `In` (a view in a transaction, joined by the provider's database), `WithPaths` (a request's view with declared JSON paths), `IsViewOf` (whether a resource is another or a view of it).
- **`options.go`**
  - The resource options: `Fields`, `PrimaryKey`, `UnverifiedKey`, `TenantColumn`, `Global`, `DeletedColumn`, `PageSize`, `EstimateThreshold` (`DefaultEstimateThreshold`), `EstimatedTotalsOnly`, `TotalsUpTo`, `OffsetPaging` (`DefaultMaxOffset`), `MaxGroups`, `MaxAggregates`, `MaxExpandRows` (`DefaultMaxExpandRows`), `ExpandDepth` (`DefaultExpandDepth`), `ReadColumns`, `QueryOnlyColumns`, `ColumnType`, `ParserOptions`, `AcceptParams`, `SearchSubstring`, `SearchLanguage`, `Schemas`, `CustomizeSchemas`.
  - The write declaration: `CreatedAt`, `UpdatedAt`, `VersionColumn`.
  - Tenancy: `Tenancy`, `TenancyTenant`, `TenancyGlobal`, `TenancyNone` (whose rows a resource holds, as the document names it).
  - Keys: `KeySource` (`KeySourceClient` … `KeySourceDatabase`), `KeyGenerator`, `ClientKeys`, `GeneratedKeys`, `ClientOrGeneratedKeys`, `DatabaseKeys`.
  - Defaults: `Default`, `GeneratedDefault`, `DefaultOption`, `DefaultOn`, `DatabaseDefault`.
  - Unique constraints: `Unique`, `LiveUnique`.
  - Limits: `Limits`, `DefaultMaxRows`, `DefaultMaxPairs`, `WriteLimits`.
  - Verbs: `Operations`.
  - Computed columns: `ReadExpr`, `ColumnExpr`, `SQL`.
  - `DefaultExpandLimit`.
- **`model.go`**
  - Each member's document and filter schema with its relations: `Model.Schema`, `Model.FilterSchema`, `Declarations`.
  - `Model.Bind` with `ModelBindOption`s (every member's `BindOption`s, and `For` a member's own) binds every member on one provider into complete `Resources`.
  - `Of` is a member's `*Resource[T]`.
- **`scope.go`**
  - `Scope` holds a request's `Tenant`, `Governance`, `Policy`, `Related` policies and `IncludeDeleted`. It is a struct whose fields the engine's own `Scope` repeats, which it converts to.
  - `Key` is a value per key column (`core.Key`).
  - The eight operations (`OperationList` … `OperationRestore`) are `observe`'s, and `Operations` takes them.
- **`parse.go`**
  - Lists: `ListInput`, `ParseListInput`, `ListRequest` (sealed: read through methods, `WithFilter`), `ParseList`, `ListParseOption` (`PageBounds`: an endpoint's page sizes).
  - The filter and sort entry points: `ParseFilter`, `ParseFilterWithCost`, `ParseRequestFilter`, `ParseFilterMap`, `ParseSort`.
  - `ParseFacets` reads a facets request, refusing the parameters that shape a page.
  - Bodies, bounded before they are read: `ParseListBody`, a list request as one JSON document, `ParseListRequest` for QUERY and POST, and the `ParseListPost` compatibility wrapper; `Accepts`.
  - Gets: `GetInput`, `ParseGetInput`, `GetRequest` (sealed: a list request of one row's mask, includes and expansions), `ParseGet`.
  - Creates: `CreateRequest` (sealed: a resource's own; `Members`, what its create writes, as JSON), `ParseCreate`, `ParseCreateBatch`, `ParseCreateRequest`, `ServerCreateMap`.
  - Replaces: `ReplaceRequest` (`Members`), `ParseReplace`, `ParseReplaceRequest`, `ServerReplaceMap`.
  - Keys: `ParseKey`, a key read from its columns' texts, and `KeyTexts`, a key's column texts, an item path's segments.
- **`patch.go`**
  - `ParsePatchRequest` reads a patch request's body, bounded before it is read, in the grammar its media type names (`MediaTypeMergePatch`, `MediaTypeJSONPatch`, `application/json`).
  - The patch entry points: `Merge`, `ParsePatch`, `ParseMergePatch`, `ParseServerMergePatch`, `MergePatchMap`, `ServerMergePatchMap`, `ValidateOperations`, `ValidateServerOperations`, `PatchOption`, `WithPatchConstraints`, `WithPatchValidators`, `WithPatchFindings`.
  - `Resource[T]`'s typed patch application (`ApplyPatch`, `ApplyValidatedPatch`) goes through `patch.Applier`.
- **`query.go`**
  - `Query` is held as the `*Query[T]` `Resource.Query` and each refining method return, a copy that leaves the query it was called on as it was.
  - `Where`, `OrderBy`, `Take`, `After`, `Request`, `Page`, `First`, `All`, `Count` and `Matching`.
  - The expression a query holds names no `T`, so what refines, parses and runs it compiles once.
  - `Facet` and its `Bucket`, `Include` and `Expand`.
  - `Into` and the masked `Projection` page.
- **`read.go`**
  - `List`, with `ListOption`.
  - `ExactBelow` is a `TotalOption` a count takes too.
  - `OneSnapshot` is a `ReadOption` a get, a count and an existence check take too. It reads every part of the list from one snapshot.
  - `Primary`, another `ReadOption`, reads on the provider's writer rather than its reader.
  - `ListPartial` is the list under its field mask, reading the mask's columns and the page's own.
  - `Table.Facets` takes a list's `ListOption`s, reading where the list would.
  - `Get`, `GetPartial` and `GetMany`, with `GetOption`, and `Row`, `GetResult`. `ForUpdate` locks the rows a get reads. `IncludeKeys` reads a relation's related keys beside the row, one clients may not include among them.
  - `Table.Count` (with `CountOption`; `UpTo`), `RowCount`, `Table.Exists` (with `ExistsOption`).
  - `ExpandedRows` and `ExpandedRowsOf`: a page's or a get's expanded rows.
  - `Partial[T]` is a `ListPartial` page's item: the row as its selected columns hold it and the fields its mask names (`Has`, `Fields`), encoded as those fields' members alone.
- **`write.go`**
  - Creates: `Create`, `CreateResult`, `ServerCreate`.
  - Replaces: `Replace`, `ServerReplace`.
  - Updates: `Update`, `UpdateBatch`, `UpdateResult`, `RowUpdate`.
  - Targets: `Target` (`ByID`, `ByIDs` for a one-column key, `ByKey`, `ByKeys` for keys of any length, `ByFilter`).
  - Deletes and restores: `Delete`, `Restore`, `DeleteResult`, `Hard`, `RequireAll`.
  - `Judge` and `JudgedRow`: the functions an update holds its target rows to.
  - A create's conflicts: `OnConflict`, `KeyConflict`, `ConflictResolution` (`SkipExisting`, `MergeExisting` and its `MergeOption`s, `MergeMembers` and `Revive`), `CreateIndexes`.
  - The per-verb option interfaces: `CreateOption`, `UpdateOption`, `DeleteOption`, `WriteOption`.
  - The options: `Stamp`, `StampSQL`, `WithLimits`, `Increment`, `SkipUnchanged`.
- **`provider.go`**
  - `Provider` has `Name`, `Begin`, `Transact`, `Provider.Check` ([the catalog check](docs/operations/catalog-check.md)), and the operations it supports, refused otherwise with `ErrUnsupported`.
  - `Transact` runs a function in a transaction of its own and runs it again after a serialization failure under the provider's retry policy.
  - Only quarry's provider packages open one: they call the engine's `NewProvider` and `NewTx` with the internal `sqlexec` types and convert the result.
  - The SQL providers' default bounds (`core.DefaultSettleTimeout`, `core.DefaultCatalogTimeout`) are `core`'s.

### Sentinel errors

`errors.go` holds every sentinel a caller branches on:

| Sentinel | Cause |
|---|---|
| `ErrNoSuchKey` | A key text no key column can hold, the request's |
| `ErrTenantUnbound` | A tenant on a resource that declares no tenancy, coded 500 E2122 |
| `ErrTenancyUndeclared` | A resource that declares no tenancy, bound on a provider that requires tenancy |
| `ErrKeyInvalid` | A target key of another length than the key, or one a key column cannot hold, the server's |
| `ErrKeyUnverified` | A write of a resource declared `UnverifiedKey` |
| `ErrKeyRepeated` | A get of a key more than one row has |
| `ErrNotFound` | A get's key the scope reaches no row for, the request's |
| `ErrForeign` | A request value another resource parsed, or one built by hand |
| `ErrUnjudged` | patch's: a patch with findings given to a write without `Judge` |
| `ErrWriteScope` | A write's scope that reaches past the rows it writes: `Governance`, or `IncludeDeleted` on a create, an update or a soft delete |
| `ErrTooManyRows` | A multi-row write that reaches more rows than its `Limits.MaxRows` |
| `ErrConflictTarget` | An `OnConflict` target that names neither the key nor a declared `Unique` |
| `ErrCommitUnknown` | The one update error after which its writes may have been applied; a one-snapshot list's, which wrote nothing, may be run again |
| `ErrSerialization` | A transaction the database aborted for a concurrent one, which may be run again whole |
| `ErrNoTransaction` | A get with `ForUpdate` outside a transaction |
| `ErrBindOptionMissing` and `ErrBindOptionUndeclared` | A `Bind` not given a dependency its definition needs, or given one it does not declare |
| `ErrUnsupported` | quarryerr's: an operation the provider does not support, under a `*quarryerr.UnsupportedError` naming the provider and the operation |
| `ErrSnapshotIsolation` | A one-snapshot list in a transaction that takes a snapshot per statement |
| `ErrTableNotFound` | A table the database's catalog lacks |
| `ErrColumnNotFound` | A column a resource's statements name that its table lacks |
| `ErrConflict` | quarryerr's: a write a unique constraint or the key refused, under a `*quarryerr.ConstraintError` |
| `ErrCatalogUnchecked` | core's: a SQL builder called on CockroachDB before `Provider.Check` has read the resource's tables |

It holds `ErrTenantRequired`, `ErrTenantInvalid`, `ErrNoTarget`, `ErrUpdateBatchTargets` and `ErrProviderMismatch` too, whose causes [Operations](#operations) gives.

- Each is the engine's value, so `errors.Is` matches what the engine returns.
- `ErrCommitUnknown`, `ErrSerialization` and `ErrSnapshotIsolation` are `internal/backend`'s, where the transports raise them.
- The error types these come under (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.CatalogPanicError`, `quarryerr.UnsupportedError`, `quarryerr.BodyReadError`) and the error catalog (`quarryerr.Code`, `quarryerr.Error`, `quarryerr.Codes`) are `quarryerr`'s.

Patch parsers collect independent invalid values in order. Each declared enum/bounds failure carries `*patch.ConstraintError` with `Constraint` and `Limit`. `errors.As` still finds the first `*quarryerr.Error`. See [the complete patch error contract](docs/guides/patch-validation.md).

`quarryerr.Codes() []quarryerr.Code` exposes the application-independent error catalog, sorted, as [the error table](docs/reference/error-codes.md) lists it. Among its codes:

- E2067 is a malformed list parameter.
- E2078 is an unregistered resource answered 404.
- E2120 is a schema document that could not be encoded.
- E2121 is a view function that failed.

`*quarryerr.Error` carries the string code, path/index context, cause and HTTP status. A `Code` is an `errors.Is` target. Consumers map catalog metadata into their own error conventions. [Error handling and complete catalog](docs/reference/error-codes.md)

### What each package holds

- **`quarryplan`**
  - `List`, `Count`, `Facets`, `Get`, `Exists`, `Create`, `Replace`, `Update`, `UpdateBatch`, `Delete` and `Restore`, each over a `Resource`.
  - Their plans (`ListPlan`, `GetPlan`, `CreatePlan`, `ReplacePlan`, `UpdatePlan`, `UpdateBatchPlan`, `DeletePlan`), each with `Describe`.
  - `Page`, `PagePointers`, `IncludeQueries` and `ListQuery`.
  - The row scanners (`RowScanner`, `KeyScanner`, `ScanJSON`), the columns a statement selects (`Columns`, `ColumnNames`, `ColumnSQLType`) and `QueryStatement`.
- **`exchange`**
  - `Routes` is a resource's route table, one route per verb it declares.
  - `SchemaRoutes` is the discovery routes, and `SchemaRegistry` what they serve (`RegisterResource`, `RegisterResources`, `RegisterResourceViews`).
  - `Found` and `Problem` are the answers to a read and an error for a route of the application's own.
  - `Coded` is an error as the coded error a client is answered with: a parse error as it is and each store refusal as its code.
  - `Status`, entity-tags and conditional writes (`Tagger`, `Tag`, `Conditional`), `Prefer`, `ParseQuery`, views (`WithViews`).
- **`quarryhttp`**
  - `New`, `Mount` and `Handler`: exchange's routes on a `ServeMux`.
  - `Read` and `Send`: one request and its answer for a handler of the application's own.
  - `Fail`: the answer to an error no route answers, a failure no request is to blame for among them.
  - `WithCodec`: encodings beside JSON.
  - `WithJSONEncoder`: what writes JSON.
  - `WithErrorHandler` and `WithReporter`.
- **`quarrypgx`**
  - `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `Collation`, `ContainmentMaxValues`, `SettleTimeout`, `Retries`, `DefaultMaxAttempts`, `Observer`.
  - It sends a request's statements in pgx batches, and runs a transaction PostgreSQL aborts once unless given a `core.RetryPolicy`.
- **`quarrycrdb`**
  - `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `FollowerRead`, `ContainmentMaxValues`, `SettleTimeout`, `Retries`, `DefaultMaxAttempts`, `Observer`.
  - It runs a write or a one-snapshot list in a transaction of its own again after a serialization failure, and the list after a `COMMIT` whose outcome is unknown too.
- **`quarrysql`**
  - `Config`, `Open`, `Choice`, `Database`, `New`, `Tx`, `SettleTimeout`, `Observer`, `MinSQLiteVersion`, `CheckVersion`, `Register`, `RegisterOn`, `Functions`.
  - It holds the SQL functions plans compare decimals, bound an int or float path's number members and decide geo predicates through, registered with `modernc.org/sqlite`.
- **`core`**
  - Field and SQL types, schema generation, the parser limits and pointers.
  - The field walk every schema shares. Embedded structs are promoted as encoding/json promotes them. A field promoted through an unexported embedded pointer is neither scanned nor patched ([fields and embedding](docs/reference/struct-tags.md#fields-and-embedding)).
  - The transaction retry policy (`RetryPolicy`) and the providers' default bounds (`DefaultRetryBackoff`, `DefaultRetryBackoffMax`, `DefaultSettleTimeout`, `DefaultCatalogTimeout`).
- **`core/corevalue`**
  - `NormalizeScalar` and `NormalizeKey`: a request value's canonical form.
  - `CanonicalText` and `KeyText`.
  - `CompareCanonical`: the one order.
  - `Scalar`: a key type's value unboxed.
  - `StoredValue` and `StorageValue`: a Go value as the database holds and stores it.
  - `FormatTimestamp`, `CheckText`.
  - It imports `core` and `rowtype`, and neither imports it.
- **`rowtype`**
  - `Date`, `LocalTime`, `Interval`, `Inet`, `CIDR`, `MACAddr` and their parsers, each with one canonical text in JSON, text, SQL parameters and cursors.
  - It imports no other quarry package.
- **`quarryerr`**
  - The catalog: `Code`, `Codes`.
  - A refused request's `Error` and `NewError`.
  - A write's constraint violation: `ConstraintError`, `ErrConflict`.
  - The failures that are no request error: `StatementError`, `DeclarationError`, `EnumMismatchError`, `CatalogPanicError`, `UnsupportedError`, `BodyReadError`.
  - It imports nothing of the type model.
- **`client/quarryclient`**
  - It decodes lists with a POST fallback, page walks, facets, patches, schemas, coded errors, and the application's own routes through `Do`.
  - It is held to the recorded wire and the example server.

## Operations

- **Logs and metrics.** quarry is a library: it writes no logs or metrics.
- **Goroutines.** The one goroutine it starts is the catalog check's read, one per read and bounded by the catalog timeout. It runs apart from the request that started it so that it answers every request waiting on it ([the catalog check](docs/operations/catalog-check.md)).
- **Stages.** A provider opened with an observer (`quarrysql.Observer`, `quarrypgx.Observer`, `quarrycrdb.Observer`) reports each statement it runs, and each that begins or settles a transaction, as a stage ([observing stages](docs/operations/observability.md)). A stage is reported under its operation, its name and its relation (closed sets of constants, and the schema's relation fields). Its `Statement()` is the name a failure of it carries. The report holds its parameters' types and never their values, the rows it read or changed and its error.
- **Deadlines, pools and tracing.** A provider runs on the database handle the application or the provider's `Open` opened, under the request's context, so deadlines, pool limits and tracing are the application's ([quarrysql operations](quarrysql/README.md#operations), [quarrypgx operations](quarrypgx/README.md#operations), [quarrycrdb operations](quarrycrdb/README.md#operations), [quarryprovider operations](quarryprovider/README.md#operations)).

A provider's errors say whose fault a failure is.

**A `*quarryerr.Error` is the request's**, and so are the store's refusals `exchange.Coded` codes (E2093, E2098–E2101). Answer its code's status (`exchange.Status`) with its body ([error catalog](docs/reference/error-codes.md)). `exchange.Problem` does, and every route of `exchange.Routes` answers through it.

`ErrTenantUnbound` is coded too, as the server's failure: 500 E2122 with the catalog message alone. `exchange.Problem` answers it while returning the error beside the answer for the binding's reporter.

**A sentinel error is the server's.** Match them with `errors.Is`. None is the client's to fix, so a server answers them as its own failures.

| Sentinel | Cause |
|---|---|
| `ErrTenantRequired` | A tenant-scoped resource's plan built without `Scope.Tenant` |
| `ErrTenantUnbound` | A `Scope.Tenant` on a resource that declares neither `TenantColumn` nor `Global` |
| `ErrTenancyUndeclared` | A resource that declares neither, bound on a provider opened with `RequireTenancy` |
| `ErrTenantInvalid` | A `Scope.Tenant` the tenant column cannot hold |
| `ErrNoTarget` and `ErrKeyInvalid` | An update, a delete or a restore whose target names no key and no filter, or a key the key column cannot hold |
| `ErrKeyUnverified` | A write of a resource declared `UnverifiedKey` |
| `ErrKeyRepeated` | A get of a key more than one row has, where nothing holds the key unique |
| `ErrWriteScope` | An update or a create built with `Governance` or `IncludeDeleted` |
| `ErrForeign` | A request another resource parsed |
| `ErrUnjudged` | A patch parsed with `WithPatchFindings` that breaks constraints, given to a write without `Judge` |
| `ErrUpdateBatchTargets` | A batch whose locked rows did not match every key |
| `ErrCommitUnknown` | A `COMMIT` whose outcome is unknown. An update's may have been applied, so read before retrying. A one-snapshot list's wrote nothing, so the list may be run again as it is |
| `ErrSerialization` | A transaction the database aborted to keep transactions serializable. Nothing was kept, and the whole transaction may be run again |
| `ErrProviderMismatch` | A transaction or relation target of another provider |
| `exchange.ErrRegistered` | A schema name registered twice |
| `ErrUnsupported` | An operation the provider, or the resource's declaration, does not support. A `*quarryerr.UnsupportedError` names the provider and the operation where the provider is what refuses it |
| `ErrSnapshotIsolation` | A list that asks for one snapshot, `OneSnapshot`, in a transaction at `READ COMMITTED` |
| `ErrNoTransaction` | A locking get, `ForUpdate`, outside a transaction |

The sentinels of [filter](filter/README.md#operations) and [patch](patch/README.md#operations) are the server's too.

`exchange.Failure`, which a `quarryhttp` binding answers every error no route answers by, reads each as an answer with its catalog message alone ([failures](docs/guides/error-handling.md#failures)):

| Sentinel | Answer |
|---|---|
| `ErrCommitUnknown` | 500 E2129 |
| `ErrSerialization` | 503 E2128 with `Retry-After` |
| The rest | 500 E2130 |

**Two sentinels are the request's**, and each answers 404:

- `ErrNoSuchKey` is an item route's text that no key column can hold, which `ParseKey` read, so no row has that key.
- `ErrNotFound` is a get whose scope reaches no row with the key, which it does not tell from a key no row has.

**A `*quarryerr.StatementError` is a statement the database failed, or whose rows did not scan.** `Table` and `Statement` name it, for a log attribute or a metric label. The driver's error is its cause. `Statement` is one of:

- `page`, `count`, `facets`, `include <field>`, `expand <field>`, `query`, `current`, `conflict`, `lock`, `owner`, `relations`, `touch`, `reread`, `insert`, `delete`.
- The reads of the catalog: `catalog` and `constraints`.
- The wait for a pool's connection: `acquire`.
- `begin`, `snapshot`, `savepoint`, `release savepoint`, `rollback to savepoint`, `rollback`, `commit`.

`snapshot` is the check a one-snapshot list (`OneSnapshot`) makes that the transaction it runs in holds one snapshot.

**Every request is bounded** by the [parser limits](docs/reference/parser-options.md), and its cost by `MaxCost` ([query costs](docs/operations/limits.md)).

Open the provider and build each resource on it once, at startup, and share them ([concurrency and ownership](docs/operations/concurrency.md)). Close the database after the server has drained.

## Verification

```bash
go test -tags=unit -race ./...
go test -tags=integration -race ./...
```

Database setup, targeted examples, SDK checks, and benchmarks are in [Operations](docs/internals/verification.md). The module and its released dependencies resolve independently of the repository workspace. No local replacements are required.

The [server example](examples/server/README.md) and the [sqlc example](examples/sqlc/README.md) are modules outside the workspace that replace quarry with this working tree. Run `make quarry-example-check` from the repository root, or each one's own checks ([server](examples/server/README.md#verification), [sqlc](examples/sqlc/README.md#build-run-and-test)).

## Dependencies and security

The module uses MIT licensing and requires Go 1.27.

### Runtime dependencies

- The released `pkg/gowalker` module.
- [`quarry/client`](client/README.md).
- `github.com/evanphx/json-patch/v5` (JSON Patch application).
- `github.com/vmihailenco/msgpack/v5` (the cursor envelope).

UUIDs are the standard library's.

A program links only the providers it imports:

- The PostgreSQL and CockroachDB providers use pgx.
- The SQLite provider and functions use `modernc.org/sqlite`.
- The conformance fixture `filter/filtertest` uses `github.com/shopspring/decimal`.

The examples and the clients:

- The runnable [server example](examples/server/README.md) is a module of its own, so its CLI and configuration requirements (Kong and the released config and Kong provider modules) are not quarry's.
- So is the [sqlc example](examples/sqlc/README.md): sqlc is a build tool there, run at a pinned release, and its generated code needs only pgx and `database/sql`.
- The Go client and the published TypeScript SDK have no third-party runtime dependencies.

### The Go client and the wire

[`quarry/client`](client/README.md) is a module of its own, `github.com/ashtonian/quarry/client`, that requires nothing:

- A program that imports it lists that module alone in its module graph and links the standard library and that package (its release check fails on anything else).
- It imports no quarry package. This module requires it, and builds its typed queries (`Resource.Query`) and its schema documents with its types.
- The two release together, at one version, and across releases the wire holds them together.

The tests that hold the wire:

- The client's tests replay `testdata/sdk_wire.json`, the exchanges this module's handlers answered on every engine. Every answer decodes into the client's types and encodes back to the recorded JSON, and every request the client builds is the recorded one.
- Those exchanges are the corpus's `SDKWire` case (`internal/corpus/wire/wire.go`). Regenerate them with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`.
- `TestWireEnvelopes_MatchTheirBaseline` holds each envelope those exchanges show, its members and their JSON types, to `testdata/wire_envelopes.json`. A regeneration that adds a member records it with `go test -tags=unit -run TestWireEnvelopes ./internal/apitest/wire -update`.
- The client's tests record what the client builds for the filter and patch corpora in `testdata/client_requests.json`, which [`internal/apitest/wire/conformance_test.go`](internal/apitest/wire/conformance_test.go) reads as the server.

A change to either side that alters the wire fails the other side's tests in the same commit.

[`quarry/client/quarryclient`](client/quarryclient/README.md), the Go client that sends those requests, is a module of its own too. It requires the released `quarry/client` and `httpx` and no quarry server module (its release check fails on one). Its tests replay the same exchanges as a server, and the example server's tests drive it on every provider.

Of the library packages only `quarryhttp` imports `net/http`. `quarry`, `core`, `filter`, `patch` and the providers link no HTTP stack, so a server on another transport carries neither `net/http` nor `crypto/tls` for them (`TestTransportFreePackages_ImportNoNetHTTP` holds the first four).

### Versions

- Before v1, minor releases may change the Go API or grammar. Patch releases retain the published contract.
- Schema documents carry their own version, independent of module versions.
- The default PostgreSQL collation requires 17+. `CollationC` can compile for PostgreSQL 14–16, with matching index collation, but those versions are outside the CI matrix.
- The test matrix targets PostgreSQL 17/18, SQLite at the release [supported SQLite](quarrysql/README.md#supported-sqlite) names, which `quarrysql.New` checks when it opens a provider, and CockroachDB at the release [`quarrycrdb`'s versions](quarrycrdb/README.md#versions) name.

### Tenancy

A scope's tenant is never dropped. Each resource declares whose rows it holds, and the schema document states the declaration as `tenancy` ([tenancy](docs/guides/tenancy.md)). Each declaration answers each scope one way, on every verb and builder, before any statement runs:

| Resource | Scope names a tenant | Scope names none |
|---|---|---|
| `TenantColumn(c)` (`tenant`) | Held to the tenant | `ErrTenantRequired`, unless `Scope.Governance` |
| `Global()` (`global`) | Every row; the tenant binds where relations reach tenant columns | Every row |
| Neither (`none`) | `ErrTenantUnbound` (500 E2122), unless `Scope.Governance` | Every row |

A single-tenant application passes no tenant and declares neither. A multi-tenant one declares every resource, so one that leaves out `TenantColumn` fails its first scoped request instead of reaching every tenant's rows. Opened with `RequireTenancy()`, which each provider package has, its provider fails that resource at startup instead: `Bind`, `Model.Bind` and `New` refuse a resource that declares neither (`ErrTenancyUndeclared`).

### Security

Applications own authenticated scope and trusted SQL expressions. Cursors are opaque positions, not authorization credentials. Bound request size and complexity, propagate context deadlines through execution, and follow the [operations guide](docs/README.md) and [security policy](SECURITY.md).
