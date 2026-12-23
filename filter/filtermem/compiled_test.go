//go:build unit

package filtermem

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

// evaluateEach is node's truth on row, a row stored by column, read each
// way a plan reads a row: by column (ColumnRow) and as a Row of the domain
// values ColumnRow.Value reads. The two must agree, failing alike.
func evaluateEach(t *testing.T, node *filter.FilterNode, row map[string]any) (Truth, error) {
	t.Helper()
	cols := ColumnRow(func(c filter.ColumnRef) (any, bool) {
		v, ok := row[c.Column]
		return v, ok
	})

	want, wantErr := Evaluate(node, cols)
	got, gotErr := Evaluate(node, RowFunc(cols.Value))
	assert.Equal(t, wantErr != nil, gotErr != nil, "in the domain: %v, by column: %v", gotErr, wantErr)
	assert.Equal(t, want, got, "in the domain, %v", row)
	return want, wantErr
}

// A compiled comparison, set or text match gives SQL's truth on every row,
// however it is read: sets of each kind of key type, NULL members and
// values, a float32 column's members at its precision, decimals by value,
// a path's members as JSON numbers, UUIDs and timestamps however spelled,
// and NaN, which equals NaN as it does in PostgreSQL.
func TestCompiledFilter_Truths(t *testing.T) {
	field := func(dt core.FieldType, kind reflect.Kind) *filter.FieldSchema {
		f := &filter.FieldSchema{ExternalName: "v", Column: "v", DataType: dt, NumberKind: kind}
		return f
	}
	node := func(f *filter.FieldSchema, op filter.FilterOperator, value any) *filter.FilterNode {
		n := &filter.FilterNode{Field: f, Op: op, Value: value}
		return n
	}
	ints := field(core.FieldTypeInt, reflect.Int64)
	floats := field(core.FieldTypeFloat, reflect.Float64)
	floats32 := field(core.FieldTypeFloat, reflect.Float32)
	decimals := field(core.FieldTypeDecimal, reflect.Invalid)
	uuids := field(core.FieldTypeUUID, reflect.Invalid)
	stamps := field(core.FieldTypeTimestamp, reflect.Invalid)
	strs := field(core.FieldTypeString, reflect.Invalid)
	bools := field(core.FieldTypeBool, reflect.Invalid)
	path := &filter.FieldSchema{ExternalName: "n", DataType: core.FieldTypeInt, NumberKind: reflect.Int64, Path: &filter.JSONPath{Column: "v", Segments: []string{"n"}}}
	id := "0f8fad5b-d9cb-469f-a165-70867728950e"
	at := time.Date(2026, 1, 2, 5, 4, 5, 0, time.FixedZone("", 2*3600))

	type row struct {
		value any
		want  Truth
	}
	tests := []struct {
		name string
		Node *filter.FilterNode
		rows []row
	}{
		{"ints", node(ints, filter.OpIn, []any{int64(1), int64(2), int64(300)}), []row{{int64(1), True}, {int64(300), True}, {int64(5), False}, {nil, Unknown}}},
		{"ints with a NULL member", node(ints, filter.OpIn, []any{int64(1), nil}), []row{{int64(1), True}, {int64(2), Unknown}, {nil, Unknown}}},
		{"ints not in, a NULL member", node(ints, filter.OpNin, []any{int64(1), nil}), []row{{int64(1), False}, {int64(2), Unknown}, {nil, Unknown}}},
		{"ints not in", node(ints, filter.OpNin, []any{int64(1), int64(2)}), []row{{int64(1), False}, {int64(3), True}, {nil, Unknown}}},
		{"in no members", node(ints, filter.OpIn, []any{}), []row{{int64(1), False}, {nil, False}}},
		{"not in no members", node(ints, filter.OpNin, []any{}), []row{{int64(1), True}, {nil, True}}},
		{"NULL members alone", node(ints, filter.OpIn, []any{nil}), []row{{int64(1), Unknown}, {nil, Unknown}}},
		{"floats and their integers", node(floats, filter.OpIn, []any{int64(2), 2.5}), []row{{2.0, True}, {2.5, True}, {3.0, False}}},
		{"float32 members at its precision", node(floats32, filter.OpIn, []any{0.1}), []row{{float64(float32(0.1)), True}, {0.2, False}}},
		{"NaN equals NaN", node(floats, filter.OpIn, []any{math.NaN(), 1.0}), []row{{1.0, True}, {2.0, False}, {math.NaN(), True}}},
		{"NaN and infinity are values", node(floats, filter.OpIn, []any{1.0}), []row{{math.NaN(), False}, {math.Inf(1), False}, {1.0, True}}},
		{"decimals by value", node(decimals, filter.OpIn, []any{"1.50", "2"}), []row{{"1.5", True}, {"2.00", True}, {"3", False}}},
		{"a path's JSON numbers", node(path, filter.OpIn, []any{int64(1), int64(2)}), []row{
			{`{"n":1}`, True}, {`{"n":1.0}`, True}, {`{"n":2e0}`, True}, {`{"n":3}`, False}, {`{"n":"1"}`, Unknown}, {`{}`, Unknown}, {nil, Unknown},
		}},
		{"a path's comparison", node(path, filter.OpGt, int64(1)), []row{{`{"n":1.5}`, True}, {`{"n":1}`, False}, {`{"m":2}`, Unknown}}},
		{"UUIDs however spelled", node(uuids, filter.OpIn, []any{"0F8FAD5B-D9CB-469F-A165-70867728950E"}), []row{{id, True}, {"6ba7b810-9dad-11d1-80b4-00c04fd430c8", False}}},
		{"timestamps by instant", node(stamps, filter.OpIn, []any{at}), []row{{"2026-01-02T03:04:05.000000000Z", True}, {"2026-01-02T03:04:05.000000001Z", False}}},
		{"strings", node(strs, filter.OpIn, []any{"a", "b"}), []row{{"a", True}, {"c", False}, {nil, Unknown}}},
		{"booleans", node(bools, filter.OpIn, []any{true}), []row{{true, True}, {false, False}, {nil, Unknown}}},
		{"greater than", node(ints, filter.OpGt, int64(2)), []row{{int64(3), True}, {int64(2), False}, {nil, Unknown}}},
		{"not equal", node(ints, filter.OpNe, int64(1)), []row{{int64(1), False}, {int64(2), True}, {nil, Unknown}}},
		{"a NULL operand", node(ints, filter.OpEq, nil), []row{{int64(1), Unknown}, {nil, Unknown}}},
		{"NULL", node(ints, filter.OpNull, nil), []row{{int64(0), False}, {nil, True}}},
		{"not NULL", node(ints, filter.OpNotNull, nil), []row{{int64(0), True}, {nil, False}}},
		{"like", node(strs, filter.OpLike, "a%"), []row{{"abc", True}, {"bac", False}, {nil, Unknown}}},
		{"ilike", node(strs, filter.OpILike, "A%"), []row{{"abc", True}, {"bac", False}}},
		{"contains", node(strs, filter.OpContains, "b"), []row{{"abc", True}, {"ac", False}, {nil, Unknown}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, r := range tt.rows {
				got, err := evaluateEach(t, tt.Node, map[string]any{"v": r.value})
				require.NoError(t, err, "%#v", r.value)
				assert.Equal(t, r.want, got, "%#v", r.value)
			}
		})
	}
}

