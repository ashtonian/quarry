//go:build unit

package pgxconn

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryconfig"
)

// The pool settings' and the provider settings' zeros are the values their
// default tags give them.
func TestDefaults_ZeroSettingsAreTheTagDefaults(t *testing.T) {
	taggedPool := providertest.Defaults[quarryconfig.PoolSettings](t)
	assert.Equal(t, taggedPool, PoolDefaults(quarryconfig.PoolSettings{}))
	assert.Equal(t, taggedPool, PoolDefaults(taggedPool), "a default is not defaulted again")
	taggedProvider := providertest.Defaults[quarryconfig.ProviderConfig](t)
	assert.Equal(t, taggedProvider, ProviderDefaults(quarryconfig.ProviderConfig{}))
	assert.Equal(t, taggedProvider, ProviderDefaults(taggedProvider), "a default is not defaulted again")
	taggedExecution := providertest.Defaults[quarryconfig.ExecutionSettings](t)
	assert.Equal(t, taggedExecution, ExecutionDefaults(quarryconfig.ExecutionSettings{}))
	assert.Equal(t, taggedExecution, ExecutionDefaults(taggedExecution), "a default is not defaulted again")
}

// The settings left at their defaults are the pool pgxpool makes of the same
// DSN, but for the limits quarry gives a default of its own.
func TestPoolConfig_DefaultsArePgxsOwn(t *testing.T) {
	const dsn = "postgres://app@db.example.com/app"
	own, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg, err := PoolConfig(dsn, defaultConnection(), PoolDefaults(quarryconfig.PoolSettings{}), "")
	require.NoError(t, err)
	assert.Equal(t, own.MinIdleConns, cfg.MinIdleConns)
	assert.Equal(t, own.PingTimeout, cfg.PingTimeout)
	assert.Equal(t, own.ConnConfig.DefaultQueryExecMode, cfg.ConnConfig.DefaultQueryExecMode)
	assert.Equal(t, own.ConnConfig.StatementCacheCapacity, cfg.ConnConfig.StatementCacheCapacity)
	assert.Equal(t, own.ConnConfig.DescriptionCacheCapacity, cfg.ConnConfig.DescriptionCacheCapacity)
}

// An execution mode's name is the one pgx reads in a DSN.
func TestPoolConfig_ExecutionModes(t *testing.T) {
	for _, name := range []quarryconfig.QueryExecMode{
		quarryconfig.QueryExecModeCacheStatement,
		quarryconfig.QueryExecModeCacheDescribe,
		quarryconfig.QueryExecModeDescribeExec,
		quarryconfig.QueryExecModeExec,
		quarryconfig.QueryExecModeSimpleProtocol,
	} {
		t.Run(string(name), func(t *testing.T) {
			const dsn = "postgres://app@db.example.com/app"
			own, err := pgx.ParseConfig(dsn + "?default_query_exec_mode=" + string(name))
			require.NoError(t, err)
			connection := defaultConnection()
			connection.Execution.DefaultQueryExecMode = name
			cfg, err := PoolConfig(dsn, connection, PoolDefaults(quarryconfig.PoolSettings{}), "")
			require.NoError(t, err)
			assert.Equal(t, own.DefaultQueryExecMode, cfg.ConnConfig.DefaultQueryExecMode)
		})
	}
}

// A connection is pinged once it has been idle for longer than ping_idle_time.
func TestPoolConfig_PingIdleTime(t *testing.T) {
	settings := PoolDefaults(quarryconfig.PoolSettings{PingIdleTime: time.Minute})
	cfg, err := PoolConfig("postgres://app@db.example.com/app", defaultConnection(), settings, "")
	require.NoError(t, err)
	assert.False(t, cfg.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: time.Minute}))
	assert.True(t, cfg.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: time.Minute + time.Nanosecond}))
}

// max_conn_lifetime_jitter spreads the pool's connections' closing by up
// to its value, and a negative one adds none.
func TestPoolConfig_LifetimeJitter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		jitter time.Duration
		want   time.Duration
	}{
		{name: "the default", jitter: 0, want: 5 * time.Minute},
		{name: "a jitter of its own", jitter: time.Minute, want: time.Minute},
		{name: "negative adds none", jitter: -1, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := quarryconfig.PoolSettings{MaxConnLifetimeJitter: tc.jitter}
			settings = PoolDefaults(settings)
			cfg, err := PoolConfig("postgres://app@db.example.com/app", defaultConnection(), settings, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.MaxConnLifetimeJitter)
		})
	}
}

