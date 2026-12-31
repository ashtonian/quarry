package exchange

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/quarryerr"
)

// Written is what one write of a route wrote, given to the application
// inside the transaction the write ran in and before it commits
// (WithTransaction): the rows its verb returns, whatever the request's
// Prefer asks the answer to hold. The answer is built from the same rows,
// so change none of them.
type Written[T any] struct {
	// Operation is the route's: create, replace, update, delete or restore.
	Operation quarry.Operation
	// Scope is the scope the write ran under.
	Scope quarry.Scope
	// Create is a create's result; zero for any other write. Under
	// on_conflict its Updated and Existing are the rows the create merged
	// into or left.
	Create quarry.CreateResult[T]
	// Update is a replace's, an update's or a restore's result; zero for
	// any other write.
	Update quarry.UpdateResult[T]
	// Delete is a delete's result; zero for any other write.
	Delete quarry.DeleteResult[T]
}

// WriteFunc is one write of a route, for the application to run in a
// transaction of its own (TransactFunc): the comparison of If-Match and
// If-None-Match with the row's tag under its lock, the write, and the read
// that tags the row it leaves, all under one savepoint, so a failed one
// wrote nothing. It writes each time it is called, so call it once in a
// transaction.
type WriteFunc[T any] func(ctx context.Context, tx *quarry.Tx) (Written[T], error)

// TransactFunc runs one write of a route in a transaction of the
// application's: it begins the transaction, calls write with it, runs the
// application's own statements and commits. Its nil error says the
// transaction committed, and its error that nothing was kept: the error is
// answered as any of the route's, its problem when quarry codes it and
// otherwise by the binding's error handler or Failure.
type TransactFunc[T any] func(ctx context.Context, req Request, write WriteFunc[T]) error

// WithTransaction has every write of the routes run in a transaction fn
// begins and commits, so that an outbox or an audit row commits with the
// rows it tells of, or not at all: one-row and batch writes, under a
// precondition or a tagger or without either. No write of the routes begins
// a transaction beside it. fn is not called for a request refused before it
// would write, nor for a batch whose ids no key column holds, which writes
// nothing; reads do not use it.
//
// quarry.Provider.Transact begins and commits one, and the provider's
// StatementsIn sends the application's statements in it:
//
//	exchange.WithTransaction(func(ctx context.Context, req exchange.Request, write exchange.WriteFunc[Device]) error {
//		err := provider.Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
//			written, err := write(ctx, tx)
//			if err != nil {
//				return err
//			}
//			statements, err := quarrypgx.StatementsIn(tx)
//			if err != nil {
//				return err
//			}
//			err = insertOutbox(ctx, statements, written)
//			return err
//		})
//		return err
//	})
//
// A provider that runs a transaction again after a serialization failure
// (core.RetryPolicy: CockroachDB by default, PostgreSQL under
// quarrypgx.Retries) calls that function again for each attempt, with the
// rows the attempt wrote. So it does nothing outside the transaction that
// another run would repeat: a message is sent once fn has committed, or from
// the outbox.
//
// fn may begin the driver's own transaction instead and wrap it
// (quarrypgx.Tx, quarrysql.Tx, quarrycrdb.Tx), which nothing runs again. A
// write whose error fn does not return is still answered with it, and a fn
// that returns nil without calling write is an error of the route's. Routes
// refuses a nil fn and one of another row type.
func WithTransaction[T any](fn TransactFunc[T]) Option {
	withTransaction := transactOption(untypedTransact(fn))
	return withTransaction
}

// transactOption is WithTransaction of transact, compiled once rather than
// for each row type.
func transactOption(transact *rowTransact) Option {
	option := func(o *options) { o.transact = transact }
	return option
}

// wrote is what one write wrote, without its row type: its verb's result,
// the others zero, and the ETag of the one row it left, "" for none.
type wrote struct {
	create engine.RowsCreate
	update engine.RowsUpdate
	delete engine.RowsDelete
	etag   string
}

// rowWrite is one write, run on in: the routes' resource, or its view in a
// transaction. A transaction may be run again, so it keeps nothing from one
// run for the next.
type rowWrite func(ctx context.Context, in *engine.Resource) (wrote, error)

// txWrite is a rowWrite of the routes' resource, run in the application's
// transaction.
type txWrite func(ctx context.Context, tx *quarry.Tx) (wrote, error)

