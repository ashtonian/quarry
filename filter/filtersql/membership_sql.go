package filtersql

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// testedColumn is a column a membership tests against the one a lookup
// projects for it, compared as its type t compares.
type testedColumn struct {
	column core.KeyColumn
	t      core.TypeInfo
}

// buildMember compiles a membership node, of a field or of a key's columns,
// to an IN subquery (memberIn).
func (b *SQLBuilder) buildMember(s *buildState, node *filter.FilterNode) (string, error) {
	fields := node.KeyFields
	if node.Op == filter.OpMember {
		fields = []*filter.FieldSchema{node.Field}
	}
	if node.Member == nil || len(fields) == 0 {
		err := filterbase.InvalidLookup("membership node has no field expression or lookup")
		return "", err
	}
	tested := make([]testedColumn, len(fields))
	for i, f := range fields {
		held := ""
		if f != nil {
			held = FieldExpr(b.dialect, f)
		}
		if held == "" {
			err := filterbase.InvalidLookup("membership node has no field expression or lookup")
			return "", err
		}
		f = b.exprs.field(f)
		ref, _ := storedColumn(f)
		tested[i] = testedColumn{
			column: core.KeyColumn{Table: ref.Table, Column: ref.Column, Expr: FieldExpr(b.dialect, f)},
			t:      core.TypeInfo{Type: f.DataType, NumberKind: f.NumberKind, Enum: f.Enum},
		}
	}
	member, err := b.memberIn(s, node.Member, tested)
	return member, err
}

// memberIn renders a membership: the tested column, or the row of several,
// IN the subquery of the columns l projects for them, in order. A column
// and the one projected for it compare as a filter compares the column's
// type (memberOperands): a decimal stored as "1.50" is a member where 1.5
// is.
func (b *SQLBuilder) memberIn(s *buildState, l *filter.Lookup, tested []testedColumn) (string, error) {
	err := l.ValidateProjecting(len(tested))
	if err != nil {
		return "", err
	}
	err = checkProjectText(l, tested)
	if err != nil {
		return "", err
	}
	table := quoteTable(b.dialect, l.Table)
	operands := make([]string, len(tested))
	selected := make([]string, len(tested))
	for i, column := range l.Projected() {
		right := core.KeyColumn{Table: l.Table, Column: column, Expr: table + "." + b.dialect.QuoteIdent(column)}
		operands[i], selected[i], err = memberOperands(b.dialect, l, tested[i], right)
		if err != nil {
			return "", err
		}
	}
	sub, err := b.lookupSQL(s, l, selected)
	if err != nil {
		return "", err
	}
	if len(operands) == 1 {
		member := operands[0] + " IN " + sub
		return member, nil
	}
	member := "(" + strings.Join(operands, ", ") + ") IN " + sub
	return member, nil
}

// testsText reports whether a lookup's projected column is read as its text
// where a column of type t is tested against it (filter.Lookup.ProjectText):
// a string column, whose equality with a UUID or an integer PostgreSQL
// lacks. A database enum's labels are no text to it.
func testsText(t core.TypeInfo) bool {
	text := t.Type == core.FieldTypeString && t.Enum == nil
	return text
}

// checkProjectText refuses a lookup that projects text (Lookup.ProjectText)
// for no string column.
func checkProjectText(l *filter.Lookup, tested []testedColumn) error {
	if !l.ProjectText {
		return nil
	}
	described := make([]string, len(tested))
	for i, c := range tested {
		if testsText(c.t) {
			return nil
		}
		described[i] = fmt.Sprintf("%s is %s", c.column.Column, c.t.Type)
	}
	err := filterbase.InvalidLookup(fmt.Sprintf("lookup on %s projects text, which only a string column tests; %s", l.Table, strings.Join(described, ", ")))
	return err
}

// memberOperands are what the tested column and right, the column l projects
// for it, compare by: the two as a statement equates them
// (equatedOperands), or the tested column with right's text where l projects
// text and the column holds it (testsText).
func memberOperands(d Dialect, l *filter.Lookup, tested testedColumn, right core.KeyColumn) (string, string, error) {
	if !l.ProjectText || !testsText(tested.t) {
		operand, projected, err := equatedOperands(d, tested.column, right, tested.t)
		return operand, projected, err
	}
	operand, err := d.EquatedKey(tested.column, right, tested.t)
	if err != nil {
		return "", "", err
	}
	text := d.textKey(right.Expr)
	return operand, text, nil
}

// lookupRenderFailed is err, the dialect's failure to render a lookup's
// condition on subject (a column or a key's columns): a table whose catalog
// the dialect lacks (core.ErrCatalogUnchecked) stays that, which reading the
// catalog cures; anything else is the policy's fault
// (filterbase.InvalidLookup).
func lookupRenderFailed(subject string, err error) error {
	if errors.Is(err, core.ErrCatalogUnchecked) {
		unchecked := fmt.Errorf("%s: %w", subject, err)
		return unchecked
	}
	invalid := filterbase.InvalidLookup(fmt.Sprintf("%s: %v", subject, err))
	return invalid
}

