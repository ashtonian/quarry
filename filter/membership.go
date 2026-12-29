package filter

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// Lookup is the set a membership constraint tests a row's field against: the
// Project column (or ProjectKey columns) of the rows of Table that Where
// selects. SQL backends compile it to
// `field IN (SELECT project FROM table WHERE …)`. Identifiers are quoted, so
// they match names as created: Table is a table or view, optionally
// schema-qualified; Project and every condition column are plain column
// names.
type Lookup struct {
	Table   string
	Project string
	// ProjectKey, in place of Project, projects a key of several columns:
	// each value the lookup answers is a core.Key of a value per column, in
	// ProjectKey's order, a NULL column's value nil. As many columns,
	// together, test such a lookup: a PolicyConstraint's Fields, or
	// WhereKeyMember's.
	ProjectKey []string
	// ProjectText reads a projected column as its text where a string column
	// is tested against it, so that a text column is tested against a UUID
	// or integer key: PostgreSQL has no equality between the two. Such a
	// projected column holds strings, UUIDs or integers, whose text is their
	// canonical form. A key's column of another type, a UUID tenant beside a
	// text id, compares with its projected column as it does without
	// ProjectText, and a lookup that no string column tests is refused.
	ProjectText bool
	// Where selects the lookup rows; nil selects every row.
	Where *LookupCond
	// Filter further selects the lookup rows by a filter over the lookup
	// table's own schema, one that holds no relation predicate. SQL renders
	// it in the subquery's WHERE. Where Table names its schema, a field's
	// Table is the same name or the table's alone.
	Filter *ParsedFilter
}

// LookupOp is the comparison a LookupCond leaf makes.
type LookupOp string

const (
	// LookupOpEq selects rows whose column equals Value.
	LookupOpEq LookupOp = "eq"
	// LookupOpIn selects rows whose column is one of Values; an empty list
	// selects no row.
	LookupOpIn LookupOp = "in"
	// LookupOpNull selects rows whose column is NULL.
	LookupOpNull LookupOp = "null"
	// LookupOpMember selects rows whose column is among the values Lookup
	// projects.
	LookupOpMember LookupOp = "member"
	// LookupOpKeyMember selects rows whose Columns, together, are among the
	// keys Lookup projects (Lookup.ProjectKey).
	LookupOpKeyMember LookupOp = "key_member"
)

// LookupCond is a condition over one lookup row: a leaf comparing Column,
// or the key of several Columns, or a group of conditions all of which
// (And) or one of which (Or) hold. It has no negation, so a comparison with
// a NULL column selects nothing, exactly as in SQL. Build one with WhereEq,
// WhereIn, WhereNull, WhereMember, WhereKeyMember, WhereAll and WhereAny.
type LookupCond struct {
	Column  string
	Columns []string // LookupOpKeyMember
	Op      LookupOp
	Value   any     // LookupOpEq
	Values  []any   // LookupOpIn
	Lookup  *Lookup // LookupOpMember, LookupOpKeyMember

	// Types, when set, types a comparison's column, or each of Columns in
	// order, as scalars: the column and its values compare as a filter
	// compares the type, a decimal by value and a timestamp at its
	// instant, whatever Go types hold them, and a member's column and the
	// inner lookup's projection likewise. Unset, a comparison takes its
	// type from its values' Go types and a member compares as stored, as a
	// string where the inner lookup projects text.
	Types []core.TypeInfo

	And []*LookupCond
	Or  []*LookupCond
}

// WhereEq selects rows whose column equals v.
func WhereEq(column string, v any) *LookupCond {
	whereEq := &LookupCond{Column: column, Op: LookupOpEq, Value: v}
	return whereEq
}

// WhereIn selects rows whose column is one of vs; no values select no row.
func WhereIn(column string, vs ...any) *LookupCond {
	whereIn := &LookupCond{Column: column, Op: LookupOpIn, Values: vs}
	return whereIn
}

// WhereNull selects rows whose column is NULL.
func WhereNull(column string) *LookupCond {
	whereNull := &LookupCond{Column: column, Op: LookupOpNull}
	return whereNull
}

// WhereMember selects rows whose column is among the values l projects.
func WhereMember(column string, l *Lookup) *LookupCond {
	whereMember := &LookupCond{Column: column, Op: LookupOpMember, Lookup: l}
	return whereMember
}

// WhereKeyMember selects rows whose columns, together, are among the keys l
// projects (Lookup.ProjectKey, of as many columns). A key of one column is
// WhereMember's.
func WhereKeyMember(columns []string, l *Lookup) *LookupCond {
	cond := &LookupCond{Columns: columns, Op: LookupOpKeyMember, Lookup: l}
	return cond
}

// WhereAll selects rows every condition selects.
func WhereAll(conds ...*LookupCond) *LookupCond {
	whereAll := &LookupCond{And: conds}
	return whereAll
}

