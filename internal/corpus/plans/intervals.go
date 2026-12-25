//go:build integration

package plans

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/intervalgrid"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/rowtype"
)

// intervalIndexes are the indexes the providers' READMEs advise for an
// interval column and an interval array of table: an index on the
// expression a filter compares, which on PostgreSQL is the bare column.
func intervalIndexes(engine kit.Kind, table string) []string {
	var statements []string
	switch engine {
	case kit.SQLite:
		statements = []string{
			"CREATE INDEX " + table + "_retention ON " + table + " (parse_interval_key(retention))",
		}
	case kit.Postgres:
		statements = []string{
			"CREATE INDEX " + table + "_retention ON " + table + " (retention)",
			"CREATE INDEX " + table + "_spans ON " + table + " USING GIN (spans)",
		}
	case kit.Cockroach:
		statements = []string{
			"CREATE INDEX " + table + "_retention ON " + table + " ((retention::DECIMAL))",
			"CREATE INVERTED INDEX " + table + "_spans ON " + table + " ((spans::DECIMAL[]))",
		}
	}
	return statements
}

// analyzeStatement is the statement that gathers table's statistics.
func analyzeStatement(engine kit.Kind, table string) string {
	if engine == kit.SQLite {
		return "ANALYZE"
	}
	statement := "ANALYZE " + table
	return statement
}

// intervalGridLayout is a table of intervalgrid.Sample's rows and the
// indexes on it.
type intervalGridLayout struct {
	name    string
	indexes func(table string) []string
}

// intervalGridLayouts are the tables the grid's rows are read from on
// engine: indexed as the README advises, and on CockroachDB also indexed
// on the bare columns, where CockroachDB's own = would read them, and not
// indexed at all.
func intervalGridLayouts(engine kit.Kind) []intervalGridLayout {
	advised := func(table string) []string {
		indexes := intervalIndexes(engine, table)
		return indexes
	}
	switch engine {
	case kit.Cockroach:
		layouts := []intervalGridLayout{
			{name: "expression indexes", indexes: advised},
			{name: "bare column indexes", indexes: func(table string) []string {
				statements := []string{
					"CREATE INDEX " + table + "_retention ON " + table + " (retention)",
					"CREATE INVERTED INDEX " + table + "_spans ON " + table + " (spans)",
				}
				return statements
			}},
			{name: "scan", indexes: func(string) []string { return nil }},
		}
		return layouts
	}
	layouts := []intervalGridLayout{{name: "advised indexes", indexes: advised}}
	return layouts
}

// intervalGridSQL holds every provider's interval equality to PostgreSQL's
// over intervalgrid.Sample: every value of the pairs CockroachDB's own =
// calls unequal, and a stride of the grid's others. Row i stores value i
// as its retention and, with value i+1, as its spans. Each value's
// canonical text selects by $eq, and with its neighbours by $in, the rows
// whose retention intervalgrid.CmpValue, PostgreSQL's interval_cmp_value,
// equates with it, and by $contains, alone and with the next value, the
// rows whose spans hold each; on PostgreSQL its native = pairs the rows
// the reference pairs. On CockroachDB the rows are read through the
// expression indexes, through indexes on the bare columns, and by a scan.
func intervalGridSQL(t *testing.T, engine kit.Engine) {
	sample, err := intervalgrid.Sample()
	require.NoError(t, err)
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		for i, layout := range intervalGridLayouts(b.Engine) {
			t.Run(layout.name, func(t *testing.T) {
				table := kit.NetworkEventTable()
				table.Name = fmt.Sprintf("interval_grid_%d", i)
				b.Create(t, db, table)
				b.Insert(t, db, table, intervalGridRows(sample)...)
				statements := append(layout.indexes(table.Name), analyzeStatement(b.Engine, table.Name))
				dbtest.Exec(t, db, statements...)
				resource := quarry.MustNew[quarrytest.NetworkEvent](provider, table.Name)
				runIntervalGrid(t, b, db, resource, sample)
			})
		}
	})
}

// intervalGridSetSize is how many values one $in of the grid lists.
const intervalGridSetSize = 20

// intervalGridID is the id of the row holding sample value i.
func intervalGridID(i int) string {
	id := fmt.Sprintf("%04d", i)
	return id
}

// intervalGridRows are the network_events rows of sample: row i's
// retention value i, its spans values i and i+1.
func intervalGridRows(sample []rowtype.Interval) [][]any {
	rows := make([][]any, len(sample))
	for i, iv := range sample {
		next := sample[(i+1)%len(sample)]
		rows[i] = []any{intervalGridID(i), nil, iv, nil, nil, nil, []string(nil), []string{iv.String(), next.String()}}
	}
	return rows
}

