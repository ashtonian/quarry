package pgxconn

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashtonian/quarry/internal/sqlexec"
)

// Statements sends an application's own statements in a transaction
// (quarrypgx.Statements, quarrycrdb.Statements): the methods of pgx.Tx that
// send one, and none that settles it.
type Statements interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
	CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error)
}

// unsettling is a pgx.Tx as its Statements alone, so no assertion reaches
// the Commit and Rollback quarry settles the transaction by.
type unsettling struct {
	Statements
}

// StatementsOf is the Statements of tx; false for a transaction this
// package did not begin or wrap.
func StatementsOf(tx sqlexec.Tx) (Statements, bool) {
	t, ok := tx.(transaction)
	if !ok {
		return nil, false
	}
	statements := unsettling{Statements: t.tx}
	return statements, true
}
