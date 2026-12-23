//go:build unit

package filter_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// --- Test Helpers ---

// queryParams is NewQueryParamParser over schema with options it accepts.
func queryParams(t testing.TB, schema *filter.ResourceSchema, opts ...filter.QueryParamOption) *filter.QueryParamParser {
	t.Helper()
	qp, err := filter.NewQueryParamParser(schema, opts...)
	require.NoError(t, err)
	return qp
}

func testSchema() *filter.ResourceSchema {
	schema := &filter.ResourceSchema{
		Name:       "items",
		PrimaryKey: []string{"id"},
		Fields: map[string]*filter.FieldSchema{
			"status": {
				ExternalName: "status", Table: "items", Column: "status", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpNe, filter.OpIn},
				EnumValues:       []string{"active", "inactive", "suspended"},
			},
			"name": {
				ExternalName: "name", Table: "items", Column: "name", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpLike, filter.OpILike},
			},
			"count": {
				ExternalName: "count", Table: "items", Column: "count", DataType: core.FieldTypeInt,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpGt, filter.OpLt, filter.OpGte, filter.OpLte},
			},
			"created_at": {
				ExternalName: "created_at", Table: "items", Column: "created_at", DataType: core.FieldTypeTimestamp,
				AllowedOperators: []filter.FilterOperator{filter.OpGt, filter.OpLt, filter.OpGte, filter.OpLte},
				Indexed:          true,
			},
		},
		SystemFields: map[string]*filter.FieldSchema{
			"id": {ExternalName: "id", Table: "items", Column: "id", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn}},
			"tenant_id": {
				ExternalName: "tenant_id", Table: "items", Column: "tenant_id", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq},
			},
		},
	}
	return schema
}

func testSortSchema() *filter.SortSchema {
	sortSchema := &filter.SortSchema{
		Fields: map[string]*filter.SortFieldSchema{
			"name":       {Table: "items", Column: "name"},
			"created_at": {Table: "items", Column: "created_at", Indexed: true},
		},
		DefaultField: "created_at",
		DefaultDir:   filter.SortDesc,
		MaxFields:    3,
	}
	return sortSchema
}

