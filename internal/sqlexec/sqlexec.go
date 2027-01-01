// Package sqlexec is the executor quarry's providers share (quarrysql,
// quarrypgx, quarrycrdb): it compiles each composed request
// (internal/backend) for the provider's dialect through internal/sqlplan,
// sends the statements over the provider's connection in the order and
// round trips execute.go describes, and hands their rows to the request's
// sink. A provider package supplies only how statements are sent (Conn),
// how their rows are read (backend.Rows) and how a transaction is held
// (DB, Tx), in the Config it hands the engine (internal/engine.NewProvider),
// which opens the Database the engine runs every request on. Every
// statement it sends is a stage of the request's backend.Request, which
// the provider reports to its observer.
package sqlexec

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/internal/violation"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// Config is a SQL provider's parts, which its package hands the root
// package (engine.NewProvider).
type Config struct {
	// Name is the provider's name (quarry.Provider.Name), the one its
	// stages are reported under.
	Name string
	// Dialect is the one the provider's statements compile for, and DB
	// the database they run on.
	Dialect filtersql.Dialect
	DB      DB
	// Reader, when set, is the handle the reads outside a transaction run
	// on (Database.Reader): lists, facets and gets, each statement in a
	// snapshot of its own or in a read-only transaction of the reader's
	// (Conn.Snapshot). Nothing is written on it.
	Reader Conn
	// Settle bounds each statement that settles an update (Settle), and
	// CatalogTimeout each read of the catalog (Database.Catalog,
	// Executor.TxCatalog), the read's only bound: a check's read answers
	// every request waiting on it, so its context carries no caller's
	// cancellation. Both must be positive (Validate).
	Settle         time.Duration
	CatalogTimeout time.Duration
	// Observer is told of every stage; nil for none.
	Observer observe.Observer
	// Catalog reads the database's catalog for the engine's check
	// (Database.Catalog); nil for a provider that reads none
	// (quarrysql.SkipCatalogCheck).
	Catalog Catalog
	// TxCatalog, when set, is the catalog read in tx, a transaction a
	// resource joins, which a request in it reads its check in rather than
	// on DB (Executor.TxCatalog): set by a provider whose transaction may
	// hold the one connection a read on DB would wait for, and which a
	// failed read leaves as it was (quarrysql). Nil, or a nil Catalog for
	// tx, reads on DB.
	TxCatalog func(tx Tx) Catalog
	// RequireTenancy refuses every resource built on the provider that
	// declares neither a tenant column nor rows of no tenant
	// (quarry.ErrTenancyUndeclared), as each provider package's
	// RequireTenancy option asks. The engine holds resources to it
	// as they bind.
	RequireTenancy bool
	// OnBind, when set, is handed the descriptor of each resource bound to
	// the provider (quarry.New, quarry.Definition.Bind, quarry.Model.Bind)
	// as the binding completes: a test that runs a request no resource
	// sends yet runs it against the descriptor the engine built, as
	// a resource would. Only tests set it.
	OnBind func(res *backend.Resource)
}

// Validate refuses a configuration whose settle or catalog timeout is not
// positive, as each provider package refuses its options before it sends a
// statement.
func (c Config) Validate() error {
	if c.Settle <= 0 {
		err := fmt.Errorf("settle timeout %s: must be positive", c.Settle)
		return err
	}
	if c.CatalogTimeout <= 0 {
		err := fmt.Errorf("catalog timeout %s: must be positive", c.CatalogTimeout)
		return err
	}
	return nil
}

// Catalog reads the catalog of a provider's database: the columns of
// tables and, unless the provider skips them, their constraints, a stage
// of op (observe.StageCatalog), within ctx's deadline, the catalog timeout
// (Config.CatalogTimeout) (backend.CatalogReader).
type Catalog interface {
	ReadCatalog(ctx context.Context, op backend.Request, tables []string) (backend.CatalogRead, error)
}

// Database is a SQL provider's database as the engine runs it: the
// executor requests outside a transaction run on (Writer), the one reads
// outside a transaction run on (Reader), the transactions it begins
// (Begin, Attempts) and joins (Join), its catalog reader (Catalog), and the
// resources bound to it (Bound).
type Database struct {
	writer Executor
	reader Executor
	db     DB
	// catalog is nil for a provider that reads no catalog, and txCatalog
	// is Config.TxCatalog, nil then too; catalogTimeout bounds each read
	// of either.
	catalog        backend.CatalogReader
	txCatalog      func(tx Tx) Catalog
	catalogTimeout time.Duration
	// onBind is Config.OnBind, nil outside tests.
	onBind func(res *backend.Resource)
}

