//go:build integration

package plans

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"math"
	"os"
	"runtime/pprof"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// The workload is the corpus's benchmark half: the catalog of
// workload_data.go, seeded once, and the requests a catalog API serves over
// it, each a case of workload_cases.go. On every engine a case's request
// runs through quarry's resources and must answer as the golden answer in
// quarry's testdata/workload.json records it, making no more allocations
// than the case's budget on that engine, and on PostgreSQL and CockroachDB
// the round trips and the pool acquires its budget names. A hand-written
// statement must answer alike, and the plan of every statement quarry sends
// is read and held to the case's budget on that engine: the indexes it
// reads through, the tables it may read whole, whether it may sort, the
// rows it may read, and its estimates against the rows produced.
// RunWorkload judges every case; BenchWorkload judges each, then times
// quarry's request and the hand-written statements.

// wlCase is one request of the workload.
type wlCase struct {
	name string
	// quarry prepares the request on c and returns its run: parsing the
	// request and answering it through the resource, as a handler does.
	quarry func(t testing.TB, c wlCatalog) wlRun
	// hand prepares the hand-written statements on q's engine that answer
	// the request alike.
	hand func(t testing.TB, q wlSQL) wlRun
	// statements are the statements quarry sends for the request, by role
	// (page, count, facets, include, lock, owner), whose plans the budgets
	// judge. It is nil for a create, whose inserts read no table.
	statements func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement
	// budgets are each statement's budget, by engine and role. CockroachDB
	// takes PostgreSQL's unless it names its own, and a role without one
	// takes the zero budget.
	budgets map[kit.Kind]map[string]wlBudget
	// allocs is the most allocations quarry's request may make a run, by
	// engine (wlAllocations), under the race detector too: work a request
	// does for each row it reads, rather than each row it answers, overruns
	// it many times. Every case names one for every engine, CockroachDB
	// taking PostgreSQL's unless it names its own.
	allocs map[kit.Kind]float64
	// traffic is the round trips quarry's request makes and the connections
	// it acquires from the pool, a run, on PostgreSQL and CockroachDB, which
	// takes PostgreSQL's unless it names its own. They are counted on a
	// connection just used that has prepared the request's statements, so
	// neither a statement's first preparation nor the pool's ping of a
	// connection idle for a second is among them (wlTraffic). Every case
	// names them, and a request that takes fewer fails as one that takes
	// more does, so a budget is always what the request takes.
	traffic map[kit.Kind]kit.Traffic
}

// allocating is c with its allocation budgets.
func (c wlCase) allocating(budgets map[kit.Kind]float64) wlCase {
	c.allocs = budgets
	return c
}

// sending is c with its budgets of round trips and pool acquires.
func (c wlCase) sending(budgets map[kit.Kind]kit.Traffic) wlCase {
	c.traffic = budgets
	return c
}

// wlRun answers a request once.
type wlRun func(ctx context.Context) (wlAnswer, error)

// wlAnswer is what a request answers, in a form quarry's answer and the
// hand-written statements' share: a page's product ids and whether more
// follow, its total, its includes, a facet request's buckets, an update's
// rows, or the products a create stored, each with its place among them for
// its id.
type wlAnswer struct {
	IDs      []int64                         `json:"ids,omitempty"`
	HasNext  bool                            `json:"has_next,omitempty"`
	Total    *int64                          `json:"total,omitempty"`
	Includes map[string][]string             `json:"includes,omitempty"`
	Facets   map[string][]filter.FacetBucket `json:"facets,omitempty"`
	Updated  []wlUpdated                     `json:"updated,omitempty"`
	Retagged *wlRetagged                     `json:"retagged,omitempty"`
	Created  []wlProduct                     `json:"created,omitempty"`
}

// canonical is a as the golden answers record it: JSON's, in which an
// empty list or map is none, and a document's members in one order, where
// each engine keeps its own.
func (a wlAnswer) canonical(t testing.TB) wlAnswer {
	t.Helper()
	data, err := json.Marshal(a)
	require.NoError(t, err)
	var out wlAnswer
	require.NoError(t, json.Unmarshal(data, &out))
	for i, p := range out.Created {
		var attrs map[string]any
		require.NoError(t, json.Unmarshal(p.Attrs, &attrs))
		ordered, err := json.Marshal(attrs)
		require.NoError(t, err)
		out.Created[i].Attrs = ordered
	}
	return out
}

