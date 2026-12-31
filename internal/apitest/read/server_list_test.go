//go:build unit

package read_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryerr"
)

// A list the server builds is held to the schema, the filter's depth, its
// patterns' length and the page as a request is.
func TestParseServerList_HoldsToTheSchemaAndThePage(t *testing.T) {
	table := fixture.Widgets(t).Table()
	deep := map[string]any{"rank": 1}
	for range 6 {
		deep = map[string]any{"$not": deep}
	}
	for _, tt := range []struct {
		name string
		in   quarry.ListInput
		code quarryerr.Code
	}{
		{"an unknown field", quarry.ListInput{FilterMap: map[string]any{"nope": 1}}, quarryerr.CodeUnknownField},
		{"an unknown flat field", quarry.ListInput{FieldFilters: map[string][]string{"nope": {"1"}}}, quarryerr.CodeUnknownField},
		{"an operator the field does not take", quarry.ListInput{FilterMap: map[string]any{"rank": map[string]any{"$like": "a%"}}}, quarryerr.CodeInvalidOperator},
		{"a value of another type", quarry.ListInput{FilterMap: map[string]any{"rank": []string{"x"}}}, quarryerr.CodeValueTypeMismatch},
		{"a filter past the depth", quarry.ListInput{FilterMap: deep}, quarryerr.CodeDepthExceeded},
		{"a sort of no field", quarry.ListInput{Sort: "nope"}, quarryerr.CodeSortFieldNotAllowed},
		{"an include of no relation", quarry.ListInput{Include: []string{"nope"}}, quarryerr.CodeUnknownField},
		{"a negative page size", quarry.ListInput{PageSize: -1}, quarryerr.CodeInvalidListParam},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, requestErr := table.ParseListInput(tt.in)
			require.ErrorIs(t, requestErr, tt.code)
			_, err := table.ParseServerList(tt.in)
			require.EqualError(t, err, requestErr.Error())
		})
	}

	req, err := table.ParseServerList(quarry.ListInput{PageSize: 1000})
	require.NoError(t, err)
	assert.Equal(t, 3, req.PageSize(), "clamped to the maximum")
}

// A parsed filter lists on the resource that parsed it alone, and the limits
// it was parsed under are the only ones it is held to.
func TestListInput_ParsedFilter(t *testing.T) {
	widgets := fixture.Widgets(t).Table()
	other, err := fixture.Widgets(t).Table().ParseFilterMap(map[string]any{"rank": 1})
	require.NoError(t, err)
	_, err = widgets.ParseListInput(quarry.ListInput{ParsedFilter: other})
	require.ErrorIs(t, err, quarry.ErrForeign)
	_, err = widgets.ParseServerList(quarry.ListInput{ParsedFilter: other})
	require.ErrorIs(t, err, quarry.ErrForeign)

	ranks := make([]int, 200)
	server, err := widgets.ParseServerList(quarry.ListInput{FilterMap: map[string]any{"rank": map[string]any{"$in": ranks}}})
	require.NoError(t, err)
	joined := quarry.ListInput{ParsedFilter: server.Filter(), FieldFilters: map[string][]string{"name": {"a"}}}
	req, err := widgets.ParseListInput(joined)
	require.NoError(t, err)
	assert.Equal(t, 2, req.Filter().ConditionCount())
	joined.FilterMap = map[string]any{"rank": map[string]any{"$in": ranks}}
	_, err = widgets.ParseListInput(joined)
	require.ErrorIs(t, err, quarryerr.CodeArrayTooLarge, "the filter the input adds is the request's")
}

// No member of a list body names the forms of a filter the server alone gives.
func TestParseListBody_TakesNoServerForm(t *testing.T) {
	table := fixture.Widgets(t).Table()
	for _, member := range []string{"FilterMap", "filter_map", "ParsedFilter", "parsed_filter", "FieldFilters", "server", "limits"} {
		_, err := table.ParseListBody(strings.NewReader(`{"` + member + `":{"rank":1}}`))
		require.Error(t, err, member)
		assert.Contains(t, err.Error(), member)
	}
}
