//go:build unit

package quarrysql_test

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryprovider"
	"github.com/ashtonian/quarry/quarrysql"
)

type note struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Body string `json:"body" db:"body" quarry:"filter,patch"`
}

// The zero Config opens an in-memory database that resources run on, so a
// service starts with no setting given.
func TestOpen_DefaultsRunInMemory(t *testing.T) {
	opened, err := quarrysql.Open(t.Context(), quarrysql.Config{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	assert.Equal(t, quarrysql.Name, opened.Provider().Name())
	require.NoError(t, opened.Ping(t.Context()))

	db := opened.DB()
	_, err = db.ExecContext(t.Context(), `CREATE TABLE notes (id TEXT PRIMARY KEY, body TEXT NOT NULL)`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO notes VALUES ('n1', 'first')`)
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
	assert.Equal(t, "edited", page.Items[0].Body, "the one connection keeps the in-memory database")
}

// A Config that names its database alone opens with every default, through
// Open and through quarryprovider.Open: one connection, the busy timeout,
// the schema's foreign keys enforced and the statement cache.
func TestOpen_ADSNAloneTakesEveryDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(t *testing.T, cfg quarrysql.Config) *quarrysql.Database
	}{
		{name: "Open", open: func(t *testing.T, cfg quarrysql.Config) *quarrysql.Database {
			opened, err := quarrysql.Open(t.Context(), cfg)
			require.NoError(t, err)
			return opened
		}},
		{name: "quarryprovider.Open", open: func(t *testing.T, cfg quarrysql.Config) *quarrysql.Database {
			opened, err := quarryprovider.Open(t.Context(), quarrysql.Name, quarrysql.Choice(cfg))
			require.NoError(t, err)
			db, ok := opened.(*quarrysql.Database)
			require.True(t, ok)
			return db
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			opened := tc.open(t, quarrysql.Config{DSN: filepath.Join(t.TempDir(), "app.db")})
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			db := opened.DB()
			assert.Equal(t, 1, db.Stats().MaxOpenConnections)
			assert.Nil(t, opened.Reader(), "no reader pool")
			var busyMillis, foreignKeys int
			err := db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyMillis)
			require.NoError(t, err)
			assert.Equal(t, 5000, busyMillis)
			err = db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys)
			require.NoError(t, err)
			assert.Equal(t, 1, foreignKeys)
			before := opened.Statements()
			for range 2 {
				var one int
				err = db.QueryRowContext(ctx, `SELECT 1 AS kept_for_its_second_run`).Scan(&one)
				require.NoError(t, err)
			}
			after := opened.Statements()
			assert.Equal(t, uint64(1), after.Hits-before.Hits, "the connection kept the statement")
		})
	}
}

// busy_timeout is how long a connection waits for the write lock: its
// default when zero, and no wait at all when negative.
func TestOpen_BusyTimeout(t *testing.T) {
	for _, tc := range []struct {
		name       string
		timeout    time.Duration
		wantMillis int
	}{
		{name: "zero is the default", timeout: 0, wantMillis: 5000},
		{name: "a wait of its own", timeout: 2 * time.Second, wantMillis: 2000},
		{name: "negative waits none", timeout: -time.Second, wantMillis: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened, err := quarrysql.Open(t.Context(), quarrysql.Config{BusyTimeout: tc.timeout})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			var busyMillis int
			err = opened.DB().QueryRowContext(t.Context(), `PRAGMA busy_timeout`).Scan(&busyMillis)
			require.NoError(t, err)
			assert.Equal(t, tc.wantMillis, busyMillis)
		})
	}
}

// Open's connections enforce the schema's foreign keys, which carry out a
// has-many's OnDelete, unless no_foreign_keys says otherwise.
func TestOpen_EnforcesForeignKeys(t *testing.T) {
	for _, tc := range []struct {
		name          string
		noForeignKeys bool
		want          string
	}{
		{name: "by default", want: "FOREIGN KEY constraint failed"},
		{name: "no_foreign_keys", noForeignKeys: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := providertest.Defaults[quarrysql.Config](t)
			cfg.NoForeignKeys = tc.noForeignKeys
			opened, err := quarrysql.Open(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			db := opened.DB()
			_, err = db.ExecContext(t.Context(), `CREATE TABLE owners (id TEXT PRIMARY KEY)`)
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), `CREATE TABLE kids (id TEXT PRIMARY KEY, owner_id TEXT NOT NULL REFERENCES owners (id))`)
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), `INSERT INTO kids VALUES ('k1', 'none')`)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}

// quarryprovider opens the SQLite provider by its name, and refuses another
// name, naming the one the binary links.
func TestChoice_OpensByName(t *testing.T) {
	cfg := providertest.Defaults[quarrysql.Config](t)
	opened, err := quarryprovider.Open(t.Context(), quarrysql.Name, quarrysql.Choice(cfg))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	db, ok := opened.(*quarrysql.Database)
	require.True(t, ok, "the opened database is the provider's own, for its handle")
	require.NoError(t, db.DB().PingContext(t.Context()))

	_, err = quarryprovider.Open(t.Context(), "postgres", quarrysql.Choice(cfg))
	require.EqualError(t, err, `quarryprovider: provider: "postgres": this binary links sqlite`)
}

// Open's database begins every transaction IMMEDIATE, the application's
// own on DB() included, so a second writer waits for the first rather than
// committing between an update's read and its write.
func TestOpen_BeginsTransactionsImmediate(t *testing.T) {
	cfg := providertest.Defaults[quarrysql.Config](t)
	cfg.DSN = filepath.Join(t.TempDir(), "app.db")
	cfg.MaxOpenConns = 2
	cfg.BusyTimeout = -1
	opened, err := quarrysql.Open(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })

	first, err := opened.DB().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Rollback() })
	_, err = opened.DB().BeginTx(t.Context(), nil)
	require.ErrorContains(t, err, "database is locked", "the first transaction took the write lock as it began")
}

func TestOpen_RefusesNamingTheSetting(t *testing.T) {
	const secret = "s3cret"
	for _, tc := range []struct {
		name string
		edit func(*quarrysql.Config)
		want string
	}{
		{"a negative settle timeout", func(c *quarrysql.Config) { c.SettleTimeout = -time.Second }, "quarrysql: settle_timeout: -1s: must be positive"},
		{"a negative catalog timeout", func(c *quarrysql.Config) { c.CatalogTimeout = -time.Second }, "quarrysql: catalog_timeout: -1s: must be positive"},
		{"a PostgreSQL DSN", func(c *quarrysql.Config) { c.DSN = "postgres://app:" + secret + "@db/app" }, "quarrysql: dsn: a postgres connection string"},
		{"a bare file name", func(c *quarrysql.Config) { c.DSN = "app.db" }, "quarrysql: dsn: quarry: unsupported DSN"},
		{"a sqlite:// URL", func(c *quarrysql.Config) { c.DSN = "sqlite:///data/app.db" }, "quarrysql: dsn: a sqlite:// URL"},
		{"an extended-length path", func(c *quarrysql.Config) { c.DSN = `\\?\C:\data\app.db` }, "quarrysql: dsn: an extended-length path"},
		{"the DSN's write mode", func(c *quarrysql.Config) { c.DSN = "./app.db?_txlock=deferred" }, "quarrysql: dsn: _txlock: Open sets it"},
		{"the DSN's busy timeout", func(c *quarrysql.Config) { c.DSN = "./app.db?_busy_timeout=1" }, "quarrysql: dsn: _busy_timeout: Open sets it (the busy_timeout setting)"},
		{"the DSN's busy timeout alias", func(c *quarrysql.Config) { c.DSN = "./app.db?_timeout=1" }, "quarrysql: dsn: _timeout: Open sets it"},
		{"the DSN's busy timeout pragma", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=busy_timeout(1)" }, "quarrysql: dsn: _pragma=busy_timeout: Open sets it (the busy_timeout setting)"},
		{"the DSN's busy timeout pragma, assigned", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=busy_timeout=1" }, "quarrysql: dsn: _pragma=busy_timeout: Open sets it"},
		{"the DSN's foreign keys", func(c *quarrysql.Config) { c.DSN = "./app.db?_foreign_keys=0" }, "quarrysql: dsn: _foreign_keys: Open sets it (the no_foreign_keys setting)"},
		{"the DSN's foreign keys alias", func(c *quarrysql.Config) { c.DSN = "./app.db?_fk=0" }, "quarrysql: dsn: _fk: Open sets it (the no_foreign_keys setting)"},
		{"the DSN's foreign keys pragma", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=secure_delete(1)&_pragma=FOREIGN_KEYS(0)" }, "quarrysql: dsn: _pragma=foreign_keys: Open sets it (the no_foreign_keys setting)"},
		{"the DSN's foreign keys pragma, assigned", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=foreign_keys=0" }, "quarrysql: dsn: _pragma=foreign_keys: Open sets it"},
		{"the DSN's foreign keys pragma, of a schema", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=main.foreign_keys(0)" }, "quarrysql: dsn: _pragma=foreign_keys: Open sets it"},
		{"the DSN's foreign keys pragma, quoted", func(c *quarrysql.Config) { c.DSN = `./app.db?_pragma="main" . "foreign_keys" = 0` }, "quarrysql: dsn: _pragma=foreign_keys: Open sets it"},
		{"the DSN's read-only mode", func(c *quarrysql.Config) { c.DSN = "./app.db?_query_only=1" }, "quarrysql: dsn: _query_only: Open sets it (reader_max_open_conns"},
		{"the DSN's read-only mode, off", func(c *quarrysql.Config) {
			c.DSN = "./app.db?_query_only=0"
			c.ReaderMaxOpenConns = 1
		}, "quarrysql: dsn: _query_only: Open sets it (reader_max_open_conns"},
		{"the DSN's read-only pragma", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=query_only(1)" }, "quarrysql: dsn: _pragma=query_only: Open sets it (reader_max_open_conns"},
		{"the DSN's journal mode", func(c *quarrysql.Config) { c.DSN = "./app.db?_journal_mode=WAL" }, "quarrysql: dsn: _journal_mode: Open sets it (the journal_mode setting)"},
		{"the DSN's journal mode alias", func(c *quarrysql.Config) { c.DSN = "./app.db?_journal=WAL" }, "quarrysql: dsn: _journal: Open sets it (the journal_mode setting)"},
		{"the DSN's journal mode pragma", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=main.journal_mode(WAL)" }, "quarrysql: dsn: _pragma=journal_mode: Open sets it (the journal_mode setting)"},
		{"the DSN's synchronous", func(c *quarrysql.Config) { c.DSN = "./app.db?_synchronous=NORMAL" }, "quarrysql: dsn: _synchronous: Open sets it (the synchronous setting)"},
		{"the DSN's synchronous alias", func(c *quarrysql.Config) { c.DSN = "./app.db?_sync=1" }, "quarrysql: dsn: _sync: Open sets it (the synchronous setting)"},
		{"the DSN's synchronous pragma", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=synchronous(1)" }, "quarrysql: dsn: _pragma=synchronous: Open sets it (the synchronous setting)"},
		{"the DSN's cache size", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=cache_size(1)" }, "quarrysql: dsn: _pragma=cache_size: Open sets it (the cache_size setting)"},
		{"the DSN's memory map", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=mmap_size(1)" }, "quarrysql: dsn: _pragma=mmap_size: Open sets it (the mmap_size setting)"},
		{"the DSN's temporary store", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=temp_store(2)" }, "quarrysql: dsn: _pragma=temp_store: Open sets it (the temp_store setting)"},
		{"the DSN's checkpoint interval", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=wal_autocheckpoint(1)" }, "quarrysql: dsn: _pragma=wal_autocheckpoint: Open sets it (the wal_autocheckpoint setting)"},
		{"the DSN's journal size limit", func(c *quarrysql.Config) { c.DSN = "./app.db?_pragma=journal_size_limit(1)" }, "quarrysql: dsn: _pragma=journal_size_limit: Open sets it (the journal_size_limit setting)"},
		{"a journal mode that undoes nothing", func(c *quarrysql.Config) { c.JournalMode = "off" }, `quarrysql: journal_mode: "off": must be wal, delete, truncate, persist or memory`},
		{"a journal mode of an in-memory database", func(c *quarrysql.Config) { c.JournalMode = quarrysql.JournalModeWAL }, "quarrysql: journal_mode: wal: the DSN names an in-memory database, which keeps its journal in memory; leave it unset"},
		{"a journal mode of a shared in-memory database", func(c *quarrysql.Config) {
			c.DSN = "file:app?mode=memory&cache=shared"
			c.JournalMode = quarrysql.JournalModeDelete
		}, "quarrysql: journal_mode: delete: the DSN names an in-memory database"},
		{"an unknown synchronous", func(c *quarrysql.Config) { c.Synchronous = "FULL" }, `quarrysql: synchronous: "FULL": must be off, normal, full or extra`},
		{"an unknown temporary store", func(c *quarrysql.Config) { c.TempStore = "ram" }, `quarrysql: temp_store: "ram": must be default, file or memory`},
		{"a cache SQLite would read as none", func(c *quarrysql.Config) { c.CacheSize = 3_000_000_000 }, "quarrysql: cache_size: 3000000000: must fit in 32 bits"},
		{"a negative memory map", func(c *quarrysql.Config) { c.MmapSize = -1 }, "quarrysql: mmap_size: -1: must be from 0 to 2147418112"},
		{"a memory map SQLite would cut", func(c *quarrysql.Config) { c.MmapSize = 1 << 40 }, "quarrysql: mmap_size: 1099511627776: must be from 0 to 2147418112"},
		{"a checkpoint interval SQLite would read as never", func(c *quarrysql.Config) { c.WALAutocheckpoint = 3_000_000_000 }, "quarrysql: wal_autocheckpoint: 3000000000: must fit in 32 bits"},
		{"a malformed parameter", func(c *quarrysql.Config) { c.DSN = "./app.db?x=%zz" + secret }, "quarrysql: dsn: its parameters are no URL query"},
		{"a negative connection limit", func(c *quarrysql.Config) { c.MaxOpenConns = -1 }, "quarrysql: max_open_conns: -1: must be at least 1"},
		{"connections to a private in-memory database", func(c *quarrysql.Config) { c.MaxOpenConns = 2 }, "quarrysql: max_open_conns: 2: the DSN names an in-memory database without cache=shared"},
		{"connections to a private in-memory URI", func(c *quarrysql.Config) {
			c.DSN = "file:app?mode=memory"
			c.MaxOpenConns = 2
		}, "an in-memory database without cache=shared"},
		{"connections to an in-memory database that only looks shared", func(c *quarrysql.Config) {
			c.DSN = ":memory:?cache=shared"
			c.MaxOpenConns = 2
		}, "quarrysql: max_open_conns: 2: the DSN's cache=shared takes effect only in a file: URI; write file::memory:?cache=shared"},
		{"connections to a file that only looks shared", func(c *quarrysql.Config) {
			c.DSN = "./app.db?cache=shared"
			c.MaxOpenConns = 2
		}, "quarrysql: max_open_conns: 2: the DSN's cache=shared takes effect only in a file: URI"},
		{"a negative reader pool", func(c *quarrysql.Config) { c.ReaderMaxOpenConns = -1 }, "quarrysql: reader_max_open_conns: -1: must not be negative"},
		{"a reader of an in-memory database", func(c *quarrysql.Config) { c.ReaderMaxOpenConns = 2 }, "quarrysql: reader_max_open_conns: 2: the DSN names an in-memory database, which no other pool shares as a file; keep 0"},
		{"a reader of a shared in-memory database", func(c *quarrysql.Config) {
			c.DSN = "file:app?mode=memory&cache=shared"
			c.ReaderMaxOpenConns = 2
		}, "quarrysql: reader_max_open_conns: 2: the DSN names an in-memory database"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := providertest.Defaults[quarrysql.Config](t)
			tc.edit(&cfg)
			opened, err := quarrysql.Open(t.Context(), cfg)
			require.ErrorContains(t, err, tc.want)
			assert.Nil(t, opened)
			assert.NotContains(t, err.Error(), secret, "an error never quotes the DSN")
		})
	}
}

// reader_max_open_conns opens a read-only pool of the database's file
// beside it, with that many connections: it reads what the writer
// committed and writes nothing, and a read in its transaction, which
// begins DEFERRED, holds no lock the writer waits for in WAL mode. Ping
// covers both pools, and Close closes both.
func TestOpen_ReaderReadsTheFileAndWritesNothing(t *testing.T) {
	ctx := t.Context()
	cfg := providertest.Defaults[quarrysql.Config](t)
	cfg.DSN = filepath.Join(t.TempDir(), "app.db")
	cfg.JournalMode = quarrysql.JournalModeWAL
	cfg.BusyTimeout = -1
	cfg.ReaderMaxOpenConns = 2
	opened, err := quarrysql.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = opened.Close() })
	reader := opened.Reader()
	require.NotNil(t, reader)
	assert.Equal(t, 2, reader.Stats().MaxOpenConnections)
	require.NoError(t, opened.Ping(ctx))

	db := opened.DB()
	_, err = db.ExecContext(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY, body TEXT NOT NULL)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO notes VALUES ('n1', 'first')`)
	require.NoError(t, err)
	_, err = reader.ExecContext(ctx, `INSERT INTO notes VALUES ('n2', 'second')`)
	require.ErrorContains(t, err, "readonly", "the reader writes nothing (query_only)")

	read, err := reader.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = read.Rollback() })
	var body string
	require.NoError(t, read.QueryRowContext(ctx, `SELECT body FROM notes WHERE id = 'n1'`).Scan(&body))
	assert.Equal(t, "first", body)
	_, err = db.ExecContext(ctx, `UPDATE notes SET body = 'edited' WHERE id = 'n1'`)
	require.NoError(t, err, "the writer commits beside an open read, with no busy timeout to wait in")
	require.NoError(t, read.Rollback())

	require.NoError(t, opened.Close())
	require.Error(t, reader.PingContext(ctx), "Close closed the reader")
}

