package quarry

import (
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/engine"
)

// Relation is a relation to declare: HasMany, BelongsTo or ManyToMany,
// named on its owner in a Model (Related).
type Relation = engine.Relation

// RelationOption configures a Relation. Each is given once: NewModel
// refuses a second, as Define refuses a ResourceOption that sets one value
// twice.
type RelationOption = engine.RelationOption

// KeyColumns names the columns a relation correlates a key on: one
// column's name, or a key of several columns' names in key order.
type KeyColumns interface{ ~string | ~[]string }

// columnNames is columns as a list of names.
func columnNames[K KeyColumns](columns K) []string {
	v := reflect.ValueOf(columns)
	kind := v.Kind()
	if kind == reflect.String {
		names := []string{v.String()}
		return names
	}
	out := make([]string, v.Len())
	for i := range out {
		out[i] = v.Index(i).String()
	}
	return out
}

// Junction is a many-to-many's pair table: Source holds the owner's key,
// Target the target's, each a column per key column in key order, and
// Tenant (optional) the tenant of each pair. Either list may leave out the
// column that pairs with its key's tenant column: Tenant holds it.
type Junction struct {
	Table          string
	Source, Target []string
	Tenant         string
}

// Through names a many-to-many's pair table and its owner and target key
// columns: a column each for one-column keys, a list in key order for a
// key of several.
func Through[S, T KeyColumns](table string, source S, target T) Junction {
	junction := Junction{Table: table, Source: columnNames(source), Target: columnNames(target)}
	return junction
}

// HasMany relates each owner to the target rows whose foreignKey holds the
// owner's key (devices have commands: commands.device_id); a key of
// several columns takes a foreign key of as many, paired in key order,
// which may leave out the one that pairs the two tables' tenant columns.
func HasMany[K KeyColumns](target AnyDefinition, foreignKey K, opts ...RelationOption) Relation {
	hasMany := engine.NewRelation(core.HasMany, definitionOf(target), columnNames(foreignKey), opts)
	return hasMany
}

// BelongsTo relates each owner to the target row its foreignKey columns
// name (a command belongs to a device: commands.device_id); a target key
// of several columns takes a foreign key of as many, paired in key order,
// which may leave out the one that pairs the two tables' tenant columns.
func BelongsTo[K KeyColumns](target AnyDefinition, foreignKey K, opts ...RelationOption) Relation {
	belongsTo := engine.NewRelation(core.BelongsTo, definitionOf(target), columnNames(foreignKey), opts)
	return belongsTo
}

// ManyToMany relates owners and targets through a pair table.
func ManyToMany(target AnyDefinition, through Junction, opts ...RelationOption) Relation {
	relation := engine.ManyToMany(definitionOf(target), engine.Junction(through), opts...)
	return relation
}

// References names the columns a foreign key holds when they are not the
// referenced resource's key: the owner's for a has-many, the target's for a
// belongs-to, paired with the foreign key's columns in order.
func References(columns ...string) RelationOption {
	option := engine.References(columns...)
	return option
}

// PolicyScoped holds the related rows to the server's policy for the target
// table (Scope.Related) instead of the request's tenant: a relation to rows
// another tenant shares, such as platform-wide device types.
func PolicyScoped() RelationOption {
	option := engine.PolicyScoped()
	return option
}

// Indexed declares that an index leads with the correlation columns — the
// has-many's foreign key, or the pair table's owner columns — so the
// relation costs as an indexed field. A belongs-to correlates on the
// target's key and is always indexed.
func Indexed() RelationOption {
	option := engine.Indexed()
	return option
}

// Includable lets a list include the related rows' keys (`include=name`):
// a has-many's children, a many-to-many's targets, as visible to the
// request. A belongs-to's key is the owner's own foreign-key column.
func Includable() RelationOption {
	option := engine.Includable()
	return option
}

