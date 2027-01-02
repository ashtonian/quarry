//go:build integration

package provider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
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
				"a create with relations", nil,
				func(t *testing.T, id string) { create(t, []string{"red"}, id) }, 1,
			},
			{
				"a create of several rows with relations", nil,
				func(t *testing.T, id string) { create(t, []string{"red"}, id, id+"b", id+"c") }, 1,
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
				func(t *testing.T, id string) { update(t, `{"name":"renamed","tags":["blue"]}`, quarry.ByID(id)) }, 1,
			},
			{
				"an update of a relation alone", func(t *testing.T, id string) { create(t, nil, id) },
				func(t *testing.T, id string) { update(t, `{"tags":["blue"]}`, quarry.ByID(id)) }, 1,
			},
			{
				"an update of several rows and a relation, that skips unchanged rows",
				func(t *testing.T, id string) { create(t, nil, id, id+"b") },
				func(t *testing.T, id string) {
					update(t, `{"name":"renamed","tags":["blue"]}`, quarry.ByKeys(quarry.Key{id}, quarry.Key{id + "b"}), quarry.SkipUnchanged())
				}, 1,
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

// requestsPastThePingThreshold: a request whose connection sat idle past the time
// the pool pings at takes one more round trip than it does on one just used, and
// one however many statements it sends.
func requestsPastThePingThreshold(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		ctx := t.Context()
		scope := kit.ExecScope()
		requests := map[string]func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]){
			"a list": func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				t.Helper()
				page, err := r.List(ctx, nil, scope)
				require.NoError(t, err)
				require.NotEmpty(t, page.Items)
			},
			"an update that reads its rows first": func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				t.Helper()
				parsed, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
				require.NoError(t, err)
				_, err = r.Update(ctx, parsed, quarry.ByID("e1"), scope, quarry.SkipUnchanged())
				require.NoError(t, err)
			},
		}
		// costs are the round trips of each request on a connection that has prepared
		// its statements, in a pool that pings one idle for longer than threshold.
		costs := func(t *testing.T, threshold time.Duration) map[string]int {
			t.Helper()
			wire := &dbtest.Wire{}
			r, _ := kit.OpenExec(t, b.With(kit.Wired(wire), kit.OnePooledConnection(), kit.PingingIdle(threshold)))
			trips := map[string]int{}
			for name, request := range requests {
				request(t, r)
				trips[name] = wire.Trips(func() { request(t, r) })
			}
			return trips
		}
		assert.Equal(t, map[string]int{"a list": 1, "an update that reads its rows first": 1}, costs(t, time.Hour), "on a connection just used")
		assert.Equal(t, map[string]int{"a list": 2, "an update that reads its rows first": 2}, costs(t, time.Nanosecond), "on one idle past the threshold")
	})
}

