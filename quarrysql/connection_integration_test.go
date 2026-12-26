//go:build integration

package quarrysql

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// An update takes its connection under the caller's context: a
// request that ends while every connection is busy fails then, instead of
// waiting for one to come free.
func TestUpdate_WaitsForItsConnectionUnderTheCallersContext(t *testing.T) {
	items, db := taggedItems(t) // one connection
	require.NoError(t, items.Table().Provider().Check(t.Context()), "checked, so the update's own begin is what waits")
	held, err := db.Conn(t.Context())
	require.NoError(t, err)
	p := rename(t, items, "x")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() {
		_, err := items.Update(ctx, p, quarry.ByID("a"), quarry.Scope{})
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(time.Minute):
		// Freeing the connection lets an update that ignored its context
		// return, so the failure says so rather than hanging the test.
		require.NoError(t, held.Close())
		t.Fatalf("the update waited for a connection past its context: %v", <-done)
	}
	require.ErrorIs(t, err, context.Canceled)
	failed, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "begin", failed.Statement)
	require.NoError(t, held.Close())
	assert.Equal(t, "one", storedName(t, items))
}

// A transaction the provider begins takes its connection under the
// caller's context too, and once begun is bound to it no further.
func TestBegin_WaitsForItsConnectionUnderTheCallersContext(t *testing.T) {
	items, db := taggedItems(t) // one connection
	held, err := db.Conn(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() {
		_, err := items.Table().Provider().Begin(ctx)
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(time.Minute):
		require.NoError(t, held.Close())
		t.Fatalf("the transaction waited for a connection past its context: %v", <-done)
	}
	require.ErrorIs(t, err, context.Canceled)
	failed, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "begin", failed.Statement)
	require.NoError(t, held.Close())

	ctx, cancel = context.WithCancel(t.Context())
	tx, err := items.Table().Provider().Begin(ctx)
	require.NoError(t, err)
	cancel()
	scoped, err := items.In(tx)
	require.NoError(t, err)
	_, err = scoped.Update(t.Context(), rename(t, scoped, "renamed"), quarry.ByID("a"), quarry.Scope{})
	require.NoError(t, err, "the transaction outlives the context it began under")
	require.NoError(t, tx.Commit(t.Context()))
	assert.Equal(t, "renamed", storedName(t, items))
}

// A statement that ends the whole transaction — a trigger's
// RAISE(ROLLBACK) — fails the update with its own error and nothing more:
// the transaction it ended keeps nothing and has nothing left to roll
// back, and the connection goes back to the pool outside any transaction.
// It is not discarded, so the in-memory database on it keeps its tables.
func TestUpdate_AStatementThatEndsTheTransactionLeavesTheConnectionUsable(t *testing.T) {
	items, db := taggedItems(t) // one connection, an in-memory database
	_, err := db.ExecContext(t.Context(), `CREATE TRIGGER tagged_refused BEFORE UPDATE OF name ON tagged
		WHEN NEW.name = 'refused' BEGIN SELECT RAISE(ROLLBACK, 'the name is refused'); END`)
	require.NoError(t, err)

	t.Run("in a transaction of the update's own", func(t *testing.T) {
		_, err := items.Update(t.Context(), rename(t, items, "refused"), quarry.ByID("a"), quarry.Scope{})
		require.ErrorContains(t, err, "quarry: tagged: owner: constraint failed: the name is refused")
		assert.NotContains(t, err.Error(), "no transaction is active")
		_, err = items.Update(t.Context(), rename(t, items, "kept"), quarry.ByID("a"), quarry.Scope{})
		require.NoError(t, err)
		assert.Equal(t, "kept", storedName(t, items))
	})

	t.Run("in a transaction the provider began", func(t *testing.T) {
		tx, err := items.Table().Provider().Begin(t.Context())
		require.NoError(t, err)
		scoped, err := items.In(tx)
		require.NoError(t, err)
		_, err = scoped.Update(t.Context(), rename(t, scoped, "refused"), quarry.ByID("a"), quarry.Scope{})
		require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
		require.EqualError(t, err, "the database rolled the transaction back: quarry: tagged: owner: constraint failed: the name is refused (1811)")
		require.EqualError(t, tx.Commit(t.Context()), "quarry: sqlite: commit: "+err.Error())
		require.NoError(t, tx.Rollback(t.Context()), "nothing is left to roll back")
		_, err = items.Update(t.Context(), rename(t, items, "after"), quarry.ByID("a"), quarry.Scope{})
		require.NoError(t, err)
		assert.Equal(t, "after", storedName(t, items))
	})
}

// SQLite ends the whole transaction of a write it interrupts, as the driver
// has it do once the write's context is done: a request's deadline takes
// the application's transaction with it, and no later write is kept on its
// own.
func TestTransact_AnInterruptedWriteEndsTheTransaction(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The trigger cancels the write's context and then never ends, so the
	// interrupt always finds the write running.
	err := sqlite.RegisterFunction("interrupted_write_started", &sqlite.FunctionImpl{
		NArgs: 0,
		Scalar: func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			cancel()
			return int64(1), nil
		},
	})
	require.NoError(t, err)
	items, db := taggedItems(t)
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER tagged_endless BEFORE UPDATE OF name ON tagged WHEN NEW.name = 'endless'
		BEGIN SELECT count(*) FROM (WITH RECURSIVE n(i) AS (SELECT interrupted_write_started() UNION ALL SELECT i + 1 FROM n) SELECT i FROM n); END`)
	require.NoError(t, err)

	err = items.Table().Provider().Transact(t.Context(), func(txCtx context.Context, tx *quarry.Tx) error {
		scoped, err := items.In(tx)
		require.NoError(t, err)
		_, err = scoped.Update(txCtx, rename(t, scoped, "first"), quarry.ByID("a"), quarry.Scope{})
		require.NoError(t, err)
		_, err = scoped.Update(ctx, rename(t, scoped, "endless"), quarry.ByID("a"), quarry.Scope{})
		require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
		require.ErrorIs(t, err, context.Canceled)
		_, err = scoped.Update(txCtx, rename(t, scoped, "later"), quarry.ByID("a"), quarry.Scope{})
		require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
		return nil
	})
	require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
	require.ErrorIs(t, err, context.Canceled, "the interrupt is the cause")
	assert.Equal(t, "one", storedName(t, items))
}
