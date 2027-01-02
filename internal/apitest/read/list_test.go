//go:build unit

package read_test

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

func TestParseList_ReadsEveryListParameter(t *testing.T) {
	r := fixture.Widgets(t)
	q, err := url.ParseQuery(`filter={"rank":1}&name=beta&sort=-rank&cursor=abc&page_size=9&include_total=exact` +
		`&include_deleted=1&search=b&facets=name,name&include=tags&fields=id,name,id`)
	require.NoError(t, err)
	req, err := r.Table().ParseList(q)
	require.NoError(t, err)
	assert.NotNil(t, req.Filter(), "flat and JSON filters are one filter")
	assert.Equal(t, 2, req.Filter().ConditionCount())
	assert.Equal(t, "rank", req.Sort().Fields[0].Name)
	assert.Equal(t, filter.SortDesc, req.Sort().Fields[0].Direction)
	assert.Equal(t, "abc", req.Cursor())
	assert.Equal(t, 3, req.PageSize(), "clamped to the maximum")
	assert.Equal(t, filter.TotalExact, req.Total())
	assert.True(t, req.IncludeDeleted())
	assert.Equal(t, "b", req.Search())
	assert.Equal(t, []string{"name"}, req.Facets())
	assert.Equal(t, []string{"tags"}, req.Include())
	assert.Equal(t, []string{"id", "name"}, req.Fields())

	empty, err := r.Table().ParseList(url.Values{})
	require.NoError(t, err)
	assert.Equal(t, 2, empty.PageSize(), "the default page size")
	assert.Nil(t, empty.Filter())
}

// PageBounds sets the page a request gets when it names no size, held to the
// least maximum in force, and only lowers that maximum. Every parser reads a
// request under the same sizes, in whichever order the bounds are given.
func TestPageBounds(t *testing.T) {
	r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PageSize(50, 1000))
	require.NoError(t, err)
	for _, tt := range []struct {
		name   string
		bounds []quarry.ListParseOption
		// unsized, sized and oversized are the pages of a request that names
		// no size, 60 rows and 5,000.
		unsized, sized, oversized int
	}{
		{"none", nil, 50, 60, 1000},
		{"below the resource's", []quarry.ListParseOption{quarry.PageBounds(25, 100)}, 25, 60, 100},
		{"a maximum below the resource's default", []quarry.ListParseOption{quarry.PageBounds(10, 40)}, 10, 40, 40},
		{"a default above the resource's", []quarry.ListParseOption{quarry.PageBounds(100, 1000)}, 100, 60, 1000},
		{"a default above the resource's maximum", []quarry.ListParseOption{quarry.PageBounds(2000, 5000)}, 1000, 60, 1000},
		{"two", []quarry.ListParseOption{quarry.PageBounds(100, 1000), quarry.PageBounds(200, 500)}, 100, 60, 500},
		{"two, the other way round", []quarry.ListParseOption{quarry.PageBounds(200, 500), quarry.PageBounds(100, 1000)}, 100, 60, 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, request := range []struct{ size, want int }{{0, tt.unsized}, {60, tt.sized}, {5000, tt.oversized}} {
				query, body := url.Values{}, "{}"
				if request.size > 0 {
					query.Set(filter.ParamPageSize, strconv.Itoa(request.size))
					body = fmt.Sprintf(`{"page_size":%d}`, request.size)
				}
				req, err := r.Table().ParseListInput(quarry.ListInput{PageSize: request.size}, tt.bounds...)
				require.NoError(t, err)
				assert.Equal(t, request.want, req.PageSize(), "ParseListInput of %d", request.size)
				req, err = r.Table().ParseList(query, tt.bounds...)
				require.NoError(t, err)
				assert.Equal(t, request.want, req.PageSize(), "ParseList of %d", request.size)
				req, err = r.Table().ParseListRequest(nil, "application/json", strings.NewReader(body), tt.bounds...)
				require.NoError(t, err)
				assert.Equal(t, request.want, req.PageSize(), "ParseListRequest of %d", request.size)
			}
			counted := url.Values{filter.ParamPageSize: {"0"}, filter.ParamIncludeTotal: {"exact"}}
			req, err := r.Table().ParseList(counted, tt.bounds...)
			require.NoError(t, err)
			assert.True(t, req.NoRows())
			assert.Zero(t, req.PageSize(), "a request for no rows")
		})
	}
}

// A pair that is no bound is the server's mistake, not the request's.
func TestPageBounds_RefusesNoBounds(t *testing.T) {
	r := fixture.Widgets(t)
	for _, bounds := range [][2]int{{0, 10}, {-1, 10}, {3, 2}} {
		_, err := r.Table().ParseList(url.Values{}, quarry.PageBounds(bounds[0], bounds[1]))
		require.EqualError(t, err, fmt.Sprintf("quarry: widgets: PageBounds(%d, %d): the default must be positive and at most the maximum", bounds[0], bounds[1]))
		_, coded := errors.AsType[*quarryerr.Error](err)
		assert.False(t, coded)
	}
}

// An expansion shares its rows among the page the bounds allow.
func TestPageBounds_BoundsWhatAnExpansionReads(t *testing.T) {
	devices := quarrytest.RelationResources(t, fixture.OnPostgres).Devices
	expand := url.Values{filter.ParamExpand: {"commands"}, filter.ParamPageSize: {"501"}}
	_, err := devices.Table().ParseList(expand)
	require.Error(t, err, "a page too large to expand")
	req, err := devices.Table().ParseList(expand, quarry.PageBounds(10, 100))
	require.NoError(t, err)
	assert.Equal(t, 100, req.PageSize())
	_, err = devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands"}}, quarry.PageBounds(501, 1000))
	coded, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "a default page too large to expand: %v", err)
	assert.Equal(t, quarryerr.CodeInvalidListParam.String(), coded.Code)
}

func TestParseList_RefusesWhatItCannotHonor(t *testing.T) {
	r := fixture.Widgets(t)
	bare, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets")
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		r     *quarry.Resource[fixture.Widget]
		query string
		code  string
	}{
		"non-numeric page size":           {r, "page_size=ten", quarryerr.CodeInvalidListParam.String()},
		"zero page size":                  {r, "page_size=0", quarryerr.CodeInvalidListParam.String()},
		"negative page size":              {r, "page_size=-1", quarryerr.CodeInvalidListParam.String()},
		"malformed flag":                  {r, "include_total=yes", quarryerr.CodeInvalidListParam.String()},
		"deleted rows of a table without": {bare, "include_deleted=true", quarryerr.CodeInvalidListParam.String()},
		"misspelt filter":                 {r, "nmae=beta", quarryerr.CodeUnknownField.String()},
		"unknown facet":                   {r, "facets=colour", quarryerr.CodeUnknownField.String()},
		"field that is not facetable":     {r, "facets=rank", quarryerr.CodeUnknownField.String()},
		"field that is not a relation":    {r, "include=name", quarryerr.CodeInvalidRelation.String()},
		"unknown sort":                    {r, "sort=colour", quarryerr.CodeSortFieldNotAllowed.String()},
	} {
		t.Run(name, func(t *testing.T) {
			q, buildErr := url.ParseQuery(tc.query)
			require.NoError(t, buildErr)
			_, buildErr = tc.r.Table().ParseList(q)
			var pe *quarryerr.Error
			require.ErrorAs(t, buildErr, &pe)
			assert.Equal(t, tc.code, pe.Code)
		})
	}

	type plain struct {
		ID   string `db:"id" quarry:"filter,sort"`
		Name string `db:"name" quarry:"filter"`
	}
	unsearchable, err := quarry.New[plain](fixture.OnSQLite, "plains")
	require.NoError(t, err)
	_, err = unsearchable.Table().ParseList(url.Values{"search": {"x"}})
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)

	accepting, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.AcceptParams("_", "view"))
	require.NoError(t, err)
	req, err := accepting.Table().ParseList(url.Values{"_": {"123"}, "view": {"grid"}})
	require.NoError(t, err, "accepted parameters are the endpoint's")
	assert.Nil(t, req.Filter())
}

// A misspelt flat filter cannot widen a list through any entry point; list
// parameters and the names an endpoint accepts still pass.
func TestEveryEntryPoint_RefusesAMisspeltFilter(t *testing.T) {
	r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.AcceptParams("view"))
	require.NoError(t, err)
	entryPoints := map[string]func(url.Values) error{
		"Table.ParseList": func(q url.Values) error { _, err := r.Table().ParseList(q); return err },
		"Table.ParseRequestFilter": func(q url.Values) error {
			_, err := r.Table().ParseRequestFilter(q, filter.QueryParamAccept("view"))
			return err
		},
		"filter.QueryParamParser": func(q url.Values) error {
			qp, err := filter.NewQueryParamParser(r.Table().FilterSchema(), filter.QueryParamAccept("view"))
			if err != nil {
				return err
			}
			_, err = qp.Parse(q)
			return err
		},
	}
	for name, parseQuery := range entryPoints {
		t.Run(name, func(t *testing.T) {
			var pe *quarryerr.Error
			require.ErrorAs(t, parseQuery(url.Values{"nam": {"x"}}), &pe)
			assert.Equal(t, quarryerr.CodeUnknownField.String(), pe.Code)
			assert.NoError(t, parseQuery(url.Values{"name": {"x"}, "sort": {"-rank"}, "page_size": {"5"}, "view": {"grid"}}))
		})
	}
}

func TestPlanList_UsesTheDeclaredKeyOnRequestViews(t *testing.T) {
	type entry struct {
		Code string         `json:"code" db:"code"`
		Data map[string]any `json:"data" db:"data" quarry:"filter"`
	}
	r := quarry.MustNew[entry](fixture.OnSQLite, "entries", quarry.PrimaryKey("code"))
	view, err := r.WithPaths(filter.PathDecl{Path: "data.rank", Type: core.FieldTypeInt, Sort: true})
	require.NoError(t, err)
	for _, resource := range []*quarry.Resource[entry]{r, view} {
		plan, buildErr := quarryplan.List(resource.Table(), nil, quarry.Scope{})
		require.NoError(t, buildErr)
		require.Len(t, plan.Keyset.Keys, 1)
		assert.Equal(t, "code", plan.Keyset.Keys[0].Name)
		assert.Contains(t, plan.Page.SQL, `ORDER BY "entries"."code" COLLATE BINARY ASC`)
	}
	req, err := view.Table().ParseList(url.Values{filter.ParamSort: {"data.rank"}})
	require.NoError(t, err)
	plan, err := quarryplan.List(view.Table(), req, quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, plan.Keyset.Keys, 2)
	assert.Equal(t, "data.rank", plan.Keyset.Keys[0].Name)
	assert.Equal(t, "code", plan.Keyset.Keys[1].Name)
}

func TestResource_ParseFilter(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	result, err := tp.Table().ParseFilter(`{"status":"active"}`)
	if err != nil {
		t.Fatal(err)
	}
	conditionCount := result.ConditionCount()
	if conditionCount != 1 {
		t.Errorf("expected 1 condition, got %d", result.ConditionCount())
	}
}

func TestResource_ParseFilter_InvalidEnum(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	_, err := tp.Table().ParseFilter(`{"status":"invalid"}`)
	if err == nil {
		t.Fatal("expected error for invalid enum")
	}
}

