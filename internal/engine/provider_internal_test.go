//go:build unit || concurrency

package engine_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/internal/sqlexec/sqlexectest"
)

// errNoDatabase is a statement sent to a provider newTestProvider opened.
var errNoDatabase = errors.New("quarry: the test's provider has no database")

// compiling is a provider for d with no database, for an internal test of
// what a resource builds; internal/providertest.Compile is its counterpart
// for the package's external tests, which can import a provider package.
func compiling(t testing.TB, d filtersql.Dialect) *quarry.Provider {
	t.Helper()
	provider := newTestProvider(t, sqlexec.Config{Name: d.Name(), Dialect: d})
	return provider
}

// newTestProvider is NewProvider of cfg on a database that sends nothing
// and answers every statement with errNoDatabase, under the default
// timeouts, which the test requires it to accept.
func newTestProvider(t testing.TB, cfg sqlexec.Config) *quarry.Provider {
	t.Helper()
	cfg.DB = sqlexectest.NoDatabase{Verdict: errNoDatabase}
	cfg.Settle = core.DefaultSettleTimeout
	cfg.CatalogTimeout = core.DefaultCatalogTimeout
	provider, err := engine.NewProvider(cfg)
	require.NoError(t, err)
	converted := (*quarry.Provider)(provider)
	return converted
}

// A provider without a dialect or a database, or whose timeouts are not
// positive, is refused as it is made, not when its first statement
// compiles or is sent.
func TestNewProvider_RefusesMissingParts(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  sqlexec.Config
		want string
	}{
		{"a nil dialect", sqlexec.Config{Name: "sqlite", DB: sqlexectest.NoDatabase{}}, `provider "sqlite": nil dialect`},
		{"a nil database", sqlexec.Config{Name: "sqlite", Dialect: filtersql.SQLite()}, `provider "sqlite": nil database`},
		{"no settle timeout", sqlexec.Config{Name: "sqlite", Dialect: filtersql.SQLite(), DB: sqlexectest.NoDatabase{}, CatalogTimeout: core.DefaultCatalogTimeout}, `provider "sqlite": settle timeout 0s: must be positive`},
		{"no catalog timeout", sqlexec.Config{Name: "sqlite", Dialect: filtersql.SQLite(), DB: sqlexectest.NoDatabase{}, Settle: core.DefaultSettleTimeout}, `provider "sqlite": catalog timeout 0s: must be positive`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider, err := engine.NewProvider(tt.cfg)
			require.Error(t, err)
			assert.Nil(t, provider)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// A transaction is handed to the provider package it belongs to alone, to
// send the application's own statements in.
func TestTx_TransportIsItsOwnProviders(t *testing.T) {
	tx := engine.NewTx("sqlite", sqlexectest.NoDatabase{Verdict: errNoDatabase})
	transport, err := tx.Transport("sqlite")
	require.NoError(t, err)
	assert.Equal(t, sqlexectest.NoDatabase{Verdict: errNoDatabase}, transport)

	_, err = tx.Transport("postgres")
	require.ErrorIs(t, err, quarry.ErrProviderMismatch)
	require.EqualError(t, err, "quarry: postgres: a sqlite transaction: not the resource's provider")

	var none *engine.Tx
	_, err = none.Transport("sqlite")
	require.EqualError(t, err, "quarry: sqlite: nil transaction")
}