// Open is the database of the SQL provider cfg describes.
func Open(cfg Config) *Database {
	observing := backend.NewObserving(cfg.Name, cfg.Observer)
	writer := Executor{observing: observing, conn: cfg.DB, dialect: cfg.Dialect, settle: cfg.Settle, attempt: 1}
	d := &Database{writer: writer, reader: writer, db: cfg.DB, onBind: cfg.OnBind}
	if cfg.Reader != nil {
		reader := writer
		reader.observing = observing.OnReader()
		reader.conn = cfg.Reader
		d.reader = reader
	}
	if cfg.Catalog != nil {
		d.catalog = catalogReader{observing: observing, catalog: cfg.Catalog, timeout: cfg.CatalogTimeout}
		d.txCatalog = cfg.TxCatalog
		d.catalogTimeout = cfg.CatalogTimeout
	}
	return d
}

// Writer is the executor requests outside a transaction run on, and every
// read that asks for the writer (quarry.Primary).
func (d *Database) Writer() Executor { return d.writer }

// Reader is the executor the reads outside a transaction run on: lists,
// facets and gets, on the provider's reader handle (Config.Reader), or
// the writer without one. Every other request, and every read in a
// transaction, runs on the writer or on the transaction (Join).
func (d *Database) Reader() Executor { return d.reader }

// Bound is told of res, the descriptor of a resource bound to the provider,
// as the binding completes, and hands it to Config.OnBind when a test set
// one.
func (d *Database) Bound(res *backend.Resource) {
	if d.onBind != nil {
		d.onBind(res)
	}
}

// Catalog reads the database's catalog for the engine's check, each
// read a request of operation check reported to the provider's observer;
// nil for a provider that reads none.
func (d *Database) Catalog() backend.CatalogReader { return d.catalog }

// Begin begins a transaction the caller settles (quarry.Provider.Begin),
// the attempt-th run of an application's transaction (Attempts; 1 for one
// that never runs again): its begin, commit and rollback, and every
// request in it (Join), report that attempt (backend.Request.Attempt).
// The transaction is not bound to ctx's cancellation: it lasts until
// Commit or Rollback. A failure names the stage it failed at
// (backend.StatementFailed): the begin, or PostgreSQL's acquire.
func (d *Database) Begin(ctx context.Context, attempt int) (Transaction, error) {
	op := d.writer.request("", observe.OperationTransaction)
	op.Attempt = attempt
	tx, err := d.db.Begin(ctx, op, d.writer.settle)
	if err != nil {
		return Transaction{}, err
	}
	begun := Transaction{tx: tx, attempt: attempt}
	if d.writer.observing != nil {
		begun.observing = d.writer.observing
		begun.settled = new(atomic.Bool)
	}
	return begun, nil
}

// Attempts runs attempt, an application's transaction from its Begin to
// its end (quarry.Provider.Transact), again after a serialization failure
// under the policy the database runs its own transactions again by
// (CockroachDB's retry policy, DB.Attempts), each run handed its number
// from 1; a database with none runs it once. Its stages and attempts are
// reported as a transaction's.
func (d *Database) Attempts(ctx context.Context, attempt func(n int) error) error {
	op := d.writer.request("", observe.OperationTransaction)
	err := d.db.Attempts(ctx, op, func(op backend.Request) error {
		err := attempt(op.Attempt)
		return err
	})
	return err
}

// Join is the executor that runs requests in t, a transaction Begin began
// or a provider package wrapped (NewTransaction), under the database's
// dialect, settle timeout and observer: a transaction the application
// wrapped names no provider's configuration, so the resource's provider
// supplies it, and a resource in a transaction (quarry.Resource.In) runs
// as its provider runs, whichever of the provider's transactions it is.
// Where the provider reads the catalog in the transaction
// (Config.TxCatalog), the executor reads it there (Executor.TxCatalog).
func (d *Database) Join(t Transaction) Executor {
	joined := d.writer.in(t.tx, t.attempt)
	if d.txCatalog == nil {
		return joined
	}
	inTx := d.txCatalog(t.tx)
	if inTx == nil {
		return joined
	}
	joined.txCatalog = catalogReader{observing: d.writer.observing, catalog: inTx, timeout: d.catalogTimeout}
	return joined
}