// WhereAny selects rows at least one condition selects.
func WhereAny(conds ...*LookupCond) *LookupCond {
	whereAny := &LookupCond{Or: conds}
	return whereAny
}

var (
	lookupIdent      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	lookupQualifiedT = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
)

func (l *Lookup) validate() error {
	if l == nil {
		err := filterbase.InvalidLookup("a membership constraint needs a lookup")
		return err
	}
	if !lookupQualifiedT.MatchString(l.Table) {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup table %q is not an identifier", l.Table))
		return err
	}
	if l.ProjectKey == nil {
		if !lookupIdent.MatchString(l.Project) {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q is not an identifier", l.Project))
			return err
		}
	} else {
		if l.Project != "" {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup on %s projects both Project and ProjectKey", l.Table))
			return err
		}
		err := checkLookupKey(l.ProjectKey)
		if err != nil {
			return err
		}
	}
	if l.Where != nil {
		err := l.Where.validate()
		if err != nil {
			return err
		}
	}
	if l.Filter != nil && l.Filter.ast != nil && hasRelation(l.Filter.ast.Root) {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup on %s filters by a relation, which a lookup's filter cannot hold", l.Table))
		return err
	}
	return nil
}

// ValidateProjecting refuses a lookup that cannot be built: a table or a
// column that is no identifier, a Project beside a ProjectKey, a condition
// or a filter a lookup cannot hold, or a projection (Projected) of other
// than n columns, one for a membership and a key's for a key member.
func (l *Lookup) ValidateProjecting(n int) error {
	err := l.validate()
	if err != nil {
		return err
	}
	projected := l.Projected()
	if len(projected) == n {
		return nil
	}
	if n == 1 {
		err = filterbase.InvalidLookup(fmt.Sprintf("lookup on %s projects the key (%s); a membership tests one field", l.Table, strings.Join(projected, ", ")))
		return err
	}
	err = filterbase.InvalidLookup(fmt.Sprintf("lookup on %s projects %d columns (%s) for a key of %d", l.Table, len(projected), strings.Join(projected, ", "), n))
	return err
}

// addTables adds the tables l reads to tables: its own, and those of the
// lookups its condition and its filter test membership in
// (PolicyConstraints.LookupTables). A nil l reads none.
func (l *Lookup) addTables(tables *[]string) {
	if l == nil {
		return
	}
	*tables = append(*tables, l.Table)
	l.Where.addTables(tables)
	if l.Filter != nil && l.Filter.ast != nil {
		addNodeLookupTables(l.Filter.ast.Root, tables)
	}
}

// addTables adds the tables of the lookups c and its children test
// membership in to tables.
func (c *LookupCond) addTables(tables *[]string) {
	if c == nil {
		return
	}
	c.Lookup.addTables(tables)
	for _, child := range c.And {
		child.addTables(tables)
	}
	for _, child := range c.Or {
		child.addTables(tables)
	}
}

// addNodeLookupTables adds the tables of the lookups n and its children
// test membership in to tables.
func addNodeLookupTables(n *FilterNode, tables *[]string) {
	if n == nil {
		return
	}
	n.Member.addTables(tables)
	for _, child := range n.Children {
		addNodeLookupTables(child, tables)
	}
}

// Projected are the columns l projects: Project alone, or ProjectKey.
func (l *Lookup) Projected() []string {
	if l.ProjectKey != nil {
		return l.ProjectKey
	}
	columns := []string{l.Project}
	return columns
}

// checkLookupKey refuses the columns of a key of several that are fewer
// than two, name a column twice or name one that is no identifier.
func checkLookupKey(columns []string) error {
	if len(columns) < 2 {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup key (%s) has %d columns; a key of one column is the column itself", strings.Join(columns, ", "), len(columns)))
		return err
	}
	for i, c := range columns {
		if !lookupIdent.MatchString(c) {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q is not an identifier", c))
			return err
		}
		if slices.Contains(columns[:i], c) {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup key (%s) names %q twice", strings.Join(columns, ", "), c))
			return err
		}
	}
	return nil
}

// validateTypes refuses Types on a NULL test, which compares nothing, and
// Types that do not type each compared column as a scalar, or whose type a
// compared value cannot take.
func (c *LookupCond) validateTypes() error {
	if c.Types == nil {
		return nil
	}
	compared := []string{c.Column}
	switch c.Op {
	case LookupOpKeyMember:
		compared = c.Columns
	case LookupOpNull:
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q: a NULL test has no type to compare by", c.Column))
		return err
	}
	if len(c.Types) != len(compared) {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup condition on (%s) types %d of its %d columns", strings.Join(compared, ", "), len(c.Types), len(compared)))
		return err
	}
	for i, t := range c.Types {
		if !core.IsKeyType(t.Type) {
			err := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q is typed %s; a comparison compares scalars", compared[i], t.Type))
			return err
		}
	}
	var values [][]any
	switch c.Op {
	case LookupOpEq:
		values = [][]any{{c.Value}}
	case LookupOpIn:
		for _, v := range c.Values {
			values = append(values, []any{v})
		}
	}
	for _, row := range values {
		for i, v := range row {
			if i >= len(c.Types) {
				continue
			}
			stored, err := filterbase.LookupStored(compared[i], v)
			if err != nil {
				return err
			}
			if stored == nil {
				continue
			}
			_, err = corevalue.NormalizeScalar(c.Types[i].Type, c.Types[i].NumberKind, filterbase.ProjectedValue(stored))
			if err != nil {
				err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q: %v", compared[i], err))
				return err
			}
		}
	}
	return nil
}

