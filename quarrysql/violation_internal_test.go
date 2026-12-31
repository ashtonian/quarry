//go:build unit

package quarrysql

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/ashtonian/quarry/quarryerr"
)

// The violations SQLite reports through modernc.org/sqlite, classified from
// the driver's own errors: a unique violation by its columns or its
// expression index's name, either key as unique, a check by its name or its
// expression, a foreign key by kind alone, a NOT NULL by its column and
// that column's table; a trigger's RAISE of a violation's text is none.
func TestViolation_ClassifiesTheDriversErrors(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(1)")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	schema := []string{
		`CREATE TABLE owners (id INTEGER PRIMARY KEY)`,
		`INSERT INTO owners VALUES (1)`,
		`CREATE TABLE items (
			id INTEGER PRIMARY KEY,
			sku TEXT UNIQUE,
			a TEXT, b TEXT,
			name TEXT,
			n INTEGER CONSTRAINT positive CHECK (n > 0),
			m INTEGER CHECK (m < (10)),
			owner INTEGER REFERENCES owners (id),
			required TEXT NOT NULL DEFAULT 'x',
			raised TEXT,
			UNIQUE (a, b)
		)`,
		`CREATE UNIQUE INDEX items_lower_name ON items (lower(name))`,
		`CREATE TABLE codes (code TEXT PRIMARY KEY) WITHOUT ROWID`,
		`CREATE TABLE restricted_owners (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE restricted_items (id INTEGER PRIMARY KEY, owner INTEGER REFERENCES restricted_owners (id) ON DELETE RESTRICT)`,
		`INSERT INTO restricted_owners VALUES (1)`,
		`INSERT INTO restricted_items VALUES (1, 1)`,
		`INSERT INTO codes VALUES ('c')`,
		`CREATE TRIGGER items_raise BEFORE INSERT ON items WHEN NEW.raised IS NOT NULL
			BEGIN SELECT RAISE(ABORT, 'UNIQUE constraint failed: items.raised'); END`,
		`INSERT INTO items (id, sku, a, b, name) VALUES (1, 's', 'a', 'b', 'n')`,
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range schema {
		_, err := db.ExecContext(t.Context(), stmt)
		require.NoError(t, err, stmt)
	}

	for _, tt := range []struct {
		name       string
		stmt       string
		violated   bool
		kind       quarryerr.ConstraintKind
		constraint string
		columns    []string
		table      string
	}{
		{name: "a column's unique", stmt: `INSERT INTO items (id, sku) VALUES (2, 's')`, violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"sku"}, table: "items"},
		{name: "a composite unique", stmt: `INSERT INTO items (id, a, b) VALUES (2, 'a', 'b')`, violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"a", "b"}, table: "items"},
		{name: "a rowid key", stmt: `INSERT INTO items (id) VALUES (1)`, violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"id"}, table: "items"},
		{name: "a WITHOUT ROWID key", stmt: `INSERT INTO codes VALUES ('c')`, violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"code"}, table: "codes"},
		{name: "an index over an expression", stmt: `INSERT INTO items (id, name) VALUES (2, 'N')`, violated: true, kind: quarryerr.ConstraintUnique, constraint: "items_lower_name"},
		{name: "a named check", stmt: `INSERT INTO items (id, n) VALUES (2, 0)`, violated: true, kind: quarryerr.ConstraintCheck, constraint: "positive"},
		{name: "an unnamed check, its expression ending in parenthesised digits", stmt: `INSERT INTO items (id, m) VALUES (2, 10)`, violated: true, kind: quarryerr.ConstraintCheck, constraint: "m < (10)"},
		{name: "a foreign key", stmt: `INSERT INTO items (id, owner) VALUES (2, 9)`, violated: true, kind: quarryerr.ConstraintReference},
		{name: "a foreign key that restricts a delete", stmt: `DELETE FROM restricted_owners WHERE id = 1`, violated: true, kind: quarryerr.ConstraintReference},
		{name: "NOT NULL", stmt: `INSERT INTO items (id, required) VALUES (2, NULL)`, violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"required"}, table: "items"},
		{name: "a trigger's RAISE of a unique violation's text", stmt: `INSERT INTO items (id, raised) VALUES (2, 'r')`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, stmtErr := db.ExecContext(t.Context(), tt.stmt)
			require.Error(t, stmtErr)
			v, violated := violation(stmtErr)
			require.Equal(t, tt.violated, violated, "%v", stmtErr)
			if !violated {
				return
			}
			assert.Equal(t, tt.kind, v.Kind)
			assert.Equal(t, tt.constraint, v.Constraint)
			assert.Equal(t, tt.columns, v.Columns)
			assert.Equal(t, tt.table, v.Table)
			assert.Same(t, stmtErr, v.Err)
		})
	}
}

// A driver that reports no result code is classified by SQLite's message
// alone, wherever its error carries it.
func TestViolation_ClassifiesAnUncodedMessage(t *testing.T) {
	for _, tt := range []struct {
		name       string
		msg        string
		violated   bool
		kind       quarryerr.ConstraintKind
		constraint string
		columns    []string
		table      string
	}{
		{name: "a unique, wrapped", msg: "exec: UNIQUE constraint failed: items.a, items.b", violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"a", "b"}, table: "items"},
		{name: "an unqualified column", msg: "UNIQUE constraint failed: sku", violated: true, kind: quarryerr.ConstraintUnique, columns: []string{"sku"}},
		{name: "an index over an expression", msg: "UNIQUE constraint failed: index 'items_lower_name'", violated: true, kind: quarryerr.ConstraintUnique, constraint: "items_lower_name"},
		{name: "a check", msg: "CHECK constraint failed: positive", violated: true, kind: quarryerr.ConstraintCheck, constraint: "positive"},
		{name: "an unnamed check ending in parenthesised digits", msg: "CHECK constraint failed: m < (10)", violated: true, kind: quarryerr.ConstraintCheck, constraint: "m < (10)"},
		{name: "a foreign key", msg: "FOREIGN KEY constraint failed", violated: true, kind: quarryerr.ConstraintReference},
		{name: "NOT NULL", msg: "NOT NULL constraint failed: items.required", violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"required"}, table: "items"},
		{name: "NOT NULL of an unqualified column", msg: "NOT NULL constraint failed: required", violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"required"}},
		{name: "no violation", msg: "no such table: items"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := errors.New(tt.msg)
			v, violated := violation(err)
			require.Equal(t, tt.violated, violated)
			if !violated {
				return
			}
			assert.Equal(t, tt.kind, v.Kind)
			assert.Equal(t, tt.constraint, v.Constraint)
			assert.Equal(t, tt.columns, v.Columns)
			assert.Equal(t, tt.table, v.Table)
		})
	}
}
