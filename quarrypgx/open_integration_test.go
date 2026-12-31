//go:build integration

package quarrypgx_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryconfig"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
	"github.com/ashtonian/quarry/quarryprovider"
)

type note struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Body string `json:"body" db:"body" quarry:"filter,patch"`
}

// serverDSN is the test server's DSN on a fresh schema, which the DSN names
// as its search_path startup parameter.
func serverDSN(t *testing.T) string {
	t.Helper()
	config := pgtest.PostgresPoolConfig(t)
	dsn := config.ConnString()
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	s := dsn + sep + "search_path=" + url.QueryEscape(config.ConnConfig.RuntimeParams["search_path"])
	return s
}

// Open opens a pool with the configured limits, which resources run on, and
// quarryprovider opens it by the provider's name.
func TestOpen_PoolRunsResources(t *testing.T) {
	cfg := configOn(t, serverDSN(t))
	cfg.MaxConns = 3
	cfg.MaxConnIdleTime = time.Minute
	chosen, err := quarryprovider.Open(pgtest.Context(t), quarrypgx.Name, quarrypgx.Choice(cfg))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, chosen.Close()) })
	opened, ok := chosen.(*quarrypgx.Database)
	require.True(t, ok, "the opened database is the provider's own, for its pool")
	assert.Equal(t, quarrypgx.Name, opened.Provider().Name())
	pool := opened.Pool()
	assert.Equal(t, int32(3), pool.Config().MaxConns)
	assert.Equal(t, time.Minute, pool.Config().MaxConnIdleTime)
	assert.Equal(t, cfg.ConnectTimeout, pool.Config().ConnConfig.ConnectTimeout)
	assert.Equal(t, cfg.MaxConnLifetimeJitter, pool.Config().MaxConnLifetimeJitter)
	require.NoError(t, opened.Ping(t.Context()))

	_, err = pool.Exec(t.Context(), `CREATE TABLE notes (id text PRIMARY KEY, body text NOT NULL)`)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO notes VALUES ('n1', 'first')`)
	require.NoError(t, err)
	notes := quarry.MustNew[note](opened.Provider(), "notes")
	patch, err := notes.Table().ParseMergePatch([]byte(`{"body":"edited"}`))
	require.NoError(t, err)
	res, err := notes.Update(t.Context(), patch, quarry.ByID("n1"), quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, res.Changed, 1)
	page, err := notes.List(t.Context(), nil, quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "edited", page.Items[0].Body)
}

// A Config that names its DSN alone opens with every default, through Open
// and through quarryprovider.Open.
func TestOpen_ADSNAloneTakesEveryDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(t *testing.T, cfg quarrypgx.Config) *quarrypgx.Database
	}{
		{name: "Open", open: func(t *testing.T, cfg quarrypgx.Config) *quarrypgx.Database {
			opened, err := quarrypgx.Open(pgtest.Context(t), cfg)
			require.NoError(t, err)
			return opened
		}},
		{name: "quarryprovider.Open", open: func(t *testing.T, cfg quarrypgx.Config) *quarrypgx.Database {
			chosen, err := quarryprovider.Open(pgtest.Context(t), quarrypgx.Name, quarrypgx.Choice(cfg))
			require.NoError(t, err)
			opened, ok := chosen.(*quarrypgx.Database)
			require.True(t, ok)
			return opened
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened := tc.open(t, quarrypgx.Config{DSN: serverDSN(t)})
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			defaults := providertest.Defaults[quarrypgx.Config](t)
			pool := opened.Pool().Config()
			assert.Equal(t, defaults.MaxConns, pool.MaxConns)
			assert.Equal(t, defaults.MinConns, pool.MinConns)
			assert.Equal(t, defaults.MaxConnLifetime, pool.MaxConnLifetime)
			assert.Equal(t, defaults.MaxConnLifetimeJitter, pool.MaxConnLifetimeJitter)
			assert.Equal(t, defaults.MaxConnIdleTime, pool.MaxConnIdleTime)
			assert.Equal(t, defaults.HealthCheckPeriod, pool.HealthCheckPeriod)
			assert.Equal(t, defaults.ConnectTimeout, pool.ConnConfig.ConnectTimeout)
			assert.Nil(t, opened.Reader(), "no reader pool")
			require.NoError(t, opened.Ping(t.Context()))
		})
	}
}

// A session parameter the DSN names, here the server-side bounds on a
// statement and on a transaction left idle, is set on every connection the
// pool opens.
func TestOpen_DSNSetsSessionParameters(t *testing.T) {
	dsn := serverDSN(t) + "&statement_timeout=6s&idle_in_transaction_session_timeout=7s"
	chosen, err := quarryprovider.Open(pgtest.Context(t), quarrypgx.Name, quarrypgx.Choice(configOn(t, dsn)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, chosen.Close()) })
	opened, ok := chosen.(*quarrypgx.Database)
	require.True(t, ok, "the opened database is the provider's own, for its pool")
	var statement, idle string
	err = opened.Pool().QueryRow(t.Context(), `SELECT current_setting('statement_timeout'), current_setting('idle_in_transaction_session_timeout')`).Scan(&statement, &idle)
	require.NoError(t, err)
	assert.Equal(t, "6s", statement)
	assert.Equal(t, "7s", idle)
}

// Open opens the reader's pool beside the writer's, with limits of its own:
// the provider writes on the writer, and reads on a reader whose sessions
// refuse every write; Ping covers both pools, and Close closes both.
func TestOpen_OpensTheReadersPool(t *testing.T) {
	ctx := pgtest.Context(t)
	dsn := serverDSN(t)
	cfg := configOn(t, dsn)
	cfg.Reader.DSN = dsn + "&default_transaction_read_only=on"
	cfg.Reader.MaxConns = 2
	opened, err := quarrypgx.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	reader := opened.Reader()
	require.NotNil(t, reader)
	assert.NotSame(t, opened.Pool(), reader)
	assert.Equal(t, int32(2), reader.Config().MaxConns, "the reader's limits are its own")
	assert.Equal(t, int32(10), opened.Pool().Config().MaxConns)
	require.NoError(t, opened.Ping(ctx))

	_, err = opened.Pool().Exec(ctx, `CREATE TABLE notes (id text PRIMARY KEY, body text NOT NULL)`)
	require.NoError(t, err)
	_, err = opened.Pool().Exec(ctx, `INSERT INTO notes VALUES ('n1', 'first')`)
	require.NoError(t, err)
	notes := quarry.MustNew[note](opened.Provider(), "notes")
	patch, err := notes.Table().ParseMergePatch([]byte(`{"body":"edited"}`))
	require.NoError(t, err)
	_, err = notes.Update(ctx, patch, quarry.ByID("n1"), quarry.Scope{})
	require.NoError(t, err, "the update runs on the writer")
	page, err := notes.List(ctx, nil, quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "edited", page.Items[0].Body)
	_, err = reader.Exec(ctx, `INSERT INTO notes VALUES ('n2', 'second')`)
	require.ErrorContains(t, err, "read-only transaction", "the reader's sessions write nothing")

	require.NoError(t, opened.Close())
	require.Error(t, reader.Ping(ctx), "Close closed the reader's pool")
}

// A Config is written whole in code, the reader's settings and the pool's own
// limits by their names, and limits a function returns set either pool.
func TestOpen_AConfigWrittenInCodeOpensBothPools(t *testing.T) {
	dsn := serverDSN(t)
	limits := func(most int32) quarryconfig.PoolSettings {
		settings := quarryconfig.PoolSettings{MaxConns: most, MaxConnIdleTime: time.Minute}
		return settings
	}
	for _, tc := range []struct {
		name           string
		cfg            quarrypgx.Config
		writer, reader int32
	}{
		{"by field", quarrypgx.Config{DSN: dsn, MaxConns: 3, Reader: quarryconfig.ReaderSettings{DSN: dsn, MaxConns: 2}}, 3, 2},
		{"by a function's limits", quarrypgx.Config{DSN: dsn, PoolSettings: limits(4), Reader: quarryconfig.ReaderSettings{DSN: dsn, PoolSettings: limits(5)}}, 4, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened, err := quarrypgx.Open(pgtest.Context(t), tc.cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			assert.Equal(t, tc.writer, opened.Pool().Config().MaxConns)
			assert.Equal(t, tc.reader, opened.Reader().Config().MaxConns)
			require.NoError(t, opened.Ping(t.Context()))
		})
	}
}

// The server's version() names PostgreSQL first, the product the provider
// checks for (pgxconn.ServerProduct).
func TestServerProduct_IsPostgreSQL(t *testing.T) {
	pool, err := pgxpool.NewWithConfig(pgtest.Context(t), pgtest.PostgresPoolConfig(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	product, err := pgxconn.ServerProduct(pgtest.Context(t), pool)
	require.NoError(t, err)
	assert.Equal(t, pgxconn.ProductPostgreSQL, product)
}

func TestOpen_InjectedReader(t *testing.T) {
	for _, tt := range []struct {
		name       string
		configured bool
	}{
		{"alone", false},
		{"overrides configured reader", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := pgtest.Context(t)
			dsn := serverDSN(t)
			cfg := configOn(t, dsn)
			owner, err := quarrypgx.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, owner.Close()) })
			reader := owner.Pool()
			_, err = owner.Pool().Exec(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY, body TEXT NOT NULL)`)
			require.NoError(t, err)
			if tt.configured {
				cfg.Reader.DSN = dsn + "&default_transaction_read_only=on"
			}
			opt := quarrypgx.Reader(reader)
			_, err = quarrypgx.Open(ctx, cfg, opt, quarrypgx.SettleTimeout(-1))
			require.Error(t, err)
			require.NoError(t, owner.Ping(ctx))

			first, err := quarrypgx.Open(ctx, cfg, opt)
			require.NoError(t, err)
			require.NoError(t, first.Close())
			require.NoError(t, owner.Ping(ctx))

			opened, err := quarrypgx.Open(ctx, cfg, opt)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			require.Same(t, reader, opened.Reader())
			require.NoError(t, opened.Ping(ctx))
			r := quarry.MustNew[note](opened.Provider(), "notes")
			_, err = r.List(ctx, nil, quarry.Scope{})
			require.NoError(t, err)
			require.NoError(t, owner.Close())
			require.ErrorContains(t, opened.Ping(ctx), "pinging the reader")
			_, err = r.List(ctx, nil, quarry.Scope{})
			require.Error(t, err)
			_, err = r.List(ctx, nil, quarry.Scope{}, quarry.Primary())
			require.NoError(t, err)
		})
	}
}
