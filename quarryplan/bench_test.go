//go:build unit

package quarryplan_test

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryplan"
)

type benchDevice struct {
	ID        string          `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string          `json:"tenant_id"  db:"tenant_id"`
	Name      string          `json:"name"       db:"name"       quarry:"filter,sort,patch,search"`
	Status    string          `json:"status"     db:"status"     quarry:"filter,patch,facet" enum:"active,inactive"`
	Rank      int64           `json:"rank"       db:"rank"       quarry:"filter,sort,patch"`
	Attrs     json.RawMessage `json:"attrs"      db:"attrs"      quarry:"patch"`
	CreatedAt time.Time       `json:"created_at" db:"created_at" quarry:"filter,sort"`
	DeletedAt *time.Time      `json:"deleted_at" db:"deleted_at"`
}

// BenchmarkPlan composes and compiles each request of a resource scoped to a
// tenant, with no database: the engine's and the SQL compiler's work on a
// request. CockroachDB's dialect reads the catalog before it builds a
// statement, so its requests are measured on a server alone.
func BenchmarkPlan(b *testing.B) {
	for _, dialect := range []struct {
		name string
		d    filtersql.Dialect
	}{
		{"sqlite", filtersql.SQLite()},
		{"postgres", filtersql.Postgres(filtersql.PostgresConfig{})},
	} {
		devices, err := quarry.New[benchDevice](providertest.Compile(dialect.d), "devices", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		if err != nil {
			b.Fatal(err)
		}
		table := devices.Table()
		for _, bb := range benchPlans(b, devices) {
			b.Run(dialect.name+"/"+bb.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					err := bb.plan(table)
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// benchPlan is a request, parsed once, and the call that plans it.
type benchPlan struct {
	name string
	plan func(table *quarry.Table) error
}

func benchPlans(b *testing.B, devices *quarry.Resource[benchDevice]) []benchPlan {
	b.Helper()
	table := devices.Table()
	scope := quarry.Scope{Tenant: "t1"}
	key := quarry.Key{"dev-1"}
	list, err := table.ParseList(url.Values{"status": {"active"}, "rank_gte": {"3"}, "sort": {"-rank,name"}, "page_size": {"50"}})
	if err != nil {
		b.Fatal(err)
	}
	facets, err := table.ParseFacets(url.Values{"facets": {"status"}, "rank_gte": {"3"}})
	if err != nil {
		b.Fatal(err)
	}
	created, err := table.ParseCreate([]byte(`{"id":"dev-1","name":"pump","status":"active","rank":3,"attrs":{"color":"red"}}`))
	if err != nil {
		b.Fatal(err)
	}
	changed, err := table.ParseMergePatch([]byte(`{"name":"pump","rank":7}`))
	if err != nil {
		b.Fatal(err)
	}
	plans := []benchPlan{
		{"get", func(table *quarry.Table) error {
			_, err := quarryplan.Get(table, nil, []quarry.Key{key}, scope)
			return err
		}},
		{"list", func(table *quarry.Table) error {
			_, err := quarryplan.List(table, list, scope)
			return err
		}},
		{"facets", func(table *quarry.Table) error {
			_, err := quarryplan.Facets(table, facets, scope)
			return err
		}},
		{"create", func(table *quarry.Table) error {
			_, err := quarryplan.Create(b.Context(), table, []*quarry.CreateRequest{created}, scope)
			return err
		}},
		{"update", func(table *quarry.Table) error {
			_, err := quarryplan.Update(table, changed, quarry.ByKey(key), scope)
			return err
		}},
		{"delete", func(table *quarry.Table) error {
			_, err := quarryplan.Delete(table, quarry.ByKey(key), scope)
			return err
		}},
	}
	return plans
}