// lookupSQL renders a lookup as the subquery `(SELECT project FROM table
// WHERE …)`: its condition, then its filter on the table's own columns.
// Every column is qualified by the table, which may name its schema;
// selected is the SQL that reads each projected column.
func (b *SQLBuilder) lookupSQL(s *buildState, l *filter.Lookup, selected []string) (string, error) {
	table := quoteTable(b.dialect, l.Table)
	var sb strings.Builder
	sb.WriteString("(SELECT ")
	sb.WriteString(strings.Join(selected, ", "))
	sb.WriteString(" FROM ")
	sb.WriteString(table)
	var where []string
	if l.Where != nil {
		cond, err := b.lookupCondSQL(s, l.Where, l.Table)
		if err != nil {
			return "", err
		}
		where = append(where, cond)
	}
	filterAST := l.Filter.AST()
	if filterAST != nil && filterAST.Root != nil {
		root, err := lookupFilter(filterAST.Root, l.Table)
		if err != nil {
			return "", err
		}
		fb := &SQLBuilder{schema: &filter.ResourceSchema{Name: l.Table}, dialect: b.dialect, scope: b.scope, related: b.related}
		cond, err := s.selecting(func() (string, error) {
			node, err := fb.buildNode(s, root)
			return node, err
		})
		if err != nil {
			return "", err
		}
		where = append(where, cond)
	}
	if len(where) > 0 {
		sb.WriteString(" WHERE ")
		sb.WriteString(strings.Join(where, " AND "))
	}
	sb.WriteByte(')')
	sql := sb.String()
	return sql, nil
}

// lookupFilter is n, a filter on the rows of table, as the lookup's subquery
// reads them. A table named with its schema is called by its own name alone
// there, which a field naming the table either way takes, and the field
// compares as the catalog declares its column of table. A field that reads
// anything else, and raw SQL, stay as they are.
func lookupFilter(n *filter.FilterNode, table string) (*filter.FilterNode, error) {
	_, name, qualified := strings.CutLast(table, ".")
	if !qualified {
		return n, nil
	}
	moved, err := moveNode(n, fieldMove{
		field: func(f *filter.FieldSchema) (*filter.FieldSchema, error) {
			field := lookupField(f, table, name)
			return field, nil
		},
		rawSQL: func() error { return nil },
		moved:  map[*filter.FieldSchema]*filter.FieldSchema{},
	})
	return moved, err
}

// lookupField is f reading table, a name with its schema, by name, the
// table's alone.
func lookupField(f *filter.FieldSchema, table, name string) *filter.FieldSchema {
	ofTable := func(named string) bool {
		own := named == table || named == name
		return own
	}
	c := *f
	if f.Path != nil && ofTable(f.Path.Table) {
		path := *f.Path
		path.Table = name
		c.Path = &path
	}
	if ofTable(f.Table) {
		c.Table = name
		if f.Path == nil && f.Expr == "" {
			filterbase.OfField(&c).Stored = filterbase.Column{Table: table, Column: f.Column}
		}
	}
	field := &c
	return field
}

// lookupCondSQL renders c on the columns of the lookup table, which may
// name its schema.
func (b *SQLBuilder) lookupCondSQL(s *buildState, c *filter.LookupCond, lookupTable string) (string, error) {
	bind := s.binder(b.dialect)
	table := quoteTable(b.dialect, lookupTable)
	q := func(column string) string {
		text := table + "." + b.dialect.QuoteIdent(column)
		return text
	}
	join := func(children []*filter.LookupCond, sep string) (string, error) {
		parts := make([]string, len(children))
		for i, child := range children {
			part, err := b.lookupCondSQL(s, child, lookupTable)
			if err != nil {
				return "", err
			}
			parts[i] = part
		}
		text := "(" + strings.Join(parts, sep) + ")"
		return text, nil
	}
	switch {
	case len(c.And) > 0:
		condSQL, err := join(c.And, " AND ")
		return condSQL, err
	case len(c.Or) > 0:
		condSQL, err := join(c.Or, " OR ")
		return condSQL, err
	}
	switch c.Op {
	case filter.LookupOpEq:
		stored, err := filterbase.LookupStored(c.Column, c.Value)
		if err != nil {
			return "", err
		}
		matched := c.Types == nil && !core.IsKeyType(core.TypeOf(reflect.TypeOf(stored)).Type)
		if matched {
			// A value of no scalar type binds as the driver encodes it.
			condSQL := q(c.Column) + " = " + bind(c.Value)
			return condSQL, nil
		}
		// As `$eq` compares its type: a decimal by value, a timestamp as
		// its canonical text.
		column, values, err := lookupSet(&filter.LookupCond{Column: c.Column, Values: []any{c.Value}, Types: c.Types}, q(c.Column))
		if err != nil {
			return "", err
		}
		filterbase.OfField(column).Stored = filterbase.Column{Table: lookupTable, Column: c.Column}
		sql, err := b.dialect.Condition(column, filter.OpEq, values[0], bind)
		if err != nil {
			err = lookupRenderFailed(fmt.Sprintf("lookup column %q", c.Column), err)
			return "", err
		}
		return sql, nil
	case filter.LookupOpIn:
		if len(c.Values) == 0 {
			return "1=0", nil
		}
		column, members, err := lookupSet(c, q(c.Column))
		if err != nil {
			return "", err
		}
		filterbase.OfField(column).Stored = filterbase.Column{Table: lookupTable, Column: c.Column}
		sql, err := b.dialect.memberSet(column, members, true, bind)
		if err != nil {
			// The lookup is the server's: its values are no request's fault.
			err = lookupRenderFailed(fmt.Sprintf("lookup column %q", c.Column), err)
			return "", err
		}
		return sql, nil
	case filter.LookupOpMember, filter.LookupOpKeyMember:
		condSQL, err := b.lookupMemberSQL(s, c, lookupTable, q)
		return condSQL, err
	}
	condSQL := q(c.Column) + " IS NULL"
	return condSQL, nil
}

