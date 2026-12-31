//go:build integration

package plans

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/quarryplan"
)

// narrowRow is a row of a table whose key, bucket and price are of the width
// its name says.
type narrowRow struct {
	ID     int64   `json:"id"     db:"id"     quarry:"filter,sort"`
	Bucket int64   `json:"bucket" db:"bucket" quarry:"filter,sort"`
	Price  float64 `json:"price"  db:"price"  quarry:"filter,sort"`
}

// narrowNumberPlans: a statement that compares a number with a narrow column
// reads it as one does a column of the number's own width: the same indexes, and
// the same sorts, by the custom plan and by the generic one. On PostgreSQL each
// reads through the column's index.
func narrowNumberPlans(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		const wide = "narrow_plans_8"
		tables := []struct{ name, integer, float string }{
			{"narrow_plans_2", "int2", "float4"},
			{"narrow_plans_4", "int4", "float4"},
			{wide, "int8", "float8"},
		}
		for _, table := range tables {
			dbtest.Exec(t, db,
				"CREATE TABLE "+table.name+" (id "+table.integer+" PRIMARY KEY, bucket "+table.integer+" NOT NULL, price "+table.float+" NOT NULL)",
				"INSERT INTO "+table.name+" SELECT n, n % 10, n % 10 FROM generate_series(1, 30000) AS n",
				"CREATE INDEX "+table.name+"_bucket ON "+table.name+" (bucket, id)",
				"CREATE INDEX "+table.name+"_price ON "+table.name+" (price, id)",
				analyzeStatement(b.Engine, table.name))
		}
		resources := map[string]*quarry.Resource[narrowRow]{}
		for _, table := range tables {
			resources[table.name] = quarry.MustNew[narrowRow](p, table.name)
		}
		require.NoError(t, p.Check(t.Context()))
		x := newExplainer(t, engine, db)
		list := func(query url.Values) func(t *testing.T, table *quarry.Table) quarryplan.Statement {
			compiled := func(t *testing.T, table *quarry.Table) quarryplan.Statement {
				t.Helper()
				query.Set(filter.ParamPageSize, "20")
				req, err := table.ParseList(query)
				require.NoError(t, err)
				plan, err := quarryplan.List(table, req, quarry.Scope{})
				require.NoError(t, err)
				return plan.Page
			}
			return compiled
		}
		at := func(name string, value any) filter.CursorField {
			field := filter.CursorField{Name: name, Value: value, Direction: filter.SortAsc}
			return field
		}
		for _, tc := range []struct {
			name, index string
			compile     func(t *testing.T, table *quarry.Table) quarryplan.Statement
		}{
			{name: "a get", index: "_pkey", compile: func(t *testing.T, table *quarry.Table) quarryplan.Statement {
				t.Helper()
				plan, err := quarryplan.Get(table, nil, []quarry.Key{{int64(77)}}, quarry.Scope{})
				require.NoError(t, err)
				return *plan.Rows
			}},
			{name: "a set of keys", index: "_pkey", compile: func(t *testing.T, table *quarry.Table) quarryplan.Statement {
				t.Helper()
				plan, err := quarryplan.Get(table, nil, []quarry.Key{{int64(77)}, {int64(78)}}, quarry.Scope{})
				require.NoError(t, err)
				return *plan.Rows
			}},
			{name: "a range", index: "_pkey", compile: list(url.Values{filter.ParamFilter: {`{"id":{"$gt":29900}}`}, filter.ParamSort: {"id"}})},
			{name: "an equality", index: "_bucket", compile: list(url.Values{filter.ParamFilter: {`{"bucket":7}`}, filter.ParamSort: {"id"}})},
			{name: "a cursor", index: "_bucket", compile: list(url.Values{filter.ParamSort: {"bucket"},
				filter.ParamCursor: {kit.MintCursor(t, false, at("bucket", int64(5)), at("id", int64(500)))}})},
			{name: "an equality of floats", index: "_price", compile: list(url.Values{filter.ParamFilter: {`{"price":7}`}, filter.ParamSort: {"id"}})},
			{name: "a cursor of floats", index: "_price", compile: list(url.Values{filter.ParamSort: {"price"},
				filter.ParamCursor: {kit.MintCursor(t, false, at("price", 5.0), at("id", int64(500)))}})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				read := map[string]map[string]narrowReads{}
				for _, table := range tables {
					statement := tc.compile(t, resources[table.name].Table())
					read[table.name] = map[string]narrowReads{}
					for kind, plan := range x.forcingGeneric().plans(t, statement.SQL, statement.Args) {
						read[table.name][kind] = narrowReadsOf(plan, table.name)
						if b.Engine == kit.Postgres {
							budget := intervalPlanBudget(table.name + tc.index)
							budget.judge(t, table.name+" "+kind+" "+statement.SQL, plan)
						}
					}
				}
				for _, table := range tables {
					assert.Equal(t, read[wide], read[table.name], table.name)
				}
			})
		}
	})
}

// narrowReads is what a plan reads of its one table: the indexes, each without
// the table's name, whether it reads the table whole, and its sorts.
type narrowReads struct {
	indexes []string
	full    bool
	sorts   []string
}

func narrowReadsOf(plan wlPlan, table string) narrowReads {
	reads := narrowReads{sorts: plan.sorts}
	for _, scan := range plan.scans {
		index := strings.TrimPrefix(scan.index, table)
		reads.indexes = append(reads.indexes, index)
		reads.full = reads.full || scan.full
	}
	return reads
}
