//go:build integration

package walks

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// readPage reads columns of the page res is of table's rows, both ways a
// statement takes it: appended to a SELECT … FROM of its own
// (ListResult.Fragment), and after its SELECT list (ListResult.From). They
// answer with the same rows in the same order, each known by its id, and a walk
// continues from From's, as a resource's does.
func readPage[T, K any](t *testing.T, db *sql.DB, columns, table string, res *filtersql.ListResult, id func(T) K, scan func(rows *sql.Rows) (T, error)) []T {
	t.Helper()
	read := func(from string) []T {
		statement := "SELECT " + columns + " " + from
		rows, err := db.QueryContext(t.Context(), statement, res.Args...)
		require.NoError(t, err, statement)
		defer func() { require.NoError(t, rows.Close()) }()
		var items []T
		for rows.Next() {
			item, err := scan(rows)
			require.NoError(t, err)
			items = append(items, item)
		}
		require.NoError(t, rows.Err())
		return items
	}
	appended := read("FROM " + table + " " + res.Fragment)
	page := read(res.From)
	assert.Equal(t, quarrytest.ItemIDs(appended, id), quarrytest.ItemIDs(page, id), "From reads Fragment's rows: %s", res.From)
	return page
}

// everyRow is a page of every row of table, by id.
func everyRow(table string) *filtersql.ListResult {
	order := "ORDER BY " + table + ".id"
	every := &filtersql.ListResult{Fragment: order, From: "FROM " + table + " " + order}
	return every
}

// computedPageRow is a row whose parity is its rank's, computed.
type computedPageRow struct {
	ID     int64  `json:"id"     db:"id"     quarry:"filter,sort"`
	Rank   *int64 `json:"rank"   db:"rank"   quarry:"filter,sort"`
	Parity *int64 `json:"parity" db:"parity" quarry:"filter,sort"`
}

// A computed column may read what the table alone has, a system column, and
// the list that selects it and the sort that orders by it walk every page: a
// page past a cursor reads its rows by range, and the ranges' rows do not have
// that column.
func computedColumnsWalk(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "computed_pages", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("id").Required(), kit.Column[*int64]("rank"),
		}}, [][]any{
			{int64(1), int64(1)}, {int64(2), int64(2)}, {int64(3), nil}, {int64(4), int64(4)}, {int64(5), int64(1)},
			{int64(6), nil}, {int64(7), int64(2)}, {int64(8), int64(3)}, {int64(9), nil},
		})
		system := map[kit.Kind]string{
			kit.SQLite:    `"computed_pages".rowid`,
			kit.Postgres:  `CAST("computed_pages".xmin AS TEXT)`,
			kit.Cockroach: `"computed_pages".crdb_internal_mvcc_timestamp`,
		}
		r := quarry.MustNew[computedPageRow](p, "computed_pages",
			quarry.ReadExpr("parity", quarry.SQL("CASE WHEN "+system[b.Engine]+" IS NOT NULL THEN rank % 2 END")))
		w := kit.ResourceWalk(r, func(row computedPageRow) int64 { return row.ID })
		for _, tt := range []struct {
			sort string
			want []int64
		}{
			{"rank", []int64{1, 5, 2, 7, 8, 4, 3, 6, 9}},
			{"-rank,id", []int64{3, 6, 9, 4, 8, 2, 7, 1, 5}},
			{"parity,-id", []int64{7, 4, 2, 8, 5, 1, 9, 6, 3}},
			{"-parity,rank,-id", []int64{9, 6, 3, 5, 1, 8, 7, 2, 4}},
		} {
			t.Run(tt.sort, func(t *testing.T) { w.Check(t, tt.sort, tt.want) })
		}
	})
}
