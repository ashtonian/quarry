package quarry

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// Resource is one table's request grammar and identity on the provider it
// runs on: its key, tenant and soft-delete columns, its page bounds, and the
// filter, sort, search and patch schemas T's struct tags declare. It parses
// list requests (ParseList) and patches (ParsePatch), and runs them under a
// server-decided Scope on its provider's database: a page (List), facet
// counts (Facets) and updates (Update, UpdateBatch). Its builds
// (quarryplan.List, quarryplan.Update) compile the same statements for a
// caller who wants the SQL. Build one per type at startup, on the
// application's provider (Definition.Bind, or New); it is safe for
// concurrent use.
type Resource[T any] struct {
	resourceAPI
	// applier applies either patch schema's patches to a T.
	applier *patch.Applier[T]
}

// handle names the embedded field. Embedding engine.Handle directly would
// promote an exported field named Handle that a caller could assign.
type handle = engine.Handle[engine.Resource]

// resourceAPI is Resource's methods that need no T: its parsers, builders
// and descriptions, each a forward to the resource's engine value. Go
// compiles every method in a generic type's method set once for each type
// argument, promoted ones included, so Resource embeds this, whose methods
// are those alone: each row type compiles a jump to each method here and
// nothing of the engine's, which compile once (#545).
type resourceAPI struct {
	handle
}

