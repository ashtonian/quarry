//go:build integration

package quarrycrdb_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrycrdb"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
	"github.com/ashtonian/quarry/quarryerr"
)

// timeouts are the server's bounds on a session of pool, as it reports them.
func timeouts(t *testing.T, ctx context.Context, pool *pgxpool.Pool) [4]string {
	t.Helper()
	var shown [4]string
	for i, parameter := range []string{"statement_timeout", "idle_in_transaction_session_timeout", "lock_timeout", "transaction_timeout"} {
		err := pool.QueryRow(ctx, "SHOW "+parameter).Scan(&shown[i])
		require.NoError(t, err)
	}
	return shown
}

// The four session timeouts are set on every connection of the writer's pool and
// the reader's.
func TestOpen_SetsTheSessionTimeoutsOnBothPools(t *testing.T) {
	ctx := crdbtest.Context(t)
	dsn := newLedger(t).cockroachDSN(t)
	cfg := configOn(t, dsn)
	cfg.Reader.DSN = dsn
	cfg.StatementTimeout = 6 * time.Second
	cfg.IdleInTransactionSessionTimeout = 7 * time.Second
	cfg.LockTimeout = 2 * time.Second
	cfg.TransactionTimeout = 30 * time.Second
	opened, err := quarrycrdb.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	want := [4]string{"6000", "7000", "2000", "30000"}
	assert.Equal(t, want, timeouts(t, ctx, opened.Pool()))
	assert.Equal(t, want, timeouts(t, ctx, opened.Reader()))
}

// A provider that sets none leaves a connection the cluster's own.
func TestOpen_LeavesTheClustersOwnSessionTimeouts(t *testing.T) {
	ctx := crdbtest.Context(t)
	opened, err := quarrycrdb.Open(ctx, configOn(t, newLedger(t).cockroachDSN(t)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	assert.Equal(t, timeouts(t, ctx, crdbtest.Pool(t)), timeouts(t, ctx, opened.Pool()))
}

// The cluster cancels an update that waits for a row another transaction holds
// as whichever timeout is set runs out: the update fails naming its statement,
// nothing retries it, and the pool serves the next request.
func TestSessionTimeouts_FailTheStatement(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*quarrycrdb.Config, time.Duration)
		code string
	}{
		{"statement_timeout", func(cfg *quarrycrdb.Config, d time.Duration) { cfg.StatementTimeout = d }, "57014"},
		{"lock_timeout", func(cfg *quarrycrdb.Config, d time.Duration) { cfg.LockTimeout = d }, "55P03"},
		{"transaction_timeout", func(cfg *quarrycrdb.Config, d time.Duration) { cfg.TransactionTimeout = d }, "57014"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := crdbtest.Context(t)
			l := newLedger(t)
			dsn := l.cockroachDSN(t)
			cfg := configOn(t, dsn)
			unbounded, err := quarrycrdb.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, unbounded.Close()) })
			tc.set(&cfg, 500*time.Millisecond)
			opened, err := quarrycrdb.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			accounts := quarry.MustNew[account](opened.Provider(), "accounts")
			require.NoError(t, opened.Provider().Check(ctx))
			holder, err := unbounded.Pool().Begin(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { _ = holder.Rollback(context.WithoutCancel(ctx)) })
			_, err = holder.Exec(ctx, `SELECT 1 FROM accounts WHERE id = 'a' FOR UPDATE`)
			require.NoError(t, err)

			edit, err := accounts.Table().ParseMergePatch([]byte(`{"balance":11}`))
			require.NoError(t, err)
			_, err = accounts.Update(ctx, edit, quarry.ByID("a"), quarry.Scope{})
			var statement *quarryerr.StatementError
			require.ErrorAs(t, err, &statement)
			assert.Equal(t, "accounts", statement.Table)
			assert.Equal(t, "owner", statement.Statement)
			var refusal *pgconn.PgError
			require.ErrorAs(t, err, &refusal)
			assert.Equal(t, tc.code, refusal.Code)

			require.NoError(t, holder.Rollback(ctx))
			res, err := accounts.Update(ctx, edit, quarry.ByID("a"), quarry.Scope{})
			require.NoError(t, err)
			assert.Len(t, res.Changed, 1)
		})
	}
}