func TestFilterParser_UnknownField(t *testing.T) {
	fp := filter.NewFilterParser(testSchema(), nil)
	_, err := fp.Parse(`{"unknown":"x"}`)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestFilterParser_InvalidEnum(t *testing.T) {
	fp := filter.NewFilterParser(testSchema(), nil)
	_, err := fp.Parse(`{"status":"invalid_value"}`)
	if err == nil {
		t.Fatal("expected error for invalid enum")
	}
}

func TestFilterParser_EmptyInput(t *testing.T) {
	fp := filter.NewFilterParser(testSchema(), nil)
	ast, err := fp.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if ast.Root != nil {
		t.Error("expected nil root for empty input")
	}
}

// --- SQL Dialect Tests ---

// --- Sort Tests ---

func TestParseSort_Default(t *testing.T) {
	sr, err := filter.ParseSort(testSortSchema(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sr.Fields) != 1 || sr.Fields[0].Name != "created_at" {
		t.Errorf("expected default sort created_at, got %v", sr.Fields)
	}
	if sr.Fields[0].Direction != filter.SortDesc {
		t.Errorf("expected desc, got %s", sr.Fields[0].Direction)
	}
}

func TestParseSort_InvalidField(t *testing.T) {
	_, err := filter.ParseSort(testSortSchema(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for unknown sort field")
	}
}

// FlatParamFields names every field a flat parameter may filter, so a name
// that is in none of them reaches no field.
func TestFlatParamFields(t *testing.T) {
	tests := []struct {
		key  string
		want []string
	}{
		{"status", []string{"status"}},
		{"count_gte", []string{"count_gte", "count"}},
		{"a_not_null", []string{"a_not_null", "a", "a_not"}},
		{"_gt", []string{"_gt"}},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			assert.ElementsMatch(t, tt.want, filter.FlatParamFields(tt.key))
		})
	}
}

func TestQueryParamParser_IgnoresReserved(t *testing.T) {
	qp := queryParams(t, testSchema())
	ast, err := qp.Parse(url.Values{"sort": {"-name"}, "page_size": {"10"}, "cursor": {"abc"}, "include_total": {"exact"}, "filter": {"{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if ast.Root != nil {
		t.Error("expected nil root when only reserved params")
	}
}

func testSearchSchema() *filter.SearchSchema {
	searchSchema := &filter.SearchSchema{
		Fields: []filter.SearchField{
			{Name: "name", Table: "items", Column: "name"},
		},
	}
	return searchSchema
}

// --- Cursor Tests ---

func TestCursorRoundTrip(t *testing.T) {
	token := &filter.PageToken{Fields: []filter.CursorField{
		{Name: "created_at", Value: "2026-01-01", Direction: filter.SortDesc},
		{Name: "id", Value: "01HF3K", Direction: filter.SortDesc},
	}}
	encoded, err := filter.EncodeCursor(token)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := filter.DecodeCursor(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.Fields) != 2 || decoded.Fields[0].Name != "created_at" {
		t.Errorf("expected 2 fields led by created_at, got %+v", decoded.Fields)
	}
	if decoded.Fields[0].Direction != filter.SortDesc {
		t.Errorf("expected desc, got %s", decoded.Fields[0].Direction)
	}
}

func TestNewPage_HasMore(t *testing.T) {
	items := []string{"a", "b", "c"} // 3 items, limit=2 → has more
	plan := filter.CursorPlan{Keys: []filter.CursorKey{{Name: "id", Column: "id", Direction: filter.SortAsc}}}
	page, err := filter.NewPage(items, 2, plan, func(s string, _ string) (any, error) { return s, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Errorf("expected 2 items, got %d", len(page.Items))
	}
	if !page.PageInfo.HasNextPage {
		t.Error("expected HasNextPage=true")
	}
	if page.PageInfo.EndCursor.IsZero() {
		t.Error("expected non-empty EndCursor")
	}
}

// --- Schema Generation Tests ---

func TestGenerateFilterSchema(t *testing.T) {
	type Device struct {
		ID     string `json:"id"     quarry:"filter" filter_ops:"eq,in" indexed:"true"`
		Name   string `json:"name"   quarry:"filter" filter_ops:"eq,like" label:"Device Name"`
		Status string `json:"status" quarry:"filter,facet" filter_ops:"eq" facet:"terms" enum:"active,offline"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[Device](gen)
	if err != nil {
		t.Fatal(err)
	}
	if schema.Name != "devices" {
		t.Errorf("expected devices, got %s", schema.Name)
	}
	_, ok := schema.Fields["id"]
	if !ok {
		t.Error("missing id field")
	}
	nameField := schema.Fields["name"]
	if nameField.Label != "Device Name" {
		t.Errorf("expected label 'Device Name', got %q", nameField.Label)
	}
	statusField := schema.Fields["status"]
	if !statusField.Facetable {
		t.Error("expected status to be facetable")
	}
	if len(statusField.EnumValues) != 2 {
		t.Errorf("expected 2 enums, got %d", len(statusField.EnumValues))
	}
}

func TestGenerateSortSchema(t *testing.T) {
	type Device struct {
		Name      string `json:"name" quarry:"filter,sort" filter_ops:"eq"`
		CreatedAt string `json:"created_at" quarry:"filter,sort" filter_ops:"gt" sort_default:"desc"`
	}
	gen := core.NewSchemaGenerator()
	ss, err := filter.GenerateSortSchema[Device](gen)
	if err != nil {
		t.Fatal(err)
	}
	if ss.DefaultField != "created_at" {
		t.Errorf("expected default field created_at, got %q", ss.DefaultField)
	}
	if ss.DefaultDir != filter.SortDesc {
		t.Errorf("expected desc, got %s", ss.DefaultDir)
	}
}

func TestGenerateSearchSchema(t *testing.T) {
	type Device struct {
		Name        string `json:"name" quarry:"filter,search"`
		Description string `json:"description" quarry:"search"`
	}
	gen := core.NewSchemaGenerator()
	ss, err := filter.GenerateSearchSchema[Device](gen)
	if err != nil {
		t.Fatal(err)
	}
	if ss == nil {
		t.Fatal("expected non-nil SearchSchema")
	}
	if len(ss.Fields) != 2 {
		t.Errorf("expected 2 search fields, got %d", len(ss.Fields))
	}
}

// A generated schema searches by substring; a Language, which stemmed
// search writes into SQL, is held to a (schema-qualified) identifier.
func TestGenerateSearchSchema_SearchesBySubstring(t *testing.T) {
	type Device struct {
		Name string `json:"name" quarry:"search"`
	}
	ss, err := filter.GenerateSearchSchema[Device](core.NewSchemaGenerator())
	require.NoError(t, err)
	assert.Empty(t, ss.Language)
	assert.Equal(t, filter.SearchModeSubstring, ss.Mode())
	ss.Language = "english"
	assert.Equal(t, filter.SearchModeLanguage, ss.Mode())
}

func TestCheckSearchLanguage(t *testing.T) {
	tests := []struct {
		lang string
		ok   bool
	}{
		{lang: "english", ok: true},
		{lang: "pg_catalog.simple", ok: true},
		{lang: "english') OR (1=1", ok: false},
		{lang: "a.b.c", ok: false},
		{lang: "", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			err := filter.CheckSearchLanguage(tt.lang)
			if tt.ok {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, "is not a text search configuration name")
		})
	}
}

// Only text is searchable: a JSON document tagged search would compile to
// to_tsvector over jsonb, which PostgreSQL refuses at query time.
func TestGenerateSearchSchema_RefusesNonText(t *testing.T) {
	type Device struct {
		Attrs map[string]any `json:"attrs" quarry:"search"`
	}
	_, err := filter.GenerateSearchSchema[Device](core.NewSchemaGenerator())
	unexpected := err == nil || !strings.Contains(err.Error(), "only string fields are searchable")
	if unexpected {
		t.Fatalf("expected a schema error, got %v", err)
	}
}

// --- QueryParamParser strictness ---

// A parameter naming no field is E2071 unless it is a list parameter or one
// the caller accepts.
func TestQueryParamParser_RefusesUnknownParameters(t *testing.T) {
	accept := []filter.QueryParamOption{filter.QueryParamAccept("debug")}
	for _, tc := range []struct {
		name    string
		opts    []filter.QueryParamOption
		params  url.Values
		code    string // empty: the parameters parse
		filters bool
	}{
		{"a typo", nil, url.Values{"nam": {"x"}}, "E2071", false},
		{"a typo with an operator suffix", nil, url.Values{"cont_gt": {"1"}}, "E2071", false},
		{"a field", nil, url.Values{"status": {"active"}}, "", true},
		{"list parameters", nil, url.Values{"sort": {"-name"}, "page_size": {"10"}, "search": {"x"}, "fields": {"id"}}, "", false},
		{"an accepted name", accept, url.Values{"debug": {"1"}, "status": {"active"}}, "", true},
		{"a typo beside an accepted name", accept, url.Values{"debug": {"1"}, "nam": {"x"}}, "E2071", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := queryParams(t, testSchema(), tc.opts...).Parse(tc.params)
			if tc.code != "" {
				var pe *quarryerr.Error
				require.ErrorAs(t, err, &pe)
				assert.Equal(t, tc.code, pe.Code)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.filters, ast.Root != nil)
		})
	}
}

// An accepted name the parser would read itself is refused when the parser
// is built: skipped, a flat filter would narrow nothing and a list
// parameter would be read twice.
func TestNewQueryParamParser_RefusesAnAcceptedNameItReads(t *testing.T) {
	for _, tc := range []struct {
		name, param, want string
	}{
		{"a list parameter", "sort", `filter: QueryParamAccept: "sort" is a list parameter`},
		{"a field", "status", `filter: QueryParamAccept: "status" is a flat filter on field "status"`},
		{"a field's operator", "count_gte", `filter: QueryParamAccept: "count_gte" is a flat filter on field "count"`},
		{"the key", "id", `filter: QueryParamAccept: "id" is a flat filter on field "id"`},
		{"the key's operator", "id_in", `filter: QueryParamAccept: "id_in" is a flat filter on field "id"`},
		// The parser reads it as name's $like, which the field refuses
		// (E2072); skipped, it would never be refused.
		{"an operator the field does not take", "status_like", `filter: QueryParamAccept: "status_like" is a flat filter on field "status"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qp, err := filter.NewQueryParamParser(testSchema(), filter.QueryParamAccept("debug", tc.param))
			assert.Nil(t, qp)
			require.EqualError(t, err, tc.want)
		})
	}
	_, err := filter.NewQueryParamParser(testSchema(), filter.QueryParamAccept("debug", "statuses", "count_"))
	require.NoError(t, err, "names no field reading")
	_, err = filter.NewQueryParamParser(nil)
	require.EqualError(t, err, "filter: NewQueryParamParser: nil schema")
}

// A nil schema is refused for every name, a list parameter or not, as
// NewQueryParamParser refuses it.
func TestCheckAcceptedParam_RefusesANilSchema(t *testing.T) {
	for _, param := range []string{"debug", "sort"} {
		assert.EqualError(t, filter.CheckAcceptedParam(nil, param), "filter: CheckAcceptedParam: nil schema", param)
	}
}

// --- Integer Validation Tests ---

func TestFilterParser_IntRejectsFloat(t *testing.T) {
	fp := filter.NewFilterParser(testSchema(), nil)
	_, err := fp.Parse(`{"count":{"$gt":1.5}}`)
	if err == nil {
		t.Fatal("expected error for non-integer float value on int field")
	}
	msg := err.Error()
	if !strings.Contains(msg, "integer") {
		t.Errorf("error should mention integer, got: %s", err.Error())
	}
}

func TestFilterParser_IntAcceptsWholeFloat(t *testing.T) {
	fp := filter.NewFilterParser(testSchema(), nil)
	ast, err := fp.Parse(`{"count":{"$gt":10}}`)
	if err != nil {
		t.Fatalf("whole number should be accepted for int field: %v", err)
	}
	if ast.Root == nil {
		t.Fatal("expected non-nil root")
	}
}
