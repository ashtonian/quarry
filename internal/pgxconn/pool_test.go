//go:build unit

package pgxconn

import (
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
			cfg, err := PoolConfig("postgres://app@db.example.com/app", settings, "")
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
			cfg, err := PoolConfig(tt.dsn, settings, "")
			require.NoError(t, err)
			for param, value := range want {
				assert.Equal(t, value, cfg.ConnConfig.RuntimeParams[param], param)
			}
		})
	}
}
