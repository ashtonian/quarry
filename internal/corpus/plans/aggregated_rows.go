//go:build integration

package plans

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryplan"
)

// crate has a scalar facet, a list facet and a relation facet, a term to
// group by and a column to aggregate.
type crate struct {
	ID       int64    `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string   `json:"tenant_id" db:"tenant_id"`
	Bay      string   `json:"bay"       db:"bay"       quarry:"filter,facet,group"`
	Load     int64    `json:"load"      db:"load"      quarry:"filter,aggregate"`
	Marks    []string `json:"marks"     db:"marks"     quarry:"filter,facet"`
	Labels   []string `json:"labels"    db:"-"         quarry:"filter,facet" relation:"crate_labels,crate_id,label_id,id,tenant_id" indexed:"true"`
}

// Facets and groups over 5,000 matched rows, bounded at 100: PostgreSQL's
// executed plan reads 101 of the table's rows, once for every facet.
func aggregatedRowsReadNoMoreThanTheBound(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Create(t, db,
			kit.SQLTable{Name: "crates", Key: []string{"id"}, Columns: []kit.SQLColumn{
				kit.Column[int64]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("bay").Required(),
				kit.Column[int64]("load").Required(), kit.Column[[]string]("marks"),
			}},
			kit.SQLTable{Name: "crate_labels", Key: []string{"crate_id", "label_id"}, Columns: []kit.SQLColumn{
				kit.Column[int64]("crate_id"), kit.Column[string]("label_id"), kit.Column[string]("tenant_id").Required(),
			}},
		)
		for _, load := range []string{
			`INSERT INTO crates (id, tenant_id, bay, load) SELECT i, 't1', 'bay ' || i % 7, i FROM generate_series(1, 5000) AS i`,
			`INSERT INTO crate_labels (crate_id, label_id, tenant_id) SELECT i, 'label ' || i % 5, 't1' FROM generate_series(1, 5000) AS i`,
			`ANALYZE crates`, `ANALYZE crate_labels`,
		} {
			_, err := db.ExecContext(t.Context(), load)
			require.NoError(t, err, load)
		}
		const bound = 100
		r, err := quarry.New[crate](p, "crates", quarry.TenantColumn("tenant_id"), quarry.MaxAggregatedRows(bound))
		require.NoError(t, err)
		require.NoError(t, p.Check(t.Context()))

		plan := func(t *testing.T, query string) *quarryplan.ListPlan {
			t.Helper()
			values, err := url.ParseQuery(query)
			require.NoError(t, err)
			req, err := r.Table().ParseList(values)
			require.NoError(t, err)
			list, err := quarryplan.List(r.Table(), req, quarry.Scope{Tenant: "t1"})
			require.NoError(t, err)
			return list
		}
		for _, query := range []string{"facets=bay", "facets=marks", "facets=labels", "facets=bay,marks,labels"} {
			t.Run(query, func(t *testing.T) {
				facets := plan(t, query).Facets
				executed := pgPlan(t, db, facets.SQL, facets.Args)
				assert.InDelta(t, bound+1, executed.relationRowsRead("crates"), 0)
				assert.LessOrEqual(t, executed.relationLoops("crates"), float64(1), "every facet counts one read of the rows")
			})
		}
		for _, query := range []string{"group_by=bay&aggregate=load:sum", "aggregate=load:sum"} {
			t.Run(query, func(t *testing.T) {
				groups := plan(t, query).Groups
				executed := pgPlan(t, db, groups.SQL, groups.Args)
				assert.InDelta(t, bound+1, executed.relationRowsRead("crates"), 0)
			})
		}
	})
}
