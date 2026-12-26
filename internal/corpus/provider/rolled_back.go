//go:build integration

package provider

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
)

// rolledWidget is a row of rb_widgets, whose triggers end the transaction of
// a write that names a row boom, or deletes w2.
type rolledWidget struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,sort,patch"`
}

func openRolledWidgets(t *testing.T, b kit.SQLBackend) (*quarry.Resource[rolledWidget], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	dbtest.Exec(t, db,
		`CREATE TABLE rb_widgets (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`INSERT INTO rb_widgets VALUES ('w1', 'alpha'), ('w2', 'beta'), ('w3', 'gamma')`,
		`CREATE TRIGGER rb_insert BEFORE INSERT ON rb_widgets WHEN NEW.name = 'boom' BEGIN SELECT RAISE(ROLLBACK, 'boom'); END`,
		`CREATE TRIGGER rb_update BEFORE UPDATE ON rb_widgets WHEN NEW.name = 'boom' BEGIN SELECT RAISE(ROLLBACK, 'boom'); END`,
		`CREATE TRIGGER rb_delete BEFORE DELETE ON rb_widgets WHEN OLD.id = 'w2' BEGIN SELECT RAISE(ROLLBACK, 'boom'); END`,
	)
	widgets := quarry.MustNew[rolledWidget](p, "rb_widgets")
	return widgets, db
}

// rolledRequest is a request of rb_widgets in a transaction.
type rolledRequest struct {
	name string
	run  func(ctx context.Context, in *quarry.Resource[rolledWidget]) error
}

func renameRolled(id, name string) func(context.Context, *quarry.Resource[rolledWidget]) error {
	request := func(ctx context.Context, in *quarry.Resource[rolledWidget]) error {
		p, err := in.Table().ParseMergePatch([]byte(`{"name":"` + name + `"}`))
		if err != nil {
			return err
		}
		_, err = in.Update(ctx, p, quarry.ByID(id), quarry.Scope{})
		return err
	}
	return request
}

func replaceRolled(id, name string) func(context.Context, *quarry.Resource[rolledWidget]) error {
	request := func(ctx context.Context, in *quarry.Resource[rolledWidget]) error {
		req, err := in.ServerReplace(rolledWidget{ID: id, Name: name})
		if err != nil {
			return err
		}
		_, err = in.Replace(ctx, req, quarry.Key{id}, quarry.Scope{})
		return err
	}
	return request
}

func createRolled(id, name string, opts ...quarry.CreateOption) func(context.Context, *quarry.Resource[rolledWidget]) error {
	request := func(ctx context.Context, in *quarry.Resource[rolledWidget]) error {
		req, err := in.ServerCreate(rolledWidget{ID: id, Name: name})
		if err != nil {
			return err
		}
		_, err = in.Create(ctx, []*quarry.CreateRequest{req}, quarry.Scope{}, opts...)
		return err
	}
	return request
}

func deleteRolled(id string) func(context.Context, *quarry.Resource[rolledWidget]) error {
	request := func(ctx context.Context, in *quarry.Resource[rolledWidget]) error {
		_, err := in.Delete(ctx, quarry.ByID(id), quarry.Scope{})
		return err
	}
	return request
}

func getRolled(ctx context.Context, in *quarry.Resource[rolledWidget]) error {
	_, err := in.Get(ctx, nil, quarry.Key{"w1"}, quarry.Scope{})
	return err
}

// ending are the writes that end their transaction, one of each kind.
func ending() []rolledRequest {
	merge := quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting())
	writes := []rolledRequest{
		{"an update", renameRolled("w2", "boom")},
		{"a replace", replaceRolled("w2", "boom")},
		{"a create", createRolled("w4", "boom")},
		{"an upsert", createRolled("w2", "boom", merge)},
		{"a delete", deleteRolled("w2")},
	}
	return writes
}

// refusedOnceEnded runs a request of each kind in a transaction that has
// ended: each fails with the error that says so, naming cause.
func refusedOnceEnded(ctx context.Context, t *testing.T, in *quarry.Resource[rolledWidget], cause string) {
	t.Helper()
	merge := quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting())
	later := []rolledRequest{
		{"a get", getRolled},
		{"an update", renameRolled("w3", "third")},
		{"a replace", replaceRolled("w3", "third")},
		{"a create", createRolled("w5", "fifth")},
		{"an upsert", createRolled("w3", "third", merge)},
		{"a delete", deleteRolled("w3")},
	}
	for _, request := range later {
		err := request.run(ctx, in)
		require.ErrorIs(t, err, quarry.ErrTransactionRolledBack, request.name)
		require.ErrorContains(t, err, cause, request.name)
	}
}

// aTransactionTheDatabaseEndedTakesNoMoreStatements: a statement that ends
// the whole transaction, as a trigger's RAISE(ROLLBACK) does, leaves the
// connection outside any, where a later statement would be kept on its own.
// Every later request in it, and its commit, fail with
// quarry.ErrTransactionRolledBack instead, the statement's failure its
// cause, and nothing is kept.
//
// SQLite alone has the case. On PostgreSQL and CockroachDB a statement that
// fails leaves its transaction open: aborted, it refuses every statement
// (SQLSTATE 25P02) until it is rolled back, to a savepoint or whole, and no
// trigger or function a statement calls can end it.
func aTransactionTheDatabaseEndedTakesNoMoreStatements(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		seeded := [][]any{{"w1", "alpha"}, {"w2", "beta"}, {"w3", "gamma"}}
		for _, failing := range ending() {
			for name, answer := range map[string]func(error) error{
				"the function returns the error": func(err error) error { return err },
				"the function returns nil":       func(error) error { return nil },
			} {
				t.Run(failing.name+", "+name, func(t *testing.T) {
					r, db := openRolledWidgets(t, b)
					runs := 0
					err := r.Table().Provider().Transact(t.Context(), func(ctx context.Context, tx *quarry.Tx) error {
						runs++
						in, err := r.In(tx)
						require.NoError(t, err)
						err = renameRolled("w1", "first")(ctx, in)
						require.NoError(t, err)
						failed := failing.run(ctx, in)
						require.ErrorIs(t, failed, quarry.ErrTransactionRolledBack)
						require.ErrorContains(t, failed, "boom")
						assert.NotContains(t, failed.Error(), "savepoint", "nothing is left to undo")
						refusedOnceEnded(ctx, t, in, "boom")
						answered := answer(failed)
						return answered
					})
					require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					require.ErrorContains(t, err, "boom")
					assert.Equal(t, 1, runs)
					assert.ElementsMatch(t, seeded, b.TableRows(t, db, "rb_widgets", "id", "name"))
					err = renameRolled("w1", "after")(t.Context(), r)
					require.NoError(t, err, "the provider serves the next write")
				})
			}

			t.Run(failing.name+", in the application's own transaction", func(t *testing.T) {
				r, db := openRolledWidgets(t, b)
				callerTx(t, b, db, func(tx *quarry.Tx, _ inTx) {
					in, err := r.In(tx)
					require.NoError(t, err)
					err = renameRolled("w1", "first")(t.Context(), in)
					require.NoError(t, err)
					err = failing.run(t.Context(), in)
					require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					refusedOnceEnded(t.Context(), t, in, "boom")
					err = tx.Commit(t.Context())
					require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					require.ErrorContains(t, err, "boom")
				})
				assert.ElementsMatch(t, seeded, b.TableRows(t, db, "rb_widgets", "id", "name"))
			})
		}

		t.Run("rolled back once it has ended", func(t *testing.T) {
			r, db := openRolledWidgets(t, b)
			tx, err := r.Table().Provider().Begin(t.Context())
			require.NoError(t, err)
			in, err := r.In(tx)
			require.NoError(t, err)
			err = deleteRolled("w2")(t.Context(), in)
			require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
			require.NoError(t, tx.Rollback(t.Context()), "nothing is left to roll back")
			assert.ElementsMatch(t, seeded, b.TableRows(t, db, "rb_widgets", "id", "name"))
		})

		// A statement the application sends in its own transaction fails
		// outside quarry's sight.
		t.Run("ended by the application's own statement", func(t *testing.T) {
			for name, write := range map[string]func(context.Context, *quarry.Resource[rolledWidget]) error{
				"then a write":         renameRolled("w3", "third"),
				"then the commit only": nil,
			} {
				t.Run(name, func(t *testing.T) {
					r, db := openRolledWidgets(t, b)
					callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
						in, err := r.In(tx)
						require.NoError(t, err)
						_, err = x.query(`UPDATE rb_widgets SET name = 'boom' WHERE id = 'w2' RETURNING id`)
						require.ErrorContains(t, err, "boom")
						if write != nil {
							err = write(t.Context(), in)
							require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
						}
						err = tx.Commit(t.Context())
						require.ErrorIs(t, err, quarry.ErrTransactionRolledBack)
					})
					assert.ElementsMatch(t, seeded, b.TableRows(t, db, "rb_widgets", "id", "name"))
				})
			}
		})
	})
}
