package quarry

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
)

// Definition is a resource's declaration apart from any provider, typed by
// its row type T: Bind builds the resource on a provider, with the
// dependencies the application chooses (BindOption). Everything else about
// what it declares names no T and is its Declaration: its table, the
// schemas T's struct tags declare and every ResourceOption. A declaration
// needs no database and holds no dependency, so it can live in the
// resource's package and be checked when the program starts, and a tool
// that reads its schema document (Declaration.Schema), such as a client
// generator, opens none. A definition declares no relation: a Model
// declares relations over definitions, and binds them together. A
// definition is immutable and safe for concurrent use: each resource bound
// from it, on one provider or on several as tests bind them, holds schemas
// and dependencies of its own.
type Definition[T any] struct {
	decl *Declaration
}

// Declaration is everything a Definition declares that does not name its
// row type, the same value on every call; nil for a nil d, which a model
// refuses as an owner or a target.
func (d *Definition[T]) Declaration() *Declaration {
	if d == nil {
		return nil
	}
	return d.decl
}

// Declaration is a definition apart from its row type: the table it
// declares, its row's Go type, the columns its options name and its schema
// documents. It is a relation's target and a Model's member
// (AnyDefinition), so the declarations of several row types can be held
// together, which their definitions cannot.
//
// A Declaration is not generic so that its methods compile once: Go
// compiles a generic type's whole method set once for each type argument,
// so a method on Definition that does not name T would cost every row type
// a function that differs from the last in nothing.
type Declaration struct {
	// def is what a model and a relation read of the definition: its
	// declaration, d itself and how a core bound from it becomes a
	// *Resource[T].
	def *engine.Definition
	// doc caches the definition's schema document (Schema).
	doc *engine.DocumentCache
}

// Declaration is d: a declaration is the definition of any row type its
// Definition is (AnyDefinition).
func (d *Declaration) Declaration() *Declaration { return d }

// Define declares the resource for T stored in table: New without a
// provider. It runs every check New runs that needs none: table and every
// column option are SQL identifiers and the columns T's (a `db` tag, or the
// snake-case field name); T's struct tags and the schemas they generate;
// the options, each against the others; and the read set and what it must
// hold (ReadColumns). What a provider decides is Bind's, and so are the
// dependencies with effects (BindOption): Define refuses parser options
// that set the clock, which is WithClock's.
func Define[T any](table string, opts ...ResourceOption) (*Definition[T], error) {
	declaration, err := declare(table, reflect.TypeFor[T](), opts)
	if err != nil {
		return nil, err
	}
	// What a declaration holds of T: how a row is wrapped under a field
	// mask, and the one place a core becomes a *Resource[T], which Bind and
	// a model's bound resources both call.
	declaration.def.Decl.PartialRow = partialRowOf[T]
	declaration.def.ResourceOf = resourceOf[T]
	d := &Definition[T]{decl: declaration}
	return d, nil
}

// declare is Define apart from T, which rowType is.
func declare(table string, rowType reflect.Type, opts []ResourceOption) (*Declaration, error) {
	decl, err := engine.Define(table, rowType, opts)
	if err != nil {
		return nil, err
	}
	declaration := &Declaration{doc: engine.NewDocumentCache()}
	declaration.def = &engine.Definition{Decl: decl, Root: declaration}
	return declaration, nil
}

// resourceOf is the *Resource[T] of c.
func resourceOf[T any](c *engine.Core) any {
	r := &Resource[T]{table: newTable(c)}
	return r
}

// MustDefine is Define for a declaration that cannot fail but for a
// programming error, such as one in a package-level variable; it panics
// with Define's error.
func MustDefine[T any](table string, opts ...ResourceOption) *Definition[T] {
	def, err := Define[T](table, opts...)
	if err != nil {
		panic(err)
	}
	return def
}

