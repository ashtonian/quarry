//go:build unit

package filter

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/alloctest"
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

// Flat filter parameters are held to the limits their JSON form is: the names
// and values of those the parser reads to MaxInputSize together, and a list to
// MaxArraySize, which is counted before it is split.
func TestQueryParamParser_HoldsWhatItReadsToTheLimits(t *testing.T) {
	schema := &ResourceSchema{Name: "items", Fields: map[string]*FieldSchema{
		"name": {ExternalName: "name", Table: "items", Column: "name", DataType: core.FieldTypeString, AllowedOperators: []FilterOperator{OpEq, OpNe, OpIn, OpNin}},
		"note": {ExternalName: "note", Table: "items", Column: "note", DataType: core.FieldTypeString, AllowedOperators: []FilterOperator{OpEq}},
	}}
	cfg := &core.ParserConfig{MaxInputSize: 40, MaxArraySize: 3}
	params, err := NewQueryParamParser(schema, QueryParamConfig(cfg), QueryParamAccept("view"))
	require.NoError(t, err)
	long := strings.Repeat("x", 100)
	for _, tt := range []struct {
		name   string
		values url.Values
		want   quarryerr.Code
	}{
		{"one parameter at the size", url.Values{"name": {strings.Repeat("x", 36)}}, ""},
		{"one parameter past it", url.Values{"name": {strings.Repeat("x", 37)}}, quarryerr.CodeInputTooLarge},
		{"two parameters at it together", url.Values{"name": {strings.Repeat("x", 16)}, "note": {strings.Repeat("y", 16)}}, ""},
		{"two parameters past it together", url.Values{"name": {strings.Repeat("x", 16)}, "note": {strings.Repeat("y", 17)}}, quarryerr.CodeInputTooLarge},
		{"a repeated parameter counted each time", url.Values{"name": {strings.Repeat("x", 16), strings.Repeat("y", 17)}}, quarryerr.CodeInputTooLarge},
		{"what the parser does not read", url.Values{"name": {"x"}, "view": {long}, ParamCursor: {long}, ParamFilter: {long}}, ""},
		{"a list at the set size", url.Values{"name_in": {"a,b,c"}}, ""},
		{"a list past it", url.Values{"name_in": {"a,b,c,d"}}, quarryerr.CodeArrayTooLarge},
		{"a negated list past it", url.Values{"name_nin": {"a,b,c,d"}}, quarryerr.CodeArrayTooLarge},
		{"a repeated parameter past it", url.Values{"name": {"a", "b", "c", "d"}}, quarryerr.CodeArrayTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := params.Parse(tt.values)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}

	unlimited, err := NewQueryParamParser(schema, QueryParamConfig(&core.ParserConfig{MaxInputSize: 0}))
	require.NoError(t, err)
	_, err = unlimited.Parse(url.Values{"name": {strings.Repeat("x", 100_000)}})
	require.NoError(t, err)
	members := url.Values{"name_in": {strings.Repeat("a,", 200_000)}}
	allocated := alloctest.Bytes(func() {
		_, err = unlimited.Parse(members)
	})
	require.ErrorIs(t, err, quarryerr.CodeArrayTooLarge)
	assert.Less(t, allocated, uint64(100_000), "the list is counted, not split")
}
