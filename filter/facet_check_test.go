//go:build unit

package filter_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/rowtype"
)

func TestGenerateFilterSchema_FacetsOnlyWhatEveryBackendCounts(t *testing.T) {
	type jsonTerms struct {
		Meta json.RawMessage `json:"meta" quarry:"filter,facet"`
	}
	type mapTerms struct {
		Attrs map[string]any `json:"attrs" quarry:"filter,facet"`
	}
	type textRange struct {
		Name string `json:"name" quarry:"filter,facet" facet:"range:0-1,1+"`
	}
	type listRange struct {
		Ranks []int `json:"ranks" quarry:"filter,facet" facet:"range:0-1,1+"`
	}
	type unfaceted struct {
		Rank int `json:"rank" quarry:"filter" facet:"range:0-1,1+"`
	}
	type badRanges struct {
		Rank int `json:"rank" quarry:"filter,facet" facet:"range:0-10,5+"`
	}
	type settings struct {
		Mode string `json:"mode" quarry:"filter,facet" facet:"range:0-1"`
	}
	type memberRange struct {
		Settings settings `json:"settings" quarry:"filter"`
	}
	type unfacetedMember struct {
		Mode string `json:"mode" quarry:"filter" facet:"terms"`
	}
	type memberTag struct {
		Settings unfacetedMember `json:"settings" quarry:"filter"`
	}
	g := core.NewSchemaGenerator()
	for name, tc := range map[string]struct {
		build func() error
		want  string
	}{
		"terms on json":           {func() error { _, err := filter.GenerateFilterSchema[jsonTerms](g); return err }, "field Meta: json values have no facet key every backend reads alike"},
		"terms on a map":          {func() error { _, err := filter.GenerateFilterSchema[mapTerms](g); return err }, "field Attrs: json values have no facet key every backend reads alike"},
		"range on text":           {func() error { _, err := filter.GenerateFilterSchema[textRange](g); return err }, "field Name: a range facet buckets numbers, not string values"},
		"range on a list":         {func() error { _, err := filter.GenerateFilterSchema[listRange](g); return err }, "field Ranks: an array's facet is terms, not range"},
		"facet without facet":     {func() error { _, err := filter.GenerateFilterSchema[unfaceted](g); return err }, `field Rank: facet:"range:0-1,1+" on a field without the facet capability`},
		"overlapping ranges":      {func() error { _, err := filter.GenerateFilterSchema[badRanges](g); return err }, `field Rank: facet:"range:0-10,5+": ranges "0-10" and "5+" overlap`},
		"range on a text member":  {func() error { _, err := filter.GenerateFilterSchema[memberRange](g); return err }, "a range facet buckets numbers, not string values"},
		"facet on a plain member": {func() error { _, err := filter.GenerateFilterSchema[memberTag](g); return err }, `field Settings: member mode: facet:"terms" on a member without the facet capability`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, tc.build(), tc.want)
		})
	}

	type keyed struct {
		Status string            `json:"status" quarry:"filter,facet"`
		Rank   int               `json:"rank"   quarry:"filter,facet" facet:"range:0-10,10+"`
		Tags   []string          `json:"tags"   quarry:"filter,facet" facet:"terms:5"`
		Opens  rowtype.LocalTime `json:"opens"  quarry:"filter,facet"`
		MAC    rowtype.MACAddr   `json:"mac"    quarry:"filter,facet"`
	}
	s, err := filter.GenerateFilterSchema[keyed](g)
	require.NoError(t, err)
	assert.True(t, s.Fields["opens"].Facetable)
	assert.Equal(t, filter.FacetTypeRange, s.Fields["rank"].FacetSchema.Type)
}

func TestWithPaths_FacetsOnlyWhatEveryBackendCounts(t *testing.T) {
	type doc struct {
		Labels map[string]any `json:"labels" quarry:"filter"`
	}
	s, err := filter.GenerateFilterSchema[doc](core.NewSchemaGenerator())
	require.NoError(t, err)
	_, err = s.WithPaths(filter.PathDecl{Path: "labels.tier", Type: core.FieldTypeString, Facet: &filter.FacetSchema{
		Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "low", Max: new(1.0)}},
	}})
	require.ErrorContains(t, err, "a range facet buckets numbers, not string values")
	_, err = s.WithPaths(filter.PathDecl{Path: "labels.size", Type: core.FieldTypeFloat, Facet: &filter.FacetSchema{Type: filter.FacetTypeRange}})
	require.ErrorContains(t, err, "a range facet needs at least one range")
	_, err = s.WithPaths(filter.PathDecl{Path: "labels.size", Type: core.FieldTypeFloat, Facet: &filter.FacetSchema{
		Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "small", Max: new(1.0)}, {Key: "big", Min: new(1.0)}},
	}})
	assert.NoError(t, err)
}
