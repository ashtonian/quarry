//go:build integration

package kit

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// IncludeRows runs q on db and reads its rows.
func IncludeRows(t *testing.T, db *sql.DB, q filtersql.IncludeQuery) filter.IncludeRows {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), q.SQL, q.Args...)
	require.NoError(t, err, q.SQL)
	defer func() { require.NoError(t, rows.Close()) }()
	res, err := q.Scan(rows)
	require.NoError(t, err, q.SQL)
	require.NoError(t, rows.Err())
	return res
}

func ComputedInt(t *testing.T, v any) int64 {
	t.Helper()
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		count := int64(n)
		return count
	}
	require.Fail(t, fmt.Sprintf("not an integer: %T %v", v, v))
	return 0
}

// ReadRows is every row of r's table, keyed by id, in key order, as a
// SELECT of r's columns scans them.
func ReadRows[T any](t *testing.T, b SQLBackend, r *quarry.Resource[T], table string) []T {
	t.Helper()
	rows, err := ReadAll(t, b, r, table)
	require.NoError(t, err)
	return rows
}

// ReadAll is ReadRows with the read's error.
func ReadAll[T any](t *testing.T, b SQLBackend, r *quarry.Resource[T], table string) ([]T, error) {
	t.Helper()
	query, err := quarryplan.QueryStatement(t.Context(), r, quarryplan.Statement{SQL: `SELECT ` + quarrytest.JoinColumns(quarryplan.Columns(r.Table())) + ` FROM ` + b.Dialect.QuoteIdent(table) + ` ORDER BY "id"`})
	return query, err
}

func AsInt64(t *testing.T, v any) int64 {
	t.Helper()
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		count := int64(n)
		return count
	case int:
		count := int64(n)
		return count
	}
	require.Fail(t, fmt.Sprintf("not an integer: %T %v", v, v))
	return 0
}

func NormalizeInts(t *testing.T, rows [][]any) [][]any {
	t.Helper()
	for _, row := range rows {
		for i, v := range row {
			row[i] = AsInt64(t, v)
		}
	}
	return rows
}

// RowKeys are rows' keys (Table.Key), in the rows' order.
func RowKeys[T any](r *quarry.Resource[T], rows []T) ([]quarry.Key, error) {
	keys := make([]quarry.Key, len(rows))
	for i, row := range rows {
		key, err := r.Table().Key(row)
		if err != nil {
			return nil, err
		}
		keys[i] = key
	}
	return keys, nil
}
