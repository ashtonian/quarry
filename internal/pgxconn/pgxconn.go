// Package pgxconn is the transport quarry's pgx providers share (quarrypgx,
// quarrycrdb): a pgx pool or transaction as the connection the SQL executor
// sends its statements on (internal/sqlexec). The statements of one step go
// in one pgx batch, one round trip; a write runs in a transaction of its
// own, or under a savepoint of the caller's; a one-snapshot list reads in a
// read-only transaction whose BEGIN and COMMIT ride its own batches; and
// every failure is reported as the stage it is (backend.StatementFailed),
// marked with the quarry sentinel its SQLSTATE means (classify,
// commitOutcome), a constraint violation as the resource's
// (violation). Every statement, the wait for a pool's connection
// included (observe.StageAcquire), is a stage of the request it serves,
// reported to the provider's observer (backend.Request). The two databases
// speak one wire protocol and answer these statements alike, so the
// providers differ only in their dialect, their settings, whether they run
// a transaction of their own again (Config.Retry), which answers leave a
// COMMIT's outcome unknown (Config.CommitUnknown) and CockroachDB's
// follower reads.
package pgxconn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/rowtype"
)

// SQLSTATE codes the transport reads.
const (
	serializationFailure       = "40001"
	deadlockDetected           = "40P01"
	statementCompletionUnknown = "40003"
	uniqueViolation            = "23505"
	foreignKeyViolation        = "23503"
	restrictViolation          = "23001"
	checkViolation             = "23514"
	notNullViolation           = "23502"
	stringTooLong              = "22001"
	numberOutOfRange           = "22003"
	bitLengthMismatch          = "22026"
	programLimitExceeded       = "54000"
)

// Config is how a provider runs its database (NewDB).
type Config struct {
	// Provider is the provider's name (quarry.Provider.Name), which a
	// capability the database refuses names (quarryerr.UnsupportedError).
	Provider string
	// Savepoint names the savepoint a write takes in a transaction Begin
	// began.
	Savepoint string
	// Retry runs each transaction of the database's own, a write's
	// (Transact) or a one-snapshot read's (Snapshot); nil runs each once.
	Retry Retry
	// Columns is the statement ReadCatalog reads columns and enums with:
	// PostgreSQLColumns or CockroachDBColumns.
	Columns string
	// Constraints is the statement ReadCatalog reads constraints with:
	// PostgreSQLConstraints or CockroachDBConstraints.
	Constraints string
	// SkipConstraints reads the catalog's columns and enums alone, which
	// the check still judges and the dialect types parameters by, and no
	// constraint, so the check judges none (Settings.SkipConstraints).
	SkipConstraints bool
	// CommitUnknown are the SQLSTATEs, besides 40003 (statement completion
	// unknown), with which the database answers a COMMIT whose outcome it
	// does not know, so a COMMIT that fails with one is
	// quarry.ErrCommitUnknown (commitOutcome). Which they are is the
	// database's fact: CockroachDB answers a COMMIT its statement_timeout or
	// transaction_timeout cut short with 57014 whatever the commit did,
	// where PostgreSQL's 57014 at COMMIT is a cancel during the deferred
	// triggers, which rolled the transaction back.
	CommitUnknown []string
}

// Retry runs attempt, a transaction from its acquire to its end, until
// attempt succeeds, fails in a way it says another run cannot mend, or the
// policy decides to stop, and returns the last attempt's error, or one that
// says why it stopped. It calls attempt with op first and, for each retry,
// with a copy of op whose Attempt counts it, so each attempt's stages
// report which they are and the executor knows to discard what an earlier
// one kept.
type Retry func(ctx context.Context, op backend.Request, attempt Attempt) error

// Attempt runs a transaction of the database's own once, as op, and
// reports its failure and whether running the whole transaction again is
// sound: whether the failure kept nothing and another run may pass. Which
// failures those are is the transport's to say, as it knows what the
// transaction does (writeAgain, snapshotAgain); how often and how soon to
// run again is the Retry's.
type Attempt func(op backend.Request) (again bool, err error)

// DB is a pgx pool as a SQL provider's database (sqlexec.DB). A request
// takes one of its connections as its acquire stage (acquire), the one
// stage the wait for a connection is in, so pool saturation has one name: a
// request outside a transaction for each batch it sends, a write or a
// one-snapshot list for each attempt of its transaction, Begin for the
// transaction it begins.
type DB struct {
	pool *pgxpool.Pool
	cfg  Config
}

// NewDB is pool as a SQL provider's database, run as cfg says.
func NewDB(pool *pgxpool.Pool, cfg Config) DB {
	db := DB{pool: pool, cfg: cfg}
	return db
}

// acquire takes one of the pool's connections under ctx as op's acquire
// stage, its failure named so; the caller releases it. One the observer's
// panic keeps from the caller goes back as the panic unwinds.
func (d DB) acquire(ctx context.Context, op backend.Request) (*pgxpool.Conn, error) {
	if !op.Observed() {
		conn, err := d.pool.Acquire(ctx)
		err = backend.StatementFailed(op.Table, observe.StageAcquire, "", err)
		return conn, err
	}
	var conn *pgxpool.Conn
	handed := false
	defer func() {
		if conn != nil && !handed {
			conn.Release()
		}
	}()
	err := op.Run(ctx, observe.StageAcquire, func(ctx context.Context) error {
		var err error
		conn, err = d.pool.Acquire(ctx)
		return err
	})
	if err != nil {
		err = backend.StatementFailed(op.Table, observe.StageAcquire, "", err)
		return nil, err
	}
	handed = true
	return conn, nil
}

func (d DB) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	conn, err := d.acquire(ctx, op)
	if err != nil {
		return err
	}
	defer conn.Release()
	err = send(ctx, op, conn, steps, d.cfg.CommitUnknown)
	return err
}

