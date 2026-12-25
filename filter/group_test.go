//go:build unit

package filter

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

type groupedRow struct {
	ID    string    `json:"id"     db:"id"     quarry:"filter"`
	Kind  string    `json:"kind"   db:"kind"   quarry:"filter,group"`
	Size  int64     `json:"size"   db:"size"   quarry:"filter,group,aggregate" aggregate:"sum"`
	Price float64   `json:"price"  db:"price"  quarry:"filter,aggregate"`
	At    time.Time `json:"at"     db:"at"     quarry:"filter,group,aggregate"`
}

func groupedSchema(t *testing.T) *ResourceSchema {
	t.Helper()
	schema, err := GenerateFilterSchema[groupedRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	return schema
}

func TestGenerateFilterSchema_ReadsGroupAndAggregateTags(t *testing.T) {
	schema := groupedSchema(t)

	assert.True(t, schema.Fields["kind"].Groupable)
	assert.Nil(t, schema.Fields["kind"].Aggregates)
	assert.Equal(t, []AggregateFunc{AggregateCount, AggregateSum}, schema.Fields["size"].Aggregates, "count comes with any")
	assert.Equal(t, []AggregateFunc{AggregateCount, AggregateSum, AggregateAvg, AggregateMin, AggregateMax}, schema.Fields["price"].Aggregates)
	assert.Equal(t, []AggregateFunc{AggregateCount, AggregateMin, AggregateMax}, schema.Fields["at"].Aggregates)
	assert.False(t, schema.Fields["price"].Groupable)
}

func TestParseGrouping_ReadsARequest(t *testing.T) {
	bounds := GroupingBounds{Aggregates: 3, Groups: 50}

	g, err := ParseGrouping(groupedSchema(t), GroupingRequest{
		GroupBy:   []string{" kind ", "at:week", "size:2.50", "kind", ""},
		Aggregate: []string{"size:sum", "price:avg", "size:sum"},
		Sort:      []string{"-count", "at:week", "-price:avg"},
		Limit:     500,
	}, bounds)

	require.NoError(t, err)
	assert.Equal(t, []GroupTerm{
		{Name: "kind", Field: "kind"},
		{Name: "at:week", Field: "at", Unit: UnitWeek},
		{Name: "size:2.50", Field: "size", Width: "2.5"},
	}, g.By)
	assert.Equal(t, []Aggregate{
		{Name: "size:sum", Field: "size", Func: AggregateSum},
		{Name: "price:avg", Field: "price", Func: AggregateAvg},
	}, g.Aggregates)
	assert.Equal(t, []GroupSort{{Name: SortCount, Desc: true}, {Name: "at:week"}, {Name: "price:avg", Desc: true}}, g.Sort)
	assert.Equal(t, 50, g.Limit, "a limit past the bound is the bound")

	none, err := ParseGrouping(groupedSchema(t), GroupingRequest{}, bounds)
	require.NoError(t, err)
	assert.Nil(t, none)
}

func TestParseGrouping_Refuses(t *testing.T) {
	bounds := GroupingBounds{Aggregates: 2, Groups: 50}
	kind := []string{"kind"}
	for name, tc := range map[string]struct {
		req   GroupingRequest
		code  quarryerr.Code
		param string
		want  string
	}{
		"an unknown field":         {GroupingRequest{GroupBy: []string{"nope"}}, quarryerr.CodeUnknownField, "", "group field 'nope' does not exist or is not groupable"},
		"a field not groupable":    {GroupingRequest{GroupBy: []string{"price"}}, quarryerr.CodeUnknownField, "", "not groupable"},
		"a field not aggregatable": {GroupingRequest{Aggregate: []string{"kind:count"}}, quarryerr.CodeUnknownField, "", "not aggregatable"},
		"a function not declared":  {GroupingRequest{Aggregate: []string{"size:avg"}}, quarryerr.CodeInvalidListParam, ParamAggregate, "size takes count, sum"},
		"no function":              {GroupingRequest{Aggregate: []string{"size"}}, quarryerr.CodeInvalidListParam, ParamAggregate, "want field:function"},
		"a bucket of text":         {GroupingRequest{GroupBy: []string{"kind:2"}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "values have no buckets"},
		"an unknown unit":          {GroupingRequest{GroupBy: []string{"at:fortnight"}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "buckets by day, week"},
		"a width of zero":          {GroupingRequest{GroupBy: []string{"size:0"}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "positive decimal"},
		"a negative width":         {GroupingRequest{GroupBy: []string{"size:-1"}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "positive decimal"},
		"too many terms":           {GroupingRequest{GroupBy: []string{"kind", "size", "at:day", "at:month"}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "at most 3 terms, got 4"},
		"too many aggregates":      {GroupingRequest{Aggregate: []string{"size:sum", "size:count", "at:max"}}, quarryerr.CodeInvalidListParam, ParamAggregate, "at most 2, got 3"},
		"a sort by what is absent": {GroupingRequest{GroupBy: kind, Sort: []string{"-size:sum"}}, quarryerr.CodeInvalidListParam, ParamGroupSort, "group_sort size:sum"},
		"a limit below one":        {GroupingRequest{GroupBy: kind, Limit: -1}, quarryerr.CodeInvalidListParam, ParamGroupLimit, "at least 1"},
		"a sort without terms":     {GroupingRequest{Aggregate: []string{"size:sum"}, Sort: []string{"count"}}, quarryerr.CodeInvalidListParam, ParamGroupSort, "needs group_by"},
		"a limit without terms":    {GroupingRequest{Aggregate: []string{"size:sum"}, Limit: 1}, quarryerr.CodeInvalidListParam, ParamGroupLimit, "needs group_by"},
		"names that name nothing":  {GroupingRequest{GroupBy: []string{" "}}, quarryerr.CodeInvalidListParam, ParamGroupBy, "name nothing"},
		"a limit and nothing else": {GroupingRequest{Limit: 3}, quarryerr.CodeInvalidListParam, ParamGroupLimit, "needs group_by"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseGrouping(groupedSchema(t), tc.req, bounds)

			var refused *quarryerr.Error
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, string(tc.code), refused.Code)
			param, _ := refused.Details[quarryerr.DetailParameter].(string)
			assert.Equal(t, tc.param, param)
			assert.Contains(t, refused.Message, tc.want)
		})
	}
}

func TestCheckGroupingCost_CountsTermsAndAggregates(t *testing.T) {
	g := &Grouping{By: []GroupTerm{{Name: "kind", Field: "kind"}}, Aggregates: []Aggregate{{Name: "size:sum", Field: "size", Func: AggregateSum}}}
	config := &core.ParserConfig{}
	core.WithMaxCost(2)(config)

	require.NoError(t, CheckGroupingCost(g, nil, config))
	require.NoError(t, CheckGroupingCost(nil, nil, config))

	g.Aggregates = append(g.Aggregates, Aggregate{Name: "size:count", Field: "size", Func: AggregateCount})
	err := CheckGroupingCost(g, nil, config)
	var refused *quarryerr.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, string(quarryerr.CodeQueryTooExpensive), refused.Code)
}

func TestValidateAggregateTag(t *testing.T) {
	require.NoError(t, ValidateAggregateTag(""))
	require.NoError(t, ValidateAggregateTag("sum, avg,min,max,count"))
	assert.EqualError(t, ValidateAggregateTag("sum,median"), `aggregate:"sum,median": unknown aggregate function "median"`)
}
