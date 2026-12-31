package quarrycrdb

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/pgxconn"
)

// Statements sends the application's own statements in a transaction
// (StatementsIn), as pgx.Tx sends them. It holds what sqlc's generated New
// takes, its batches and copies included, and neither Commit nor Rollback:
// the transaction is settled through its quarry.Tx.
type Statements interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
	CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error)
}

// StatementsIn sends the application's own statements in tx, a transaction of
// this provider (quarry.Provider.Begin, quarry.Provider.Transact, Tx,
// FollowerRead), so that an outbox row or a query sqlc generated commits
// with what quarry writes in it. A statement that fails aborts the
// transaction: return its error, and Transact rolls back, and runs again
// when CockroachDB aborted it for a concurrent one (Retries), which its
// default isolation makes ordinary. CockroachDB refuses a write in a
// follower read. A transaction of another provider is
// quarry.ErrProviderMismatch.
func StatementsIn(tx *quarry.Tx) (Statements, error) {
	transport, err := (*engine.Tx)(tx).Transport(Name)
	if err != nil {
		return nil, err
	}
	follower, reads := transport.(readOnly)
	if reads {
		transport = follower.Tx
	}
	statements, ok := pgxconn.StatementsOf(transport)
	if !ok {
		err = fmt.Errorf("quarrycrdb: a %T transaction sends no statement of the application's", transport)
		return nil, err
	}
	return statements, nil
}
