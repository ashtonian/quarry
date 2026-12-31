package filter

import (
	"errors"
	"slices"
)

// ErrSkipChildren is what a FilterAST.Walk visitor returns to pass over the
// children of the node it was given. Walk goes on with the node after them.
var ErrSkipChildren = errors.New("filter: skip the node's children")

// ErrStopWalk is what a FilterAST.Walk visitor returns to visit nothing
// more. Walk then returns nil: the visitor found what it looked for.
var ErrStopWalk = errors.New("filter: stop the walk")

// Walk calls visit with each node of the tree once, a node before its
// children and those in their order. visit returns nil to go on,
// ErrSkipChildren to pass over the node's children, ErrStopWalk to end the
// walk, and any other error to end it with that error. A nil tree has no
// nodes.
//
// The tree is the filter as it was parsed, not as it was written: `$every` is
// OpNone over OpIsNotTrue, a key compared with a relation is OpSome or OpNone
// over the target's key, and a flat parameter is the condition it names. The
// child of an OpSome or OpNone node is a filter of the related rows, or of
// one element of an array. A membership's lookup is the node's own value
// (FilterNode.Member) and no part of the tree. Read the nodes, never change
// them.
func (a *FilterAST) Walk(visit func(n *FilterNode) error) error {
	if a == nil {
		return nil
	}
	err := walkNode(a.Root, visit)
	if errors.Is(err, ErrStopWalk) {
		return nil
	}
	return err
}

func walkNode(n *FilterNode, visit func(n *FilterNode) error) error {
	if n == nil {
		return nil
	}
	err := visit(n)
	if errors.Is(err, ErrSkipChildren) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, child := range n.Children {
		err = walkNode(child, visit)
		if err != nil {
			return err
		}
	}
	return nil
}

// Fields are the fields the filter reads, at every depth, each once and in
// the order the filter first reads them: those of its own rows, and those of
// the related rows its relation predicates filter, which FieldSchema.Table
// tells apart. A path into a document is a field of its own. A condition on
// an array's elements reads the array, which is the field reported for it.
// The relations themselves are Relations'.
//
// SQL of a policy's own (PolicyConstraint.RawSQL) names its columns in text,
// so a filter that holds some reads more than Fields says; one parsed from a
// request never does. A membership's lookup reads its own tables
// (PolicyConstraints.LookupTables).
func (f *ParsedFilter) Fields() []*FieldSchema {
	var fields []*FieldSchema
	add := func(field *FieldSchema) {
		if field != nil && field.Relation == nil && !holdsField(fields, field) {
			fields = append(fields, field)
		}
	}
	f.visit(func(n *FilterNode) error {
		add(n.Field)
		for _, field := range n.KeyFields {
			add(field)
		}
		if n.Keys != nil {
			for _, field := range n.Keys.Fields {
				add(field)
			}
		}
		ofElements := n.Field != nil && n.Field.Relation == nil
		if ofElements {
			return ErrSkipChildren
		}
		return nil
	})
	return fields
}

// Relations are the relation fields the filter names, at every depth, each
// once and in the order the filter first names them: one inside another's
// predicate is the target's own. core.RelationSchema.RelatedTable is the
// table whose rows a relation's predicate reads.
func (f *ParsedFilter) Relations() []*FieldSchema {
	var relations []*FieldSchema
	f.visit(func(n *FilterNode) error {
		named := n.Field != nil && n.Field.Relation != nil && !holdsField(relations, n.Field)
		if named {
			relations = append(relations, n.Field)
		}
		return nil
	})
	return relations
}

// holdsField reports whether fields has field. One field can be more than one
// FieldSchema: each relation holds a schema of its target, and a policy's
// constraint on a document's key makes the field it compares.
func holdsField(fields []*FieldSchema, field *FieldSchema) bool {
	held := slices.ContainsFunc(fields, func(f *FieldSchema) bool {
		same := f == field || sameField(f, field)
		return same
	})
	return held
}

// sameField reports whether a and b are one field of one table. A document's
// key may hold a dot, so a path is told by its segments, not by its name.
func sameField(a, b *FieldSchema) bool {
	if a.Table != b.Table || a.ExternalName != b.ExternalName || a.Column != b.Column {
		return false
	}
	if a.Path == nil || b.Path == nil {
		same := a.Path == b.Path
		return same
	}
	same := slices.Equal(a.Path.Segments, b.Path.Segments)
	return same
}

// visit walks the filter's tree with a visitor that never fails.
func (f *ParsedFilter) visit(visit func(n *FilterNode) error) {
	_ = f.AST().Walk(visit)
}
