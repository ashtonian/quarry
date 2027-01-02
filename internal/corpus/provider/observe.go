//go:build integration

package provider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// observerPanicked is what a panickingObserver panics with.
const observerPanicked = "panickingObserver: an observer that panics"

// observerMistake is how a panickingObserver breaks observe.Observer's
// contract at a stage.
type observerMistake int

const (
	// panicsAtStart panics with observerPanicked as the stage starts, before
	// it is recorded.
	panicsAtStart observerMistake = iota
	// panicsAtEnd panics with it as the stage ends, once its end is recorded.
	panicsAtEnd
	// returnsNilContext returns a nil context for the stage, which is not
	// recorded.
	returnsNilContext
)

func (m observerMistake) String() string {
	switch m {
	case panicsAtStart:
		return "starts"
	case panicsAtEnd:
		return "ends"
	default:
		return "starts under a nil context"
	}
}

// requirePanic holds recovered, what the request panicked with, to the
// mistake: the observer's own value, or the message that names the observer.
func (m observerMistake) requirePanic(t *testing.T, recovered any) {
	t.Helper()
	if m != returnsNilContext {
		require.Equal(t, observerPanicked, recovered, "the observer's panic goes on to the caller")
		return
	}
	require.Contains(t, recovered, "*provider.panickingObserver.StageStart returned a nil context for stage")
}

// panickingObserver records stages as kit.StageRecorder does and, once armed,
// makes its mistake at the at'th stage reported from then. It makes it once;
// the stages a request runs as the panic unwinds are recorded as any other.
type panickingObserver struct {
	kit.StageRecorder
	at      int
	mistake observerMistake
	// mu guards armed, started and fired.
	mu      sync.Mutex
	armed   bool
	started int
	fired   bool
}

// arm clears what was recorded and arms the observer.
func (p *panickingObserver) arm(t *testing.T) {
	t.Helper()
	p.Take(t)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.armed = true
}

// hasFired reports whether the observer has made its mistake.
func (p *panickingObserver) hasFired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fired
}

// fires reports whether the observer makes mistake now, at the stage at
// index i; it makes its own once.
func (p *panickingObserver) fires(i int, mistake observerMistake) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.armed || mistake != p.mistake || i != p.at {
		return false
	}
	p.armed, p.fired = false, true
	return true
}

func (p *panickingObserver) StageStart(ctx context.Context, s observe.Stage) context.Context {
	p.mu.Lock()
	i := p.started
	if p.armed {
		p.started++
	}
	p.mu.Unlock()
	if p.fires(i, panicsAtStart) {
		panic(observerPanicked)
	}
	if p.fires(i, returnsNilContext) {
		return nil
	}
	stageStart := p.StageRecorder.StageStart(ctx, s)
	return stageStart
}

func (p *panickingObserver) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	p.StageRecorder.StageEnd(ctx, s, end)
	i, ok := ctx.Value(kit.RecordedKey{}).(int)
	if ok && p.fires(i, panicsAtEnd) {
		panic(observerPanicked)
	}
}

// numbered is attempts' stage names, each led by its attempt's number,
// from 1.
func numbered(attempts ...[]string) []string {
	var names []string
	for i, stages := range attempts {
		for _, name := range stages {
			names = append(names, strconv.Itoa(i+1)+" "+name)
		}
	}
	return names
}

// stageNamed is the one stage of stages whose failure would be named name.
func stageNamed(t *testing.T, stages []kit.ObservedStage, name string) kit.ObservedStage {
	t.Helper()
	var found []kit.ObservedStage
	for _, s := range stages {
		statement := s.Statement()
		if statement == name {
			found = append(found, s)
		}
	}
	require.Len(t, found, 1, "one %q stage", name)
	named := found[0]
	return named
}

// stageRows are the rows the stages named name read or changed together.
func stageRows(stages []kit.ObservedStage, name string) int64 {
	var n int64
	for _, s := range stages {
		statement := s.Statement()
		if statement == name {
			n += s.Rows
		}
	}
	return n
}

// lateObserver delays each stage as it starts and as it ends, and keeps what it
// is told, to be read once the requests are over.
type lateObserver struct {
	delay time.Duration
	// mu guards told and kept: each stage as it read when it ended, and itself.
	mu   sync.Mutex
	told []string
	kept []keptStage
}

type keptStage struct{ kit.ObservedStage }

func (k keptStage) String() string {
	text := fmt.Sprintf("%+v %d %v", k.Stage, k.Rows, k.Err)
	return text
}

