//go:build unit

package quarryprom

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/observe"
)

// ticking is a clock that moves on 5ms at each reading.
func ticking() func() time.Time {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := func() time.Time {
		at = at.Add(5 * time.Millisecond)
		return at
	}
	return now
}

func included() observe.Stage {
	stage := observe.Stage{
		Provider: "postgres", Table: "devices", Operation: observe.OperationList, Attempt: 2, Reader: true,
		StageDescription: observe.StageDescription{Name: observe.StageInclude, Relation: "tags", Params: []string{"string"}},
	}
	return stage
}

func TestObserver_Measures(t *testing.T) {
	registry := prometheus.NewPedanticRegistry()
	o, err := New(registry, Buckets(0.001, 0.01), Clock(ticking()))
	require.NoError(t, err)
	for _, end := range []observe.StageEnd{{Rows: 3}, {Rows: 4}, {Err: errors.New("refused: r-17")}} {
		o.StageEnd(o.StageStart(t.Context(), included()), included(), end)
	}
	const labels = `operation="list",outcome="ok",provider="postgres",reader="true",relation="tags",stage="include",table="devices"`
	failed := strings.Replace(labels, `"ok"`, `"error"`, 1)
	want := `
# HELP quarry_stage_duration_seconds Time each stage a quarry provider runs takes: a statement, or the wait for a pool's connection (acquire).
# TYPE quarry_stage_duration_seconds histogram
quarry_stage_duration_seconds_bucket{` + failed + `,le="0.001"} 0
quarry_stage_duration_seconds_bucket{` + failed + `,le="0.01"} 1
quarry_stage_duration_seconds_bucket{` + failed + `,le="+Inf"} 1
quarry_stage_duration_seconds_sum{` + failed + `} 0.005
quarry_stage_duration_seconds_count{` + failed + `} 1
quarry_stage_duration_seconds_bucket{` + labels + `,le="0.001"} 0
quarry_stage_duration_seconds_bucket{` + labels + `,le="0.01"} 2
quarry_stage_duration_seconds_bucket{` + labels + `,le="+Inf"} 2
quarry_stage_duration_seconds_sum{` + labels + `} 0.01
quarry_stage_duration_seconds_count{` + labels + `} 2
# HELP quarry_stage_rows_total Rows each stage a quarry provider runs read or changed.
# TYPE quarry_stage_rows_total counter
quarry_stage_rows_total{` + failed + `} 0
quarry_stage_rows_total{` + labels + `} 7
`
	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(want)))
}

func TestObserver_AZeroStageAndOneItSawNoStartOf(t *testing.T) {
	registry := prometheus.NewPedanticRegistry()
	o, err := New(registry)
	require.NoError(t, err)
	o.StageEnd(o.StageStart(t.Context(), observe.Stage{}), observe.Stage{}, observe.StageEnd{})
	o.StageEnd(t.Context(), included(), observe.StageEnd{Rows: 1})
	assert.Equal(t, 1, testutil.CollectAndCount(o.duration), "a stage with no start is not timed")
	assert.Equal(t, 2, testutil.CollectAndCount(o.rows), "and its rows are counted")
}

func TestNew_Refuses(t *testing.T) {
	registry := prometheus.NewRegistry()
	_, err := New(registry)
	require.NoError(t, err)
	_, err = New(registry)
	require.EqualError(t, err, "quarryprom: registering quarry_stage_duration_seconds: duplicate metrics collector registration attempted")

	_, err = New(nil)
	require.EqualError(t, err, "quarryprom: nil registerer")

	_, err = New(prometheus.NewRegistry(), Clock(nil))
	require.EqualError(t, err, "quarryprom: nil clock")

	// A name the application took leaves neither metric registered.
	taken := prometheus.NewRegistry()
	taken.MustRegister(prometheus.NewCounter(prometheus.CounterOpts{Name: RowsName, Help: "The application's own."}))
	_, err = New(taken)
	require.ErrorContains(t, err, "quarryprom: registering quarry_stage_rows_total: ")
	families, err := taken.Gather()
	require.NoError(t, err)
	assert.Len(t, families, 1)
}

// Two databases of one kind report under one provider name, so each has an
// observer of its own, on a registerer that labels its series.
func TestNew_AnObserverForEachDatabase(t *testing.T) {
	registry := prometheus.NewRegistry()
	for rows, database := range []string{"billing", "orders"} {
		labelled := prometheus.WrapRegistererWith(prometheus.Labels{"database": database}, registry)
		o, err := New(labelled)
		require.NoError(t, err)
		o.StageEnd(t.Context(), observe.Stage{Provider: "postgres"}, observe.StageEnd{Rows: int64(rows + 1)})
	}
	families, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	got := map[string]float64{}
	for _, series := range families[0].GetMetric() {
		database := series.GetLabel()[0]
		require.Equal(t, "database", database.GetName())
		got[database.GetValue()] = series.GetCounter().GetValue()
	}
	assert.Equal(t, map[string]float64{"billing": 1, "orders": 2}, got)

	_, err = New(registry)
	require.Error(t, err, "every observer on the registry has the label, or none has")
}

// Prometheus takes a histogram's bounds as they are and panics once a stage is
// measured, which is inside a request.
func TestNew_RefusesBucketsThatDoNotAscend(t *testing.T) {
	tests := []struct {
		name   string
		bounds []float64
		want   string
	}{
		{"descending", []float64{0.1, 1, 0.5}, "quarryprom: buckets do not ascend: 0.5 follows 1"},
		{"equal", []float64{1, 1}, "quarryprom: buckets do not ascend: 1 follows 1"},
		{"not a number", []float64{1, math.NaN()}, "quarryprom: buckets do not ascend: NaN follows 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(prometheus.NewRegistry(), Buckets(tt.bounds...))
			require.EqualError(t, err, tt.want)
		})
	}
}

func TestBuckets_OfNoBoundsKeepTheDefault(t *testing.T) {
	registry := prometheus.NewRegistry()
	o, err := New(registry, Buckets())
	require.NoError(t, err)
	ctx := o.StageStart(t.Context(), observe.Stage{})
	o.StageEnd(ctx, observe.Stage{}, observe.StageEnd{})

	families, err := registry.Gather()
	require.NoError(t, err)
	var bounds []float64
	for _, family := range families {
		name := family.GetName()
		if name != DurationName {
			continue
		}
		for _, bucket := range family.GetMetric()[0].GetHistogram().GetBucket() {
			bounds = append(bounds, bucket.GetUpperBound())
		}
	}
	assert.Equal(t, DefaultBuckets(), bounds)
}