func runIntervalGrid(t *testing.T, b kit.SQLBackend, db *sql.DB, resource *quarry.Resource[quarrytest.NetworkEvent], sample []rowtype.Interval) {
	t.Helper()
	n := len(sample)
	values := make([]string, n)
	for i, iv := range sample {
		values[i] = intervalgrid.CmpValue(iv).String()
	}
	spans := func(i int) []string {
		held := []string{values[i], values[(i+1)%n]}
		return held
	}
	rowsWhere := func(holds func(i int) bool) []string {
		var ids []string
		for i := range n {
			if holds(i) {
				ids = append(ids, intervalGridID(i))
			}
		}
		return ids
	}
	query := b.FilterIDs(t, db, resource.Table().FilterSchema())
	selected := func(t *testing.T, field string, operand any) []string {
		t.Helper()
		body, err := json.Marshal(map[string]any{field: operand})
		require.NoError(t, err)
		f, err := resource.Table().ParseRequestFilter(url.Values{filter.ParamFilter: {string(body)}})
		require.NoError(t, err, "%s", body)
		ids, err := query(t, f)
		require.NoError(t, err, "%s", body)
		slices.Sort(ids)
		return ids
	}

	t.Run("$eq", func(t *testing.T) {
		for j, iv := range sample {
			want := rowsWhere(func(i int) bool {
				equal := values[i] == values[j]
				return equal
			})
			assert.Equal(t, want, selected(t, "retention", iv.String()), "%s", iv)
		}
	})
	t.Run("$in", func(t *testing.T) {
		for start := 0; start < n; start += intervalGridSetSize {
			listed := map[string]bool{}
			var texts []string
			for j := start; j < min(start+intervalGridSetSize, n); j++ {
				listed[values[j]] = true
				texts = append(texts, sample[j].String())
			}
			want := rowsWhere(func(i int) bool {
				in := listed[values[i]]
				return in
			})
			assert.Equal(t, want, selected(t, "retention", map[string]any{"$in": texts}), "%v", texts)
		}
	})
	t.Run("$contains", func(t *testing.T) {
		for j, iv := range sample {
			want := rowsWhere(func(i int) bool {
				contains := slices.Contains(spans(i), values[j])
				return contains
			})
			assert.Equal(t, want, selected(t, "spans", map[string]any{"$contains": []string{iv.String()}}), "%s", iv)
		}
		for j := 0; j < n; j += 10 {
			k := (j + 1) % n
			want := rowsWhere(func(i int) bool {
				contains := slices.Contains(spans(i), values[j]) && slices.Contains(spans(i), values[k])
				return contains
			})
			texts := []string{sample[j].String(), sample[k].String()}
			assert.Equal(t, want, selected(t, "spans", map[string]any{"$contains": texts}), "%v", texts)
		}
	})

	if b.Engine != kit.Postgres {
		return
	}
	t.Run("the reference is PostgreSQL's =", func(t *testing.T) {
		table := resource.Table().FilterSchema().Name
		native := dbtest.QueryRows[string](t, db, "SELECT a.id || ' ' || b.id FROM "+table+" AS a JOIN "+table+" AS b ON a.retention = b.retention")
		slices.Sort(native)
		byValue := map[string][]string{}
		for i := range n {
			byValue[values[i]] = append(byValue[values[i]], intervalGridID(i))
		}
		var want []string
		for _, ids := range byValue {
			for _, left := range ids {
				for _, right := range ids {
					want = append(want, left+" "+right)
				}
			}
		}
		slices.Sort(want)
		assert.Equal(t, want, native)
	})
}

