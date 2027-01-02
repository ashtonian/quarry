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
	foreignKeys, busyMillis, queryOnly                                  int
	journalMode                                                         string
	synchronous, cacheSize, mmapSize, tempStore, checkpointPages, limit int
}

// defaultSettings are a connection's with every setting at its default, on a
// new file.
func defaultSettings(reader bool) connectionSettings {
	settings := connectionSettings{
		foreignKeys: 1, busyMillis: 5000,
		journalMode: "delete", synchronous: 2, cacheSize: -2000, mmapSize: 0, tempStore: 0, checkpointPages: 1000, limit: -1,
	}
	if reader {
		settings.queryOnly = 1
	}
	return settings
}

// readConnectionSettings reads them on a connection of db.
func readConnectionSettings(t *testing.T, db *sql.DB) connectionSettings {
	t.Helper()
	var got connectionSettings
	for _, read := range []struct {
		query string
		into  any
	}{
		{`PRAGMA foreign_keys`, &got.foreignKeys},
		{`PRAGMA busy_timeout`, &got.busyMillis},
		{`PRAGMA query_only`, &got.queryOnly},
		{`PRAGMA journal_mode`, &got.journalMode},
		{`PRAGMA synchronous`, &got.synchronous},
		{`PRAGMA cache_size`, &got.cacheSize},
		{`PRAGMA mmap_size`, &got.mmapSize},
		{`PRAGMA temp_store`, &got.tempStore},
		{`PRAGMA wal_autocheckpoint`, &got.checkpointPages},
		{`PRAGMA journal_size_limit`, &got.limit},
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
		"_synchronous=OFF",
		"_sync=OFF",
		"_pragma=synchronous(off)",
		"_pragma=cache_size(7)",
		"_pragma=mmap_size=4096",
		"_pragma=temp_store(memory)",
		"_pragma=wal_autocheckpoint(7)",
		"_pragma=journal_size_limit(7)",
	} {
		for _, pool := range []struct {
			name      string
			reader    bool
			cacheSize int
		}{
			{"writer", false, DefaultStatementCacheSize},
			{"reader", true, DefaultStatementCacheSize},
			{"writer without a statement cache", false, 0},
			{"reader without a statement cache", true, 0},
		} {
			t.Run(pool.name+" "+params, func(t *testing.T) {
				cfg := Config{}.withDefaults()
				dsn := filepath.Join(t.TempDir(), "app.db") + "?" + params
				pragmas := cfg.connectionPragmas(pool.reader)
				db, _, err := openPool(dsn, 1, pool.cacheSize, nil, pragmas)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, db.Close()) })
				got := readConnectionSettings(t, db)
				assert.Equal(t, defaultSettings(pool.reader), got)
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
		"_pragma=/**/synchronous(off)",
		"_pragma=/**/journal_size_limit(7)",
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
			assert.Equal(t, defaultSettings(false), writer)
			reader := readConnectionSettings(t, opened.Reader())
			assert.Equal(t, defaultSettings(true), reader)
		})
	}
}

