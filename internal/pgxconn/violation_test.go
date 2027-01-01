//go:build unit

package pgxconn

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryerr"
)

// A statement's failure is classified by its SQLSTATE: a unique, a
// reference and a check violation by the constraint the server names, a
// NOT NULL violation by its column, from the error's column field or,
// where the server leaves that empty, from its message, and its table
// where the server names one. A value its column cannot hold names nothing.
// Any other failure is no violation.
func TestViolation_ClassifiesBySQLState(t *testing.T) {
	for _, tt := range []struct {
		name       string
		err        error
		violated   bool
		kind       quarryerr.ConstraintKind
		constraint string
		columns    []string
		table      string
	}{
		{name: "a unique", err: &pgconn.PgError{Code: "23505", ConstraintName: "items_sku"}, violated: true, kind: quarryerr.ConstraintUnique, constraint: "items_sku"},
		{name: "a reference", err: &pgconn.PgError{Code: "23503", ConstraintName: "items_owner_fkey"}, violated: true, kind: quarryerr.ConstraintReference, constraint: "items_owner_fkey"},
		{name: "a restricted reference", err: &pgconn.PgError{Code: "23001", ConstraintName: "items_owner_restrict"}, violated: true, kind: quarryerr.ConstraintReference, constraint: "items_owner_restrict"},
		{name: "a check", err: &pgconn.PgError{Code: "23514", ConstraintName: "items_rank_check"}, violated: true, kind: quarryerr.ConstraintCheck, constraint: "items_rank_check"},
		{
			name:     "NOT NULL, the column and table in the error's fields",
			err:      &pgconn.PgError{Code: "23502", TableName: "items", ColumnName: "name", Message: `null value in column "name" of relation "items" violates not-null constraint`},
			violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"name"}, table: "items",
		},
		{
			name:     "NOT NULL, the column in the message alone",
			err:      &pgconn.PgError{Code: "23502", Message: `null value in column "name" violates not-null constraint`},
			violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"name"},
		},
		{
			name:     "NOT NULL, the fields over a message in another language",
			err:      &pgconn.PgError{Code: "23502", TableName: "items", ColumnName: "name", Message: `NULL-Wert in Spalte »name« verletzt Not-Null-Constraint`},
			violated: true, kind: quarryerr.ConstraintNotNull, columns: []string{"name"}, table: "items",
		},
		{name: "NOT NULL naming no column", err: &pgconn.PgError{Code: "23502", Message: `NULL-Wert in Spalte »name« verletzt Not-Null-Constraint`}, violated: true, kind: quarryerr.ConstraintNotNull},
		{name: "NOT NULL, a message cut short", err: &pgconn.PgError{Code: "23502", Message: `null value in column "na`}, violated: true, kind: quarryerr.ConstraintNotNull},
		{name: "a string past its column's length", err: &pgconn.PgError{Code: "22001"}, violated: true, kind: quarryerr.ConstraintRange},
		{name: "a number past its column's range", err: &pgconn.PgError{Code: "22003"}, violated: true, kind: quarryerr.ConstraintRange},
		{name: "a bit string of another length", err: &pgconn.PgError{Code: "22026"}, violated: true, kind: quarryerr.ConstraintRange},
		{name: "a value past a search vector's limit", err: &pgconn.PgError{Code: "54000", Routine: "make_tsvector"}, violated: true, kind: quarryerr.ConstraintRange},
		{name: "a value past an index entry's", err: &pgconn.PgError{Code: "54000", Routine: "_bt_check_third_page", ConstraintName: "items_code", TableName: "items"}, violated: true, kind: quarryerr.ConstraintRange, constraint: "items_code", table: "items"},
		{name: "transaction ids running out", err: &pgconn.PgError{Code: "54000", Routine: "GetNewTransactionId"}},
		{name: "CockroachDB's limit on a transaction's rows", err: &pgconn.PgError{Code: "54000", Message: "txn has written 3 rows, which is above the limit"}},
		{name: "another class 23 failure", err: &pgconn.PgError{Code: "23002"}},
		{name: "a syntax error", err: &pgconn.PgError{Code: "42601"}},
		{name: "no server error", err: errors.New("connection reset")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wrapped := errors.Join(errors.New("statement"), tt.err)
			v, violated := violation(wrapped)
			require.Equal(t, tt.violated, violated)
			if !violated {
				return
			}
			assert.Equal(t, tt.kind, v.Kind)
			assert.Equal(t, tt.constraint, v.Constraint)
			assert.Equal(t, tt.columns, v.Columns)
			assert.Equal(t, tt.table, v.Table)
			assert.Same(t, wrapped, v.Err)
		})
	}
}
