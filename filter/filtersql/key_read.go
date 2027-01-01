package filtersql

import (
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
)

// keyRead is a WHERE that holds its rows to a list of keys: the conditions
// of one conjunction, by what each does for finding them. The list and the
// equalities beside it name each row by a key of its table, so the
// statement reads no more rows than the list has members, whatever else it
// asks of them.
type keyRead struct {
	// list is the `$in` of a key's column, or the key set of several.
	list *filter.FilterNode
	// equal are the equalities that, with list, compare a whole key, and
	// the tenant's, which the key's index may lead with.
	equal []*filter.FilterNode
	// live is the test of the deleted column that a key unique among the
	// live rows alone needs, nil for any other key: the key's index is
	// partial on it.
	live *filter.FilterNode
	// rest are the other conditions, which decide which of the rows found
	// are read.
	rest []*filter.FilterNode
}

// uniqueKeys are the column sets a row of schema's is found by: its key,
// then each unique constraint's.
func uniqueKeys(schema *filter.ResourceSchema) []filter.UniqueColumns {
	keys := make([]filter.UniqueColumns, 0, len(schema.Unique)+1)
	if len(schema.PrimaryKey) > 0 {
		keys = append(keys, filter.UniqueColumns{Columns: schema.PrimaryKey})
	}
	keys = append(keys, schema.Unique...)
	return keys
}

// keyRead is root as a read that its keys find the rows of, when one of its
// conjuncts lists a key of schema's table; ok is false for any other root,
// and for a list alone, which nothing stands beside.
func (b *SQLBuilder) keyRead(root *filter.FilterNode, schema *filter.ResourceSchema) (keyRead, bool) {
	nodes := conjuncts(nil, root)
	if len(nodes) < 2 {
		return keyRead{}, false
	}
	lists := make([][]string, len(nodes))
	listed := false
	equal := map[string]*filter.FilterNode{}
	deleted := map[string]*filter.FilterNode{}
	for i, node := range nodes {
		lists[i] = b.listedColumns(node)
		listed = listed || len(lists[i]) > 0
		column, ok := b.comparedColumn(node)
		if !ok {
			continue
		}
		switch node.Op {
		case filter.OpEq:
			equal[column] = node
		case filter.OpNull:
			deleted[column] = node
		}
	}
	if !listed {
		return keyRead{}, false
	}
	for _, key := range uniqueKeys(schema) {
		live := deleted[key.LiveOn]
		if key.LiveOn != "" && live == nil {
			continue
		}
		for i, columns := range lists {
			joined, whole := completes(key.Columns, columns, equal, schema.TenantColumn)
			if !whole {
				continue
			}
			read := keyRead{list: nodes[i], equal: joined, live: live}
			for _, node := range nodes {
				if node != read.list && node != live && !slices.Contains(joined, node) {
					read.rest = append(read.rest, node)
				}
			}
			return read, true
		}
	}
	return keyRead{}, false
}

// completes reports whether a list of columns and the equalities beside it
// compare every column of key, and returns the equalities that do: those on
// key's other columns, then tenant's when neither compares it.
func completes(key, columns []string, equal map[string]*filter.FilterNode, tenant string) ([]*filter.FilterNode, bool) {
	var joined []*filter.FilterNode
	found := false
	for _, column := range key {
		if slices.Contains(columns, column) {
			found = true
			continue
		}
		node, ok := equal[column]
		if !ok {
			return nil, false
		}
		joined = append(joined, node)
	}
	if !found {
		return nil, false
	}
	scope, ok := equal[tenant]
	if ok && !slices.Contains(columns, tenant) && !slices.Contains(joined, scope) {
		joined = append([]*filter.FilterNode{scope}, joined...)
	}
	return joined, true
}

// conjuncts appends to nodes the conditions root is the conjunction of, a
// conjunction within it included.
func conjuncts(nodes []*filter.FilterNode, root *filter.FilterNode) []*filter.FilterNode {
	if root == nil || root.Op != filter.OpAnd || len(root.Children) == 0 {
		nodes = append(nodes, root)
		return nodes
	}
	for _, child := range root.Children {
		nodes = conjuncts(nodes, child)
	}
	return nodes
}

