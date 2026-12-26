//go:build unit

package filter

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

// A flat _contains reads its text as the array's element type, for every
// type an element has, and parses to what the JSON form does.
func TestQueryParamParser_ContainsReadsTheElementType(t *testing.T) {
	for _, tt := range []struct {
		elem core.FieldType
		kind reflect.Kind
		text string
		json string
	}{
		{core.FieldTypeString, reflect.String, " 5 ", `" 5 "`},
		{core.FieldTypeInt, reflect.Int64, "9007199254740993", `9007199254740993`},
		{core.FieldTypeFloat, reflect.Float64, "2.5", `2.5`},
		{core.FieldTypeBool, reflect.Bool, "true", `true`},
		{core.FieldTypeDecimal, reflect.Invalid, "10.50", `"10.50"`},
		{core.FieldTypeUUID, reflect.Invalid, "0198A3C2-7A1E-7C00-8000-000000000001", `"0198A3C2-7A1E-7C00-8000-000000000001"`},
		{core.FieldTypeTimestamp, reflect.Invalid, "2026-01-02T03:04:05+01:00", `"2026-01-02T03:04:05+01:00"`},
		{core.FieldTypeDate, reflect.Invalid, "2026-01-02", `"2026-01-02"`},
	} {
		t.Run(string(tt.elem), func(t *testing.T) {
			schema := &ResourceSchema{Name: "items", Fields: map[string]*FieldSchema{"values": {
				ExternalName: "values", Table: "items", Column: "values", DataType: core.FieldTypeArray, Elem: tt.elem, NumberKind: tt.kind,
				AllowedOperators: []FilterOperator{OpContains},
			}}}
			params, err := NewQueryParamParser(schema)
			require.NoError(t, err)
			flat, err := params.Parse(url.Values{"values_contains": {tt.text}})
			require.NoError(t, err)
			document, err := NewFilterParser(schema, nil).Parse(`{"values":{"$contains":` + tt.json + `}}`)
			require.NoError(t, err)
			assert.Equal(t, document, flat)
		})
	}
}

// The space around a flat value is part of it wherever the value stands:
// alone, repeated or in a list.
func TestQueryParamParser_KeepsSurroundingSpace(t *testing.T) {
	schema := &ResourceSchema{Name: "items", Fields: map[string]*FieldSchema{
		"name":  {ExternalName: "name", Table: "items", Column: "name", DataType: core.FieldTypeString, AllowedOperators: []FilterOperator{OpEq, OpIn, OpNin}},
		"count": {ExternalName: "count", Table: "items", Column: "count", DataType: core.FieldTypeInt, NumberKind: reflect.Int64, AllowedOperators: []FilterOperator{OpEq, OpIn}},
	}}
	params, err := NewQueryParamParser(schema)
	require.NoError(t, err)
	for query, want := range map[string]any{
		"name=%20a":           " a",
		"name=%20a&name=b%20": []any{" a", "b "},
		"name_in=%20a,b%20":   []any{" a", "b "},
		"name_nin=%20a,b%20":  []any{" a", "b "},
	} {
		values, err := url.ParseQuery(query)
		require.NoError(t, err)
		ast, err := params.Parse(values)
		require.NoError(t, err, query)
		assert.Equal(t, want, ast.Root.Value, query)
	}
	for _, query := range []string{"count=%202", "count=1&count=%202", "count_in=1,%202"} {
		values, err := url.ParseQuery(query)
		require.NoError(t, err)
		_, err = params.Parse(values)
		var refused *quarryerr.Error
		require.ErrorAs(t, err, &refused, query)
		assert.Equal(t, quarryerr.CodeValueTypeMismatch.String(), refused.Code, query)
	}
}
