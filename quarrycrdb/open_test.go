//go:build unit

package quarrycrdb

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryprovider"
)

// configOn is the Config its default tags give, on dsn.
func configOn(t *testing.T, dsn string) Config {
	t.Helper()
	cfg := providertest.Defaults[Config](t)
	cfg.DSN = dsn
	return cfg
}

// A nil transaction stays nil, which Resource.In refuses.
func TestTx_ANilTransactionIsNil(t *testing.T) {
	assert.Nil(t, Tx(nil))
}

// The default tags are the provider's defaults, so configuration and New
// agree.
func TestConfig_DefaultsMatchTheProvider(t *testing.T) {
	cfg := providertest.Defaults[Config](t)
	assert.Equal(t, core.DefaultSettleTimeout, cfg.SettleTimeout)
	assert.Equal(t, core.DefaultCatalogTimeout, cfg.CatalogTimeout)
	assert.False(t, cfg.SkipCatalogCheck)
	assert.Equal(t, DefaultMaxAttempts, cfg.MaxAttempts)
	assert.Equal(t, core.DefaultRetryBackoff, cfg.RetryBackoff)
	assert.Equal(t, core.DefaultRetryBackoffMax, cfg.RetryBackoffMax)
	assert.Zero(t, cfg.FollowerReadStaleness, "follower_read_timestamp()")
}

// A zero Config's settings are the ones its default tags give it, so a
// Config written in code and one github.com/ashtonian/pkg/config loads
// open the same pools and provider.
func TestConfig_ZeroSettingsAreTheTagDefaults(t *testing.T) {
	tagged := providertest.Defaults[Config](t)
	assert.Equal(t, tagged, Config{}.withDefaults())
	assert.Equal(t, tagged, tagged.withDefaults(), "a default is not defaulted again")
}

// A Config that names its DSNs alone builds the pools the defaults
// describe, the reader's as the writer's.
func TestConfig_DSNsAloneBuildTheDefaultPools(t *testing.T) {
	cfg := Config{DSN: "cockroach://app@db.example.com:26257/shop"}
	cfg.Reader.DSN = "cockroach://app@replica.example.com:26257/shop"
	cfg = cfg.withDefaults()
	writer, err := cfg.pool(cfg.connection(pgxconn.Hooks{}))
	require.NoError(t, err)
	reader, err := poolFor(cfg.Reader.DSN, cfg.connection(pgxconn.Hooks{}), cfg.Reader.PoolSettings, pgxconn.ReaderPrefix)
	require.NoError(t, err)
	tagged := providertest.Defaults[Config](t)
	for name, pool := range map[string]*pgxpool.Config{"writer": writer, "reader": reader} {
		assert.Equal(t, tagged.MaxConns, pool.MaxConns, name)
		assert.Equal(t, tagged.MinConns, pool.MinConns, name)
		assert.Equal(t, tagged.MaxConnLifetime, pool.MaxConnLifetime, name)
		assert.Equal(t, tagged.MaxConnLifetimeJitter, pool.MaxConnLifetimeJitter, name)
		assert.Equal(t, tagged.MaxConnIdleTime, pool.MaxConnIdleTime, name)
		assert.Equal(t, tagged.HealthCheckPeriod, pool.HealthCheckPeriod, name)
		assert.Equal(t, tagged.ConnectTimeout, pool.ConnConfig.ConnectTimeout, name)
		assert.Equal(t, tagged.MinIdleConns, pool.MinIdleConns, name)
		assert.Equal(t, tagged.PingTimeout, pool.PingTimeout, name)
		assert.Equal(t, pgx.QueryExecModeCacheStatement, pool.ConnConfig.DefaultQueryExecMode, name)
		assert.Equal(t, tagged.StatementCacheCapacity, pool.ConnConfig.StatementCacheCapacity, name)
		assert.Equal(t, tagged.DescriptionCacheCapacity, pool.ConnConfig.DescriptionCacheCapacity, name)
	}
}