func TestResource_ParseFilterMap(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	result, err := tp.Table().ParseFilterMap(map[string]any{"status": "active"})
	if err != nil {
		t.Fatal(err)
	}
	conditionCount := result.ConditionCount()
	if conditionCount != 1 {
		t.Errorf("expected 1 condition, got %d", result.ConditionCount())
	}
}

func TestResource_ParseFilterMap_Empty(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	result, err := tp.Table().ParseFilterMap(nil)
	if err != nil {
		t.Fatal(err)
	}
	conditionCount := result.ConditionCount()
	if conditionCount != 0 {
		t.Errorf("expected empty parsed filter, got %d conditions", result.ConditionCount())
	}
}

func TestResource_ParseFilterMap_InvalidEnum(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	_, err := tp.Table().ParseFilterMap(map[string]any{"status": "invalid"})
	if err == nil {
		t.Fatal("expected error for invalid enum value")
	}
}

// TestResource_ParseFilterMap_EquivalentToParseFilter sanity-checks that
// the map and string paths produce structurally identical ParsedFilter
// values for the same input.
func TestResource_ParseFilterMap_EquivalentToParseFilter(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	fromString, err := tp.Table().ParseFilter(`{"status":"active"}`)
	if err != nil {
		t.Fatal(err)
	}
	fromMap, err := tp.Table().ParseFilterMap(map[string]any{"status": "active"})
	if err != nil {
		t.Fatal(err)
	}
	conditionCount := fromString.ConditionCount()
	count := fromMap.ConditionCount()
	if conditionCount != count {
		t.Errorf("condition count mismatch: string=%d map=%d",
			fromString.ConditionCount(), fromMap.ConditionCount())
	}
}

func TestPlanListQuery(t *testing.T) {
	tp := quarry.MustNew[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	lq, err := quarryplan.ListQuery(tp.Table())
	if err != nil {
		t.Fatal(err)
	}
	result, err := lq.Build(
		filtersql.ListFilter(`{"status":"active"}`),
		filtersql.ListLimit(10),
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Limit != 10 {
		t.Errorf("expected limit 10, got %d", result.Limit)
	}
}

// The builder is over the resource's schemas alone: what a scope adds to a
// list, its tenant, live rows and policy, is List's.
func TestPlanListQuery_CarriesNoScope(t *testing.T) {
	notes := quarrytest.Notes(t, fixture.OnPostgres)
	lq, err := quarryplan.ListQuery(notes.Table())
	require.NoError(t, err)
	unscoped, err := lq.Build(filtersql.ListFilter(`{"title":"x"}`))
	require.NoError(t, err)
	assert.NotContains(t, unscoped.Where, "tenant_id")
	assert.NotContains(t, unscoped.Where, "deleted_at")

	req, err := notes.Table().ParseList(url.Values{filter.ParamFilter: {`{"title":"x"}`}})
	require.NoError(t, err)
	scoped, err := quarryplan.List(notes.Table(), req, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	assert.Contains(t, scoped.Page.SQL, "tenant_id")
	assert.Contains(t, scoped.Page.SQL, `"deleted_at" IS NULL`)
}

// TestSearchParamDefault verifies a generated search schema advertises the
// default query parameter.
func TestSearchParamDefault(t *testing.T) {
	type Widget struct {
		ID   string `json:"id"`
		Name string `json:"name" quarry:"filter,search" filter_ops:"eq"`
	}
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, quarry.MustNew[Widget](fixture.OnSQLite, "widgets")))
	resp := reg.SchemaFor("widgets")
	if resp == nil || resp.Search == nil {
		t.Fatal("expected search schema")
	}
	// The advertised parameter is the one list handlers read.
	if resp.Search.Param != filter.ParamSearch {
		t.Errorf("default search param = %q, want %q", resp.Search.Param, filter.ParamSearch)
	}
}

// TestSearchParamCustom verifies WithSearchParam threads through the
// generator onto SearchSchema.Param.
func TestSearchParamCustom(t *testing.T) {
	type Doc struct {
		Body string `json:"body" quarry:"search"`
	}
	gen := core.NewSchemaGenerator(core.WithSearchParam("query"))
	ss, err := filter.GenerateSearchSchema[Doc](gen)
	if err != nil {
		t.Fatalf("GenerateSearchSchema: %v", err)
	}
	if ss == nil {
		t.Fatal("expected search schema")
	}
	if ss.Param != "query" {
		t.Errorf("Param = %q, want query", ss.Param)
	}
}

// listResources are the resources the list corpus names: widgets (tenant,
// soft delete, search, a relation; page size 2, at most 3), bare (no soft
// delete), unsearchable and accepting (reads `view` and `_` itself).
func listResources(t *testing.T) map[string]*quarry.Table {
	t.Helper()
	type unsearchable struct {
		ID   string `db:"id"   quarry:"filter,sort"`
		Name string `db:"name" quarry:"filter"`
	}
	bare, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", fixture.AtOneInstant())
	require.NoError(t, err)
	plain, err := quarry.New[unsearchable](fixture.OnSQLite, "plains", fixture.AtOneInstant())
	require.NoError(t, err)
	accepting, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.AcceptParams("_", "view"), fixture.AtOneInstant())
	require.NoError(t, err)
	points := map[string]*quarry.Table{"widgets": fixture.Widgets(t).Table(), "bare": bare.Table(), "unsearchable": plain.Table(), "accepting": accepting.Table()}
	return points
}

// listCorpusCase is one list request of the corpus: its query string, its
// ListInput and the code both are refused with, if any.
type listCorpusCase struct {
	name     string
	resource string
	query    string
	input    quarry.ListInput
	code     string
}

// listCorpus is the list corpus: each request as a query string and as the
// same ListInput. Both entry points must return equal requests, or equal
// errors with the code named.
func listCorpus() []listCorpusCase {
	cases := []listCorpusCase{
		{name: "no parameters", resource: "widgets"},
		{
			name: "every list parameter", resource: "widgets",
			query: `filter={"rank":1}&name=beta&sort=-rank&cursor=abc&page_size=9&include_total=exact` +
				`&include_deleted=1&search=b&facets=name,name&include=tags&fields=id,name,id`,
			input: quarry.ListInput{
				Filter: `{"rank":1}`, FieldFilters: map[string][]string{"name": {"beta"}}, Sort: "-rank", Cursor: "abc",
				PageSize: 9, IncludeTotal: filter.TotalExact, IncludeDeleted: true, Search: "b",
				Facets: []string{"name", "name"}, Include: []string{"tags"}, Fields: []string{"id", "name", "id"},
			},
		},
		{
			name: "operator suffixes and repeated equality", resource: "widgets",
			query: "rank_gte=2&name=alpha&name=beta",
			input: quarry.ListInput{FieldFilters: map[string][]string{"rank_gte": {"2"}, "name": {"alpha", "beta"}}},
		},
		{
			name: "pattern operator", resource: "widgets",
			query: "name_ilike=%25a%25", input: quarry.ListInput{FieldFilters: map[string][]string{"name_ilike": {"%a%"}}},
		},
		{
			name: "relation membership", resource: "widgets",
			query: "tags_in=red,blue", input: quarry.ListInput{FieldFilters: map[string][]string{"tags_in": {"red,blue"}}},
		},
		{
			name: "cost limit", resource: "widgets", code: quarryerr.CodeQueryTooExpensive.String(),
			query: "rank_gte=2&name=alpha&name=beta&tags_in=red,blue&name_ilike=%25a%25",
			input: quarry.ListInput{FieldFilters: map[string][]string{
				"rank_gte": {"2"}, "name": {"alpha", "beta"}, "tags_in": {"red,blue"}, "name_ilike": {"%a%"},
			}},
		},
		{
			name: "names trimmed, empties and repeats dropped", resource: "widgets",
			query: "facets=%20name%20,,&fields=,%20id&include=tags,%20tags&search=%20b%20",
			input: quarry.ListInput{
				Facets: []string{" name ", "", ""}, Fields: []string{"", " id"},
				Include: []string{"tags", " tags"}, Search: " b ",
			},
		},
		{name: "page size within the maximum", resource: "widgets", query: "page_size=2", input: quarry.ListInput{PageSize: 2}},
		{
			name: "accepted parameters are the endpoint's", resource: "accepting",
			query: "view=grid&_=123&name=beta",
			input: quarry.ListInput{FieldFilters: map[string][]string{"name": {"beta"}}},
		},
		{
			name: "misspelt field filter", resource: "widgets", code: quarryerr.CodeUnknownField.String(),
			query: "nmae=beta", input: quarry.ListInput{FieldFilters: map[string][]string{"nmae": {"beta"}}},
		},
		{
			name: "unknown facet", resource: "widgets", code: quarryerr.CodeUnknownField.String(),
			query: "facets=colour", input: quarry.ListInput{Facets: []string{"colour"}},
		},
		{
			name: "field that is not facetable", resource: "widgets", code: quarryerr.CodeUnknownField.String(),
			query: "facets=rank", input: quarry.ListInput{Facets: []string{"rank"}},
		},
		{
			name: "unknown response field", resource: "widgets", code: quarryerr.CodeUnknownField.String(),
			query: "fields=id,nmae", input: quarry.ListInput{Fields: []string{"id", "nmae"}},
		},
		{
			name: "unknown include", resource: "widgets", code: quarryerr.CodeUnknownField.String(),
			query: "include=colour", input: quarry.ListInput{Include: []string{"colour"}},
		},
		{
			name: "include that is not a relation", resource: "widgets", code: quarryerr.CodeInvalidRelation.String(),
			query: "include=name", input: quarry.ListInput{Include: []string{"name"}},
		},
		{
			name: "unknown sort", resource: "widgets", code: quarryerr.CodeSortFieldNotAllowed.String(),
			query: "sort=colour", input: quarry.ListInput{Sort: "colour"},
		},
		{
			name: "deleted rows of a table without", resource: "bare", code: quarryerr.CodeInvalidListParam.String(),
			query: "include_deleted=true", input: quarry.ListInput{IncludeDeleted: true},
		},
		{
			name: "search without search fields", resource: "unsearchable", code: quarryerr.CodeInvalidListParam.String(),
			query: "search=x", input: quarry.ListInput{Search: "x"},
		},
		{
			name: "malformed filter document", resource: "widgets", code: quarryerr.CodeInvalidJSON.String(),
			query: "filter=%7B", input: quarry.ListInput{Filter: "{"},
		},
		{
			name: "malformed null operand", resource: "widgets", code: quarryerr.CodeValueTypeMismatch.String(),
			query: "name_null=maybe", input: quarry.ListInput{FieldFilters: map[string][]string{"name_null": {"maybe"}}},
		},
		{
			name: "first error in parameter order", resource: "bare", code: quarryerr.CodeInvalidListParam.String(),
			query: "include_deleted=true&nmae=beta&sort=colour",
			input: quarry.ListInput{IncludeDeleted: true, FieldFilters: map[string][]string{"nmae": {"beta"}}, Sort: "colour"},
		},
	}
	return cases
}