// rowTransact is a TransactFunc without its row type (untypedTransact).
type rowTransact struct {
	// rowType is the function's T, and source its own type, which Routes
	// names when T is not its resource's.
	rowType reflect.Type
	source  reflect.Type
	// run is the function, given write, req's under scope; nil for a nil
	// function.
	run func(ctx context.Context, req Request, scope quarry.Scope, write txWrite) error
}

// untypedTransact is fn without its row type.
func untypedTransact[T any](fn TransactFunc[T]) *rowTransact {
	untyped := &rowTransact{rowType: reflect.TypeFor[T](), source: reflect.TypeOf(fn)}
	if fn == nil {
		return untyped
	}
	untyped.run = func(ctx context.Context, req Request, scope quarry.Scope, write txWrite) error {
		typed := func(ctx context.Context, tx *quarry.Tx) (Written[T], error) {
			w, err := write(ctx, tx)
			if err != nil {
				return Written[T]{}, err
			}
			written := Written[T]{
				Operation: req.Operation, Scope: scope,
				Create: typedCreate[T](w.create), Update: typedUpdate[T](w.update), Delete: typedDelete[T](w.delete),
			}
			return written, nil
		}
		err := fn(ctx, req, typed)
		return err
	}
	return untyped
}

// write runs write, one of req's under scope: in the application's
// transaction (WithTransaction), or without one in a transaction of its own
// when it needs one, and on the table as it is otherwise.
func (r *routes) write(ctx context.Context, req Request, scope quarry.Scope, needsTx bool, write rowWrite) (wrote, error) {
	switch {
	case r.transact != nil:
		w, err := r.transacted(ctx, req, scope, write)
		return w, err
	case needsTx:
		w, err := r.transacting(ctx, write)
		return w, err
	}
	w, err := write(ctx, engine.Of(r.table))
	return w, err
}

// transacted runs write, one of req's under scope, in the transaction the
// application begins: what its last run wrote, once the application
// committed it.
func (r *routes) transacted(ctx context.Context, req Request, scope quarry.Scope, write rowWrite) (wrote, error) {
	var (
		last   wrote
		failed error
		ran    bool
	)
	err := r.transact(ctx, req, scope, func(ctx context.Context, tx *quarry.Tx) (wrote, error) {
		ran = true
		last, failed = r.undoable(ctx, tx, write)
		return last, failed
	})
	if err != nil {
		return wrote{}, err
	}
	if !ran {
		err = fmt.Errorf("exchange: %s: WithTransaction: the function returned without running the write", r.table.Name())
		return wrote{}, err
	}
	return last, failed
}

// undoable runs write in tx, the application's transaction, under one
// savepoint, so that a write that fails after its statement, as its row is
// tagged, keeps nothing though the application commits.
func (r *routes) undoable(ctx context.Context, tx *quarry.Tx, write rowWrite) (wrote, error) {
	if tx == nil {
		err := fmt.Errorf("exchange: %s: WithTransaction: the write was called with a nil transaction", r.table.Name())
		return wrote{}, err
	}
	in, err := bound(r.table, tx)
	if err != nil {
		return wrote{}, err
	}
	var last wrote
	err = in.Core.Atomically(ctx, func(ctx context.Context, core *engine.Core) error {
		w, writeErr := write(ctx, &engine.Resource{Core: core})
		last = w
		return writeErr
	})
	if err != nil {
		return wrote{}, err
	}
	return last, nil
}

// transacting runs write in a transaction of its own: what the run that
// committed wrote.
func (r *routes) transacting(ctx context.Context, write rowWrite) (wrote, error) {
	var last wrote
	err := r.table.Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
		in, err := bound(r.table, tx)
		if err != nil {
			return err
		}
		last, err = write(ctx, in)
		return err
	})
	if err != nil {
		return wrote{}, err
	}
	return last, nil
}

// bound is table's engine resource bound to tx, as quarry.Resource.In binds
// a resource.
func bound(table *quarry.Table, tx *quarry.Tx) (*engine.Resource, error) {
	scoped, err := engine.Of(table).Core.In((*engine.Tx)(tx))
	if err != nil {
		return nil, err
	}
	in := &engine.Resource{Core: scoped}
	return in, nil
}

// rowGuard holds the row of key under scope to the If-Match and
// If-None-Match of a request that writes it, by the tag tagger gives it.
type rowGuard struct {
	key           quarry.Key
	scope         quarry.Scope
	tagger        *rowTagger
	method        string
	preconditions preconditions
}