// A key set is found by its columns' values; a row holding NULL, and a set
// holding a NULL key value, are decided as the set's expansion decides
// them, which may leave a row Unknown.
func TestCompiledFilter_KeySets(t *testing.T) {
	a := &filter.FieldSchema{ExternalName: "a", Table: "t", Column: "a", DataType: core.FieldTypeInt, NumberKind: reflect.Int64}
	b := &filter.FieldSchema{ExternalName: "b", Table: "t", Column: "b", DataType: core.FieldTypeString}
	keySet := func(keys ...core.Key) *filter.FilterNode {
		n := &filter.FilterNode{Op: filter.OpKeyIn, Keys: &filter.KeySet{Table: "t", Fields: []*filter.FieldSchema{a, b}, Keys: keys}}
		return n
	}
	rows := [][2]any{{int64(1), "x"}, {int64(1), "y"}, {int64(2), "y"}, {nil, "x"}, {nil, "z"}, {int64(3), nil}, {int64(1), nil}}
	for _, tt := range []struct {
		name string
		Node *filter.FilterNode
		want []Truth
	}{
		{"keys", keySet(core.Key{int64(1), "x"}, core.Key{int64(2), "y"}), []Truth{True, False, True, Unknown, False, False, Unknown}},
		{"a NULL key value", keySet(core.Key{int64(1), nil}, core.Key{int64(2), "y"}), []Truth{Unknown, Unknown, True, Unknown, Unknown, False, Unknown}},
		{"negated", &filter.FilterNode{Op: filter.OpNot, Children: []*filter.FilterNode{keySet(core.Key{int64(1), "x"})}}, []Truth{False, True, True, Unknown, True, True, Unknown}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for i, r := range rows {
				got, err := evaluateEach(t, tt.Node, map[string]any{"a": r[0], "b": r[1]})
				require.NoError(t, err, "%v", r)
				assert.Equal(t, tt.want[i], got, "%v", r)
			}
		})
	}
	_, err := CompileFilter(keySet(core.Key{int64(1)}))
	require.ErrorIs(t, err, filter.ErrPolicyInvalid, "a key of another width")
}