func TestListCorpus_BothEntryPointsAgree(t *testing.T) {
	resources := listResources(t)
	for _, tc := range listCorpus() {
		t.Run(tc.name, func(t *testing.T) {
			r := resources[tc.resource]
			q, err := url.ParseQuery(tc.query)
			require.NoError(t, err)
			fromQuery, queryErr := r.ParseList(q)
			fromInput, inputErr := r.ParseListInput(tc.input)

			assert.Equal(t, queryErr, inputErr, "equal errors")
			assert.Equal(t, fromQuery, fromInput, "equal requests")
			if tc.code == "" {
				require.NoError(t, queryErr)
				return
			}
			var pe *quarryerr.Error
			require.ErrorAs(t, queryErr, &pe)
			assert.Equal(t, tc.code, pe.Code)
		})
	}
}

func TestListCorpus_ReadsEveryParameter(t *testing.T) {
	req, err := fixture.Widgets(t).Table().ParseListInput(listCorpus()[1].input)
	require.NoError(t, err)
	assert.Equal(t, 2, req.Filter().ConditionCount(), "the JSON and field filters are one filter")
	assert.Equal(t, "rank", req.Sort().Fields[0].Name)
	assert.Equal(t, "abc", req.Cursor())
	assert.Equal(t, 3, req.PageSize(), "clamped to the maximum")
	assert.Equal(t, filter.TotalExact, req.Total())
	assert.True(t, req.IncludeDeleted())
	assert.Equal(t, "b", req.Search())
	assert.Equal(t, []string{"name"}, req.Facets())
	assert.Equal(t, []string{"tags"}, req.Include())
	assert.Equal(t, []string{"id", "name"}, req.Fields())
}

// A query string spells some requests a ListInput cannot, and the reverse;
// each entry point refuses its own malformed spelling.
func TestParseList_RefusesMalformedText(t *testing.T) {
	r := fixture.Widgets(t)
	for _, query := range []string{"page_size=ten", "page_size=0", "page_size=-1", "include_total=yes", "include_total=true", "include_total=1", "include_deleted=2"} {
		t.Run(query, func(t *testing.T) {
			q, err := url.ParseQuery(query)
			require.NoError(t, err)
			_, err = r.Table().ParseList(q)
			var pe *quarryerr.Error
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
		})
	}
}