// Hold runs read on one connection (sqlexec.Holder).
func (d DB) Hold(ctx context.Context, _ backend.Request, read func(sqlexec.Sender) error) error {
	h := &held{db: d}
	defer h.release()
	err := read(h)
	return err
}

// held sends on the connection its first Send acquired.
type held struct {
	db   DB
	conn *pgxpool.Conn
}

func (h *held) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	if h.conn == nil {
		conn, err := h.db.acquire(ctx, op)
		if err != nil {
			return err
		}
		h.conn = conn
	}
	err := send(ctx, op, h.conn, steps, h.db.cfg.CommitUnknown)
	return err
}

func (h *held) release() {
	if h.conn != nil {
		h.conn.Release()
	}
}

// attempts runs attempt as the database's retry says, or once; again says
// which of its failures may be run again.
func (d DB) attempts(ctx context.Context, op backend.Request, again func(error) bool, attempt func(backend.Request) error) error {
	if d.cfg.Retry == nil {
		err := attempt(op)
		return err
	}
	err := d.cfg.Retry(ctx, op, func(op backend.Request) (bool, error) {
		err := attempt(op)
		ok := err != nil && again(err)
		return ok, err
	})
	return err
}

// Attempts runs attempt under the retry (Config.Retry), or once without
// one (sqlexec.DB.Attempts).
func (d DB) Attempts(ctx context.Context, op backend.Request, attempt func(op backend.Request) error) error {
	run := func(op backend.Request) error {
		err := attempt(op)
		if errors.Is(err, backend.ErrSerialization) {
			return err
		}
		err = classify(err)
		return err
	}
	err := d.attempts(ctx, op, transactAgain, run)
	return err
}

// transactAgain reports whether an application's transaction whose attempt
// failed with err may run again: after a serialization failure, unless its
// COMMIT's outcome is unknown.
func transactAgain(err error) bool {
	ok := errors.Is(err, backend.ErrSerialization) && !errors.Is(err, backend.ErrCommitUnknown)
	return ok
}

// writeAgain reports whether a write's attempt that failed with err may
// run again: after a serialization failure alone, which kept nothing. A
// commit whose outcome is unknown never does, whatever it wraps, since the
// write may have been applied, nor does a write the application refused
// (backend.Refusal): the failure is the application's, not the database's.
func writeAgain(err error) bool {
	ok := errors.Is(err, backend.ErrSerialization) && !errors.Is(err, backend.ErrCommitUnknown) && !backend.Refused(err)
	return ok
}

// snapshotAgain reports whether a one-snapshot read's attempt that failed
// with err may run again: after a serialization failure at any of its
// statements, its COMMIT included, or a COMMIT whose outcome is unknown.
// Its reads hold only once its COMMIT has succeeded, and it wrote nothing
// another run could apply twice, unlike a write.
func snapshotAgain(err error) bool {
	ok := errors.Is(err, backend.ErrSerialization) || errors.Is(err, backend.ErrCommitUnknown)
	return ok
}

// Transact runs apply in a transaction of its own on a connection it takes
// (acquire), begun by the first batch apply sends and committed by the one it
// says is its last (writeTx), or once apply has returned when it names none: an
// error means nothing apply wrote is kept, but for quarry.ErrCommitUnknown
// (commitOutcome, writeTx.SendLast). Once the last statement has been answered
// the update is finished whatever ctx does since, so a reported error never
// hides an applied update; each settling statement sent alone therefore runs
// under its own settle context (sqlexec.Settle), as pgx sends nothing on a done
// context. A panic, in apply or in the observer at any stage, rolls back a
// transaction not yet sent its COMMIT on its way out, and a connection still in
// it (a rollback that failed) goes back to the pool, which discards it, so no
// transaction stays open. Behind PgBouncer in statement pooling mode it is
// refused before anything is sent (refuseStatementPooled). The retry
// (Config.Retry) runs apply again after a serialization failure alone
// (writeAgain), each attempt on a connection and in a transaction of its own,
// released before the next.
func (d DB) Transact(ctx context.Context, op backend.Request, settle time.Duration, violated func(backend.Violation) error, apply func(sqlexec.Conn, backend.Request) error) error {
	err := d.attempts(ctx, op, writeAgain, func(op backend.Request) error {
		err := d.transact(ctx, op, settle, violated, apply)
		return err
	})
	return err
}

func (d DB) transact(ctx context.Context, op backend.Request, settle time.Duration, violated func(backend.Violation) error, apply func(sqlexec.Conn, backend.Request) error) (err error) {
	conn, err := d.acquire(ctx, op)
	if err != nil {
		return err
	}
	defer conn.Release()
	err = d.refuseStatementPooled(conn, op, "a write")
	if err != nil {
		return err
	}
	settled := false
	defer func() {
		if !settled {
			err = backend.Undone(err, endOpen(ctx, op, settle, conn.Conn()))
		}
	}()
	tx := &writeTx{conn: conn, settle: settle, violated: violated, savepoint: d.cfg.Savepoint, commitUnknown: d.cfg.CommitUnknown}
	err = apply(tx, op)
	if tx.committed {
		err = tx.kept(err)
		return err
	}
	if err != nil || !tx.begun {
		return err
	}
	commit := func(ctx context.Context) error {
		settled = true
		commitOutcomeErr := commitOutcome(sqlexec.Settle(ctx, settle, tx.commit), d.cfg.CommitUnknown, violated)
		return commitOutcomeErr
	}
	undo := func(ctx context.Context) error {
		settled = true
		rollbackErr := rollBack(ctx, settle, conn)
		return rollbackErr
	}
	err = backend.StatementFailed(op.Table, observe.StageCommit, "", op.Settle(ctx, observe.StageCommit, commit, undo))
	return err
}

