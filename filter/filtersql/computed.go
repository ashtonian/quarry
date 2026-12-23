package filtersql

import (
	"slices"

	"github.com/ashtonian/quarry/filter"
)

// columnExprs are a schema's computed columns resolved for the dialect a
// statement is built for: parenthesized SQL by column.
type columnExprs map[string]string

// computes reports whether f reads a computed column: a field of its own
// column, matched by the row column rather than its SQL, which a column
// mapper need not write as table.column.
func (e columnExprs) computes(f *filter.FieldSchema) bool {
	if len(e) == 0 || f == nil || f.Relation != nil || f.Path != nil {
		return false
	}
	_, ok := e[f.RowColumn()]
	return ok
}

// field is f as a statement reads it: a computed column's field through its
// expression, any other field as it is.
func (e columnExprs) field(f *filter.FieldSchema) *filter.FieldSchema {
	if !e.computes(f) {
		return f
	}
	out := *f
	out.Expr = e[f.RowColumn()]
	field := &out
	return field
}

// key is k ordered through its column's expression when the column is
// computed. The cursor still reads the key's value from the row's column.
func (e columnExprs) key(k filter.CursorKey) filter.CursorKey {
	if k.Path != nil {
		return k
	}
	sql, ok := e[k.Column]
	if ok {
		k.Expr = sql
	}
	return k
}

// search is s with each field of a computed column searching its
// expression.
func (e columnExprs) search(s *filter.SearchSchema) *filter.SearchSchema {
	if len(e) == 0 || s == nil {
		return s
	}
	out := *s
	out.Fields = slices.Clone(s.Fields)
	for i, f := range out.Fields {
		sql, ok := e[f.RowColumn()]
		if ok {
			out.Fields[i].Expr = sql
		}
	}
	search := &out
	return search
}
