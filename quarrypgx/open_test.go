//go:build unit

package quarrypgx_test

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarryprovider"
)

// The default tags are the provider's defaults, so configuration and New
// agree: one attempt, so a serialization failure reaches the caller unless
// the application asks for more.
func TestConfig_DefaultsMatchTheProvider(t *testing.T) {
	defaults := providertest.Defaults[quarrypgx.Config](t)
	assert.Equal(t, core.DefaultSettleTimeout, defaults.SettleTimeout)
	assert.Equal(t, core.DefaultCatalogTimeout, defaults.CatalogTimeout)
	assert.False(t, defaults.SkipCatalogCheck)
	assert.Equal(t, quarrypgx.DefaultMaxAttempts, defaults.MaxAttempts)
	assert.Equal(t, 1, defaults.MaxAttempts, "never run again by default")
	assert.Equal(t, core.DefaultRetryBackoff, defaults.RetryBackoff)
	assert.Equal(t, core.DefaultRetryBackoffMax, defaults.RetryBackoffMax)
	assert.Empty(t, defaults.Reader.DSN, "no reader by default")
	assert.Equal(t, defaults.PoolSettings, defaults.Reader.PoolSettings, "a reader's limits default to the writer's")
}

// Open refuses every setting it checks before it connects, naming it.
func TestOpen_RefusesNamingTheSetting(t *testing.T) {
	const secret = "s3cret"
	for _, tc := range []struct {
		name string
		edit func(*quarrypgx.Config)
		want string
	}{
		{"no DSN", func(c *quarrypgx.Config) { c.DSN = "" }, "quarrypgx: dsn: empty"},
		{"a negative settle timeout", func(c *quarrypgx.Config) { c.SettleTimeout = -time.Second }, "quarrypgx: settle_timeout: -1s: must be positive"},
		{"a negative catalog timeout", func(c *quarrypgx.Config) { c.CatalogTimeout = -time.Second }, "quarrypgx: catalog_timeout: -1s: must be positive"},
		{"a negative attempt limit", func(c *quarrypgx.Config) { c.MaxAttempts = -1 }, "quarrypgx: max_attempts: -1: must be at least 1"},
		{"a negative backoff", func(c *quarrypgx.Config) { c.RetryBackoff = -time.Millisecond }, "quarrypgx: retry_backoff: -1ms: must be positive"},
		{"a backoff bound below the backoff", func(c *quarrypgx.Config) { c.RetryBackoffMax = c.RetryBackoff / 2 }, "quarrypgx: retry_backoff_max: 5ms: must be at least retry_backoff (10ms)"},
		{"a negative statement timeout", func(c *quarrypgx.Config) { c.StatementTimeout = -time.Second }, "quarrypgx: statement_timeout: -1s: must be 0, for none, or at least 1ms"},
		{"an idle timeout the server would read as none", func(c *quarrypgx.Config) { c.IdleInTransactionSessionTimeout = time.Microsecond }, "quarrypgx: idle_in_transaction_session_timeout: 1\u00b5s: must be 0, for none, or at least 1ms"},
		{"a statement timeout in the DSN too", func(c *quarrypgx.Config) {
			c.StatementTimeout = time.Second
			c.DSN = "postgres://app:" + secret + "@db/app?statement_timeout=6s"
		}, "quarrypgx: dsn: statement_timeout: the statement_timeout setting sets it too; set it in one of them"},
		{"an idle timeout in the reader's DSN too", func(c *quarrypgx.Config) {
			c.IdleInTransactionSessionTimeout = time.Second
			c.Reader.DSN = "postgres://app:" + secret + "@replica/app?idle_in_transaction_session_timeout=6s"
		}, "quarrypgx: reader.dsn: idle_in_transaction_session_timeout: the idle_in_transaction_session_timeout setting sets it too; set it in one of them"},
		{"a SQLite DSN", func(c *quarrypgx.Config) { c.DSN = "./app.db" }, "quarrypgx: dsn: a sqlite connection string"},
		{"CockroachDB", func(c *quarrypgx.Config) { c.DSN = "cockroach://root:" + secret + "@db:26257/app" }, "quarrypgx: dsn: a cockroachdb connection string; open CockroachDB with quarrycrdb"},
		{"no PostgreSQL connection string", func(c *quarrypgx.Config) { c.DSN = "host=db port=notaport password=" + secret }, "quarrypgx: dsn: not a PostgreSQL connection string pgx reads"},
		{"the DSN's pool size", func(c *quarrypgx.Config) { c.DSN = "postgres://app:" + secret + "@db/app?pool_max_conns=50" }, "quarrypgx: dsn: pool_max_conns: set it with the max_conns setting"},
		{"a negative connection limit", func(c *quarrypgx.Config) { c.MaxConns = -1 }, "quarrypgx: max_conns: -1: must be at least 1"},
		{"more idle connections than the pool holds", func(c *quarrypgx.Config) { c.MinConns = 11 }, "quarrypgx: min_conns: 11: must be from 0 to max_conns (10)"},
		{"the DSN's execution mode", func(c *quarrypgx.Config) { c.DSN = "postgres://app:" + secret + "@db/app?default_query_exec_mode=exec" }, "quarrypgx: dsn: default_query_exec_mode: set it with the default_query_exec_mode setting"},
		{"the reader DSN's connect timeout", func(c *quarrypgx.Config) {
			c.Reader.DSN = "postgres://app:" + secret + "@replica/app?connect_timeout=3"
		}, "quarrypgx: reader.dsn: connect_timeout: set it with the reader.connect_timeout setting, not in the DSN"},
		{"an execution mode of no name", func(c *quarrypgx.Config) { c.DefaultQueryExecMode = "prepared" }, `quarrypgx: default_query_exec_mode: "prepared": must be cache_statement, cache_describe, describe_exec, exec or simple_protocol`},
		{"a negative statement cache", func(c *quarrypgx.Config) { c.StatementCacheCapacity = -1 }, "quarrypgx: statement_cache_capacity: -1: must be at least 1"},
		{"a negative description cache", func(c *quarrypgx.Config) { c.DescriptionCacheCapacity = -1 }, "quarrypgx: description_cache_capacity: -1: must be at least 1"},
		{"a lock timeout the server would read as none", func(c *quarrypgx.Config) { c.LockTimeout = time.Microsecond }, "quarrypgx: lock_timeout: 1µs: must be 0, for none, or at least 1ms"},
		{"a negative transaction timeout", func(c *quarrypgx.Config) { c.TransactionTimeout = -time.Second }, "quarrypgx: transaction_timeout: -1s: must be 0, for none, or at least 1ms"},
		{"more ready connections than the pool holds", func(c *quarrypgx.Config) { c.MinIdleConns = 11 }, "quarrypgx: min_idle_conns: 11: must be from 0 to max_conns (10)"},
		{"a negative ping idle time", func(c *quarrypgx.Config) { c.PingIdleTime = -time.Second }, "quarrypgx: ping_idle_time: -1s: must be positive"},
		{"a negative reader ping timeout", func(c *quarrypgx.Config) { c.Reader.PingTimeout = -time.Second }, "quarrypgx: reader.ping_timeout: -1s: must not be negative"},
		{"a negative connection lifetime", func(c *quarrypgx.Config) { c.MaxConnLifetime = -time.Second }, "quarrypgx: max_conn_lifetime: -1s: must be positive"},
		{"a negative idle time", func(c *quarrypgx.Config) { c.MaxConnIdleTime = -time.Second }, "quarrypgx: max_conn_idle_time: -1s: must be positive"},
		{"a negative health check period", func(c *quarrypgx.Config) { c.HealthCheckPeriod = -time.Second }, "quarrypgx: health_check_period: -1s: must be positive"},
		{"a negative connect timeout", func(c *quarrypgx.Config) { c.ConnectTimeout = -time.Second }, "quarrypgx: connect_timeout: -1s: must be positive"},
		{"a CockroachDB reader", func(c *quarrypgx.Config) { c.Reader.DSN = "cockroach://root:" + secret + "@replica:26257/app" }, "quarrypgx: reader.dsn: a cockroachdb connection string; open CockroachDB with quarrycrdb"},
		{"a reader pgx does not read", func(c *quarrypgx.Config) { c.Reader.DSN = "host=replica port=notaport password=" + secret }, "quarrypgx: reader.dsn: not a PostgreSQL connection string pgx reads"},
		{"the reader DSN's pool size", func(c *quarrypgx.Config) {
			c.Reader.DSN = "postgres://app:" + secret + "@replica/app?pool_max_conns=50"
		}, "quarrypgx: reader.dsn: pool_max_conns: set it with the reader.max_conns setting"},
		{"a negative reader connection limit", func(c *quarrypgx.Config) { c.Reader.MaxConns = -1 }, "quarrypgx: reader.max_conns: -1: must be at least 1"},
		{"more idle reader connections than its pool holds", func(c *quarrypgx.Config) { c.Reader.MinConns = 11 }, "quarrypgx: reader.min_conns: 11: must be from 0 to reader.max_conns (10)"},
		{"a negative reader connect timeout", func(c *quarrypgx.Config) { c.Reader.ConnectTimeout = -time.Second }, "quarrypgx: reader.connect_timeout: -1s: must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configOn(t, "postgres://app:"+secret+"@db/app")
			cfg.Reader.DSN = "postgres://app:" + secret + "@replica/app"
			tc.edit(&cfg)
			opened, err := quarrypgx.Open(t.Context(), cfg)
			require.ErrorContains(t, err, tc.want)
			assert.Nil(t, opened)
			assert.NotContains(t, err.Error(), secret, "an error never quotes the DSN")
		})
	}
}

