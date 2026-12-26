package engine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

// Model is a set of definitions and the relations among them.
type Model struct {
	// members are the model's definitions in the order its relations
	// first name them.
	members []*modelMember
	// byDecl is each member by its definition's declaration.
	byDecl map[*Declared]*modelMember
}

// modelMember is a definition in a model: the model's copy of its
// declaration, its relations added, its node in the model's tenant graph
// and the relations it owns.
type modelMember struct {
	def       *Definition
	decl      *Declared
	node      *tenantNode
	relations []memberRelation
	doc       *DocumentCache
}

// memberRelation is a relation a member owns: its name, its declaration
// and its target member.
type memberRelation struct {
	name   string
	rel    Relation
	target *modelMember
}

// ModelRelation is a relation of a Model: Related's.
type ModelRelation struct {
	owner *Definition
	name  string
	rel   Relation
}

// Related declares rel, named name, as a relation of owner's in a model.
func Related(owner *Definition, name string, rel Relation) ModelRelation {
	related := ModelRelation{owner: owner, name: name, rel: rel}
	return related
}

// NewModel declares rels over their definitions and checks each.
func NewModel(rels ...ModelRelation) (*Model, error) {
	m := &Model{byDecl: map[*Declared]*modelMember{}}
	for _, r := range rels {
		if !declared(r.owner) {
			err := fmt.Errorf("quarry: relation %q has no owner", r.name)
			return nil, err
		}
		owner := m.member(r.owner)
		if !declared(r.rel.target) {
			err := fmt.Errorf("quarry: %s: relation %q has no target", owner.decl.Table, r.name)
			return nil, err
		}
		target := m.member(r.rel.target)
		field, err := owner.decl.relation(r.name, r.rel, target.decl, owner.node, target.node)
		if err != nil {
			return nil, err
		}
		err = owner.decl.addRelation(r.name, field)
		if err != nil {
			return nil, err
		}
		owner.relations = append(owner.relations, memberRelation{name: r.name, rel: r.rel, target: target})
	}
	err := m.pairInverses()
	if err != nil {
		return nil, err
	}
	return m, nil
}

// pairInverses marks each belongs-to whose target declares the has-many
// over the same columns, paired alike (core.RelationSchema.Inverse), and
// refuses a pair that disagrees on whether the schema enforces their
// foreign key: an enforced belongs-to with an OnDelete(Orphan) has-many,
// or an Unenforced one with any other rule, the default Restrict included.
func (m *Model) pairInverses() error {
	for _, owner := range m.members {
		for _, belongs := range owner.relations {
			if belongs.rel.kind != core.BelongsTo {
				continue
			}
			belongsTo := owner.decl.FilterSchema.Fields[belongs.name].Relation
			for _, has := range belongs.target.relations {
				if has.rel.kind != core.HasMany || has.target != owner {
					continue
				}
				hasMany := belongs.target.decl.FilterSchema.Fields[has.name].Relation
				inverse := folding(asWritten).samePairs(hasMany.SourceColumns, hasMany.OwnerColumns(), belongsTo.OwnerKey, belongsTo.SourceColumns)
				if !inverse {
					continue
				}
				orphans := hasMany.OnDelete == core.DeleteOrphan
				switch {
				case orphans && !belongsTo.Unenforced:
					err := fmt.Errorf("quarry: %s: relation %q is enforced, and %s's has-many %q over its columns declares OnDelete(Orphan), a relation the schema enforces no foreign key of: declare the belongs-to Unenforced, or the has-many's OnDelete as the foreign key carries it out",
						owner.decl.Table, belongs.name, belongs.target.decl.Table, has.name)
					return err
				case !orphans && belongsTo.Unenforced:
					err := fmt.Errorf("quarry: %s: relation %q is Unenforced, and %s's has-many %q over its columns declares OnDelete(%s), which a foreign key carries out: declare the has-many OnDelete(Orphan), or the belongs-to enforced",
						owner.decl.Table, belongs.name, belongs.target.decl.Table, has.name, deleteRuleName(hasMany.OnDelete))
					return err
				}
				belongsTo.Inverse = true
			}
		}
	}
	return nil
}

// declarationOf is def's declaration, nil for a nil def, which the root
// hands over for a nil AnyDefinition, a nil *Definition[T] and a nil
// *Declaration.
func declarationOf(def *Definition) *Declared {
	if def == nil {
		return nil
	}
	return def.Decl
}

// declared reports whether def is a definition: neither nil nor a nil
// *Definition[T].
func declared(def *Definition) bool {
	d := declarationOf(def)
	ok := d != nil
	return ok
}

// MustModel is NewModel for a model that fails only by a programming error.
func MustModel(rels ...ModelRelation) *Model {
	m, err := NewModel(rels...)
	if err != nil {
		panic(err)
	}
	return m
}

