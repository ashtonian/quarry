//go:build unit

package filter_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtertest"
)

type pathDims struct {
	W float64 `json:"w" quarry:"filter" indexed:"true"`
}

type pathDoc struct {
	Mode string    `json:"mode" quarry:"filter"`
	Dims *pathDims `json:"dims" quarry:"filter"`
	Skip string    `json:"skip"`
}

type pathItem struct {
	ID    string          `json:"id"    db:"id"    quarry:"filter"`
	Attrs json.RawMessage `json:"attrs" db:"attrs" quarry:"filter" paths:"color:string;size:int:filter+indexed;a-b.c_d:uuid" storage:"json"`
	Doc   *pathDoc        `json:"doc"   db:"doc"   quarry:"filter"`
}

func TestPaths_Declared(t *testing.T) {
	s, err := filter.GenerateFilterSchema[pathItem](core.NewSchemaGenerator())
	require.NoError(t, err)

	for name, want := range map[string]struct {
		typ     core.FieldType
		column  string
		segs    []string
		storage filter.JSONStorage
		indexed bool
	}{
		"attrs.color":   {core.FieldTypeString, "attrs", []string{"color"}, filter.StorageJSON, false},
		"attrs.size":    {core.FieldTypeInt, "attrs", []string{"size"}, filter.StorageJSON, true},
		"attrs.a-b.c_d": {core.FieldTypeUUID, "attrs", []string{"a-b", "c_d"}, filter.StorageJSON, false},
		"doc.mode":      {core.FieldTypeString, "doc", []string{"mode"}, filter.StorageJSONB, false},
		"doc.dims.w":    {core.FieldTypeFloat, "doc", []string{"dims", "w"}, filter.StorageJSONB, true},
	} {
		f := s.Fields[name]
		require.NotNil(t, f, name)
		require.NotNil(t, f.Path, name)
		assert.Empty(t, f.Expr, "%s: a path's value comes from the dialect", name)
		assert.Equal(t, want.typ, f.DataType, name)
		assert.Equal(t, "path_items", f.Path.Table, name)
		assert.Equal(t, want.column, f.Path.Column, name)
		assert.Equal(t, want.segs, f.Path.Segments, name)
		assert.Equal(t, want.storage, f.Path.Storage, name)
		assert.Equal(t, want.indexed, f.Indexed, name)
		assert.Contains(t, f.EffectiveOperators(), filter.OpNull, "%s: a path can be absent", name)
	}
	assert.NotContains(t, s.Fields, "doc.skip", "an untagged member is not a path")
	assert.NotContains(t, s.Fields, "doc.dims", "a nested struct is a step, not a path")
	assert.Equal(t, core.FieldTypeJSON, s.Fields["attrs"].DataType, "the document stays filterable as a whole")
}

func TestPaths_Refused(t *testing.T) {
	type badSegment struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"x.y z:string"`
	}
	type badType struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"x:object"`
	}
	type badCap struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"x:string:sortable"`
	}
	type notDocument struct {
		A string `json:"a" db:"a" quarry:"filter" paths:"x:string"`
	}
	type badStorage struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" storage:"xml"`
	}
	type scalarWithPaths struct {
		A struct{ V string } `json:"a" db:"a" quarry:"filter" storage:"scalar:float" paths:"v:string"`
	}
	type tooDeep struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"a.b.c.d.e.f.g.h.i:string"`
	}
	type collides struct {
		A  json.RawMessage `json:"a"   db:"a"  quarry:"filter" paths:"x:string"`
		AX string          `json:"a.x" db:"ax" quarry:"filter"`
	}
	type arrayOfObjects struct {
		A *struct {
			L []struct{ V string } `json:"l" quarry:"filter"`
		} `json:"a" db:"a" quarry:"filter"`
	}
	type arrayOfDocuments struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"l:[]json"`
	}
	type arraySort struct {
		A json.RawMessage `json:"a" db:"a" quarry:"filter" paths:"l:[]string:sort"`
	}
	type arrayStructSort struct {
		A *struct {
			L []string `json:"l" quarry:"filter,sort"`
		} `json:"a" db:"a" quarry:"filter"`
	}
	type arrayRange struct {
		A *struct {
			L []int `json:"l" quarry:"filter,facet" facet:"range:0-5,5+"`
		} `json:"a" db:"a" quarry:"filter"`
	}
	g := core.NewSchemaGenerator()
	for name, gen := range map[string]func() error{
		"segment":            func() error { _, err := filter.GenerateFilterSchema[badSegment](g); return err },
		"type":               func() error { _, err := filter.GenerateFilterSchema[badType](g); return err },
		"capability":         func() error { _, err := filter.GenerateFilterSchema[badCap](g); return err },
		"not document":       func() error { _, err := filter.GenerateFilterSchema[notDocument](g); return err },
		"storage":            func() error { _, err := filter.GenerateFilterSchema[badStorage](g); return err },
		"scalar paths":       func() error { _, err := filter.GenerateFilterSchema[scalarWithPaths](g); return err },
		"depth":              func() error { _, err := filter.GenerateFilterSchema[tooDeep](g); return err },
		"collision":          func() error { _, err := filter.GenerateFilterSchema[collides](g); return err },
		"array of objects":   func() error { _, err := filter.GenerateFilterSchema[arrayOfObjects](g); return err },
		"array of documents": func() error { _, err := filter.GenerateFilterSchema[arrayOfDocuments](g); return err },
		"array sort key":     func() error { _, err := filter.GenerateSortSchema[arraySort](g); return err },
		"array member sort":  func() error { _, err := filter.GenerateSortSchema[arrayStructSort](g); return err },
		"array range facet":  func() error { _, err := filter.GenerateFilterSchema[arrayRange](g); return err },
	} {
		assert.Error(t, gen(), name)
	}
}

