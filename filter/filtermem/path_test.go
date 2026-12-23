//go:build unit

package filtermem_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/filter/filtertest"
)

// An element path reads one decoded element, or a Document holding it,
// through ElementRow, which refuses an element of another type; PathValue,
// which decodes a string document as JSON text, refuses the path.
func TestPaths_ElementPathsReadElements(t *testing.T) {
	schema, err := filtertest.ArraySchema()
	require.NoError(t, err)
	sku := schema.Fields["lines"].Elements.Fields["sku"]

	_, _, err = filter.PathValue(`{"sku":"x"}`, sku)
	require.Error(t, err)

	doc, err := filtermem.DecodeDocument([]byte(`{"sku":"x"}`))
	require.NoError(t, err)
	for _, elem := range []any{map[string]any{"sku": "x"}, doc, &doc} {
		v, present, err := filtermem.ElementRow{Element: elem}.Value(sku)
		require.NoError(t, err, "%T", elem)
		assert.True(t, present, "%T", elem)
		assert.Equal(t, "x", v, "%T", elem)
	}
	for _, elem := range []any{`{"sku":"x"}`, "x", json.Number("7"), 7.0, int64(7), true, nil, (*filtermem.Document)(nil), []any{map[string]any{"sku": "x"}}} {
		_, present, err := filtermem.ElementRow{Element: elem}.Value(sku)
		require.NoError(t, err)
		assert.False(t, present, "%#v is no object", elem)
	}
	for _, elem := range []any{json.RawMessage(`{"sku":"x"}`), []byte(`{"sku":"x"}`), map[string]string{"sku": "x"}} {
		_, _, err := filtermem.ElementRow{Element: elem}.Value(sku)
		require.Error(t, err, "%T is not decoded JSON", elem)
	}

	// A document column named like the element placeholder is a column.
	color := &filter.FieldSchema{ExternalName: "doc.color", DataType: core.FieldTypeString,
		Path: &filter.JSONPath{Column: "elem__", Segments: []string{"color"}, Storage: filter.StorageJSONB}}
	v, present, err := filter.PathValue(`{"color":"red"}`, color)
	require.NoError(t, err)
	assert.True(t, present)
	assert.Equal(t, "red", v)
}

// An array member's elements of another kind are left out, wherever they
// fall, in a Document as in its text.
func TestPathValue_ArrayMembers(t *testing.T) {
	labels := &filter.FieldSchema{ExternalName: "attrs.labels", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
		Path: &filter.JSONPath{Column: "attrs", Segments: []string{"labels"}, Storage: filter.StorageJSONB}}
	for _, tt := range []struct {
		name string
		doc  string
		want []any
	}{
		{"strings", `{"labels":["a","b"]}`, []any{"a", "b"}},
		{"another kind after strings", `{"labels":["a",1,null,"b"]}`, []any{"a", "b"}},
		{"another kind first", `{"labels":[1,"a"]}`, []any{"a"}},
		{"none of the type", `{"labels":[1,true]}`, nil},
		{"empty", `{"labels":[]}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := filtermem.DecodeDocumentString(tt.doc)
			require.NoError(t, err)
			for _, held := range []any{tt.doc, &doc} {
				got, present, err := filter.PathValue(held, labels)
				require.NoError(t, err)
				assert.Equal(t, tt.want != nil, present)
				if tt.want != nil {
					assert.Equal(t, tt.want, got)
				}
			}
		})
	}
}
