package quarry

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// Resource is one table on the provider it runs on, typed by its row type
// T: it reads rows as T (Get, List, Query) and writes them from T (Create,
// Replace, Update, UpdateBatch, Delete, Restore) under a server-decided
// Scope. Everything about the resource that does not name T, its request
// grammar, schemas, columns and the reads that return no row, is its Table.
// Build one per type at startup, on the application's provider
// (Definition.Bind, or New); it is safe for concurrent use.
type Resource[T any] struct {
	table *Table
	// applier applies either patch schema's patches to a T.
	applier *patch.Applier[T]
}

// Table is everything about r that does not name its row type, the same
// value on every call.
func (r *Resource[T]) Table() *Table { return r.table }

// Table is a resource apart from its row type: its request grammar and
// identity on the provider it runs on. It holds the resource's key, tenant
// and soft-delete columns, its page bounds, and the filter, sort, search
// and patch schemas the row type's struct tags declare. It parses list
// requests (ParseList) and patches (ParsePatch) for the resource's typed
// reads and writes, and runs the reads that return no row under a Scope:
// Count, Exists and Facets. Its builds (quarryplan.List, quarryplan.Update)
// compile the same statements for a caller who wants the SQL.
//
// A Table is not generic so that its methods compile once. Go compiles a
// generic type's whole method set once for each type argument, promoted
// methods included, so a method on Resource that does not name T would cost
// every row type a function that differs from the last in nothing.
//
// Resource.Table returns a resource's Table. It is safe for concurrent use,
// and the tables of several row types can be held together, which their
// resources cannot.
type Table struct {
	handle
}

// handle names the embedded field. Embedding engine.Handle directly would
// promote an exported field named Handle that a caller could assign.
type handle = engine.Handle[engine.Resource]

// newTable wraps c, the core of a resource of any row type.
func newTable(c *engine.Core) *Table {
	table := &Table{handle: engine.Wrap(&engine.Resource{Core: c})}
	return table
}

// New builds the resource for T stored in table on provider p, for p's
// whole life: Define with the ResourceOptions among opts, then Bind with
// the BindOptions. Identifiers are declared here, never taken from a
// request: table and every column option must be SQL identifiers, and the
// columns must be T's (a `db` tag, or the snake-case field name). What the
// provider's dialect decides is decided here too: a computed column's
// expression (ReadExpr) the dialect refuses, or a column type the dialect
// stores as text no row scan decodes, fails construction.
func New[T any](p *Provider, table string, opts ...Option) (*Resource[T], error) {
	split := engine.SplitOptions(opts)
	def, err := Define[T](table, split.Declare...)
	if err != nil {
		return nil, err
	}
	r, err := def.Bind(p, split.Bind...)
	return r, err
}

// MustNew is New for declarations that cannot fail but for a
// programming error; it panics on a declaration error.
func MustNew[T any](p *Provider, table string, opts ...Option) *Resource[T] {
	r, err := New[T](p, table, opts...)
	if err != nil {
		panic(err)
	}
	return r
}

// Name is the table the resource reads.
func (t *Table) Name() string {
	name := engine.Of(t).Table()
	return name
}

// PrimaryKeyColumns are the key columns, in key order.
func (t *Table) PrimaryKeyColumns() []string {
	primaryKeyColumns := engine.Of(t).PrimaryKeyColumns()
	return primaryKeyColumns
}

// TenantColumnName is the column TenantColumn named; "" for a resource
// without one (Definition.TenantColumnName).
func (t *Table) TenantColumnName() string {
	tenantColumnName := engine.Of(t).TenantColumnName()
	return tenantColumnName
}

// DeletedColumnName is the column DeletedColumn named; "" for a resource
// whose deletes remove rows.
func (t *Table) DeletedColumnName() string {
	deletedColumnName := engine.Of(t).DeletedColumnName()
	return deletedColumnName
}

// CreatedAtColumnName is the column CreatedAt named; "" for a resource
// that keeps no creation stamp.
func (t *Table) CreatedAtColumnName() string {
	createdAtColumnName := engine.Of(t).CreatedAtColumnName()
	return createdAtColumnName
}

// UpdatedAtColumnName is the column UpdatedAt named; "" for a resource
// that keeps no update stamp.
func (t *Table) UpdatedAtColumnName() string {
	updatedAtColumnName := engine.Of(t).UpdatedAtColumnName()
	return updatedAtColumnName
}

// VersionColumnName is the column VersionColumn named; "" for a resource
// that keeps no version.
func (t *Table) VersionColumnName() string {
	versionColumnName := engine.Of(t).VersionColumnName()
	return versionColumnName
}

// Key reads the row's key from a model value or a pointer to one.
func (t *Table) Key(item any) (Key, error) {
	key, err := engine.Of(t).Key(item)
	return key, err
}

// WithPaths returns a view of r for one request with decls declared as JSON
// paths — filterable, and sortable or facetable as each declares — leaving
// r and its other requests unchanged. A tenant's custom fields are declared
// this way; the view parses, lists and updates like r, with r's relations.
// A path into a computed column (ReadExpr) is refused: it reads a stored
// document. IsViewOf tells r's views from every other resource.
func (r *Resource[T]) WithPaths(decls ...filter.PathDecl) (*Resource[T], error) {
	view, err := engine.Of(r.table).Core.WithPaths(decls)
	if err != nil {
		return nil, err
	}
	resource := &Resource[T]{table: newTable(view), applier: r.applier}
	return resource, nil
}

