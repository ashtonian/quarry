//go:build integration

package reads

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// batch has a facet of each kind, scalar, range, list and relation, a term
// to group by and a column to aggregate.
type batch struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	State     string     `json:"state"      db:"state"      quarry:"filter,facet,group"`
	Qty       int64      `json:"qty"        db:"qty"        quarry:"filter,facet,aggregate" facet:"range:0-10,10+"`
	Marks     []string   `json:"marks"      db:"marks"      quarry:"filter,facet"`
	Labels    []string   `json:"labels"     db:"-"          quarry:"filter,facet" relation:"batch_labels,batch_id,label_id,id,tenant_id" indexed:"true"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// batchTables are batches' table and its labels' pairs.
func batchTables() (batches, labels kit.SQLTable) {
	batches = kit.SQLTable{Name: "batches", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("state").Required(),
		kit.Column[int64]("qty").Required(), kit.Column[[]string]("marks"), kit.Column[*time.Time]("deleted_at"),
	}}
	labels = kit.SQLTable{Name: "batch_labels", Key: []string{"batch_id", "label_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("batch_id"), kit.Column[string]("label_id"), kit.Column[string]("tenant_id").Required(),
	}}
	return batches, labels
}

// loadBatches loads tenant t1's six live batches and a deleted one, and
// tenant t2's one, into a fresh database of b.
func loadBatches(t *testing.T, b kit.SQLBackend) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	batches, labels := batchTables()
	b.Load(t, db, batches, [][]any{
		{"b1", "t1", "open", 1, []string{"cold", "cold"}, nil},
		{"b2", "t1", "open", 2, []string{"cold", "dry"}, nil},
		{"b3", "t1", "open", 30, []string{}, nil},
		{"b4", "t1", "shut", 4, []string{"dry"}, nil},
		{"b5", "t1", "shut", 50, nil, nil},
		{"b6", "t1", "lost", 6, []string{"wet"}, nil},
		{"d1", "t1", "open", 7, []string{"cold"}, time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC)},
		{"x1", "t2", "open", 8, []string{"cold"}, nil},
	})
	b.Load(t, db, labels, [][]any{
		{"b1", "red", "t1"}, {"b1", "blue", "t1"}, {"b2", "red", "t1"}, {"b6", "red", "t1"}, {"d1", "red", "t1"}, {"x1", "red", "t2"},
	})
	require.NoError(t, p.Check(t.Context()))
	return p, db
}

func newBatches(t *testing.T, p *quarry.Provider, opts ...quarry.Option) *quarry.Resource[batch] {
	t.Helper()
	all := append([]quarry.Option{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at")}, opts...)
	r, err := quarry.New[batch](p, "batches", all...)
	require.NoError(t, err)
	return r
}

// aggregatedRows is how many matched rows the statement query aggregates
// reports: the facets' row that names no facet, or the groups' last column.
func aggregatedRows(t *testing.T, db *sql.DB, query string, args []any) int64 {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	require.NoError(t, err, query)
	defer func() { require.NoError(t, rows.Close()) }()
	names, err := rows.Columns()
	require.NoError(t, err)
	require.True(t, rows.Next(), query)
	values := make([]any, len(names))
	targets := make([]any, len(names))
	for i := range values {
		targets[i] = &values[i]
	}
	require.NoError(t, rows.Scan(targets...))
	require.NoError(t, rows.Err())
	at := len(names) - 1
	if names[0] == "facet_field" {
		require.Nil(t, values[0], "the row of a population past the bound comes first and names no facet")
		at = 2
	}
	count, ok := values[at].(int64)
	require.True(t, ok, "%T", values[at])
	return count
}

// A resource's MaxAggregatedRows bounds the matched rows a list's facets and
// its groups aggregate. Within it they answer as under no bound that a
// request reaches; past it, by one row or by many, the request is refused with
// E2061 naming the parameter and the bound, whichever facets it names and
// whether it groups by a term or aggregates alone, from a list, a list of no
// rows, a facets request, a typed query and the list route, and the statement
// read the bound and one row, not the population. A deleted row and another
// tenant's count for nothing.
func aggregatedRowsBoundedByTheResource(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runAggregatedRowsBounded)
}

func runAggregatedRowsBounded(t *testing.T, b kit.SQLBackend) {
	rec := &kit.StageRecorder{}
	b = b.With(kit.Observing(rec))
	p, db := loadBatches(t, b)
	scope := quarry.Scope{Tenant: "t1"}
	const population = 6
	requests := []struct {
		name, query, parameter string
		stage                  observe.StageName
	}{
		{"a scalar facet", "facets=state", filter.ParamFacets, observe.StageFacets},
		{"a range facet", "facets=qty", filter.ParamFacets, observe.StageFacets},
		{"a list facet", "facets=marks", filter.ParamFacets, observe.StageFacets},
		{"a relation facet", "facets=labels", filter.ParamFacets, observe.StageFacets},
		{"every facet", "facets=state,qty,marks,labels", filter.ParamFacets, observe.StageFacets},
		{"groups", "group_by=state&aggregate=qty:sum&group_sort=state", filter.ParamGroupBy, observe.StageGroups},
		{"groups past their limit", "group_by=state&group_limit=1", filter.ParamGroupBy, observe.StageGroups},
		{"aggregates alone", "aggregate=qty:sum,qty:max", filter.ParamAggregate, observe.StageGroups},
	}
	unbounded := newBatches(t, p)
	list := func(t *testing.T, r *quarry.Resource[batch], query string) (*filter.Page[batch], error) {
		t.Helper()
		values, err := url.ParseQuery(query)
		require.NoError(t, err)
		req, err := r.Table().ParseList(values)
		require.NoError(t, err)
		page, err := r.List(t.Context(), req, scope)
		return page, err
	}
	for _, tt := range requests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := list(t, unbounded, tt.query)
			require.NoError(t, err)
			for _, bound := range []int64{population, population + 1} {
				got, err := list(t, newBatches(t, p, quarry.MaxAggregatedRows(bound)), tt.query)
				require.NoError(t, err)
				assert.Equal(t, want.Facets, got.Facets, "a bound of %d", bound)
				assert.Equal(t, want.Groups, got.Groups, "a bound of %d", bound)
			}
			for _, bound := range []int64{1, 3, population - 1} {
				r := newBatches(t, p, quarry.MaxAggregatedRows(bound))
				for _, query := range []string{tt.query, tt.query + "&page_size=0"} {
					rec.Take(t)
					_, err := list(t, r, query)
					refusedPast(t, err, tt.parameter, bound)
					stages := rec.Take(t)
					failed := stages[len(stages)-1]
					assert.Equal(t, tt.stage, failed.Name, "nothing runs after the refusal")
					require.Error(t, failed.Err)
				}

				values, err := url.ParseQuery(tt.query)
				require.NoError(t, err)
				req, err := r.Table().ParseList(values)
				require.NoError(t, err)
				plan, err := quarryplan.List(r.Table(), req, scope)
				require.NoError(t, err)
				if tt.stage == observe.StageFacets {
					assert.Equal(t, bound+1, aggregatedRows(t, db, plan.Facets.SQL, plan.Facets.Args))
					continue
				}
				assert.Equal(t, bound+1, aggregatedRows(t, db, plan.Groups.SQL, plan.Groups.Args))
			}
		})
	}

	bounded := newBatches(t, p, quarry.MaxAggregatedRows(3))
	t.Run("a filter narrows a list within the bound", func(t *testing.T) {
		page, err := list(t, bounded, "facets=state&state=open&group_by=state")
		require.NoError(t, err)
		assert.Equal(t, map[string][]filter.FacetBucket{"state": {{Key: "open", Count: 3}}}, page.Facets)
		require.Len(t, page.Groups.Items, 1)
		assert.Equal(t, int64(3), page.Groups.Items[0].Count)
	})
	t.Run("a list that matches nothing", func(t *testing.T) {
		page, err := list(t, bounded, "facets=state,marks&state=none&aggregate=qty:sum")
		require.NoError(t, err)
		assert.Empty(t, page.Facets["state"])
		require.Len(t, page.Groups.Items, 1)
		assert.Zero(t, page.Groups.Items[0].Count)
	})
	t.Run("a facets request", func(t *testing.T) {
		req, err := bounded.Table().ParseFacets(url.Values{filter.ParamFacets: {"state"}})
		require.NoError(t, err)
		_, err = bounded.Table().Facets(t.Context(), req, scope)
		refusedPast(t, err, filter.ParamFacets, 3)
		query, err := quarryplan.Facets(bounded.Table(), req, scope)
		require.NoError(t, err)
		assert.Equal(t, int64(4), aggregatedRows(t, db, query.SQL, query.Args))
	})
	t.Run("the server's own list and typed query", func(t *testing.T) {
		req, err := bounded.Table().ParseServerList(quarry.ListInput{Facets: []string{"state"}})
		require.NoError(t, err)
		_, err = bounded.List(t.Context(), req, scope)
		refusedPast(t, err, filter.ParamFacets, 3)
		_, err = bounded.Query().Facet(t.Context(), scope, client.FacetField[batch, string]("state"))
		refusedPast(t, err, filter.ParamFacets, 3)
	})
	t.Run("the list route", func(t *testing.T) {
		routes, err := exchange.Routes(bounded, func(context.Context, exchange.Request) (quarry.Scope, error) {
			return scope, nil
		})
		require.NoError(t, err)
		res := kit.ServeRoute(t, routes, "", exchange.Request{Method: http.MethodGet, Query: url.Values{filter.ParamFacets: {"state"}}})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status)
		body, err := json.Marshal(res.Body)
		require.NoError(t, err)
		assert.Contains(t, string(body), `"code":"E2061"`)
		assert.Contains(t, string(body), `"limit":3`)
	})
}

// refusedPast asserts err is the refusal of a list whose parameter
// aggregates more than bound rows.
func refusedPast(t *testing.T, err error, parameter string, bound int64) {
	t.Helper()
	var refused *quarryerr.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, quarryerr.CodeQueryTooExpensive.String(), refused.Code)
	assert.Equal(t, parameter, refused.Details[quarryerr.DetailParameter])
	assert.EqualValues(t, bound, refused.Details[quarryerr.DetailLimit])
}

// A resource declared with no bound of its totals counts at most
// quarry.DefaultTotalsUpTo rows for a request: one row fewer is the exact
// total, and the bound or more is the bound, as at least that many.
// TotalsUnbounded counts every row. A count of no request, and one UpTo
// the largest int64, count every row whatever the resource declares.
func totalsBoundedByDefault(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		batches, labels := batchTables()
		b.Create(t, db, batches, labels)
		const stored = quarry.DefaultTotalsUpTo + 1
		// The first two rows are of states of their own, so a filter on one
		// or both leaves 10,000 or 9,999.
		_, err := db.ExecContext(t.Context(), fmt.Sprintf(`INSERT INTO batches (id, tenant_id, state, qty)
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
			SELECT 'b' || CAST(i AS TEXT), 't1', CASE i WHEN 1 THEN 'first' WHEN 2 THEN 'second' ELSE 'rest' END, i FROM n`, stored))
		require.NoError(t, err)

		scope := quarry.Scope{Tenant: "t1"}
		counted := quarry.ExactBelow(math.MaxInt64)
		const (
			all      = ""
			butOne   = `{"state":{"$ne":"first"}}`
			butTwo   = `{"state":{"$nin":["first","second"]}}`
			bound    = int64(quarry.DefaultTotalsUpTo)
			everyRow = int64(stored)
		)
		byDefault := newBatches(t, p)
		whole := newBatches(t, p, quarry.TotalsUnbounded())
		for _, tt := range []struct {
			name   string
			r      *quarry.Resource[batch]
			filter string
			want   quarry.RowCount
		}{
			{"past the default bound", byDefault, all, quarry.RowCount{N: bound, AtLeast: true}},
			{"at the default bound", byDefault, butOne, quarry.RowCount{N: bound, AtLeast: true}},
			{"below the default bound", byDefault, butTwo, quarry.RowCount{N: bound - 1}},
			{"unbounded", whole, all, quarry.RowCount{N: everyRow}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				for _, total := range []filter.Total{filter.TotalExact, filter.TotalEstimated} {
					q := url.Values{filter.ParamIncludeTotal: {string(total)}, filter.ParamPageSize: {"1"}}
					if tt.filter != "" {
						q.Set(filter.ParamFilter, tt.filter)
					}
					req, err := tt.r.Table().ParseList(q)
					require.NoError(t, err)
					page, err := tt.r.List(t.Context(), req, scope, counted)
					require.NoError(t, err)
					require.NotNil(t, page.PageInfo.TotalCount)
					got := quarry.RowCount{N: *page.PageInfo.TotalCount, AtLeast: page.PageInfo.TotalCountAtLeast}
					assert.Equal(t, tt.want, got, "a list's %s total", total)
				}
			})
		}

		t.Run("the server's own counts", func(t *testing.T) {
			every := quarry.RowCount{N: everyRow}
			count, err := byDefault.Table().Count(t.Context(), nil, scope)
			require.NoError(t, err)
			assert.Equal(t, every, count, "a count of no request")
			req, err := byDefault.Table().ParseList(url.Values{})
			require.NoError(t, err)
			count, err = byDefault.Table().Count(t.Context(), req, scope, quarry.UpTo(math.MaxInt64))
			require.NoError(t, err)
			assert.Equal(t, every, count, "a parsed request's, up to every row")
			count, err = byDefault.Query().Count(t.Context(), scope)
			require.NoError(t, err)
			assert.Equal(t, quarry.RowCount{N: bound, AtLeast: true}, count, "a typed query's is a request's")
		})
	})
}
