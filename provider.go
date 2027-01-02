package quarry

import (
	"context"
	"errors"

	"github.com/ashtonian/quarry/internal/engine"
)

// Provider is the database an application's resources run on, opened by one
// of quarry's provider packages: SQLite by quarrysql.New, PostgreSQL by
// quarrypgx.New, CockroachDB by quarrycrdb.New, or whichever a setting
// names by quarryprovider.Open. An application opens one at startup and
// builds every resource on it (New); a resource composes its requests and
// hands them to the provider's executor, which runs them on its database
// for the resource's whole life. Providers are alternatives with one API:
// quarry never moves data, cursors or plans from one provider to another,
// and never layers one on another. An operation a provider does not
// support, such as stemmed search on SQLite, is refused before anything
// runs (ErrUnsupported). A Provider is safe for concurrent use.
type Provider engine.Provider

// Name is the provider's name in configuration: sqlite, postgres or
// cockroachdb.
func (p *Provider) Name() string {
	name := (*engine.Provider)(p).Name()
	return name
}

// Begin begins a transaction on the provider's database for a handler that
// runs several operations as one, each on a resource scoped to it
// (Resource.In). The transaction is not bound to ctx's cancellation: it
// lasts until Commit or Rollback, and a Rollback deferred past a Commit
// does nothing. Commit and Rollback settle it as a write settles its own
// transaction, past the cancellation of the context each is given, so a
// deadline that ends as the handler settles neither discards what it
// decided to keep nor leaves the outcome unknown
// (core.DefaultSettleTimeout).
func (p *Provider) Begin(ctx context.Context) (*Tx, error) {
	tx, err := (*engine.Provider)(p).Begin(ctx)
	converted := (*Tx)(tx)
	return converted, err
}

// Transact runs fn in a transaction of its own and commits it: a
// read-modify-write reads with ForUpdate, decides and writes, each resource
// scoped to tx (Resource.In), and none of it is kept unless all of it is.
// An error fn returns rolls the transaction back and is Transact's, with
// the rollback's failure joined when it fails too; so is a failed commit.
// When the database aborts the transaction to keep transactions
// serializable (ErrSerialization), at any statement or at the commit,
// Transact runs fn again from its start, in a transaction of its own, as
// far as the provider's core.RetryPolicy allows (quarrycrdb.Retries, up to
// quarrycrdb.DefaultMaxAttempts runs by default; quarrypgx.Retries, one run
// unless the application allows more): fn must do nothing outside the
// transaction that another run would repeat. A commit whose outcome is
// unknown (ErrCommitUnknown) is never run again. A transaction the database
// ended at a statement's failure (ErrTransactionRolledBack) keeps nothing
// and fails Transact with that error when fn returns it, or nil. An
// application's own statement in tx (the provider's StatementsIn) is held to
// the same: its failure ends the transaction, or has fn run again, as one of
// quarry's does. Each run settles as Begin's transaction does: once fn
// returns, the commit runs whatever ctx does since. Each run's stages, those of the requests fn makes in tx
// included, report its number (observe.Stage.Attempt). SQLite runs fn once:
// its writer holds every other writer off. A panic in fn rolls the
// transaction back and panics on. A nil fn is an error, and no transaction
// begins.
func (p *Provider) Transact(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	if fn == nil {
		err := errors.New("quarry: Transact: nil function")
		return err
	}
	run := func(txCtx context.Context, tx *engine.Tx) error {
		err := fn(txCtx, (*Tx)(tx))
		return err
	}
	err := (*engine.Provider)(p).Transact(ctx, run)
	return err
}

// Tx is a transaction resources run in (Resource.In): one Provider.Begin
// began, or an application's own that a provider package wraps
// (quarrysql.Tx, quarrypgx.Tx, quarrycrdb.Tx), so that the application's
// SQL and quarry's statements commit together. The provider package's
// StatementsIn sends the application's statements in either. A write in it
// runs under a savepoint, so a failed write leaves the transaction as it was
// and usable, unless its failure ended the whole transaction: on SQLite
// every later request in it and its Commit then fail with
// ErrTransactionRolledBack. On PostgreSQL and CockroachDB a write that fails
// as Go reads the rows it returned, or panics there, aborts the transaction,
// which keeps nothing and can only be rolled back. A Tx is used by one goroutine at a time, as the
// transaction under it is.
type Tx engine.Tx

// Commit commits the transaction. A failure is a *quarryerr.StatementError of
// the commit, which wraps ErrCommitUnknown when the outcome is unknown and
// ErrTransactionRolledBack when the database had ended the transaction, and
// is a *quarryerr.ConstraintError when a constraint the database checks at
// the COMMIT refuses it. The
// COMMIT of a transaction the provider began runs past ctx's cancellation
// (Provider.Begin); an application's transaction a provider package wrapped
// commits under ctx.
func (tx *Tx) Commit(ctx context.Context) error {
	err := (*engine.Tx)(tx).Commit(ctx)
	return err
}

