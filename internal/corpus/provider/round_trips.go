//go:build integration

package provider

import (
	"context"
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// writesTakeTheRoundTripsOfTheirStatements: outside a caller's transaction a
// write's BEGIN goes with its first statement and its COMMIT with its last, so
// a write of one statement is one round trip and one of several is as many as
// its statements are sent in, each counted on the wire on a connection that has
// prepared them.
func writesTakeTheRoundTripsOfTheirStatements(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		wire := &dbtest.Wire{}
		seeded, db := kit.OpenExec(t, b.With(kit.Wired(wire), kit.OnePooledConnection()))
		dbtest.Exec(t, db, `CREATE TABLE wire_rows (id TEXT PRIMARY KEY)`)
		p := seeded.Table().Provider()
		r := quarry.MustNew[quarrytest.ExecItem](p, "exec_items", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.VersionColumn("version"), quarry.ClientKeys())
		ctx := t.Context()
		require.NoError(t, p.Check(ctx))
		scope := kit.ExecScope()

		create := func(t *testing.T, tags []string, ids ...string) {
			t.Helper()
			rows := make([]*quarry.CreateRequest, len(ids))
			for i, id := range ids {
				row, err := r.ServerCreate(quarrytest.ExecItem{ID: id, Name: id, Tags: tags})
				require.NoError(t, err)
				rows[i] = row
			}
			_, err := r.Create(ctx, rows, scope)
			require.NoError(t, err)
		}
		update := func(t *testing.T, patch string, target quarry.Target, opts ...quarry.UpdateOption) {
			t.Helper()
			parsed, err := r.Table().ParseMergePatch([]byte(patch))
			require.NoError(t, err)
			res, err := r.Update(ctx, parsed, target, scope, opts...)
			require.NoError(t, err)
			require.NotEmpty(t, res.Changed)
		}
		drop := func(t *testing.T, id string, opts ...quarry.DeleteOption) {
			t.Helper()
			res, err := r.Delete(ctx, quarry.ByID(id), scope, opts...)
			require.NoError(t, err)
			require.Len(t, res.Deleted, 1)
		}
		for _, tt := range []struct {
			name string
			// ready prepares the row the write named by id writes.
			ready func(t *testing.T, id string)
			write func(t *testing.T, id string)
			want  int
		}{
			{"a create of one row", nil, func(t *testing.T, id string) { create(t, nil, id) }, 1},
			{"a create of several rows", nil, func(t *testing.T, id string) { create(t, nil, id, id+"b", id+"c") }, 1},
			{
				"a create with relations, whose pairs hold the keys it returned", nil,
				func(t *testing.T, id string) { create(t, []string{"red"}, id) }, 2,
			},
			{
				"an update", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) { update(t, `{"name":"renamed"}`, quarry.ByID(id)) }, 1,
			},
			{
				"an update that expects a value", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) {
					update(t, `{"name":"renamed"}`, quarry.ByID(id), quarry.Expect("name", id))
				}, 1,
			},
			{
				"an update that reads its rows first", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) {
					update(t, `{"name":"renamed"}`, quarry.ByID(id), quarry.SkipUnchanged())
				}, 1,
			},
			{
				"an update of a relation", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) { update(t, `{"name":"renamed","tags":["blue"]}`, quarry.ByID(id)) }, 2,
			},
			{
				"a batch", func(t *testing.T, id string) { create(t, nil, id, id+"b") },
				func(t *testing.T, id string) {
					parsed, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
					require.NoError(t, err)
					rows := []quarry.RowUpdate{{Key: quarry.Key{id}, Patch: parsed}, {Key: quarry.Key{id + "b"}, Patch: parsed}}
					_, err = r.UpdateBatch(ctx, rows, scope)
					require.NoError(t, err)
				}, 2,
			},
			{
				"a soft delete", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) { drop(t, id) }, 1,
			},
			{
				"a restore, which reads its rows first", func(t *testing.T, id string) { create(t, nil, id); drop(t, id) },
				func(t *testing.T, id string) {
					_, err := r.Restore(ctx, quarry.ByID(id), scope)
					require.NoError(t, err)
				}, 1,
			},
		} {
			t.Run(tt.name, func(t *testing.T) {
				var trips int
				// The first run has the connection prepare the statements.
				for run := range 2 {
					id := tt.name + strconv.Itoa(run)
					if tt.ready != nil {
						tt.ready(t, id)
					}
					trips = wire.Trips(func() { tt.write(t, id) })
				}
				assert.Equal(t, tt.want, trips)
			})
		}

		t.Run("a hard delete", func(t *testing.T) {
			bare := quarry.MustNew[wireRow](p, "wire_rows", quarry.ClientKeys())
			require.NoError(t, p.Check(ctx))
			var trips int
			for run := range 2 {
				row, err := bare.ServerCreate(wireRow{ID: strconv.Itoa(run)})
				require.NoError(t, err)
				_, err = bare.Create(ctx, []*quarry.CreateRequest{row}, quarry.Scope{})
				require.NoError(t, err)
				trips = wire.Trips(func() {
					_, err = bare.Delete(ctx, quarry.ByID(strconv.Itoa(run)), quarry.Scope{}, quarry.Hard())
					require.NoError(t, err)
				})
			}
			assert.Equal(t, 1, trips)
		})
	})
}

