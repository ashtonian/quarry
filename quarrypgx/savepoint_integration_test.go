//go:build integration

package quarrypgx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
)

// A write within a write takes a savepoint of its own. One the database refuses is
// undone alone, and the outer write goes on. One that fails in Go once its
// savepoint is released cannot be undone alone: no later statement of the outer
// write runs, and its own savepoint undoes them both.
func TestSavepoint_OfAWriteWithinAWrite(t *testing.T) {
	errUnread := errors.New("the row cannot be read")
	readsNone := func(rows backend.Rows) error {
		for rows.Next() {
			t.Error("the refused write returned a row")
		}
		err := rows.Err()
		return err
	}
	tests := []struct {
		name string
		// inner is the inner write's statement, and read what reads its rows.
		inner string
		read  func(backend.Rows) error
		// kept are the rows the transaction keeps, and refused the SQLSTATE the
		// outer write's next statement is refused with, "" for none.
		kept    []string
		refused string
	}{
		{
			name:  "the database refuses the inner write",
			inner: `INSERT INTO nested_writes VALUES ('outer') RETURNING id`,
			read:  readsNone,
			kept:  []string{"after", "outer"},
		},
		{
			name:    "the inner write fails once its savepoint is released",
			inner:   `INSERT INTO nested_writes VALUES ('inner') RETURNING id`,
			read:    func(backend.Rows) error { return errUnread },
			refused: "25P02",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			c := newCatalog(t)
			_, err := c.pool.Exec(ctx, `CREATE TABLE nested_writes (id TEXT PRIMARY KEY)`)
			require.NoError(t, err)
			tx, err := c.pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			op := backend.NewObserving("provider", nil).Request("nested_writes", observe.OperationCreate)
			insert := func(id string) sqlexec.Step {
				step := sqlexec.Step{Name: observe.StageInsert, SQL: `INSERT INTO nested_writes VALUES ('` + id + `')`}
				return step
			}
			within := func(tx sqlexec.Conn, op backend.Request) error {
				last, ends := tx.(sqlexec.LastSender)
				require.True(t, ends)
				err := last.SendLast(ctx, op, sqlexec.Step{Name: observe.StageInsert, SQL: tt.inner, Read: tt.read})
				return err
			}

			transport := pgxconn.NewTx(tx, pgxconn.Config{Savepoint: "quarrypgx_update"})
			err = transport.Transact(ctx, op, time.Minute, nil, func(outer sqlexec.Conn, op backend.Request) error {
				err := outer.Send(ctx, op, insert("outer"))
				require.NoError(t, err)
				innerErr := outer.Transact(ctx, op, time.Minute, nil, within)
				require.Error(t, innerErr)
				err = outer.Send(ctx, op, insert("after"))
				return err
			})
			if tt.refused == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.refused)
			}
			require.NoError(t, tx.Commit(ctx), "the transaction is usable")
			rows, err := c.pool.Query(ctx, `SELECT id FROM nested_writes ORDER BY id`)
			require.NoError(t, err)
			defer rows.Close()
			var ids []string
			for rows.Next() {
				var id string
				require.NoError(t, rows.Scan(&id))
				ids = append(ids, id)
			}
			require.NoError(t, rows.Err())
			assert.Equal(t, tt.kept, ids)
		})
	}
}
