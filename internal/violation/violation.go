// Package violation tells the violation of a constraint a database reports as
// the error the write returns (quarryerr.ConstraintError): the constraint by its
// declaration, the members of the write's body that gave the refused values, and
// the row of its batch. A database reports little of it: PostgreSQL and
// CockroachDB a constraint's name, SQLite a unique constraint's columns, and
// none the value a column cannot hold. What the statement wrote (Written) and
// what the catalog declares tell the rest.
package violation

import (
	"slices"
	"strings"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// Error is v, a violation by w, a write of r's table, as the error the write
// returns, with the members that gave the refused values, as far as they are
// known:
//
//   - A unique violation names the declared unique constraint (Unique) or the
//     key it violates, each found by the database's name for it or, where the
//     database reports columns of r's table and no name, by its columns.
//   - A reference's names the foreign key's columns as the catalog declares
//     them (Constraints), for a table w wrote.
//   - A NOT NULL violation names the member whose column it is
//     (Written.Nullable), unless the database names another table than r's, as
//     PostgreSQL and SQLite do for a row a trigger writes; CockroachDB names no
//     table, so there the column's name alone decides.
//   - A value its column cannot hold is told by what w wrote (blameRange), and
//     one past a size limit of the database's by its length (blameLength).
//
// A violation of anything else names what the database reports.
func Error(r *backend.Resource, v backend.Violation, w Written) *quarryerr.ConstraintError {
	err := &quarryerr.ConstraintError{Table: r.Table, Kind: v.Kind, Constraint: v.Constraint, Columns: v.Columns, Index: w.Index, Err: v.Err}
	switch v.Kind {
	case quarryerr.ConstraintNotNull:
		ours := v.Table == "" || v.Table == r.Table
		if !ours || len(v.Columns) != 1 {
			return err
		}
		member, given := w.Nullable[v.Columns[0]]
		if given {
			err.Members = []string{member}
		}
	case quarryerr.ConstraintRange:
		if v.TooLong {
			blameLength(err, w.Rows)
			return err
		}
		blameRange(err, w.Rows)
	case quarryerr.ConstraintUnique:
		nameUnique(r, err, v, w)
	case quarryerr.ConstraintReference:
		w.nameConstraint(err, v)
	}
	return err
}

// nameUnique completes err, the error of v, a unique violation by w, with the
// constraint: one r declares, the key, or one only the catalog does.
func nameUnique(r *backend.Resource, err *quarryerr.ConstraintError, v backend.Violation, w Written) {
	byColumns := v.Constraint == "" && on(v, r.Table)
	for _, u := range r.Unique {
		named := v.Constraint != "" && v.Constraint == u.Name
		covered := byColumns && backend.SameColumns(v.Columns, u.Columns)
		if named || covered {
			err.Constraint, err.Columns = u.Name, slices.Clone(u.Columns)
			err.Members = w.Members(r.Table, u.Columns)
			return
		}
	}
	keyed := v.Constraint != "" && v.Constraint == w.Constraints.Key
	keyCovered := byColumns && backend.SameColumns(v.Columns, r.Key)
	if keyed || keyCovered {
		err.Key, err.Constraint, err.Columns = true, "", slices.Clone(r.Key)
		err.Members = w.Members(r.Table, r.Key)
		return
	}
	w.nameConstraint(err, v)
}

// nameConstraint completes err, the error of v, a violation the resource
// declares nothing of, with the constraint's columns and their members, where
// it is of a table the statement wrote. Any other, such as a foreign key that
// references a row the write deletes, is left as the database reports it.
func (w Written) nameConstraint(err *quarryerr.ConstraintError, v backend.Violation) {
	for _, row := range w.Rows {
		columns := w.violated(v, row.Table)
		if len(columns) > 0 {
			err.Columns = slices.Clone(columns)
			err.Members = w.Members(row.Table, columns)
			return
		}
	}
}

// violated are the columns of the constraint of table that v violates, nil for
// a constraint of another table. PostgreSQL names the partition a row of a
// partitioned table is in, which no read of the catalog found, so a table it
// names is another only when one did.
func (w Written) violated(v backend.Violation, table string) []string {
	if v.Constraint == "" {
		if !on(v, table) {
			return nil
		}
		return v.Columns
	}
	_, read := w.Constraints.Columns[v.Table]
	if read && v.Table != table {
		return nil
	}
	columns := w.Constraints.Columns[table][v.Constraint]
	return columns
}

// on reports whether v, a violation reported by its columns, may be one of
// table: SQLite, which reports a unique constraint so, names tables whatever
// their ASCII case.
func on(v backend.Violation, table string) bool {
	ours := v.Table == "" || strings.EqualFold(v.Table, table)
	return ours
}