// newRowGuard is the rowGuard of req. A malformed field of either is E2067.
func newRowGuard(req Request, key quarry.Key, scope quarry.Scope, tagger *rowTagger) (rowGuard, error) {
	p, err := readPreconditions(req)
	if err != nil {
		return rowGuard{}, err
	}
	guard := rowGuard{key: key, scope: scope, tagger: tagger, method: req.Method, preconditions: p.ofRow()}
	return guard, nil
}

// compare reads the row on in under a lock and compares its tag, so no other
// writer changes it before the transaction ends. A request with neither
// field holds of any row, and nothing is read.
func (g rowGuard) compare(ctx context.Context, in *engine.Resource) error {
	if !g.preconditions.conditional() {
		return nil
	}
	err := compare(ctx, in, g.key, g.scope, g.tagger, g.method, g.preconditions)
	return err
}

// guarded is the write writing composes, held to the guard: by its own
// statement when the preconditions name one value of the row's columns, which
// writing is given to expect (rowTagger.expected), and otherwise by comparing
// the row first, the write expecting nothing.
func (g rowGuard) guarded(writing func(expect []quarry.Expectation) rowWrite) rowWrite {
	expectation, ok := g.tagger.expected(g.preconditions)
	if ok {
		write := writing([]quarry.Expectation{expectation})
		expecting := func(ctx context.Context, in *engine.Resource) (wrote, error) {
			w, err := write(ctx, in)
			if errors.Is(err, ErrPrecondition) {
				err = preconditionFailed(quarryerr.WithCause(err))
			}
			return w, err
		}
		return expecting
	}
	write := writing(nil)
	comparing := func(ctx context.Context, in *engine.Resource) (wrote, error) {
		err := g.compare(ctx, in)
		if err != nil {
			return wrote{}, err
		}
		w, err := write(ctx, in)
		return w, err
	}
	return comparing
}

// writeRow runs the write writing composes, of the row of key, held to req's
// preconditions (rowGuard.guarded): in a transaction when it compares the
// row's tag, and under a tagger, whose tag then names the state the write left
// and whose failure to name it undoes the write.
func (r *routes) writeRow(ctx context.Context, req Request, scope quarry.Scope, key quarry.Key, writing func(expect []quarry.Expectation) rowWrite) (wrote, error) {
	guard, err := newRowGuard(req, key, scope, r.tagger)
	if err != nil {
		return wrote{}, err
	}
	needsTx := r.tagger != nil || guard.preconditions.conditional()
	w, err := r.write(ctx, req, scope, needsTx, guard.guarded(writing))
	return w, err
}

// Conditional runs write, a one-row write of the row of key, for a handler
// of the application's own, in a transaction (quarry.Provider.Transact)
// under req's If-Match and If-None-Match. With either, it first reads the
// row with quarry.ForUpdate and what tagger reads, and holds the row's tag
// to them (the row's part alone of a tag a get sent with related rows,
// Tagger.Tag), so no other writer changes the row between the comparison
// and the write. A key the scope reaches no row with is quarry.ErrNotFound
// (404 E2101), as the request without its preconditions would be (RFC 9110
// §13.2.1); a precondition that does not hold is E2094 (ErrPrecondition),
// and nothing is written. Without a tagger the row has no tag, so If-Match
// holds only as "*" and If-None-Match fails only as "*". A malformed one of
// either is E2067, and a preference handling=strict refuses is E2102
// (CheckPreferences), before the transaction begins.
//
// write is given the transaction and res bound to it. What it writes, on
// in, on another resource bound to tx (quarry.Resource.In) or by a statement
// of the application's own (the provider's StatementsIn), commits together
// once it returns nil, and its error undoes all of it. Call Tag in it for
// the ETag of the row it leaves, and answer with Updated or Deleted. A
// provider that runs a transaction again after a serialization failure
// calls write again for each attempt, so it does nothing outside tx that
// another run would repeat.
func Conditional[T, R any](ctx context.Context, res *quarry.Resource[T], key quarry.Key, scope quarry.Scope, req Request, tagger Tagger[T],
	write func(ctx context.Context, tx *quarry.Tx, in *quarry.Resource[T]) (R, error),
) (R, error) {
	var none, out R
	err := CheckPreferences(req)
	if err != nil {
		return none, err
	}
	guard, err := newRowGuard(req, key, scope, untypedTagger(tagger))
	if err != nil {
		return none, err
	}
	err = res.Table().Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
		in, err := res.In(tx)
		if err != nil {
			return err
		}
		err = guard.compare(ctx, engine.Of(in.Table()))
		if err != nil {
			return err
		}
		out, err = write(ctx, tx, in)
		return err
	})
	if err != nil {
		return none, err
	}
	return out, nil
}