// include_total names a total, exact or estimated, in a query string and
// a body alike; a boolean, the parameter's old spelling, is refused, as is
// any other name.
func TestParseList_ReadsTheTotalItNames(t *testing.T) {
	r := fixture.Widgets(t)
	for _, tt := range []struct {
		name, query, body string
		want              filter.Total
		wantErr           string
	}{
		{name: "none", query: ``, body: `{}`, want: filter.TotalNone},
		{name: "exact", query: `include_total=exact`, body: `{"include_total":"exact"}`, want: filter.TotalExact},
		{name: "estimated", query: `include_total=estimated`, body: `{"include_total":"estimated"}`, want: filter.TotalEstimated},
		{name: "a boolean", query: `include_total=true`, body: `{"include_total":true}`, wantErr: "include_total must be"},
		{name: "another name", query: `include_total=planned`, body: `{"include_total":"planned"}`, wantErr: `include_total must be exact or estimated, got "planned"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q, err := url.ParseQuery(tt.query)
			require.NoError(t, err)
			fromQuery, queryErr := r.Table().ParseList(q)
			fromBody, bodyErr := r.Table().ParseListBody(strings.NewReader(tt.body))
			if tt.wantErr != "" {
				for _, err := range []error{queryErr, bodyErr} {
					var pe *quarryerr.Error
					require.ErrorAs(t, err, &pe)
					assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
					assert.Equal(t, filter.ParamIncludeTotal, pe.Details["parameter"])
					require.ErrorContains(t, err, tt.wantErr)
				}
				return
			}
			require.NoError(t, queryErr)
			require.NoError(t, bodyErr)
			assert.Equal(t, tt.want, fromQuery.Total())
			assert.Equal(t, tt.want, fromBody.Total())
		})
	}
}

// A resource that answers estimated totals alone refuses include_total=exact
// from a query string, a body and a ListInput alike, E2067 on
// include_total, and reads an estimated total or none as any resource
// does.
func TestParseList_RefusesATotalTheResourceDoesNotAnswer(t *testing.T) {
	r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.EstimatedTotalsOnly())
	require.NoError(t, err)
	parsers := map[string]func(total string) (*quarry.ListRequest, error){
		"query": func(total string) (*quarry.ListRequest, error) {
			q := url.Values{}
			if total != "" {
				q.Set(filter.ParamIncludeTotal, total)
			}
			req, err := r.Table().ParseList(q)
			return req, err
		},
		"body": func(total string) (*quarry.ListRequest, error) {
			body := `{}`
			if total != "" {
				body = `{"include_total":"` + total + `"}`
			}
			req, err := r.Table().ParseListBody(strings.NewReader(body))
			return req, err
		},
		"input": func(total string) (*quarry.ListRequest, error) {
			req, err := r.Table().ParseListInput(quarry.ListInput{IncludeTotal: filter.Total(total)})
			return req, err
		},
	}
	for name, parse := range parsers {
		t.Run(name, func(t *testing.T) {
			_, err := parse(string(filter.TotalExact))
			var pe *quarryerr.Error
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
			assert.Equal(t, filter.ParamIncludeTotal, pe.Details[quarryerr.DetailParameter])
			require.ErrorContains(t, err, `widgets answers estimated totals alone: include_total must be estimated, got "exact"`)

			for _, total := range []filter.Total{filter.TotalEstimated, filter.TotalNone} {
				req, err := parse(string(total))
				require.NoError(t, err)
				assert.Equal(t, total, req.Total())
			}
		})
	}
}

// The schema document's list section names the totals a request may ask
// for and the most rows a total's count reads, as the resource's options
// set them.
func TestSchemaDocument_StatesTheTotalsAListAnswers(t *testing.T) {
	both := []client.Total{client.TotalExact, client.TotalEstimated}
	estimated := []client.Total{client.TotalEstimated}
	for _, tt := range []struct {
		name   string
		opts   []quarry.Option
		totals []client.Total
		upTo   int64
	}{
		{name: "every total", totals: both, upTo: quarry.DefaultTotalsUpTo},
		{name: "every total, counted whole", opts: []quarry.Option{quarry.TotalsUnbounded()}, totals: both},
		{name: "estimated alone", opts: []quarry.Option{quarry.EstimatedTotalsOnly()}, totals: estimated, upTo: quarry.DefaultTotalsUpTo},
		{name: "counted up to a bound", opts: []quarry.Option{quarry.TotalsUpTo(500)}, totals: both, upTo: 500},
		{name: "estimated alone, counted up to a bound", opts: []quarry.Option{quarry.EstimatedTotalsOnly(), quarry.TotalsUpTo(500)}, totals: estimated, upTo: 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]quarry.Option{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at")}, tt.opts...)
			r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", opts...)
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, r))
			list := reg.SchemaFor("widgets").List
			require.NotNil(t, list)
			assert.Equal(t, tt.totals, list.Totals)
			assert.Equal(t, tt.upTo, list.TotalsUpTo)
		})
	}
}

// The schema document's list section states the most matched rows the
// resource's facets and groups aggregate, and leaves it out of a resource
// that has neither.
func TestSchemaDocument_StatesTheRowsAListAggregates(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts []quarry.Option
		want int64
	}{
		{name: "the default", want: quarry.DefaultMaxAggregatedRows},
		{name: "declared", opts: []quarry.Option{quarry.MaxAggregatedRows(500)}, want: 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]quarry.Option{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at")}, tt.opts...)
			r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", opts...)
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, r))
			assert.Equal(t, tt.want, reg.SchemaFor("widgets").List.MaxAggregatedRows)
		})
	}

	type plain struct {
		ID string `json:"id" db:"id" quarry:"sort"`
	}
	r, err := quarry.New[plain](fixture.OnSQLite, "plains", quarry.PrimaryKey("id"), quarry.UnverifiedKey(), quarry.Global(), quarry.MaxAggregatedRows(500))
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, r))
	assert.Zero(t, reg.SchemaFor("plains").List.MaxAggregatedRows)
}

func TestParseListInput_RefusesANegativePageSize(t *testing.T) {
	_, err := fixture.Widgets(t).Table().ParseListInput(quarry.ListInput{PageSize: -1})
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
	assert.Equal(t, filter.ParamPageSize, pe.Details["parameter"])
}

// FieldFilters holds field filters only: a list parameter's name there names
// a field, or nothing.
func TestParseListInput_FieldFiltersAreNeverListParameters(t *testing.T) {
	_, err := fixture.Widgets(t).Table().ParseListInput(quarry.ListInput{FieldFilters: map[string][]string{filter.ParamSort: {"-rank"}}})
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, quarryerr.CodeUnknownField.String(), pe.Code, "widgets has no field named sort")

	type view struct {
		ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
		Sort string `json:"sort" db:"sort" quarry:"filter"`
	}
	views, err := quarry.New[view](fixture.OnSQLite, "views")
	require.NoError(t, err)
	req, err := views.Table().ParseListInput(quarry.ListInput{FieldFilters: map[string][]string{"sort": {"name"}}})
	require.NoError(t, err)
	require.NotNil(t, req.Filter())
	assert.Equal(t, 1, req.Filter().ConditionCount(), "a field named sort is filtered on")
	assert.Nil(t, req.Sort())
}

// In a query string a list parameter's name is the list parameter, on a
// resource with a filterable field of that name too: the field's equality
// travels in the JSON filter or as its set of one, and its suffix forms
// reach it as any field's do.
func TestParseList_AListParametersNameIsNeverAFlatFilter(t *testing.T) {
	type view struct {
		ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
		Sort string `json:"sort" db:"sort" quarry:"filter"`
	}
	views, err := quarry.New[view](fixture.OnSQLite, "views")
	require.NoError(t, err)

	req, err := views.Table().ParseList(url.Values{filter.ParamSort: {"id"}})
	require.NoError(t, err)
	assert.Nil(t, req.Filter(), "sort=id sorts, and filters no field named sort")
	assert.NotNil(t, req.Sort())

	for _, q := range []url.Values{
		{filter.ParamFilter: {`{"sort":"id"}`}},
		{"sort_in": {"id"}},
		{"sort_ne": {"id"}},
	} {
		t.Run(q.Encode(), func(t *testing.T) {
			req, err := views.Table().ParseList(q)
			require.NoError(t, err)
			require.NotNil(t, req.Filter())
			assert.Equal(t, 1, req.Filter().ConditionCount())
			assert.Nil(t, req.Sort())
		})
	}
}

// A field mask names the fields a response carries: a read column's, a
// computed column's, or one with no column, which the service fills. A
// typo, a hidden field, or a field whose column the resource does not read
// is refused alike in a query string, an input and a body, the field named.
func TestParseListInput_FieldMask(t *testing.T) {
	type account struct {
		ID     string   `json:"id"     db:"id"     quarry:"filter,sort"`
		Email  string   `json:"email"  db:"email"  quarry:"filter"`
		Label  string   `json:"label"  db:"label"`
		Hash   string   `json:"hash"   db:"hash"`
		Notes  string   `json:"notes"  db:"notes"  quarry:"search"`
		Secret string   `json:"-"      db:"secret"`
		Avatar string   `json:"avatar" db:"-"`
		Roles  []string `json:"roles"  db:"-"      quarry:"filter" relation:"account_roles,account_id,role_id"`
	}
	accounts, err := quarry.New[account](fixture.OnSQLite, "accounts",
		quarry.ReadColumns("id", "email", "label", "secret"), quarry.QueryOnlyColumns("notes"),
		quarry.ReadExpr("label", quarry.SQL("upper(accounts.email)")))
	require.NoError(t, err)

	mask := []string{"roles", "id", "avatar", "label", "email"}
	req, err := accounts.Table().ParseListInput(quarry.ListInput{Fields: mask})
	require.NoError(t, err)
	assert.Equal(t, mask, req.Fields(), "valid names round-trip in order")
	assert.Equal(t, mask, req.FieldMembers(), "under the json tag a field is its member")

	for _, name := range []string{"nmae", "hash", "notes", "secret", "Secret"} {
		t.Run(name, func(t *testing.T) {
			fromQuery, err := accounts.Table().ParseList(url.Values{filter.ParamFields: {"id," + name}})
			assert.Nil(t, fromQuery)
			var pe *quarryerr.Error
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, quarryerr.CodeUnknownField.String(), pe.Code)
			assert.Equal(t, map[string]any{"field": name}, pe.Details)
			assert.Equal(t, "response field '"+name+"' does not exist", pe.Message,
				"a withheld field reads as no field at all")

			_, inputErr := accounts.Table().ParseListInput(quarry.ListInput{Fields: []string{"id", name}})
			assert.Equal(t, err, inputErr)
			_, bodyErr := accounts.Table().ParseListBody(strings.NewReader(`{"fields":["id","` + name + `"]}`))
			assert.Equal(t, err, bodyErr)
		})
	}
}

// fields=* asks for every field of the response. The request reads as one
// without a mask, and says it asked, so a server whose answer would leave a
// field out can refuse it.
func TestParseList_EveryField(t *testing.T) {
	type account struct {
		ID    string `json:"id"    db:"id"    quarry:"filter,sort"`
		Email string `json:"email" db:"email"`
	}
	accounts, err := quarry.New[account](fixture.OnSQLite, "accounts")
	require.NoError(t, err)
	table := accounts.Table()

	fromQuery, err := table.ParseList(url.Values{filter.ParamFields: {"*"}})
	require.NoError(t, err)
	fromInput, err := table.ParseListInput(quarry.ListInput{Fields: []string{" * ", "", "*"}})
	require.NoError(t, err)
	fromBody, err := table.ParseListBody(strings.NewReader(`{"fields":["*"]}`))
	require.NoError(t, err)
	for _, req := range []*quarry.ListRequest{fromQuery, fromInput, fromBody} {
		assert.True(t, req.EveryField())
		assert.Empty(t, req.Fields(), "no mask narrows the items")
		assert.Empty(t, req.FieldMembers())
	}
	got, err := table.ParseGet(url.Values{filter.ParamFields: {"*"}})
	require.NoError(t, err)
	assert.True(t, got.EveryField())
	assert.Empty(t, got.Fields())

	for _, fields := range []string{"", "id", "id,email"} {
		req, err := table.ParseList(url.Values{filter.ParamFields: {fields}})
		require.NoError(t, err)
		assert.False(t, req.EveryField(), "fields=%s", fields)
	}

	for _, fields := range []string{"*,id", "id,*"} {
		_, err = table.ParseList(url.Values{filter.ParamFields: {fields}})
		var refused *quarryerr.Error
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, quarryerr.CodeInvalidListParam.String(), refused.Code)
		assert.Equal(t, "* names every field, and stands alone in fields", refused.Message)
	}
	_, err = table.ParseList(url.Values{filter.ParamFields: {"*,nmae"}})
	require.ErrorIs(t, err, quarryerr.CodeUnknownField, "a name beside it is checked as any other")
}

// Under another field-name tag a mask still names fields by it, and its
// members are the names encoding/json writes the same fields under: a
// renamed field, one json names by its Go name, a promoted field, and none
// for a field json leaves out.
func TestParseListInput_FieldMembersFollowTheJSONEncoding(t *testing.T) {
	type audit struct {
		CreatedBy string `bson:"created_by" json:"createdBy" db:"created_by"`
	}
	type record struct {
		audit
		ID    string `bson:"_id"   json:"id"  db:"id"    quarry:"filter,sort"`
		Title string `bson:"title"            db:"title"`
		Score int    `bson:"score" json:"-"  db:"score"`
	}
	records, err := quarry.New[record](fixture.OnSQLite, "records", quarry.ParserOptions(core.WithGeneratorOptions(core.WithFieldNameTag("bson"))))
	require.NoError(t, err)

	tests := []struct {
		name    string
		fields  []string
		members []string
	}{
		{"renamed and Go-named", []string{"title", "_id"}, []string{"Title", "id"}},
		{"promoted", []string{"created_by"}, []string{"createdBy"}},
		{"a field json leaves out", []string{"score", "_id"}, []string{"id"}},
		{"only fields json leaves out", []string{"score"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := records.Table().ParseListInput(quarry.ListInput{Fields: tt.fields})
			require.NoError(t, err)
			assert.Equal(t, tt.fields, req.Fields())
			assert.Equal(t, tt.members, req.FieldMembers())
		})
	}
	_, err = records.Table().ParseListInput(quarry.ListInput{Fields: []string{"id"}})
	require.Error(t, err, "a mask names fields under the field-name tag, not their members")
}

func TestParseListInput_LeavesItsInputAlone(t *testing.T) {
	in := quarry.ListInput{
		FieldFilters: map[string][]string{"name": {"beta"}},
		Facets:       []string{" name ", "name"}, Include: []string{"tags", "tags"}, Fields: []string{"id", "id"},
	}
	want := quarry.ListInput{
		FieldFilters: map[string][]string{"name": {"beta"}},
		Facets:       []string{" name ", "name"}, Include: []string{"tags", "tags"}, Fields: []string{"id", "id"},
	}
	_, err := fixture.Widgets(t).Table().ParseListInput(in)
	require.NoError(t, err)
	assert.Equal(t, want, in)
}

// A list parameter given twice is E2067 naming it, from ParseList and
// ParseRequestFilter alike: q.Get would read the first and drop the rest.
// It is the query string's twin of a list body naming a member twice, which
// is E2086. A flat field parameter keeps its repeats, as a set.
func TestParseList_AListParameterIsGivenOnce(t *testing.T) {
	res := fixture.Widgets(t)
	twice := map[string][]string{
		filter.ParamFilter:         {`{"name":"a"}`, `{"name":"b"}`},
		filter.ParamSort:           {"name", "-name"},
		filter.ParamCursor:         {"c1", "c2"},
		filter.ParamPageSize:       {"2", "3"},
		filter.ParamIncludeTotal:   {"exact", "estimated"},
		filter.ParamIncludeDeleted: {"false", "true"},
		filter.ParamSearch:         {"a", "b"},
		filter.ParamFacets:         {"name", "name"},
		filter.ParamFields:         {"name", "rank"},
		filter.ParamInclude:        {"tags", "tags"},
	}
	for name, values := range twice {
		require.True(t, filter.IsListParam(name), name)
		t.Run(name, func(t *testing.T) {
			q := url.Values{name: values}
			_, err := res.Table().ParseList(q)
			assertListParam(t, err, name)
			_, err = res.Table().ParseRequestFilter(q)
			assertListParam(t, err, name)
		})
	}

	req, err := res.Table().ParseList(url.Values{"name": {"a", "b"}})
	require.NoError(t, err)
	plan, err := quarryplan.List(res.Table(), req, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	assert.Contains(t, plan.Page.SQL, `"widgets"."name" IN (SELECT +value AS v FROM json_each(?1))`, "a repeated field filter is a set")
}

func assertListParam(t *testing.T, err error, name string) {
	t.Helper()
	assertListParamNamed(t, err, name)
	assert.ErrorContains(t, err, "given 2 times")
}

// assertListParamNamed asserts err is E2067 naming parameter name.
func assertListParamNamed(t *testing.T, err error, name string) {
	t.Helper()
	require.ErrorIs(t, err, quarryerr.CodeInvalidListParam, name)
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok)
	assert.Equal(t, name, pe.Details[quarryerr.DetailParameter])
}

type searchedPump struct {
	ID       string         `json:"id"       db:"id"       quarry:"filter,sort"`
	Name     string         `json:"name"     db:"name"     quarry:"filter,sort,search" filter_ops:"eq,like"`
	Category string         `json:"category" db:"category" quarry:"filter,facet" facet:"terms:5"`
	Labels   map[string]any `json:"labels"   db:"labels"   quarry:"filter"`
}

type searchedPart struct {
	ID     string `json:"id"      db:"id"      quarry:"filter"`
	PumpID string `json:"pump_id" db:"pump_id" quarry:"filter"`
}

// searchedPumpDefinition declares pumps advertising search as param, the
// default when param is empty.
func searchedPumpDefinition(param string, opts ...quarry.ResourceOption) (*quarry.Definition[searchedPump], error) {
	if param != "" {
		opts = append(opts, quarry.ParserOptions(core.WithGeneratorOptions(core.WithSearchParam(param))))
	}
	pumps, err := quarry.Define[searchedPump]("pumps", opts...)
	return pumps, err
}

// searchedPumps is the pumps resource on p advertising search as param,
// the default when param is empty.
func searchedPumps(t *testing.T, p *quarry.Provider, param string, opts ...quarry.ResourceOption) (*quarry.Resource[searchedPump], error) {
	t.Helper()
	def, err := searchedPumpDefinition(param, opts...)
	if err != nil {
		return nil, err
	}
	pumps, err := def.Bind(p, fixture.AtOneInstant())
	return pumps, err
}

// The schema document states where a client puts the search, and the same
// resource reads it there: discovery, GET parsing and SQL agree for the
// default name and a custom one, a body reads the same request from its
// member, and "search" stays an alias of a custom name.
func TestSearchParam_DiscoveryParsingAndSQLAgree(t *testing.T) {
	for _, tt := range []struct {
		name, configured, param string
	}{
		{"default", "", filter.ParamSearch},
		{"custom", "q", "q"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := searchedPumps(t, fixture.OnSQLite, tt.configured)
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, res))
			doc := reg.SchemaFor("pumps")
			require.NotNil(t, doc)
			require.NotNil(t, doc.Search)
			assert.Equal(t, tt.param, doc.Search.Param)
			assert.Equal(t, filter.ParamSearch, doc.Search.Member, "a body's member does not follow the query parameter")

			get, err := res.Table().ParseList(url.Values{doc.Search.Param: {"pump"}, filter.ParamSort: {"name"}})
			require.NoError(t, err)
			assert.Equal(t, "pump", get.Search())
			for _, on := range []struct {
				provider *quarry.Provider
				arg      string
			}{{fixture.OnSQLite, "pump"}, {fixture.OnPostgres, "%pump%"}} {
				built, err := searchedPumps(t, on.provider, tt.configured)
				require.NoError(t, err)
				req, err := built.Table().ParseList(url.Values{doc.Search.Param: {"pump"}, filter.ParamSort: {"name"}})
				require.NoError(t, err)
				plan, err := quarryplan.List(built.Table(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Contains(t, plan.Page.Args, on.arg, "%s searches the advertised parameter's value", on.provider.Name())
			}

			post, err := res.Table().ParseListBody(strings.NewReader(`{"` + doc.Search.Member + `":"pump","sort":"name"}`))
			require.NoError(t, err)
			assert.Equal(t, get, post, "the body member is the same request")

			alias, err := res.Table().ParseList(url.Values{filter.ParamSearch: {"pump"}, filter.ParamSort: {"name"}})
			require.NoError(t, err)
			assert.Equal(t, get, alias, "search is read whatever the schema advertises")

			facets, err := res.Table().ParseFacets(url.Values{filter.ParamFacets: {"category"}, doc.Search.Param: {"pump"}})
			require.NoError(t, err)
			assert.Equal(t, "pump", facets.Search())

			_, err = res.Table().ParseRequestFilter(url.Values{doc.Search.Param: {"pump"}, "category": {"tools"}})
			require.NoError(t, err, "the search parameter is no field filter")
		})
	}
}

// One request gives the search once, under either name.
func TestSearchParam_GivenOnce(t *testing.T) {
	res, err := searchedPumps(t, fixture.OnSQLite, "q")
	require.NoError(t, err)
	for _, tt := range []struct {
		name  string
		q     url.Values
		param string
	}{
		{"under both names", url.Values{"q": {"a"}, filter.ParamSearch: {"b"}}, "q"},
		{"both names, one empty", url.Values{"q": {"a"}, filter.ParamSearch: {""}}, "q"},
		{"the advertised name twice", url.Values{"q": {"a", "b"}}, "q"},
		{"search twice", url.Values{filter.ParamSearch: {"a", "b"}}, filter.ParamSearch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := res.Table().ParseList(tt.q)
			pe := requireCodedError(t, err, quarryerr.CodeInvalidListParam.String())
			assert.Equal(t, tt.param, pe.Details[quarryerr.DetailParameter])
		})
	}

	_, err = res.Table().ParseRequestFilter(url.Values{"q": {"a", "b"}})
	pe := requireCodedError(t, err, quarryerr.CodeInvalidListParam.String())
	assert.Equal(t, "q", pe.Details[quarryerr.DetailParameter], "the search parameter is a list parameter")

	_, err = res.Table().ParseListRequest(url.Values{"q": {"a"}}, "application/json", strings.NewReader(`{}`))
	pe = requireCodedError(t, err, quarryerr.CodeInvalidListParam.String())
	assert.Equal(t, "q", pe.Details[quarryerr.DetailParameter])
	assert.Contains(t, pe.Message, `"search"`, "the refusal names the body member")

	_, err = res.Table().ParseListBody(strings.NewReader(`{"q":"pump"}`))
	pe = requireCodedError(t, err, quarryerr.CodeInvalidListParam.String())
	assert.Equal(t, "q", pe.Details[quarryerr.DetailParameter], "a body has no member q")
}

// A search parameter a list request already gives another meaning is
// refused where the resource is built, naming both.
func TestSearchParam_CollisionsAreRefusedAtConstruction(t *testing.T) {
	for _, tt := range []struct {
		name, param string
		opts        []quarry.ResourceOption
		want        string
	}{
		{"a list parameter", "sort", nil, `search parameter "sort" is the list parameter sort`},
		{"a field", "name", nil, `search parameter "name" is a flat filter on field "name"`},
		{"a field's operator", "name_like", nil, `search parameter "name_like" is a flat filter on field "name"`},
		{"the key", "id", nil, `search parameter "id" is a flat filter on field "id"`},
		{"an accepted parameter", "q", []quarry.ResourceOption{quarry.AcceptParams("q")}, `search parameter "q" is a parameter the endpoint reads itself (AcceptParams "q")`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := searchedPumps(t, fixture.OnSQLite, tt.param, tt.opts...)
			require.ErrorContains(t, err, tt.want)
		})
	}

	pumps, err := searchedPumpDefinition("q")
	require.NoError(t, err)
	parts, err := quarry.Define[searchedPart]("pump_parts")
	require.NoError(t, err)
	_, err = quarry.NewModel(quarry.Related(pumps, "q", quarry.HasMany(parts, "pump_id")))
	require.ErrorContains(t, err, `quarry: pumps: relation "q": search parameter "q" is a flat filter on field "q"`)
	_, err = quarry.NewModel(quarry.Related(pumps, "parts", quarry.HasMany(parts, "pump_id")))
	require.NoError(t, err, "another name relates")

	dotted, err := searchedPumps(t, fixture.OnSQLite, "labels.env")
	require.NoError(t, err)
	_, err = dotted.WithPaths(filter.PathDecl{Path: "labels.env", Type: core.FieldTypeString})
	require.ErrorContains(t, err, `search parameter "labels.env" is a flat filter on field "labels.env"`)
}

// A parameter the endpoint reads itself that a list request already gives
// another meaning is refused where it would be: ParseList would skip a flat
// filter the schema document advertises and list every row, or read a list
// parameter the endpoint reads too.
func TestAcceptParams_CollisionsAreRefusedAtConstruction(t *testing.T) {
	for _, tt := range []struct {
		name, param, want string
	}{
		{"a list parameter", "sort", `accepted parameter "sort" (AcceptParams) is the list parameter sort`},
		{"a field", "category", `accepted parameter "category" (AcceptParams) is a flat filter on field "category"`},
		{"a field's operator", "name_like", `accepted parameter "name_like" (AcceptParams) is a flat filter on field "name"`},
		{"the key", "id", `accepted parameter "id" (AcceptParams) is a flat filter on field "id"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := searchedPumps(t, fixture.OnSQLite, "", quarry.AcceptParams(tt.param))
			require.ErrorContains(t, err, tt.want)
		})
	}

	pumps, err := searchedPumpDefinition("", quarry.AcceptParams("view"))
	require.NoError(t, err)
	parts, err := quarry.Define[searchedPart]("pump_parts")
	require.NoError(t, err)
	_, err = quarry.NewModel(quarry.Related(pumps, "view", quarry.HasMany(parts, "pump_id")))
	require.ErrorContains(t, err, `quarry: pumps: relation "view": accepted parameter "view" (AcceptParams) is a flat filter on field "view"`)
	_, err = quarry.NewModel(quarry.Related(pumps, "parts", quarry.HasMany(parts, "pump_id")))
	require.NoError(t, err, "another name relates")

	suffixed, err := searchedPumpDefinition("", quarry.AcceptParams("kits_in"))
	require.NoError(t, err)
	_, err = quarry.NewModel(quarry.Related(suffixed, "kits", quarry.HasMany(parts, "pump_id")))
	require.ErrorContains(t, err, `quarry: pumps: relation "kits": accepted parameter "kits_in" (AcceptParams) is a flat filter on field "kits"`)

	dotted, err := searchedPumps(t, fixture.OnSQLite, "", quarry.AcceptParams("labels.env"))
	require.NoError(t, err)
	_, err = dotted.WithPaths(filter.PathDecl{Path: "labels.env", Type: core.FieldTypeString})
	require.ErrorContains(t, err, `accepted parameter "labels.env" (AcceptParams) is a flat filter on field "labels.env"`)

	res, err := pumps.Bind(fixture.OnSQLite, fixture.AtOneInstant())
	require.NoError(t, err)
	req, err := res.Table().ParseList(url.Values{"view": {"grid"}, "category": {"pump"}})
	require.NoError(t, err)
	assert.NotNil(t, req.Filter(), "a field beside an accepted parameter still filters")
}

