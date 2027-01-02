//go:build integration

package provider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// loadExecDocs loads exec_docs: d1, named "one", holds a document execDoc
// cannot decode.
func loadExecDocs(t *testing.T, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	b.Load(t, db, kit.SQLTable{Name: "exec_docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[string]("name").Required(), kit.Column[map[string]int]("counts"),
	}}, [][]any{{"d1", "one", `{"x":"not a number"}`}})
}

// execPanicRow is exec_panics' row p1, named "one", whose document panics
// as it decodes.
func execPanicRow() []any {
	row := []any{"p1", "one", `{"panic":true}`}
	return row
}

// execPanicTable is exec_panics, as a fixture declares it.
func execPanicTable() kit.SQLTable {
	table := kit.SQLTable{Name: "exec_panics", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[string]("name").Required(), kit.Column[execPanicDoc]("doc"),
	}}
	return table
}

// execFailure is an update that fails once it has changed a row: run runs
// it in tx, statement is the statement it fails at, and name reads the
// row's name, which the failure leaves as it was, "one".
type execFailure struct {
	run       func(t *testing.T, tx *quarry.Tx) error
	statement string
	name      func(t *testing.T) string
}

// execFailureOf is the executor contract's failing update on r's database
// db: e1's rename with a membership write exec_tags' CHECK constraint
// refuses, which fails the relations statement.
func execFailureOf(t *testing.T, b kit.SQLBackend, r *quarry.Resource[quarrytest.ExecItem], db *sql.DB) execFailure {
	t.Helper()
	renaming, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed","tags":["forbidden"]}`))
	require.NoError(t, err)
	failure := execFailure{
		run: func(t *testing.T, tx *quarry.Tx) error {
			scoped, err := r.In(tx)
			require.NoError(t, err)
			_, err = scoped.Update(t.Context(), renaming, quarry.ByID("e1"), kit.ExecScope(), quarry.Increment("version"))
			return err
		},
		statement: "relations",
		name: func(t *testing.T) string {
			name := kit.ColumnOf(t, b, db, "exec_items", "name", "id", "e1")[0]
			return name
		},
	}
	return failure
}

func execItemID(item quarrytest.ExecItem) string { return item.ID }

// execMissing has a facet and a relation over a junction table no fixture
// creates: on exec_items its include is the statement that fails, and on a
// table no fixture creates every statement is.
type execMissing struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch,facet" facet:"terms:10"`
	Version   int64      `json:"version"    db:"version"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
	Tags      []string   `json:"tags"       db:"-"          quarry:"filter,include" relation:"exec_missing_tags,item_id,tag_id,id,tenant_id" indexed:"true"`
}

// execDoc's counts decode into a map of integers, so a stored document of
// another shape is a row that fails to scan.
type execDoc struct {
	ID     string         `json:"id"     db:"id"     quarry:"filter,sort"`
	Name   string         `json:"name"   db:"name"   quarry:"filter,patch"`
	Counts map[string]int `json:"counts" db:"counts"`
}

// execPanicked is what an execPanicDoc panics with.
const execPanicked = "execPanicDoc: a document that panics as it decodes"

// execPanicDoc is a caller's type whose decoder panics on {"panic":true}: a
// stored document that panics as an update reads its row back.
type execPanicDoc map[string]bool

func (d *execPanicDoc) UnmarshalJSON(raw []byte) error {
	var m map[string]bool
	err := json.Unmarshal(raw, &m)
	if err != nil {
		return err
	}
	if m["panic"] {
		panic(execPanicked)
	}
	*d = m
	return nil
}

type execPanicItem struct {
	ID   string       `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string       `json:"name" db:"name" quarry:"filter,patch"`
	Doc  execPanicDoc `json:"doc"  db:"doc"`
}

func execPanics(p *quarry.Provider) *quarry.Resource[execPanicItem] {
	panics := quarry.MustNew[execPanicItem](p, "exec_panics")
	return panics
}

// statementOf is the statement err, a *quarryerr.StatementError, names.
func statementOf(t *testing.T, err error) string {
	t.Helper()
	failed, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "a *quarry.StatementError: %v", err)
	return failed.Statement
}

// callerTx runs fn in a transaction of the application's own, on one of
// db's connections, as the engine's provider takes one (kit.Engine.CallerTx).
// x reads and writes in that transaction beside the resources fn runs
// there. The transaction is rolled back after fn unless fn settled it.
func callerTx(t *testing.T, b kit.SQLBackend, db *sql.DB, fn func(tx *quarry.Tx, x inTx)) {
	t.Helper()
	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	err = b.Opener.CallerTx(t.Context(), conn, func(tx *quarry.Tx, query func(stmt string) ([]string, error)) error {
		fn(tx, inTx{t: t, query: query})
		return nil
	})
	require.NoError(t, err)
}

// inTx is what a case reads and writes in the application's own
// transaction beside the resources it runs there, through the statements
// it sends there.
type inTx struct {
	t     *testing.T
	query func(stmt string) ([]string, error)
}

