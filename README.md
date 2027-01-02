# quarry

Quarry turns a Go struct into a resource API on SQLite, PostgreSQL or CockroachDB. It is for services that let clients filter, sort, page and patch rows, and want those requests validated and compiled to SQL instead of written by hand. It does three things:

- **Parses** filters, sorts, pagination, search, facets, relations, patches, and create and replace bodies, from the struct's tags.
- **Runs** a resource's lists, gets, creates, replaces, updates, deletes and restores as parameterized SQL in the provider's dialect.
- **Serves** them as one HTTP contract that a Go and a TypeScript client call.

The third is a product of its own, for an application that mounts it: `exchange` and its bindings, the OpenAPI document, `quarrygen` and the two clients. What such an application needs decides what is built there, and the [example server](examples/server/README.md) is its first consumer. An application with an HTTP layer of its own uses the first two without it.

Your application owns its schema, authorization, the scope each request runs under, and any transaction it shares with quarry. Keep hand-written SQL for workflows that need a different query model.

## Quick start

Requires Go 1.27 or later. Install quarry with the module of the provider it runs on:

```bash
go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrysql@latest
```

Open a provider, declare each resource on it once, then serve each request under the server's scope. This complete program runs on an in-memory SQLite database and needs no server.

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

- **`quarry.Scope`** carries what the server decides: tenant, authorization policy, governance, deleted-row visibility. It never comes from the request. The list and the update reach the tenant's live rows alone, so another tenant's `d5` is not found.
- **`List`** reads the page with its cursors and, when the request asks, its total, facets, includes and expanded related rows.
- **`Update`** applies a patch with its relation changes in one transaction, and reports the rows it changed apart from the rows it left ([update rows](docs/guides/updates.md)).
- **`Provider.Check`**, called once the resources are built, checks what they declare against the database's catalog, as `database/sql`'s `Ping` checks a connection. A declaration the schema contradicts fails startup rather than a request ([the catalog check](docs/operations/catalog-check.md)).

The program is quarrysql's `Example_quickStart`, which its tests run.

Next:

