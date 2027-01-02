//go:build unit

package quarrypgx

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/internal/providertest"
)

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
	cfg := Config{DSN: "postgres://app@db.example.com/shop"}
	cfg.Reader.DSN = "postgres://app@replica.example.com/shop"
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
