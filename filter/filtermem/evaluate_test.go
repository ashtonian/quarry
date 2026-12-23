//go:build unit

package filtermem

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

var countField = &filter.FieldSchema{ExternalName: "count", Column: "count", DataType: core.FieldTypeInt} //nolint:gochecknoglobals // read-only

// valueRow holds count's value; nil is NULL.
func valueRow(v any) Row {
	row := RowFunc(func(*filter.FieldSchema) (any, bool, error) {
		ok := v != nil
		return v, ok, nil
	})
	return row
}

func TestEvaluateThreeValuedLogic(t *testing.T) {
	// $nin: [] and $in: [] are decided without the value; a raw-SQL
	// predicate is unknown.
	tr := &filter.FilterNode{Field: countField, Op: filter.OpNin, Value: []any{}}
	fa := &filter.FilterNode{Field: countField, Op: filter.OpIn, Value: []any{}}
	un := &filter.FilterNode{Op: filter.OpRawSQL, RawSQL: "x > 1"}
	and := func(c ...*filter.FilterNode) *filter.FilterNode {
		filterNode := &filter.FilterNode{Op: filter.OpAnd, Children: c}
		return filterNode
	}
	or := func(c ...*filter.FilterNode) *filter.FilterNode {
		filterNode := &filter.FilterNode{Op: filter.OpOr, Children: c}
		return filterNode
	}
	not := func(c *filter.FilterNode) *filter.FilterNode {
		filterNode := &filter.FilterNode{Op: filter.OpNot, Children: []*filter.FilterNode{c}}
		return filterNode
	}

	tests := []struct {
		name string
		Node *filter.FilterNode
		want Truth
	}{
		{"nil root selects", nil, True},
		{"and true true", and(tr, tr), True},
		{"and true unknown", and(tr, un), Unknown},
		{"and false unknown", and(un, fa), False},
		{"or false unknown", or(fa, un), Unknown},
		{"or true unknown", or(un, tr), True},
		{"or false false", or(fa, fa), False},
		{"not true", not(tr), False},
		{"not false", not(fa), True},
		{"not unknown", not(un), Unknown},
		{"membership", &filter.FilterNode{Field: countField, Op: filter.OpMember}, Unknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Evaluate(tt.Node, valueRow(int64(1)))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestEvaluateNullAndSets(t *testing.T) {
	tests := []struct {
		name  string
		op    filter.FilterOperator
		lit   any
		value any
		want  Truth
	}{
		{"eq NULL", filter.OpEq, int64(1), nil, Unknown},
		{"ne NULL", filter.OpNe, int64(1), nil, Unknown},
		{"nin NULL", filter.OpNin, []any{int64(1)}, nil, Unknown},
		{"in empty NULL", filter.OpIn, []any{}, nil, False},
		{"nin empty NULL", filter.OpNin, []any{}, nil, True},
		{"null on NULL", filter.OpNull, nil, nil, True},
		{"not_null on NULL", filter.OpNotNull, nil, nil, False},
		{"zero is a value", filter.OpNull, nil, int64(0), False},
		{"in with a NULL member, absent", filter.OpIn, []any{int64(1), nil}, int64(2), Unknown},
		{"in with a NULL member, present", filter.OpIn, []any{int64(1), nil}, int64(1), True},
		{"nin with a NULL member, absent", filter.OpNin, []any{int64(1), nil}, int64(2), Unknown},
		{"nin with a NULL member, present", filter.OpNin, []any{int64(1), nil}, int64(1), False},
		{"exact above 2^53", filter.OpEq, int64(9007199254740993), int64(9007199254740992), False},
		{"int against a float member", filter.OpGt, int64(3), 3.5, True},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Evaluate(&filter.FilterNode{Field: countField, Op: tt.op, Value: tt.lit}, valueRow(tt.value))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestEvaluateRefusals(t *testing.T) {
	relation := &filter.FieldSchema{ExternalName: "tags", DataType: core.FieldTypeString, Relation: &core.RelationSchema{}}
	doc := &filter.FieldSchema{ExternalName: "doc", Column: "doc", DataType: core.FieldTypeJSON}
	name := &filter.FieldSchema{ExternalName: "name", Column: "name", DataType: core.FieldTypeString}
	labels := &filter.FieldSchema{ExternalName: "labels", Column: "labels", DataType: core.FieldTypeArray, Elem: core.FieldTypeString}
	items := &filter.FieldSchema{ExternalName: "items", Column: "items", DataType: core.FieldTypeJSON, Elements: &filter.ResourceSchema{}}
	point := &filter.FieldSchema{ExternalName: "loc", Column: "loc", DataType: core.FieldTypeGeo}
	geography := &filter.FieldSchema{ExternalName: "loc", Column: "loc", DataType: core.FieldTypeGeo, GeoConfig: &filter.GeoFieldConfig{StorageType: filter.GeoStorageGeography}}
	tests := []struct {
		name string
		Node *filter.FilterNode
		row  Row
		code quarryerr.Code // the Error code, when coded
	}{
		{"an undefined operator fails on a NULL row too", &filter.FilterNode{Field: countField, Op: filter.OpLike, Value: "a%"}, valueRow(nil), ""},
		{"unresolved $exists", &filter.FilterNode{Field: countField, Op: filter.OpExists, Value: true}, valueRow(nil), ""},
		{"geo on native storage", &filter.FilterNode{Field: geography, Op: filter.OpNear, Value: &filter.GeoDistance{Distance: "1km"}}, valueRow(nil), quarryerr.CodeGeoNotSupported},
		{"geo without its operand", &filter.FilterNode{Field: point, Op: filter.OpNear}, valueRow(nil), quarryerr.CodeInvalidGeoCoords},
		{"geo with another operator's operand", &filter.FilterNode{Field: point, Op: filter.OpNear, Value: &filter.GeoPolygon{Points: []filter.GeoPoint{{Lat: 0, Lon: 0}, {Lat: 1, Lon: 1}, {Lat: 0, Lon: 1}}}}, valueRow(`{"lat":0,"lon":0}`), ""},
		{"geo with another operator's operand on a NULL point", &filter.FilterNode{Field: point, Op: filter.OpNear, Value: &filter.GeoPolygon{Points: []filter.GeoPoint{{Lat: 0, Lon: 0}, {Lat: 1, Lon: 1}, {Lat: 0, Lon: 1}}}}, valueRow(nil), ""},
		{"geo on a field that is not geo", &filter.FilterNode{Field: name, Op: filter.OpNear, Value: &filter.GeoDistance{Distance: "1km"}}, valueRow(`{"lat":0,"lon":0}`), ""},
		{"geo within on a document", &filter.FilterNode{Field: doc, Op: filter.OpWithin, Value: &filter.GeoBoundingBox{TopLeft: filter.GeoPoint{Lat: 1, Lon: 0}, BottomRight: filter.GeoPoint{Lat: 0, Lon: 1}}}, valueRow(map[string]any{"lat": 0.5, "lon": 0.5}), ""},
		{"geo on a point that is not JSON", &filter.FilterNode{Field: point, Op: filter.OpNear, Value: &filter.GeoDistance{Distance: "1km"}}, valueRow("{"), ""},
		{"relation predicate", &filter.FilterNode{Field: relation, Op: filter.OpEq, Value: "x"}, valueRow(nil), ""},
		{"elements of a document without element paths", &filter.FilterNode{Field: doc, Op: filter.OpSome}, valueRow(nil), ""},
		{"a scalar array held outside []any", &filter.FilterNode{Field: labels, Op: filter.OpNone}, valueRow([]string{"a"}), ""},
		{"a scalar array held as its text", &filter.FilterNode{Field: labels, Op: filter.OpNone}, valueRow(`["a"]`), ""},
		{"a scalar array held as a document's", &filter.FilterNode{Field: labels, Op: filter.OpNone}, valueRow(mustDocument(t, `["a"]`)), ""},
		{"a document held outside decoded JSON", &filter.FilterNode{Field: items, Op: filter.OpNone}, valueRow(json.RawMessage(`[{}]`)), ""},
		{"a row value outside the field's domain", &filter.FilterNode{Field: name, Op: filter.OpEq, Value: "a"}, valueRow(int64(1)), ""},
		{"and without children", &filter.FilterNode{Op: filter.OpAnd}, valueRow(nil), ""},
		{"not with two children", &filter.FilterNode{Op: filter.OpNot, Children: []*filter.FilterNode{{Op: filter.OpRawSQL}, {Op: filter.OpRawSQL}}}, valueRow(nil), ""},
		{"a column the row lacks", &filter.FilterNode{Field: name, Op: filter.OpEq, Value: "a"}, ColumnRow(func(filter.ColumnRef) (any, bool) { return nil, false }), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Evaluate(tt.Node, tt.row)
			require.Error(t, err)
			if tt.code != "" {
				pe, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, tt.code.String(), pe.Code)
			}
		})
	}
}

// numericText is a driver.Valuer holding a number as its text.
type numericText string

func (n numericText) Value() (any, error) {
	s := string(n)
	return s, nil
}

// stamp is an application's named string holding a timestamp's text.
type stamp string

func TestColumnValue(t *testing.T) {
	field := func(dt core.FieldType) *filter.FieldSchema {
		field := &filter.FieldSchema{ExternalName: "f", DataType: dt}
		return field
	}
	arrayOf := func(elem core.FieldType) *filter.FieldSchema {
		arrayOf := &filter.FieldSchema{ExternalName: "f", DataType: core.FieldTypeArray, Elem: elem}
		return arrayOf
	}
	at := time.Date(2026, 1, 2, 5, 4, 5, 0, time.FixedZone("+02", 2*3600))
	ref := "0198A3C2-7A1E-7C00-8000-000000000001"
	tests := []struct {
		name    string
		field   *filter.FieldSchema
		value   any
		want    any
		present bool
	}{
		{"nil pointer is NULL", field(core.FieldTypeString), (*string)(nil), nil, false},
		{"invalid Valuer is NULL", field(core.FieldTypeString), sql.NullString{}, nil, false},
		{"valid Valuer", field(core.FieldTypeString), sql.NullString{String: "x", Valid: true}, "x", true},
		{"Valuer holding a number as text", field(core.FieldTypeInt), numericText("42"), int64(42), true},
		{"unsigned above int64", &filter.FieldSchema{ExternalName: "f", DataType: core.FieldTypeInt, NumberKind: reflect.Uint64}, uint64(1 << 63), uint64(1 << 63), true},
		{"decimal drops its scale", field(core.FieldTypeDecimal), decimal.RequireFromString("10.00"), "10", true},
		{"time in UTC canonical text", field(core.FieldTypeTimestamp), at, "2026-01-02T03:04:05.000000000Z", true},
		{"a named string's timestamp", field(core.FieldTypeTimestamp), stamp("2026-01-02T05:04:05+02:00"), "2026-01-02T03:04:05.000000000Z", true},
		{"UUID lower-cased", field(core.FieldTypeUUID), ref, "0198a3c2-7a1e-7c00-8000-000000000001", true},
		{"document JSON text", field(core.FieldTypeJSON), json.RawMessage(`{"n":1}`), map[string]any{"n": json.Number("1")}, true},
		{"JSON null document is a value", field(core.FieldTypeJSON), json.RawMessage(`null`), nil, true},
		{"nil document is NULL", field(core.FieldTypeJSON), json.RawMessage(nil), nil, false},
		{"array elements normalize", arrayOf(core.FieldTypeInt), []int32{1, 2}, []any{int64(1), int64(2)}, true},
		{"empty array is a value", arrayOf(core.FieldTypeString), []string{}, []any{}, true},
		{"nil array is NULL", arrayOf(core.FieldTypeString), []string(nil), nil, false},
		{"array held as JSON text", arrayOf(core.FieldTypeString), `["a","b"]`, []any{"a", "b"}, true},
		{"a NULL element after held ones", arrayOf(core.FieldTypeString), []any{"a", nil, "b"}, []any{"a", "b"}, true},
		{"an element to normalize after held ones", arrayOf(core.FieldTypeInt), []any{int64(1), json.Number("2"), int64(3)}, []any{int64(1), int64(2), int64(3)}, true},
		{"JSON text's NULL element after held ones", arrayOf(core.FieldTypeString), `["a",null,"b"]`, []any{"a", "b"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, present, err := ColumnValue(tt.field, tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.present, present)
			assert.Equal(t, tt.want, got)
		})
	}

	x := "x"
	got, present, err := ColumnValue(arrayOf(core.FieldTypeString), []*string{nil, &x})
	require.NoError(t, err)
	assert.True(t, present)
	assert.Equal(t, []any{"x"}, got, "a NULL element is no element, as SQL reads one")

	held := []any{"a", "b"}
	got, present, err = ColumnValue(arrayOf(core.FieldTypeString), held)
	require.NoError(t, err)
	assert.True(t, present)
	list, ok := got.([]any)
	require.True(t, ok)
	assert.Same(t, &held[0], &list[0], "a list whose elements are already their values is read in place")
}

func TestEvaluateElementsOfDecodedDocuments(t *testing.T) {
	type item struct {
		Qty int64 `json:"qty" quarry:"filter"`
	}
	type order struct {
		Items []item `json:"items" db:"items" quarry:"filter"`
	}
	schema, err := filter.GenerateFilterSchema[order](core.NewSchemaGenerator())
	require.NoError(t, err)
	parser := filter.NewFilterParser(schema, core.DefaultConfig())
	some, err := parser.Parse(`{"items":{"$some":{"qty":{"$gt":2}}}}`)
	require.NoError(t, err)
	none, err := parser.Parse(`{"items":{"$none":{"qty":{"$gt":2}}}}`)
	require.NoError(t, err)

	tests := []struct {
		name       string
		doc        any // nil is NULL
		some, none Truth
	}{
		// encoding/json decodes numbers to float64 without UseNumber.
		{"Go numbers", []any{map[string]any{"qty": float64(1)}, map[string]any{"qty": float64(3)}}, True, False},
		{"json.Number", []any{map[string]any{"qty": json.Number("1")}}, False, True},
		{"scalar elements have no members", []any{float64(3)}, False, True},
		{"an object is not an array", map[string]any{"qty": float64(3)}, False, True},
		{"a string is not an array", "[]", False, True},
		{"NULL has no elements", nil, False, True},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := RowFunc(func(*filter.FieldSchema) (any, bool, error) {
				ok := tt.doc != nil
				return tt.doc, ok, nil
			})
			got, err := Evaluate(some.Root, row)
			require.NoError(t, err)
			assert.Equal(t, tt.some, got, "$some")
			got, err = Evaluate(none.Root, row)
			require.NoError(t, err)
			assert.Equal(t, tt.none, got, "$none")
		})
	}
}