// writeTx is the transaction a write runs in, on a connection the write
// holds. Its BEGIN leads the first batch sent in it and its COMMIT ends the one
// the write says is its last (SendLast), so neither takes a round trip of its
// own; one that sends nothing begins nothing, and one that does not say which
// batch is its last has its COMMIT sent alone (commit).
type writeTx struct {
	conn          *pgxpool.Conn
	settle        time.Duration
	violated      func(backend.Violation) error
	savepoint     string
	commitUnknown []string
	begun         bool
	// committed is set once SendLast's COMMIT has succeeded: what is sent after
	// it runs on the connection outside any transaction.
	committed bool
	// written counts the rows the transaction's statements wrote.
	written int64
}

// Send runs steps in the transaction, or after its COMMIT, as a statement that
// asks how the database compares what the write returned does.
func (t *writeTx) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	steps = t.led(steps)
	err := t.send(ctx, op, steps, nil)
	return err
}

// led is steps with the transaction's BEGIN ahead of them when they are the
// first it sends.
func (t *writeTx) led(steps []sqlexec.Step) []sqlexec.Step {
	if t.begun {
		return steps
	}
	t.begun = true
	begin := []sqlexec.Step{{Name: observe.StageBegin, SQL: "BEGIN"}}
	led := slices.Concat(begin, steps)
	return led
}

func (t *writeTx) send(ctx context.Context, op backend.Request, steps []sqlexec.Step, last *lastBatch) error {
	err := t.sendThrough(ctx, op, steps, &batchRead{last: last, settles: last != nil})
	return err
}

// sendThrough sends steps through r and counts the rows they wrote.
func (t *writeTx) sendThrough(ctx context.Context, op backend.Request, steps []sqlexec.Step, r *batchRead) error {
	err := r.send(ctx, op, t.conn, steps, t.commitUnknown)
	t.written += r.written
	return err
}

// Transact runs apply under a savepoint, as transaction.Transact does. Its
// batches are the transaction's, whose COMMIT none of them may send.
func (t *writeTx) Transact(ctx context.Context, op backend.Request, settle time.Duration, _ func(backend.Violation) error, apply func(sqlexec.Conn, backend.Request) error) error {
	if !t.begun {
		// The savepoint is taken by a statement sent alone.
		err := t.Send(ctx, op)
		if err != nil {
			return err
		}
	}
	inside := struct{ sqlexec.Conn }{t}
	err := underSavepoint(ctx, op, settle, t.savepoint, t.conn, inside, t.sendThrough, apply)
	return err
}

func (t *writeTx) Snapshot(ctx context.Context, op backend.Request, _ time.Duration, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) error {
	err := readSnapshot(ctx, t, op, read)
	return err
}

// commit sends the COMMIT, which the server answers with ROLLBACK when the
// transaction was aborted.
func (t *writeTx) commit(ctx context.Context) error {
	tag, err := t.conn.Exec(ctx, "COMMIT")
	if err != nil {
		return err
	}
	ended := tag.String()
	if ended == "ROLLBACK" {
		return pgx.ErrTxCommitRollback
	}
	return nil
}

// beginSnapshot begins the transaction a list that asks for one snapshot
// reads in on a pool: REPEATABLE READ takes its snapshot at the first
// statement after BEGIN and keeps it to the end, and READ ONLY refuses any
// write. CockroachDB runs it SERIALIZABLE, which reads at one timestamp,
// unless sql.txn.repeatable_read_isolation.enabled is set.
const beginSnapshot = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY"

// Snapshot runs read on one of the pool's connections in a REPEATABLE READ
// READ ONLY transaction: its BEGIN leads read's first batch and its COMMIT
// ends the last, so the snapshot takes no round trip of its own. A failure
// that leaves the transaction open — a statement the database refused,
// which aborts it and skips the batch's COMMIT; a scan or a panic before
// the last batch — is rolled back under the settle timeout, so the
// connection goes back to the pool idle; one whose rollback is unconfirmed
// is still in the transaction, and the pool discards it, as it does one a
// panic of the observer kept the rollback from. A connection through
// PgBouncer in statement pooling mode is refused before anything is sent
// (refuseStatementPooled). The connection is taken before the first batch, as
// the list's acquire stage (acquire), and its BEGIN is a stage of that
// batch. The retry (Config.Retry) runs the read again after a
// serialization failure at any of its statements, its COMMIT included, or
// a COMMIT whose outcome is unknown (snapshotAgain), each attempt on a
// connection and in a transaction of its own; the executor discards what
// an earlier attempt read.
func (d DB) Snapshot(ctx context.Context, op backend.Request, settle time.Duration, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) error {
	err := d.attempts(ctx, op, snapshotAgain, func(op backend.Request) error {
		err := d.snapshot(ctx, op, settle, read)
		return err
	})
	return err
}

func (d DB) snapshot(ctx context.Context, op backend.Request, settle time.Duration, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) (err error) {
	conn, err := d.acquire(ctx, op)
	if err != nil {
		return err
	}
	defer conn.Release()
	err = d.refuseStatementPooled(conn, op, "one snapshot (quarry.OneSnapshot)")
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, endOpen(ctx, op, settle, conn.Conn()))
	}()
	begin := []sqlexec.Step{{Name: observe.StageBegin, SQL: beginSnapshot}}
	commit := []sqlexec.Step{{Name: observe.StageCommit, SQL: "COMMIT"}}
	err = sqlexec.ReadBetween(ctx, connection{conn: conn, commitUnknown: d.cfg.CommitUnknown}, op, begin, commit, read)
	return err
}

