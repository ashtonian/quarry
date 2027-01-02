package pgxconn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
)

// savepointed is the connection of an open transaction: *pgxpool.Conn, or the
// pgx.Tx it was given as.
type savepointed interface {
	execer
	Conn() *pgx.Conn
}

// batchSender sends steps in an open transaction through r.
type batchSender func(ctx context.Context, op backend.Request, steps []sqlexec.Step, r *batchRead) error

// savepointGone is the SQLSTATE of a rollback to a savepoint the transaction
// does not hold.
const savepointGone = "3B001"

// errReleased is the rollback to a savepoint the database had released behind the
// write's last statement, refused once what that statement returned failed in Go.
var errReleased = errors.New("the write's savepoint was released before it failed, so the transaction is aborted and can only be rolled back")

// savepoint is an open transaction while a write runs in it under a savepoint
// (underSavepoint): the SAVEPOINT leads the write's first batch and its release
// ends the last, so that neither takes a round trip.
type savepoint struct {
	// Conn is the transaction.
	sqlexec.Conn
	db    savepointed
	sp    sqlexec.Savepoint
	batch batchSender
}

// underSavepoint runs apply in tx, whose connection is db and which sends a
// batch through batch, under the savepoint name (sqlexec.UnderSavepoint).
func underSavepoint(ctx context.Context, op backend.Request, settle time.Duration, name string, db savepointed, tx sqlexec.Conn, batch batchSender, apply func(sqlexec.Conn, backend.Request) error) error {
	exec := func(ctx context.Context, statement string) error {
		_, err := db.Exec(ctx, statement)
		pgErr, answered := errors.AsType[*pgconn.PgError](err)
		if answered && pgErr.Code == savepointGone {
			err = fmt.Errorf("%w: %w", errReleased, err)
		}
		return err
	}
	sp := sqlexec.Savepoint{Name: name, Exec: exec, State: &sqlexec.SavepointState{}, Classify: classify, Failed: backend.StatementFailed}
	inside := &savepoint{Conn: tx, db: db, sp: sp, batch: batch}
	err := sqlexec.UnderSavepoint(ctx, op, settle, sp, inside, apply)
	return err
}

func (s *savepoint) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	err := s.send(ctx, op, steps, &batchRead{})
	return err
}

// SendLast sends steps with the savepoint's release behind them
// (sqlexec.LastSender). The database runs it only once every step has succeeded:
// a step it refuses leaves the savepoint to roll back to.
func (s *savepoint) SendLast(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	if len(steps) == 0 {
		return nil
	}
	release := sqlexec.Step{Name: observe.StageReleaseSavepoint, SQL: "RELEASE SAVEPOINT " + s.sp.Name, Changed: func(int64) { s.sp.State.Released = true }}
	err := s.send(ctx, op, append(slices.Clip(steps), release), &batchRead{settles: true})
	return err
}

// send sends steps with the SAVEPOINT ahead of them when they are the first. The
// SAVEPOINT goes alone ahead of a statement the connection has not prepared:
// pgx prepares a batch's statements before it sends any, and one the database
// refuses there aborts the transaction, which only a savepoint already taken
// brings back.
func (s *savepoint) send(ctx context.Context, op backend.Request, steps []sqlexec.Step, r *batchRead) error {
	state, conn := s.sp.State, s.db.Conn()
	led := steps
	switch {
	case state.Taken:
	case preparedOn(conn, steps):
		take := []sqlexec.Step{{Name: observe.StageSavepoint, SQL: "SAVEPOINT " + s.sp.Name, Changed: func(int64) { state.Taken = true }}}
		led = slices.Concat(take, steps)
	default:
		err := s.sp.Take(ctx, op, state)
		if err != nil {
			return err
		}
	}
	err := s.batch(ctx, op, led, r)
	state.Wrote = state.Wrote || r.written > 0
	if err != nil {
		forgetPrepared(conn, steps)
		return err
	}
	rememberPrepared(conn, steps)
	return nil
}

// Transact runs a write within the write, under a savepoint of its own and of
// another name, so that what is rolled back to is never the outer write's.
func (s *savepoint) Transact(ctx context.Context, op backend.Request, settle time.Duration, _ func(backend.Violation) error, apply func(sqlexec.Conn, backend.Request) error) error {
	if !s.sp.State.Taken {
		err := s.sp.Take(ctx, op, s.sp.State)
		if err != nil {
			return err
		}
	}
	err := underSavepoint(ctx, op, settle, s.sp.Name+"_within", s.db, s.Conn, s.batch, apply)
	return err
}

// Snapshot runs read in the transaction, its first batch led by the SAVEPOINT as
// any other of the write's.
func (s *savepoint) Snapshot(ctx context.Context, op backend.Request, _ time.Duration, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) error {
	err := readSnapshot(ctx, s, op, read)
	return err
}

// preparedKey keys a connection's prepared statements in its custom data.
const preparedKey = "github.com/ashtonian/quarry/internal/pgxconn.prepared"

// preparedOn reports whether pgx sends steps on conn without asking the database
// of one first: in a mode that prepares nothing, or where conn has run each
// (rememberPrepared).
func preparedOn(conn *pgx.Conn, steps []sqlexec.Step) bool {
	mode := conn.Config().DefaultQueryExecMode
	switch mode {
	case pgx.QueryExecModeExec, pgx.QueryExecModeSimpleProtocol:
		return true
	case pgx.QueryExecModeDescribeExec:
		return false
	}
	known, _ := conn.PgConn().CustomData()[preparedKey].(map[string]struct{})
	for _, step := range steps {
		_, held := known[step.SQL]
		if !held {
			return false
		}
	}
	return true
}

// forgetPrepared drops the statements of steps, a batch that failed: pgx drops
// one the schema has changed under, and prepares it again.
func forgetPrepared(conn *pgx.Conn, steps []sqlexec.Step) {
	known, _ := conn.PgConn().CustomData()[preparedKey].(map[string]struct{})
	for _, step := range steps {
		delete(known, step.SQL)
	}
}

// rememberPrepared keeps the statements of steps as ones conn has prepared, no
// more of them than its cache holds: past that it forgets them all, and each
// write's savepoint goes alone once more.
func rememberPrepared(conn *pgx.Conn, steps []sqlexec.Step) {
	config := conn.Config()
	held := config.StatementCacheCapacity
	if config.DefaultQueryExecMode == pgx.QueryExecModeCacheDescribe {
		held = config.DescriptionCacheCapacity
	}
	data := conn.PgConn().CustomData()
	known, _ := data[preparedKey].(map[string]struct{})
	if known == nil || len(known)+len(steps) > held {
		known = map[string]struct{}{}
		data[preparedKey] = known
	}
	if len(steps) > held {
		return
	}
	for _, step := range steps {
		known[step.SQL] = struct{}{}
	}
}