// catalogReader reads a database's catalog for the engine
// (backend.CatalogReader): each read a request of operation check,
// reported to the provider's observer as its other requests are, and
// bounded by the catalog timeout.
type catalogReader struct {
	// observing is nil for a provider without an observer.
	observing *backend.Observing
	catalog   Catalog
	timeout   time.Duration
}

func (c catalogReader) ReadCatalog(ctx context.Context, table string, tables []string) (backend.CatalogRead, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	op := c.observing.Request(table, observe.OperationCheck)
	read, err := c.catalog.ReadCatalog(ctx, op, tables)
	return read, err
}

// Executor runs composed requests on a provider's connection, compiled for
// its dialect, each write settling within its settle timeout, and reports
// their stages to its observer (execute.go). A list's or a facets
// request's reads may run in whatever order and round trips the executor
// chooses, each in its own snapshot unless it runs in a transaction that
// holds one. A list that asks for one snapshot
// (backend.ListRequest.Snapshot) reads every part from one: outside a
// transaction, in a read of the executor's own that holds one; in a
// transaction, there when the transaction holds one snapshot for its life,
// and otherwise it is refused with quarry.ErrSnapshotIsolation before any
// of its rows reach the sink. An update or a batch runs in one
// transaction, or under a savepoint of the transaction the executor runs
// in, settled only once every row has scanned: an error means nothing it
// wrote is kept, unless errors.Is(err, quarry.ErrCommitUnknown). An insert
// and a delete run alike. A write the database refuses for violating a
// constraint fails with a *quarryerr.ConstraintError under the failed stage's
// error (backend.Resource.ConstraintError). Under a savepoint the
// transaction keeps what it wrote before, unless the database aborted it
// whole, as CockroachDB's 40001 does once it has read or written.
type Executor struct {
	// observing is nil for a provider without an observer.
	observing *backend.Observing
	conn      Conn
	dialect   filtersql.Dialect
	settle    time.Duration
	// attempt is the attempt of the transaction conn is (Database.Begin),
	// which every request reports; 1 outside one.
	attempt int
	// txCatalog reads the catalog in the transaction conn is, for a
	// provider that reads it there (Config.TxCatalog); nil reads it on the
	// database.
	txCatalog backend.CatalogReader
}

// TxCatalog is the catalog reader a request on the executor reads its
// check in, for itself alone: the transaction's, on a provider that reads
// the catalog in the transaction a request runs in (Config.TxCatalog),
// where the transaction may hold the one connection a read on the database
// would wait for (SQLite) and a failed read leaves it as it was. Nil
// elsewhere, where the read on the database (Database.Catalog) answers
// every request.
func (e Executor) TxCatalog() backend.CatalogReader { return e.txCatalog }

// violation is how a statement of a write of res reports a constraint it
// violates (Step.Violation): as res's *quarryerr.ConstraintError, told by what
// the statement wrote, which write composes for a violation alone.
func (e Executor) violation(res *backend.Resource, write func() violation.Written) func(backend.Violation) error {
	raised := func(v backend.Violation) error {
		err := violation.Error(res, v, write())
		return err
	}
	return raised
}

// refuseOverflow refuses a write of res that gives a real column a number it
// cannot hold, on a database that would store an infinity or zero for it
// (sqlwrite.Dialect.StoresOverflow), as a violation of the column's range,
// which the other databases raise themselves. It runs before the write's first
// statement. rows is what the write gives res's table, and pairs its relations'
// tables, nil for a write that changes none; either is composed only where a
// table it writes has such a column.
func (e Executor) refuseOverflow(res *backend.Resource, catalog core.Catalog, rows, pairs func() violation.Written) error {
	dialect, err := sqlwrite.Of(e.dialect)
	if err != nil {
		return err
	}
	if !dialect.StoresOverflow() {
		return nil
	}
	var overflow *quarryerr.ConstraintError
	if violation.HasReal(catalog[res.Table]) {
		overflow = violation.Overflow(res, rows())
	}
	if overflow == nil && pairs != nil && pairsHoldReal(res, catalog) {
		overflow = violation.Overflow(res, pairs())
	}
	if overflow == nil {
		return nil
	}
	err = fmt.Errorf("quarry: %s: %w", res.Table, overflow)
	return err
}