// validateKey checks a key condition: its Columns, and its Lookup
// projecting as many columns.
func (c *LookupCond) validateKey() error {
	if c.Column != "" {
		err := filterbase.InvalidLookup(fmt.Sprintf("lookup key condition names column %q; a key's columns are its Columns", c.Column))
		return err
	}
	err := checkLookupKey(c.Columns)
	if err != nil {
		return err
	}
	if c.Lookup == nil {
		err = filterbase.InvalidLookup(fmt.Sprintf("lookup key (%s) is a member of no lookup", strings.Join(c.Columns, ", ")))
		return err
	}
	err = c.Lookup.ValidateProjecting(len(c.Columns))
	return err
}

func (c *LookupCond) validate() error {
	if c == nil {
		err := filterbase.InvalidLookup("lookup condition is nil")
		return err
	}
	forms := 0
	if c.Column != "" || len(c.Columns) > 0 || c.Op != "" {
		forms++
	}
	if len(c.And) > 0 {
		forms++
	}
	if len(c.Or) > 0 {
		forms++
	}
	if forms != 1 {
		err := filterbase.InvalidLookup("a lookup condition is exactly one of a comparison, And or Or")
		return err
	}
	for _, g := range [][]*LookupCond{c.And, c.Or} {
		for _, child := range g {
			err := child.validate()
			if err != nil {
				return err
			}
		}
	}
	if len(c.And) > 0 || len(c.Or) > 0 {
		return nil
	}
	err := c.validateTypes()
	if err != nil {
		return err
	}
	if c.Op == LookupOpKeyMember {
		err = c.validateKey()
		return err
	}
	if c.Columns != nil {
		err = filterbase.InvalidLookup(fmt.Sprintf("lookup condition on %q is %s, which compares one column; Columns are a key condition's", c.Column, c.Op))
		return err
	}
	if !lookupIdent.MatchString(c.Column) {
		err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q is not an identifier", c.Column))
		return err
	}
	switch c.Op {
	case LookupOpEq:
		stored, err := filterbase.LookupStored(c.Column, c.Value)
		if err != nil {
			return err
		}
		if stored == nil {
			err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q compares with NULL; use WhereNull", c.Column))
			return err
		}
	case LookupOpIn:
		for _, v := range c.Values {
			stored, err := filterbase.LookupStored(c.Column, v)
			if err != nil {
				return err
			}
			if stored == nil {
				err = filterbase.InvalidLookup(fmt.Sprintf("lookup column %q lists NULL; use WhereNull", c.Column))
				return err
			}
		}
	case LookupOpNull:
	case LookupOpMember:
		if c.Lookup == nil {
			invalidLookupErr := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q is a member of no lookup", c.Column))
			return invalidLookupErr
		}
		validateProjectingErr := c.Lookup.ValidateProjecting(1)
		return validateProjectingErr
	default:
		invalidLookupErr := filterbase.InvalidLookup(fmt.Sprintf("lookup column %q has unknown operator %q", c.Column, c.Op))
		return invalidLookupErr
	}
	return nil
}

func hasRelation(n *FilterNode) bool {
	if n == nil {
		return false
	}
	if n.Field != nil && n.Field.Relation != nil {
		return true
	}
	containsFunc := slices.ContainsFunc(n.Children, hasRelation)
	return containsFunc
}

// checkMemberField refuses a field no membership tests: one that holds no
// scalar.
func checkMemberField(field *FieldSchema) error {
	if core.IsKeyType(field.DataType) {
		return nil
	}
	err := filterbase.InvalidLookup(fmt.Sprintf("membership on %s field '%s'; a membership tests a scalar field",
		field.DataType, field.ExternalName))
	return err
}

// memberNode is the AST node of a membership constraint on field.
func memberNode(field *FieldSchema, l *Lookup) (*FilterNode, error) {
	err := l.ValidateProjecting(1)
	if err != nil {
		return nil, err
	}
	err = checkMemberField(field)
	if err != nil {
		return nil, err
	}
	node := &FilterNode{Field: field, Op: OpMember, Member: l}
	return node, nil
}