// A name one call accepts is held to the rule AcceptParams is: a list
// parameter, or a flat filter on a field, is refused rather than skipped,
// which would list every row the filter narrows.
func TestQueryParamAccept_CollisionsAreRefusedPerCall(t *testing.T) {
	res, err := searchedPumps(t, fixture.OnSQLite, "")
	require.NoError(t, err)
	q := url.Values{"category": {"pump"}, "name_like": {"P%"}, "id": {"p1"}}
	for _, tt := range []struct {
		name, param, want string
	}{
		{"a list parameter", "sort", `QueryParamAccept: "sort" is a list parameter`},
		{"a field", "category", `QueryParamAccept: "category" is a flat filter on field "category"`},
		{"a field's operator", "name_like", `QueryParamAccept: "name_like" is a flat filter on field "name"`},
		{"the key", "id", `QueryParamAccept: "id" is a flat filter on field "id"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := res.Table().ParseRequestFilter(q, filter.QueryParamAccept(tt.param))
			require.ErrorContains(t, err, tt.want)
		})
	}
	f, err := res.Table().ParseRequestFilter(url.Values{"category": {"pump"}, "view": {"grid"}}, filter.QueryParamAccept("view"))
	require.NoError(t, err)
	assert.NotNil(t, f.AST().Root, "a field beside an accepted parameter still filters")
}

func requireCodedError(t *testing.T, err error, code string) *quarryerr.Error {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "want a parse error, got %v", err)
	require.Equal(t, code, pe.Code, pe.Message)
	return pe
}

func TestParseFilterWithCostPreservesResolvedOptions(t *testing.T) {
	t.Run("decoder and clock", func(t *testing.T) {
		frozen := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
		total := 0
		parser, err := quarry.New[fixture.LimitsDevice](fixture.OnSQLite, "filter_budget_devices", quarry.ParserOptions(
			core.WithMaxCost(1),
			core.WithJSONDecoder(fixture.CountingDecoder{Decodes: &total}),
		), quarry.WithClock(func() time.Time { return frozen }))
		require.NoError(t, err)
		declared := total
		parsed, err := parser.Table().ParseFilterWithCost(`{"created_at":{"$gt":"now-7d"}}`, 10)
		require.NoError(t, err)
		require.Greater(t, total, declared)
		require.Equal(t, corevalue.FormatTimestamp(frozen.Add(-7*24*time.Hour)), parsed.AST().Root.Value)
	})
	for _, test := range []struct {
		name  string
		limit core.Option
		query string
	}{
		{"input bytes", core.WithMaxInputSize(4), `{"status":"active"}`},
		{"conditions", core.WithMaxConditions(1), `{"status":"active","count":1}`},
		{"array values", core.WithMaxArraySize(1), `{"count":{"$in":[1,2]}}`},
		{"depth", core.WithMaxDepth(1), `{"$and":[{"$or":[{"status":"active"},{"count":1}]}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			parser, err := quarry.New[fixture.LimitsDevice](fixture.OnSQLite, "filter_budget_devices", quarry.ParserOptions(core.WithMaxCost(1), test.limit))
			require.NoError(t, err)
			_, err = parser.Table().ParseFilterWithCost(test.query, 1000)
			require.Error(t, err, "cost allowance must retain the resource's other limits")
		})
	}
}

func TestParseFilterWithCostRejectsInvalidBudget(t *testing.T) {
	parser, err := quarry.New[fixture.FilterBudgetDocument](fixture.OnSQLite, "budget_documents")
	require.NoError(t, err)
	for _, cost := range []int{0, -1} {
		_, err := parser.Table().ParseFilterWithCost("", cost)
		require.Error(t, err, "invalid server policy is refused even for an empty filter")
	}
	_, err = parser.Table().ParseFilterWithCost("", 1)
	require.NoError(t, err)
	_, err = parser.Table().ParseFilter("")
	require.NoError(t, err)
}

// A facets request reads facets, the filters, search and include_deleted,
// and refuses each list parameter that shapes a page instead of ignoring it.
func TestParseFacets_RefusesWhatShapesAPage(t *testing.T) {
	res := fixture.Widgets(t)
	for _, name := range []string{filter.ParamCursor, filter.ParamSort, filter.ParamPageSize, filter.ParamIncludeTotal, filter.ParamInclude, filter.ParamFields} {
		_, err := res.Table().ParseFacets(url.Values{filter.ParamFacets: {"name"}, name: {"x"}})
		assertListParamNamed(t, err, name)
	}

	_, err := res.Table().ParseFacets(url.Values{filter.ParamFacets: {"name"}, filter.ParamFilter: {`{"name":"a"}`, `{"name":"b"}`}})
	assertListParamNamed(t, err, filter.ParamFilter)
	_, err = res.Table().ParseFacets(url.Values{filter.ParamFacets: {"name"}, "colour": {"red"}})
	assert.ErrorIs(t, err, quarryerr.CodeUnknownField, "a misspelt filter cannot widen the counts")
}

// The counts alone are the counts a list page asking for them carries:
// the same statement under the same filter, search and scope.
func TestPlanFacets_TheStatementAListPageCarries(t *testing.T) {
	res := fixture.Widgets(t)
	scope := quarry.Scope{Tenant: "t1", IncludeDeleted: true}
	q := url.Values{
		filter.ParamFacets: {"name"}, filter.ParamFilter: {`{"rank":{"$gt":0}}`}, "name": {"a", "b"},
		filter.ParamSearch: {"w"}, filter.ParamIncludeDeleted: {"true"},
	}
	req, err := res.Table().ParseFacets(q)
	require.NoError(t, err)
	got, err := quarryplan.Facets(res.Table(), req, scope)
	require.NoError(t, err)

	q.Set(filter.ParamSort, "-rank")
	q.Set(filter.ParamPageSize, "2")
	page, err := res.Table().ParseList(q)
	require.NoError(t, err)
	plan, err := quarryplan.List(res.Table(), page, scope)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, plan.Facets, got)

	none, err := res.Table().ParseFacets(url.Values{"name": {"a"}})
	require.NoError(t, err)
	got, err = quarryplan.Facets(res.Table(), none, scope)
	require.NoError(t, err)
	assert.Nil(t, got, "no facets, no statement")
}

