//go:build integration

package quarrysql_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarrysql"
)

// shelfRow is a row of shelves, which books reference.
type shelfRow struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// SQLite checks a deferred foreign key at the COMMIT, and its violation is
// the error a statement's is, whoever holds the transaction. SQLite names
// neither the constraint nor a table, so only a write's own transaction
// names one: its resource's.
func TestCommit_ADeferredForeignKeyRefuses(t *testing.T) {
	db := quarrysql.HookedFileDB(t, databaseFile(t)+"?_pragma=foreign_keys(1)", 1)
	dbtest.Exec(t, db,
		`CREATE TABLE shelves (id TEXT PRIMARY KEY NOT NULL)`,
		`CREATE TABLE books (id TEXT PRIMARY KEY NOT NULL, shelf_id TEXT NOT NULL REFERENCES shelves (id) DEFERRABLE INITIALLY DEFERRED)`,
		`INSERT INTO shelves VALUES ('s1')`,
		`INSERT INTO books VALUES ('b1', 's1')`,
	)
	provider, err := quarrysql.New(t.Context(), db)
	require.NoError(t, err)
	shelves := quarry.MustNew[shelfRow](provider, "shelves", quarry.ClientKeys())
	require.NoError(t, provider.Check(t.Context()))
	deleteIn := func(ctx context.Context, tx *quarry.Tx) error {
		inTx, deleteErr := shelves.In(tx)
		if deleteErr != nil {
			return deleteErr
		}
		_, deleteErr = inTx.Delete(ctx, quarry.ByID("s1"), quarry.Scope{})
		return deleteErr
	}
	for _, tt := range []struct {
		name, table string
		run         func(ctx context.Context) error
	}{
		{name: "a write's own", table: "shelves", run: func(ctx context.Context) error {
			_, runErr := shelves.Delete(ctx, quarry.ByID("s1"), quarry.Scope{})
			return runErr
		}},
		{name: "the provider's, held by the caller", run: func(ctx context.Context) error {
			runErr := provider.Transact(ctx, deleteIn)
			return runErr
		}},
		{name: "the application's", run: func(ctx context.Context) error {
			own, runErr := db.BeginTx(ctx, nil)
			require.NoError(t, runErr)
			tx := quarrysql.Tx(own)
			runErr = deleteIn(ctx, tx)
			require.NoError(t, runErr)
			runErr = tx.Commit(ctx)
			return runErr
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run(t.Context())
			violated, ok := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, quarryerr.ConstraintReference, violated.Kind)
			assert.Equal(t, tt.table, violated.Table)
			assert.Equal(t, -1, violated.Index)
			statement, ok := errors.AsType[*quarryerr.StatementError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, string(observe.StageCommit), statement.Statement)
			var stored int
			err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM shelves`).Scan(&stored)
			require.NoError(t, err)
			assert.Equal(t, 1, stored)
		})
	}
}