// listedColumns are the columns of the row's table that node lists the
// values of: one for `$in`, each of a key set's; none for any other node.
func (b *SQLBuilder) listedColumns(node *filter.FilterNode) []string {
	if node == nil {
		return nil
	}
	switch node.Op {
	case filter.OpIn:
		column, ok := b.keyColumn(node.Field)
		if !ok {
			return nil
		}
		columns := []string{column}
		return columns
	case filter.OpKeyIn:
		if node.Keys == nil {
			return nil
		}
		columns := make([]string, len(node.Keys.Fields))
		for i, f := range node.Keys.Fields {
			column, ok := b.keyColumn(f)
			if !ok {
				return nil
			}
			columns[i] = column
		}
		return columns
	}
	return nil
}

// comparedColumn is the column of the row's table that node compares with
// one value, or tests for NULL. An equality with NULL, which no row meets,
// names none.
func (b *SQLBuilder) comparedColumn(node *filter.FilterNode) (string, bool) {
	if node == nil {
		return "", false
	}
	switch node.Op {
	case filter.OpNull:
		column, ok := b.keyColumn(node.Field)
		return column, ok
	case filter.OpEq:
		column, ok := b.keyColumn(node.Field)
		if !ok {
			return "", false
		}
		_, null, err := corevalue.StoredValue(node.Value)
		if null || err != nil {
			return "", false
		}
		return column, true
	}
	return "", false
}

// keyColumn is the column f reads, when it is one of the row's table that a
// key may hold and its index serve: no path, relation or computed column,
// and no decimal (PlanHints.Over).
func (b *SQLBuilder) keyColumn(f *filter.FieldSchema) (string, bool) {
	if f == nil || f.Relation != nil || f.Path != nil || f.Expr != "" || f.Column == "" {
		return "", false
	}
	if !core.IsKeyType(f.DataType) || b.exprs.computes(f) {
		return "", false
	}
	// SQLite compares these by a function of the column.
	if f.DataType == core.FieldTypeDecimal || f.DataType == core.FieldTypeInterval {
		return "", false
	}
	return f.Column, true
}

// buildWhere builds root, the predicate a statement over schema's rows
// selects them with. Where the database needs to be told which condition
// finds them (Dialect.PlanHints), a read by keys tells it here, and here
// alone: below root a condition stands beside others the statement may find
// the row by.
func (b *SQLBuilder) buildWhere(s *buildState, root *filter.FilterNode, schema *filter.ResourceSchema) (string, error) {
	hints := b.dialect.PlanHints()
	if hints.Needed() {
		read, keyed := b.keyRead(root, schema)
		if keyed {
			where, err := b.buildKeyRead(s, read, hints)
			return where, err
		}
	}
	where, err := b.buildNode(s, root)
	return where, err
}

// buildKeyRead builds r so that the database looks each key up and holds
// the rows found to the rest:
//
//	(likelihood("docs"."id" IN (SELECT +value FROM json_each(?1)), 0.000001)
//	  AND likely("docs"."tenant_id" = ?2) AND +("docs"."deleted_at" IS NULL))
//
// A list that is a key of several columns by itself takes no hint: its key's
// index is the one unique on it, and the hint would make one that leads with
// any column of it, such as the tenant's, look as selective.
func (b *SQLBuilder) buildKeyRead(s *buildState, r keyRead, hints PlanHints) (string, error) {
	list, err := b.buildNode(s, r.list)
	if err != nil {
		return "", err
	}
	if len(r.equal) > 0 {
		list = hints.Finding(list)
	}
	terms := []string{list}
	scoping := slices.Clip(r.equal)
	if r.live != nil {
		scoping = append(scoping, r.live)
	}
	for _, node := range scoping {
		var term string
		term, err = b.buildNode(s, node)
		if err != nil {
			return "", err
		}
		terms = append(terms, hints.Scoping(term))
	}
	if len(r.rest) > 0 {
		rest := make([]string, len(r.rest))
		for i, node := range r.rest {
			rest[i], err = b.buildNode(s, node)
			if err != nil {
				return "", err
			}
		}
		terms = append(terms, hints.residualAll(rest))
	}
	where := "(" + strings.Join(terms, " AND ") + ")"
	return where, nil
}