// CockroachDB's URL schemes are the postgresql:// URL pgx reads, and the
// keyword/value form is read as it is.
func TestConfig_ReadsCockroachDBsSchemes(t *testing.T) {
	for _, dsn := range []string{
		"postgresql://app@db.example.com:26257/shop?sslmode=disable",
		"postgres://app@db.example.com:26257/shop?sslmode=disable",
		"cockroach://app@db.example.com:26257/shop?sslmode=disable",
		"cockroachdb://app@db.example.com:26257/shop?sslmode=disable",
		"crdb://app@db.example.com:26257/shop?sslmode=disable",
		"host=db.example.com port=26257 user=app dbname=shop sslmode=disable",
	} {
		t.Run(dsn, func(t *testing.T) {
			cfg := configOn(t, dsn)
			pool, err := cfg.pool(cfg.connection(pgxconn.Hooks{}))
			require.NoError(t, err)
			assert.Equal(t, "db.example.com", pool.ConnConfig.Host)
			assert.Equal(t, uint16(26257), pool.ConnConfig.Port)
			assert.Equal(t, "app", pool.ConnConfig.User)
			assert.Equal(t, "shop", pool.ConnConfig.Database)
			assert.Equal(t, int32(10), pool.MaxConns, "the pool's limits are the settings'")
			assert.Equal(t, 5*time.Minute, pool.MaxConnLifetimeJitter, "connections opened together close apart")
		})
	}
}

