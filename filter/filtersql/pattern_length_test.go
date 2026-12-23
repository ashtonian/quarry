//go:build unit

package filtersql_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// patternSchema has a string field that takes every text operand and is
// searched by substring.
func patternSchema() (*filter.ResourceSchema, *filter.SearchSchema) {
	schema := &filter.ResourceSchema{
		Name:       "items",
		PrimaryKey: []string{"id"},
		Fields: map[string]*filter.FieldSchema{
			"name": {
				ExternalName: "name", Table: "items", Column: "name", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpLike, filter.OpILike, filter.OpContains},
			},
		},
		SystemFields: map[string]*filter.FieldSchema{
			"id": {ExternalName: "id", Table: "items", Column: "id", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
		},
	}
	search := &filter.SearchSchema{Fields: []filter.SearchField{{Name: "name", Column: "name"}}}
	return schema, search
}

// requireTooLong requires err to be the E2073 a text operand past the
// bound is, naming the field it is about or the list parameter.
func requireTooLong(t *testing.T, err error, detail, name string) {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v is no Error", err)
	assert.Equal(t, quarryerr.CodeValueTypeMismatch.String(), pe.Code, pe.Message)
	assert.Equal(t, map[string]any{detail: name}, pe.Details)
	assert.Contains(t, pe.Message, "characters")
}

// A search term is held to MaxPatternLength characters, refused with
// E2073 naming the search parameter, before a list composes.
func TestMaxPatternLength_BoundsSearch(t *testing.T) {
	schema, search := patternSchema()
	limit := core.DefaultConfig().MaxPatternLength
	atTheBound := strings.Repeat("Ⱥ", limit)

	require.NoError(t, filter.CheckSearchQuery(search, atTheBound, nil))
	requireTooLong(t, filter.CheckSearchQuery(search, atTheBound+"Ⱥ", nil), quarryerr.DetailParameter, filter.ParamSearch)
	renamed := &filter.SearchSchema{Fields: search.Fields, Param: "q"}
	requireTooLong(t, filter.CheckSearchQuery(renamed, atTheBound+"Ⱥ", nil), quarryerr.DetailParameter, "q")
	require.NoError(t, filter.CheckSearchQuery(search, atTheBound+"Ⱥ", &core.ParserConfig{MaxPatternLength: limit + 1}))

	for _, d := range []filtersql.Dialect{filtersql.SQLite(), filtersql.Postgres(filtersql.PostgresConfig{})} {
		lq, err := filtersql.NewListQuery(schema, nil, d)
		require.NoError(t, err)
		lq = lq.WithSearchSchema(search)
		_, err = lq.Compose(filtersql.ListSearch(atTheBound))
		require.NoError(t, err)
		_, err = lq.Compose(filtersql.ListSearch(atTheBound + "Ⱥ"))
		requireTooLong(t, err, quarryerr.DetailParameter, filter.ParamSearch)
	}
}
