//go:build integration

package observertest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/corpus/provider"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryotel"
	"github.com/ashtonian/quarry/quarrypgx"
)

// databases are the engines the observers are held to.
func databases() []struct {
	name string
	kind kit.Kind
	open openObserved
} {
	all := []struct {
		name string
		kind kit.Kind
		open openObserved
	}{
		{"SQLite", kit.SQLite, openSQLite},
		{"PostgreSQL", kit.Postgres, openPostgres},
	}
	return all
}

// The corpus' cases that observe a provider, on one that tells the three
// observers too: every stage of their lists, writes, transactions, failures and
// panics, on the reader handle and off it, is logged, counted and traced once.
func TestObservers_KeepWhatTheProviderReports(t *testing.T) {
	observing := map[string]bool{"Observer": true, "Reader_ServesReadsOutsideATransaction": true}
	for _, database := range databases() {
		t.Run(database.name, func(t *testing.T) {
			ran := 0
			for _, c := range provider.Cases() {
				if !observing[c.Name] {
					continue
				}
				ran++
				t.Run(c.Name, func(t *testing.T) {
					t.Parallel()
					c.Run(t, engine(database.kind, database.open))
				})
			}
			assert.Equal(t, len(observing), ran, "the corpus holds each case")
		})
	}
}

// A transaction PostgreSQL aborts runs again under the next attempt's number,
// and each observer keeps both attempts: the first's failure and the second's
// success.
func TestObservers_KeepEachAttemptOfARetriedTransaction(t *testing.T) {
	o := newObserved(t, nil)
	retries := core.RetryPolicy{
		MaxAttempts: 2, Backoff: time.Millisecond, MaxBackoff: time.Millisecond,
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
	b := kit.SQLBackendOf(engine(kit.Postgres, func(t testing.TB, v kit.Variant, _ observe.Observer) (*quarry.Provider, *sql.DB) {
		t.Helper()
		p, db := openPostgresWith(t, v, o, quarrypgx.Retries(retries))
		return p, db
	}))
	r, db := kit.OpenExec(t, b)
	// A sequence keeps its count through the aborted attempt's rollback.
	dbtest.Exec(
		t, db,
		`CREATE SEQUENCE updates`,
		`CREATE FUNCTION abort_the_first() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF nextval('updates') = 1 THEN
				RAISE EXCEPTION 'aborted by the test' USING ERRCODE = '40001';
			END IF;
			RETURN NEW;
		END $$`,
		`CREATE TRIGGER abort_the_first BEFORE UPDATE ON exec_items FOR EACH ROW EXECUTE FUNCTION abort_the_first()`,
	)
	rename, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
	require.NoError(t, err)
	_, err = r.Update(t.Context(), rename, quarry.ByID("e1"), kit.ExecScope())
	require.NoError(t, err)

	o.hold(t)
	var attempts []string
	for _, kept := range o.logs(t) {
		if kept.Stage == string(observe.StageOwner) {
			attempts = append(attempts, fmt.Sprintf("%d %s", kept.Attempt, kept.Outcome))
			assert.Equal(t, kept.Attempt == 1, strings.Contains(kept.Err, "aborted by the test"), "attempt %d: %s", kept.Attempt, kept.Err)
		}
	}
	assert.Equal(t, []string{"1 error", "2 ok"}, attempts)
}

// boundedItem has a column narrower than its field, so a value past it is one
// PostgreSQL's driver refuses in an error that quotes the value.
type boundedItem struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,patch"`
	Level    int64  `json:"level"     db:"level"     quarry:"filter,patch"`
}

// Each round sends requests of the same shapes with ids, names, levels and a
// tenant of its own, some of which fail in an error that quotes them. The
// series the first round made are every series the rounds after it use, and no
// label holds a value one sent: a label that took a value, a key or an error's
// text would have a value more each round.
func TestPrometheusLabels_DoNotGrowWithTheRequests(t *testing.T) {
	const rounds = 12
	for _, database := range databases() {
		t.Run(database.name, func(t *testing.T) {
			o := newObserved(t, nil)
			p, db := database.open(t, kit.Variant{Settle: core.DefaultSettleTimeout}, o)
			dbtest.Exec(t, db, `CREATE TABLE bounded_items (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, level SMALLINT NOT NULL)`)
			r := quarry.MustNew[boundedItem](p, "bounded_items", quarry.TenantColumn("tenant_id"))
			require.NoError(t, p.Check(t.Context()))
			o.witness.reports = nil

			sendRound(t, r, 0)
			first := o.metrics(t)
			require.NotEmpty(t, first)
			for round := 1; round < rounds; round++ {
				sendRound(t, r, round)
			}
			after := o.metrics(t)
			for l := range after {
				assert.Contains(t, first, l, "a later round made a series of its own")
				for _, value := range []string{l.Provider, l.Table, l.Operation, l.Stage, l.Relation, l.Reader, l.Outcome} {
					assert.NotContains(t, value, "sent-", "a label holds a value a request sent")
				}
			}

			quoted := map[string]bool{}
			for _, kept := range o.witness.taken() {
				if kept.Err != "" {
					quoted[kept.Err] = true
				}
			}
			if database.kind == kit.Postgres {
				assert.GreaterOrEqual(t, len(quoted), rounds, "the rounds' failures quote what each sent, as a label of their text would")
			}
		})
	}
}

