//go:build unit

package filtersql_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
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

func TestPaths_WithPathsIsARequestView(t *testing.T) {
	base, err := filter.GenerateFilterSchema[pathItem](core.NewSchemaGenerator())
	require.NoError(t, err)

	view, err := base.WithPaths(filter.PathDecl{Path: "attrs.tier", Type: core.FieldTypeString}, filter.PathDecl{Path: "doc.extra.n", Type: core.FieldTypeInt})
	require.NoError(t, err)
	assert.Contains(t, view.Fields, "attrs.tier")
	assert.Contains(t, view.Fields, "doc.extra.n")
	assert.NotContains(t, base.Fields, "attrs.tier", "the shared schema is unchanged")
	assert.Equal(t, filter.StorageJSON, view.Fields["attrs.tier"].Path.Storage, "a request path takes its document's storage")

	ast, err := filter.NewFilterParser(view, nil).Parse(`{"attrs.tier":"gold"}`)
	require.NoError(t, err)
	res, err := filtersql.NewSQLBuilder(view, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
	require.NoError(t, err)
	assert.Equal(t, `(CASE WHEN jsonb_typeof(("path_items"."attrs")::jsonb -> 'tier') = 'string' THEN (("path_items"."attrs")::jsonb ->> 'tier') END) = $1`, res.Where)
	assert.Equal(t, []any{"gold"}, res.Args)

	for name, d := range map[string]filter.PathDecl{
		"not a document": {Path: "id.x", Type: core.FieldTypeString},
		"unknown field":  {Path: "nope.x", Type: core.FieldTypeString},
		"no member":      {Path: "attrs", Type: core.FieldTypeString},
		"duplicate":      {Path: "attrs.color", Type: core.FieldTypeString},
		"bad type":       {Path: "attrs.x", Type: core.FieldTypeArray},
	} {
		_, err := base.WithPaths(d)
		require.Error(t, err, name)
	}
	_, withPathsErr := base.WithPaths(filter.PathDecl{Path: "attrs.ok", Type: core.FieldTypeString}, filter.PathDecl{Path: "attrs.ok", Type: core.FieldTypeString})
	if withPathsErr == nil {
		t.Error("a request declaring one path twice must fail")
	}
}

func TestPaths_SQLiteRendering(t *testing.T) {
	s, err := filter.GenerateFilterSchema[pathItem](core.NewSchemaGenerator())
	require.NoError(t, err)
	got := filtersql.FieldExpr(filtersql.SQLite(), s.Fields["attrs.a-b.c_d"])
	assert.True(t, strings.HasPrefix(got, `(CASE WHEN json_type("path_items"."attrs", '$."a-b"."c_d"') = 'text' AND lower(json_extract("path_items"."attrs", '$."a-b"."c_d"')) GLOB '`), got)
}

func TestPaths_SortKeys(t *testing.T) {
	s, err := filter.GenerateSortSchema[filtertest.PathRecord](core.NewSchemaGenerator())
	require.NoError(t, err)
	for name, column := range map[string]string{"attrs.size": "attrs", "attrs.seen": "attrs", "attrs.color": "attrs", "settings.level": "settings"} {
		k := s.Fields[name]
		require.NotNil(t, k, name)
		require.NotNil(t, k.Path, name)
		assert.Equal(t, column, k.Column, "%s: a cursor reads the document's row column", name)
		assert.True(t, k.Nullable, "%s: an absent member sorts as NULL", name)
	}
	assert.NotContains(t, s.Fields, "attrs.ratio", "a path without the sort capability is not a sort key")
	assert.NotContains(t, s.Fields, "settings.mode", "a member not tagged sort is not a sort key")

	sr, err := filter.ParseSort(s, "-attrs.size")
	require.NoError(t, err)
	size := `("path_records"."attrs" ->> 'size')`
	assert.Equal(t, `ORDER BY (CASE WHEN (jsonb_typeof("path_records"."attrs" -> 'size') = 'number' AND length(split_part(ltrim(`+size+`, '-'), '.', 1)) + length(rtrim(split_part(`+size+`, '.', 2), '0')) <= 1000) THEN `+size+`::numeric END) DESC NULLS FIRST`, filtersql.OrderBy(sr, filtersql.Postgres(filtersql.PostgresConfig{})))
}

func TestPaths_Facets(t *testing.T) {
	s, err := filtertest.PathSchema()
	require.NoError(t, err)
	color := s.Fields["attrs.color"]
	require.True(t, color.Facetable)
	assert.Equal(t, filter.FacetTerms, color.FacetSchema.Type)
	level := s.Fields["settings.level"]
	require.True(t, level.Facetable)
	assert.Equal(t, filter.FacetTypeRange, level.FacetSchema.Type)
	assert.False(t, s.Fields["attrs.size"].Facetable)

	view, err := s.WithPaths(filter.PathDecl{Path: "attrs.tier", Type: core.FieldTypeString, Facet: &filter.FacetSchema{Type: filter.FacetTerms, Limit: 5}})
	require.NoError(t, err)
	tier := view.Fields["attrs.tier"]
	require.True(t, tier.Facetable)
	assert.Equal(t, "attrs.tier", tier.FacetSchema.Field)
	assert.Equal(t, 5, tier.FacetSchema.Limit)

	q, err := filtersql.BuildFacetQuery(view, filtersql.Postgres(filtersql.PostgresConfig{}), "1=1", nil, []filtersql.FacetRequest{{Field: "attrs.tier"}})
	require.NoError(t, err)
	assert.Contains(t, q.SQL, `(CASE WHEN jsonb_typeof("path_records"."attrs" -> 'tier') = 'string' THEN ("path_records"."attrs" ->> 'tier') END) AS`)
}