// refuseStatementPooled refuses what, which runs in a transaction, on a
// connection that reaches the server through PgBouncer in statement pooling
// mode, as PgBouncer 1.26 and later report at login. PgBouncer holds a
// transaction there only until the end of the batch that began it, so what
// runs would depend on how many batches it takes; it is refused before
// anything is sent. An older PgBouncer reports no mode, and ends the
// connection at the end of a batch that leaves a transaction open.
func (d DB) refuseStatementPooled(conn *pgxpool.Conn, op backend.Request, what string) error {
	mode := conn.Conn().PgConn().ParameterStatus("pgbouncer.pool_mode")
	if mode != "statement" {
		return nil
	}
	unsupported := &quarryerr.UnsupportedError{Provider: d.cfg.Provider, Capability: what + " behind PgBouncer in statement pooling mode"}
	err := fmt.Errorf("quarry: %s: %w", op.Table, unsupported)
	return err
}

// endOpen rolls back the transaction a failure left open on conn, as op's
// rollback stage. A connection pgx closed, as a cancellation mid-statement
// closes one, holds no transaction, and the pool discards it.
func endOpen(ctx context.Context, op backend.Request, settle time.Duration, conn *pgx.Conn) error {
	status := conn.PgConn().TxStatus()
	if conn.IsClosed() || status == 'I' {
		return nil
	}
	rollback := func(ctx context.Context) error {
		err := rollBack(ctx, settle, conn)
		return err
	}
	err := backend.StatementFailed(op.Table, observe.StageRollback, "", op.Settle(ctx, observe.StageRollback, rollback, rollback))
	return err
}

// rollBack rolls back the transaction open on db, past ctx's cancellation
// within the settle timeout (sqlexec.Settle).
func rollBack(ctx context.Context, settle time.Duration, db execer) error {
	err := sqlexec.Settle(ctx, settle, func(ctx context.Context) error {
		_, execErr := db.Exec(ctx, "ROLLBACK")
		return execErr
	})
	return err
}

// connection is a connection held from the pool for a snapshot's reads,
// whose last batch ends with its COMMIT (Config.CommitUnknown).
type connection struct {
	conn          *pgxpool.Conn
	commitUnknown []string
}

func (c connection) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	err := send(ctx, op, c.conn, steps, c.commitUnknown)
	return err
}

