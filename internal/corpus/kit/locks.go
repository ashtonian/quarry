//go:build integration

package kit

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// AwaitRowLockWaiter returns once a statement on db's database waits for a
// row lock: on PostgreSQL a backend waiting on a lock (pg_stat_activity),
// on CockroachDB a lock of table not yet granted
// (crdb_internal.cluster_locks).
func AwaitRowLockWaiter(t *testing.T, b SQLBackend, db *sql.DB, table string) {
	t.Helper()
	query := `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
	var args []any
	if b.Engine == Cockroach {
		query = `SELECT count(*) FROM crdb_internal.cluster_locks WHERE database_name = current_database() AND table_name = $1 AND NOT granted`
		args = append(args, table)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for {
		var waiting int
		err := db.QueryRowContext(ctx, query, args...).Scan(&waiting)
		require.NoError(t, err)
		if waiting > 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no statement waits for a row lock of %s: %v", table, ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}