// A struct a database holds as a scalar (a decimal) declares its type and
// filters as that scalar.
func TestPaths_ScalarStorage(t *testing.T) {
	type decimal struct{ Units, Scale int64 }
	type item struct {
		Price decimal `json:"price" db:"price" quarry:"filter" storage:"scalar:float"`
	}
	s, err := filter.GenerateFilterSchema[item](core.NewSchemaGenerator())
	require.NoError(t, err)
	f := s.Fields["price"]
	assert.Equal(t, core.FieldTypeFloat, f.DataType)
	assert.Nil(t, f.Path)
	assert.Contains(t, f.EffectiveOperators(), filter.OpGt)
}

// A declared path keeps its own copy of the declaration's operators and
// facet ranges: changing the declaration after WithPaths, or reusing its
// slices for another path, leaves the schema as it was declared.
func TestPaths_WithPathsCopiesTheDeclaration(t *testing.T) {
	base, err := filter.GenerateFilterSchema[pathItem](core.NewSchemaGenerator())
	require.NoError(t, err)
	minPrice := 10.0
	ops := []filter.FilterOperator{filter.OpEq, filter.OpGt}
	facet := &filter.FacetSchema{Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "cheap", Max: &minPrice}, {Key: "dear", Min: &minPrice}}}
	view, err := base.WithPaths(filter.PathDecl{Path: "attrs.price", Type: core.FieldTypeFloat, Ops: ops, Facet: facet})
	require.NoError(t, err)

	ops[1] = filter.OpLt
	minPrice = 99
	facet.Ranges[0].Key = "changed"

	f := view.Fields["attrs.price"]
	assert.Equal(t, []filter.FilterOperator{filter.OpEq, filter.OpGt}, f.AllowedOperators)
	assert.Equal(t, "cheap", f.FacetSchema.Ranges[0].Key)
	assert.InDelta(t, 10.0, *f.FacetSchema.Ranges[0].Max, 0)
	assert.InDelta(t, 10.0, *f.FacetSchema.Ranges[1].Min, 0)
	assert.Empty(t, facet.Field, "the caller's facet is not written to")
}

func TestPaths_SortWithPaths(t *testing.T) {
	g := core.NewSchemaGenerator()
	fields, err := filter.GenerateFilterSchema[pathItem](g)
	require.NoError(t, err)
	sorts, err := filter.GenerateSortSchema[pathItem](g)
	require.NoError(t, err)

	view, err := sorts.WithPaths(fields,
		filter.PathDecl{Path: "attrs.tier", Type: core.FieldTypeString, Sort: true},
		filter.PathDecl{Path: "attrs.unsorted", Type: core.FieldTypeString})
	require.NoError(t, err)
	require.Contains(t, view.Fields, "attrs.tier")
	assert.Equal(t, filter.StorageJSON, view.Fields["attrs.tier"].Path.Storage)
	assert.Equal(t, "attrs", view.Fields["attrs.tier"].Column)
	assert.NotContains(t, view.Fields, "attrs.unsorted")
	assert.NotContains(t, sorts.Fields, "attrs.tier", "the shared schema is unchanged")

	_, err = sorts.WithPaths(fields, filter.PathDecl{Path: "id.x", Type: core.FieldTypeString, Sort: true})
	assert.Error(t, err)
}

