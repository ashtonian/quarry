package filtersql

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// ErrRelatedPolicyRequired is a relation predicate on a policy-scoped
// relation built without the server's policy for the target table: the
// related rows the caller may see are undecided, so nothing is built.
var ErrRelatedPolicyRequired = errors.New("filter: a policy-scoped relation is built without the target's policy")

// buildRelated compiles a filter.OpSome / filter.OpNone relation predicate
// to one correlated EXISTS / NOT EXISTS over the related rows: the junction
// or target rows correlated to the owner, held to the tenant (or the
// target's policy) and to live rows, satisfying the node's child — the
// target's own filter — on one row. Each depth has its own aliases, so a
// relation back to the owner's table does not shadow it. Every relation
// subquery is built here, a pair table the relation tag declares included
// (buildPairTable).
func (b *SQLBuilder) buildRelated(s *buildState, node *filter.FilterNode) (string, error) {
	rel, target := node.Field.Relation, node.Field.Related
	if target == nil {
		err := filterbase.UnresolvableRelation(node.Field.ExternalName, "has no target resource to filter")
		return "", err
	}
	err := rel.Check()
	if err != nil {
		err = filterbase.UnresolvableRelation(node.Field.ExternalName, err.Error())
		return "", err
	}
	// The target's predicates read its computed columns.
	exprs := target.ComputedSQL()
	depth := b.depth + 1
	visible := append([]string{b.schema.Name}, b.visible...)
	bind := s.binder(b.dialect)
	d := b.dialect
	hints, targetHints := PairHints(d, rel), d.PlanHints().Over(rel.TargetTypes)

	join := relationTableAlias(rel.JoinTable, depth, visible)
	related := join
	if rel.TargetTable != "" {
		join = "rel" + strconv.Itoa(depth) + "__"
		related = relationTableAlias(rel.TargetTable, depth, append(visible, join))
	}

	var sb strings.Builder
	if node.Op == filter.OpNone {
		sb.WriteString("NOT ")
	}
	sb.WriteString("EXISTS (SELECT 1 FROM ")
	writeTable(&sb, d, rel.JoinTable, join)
	if rel.TargetTable != "" {
		on, err := correlation(d, keyColumnsOn{rel.TargetTable, related, rel.TargetKeys}, keyColumnsOn{rel.JoinTable, join, rel.TargetColumns}, rel.TargetTypes)
		if err != nil {
			err = fmt.Errorf("relation %s: %w", node.Field.ExternalName, err)
			return "", err
		}
		sb.WriteString(" JOIN ")
		writeTable(&sb, d, rel.TargetTable, related)
		sb.WriteString(" ON " + on)
	}
	owner := keyColumnsOn{b.rowsTable(), b.schema.Name, rel.OwnerColumns()}
	correlated, err := pairsOf(d, rel, keyColumnsOn{rel.JoinTable, join, rel.SourceColumns}, owner)
	if err != nil {
		err = fmt.Errorf("relation %s: %w", node.Field.ExternalName, err)
		return "", err
	}
	sb.WriteString(" WHERE " + correlated)

	// A policy-scoped relation declares no tenant column on its target:
	// the policy below decides which target rows are visible.
	scope, err := b.scope.clause(d, hints, rel.JoinTable, rel.TenantColumn, join, joinTenantType(node.Field), bind)
	if err != nil {
		return "", err
	}
	sb.WriteString(scope)
	if rel.DeletedColumn != "" {
		sb.WriteString(" AND " + hints.Scoping(qualified(d, join, rel.DeletedColumn)+" IS NULL"))
	}
	targetScope, err := b.scope.clause(d, targetHints, rel.TargetTable, rel.TargetTenant, related, tenantColumnType(target, rel.TargetTenant), bind)
	if err != nil {
		return "", err
	}
	sb.WriteString(targetScope)
	if rel.TargetDeleted != "" {
		sb.WriteString(" AND " + targetHints.Scoping(qualified(d, related, rel.TargetDeleted)+" IS NULL"))
	}

	nested := (*filter.FilterNode)(nil)
	if len(node.Children) > 0 {
		nested = node.Children[0]
	}
	if rel.Policy {
		nested, err = b.related.on(node.Field, nested)
		if err != nil {
			return "", err
		}
	}
	if nested != nil {
		if related != target.Name {
			nested, err = rebaseNode(nested, target.Name, related, exprs)
			if err != nil {
				err = fmt.Errorf("relation %s: %w", node.Field.ExternalName, err)
				return "", err
			}
		}
		nb := &SQLBuilder{
			schema: &filter.ResourceSchema{Name: related}, table: targetTable(rel), dialect: b.dialect, scope: b.scope, related: b.related,
			depth: depth, visible: append(visible, join, related), exprs: exprs,
		}
		cond, err := s.selecting(func() (string, error) {
			nbNode, buildNodeErr := nb.buildNode(s, nested)
			return nbNode, buildNodeErr
		})
		if err != nil {
			return "", err
		}
		sb.WriteString(" AND " + cond)
	}
	sb.WriteByte(')')
	sbString := sb.String()
	return sbString, nil
}

// joinTenantType is the declared type of a relation's join-table tenant
// column: the target's, when the join table is the target's own table; ""
// for a pair table, which declares no types.
func joinTenantType(f *filter.FieldSchema) core.FieldType {
	if f.Relation.TargetTable != "" {
		return ""
	}
	tenantType := tenantColumnType(f.Related, f.Relation.TenantColumn)
	return tenantType
}