// sendRound sends one round's requests, every value of theirs its own.
func sendRound(t *testing.T, r *quarry.Resource[boundedItem], round int) {
	t.Helper()
	ctx := t.Context()
	scope := quarry.Scope{Tenant: fmt.Sprintf("sent-tenant-%d", round)}
	id := fmt.Sprintf("sent-id-%d", round)
	name := fmt.Sprintf("sent-name-%d", round)
	created := kit.Batch(t, r, fmt.Sprintf(`[{"id":%q,"name":%q,"level":%d}]`, id, name, round))
	_, err := r.Create(ctx, created, scope)
	require.NoError(t, err)
	_, err = r.Create(ctx, created, scope)
	require.ErrorIs(t, err, quarry.ErrConflict)

	req, err := r.Table().ParseList(url.Values{"name": {name}, filter.ParamIncludeTotal: {"exact"}})
	require.NoError(t, err)
	page, err := r.List(ctx, req, scope)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	_, err = r.Get(ctx, nil, quarry.Key{id + "-absent"}, scope)
	require.ErrorIs(t, err, quarry.ErrNotFound)

	raise, err := r.Table().ParseMergePatch(fmt.Appendf(nil, `{"level":%d}`, 1_000_000+round))
	require.NoError(t, err)
	_, err = r.Update(ctx, raise, quarry.ByID(id), scope)
	bounded := r.Table().Provider().Name() == string(kit.Postgres)
	if bounded {
		require.Error(t, err, "a SMALLINT holds no such level")
	} else {
		require.NoError(t, err)
	}
	_, err = r.Delete(ctx, quarry.ByID(id), scope)
	require.NoError(t, err)
}

// Requests at once through one set of observers, which two providers share, are
// each kept whole.
func TestObservers_ConcurrentRequestsOfTwoProviders(t *testing.T) {
	o := newObserved(t, nil)
	// Each database is open before the first request starts, since one that has
	// no server skips the test.
	var lists []func() error
	for _, database := range databases() {
		shared := engine(database.kind, func(t testing.TB, v kit.Variant, _ observe.Observer) (*quarry.Provider, *sql.DB) {
			t.Helper()
			p, db := database.open(t, v, o)
			return p, db
		})
		r, _ := kit.OpenExec(t, kit.SQLBackendOf(shared))
		req, err := r.Table().ParseList(url.Values{filter.ParamInclude: {"tags"}})
		require.NoError(t, err)
		lists = append(lists, func() error {
			_, listErr := r.List(t.Context(), req, kit.ExecScope())
			return listErr
		})
	}
	var requests sync.WaitGroup
	for _, list := range lists {
		for range 8 {
			requests.Go(func() {
				for range 5 {
					err := list()
					assert.NoError(t, err)
				}
			})
		}
	}
	requests.Wait()
	o.hold(t)
}

// A stage's span is a child of the request's, the span of the context the
// request was given, which is the application's to end.
func TestTraces_AreUnderTheRequestsSpan(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tracing := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	r, _ := kit.OpenExec(t, kit.SQLBackendOf(engine(kit.SQLite, func(t testing.TB, v kit.Variant, _ observe.Observer) (*quarry.Provider, *sql.DB) {
		t.Helper()
		p, db := openSQLite(t, v, quarryotel.New(tracing))
		return p, db
	})))
	opened := len(spans.Ended())
	ctx, request := tracing.Tracer("test").Start(t.Context(), "request")
	req, err := r.Table().ParseList(url.Values{filter.ParamInclude: {"tags"}})
	require.NoError(t, err)
	_, err = r.List(ctx, req, kit.ExecScope(), quarry.OneSnapshot())
	require.NoError(t, err)
	assert.True(t, request.IsRecording(), "the application's span is still open")
	request.End()

	var names []string
	for _, span := range spans.Ended()[opened:] {
		name := span.Name()
		if name == "request" {
			continue
		}
		names = append(names, name)
		assert.Equal(t, request.SpanContext().SpanID(), span.Parent().SpanID(), "%s is under the request's span", name)
		assert.Equal(t, request.SpanContext().TraceID(), span.SpanContext().TraceID())
	}
	assert.Equal(t, []string{"list begin", "list page", "list include tags", "list commit"}, names)
}
