//go:build unit

package pgxconn

import (
	"net/url"
	"strings"
	"testing"
	"time"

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
			cfg, err := PoolConfig("postgres://app@db.example.com/app", quarryconfig.ProviderConfig{}, settings, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.MaxConnLifetimeJitter)
		})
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
	settings := quarryconfig.PoolSettings{
		MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute,
		HealthCheckPeriod: time.Minute, ConnectTimeout: time.Second,
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := PoolConfig(tt.dsn, quarryconfig.ProviderConfig{}, settings, "")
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
			cfg, err := PoolConfig(dsn, tc.provider, PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.ConnConfig.RuntimeParams)
		})
	}
}
