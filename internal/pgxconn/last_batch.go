package pgxconn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
)

// queryCanceled is the SQLSTATE of a statement a cancel request ended.
const queryCanceled = "57014"

// cancelAgain is how long a write's last batch waits for its answer after a
// cancel request before it sends another: the server drops one that reaches it
// between two statements.
const cancelAgain = 500 * time.Millisecond

// SendLast sends steps with the transaction's COMMIT behind them in one batch
// (sqlexec.LastSender). The server runs the COMMIT only once every step has
// succeeded, and skips it otherwise, which leaves the transaction to roll back.
//
// The COMMIT is on its way before a row is read, so the batch outlives ctx:
// when ctx ends, the database is asked to cancel the statement it is running
// (lastBatch), and its answer says whether the write was kept.
func (t *writeTx) SendLast(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	ended := ctx.Err()
	if len(steps) == 0 || ended != nil {
		// pgx sends nothing under a context already done, and says so.
		err := t.Send(ctx, op, steps...)
		return err
	}
	commit := []sqlexec.Step{{Name: observe.StageCommit, SQL: "COMMIT", Violation: t.violated}}
	steps = slices.Concat(t.led(steps), commit)
	conn := t.conn.Conn()
	last, settling := newLastBatch(ctx, conn.PgConn(), t.settle)
	// Deferred so that a panic in a step's read or the observer leaves nothing
	// that cancels the connection's next statement.
	defer func() {
		asked := last.end()
		if asked {
			// A cancel request still on its way would end the connection's
			// next statement, whoever sent it.
			_ = sqlexec.Settle(ctx, t.settle, conn.Close)
		}
	}()
	err := t.send(settling, op, steps, last)
	if err == nil {
		t.committed = true
		return nil
	}
	if t.commitUnread(err) {
		err = fmt.Errorf("%w: %w", backend.ErrCommitUnknown, err)
	}
	return err
}

// commitUnread reports whether err, the failure of a last batch, leaves it
// unknown whether the batch's COMMIT took: the connection was lost, or the
// settle timeout ran out, before the COMMIT's answer, or a row the write
// returned could not be read and the COMMIT behind it ran. It is known when the
// batch was never sent, when the database refused one of its statements with an
// ERROR, and while the connection is still in the transaction. A FATAL leaves it
// unknown: a pooler sends its own when it loses the server, which may have
// committed. A COMMIT's own failure says what it left (commitOutcome).
func (t *writeTx) commitUnread(err error) bool {
	_, unsent := errors.AsType[pgx.ErrPreprocessingBatch](err)
	pgErr, answered := errors.AsType[*pgconn.PgError](err)
	refused := answered && pgErr.SeverityUnlocalized == "ERROR"
	if unsent || refused || errors.Is(err, backend.ErrCommitUnknown) || pgconn.SafeToRetry(err) {
		return false
	}
	conn := t.conn.Conn()
	if conn.IsClosed() {
		return true
	}
	status := conn.PgConn().TxStatus()
	ended := status == 'I'
	return ended
}

// kept is err, a failure after the transaction committed: as it is when the
// transaction wrote no row, such as the refusal of a write whose target was not
// there, and otherwise quarry.ErrCommitUnknown, so that an error without it
// still means nothing was kept.
func (t *writeTx) kept(err error) error {
	if err == nil || t.written == 0 {
		return err
	}
	err = fmt.Errorf("%w: the write was applied and its result could not be told: %w", backend.ErrCommitUnknown, err)
	return err
}

// lastBatch is a write's last batch while it runs. ctx's end does not end it:
// the connection closed under a COMMIT would leave its outcome unknown whatever
// the database did. While a statement runs, ctx's end has the database cancel
// it instead. From then, or from the moment only the COMMIT is left to answer,
// the batch has the settle timeout to finish.
type lastBatch struct {
	settling *settleContext
	// answered ends the cancelling: only the COMMIT is left to answer, or the
	// batch has ended.
	answered context.CancelFunc
	// interrupted is ctx's error once the database was asked to cancel.
	interrupted atomic.Pointer[error]
	// stop keeps ctx's end from cancelling the batch, false when it has begun
	// to, and finished is closed once it is done. Both are nil for a ctx that
	// never ends.
	stop     func() bool
	finished chan struct{}
}

// newLastBatch is the last batch of a write under ctx, and the context to send
// it under.
func newLastBatch(ctx context.Context, conn *pgconn.PgConn, settle time.Duration) (*lastBatch, context.Context) {
	kept := context.WithoutCancel(ctx)
	settling := &settleContext{Context: kept, settle: settle, expired: make(chan struct{})}
	last := &lastBatch{settling: settling}
	ends := ctx.Done()
	if ends == nil {
		last.answered = func() {}
		return last, settling
	}
	running, answered := context.WithCancel(kept)
	finished := make(chan struct{})
	last.answered, last.finished = answered, finished
	last.stop = context.AfterFunc(ctx, func() {
		defer close(finished)
		over := running.Err()
		if over != nil {
			return
		}
		err := ctx.Err()
		last.interrupted.Store(&err)
		settling.start()
		for running.Err() == nil {
			// One the server never gets is asked again, until the settle
			// timeout ends the batch.
			_ = conn.CancelRequest(running)
			select {
			case <-running.Done():
			case <-time.After(cancelAgain):
			}
		}
	})
	return last, settling
}

// commitLeft is called once every statement ahead of the COMMIT has been
// answered.
func (l *lastBatch) commitLeft() {
	l.answered()
	l.settling.start()
}

// failing is called once a step has failed or panicked in Go: what is left of
// the batch is only read off the connection.
func (l *lastBatch) failing() {
	l.settling.start()
}

// cause is err, a statement's failure, with the error of the context whose end
// led to it: the database canceled the statement, or had not answered within
// the settle timeout.
func (l *lastBatch) cause(err error) error {
	interrupted := l.interrupted.Load()
	if interrupted == nil {
		return err
	}
	pgErr, answered := errors.AsType[*pgconn.PgError](err)
	canceled := answered && pgErr.Code == queryCanceled
	expired := !answered && l.settling.Err() != nil
	if !canceled && !expired {
		return err
	}
	err = fmt.Errorf("%w: %w", *interrupted, err)
	return err
}

// end releases what the batch held once it has ended, and reports whether the
// database was asked to cancel it.
func (l *lastBatch) end() bool {
	l.answered()
	l.settling.stop()
	if l.stop == nil || l.stop() {
		return false
	}
	<-l.finished
	asked := l.interrupted.Load() != nil
	return asked
}

// settleContext is a context whose deadline is a settle timeout after start is
// first called, and which has none until then.
type settleContext struct {
	context.Context
	settle  time.Duration
	once    sync.Once
	timer   *time.Timer
	expired chan struct{}
}

func (c *settleContext) start() {
	c.once.Do(func() {
		c.timer = time.AfterFunc(c.settle, func() { close(c.expired) })
	})
}

// stop ends the wait for the deadline, which then never comes.
func (c *settleContext) stop() {
	c.once.Do(func() {})
	if c.timer != nil {
		c.timer.Stop()
	}
}

func (c *settleContext) Done() <-chan struct{} { return c.expired }

func (c *settleContext) Err() error {
	select {
	case <-c.expired:
		return context.DeadlineExceeded
	default:
		return nil
	}
}