// wireRow is a row without relations, so a hard delete of one is one statement.
type wireRow struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// aWriteOfOneBatchReportsWhatItLeft: a write whose COMMIT was sent with its
// statement is undone, and says so, when its context ends while the statement
// waits; when the database's answer is lost, it may have been kept, and says
// that (quarry.ErrCommitUnknown), and no provider runs it again.
func aWriteOfOneBatchReportsWhatItLeft(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		const settle = 500 * time.Millisecond
		open := func(t *testing.T) (*quarry.Resource[quarrytest.ExecItem], *sql.DB, *dbtest.Wire) {
			t.Helper()
			wire := &dbtest.Wire{}
			p, db := b.With(kit.Wired(wire)).OpenSettling(t, settle)
			dbtest.Exec(t, db, kit.ExecFixture(b.ColumnType(core.TypeInfo{Type: core.FieldTypeTimestamp}))...)
			r := quarrytest.ExecItems(p)
			require.NoError(t, p.Check(t.Context()))
			return r, db, wire
		}
		rename := func(ctx context.Context, t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) error {
			t.Helper()
			renaming, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
			require.NoError(t, err)
			_, err = r.Update(ctx, renaming, quarry.ByID("e1"), kit.ExecScope(), quarry.Increment("version"))
			return err
		}
		// blocked renames e1 while another transaction holds its row, and
		// returns the rename's error once its context was canceled as it
		// waited. meanwhile runs just before, and what it returns once the
		// rename has, ahead of the other transaction's end.
		blocked := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], db *sql.DB, meanwhile func() (restore func())) error {
			t.Helper()
			holder, err := db.BeginTx(t.Context(), nil)
			require.NoError(t, err)
			defer func() { _ = holder.Rollback() }()
			_, err = holder.ExecContext(t.Context(), `UPDATE exec_items SET name = name WHERE id = 'e1'`)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			renamed := make(chan error, 1)
			go func() { renamed <- rename(ctx, t, r) }()
			kit.AwaitRowLockWaiter(t, b, db, "exec_items")
			restore := meanwhile()
			defer restore()
			cancel()
			err = <-renamed
			return err
		}

		t.Run("canceled as its statement waits", func(t *testing.T) {
			r, db, _ := open(t)
			answered := func() {}
			err := blocked(t, r, db, func() func() { return answered })
			require.ErrorIs(t, err, context.Canceled)
			require.NotErrorIs(t, err, quarry.ErrCommitUnknown)
			assert.Equal(t, []string{"one"}, kit.ColumnOf(t, b, db, "exec_items", "name", "id", "e1"))

			require.NoError(t, rename(t.Context(), t, r), "the next write is served")
			assert.Equal(t, []string{"2"}, kit.ColumnOf(t, b, db, "exec_items", "version", "id", "e1"))
		})

		t.Run("canceled, and not answered within the settle timeout", func(t *testing.T) {
			r, db, wire := open(t)
			err := blocked(t, r, db, wire.Silence)
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorIs(t, err, quarry.ErrCommitUnknown)

			require.NoError(t, rename(t.Context(), t, r), "the next write is served")
		})

		t.Run("its answer lost with the connection", func(t *testing.T) {
			r, db, wire := open(t)
			require.NoError(t, rename(t.Context(), t, r), "the connection prepares the statement")
			wire.Cut()
			err := rename(t.Context(), t, r)
			require.ErrorIs(t, err, quarry.ErrCommitUnknown)
			assert.Equal(t, []string{"3"}, kit.ColumnOf(t, b, db, "exec_items", "version", "id", "e1"), "kept, and run once")
		})
	})
}