// Rollback rolls the transaction back. A transaction already committed or
// rolled back is left as it is, and Rollback returns nil, so it can be
// deferred as soon as the transaction begins. Its ROLLBACK runs as Commit's
// COMMIT does: past ctx's cancellation for a transaction the provider
// began, under ctx for an application's.
func (tx *Tx) Rollback(ctx context.Context) error {
	err := (*engine.Tx)(tx).Rollback(ctx)
	return err
}

// Check holds what each resource built on the provider declares of its
// columns to the database's catalog, as database/sql's Ping checks a
// connection. Call it in main once every resource is bound, and before
// serving, so a declaration the schema contradicts fails startup rather than
// a request. It returns nil when every resource built on the provider agrees
// with the catalog.
//
// It reads the catalog for every resource no read has answered yet, one built
// since the last Check, in one statement bounded by the provider's catalog
// timeout.
//
// tables are tables no resource names whose columns statements compare, a
// policy's membership lookup tables (filter.PolicyConstraints.LookupTables):
// Check reads their catalog too, so a SQL builder (quarryplan.List,
// quarryplan.Update, …) types a lookup over them as a request does. A request
// reads the catalog of its scope's lookup tables itself, once each, so only an
// application that builds statements itself need name them.
//
// # What it refuses
//
// With an *quarryerr.EnumMismatchError, a column of a resource's table or of a
// relation's:
//
//   - whose values the database declares an enum, directly or through a
//     domain, where the resource declares no enum (storage:"enum");
//   - that the resource declares an enum, where the database's column is not;
//   - whose labels differ from the database's in members or order.
//
// With a *quarryerr.DeclarationError:
//
//   - a key (PrimaryKey) that does not hold every column of its table's
//     primary key, or of a unique index over every row whose columns are all
//     NOT NULL, unless the resource declares UnverifiedKey;
//   - a unique constraint the resource declares (Unique) that no unique index
//     of its table holds under its name and over its columns;
//   - a column a create leaves to the database (a DatabaseDefault column, a key
//     column under DatabaseKeys but the tenant's) that the database does not
//     fill, by a default of its own or of its domain, as an identity or a
//     generated column, or as SQLite's rowid.
//
// A refusal is cached: the resource is refused for its life, by every Check
// and every request of it, and the catalog is not read again for it.
//
// # What it reads again
//
// These are no verdict, so they are not cached, and the next Check or request
// reads again:
//
//   - a table the catalog lacks, one named in tables included
//     (ErrTableNotFound);
//   - a column a table lacks that the resource's statements name
//     (ErrColumnNotFound), which would fail each statement naming it;
//   - a read that fails, by a timeout, a lost connection or a catalog the
//     database's role may not read: a *quarryerr.StatementError of the catalog
//     stage (observe.StageCatalog), reported to the provider's observer as a
//     stage of operation check (observe.OperationCheck), as every other
//     statement is;
//   - a read that panics, as an observer's panic in it does: a
//     *quarryerr.CatalogPanicError, which reaches every caller waiting on the
//     read, or the next caller to claim it when none is.
//
// # Without a Check
//
// A resource Check has not answered checks itself on its first request, before
// anything else runs, so an application that never calls Check is held to the
// same verdict. One read is shared by every request that arrives while it
// runs, and each of them returns its failure.
//
// The read is bounded by the catalog timeout alone, not by the ctx of the
// caller that started it, so it answers every caller waiting on it: each waits
// as long as its own ctx allows and returns that ctx's error once it ends,
// while the read goes on for the others. The read keeps the starting ctx's
// values, so the observer sees its ids and trace.
//
// The verdict is the catalog's when it was read, so a schema change the
// resources must see takes a restart, as a change of provider does.
//
// # On each provider
//
//   - SQLite declares no column type a resource could contradict, so its check
//     finds the tables and their columns, comparing names as SQLite does,
//     ignoring ASCII case, and judges the unique constraints and foreign keys
//     alone.
//   - A provider opened with SkipCatalogCheck (quarrysql, quarrypgx,
//     quarrycrdb) reads no constraint and judges none. PostgreSQL and
//     CockroachDB still judge a column a create leaves to the database, a fact
//     of the columns. SQLite then checks nothing, and Check returns nil.
func (p *Provider) Check(ctx context.Context, tables ...string) error {
	err := (*engine.Provider)(p).Check(ctx, tables...)
	return err
}
