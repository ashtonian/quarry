//go:build integration

package quarrysql_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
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

// SQLite prepares again, for each table of the schema, a view that names a
// missing one whenever it lists the tables. The check still names what is
// missing within its timeout, over a schema of many tables.
func TestCheck_AViewOfAMissingTable(t *testing.T) {
	const tables = 250
	type item struct {
		ID string `json:"id" db:"id"`
	}
	db := quarrysql.MemoryDB(t)
	check := func() error {
		p, err := quarrysql.New(t.Context(), db)
		require.NoError(t, err)
		for i := range tables {
			quarry.MustNew[item](p, fmt.Sprintf("items_%d", i))
		}
		err = p.Check(t.Context())
		return err
	}
	reads := make([]string, 0, tables)
	for i := range tables {
		dbtest.Exec(t, db, fmt.Sprintf("CREATE TABLE items_%d (id TEXT PRIMARY KEY)", i))
		reads = append(reads, fmt.Sprintf("SELECT id FROM items_%d", i))
	}
	dbtest.Exec(t, db, "CREATE VIEW all_items AS "+strings.Join(reads, " UNION ALL "))
	require.NoError(t, check())

	dbtest.Exec(t, db, "DROP TABLE items_249")
	err := check()
	require.ErrorIs(t, err, quarry.ErrTableNotFound)
	require.ErrorContains(t, err, "items_249")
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
		{name: "an RTRIM index of a NOCASE column", column: "code TEXT COLLATE NOCASE NOT NULL", index: "(code COLLATE RTRIM)", refused: "compares code by a collation of its own"},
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

// Check compares a foreign key's columns as SQLite compares column names,
// ignoring ASCII case: a key is a relation's however the table, or the key,
// spells its columns.
func TestCheck_ForeignKeyColumnsInAnyCase(t *testing.T) {
	type order struct {
		ID       string `json:"id" db:"id"`
		TenantID string `json:"tenant_id" db:"tenant_id"`
	}
	type line struct {
		ID       string  `json:"id" db:"id"`
		TenantID string  `json:"tenant_id" db:"tenant_id"`
		OrderID  *string `json:"order_id" db:"order_id"`
	}
	const orders = "CREATE TABLE fk_orders (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, UNIQUE (tenant_id, id))"
	lines := func(columns, key string) string {
		create := "CREATE TABLE fk_lines (" + columns + ", FOREIGN KEY " + key + ")"
		return create
	}
	const lower, upper = "id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, order_id TEXT", "ID TEXT PRIMARY KEY, TENANT_ID TEXT NOT NULL, ORDER_ID TEXT"
	for _, tc := range []struct {
		name, orders, columns, key string
	}{
		{"one case", orders, lower, "(order_id) REFERENCES fk_orders(id)"},
		{"the referenced column in another", orders, lower, "(order_id) REFERENCES fk_orders(ID)"},
		{"the key's column in another", orders, lower, "(Order_ID) REFERENCES fk_orders(id)"},
		{"the referenced table in another", orders, lower, "(order_id) REFERENCES FK_Orders(id)"},
		{"both tables' columns in another", strings.ToUpper(orders), upper, "(ORDER_ID) REFERENCES fk_orders(ID)"},
		{"both tables' columns in another, the key as declared", strings.ToUpper(orders), upper, "(order_id) REFERENCES fk_orders(id)"},
		{"both tables' columns in another, the primary key unnamed", strings.ToUpper(orders), upper, "(ORDER_ID) REFERENCES fk_orders"},
		{"a tenant pair", orders, upper, "(TENANT_ID, ORDER_ID) REFERENCES fk_orders(Tenant_ID, ID)"},
	} {
		ordersDef := quarry.MustDefine[order]("fk_orders", quarry.TenantColumn("tenant_id"))
		linesDef := quarry.MustDefine[line]("fk_lines", quarry.TenantColumn("tenant_id"))
		tenanted := strings.Contains(tc.key, "TENANT_ID")
		var reaches []quarry.RelationOption
		if !tenanted {
			// A key of one column holds no tenant.
			reaches = append(reaches, quarry.PolicyScoped())
		}
		for _, relation := range []struct {
			name, action string
			rel          quarry.ModelRelation
			refused      bool
		}{
			{"Cascade", "CASCADE", quarry.Related(ordersDef, "lines", quarry.HasMany(linesDef, "order_id", quarry.OnDelete(quarry.Cascade))), false},
			{"SetNull", "SET NULL", quarry.Related(ordersDef, "lines", quarry.HasMany(linesDef, "order_id", quarry.OnDelete(quarry.SetNull))), tenanted},
			{"Orphan", "CASCADE", quarry.Related(ordersDef, "lines", quarry.HasMany(linesDef, "order_id", quarry.OnDelete(quarry.Orphan))), true},
			{"BelongsTo", "NO ACTION", quarry.Related(linesDef, "order", quarry.BelongsTo(ordersDef, "order_id", reaches...)), false},
			{"BelongsTo, Unenforced", "NO ACTION", quarry.Related(linesDef, "order", quarry.BelongsTo(ordersDef, "order_id", quarry.Unenforced())), true},
		} {
			t.Run(tc.name+", "+relation.name, func(t *testing.T) {
				db := quarrysql.MemoryDB(t)
				dbtest.Exec(t, db, tc.orders, lines(tc.columns, tc.key+" ON DELETE "+relation.action))
				p, err := quarrysql.New(t.Context(), db)
				require.NoError(t, err)
				model, err := quarry.NewModel(relation.rel)
				require.NoError(t, err)
				_, err = model.Bind(p)
				require.NoError(t, err)
				err = p.Check(t.Context())
				if !relation.refused {
					require.NoError(t, err)
					return
				}
				var refused *quarryerr.DeclarationError
				require.ErrorAs(t, err, &refused)
				require.Contains(t, refused.Database, "its foreign key (")
			})
		}
	}
}