// A Config that names its file alone leaves SQLite's own settings on the
// connections of both pools, and each setting given reaches them both.
func TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Config)
		want func(*connectionSettings)
	}{
		{"none given", func(*Config) {}, func(*connectionSettings) {}},
		{"journal_mode wal", func(c *Config) { c.JournalMode = JournalModeWAL }, func(s *connectionSettings) { s.journalMode = "wal" }},
		{"journal_mode delete", func(c *Config) { c.JournalMode = JournalModeDelete }, func(*connectionSettings) {}},
		{"journal_mode truncate", func(c *Config) { c.JournalMode = JournalModeTruncate }, func(s *connectionSettings) { s.journalMode = "truncate" }},
		{"journal_mode persist", func(c *Config) { c.JournalMode = JournalModePersist }, func(s *connectionSettings) { s.journalMode = "persist" }},
		{"journal_mode memory", func(c *Config) { c.JournalMode = JournalModeMemory }, func(s *connectionSettings) { s.journalMode = "memory" }},
		{"synchronous off", func(c *Config) { c.Synchronous = SynchronousOff }, func(s *connectionSettings) { s.synchronous = 0 }},
		{"synchronous normal", func(c *Config) { c.Synchronous = SynchronousNormal }, func(s *connectionSettings) { s.synchronous = 1 }},
		{"synchronous extra", func(c *Config) { c.Synchronous = SynchronousExtra }, func(s *connectionSettings) { s.synchronous = 3 }},
		{"cache_size in KiB", func(c *Config) { c.CacheSize = -8000 }, func(s *connectionSettings) { s.cacheSize = -8000 }},
		{"cache_size in pages", func(c *Config) { c.CacheSize = 500 }, func(s *connectionSettings) { s.cacheSize = 500 }},
		{"mmap_size", func(c *Config) { c.MmapSize = 1 << 20 }, func(s *connectionSettings) { s.mmapSize = 1 << 20 }},
		{"the largest mmap_size", func(c *Config) { c.MmapSize = maxMmapSize }, func(s *connectionSettings) { s.mmapSize = maxMmapSize }},
		{"temp_store file", func(c *Config) { c.TempStore = TempStoreFile }, func(s *connectionSettings) { s.tempStore = 1 }},
		{"temp_store memory", func(c *Config) { c.TempStore = TempStoreMemory }, func(s *connectionSettings) { s.tempStore = 2 }},
		{"wal_autocheckpoint", func(c *Config) { c.WALAutocheckpoint = 50 }, func(s *connectionSettings) { s.checkpointPages = 50 }},
		{"wal_autocheckpoint never", func(c *Config) { c.WALAutocheckpoint = -1 }, func(s *connectionSettings) { s.checkpointPages = 0 }},
		{"journal_size_limit", func(c *Config) { c.JournalSizeLimit = 1 << 20 }, func(s *connectionSettings) { s.limit = 1 << 20 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{DSN: filepath.Join(t.TempDir(), "app.db"), ReaderMaxOpenConns: 1}
			tc.edit(&cfg)
			opened, err := Open(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			for _, pool := range []struct {
				name   string
				db     *sql.DB
				reader bool
			}{{"the database's own", opened.DB(), false}, {"the reader's", opened.Reader(), true}} {
				want := defaultSettings(pool.reader)
				tc.want(&want)
				got := readConnectionSettings(t, pool.db)
				assert.Equal(t, want, got, pool.name)
			}
		})
	}
}

// Without journal_mode a file keeps the mode it has, on each connection: the
// default of a new file would turn one in WAL mode back.
func TestOpen_LeavesAFileItsJournalMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	for _, mode := range []JournalMode{JournalModeWAL, "", JournalModeDelete} {
		opened, err := Open(t.Context(), Config{DSN: path, JournalMode: mode, ReaderMaxOpenConns: 1})
		require.NoError(t, err)
		want := "wal"
		if mode == JournalModeDelete {
			want = "delete"
		}
		assert.Equal(t, want, readConnectionSettings(t, opened.DB()).journalMode, "journal_mode %q", mode)
		assert.Equal(t, want, readConnectionSettings(t, opened.Reader()).journalMode, "journal_mode %q, the reader's", mode)
		require.NoError(t, opened.Close())
	}
}

// SQLite answers a journal mode it cannot give a database with the one it
// keeps, and no error: a temporary database, which the DSN does not show to be
// one, has no write-ahead log.
func TestOpen_RefusesAJournalModeSQLiteDoesNotTake(t *testing.T) {
	_, err := Open(t.Context(), Config{DSN: "file:", JournalMode: JournalModeWAL})
	require.ErrorContains(t, err, "PRAGMA journal_mode = wal: SQLite keeps this database in delete")
}
