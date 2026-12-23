//go:build unit

package filtersql_test

// Hot-path benchmarks: filter parsing, SQL building, list composition,
// cursors. Each fails on a setup or per-iteration error, so a green run
// measures the intended work, never an error path.
//
//	go test -tags=unit -run '^$' -bench . ./filter/

import (
	"strings"
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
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

func benchBuild(b *testing.B, d filtersql.Dialect, input string, wantArgs int) {
	fs, _ := benchSchemas(b)
	ast := benchParse(b, fs, input)
	builder := filtersql.NewSQLBuilder(fs, d)
	res, err := builder.Build(ast)
	if err != nil || len(res.Args) != wantArgs {
		b.Fatalf("build %s: %d args, err %v; want %d args", input, len(res.Args), err, wantArgs)
	}
	for b.Loop() {
		_, err = builder.Build(ast)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLBuilder_SimpleEq(b *testing.B) {
	benchBuild(b, filtersql.Postgres(filtersql.PostgresConfig{}), `{"status":"active"}`, 1)
}

func BenchmarkSQLBuilder_MultiCondition(b *testing.B) {
	benchBuild(b, filtersql.Postgres(filtersql.PostgresConfig{}), `{"status":"active","count":{"$gt":10},"price":{"$gte":50,"$lte":200}}`, 4)
}

func BenchmarkSQLBuilder_OrComplex(b *testing.B) {
	benchBuild(b, filtersql.Postgres(filtersql.PostgresConfig{}), `{"$or":[{"status":"active","count":{"$gt":10}},{"status":"inactive"},{"name":{"$like":"test%"}}]}`, 4)
}

func BenchmarkSQLBuilder_SQLiteDialect(b *testing.B) {
	benchBuild(b, filtersql.SQLite(), `{"status":"active","name":{"$ilike":"test%"}}`, 2)
}

func BenchmarkSQLBuilder_SQLiteJSONContains(b *testing.B) {
	benchBuild(b, filtersql.SQLite(), `{"labels":{"$contains":{"env":"prod","tier":{"level":2}}}}`, 5)
}

func benchList(b *testing.B, check func(*filtersql.ListResult) bool, opts ...filtersql.ListOption) {
	fs, ss := benchSchemas(b)
	lq := mustListQuery(b, fs, ss, filtersql.Postgres(filtersql.PostgresConfig{}))
	res, err := lq.Build(opts...)
	if err != nil || !check(res) {
		b.Fatalf("list build: %+v, %v", res, err)
	}
	for b.Loop() {
		_, err = lq.Build(opts...)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListQuery_FilterSortLimit(b *testing.B) {
	benchList(b, func(r *filtersql.ListResult) bool {
		ok := strings.Contains(r.Where, "status") && r.OrderBy != ""
		return ok
	},
		filtersql.ListFilter(`{"status":"active"}`), filtersql.ListSort("-created_at"), filtersql.ListLimit(25))
}

func BenchmarkListQuery_WithCountAndFacets(b *testing.B) {
	benchList(b, func(r *filtersql.ListResult) bool {
		ok := r.CountSQL != "" && r.Facets != nil
		return ok
	},
		filtersql.ListFilter(`{"status":"active"}`), filtersql.ListSort("-created_at"), filtersql.ListLimit(25),
		filtersql.ListWithTotal(filter.TotalExact), filtersql.ListFacets("status"))
}

func BenchmarkListQuery_WithCursor(b *testing.B) {
	fs, ss := benchSchemas(b)
	lq := mustListQuery(b, fs, ss, filtersql.Postgres(filtersql.PostgresConfig{}))
	first, err := lq.Build(filtersql.ListSort("-created_at"), filtersql.ListLimit(25))
	if err != nil {
		b.Fatal(err)
	}
	row := benchItem{ID: "0198a3c2-7a1e-7c00-8000-000000000001", CreatedAt: time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)}
	token, err := first.Cursor.Token(false, func(col string) (any, error) {
		cursorValueByTag, cursorValueByTagErr := filter.CursorValueByTag(row, "db", col)
		return cursorValueByTag, cursorValueByTagErr
	})
	if err != nil {
		b.Fatal(err)
	}
	cursor, err := filter.EncodeCursor(token)
	if err != nil {
		b.Fatal(err)
	}
	benchList(b, func(r *filtersql.ListResult) bool {
		ok := len(r.Args) >= 2
		return ok
	},
		filtersql.ListFilter(`{"status":"active"}`), filtersql.ListSort("-created_at"), filtersql.ListLimit(25),
		filtersql.ListCursor(cursor))
}

func BenchmarkListQuery_WithPolicy(b *testing.B) {
	pc := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Field: "tenant_id", Operator: filter.OpEq, Value: "t1"}}}
	benchList(b, func(r *filtersql.ListResult) bool {
		contains := strings.Contains(r.Where, "tenant_id")
		return contains
	},
		filtersql.ListFilter(`{"status":"active"}`), filtersql.ListPolicy(pc), filtersql.ListLimit(25))
}
