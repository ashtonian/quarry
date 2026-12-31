//go:build unit

package filter_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

// walkSchema is orders related to customers, who are related to regions,
// each with a field called name.
func walkSchema() *filter.ResourceSchema {
	field := func(table, name string, dataType core.FieldType) *filter.FieldSchema {
		f := &filter.FieldSchema{ExternalName: name, Table: table, Column: name, DataType: dataType, Indexed: true, AllowedOperators: filter.OperatorsFor(dataType, false)}
		return f
	}
	relation := func(table, name string, related *filter.ResourceSchema) *filter.FieldSchema {
		f := &filter.FieldSchema{
			ExternalName: name, Table: table, DataType: core.FieldTypeString, Indexed: true, Related: related,
			AllowedOperators: []filter.FilterOperator{filter.OpSome, filter.OpNone, filter.OpEvery, filter.OpIs, filter.OpEq, filter.OpIn},
			Relation:         &core.RelationSchema{JoinTable: related.Name, SourceColumns: []string{"owner_id"}, TargetColumns: []string{"id"}},
		}
		return f
	}
	regions := &filter.ResourceSchema{Name: "regions", PrimaryKey: []string{"id"}, Fields: map[string]*filter.FieldSchema{
		"id": field("regions", "id", core.FieldTypeString), "name": field("regions", "name", core.FieldTypeString),
	}}
	customers := &filter.ResourceSchema{Name: "customers", PrimaryKey: []string{"id"}, Fields: map[string]*filter.FieldSchema{
		"id": field("customers", "id", core.FieldTypeString), "name": field("customers", "name", core.FieldTypeString),
		"region": relation("customers", "region", regions),
	}}
	scores := field("orders", "scores", core.FieldTypeArray)
	scores.Elem = core.FieldTypeInt
	scores.AllowedOperators = []filter.FilterOperator{filter.OpSome}
	orders := &filter.ResourceSchema{Name: "orders", PrimaryKey: []string{"id"}, Fields: map[string]*filter.FieldSchema{
		"id": field("orders", "id", core.FieldTypeString), "name": field("orders", "name", core.FieldTypeString),
		"total": field("orders", "total", core.FieldTypeInt), "scores": scores,
		"customer": relation("orders", "customer", customers),
	}}
	return orders
}

func parseWalked(t *testing.T, text string) *filter.ParsedFilter {
	t.Helper()
	schema := walkSchema()
	ast, err := filter.NewFilterParser(schema, nil).Parse(text)
	require.NoError(t, err)
	parsed := filter.NewParsedFilterFor(schema, ast)
	return parsed
}

// nested has each logical operator, and a relation predicate that holds a
// second one.
const nested = `{"$or":[
	{"$and":[{"name":"a"},{"total":{"$gt":5}}]},
	{"$not":{"total":{"$lt":1}}},
	{"customer":{"$some":{"name":"b","region":{"$is":{"name":"c"}}}}}
]}`

// describe names a node by its operator, and by its field where it has one.
func describe(n *filter.FilterNode) string {
	if n.Field == nil {
		name := string(n.Op)
		return name
	}
	name := n.Field.Table + "." + n.Field.ExternalName + " " + string(n.Op)
	return name
}