// relationTableAlias is table itself unless a name already in scope is
// table's in any case (namedIn), else a name unique to the depth and apart
// from those in scope.
func relationTableAlias(table string, depth int, visible []string) string {
	held := func(name string) bool {
		named := dialect.NamedIn(visible, name)
		return named
	}
	if !held(table) {
		return table
	}
	tableAlias := dialect.NameApart(table+"_rel"+strconv.Itoa(depth)+"__", held)
	return tableAlias
}

// writeTable writes table as a FROM item named alias, both quoted: an alias
// made from a table's name is the name's exact spelling too.
func writeTable(sb *strings.Builder, d Dialect, table, alias string) {
	sb.WriteString(d.QuoteIdent(table))
	if alias != table {
		sb.WriteByte(' ')
		sb.WriteString(d.QuoteIdent(alias))
	}
}

// rebaseNode is n with every field moved from table to alias: expressions
// that are table's columns, or JSON paths into them, name alias instead.
// SQL's unknown names no table and stays as it is. A field computed some
// other way (a column mapper's expression, or one of computed), or raw
// policy SQL, names table's columns itself, so it cannot be moved and is an
// error.
func rebaseNode(n *filter.FilterNode, table, alias string, computed columnExprs) (*filter.FilterNode, error) {
	rebased, err := moveNode(n, fieldMove{
		field: func(f *filter.FieldSchema) (*filter.FieldSchema, error) {
			field, err := rebaseField(f, table, alias, computed)
			return field, err
		},
		rawSQL: func() error {
			err := fmt.Errorf("raw SQL names the columns of %s itself: a relation, or a statement that gives the table an alias, cannot apply it", table)
			return err
		},
		moved: map[*filter.FieldSchema]*filter.FieldSchema{},
	})
	return rebased, err
}

// fieldMove is what moveNode does to a filter: field is the field that takes
// a field's place, asked once for each, and rawSQL whether raw SQL, whose
// columns nothing can move, may stay as it is.
type fieldMove struct {
	field  func(*filter.FieldSchema) (*filter.FieldSchema, error)
	rawSQL func() error
	moved  map[*filter.FieldSchema]*filter.FieldSchema
}

// moveNode is n with every field that reads a column of its table moved. A
// nested relation correlates to its owner and its own predicates are its
// target's, and an element field or element path stays a placeholder: its own
// `$some` / `$none` binds it to the element alias.
func moveNode(n *filter.FilterNode, move fieldMove) (*filter.FilterNode, error) {
	if n == nil {
		return nil, nil
	}
	if n.Op == filter.OpUnknown {
		return n, nil
	}
	if n.Op == filter.OpRawSQL {
		err := move.rawSQL()
		return n, err
	}
	out := *n
	if n.Field != nil && n.Field.Relation == nil && !filterbase.IsElement(n.Field) && !filterbase.IsElementPath(n.Field) {
		f, err := move.one(n.Field)
		if err != nil {
			return nil, err
		}
		out.Field = f
	}
	if n.Keys != nil {
		fields, err := move.each(n.Keys.Fields)
		if err != nil {
			return nil, err
		}
		ks := *n.Keys
		ks.Fields = fields
		out.Keys = &ks
	}
	if n.KeyFields != nil {
		fields, err := move.each(n.KeyFields)
		if err != nil {
			return nil, err
		}
		out.KeyFields = fields
	}
	if n.Field != nil && n.Field.Relation != nil {
		out.Children = n.Children
		node := &out
		return node, nil
	}
	if len(n.Children) > 0 {
		out.Children = make([]*filter.FilterNode, len(n.Children))
		for i, c := range n.Children {
			mc, err := moveNode(c, move)
			if err != nil {
				return nil, err
			}
			out.Children[i] = mc
		}
	}
	node := &out
	return node, nil
}

func (m fieldMove) one(f *filter.FieldSchema) (*filter.FieldSchema, error) {
	held, ok := m.moved[f]
	if ok {
		return held, nil
	}
	field, err := m.field(f)
	if err != nil {
		return nil, err
	}
	m.moved[f] = field
	return field, nil
}

func (m fieldMove) each(fields []*filter.FieldSchema) ([]*filter.FieldSchema, error) {
	out := make([]*filter.FieldSchema, len(fields))
	for i, f := range fields {
		field, err := m.one(f)
		if err != nil {
			return nil, err
		}
		out[i] = field
	}
	return out, nil
}

func rebaseField(f *filter.FieldSchema, table, alias string, computed columnExprs) (*filter.FieldSchema, error) {
	c := *f
	switch {
	case f.Path != nil:
		if f.Path.Expr != "" || f.Path.Table != table {
			err := notMovable(f, table)
			return nil, err
		}
		p := *f.Path
		p.Table = alias
		c.Path = &p
	case f.Expr == "" && f.Table == table && !computed.computes(f):
		// The alias reads the table's column, whose type it compares.
		stored, _ := storedColumn(f)
		filterbase.OfField(&c).Stored = filterbase.Column(stored)
	default:
		err := notMovable(f, table)
		return nil, err
	}
	c.Table = alias
	field := &c
	return field, nil
}

// notMovable refuses f, whose expression names table's columns itself.
func notMovable(f *filter.FieldSchema, table string) error {
	err := fmt.Errorf("field %s is not a column of %s: a relation, or a statement that gives the table an alias, cannot filter by it", f.ExternalName, table)
	return err
}