// Open refuses every setting it checks before it connects, naming it, and
// never quotes the DSN.
func TestOpen_RefusesNamingTheSetting(t *testing.T) {
	const secret = "s3cret"
	for _, tc := range []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"no DSN", func(c *Config) { c.DSN = "" }, "quarrycrdb: dsn: empty"},
		{"a SQLite DSN", func(c *Config) { c.DSN = "./app.db" }, "quarrycrdb: dsn: a sqlite connection string"},
		{"another scheme", func(c *Config) { c.DSN = "mysql://app:" + secret + "@db/app" }, `quarrycrdb: dsn: quarry: unsupported DSN: scheme "mysql"`},
		{"no connection string pgx reads", func(c *Config) { c.DSN = "host=db port=notaport password=" + secret }, "quarrycrdb: dsn: not a PostgreSQL connection string pgx reads"},
		{"the DSN's pool size", func(c *Config) { c.DSN = "cockroach://app:" + secret + "@db/app?pool_max_conns=50" }, "quarrycrdb: dsn: pool_max_conns: set it with the max_conns setting"},
		{"a negative settle timeout", func(c *Config) { c.SettleTimeout = -time.Second }, "quarrycrdb: settle_timeout: -1s: must be positive"},
		{"a negative catalog timeout", func(c *Config) { c.CatalogTimeout = -time.Second }, "quarrycrdb: catalog_timeout: -1s: must be positive"},
		{"a negative attempt limit", func(c *Config) { c.MaxAttempts = -1 }, "quarrycrdb: max_attempts: -1: must be at least 1"},
		{"a negative backoff", func(c *Config) { c.RetryBackoff = -time.Millisecond }, "quarrycrdb: retry_backoff: -1ms: must be positive"},
		{"a backoff bound below the backoff", func(c *Config) { c.RetryBackoffMax = c.RetryBackoff / 2 }, "quarrycrdb: retry_backoff_max: 5ms: must be at least retry_backoff (10ms)"},
		{"a negative statement timeout", func(c *Config) { c.StatementTimeout = -time.Second }, "quarrycrdb: statement_timeout: -1s: must be 0, for none, or at least 1ms"},
		{"an idle timeout the server would read as none", func(c *Config) { c.IdleInTransactionSessionTimeout = time.Microsecond }, "quarrycrdb: idle_in_transaction_session_timeout: 1\u00b5s: must be 0, for none, or at least 1ms"},
		{"a statement timeout in the DSN too", func(c *Config) {
			c.StatementTimeout = time.Second
			c.DSN = "cockroach://app:" + secret + "@db:26257/app?statement_timeout=6s"
		}, "quarrycrdb: dsn: statement_timeout: the statement_timeout setting sets it too; set it in one of them"},
		{"an idle timeout in the reader's DSN too", func(c *Config) {
			c.IdleInTransactionSessionTimeout = time.Second
			c.Reader.DSN = "cockroach://app:" + secret + "@replica:26257/app?idle_in_transaction_session_timeout=6s"
		}, "quarrycrdb: reader.dsn: idle_in_transaction_session_timeout: the idle_in_transaction_session_timeout setting sets it too; set it in one of them"},
		{"a follower read in the future", func(c *Config) { c.FollowerReadStaleness = -1 }, "quarrycrdb: follower_read_staleness: -1ns: must not be negative"},
		{"a negative connection limit", func(c *Config) { c.MaxConns = -1 }, "quarrycrdb: max_conns: -1: must be at least 1"},
		{"more idle connections than the pool holds", func(c *Config) { c.MinConns = 11 }, "quarrycrdb: min_conns: 11: must be from 0 to max_conns (10)"},
		{"the DSN's execution mode", func(c *Config) { c.DSN = "cockroach://app:" + secret + "@db/app?default_query_exec_mode=exec" }, "quarrycrdb: dsn: default_query_exec_mode: set it with the default_query_exec_mode setting"},
		{"the reader DSN's connect timeout", func(c *Config) { c.Reader.DSN = "cockroach://app:" + secret + "@replica/app?connect_timeout=3" }, "quarrycrdb: reader.dsn: connect_timeout: set it with the reader.connect_timeout setting, not in the DSN"},
		{"an execution mode of no name", func(c *Config) { c.DefaultQueryExecMode = "prepared" }, `quarrycrdb: default_query_exec_mode: "prepared": must be cache_statement, cache_describe, describe_exec, exec or simple_protocol`},
		{"a negative statement cache", func(c *Config) { c.StatementCacheCapacity = -1 }, "quarrycrdb: statement_cache_capacity: -1: must be at least 1"},
		{"a negative description cache", func(c *Config) { c.DescriptionCacheCapacity = -1 }, "quarrycrdb: description_cache_capacity: -1: must be at least 1"},
		{"a lock timeout the server would read as none", func(c *Config) { c.LockTimeout = time.Microsecond }, "quarrycrdb: lock_timeout: 1µs: must be 0, for none, or at least 1ms"},
		{"a negative transaction timeout", func(c *Config) { c.TransactionTimeout = -time.Second }, "quarrycrdb: transaction_timeout: -1s: must be 0, for none, or at least 1ms"},
		{"more ready connections than the pool holds", func(c *Config) { c.MinIdleConns = 11 }, "quarrycrdb: min_idle_conns: 11: must be from 0 to max_conns (10)"},
		{"a negative ping idle time", func(c *Config) { c.PingIdleTime = -time.Second }, "quarrycrdb: ping_idle_time: -1s: must be positive"},
		{"a negative reader ping timeout", func(c *Config) { c.Reader.PingTimeout = -time.Second }, "quarrycrdb: reader.ping_timeout: -1s: must not be negative"},
		{"a negative connection lifetime", func(c *Config) { c.MaxConnLifetime = -time.Second }, "quarrycrdb: max_conn_lifetime: -1s: must be positive"},
		{"a negative idle time", func(c *Config) { c.MaxConnIdleTime = -time.Second }, "quarrycrdb: max_conn_idle_time: -1s: must be positive"},
		{"a negative health check period", func(c *Config) { c.HealthCheckPeriod = -time.Second }, "quarrycrdb: health_check_period: -1s: must be positive"},
		{"a negative connect timeout", func(c *Config) { c.ConnectTimeout = -time.Second }, "quarrycrdb: connect_timeout: -1s: must be positive"},
		{"a reader of another database", func(c *Config) { c.Reader.DSN = "./app.db" }, "quarrycrdb: reader.dsn: a sqlite connection string"},
		{"a reader of another scheme", func(c *Config) { c.Reader.DSN = "mysql://app:" + secret + "@db/app" }, `quarrycrdb: reader.dsn: quarry: unsupported DSN: scheme "mysql"`},
		{"the reader DSN's pool size", func(c *Config) { c.Reader.DSN = "cockroach://app:" + secret + "@replica/app?pool_max_conns=50" }, "quarrycrdb: reader.dsn: pool_max_conns: set it with the reader.max_conns setting"},
		{"a negative reader connection limit", func(c *Config) { c.Reader.MaxConns = -1 }, "quarrycrdb: reader.max_conns: -1: must be at least 1"},
		{"more idle reader connections than its pool holds", func(c *Config) { c.Reader.MinConns = 11 }, "quarrycrdb: reader.min_conns: 11: must be from 0 to reader.max_conns (10)"},
		{"a negative reader connection lifetime", func(c *Config) { c.Reader.MaxConnLifetime = -time.Second }, "quarrycrdb: reader.max_conn_lifetime: -1s: must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configOn(t, "cockroach://app:"+secret+"@db:26257/app")
			cfg.Reader.DSN = "cockroach://app:" + secret + "@replica:26257/app"
			tc.edit(&cfg)
			opened, err := Open(t.Context(), cfg)
			require.ErrorContains(t, err, tc.want)
			assert.Nil(t, opened)
			assert.NotContains(t, err.Error(), secret, "an error never quotes the DSN")
		})
	}
}