// A reader pool opens on a file in a rollback-journal mode too, where a read
// in its transaction holds the writer's commit until it ends, past the busy
// timeout here.
func TestOpen_AReaderInARollbackJournalModeHoldsTheWritersCommit(t *testing.T) {
	ctx := t.Context()
	opened, err := quarrysql.Open(ctx, quarrysql.Config{DSN: filepath.Join(t.TempDir(), "app.db"), BusyTimeout: -1, ReaderMaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = opened.Close() })
	db := opened.DB()
	_, err = db.ExecContext(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY)`)
	require.NoError(t, err)

	read, err := opened.Reader().BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = read.Rollback() })
	var held int
	require.NoError(t, read.QueryRowContext(ctx, `SELECT count(*) FROM notes`).Scan(&held))
	_, err = db.ExecContext(ctx, `INSERT INTO notes VALUES ('n1')`)
	require.ErrorContains(t, err, "database is locked")
	require.NoError(t, read.Rollback())
	_, err = db.ExecContext(ctx, `INSERT INTO notes VALUES ('n1')`)
	require.NoError(t, err)
}

// A file: URI to a shared in-memory database is one database on every
// connection: a table one creates is there on another.
func TestOpen_SharedInMemoryOnSeveralConnections(t *testing.T) {
	ctx := t.Context()
	cfg := providertest.Defaults[quarrysql.Config](t)
	cfg.DSN = "file:" + t.Name() + "?mode=memory&cache=shared"
	cfg.MaxOpenConns = 2
	opened, err := quarrysql.Open(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	first, err := opened.DB().Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, first.Close()) })
	second, err := opened.DB().Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	_, err = first.ExecContext(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY, body TEXT NOT NULL)`)
	require.NoError(t, err)
	var notes int
	err = second.QueryRowContext(ctx, `SELECT count(*) FROM notes`).Scan(&notes)
	require.NoError(t, err)
	assert.Zero(t, notes)
}