// upsertsOfRelations: an upsert whose rows each set a relation writes the pairs of
// those that are there in statements of them all, so neither its statements nor,
// on the providers over a wire, its round trips grow with its rows. It stamps the
// rows whose pairs moved and no other, and names the row of a pair the database
// refuses.
func upsertsOfRelations(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		wire, recorder := &dbtest.Wire{}, &kit.StageRecorder{}
		if b.PostgresFamily() {
			b = b.With(kit.Wired(wire), kit.OnePooledConnection())
		}
		seeded, db := kit.OpenExec(t, b.With(kit.Observing(recorder)))
		dbtest.Exec(t, db, "CREATE UNIQUE INDEX exec_items_name ON exec_items (tenant_id, name)")
		p := seeded.Table().Provider()
		r := quarry.MustNew[quarrytest.ExecItem](p, "exec_items", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.VersionColumn("version"), quarry.ClientKeys(), quarry.Unique("exec_items_name", "tenant_id", "name"))
		require.NoError(t, p.Check(t.Context()))
		scope := kit.ExecScope()
		merge := quarry.OnConflict("exec_items_name", quarry.MergeExisting())
		// rows are n create bodies, each of a key and name of its own and the tags of
		// its place.
		rows := func(t *testing.T, prefix string, n int, tags func(i int) []string) []*quarry.CreateRequest {
			t.Helper()
			bodies := make([]string, n)
			for i := range bodies {
				held, err := json.Marshal(tags(i))
				require.NoError(t, err)
				id := fmt.Sprintf("%s%03d", prefix, i)
				bodies[i] = fmt.Sprintf(`{"id":%q,"name":%q,"tags":%s}`, id, id, held)
			}
			reqs, err := r.Table().ParseCreateBatch([]byte("[" + strings.Join(bodies, ",") + "]"))
			require.NoError(t, err)
			return reqs
		}
		all := func(tags ...string) func(int) []string {
			held := func(int) []string { return tags }
			return held
		}

		t.Run("statements and round trips", func(t *testing.T) {
			type cost struct {
				statements, trips int
			}
			costs := map[int]cost{}
			for _, n := range []int{1, 100} {
				prefix := "grows" + strconv.Itoa(n) + "-"
				_, err := r.Create(t.Context(), rows(t, prefix, n, all("red")), scope)
				require.NoError(t, err)
				// The first has the connection prepare the statements.
				for _, tag := range []string{"blue", "red"} {
					recorder.Take(t)
					var res quarry.CreateResult[quarrytest.ExecItem]
					trips := wire.Trips(func() { res, err = r.Create(t.Context(), rows(t, prefix, n, all(tag)), scope, merge) })
					require.NoError(t, err)
					require.Len(t, res.Updated, n)
					require.Equal(t, int64(2*n), res.RelationRows, "a pair removed and one written for each row")
					costs[n] = cost{statements: len(recorder.Take(t)), trips: trips}
				}
			}
			assert.Equal(t, costs[1], costs[100])
		})

		t.Run("each row has its own pairs, and is stamped once they move", func(t *testing.T) {
			tags := [][]string{{"red"}, {"red", "blue"}, {}, {"blue"}}
			_, err := r.Create(t.Context(), rows(t, "own", len(tags), all("red")), scope)
			require.NoError(t, err)
			each := func(i int) []string {
				held := tags[i]
				return held
			}
			res, err := r.Create(t.Context(), rows(t, "own", len(tags), each), scope, merge)
			require.NoError(t, err)
			assert.Equal(t, []int{1, 2, 3}, res.Indexes.Updated)
			assert.Equal(t, []int{0}, res.Indexes.Existing, "its pairs are as they were")
			for i, want := range tags {
				id := fmt.Sprintf("own%03d", i)
				assert.ElementsMatch(t, want, kit.ColumnOf(t, b, db, "exec_tags", "tag_id", "item_id", id), id)
				row, err := r.Get(t.Context(), nil, quarry.Key{id}, scope)
				require.NoError(t, err)
				stamped := int64(1)
				if i > 0 {
					stamped = 2
				}
				assert.Equal(t, stamped, row.Item.Version, id)
			}
		})

		t.Run("a pair the database refuses", func(t *testing.T) {
			_, err := r.Create(t.Context(), rows(t, "bad", 1, all("red")), scope)
			require.NoError(t, err)
			mixed := slices.Concat(rows(t, "new", 2, all("blue")), rows(t, "bad", 1, all("forbidden")))
			_, err = r.Create(t.Context(), mixed, scope, merge)
			failed, ok := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, 2, failed.Index, "the row among those given, two of them new")
			assert.Equal(t, []string{"red"}, kit.ColumnOf(t, b, db, "exec_tags", "tag_id", "item_id", "bad000"), "nothing is kept")
			assert.Empty(t, kit.ColumnOf(t, b, db, "exec_tags", "tag_id", "item_id", "new000"))
		})
	})
}

