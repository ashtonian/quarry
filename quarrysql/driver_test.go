//go:build unit

package quarrysql

import (
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/ashtonian/quarry/quarryprovider"
)

// namedDriver is a driver of a test's own whose databases answer label() with
// name.
func namedDriver(t *testing.T, name string) *sqlite.Driver {
	t.Helper()
	d := &sqlite.Driver{}
	err := d.RegisterDeterministicScalarFunction("label", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return name, nil
	})
	require.NoError(t, err)
	return d
}

// label is what label() answers on db.
func label(t *testing.T, db *sql.DB) (string, error) {
	t.Helper()
	var name string
	err := db.QueryRowContext(t.Context(), `SELECT label()`).Scan(&name)
	return name, err
}

// Two databases of one process, each on a driver of its own, have what was
// registered on their own driver alone, and quarry's functions both. One
// without a driver of its own has neither's.
func TestOnDriver_KeepsTwoDatabasesApart(t *testing.T) {
	open := func(t *testing.T, opts ...OpenOption) *Database {
		t.Helper()
		opened, err := Open(t.Context(), Config{DSN: filepath.Join(t.TempDir(), "app.db"), ReaderMaxOpenConns: 1}, opts...)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, opened.Close()) })
		return opened
	}
	for _, name := range []string{"orders", "billing"} {
		registered, err := NewDriver(namedDriver(t, name))
		require.NoError(t, err)
		opened := open(t, OnDriver(registered))
		for _, db := range []*sql.DB{opened.DB(), opened.Reader()} {
			got, err := label(t, db)
			require.NoError(t, err)
			assert.Equal(t, name, got)
			var decimal string
			require.NoError(t, db.QueryRowContext(t.Context(), `SELECT parse_decimal('1.50')`).Scan(&decimal))
			assert.Equal(t, "1.5", decimal)
		}
	}
	_, err := label(t, open(t).DB())
	require.ErrorContains(t, err, "no such function: label")
}

// On a driver of the application's own, Open sets every connection of both
// pools up as it does on the package-level one, over what the driver's own
// connection hook sets, and keeps their statements. Two databases share the
// driver.
func TestOnDriver_TakesEverySettingAndKeepsStatements(t *testing.T) {
	d := &sqlite.Driver{}
	hooked := 0
	d.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
		hooked++
		_, err := conn.ExecContext(t.Context(), `PRAGMA synchronous = off`, nil)
		return err
	})
	registered, err := NewDriver(d)
	require.NoError(t, err)
	for range 2 {
		cfg := Config{
			DSN: filepath.Join(t.TempDir(), "app.db"), ReaderMaxOpenConns: 1, NoForeignKeys: true,
			JournalMode: JournalModeWAL, CacheSize: 500, MmapSize: 1 << 20, TempStore: TempStoreMemory, WALAutocheckpoint: 50, JournalSizeLimit: 1 << 20,
		}
		choice := Choice(cfg, OnDriver(registered), RequireTenancy())
		chosen, err := quarryprovider.Open(t.Context(), Name, choice)
		require.NoError(t, err)
		opened, ok := chosen.(*Database)
		require.True(t, ok)
		t.Cleanup(func() { require.NoError(t, opened.Close()) })
		for _, pool := range []struct {
			db        *sql.DB
			queryOnly int
		}{{opened.DB(), 0}, {opened.Reader(), 1}} {
			assert.Equal(t, connectionSettings{
				busyMillis: 5000, queryOnly: pool.queryOnly, journalMode: "wal", synchronous: 2,
				cacheSize: 500, mmapSize: 1 << 20, tempStore: 2, checkpointPages: 50, limit: 1 << 20,
			}, readConnectionSettings(t, pool.db))
			before := opened.Statements()
			for range 2 {
				var one int
				require.NoError(t, pool.db.QueryRowContext(t.Context(), `SELECT 1 AS kept_for_its_second_run`).Scan(&one))
			}
			after := opened.Statements()
			assert.Equal(t, uint64(1), after.Hits-before.Hits, "the connection kept the statement")
		}
	}
	assert.Equal(t, 4, hooked, "the hook ran on each connection of both databases")
}

func TestOnDriver_RefusesNone(t *testing.T) {
	_, err := NewDriver(nil)
	require.EqualError(t, err, "quarrysql: nil driver")
	_, err = Open(t.Context(), Config{}, OnDriver(nil))
	require.EqualError(t, err, "quarrysql: OnDriver: nil driver")
}

// A driver's connector refuses what the package's does, as it is made.
func TestDriver_NewConnectorRefuses(t *testing.T) {
	registered, err := NewDriver(&sqlite.Driver{})
	require.NoError(t, err)
	_, err = registered.NewConnector(":memory:", -1)
	require.EqualError(t, err, "quarrysql: statement cache size: -1: must not be negative")
	_, err = registered.NewConnector("./app.db?vfs=%zz", 0)
	require.ErrorContains(t, err, "quarrysql: opening the database: ")
}
