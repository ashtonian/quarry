//go:build unit

package filtersql

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// A compiled filter refuses what the SQL builders refuse, with their
// error, whatever rows it would read: under a sibling that decides every
// row, and over no rows at all.
func TestCompileFilter_RefusesAsTheSQLBuilders(t *testing.T) {
	doc := &filter.FieldSchema{ExternalName: "doc", Table: "t", Column: "doc", DataType: core.FieldTypeJSON}
	name := &filter.FieldSchema{ExternalName: "name", Table: "t", Column: "name", DataType: core.FieldTypeString}
	count := &filter.FieldSchema{ExternalName: "count", Table: "t", Column: "count", DataType: core.FieldTypeInt, NumberKind: reflect.Int64}
	schema := &filter.ResourceSchema{Name: "t", Fields: map[string]*filter.FieldSchema{"doc": doc, "name": name, "count": count}}
	decides := &filter.FilterNode{Field: count, Op: filter.OpNotNull}
	tests := []struct {
		name string
		Node *filter.FilterNode
	}{
		{"a nil node", &filter.FilterNode{Op: filter.OpAnd, Children: []*filter.FilterNode{decides, nil}}},
		{"an $or of no children", &filter.FilterNode{Op: filter.OpOr}},
		{"a $not of no children", &filter.FilterNode{Op: filter.OpNot}},
		{"a $not of two children", &filter.FilterNode{Op: filter.OpNot, Children: []*filter.FilterNode{decides, decides}}},
		{"a condition of no field", &filter.FilterNode{Op: filter.OpEq, Value: int64(1)}},
		{"$some on a field of no elements", &filter.FilterNode{Field: count, Op: filter.OpSome}},
		{"an operator the type does not define", &filter.FilterNode{Field: doc, Op: filter.OpGt, Value: int64(1)}},
		{"$in of no list", &filter.FilterNode{Field: count, Op: filter.OpIn, Value: int64(1)}},
		{"$like of no string", &filter.FilterNode{Field: name, Op: filter.OpLike, Value: int64(1)}},
		{"$like of a pattern ending in its escape", &filter.FilterNode{Field: name, Op: filter.OpLike, Value: `a\`}},
		{"$has_key of no string", &filter.FilterNode{Field: doc, Op: filter.OpHasKey, Value: int64(1)}},
		{"a key set of no keys", &filter.FilterNode{Op: filter.OpKeyIn, Keys: &filter.KeySet{Table: "t", Fields: []*filter.FieldSchema{count, name}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewSQLBuilder(schema, PostgresDialect{}).Build(&filter.FilterAST{Root: tt.Node})
			require.Error(t, err)
			cause := errors.Unwrap(err)
			require.Error(t, cause, "Build wraps its cause: %v", err)
			_, err = NewSQLBuilder(schema, SQLiteDialect{}).Build(&filter.FilterAST{Root: tt.Node})
			require.EqualError(t, err, "filter: building SQL: "+cause.Error(), "SQLite")

			_, err = filtermem.CompileFilter(tt.Node)
			require.EqualError(t, err, cause.Error())
			for _, root := range []*filter.FilterNode{
				{Op: filter.OpOr, Children: []*filter.FilterNode{decides, tt.Node}},
				{Op: filter.OpAnd, Children: []*filter.FilterNode{{Field: count, Op: filter.OpNull}, tt.Node}},
			} {
				_, err = filtermem.Evaluate(root, valueRow(nil))
				require.EqualError(t, err, cause.Error(), "under a sibling that decides the row")
			}
		})
	}
}

// valueRow holds count's value; nil is NULL.
func valueRow(v any) filtermem.Row {
	row := filtermem.RowFunc(func(*filter.FieldSchema) (any, bool, error) {
		ok := v != nil
		return v, ok, nil
	})
	return row
}

// A hand-built schema's scalar array element, built without filter.newElement,
// takes element conditions in memory and in SQL.
func TestEvaluateHandBuiltElement(t *testing.T) {
	labels := &filter.FieldSchema{
		ExternalName: "labels", Table: "t", Column: "labels", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
		AllowedOperators: []filter.FilterOperator{filter.OpSome, filter.OpNone},
		Element:          &filter.FieldSchema{ExternalName: "labels", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
	}
	schema := &filter.ResourceSchema{Name: "t", Fields: map[string]*filter.FieldSchema{"labels": labels}}
	parsed, err := filter.NewFilterParser(schema, core.DefaultConfig()).Parse(`{"labels":{"$some":{"$eq":"a"}}}`)
	require.NoError(t, err)

	for _, tt := range []struct {
		labels []any
		want   filtermem.Truth
	}{{[]any{"b", "a"}, filtermem.True}, {[]any{"b"}, filtermem.False}} {
		got, err := filtermem.Evaluate(parsed.Root, valueRow(tt.labels))
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%v", tt.labels)
	}
	res, err := NewSQLBuilder(schema, SQLiteDialect{}).Build(parsed)
	require.NoError(t, err)
	assert.Contains(t, res.Where, "json_each(")
	assert.NotContains(t, res.Where, filterbase.ElementColumn, "the element is bound to its alias")
}
