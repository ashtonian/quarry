package backend

import (
	"errors"

	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// The errors the executor and the transports raise. The root package
// aliases each and documents it for applications
// (quarry.ErrCommitUnknown…), so a transport raises them without importing
// the root package; the error types they raise are quarryerr's
// (quarryerr.StatementError, quarryerr.UnsupportedError).

// ErrCommitUnknown is a COMMIT whose outcome the provider cannot know
// (quarry.ErrCommitUnknown).
var ErrCommitUnknown = errors.New("commit outcome unknown")

// ErrTransactionRolledBack is a transaction the database rolled back whole
// at a statement's failure, and ended (quarry.ErrTransactionRolledBack).
var ErrTransactionRolledBack = errors.New("the database rolled the transaction back")

// ErrSerialization is a transaction the database aborted to keep
// concurrent transactions serializable, or to break a deadlock
// (quarry.ErrSerialization).
var ErrSerialization = errors.New("transaction aborted to keep transactions serializable")

// Refusal is an application's judgment of a write's rows (quarry.Judge)
// carried out of the write's transaction: Err as the application returned
// it, whatever it wraps, so no transport reads a failure of its own in it
// and runs the write again. The engine returns Err alone.
type Refusal struct {
	Err error
}

func (e *Refusal) Error() string {
	msg := e.Err.Error()
	return msg
}

func (e *Refusal) Unwrap() error { return e.Err }

// Refused reports whether err is, or was joined to, a Refusal.
func Refused(err error) bool {
	_, refused := errors.AsType[*Refusal](err)
	return refused
}

// Undone is err, the failure a transaction or a savepoint was rolled back
// for, with the rollback's own failure joined: err itself when it has none.
func Undone(err, rollback error) error {
	if rollback == nil {
		return err
	}
	joined := errors.Join(err, rollback)
	return joined
}

// ErrSnapshotIsolation is a one-snapshot list in a transaction that takes
// a snapshot per statement (quarry.ErrSnapshotIsolation).
var ErrSnapshotIsolation = errors.New("the transaction takes a snapshot per statement, not one for the list")

// StatementFailed is err as the failure of the stage name, of relation for
// an include or an expansion (empty for any other), one of table's resource
// ("" for a transaction's own): a *quarryerr.StatementError whose Statement is
// the name the stage's observer sees (observe.StatementName), or nil when
// err is nil. Every transport and the engine report a statement's
// failure so.
func StatementFailed(table string, name observe.StageName, relation string, err error) error {
	if err == nil {
		return nil
	}
	failed := &quarryerr.StatementError{Table: table, Statement: observe.StatementName(name, relation), Err: err}
	return failed
}
