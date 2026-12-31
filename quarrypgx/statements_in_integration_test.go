//go:build integration

package quarrypgx_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrypgx"
)

// The application's own statements, sent each way pgx.Tx sends one, read
// what quarry wrote in the transaction and are kept or undone with it.
func TestStatementsIn_SettleWithQuarrysWrites(t *testing.T) {
	for _, commits := range []bool{true, false} {
		name := "rolled back"
		if commits {
			name = "committed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := testContext(t)
			c := newCatalog(t)
			_, err := c.pool.Exec(ctx, `CREATE TABLE outbox (note text PRIMARY KEY)`)
			require.NoError(t, err)
			before := priceOf(t, ctx, c, "a")
			tx, err := c.products.Table().Provider().Begin(ctx)
			require.NoError(t, err)
			products, err := c.products.In(tx)
			require.NoError(t, err)
			_, err = products.Update(ctx, mergePatch(t, products, `{"price":7}`), quarry.ByID(c.ids["a"]), c.scopeA)
			require.NoError(t, err)

			statements, err := quarrypgx.StatementsIn(tx)
			require.NoError(t, err)
			_, isTx := statements.(pgx.Tx)
			assert.False(t, isTx, "the transaction is settled through its quarry.Tx")
			var price float64
			err = statements.QueryRow(ctx, `SELECT price FROM products WHERE id = $1`, c.ids["a"]).Scan(&price)
			require.NoError(t, err)
			assert.InDelta(t, 7, price, 0)
			_, err = statements.Exec(ctx, `INSERT INTO outbox VALUES ('exec')`)
			require.NoError(t, err)
			copied, err := statements.CopyFrom(ctx, pgx.Identifier{"outbox"}, []string{"note"}, pgx.CopyFromRows([][]any{{"copy"}}))
			require.NoError(t, err)
			assert.Equal(t, int64(1), copied)
			batch := &pgx.Batch{}
			batch.Queue(`INSERT INTO outbox VALUES ('batch')`)
			err = statements.SendBatch(ctx, batch).Close()
			require.NoError(t, err)
			rows, err := statements.Query(ctx, `SELECT note FROM outbox ORDER BY note`)
			require.NoError(t, err)
			notes, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, []string{"batch", "copy", "exec"}, notes)

			kept, want := 0, before
			settle := tx.Rollback
			if commits {
				kept, want = 3, 7
				settle = tx.Commit
			}
			err = settle(ctx)
			require.NoError(t, err)
			var sent int
			err = c.pool.QueryRow(ctx, `SELECT count(*) FROM outbox`).Scan(&sent)
			require.NoError(t, err)
			assert.Equal(t, kept, sent)
			assert.InDelta(t, want, priceOf(t, ctx, c, "a"), 0)
			_, err = statements.Exec(ctx, `INSERT INTO outbox VALUES ('later')`)
			require.ErrorIs(t, err, pgx.ErrTxClosed)
		})
	}
}