// TLSConfig and a DSN that turns TLS off ask for opposite things, so Open
// refuses the two together on either pool.
func TestOpen_RefusesTLSConfigWhereTheDSNTurnsTLSOff(t *testing.T) {
	const plain = "postgres://app@db.example.com/app?sslmode=disable"
	const secured = "postgres://app@db.example.com/app?sslmode=verify-full"
	for _, tc := range []struct{ name, dsn, readerDSN, want string }{
		{"the pool's", plain, "", "quarrypgx: dsn: sslmode: disable, where TLSConfig requires TLS; set it in one of them"},
		{"the reader's", secured, plain, "quarrypgx: reader.dsn: sslmode: disable, where TLSConfig requires TLS; set it in one of them"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configOn(t, tc.dsn)
			cfg.Reader.DSN = tc.readerDSN
			_, err := quarrypgx.Open(t.Context(), cfg, quarrypgx.TLSConfig(&tls.Config{}))
			require.EqualError(t, err, tc.want)
		})
	}
}

// quarryprovider refuses a name the binary does not link, naming the ones
// it does, before any connection is made.
func TestChoice_RefusesAnotherName(t *testing.T) {
	_, err := quarryprovider.Open(t.Context(), "sqlite", quarrypgx.Choice(configOn(t, "postgres://db/app")))
	require.EqualError(t, err, `quarryprovider: provider: "sqlite": this binary links postgres`)
}