// A number path's cursor carries the member's canonical decimal text,
// exactly as the document holds it: an int path may hold a decimal member,
// and a member may lie beyond float64 precision.
func TestPaths_NumericCursorValues(t *testing.T) {
	s, err := filter.GenerateSortSchema[filtertest.PathRecord](core.NewSchemaGenerator())
	require.NoError(t, err)
	sr, err := filter.ParseSort(s, "attrs.size")
	require.NoError(t, err)
	keys := filter.Keyset(sr, filter.CursorKey{Name: "id", Table: "path_records", Column: "id", DataType: core.FieldTypeString})
	for _, tc := range []struct {
		value, want any
	}{
		{"3.5", "3.5"},
		{"0.10000000000000001", "0.10000000000000001"},
		{int64(3), "3"}, // an earlier release's token
		{3.5, "3.5"},
		{nil, nil},
	} {
		tok := &filter.PageToken{Fields: []filter.CursorField{{Name: "attrs.size", Value: tc.value, Direction: filter.SortAsc}, {Name: "id", Value: "a", Direction: filter.SortAsc}}}
		require.NoError(t, filter.ValidateCursor(tok, keys), "%v", tc.value)
		assert.Equal(t, tc.want, tok.Fields[0].Value)
	}
	for _, v := range []any{"3.5x", true} {
		tok := &filter.PageToken{Fields: []filter.CursorField{{Name: "attrs.size", Value: v, Direction: filter.SortAsc}, {Name: "id", Value: "a", Direction: filter.SortAsc}}}
		require.Error(t, filter.ValidateCursor(tok, keys), "%v", v)
	}

	for doc, want := range map[string]any{
		`{"size":3.5}`:                 "3.5",
		`{"size":0.10000000000000001}`: "0.10000000000000001",
		`{"size":1e1}`:                 "10",
		`{"size":1e400}`:               "1" + strings.Repeat("0", 400),
		`{"size":1e-1000}`:             nil,
		`{"size":"3.5"}`:               nil,
		`{}`:                           nil,
	} {
		got, err := filter.CursorPlan{Keys: keys}.Token(false, func(col string) (any, error) {
			v := map[string]any{"attrs": json.RawMessage(doc), "id": "g"}[col]
			return v, nil
		})
		require.NoError(t, err)
		assert.Equal(t, want, got.Fields[0].Value, "a cursor carries %s's member exactly, as its canonical decimal text", doc)
	}
}

// A number member is a JSON number of at most core.MaxDecimalDigits digits
// in plain notation, read as a json.Number of its canonical decimal text
// however the document was decoded; a JSON number beyond the bound is
// absent, as the SQL renderings read it.
func TestPathValue_NumberMembers(t *testing.T) {
	size := &filter.FieldSchema{ExternalName: "attrs.size", DataType: core.FieldTypeFloat,
		Path: &filter.JSONPath{Column: "attrs", Segments: []string{"size"}, Storage: filter.StorageJSONB}}
	digits := strings.Repeat("9", core.MaxDecimalDigits)
	for _, tt := range []struct {
		name string
		doc  any
		want any
	}{
		{"an integer", `{"size":7}`, json.Number("7")},
		{"spelled with a scale and an exponent", `{"size":15.0e-1}`, json.Number("1.5")},
		{"beyond float64 precision", `{"size":0.10000000000000001}`, json.Number("0.10000000000000001")},
		{"beyond float64 range", `{"size":1e400}`, json.Number("1" + strings.Repeat("0", 400))},
		{"at the bound", `{"size":1e-999}`, json.Number("0." + strings.Repeat("0", 998) + "1")},
		{"the most digits", `{"size":` + digits + `}`, json.Number(digits)},
		{"decoded as a float64", map[string]any{"size": 0.1}, json.Number("0.1")},
		{"past the bound below", `{"size":1e-1000}`, nil},
		{"past the bound above", `{"size":1` + digits + `}`, nil},
		{"a string", `{"size":"7"}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, present, err := filter.PathValue(tt.doc, size)
			require.NoError(t, err)
			assert.Equal(t, tt.want != nil, present)
			if tt.want != nil {
				assert.Equal(t, tt.want, got)
			}
		})
	}
}