func (l *lateObserver) StageStart(ctx context.Context, _ observe.Stage) context.Context {
	time.Sleep(l.delay)
	return ctx
}

func (l *lateObserver) StageEnd(_ context.Context, s observe.Stage, end observe.StageEnd) {
	time.Sleep(l.delay)
	stage := keptStage{kit.ObservedStage{Stage: s, StageEnd: end}}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.told = append(l.told, stage.String())
	l.kept = append(l.kept, stage)
}

func observer(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runObserver)
}

// runObserver runs the contract's requests on a provider opened with an
// observer and holds what it reports: each statement the provider runs,
// and each that begins or settles a transaction or savepoint, started and
// ended once, in the order they run, under the stage names their failures
// carry.
func runObserver(t *testing.T, b kit.SQLBackend) {
	open := func(t *testing.T) (*quarry.Resource[quarrytest.ExecItem], *sql.DB, *kit.StageRecorder) {
		t.Helper()
		rec := &kit.StageRecorder{}
		r, db := kit.OpenExec(t, b.With(kit.Observing(rec)))
		rec.Take(t)
		return r, db, rec
	}
	// on are the stages each provider runs. The pgx providers', PostgreSQL's
	// and CockroachDB's alike (internal/pgxconn), take a connection from
	// the pool as a stage of their own (acquire), for each batch outside a
	// transaction and for each transaction; database/sql takes SQLite's
	// within a stage.
	on := func(sqlite, postgres []string) []string {
		if b.PostgresFamily() {
			return postgres
		}
		return sqlite
	}
	// of holds every stage to the provider, the resource's table, op and
	// the first attempt, succeeded.
	of := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], stages []kit.ObservedStage, table string, op quarry.Operation) {
		t.Helper()
		for _, s := range stages {
			assert.Equal(t, r.Table().Provider().Name(), s.Provider, "stage %q", s.Name)
			assert.Equal(t, table, s.Table, "stage %q", s.Name)
			assert.Equal(t, op, s.Operation, "stage %q", s.Name)
			assert.Equal(t, 1, s.Attempt, "stage %q", s.Name)
		}
	}
	succeeded := func(t *testing.T, stages []kit.ObservedStage) {
		t.Helper()
		for _, s := range stages {
			assert.NoError(t, s.Err, "stage %q", s.Name)
		}
	}
	rename := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], id, body string) quarry.UpdateResult[quarrytest.ExecItem] {
		t.Helper()
		p, err := r.Table().ParseMergePatch([]byte(body))
		require.NoError(t, err)
		res, err := r.Update(t.Context(), p, quarry.ByID(id), kit.ExecScope(), quarry.Increment("version"))
		require.NoError(t, err)
		return res
	}
	listing := url.Values{filter.ParamIncludeTotal: {"exact"}, filter.ParamInclude: {"tags"}, filter.ParamSort: {"id"}}

	t.Run("a list reports each statement, as its plan describes it, and the rows it read", func(t *testing.T) {
		r, _, rec := open(t)
		req, err := r.Table().ParseList(listing)
		require.NoError(t, err)
		page, err := r.List(t.Context(), req, kit.ExecScope())
		require.NoError(t, err)
		stages := rec.Take(t)
		assert.Equal(t, on(
			[]string{"page", "count", "include tags"},
			[]string{"acquire", "page", "count", "include tags"},
		), kit.StageNames(stages))
		of(t, r, stages, "exec_items", quarry.OperationList)
		succeeded(t, stages)
		assert.Equal(t, int64(len(page.Items)), stageNamed(t, stages, "page").Rows)
		include := stageNamed(t, stages, "include tags")
		assert.Equal(t, observe.StageInclude, include.Name)
		assert.Equal(t, "tags", include.Relation, "the include's relation is its own field")
		assert.Equal(t, int64(1), include.Rows, "e1's one pair")
		assert.Equal(t, int64(1), stageNamed(t, stages, "count").Rows)
		plan, err := quarryplan.List(r.Table(), req, kit.ExecScope())
		require.NoError(t, err)
		described := plan.Describe()
		assert.Equal(t, quarry.OperationList, described.Operation)
		assert.Equal(t, "exec_items", described.Table)
		// A plan describes its statements; the wait for a connection to
		// send them on is the provider's.
		statements := slices.DeleteFunc(slices.Clone(stages), func(s kit.ObservedStage) bool {
			del := s.Name == observe.StageAcquire
			return del
		})
		require.Len(t, described.Stages, len(statements))
		for i, s := range described.Stages {
			assert.Equal(t, statements[i].Name, s.Name)
			assert.Equal(t, statements[i].Relation, s.Relation)
			if s.Name != observe.StageInclude {
				assert.Equal(t, statements[i].Params, s.Params, "stage %q binds what its plan describes", s.Name)
			}
		}
		page0 := stageNamed(t, stages, "page")
		require.NotEmpty(t, page0.Params, "the page binds its scope's tenant")
		for _, param := range page0.Params {
			assert.NotContains(t, param, "t1", "a parameter is described by its type, never its value")
		}
	})

	t.Run("a list in one snapshot reports the statements that begin and end it", func(t *testing.T) {
		r, _, rec := open(t)
		req, err := r.Table().ParseList(listing)
		require.NoError(t, err)
		_, err = r.List(t.Context(), req, kit.ExecScope(), quarry.OneSnapshot())
		require.NoError(t, err)
		stages := rec.Take(t)
		assert.Equal(t, on(
			[]string{"begin", "page", "count", "include tags", "commit"},
			[]string{"acquire", "begin", "page", "count", "include tags", "commit"},
		), kit.StageNames(stages))
		of(t, r, stages, "exec_items", quarry.OperationList)
		succeeded(t, stages)
	})

	t.Run("a count reports its count alone, and an existence check its key's page", func(t *testing.T) {
		r, _, rec := open(t)
		req, err := r.Table().ParseList(listing)
		require.NoError(t, err)
		count, err := r.Table().Count(t.Context(), req, kit.ExecScope())
		require.NoError(t, err)
		assert.Equal(t, quarry.RowCount{N: 2}, count)
		stages := rec.Take(t)
		assert.Equal(t, on([]string{"count"}, []string{"acquire", "count"}), kit.StageNames(stages), "no page, include or facets")
		of(t, r, stages, "exec_items", observe.OperationCount)
		succeeded(t, stages)

		bounded, err := r.Table().Count(t.Context(), req, kit.ExecScope(), quarry.UpTo(1))
		require.NoError(t, err)
		assert.Equal(t, quarry.RowCount{N: 1, AtLeast: true}, bounded)
		stages = rec.Take(t)
		assert.Equal(t, on([]string{"count"}, []string{"acquire", "count"}), kit.StageNames(stages))
		of(t, r, stages, "exec_items", observe.OperationCount)

		found, err := r.Table().Exists(t.Context(), quarry.Key{"e1"}, kit.ExecScope())
		require.NoError(t, err)
		assert.True(t, found)
		stages = rec.Take(t)
		assert.Equal(t, on([]string{"page"}, []string{"acquire", "page"}), kit.StageNames(stages), "no include, count or lock")
		of(t, r, stages, "exec_items", observe.OperationExists)
		succeeded(t, stages)
		assert.Equal(t, int64(1), stageNamed(t, stages, "page").Rows, "the key's row alone")
		plan, err := quarryplan.Count(r.Table(), req, kit.ExecScope(), quarry.UpTo(1))
		require.NoError(t, err)
		described := plan.Describe()
		assert.Equal(t, observe.OperationCount, described.Operation)
		require.Len(t, described.Stages, 1)
		assert.Equal(t, observe.StageCount, described.Stages[0].Name)
	})

	t.Run("the list route counts a total of no rows", func(t *testing.T) {
		r, _, rec := open(t)
		routes, err := exchange.Routes(r, func(context.Context, exchange.Request) (quarry.Scope, error) {
			scope := kit.ExecScope()
			return scope, nil
		})
		require.NoError(t, err)
		query := url.Values{filter.ParamPageSize: {"0"}, filter.ParamIncludeTotal: {"exact"}, "name": {"one"}}
		res := kit.ServeRoute(t, routes, "", exchange.Request{Method: http.MethodGet, Query: query})
		require.Equal(t, http.StatusOK, res.Status)
		body, err := json.Marshal(res.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"items":[],"page_info":{"has_next_page":false,"has_prev_page":false,"total_count":1}}`, string(body))
		stages := rec.Take(t)
		assert.Equal(t, on([]string{"count"}, []string{"acquire", "count"}), kit.StageNames(stages))
		of(t, r, stages, "exec_items", observe.OperationCount)
	})

	t.Run("an update reports its statements and the transaction of its own they run in", func(t *testing.T) {
		r, _, rec := open(t)
		res := rename(t, r, "e1", `{"name":"renamed","tags":["blue"]}`)
		stages := rec.Take(t)
		assert.Equal(t, on(
			[]string{"begin", "owner", "relations", "relations", "commit"},
			[]string{"acquire", "begin", "owner", "relations", "relations", "commit"},
		), kit.StageNames(stages))
		of(t, r, stages, "exec_items", quarry.OperationUpdate)
		succeeded(t, stages)
		assert.Equal(t, int64(1), stageNamed(t, stages, "owner").Rows, "the one row written")
		assert.Equal(t, res.RelationRows, stageRows(stages, "relations"), "the pairs changed")
	})

	t.Run("an update batch reports its targets' read and its writes", func(t *testing.T) {
		r, _, rec := open(t)
		var rows []quarry.RowUpdate
		for _, id := range []string{"e1", "e2"} {
			p, err := r.Table().ParseMergePatch([]byte(`{"name":"batched"}`))
			require.NoError(t, err)
			rows = append(rows, quarry.RowUpdate{Key: quarry.Key{id}, Patch: p})
		}
		_, err := r.UpdateBatch(t.Context(), rows, kit.ExecScope())
		require.NoError(t, err)
		stages := rec.Take(t)
		assert.Equal(t, on(
			[]string{"begin", "current", "owner", "commit"},
			[]string{"acquire", "begin", "current", "owner", "commit"},
		), kit.StageNames(stages))
		of(t, r, stages, "exec_items", observe.OperationUpdateBatch)
		succeeded(t, stages)
		assert.Equal(t, int64(2), stageNamed(t, stages, "current").Rows)
		assert.Equal(t, int64(2), stageNamed(t, stages, "owner").Rows)
	})

	// A transaction of the provider's own that the database aborts to keep
	// transactions serializable (quarry.ErrSerialization) runs again from its
	// acquire, each attempt's stages under its number: a one-snapshot list
	// after a failure at any statement or at its COMMIT, since its reads
	// hold only once it commits, and an update alike. After one aborted
	// attempt the next commits: the list returns that attempt's page alone,
	// as a plain list reads it, and the update writes once. With every
	// attempt aborted, the request fails with quarry.ErrSerialization once
	// its attempts run out, each having ended at its own failure.
	t.Run("a transaction the database aborts runs again, each attempt's stages under its number", func(t *testing.T) {
		if b.Engine != kit.Cockroach {
			t.Skip("CockroachDB's sessions inject the aborts at a read and at COMMIT; quarrypgx's retries are held by its retry_integration_test.go")
		}
		listed := []string{"acquire", "begin", "page", "count", "include tags", "commit"}
		updated := []string{"acquire", "begin", "owner", "commit"}
		for _, inj := range []struct {
			name, setting string
			// list and update are an aborted attempt's stages, and failed
			// the one the injected 40001 ends.
			list, update         []string
			listFailed, upFailed string
		}{
			{
				name: "at a statement", setting: "inject_retry_errors_enabled",
				list: []string{"acquire", "begin", "page", "count", "include tags", "commit", "rollback"}, listFailed: "include tags",
				update: []string{"acquire", "begin", "owner", "rollback"}, upFailed: "owner",
			},
			{
				name: "at the commit", setting: "inject_retry_errors_on_commit_enabled",
				list: listed, listFailed: "commit",
				update: updated, upFailed: "commit",
			},
		} {
			// between renames e1 and tags it blue, committed between the
			// aborted attempt and the next, so a page that kept the aborted
			// attempt's rows would show e1 as it was.
			between := []string{
				`UPDATE exec_items SET name = 'between' WHERE id = 'e1'`,
				`INSERT INTO exec_tags VALUES ('e1','blue','t1')`,
			}
			open := func(t *testing.T, failing int) (*quarry.Resource[quarrytest.ExecItem], *kit.RetryInjector) {
				t.Helper()
				obs := &kit.RetryInjector{Setting: inj.setting, Between: between}
				r, db := kit.OpenExec(t, b.With(kit.Injected(obs)))
				obs.Arm(t, db, failing)
				return r, obs
			}
			// aborted are the stages of stages that ended with the injected
			// failure.
			aborted := func(t *testing.T, stages []kit.ObservedStage) []string {
				t.Helper()
				var failed []string
				for i, s := range stages {
					if s.Err == nil || errors.Is(s.Err, observe.ErrStageNotRun) {
						continue
					}
					require.ErrorIs(t, s.Err, quarry.ErrSerialization, "stage %s", kit.AttemptStages(stages)[i])
					failed = append(failed, kit.AttemptStages(stages)[i])
				}
				return failed
			}
			t.Run(inj.name+", a one-snapshot list commits at its second attempt", func(t *testing.T) {
				r, obs := open(t, 1)
				req, err := r.Table().ParseList(listing)
				require.NoError(t, err)
				page, err := r.List(t.Context(), req, kit.ExecScope(), quarry.OneSnapshot())
				require.NoError(t, err)
				require.NoError(t, obs.Err)
				stages := obs.Take(t)
				assert.Equal(t, numbered(inj.list, listed), kit.AttemptStages(stages))
				assert.Equal(t, []string{"1 " + inj.listFailed}, aborted(t, stages))
				assert.Equal(t, kit.ListPage(t, r, req, kit.ExecScope()), page, "the committed attempt's page alone, as a plain list reads it")
				require.NotEmpty(t, page.Items)
				assert.Equal(t, "between", page.Items[0].Name, "e1 as the committed attempt read it")
				assert.Equal(t, map[string][]string{"e1": {"blue", "red"}}, page.Relations["tags"])
			})
			t.Run(inj.name+", an update commits at its second attempt", func(t *testing.T) {
				r, obs := open(t, 1)
				res := rename(t, r, "e1", `{"name":"renamed"}`)
				require.NoError(t, obs.Err)
				stages := obs.Take(t)
				assert.Equal(t, numbered(inj.update, updated), kit.AttemptStages(stages))
				assert.Equal(t, []string{"1 " + inj.upFailed}, aborted(t, stages))
				require.Len(t, res.Changed, 1)
				assert.Equal(t, int64(2), res.Changed[0].Version, "written once")
			})
			t.Run(inj.name+", a request whose every attempt is aborted fails once its attempts run out", func(t *testing.T) {
				r, obs := open(t, 0)
				req, err := r.Table().ParseList(listing)
				require.NoError(t, err)
				_, err = r.List(t.Context(), req, kit.ExecScope(), quarry.OneSnapshot())
				require.ErrorIs(t, err, quarry.ErrSerialization)
				listStages := obs.Take(t)
				p, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
				require.NoError(t, err)
				_, err = r.Update(t.Context(), p, quarry.ByID("e1"), kit.ExecScope(), quarry.Increment("version"))
				require.ErrorIs(t, err, quarry.ErrSerialization)
				updateStages := obs.Take(t)
				for _, tc := range []struct {
					stages []kit.ObservedStage
					each   []string
					failed string
				}{
					{listStages, inj.list, inj.listFailed},
					{updateStages, inj.update, inj.upFailed},
				} {
					n := len(tc.stages) / len(tc.each)
					require.GreaterOrEqual(t, n, 2, "the request runs again: %v", kit.AttemptStages(tc.stages))
					var each [][]string
					var failed []string
					for i := range n {
						each = append(each, tc.each)
						failed = append(failed, strconv.Itoa(i+1)+" "+tc.failed)
					}
					assert.Equal(t, numbered(each...), kit.AttemptStages(tc.stages))
					assert.Equal(t, failed, aborted(t, tc.stages), "each attempt ends at its own failure")
				}
				obs.Disarm(t)
				e1 := kit.ListPage(t, r, req, kit.ExecScope()).Items[0]
				assert.Equal(t, "one", e1.Name, "no attempt wrote")
				assert.Equal(t, int64(1), e1.Version)
			})
		}
	})

	t.Run("a transaction the provider began reports its own begin and settle, and each update's savepoint", func(t *testing.T) {
		for _, settle := range []string{"commit", "rollback"} {
			t.Run(settle, func(t *testing.T) {
				r, _, rec := open(t)
				tx, err := r.Table().Provider().Begin(t.Context())
				require.NoError(t, err)
				scoped, err := r.In(tx)
				require.NoError(t, err)
				rename(t, scoped, "e1", `{"name":"renamed"}`)
				if settle == "commit" {
					require.NoError(t, tx.Commit(t.Context()))
				} else {
					require.NoError(t, tx.Rollback(t.Context()))
				}
				require.NoError(t, tx.Rollback(t.Context()), "a rollback of a settled transaction does nothing")
				stages := rec.Take(t)
				require.Equal(t, on(
					[]string{"begin", "savepoint", "owner", "release savepoint", settle},
					[]string{"acquire", "begin", "savepoint", "owner", "release savepoint", settle},
				), kit.StageNames(stages))
				began := 1
				if b.PostgresFamily() {
					began = 2
				}
				of(t, r, slices.Concat(stages[:began], stages[len(stages)-1:]), "", observe.OperationTransaction)
				of(t, r, stages[began:len(stages)-1], "exec_items", quarry.OperationUpdate)
				succeeded(t, stages)
			})
		}
	})

	t.Run("a failed stage reports its failure, and the savepoint's undo follows", func(t *testing.T) {
		r, db, rec := open(t)
		failing := execFailureOf(t, b, r, db)
		tx, err := r.Table().Provider().Begin(t.Context())
		require.NoError(t, err)
		defer func() { require.NoError(t, tx.Rollback(t.Context())) }()
		rec.Take(t)
		err = failing.run(t, tx)
		require.Error(t, err)
		stages := rec.Take(t)
		require.NotEmpty(t, stages)
		var failed []kit.ObservedStage
		for _, s := range stages {
			if s.Err != nil {
				failed = append(failed, s)
			}
		}
		require.Len(t, failed, 1, "one stage failed: %v", kit.StageNames(stages))
		assert.Equal(t, failing.statement, failed[0].Statement())
		require.ErrorIs(t, err, failed[0].Err, "the stage's failure is the update's")
		_, named := errors.AsType[*quarryerr.StatementError](failed[0].Err)
		assert.False(t, named, "a stage ends with the cause, which the update's error names: %v", failed[0].Err)
		assert.Equal(t, observe.StageRollbackToSavepoint, stages[len(stages)-1].Name)
	})

	t.Run("a failure in a batch ends the statements sent after it as not run", func(t *testing.T) {
		r, db, rec := open(t)
		missing := quarry.MustNew[execMissing](r.Table().Provider(), "exec_missing", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		req, err := missing.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}})
		require.NoError(t, err)
		droppedAfterCheck(t, b, r.Table().Provider(), db)
		rec.Take(t)
		_, err = missing.List(t.Context(), req, kit.ExecScope())
		require.Error(t, err)
		stages := rec.Take(t)
		// PostgreSQL's statements go in one batch; SQLite's one at a time,
		// so the count never starts.
		require.Equal(t, on([]string{"page"}, []string{"acquire", "page", "count"}), kit.StageNames(stages))
		page := stageNamed(t, stages, "page")
		require.Error(t, page.Err)
		require.ErrorIs(t, err, page.Err)
		_, named := errors.AsType[*quarryerr.StatementError](page.Err)
		assert.False(t, named, "a stage ends with the cause, which the request's error names: %v", page.Err)
		if b.PostgresFamily() {
			assert.ErrorIs(t, stageNamed(t, stages, "count").Err, observe.ErrStageNotRun)
		}
	})

	// A panic as a row is read ends the stage it ran in as panicked and
	// every later stage of its batch as not run: each stage the request
	// started ends once, and the transaction the request began is rolled
	// back, unless the batch held its COMMIT, which the server runs as the
	// rest of the batch is read off the connection.
	panicking := []struct {
		name string
		run  func(t *testing.T, panics *quarry.Resource[execPanicItem])
		want []string
		// panicked is the stage the panic ran in.
		panicked string
	}{
		{
			name: "a list with its total",
			run: func(t *testing.T, panics *quarry.Resource[execPanicItem]) {
				req, err := panics.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}})
				require.NoError(t, err)
				_, _ = panics.List(t.Context(), req, quarry.Scope{})
			},
			want:     on([]string{"page"}, []string{"acquire", "page", "count"}),
			panicked: "page",
		},
		{
			name: "a list in one snapshot",
			run: func(t *testing.T, panics *quarry.Resource[execPanicItem]) {
				req, err := panics.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}})
				require.NoError(t, err)
				_, _ = panics.List(t.Context(), req, quarry.Scope{}, quarry.OneSnapshot())
			},
			want: on(
				[]string{"begin", "page", "rollback"},
				[]string{"acquire", "begin", "page", "count", "commit"},
			),
			panicked: "page",
		},
		{
			name: "an update",
			run: func(t *testing.T, panics *quarry.Resource[execPanicItem]) {
				renaming, err := panics.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
				require.NoError(t, err)
				_, _ = panics.Update(t.Context(), renaming, quarry.ByID("p1"), quarry.Scope{})
			},
			want:     on([]string{"begin", "owner", "rollback"}, []string{"acquire", "begin", "owner"}),
			panicked: "owner",
		},
		{
			name: "an update that skips unchanged rows",
			run: func(t *testing.T, panics *quarry.Resource[execPanicItem]) {
				renaming, err := panics.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
				require.NoError(t, err)
				_, _ = panics.Update(t.Context(), renaming, quarry.ByID("p1"), quarry.Scope{}, quarry.SkipUnchanged())
			},
			// SQLite runs Current before Owner starts.
			want:     on([]string{"begin", "current", "rollback"}, []string{"acquire", "begin", "current", "owner"}),
			panicked: "current",
		},
	}
	for _, tc := range panicking {
		t.Run("a panic in "+tc.name+" ends the stage it ran in as panicked and the later ones as not run", func(t *testing.T) {
			r, db, rec := open(t)
			panics := execPanics(r.Table().Provider())
			b.Load(t, db, execPanicTable(), [][]any{execPanicRow()})
			require.NoError(t, r.Table().Provider().Check(t.Context()))
			rec.Take(t)
			assert.PanicsWithValue(t, execPanicked, func() { tc.run(t, panics) })
			stages := rec.Take(t)
			require.Equal(t, tc.want, kit.StageNames(stages))
			after := false
			for _, s := range stages {
				switch {
				case s.Statement() == tc.panicked:
					require.ErrorIs(t, s.Err, observe.ErrStagePanicked, "stage %q", s.Name)
					after = true
				case s.Name == observe.StageRollback:
					require.NoError(t, s.Err, "the rollback that follows")
				case after:
					require.ErrorIs(t, s.Err, observe.ErrStageNotRun, "stage %q of the batch after the panic", s.Name)
				default:
					require.NoError(t, s.Err, "stage %q before the panic", s.Name)
				}
			}
		})
	}

	t.Run("an observer that panics, or returns a nil context, leaves nothing held, so the next request proceeds", func(t *testing.T) {
		requests := []struct {
			name string
			run  func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem])
		}{
			{"a list", func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				req, err := r.Table().ParseList(listing)
				require.NoError(t, err)
				_, err = r.List(t.Context(), req, kit.ExecScope())
				require.NoError(t, err)
			}},
			{"a list in one snapshot", func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				req, err := r.Table().ParseList(listing)
				require.NoError(t, err)
				_, err = r.List(t.Context(), req, kit.ExecScope(), quarry.OneSnapshot())
				require.NoError(t, err)
			}},
			{"an update", func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				rename(t, r, "e1", `{"name":"renamed","tags":["blue"]}`)
			}},
			{"a transaction", func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) {
				tx, err := r.Table().Provider().Begin(t.Context())
				require.NoError(t, err)
				defer func() { _ = tx.Rollback(t.Context()) }()
				scoped, err := r.In(tx)
				require.NoError(t, err)
				rename(t, scoped, "e1", `{"name":"renamed"}`)
				require.NoError(t, tx.Commit(t.Context()))
			}},
		}
		for _, req := range requests {
			// The stages the request runs, counted on a database of their
			// own; the observer panics at each in turn.
			counter := &kit.StageRecorder{}
			counted, _ := kit.OpenExec(t, b.With(kit.Observing(counter)))
			counter.Take(t)
			req.run(t, counted)
			stages := len(counter.Take(t))
			for _, mistake := range []observerMistake{panicsAtStart, panicsAtEnd, returnsNilContext} {
				for at := range stages {
					t.Run(fmt.Sprintf("%s, as stage %d %s", req.name, at, mistake), func(t *testing.T) {
						obs := &panickingObserver{at: at, mistake: mistake}
						r, _ := kit.OpenExec(t, b.With(kit.Observing(obs), kit.OneConnection()))
						obs.arm(t)
						recovered := func() (v any) {
							defer func() { v = recover() }()
							req.run(t, r)
							return nil
						}()
						require.True(t, obs.hasFired(), "the observer panics at stage %d of the request's %d", at, stages)
						mistake.requirePanic(t, recovered)
						obs.Take(t)
						// Bounded: a connection the request kept would hold
						// the pool's only one, a write it left open the
						// writer or SQLite's write lock, so the update would
						// wait for it.
						ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
						defer cancel()
						p, err := r.Table().ParseMergePatch([]byte(`{"name":"next"}`))
						require.NoError(t, err)
						_, err = r.Update(ctx, p, quarry.ByID("e2"), kit.ExecScope())
						require.NoError(t, err, "the next request proceeds")
					})
				}
			}
		}
	})

	// Where the release is sent with the write's last statement, it has run by the
	// time that statement's stage ends: a panic from then until its own stage has
	// begun aborts the transaction.
	t.Run("a write in a transaction whose observer panics, the panic recovered and the transaction committed, is kept once its savepoint is released and not before", func(t *testing.T) {
		write := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem], tx *quarry.Tx) {
			scoped, err := r.In(tx)
			require.NoError(t, err)
			rename(t, scoped, "e1", `{"name":"renamed"}`)
		}
		// The stages the write runs in a transaction, counted on a database
		// of their own; the observer panics at each in turn.
		counter := &kit.StageRecorder{}
		counted, _ := kit.OpenExec(t, b.With(kit.Observing(counter)))
		tx, err := counted.Table().Provider().Begin(t.Context())
		require.NoError(t, err)
		counter.Take(t)
		write(t, counted, tx)
		stages := counter.Take(t)
		require.NoError(t, tx.Rollback(t.Context()))
		for _, mistake := range []observerMistake{panicsAtStart, panicsAtEnd, returnsNilContext} {
			for at, stage := range stages {
				t.Run(fmt.Sprintf("as stage %d (%s) %s", at, stage.Name, mistake), func(t *testing.T) {
					obs := &panickingObserver{at: at, mistake: mistake}
					r, _ := kit.OpenExec(t, b.With(kit.Observing(obs), kit.OneConnection()))
					before, err := r.Get(t.Context(), nil, quarry.Key{"e1"}, kit.ExecScope())
					require.NoError(t, err)
					tx, err := r.Table().Provider().Begin(t.Context())
					require.NoError(t, err)
					defer func() { _ = tx.Rollback(t.Context()) }()
					obs.arm(t)
					recovered := func() (v any) {
						defer func() { v = recover() }()
						write(t, r, tx)
						return nil
					}()
					mistake.requirePanic(t, recovered)
					releasing := stage.Name == observe.StageReleaseSavepoint && mistake != panicsAtEnd
					answered := at+1 < len(stages) && stages[at+1].Name == observe.StageReleaseSavepoint && mistake == panicsAtEnd
					err = tx.Commit(t.Context())
					if b.PostgresFamily() && (releasing || answered) {
						require.Error(t, err, "the transaction is aborted")
					} else {
						require.NoError(t, err, "the transaction stays usable")
					}
					after, err := r.Get(t.Context(), nil, quarry.Key{"e1"}, kit.ExecScope())
					require.NoError(t, err)
					released := stage.Name == observe.StageReleaseSavepoint && mistake == panicsAtEnd
					if released {
						assert.Equal(t, "renamed", after.Item.Name, "the savepoint was released: the write is the transaction's")
						return
					}
					assert.Equal(t, before.Item, after.Item, "the savepoint was rolled back to: the commit keeps nothing of the write")
				})
			}
		}
	})

	// The request waits for its observer, so a slow one delays it and does
	// nothing else; and a stage is the observer's to keep, so one that works
	// through them later, as an exporter does, reads what it was told.
	t.Run("an observer that is slow, or that reads its stages once the requests are over, changes no request's result", func(t *testing.T) {
		requests := func(t *testing.T, r *quarry.Resource[quarrytest.ExecItem]) []any {
			t.Helper()
			req, err := r.Table().ParseList(listing)
			require.NoError(t, err)
			page, err := r.List(t.Context(), req, kit.ExecScope())
			require.NoError(t, err)
			snapshot, err := r.List(t.Context(), req, kit.ExecScope(), quarry.OneSnapshot())
			require.NoError(t, err)
			renamed := rename(t, r, "e1", `{"name":"renamed","tags":["blue"]}`)
			refused, err := r.Table().ParseMergePatch([]byte(`{"name":"refused","tags":["forbidden"]}`))
			require.NoError(t, err)
			_, err = r.Update(t.Context(), refused, quarry.ByID("e1"), kit.ExecScope(), quarry.Increment("version"))
			require.Error(t, err)
			after, getErr := r.Get(t.Context(), nil, quarry.Key{"e1"}, kit.ExecScope())
			require.NoError(t, getErr)
			results := []any{page, snapshot, renamed, err.Error(), after}
			return results
		}
		unobserved, _ := kit.OpenExec(t, b)
		want := requests(t, unobserved)
		late := &lateObserver{delay: time.Millisecond}
		observed, _ := kit.OpenExec(t, b.With(kit.Observing(late)))
		assert.Equal(t, want, requests(t, observed))
		require.NotEmpty(t, late.told)
		for i, kept := range late.kept {
			assert.Equal(t, late.told[i], kept.String(), "a stage kept past its request says what it did as it ended")
		}
	})

	t.Run("a stage's parameters never carry the values it binds", func(t *testing.T) {
		r, _, rec := open(t)
		rename(t, r, "e2", `{"name":"a secret name","tags":["blue"]}`)
		for _, s := range rec.Take(t) {
			for _, param := range s.Params {
				for _, value := range []string{"e2", "t1", "secret", "blue"} {
					assert.NotContains(t, param, value, "stage %q parameter %q", s.Name, param)
				}
			}
		}
	})
}