// lookupMemberSQL renders a member condition: its column, or the row of its
// Columns, IN the inner lookup's projection (memberIn). Typed
// (filter.LookupCond.Types), each column and its projected column compare as
// the type compares; untyped, as stored.
func (b *SQLBuilder) lookupMemberSQL(s *buildState, c *filter.LookupCond, table string, q func(column string) string) (string, error) {
	columns := c.Columns
	if c.Op == filter.LookupOpMember {
		columns = []string{c.Column}
	}
	tested := make([]testedColumn, len(columns))
	for i, column := range columns {
		t := core.TypeInfo{Type: core.FieldTypeString}
		if c.Types != nil {
			t = c.Types[i]
		}
		tested[i] = testedColumn{column: core.KeyColumn{Table: table, Column: column, Expr: q(column)}, t: t}
	}
	member, err := b.memberIn(s, c.Lookup, tested)
	return member, err
}

// lookupSet is a filter.WhereIn list as the set `$in` binds: its column,
// read as expr, typed by its Types, or else by its values' Go type
// (core.TypeOf), one scalar type for all of them, and each value in that
// type's canonical form, so the dialect binds the list as one parameter
// whatever its length. Either way a value is read as the database holds it
// first (filterbase.LookupStored), so a scanned pointer or a driver.Valuer
// is typed and compared as the value it stands for.
func lookupSet(c *filter.LookupCond, expr string) (*filter.FieldSchema, []any, error) {
	stored := make([]any, len(c.Values))
	for i, v := range c.Values {
		s, err := filterbase.LookupStored(c.Column, v)
		if err != nil {
			return nil, nil, err
		}
		if s == nil {
			err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q lists NULL; use WhereNull", c.Column))
			return nil, nil, err
		}
		stored[i] = s
	}
	if c.Types != nil {
		t := c.Types[0]
		members := make([]any, len(stored))
		for i, v := range stored {
			m, err := corevalue.NormalizeScalar(t.Type, t.NumberKind, filterbase.ProjectedValue(v))
			if err != nil {
				err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q: %v", c.Column, err))
				return nil, nil, err
			}
			members[i] = m
		}
		field := keyField(c.Column, expr, t)
		return field, members, nil
	}
	var typ core.FieldType
	members := make([]any, len(stored))
	for i, v := range stored {
		info := core.TypeOf(reflect.TypeOf(v))
		if !core.IsKeyType(info.Type) {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q lists %s, no scalar value", c.Column, corebase.JSONKind(v)))
			return nil, nil, err
		}
		if typ == "" {
			typ = info.Type
		} else if info.Type != typ {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q lists %s and %s values; a set holds one type", c.Column, typ, info.Type))
			return nil, nil, err
		}
		m, err := corevalue.NormalizeScalar(typ, info.NumberKind, v)
		if err != nil {
			err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q: %v", c.Column, err))
			return nil, nil, err
		}
		members[i] = m
	}
	column := lookupColumn(c.Column, expr, typ)
	return column, members, nil
}

// lookupColumn is a lookup column, read as expr, as a field of the type its
// values have: a lookup has no schema, so a comparison takes its type from
// its value, and renders as a field of that type does.
func lookupColumn(name, expr string, typ core.FieldType) *filter.FieldSchema {
	field := &filter.FieldSchema{ExternalName: name, Column: name, Expr: expr, DataType: typ}
	return field
}