// Begin begins a transaction that lasts until Commit or Rollback, as
// BeginTx does, whose COMMIT and ROLLBACK the provider settles as it settles
// a write's own: past the cancellation of the context each is given, each
// bounded by settle (sqlexec.Settle), so a caller's deadline that ends as
// the COMMIT is sent cannot turn a commit the database applies into
// quarry.ErrCommitUnknown.
func (d DB) Begin(ctx context.Context, op backend.Request, settle time.Duration) (sqlexec.Tx, error) {
	begun, err := d.beginTx(ctx, op, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	begun.settle = settle
	return begun, nil
}

// BeginTx begins a transaction with opts, an isolation level, a read-only
// access mode or a BEGIN of the provider's own (pgx.TxOptions.BeginQuery),
// on a connection it takes (acquire) and holds until Commit or Rollback:
// pgx reads ctx for the wait and the BEGIN alone. A connection whose BEGIN
// failed, or that the observer's panic keeps from the caller, goes back to
// the pool, which discards one still in a transaction. A write in the
// transaction runs under the database's savepoint. The transaction is the
// application's: its COMMIT and ROLLBACK run under the context the
// application gives them.
func (d DB) BeginTx(ctx context.Context, op backend.Request, opts pgx.TxOptions) (sqlexec.Tx, error) {
	begun, err := d.beginTx(ctx, op, opts)
	if err != nil {
		return nil, err
	}
	return begun, nil
}

// beginTx is BeginTx's transaction.
func (d DB) beginTx(ctx context.Context, op backend.Request, opts pgx.TxOptions) (transaction, error) {
	conn, err := d.acquire(ctx, op)
	if err != nil {
		return transaction{}, err
	}
	handed := false
	defer func() {
		if !handed {
			conn.Release()
		}
	}()
	var tx pgx.Tx
	err = op.Run(ctx, observe.StageBegin, func(ctx context.Context) error {
		var beginErr error
		tx, beginErr = conn.BeginTx(ctx, opts)
		beginErr = classify(beginErr)
		return beginErr
	})
	if err != nil {
		err = backend.StatementFailed("", observe.StageBegin, "", err)
		return transaction{}, err
	}
	handed = true
	begun := transaction{tx: tx, conn: conn, savepoint: d.cfg.Savepoint, commitUnknown: d.cfg.CommitUnknown}
	return begun, nil
}

// NewTx is tx, a transaction of the application's own on a provider's
// pool, as a SQL provider's transaction: a write in it runs under cfg's
// savepoint, released once the write succeeds and rolled back to
// otherwise, and its COMMIT's outcome is read as cfg says
// (Config.CommitUnknown). Its connection is the application's to release.
func NewTx(tx pgx.Tx, cfg Config) sqlexec.Tx {
	t := transaction{tx: tx, savepoint: cfg.Savepoint, commitUnknown: cfg.CommitUnknown}
	return t
}

// transaction is a transaction on a provider's pool: one BeginTx began on
// conn, which goes back to the pool once the transaction settles, or the
// application's (NewTx), whose connection is not the transaction's to
// release (conn nil). A write in it runs
// under savepoint.
type transaction struct {
	tx        pgx.Tx
	conn      *pgxpool.Conn
	savepoint string
	// settle bounds the COMMIT and ROLLBACK of a transaction the provider
	// began (DB.Begin), each run past its caller's cancellation; zero for
	// the application's, settled under the context it gives.
	settle time.Duration
	// commitUnknown is Config.CommitUnknown, which its COMMIT's failure is
	// read by.
	commitUnknown []string
}

func (t transaction) Send(ctx context.Context, op backend.Request, steps ...sqlexec.Step) error {
	err := send(ctx, op, t.tx, steps, t.commitUnknown)
	return err
}

// Transact runs apply in the transaction under a savepoint
// (sqlexec.UnderSavepoint), taken by hand rather than through pgx's nested
// Begin, whose failed release can no longer be rolled back. A database that
// aborted the whole transaction (quarry.ErrSerialization on CockroachDB)
// refuses the rollback to the savepoint too, and the error says so: the
// caller's transaction must then be rolled back. It runs apply once,
// whatever the database's retry: the transaction is the caller's.
func (t transaction) Transact(ctx context.Context, op backend.Request, settle time.Duration, _ func(backend.Violation) error, apply func(sqlexec.Conn, backend.Request) error) error {
	batch := func(ctx context.Context, op backend.Request, steps []sqlexec.Step, r *batchRead) error {
		err := r.send(ctx, op, t.tx, steps, t.commitUnknown)
		return err
	}
	err := underSavepoint(ctx, op, settle, t.savepoint, t.tx, t, batch, apply)
	return err
}

// execer runs a statement alone: *pgxpool.Conn, *pgx.Conn and pgx.Tx.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Snapshot runs read in the transaction when its isolation holds one
// snapshot for its life: REPEATABLE READ or SERIALIZABLE, a CockroachDB
// follower read's included. The check leads read's first batch, so it
// costs no round trip, and refuses a transaction at READ COMMITTED (or
// READ UNCOMMITTED, which PostgreSQL runs as it) with
// quarry.ErrSnapshotIsolation before the batch's other rows reach a sink.
// It runs read once, whatever the database's retry: the transaction is the
// caller's.
func (t transaction) Snapshot(ctx context.Context, op backend.Request, _ time.Duration, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) error {
	err := readSnapshot(ctx, t, op, read)
	return err
}

// readSnapshot runs read in tx once the check that leads its first batch has
// found that tx holds one snapshot for its life.
func readSnapshot(ctx context.Context, tx sqlexec.Sender, op backend.Request, read func(sqlexec.Sender, backend.Request) ([]sqlexec.Step, error)) error {
	check := []sqlexec.Step{{Name: observe.StageSnapshot, SQL: "SELECT current_setting('transaction_isolation')", Read: holdsOneSnapshot}}
	err := sqlexec.ReadBetween(ctx, tx, op, check, nil, read)
	return err
}

// holdsOneSnapshot reads the transaction's isolation level and refuses one
// that takes a snapshot per statement.
func holdsOneSnapshot(rows backend.Rows) error {
	var level string
	err := sqlexec.ReadOne(rows, &level)
	if err != nil {
		return err
	}
	switch level {
	case "repeatable read", "serializable":
		return nil
	}
	err = fmt.Errorf("%w (%s)", backend.ErrSnapshotIsolation, strings.ToUpper(level))
	return err
}

// Commit commits the transaction, its failure the COMMIT's cause
// (commitOutcome), and gives back the connection BeginTx took.
func (t transaction) Commit(ctx context.Context) error {
	err := t.settled(ctx, t.tx.Commit)
	t.release()
	err = commitOutcome(err, t.commitUnknown, backend.CommitViolation)
	return err
}

func (t transaction) Rollback(ctx context.Context) error {
	err := t.settled(ctx, t.tx.Rollback)
	t.release()
	if errors.Is(err, pgx.ErrTxClosed) {
		return nil
	}
	return err
}

// settled runs end, the transaction's COMMIT or ROLLBACK: past ctx's
// cancellation within the settle timeout for a transaction the provider
// began, under ctx for the application's.
func (t transaction) settled(ctx context.Context, end func(context.Context) error) error {
	if t.settle == 0 {
		err := end(ctx)
		return err
	}
	err := sqlexec.Settle(ctx, t.settle, end)
	return err
}

// release gives the connection BeginTx took back to the pool, which
// discards one a failed settle left in the transaction; a second release
// does nothing.
func (t transaction) release() {
	if t.conn != nil {
		t.conn.Release()
	}
}

// commitOutcome is a failed COMMIT's cause, saying whether it may have
// taken: err, marked as classify marks it and a constraint's violation
// reported as violated does (sqlexec.Violated), or err wrapped with
// quarry.ErrCommitUnknown. The database answers a COMMIT it refuses with an
// ERROR (a deferred constraint, a serialization failure) and rolls the
// transaction back, as it does for the COMMIT of an aborted transaction
// (pgx.ErrTxCommitRollback); pgx reports a COMMIT it never sent as safe to
// retry. Any other failure leaves the outcome unknown: an ERROR whose
// SQLSTATE says so, 40003 (statement_completion_unknown, CockroachDB's
// ambiguous result) on any database or one of unknown on the database that
// names it (Config.CommitUnknown); the connection lost or the settle
// timeout run out while the COMMIT was in flight; or a FATAL that ends the
// session. It is the commit stage's end, so an observer sees the outcome as
// the caller does.
func commitOutcome(err error, unknown []string, violated func(backend.Violation) error) error {
	if err == nil {
		return nil
	}
	pgErr, answered := errors.AsType[*pgconn.PgError](err)
	refused := answered && pgErr.SeverityUnlocalized == "ERROR" && pgErr.Code != statementCompletionUnknown && !slices.Contains(unknown, pgErr.Code)
	if refused || errors.Is(err, pgx.ErrTxCommitRollback) || pgconn.SafeToRetry(err) {
		err = classify(err)
		err = sqlexec.Violated(violated, err, violation)
		return err
	}
	err = fmt.Errorf("%w: %w", backend.ErrCommitUnknown, err)
	return err
}

// classify marks err, a statement's failure as pgx reported it, with
// quarry.ErrSerialization when the database aborted the transaction for a
// concurrent one (40001, 40P01). Any other error, nil included, is
// returned as it is. A 40003 is not marked here: before its COMMIT a
// transaction has kept nothing, and the rollback that follows a failed
// statement settles it, so only a COMMIT's 40003 leaves the outcome
// unknown (commitOutcome).
func classify(err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return err
	}
	if pgErr.Code == serializationFailure || pgErr.Code == deadlockDetected {
		err = fmt.Errorf("%w: %w", backend.ErrSerialization, err)
		return err
	}
	return err
}