// newResourceAPI wraps c, the core of a resource of any row type.
func newResourceAPI(c *engine.Core) resourceAPI {
	api := resourceAPI{handle: engine.Wrap(&engine.Resource{Core: c})}
	return api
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

// Table is the table the resource reads.
func (a *resourceAPI) Table() string {
	table := engine.Of(a).Table()
	return table
}

// PrimaryKeyColumns are the key columns, in key order.
func (a *resourceAPI) PrimaryKeyColumns() []string {
	primaryKeyColumns := engine.Of(a).PrimaryKeyColumns()
	return primaryKeyColumns
}

// TenantColumnName is the column TenantColumn named; "" for a resource
// without one (Definition.TenantColumnName).
func (a *resourceAPI) TenantColumnName() string {
	tenantColumnName := engine.Of(a).TenantColumnName()
	return tenantColumnName
}

// DeletedColumnName is the column DeletedColumn named; "" for a resource
// whose deletes remove rows.
func (a *resourceAPI) DeletedColumnName() string {
	deletedColumnName := engine.Of(a).DeletedColumnName()
	return deletedColumnName
}

// CreatedAtColumnName is the column CreatedAt named; "" for a resource
// that keeps no creation stamp.
func (a *resourceAPI) CreatedAtColumnName() string {
	createdAtColumnName := engine.Of(a).CreatedAtColumnName()
	return createdAtColumnName
}

// UpdatedAtColumnName is the column UpdatedAt named; "" for a resource
// that keeps no update stamp.
func (a *resourceAPI) UpdatedAtColumnName() string {
	updatedAtColumnName := engine.Of(a).UpdatedAtColumnName()
	return updatedAtColumnName
}

// VersionColumnName is the column VersionColumn named; "" for a resource
// that keeps no version.
func (a *resourceAPI) VersionColumnName() string {
	versionColumnName := engine.Of(a).VersionColumnName()
	return versionColumnName
}

// Key reads the row's key from a model value or a pointer to one.
func (a *resourceAPI) Key(item any) (Key, error) {
	key, err := engine.Of(a).Key(item)
	return key, err
}

// WithPaths returns a view of r for one request with decls declared as JSON
// paths — filterable, and sortable or facetable as each declares — leaving
// r and its other requests unchanged. A tenant's custom fields are declared
// this way; the view parses, lists and updates like r, with r's relations.
// A path into a computed column (ReadExpr) is refused: it reads a stored
// document.
func (r *Resource[T]) WithPaths(decls ...filter.PathDecl) (*Resource[T], error) {
	view, err := engine.Of(r).Core.WithPaths(decls)
	if err != nil {
		return nil, err
	}
	resource := &Resource[T]{resourceAPI: newResourceAPI(view), applier: r.applier}
	return resource, nil
}

// IsViewOf reports whether r is base or a view of it (WithPaths, In): the
// one declaration base was built with, seen as one request sees it.
func (r *Resource[T]) IsViewOf(base *Resource[T]) bool {
	if r == nil || base == nil {
		return false
	}
	// A view shares its base's patch schemas, so the pointer tells base's
	// views from another resource over its table.
	c := engine.Of(r).Core
	baseCore := engine.Of(base).Core
	same := c.Table == baseCore.Table && c.PatchSchema == baseCore.PatchSchema
	return same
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
func (a *resourceAPI) FilterSchema() *filter.ResourceSchema {
	schema := engine.Of(a).FilterSchema()
	return schema
}

// PatchSchema returns a copy of the patch schema; see FilterSchema.
func (a *resourceAPI) PatchSchema() *patch.PatchSchema {
	schema := engine.Of(a).PatchSchema()
	return schema
}

// ServerPatchSchema returns a copy of the schema of the server's own writes:
// the patch schema's paths and the `quarry:"server"` fields. Build a patch
// against it only for a write the server makes, never from a request.
func (a *resourceAPI) ServerPatchSchema() *patch.PatchSchema {
	schema := engine.Of(a).ServerPatchSchema()
	return schema
}

// SortSchema returns a copy of the sort schema; see FilterSchema.
func (a *resourceAPI) SortSchema() *filter.SortSchema {
	schema := engine.Of(a).SortSchema()
	return schema
}

// SearchSchema returns a copy of the search schema, nil when T has no
// search fields; see FilterSchema.
func (a *resourceAPI) SearchSchema() *filter.SearchSchema {
	schema := engine.Of(a).SearchSchema()
	return schema
}

// Provider is the provider the resource was built on (New).
func (a *resourceAPI) Provider() *Provider {
	provider := engine.Of(a).Provider()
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
	scoped, err := engine.Of(r).Core.In((*engine.Tx)(tx))
	if err != nil {
		return nil, err
	}
	resource := &Resource[T]{resourceAPI: newResourceAPI(scoped), applier: r.applier}
	return resource, nil
}

// Operations are the verbs the resource serves a client (Operations), in
// the order its schema document lists them.
func (a *resourceAPI) Operations() []Operation {
	operations := engine.Of(a).Operations()
	return operations
}

// ListBodyLimit is the most bytes ParseListBody reads of a list body
// (core.ParserConfig.ListBodyLimit); a longer one is E2063.
func (a *resourceAPI) ListBodyLimit() int {
	listBodyLimit := engine.Of(a).ListBodyLimit()
	return listBodyLimit
}

// WriteBodyLimit is the most bytes a create, replace or patch body is read
// to (core.ParserConfig.PatchBodyLimit); a longer one is E2063. A binding
// that reads a body whole before quarry does, to transcode it from another
// encoding, bounds its read by these.
func (a *resourceAPI) WriteBodyLimit() int {
	writeBodyLimit := engine.Of(a).WriteBodyLimit()
	return writeBodyLimit
}

// WritableRelations are the names of the many-to-many relations a patch
// changes the memberships of (Writable), sorted.
func (a *resourceAPI) WritableRelations() []string {
	writableRelations := engine.Of(a).WritableRelations()
	return writableRelations
}

// ColumnValue is item's value of column: its field's value as a write
// binds it. A column the resource does not hold is an error.
func (r *Resource[T]) ColumnValue(item T, column string) (any, error) {
	v, err := engine.Of(r).Core.ColumnValue(reflect.ValueOf(item), column)
	return v, err
}

// StateOption configures AppendState.
type StateOption = engine.StateOption

// OmitServerFields leaves the columns of fields tagged quarry:"server" out
// of AppendState, for a tag that a change confined to them must not move
// (rowtag.ExcludeServerFields).
func OmitServerFields() StateOption {
	option := engine.OmitServerFields()
	return option
}

// AppendState appends item's state to dst: each column a get answers (the
// columns the resource reads whose field encodes as a JSON member), in
// column order, as its name and its stored text, the text two values have
// in common exactly when the column holds them equal (a timestamp's
// instant, a number's value, a document whatever its member order and
// spacing; Replace compares values so). Two rows a database holds alike
// append the same bytes on every provider, so a digest of them names the
// row's state (quarry/exchange/rowtag). Each part is length-prefixed, so
// no two states append the same bytes. OmitServerFields leaves out the
// columns of fields tagged quarry:"server". The encoding may change in any
// release.
func (r *Resource[T]) AppendState(dst []byte, item T, opts ...StateOption) ([]byte, error) {
	var cfg engine.StateConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	state, err := engine.Of(r).Core.AppendState(dst, reflect.ValueOf(item), cfg)
	return state, err
}