- **Another database.** PostgreSQL is the `quarry/quarrypgx` module and CockroachDB `quarry/quarrycrdb`. A service that picks one from its configuration links each and calls `quarryprovider.Open(ctx, cfg.Provider, quarrysql.Choice(cfg.SQLite), quarrypgx.Choice(cfg.Postgres), quarrycrdb.Choice(cfg.CockroachDB))`. A binary carries the drivers of the providers it passes, and no other ([providers](docs/reference/providers.md), [`quarryprovider`](quarryprovider/README.md)).
- **Configuration.** A setting the `Config` leaves zero takes its default, so the DSN is all the quick start sets ([quarrysql's configuration](quarrysql/README.md#configuration)). A service loads the same `Config` with [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md), whose tag defaults are those defaults.
- **The SQL.** `quarryplan.List(devices.Table(), req, scope)` returns the SQL a request compiles to without running it ([`quarryplan`](quarryplan/README.md)).
- **A complete server.** The [example server](examples/server/README.md) declares its resources once and serves them under an authenticated tenant scope, on whichever provider its settings name.

## What it does

| To | Read |
|---|---|
| Declare a resource, its keys and who writes each field | [Declare a resource](docs/guides/declare-a-resource.md), [keys](docs/guides/keys.md), [rules for writes](docs/guides/write-rules.md) |
| List, page, get and count rows | [List and page rows](docs/guides/lists.md), [get, count and check rows](docs/guides/gets.md) |
| Filter by any field, a JSON document's members or related rows | [Filter grammar](docs/reference/filter-grammar.md), [JSON documents](docs/guides/json-documents.md), [related rows](docs/guides/related-rows.md) |
| Search, facet, group and aggregate | [Search and facets](docs/guides/search-and-facets.md), [groups and aggregates](docs/guides/groups-and-aggregates.md) |
| Create, replace, patch, update and delete rows | [Creates](docs/guides/creates.md), [replaces](docs/guides/replaces.md), [patches](docs/guides/patches.md), [updates](docs/guides/updates.md), [deletes](docs/guides/deletes.md) |
| Hold every request to a tenant and a policy | [Tenancy](docs/guides/tenancy.md), [server policies](docs/guides/policies.md) |
| Relate resources | [Declare relations](docs/guides/relations.md), [pair tables](docs/guides/pair-tables.md) |
| Share a transaction with your own SQL | [Transactions](docs/guides/transactions.md), [concurrent writes](docs/guides/write-concurrency.md), [sqlc](docs/guides/sqlc.md) |
| Serve over HTTP and answer errors | [Serve over HTTP](docs/guides/serve-over-http.md), [handle errors](docs/guides/error-handling.md) |
| Call the API from TypeScript or Go | [Clients](docs/guides/clients.md), [typed queries in Go](docs/guides/typed-queries.md) |
| Run it in production | [Run quarry in production](docs/operations/overview.md) |

[Find the entry point](docs/reference/entry-points.md) names the function for each need.

## Providers

A resource runs on one provider, chosen at startup, with one API on each. They are alternatives, never layered or run side by side.

| Provider | Module | Opened by |
|---|---|---|
| SQLite | [`quarrysql`](quarrysql/README.md) | `quarrysql.Open`, or `quarrysql.New` on a `*sql.DB` |
| PostgreSQL | [`quarrypgx`](quarrypgx/README.md) | `quarrypgx.Open`, or `quarrypgx.New` on a `*pgxpool.Pool` |
| CockroachDB | [`quarrycrdb`](quarrycrdb/README.md) | `quarrycrdb.Open`, or `quarrycrdb.New` on a `*pgxpool.Pool` |

[Providers](docs/reference/providers.md) compares them, and the [capability matrix](docs/reference/capabilities.md) shows what each does with every kind of request.

## Documentation

The [documentation index](docs/README.md) lists every page. Start points:

- **Guides:** one task per page, from [declaring a resource](docs/guides/declare-a-resource.md) to [serving it over HTTP](docs/guides/serve-over-http.md).
- **Reference:** [options](docs/reference/options.md), [struct tags](docs/reference/struct-tags.md), [parser limits](docs/reference/parser-options.md), [error codes](docs/reference/error-codes.md).
- **Operations:** [running quarry in production](docs/operations/overview.md), [failure modes](docs/operations/failure-modes.md), [server errors](docs/operations/server-errors.md).
- **Coming from another tool:** [PostgREST, django-filter, ent and sqlc mapped to quarry](docs/reference/grammar-mapping.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry).
- **Internals:** [architecture](docs/internals/architecture.md) and the [detailed code map](docs/internals/code-map.md).

## Packages

| Package | What it is |
|---|---|
| `quarry` | Resources, definitions, models, scopes and the verbs a resource runs |
| [`quarryplan`](quarryplan/README.md) | A request compiled into the statements its provider would run, without running them |
| [`exchange`](exchange/README.md) | The HTTP contract with no HTTP stack |
| [`exchange/rowtag`](exchange/rowtag/README.md) | The taggers that name a row's state for `ETag` and conditional writes |
| [`exchange/exchangetest`](exchange/exchangetest/README.md) | Recorded exchanges replayed through any binding, in any encoding |
| [`quarryhttp`](quarryhttp/README.md) | The `net/http` binding |
| [`quarryopenapi`](quarryopenapi/README.md) | The routes as an OpenAPI 3.1 document |
| [`quarryprovider`](quarryprovider/README.md) | Opens the one provider the configuration names |
| [`quarryconfig`](quarryconfig/README.md) | The settings the PostgreSQL and CockroachDB providers' `Config` share |
| [`quarrysql`](quarrysql/README.md) | The SQLite provider. A module of its own |
| [`quarrypgx`](quarrypgx/README.md) | The PostgreSQL provider. A module of its own |
| [`quarrycrdb`](quarrycrdb/README.md) | The CockroachDB provider. A module of its own |
| [`core`](core/README.md) | The type model and its configuration |
| [`core/corevalue`](core/corevalue/README.md) | The rules every backend agrees on for a column's value |
| [`quarrybind`](quarrybind/README.md) | Generators of UUIDv7 and UUIDv4 keys and a default of the write's instant, for `Bind` |
| [`quarryfield`](quarryfield/README.md) | A row's fields declared in code instead of struct tags |
| [`rowtype`](rowtype/README.md) | Field types for SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns |
| [`quarryerr`](quarryerr/README.md) | The errors quarry returns and their codes |
| [`observe`](observe/README.md) | What a provider reports of each stage it runs, and several observers as one |
| [`quarryslog`](quarryslog/README.md) | An observer that logs each stage through `log/slog`. A module of its own |
| [`quarryprom`](quarryprom/README.md) | An observer that measures each stage with Prometheus. A module of its own |
| [`quarryotel`](quarryotel/README.md) | An observer that traces each stage with OpenTelemetry. A module of its own |
| [`filter`](filter/README.md) | The query grammar: filters, sorts, cursors, facets, search, relation predicates, policy constraints |
| [`filter/filtersql`](filter/filtersql/README.md) | The SQL builders |
| [`filter/filtermem`](filter/filtermem/README.md) | The reference evaluator for rows held in memory |
| [`filter/filtertest`](filter/filtertest/README.md) | The conformance fixture every filter backend runs |
| [`patch`](patch/README.md) | The patch grammar: validation, patch policy, and the update a patch makes of a row |
| [`patch/patchsql`](patch/patchsql/README.md) | The SQL of a patch's update: SET clauses and relation statements |
| [`quarrygen`](quarrygen/README.md) | Generates typed query handles from served schema documents |
| [`client`](client/README.md) | Go request builders and answer types, standard library only. A module of its own |
| [`client/quarryclient`](client/quarryclient/README.md) | The Go client that sends those requests. A module of its own |
| [`sdk/ts`](sdk/ts/README.md) | The TypeScript SDK |
| [`examples/server`](examples/server/README.md) | A runnable, tenant-scoped product API on any provider |
| [`examples/sqlc`](examples/sqlc/README.md) | quarry and sqlc in one application |
| [`internal/`](internal/README.md) | The implementation, which no code outside the module imports |

The provider modules and the Go client release with quarry at one version.

## Requirements and versions

- **Go 1.27** or later. The licence is [MIT](LICENSE).
- **Before v1**, minor releases may change the Go API or the grammar. Patch releases keep the published contract.
- **Schema documents** carry their own version, independent of module versions.
- **PostgreSQL 19**, in a database encoded UTF8 ([supported PostgreSQL](docs/reference/postgresql.md#supported-postgresql)).
- **The test matrix** is PostgreSQL 19, the SQLite release [supported SQLite](docs/reference/sqlite.md#supported-sqlite) names, which `quarrysql.New` checks when it opens a provider, and the CockroachDB release [`quarrycrdb`'s versions](docs/reference/cockroachdb.md#supported-cockroachdb) name.

## Dependencies

- The released `pkg/gowalker` module.
- [`quarry/client`](client/README.md), which requires nothing but the standard library.
- `github.com/evanphx/json-patch/v5`, for JSON Patch application.
- `github.com/vmihailenco/msgpack/v5`, for the cursor envelope.

A program links only the providers it imports: the PostgreSQL and CockroachDB providers use pgx, and the SQLite provider uses `modernc.org/sqlite`. The conformance fixture `filter/filtertest` uses `github.com/shopspring/decimal`. UUIDs are the standard library's.

The [server example](examples/server/README.md) and the [sqlc example](examples/sqlc/README.md) are modules of their own, so their requirements (Kong and the released config modules; sqlc as a pinned build tool) are not quarry's. The Go client and the published TypeScript SDK have no third-party runtime dependencies. Of the library packages only `quarryhttp` imports `net/http` ([the client and the wire](docs/internals/wire.md)).

## Security

Applications own authenticated scope and trusted SQL expressions. Cursors are opaque positions, not authorization credentials. Bound request size and complexity, and propagate context deadlines through execution. See [trust boundaries](docs/operations/trust-boundaries.md) and the [security policy](SECURITY.md).

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) covers the development loop and the checks a change must pass.

## Code map

The root package. Each other package's README maps its own files, and the [detailed code map](docs/internals/code-map.md) says what each file declares.

| File | Holds |
|---|---|
| [`definition.go`](definition.go) | `Definition[T]`, `Define`, `Bind` and `Declaration`: a resource's declaration apart from any provider |
| [`resource.go`](resource.go) | `Resource[T]`, a resource typed by its row; `Table`, everything about it that names no row type; `New[T]` and `MustNew` |
| [`options.go`](options.go) | `ResourceOption` and the resource options |
| [`relation.go`](relation.go) | `Relation`, its options and delete rules |
| [`model.go`](model.go) | `Model`, `NewModel` and `Related`: relations declared over definitions with no provider |
| [`scope.go`](scope.go) | `Scope`, the rows a request reaches; `Key`; `Operation` |
| [`parse.go`](parse.go) | `Table`'s parsers and the sealed requests they return |
| [`patch.go`](patch.go) | Patch parsing and typed patch application |
| [`query.go`](query.go) | `Query` and its methods |
| [`read.go`](read.go) | What a resource reads on its provider |
| [`write.go`](write.go) | What a resource writes |
| [`groups.go`](groups.go) | `Groups[T]`: writes of a filter's rows a bounded group at a time |
| [`provider.go`](provider.go) | `Provider`, the database a resource runs on, and `Tx` |
| [`errors.go`](errors.go) | Every sentinel a caller branches on |
| [`cmd/quarrygen/main.go`](cmd/quarrygen/main.go) | The `quarrygen` command |
| [`tools/ci_api_surface.go`](tools/ci_api_surface.go) | A program `make api-check` runs: the internal types a module's importable packages export, held to the module's last release |