// Bind builds the resource d declares on provider p, for p's whole life,
// with the dependencies opts give it: the key generator GeneratedKeys and
// ClientOrGeneratedKeys need (WithKeyGenerator), the function of each
// GeneratedDefault column (WithDefaultFunc) and the clock (WithClock). It
// refuses an option d needs and is not given (ErrBindOptionMissing), one d
// does not declare (ErrBindOptionUndeclared), and one given twice or given
// nil. It runs the checks that need the provider: a computed column's
// expression (ReadExpr) the dialect refuses, a key or facet the dialect
// cannot compare, a column type it stores as text no row scan decodes, and
// stemmed search (SearchLanguage) on SQLite (ErrUnsupported).
func (d *Definition[T]) Bind(p *Provider, opts ...BindOption) (*Resource[T], error) {
	bound, err := d.decl.bind(p, opts)
	if err != nil {
		return nil, err
	}
	r := bound.(*Resource[T])
	return r, nil
}

// bind is Definition.Bind without its row type: the resource d declares on
// p, as the *Resource[T] of d's row type.
func (d *Declaration) bind(p *Provider, opts []BindOption) (any, error) {
	decl := d.def.Decl
	given, err := engine.NewBindConfig(opts)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", decl.Table, err)
		return nil, err
	}
	c, err := decl.Bind((*engine.Provider)(p), given, decl.FilterSchema.Clone(), engine.NewTenantNode(decl.Table, decl.TenantColumn))
	if err != nil {
		return nil, err
	}
	c.Declare(c.Desc)
	bound := d.def.ResourceOf(c)
	return bound, nil
}

// RowType identifies the Go row on handles generated from Schema.
func (d *Declaration) RowType() reflect.Type {
	row := d.def.Decl.RowType()
	return row
}

// StructFields describes a row or document struct using the definition's field tags.
func (d *Declaration) StructFields(t reflect.Type) (*core.StructFields, error) {
	fields, err := d.def.Decl.Gen.StructFields(t)
	return fields, err
}

// Table is the table the definition declares.
func (d *Declaration) Table() string { return d.def.Decl.Table }

// TenantColumnName is the column TenantColumn named; "" for a definition
// without one. A resource bound from d reports the same
// (Table.TenantColumnName).
func (d *Declaration) TenantColumnName() string {
	column := d.def.Decl.TenantColumnName()
	return column
}

// DeletedColumnName is the column DeletedColumn named; "" for a definition
// whose deletes remove rows.
func (d *Declaration) DeletedColumnName() string {
	column := d.def.Decl.DeletedColumnName()
	return column
}

// CreatedAtColumnName is the column CreatedAt named; "" for a definition
// that keeps no creation stamp.
func (d *Declaration) CreatedAtColumnName() string {
	column := d.def.Decl.CreatedAtColumnName()
	return column
}

// UpdatedAtColumnName is the column UpdatedAt named; "" for a definition
// that keeps no update stamp.
func (d *Declaration) UpdatedAtColumnName() string {
	column := d.def.Decl.UpdatedAtColumnName()
	return column
}

// VersionColumnName is the column VersionColumn named; "" for a definition
// that keeps no version.
func (d *Declaration) VersionColumnName() string {
	column := d.def.Decl.VersionColumnName()
	return column
}

// UniqueConstraints are the unique constraints Unique and LiveUnique declared,
// in the order they were declared; none for a definition that declares none.
func (d *Declaration) UniqueConstraints() []UniqueConstraint {
	constraints := uniqueConstraints(d.def.Decl.UniqueConstraints())
	return constraints
}

// AnyDefinition is a definition of any row type: a *Definition[T], or its
// Declaration. It is a relation's target, a Model's member, and what For
// names. Only a Definition makes a Declaration, so only a definition is
// one.
type AnyDefinition interface {
	// Declaration is the definition apart from its row type; nil for a nil
	// definition, which a model refuses as an owner or a target.
	Declaration() *Declaration
}