// wlUpdated is a row an update left, by the columns the workload's updates
// write.
type wlUpdated struct {
	ID     int64   `json:"id"`
	Status string  `json:"status"`
	Price  float64 `json:"price"`
}

// wlRetagged is what a change of memberships moved: the products, and the
// pairs it removed and wrote.
type wlRetagged struct {
	Products int   `json:"products"`
	Pairs    int64 `json:"pairs"`
}

// wlWorld is the seeded catalog on one engine.
type wlWorld struct {
	engine  kit.Engine
	catalog wlCatalog
	db      *sql.DB
	// meter reads the traffic of the provider's pool, on the engines that
	// have one.
	meter *kit.TrafficMeter
}

func openWorkload(t testing.TB, engine kit.Engine) wlWorld {
	t.Helper()
	b := kit.SQLBackendOf(engine, kit.Metered(&kit.TrafficMeter{}))
	p, db := b.Open(t)
	w := wlWorld{engine: engine, catalog: wlResources(t, p), db: db, meter: b.Variant.Meter}
	wlSeed(t, b, db)
	quarrytest.Checked(t, p)
	return w
}

// RunWorkload judges every case of the workload on engine: its answer
// against the golden answer and the hand-written statements', and its
// allocations, its traffic and each statement's plan against its budgets.
// With -update the golden answers are rewritten from quarry's.
func RunWorkload(t *testing.T, engine kit.Engine) {
	w := openWorkload(t, engine)
	golden := wlGolden(t)
	answers := map[string]wlAnswer{}
	for _, c := range wlCases() {
		t.Run(c.name, func(t *testing.T) {
			answers[c.name] = w.judge(t, c, golden)
		})
	}
	if kit.Updating() && !t.Failed() {
		wlWriteGolden(t, answers)
	}
}

// BenchWorkload judges each case of the workload on engine as RunWorkload
// does, then times quarry's request (case/quarry) and the hand-written
// statements (case/sql). Each timing runs under the pprof
// labels case and path, so a CPU profile of the run separates them
// (go tool pprof -tagfocus=path=quarry).
func BenchWorkload(b *testing.B, engine kit.Engine) {
	w := openWorkload(b, engine)
	golden := wlGolden(b)
	for _, c := range wlCases() {
		w.judge(b, c, golden)
		runs := map[string]wlRun{"quarry": c.quarry(b, w.catalog), "sql": c.hand(b, w.sql(b))}
		for _, path := range slices.Sorted(maps.Keys(runs)) {
			run := runs[path]
			b.Run(c.name+"/"+path, func(b *testing.B) {
				labels := pprof.Labels("case", c.name, "path", path)
				pprof.Do(b.Context(), labels, func(ctx context.Context) {
					b.ReportAllocs()
					for b.Loop() {
						_, err := run(ctx)
						if err != nil {
							b.Fatal(err)
						}
					}
				})
			})
		}
	}
}

// judge runs c on w: quarry's answer against the golden one, its
// allocations and its traffic against their budgets, the hand-written
// statements' answer against quarry's and each statement's plans against its
// budget. It returns quarry's answer.
func (w wlWorld) judge(t testing.TB, c wlCase, golden map[string]wlAnswer) wlAnswer {
	t.Helper()
	run := c.quarry(t, w.catalog)
	got, err := run(t.Context())
	require.NoError(t, err, "%s: quarry", c.name)
	got = got.canonical(t)
	want, ok := golden[c.name]
	if !kit.Updating() {
		require.True(t, ok, "%s has no golden answer; record it with -update", c.name)
		assert.Equal(t, want.canonical(t), got, "%s: quarry's answer", c.name)
	}
	allocs := wlAllocations(t, run)
	t.Logf("%s: %.0f allocations a request on %s", c.name, allocs, w.engine.Kind)
	budget, ok := kit.OnEngine(c.allocs, w.engine.Kind)
	require.True(t, ok, "%s names no allocation budget on %s", c.name, w.engine.Kind)
	assert.LessOrEqual(t, allocs, budget, "%s: quarry's allocations a request on %s", c.name, w.engine.Kind)
	if w.meter != nil {
		w.judgeTraffic(t, c, run)
	}
	hand, err := c.hand(t, w.sql(t))(t.Context())
	require.NoError(t, err, "%s: hand-written", c.name)
	assert.Equal(t, got, hand.canonical(t), "%s: the hand-written statements answer otherwise than quarry", c.name)

	if c.statements == nil {
		return got
	}
	x := newExplainer(t, w.engine, w.db)
	budgets, _ := kit.OnEngine(c.budgets, w.engine.Kind)
	statements := c.statements(t, w.catalog)
	for _, role := range slices.Sorted(maps.Keys(statements)) {
		st := statements[role]
		for kind, plan := range x.plans(t, st.SQL, st.Args) {
			x.keep(t, c.name, role, kind, plan)
			budgets[role].judge(t, c.name+" "+role+" ("+kind+" plan)", plan)
		}
	}
	return got
}