// Cursor keys: every cursor a page mints decodes, sort keys are scalars, and
// string keys order and seek by code point on every dialect.

// A page whose boundary row holds a long sort value fails with E2065
// instead of returning a cursor the next request rejects.
func TestNewPage_RefusesACursorItCouldNotDecode(t *testing.T) {
	plan := filter.CursorPlan{Keys: []filter.CursorKey{{Name: "name", Column: "name", DataType: core.FieldTypeString, Direction: filter.SortAsc}}}
	rows := []string{strings.Repeat("a", 4000), strings.Repeat("b", 4000)}

	_, err := filter.NewPage(rows, 1, plan, func(s, _ string) (any, error) { return s, nil })

	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe, "got %v", err)
	assert.Equal(t, quarryerr.CodeCursorTooLarge.String(), pe.Code)
}

// Every cursor a page can mint decodes.
func TestNewPage_MintedCursorsDecode(t *testing.T) {
	plan := filter.CursorPlan{Keys: []filter.CursorKey{{Name: "name", Column: "name", DataType: core.FieldTypeString, Direction: filter.SortAsc}}}
	rows := []string{strings.Repeat("a", 2000), strings.Repeat("b", 2000)}

	page, err := filter.NewPage(rows, 1, plan, func(s, _ string) (any, error) { return s, nil })
	require.NoError(t, err)
	_, err = filter.DecodeCursor(string(page.PageInfo.EndCursor))
	assert.NoError(t, err)
}

// A JSON document or array cannot be a sort key; a struct whose value
// reduces to a scalar can.
func TestGenerateSortSchema_ScalarKeysOnly(t *testing.T) {
	type labelled struct {
		ID     string         `json:"id" db:"id" quarry:"sort"`
		Labels map[string]any `json:"labels" db:"labels" quarry:"sort"`
	}
	_, err := quarry.New[labelled](fixture.OnSQLite, "labelleds")
	require.ErrorContains(t, err, "json fields are not sortable")

	type tagged struct {
		ID   string   `json:"id" db:"id" quarry:"sort"`
		Tags []string `json:"tags" db:"tags" quarry:"sort"`
	}
	_, err = quarry.New[tagged](fixture.OnSQLite, "taggeds")
	require.ErrorContains(t, err, "array fields are not sortable")

	type priced struct {
		ID    string          `json:"id" db:"id" quarry:"sort"`
		Price decimal.Decimal `json:"price" db:"price" quarry:"sort"`
	}
	p, err := quarry.New[priced](fixture.OnSQLite, "priceds")
	require.NoError(t, err)
	assert.Contains(t, p.Table().SortSchema().Fields, "price")
}

// String keys order and seek by code point on every dialect.
func TestListQuery_StringKeysOrderByCodePoint(t *testing.T) {
	schema := &filter.ResourceSchema{Name: "probe", PrimaryKey: []string{"rank"}}
	sorts := &filter.SortSchema{Fields: map[string]*filter.SortFieldSchema{
		"name": {Table: "probe", Column: "name", DataType: core.FieldTypeString},
		"rank": {Table: "probe", Column: "rank", DataType: core.FieldTypeInt},
	}}
	for _, tc := range []struct {
		dialect filtersql.Dialect
		collate string
	}{
		{filtersql.Postgres(filtersql.PostgresConfig{}), `"probe"."name" COLLATE pg_c_utf8`},
		{filtersql.SQLite(), `"probe"."name" COLLATE BINARY`},
	} {
		lq, err := filtersql.NewListQuery(schema, sorts, tc.dialect)
		require.NoError(t, err)
		q, err := lq.Build(filtersql.ListSort("name,rank"))
		require.NoError(t, err)
		assert.Contains(t, q.OrderBy, tc.collate+" ASC", tc.dialect.Name())
		assert.NotContains(t, q.OrderBy, `"probe"."rank" COLLATE`, "non-string keys keep their own order")
	}
}

func TestCursorValuesValidateAgainstActiveKeys(t *testing.T) {
	tests := []struct {
		name     string
		dt       core.FieldType
		kind     reflect.Kind
		nullable bool
		value    any
		want     any
		invalid  bool
	}{
		{name: "integer boolean", dt: core.FieldTypeInt, value: true, invalid: true},
		{name: "integer string", dt: core.FieldTypeInt, value: "42", invalid: true},
		{name: "integer null", dt: core.FieldTypeInt, invalid: true},
		{name: "fractional integer", dt: core.FieldTypeInt, value: 1.5, invalid: true},
		{name: "inexact integer", dt: core.FieldTypeInt, value: float64(1 << 54), invalid: true},
		{name: "int8 overflow", dt: core.FieldTypeInt, kind: reflect.Int8, value: int64(128), invalid: true},
		{name: "unsigned negative", dt: core.FieldTypeInt, kind: reflect.Uint8, value: int64(-1), invalid: true},
		{name: "unsigned overflow", dt: core.FieldTypeInt, kind: reflect.Uint8, value: uint64(256), invalid: true},
		{name: "float32 overflow", dt: core.FieldTypeFloat, kind: reflect.Float32, value: math.MaxFloat64, invalid: true},
		{name: "invalid UUID", dt: core.FieldTypeUUID, value: "invalid", invalid: true},
		{name: "invalid timestamp", dt: core.FieldTypeTimestamp, value: "yesterday", invalid: true},
		{name: "boolean string", dt: core.FieldTypeBool, value: "true", invalid: true},
		{name: "numeric string", dt: core.FieldTypeString, value: int64(42), invalid: true},
		{name: "max integer", dt: core.FieldTypeInt, value: int64(math.MaxInt64), want: int64(math.MaxInt64)},
		{name: "largest stored unsigned", dt: core.FieldTypeInt, kind: reflect.Uint64, value: uint64(math.MaxInt64), want: uint64(math.MaxInt64)},
		// No row stores it, so quarry minted no cursor holding it.
		{name: "unsigned beyond storage", dt: core.FieldTypeInt, kind: reflect.Uint64, value: uint64(math.MaxInt64) + 1, invalid: true},
		{name: "small unsigned", dt: core.FieldTypeInt, kind: reflect.Uint8, value: uint8(255), want: uint64(255)},
		{name: "integral float", dt: core.FieldTypeInt, value: 42.0, want: int64(42)},
		{name: "float", dt: core.FieldTypeFloat, value: 1.5, want: 1.5},
		{name: "nullable integer", dt: core.FieldTypeInt, nullable: true},
		{name: "uuid", dt: core.FieldTypeUUID, value: "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA", want: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"},
		{name: "timestamp", dt: core.FieldTypeTimestamp, value: "2026-01-01T01:00:00+01:00", want: "2026-01-01T00:00:00.000000000Z"},
		{name: "boolean", dt: core.FieldTypeBool, value: true, want: true},
		{name: "string", dt: core.FieldTypeString, value: "key", want: "key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := &filter.PageToken{Fields: []filter.CursorField{{Name: "key", Direction: filter.SortAsc, Value: tt.value}}}
			encoded, err := filter.EncodeCursor(token)
			require.NoError(t, err)
			decoded, err := filter.DecodeCursor(encoded)
			require.NoError(t, err)
			err = filter.ValidateCursor(decoded, []filter.CursorKey{{Name: "key", Direction: filter.SortAsc, DataType: tt.dt, NumberKind: tt.kind, Nullable: tt.nullable}})
			if tt.invalid {
				var pe *quarryerr.Error
				require.ErrorAs(t, err, &pe)
				require.Equal(t, quarryerr.CodeInvalidCursor.String(), pe.Code)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, decoded.Fields[0].Value)
		})
	}
}

func TestCursorValidationFailureDoesNotNormalizeEarlierValues(t *testing.T) {
	token := &filter.PageToken{Fields: []filter.CursorField{
		{Name: "uuid", Direction: filter.SortAsc, Value: "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"},
		{Name: "id", Direction: filter.SortAsc, Value: false},
	}}
	err := filter.ValidateCursor(token, []filter.CursorKey{
		{Name: "uuid", Direction: filter.SortAsc, DataType: core.FieldTypeUUID},
		{Name: "id", Direction: filter.SortAsc, DataType: core.FieldTypeInt},
	})
	require.Error(t, err)
	require.Equal(t, "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA", token.Fields[0].Value)
	require.Error(t, filter.ValidateCursor(nil, nil))
}