// limitsSize reports whether routine, which PostgreSQL names as the source of a
// 54000, raises it for the size of a value written: an index entry's, a text
// search vector's or a row's. The code is also that of limits no value passes,
// such as transaction ids running out or CockroachDB's
// transaction_rows_written_err, which are the server's failures. The message,
// which tells them apart too, is translated.
func limitsSize(routine string) bool {
	switch routine {
	case "index_form_tuple_context", "_bt_check_third_page", "_hash_doinsert",
		"GinFormTuple", "gistSplit", "spgdoinsert",
		"brin_doinsert", "brin_doupdate", "brin_getinsertbuffer",
		"make_tsvector", "RelationGetBufferForTuple":
		return true
	}
	return false
}

// violation is the constraint violation err, a statement's failure or a
// COMMIT's, reports: its kind, by SQLSTATE, and the constraint the database names,
// which PostgreSQL and CockroachDB both report (the error's constraint
// name field), and no columns. A NOT NULL violation (23502) names no
// constraint: it reports its column and that column's table instead
// (notNull). A value its column cannot hold (22001, 22003, and 22026 for a bit
// string of another length) names nothing, and one past a size limit of
// PostgreSQL's own (54000, where limitsSize) at most the index.
func violation(err error) (backend.Violation, bool) {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return backend.Violation{}, false
	}
	var kind quarryerr.ConstraintKind
	tooLong := false
	switch pgErr.Code {
	case uniqueViolation:
		kind = quarryerr.ConstraintUnique
	case foreignKeyViolation, restrictViolation:
		kind = quarryerr.ConstraintReference
	case checkViolation:
		kind = quarryerr.ConstraintCheck
	case notNullViolation:
		v := notNull(pgErr, err)
		return v, true
	case stringTooLong, numberOutOfRange, bitLengthMismatch:
		kind = quarryerr.ConstraintRange
	case programLimitExceeded:
		if !limitsSize(pgErr.Routine) {
			return backend.Violation{}, false
		}
		kind, tooLong = quarryerr.ConstraintRange, true
	default:
		return backend.Violation{}, false
	}
	v := backend.Violation{Kind: kind, Constraint: pgErr.ConstraintName, Table: pgErr.TableName, TooLong: tooLong, Err: err}
	return v, true
}

// notNullMessage starts the message PostgreSQL and CockroachDB write for
// a NOT NULL violation: the column's name follows in double quotes.
const notNullMessage = `null value in column "`

// notNull is the NOT NULL violation pgErr, which err carries, reports:
// the column and its table from the error's own fields, which PostgreSQL
// fills. CockroachDB fills neither: it names the column in its message
// alone (messageColumn), and no table.
func notNull(pgErr *pgconn.PgError, err error) backend.Violation {
	v := backend.Violation{Kind: quarryerr.ConstraintNotNull, Table: pgErr.TableName, Err: err}
	column := pgErr.ColumnName
	if column == "" {
		column = messageColumn(pgErr.Message)
	}
	if column != "" {
		v.Columns = []string{column}
	}
	return v
}

// messageColumn is the column message, a NOT NULL violation's, names in
// double quotes after notNullMessage; "" when it names none so.
func messageColumn(message string) string {
	_, quoted, found := strings.Cut(message, notNullMessage)
	if !found {
		return ""
	}
	column, _, closed := strings.Cut(quoted, `"`)
	if !closed {
		return ""
	}
	return column
}

// batcher sends statement batches: *pgxpool.Conn and pgx.Tx.
type batcher interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// send sends steps in one batch and reads every result through its step,
// stopping at the first that fails, its failure named as the step and
// marked as classify marks it, or a COMMIT's as commitOutcome does, and a
// constraint violation reported as the step's (mark).
// Each step is a stage of op that starts as the batch is sent and ends as
// its result is read, but for the COMMIT of a write's last batch (lastBatch),
// whose stage starts once the statements ahead of it have succeeded, since the
// server skips it otherwise. A batch of one step is sent under its stage's
// context, as a statement sent alone is (observe.Observer), and a batch of
// several under ctx. A failure ends the
// failed step's stage with its cause and every other stage not yet ended
// with observe.ErrStageNotRun, its result never read (failedAt). A panic
// leaves the rest of the batch unread and the connection busy; the rest is
// read off it as the panic unwinds (unwind), so it is free for the settle
// that follows.
func send(ctx context.Context, op backend.Request, db batcher, steps []sqlexec.Step, commitUnknown []string) error {
	r := &batchRead{}
	err := r.send(ctx, op, db, steps, commitUnknown)
	return err
}

