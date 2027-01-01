//go:build unit

package build_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryplan"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch/patchsql"
)

type benchWidget struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,sort,patch,search"`
	Status    string     `json:"status"     db:"status"     quarry:"filter,patch,facet" enum:"active,inactive"`
	Rank      int64      `json:"rank"       db:"rank"       quarry:"filter,sort,patch"`
	CreatedAt time.Time  `json:"created_at" db:"created_at" quarry:"filter,sort"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

func benchWidgetResource(tb testing.TB) *quarry.Resource[benchWidget] {
	tb.Helper()
	r, err := quarry.New[benchWidget](fixture.OnPostgres, "widgets", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	if err != nil {
		tb.Fatal(err)
	}
	return r
}

// BenchmarkNew is the boot cost of one resource: every schema, the
// columns and the parser for its type.
func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		_, err := quarry.New[benchWidget](fixture.OnPostgres, "widgets", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkResourcePage mints a 25-row page's cursors from its rows, which
// every list request does.
func BenchmarkResourcePage(b *testing.B) {
	r := benchWidgetResource(b)
	req, err := r.Table().ParseList(url.Values{"sort": {"-rank,name"}, "page_size": {"25"}})
	if err != nil {
		b.Fatal(err)
	}
	plan, err := quarryplan.List(r.Table(), req, quarry.Scope{Tenant: "t1"})
	if err != nil {
		b.Fatal(err)
	}
	rows := make([]benchWidget, 26)
	for i := range rows {
		rows[i] = benchWidget{ID: "w" + string(rune('a'+i)), TenantID: "t1", Name: "widget", Rank: int64(100 - i)}
	}
	page, err := quarryplan.Page(r, rows, plan)
	if err != nil || len(page.Items) != 25 || page.PageInfo.EndCursor == "" {
		b.Fatalf("page: %+v, %v", page, err)
	}
	for b.Loop() {
		_, err = quarryplan.Page(r, rows, plan)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkResourceKey reads a row's primary key.
func BenchmarkResourceKey(b *testing.B) {
	r := benchWidgetResource(b)
	row := benchWidget{ID: "w1", Name: "widget"}
	k, err := r.Table().Key(row)
	if err != nil || len(k) != 1 || k[0] != "w1" {
		b.Fatalf("key: %v, %v", k, err)
	}
	for b.Loop() {
		_, err = r.Table().Key(row)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseList parses a list request: a JSON filter, a flat filter,
// a sort, a page size and the total.
func BenchmarkParseList(b *testing.B) {
	r := benchWidgetResource(b)
	q := url.Values{
		"filter":        {`{"status":"active","rank":{"$gte":10}}`},
		"name_ilike":    {"%pump%"},
		"sort":          {"-rank,name"},
		"page_size":     {"25"},
		"include_total": {"exact"},
	}
	req, err := r.Table().ParseList(q)
	unexpected := err != nil || req.Filter() == nil
	if unexpected {
		b.Fatalf("quarry: %+v, %v", req, err)
	}
	for b.Loop() {
		_, err = r.Table().ParseList(q)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// widgetQuery is the list request a handler builds for a list of its own:
// a query refined by a condition, a sort and a page size, then sealed.
func widgetQuery(r *quarry.Resource[benchWidget], status client.Cond[benchWidget], ranked client.Order[benchWidget]) (*quarry.ListRequest, error) {
	req, err := r.Query().Where(status).OrderBy(ranked).Take(25).Request()
	return req, err
}

// BenchmarkQuery builds a typed query and seals it into a list request.
func BenchmarkQuery(b *testing.B) {
	r := benchWidgetResource(b)
	status := client.NewField[benchWidget, string]("status").Eq("active")
	ranked := client.NewSortKey[benchWidget]("rank").Desc()
	for b.Loop() {
		_, err := widgetQuery(r, status, ranked)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseMergePatch parses a typed JSON Merge Patch request body.
func BenchmarkParseMergePatch(b *testing.B) {
	r := benchWidgetResource(b)
	body := []byte(`{"name":"pump","status":"inactive","rank":7}`)
	p, err := r.Table().ParseMergePatch(body)
	if err != nil {
		b.Fatal(err)
	}
	operations := p.Operations()
	if len(operations) != 3 {
		b.Fatalf("quarry: %+v", operations)
	}
	for b.Loop() {
		_, err = r.Table().ParseMergePatch(body)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseJSONPatch parses a JSON Patch request body.
func BenchmarkParseJSONPatch(b *testing.B) {
	r := benchWidgetResource(b)
	body := []byte(`[{"op":"replace","path":"/name","value":"pump"},{"op":"replace","path":"/rank","value":7}]`)
	p, err := r.Table().ParsePatch(body)
	if err != nil {
		b.Fatal(err)
	}
	operations := p.Operations()
	if len(operations) != 2 {
		b.Fatalf("quarry: %+v", operations)
	}
	for b.Loop() {
		_, err = r.Table().ParsePatch(body)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkApplyPatch_DirectPath(b *testing.B) {
	tp, err := quarry.New[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	if err != nil {
		b.Fatal(err)
	}
	parsed, err := tp.Table().ParseMergePatch([]byte(`{"name":"Updated","status":"offline"}`))
	if err != nil {
		b.Fatal(err)
	}
	original := fixture.TestDevice{ID: "d1", Name: "Old", Status: "active"}
	got, err := tp.ApplyValidatedPatch(parsed, original)
	if err != nil || got.Name != "Updated" {
		b.Fatalf("apply: %+v, %v", got, err)
	}
	for b.Loop() {
		_, err := tp.ApplyValidatedPatch(parsed, original)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkApplyPatch_JSONPath(b *testing.B) {
	tp, err := quarry.New[fixture.TestDeviceMovable](fixture.OnPostgres, "test_device_movables")
	if err != nil {
		b.Fatal(err)
	}
	parsed, err := tp.Table().ParsePatch([]byte(`[{"op":"move","from":"/name","path":"/alt"}]`))
	if err != nil {
		b.Fatal(err)
	}
	name := "Original"
	original := fixture.TestDeviceMovable{ID: "d1", Name: &name}
	got, err := tp.ApplyValidatedPatch(parsed, original)
	if err != nil || got.Alt == nil || *got.Alt != "Original" {
		b.Fatalf("apply: %+v, %v", got, err)
	}
	for b.Loop() {
		_, err := tp.ApplyValidatedPatch(parsed, original)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderPatch_WithStartParam(b *testing.B) {
	schema := fixture.NewSchema("devices", 0, map[string]*patch.PathSchema{
		"/name":   {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "name"},
		"/status": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "status"},
	})
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"replace","path":"/name","value":"new"},{"op":"replace","path":"/status","value":"active"}]`))
	if err != nil {
		b.Fatal(err)
	}
	postgres := filtersql.Postgres(filtersql.PostgresConfig{})
	res, err := patchtest.Render(parsed, postgres, nil, patchsql.WithStartParam(4))
	if err != nil || res.SetClause != `"name" = $5, "status" = $6` || res.ParamCount != 2 {
		b.Fatalf("build: %+v, %v", res, err)
	}
	for b.Loop() {
		_, err := patchtest.Render(parsed, postgres, nil, patchsql.WithStartParam(4))
		if err != nil {
			b.Fatal(err)
		}
	}
}
