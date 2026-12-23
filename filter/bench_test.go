//go:build unit

package filter_test

// Hot-path benchmarks: filter parsing, SQL building, list composition,
// cursors. Each fails on a setup or per-iteration error, so a green run
// measures the intended work, never an error path.
//
//	go test -tags=unit -run '^$' -bench . ./filter/

import (
	"net/url"
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

type benchItem struct {
	ID        string         `json:"id"         db:"id"         quarry:"filter,sort" filter_ops:"eq,in" indexed:"true"`
	Status    string         `json:"status"     db:"status"     quarry:"filter,facet" filter_ops:"eq,ne,in" enum:"active,inactive,suspended"`
	Name      string         `json:"name"       db:"name"       quarry:"filter,sort" filter_ops:"eq,like,ilike,contains"`
	Count     int64          `json:"count"      db:"count"      quarry:"filter" filter_ops:"eq,gt,gte,lt,lte"`
	Price     float64        `json:"price"      db:"price"      quarry:"filter" filter_ops:"gte,lte"`
	Labels    map[string]any `json:"labels"     db:"labels"     quarry:"filter"`
	CreatedAt time.Time      `json:"created_at" db:"created_at" quarry:"filter,sort" filter_ops:"gt,gte,lt,lte" indexed:"true" sort_default:"desc"`
	TenantID  string         `json:"-"          db:"tenant_id"`
}

func benchSchemas(b *testing.B) (*filter.ResourceSchema, *filter.SortSchema) {
	b.Helper()
	g := core.NewSchemaGenerator()
	fs, err := filter.GenerateFilterSchema[benchItem](g)
	if err != nil {
		b.Fatal(err)
	}
	fs.PrimaryKey = []string{"id"}
	fs.SystemFields = map[string]*filter.FieldSchema{
		"tenant_id": {ExternalName: "tenant_id", Table: fs.Name, Column: "tenant_id", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
	}
	ss, err := filter.GenerateSortSchema[benchItem](g)
	if err != nil {
		b.Fatal(err)
	}
	return fs, ss
}

// benchConfig admits the complex workloads: the benchmarks time parsing
// and building, not the cost policy that would reject them by default.
func benchConfig() *core.ParserConfig {
	cfg := core.DefaultConfig()
	cfg.MaxCost = 1000
	return cfg
}

func benchParse(b *testing.B, fs *filter.ResourceSchema, input string) *filter.FilterAST {
	b.Helper()
	ast, err := filter.NewFilterParser(fs, benchConfig()).Parse(input)
	if err != nil || ast.Root == nil {
		b.Fatalf("parse %s: %v", input, err)
	}
	return ast
}

func benchFilterParse(b *testing.B, input string) {
	fs, _ := benchSchemas(b)
	fp := filter.NewFilterParser(fs, benchConfig())
	benchParse(b, fs, input)
	for b.Loop() {
		_, err := fp.Parse(input)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFilterParser_SimpleEq(b *testing.B) {
	benchFilterParse(b, `{"status":"active"}`)
}

func BenchmarkFilterParser_MultiCondition(b *testing.B) {
	benchFilterParse(b, `{"status":"active","count":{"$gt":10},"price":{"$gte":50,"$lte":200}}`)
}

func BenchmarkFilterParser_OrComplex(b *testing.B) {
	benchFilterParse(b, `{"$or":[{"status":"active","count":{"$gt":10}},{"status":"inactive","price":{"$lte":100}},{"name":{"$like":"test%"}}]}`)
}

func BenchmarkFilterParser_InArray(b *testing.B) {
	benchFilterParse(b, `{"status":{"$in":["active","inactive","suspended"]}}`)
}

func BenchmarkFilterParser_JSONContains(b *testing.B) {
	benchFilterParse(b, `{"labels":{"$contains":{"env":"prod","tier":{"level":2}}}}`)
}

func benchQueryParams(b *testing.B, params url.Values) {
	fs, _ := benchSchemas(b)
	qp := queryParams(b, fs)
	ast, err := qp.Parse(params)
	if err != nil || ast.Root == nil {
		b.Fatalf("query params: %v", err)
	}
	for b.Loop() {
		_, err = qp.Parse(params)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkQueryParamParser_Simple(b *testing.B) {
	benchQueryParams(b, url.Values{"status": {"active"}, "count_gt": {"10"}})
}

func BenchmarkQueryParamParser_Complex(b *testing.B) {
	benchQueryParams(b, url.Values{
		"status":    {"active"},
		"count_gt":  {"10"},
		"count_lte": {"100"},
		"price_gte": {"50"},
		"price_lte": {"200"},
	})
}

func BenchmarkParseSort(b *testing.B) {
	_, ss := benchSchemas(b)
	sr, err := filter.ParseSort(ss, "name,-created_at")
	if err != nil || len(sr.Fields) != 2 {
		b.Fatalf("sort: %v", err)
	}
	for b.Loop() {
		_, err = filter.ParseSort(ss, "name,-created_at")
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateFilterSchema(b *testing.B) {
	g := core.NewSchemaGenerator()
	for b.Loop() {
		_, err := filter.GenerateFilterSchema[benchItem](g)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCursorRoundTrip(b *testing.B) {
	token := &filter.PageToken{Fields: []filter.CursorField{
		{Name: "created_at", Value: "2026-01-01T00:00:00Z", Direction: filter.SortDesc},
		{Name: "id", Value: int64(9007199254740995), Direction: filter.SortDesc},
	}}
	for b.Loop() {
		encoded, err := filter.EncodeCursor(token)
		if err != nil {
			b.Fatal(err)
		}
		_, err = filter.DecodeCursor(encoded)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeCursor(b *testing.B) {
	encoded, err := filter.EncodeCursor(&filter.PageToken{Fields: []filter.CursorField{
		{Name: "created_at", Value: "2026-01-01T00:00:00Z", Direction: filter.SortDesc},
		{Name: "id", Value: int64(9007199254740995), Direction: filter.SortDesc},
	}})
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		_, err = filter.DecodeCursor(encoded)
		if err != nil {
			b.Fatal(err)
		}
	}
}
