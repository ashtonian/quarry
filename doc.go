// Package quarry serves a resource API from a Go struct's tags: it parses a
// list's filters, sorts, pages, search and facets, and a write's create,
// replace and patch bodies, and runs them on SQLite (quarrysql), PostgreSQL
// (quarrypgx) or CockroachDB (quarrycrdb), one API on each, under a scope
// the server decides.
//
// # Declare a resource
//
// A row type's tags say what a client may filter, sort and write, and the
// column each field is stored in:
//
//	type Device struct {
//		ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
//		TenantID string `json:"tenant_id" db:"tenant_id"`
//		Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
//		Status   string `json:"status"    db:"status"    quarry:"filter,patch" enum:"active,offline"`
//	}
//
// Define declares the resource for the type and its table, checked with no
// database; its options (ResourceOption) declare the key, the tenant
// column, page sizes, timestamps, defaults and unique constraints.
// Definition.Bind builds the resource on a provider, the database the
// application's configuration names, and New does both in one call. Build
// each resource once at startup, then check what every resource declares
// against the database's catalog, so a schema behind the code fails
// startup rather than a request:
//
//	db, err := quarryprovider.Open(ctx, settings.Provider, quarrysql.Choice(settings.SQLite))
//	def, err := quarry.Define[Device]("devices", quarry.TenantColumn("tenant_id"))
//	devices, err := def.Bind(db.Provider())
//	err = db.Provider().Check(ctx)
//
// A Model relates definitions, declared in packages that need not import
// each other, and Model.Bind builds its members together (Of).
//
// # Serve requests
//
// Every request runs under a Scope: the tenant, the authorization policy
// and whether deleted rows count, which the server decides and the client
// never sends. A list parses its query string and reads a page; a get reads
// one row by key; a write parses its body and changes only the rows the
// scope reaches:
//
//	scope := quarry.Scope{Tenant: tenant}
//	req, err := devices.Table().ParseList(query)
//	page, err := devices.List(ctx, req, scope)
//	row, err := devices.Get(ctx, nil, quarry.Key{id}, scope)
//	create, err := devices.Table().ParseCreate(newDevice)
//	created, err := devices.Create(ctx, []*quarry.CreateRequest{create}, scope)
//	change, err := devices.Table().ParseMergePatch(body)
//	updated, err := devices.Update(ctx, change, quarry.ByID(id), scope)
//
// What a resource does that names no row type is its Table's
// (Resource.Table): the parsers, the schemas, the key and role columns, and
// Count, Exists and Facets. A Table is not generic, so it compiles once
// however many row types an application declares.
//
// quarrysql's Example_configuredProvider is the whole program. Replace
// writes a row whole, Delete and Restore remove and bring back rows, and a
// typed Query builds a list in Go whose fields the compiler checks. In runs
// a resource in a transaction, the provider's (Provider.Begin) or the
// application's own (quarrysql.Tx, quarrypgx.Tx, quarrycrdb.Tx).
//
// A request the client got wrong is a *quarryerr.Error with its code and path;
// what a caller branches on otherwise is a sentinel of this package
// (ErrNotFound, ErrConflict, ErrTenantRequired and the rest), matched with
// errors.Is. An operation the provider does not support, such as stemmed
// search on SQLite, is refused before anything runs (ErrUnsupported).
//
// # Where the rest is
//
//   - exchange serves a resource's routes as quarry's HTTP contract, and its
//     SchemaRegistry the schema documents a client discovers its fields from;
//     quarryhttp binds them to net/http, and quarryopenapi describes them as
//     an OpenAPI document.
//   - quarryplan compiles a request into the statements its provider would
//     run, without running them, for an application that runs the SQL
//     itself or composes it with its own.
//   - observe is what a provider reports to an observer of each statement
//     it runs, for logs, traces and metrics.
//   - quarryerr holds the error catalog (quarryerr.Error, quarryerr.Code)
//     and the error types of failures that are no request's fault
//     (quarryerr.StatementError, quarryerr.ConstraintError,
//     quarryerr.DeclarationError, quarryerr.UnsupportedError and the rest).
//   - core holds the type model a schema is generated from and its
//     configuration: field types, the schema generator and its naming
//     conventions, and the parsers' limits.
//   - rowtype holds the types a row field is declared with for a SQL
//     DATE, TIME, INTERVAL, INET, CIDR or MACADDR column.
//   - core/corevalue holds the rules every backend agrees on for a column's
//     values: a request value's canonical form, canonical text, the one
//     order, and the stored and storage forms.
//   - filter and patch parse and compile filters and patches alone, for an
//     application with no resource.
//   - quarryprovider opens the provider the configuration names, among those
//     the binary links.
package quarry
