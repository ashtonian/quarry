//go:build integration

package observertest

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/pgxconn/pgxtest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrysql"
)

var postgresServer = pgxtest.NewServer(pgxtest.PostgresDSNEnv, pgxtest.RequirePostgresEnv, nil) //nolint:gochecknoglobals // one setup per test process for the server the tests share

// openObserved opens a fresh database as v asks, its provider told to observer.
type openObserved func(t testing.TB, v kit.Variant, observer observe.Observer) (*quarry.Provider, *sql.DB)

// engine is a database whose providers are each opened with the three
// observers, held to what the provider reported once the case is done.
func engine(kind kit.Kind, open openObserved) kit.Engine {
	e := kit.Engine{Kind: kind}
	e.Provider = func(t testing.TB, v kit.Variant) (*quarry.Provider, *sql.DB) {
		t.Helper()
		o := newObserved(t, v.Observer)
		p, db := open(t, v, o)
		t.Cleanup(func() { o.hold(t) })
		return p, db
	}
	return e
}

// honored fails t for what of v neither opener below reads.
func honored(t testing.TB, v kit.Variant) {
	t.Helper()
	v.Settle, v.Observer, v.Reader, v.MaxConns = 0, nil, false, 0
	require.Equal(t, kit.Variant{}, v, "the case asks for a variant this package opens")
}

// openSQLite opens a database in memory, or a file in WAL mode with a reader.
func openSQLite(t testing.TB, v kit.Variant, observer observe.Observer) (*quarry.Provider, *sql.DB) {
	t.Helper()
	honored(t, v)
	cfg := quarrysql.Config{SettleTimeout: v.Settle}
	if v.Reader {
		file := url.URL{Scheme: "file", Opaque: filepath.Join(t.TempDir(), "observed.db")}
		cfg.DSN = file.String()
		cfg.JournalMode = quarrysql.JournalModeWAL
		cfg.ReaderMaxOpenConns = 1
	}
	db, err := quarrysql.Open(t.Context(), cfg, quarrysql.Observer(observer))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	provider, handle := db.Provider(), db.DB()
	return provider, handle
}

// openPostgres opens a fresh schema of the PostgreSQL test server, and a pool
// of read-only sessions beside it for a reader.
func openPostgres(t testing.TB, v kit.Variant, observer observe.Observer) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := openPostgresWith(t, v, observer)
	return p, db
}

func openPostgresWith(t testing.TB, v kit.Variant, observer observe.Observer, opts ...quarrypgx.Option) (*quarry.Provider, *sql.DB) {
	t.Helper()
	honored(t, v)
	config := postgresServer.PoolConfig(t)
	if v.MaxConns > 0 {
		config.MaxConns = v.MaxConns
	}
	pool := openPool(t, config)
	opts = append(opts, quarrypgx.SettleTimeout(v.Settle), quarrypgx.Observer(observer))
	if v.Reader {
		readOnly := config.Copy()
		readOnly.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
		reader := openPool(t, readOnly)
		opts = append(opts, quarrypgx.Reader(reader))
	}
	p, err := quarrypgx.New(pgxtest.Context(t), pool, opts...)
	require.NoError(t, err)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return p, db
}

func openPool(t testing.TB, config *pgxpool.Config) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.NewWithConfig(pgxtest.Context(t), config)
	require.NoError(t, err)
	t.Cleanup(func() { pgxtest.ClosePool(t, pool) })
	return pool
}
