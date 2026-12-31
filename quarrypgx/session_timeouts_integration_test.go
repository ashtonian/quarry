//go:build integration

package quarrypgx_test

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

// timeouts are the server's bounds on a session of pool, as it reports them.
func timeouts(t *testing.T, ctx context.Context, pool *pgxpool.Pool) [2]string {
	t.Helper()
	var shown [2]string
	for i, parameter := range []string{"statement_timeout", "idle_in_transaction_session_timeout"} {
		err := pool.QueryRow(ctx, "SHOW "+parameter).Scan(&shown[i])
		require.NoError(t, err)
	}
	return shown
}

// The two session timeouts are set on every connection of the writer's pool and
// the reader's.
func TestOpen_SetsTheSessionTimeoutsOnBothPools(t *testing.T) {
	ctx := pgtest.Context(t)
	dsn := serverDSN(t)
	cfg := configOn(t, dsn)
	cfg.Reader.DSN = dsn
	cfg.StatementTimeout = 6 * time.Second
	cfg.IdleInTransactionSessionTimeout = 7 * time.Second
	opened, err := quarrypgx.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	want := [2]string{"6s", "7s"}
	assert.Equal(t, want, timeouts(t, ctx, opened.Pool()))
	assert.Equal(t, want, timeouts(t, ctx, opened.Reader()))
}

// A provider that sets neither leaves a connection the server's own, directly
// and behind a PgBouncer that tracks neither parameter, whichever its pool mode.
// Such a PgBouncer refuses a connection that sends one.
func TestOpen_LeavesTheServersOwnSessionTimeouts(t *testing.T) {
	for _, tc := range []struct{ name, bouncer string }{
		{"directly", ""},
		{"behind PgBouncer in transaction mode", pgtest.PgBouncerTransactionDSNEnv},
		{"behind PgBouncer in statement mode", pgtest.PgBouncerStatementDSNEnv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := pgtest.Context(t)
			server := pgtest.PostgresPoolConfig(t)
			dsn := server.ConnString()
			if tc.bouncer != "" {
				db := pgtest.PgBouncer(t, tc.bouncer)
				server = db.Direct
				dsn = databaseDSN(t, db.Bouncer)
			}
			plain, err := pgxpool.NewWithConfig(ctx, server)
			require.NoError(t, err)
			t.Cleanup(plain.Close)
			want := timeouts(t, ctx, plain)

			cfg := configOn(t, dsn)
			opened, err := quarrypgx.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			assert.Equal(t, want, timeouts(t, ctx, opened.Pool()))

			if tc.bouncer == "" {
				return
			}
			cfg.StatementTimeout = 6 * time.Second
			_, err = quarrypgx.Open(ctx, cfg)
			require.ErrorContains(t, err, "unsupported startup parameter: statement_timeout")
		})
	}
}

// databaseDSN is config's connection string naming the database config does.
func databaseDSN(t *testing.T, config *pgxpool.Config) string {
	t.Helper()
	dsn, err := url.Parse(config.ConnString())
	require.NoError(t, err)
	dsn.Path = "/" + config.ConnConfig.Database
	named := dsn.String()
	return named
}

// The server cancels a statement that runs past statement_timeout, here an
// update waiting for a row another transaction holds: it fails naming its
// statement, nothing retries it, and the pool serves the next request.
func TestStatementTimeout_FailsTheStatement(t *testing.T) {
	ctx := pgtest.Context(t)
	cfg := configOn(t, serverDSN(t))
	cfg.StatementTimeout = 200 * time.Millisecond
	cfg.MaxAttempts = 3
	opened, err := quarrypgx.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	_, err = opened.Pool().Exec(ctx, `CREATE TABLE notes (id text PRIMARY KEY, body text NOT NULL)`)
	require.NoError(t, err)
	_, err = opened.Pool().Exec(ctx, `INSERT INTO notes VALUES ('n1', 'first')`)
	require.NoError(t, err)
	holder, err := opened.Pool().Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = holder.Rollback(context.WithoutCancel(ctx)) })
	_, err = holder.Exec(ctx, `SELECT 1 FROM notes WHERE id = 'n1' FOR UPDATE`)
	require.NoError(t, err)

	notes := quarry.MustNew[note](opened.Provider(), "notes")
	edit, err := notes.Table().ParseMergePatch([]byte(`{"body":"edited"}`))
	require.NoError(t, err)
	_, err = notes.Update(ctx, edit, quarry.ByID("n1"), quarry.Scope{})
	var statement *quarryerr.StatementError
	require.ErrorAs(t, err, &statement)
	assert.Equal(t, "notes", statement.Table)
	assert.Equal(t, "owner", statement.Statement)
	var refusal *pgconn.PgError
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, "57014", refusal.Code)

	require.NoError(t, holder.Rollback(ctx))
	res, err := notes.Update(ctx, edit, quarry.ByID("n1"), quarry.Scope{})
	require.NoError(t, err)
	assert.Len(t, res.Changed, 1)
}