// intervalPlans: the indexes intervalIndexes advises serve an interval
// filter's equality on each SQL engine: $eq and $in through the retention
// index, and on PostgreSQL and CockroachDB $contains through the spans
// index. A statement's custom plan reads through them, and so does the
// plan cache's plan under the default plan_cache_mode (auto) and under
// force_generic_plan, but for CockroachDB's generic plan of $in and
// $contains, which constrains no index by a parameter's = ANY or @> and
// reads the table whole. The budgets judge each plan's structure — the
// indexes it reads, no table read whole, no sort — and never its row
// counts, which EXPLAIN rounds per loop.
func intervalPlans(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		table := kit.NetworkEventTable()
		table.Name = "interval_plans"
		b.Create(t, db, table)
		fill := "INSERT INTO interval_plans (id, retention, spans) SELECT n::TEXT, (1 + n % 997) * INTERVAL '1 day', " +
			"ARRAY[(1 + n % 1009) * INTERVAL '1 hour', (1 + n % 13) * INTERVAL '1 month'] FROM generate_series(1, 20000) AS n"
		if b.Engine == kit.SQLite {
			fill = "INSERT INTO interval_plans (id, retention, spans) WITH RECURSIVE g(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM g WHERE n < 20000) " +
				"SELECT n, 'P' || (1 + n % 997) || 'D', json_array('PT' || (1 + n % 1009) || 'H', 'P' || (1 + n % 13) || 'M') FROM g"
		}
		statements := append([]string{fill}, intervalIndexes(b.Engine, table.Name)...)
		dbtest.Exec(t, db, append(statements, analyzeStatement(b.Engine, table.Name))...)
		resource := quarry.MustNew[quarrytest.NetworkEvent](provider, table.Name)
		// The plan cache's plan as each plan_cache_mode picks it; SQLite
		// has none.
		type planMode struct {
			name string
			x    wlExplainer
		}
		x := newExplainer(t, engine, db)
		modes := []planMode{{"generic", x.forcingGeneric()}}
		if b.Engine != kit.SQLite {
			modes = append(modes, planMode{"auto", x})
		}

		retention := intervalPlanBudget(table.Name + "_retention")
		var scansWhole *wlBudget
		if b.Engine == kit.Cockroach {
			whole := wlBudget{
				full:      map[string]string{table.Name: "CockroachDB's generic plan constrains no index by a parameter's = ANY or @>"},
				estimates: retention.estimates,
			}
			scansWhole = &whole
		}
		for _, st := range []struct {
			name, filter string
			budget       wlBudget
			// generic is the budget of the generic plan force_generic_plan
			// runs, where it differs.
			generic *wlBudget
		}{
			{name: "eq", filter: `{"retention":"P30D"}`, budget: retention},
			{name: "in", filter: `{"retention":{"$in":["P30D","PT720H","P2D"]}}`, budget: retention, generic: scansWhole},
			{name: "contains", filter: `{"spans":{"$contains":["PT5H"]}}`, budget: intervalPlanBudget(table.Name + "_spans"), generic: scansWhole},
		} {
			t.Run(st.name, func(t *testing.T) {
				if st.name == "contains" && b.Engine == kit.SQLite {
					t.Skip("SQLite holds an array as JSON text, which no index reads")
				}
				f, err := resource.Table().ParseRequestFilter(url.Values{filter.ParamFilter: {st.filter}})
				require.NoError(t, err)
				res, err := filtersql.NewSQLBuilder(resource.Table().FilterSchema(), b.Dialect).Build(f.AST())
				require.NoError(t, err)
				query := "SELECT id FROM " + table.Name + " WHERE " + res.Where
				for _, mode := range modes {
					plans := mode.x.plans(t, query, res.Args)
					if mode.name == "generic" && b.Engine != kit.SQLite {
						require.Contains(t, plans, "cached-generic", "the generic plan is read")
					}
					for kind, plan := range plans {
						label := mode.name + "-" + kind
						mode.x.keep(t, t.Name(), st.name, label, plan)
						budget := st.budget
						if mode.name == "generic" && plan.generic && st.generic != nil {
							budget = *st.generic
						}
						budget.judge(t, label, plan)
					}
				}
			})
		}
	})
}

// intervalPlanBudget is a plan's budget that reads through index, reads no
// table whole and sorts nothing, its estimates unjudged.
func intervalPlanBudget(index string) wlBudget {
	budget := wlBudget{indexes: []string{index}, estimates: "the plan's structure is judged, not its row counts"}
	return budget
}

// skipUnchangedIntervalsCompareStoredText: a filter compares intervals by
// value, but SkipUnchanged compares what the row stores, so P30D over a
// stored P1M — one value, other fields — writes the row, scalar and array
// alike, and the row holds 30 days after.
func skipUnchangedIntervalsCompareStoredText(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		table := kit.NetworkEventTable()
		b.Load(t, db, table, [][]any{{"a", rowtype.LocalTime("10:00:00"), rowtype.Interval{Months: 1}, nil, nil, nil, []string(nil), []string{"P1M"}}})
		resource := quarry.MustNew[quarrytest.NetworkEvent](provider, "network_events")
		apply := func(body string) quarry.UpdateResult[quarrytest.NetworkEvent] {
			t.Helper()
			p, err := resource.Table().ParseMergePatch([]byte(body))
			require.NoError(t, err)
			res, err := kit.ApplyUpdate(t, resource, false, p, quarry.ByID("a"), quarry.Scope{}, quarry.SkipUnchanged())
			require.NoError(t, err, body)
			return res
		}

		res := apply(`{"retention":"P30D"}`)
		require.Len(t, res.Changed, 1, "P30D is P1M's value in other fields")
		assert.Empty(t, res.Unchanged)
		wire, err := json.Marshal(res.Changed[0])
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"a","at":"10:00:00","retention":"P30D","actor_ip":null,"network":null,"device":null,"allowed_ips":null,"spans":["P1M"]}`, string(wire))

		res = apply(`{"spans":["P30D"]}`)
		require.Len(t, res.Changed, 1, "an array element compares as a scalar does")
		assert.Equal(t, []rowtype.Interval{{Days: 30}}, res.Changed[0].Spans)

		res = apply(`{"retention":"P30D","spans":["P30D"]}`)
		assert.Empty(t, res.Changed, "the row holds what the patch writes")
		require.Len(t, res.Unchanged, 1)

		// PostgreSQL's and CockroachDB's default IntervalStyle writes the
		// stored fields; SQLite holds the canonical text.
		read := "retention::text"
		want := "30 days"
		if b.Engine == kit.SQLite {
			read = "retention"
			want = "P30D"
		}
		var stored string
		err = db.QueryRowContext(t.Context(), "SELECT "+read+" FROM network_events WHERE id = "+b.Dialect.Placeholder(1), "a").Scan(&stored)
		require.NoError(t, err)
		assert.Equal(t, want, stored)
	})
}