// A _pragma value is one PRAGMA: Open refuses one that a second statement
// follows before it opens the database, so nothing the DSN names runs.
func TestOpen_RefusesASecondStatementInAPragma(t *testing.T) {
	dir := t.TempDir()
	attached := filepath.Join(dir, "attached.db")
	pragma := url.QueryEscape("cache_size(-1000);ATTACH '" + attached + "' AS x")
	cfg := providertest.Defaults[quarrysql.Config](t)
	cfg.DSN = filepath.Join(dir, "app.db") + "?_pragma=" + pragma
	opened, err := quarrysql.Open(t.Context(), cfg)
	require.ErrorContains(t, err, "quarrysql: dsn: _pragma: a value holds a ;")
	assert.Nil(t, opened)
	assert.NotContains(t, err.Error(), attached, "an error never quotes the DSN")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, files, "neither database was created")
}

// Each connection of Open's database keeps the statements it runs, the
// writer's and the reader's, and Statements counts them across both pools;
// a zero statement_cache_size is the default, and a negative one keeps none.
func TestOpen_KeepsTheStatementsOfBothPools(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		want quarrysql.StatementStats
	}{
		{name: "by default", size: 0, want: quarrysql.StatementStats{Hits: 2, Misses: 2}},
		{name: "a size of its own", size: 4, want: quarrysql.StatementStats{Hits: 2, Misses: 2}},
		{name: "a negative statement_cache_size", size: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := providertest.Defaults[quarrysql.Config](t)
			cfg.DSN = filepath.Join(t.TempDir(), "app.db")
			cfg.JournalMode = quarrysql.JournalModeWAL
			cfg.ReaderMaxOpenConns = 1
			cfg.StatementCacheSize = tc.size
			opened, err := quarrysql.Open(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			before := opened.Statements()
			for _, db := range []*sql.DB{opened.DB(), opened.DB(), opened.Reader(), opened.Reader()} {
				var one int
				err = db.QueryRowContext(t.Context(), `SELECT 1 AS run_on_each_pool_twice`).Scan(&one)
				require.NoError(t, err)
			}
			after := opened.Statements()
			ran := quarrysql.StatementStats{
				Hits:      after.Hits - before.Hits,
				Misses:    after.Misses - before.Misses,
				Busy:      after.Busy - before.Busy,
				Evictions: after.Evictions - before.Evictions,
			}
			assert.Equal(t, tc.want, ran, "one connection a pool: its second run is a hit")
		})
	}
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
			ctx := t.Context()
			cfg := providertest.Defaults[quarrysql.Config](t)
			cfg.DSN = filepath.Join(t.TempDir(), "app.db")
			cfg.ReaderMaxOpenConns = 1
			owner, err := quarrysql.Open(ctx, cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, owner.Close()) })
			reader := owner.Reader()
			_, err = owner.DB().ExecContext(ctx, `CREATE TABLE notes (id TEXT PRIMARY KEY, body TEXT NOT NULL)`)
			require.NoError(t, err)
			if !tt.configured {
				cfg.ReaderMaxOpenConns = 0
			}
			opt := quarrysql.Reader(reader)
			_, err = quarrysql.Open(ctx, cfg, opt, quarrysql.SettleTimeout(-1))
			require.Error(t, err)
			require.NoError(t, owner.Ping(ctx))

			first, err := quarrysql.Open(ctx, cfg, opt)
			require.NoError(t, err)
			require.NoError(t, first.Close())
			require.NoError(t, owner.Ping(ctx))

			opened, err := quarrysql.Open(ctx, cfg, opt)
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