// Schema is the schema document of the resource d declares, as
// exchange.RegisterResource serves it for a resource bound from d alone, its
// revision included: it has no relation fields, which a Model declares
// (Model.Schema). Changing it changes nothing d declares.
func (d *Declaration) Schema() *client.Schema {
	e := engine.DeclaredEntry(d.def.Decl, d.doc)
	doc := e.Document()
	return doc
}

// FilterSchema is a copy of the filter schema a resource bound from d
// alone parses requests by, with no provider: it has no relation fields,
// which a Model declares (Model.FilterSchema). Changing it changes nothing
// d declares.
func (d *Declaration) FilterSchema() *filter.ResourceSchema {
	schema := d.def.Decl.FilterSchema.Clone()
	return schema
}

// definitionOf is what the engine reads of def; a nil def is nil, which
// the engine refuses where it refuses a nil definition.
func definitionOf(def AnyDefinition) *engine.Definition {
	if def == nil {
		return nil
	}
	decl := def.Declaration()
	if decl == nil {
		return nil
	}
	return decl.def
}

// BindOption gives Bind what a resource needs from the application beside
// its definition: the dependencies with effects, which a package-level
// definition must not hold, so the composition root chooses them and each
// binding of one definition may have its own. A definition declares what
// it needs (GeneratedKeys, ClientOrGeneratedKeys, GeneratedDefault); Bind
// refuses a definition whose needs its options leave unmet
// (ErrBindOptionMissing), and an option the definition does not declare
// (ErrBindOptionUndeclared).
type BindOption = engine.BindOption

// DefaultFunc computes a GeneratedDefault column's value for each row a
// create fills or a replace resets, from the write's context: a value
// derived from the request, the write's instant (WriteTime), or one from a
// dependency the application injects. Its value is held to what a server
// patch of the column takes when the write runs; an error, or a value the
// field does not take, fails the write as the server's error.
type DefaultFunc func(ctx context.Context) (any, error)

// WriteTime returns the resource clock's instant (WithClock) for a create
// or replace, and true. Outside a write it returns the zero time and false.
// Each DefaultFunc and KeyGenerator in the call receives the same unrounded
// instant. An upsert reads the clock separately for updates to existing rows.
// A create, each row of a batch and an upsert's inserted rows alike stamp
// CreatedAt and UpdatedAt with it (unless the call stamps UpdatedAt
// itself, Stamp or StampSQL), and a replace stamps UpdatedAt with it, or
// one step past the stamp the row holds when that is later. A default that
// stamps "now" reads it here, rather than a clock of its own that would
// disagree with the row's stamps.
func WriteTime(ctx context.Context) (time.Time, bool) {
	timeValue, ok := engine.WriteTime(ctx)
	return timeValue, ok
}

// WithKeyGenerator gives a definition that declares GeneratedKeys its
// KeyGenerator, which makes each created row's key, or one that declares
// ClientOrGeneratedKeys the KeyGenerator that makes the key of each row
// whose body names none. Bind refuses a nil g, and g for a definition whose
// keys come from elsewhere.
func WithKeyGenerator(g KeyGenerator) BindOption {
	option := engine.WithKeyGenerator(g)
	return option
}

// WithClock sets the resource clock: the instant a create stamps CreatedAt
// and UpdatedAt with, an update UpdatedAt, a soft delete its deleted
// column, and every relative-time token of a request (`now-7d`) resolves
// against, read once per request or write. The default is the wall clock
// in UTC. Bind refuses a nil now.
func WithClock(now func() time.Time) BindOption {
	option := engine.WithClock(now)
	return option
}

// WithDefaultFunc gives the GeneratedDefault column its function. Bind
// refuses a nil fn, a column given twice, and a column the definition
// declares no GeneratedDefault for.
func WithDefaultFunc(column string, fn DefaultFunc) BindOption {
	option := engine.WithDefaultFunc(column, engine.DefaultFunc(fn))
	return option
}

// Option is an option of New, which declares and binds in one call: a
// ResourceOption or a BindOption.
type Option = engine.Option