func TestGeneratedSortSchemaValidatesCursorRangeAndNullableValues(t *testing.T) {
	type row struct {
		ID      uint8     `json:"id" db:"id" quarry:"filter,sort"`
		Created time.Time `json:"created" db:"created" quarry:"sort"`
		UUID    uuid.UUID `json:"uuid" db:"uuid" quarry:"sort"`
		Rank    *int16    `json:"rank" db:"rank" quarry:"sort"`
	}
	p, err := quarry.New[row](fixture.OnSQLite, "rows")
	require.NoError(t, err)
	require.Equal(t, reflect.Uint8, p.Table().SortSchema().Fields["id"].NumberKind)
	require.Equal(t, reflect.Int16, p.Table().SortSchema().Fields["rank"].NumberKind)
	for _, dialect := range []filtersql.Dialect{filtersql.SQLite(), filtersql.Postgres(filtersql.PostgresConfig{})} {
		for _, value := range []any{true, "bad", nil, int64(256)} {
			encoded, encodeErr := filter.EncodeCursor(&filter.PageToken{Fields: []filter.CursorField{{Name: "id", Direction: filter.SortAsc, Value: value}}})
			require.NoError(t, encodeErr)
			lq, encodeErr := filtersql.NewListQuery(p.Table().FilterSchema(), p.Table().SortSchema(), dialect)
			require.NoError(t, encodeErr)
			_, encodeErr = lq.Build(filtersql.ListCursor(encoded))
			require.Error(t, encodeErr)
			// Filter-only PKs retain their numeric range too.
			lq, encodeErr = filtersql.NewListQuery(p.Table().FilterSchema(), nil, dialect)
			require.NoError(t, encodeErr)
			_, encodeErr = lq.Build(filtersql.ListCursor(encoded))
			require.Error(t, encodeErr)
		}
	}
	sort, err := filter.ParseSort(p.Table().SortSchema(), "created,uuid,rank")
	require.NoError(t, err)
	keys := filter.Keyset(sort, filter.CursorKey{Name: "id", Column: "id", DataType: core.FieldTypeInt, NumberKind: reflect.Uint8})
	plan := filter.CursorPlan{Keys: keys}
	values := map[string]any{"id": uint8(255), "created": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "uuid": uuid.MustParse("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"), "rank": (*int16)(nil)}
	token, err := plan.Token(false, func(column string) (any, error) {
		v := values[column]
		return v, nil
	})
	require.NoError(t, err)
	encoded, err := filter.EncodeCursor(token)
	require.NoError(t, err)
	token, err = filter.DecodeCursor(encoded)
	require.NoError(t, err)
	require.NoError(t, filter.ValidateCursor(token, keys))
	require.Equal(t, uint64(255), token.Fields[3].Value)
}

func TestSystemFieldCursorTieBreakerValidatesType(t *testing.T) {
	for _, dt := range []core.FieldType{core.FieldTypeInt, core.FieldTypeUUID} {
		schema := &filter.ResourceSchema{Name: "rows", PrimaryKey: []string{"id"}, SystemFields: map[string]*filter.FieldSchema{
			"id": {Table: "rows", Column: "id", DataType: dt, NumberKind: reflect.Uint8},
		}}
		for _, dialect := range []filtersql.Dialect{filtersql.SQLite(), filtersql.Postgres(filtersql.PostgresConfig{})} {
			values := []any{true, nil, "not-a-key", int64(256)}
			for _, value := range values {
				encoded, err := filter.EncodeCursor(&filter.PageToken{Fields: []filter.CursorField{{Name: "id", Direction: filter.SortAsc, Value: value}}})
				require.NoError(t, err)
				lq, err := filtersql.NewListQuery(schema, nil, dialect)
				require.NoError(t, err)
				_, err = lq.Build(filtersql.ListCursor(encoded))
				var pe *quarryerr.Error
				require.ErrorAs(t, err, &pe, "type %s, value %v, error %v", dt, value, err)
				require.Equal(t, quarryerr.CodeInvalidCursor.String(), pe.Code)
			}
			var valid any = int64(255)
			if dt == core.FieldTypeUUID {
				valid = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
			}
			encoded, err := filter.EncodeCursor(&filter.PageToken{Fields: []filter.CursorField{{Name: "id", Direction: filter.SortAsc, Value: valid}}})
			require.NoError(t, err)
			lq, err := filtersql.NewListQuery(schema, nil, dialect)
			require.NoError(t, err)
			result, err := lq.Build(filtersql.ListCursor(encoded))
			require.NoError(t, err)
			require.Contains(t, result.OrderBy, `"rows"."id"`)
		}
	}
}

func TestPlanList_GovernedRelationsFollowTheRow(t *testing.T) {
	r := quarrytest.GovernedDocuments(t, fixture.OnPostgres)
	build := func(t *testing.T, scope quarry.Scope) (*quarryplan.ListPlan, error) {
		t.Helper()
		req, err := r.Table().ParseListInput(quarry.ListInput{
			Filter: `{"notes":{"$some":{"reactions":{"$some":{"kind":"up"}}}},"labels":"lb","topics":"z"}`,
			Facets: []string{"notes", "labels"}, Include: []string{"notes", "labels"},
		})
		require.NoError(t, err)
		listPlan, err := quarryplan.List(r.Table(), req, scope)
		return listPlan, err
	}

	t.Run("every relation tenant column is compared with the row's", func(t *testing.T) {
		plan, err := build(t, quarry.Scope{Governance: quarrytest.GovernanceA()})
		require.NoError(t, err, "a governed list needs no Scope.Tenant")
		for _, want := range []string{
			`"notes"."tenant_id" = "documents"."tenant_id"`,           // depth one
			`"reactions"."tenant_id" = "documents"."tenant_id"`,       // depth two
			`"rel1__"."tenant_id" = "documents"."tenant_id"`,          // the pair table
			`"labels"."tenant_id" = "documents"."tenant_id"`,          // the pair's target
			`"document_topics"."tenant_id" = "documents"."tenant_id"`, // the pair table compared by key
		} {
			assert.Contains(t, plan.Page.SQL, want)
		}
		assert.Contains(t, plan.Facets.SQL, `"documents"."tenant_id" AS __owner_tenant`)
		assert.Contains(t, plan.Facets.SQL, `"j"."tenant_id" = quarry__base.__owner_tenant`)
		bound := 0
		for _, arg := range plan.Page.Args {
			if arg == "A" {
				bound++
			}
		}
		assert.Equal(t, 1, bound, "A is bound once, by the governance tree: relations bind no tenant")

		queries, err := quarryplan.IncludeQueries(r.Table(), plan, []quarry.Key{{"a1"}, {"b1"}})
		require.NoError(t, err)
		require.Len(t, queries, 2)
		for _, q := range queries {
			assert.Contains(t, q.SQL, `JOIN "documents" owner__ ON "owner__"."id" = "j"."document_id"`, q.Field)
			assert.Contains(t, q.SQL, `"j"."tenant_id" = "owner__"."tenant_id"`, q.Field)
		}
	})

	t.Run("a scope's tenant is not used under governance", func(t *testing.T) {
		governed, err := build(t, quarry.Scope{Governance: quarrytest.GovernanceA()})
		require.NoError(t, err)
		withTenant, err := build(t, quarry.Scope{Governance: quarrytest.GovernanceA(), Tenant: "not-checked"})
		require.NoError(t, err)
		assert.Equal(t, governed.Page, withTenant.Page)
	})

	// A tree with no constraint anywhere in it constrains nothing, however
	// it nests, so it is no governance: it must never stand in for the
	// tenant floor and admit every tenant's rows.
	t.Run("empty governance is the tenant floor", func(t *testing.T) {
		floor, err := build(t, quarry.Scope{Tenant: "A"})
		require.NoError(t, err)
		for name, empty := range map[string]*filter.PolicyConstraints{
			"no groups":           {},
			"an empty And group":  {And: []*filter.PolicyConstraints{{}}},
			"an empty Or group":   {Or: []*filter.PolicyConstraints{{}}},
			"nested empty groups": {And: []*filter.PolicyConstraints{{Or: []*filter.PolicyConstraints{{}, nil}}, nil}},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := build(t, quarry.Scope{Governance: empty})
				require.ErrorIs(t, err, quarry.ErrTenantRequired)
				plan, err := build(t, quarry.Scope{Governance: empty, Tenant: "A"})
				require.NoError(t, err)
				assert.Equal(t, floor.Page, plan.Page)
				assert.Contains(t, plan.Page.Args, "A")
				assert.NotContains(t, plan.Page.SQL, `= "documents"."tenant_id"`)
			})
		}
	})

	t.Run("a resource without a tenant column holds relations to Scope.Tenant", func(t *testing.T) {
		labels := quarry.MustDefine[quarrytest.GovLabel]("labels", quarry.TenantColumn("tenant_id"))
		boardsDef := quarry.MustDefine[quarrytest.UntenantedDevice]("boards")
		model := quarry.MustModel(quarry.Related(boardsDef, "labels", quarry.ManyToMany(labels,
			quarry.Junction{Table: "board_labels", Source: []string{"device_id"}, Target: []string{"label_id"}, Tenant: "tenant_id"}, quarry.Indexed())))
		bound := quarrytest.BindModel(t, model, fixture.OnPostgres)
		boards := quarry.Of(bound, boardsDef)
		req, err := boards.Table().ParseListInput(quarry.ListInput{Filter: `{"labels":"la"}`})
		require.NoError(t, err)
		plan, err := quarryplan.List(boards.Table(), req, quarry.Scope{Governance: quarrytest.GovEq("id", int64(1)), Tenant: "A"})
		require.NoError(t, err)
		assert.Contains(t, plan.Page.Args, "A")
		_, err = quarryplan.List(boards.Table(), req, quarry.Scope{Governance: quarrytest.GovEq("id", int64(1))})
		assert.ErrorContains(t, err, "tenant-scoped", "its relations still need a tenant")
	})
}