// New refuses a nil pool, a settle timeout that is not positive, a retry
// policy out of range, and a nil reader or one on its own pool before it
// sends any statement, so none needs a server.
func TestNew_RefusesBeforeAnyStatement(t *testing.T) {
	_, err := New(t.Context(), nil)
	require.EqualError(t, err, "quarrycrdb: nil pool")

	// The pool connects lazily: nothing here dials the address.
	cfg, err := pgxpool.ParseConfig("postgresql://root@192.0.2.1:26257/quarry")
	require.NoError(t, err)
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = New(t.Context(), pool, SettleTimeout(0))
	require.EqualError(t, err, "quarrycrdb: settle timeout 0s: must be positive")
	_, err = New(t.Context(), pool, CatalogTimeout(0))
	require.EqualError(t, err, "quarrycrdb: catalog timeout 0s: must be positive")
	_, err = New(t.Context(), pool, Retries(core.RetryPolicy{MaxAttempts: 0, Backoff: time.Millisecond, MaxBackoff: time.Second}))
	require.EqualError(t, err, "quarrycrdb: retry max attempts 0: must be at least 1")
	_, err = New(t.Context(), pool, Reader(nil))
	require.EqualError(t, err, "quarrycrdb: reader: nil pool")
	_, err = New(t.Context(), pool, Reader(pool))
	require.EqualError(t, err, "quarrycrdb: reader: the writer's pool; pass a replica's, or no reader")
}

// The reader's pool takes its own limits, and its DSN is read as the
// writer's is.
func TestConfig_ReaderPoolTakesItsOwnLimits(t *testing.T) {
	cfg := configOn(t, "cockroach://app@db.example.com:26257/shop")
	assert.Empty(t, cfg.Reader.DSN, "no reader by default")
	assert.Equal(t, cfg.PoolSettings, cfg.Reader.PoolSettings, "a reader's limits default to the writer's")
	cfg.Reader.MaxConns = 40
	readerConfig, err := poolFor("crdb://app@replica.example.com:26257/shop", cfg.connection(pgxconn.Hooks{}), cfg.Reader.PoolSettings, "reader.")
	require.NoError(t, err)
	assert.Equal(t, "replica.example.com", readerConfig.ConnConfig.Host)
	assert.Equal(t, int32(40), readerConfig.MaxConns)
}

// TLSConfig and a DSN that turns TLS off ask for opposite things, so Open
// refuses the two together on either pool.
func TestOpen_RefusesTLSConfigWhereTheDSNTurnsTLSOff(t *testing.T) {
	const plain = "cockroach://app@db.example.com/app?sslmode=disable"
	const secured = "cockroach://app@db.example.com/app?sslmode=verify-full"
	for _, tc := range []struct{ name, dsn, readerDSN, want string }{
		{"the pool's", plain, "", "quarrycrdb: dsn: sslmode: disable, where TLSConfig requires TLS; set it in one of them"},
		{"the reader's", secured, plain, "quarrycrdb: reader.dsn: sslmode: disable, where TLSConfig requires TLS; set it in one of them"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configOn(t, tc.dsn)
			cfg.Reader.DSN = tc.readerDSN
			_, err := Open(t.Context(), cfg, TLSConfig(&tls.Config{}))
			require.EqualError(t, err, tc.want)
		})
	}
}

// quarryprovider refuses a name the binary does not link, naming the ones
// it does, before any connection is made.
func TestChoice_RefusesAnotherName(t *testing.T) {
	_, err := quarryprovider.Open(t.Context(), "postgres", Choice(configOn(t, "cockroach://db:26257/app")))
	require.EqualError(t, err, `quarryprovider: provider: "postgres": this binary links cockroachdb`)
}

// The provider runs on CockroachDB alone: a product quarry does not know is
// refused too (pgxconn.CheckServer refuses PostgreSQL).
func TestOnlyCockroachDB_RefusesAnotherProduct(t *testing.T) {
	require.NoError(t, onlyCockroachDB("quarrycrdb", "CockroachDB"))
	require.EqualError(t, onlyCockroachDB("quarrycrdb", "MySQL"), `quarrycrdb: the server is "MySQL", not CockroachDB`)
	require.EqualError(t, onlyCockroachDB("quarrycrdb: reader", "MySQL"), `quarrycrdb: reader: the server is "MySQL", not CockroachDB`)
}
