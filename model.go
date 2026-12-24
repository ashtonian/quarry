package quarry

import (
	"fmt"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
)

// Model is a set of definitions and the relations among them, declared
// with no provider and bound together (Bind). A relation's owner and
// target are definitions, so two packages whose resources relate import
// neither each other: the model, in a package that knows both or in main,
// names both. A model's schema document for a member (Schema) carries its
// relation fields, as the bound resource serves it, so a tool reads
// relations without a database. NewModel runs every check of a relation
// that needs no provider; what a provider decides is Bind's.
//
// A definition can belong to several models, each with relations of its
// own, as a test binding a subset of an application's resources does. A
// model is immutable and safe for concurrent use.
type Model engine.Model

// ModelRelation is a relation of a Model: Related's.
type ModelRelation = engine.ModelRelation

// Related declares rel, named name, as a relation of owner's in a model
// (NewModel): requests filter owner's rows by it, and include, facet,
// expand and write it as its options allow. rel's target is a definition
// (HasMany, BelongsTo, ManyToMany).
func Related(owner AnyDefinition, name string, rel Relation) ModelRelation {
	modelRelation := engine.Related(definitionOf(owner), name, rel)
	return modelRelation
}

// NewModel declares rels over their definitions, in order, and checks each
// as its owner and target declare them: names, columns and their types on
// both sides, the options against the relation's kind, the read sets, and
// the tenant columns each resource then reaches, at any depth, which one
// request binds one tenant to. A relation's target sees the relations
// declared on it, before and after, in a filter that nests it.
func NewModel(rels ...ModelRelation) (*Model, error) {
	model, err := engine.NewModel(rels...)
	converted := (*Model)(model)
	return converted, err
}

// MustModel is NewModel for a model that cannot fail but for a programming
// error, such as one in a package-level variable; it panics with
// NewModel's error.
func MustModel(rels ...ModelRelation) *Model {
	model := engine.MustModel(rels...)
	converted := (*Model)(model)
	return converted
}

// Declarations are the declarations of the model's definitions, in the
// order its relations first name them.
func (m *Model) Declarations() []*Declaration {
	members := (*engine.Model)(m).Definitions()
	declarations := make([]*Declaration, len(members))
	for i, member := range members {
		declarations[i] = member.Root.(*Declaration)
	}
	return declarations
}

// Schema is the schema document of def's resource as a resource bound from
// m serves it, relation fields and revision included: what a tool reads of
// a member with no provider. It is nil for a definition m does not hold.
// Changing it changes nothing m declares.
func (m *Model) Schema(def AnyDefinition) *client.Schema {
	schema := (*engine.Model)(m).Schema(definitionOf(def))
	return schema
}

// FilterSchema is a copy of the filter schema of def's resource as a
// resource bound from m parses requests by, relation fields included: what
// a tool reads of a member's fields with no provider, such as a check of
// the fields an authorization policy names, run before any database is
// opened. It is nil for a definition m does not hold. Changing it changes
// nothing m declares.
func (m *Model) FilterSchema(def AnyDefinition) *filter.ResourceSchema {
	schema := (*engine.Model)(m).FilterSchema(definitionOf(def))
	return schema
}

// ModelBindOption is an option of Model.Bind: a BindOption, which every
// member is bound with, or For's, which one member is.
type ModelBindOption = engine.ModelBindOption

// For binds the member def with opts beside the options every member
// takes (Model.Bind): its key generator (WithKeyGenerator) and default
// functions (WithDefaultFunc), which only it declares.
func For(def AnyDefinition, opts ...BindOption) ModelBindOption {
	option := engine.For(definitionOf(def), opts...)
	return option
}

// Bind builds every member of m on provider p, for p's whole life, as
// Definition.Bind builds one, its relations included: the resources it
// returns (Of) are complete, and nothing changes them after. Each member
// is bound with the BindOptions among opts, which every member takes,
// such as the clock (WithClock), and with For's for it; Bind refuses a
// member's options as Definition.Bind does, and For naming a definition m
// does not hold.
func (m *Model) Bind(p *Provider, opts ...ModelBindOption) (*Resources, error) {
	resources, err := (*engine.Model)(m).Bind((*engine.Provider)(p), opts...)
	return resources, err
}

// Resources are the resources a Model bound, one per member (Of), which
// exchange.RegisterResources registers together.
type Resources = engine.Resources

// Of is def's resource among rs, the resources a model bound. It panics
// for a definition the model does not hold, and for nil resources, which
// Model.Bind returns beside an error: a wiring error, as one MustDefine
// panics with.
func Of[T any](rs *Resources, def *Definition[T]) *Resource[T] {
	bound := boundResource(rs, def.Declaration())
	// rs holds each member under its own definition's declaration, which
	// only a Definition[T] has.
	r, _ := bound.(*Resource[T])
	return r
}

// boundResource is Of without its row type: decl's resource among rs, as
// the *Resource[T] of decl's row type.
func boundResource(rs *Resources, decl *Declaration) any {
	if decl == nil {
		panic("quarry: Of names no definition")
	}
	d := decl.def
	if rs == nil {
		panic(fmt.Sprintf("quarry: Of(%s): nil Resources, which Model.Bind returns beside an error", d.Decl.Table))
	}
	bound, ok := engine.BoundResource(rs, d)
	if !ok {
		panic(fmt.Sprintf("quarry: Of(%s): %v", d.Decl.Table, engine.ErrNotMember))
	}
	return bound
}