func TestFilterAST_Walk(t *testing.T) {
	failed := errors.New("no name filters here")
	whole := []string{
		"or",
		"and", "orders.name eq", "orders.total gt",
		"not", "orders.total lt",
		"orders.customer some", "and", "customers.name eq", "customers.region some", "regions.name eq",
	}
	for _, tt := range []struct {
		name   string
		filter string
		answer func(n *filter.FilterNode) error
		want   []string
		err    error
	}{
		{"every node, a node before its children", nested, func(*filter.FilterNode) error { return nil }, whole, nil},
		{"no children of a relation", nested, func(n *filter.FilterNode) error {
			if n.Field != nil && n.Field.Relation != nil {
				return filter.ErrSkipChildren
			}
			return nil
		}, whole[:7], nil},
		{"no children of the first group", nested, func(n *filter.FilterNode) error {
			if n.Op == filter.OpAnd {
				return filter.ErrSkipChildren
			}
			return nil
		}, []string{"or", "and", "not", "orders.total lt", "orders.customer some", "and"}, nil},
		{"up to the node the visitor stops at", nested, func(n *filter.FilterNode) error {
			if n.Op == filter.OpNot {
				return filter.ErrStopWalk
			}
			return nil
		}, whole[:5], nil},
		{"up to the visitor's own error", nested, func(n *filter.FilterNode) error {
			if n.Field != nil && n.Field.ExternalName == "name" {
				return failed
			}
			return nil
		}, whole[:3], failed},
		{"nothing of an empty filter", `{}`, func(*filter.FilterNode) error { return failed }, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var visited []string
			err := parseWalked(t, tt.filter).AST().Walk(func(n *filter.FilterNode) error {
				visited = append(visited, describe(n))
				answer := tt.answer(n)
				return answer
			})
			assert.Equal(t, tt.want, visited)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestParsedFilter_FieldsAndRelations(t *testing.T) {
	names := func(fields []*filter.FieldSchema) []string {
		var out []string
		for _, f := range fields {
			out = append(out, f.Table+"."+f.ExternalName)
		}
		return out
	}
	for _, tt := range []struct {
		name      string
		filter    string
		fields    []string
		relations []string
	}{
		{"none", `{}`, nil, nil},
		{"each once, at every depth", nested,
			[]string{"orders.name", "orders.total", "customers.name", "regions.name"},
			[]string{"orders.customer", "customers.region"}},
		{"a key compared with a relation reads the target's key", `{"customer":{"$in":["c1"]}}`, []string{"customers.id"}, []string{"orders.customer"}},
		{"a relation asked for no more than a row", `{"customer":{"$none":{}}}`, nil, []string{"orders.customer"}},
		{"every", `{"customer":{"$every":{"name":"b"}}}`, []string{"customers.name"}, []string{"orders.customer"}},
		{"an array by its elements", `{"scores":{"$some":{"$gt":3}}}`, []string{"orders.scores"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseWalked(t, tt.filter)
			assert.Equal(t, tt.fields, names(parsed.Fields()))
			assert.Equal(t, tt.relations, names(parsed.Relations()))
		})
	}
	var absent *filter.ParsedFilter
	assert.Empty(t, absent.Fields())
	assert.Empty(t, absent.Relations())

	t.Run("a policy's keys and its key sets", func(t *testing.T) {
		schema := walkSchema()
		pairs := filter.PolicyAll(
			filter.PolicyKeyIn([]string{"id", "name"}, []core.Key{{"o1", "a"}}),
			filter.PolicyKeyMember([]string{"id", "total"}, &filter.Lookup{Table: "grants", ProjectKey: []string{"order_id", "total"}}),
		)
		ast, err := filter.ApplyPolicyConstraints(schema, nil, pairs)
		require.NoError(t, err)
		assert.Equal(t, []string{"orders.id", "orders.name", "orders.total"}, names(filter.NewParsedFilter(ast).Fields()))
	})

	t.Run("a document's key held to two bounds", func(t *testing.T) {
		schema := walkSchema()
		schema.Fields["attrs"] = &filter.FieldSchema{ExternalName: "attrs", Table: "orders", Column: "attrs", DataType: core.FieldTypeJSON}
		bounds := filter.PolicyAll(
			filter.PolicyNumber("attrs", "level", filter.OpGte, 3),
			filter.PolicyNumber("attrs", "level", filter.OpLt, 9),
		)
		ast, err := filter.ApplyPolicyConstraints(schema, nil, bounds)
		require.NoError(t, err)
		assert.Equal(t, []string{"orders.attrs.level", "orders.attrs"}, names(filter.NewParsedFilter(ast).Fields()))
	})

	t.Run("a document's path and a key spelled as it is", func(t *testing.T) {
		schema := walkSchema()
		schema.Fields["attrs"] = &filter.FieldSchema{
			ExternalName: "attrs", Table: "orders", Column: "attrs", DataType: core.FieldTypeJSON, AllowedOperators: []filter.FilterOperator{filter.OpNull},
		}
		schema, err := schema.WithPaths(filter.PathDecl{Path: "attrs.level.max", Type: core.FieldTypeInt})
		require.NoError(t, err)
		ast, err := filter.NewFilterParser(schema, nil).Parse(`{"attrs.level.max":{"$gt":1}}`)
		require.NoError(t, err)
		ast, err = filter.ApplyPolicyConstraints(schema, ast, filter.PolicyNumber("attrs", "level.max", filter.OpLt, 9))
		require.NoError(t, err)
		fields := filter.NewParsedFilter(ast).Fields()
		assert.ElementsMatch(t, []string{"orders.attrs.level.max", "orders.attrs.level.max", "orders.attrs"}, names(fields))
	})

	t.Run("one table under two schemas", func(t *testing.T) {
		first, second := walkSchema(), walkSchema()
		root := &filter.FilterNode{Op: filter.OpAnd, Children: []*filter.FilterNode{
			{Op: filter.OpSome, Field: first.Fields["customer"], Children: []*filter.FilterNode{{Op: filter.OpNull, Field: first.Fields["customer"].Related.Fields["name"]}}},
			{Op: filter.OpNone, Field: second.Fields["customer"], Children: []*filter.FilterNode{{Op: filter.OpNull, Field: second.Fields["customer"].Related.Fields["name"]}}},
		}}
		parsed := filter.NewParsedFilter(&filter.FilterAST{Root: root})
		assert.Equal(t, []string{"customers.name"}, names(parsed.Fields()))
		assert.Equal(t, []string{"orders.customer"}, names(parsed.Relations()))
	})
}
