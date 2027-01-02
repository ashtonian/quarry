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
	ctx := pgtest.Context(t)
	dsn := serverDSN(t)
	cfg := configOn(t, dsn)
	cfg.Reader.DSN = dsn
	cfg.StatementTimeout = 6 * time.Second
	cfg.IdleInTransactionSessionTimeout = 7 * time.Second
	cfg.LockTimeout = 2 * time.Second
	cfg.TransactionTimeout = 30 * time.Second
	opened, err := quarrypgx.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	want := [4]string{"6s", "7s", "2s", "30s"}
	assert.Equal(t, want, timeouts(t, ctx, opened.Pool()))
	assert.Equal(t, want, timeouts(t, ctx, opened.Reader()))
}

// A provider that sets none leaves a connection the server's own, directly
// and behind a PgBouncer that tracks none of them, whichever its pool mode.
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

// The server ends an update that waits for a row another transaction holds as
// whichever timeout is set runs out: the update fails naming its statement,
// nothing retries it, and the pool serves the next request. transaction_timeout
// ends its session too.
func TestSessionTimeouts_FailTheStatement(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*quarrypgx.Config, time.Duration)
		code string
	}{
		{"statement_timeout", func(cfg *quarrypgx.Config, d time.Duration) { cfg.StatementTimeout = d }, "57014"},
		{"lock_timeout", func(cfg *quarrypgx.Config, d time.Duration) { cfg.LockTimeout = d }, "55P03"},
		{"transaction_timeout", func(cfg *quarrypgx.Config, d time.Duration) { cfg.TransactionTimeout = d }, "25P04"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := pgtest.Context(t)
			dsn := serverDSN(t)
			unbounded, err := pgxpool.New(ctx, dsn)
			require.NoError(t, err)
			t.Cleanup(unbounded.Close)
			_, err = unbounded.Exec(ctx, `CREATE TABLE notes (id text PRIMARY KEY, body text NOT NULL)`)
			require.NoError(t, err)
			_, err = unbounded.Exec(ctx, `INSERT INTO notes VALUES ('n1', 'first')`)
			require.NoError(t, err)
			cfg := configOn(t, dsn)
			tc.set(&cfg, 200*time.Millisecond)
			cfg.MaxAttempts = 3
			opened, err := quarrypgx.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			holder, err := unbounded.Begin(ctx)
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
			assert.Equal(t, tc.code, refusal.Code)

			require.NoError(t, holder.Rollback(ctx))
			res, err := notes.Update(ctx, edit, quarry.ByID("n1"), quarry.Scope{})
			require.NoError(t, err)
			assert.Len(t, res.Changed, 1)
		})
	}
}

// A COMMIT that transaction_timeout ends in a deferred trigger ends the session
// with a FATAL, which does not say whether the commit took effect: the write is
// quarry.ErrCommitUnknown, and here kept nothing.
func TestTransactionTimeout_LeavesACommitUnknown(t *testing.T) {
	ctx := pgtest.Context(t)
	dsn := serverDSN(t)
	unbounded, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(unbounded.Close)
	for _, stmt := range []string{
		`CREATE TABLE notes (id text PRIMARY KEY, body text NOT NULL)`,
		`INSERT INTO notes VALUES ('n1', 'first')`,
		`CREATE FUNCTION sleep_at_commit() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				PERFORM pg_sleep(3600);
				RETURN NULL;
			END $$`,
		`CREATE CONSTRAINT TRIGGER sleep_at_commit AFTER UPDATE ON notes DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION sleep_at_commit()`,
	} {
		_, err = unbounded.Exec(ctx, stmt)
		require.NoError(t, err, stmt)
	}
	cfg := configOn(t, dsn)
	cfg.TransactionTimeout = 200 * time.Millisecond
	opened, err := quarrypgx.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })

	notes := quarry.MustNew[note](opened.Provider(), "notes")
	edit, err := notes.Table().ParseMergePatch([]byte(`{"body":"edited"}`))
	require.NoError(t, err)
	_, err = notes.Update(ctx, edit, quarry.ByID("n1"), quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrCommitUnknown)
	var refusal *pgconn.PgError
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, "25P04", refusal.Code)
	var body string
	err = unbounded.QueryRow(ctx, `SELECT body FROM notes WHERE id = 'n1'`).Scan(&body)
	require.NoError(t, err)
	assert.Equal(t, "first", body)
}
