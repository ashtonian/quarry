//go:build unit

package filtermem_test

// Hot-path benchmarks: filter parsing, SQL building, list composition,
// cursors. Each fails on a setup or per-iteration error, so a green run
// measures the intended work, never an error path.
//
//	go test -tags=unit -run '^$' -bench . ./filter/

import (
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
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

// BenchmarkEvaluate evaluates a filter on one row stored by column, as a
// store holding its own rows reads each row it scans: by column of its
// table, each value as the store holds it, a document decoded once.
func BenchmarkEvaluate(b *testing.B) {
	fs, _ := benchSchemas(b)
	labels, err := filtermem.DecodeDocument([]byte(`{"env":"prod","tier":{"level":2}}`))
	if err != nil {
		b.Fatal(err)
	}
	stored := map[string]any{
		"id": "a1", "status": "active", "name": "test one", "count": int64(12), "price": 75.0,
		"labels": labels, "created_at": "2026-06-01T00:00:00.000000000Z",
	}
	row := filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
		if column.Table != fs.Name {
			return nil, false
		}
		v, ok := stored[column.Column]
		return v, ok
	})
	filters := []struct{ name, input string }{
		{"eq", `{"status":"active"}`},
		{"conjunction", `{"status":"active","count":{"$gt":10},"price":{"$gte":50,"$lte":200}}`},
		{"or", `{"$or":[{"status":"inactive","count":{"$gt":10}},{"status":"suspended","price":{"$lte":100}},{"name":{"$like":"test%"}}]}`},
		{"timestamp", `{"created_at":{"$gte":"2026-01-01T00:00:00Z"}}`},
		{"contains", `{"labels":{"$contains":{"env":"prod"}}}`},
	}
	for _, f := range filters {
		ast := benchParse(b, fs, f.input)
		b.Run(f.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				truth, err := filtermem.Evaluate(ast.Root, row)
				if err != nil || truth != filtermem.True {
					b.Fatalf("evaluate %s: %s, %v", f.input, truth, err)
				}
			}
		})
	}
}