// writesInACallersTransaction: on the providers over a wire, a write in a
// transaction the application began takes the round trips of its own statements,
// its savepoint and the release sent with them, once the connection has prepared
// those. One the database refuses, as it prepares a statement or as it runs one,
// leaves the transaction usable, holding what was written before it, and so does
// one that is not as the write expects.
func writesInACallersTransaction(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		ctx := t.Context()
		wire := &dbtest.Wire{}
		p, db := b.With(kit.Wired(wire)).Open(t)
		dbtest.Exec(t, db, kit.ExecFixture(b.ColumnType(core.TypeInfo{Type: core.FieldTypeTimestamp}))...)
		r := quarry.MustNew[quarrytest.ExecItem](p, "exec_items", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.VersionColumn("version"), quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		scope := kit.ExecScope()
		within := func(t *testing.T, run func(in *quarry.Resource[quarrytest.ExecItem])) {
			t.Helper()
			tx, err := p.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			in, err := r.In(tx)
			require.NoError(t, err)
			run(in)
			require.NoError(t, tx.Commit(ctx), "the transaction is usable")
		}
		name := func(t *testing.T, id string) string {
			t.Helper()
			row, err := r.Get(ctx, nil, quarry.Key{id}, scope)
			require.NoError(t, err)
			return row.Item.Name
		}
		update := func(in *quarry.Resource[quarrytest.ExecItem], body, id string, opts ...quarry.UpdateOption) error {
			parsed, err := r.Table().ParseMergePatch([]byte(body))
			require.NoError(t, err)
			_, err = in.Update(ctx, parsed, quarry.ByID(id), scope, opts...)
			return err
		}

		t.Run("round trips", func(t *testing.T) {
			within(t, func(in *quarry.Resource[quarrytest.ExecItem]) {
				for range 2 { // has the connection prepare the statement, then the SAVEPOINT
					require.NoError(t, update(in, `{"name":"first"}`, "e1"))
				}
				trips := wire.Trips(func() { require.NoError(t, update(in, `{"name":"second"}`, "e1")) })
				if b.Variant.QueryExecMode == "describe_exec" {
					assert.Equal(t, 3, trips, "the savepoint, the batch's descriptions and the batch")
					return
				}
				assert.Equal(t, 1, trips)
			})
			assert.Equal(t, "second", name(t, "e1"))
		})

		t.Run("a write the database refuses", func(t *testing.T) {
			within(t, func(in *quarry.Resource[quarrytest.ExecItem]) {
				require.NoError(t, update(in, `{"name":"kept"}`, "e1"))
				dup, err := r.ServerCreate(quarrytest.ExecItem{ID: "e1", Name: "taken"})
				require.NoError(t, err)
				for range 2 { // refused as it is prepared for the first time, and after
					_, err = in.Create(ctx, []*quarry.CreateRequest{dup}, scope)
					require.ErrorIs(t, err, quarry.ErrConflict)
				}
			})
			assert.Equal(t, "kept", name(t, "e1"))
		})

		t.Run("a write of a row that is not as it expects", func(t *testing.T) {
			within(t, func(in *quarry.Resource[quarrytest.ExecItem]) {
				require.NoError(t, update(in, `{"name":"kept again"}`, "e1"))
				for range 2 {
					err := update(in, `{"name":"refused"}`, "e1", quarry.Expect("name", "another"), quarry.RequireAll())
					refused, ok := errors.AsType[*quarryerr.Error](err)
					require.True(t, ok, "%v", err)
					assert.EqualValues(t, quarryerr.CodePreconditionFailed, refused.Code)
				}
			})
			assert.Equal(t, "kept again", name(t, "e1"))
		})

		t.Run("a write in a transaction already aborted", func(t *testing.T) {
			conn, err := db.Conn(ctx)
			require.NoError(t, err)
			defer func() { require.NoError(t, conn.Close()) }()
			err = b.Opener.CallerTx(ctx, conn, func(tx *quarry.Tx, query func(stmt string) ([]string, error)) error {
				in, err := r.In(tx)
				require.NoError(t, err)
				require.NoError(t, update(in, `{"name":"undone"}`, "e1"))
				_, err = query("SELECT no_such_column FROM exec_items")
				require.Error(t, err)
				for _, body := range []string{`{"name":"refused"}`, `{"name":"refused","tags":["blue"]}`} { // one prepared already, one not
					assert.Equal(t, "savepoint", statementOf(t, update(in, body, "e1")))
				}
				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, "kept again", name(t, "e1"))
		})

		t.Run("a statement the database refuses to prepare", func(t *testing.T) {
			_, err := db.ExecContext(ctx, "ALTER TABLE exec_items RENAME COLUMN name TO renamed")
			require.NoError(t, err)
			tx, err := p.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			in, err := r.In(tx)
			require.NoError(t, err)
			require.Error(t, update(in, `{"name":"refused"}`, "e1"))
			require.NoError(t, tx.Commit(ctx), "the transaction is usable")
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