// A DSN key that sets what a setting holds is refused naming that setting, a
// reader's pool settings under its prefix and the settings both pools share
// without it, and so is a pool parameter pgx does not know.
func TestPoolConfig_RefusesAKeyASettingHolds(t *testing.T) {
	for _, tc := range []struct{ key, value, want string }{
		{"pool_max_conns", "50", "set it with the reader.max_conns setting"},
		{"pool_min_conns", "2", "set it with the reader.min_conns setting"},
		{"pool_min_idle_conns", "2", "set it with the reader.min_idle_conns setting"},
		{"pool_max_conn_lifetime", "1m", "set it with the reader.max_conn_lifetime setting"},
		{"pool_max_conn_lifetime_jitter", "1m", "set it with the reader.max_conn_lifetime_jitter setting"},
		{"pool_max_conn_idle_time", "1m", "set it with the reader.max_conn_idle_time setting"},
		{"pool_health_check_period", "1m", "set it with the reader.health_check_period setting"},
		{"pool_ping_timeout", "1s", "set it with the reader.ping_timeout setting"},
		{"pool_size", "50", "a pool parameter pgx does not know"},
		{"connect_timeout", "3", "set it with the reader.connect_timeout setting, not in the DSN, its service file or PGCONNECT_TIMEOUT"},
		{"default_query_exec_mode", "exec", "set it with the default_query_exec_mode setting"},
		{"statement_cache_capacity", "64", "set it with the statement_cache_capacity setting"},
		{"description_cache_capacity", "64", "set it with the description_cache_capacity setting"},
	} {
		for form, dsn := range map[string]string{
			"a URL":                  "postgres://app@db.example.com/app?" + tc.key + "=" + tc.value,
			"a keyword/value string": "host=db.example.com user=app dbname=app " + tc.key + "=" + tc.value,
		} {
			t.Run(tc.key+" in "+form, func(t *testing.T) {
				_, err := PoolConfig(dsn, defaultConnection(), PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
				require.EqualError(t, err, "reader.dsn: "+tc.key+": "+tc.want)
			})
		}
	}
}

// A DSN's session parameters, the server-side bounds among them, reach the
// connection configuration the pool opens every connection with, so each
// connection's startup sets them on the server.
func TestPoolConfig_PassesSessionParametersToEveryConnection(t *testing.T) {
	want := map[string]string{
		"statement_timeout":                   "6s",
		"idle_in_transaction_session_timeout": "6s",
		"client_connection_check_interval":    "2s",
	}
	tests := []struct {
		name string
		dsn  string
	}{
		{"a URL", "postgres://app@db.example.com/app?statement_timeout=6s&idle_in_transaction_session_timeout=6s&client_connection_check_interval=2s"},
		{"a keyword/value string", "host=db.example.com user=app dbname=app statement_timeout=6s idle_in_transaction_session_timeout=6s client_connection_check_interval=2s"},
	}
	settings := PoolDefaults(quarryconfig.PoolSettings{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := PoolConfig(tt.dsn, defaultConnection(), settings, "")
			require.NoError(t, err)
			for param, value := range want {
				assert.Equal(t, value, cfg.ConnConfig.RuntimeParams[param], param)
			}
		})
	}
}

// A session timeout reaches the startup of every connection in milliseconds
// beside the DSN's other parameters, and one that is not set sends nothing: a
// DSN that sets it alone keeps its value. One set in both places is refused,
// whichever way the DSN spells it.
func TestPoolConfig_SessionTimeouts(t *testing.T) {
	const statement, idle = "statement_timeout", "idle_in_transaction_session_timeout"
	const lock, transaction = "lock_timeout", "transaction_timeout"
	lockAndTransaction := quarryconfig.ProviderConfig{LockTimeout: 2 * time.Second, TransactionTimeout: 30 * time.Second}
	both := quarryconfig.ProviderConfig{StatementTimeout: 6 * time.Second, IdleInTransactionSessionTimeout: 1500 * time.Millisecond}
	statementAlone := quarryconfig.ProviderConfig{StatementTimeout: 6 * time.Second}
	refused := "reader.dsn: statement_timeout: the statement_timeout setting sets it too; set it in one of them"
	for _, tc := range []struct {
		name     string
		provider quarryconfig.ProviderConfig
		query    url.Values
		want     map[string]string
		wantErr  string
	}{
		{name: "neither set", want: map[string]string{}},
		{name: "both set", provider: both, want: map[string]string{statement: "6000", idle: "1500"}},
		{name: "the lock's and the transaction's", provider: lockAndTransaction, want: map[string]string{lock: "2000", transaction: "30000"}},
		{name: "the DSN sets the lock's too", provider: lockAndTransaction, query: url.Values{lock: {"1s"}}, wantErr: "reader.dsn: lock_timeout: the lock_timeout setting sets it too; set it in one of them"},
		{name: "the DSN's alone", query: url.Values{statement: {"7s"}}, want: map[string]string{statement: "7s"}},
		{name: "one in each", provider: statementAlone, query: url.Values{idle: {"7s"}}, want: map[string]string{statement: "6000", idle: "7s"}},
		{name: "another parameter among the options", provider: statementAlone, query: url.Values{"options": {"-c lock_timeout=1s --search_path=app"}}, want: map[string]string{statement: "6000", "options": "-c lock_timeout=1s --search_path=app"}},
		{name: "the DSN sets it too", provider: both, query: url.Values{statement: {"7s"}}, wantErr: refused},
		{name: "in another case", provider: both, query: url.Values{"Statement_Timeout": {"7s"}}, wantErr: refused},
		{name: "among the options", provider: both, query: url.Values{"options": {"-c lock_timeout=1s -c statement_timeout=7s"}}, wantErr: refused},
		{name: "among the options in one word", provider: both, query: url.Values{"options": {"-cstatement_timeout=7s"}}, wantErr: refused},
		{name: "as a long option", provider: both, query: url.Values{"options": {"--statement-timeout=7s"}}, wantErr: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A plus sign in a DSN is one, not a space.
			query := strings.ReplaceAll(tc.query.Encode(), "+", "%20")
			dsn := "postgres://app@db.example.com/app?" + query
			connection := defaultConnection()
			connection.Provider = tc.provider
			cfg, err := PoolConfig(dsn, connection, PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.ConnConfig.RuntimeParams)
		})
	}
}