// judgeTraffic counts the traffic of run, c's request, against its budget.
func (w wlWorld) judgeTraffic(t testing.TB, c wlCase, run wlRun) {
	t.Helper()
	traffic := wlTraffic(t, w.meter, run)
	t.Logf("%s: %d round trips and %d acquires a request on %s", c.name, traffic.RoundTrips, traffic.Acquires, w.engine.Kind)
	budget, ok := kit.OnEngine(c.traffic, w.engine.Kind)
	require.True(t, ok, "%s names no round-trip budget on %s", c.name, w.engine.Kind)
	assert.Equal(t, budget, traffic, "%s: quarry's round trips and acquires a request on %s", c.name, w.engine.Kind)
}

// wlSamples is how many runs of a request its allocations and its traffic
// are counted over, each after one to warm its caches.
const wlSamples = 5

// wlTraffic is the least traffic a run of run makes in wlSamples runs, each
// straight after another: on the connection that one released, which has
// prepared the statements and been idle too short a time for the pool to ping
// it. A connection the pool has kept idle since it last checked its
// connections' health is handed out ahead of that one, and its ping and its
// first preparations add to a run; such work only adds, and the least is the
// run's own.
func wlTraffic(t testing.TB, meter *kit.TrafficMeter, run wlRun) kit.Traffic {
	t.Helper()
	least := kit.Traffic{RoundTrips: math.MaxInt64, Acquires: math.MaxInt64}
	for range wlSamples {
		_, err := run(t.Context())
		require.NoError(t, err)
		before := meter.Read(t)
		_, err = run(t.Context())
		require.NoError(t, err)
		after := meter.Read(t)
		least.RoundTrips = min(least.RoundTrips, after.RoundTrips-before.RoundTrips)
		least.Acquires = min(least.Acquires, after.Acquires-before.Acquires)
	}
	return least
}

// wlAllocations is the fewest allocations a run of run makes in
// wlSamples runs (testing.AllocsPerRun of one run each). The count is
// the whole process's, so a pool's health check or another goroutine's
// work in a run adds to it; such work only adds, and the fewest is the
// run's own.
func wlAllocations(t testing.TB, run wlRun) float64 {
	t.Helper()
	var err error
	fewest := math.Inf(1)
	for range wlSamples {
		allocs := testing.AllocsPerRun(1, func() {
			if err == nil {
				_, err = run(t.Context())
			}
		})
		fewest = min(fewest, allocs)
	}
	require.NoError(t, err)
	return fewest
}

// wlGoldenName is the golden answers' file among quarry's testdata: every
// provider answers the workload alike.
const wlGoldenName = "workload.json"

func wlGolden(t testing.TB) map[string]wlAnswer {
	t.Helper()
	data, err := os.ReadFile(kit.RepositoryFixture(t, wlGoldenName))
	if kit.Updating() && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err, "missing golden answers; record them with -update")
	var golden map[string]wlAnswer
	require.NoError(t, json.Unmarshal(data, &golden))
	return golden
}

func wlWriteGolden(t testing.TB, answers map[string]wlAnswer) {
	t.Helper()
	data, err := json.MarshalIndent(answers, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(kit.RepositoryFixture(t, wlGoldenName), append(data, '\n'), 0o644))
}
