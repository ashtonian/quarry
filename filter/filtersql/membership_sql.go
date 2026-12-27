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

// buildMember compiles a membership node to an IN subquery. The field and
// the projected column compare as a filter compares the field's type
// (keyOperand): a decimal stored as "1.50" is a member where 1.5 is.
func (b *SQLBuilder) buildMember(s *buildState, node *filter.FilterNode) (string, error) {
	matched := node.Field == nil || FieldExpr(b.dialect, node.Field) == "" || node.Member == nil
	if matched {
		err := filterbase.InvalidLookup("membership node has no field expression or lookup")
		return "", err
	}
	node = b.computed(node)
	l := node.Member
	err := l.ValidateProjecting(1)
	if err != nil {
		return "", err
	}
	t := core.TypeInfo{Type: node.Field.DataType, NumberKind: node.Field.NumberKind, Enum: node.Field.Enum}
	ref, _ := storedColumn(node.Field)
	left := core.KeyColumn{Table: ref.Table, Column: ref.Column, Expr: FieldExpr(b.dialect, node.Field)}
	column := l.Projected()[0]
	right := core.KeyColumn{Table: l.Table, Column: column, Expr: quoteTable(b.dialect, l.Table) + "." + b.dialect.QuoteIdent(column)}
	operand, projected, err := memberOperands(b.dialect, l, left, right, t)
	if err != nil {
		return "", err
	}
	sub, err := b.lookupSQL(s, l, func(_ int, _ string) string { return projected })
	if err != nil {
		return "", err
	}
	member := operand + " IN " + sub
	return member, nil
}

// memberOperands are what the tested column left, typed t, and right, the
// column l projects for it, compare by: the two as a statement equates them
// (equatedOperands), or left with right's text (filter.Lookup.ProjectText).
func memberOperands(d Dialect, l *filter.Lookup, left, right core.KeyColumn, t core.TypeInfo) (string, string, error) {
	if !l.ProjectText {
		operand, projected, err := equatedOperands(d, left, right, t)
		return operand, projected, err
	}
	if t.Type != core.FieldTypeString || t.Enum != nil {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup on %s projects text, which only a string column tests; %s is %s", l.Table, left.Column, t.Type))
		return "", "", err
	}
	tested, err := d.EquatedKey(left, right, t)
	if err != nil {
		return "", "", err
	}
	text := d.textKey(right.Expr)
	return tested, text, nil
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
// Every column is qualified by the table, which may name its schema; the
// i-th projected column is read through project.
func (b *SQLBuilder) lookupSQL(s *buildState, l *filter.Lookup, project func(i int, column string) string) (string, error) {
	table := quoteTable(b.dialect, l.Table)
	projected := l.Projected()
	selected := make([]string, len(projected))
	for i, c := range projected {
		selected[i] = project(i, table+"."+b.dialect.QuoteIdent(c))
	}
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
		fb := &SQLBuilder{schema: &filter.ResourceSchema{Name: l.Table}, dialect: b.dialect, scope: b.scope, related: b.related}
		cond, err := s.selecting(func() (string, error) {
			node, err := fb.buildNode(s, filterAST.Root)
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
// Columns, IN the inner lookup's projection. Typed
// (filter.LookupCond.Types), each column and its projected column compare as
// the type compares (keyOperand); untyped, as stored.
func (b *SQLBuilder) lookupMemberSQL(s *buildState, c *filter.LookupCond, table string, q func(column string) string) (string, error) {
	columns := c.Columns
	if c.Op == filter.LookupOpMember {
		columns = []string{c.Column}
	}
	projected := c.Lookup.Projected()
	operands := make([]string, len(columns))
	selected := make([]string, len(columns))
	for i, column := range columns {
		t := core.TypeInfo{Type: core.FieldTypeString}
		if c.Types != nil {
			t = c.Types[i]
		}
		left := core.KeyColumn{Table: table, Column: column, Expr: q(column)}
		right := core.KeyColumn{Table: c.Lookup.Table, Column: projected[i],
			Expr: quoteTable(b.dialect, c.Lookup.Table) + "." + b.dialect.QuoteIdent(projected[i])}
		var err error
		operands[i], selected[i], err = memberOperands(b.dialect, c.Lookup, left, right, t)
		if err != nil {
			return "", err
		}
	}
	sub, err := b.lookupSQL(s, c.Lookup, func(i int, _ string) string {
		projection := selected[i]
		return projection
	})
	if err != nil {
		return "", err
	}
	if len(operands) == 1 {
		memberSQL := operands[0] + " IN " + sub
		return memberSQL, nil
	}
	memberSQL := "(" + strings.Join(operands, ", ") + ") IN " + sub
	return memberSQL, nil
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