// IsViewOf reports whether r is base or a view of it (WithPaths, In): the
// one resource base was built as, seen as a request or a transaction sees
// it. Code that keeps state for a resource checks one it is handed this way
// before running a request on it. Views of one resource, and views of its
// views, are views of each other. Any other resource is not, even one over
// base's table on its provider: another declaration, whose options may
// differ, or the same Definition bound again. It is false when r or base is
// nil.
func (r *Resource[T]) IsViewOf(base *Resource[T]) bool {
	if r == nil || base == nil {
		return false
	}
	isView := engine.Of(r.table).IsViewOf(engine.Of(base.table))
	return isView
}

// generateSchemas generates the filter, sort, search, patch and create
// schemas T's struct tags declare, the create schema holding the fields of
// createKeys too.
func generateSchemas[T any](gen *core.SchemaGenerator, createKeys []string) (engine.Schemas, error) {
	var (
		s   engine.Schemas
		err error
	)
	s.Filter, err = filter.GenerateFilterSchema[T](gen)
	if err != nil {
		err = fmt.Errorf("creating filter schema: %w", err)
		return engine.Schemas{}, err
	}
	s.Patch, err = patch.GeneratePatchSchema[T](gen)
	if err != nil {
		err = fmt.Errorf("creating patch schema: %w", err)
		return engine.Schemas{}, err
	}
	s.ServerPatch, err = patch.GenerateServerPatchSchema[T](gen)
	if err != nil {
		err = fmt.Errorf("creating server patch schema: %w", err)
		return engine.Schemas{}, err
	}
	s.Create, err = patch.GenerateCreateSchema[T](gen, createKeys...)
	if err != nil {
		err = fmt.Errorf("creating create schema: %w", err)
		return engine.Schemas{}, err
	}
	s.Sort, err = filter.GenerateSortSchema[T](gen)
	if err != nil {
		err = fmt.Errorf("generating sort schema: %w", err)
		return engine.Schemas{}, err
	}
	s.Search, err = filter.GenerateSearchSchema[T](gen)
	if err != nil {
		err = fmt.Errorf("creating search schema: %w", err)
		return engine.Schemas{}, err
	}
	return s, nil
}

// FilterSchema returns a copy of the filter schema: changing it changes
// nothing the resource parses. Customize the schemas when the resource is
// built (CustomizeSchemas).
func (t *Table) FilterSchema() *filter.ResourceSchema {
	schema := engine.Of(t).FilterSchema()
	return schema
}

// PatchSchema returns a copy of the patch schema; see FilterSchema.
func (t *Table) PatchSchema() *patch.PatchSchema {
	schema := engine.Of(t).PatchSchema()
	return schema
}

// ServerPatchSchema returns a copy of the schema of the server's own writes:
// the patch schema's paths and the `quarry:"server"` fields. Build a patch
// against it only for a write the server makes, never from a request.
func (t *Table) ServerPatchSchema() *patch.PatchSchema {
	schema := engine.Of(t).ServerPatchSchema()
	return schema
}

// SortSchema returns a copy of the sort schema; see FilterSchema.
func (t *Table) SortSchema() *filter.SortSchema {
	schema := engine.Of(t).SortSchema()
	return schema
}

// SearchSchema returns a copy of the search schema, nil when T has no
// search fields; see FilterSchema.
func (t *Table) SearchSchema() *filter.SearchSchema {
	schema := engine.Of(t).SearchSchema()
	return schema
}

// Provider is the provider the resource was built on (New).
func (t *Table) Provider() *Provider {
	provider := engine.Of(t).Provider()
	converted := (*Provider)(provider)
	return converted
}

// In is r scoped to tx: its reads (Get, GetPartial, GetMany, List,
// ListPartial, Facets, Count, Exists, quarryplan.QueryStatement) and writes
// (Create, Update, UpdateBatch, Replace, Delete, Restore) run in tx, so
// several operations, on several resources, commit or roll back together,
// with the application's own SQL in the same transaction (quarrysql.Tx,
// quarrypgx.Tx; docs/sqlc.md). A write in tx runs under a savepoint: one
// that fails leaves tx as it was and usable, but for an ErrSerialization on
// CockroachDB once tx has read or written, when the database has aborted tx
// whole and refused the rollback to the savepoint, which the error joins:
// roll tx back (quarrycrdb). The scoped resource is a view (as WithPaths
// is), a value for the transaction's life: it parses and builds as r does,
// declares no relation and is no relation's target. A transaction another
// provider began (Provider.Begin), or a wrapped one of another kind of
// provider, is ErrProviderMismatch; a wrapped transaction of the right kind
// must be on r's database, which its driver cannot tell.
func (r *Resource[T]) In(tx *Tx) (*Resource[T], error) {
	scoped, err := engine.Of(r.table).Core.In((*engine.Tx)(tx))
	if err != nil {
		return nil, err
	}
	resource := &Resource[T]{table: newTable(scoped), applier: r.applier}
	return resource, nil
}

// Operations are the verbs the resource serves a client (Operations), in
// the order its schema document lists them.
func (t *Table) Operations() []Operation {
	operations := engine.Of(t).Operations()
	return operations
}
