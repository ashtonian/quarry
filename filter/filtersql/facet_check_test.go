//go:build unit

package filtersql_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// A hand-built schema meets the rule generation applies. Its faults are the
// server's, so the error is no Error.
func TestBuildFacetQuery_ChecksHandBuiltFacets(t *testing.T) {
	ten := 10.0
	for name, tc := range map[string]struct {
		field *filter.FieldSchema
		want  string
	}{
		"terms on json": {
			&filter.FieldSchema{DataType: core.FieldTypeJSON},
			"json values have no facet key every backend reads alike",
		},
		"terms on inet elements": {
			&filter.FieldSchema{DataType: core.FieldTypeArray, Elem: core.FieldTypeInet},
			"inet values have no facet key every backend reads alike",
		},
		"range on text": {
			&filter.FieldSchema{DataType: core.FieldTypeString, FacetSchema: &filter.FacetSchema{Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "low", Max: &ten}}}},
			"a range facet buckets numbers, not string values",
		},
		"no ranges": {
			&filter.FieldSchema{DataType: core.FieldTypeFloat, FacetSchema: &filter.FacetSchema{Type: filter.FacetTypeRange}},
			"a range facet needs at least one range",
		},
		"an unbounded range": {
			&filter.FieldSchema{DataType: core.FieldTypeDecimal, FacetSchema: &filter.FacetSchema{Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "all"}}}},
			`range "all" has neither bound`,
		},
		"a negative limit": {
			&filter.FieldSchema{DataType: core.FieldTypeString, FacetSchema: &filter.FacetSchema{Type: filter.FacetTerms, Limit: -1}},
			"terms facet limit -1 is negative",
		},
		"no type": {
			&filter.FieldSchema{DataType: core.FieldTypeString, FacetSchema: &filter.FacetSchema{}},
			`unknown facet type ""`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := tc.field
			f.ExternalName, f.Table, f.Column, f.Facetable = "x", "items", "x", true
			rs := &filter.ResourceSchema{Name: "items", Fields: map[string]*filter.FieldSchema{"x": f}}
			_, err := filtersql.BuildFacetQuery(rs, filtersql.SQLiteDialect{}, "1=1", nil, []filtersql.FacetRequest{{Field: "x"}})
			require.ErrorContains(t, err, `BuildFacetQuery: facet "x": `+tc.want)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError)
		})
	}
}
