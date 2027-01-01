package engine

import (
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// bodyMember is a member a body may name: a patch schema's path of one
// token.
type bodyMember struct {
	// name is the member's JSON name and key its path, name's JSON Pointer.
	name, key string
	// path is the path's schema. Every request reads the one copy, and none
	// changes it.
	path *patch.PathSchema
	// whole reports whether a create or a replace writes the member
	// (writesWhole).
	whole bool
}

// bodyMembers are the members of one patch schema.
type bodyMembers struct {
	schema *patch.PatchSchema
	byName map[string]bodyMember
	// ordered are the members in key order.
	ordered []bodyMember
}

// newBodyMembers reads schema's members.
func newBodyMembers(schema *patch.PatchSchema) *bodyMembers {
	members := &bodyMembers{schema: schema, byName: map[string]bodyMember{}}
	for key, path := range schema.Paths() {
		name, ok := pathMember(key)
		if !ok {
			continue
		}
		member := bodyMember{name: name, key: key, path: path, whole: writesWhole(path)}
		members.byName[name] = member
		members.ordered = append(members.ordered, member)
	}
	return members
}

// writeSchemas are what a write reads of the resource's schemas for every
// row, worked out once when the resource is bound: its patch schemas hand
// out copies of their paths, and do not change after.
type writeSchemas struct {
	// patch, server and create are the members of PatchSchema,
	// ServerPatchSchema and createSchema.
	patch, server, create *bodyMembers
	// required are the members a create body must name
	// (patch.PathSchema.Required), sorted.
	required []string
	// textKeys are the members of a create body that name a key column of
	// text, in key order, empty where a body names no key: the keys whose
	// value may have no item path (checkKeyPath).
	textKeys []textKey
	// responds are the members of the fields a response carries (maskable),
	// each with its column: "" for a field the resource fills from no column
	// of its own.
	responds map[string]string
	// pairs are the many-to-many relations whose pairs a hard delete of the
	// resource's rows removes: those its patches write (Writable), in field
	// order.
	pairs []*core.RelationSchema
}

// textKey is a create body's member that names a key column of text, by its
// JSON name and its path, with the column's type.
type textKey struct {
	name, path string
	info       core.TypeInfo
}

// newWriteSchemas reads the schemas of d, a declaration no relation is added
// to after.
func newWriteSchemas(d *Declared) *writeSchemas {
	w := &writeSchemas{
		patch:    newBodyMembers(d.PatchSchema),
		server:   newBodyMembers(d.ServerPatchSchema),
		create:   newBodyMembers(d.createSchema),
		responds: memberColumns(d.maskable),
	}
	for _, member := range w.create.ordered {
		if member.path.Required.Has(core.WriteCreate) {
			w.required = append(w.required, member.name)
		}
	}
	slices.Sort(w.required)
	if d.writes.keys.bodyNames() {
		w.textKeys = textKeysOf(w.create, d.keyColumns())
	}
	for _, path := range d.ServerPatchSchema.Paths() {
		if path.Relation != nil && path.Relation.Kind == core.ManyToMany {
			w.pairs = append(w.pairs, path.Relation)
		}
	}
	return w
}

// textKeysOf are members' of kc's columns that hold text. Any other type's
// text, a number's or a UUID's, is always part of a path.
func textKeysOf(members *bodyMembers, kc keyColumns) []textKey {
	var keys []textKey
	for _, member := range members.ordered {
		column := slices.Index(kc.names, member.path.SQLColumn)
		if column < 0 || kc.types[column].Type != core.FieldTypeString {
			continue
		}
		keys = append(keys, textKey{name: member.name, path: member.key, info: kc.types[column]})
	}
	return keys
}