// A compiled filter reads a row's values without allocating: a set and a
// key set found without comparing the value with every member, an element
// of a path's array.
func TestCompiledFilter_ReadsARowWithoutAllocating(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's instrumentation allocates")
	}
	ints := &filter.FieldSchema{ExternalName: "n", Column: "n", DataType: core.FieldTypeInt, NumberKind: reflect.Int64}
	uuids := &filter.FieldSchema{ExternalName: "u", Column: "u", DataType: core.FieldTypeUUID}
	members := make([]any, 1000)
	for i := range members {
		members[i] = int64(i * 7)
	}
	a := &filter.FieldSchema{ExternalName: "a", Table: "t", Column: "a", DataType: core.FieldTypeInt, NumberKind: reflect.Int64}
	b := &filter.FieldSchema{ExternalName: "b", Table: "t", Column: "b", DataType: core.FieldTypeString}
	keys := &filter.FilterNode{Op: filter.OpKeyIn, Keys: &filter.KeySet{Table: "t", Fields: []*filter.FieldSchema{a, b}, Keys: []core.Key{{int64(1), "x"}, {int64(2), "y"}}}}
	labels := &filter.FieldSchema{ExternalName: "labels", DataType: core.FieldTypeArray, Elem: core.FieldTypeString, Path: &filter.JSONPath{Column: "attrs", Segments: []string{"labels"}}}
	attrs, err := DecodeDocumentString(`{"labels":["a","b","c"]}`)
	require.NoError(t, err)
	labelIn := &filter.FilterNode{Field: labels, Op: filter.OpSome, Children: []*filter.FilterNode{{Field: filter.ElementOf(labels), Op: filter.OpIn, Value: []any{"c", "d"}}}}
	row := map[string]any{"n": int64(6993), "u": "0f8fad5b-d9cb-469f-a165-70867728950e", "a": int64(2), "b": "y", "attrs": &attrs}
	cols := ColumnRow(func(c filter.ColumnRef) (any, bool) {
		v, ok := row[c.Column]
		return v, ok
	})
	for _, tc := range []struct {
		name string
		Node *filter.FilterNode
	}{
		{"ints", &filter.FilterNode{Field: ints, Op: filter.OpIn, Value: members}},
		{"UUIDs", &filter.FilterNode{Field: uuids, Op: filter.OpIn, Value: []any{"0f8fad5b-d9cb-469f-a165-70867728950e"}}},
		{"key sets", keys},
		{"a path array's elements", labelIn},
		{"a conjunction", &filter.FilterNode{Op: filter.OpAnd, Children: []*filter.FilterNode{{Field: ints, Op: filter.OpEq, Value: int64(6993)}, labelIn}}},
	} {
		compiled, err := CompileFilter(tc.Node)
		require.NoError(t, err, tc.name)
		truth, err := compiled.Evaluate(cols)
		require.NoError(t, err, tc.name)
		require.Equal(t, True, truth, tc.name)
		allocs := testing.AllocsPerRun(100, func() { _, _ = compiled.Evaluate(cols) })
		assert.Zero(t, allocs, tc.name)
	}
}

// The zero CompiledFilter selects every row without reading it.
func TestCompiledFilter_ZeroSelectsEveryRow(t *testing.T) {
	var all CompiledFilter
	truth, err := all.Evaluate(nil)
	require.NoError(t, err)
	assert.Equal(t, True, truth)
}