// send is send, r its read.
func (r *batchRead) send(ctx context.Context, op backend.Request, db batcher, steps []sqlexec.Step, commitUnknown []string) error {
	r.table, r.running = op.Table, -1
	if op.Observed() {
		r.spans = make([]backend.StageSpan, len(steps))
	}
	// Registered before anything that can panic: the observer's StageStart,
	// a parameter's driver.Valuer as SendBatch encodes it, a step's read.
	var results pgx.BatchResults
	closed := false
	defer func() {
		if !closed {
			r.unwind(results)
		}
	}()
	sendCtx := ctx
	started := steps
	if r.settles {
		settling := len(steps) - 1
		started = steps[:settling]
		r.ahead = settling
		r.settlingLeft = func() {
			if r.last != nil {
				r.last.commitLeft()
			}
			if r.spans != nil {
				_, r.spans[settling] = op.Start(ctx, steps[settling].Name, "", nil)
			}
		}
	}
	if r.spans != nil {
		sendCtx = startSpans(ctx, op, started, r.spans)
	}
	b := &pgx.Batch{}
	for i, step := range steps {
		switch {
		case step.Answer == nil:
			r.queue(b, i, step)
		case answers(steps, i):
			r.queueAnswer(b, steps, i)
		}
	}
	results = db.SendBatch(sendCtx, b)
	err := results.Close()
	closed = true
	if err == nil {
		return nil
	}
	// A step's read names its own failure, marked; a failure the batch
	// reports on Close is marked here.
	_, named := errors.AsType[*quarryerr.StatementError](err)
	failed := failedAt(steps, r.done, err)
	if !named {
		err = mark(steps, failed, err, commitUnknown)
		err = r.cause(err)
	}
	r.endSpans(failed, err, observe.ErrStageNotRun)
	if named || failed >= len(steps) {
		return err
	}
	err = backend.StatementFailed(op.Table, steps[failed].Name, steps[failed].Relation, err)
	return err
}

// errUnwinding is what a step's callback returns, at once, as a panic
// unwinds (batchRead.unwind).
var errUnwinding = errors.New("unwinding a panic")

// batchRead is what the callbacks of one batch's steps share as pgx runs
// them, in order, from Close: each callback is allocated with the batch, so
// it holds only this, its index, and its step's fields, not the request.
type batchRead struct {
	// table is the one a step's failure names.
	table string
	// spans are the steps' stages; nil without an observer.
	spans []backend.StageSpan
	// running is the step whose callback last began, the one a panic in a
	// callback ran in; -1 before any began.
	running int
	// done counts the steps read through, so a failure the batch reports on
	// Close, such as an Exec's, names the step it stopped at.
	done int
	// unwinding is set as a panic unwinds: pgx runs the callbacks of the
	// steps left as the batch is closed, and each returns errUnwinding
	// before its read runs or its rows reach a sink.
	unwinding bool
	// written counts the rows the batch's statements wrote.
	written int64
	// settles reports a batch whose final step settles the write it is the last
	// of: its COMMIT, or the release of its savepoint. last is that of a COMMIT.
	settles bool
	last    *lastBatch
	// settlingLeft is called once the ahead steps before that one are read.
	settlingLeft func()
	ahead        int
}

// stepRead counts a step read to its end, and the rows its statement wrote: those
// of tag, unless it is a SELECT's and the step does not say it wrote them
// (sqlexec.Step.Writes).
func (r *batchRead) stepRead(tag pgconn.CommandTag, writes bool) {
	r.done++
	if writes || !tag.Select() {
		r.written += tag.RowsAffected()
	}
	if r.settlingLeft != nil && r.done == r.ahead {
		r.settlingLeft()
	}
}

// cause is err, a statement's failure, with what had the database end it
// (lastBatch.cause).
func (r *batchRead) cause(err error) error {
	if r.last == nil {
		return err
	}
	err = r.last.cause(err)
	return err
}

// pgxArgs are args as pgx writes them in binary, in every query mode that
// sends any: a dialect.ArrayParam as one of pgtype's values. pgx would otherwise
// bind the literal the array's Value is, which the database parses.
func pgxArgs(args []any) []any {
	converted := args
	for i, arg := range args {
		var array any
		switch held := arg.(type) {
		case dialect.ArrayParam[uuid.UUID]:
			array = pgtypeArray(held, pgUUID)
		case dialect.ArrayParam[dialect.Date]:
			array = pgtypeArray(held, pgDate)
		case dialect.ArrayParam[dialect.Timestamp]:
			array = pgtypeArray(held, pgTimestamp)
		case dialect.ArrayParam[dialect.TimeOfDay]:
			array = pgtypeArray(held, pgTime)
		case dialect.ArrayParam[rowtype.Interval]:
			array = pgtypeArray(held, pgInterval)
		default:
			continue
		}
		if &converted[0] == &args[0] {
			converted = slices.Clone(args)
		}
		converted[i] = array
	}
	return converted
}

// pgtypeArray is held as pgtype's values, a NULL the type's zero value, which is
// invalid.
func pgtypeArray[T dialect.Element, P any](held dialect.ArrayParam[T], valueOf func(T) P) []P {
	values := make([]P, len(held))
	for i, element := range held {
		if element.Valid {
			values[i] = valueOf(element.V)
		}
	}
	return values
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	value := pgtype.UUID{Bytes: id, Valid: true}
	return value
}

func pgDate(d dialect.Date) pgtype.Date {
	value := pgtype.Date{Time: time.Time(d), Valid: true}
	return value
}

func pgTimestamp(t dialect.Timestamp) pgtype.Timestamp {
	value := pgtype.Timestamp{Time: time.Time(t), Valid: true}
	return value
}

func pgTime(t dialect.TimeOfDay) pgtype.Time {
	value := pgtype.Time{Microseconds: time.Duration(t).Microseconds(), Valid: true}
	return value
}

func pgInterval(iv rowtype.Interval) pgtype.Interval {
	value := pgtype.Interval{Months: iv.Months, Days: iv.Days, Microseconds: iv.Microseconds, Valid: true}
	return value
}

