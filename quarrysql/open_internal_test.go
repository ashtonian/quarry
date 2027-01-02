//go:build unit

package quarrysql

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/providertest"
)

// A zero Config's settings are the ones its default tags give it, so a
// Config written in code and one github.com/ashtonian/pkg/config loads
// open the same database.
func TestConfig_ZeroSettingsAreTheTagDefaults(t *testing.T) {
	tagged := providertest.Defaults[Config](t)
	assert.Equal(t, tagged, Config{}.withDefaults())
	assert.Equal(t, tagged, tagged.withDefaults(), "a default is not defaulted again")
}

// connectionSettings are the PRAGMAs Open sets, as a connection reports
// them.
type connectionSettings struct {
	foreignKeys, busyMillis, queryOnly int
}

// readConnectionSettings reads them on a connection of db.
func readConnectionSettings(t *testing.T, db *sql.DB) connectionSettings {
	t.Helper()
	var got connectionSettings
	for _, read := range []struct {
		query string
		into  *int
	}{
		{`PRAGMA foreign_keys`, &got.foreignKeys},
		{`PRAGMA busy_timeout`, &got.busyMillis},
		{`PRAGMA query_only`, &got.queryOnly},
	} {
		err := db.QueryRowContext(t.Context(), read.query).Scan(read.into)
		require.NoError(t, err, read.query)
	}
	return got
}

// The connections of both pools have what Open sets whatever the DSN says,
// in each spelling Open refuses, which reaches no connection through it, and
// whether or not the connection keeps its statements.
func TestOpenPool_SetsItsConnectionsOverTheDSN(t *testing.T) {
	for _, params := range []string{
		"",
		"_foreign_keys=0",
		"_fk=0",
		"_pragma=foreign_keys(0)",
		"_pragma=foreign_keys=0",
		"_busy_timeout=1",
		"_timeout=1",
		"_pragma=busy_timeout(1)",
		"_pragma=busy_timeout=1",
		"_query_only=0",
		"_query_only=1",
		"_pragma=query_only(0)",
		"_pragma=query_only(1)",
	} {
		for _, pool := range []struct {
			name      string
			reader    bool
			cacheSize int
			want      connectionSettings
		}{
			{"writer", false, DefaultStatementCacheSize, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 0}},
			{"reader", true, DefaultStatementCacheSize, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 1}},
			{"writer without a statement cache", false, 0, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 0}},
			{"reader without a statement cache", true, 0, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 1}},
		} {
			t.Run(pool.name+" "+params, func(t *testing.T) {
				cfg := Config{}.withDefaults()
				dsn := filepath.Join(t.TempDir(), "app.db") + "?" + params
				pragmas := cfg.connectionPragmas(pool.reader)
				db, _, err := openPool(dsn, 1, pool.cacheSize, pragmas)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, db.Close()) })
				got := readConnectionSettings(t, db)
				assert.Equal(t, pool.want, got)
			})
		}
	}
}

// A spelling Open does not know opens, and changes nothing Open sets: the
// database's own connections write, and the reader's do not.
func TestOpen_HoldsItsSettingsInASpellingItDoesNotKnow(t *testing.T) {
	for _, params := range []string{
		"_pragma=/**/foreign_keys(0)",
		"_pragma=/**/busy_timeout(1)",
		"_pragma=/**/query_only(0)",
		"_pragma=/**/query_only(1)",
	} {
		t.Run(params, func(t *testing.T) {
			ctx := t.Context()
			dsn := filepath.Join(t.TempDir(), "app.db") + "?" + params
			opened, err := Open(ctx, Config{DSN: dsn, ReaderMaxOpenConns: 1})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			_, err = opened.DB().ExecContext(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY)`)
			require.NoError(t, err)
			_, err = opened.Reader().ExecContext(ctx, `CREATE TABLE others (id TEXT PRIMARY KEY)`)
			require.ErrorContains(t, err, "readonly")
			writer := readConnectionSettings(t, opened.DB())
			assert.Equal(t, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 0}, writer)
			reader := readConnectionSettings(t, opened.Reader())
			assert.Equal(t, connectionSettings{foreignKeys: 1, busyMillis: 5000, queryOnly: 1}, reader)
		})
	}
}