// pairsHoldReal reports whether the table of one of res's relations has a real
// column.
func pairsHoldReal(res *backend.Resource, catalog core.Catalog) bool {
	for _, rel := range res.Relations() {
		if violation.HasReal(catalog[rel.JoinTable]) {
			return true
		}
	}
	return false
}

// valueless is what a statement that gives no column of a row a value wrote,
// constraints being those it may violate.
func valueless(constraints backend.Constraints) func() violation.Written {
	write := func() violation.Written {
		w := violation.Written{Constraints: constraints, Index: -1}
		return w
	}
	return write
}

// request is the executor's request of operation name on table.
func (e Executor) request(table string, name observe.Operation) backend.Request {
	request := e.observing.Request(table, name)
	request.Attempt = e.attempt
	return request
}

// in is the executor, as configured, sending its statements on conn.
func (e Executor) in(conn Conn, attempt int) Executor {
	e.conn = conn
	e.attempt = attempt
	return e
}

// Transaction is a transaction a caller holds and settles: one
// Database.Begin began, or an application's own a provider package wrapped
// (NewTransaction). Requests run in it through the executor its provider's
// database joins to it (Database.Join), configured as that database is.
// Its commit and rollback are stages of a transaction request, reported to
// the observer of the database that began it; a rollback after the
// transaction settled does nothing, reports nothing and returns nil.
// Commit's and Rollback's errors are the causes, the commit's or the
// rollback's stage's end, which quarry.Tx names (backend.StatementFailed):
// a COMMIT whose outcome is unknown wraps quarry.ErrCommitUnknown.
type Transaction struct {
	tx Tx
	// observing is the observer of the database that began the
	// transaction; nil for one no observer watches, or the application's
	// own (NewTransaction).
	observing *backend.Observing
	// settled is set once the transaction commits or rolls back; nil when
	// observing is, so an unobserved transaction allocates nothing for it.
	settled *atomic.Bool
	// attempt is the run of the application's transaction this is
	// (Database.Begin).
	attempt int
}

// NewTransaction is tx, a transaction of the application's own a provider
// package wraps (quarrysql.Tx, quarrypgx.Tx, quarrycrdb.Tx). A resource
// runs in it through its provider's database (Database.Join), under that
// database's dialect, settle timeout and observer; the transaction's own
// commit and rollback, which no provider began, are reported to none.
func NewTransaction(tx Tx) Transaction {
	wrapped := Transaction{tx: tx, attempt: 1}
	return wrapped
}

// Transport is the transaction as its transport holds it, for the provider
// package that began or wrapped it to send an application's own statements
// in (quarrypgx.StatementsIn).
func (t Transaction) Transport() Tx { return t.tx }

// request is the transaction's own request, whose stages are its commit
// and rollback.
func (t Transaction) request() backend.Request {
	request := t.observing.Request("", observe.OperationTransaction)
	request.Attempt = t.attempt
	return request
}

// Commit commits the transaction as its commit stage, or rolls it back
// when the observer panics before the COMMIT is sent.
func (t Transaction) Commit(ctx context.Context) error {
	if t.settled == nil {
		err := t.tx.Commit(ctx)
		return err
	}
	commit := func(ctx context.Context) error {
		t.settled.Store(true)
		err := t.tx.Commit(ctx)
		return err
	}
	err := t.request().Settle(ctx, observe.StageCommit, commit, t.rollback)
	return err
}

// Rollback rolls the transaction back as its rollback stage.
func (t Transaction) Rollback(ctx context.Context) error {
	if t.settled == nil || t.settled.Load() {
		err := t.tx.Rollback(ctx)
		return err
	}
	err := t.request().Settle(ctx, observe.StageRollback, t.rollback, t.rollback)
	return err
}

// rollback rolls an observed transaction back; it is settled from then on,
// whether the ROLLBACK succeeds or not.
func (t Transaction) rollback(ctx context.Context) error {
	t.settled.Store(true)
	err := t.tx.Rollback(ctx)
	return err
}
