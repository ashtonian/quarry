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

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// Error is v, a violation by w, a write of r's table, as the error
// the write returns. A unique violation names the declared unique
// constraint (Unique) or the key it violates, each found by the database's
// name for it or, where the database reports columns and no name, by its
// columns. A NOT NULL violation names the member whose column it is
// (Written.Nullable), unless the database names another table than r's, as
// PostgreSQL and SQLite do for a row a trigger writes; CockroachDB names
// no table, so there the column's name alone decides. A value its column
// cannot hold is told by what w wrote (blameRange). A violation of
// anything else names what the database reports.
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
		return err
	case quarryerr.ConstraintRange:
		blameRange(err, w.Rows)
		return err
	case quarryerr.ConstraintUnique:
	default:
		return err
	}
	for _, u := range r.Unique {
		named := v.Constraint != "" && v.Constraint == u.Name
		covered := v.Constraint == "" && backend.SameColumns(v.Columns, u.Columns)
		if named || covered {
			err.Constraint, err.Columns = u.Name, slices.Clone(u.Columns)
			return err
		}
	}
	keyed := v.Constraint != "" && v.Constraint == w.KeyConstraint
	keyCovered := v.Constraint == "" && backend.SameColumns(v.Columns, r.Key)
	if keyed || keyCovered {
		err.Key, err.Constraint, err.Columns = true, "", slices.Clone(r.Key)
	}
	return err
}
