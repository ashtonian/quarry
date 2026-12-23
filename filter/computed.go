package filter

import "slices"

// ComputedColumn is a column statements read through an expression instead
// of the table's column (quarry.ReadExpr): SQL is trusted application SQL in
// the dialect the schema's statements compile for, naming the schema's own
// columns.
type ComputedColumn struct {
	Column string
	SQL    string
}

// ComputedSQL is each of the schema's computed columns' SQL, parenthesized,
// by column; nil when the schema computes none.
func (s *ResourceSchema) ComputedSQL() map[string]string {
	if s == nil || len(s.Computed) == 0 {
		return nil
	}
	out := make(map[string]string, len(s.Computed))
	for _, c := range s.Computed {
		out[c.Column] = "(" + c.SQL + ")"
	}
	return out
}

// Computes reports whether column is one of the schema's computed columns.
func (s *ResourceSchema) Computes(column string) bool {
	computes := s != nil && slices.ContainsFunc(s.Computed, func(c ComputedColumn) bool {
		ok := c.Column == column
		return ok
	})
	return computes
}
