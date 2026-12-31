package quarrysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// Statements sends the application's own statements in a transaction
// (StatementsIn), as *sql.Tx sends them. It is what sqlc's generated New
// takes, and holds neither Commit nor Rollback: the transaction is settled
// through its quarry.Tx.
type Statements interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// StatementsIn sends the application's own statements in tx, a transaction of
// this provider (quarry.Provider.Begin, quarry.Provider.Transact, Tx), so
// that an outbox row or a query sqlc generated commits with what quarry
// writes in it. A transaction of another provider is
// quarry.ErrProviderMismatch.
//
// Close the rows a statement prepared here reads before the transaction
// ends: the commit waits for them. Every other statement's rows it closes
// itself.
//
// A statement of the application's can end the transaction as one of
// quarry's can (quarry.ErrTransactionRolledBack). So once the application
// sends its own in a transaction, each write in it, and its Commit, first
// send a BEGIN, which SQLite refuses while the transaction is open: a driver
// that traces statements reports that refusal.
func StatementsIn(tx *quarry.Tx) (Statements, error) {
	transport, err := (*engine.Tx)(tx).Transport(Name)
	if err != nil {
		return nil, err
	}
	switch t := transport.(type) {
	case *ownTransaction:
		t.held.shared = true
		statements := unsettling{held: t.held, q: t.conn}
		return statements, nil
	case transaction:
		statements := unsettling{held: t.held, q: t.tx}
		return statements, nil
	}
	err = fmt.Errorf("quarrysql: a %T transaction sends no statement of the application's", transport)
	return nil, err
}

// unsettling is the Statements of the transaction held: q sends them, and
// held refuses them once the transaction has ended or settled.
type unsettling struct {
	held *held
	q    Statements
}

func (s unsettling) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	res, err := s.held.ExecContext(ctx, query, args...)
	err = s.held.failed(ctx, err)
	return res, err
}

func (s unsettling) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	if s.held.ended != nil {
		return nil, s.held.ended
	}
	stmt, err := s.q.PrepareContext(ctx, query)
	return stmt, err
}

func (s unsettling) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	rs, err := s.held.QueryContext(ctx, query, args...)
	err = s.held.failed(ctx, err)
	if err != nil {
		return nil, err
	}
	s.held.reads(rs.Close)
	return rs, nil
}

func (s unsettling) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if s.held.ended != nil {
		row := refusedRow(ctx, s.held.ended)
		return row
	}
	row := s.q.QueryRowContext(ctx, query, args...)
	err := s.held.failed(ctx, row.Err())
	if err != nil {
		row = refusedRow(ctx, err)
		return row
	}
	// Scan closes the row's result; one the application did not scan has no
	// other way to be closed.
	finish := func() error {
		err := row.Scan()
		return err
	}
	s.held.reads(finish)
	return row
}

// refusedRow is a row whose Err and Scan are err. database/sql makes a
// *sql.Row of a query alone, so it is one of a database that refuses its
// connection with err.
func refusedRow(ctx context.Context, err error) *sql.Row {
	refused := sql.OpenDB(refusal{err: err})
	// Close has no connection to fail on.
	defer func() { _ = refused.Close() }()
	row := refused.QueryRowContext(context.WithoutCancel(ctx), "")
	return row
}

// refusal is a driver.Connector that refuses every connection with err.
type refusal struct {
	err error
}

func (r refusal) Connect(context.Context) (driver.Conn, error) { return nil, r.err }

func (r refusal) Driver() driver.Driver { return nil }
