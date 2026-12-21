//go:build integration

package corpus

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryplan"
)

// An application that runs a write's plan itself (quarryplan.Update,
// quarryplan.Replace, quarryplan.Delete) runs its first statement, Current
// or Lock, then the rest for the keys of the rows that statement locked
// (UpdatePlan.Owner). These run plans so, on the database a SQL provider
// runs on, through the row contract (RowScanner, KeyScanner).

// lockTargets runs plan's first statement in tx: Current's rows, scanned
// through r's RowScanner, and the keys of the rows the statement locked,
// Current's or Lock's (KeyScanner). A plan with neither locks nothing.
func lockTargets[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], plan *quarryplan.UpdatePlan) ([]T, []quarry.Key, error) {
	if plan.Current != nil {
		current, err := queryRows(ctx, tx, r, *plan.Current)
		if err != nil {
			return nil, nil, err
		}
		locked, err := rowKeys(r, current)
		return current, locked, err
	}
	if plan.Lock != nil {
		locked, err := queryKeys(ctx, tx, r, *plan.Lock)
		return nil, locked, err
	}
	return nil, nil, nil
}

// queryRows runs stmt in tx and scans its rows, of the resource's
// Columns, through r's RowScanner.
func queryRows[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], stmt quarryplan.Statement) ([]T, error) {
	scanner, err := quarryplan.NewRowScanner(r)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		var item T
		item, err = scanner.Scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	err = rows.Err()
	if err != nil {
		return nil, err
	}
	return out, nil
}

// queryKeys runs stmt, a plan's Lock, in tx and scans its rows, the key
// columns alone, through r's KeyScanner.
func queryKeys[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], stmt quarryplan.Statement) ([]quarry.Key, error) {
	scanner, err := quarryplan.NewKeyScanner(r)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []quarry.Key
	for rows.Next() {
		var key quarry.Key
		key, err = scanner.Scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// planOwnerRows runs plan, an update's, on db in one transaction it
// commits: the first statement, then Owner for the rows it locked. It
// returns Owner's rows, none when the first statement locked none.
func planOwnerRows[T any](t testing.TB, db *sql.DB, r *quarry.Resource[T], plan *quarryplan.UpdatePlan) []T {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, locked, err := lockTargets(ctx, tx, r, plan)
	require.NoError(t, errors.Join(err, rollbackOn(err, tx)))
	owner, err := plan.Owner(locked)
	require.NoError(t, errors.Join(err, rollbackOn(err, tx)))
	var rows []T
	if owner != nil {
		rows, err = queryRows(ctx, tx, r, *owner)
		require.NoError(t, errors.Join(err, rollbackOn(err, tx)), owner.SQL)
	}
	require.NoError(t, tx.Commit())
	return rows
}

// rollbackOn rolls tx back when err is set, returning what the rollback
// returned; nothing otherwise.
func rollbackOn(err error, tx *sql.Tx) error {
	if err == nil {
		return nil
	}
	rollbackErr := tx.Rollback()
	return rollbackErr
}

// unlockedOwner is Owner of plan, a plan with no first statement (one
// key's unguarded update): the statement as quarryplan.Update compiled it.
func unlockedOwner(t testing.TB, plan *quarryplan.UpdatePlan) quarryplan.Statement {
	t.Helper()
	require.Nil(t, plan.Current, "a plan with no first statement")
	require.Nil(t, plan.Lock, "a plan with no first statement")
	owner, err := plan.Owner(nil)
	require.NoError(t, err)
	require.NotNil(t, owner)
	return *owner
}