// member is def's member of m, added on first use: a copy of its
// declaration, schemas cloned, and a node of its own in the tenant graph.
func (m *Model) member(def *Definition) *modelMember {
	d := def.Decl
	existing, ok := m.byDecl[d]
	if ok {
		return existing
	}
	decl := d.clone(d.FilterSchema.Clone())
	added := &modelMember{def: def, decl: &decl, node: NewTenantNode(d.Table, d.TenantColumn), doc: NewDocumentCache()}
	m.members = append(m.members, added)
	m.byDecl[d] = added
	return added
}

// Definitions are the model's definitions.
func (m *Model) Definitions() []*Definition {
	defs := make([]*Definition, len(m.members))
	for i, member := range m.members {
		defs[i] = member.def
	}
	return defs
}

// Schema is the schema document of def's resource in m.
func (m *Model) Schema(def *Definition) *client.Schema {
	d := declarationOf(def)
	member, ok := m.byDecl[d]
	if !ok {
		return nil
	}
	e := DeclaredEntry(member.decl, member.doc)
	doc := e.Document()
	return doc
}

// FilterSchema is a copy of the filter schema of def's resource in m.
func (m *Model) FilterSchema(def *Definition) *filter.ResourceSchema {
	d := declarationOf(def)
	member, ok := m.byDecl[d]
	if !ok {
		return nil
	}
	schema := member.decl.FilterSchema.Clone()
	return schema
}

// ModelBindOption is an option of Model.Bind.
type ModelBindOption interface {
	addToModel(o *modelBindOptions)
}

// modelBindOptions are Model.Bind's options: those every member takes,
// and each named member's own, by its definition's declaration.
type modelBindOptions struct {
	every []BindOption
	each  map[*Declared][]BindOption
}

func (opt BindOption) addToModel(o *modelBindOptions) { o.every = append(o.every, opt) }

// memberOptions are one member's options (For).
type memberOptions struct {
	def  *Definition
	opts []BindOption
}

func (opt memberOptions) addToModel(o *modelBindOptions) {
	if o.each == nil {
		o.each = map[*Declared][]BindOption{}
	}
	d := declarationOf(opt.def)
	o.each[d] = append(o.each[d], opt.opts...)
}

// For binds the member def with opts beside the options every member takes.
func For(def *Definition, opts ...BindOption) ModelBindOption {
	options := memberOptions{def: def, opts: opts}
	return options
}

// ErrNotMember is For naming a definition the model does not hold.
var ErrNotMember = errors.New("is no member of the model")

// Bind builds every member of m on provider p.
func (m *Model) Bind(p *Provider, opts ...ModelBindOption) (*Resources, error) {
	var given modelBindOptions
	for _, opt := range opts {
		opt.addToModel(&given)
	}
	for d := range given.each {
		if d == nil {
			err := errors.New("quarry: For names no definition")
			return nil, err
		}
		_, ok := m.byDecl[d]
		if !ok {
			err := fmt.Errorf("quarry: For(%s): %w", d.Table, ErrNotMember)
			return nil, err
		}
	}
	// One clone of every member's filter schema, so a relation's target is
	// the bound target's schema, with the computed columns its provider
	// resolves.
	schemas := make([]*filter.ResourceSchema, len(m.members))
	for i, member := range m.members {
		schemas[i] = member.decl.FilterSchema
	}
	cloned := filter.CloneSchemas(schemas...)
	bound := make([]*Core, len(m.members))
	for i, member := range m.members {
		own := given.each[member.def.Decl]
		memberOpts := slices.Concat(given.every, own)
		cfg, err := NewBindConfig(memberOpts)
		if err != nil {
			err = fmt.Errorf("quarry: %s: %w", member.decl.Table, err)
			return nil, err
		}
		c, err := member.decl.Bind(p, cfg, cloned[i], member.node)
		if err != nil {
			return nil, err
		}
		bound[i] = c
	}
	index := make(map[*modelMember]int, len(m.members))
	for i, member := range m.members {
		index[member] = i
	}
	for i, member := range m.members {
		c := bound[i]
		for _, r := range member.relations {
			target := bound[index[r.target]]
			if r.rel.expandable {
				field := c.FilterSchema.Fields[r.name]
				c.expansions[r.name] = c.newExpansion(field, target)
			}
		}
	}
	rs := &Resources{members: bound, byDecl: make(map[*Declared]any, len(m.members))}
	for i, member := range m.members {
		c := bound[i]
		c.Declare(c.Desc)
		rs.byDecl[member.def.Decl] = member.def.ResourceOf(c)
	}
	return rs, nil
}

// Resources are the resources a Model bound, one per member.
type Resources struct {
	// members are the bound resources' cores in the model's member order.
	members []*Core
	// byDecl are the bound resources, each the *Resource[T] of its
	// member's Definition[T] (Definition.ResourceOf), by that
	// definition's declaration.
	byDecl map[*Declared]any
}

// BoundResource is the resource rs bound from def, as the root's
// *Resource[T], and whether rs holds one.
func BoundResource(rs *Resources, def *Definition) (any, bool) {
	bound, ok := rs.byDecl[def.Decl]
	return bound, ok
}