func TestPolicy_NamesColumnsRequestsCannotFilter(t *testing.T) {
	docs := quarrytest.ServerFieldDocuments(t, fixture.OnPostgres)
	tests := []struct {
		name       string
		constraint *filter.PolicyConstraint
		wantSQL    string
		wantArg    any
	}{
		{"a hidden field by column", &filter.PolicyConstraint{Field: "owner_id", Operator: filter.OpEq, Value: 7}, `"documents"."owner_id" = $1`, "7"},
		{"a field without the filter capability by name", &filter.PolicyConstraint{Field: "region", Operator: filter.OpEq, Value: "eu"}, `"documents"."region_code" = $1`, "eu"},
		{"the same field by column", &filter.PolicyConstraint{Field: "region_code", Operator: filter.OpEq, Value: "us"}, `"documents"."region_code" = $1`, "us"},
		{"a filter field by column", &filter.PolicyConstraint{Field: "folder_id", Operator: filter.OpEq, Value: 3}, `"documents"."folder_id" = $1`, "3"},
		{"an operator the field's request operators lack", &filter.PolicyConstraint{Field: "owner_id", Operator: filter.OpIn, Value: []any{7, 8}}, `"documents"."owner_id" = ANY($1)`, `{7,8}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(tt.constraint))
			require.NoError(t, err)
			assert.Contains(t, plan.Page.SQL, tt.wantSQL)
			assert.Equal(t, []any{tt.wantArg}, plan.Page.Args[:1])
		})
	}
}

func TestPolicy_ServerFieldsStayOutOfRequests(t *testing.T) {
	docs := quarrytest.ServerFieldDocuments(t, fixture.OnPostgres)
	for _, q := range []url.Values{
		{filter.ParamFilter: {`{"owner_id":7}`}},
		{filter.ParamFilter: {`{"region":"eu"}`}},
		{filter.ParamFilter: {`{"folder_id":3}`}},
		{"owner_id": {"7"}},
		{"region": {"eu"}},
	} {
		_, err := docs.Table().ParseList(q)
		require.ErrorIs(t, err, quarryerr.CodeUnknownField, q.Encode())
	}

	fields := map[string]bool{}
	for _, f := range docs.Table().FilterSchema().Fields {
		fields[f.ExternalName] = true
	}
	assert.Equal(t, map[string]bool{"id": true, "title": true, "folderId": true}, fields, "the schema document advertises request fields only")
}

func TestPolicy_ServerFieldsKeepTheirTypes(t *testing.T) {
	docs := quarrytest.ServerFieldDocuments(t, fixture.OnPostgres)

	_, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "owner_id", Operator: filter.OpLike, Value: "7%"}))
	require.ErrorIs(t, err, filter.ErrPolicyInvalid, "an operator the type has not")

	_, err = quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "owner_id", Operator: filter.OpEq, Value: "seven"}))
	require.ErrorIs(t, err, filter.ErrPolicyInvalid, "a value the type refuses")

	_, err = quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "region", Operator: filter.OpEq, Value: "apac"}))
	require.ErrorIs(t, err, filter.ErrPolicyInvalid, "a value outside the field's enum")

	plan, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "owner_id", Operator: filter.OpEq, Value: "seven", UnknownIfInvalid: true}))
	require.NoError(t, err)
	assert.Contains(t, plan.Page.SQL, "WHERE NULL", "an invalid value under UnknownIfInvalid admits no row")

	_, err = quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "owner", Operator: filter.OpEq, Value: 7}))
	assert.ErrorIs(t, err, filter.ErrPolicyInvalid, "a name no column has still fails closed")
}

// serverFieldRows are serverFieldFixture's rows by column, as a backend
// that evaluates filters in Go (filtermem.Evaluate) holds them.
func serverFieldRows() []map[string]any {
	rows := []map[string]any{
		{"id": 1, "owner_id": 7, "region_code": "eu", "title": "alpha", "folder_id": 1},
		{"id": 2, "owner_id": 7, "region_code": "us", "title": "beta", "folder_id": 1},
		{"id": 3, "owner_id": 8, "region_code": "eu", "title": "alpha", "folder_id": 2},
		{"id": 4, "owner_id": 7, "region_code": "eu", "title": "gamma", "folder_id": 2},
	}
	return rows
}

// TestPolicyServerFields_Evaluate evaluates the policy the SQLite and
// PostgreSQL cases run over the same rows with the reference evaluator
// (filtermem.Evaluate), as a backend that evaluates filters in Go does.
func TestPolicyServerFields_Evaluate(t *testing.T) {
	docs := quarrytest.ServerFieldDocuments(t, fixture.OnPostgres)
	ast, err := filter.ApplyPolicyConstraints(docs.Table().FilterSchema(), nil, quarrytest.OwnerEUPolicy().Policy)
	require.NoError(t, err)
	var ids []int
	for _, row := range serverFieldRows() {
		truth, err := filtermem.Evaluate(ast.Root, filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
			v, ok := row[column.Column]
			matched := ok && column.Table == "documents"
			return v, matched
		}))
		require.NoError(t, err)
		if truth == filtermem.True {
			ids = append(ids, row["id"].(int))
		}
	}
	slices.Sort(ids)
	assert.Equal(t, []int{1, 4}, ids)
}

// The region types hide a column named like a visible field without the
// filter capability, declared before it and after it.
type regionHiddenFirst struct {
	ID     int    `json:"id"     db:"id"`
	Legacy string `json:"-"      db:"region"`
	Region string `json:"region" db:"region_code"`
}

type regionHiddenLast struct {
	ID     int    `json:"id"     db:"id"`
	Region string `json:"region" db:"region_code"`
	Legacy string `json:"-"      db:"region"`
}

// The title types hide a column named like a request field.
type titleHiddenFirst struct {
	ID    int    `json:"id"    db:"id"    quarry:"filter,sort"`
	Old   string `json:"-"     db:"title"`
	Label string `json:"title" db:"label" quarry:"filter"`
}

type titleHiddenLast struct {
	ID    int    `json:"id"    db:"id"    quarry:"filter,sort"`
	Label string `json:"title" db:"label" quarry:"filter"`
	Old   string `json:"-"     db:"title"`
}

// tagsRelation has a relation field and a column under one name.
type tagsRelation struct {
	ID      int      `json:"id"   db:"id"`
	Tags    []string `json:"-"    db:"-"    quarry:"filter" filter_ops:"eq,in" relation:"document_tags,document_id,tag_id"`
	TagText string   `json:"-"    db:"tags"`
}

// policySQL compiles c as the policy of a list of T stored in documents.
func policySQL[T any](t *testing.T, c *filter.PolicyConstraint) (string, error) {
	t.Helper()
	r, err := quarry.New[T](fixture.OnPostgres, "documents")
	require.NoError(t, err)
	plan, err := quarryplan.List(r.Table(), nil, quarrytest.PolicyOn(c))
	if err != nil {
		return "", err
	}
	return plan.Page.SQL, nil
}

// A policy name that is one field's name and another field's column is
// refused whichever field is declared first, naming both columns.
func TestPolicy_AmbiguousNamesAreRefused(t *testing.T) {
	tests := []struct {
		name    string
		compile func(*testing.T, *filter.PolicyConstraint) (string, error)
		field   string
		wantErr []string
		wantSQL string
	}{
		{"a visible field's name and a hidden column, hidden first", policySQL[regionHiddenFirst], "region", []string{"field Region (column region_code)", "field Legacy (column region)"}, ""},
		{"a visible field's name and a hidden column, hidden last", policySQL[regionHiddenLast], "region", []string{"field Region (column region_code)", "field Legacy (column region)"}, ""},
		{"the visible field by its column", policySQL[regionHiddenFirst], "region_code", nil, `"documents"."region_code" = $1`},
		{"a request field's name and a hidden column, hidden first", policySQL[titleHiddenFirst], "title", []string{"field Label (column label)", "field Old (column title)"}, ""},
		{"a request field's name and a hidden column, hidden last", policySQL[titleHiddenLast], "title", []string{"field Label (column label)", "field Old (column title)"}, ""},
		{"the request field by its column", policySQL[titleHiddenLast], "label", nil, `"documents"."label" = $1`},
		{"a relation's name and a hidden column", policySQL[tagsRelation], "tags", []string{"relation field Tags", "field TagText (column tags)"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sql, err := tt.compile(t, &filter.PolicyConstraint{Field: tt.field, Operator: filter.OpEq, Value: "x"})
			if tt.wantErr == nil {
				require.NoError(t, err)
				assert.Contains(t, sql, tt.wantSQL)
				return
			}
			require.ErrorIs(t, err, filter.ErrAmbiguousPolicyField)
			for _, want := range tt.wantErr {
				assert.ErrorContains(t, err, want)
			}
		})
	}

	t.Run("a request still filters by the request field", func(t *testing.T) {
		r, err := quarry.New[titleHiddenFirst](fixture.OnPostgres, "documents")
		require.NoError(t, err)
		req, err := r.Table().ParseList(url.Values{"title": {"x"}})
		require.NoError(t, err)
		plan, err := quarryplan.List(r.Table(), req, quarry.Scope{})
		require.NoError(t, err)
		assert.Contains(t, plan.Page.SQL, `"documents"."label" = $1`)
	})
}

// untypedPolicyFields has fields without the filter capability whose types
// a filter field could not take.
type untypedPolicyFields struct {
	ID   int      `json:"id"   db:"id"   quarry:"filter"`
	Tags []string `json:"tags" db:"tags" storage:"jsonb"`
	Spot []string `json:"-"    db:"spot" storage:"json"`
}

// A field a filter field could not type does not stop the resource from
// building; a policy that names it gets the field's error.
func TestPolicy_UntypedFieldsKeepTheirErrors(t *testing.T) {
	docs, err := quarry.New[untypedPolicyFields](fixture.OnPostgres, "documents")
	require.NoError(t, err)

	tests := []struct {
		name    string
		field   string
		wantErr string
	}{
		{"a visible field by name", "tags", `field Tags: storage "jsonb" applies to json and object fields, not array`},
		{"a hidden field by column", "spot", `field Spot: storage "json" applies to json and object fields, not array`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: tt.field, Operator: filter.OpNull}))
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}

	plan, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: "id", Operator: filter.OpEq, Value: 1}))
	require.NoError(t, err)
	assert.Contains(t, plan.Page.SQL, `"documents"."id" = $1`, "the resource's other fields still resolve")
}

type serverFieldComment struct {
	ID         int `json:"id"         db:"id"`
	DocumentID int `json:"documentId" db:"document_id"`
}

// A relation may not take a name policies resolve: it would change what a
// policy on that name constrains.
func TestRelated_RefusesPolicyNames(t *testing.T) {
	comments := quarry.MustDefine[serverFieldComment]("comments")
	documents := quarry.MustDefine[quarrytest.ServerFieldDocument]("documents")
	for _, name := range []string{"owner_id", "region", "region_code", "folder_id"} {
		t.Run(name, func(t *testing.T) {
			_, err := quarry.NewModel(quarry.Related(documents, name, quarry.HasMany(comments, "document_id")))
			require.ErrorContains(t, err, "server policies")

			docs := quarrytest.ServerFieldDocuments(t, fixture.OnPostgres)
			plan, err := quarryplan.List(docs.Table(), nil, quarrytest.PolicyOn(&filter.PolicyConstraint{Field: name, Operator: filter.OpNotNull}))
			require.NoError(t, err)
			assert.NotContains(t, plan.Page.SQL, "EXISTS", "a policy on the name still constrains the column")
		})
	}

	t.Run("an ambiguous name", func(t *testing.T) {
		hidden, err := quarry.Define[regionHiddenFirst]("documents")
		require.NoError(t, err)
		_, err = quarry.NewModel(quarry.Related(hidden, "region", quarry.HasMany(comments, "document_id")))
		assert.ErrorContains(t, err, "server policies")
	})

	t.Run("a name no field has", func(t *testing.T) {
		_, err := quarry.NewModel(quarry.Related(documents, "comments", quarry.HasMany(comments, "document_id")))
		assert.NoError(t, err)
	})
}

// The reference evaluator selects the rows the SQL dialects select.
func TestElementCasesEvaluate(t *testing.T) {
	orders := quarrytest.OrderResource(t, fixture.OnPostgres)
	for _, tc := range quarrytest.ElementCases() {
		t.Run(tc.Name, func(t *testing.T) {
			req, err := orders.Table().ParseList(url.Values{filter.ParamFilter: {tc.Filter}})
			require.NoError(t, err)
			var got []string
			for _, r := range quarrytest.OrderRows() {
				row := filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
					i := slices.Index(quarrytest.OrderColumns(), column.Column)
					if i < 0 {
						return nil, false
					}
					v := r[i]
					return v, true
				})
				truth, err := filtermem.Evaluate(req.Filter().AST().Root, row)
				require.NoError(t, err)
				if truth == filtermem.True {
					got = append(got, r[0].(string))
				}
			}
			assert.Equal(t, tc.Want, got)
		})
	}
}
