package sqlexec

import (
	"context"
	"errors"
	"time"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/observe"
)

// Savepoint is how a transport takes a savepoint in a transaction already
// open (UnderSavepoint).
type Savepoint struct {
	// Name names the savepoint.
	Name string
	// Exec runs statement in the transaction, under ctx.
	Exec func(ctx context.Context, statement string) error
	// Classify marks a failed SAVEPOINT or RELEASE SAVEPOINT as the
	// transport marks a failed statement (quarry.ErrSerialization for a
	// transaction the database aborted); nil leaves the failure as it is.
	Classify func(error) error
	// State, set by a transport whose tx takes the savepoint with the first
	// statements sent in it, and may release it with the last, is what of that
	// it has done. Nil takes the savepoint by a statement of its own.
	State *SavepointState
	// Failed reports a stage's failure as the transport reports every
	// statement's (backend.StatementFailed), nil for a nil err.
	Failed func(table string, stage observe.StageName, relation string, err error) error
}

// SavepointState is what a transport has read of a savepoint that travels with
// the statements sent under it.
type SavepointState struct {
	// Taken is set once the database has answered the SAVEPOINT.
	Taken bool
	// Released is set once it has answered the release sent behind the last
	// statements, what they returned read without a failure.
	Released bool
	// Wrote is set once a statement under the savepoint has written a row.
	Wrote bool
}

// UnderSavepoint runs apply in tx, a transaction already open, after a
// savepoint, released once apply succeeds and rolled back to otherwise, so
// the transaction keeps nothing apply wrote when it fails and stays usable
// (Conn.Transact). A panic before the release has run, apply's or the
// observer's as any of the savepoint's stages starts or ends, rolls back to
// the savepoint as it unwinds; once the release has run, the transaction
// holds what apply wrote. The SAVEPOINT runs under ctx, and the release
// and the rollback to the savepoint settle (Settle) within settle, each
// statement its own. Each is a stage of op, its failure named so. A failure
// that ended the whole transaction (quarry.ErrTransactionRolledBack) took
// the savepoint with it, and nothing is left to undo.
//
// A release sent with the last statements (Savepoint.State) has run by the time
// what they returned is read. A failure or a panic from then on finds no
// savepoint to roll back to, and the database, refusing the attempt, aborts the
// transaction: it keeps nothing, and is no longer usable. A write that wrote no
// row has nothing to undo and leaves it usable.
func UnderSavepoint(ctx context.Context, op backend.Request, settle time.Duration, sp Savepoint, tx Conn, apply func(Conn, backend.Request) error) error {
	state, settled := sp.State, false
	if state == nil {
		state = &SavepointState{}
	}
	undo := func(ctx context.Context) error {
		settled = true
		err := sp.settle(ctx, settle, "ROLLBACK TO SAVEPOINT "+sp.Name)
		if err != nil {
			return err
		}
		err = sp.settle(ctx, settle, "RELEASE SAVEPOINT "+sp.Name)
		return err
	}
	// undoSavepoint is the rollback to savepoint stage: together the
	// rollback to the savepoint and its release.
	undoSavepoint := func() error {
		err := op.Settle(ctx, observe.StageRollbackToSavepoint, undo, undo)
		failed := sp.Failed(op.Table, observe.StageRollbackToSavepoint, "", err)
		return failed
	}
	defer func() {
		if state.Taken && !state.Released && !settled {
			// The panic goes on to the caller; the undo's error has nowhere
			// to go.
			_ = undoSavepoint()
		}
	}()
	if sp.State == nil {
		err := sp.Take(ctx, op, state)
		if err != nil {
			return err
		}
	}
	err := apply(tx, op)
	if errors.Is(err, backend.ErrTransactionRolledBack) {
		settled = true
		return err
	}
	nothingToUndo := !state.Taken || (state.Released && !state.Wrote)
	if err != nil && nothingToUndo {
		return err
	}
	if err != nil {
		err = backend.Undone(err, undoSavepoint())
		return err
	}
	if !state.Taken || state.Released {
		return nil
	}
	release := func(ctx context.Context) error {
		settled = true
		releaseErr := sp.settle(ctx, settle, "RELEASE SAVEPOINT "+sp.Name)
		classified := sp.classified(releaseErr)
		return classified
	}
	err = op.Settle(ctx, observe.StageReleaseSavepoint, release, undo)
	if errors.Is(err, backend.ErrTransactionRolledBack) {
		failed := sp.Failed(op.Table, observe.StageReleaseSavepoint, "", err)
		return failed
	}
	if err != nil {
		err = errors.Join(sp.Failed(op.Table, observe.StageReleaseSavepoint, "", err), undoSavepoint())
		return err
	}
	return nil
}

// Take takes the savepoint by a statement of its own, a stage of op, and says so
// in state.
func (sp Savepoint) Take(ctx context.Context, op backend.Request, state *SavepointState) error {
	err := op.Run(ctx, observe.StageSavepoint, func(ctx context.Context) error {
		execErr := sp.Exec(ctx, "SAVEPOINT "+sp.Name)
		state.Taken = execErr == nil
		classified := sp.classified(execErr)
		return classified
	})
	failed := sp.Failed(op.Table, observe.StageSavepoint, "", err)
	return failed
}

// settle runs statement, one that settles the savepoint, under a settle
// context of its own (Settle).
func (sp Savepoint) settle(ctx context.Context, timeout time.Duration, statement string) error {
	err := Settle(ctx, timeout, func(ctx context.Context) error {
		execErr := sp.Exec(ctx, statement)
		return execErr
	})
	return err
}

// classified is err as Classify marks it.
func (sp Savepoint) classified(err error) error {
	if err == nil || sp.Classify == nil {
		return err
	}
	classified := sp.Classify(err)
	return classified
}