// values is column, as text, of each of table's rows whose by column holds
// key, in text order.
func (x inTx) values(table, column, by, key string) []string {
	x.t.Helper()
	values := x.run("SELECT " + column + " FROM " + table + " WHERE " + by + " = '" + key + "' ORDER BY " + column)
	return values
}

// keepsNothing holds the transaction to keeping nothing of an update that failed
// as Go read the row it returned, one table's id named one: undone to its
// savepoint, or, where the savepoint's release was sent with the update, aborted.
func (x inTx) keepsNothing(b kit.SQLBackend, table, id string) {
	x.t.Helper()
	if !b.PostgresFamily() {
		assert.Equal(x.t, []string{"one"}, x.values(table, "name", "id", id), "the caller's transaction is usable")
		return
	}
	_, err := x.query("SELECT name FROM " + table)
	require.ErrorContains(x.t, err, "25P02", "the caller's transaction is aborted")
}

// set writes value to column of table's row id, as the application's own
// write, and returns the ids of the rows it wrote.
func (x inTx) set(table, column, id, value string) []string {
	x.t.Helper()
	written := x.run("UPDATE " + table + " SET " + column + " = '" + value + "' WHERE id = '" + id + "' RETURNING id")
	return written
}

func (x inTx) run(stmt string) []string {
	x.t.Helper()
	out, err := x.query(stmt)
	require.NoError(x.t, err, stmt)
	return out
}

// updateAlone applies p to target with r on a connection of db's its own,
// in a transaction of the application's own that r runs in (Resource.In),
// under the settings scan holds (the planner's scan methods), sending the
// connection's PostgreSQL backend PID to pids before the update (0 when it
// has none), so a test can watch the update wait for a lock.
func updateAlone(ctx context.Context, b kit.SQLBackend, db *sql.DB, r *quarry.Resource[quarrytest.ExecItem], p *patch.ParsedPatch, target quarry.Target, opts []quarry.UpdateOption, scan []string, pids chan<- uint32) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		pids <- 0
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	// The connection goes back to the pool, so no setting outlives the call.
	defer func() {
		_, reset := conn.ExecContext(context.WithoutCancel(ctx), "RESET ALL")
		err = errors.Join(err, reset)
	}()
	for _, setting := range scan {
		_, err = conn.ExecContext(ctx, setting)
		if err != nil {
			pids <- 0
			return err
		}
	}
	var pid uint32
	err = conn.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid)
	pids <- pid
	if err != nil {
		return err
	}
	callerTxErr := b.Opener.CallerTx(ctx, conn, func(tx *quarry.Tx, _ func(string) ([]string, error)) error {
		scoped, err := r.In(tx)
		if err != nil {
			return err
		}
		_, err = scoped.Update(ctx, p, target, kit.ExecScope(), opts...)
		if err != nil {
			return err
		}
		err = tx.Commit(ctx)
		return err
	})
	return callerTxErr
}

// Every provider holds to one contract: what an update reports as changed
// and unchanged, what its membership changes count, what a failure leaves
// and names, how it runs in a transaction the application holds, and what
// a list page carries. SQLite's database reports each statement to
// dbtest.OnStatement's hook; on PostgreSQL a caller's transaction does
// (kit.Engine.CallerTx).
func executorContract(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runExecutorContract, kit.Hooked())
}

// droppedAfterCheck creates the tables execMissing's resources on p name,
// has p check them, then drops the tables: the resources' statements fail,
// each naming itself, where a check would refuse the tables it found
// missing before any statement ran.
func droppedAfterCheck(t *testing.T, b kit.SQLBackend, p *quarry.Provider, db *sql.DB) {
	t.Helper()
	timestamp := b.ColumnType(core.TypeInfo{Type: core.FieldTypeTimestamp})
	dbtest.Exec(t, db,
		`CREATE TABLE exec_missing (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, version BIGINT NOT NULL DEFAULT 1, deleted_at `+timestamp+`)`,
		`CREATE TABLE exec_missing_tags (item_id TEXT NOT NULL, tag_id TEXT NOT NULL, tenant_id TEXT NOT NULL, PRIMARY KEY (item_id, tag_id, tenant_id))`)
	require.NoError(t, p.Check(t.Context()))
	dbtest.Exec(t, db, `DROP TABLE exec_missing_tags`, `DROP TABLE exec_missing`)
}

