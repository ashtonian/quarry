//go:build integration

package quarrysql_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarrysql"
)

func TestCheck_LiveUnique(t *testing.T) {
	type item struct {
		ID        string     `json:"id" db:"id"`
		SKU       string     `json:"sku" db:"sku"`
		DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
	}
	for _, tc := range []struct {
		name, index, shadow string
		wantMismatch        bool
	}{
		{"quoted column", `(sku) WHERE"deleted_at" IS NULL`, "", false},
		{"bracketed column", `(sku) WHERE[deleted_at] IS NULL`, "", false},
		{"backtick column", "(sku) WHERE`deleted_at` IS NULL", "", false},
		{"temp index cannot supply the column", "(other) WHERE deleted_at IS NULL", "sku", true},
		{"temp index cannot hide the column", "(sku) WHERE deleted_at IS NULL", "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := quarrysql.MemoryDB(t)
			dbtest.Exec(t, db,
				"CREATE TABLE items (id TEXT PRIMARY KEY, sku TEXT, other TEXT, deleted_at TEXT)",
				"CREATE UNIQUE INDEX items_sku ON items "+tc.index)
			if tc.shadow != "" {
				dbtest.Exec(t, db, "CREATE TEMP TABLE unrelated (sku TEXT, other TEXT)",
					"CREATE UNIQUE INDEX temp.items_sku ON unrelated ("+tc.shadow+")")
			}
			p, err := quarrysql.New(t.Context(), db)
			require.NoError(t, err)
			quarry.MustNew[item](p, "items", quarry.DeletedColumn("deleted_at"), quarry.LiveUnique("items_sku", "sku"))
			err = p.Check(t.Context())
			if tc.wantMismatch {
				var mismatch *quarryerr.DeclarationError
				require.ErrorAs(t, err, &mismatch)
				require.Contains(t, mismatch.Declared, "items_sku")
				return
			}
			require.NoError(t, err)
		})
	}
}

// collatedConnector connects to a fresh database in memory by a driver of its
// own.
type collatedConnector struct{ driver *sqlite.Driver }

func (c collatedConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(dbtest.SQLiteDSN)
	return conn, err
}

func (c collatedConnector) Driver() driver.Driver { return c.driver }

// collatedDB is a fresh database in memory with quarry's functions and the
// application's collation ITEM_CODES.
func collatedDB(t *testing.T) *sql.DB {
	t.Helper()
	d := &sqlite.Driver{}
	require.NoError(t, quarrysql.RegisterOn(d))
	require.NoError(t, d.RegisterCollationUtf8("ITEM_CODES", strings.Compare))
	db := sql.OpenDB(collatedConnector{driver: d})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// A key is refused when its column compares as quarry pairs no key with its
// row, and when the only index that holds it unique tells apart two keys the
// column holds equal.
func TestCheck_KeyComparison(t *testing.T) {
	type item struct {
		Code string `json:"code" db:"code"`
		Name string `json:"name" db:"name"`
	}
	for _, tc := range []struct {
		name, column, index string
		refused             string
	}{
		{name: "BINARY", column: "code TEXT PRIMARY KEY"},
		{name: "NOCASE", column: "code TEXT COLLATE NOCASE PRIMARY KEY"},
		{name: "quarry's decimal collation", column: "code TEXT COLLATE " + quarrysql.DecimalCollation + " PRIMARY KEY"},
		{name: "a NOCASE index of a BINARY column", column: "code TEXT NOT NULL", index: "(code COLLATE NOCASE)"},
		{name: "RTRIM", column: "code TEXT COLLATE RTRIM PRIMARY KEY", refused: "code COLLATE RTRIM"},
		{name: "the application's collation", column: "code TEXT COLLATE ITEM_CODES PRIMARY KEY", refused: "code COLLATE ITEM_CODES"},
		{name: "a BINARY index of a NOCASE column", column: "code TEXT COLLATE NOCASE NOT NULL", index: "(code COLLATE BINARY)", refused: "compares code by a collation of its own"},
		{name: "a NOCASE index of an RTRIM column", column: "code TEXT COLLATE RTRIM NOT NULL", index: "(code COLLATE NOCASE)", refused: "compares code by a collation of its own"},
		{name: "a second index that holds it", column: "code TEXT COLLATE NOCASE PRIMARY KEY", index: "(code COLLATE BINARY)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := collatedDB(t)
			dbtest.Exec(t, db, "CREATE TABLE items ("+tc.column+", name TEXT)")
			if tc.index != "" {
				dbtest.Exec(t, db, "CREATE UNIQUE INDEX items_code ON items "+tc.index)
			}
			p, err := quarrysql.New(t.Context(), db)
			require.NoError(t, err)
			quarry.MustNew[item](p, "items", quarry.PrimaryKey("code"))
			err = p.Check(t.Context())
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			var refused *quarryerr.DeclarationError
			require.ErrorAs(t, err, &refused)
			require.Contains(t, refused.Database, tc.refused)
		})
	}
}
