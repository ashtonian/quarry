//go:build integration

package quarrysql

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
)

// ownTransactions begin a transaction of each kind StatementsIn sends the
// application's statements in, on db, the provider's database.
func ownTransactions(provider *quarry.Provider, db *sql.DB) map[string]func(ctx context.Context) (*quarry.Tx, error) {
	kinds := map[string]func(ctx context.Context) (*quarry.Tx, error){
		"begun by the provider": provider.Begin,
		"the application's own": func(ctx context.Context) (*quarry.Tx, error) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			wrapped := Tx(tx)
			return wrapped, nil
		},
	}
	return kinds
}

// What the application leaves unread, rows it did not close and a row it did
// not scan, neither keeps the transaction from its commit nor the connection
// from the pool.
func TestStatementsIn_TheCommitClosesWhatIsLeftUnread(t *testing.T) {
	items, db := taggedItems(t) // one connection
	for name, begin := range ownTransactions(items.Table().Provider(), db) {
		t.Run(name, func(t *testing.T) {
			tx, err := begin(t.Context())
			require.NoError(t, err)
			statements, err := StatementsIn(tx)
			require.NoError(t, err)
			rows, err := statements.QueryContext(t.Context(), `SELECT id FROM tagged UNION ALL SELECT 'z'`) //nolint:rowserrcheck,sqlclosecheck // left open for the commit to close
			require.NoError(t, err)
			require.True(t, rows.Next())
			row := statements.QueryRowContext(t.Context(), `SELECT id FROM tagged`)
			require.NoError(t, row.Err())
			_, err = statements.ExecContext(t.Context(), `UPDATE tagged SET name = ? WHERE id = 'a'`, name)
			require.NoError(t, err)

			require.NoError(t, tx.Commit(t.Context()))
			assert.False(t, rows.Next(), "the commit closed the rows")
			assert.Equal(t, name, storedName(t, items), "the connection went back to the pool")
		})
	}
}

// A statement of the application's that ends the whole transaction is
// reported so by the statement itself, and by the next write and the commit
// when it was one prepared, whose failure quarry does not see. Nothing is
// kept.
func TestStatementsIn_AStatementThatEndsTheTransaction(t *testing.T) {
	items, db := taggedItems(t) // one connection
	_, err := db.ExecContext(t.Context(), `CREATE TRIGGER tagged_refused BEFORE UPDATE OF name ON tagged
		WHEN NEW.name = 'refused' BEGIN SELECT RAISE(ROLLBACK, 'the name is refused'); END`)
	require.NoError(t, err)
	const refused = `UPDATE tagged SET name = 'refused' WHERE id = 'a' RETURNING name`
	sends := []struct {
		name string
		send func(ctx context.Context, statements Statements) error
		// unseen is a failure quarry does not see as it happens.
		unseen bool
	}{
		{name: "sent", send: func(ctx context.Context, statements Statements) error {
			_, err := statements.ExecContext(ctx, refused)
			return err
		}},
		{name: "querying rows", send: func(ctx context.Context, statements Statements) error {
			rows, err := statements.QueryContext(ctx, refused)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
			}
			err = rows.Err()
			return err
		}},
		{name: "querying a row", send: func(ctx context.Context, statements Statements) error {
			var name string
			err := statements.QueryRowContext(ctx, refused).Scan(&name)
			return err
		}},
		{name: "prepared", unseen: true, send: func(ctx context.Context, statements Statements) error {
			stmt, err := statements.PrepareContext(ctx, refused)
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Close() }()
			_, err = stmt.ExecContext(ctx)
			return err
		}},
	}
	for kind, begin := range ownTransactions(items.Table().Provider(), db) {
		for _, tt := range sends {
			for _, writes := range []bool{true, false} {
				name := kind + ", " + tt.name + ", then the commit"
				if writes {
					name = kind + ", " + tt.name + ", then a write"
				}
				t.Run(name, func(t *testing.T) {
					ctx := t.Context()
					tx, err := begin(ctx)
					require.NoError(t, err)
					statements, err := StatementsIn(tx)
					require.NoError(t, err)
					_, err = statements.ExecContext(ctx, `UPDATE tagged SET name = 'kept' WHERE id = 'a'`)
					require.NoError(t, err)

					err = tt.send(ctx, statements)
					require.ErrorContains(t, err, "the name is refused")
					if !tt.unseen {
						require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
						_, err = statements.ExecContext(ctx, `UPDATE tagged SET name = 'later' WHERE id = 'a'`)
						require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					}
					if writes {
						scoped, err := items.In(tx)
						require.NoError(t, err)
						_, err = scoped.Update(ctx, rename(t, scoped, "later"), quarry.ByID("a"), quarry.Scope{})
						require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					}
					require.ErrorIs(t, tx.Commit(ctx), quarry.ErrTransactionRolledBack)
					assert.Equal(t, "one", storedName(t, items))
				})
			}
		}
	}
}

// Once the transaction is settled it takes no statement, sent any way.
func TestStatementsIn_ASettledTransactionTakesNone(t *testing.T) {
	items, db := taggedItems(t) // one connection
	for name, begin := range ownTransactions(items.Table().Provider(), db) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			tx, err := begin(ctx)
			require.NoError(t, err)
			statements, err := StatementsIn(tx)
			require.NoError(t, err)
			require.NoError(t, tx.Rollback(ctx))

			const read = `SELECT name FROM tagged`
			_, err = statements.ExecContext(ctx, `UPDATE tagged SET name = 'later'`)
			require.ErrorIs(t, err, sql.ErrTxDone)
			_, err = statements.PrepareContext(ctx, read) //nolint:sqlclosecheck // refused, so it returns no statement
			require.ErrorIs(t, err, sql.ErrTxDone)
			_, err = statements.QueryContext(ctx, read) //nolint:rowserrcheck,sqlclosecheck // refused, so it returns no rows
			require.ErrorIs(t, err, sql.ErrTxDone)
			var stored string
			err = statements.QueryRowContext(ctx, read).Scan(&stored)
			require.ErrorIs(t, err, sql.ErrTxDone)
			assert.Equal(t, "one", storedName(t, items))
		})
	}
}