// queue queues step i on b, its result read through a callback that ends
// its stage.
func (r *batchRead) queue(b *pgx.Batch, i int, step sqlexec.Step) {
	args := pgxArgs(step.Args)
	queued := b.Queue(step.SQL, args...)
	if step.Read == nil {
		changed := step.Changed
		queued.Exec(func(tag pgconn.CommandTag) error {
			if r.unwinding {
				return errUnwinding
			}
			r.running = i
			aborted := r.last != nil && i == r.ahead && tag.String() == "ROLLBACK"
			if aborted {
				return pgx.ErrTxCommitRollback
			}
			n := tag.RowsAffected()
			if changed != nil {
				changed(n)
			}
			span := r.span(i)
			span.SetRows(n)
			span.End(nil)
			r.stepRead(tag, false)
			return nil
		})
		return
	}
	reads, writes := readingOf(i, step), step.Writes
	queued.Query(func(rs pgx.Rows) error {
		if r.unwinding {
			return errUnwinding
		}
		err := r.read(reads, rs)
		if err != nil {
			return err
		}
		r.stepRead(rs.CommandTag(), writes)
		return nil
	})
}

// reading is what a callback holds of a step that reads rows: its index and
// the fields that read them, not the arguments its statement was sent with.
type reading struct {
	step           int
	name           observe.StageName
	relation       string
	rows           func(backend.Rows) error
	violationError func(backend.Violation) error
}

// readingOf is step i's.
func readingOf(i int, step sqlexec.Step) reading {
	of := reading{step: i, name: step.Name, relation: step.Relation, rows: step.Read, violationError: step.Violation}
	return of
}

// read reads rs, the rows of a step, to their end, which ends its stage.
func (r *batchRead) read(of reading, rs pgx.Rows) error {
	r.running = of.step
	span := r.span(of.step)
	err := of.rows(span.Rows(&rows{Rows: rs}))
	rs.Close()
	err = classify(errors.Join(err, rs.Err()))
	err = r.cause(err)
	err = sqlexec.Violated(of.violationError, err, violation)
	span.End(err)
	if err != nil {
		if r.last != nil {
			r.last.failing()
		}
		err = backend.StatementFailed(r.table, of.name, of.relation, err)
		return err
	}
	return nil
}

// span is step i's stage; the zero span without an observer.
func (r *batchRead) span(i int) backend.StageSpan {
	if r.spans == nil {
		return backend.StageSpan{}
	}
	span := r.spans[i]
	return span
}

// unwind closes results as a panic unwinds, so the rest of the batch is
// read off the connection without a read running (unwinding), and ends
// every stage not yet ended: the step the panic ran in with
// observe.ErrStagePanicked and the later ones with observe.ErrStageNotRun,
// or, for a panic before any result was read (in the observer as the stages
// started, or in a parameter's driver.Valuer as the batch was sent), every
// stage with observe.ErrStagePanicked. results is nil when SendBatch itself
// panicked, which leaves the connection busy, so the pool discards it.
func (r *batchRead) unwind(results pgx.BatchResults) {
	r.unwinding = true
	if r.last != nil {
		r.last.failing()
	}
	if results != nil {
		_ = results.Close()
	}
	if r.running < 0 {
		r.endSpans(0, observe.ErrStagePanicked, observe.ErrStagePanicked)
		return
	}
	r.endSpans(r.running, observe.ErrStagePanicked, observe.ErrStageNotRun)
}

// endSpans ends step failed's stage with err and every other stage with
// others; a stage that has ended reports nothing more
// (backend.StageSpan.End).
func (r *batchRead) endSpans(failed int, err, others error) {
	for i, span := range r.spans {
		end := others
		if i == failed {
			end = err
		}
		span.End(end)
	}
}

// startSpans starts a stage of op for each of steps into spans, as the
// batch holding them is sent, and returns the context the batch is sent
// under: the lone step's stage's, or ctx for several, whose stages overlap.
func startSpans(ctx context.Context, op backend.Request, steps []sqlexec.Step, spans []backend.StageSpan) context.Context {
	sendCtx := ctx
	for i, step := range steps {
		var started context.Context
		started, spans[i] = op.Start(ctx, step.Name, step.Relation, step.Args)
		if len(steps) == 1 {
			sendCtx = started
		}
	}
	return sendCtx
}

// mark marks err, the failure the batch reported on Close at step failed,
// as that step's outcome: a COMMIT the batch sent as commitOutcome says,
// with the database's commitUnknown, so one in flight as the connection was
// lost is quarry.ErrCommitUnknown, and any other step, or a COMMIT pgx
// refused before sending the batch (pgx.ErrPreprocessingBatch), as classify
// does, a constraint violation as the step reports it
// (sqlexec.Step.Violation).
func mark(steps []sqlexec.Step, failed int, err error, commitUnknown []string) error {
	_, unsent := errors.AsType[pgx.ErrPreprocessingBatch](err)
	if failed < len(steps) && steps[failed].Name == observe.StageCommit && !unsent {
		err = commitOutcome(err, commitUnknown, steps[failed].Violation)
		return err
	}
	err = classify(err)
	if failed < len(steps) {
		err = sqlexec.Violated(steps[failed].Violation, err, violation)
	}
	return err
}

// failedAt is the step a failure the batch reported on Close stopped at:
// the first not read through, in the order they are read (answered), but for a
// statement pgx refused as it prepared or encoded the batch, before sending
// any of it (pgx.ErrPreprocessingBatch), the step whose SQL the failure names,
// the first not read through when several steps share it.
func failedAt(steps []sqlexec.Step, done int, err error) int {
	left := answered(steps)[done:]
	if len(left) == 0 {
		none := len(steps)
		return none
	}
	first := left[0]
	refused, ok := errors.AsType[pgx.ErrPreprocessingBatch](err)
	if !ok {
		return first
	}
	refusedSQL := refused.SQL()
	for _, i := range left {
		sql := steps[i].SQL
		if steps[i].Answer != nil {
			sql = steps[i].Answer.SQL
		}
		if refusedSQL == sql {
			return i
		}
	}
	return first
}