// runExecutorContract runs every case on a fresh database of b.
func runExecutorContract(t *testing.T, b kit.SQLBackend) {
	d := b.Dialect
	timestamp := b.ColumnType(core.TypeInfo{Type: core.FieldTypeTimestamp})
	setup := func(t *testing.T) (*quarry.Resource[quarrytest.ExecItem], *sql.DB) {
		t.Helper()
		resource, db := kit.OpenExec(t, b)
		return resource, db
	}
	parsed := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], body string) *patch.ParsedPatch {
		t.Helper()
		p, err := r.Table().ParseMergePatch([]byte(body))
		require.NoError(t, err)
		return p
	}
	// update applies body to target in t1, counting versions.
	update := func(ctx context.Context, t *testing.T, r *quarry.Resource[quarrytest.ExecItem], body string, target quarry.Target, opts ...quarry.UpdateOption) (quarry.UpdateResult[quarrytest.ExecItem], error) {
		t.Helper()
		updateResult, err := r.Update(ctx, parsed(t, r, body), target, kit.ExecScope(), append([]quarry.UpdateOption{quarry.Increment("version")}, opts...)...)
		return updateResult, err
	}
	// stored is the row of id as the table holds it, whatever its tenant
	// or deletion.
	stored := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], db *sql.DB, id string) quarrytest.ExecItem {
		t.Helper()
		got := quarrytest.ResourceRows(t, r, quarryplan.Statement{
			SQL:  `SELECT ` + quarrytest.JoinColumns(quarryplan.Columns(r.Table())) + ` FROM "exec_items" WHERE "exec_items"."id" = ` + d.Placeholder(1),
			Args: []any{id},
		})
		require.Len(t, got, 1)
		stored := got[0]
		return stored
	}
	tags := func(t *testing.T, db *sql.DB, id string) []string {
		t.Helper()
		tags := kit.ColumnOf(t, b, db, "exec_tags", "tag_id", "item_id", id)
		return tags
	}

	for _, tc := range []struct {
		name               string
		body               string
		target             quarry.Target
		opts               []quarry.UpdateOption
		changed, unchanged []string
		relationRows       int64
		e1Name             string
		e1Version          int64
		e1Tags             []string
	}{
		{name: "columns change every target the scope admits", body: `{"name":"x"}`, target: quarry.ByIDs("e1", "e2", "e3", "f1"),
			changed: []string{"e1", "e2"}, e1Name: "x", e1Version: 2, e1Tags: []string{"red"}},
		{name: "a guarded update reports the rows it left", body: `{"name":"one"}`, target: quarry.ByIDs("e1", "e2"), opts: []quarry.UpdateOption{quarry.SkipUnchanged()},
			changed: []string{"e2"}, unchanged: []string{"e1"}, e1Name: "one", e1Version: 1, e1Tags: []string{"red"}},
		{name: "a relation-only patch writes the rows whose memberships it moves and counts its pairs", body: `{"tags":["blue"]}`, target: quarry.ByID("e1"),
			changed: []string{"e1"}, relationRows: 2, e1Name: "one", e1Version: 2, e1Tags: []string{"blue"}},
		{name: "a relation-only patch of what the row holds counts none", body: `{"tags":["red"]}`, target: quarry.ByID("e1"),
			unchanged: []string{"e1"}, e1Name: "one", e1Version: 1, e1Tags: []string{"red"}},
		{name: "columns and relations, guarded: a row whose memberships alone move is written", body: `{"name":"one","tags":["red","blue"]}`, target: quarry.ByIDs("e1", "e2"), opts: []quarry.UpdateOption{quarry.SkipUnchanged()},
			changed: []string{"e1", "e2"}, relationRows: 3, e1Name: "one", e1Version: 2, e1Tags: []string{"blue", "red"}},
		{name: "columns and relations, guarded: a row whose memberships stay is left", body: `{"name":"one","tags":["red"]}`, target: quarry.ByIDs("e1", "e2"), opts: []quarry.UpdateOption{quarry.SkipUnchanged()},
			changed: []string{"e2"}, unchanged: []string{"e1"}, relationRows: 1, e1Name: "one", e1Version: 1, e1Tags: []string{"red"}},
		{name: "an empty patch is a scoped read", body: `{}`, target: quarry.ByIDs("e1", "f1"),
			unchanged: []string{"e1"}, e1Name: "one", e1Version: 1, e1Tags: []string{"red"}},
		{name: "another tenant's row is not found", body: `{"name":"x","tags":["blue"]}`, target: quarry.ByID("f1"),
			e1Name: "one", e1Version: 1, e1Tags: []string{"red"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, db := setup(t)
			res, err := update(t.Context(), t, r, tc.body, tc.target, tc.opts...)
			require.NoError(t, err)
			assert.Equal(t, tc.changed, kit.SortedIDs(res.Changed, execItemID), "changed")
			assert.Equal(t, tc.unchanged, kit.SortedIDs(res.Unchanged, execItemID), "unchanged")
			assert.Equal(t, tc.relationRows, res.RelationRows)
			e1 := stored(t, r, db, "e1")
			assert.Equal(t, tc.e1Name, e1.Name)
			assert.Equal(t, tc.e1Version, e1.Version)
			assert.Equal(t, tc.e1Tags, tags(t, db, "e1"))
			assert.Equal(t, "other", stored(t, r, db, "f1").Name, "another tenant's row stays")
		})
	}

	t.Run("a membership change that fails undoes the row change", func(t *testing.T) {
		r, db := setup(t)
		res, err := update(t.Context(), t, r, `{"name":"renamed","tags":["forbidden"]}`, quarry.ByID("e1"))
		assert.Equal(t, "relations", statementOf(t, err), "every provider names the statement that failed")
		assert.Zero(t, res)
		assert.Equal(t, "one", stored(t, r, db, "e1").Name)
		assert.Equal(t, []string{"red"}, tags(t, db, "e1"))
	})

	// The resource on a table dropped since its check fails at its first
	// statement, and a list's include over a dropped junction table, or its
	// expansion of a dropped table's rows, once the page has read, or as the
	// page where its statement reads them.
	t.Run("a statement that fails is named", func(t *testing.T) {
		r, db := setup(t)
		on := func(table string) *quarry.Resource[execMissing] {
			resource := quarry.MustNew[execMissing](r.Table().Provider(), table, quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
			return resource
		}
		missing, orphans := on("exec_missing"), on("exec_items")
		rename, err := missing.Table().ParseMergePatch([]byte(`{"name":"x"}`))
		require.NoError(t, err)
		include, err := orphans.Table().ParseList(url.Values{filter.ParamInclude: {"tags"}})
		require.NoError(t, err)
		define := func(table string) *quarry.Definition[execMissing] {
			def := quarry.MustDefine[execMissing](table, quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
			return def
		}
		expandingDef := define("exec_items")
		model := quarry.MustModel(quarry.Related(expandingDef, "missing", quarry.HasMany(define("exec_missing"), "name", quarry.Expandable(), quarry.OnDelete(quarry.Orphan))))
		bound := quarrytest.BindModel(t, model, r.Table().Provider())
		expanding := quarry.Of(bound, expandingDef)
		expand, err := expanding.Table().ParseList(url.Values{filter.ParamExpand: {"missing"}})
		require.NoError(t, err)
		droppedAfterCheck(t, b, r.Table().Provider(), db)
		facets, err := missing.Table().ParseFacets(url.Values{filter.ParamFacets: {"name"}})
		require.NoError(t, err)
		lock, included, expanded := "owner", "include tags", "expand missing"
		if b.PostgresFamily() {
			lock, included, expanded = "lock", "page", "page"
		}
		for _, tc := range []struct {
			name, want string
			run        func(ctx context.Context) error
		}{
			{"a list's page", "page", func(ctx context.Context) error {
				_, err := missing.List(ctx, nil, kit.ExecScope())
				return err
			}},
			{"a list's include", included, func(ctx context.Context) error {
				_, err := orphans.List(ctx, include, kit.ExecScope())
				return err
			}},
			{"a list's expansion", expanded, func(ctx context.Context) error {
				_, err := expanding.List(ctx, expand, kit.ExecScope())
				return err
			}},
			{"a facets request's count", "facets", func(ctx context.Context) error {
				_, err := missing.Table().Facets(ctx, facets, kit.ExecScope())
				return err
			}},
			{"a query", "query", func(ctx context.Context) error {
				_, err := quarryplan.QueryStatement(ctx, missing, quarryplan.Statement{SQL: `SELECT ` + quarrytest.JoinColumns(quarryplan.Columns(missing.Table())) + ` FROM "exec_missing"`})
				return err
			}},
			{"an update's owner", "owner", func(ctx context.Context) error {
				_, err := missing.Update(ctx, rename, quarry.ByID("e1"), kit.ExecScope())
				return err
			}},
			{"an update's lock of several rows, where the dialect locks rows", lock, func(ctx context.Context) error {
				_, err := missing.Update(ctx, rename, quarry.ByIDs("e1", "e2"), kit.ExecScope())
				return err
			}},
			{"a guarded update's current", "current", func(ctx context.Context) error {
				_, err := missing.Update(ctx, rename, quarry.ByID("e1"), kit.ExecScope(), quarry.SkipUnchanged())
				return err
			}},
			{"a batch's current", "current", func(ctx context.Context) error {
				_, err := missing.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"e1"}, Patch: rename}}, kit.ExecScope())
				return err
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.run(t.Context())
				assert.Equal(t, tc.want, statementOf(t, err))
			})
		}
	})

	t.Run("in the caller's transaction a failure leaves it usable and its rollback undoes the rest", func(t *testing.T) {
		r, db := setup(t)
		failing := execFailureOf(t, b, r, db)
		callerTx(t, b, db, func(tx *quarry.Tx, _ inTx) {
			scoped, err := r.In(tx)
			require.NoError(t, err)
			assert.Equal(t, failing.statement, statementOf(t, failing.run(t, tx)))
			res, err := update(t.Context(), t, scoped, `{"name":"renamed","tags":["blue"]}`, quarry.ByID("e2"))
			require.NoError(t, err, "the transaction survives the failed update")
			assert.Equal(t, []string{"e2"}, kit.SortedIDs(res.Changed, execItemID))
			assert.Equal(t, int64(1), res.RelationRows)
		})
		assert.Equal(t, "two", stored(t, r, db, "e2").Name, "the caller rolled back")
		assert.Empty(t, tags(t, db, "e2"))
		assert.Equal(t, "one", failing.name(t))
	})

	// A statement the database refuses as it prepares it, on a table dropped
	// since the check, fails before any of the write runs. On PostgreSQL and
	// CockroachDB the refusal aborts the transaction, which only a savepoint
	// the database took before preparing it recovers: pgx prepares a batch's
	// new statements in a round trip ahead of running any of them.
	t.Run("in the caller's transaction a statement the database refuses to prepare leaves it usable", func(t *testing.T) {
		r, db := setup(t)
		missing := quarry.MustNew[execMissing](r.Table().Provider(), "exec_missing", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		rename, err := missing.Table().ParseMergePatch([]byte(`{"name":"x"}`))
		require.NoError(t, err)
		droppedAfterCheck(t, b, r.Table().Provider(), db)
		callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
			assert.Equal(t, []string{"e2"}, x.set("exec_items", "name", "e2", "by the application"))
			scopedMissing, err := missing.In(tx)
			require.NoError(t, err)
			_, err = scopedMissing.Update(t.Context(), rename, quarry.ByID("e1"), kit.ExecScope())
			assert.Equal(t, "owner", statementOf(t, err))
			scoped, err := r.In(tx)
			require.NoError(t, err)
			_, err = update(t.Context(), t, scoped, `{"name":"renamed"}`, quarry.ByID("e1"))
			require.NoError(t, err, "the transaction survives the refused statement")
			require.NoError(t, tx.Commit(t.Context()))
		})
		assert.Equal(t, "renamed", stored(t, r, db, "e1").Name)
		assert.Equal(t, "by the application", stored(t, r, db, "e2").Name, "the caller's own write before the failure is kept")
	})

	t.Run("in the caller's transaction an update commits with the caller's own statements", func(t *testing.T) {
		r, db := setup(t)
		callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
			assert.Equal(t, []string{"e2"}, x.set("exec_items", "name", "e2", "by the application"))
			scoped, err := r.In(tx)
			require.NoError(t, err)
			res, err := update(t.Context(), t, scoped, `{"name":"renamed","tags":["blue"]}`, quarry.ByID("e1"))
			require.NoError(t, err)
			assert.Equal(t, []string{"e1"}, kit.SortedIDs(res.Changed, execItemID))
			assert.Equal(t, []string{"renamed"}, x.values("exec_items", "name", "id", "e1"), "the update is visible in the transaction")
			require.NoError(t, tx.Commit(t.Context()))
		})
		assert.Equal(t, "renamed", stored(t, r, db, "e1").Name)
		assert.Equal(t, []string{"blue"}, tags(t, db, "e1"))
		assert.Equal(t, "by the application", stored(t, r, db, "e2").Name)
	})

	t.Run("in a transaction the provider began", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			commit bool
		}{
			{"an update commits with it", true},
			{"an update rolls back with it", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, db := setup(t)
				tx, err := r.Table().Provider().Begin(t.Context())
				require.NoError(t, err)
				scoped, err := r.In(tx)
				require.NoError(t, err)
				res, err := update(t.Context(), t, scoped, `{"name":"renamed","tags":["blue"]}`, quarry.ByID("e1"))
				require.NoError(t, err)
				assert.Equal(t, []string{"e1"}, kit.SortedIDs(res.Changed, execItemID))
				assert.Equal(t, int64(2), res.RelationRows)
				if tc.commit {
					require.NoError(t, tx.Commit(t.Context()))
				} else {
					require.NoError(t, tx.Rollback(t.Context()))
				}
				require.NoError(t, tx.Rollback(t.Context()), "a rollback of a settled transaction does nothing")
				want, wantTags := "one", []string{"red"}
				if tc.commit {
					want, wantTags = "renamed", []string{"blue"}
				}
				assert.Equal(t, want, stored(t, r, db, "e1").Name)
				assert.Equal(t, wantTags, tags(t, db, "e1"))
			})
		}

		t.Run("a failed update leaves it usable, and its commit keeps the rest", func(t *testing.T) {
			r, db := setup(t)
			failing := execFailureOf(t, b, r, db)
			tx, err := r.Table().Provider().Begin(t.Context())
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback(t.Context())) }()
			scoped, err := r.In(tx)
			require.NoError(t, err)
			assert.Equal(t, failing.statement, statementOf(t, failing.run(t, tx)))
			_, err = update(t.Context(), t, scoped, `{"name":"renamed","tags":["blue"]}`, quarry.ByID("e2"))
			require.NoError(t, err, "the savepoint the failed update ran under kept the transaction usable")
			require.NoError(t, tx.Commit(t.Context()))
			assert.Equal(t, "one", failing.name(t), "the failed update kept nothing")
			assert.Equal(t, []string{"red"}, tags(t, db, "e1"))
			assert.Equal(t, "renamed", stored(t, r, db, "e2").Name)
			assert.Equal(t, []string{"blue"}, tags(t, db, "e2"))
		})
	})

	// A returned row that fails to scan comes after the database applied the
	// statement. SQLite's transaction is rolled back for it, as a caller's
	// savepoint is; PostgreSQL's and CockroachDB's was sent its COMMIT with the
	// statement, so the error says the update may be kept, and a caller's was
	// sent the savepoint's release, so it is aborted.
	t.Run("a row that fails to scan is undone where the COMMIT waits for it, and reported as unknown where it does not", func(t *testing.T) {
		r, db := setup(t)
		execDocs := quarry.MustNew[execDoc](r.Table().Provider(), "exec_docs")
		loadExecDocs(t, b, db)
		renaming, err := execDocs.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)

		_, err = execDocs.Update(t.Context(), renaming, quarry.ByID("d1"), quarry.Scope{})
		assert.Equal(t, "owner", statementOf(t, err))
		committed := b.PostgresFamily()
		assert.Equal(t, committed, errors.Is(err, quarry.ErrCommitUnknown), "%v", err)
		want := "one"
		if committed {
			want = "renamed"
		}
		assert.Equal(t, []string{want}, kit.ColumnOf(t, b, db, "exec_docs", "name", "id", "d1"))

		dbtest.Exec(t, db, `UPDATE exec_docs SET name = 'one' WHERE id = 'd1'`)
		callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
			scoped, err := execDocs.In(tx)
			require.NoError(t, err)
			_, err = scoped.Update(t.Context(), renaming, quarry.ByID("d1"), quarry.Scope{})
			assert.Equal(t, "owner", statementOf(t, err))
			x.keepsNothing(b, "exec_docs", "d1")
		})
		assert.Equal(t, []string{"one"}, kit.ColumnOf(t, b, db, "exec_docs", "name", "id", "d1"))
	})

	// A context that ends while the update runs undoes it in the caller's
	// transaction, which stays usable. One that ends once every statement has
	// run leaves the update finished and reported so, where the release is sent
	// by itself: sent with the last statements, it is theirs to undo.
	t.Run("a cancellation in the caller's transaction is reported as what it left", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			trigger string
			applied bool
		}{
			{"as the membership changes are sent", "exec_tags", false},
			{"as the savepoint is released", "RELEASE SAVEPOINT", !b.PostgresFamily()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, db := setup(t)
				renaming := parsed(t, r, `{"name":"renamed","tags":["blue"]}`)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ctx = dbtest.OnStatement(ctx, func(_ context.Context, query string) {
					if strings.Contains(query, tc.trigger) {
						cancel()
					}
				})
				callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
					scoped, err := r.In(tx)
					require.NoError(t, err)
					_, err = scoped.Update(ctx, renaming, quarry.ByID("e1"), kit.ExecScope())
					name := x.values("exec_items", "name", "id", "e1")
					tags := x.values("exec_tags", "tag_id", "item_id", "e1")
					if tc.applied {
						require.NoError(t, err)
						assert.Equal(t, []string{"renamed"}, name)
						assert.Equal(t, []string{"blue"}, tags)
						return
					}
					require.ErrorIs(t, err, context.Canceled)
					assert.Equal(t, []string{"one"}, name, "the caller's transaction is usable and keeps nothing")
					assert.Equal(t, []string{"red"}, tags)
				})
			})
		}
	})

	// Each statement that settles an update runs under the provider's settle
	// timeout, from when it is sent; every other statement runs under the
	// caller's context, and so does a savepoint's release sent with the update's
	// last statements. SQLite's COMMIT and ROLLBACK of a transaction the
	// provider begins take no deadline, so the savepoint path is the one
	// every provider shows.
	t.Run("each statement that settles the update runs under the settle timeout", func(t *testing.T) {
		const bound = time.Hour
		released := []string{"RELEASE SAVEPOINT"}
		if b.PostgresFamily() {
			released = nil
		}
		for _, tc := range []struct {
			name, body string
			// settling are the statements that settle the update, in order.
			settling []string
		}{
			{"kept", `{"name":"renamed","tags":["blue"]}`, released},
			{"undone", `{"name":"renamed","tags":["forbidden"]}`, []string{"ROLLBACK TO SAVEPOINT", "RELEASE SAVEPOINT"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p, db := b.OpenSettling(t, bound)
				dbtest.Exec(t, db, kit.ExecFixture(timestamp)...)
				r := quarrytest.ExecItems(p)
				require.NoError(t, p.Check(t.Context()), "checked first, so the update's statements alone are timed")
				writing := parsed(t, r, tc.body)
				var settled []string
				var deadlines []time.Time
				ctx := dbtest.OnStatement(t.Context(), func(ctx context.Context, query string) {
					deadline, bounded := ctx.Deadline()
					if !bounded {
						return
					}
					statement, _, _ := strings.Cut(query, " quarry")
					settled = append(settled, statement)
					deadlines = append(deadlines, deadline)
				})
				start := time.Now()
				callerTx(t, b, db, func(tx *quarry.Tx, _ inTx) {
					scoped, err := r.In(tx)
					require.NoError(t, err)
					_, err = scoped.Update(ctx, writing, quarry.ByID("e1"), kit.ExecScope())
					assert.Equal(t, tc.name == "kept", err == nil, "%v", err)
				})
				end := time.Now()
				assert.Equal(t, tc.settling, settled, "the statements with a deadline")
				for _, deadline := range deadlines {
					assert.False(t, deadline.Before(start.Add(bound)), "the settle timeout from when it is sent")
					assert.False(t, deadline.After(end.Add(bound)), "the settle timeout from when it is sent")
				}
			})
		}
	})

	// A panic as the update reads its rows — a stored document's own decoder,
	// run as the owner statement's returned row is read — unwinds through
	// the provider, which settles on the way out as it does for an error: the
	// connection is free, and a caller's transaction keeps nothing. The owner
	// statement's write is undone but where its COMMIT was sent with it.
	t.Run("a panic as a row is read settles the update on its way out", func(t *testing.T) {
		r, db := setup(t)
		panics := execPanics(r.Table().Provider())
		b.Load(t, db, execPanicTable(), [][]any{execPanicRow()})
		renaming, err := panics.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		updating := func(r *quarry.Resource[execPanicItem]) func() {
			fn := func() { _, _ = r.Update(t.Context(), renaming, quarry.ByID("p1"), quarry.Scope{}) }
			return fn
		}

		assert.PanicsWithValue(t, execPanicked, updating(panics))
		// Bounded: a connection the update kept would hold SQLite's only
		// one, and a transaction it left open PostgreSQL's row lock, so the
		// write would wait for it.
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err = db.ExecContext(ctx, `UPDATE exec_panics SET name = name WHERE id = 'p1'`)
		require.NoError(t, err, "nothing holds the connection or the row")
		want := "one"
		if b.PostgresFamily() {
			want = "renamed"
		}
		assert.Equal(t, []string{want}, kit.ColumnOf(t, b, db, "exec_panics", "name", "id", "p1"))

		dbtest.Exec(t, db, `UPDATE exec_panics SET name = 'one' WHERE id = 'p1'`)
		callerTx(t, b, db, func(tx *quarry.Tx, x inTx) {
			scoped, err := panics.In(tx)
			require.NoError(t, err)
			assert.PanicsWithValue(t, execPanicked, updating(scoped))
			x.keepsNothing(b, "exec_panics", "p1")
		})
		assert.Equal(t, []string{"one"}, kit.ColumnOf(t, b, db, "exec_panics", "name", "id", "p1"))
	})

	// Two updates naming the same rows lock them in one order, so whichever
	// takes the first row takes them all and the other waits for it, rather
	// than each holding a row the other waits for (40P01). PostgreSQL locks
	// rows in the order its plan reads them, so the two are given plans that
	// read in opposite orders over rows written in descending key order: one
	// scans the heap, the other the key's index. A third transaction holds
	// the rows until both updates wait behind it, so neither has locked a row
	// when the two start. From opposite ends of 1000 rows the two meet before
	// either finishes, which 100 rows, locked faster than the other wakes,
	// do not ensure.
	t.Run("updates naming the same rows in opposite orders do not deadlock", func(t *testing.T) {
		if b.Engine != kit.Postgres {
			t.Skip("only PostgreSQL locks rows: SQLite's write transactions serialize")
		}
		for _, tc := range []struct {
			name string
			body string
			opts []quarry.UpdateOption
		}{
			{"columns alone", `{"name":"x"}`, nil},
			{"columns and relations", `{"name":"x","tags":["blue"]}`, nil},
			{"guarded", `{"name":"x"}`, []quarry.UpdateOption{quarry.SkipUnchanged()}},
			{"relations alone", `{"tags":["blue"]}`, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, db := setup(t)
				keys := make([]any, 1000)
				values := make([]string, len(keys))
				for i := range keys {
					id := fmt.Sprintf("n%04d", len(keys)-i)
					keys[i] = id
					values[i] = "('" + id + "', 't1', 'n', NULL)"
				}
				_, err := db.ExecContext(t.Context(), `INSERT INTO exec_items (id, tenant_id, name, deleted_at) VALUES `+strings.Join(values, ", "))
				require.NoError(t, err)
				reversed := slices.Clone(keys)
				slices.Reverse(reversed)
				// Each update parses its own patch, as two requests would.
				patches := []*patch.ParsedPatch{parsed(t, r, tc.body), parsed(t, r, tc.body)}
				// The call raises its row bound to its keys, past the default.
				limits := quarry.WithLimits(quarry.Limits{MaxRows: len(keys)})
				opts := append([]quarry.UpdateOption{quarry.Increment("version"), limits}, tc.opts...)
				targets := []quarry.Target{quarry.ByIDs(keys...), quarry.ByIDs(reversed...)}
				scans := [][]string{
					{"SET enable_indexscan = off", "SET enable_bitmapscan = off", "SET enable_indexonlyscan = off"},
					{"SET enable_seqscan = off", "SET enable_bitmapscan = off"},
				}
				holder, err := db.BeginTx(t.Context(), nil)
				require.NoError(t, err)
				defer func() { _ = holder.Rollback() }()
				_, err = holder.ExecContext(t.Context(), `SELECT id FROM exec_items WHERE id LIKE 'n%' FOR UPDATE`)
				require.NoError(t, err)

				pids := make(chan uint32, len(targets))
				results := make(chan error, len(targets))
				for i, target := range targets {
					go func() { results <- updateAlone(t.Context(), b, db, r, patches[i], target, opts, scans[i], pids) }()
				}
				first, second := <-pids, <-pids
				require.NotZero(t, first, "the first update has a connection")
				require.NotZero(t, second, "the second update has a connection")
				for {
					var waiting bool
					err := db.QueryRowContext(t.Context(), `SELECT cardinality(pg_blocking_pids($1::int)) > 0 AND cardinality(pg_blocking_pids($2::int)) > 0`, first, second).Scan(&waiting)
					require.NoError(t, err)
					if waiting {
						break
					}
					select {
					case err := <-results:
						require.Fail(t, "an update finished while the holder held its rows", "%v", err)
					case <-time.After(10 * time.Millisecond):
					}
				}
				require.NoError(t, holder.Commit())
				for range targets {
					require.NoError(t, <-results, "neither update is aborted as a deadlock")
				}
			})
		}
	})

	t.Run("a batch reports changed and unchanged rows and writes nothing when a target is missing", func(t *testing.T) {
		r, db := setup(t)
		batch := func(t *testing.T, rows map[string]string) (quarry.UpdateResult[quarrytest.ExecItem], error) {
			t.Helper()
			var updates []quarry.RowUpdate
			for _, id := range slices.Sorted(func(yield func(string) bool) {
				for id := range rows {
					if !yield(id) {
						return
					}
				}
			}) {
				updates = append(updates, quarry.RowUpdate{Key: quarry.Key{id}, Patch: parsed(t, r, rows[id])})
			}
			batch, err := r.UpdateBatch(t.Context(), updates, kit.ExecScope(), quarry.SkipUnchanged(), quarry.Increment("version"))
			return batch, err
		}
		res, err := batch(t, map[string]string{"e1": `{"name":"one"}`, "e2": `{"name":"new"}`})
		require.NoError(t, err)
		assert.Equal(t, []string{"e2"}, kit.SortedIDs(res.Changed, execItemID))
		assert.Equal(t, []string{"e1"}, kit.SortedIDs(res.Unchanged, execItemID))
		assert.Equal(t, int64(2), stored(t, r, db, "e2").Version)

		res, err = batch(t, map[string]string{"e1": `{"name":"must-not-write"}`, "f1": `{"name":"x"}`})
		require.ErrorIs(t, err, quarry.ErrUpdateBatchTargets)
		assert.Zero(t, res)
		assert.Equal(t, "one", stored(t, r, db, "e1").Name)
	})

	t.Run("a page carries its total and its includes", func(t *testing.T) {
		r, _ := setup(t)
		req, err := r.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}, filter.ParamInclude: {"tags"}, filter.ParamSort: {"id"}})
		require.NoError(t, err)
		page := kit.ListPage(t, r, req, kit.ExecScope())
		assert.Equal(t, []string{"e1", "e2"}, kit.SortedIDs(page.Items, execItemID))
		require.NotNil(t, page.PageInfo.TotalCount)
		assert.Equal(t, int64(2), *page.PageInfo.TotalCount)
		assert.Equal(t, map[string]map[string][]string{"tags": {"e1": {"red"}}}, page.Relations, "an owner without pairs is omitted")
	})

	t.Run("a page of no rows carries an empty items array and its total", func(t *testing.T) {
		r, _ := setup(t)
		req, err := r.Table().ParseList(url.Values{"name": {"none"}, filter.ParamIncludeTotal: {"exact"}, filter.ParamInclude: {"tags"}})
		require.NoError(t, err)
		page := kit.ListPage(t, r, req, kit.ExecScope())
		require.NotNil(t, page.Items)
		assert.Empty(t, page.Items)
		require.NotNil(t, page.PageInfo.TotalCount)
		assert.Zero(t, *page.PageInfo.TotalCount)
		got, err := json.Marshal(page)
		require.NoError(t, err)
		assert.JSONEq(t, `{"items":[],"page_info":{"has_next_page":false,"has_prev_page":false,"total_count":0}}`, string(got))
	})

	// The other resource's table does not exist, and the contract's does:
	// had any statement run, its error would be a statement's, or the update
	// would have written e1.
	t.Run("a value another resource parsed is refused before any statement", func(t *testing.T) {
		r, db := setup(t)
		elsewhere := quarry.MustNew[quarrytest.ExecItem](r.Table().Provider(), "exec_items_elsewhere", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		foreign := parsed(t, elsewhere, `{"name":"x"}`)
		req, err := elsewhere.Table().ParseList(url.Values{})
		require.NoError(t, err)
		for _, run := range []struct {
			kind string
			run  func(ctx context.Context) error
		}{
			{"update", func(ctx context.Context) error {
				_, err := r.Update(ctx, foreign, quarry.ByID("e1"), kit.ExecScope())
				return err
			}},
			{"update batch", func(ctx context.Context) error {
				_, err := r.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"e1"}, Patch: foreign}}, kit.ExecScope())
				return err
			}},
			{"list", func(ctx context.Context) error {
				_, err := r.List(ctx, req, kit.ExecScope())
				return err
			}},
			{"facets", func(ctx context.Context) error {
				_, err := r.Table().Facets(ctx, req, kit.ExecScope())
				return err
			}},
		} {
			err := run.run(t.Context())
			require.ErrorIs(t, err, quarry.ErrForeign, run.kind)
			_, ran := errors.AsType[*quarryerr.StatementError](err)
			assert.False(t, ran, run.kind)
		}
		assert.Equal(t, "one", stored(t, r, db, "e1").Name)
	})
}