// Facetable lets a list count its rows per related key (`facets=name`):
// distinct owners per visible child or target. A belongs-to facets through
// its foreign-key column.
func Facetable() RelationOption {
	option := engine.Facetable()
	return option
}

// Expandable lets a list carry the related rows beside their keys
// (`expand=name`, ListRequest.Expand): a has-many's children, a
// many-to-many's targets or a belongs-to's target, as visible to the
// request, each the target resource's row under the relation's own field
// mask (`fields[name]=…`). The page's _relations name each owner's related
// keys, a belongs-to's included, capped at ExpandLimit an owner and at the
// owner's share of the rows a page expands (MaxExpandRows), and _expanded
// holds the rows they name, once each. An expansion is one hop: the rows
// carry no includes or expansions of their own. A belongs-to expands
// through its target's key, which its foreign key must reference.
func Expandable() RelationOption {
	option := engine.Expandable()
	return option
}

// ExpandLimit caps the related rows an Expandable relation's expansion
// carries per owner at n, which is positive; the default is
// DefaultExpandLimit.
func ExpandLimit(n int) RelationOption {
	option := engine.ExpandLimit(n)
	return option
}

// Writable lets a patch change a many-to-many's membership (replace, add,
// remove of target keys): pairs are made only with targets the request may
// relate, and removed only from them. A pair is written as its key columns
// and tenant alone: any other column of the pair table takes its default.
func Writable() RelationOption {
	option := engine.Writable()
	return option
}

// DeleteRule is what deleting an owner does to the rows of its has-many
// relation (OnDelete).
type DeleteRule = core.DeleteRule

// The rules OnDelete declares.
const (
	// Restrict refuses to delete an owner while a row of the relation holds
	// its key: the default, as a foreign key's NO ACTION is.
	Restrict = core.DeleteRestrict
	// Cascade deletes the rows that hold a deleted owner's key, and does
	// to their own relations' rows what deleting them does.
	Cascade = core.DeleteCascade
	// SetNull sets the foreign key of the rows that hold a deleted owner's
	// key to NULL, but their tenant column, which they keep; a column
	// beside it must hold NULL.
	SetNull = core.DeleteSetNull
	// Orphan leaves the rows that hold a deleted owner's key as they are:
	// a relation the schema enforces no foreign key of.
	Orphan = core.DeleteOrphan
)

// OnDelete declares what a hard delete of an owner does to the rows of
// its has-many relation: Restrict (the default), Cascade, SetNull or
// Orphan. A soft delete changes no related row, as an update does not.
// The schema carries the rule out, and the catalog check holds it to the
// rule, the default included: Restrict, Cascade and SetNull need an
// enforced foreign key from the relation's columns to the owner's whose ON
// DELETE carries it out, and Orphan none. A foreign key that restricts the delete fails it
// with a *quarryerr.ConstraintError of kind quarryerr.ConstraintReference.
func OnDelete(rule DeleteRule) RelationOption {
	option := engine.OnDelete(rule)
	return option
}

// Unenforced declares a belongs-to whose schema holds no foreign key of it,
// as OnDelete(Orphan) declares a has-many's: a row may name a target row
// that does not exist, or one of another tenant, on every provider. A
// belongs-to without it is enforced: the catalog check requires its foreign
// key, which refuses a write whose row names no target row, or, when both
// tables are tenant-scoped, a row of another tenant (a
// *quarryerr.ConstraintError of kind quarryerr.ConstraintReference, E2099), and
// restricts a delete of a target row others name. NewModel refuses it on a
// has-many or a many-to-many, and a has-many over the same columns whose
// OnDelete disagrees: Orphan with an enforced belongs-to, or another rule
// with an Unenforced one.
func Unenforced() RelationOption {
	option := engine.Unenforced()
	return option
}

// Describe gives the relation field the label and description schema
// discovery serves for it, as the `label` and `description` tags do for a
// column's field.
func Describe(label, description string) RelationOption {
	option := engine.Describe(label, description)
	return option
}
