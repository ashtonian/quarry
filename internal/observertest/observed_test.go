//go:build integration

package observertest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryotel"
	"github.com/ashtonian/quarry/quarryprom"
	"github.com/ashtonian/quarry/quarryslog"
)

// report is a stage as it ended: what the provider told, and what each
// observer's record of it says.
type report struct {
	Provider, Table, Operation, Stage, Relation string
	Attempt                                     int
	Reader                                      bool
	Params                                      int
	ParamTypes                                  string
	Rows                                        int64
	Outcome, Err                                string
}

// labels are the parts of a report quarryprom's metrics are labelled by.
type labels struct {
	Provider, Table, Operation, Stage, Relation, Reader, Outcome string
}

// measured is what quarryprom holds for one set of labels.
type measured struct {
	stages uint64
	rows   float64
}

// witness keeps the stages a provider reported, which the observers told beside
// it are compared with.
type witness struct {
	mu      sync.Mutex
	reports []report
}

func (w *witness) StageStart(ctx context.Context, _ observe.Stage) context.Context { return ctx }

func (w *witness) StageEnd(_ context.Context, s observe.Stage, end observe.StageEnd) {
	r := report{
		Provider: s.Provider, Table: s.Table, Operation: string(s.Operation), Stage: string(s.Name), Relation: s.Relation,
		Attempt: s.Attempt, Reader: s.Reader, Params: len(s.Params), Rows: end.Rows, Outcome: string(end.Outcome()),
	}
	r.ParamTypes = strings.Join(s.Params[:min(len(s.Params), quarryslog.MaxParamTypes)], ",")
	if end.Err != nil {
		r.Err = end.Err.Error()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reports = append(w.reports, r)
}

func (w *witness) taken() []report {
	w.mu.Lock()
	defer w.mu.Unlock()
	taken := append([]report(nil), w.reports...)
	return taken
}

// observed is the three observers as an application configures them, beside the
// witness, over a logger, a registry and a tracer provider of their own.
type observed struct {
	observe.Observer
	witness  *witness
	logged   *bytes.Buffer
	registry *prometheus.Registry
	spans    *tracetest.SpanRecorder
}

// newObserved is observers told before own, the case's, so a case whose
// observer panics is one they were told of.
func newObserved(t testing.TB, own observe.Observer) *observed {
	t.Helper()
	o := &observed{
		witness: &witness{}, logged: &bytes.Buffer{}, registry: prometheus.NewPedanticRegistry(), spans: tracetest.NewSpanRecorder(),
	}
	logger := slog.New(slog.NewJSONHandler(o.logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	metrics, err := quarryprom.New(o.registry)
	require.NoError(t, err)
	tracing := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(o.spans))
	o.Observer = observe.Multi(o.witness, quarryotel.New(tracing), quarryslog.New(logger), metrics, own)
	return o
}

// hold compares what each observer kept with what the provider reported: each
// stage logged, traced and counted once.
func (o *observed) hold(t testing.TB) {
	t.Helper()
	told := o.witness.taken()
	assert.ElementsMatch(t, told, o.logs(t), "each stage is logged once, with its fields and its error")
	assert.ElementsMatch(t, told, o.traces(t), "each stage is traced once, with its fields and its error")
	want := map[labels]measured{}
	for _, r := range told {
		l := labels{Provider: r.Provider, Table: r.Table, Operation: r.Operation, Stage: r.Stage, Relation: r.Relation, Reader: "false", Outcome: r.Outcome}
		if r.Reader {
			l.Reader = "true"
		}
		m := want[l]
		m.stages++
		m.rows += float64(r.Rows)
		want[l] = m
	}
	assert.Equal(t, want, o.metrics(t), "each stage is counted once, and its rows")
}

// logs are the records written, each at the level its outcome has.
func (o *observed) logs(t testing.TB) []report {
	t.Helper()
	var out []report
	lines := bufio.NewScanner(bytes.NewReader(o.logged.Bytes()))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var line struct {
			Level, Msg                                  string
			Provider, Table, Operation, Stage, Relation string
			Attempt                                     int
			Reader                                      bool
			Params                                      int
			ParamTypes                                  []string `json:"param_types"`
			Duration                                    *time.Duration
			Rows                                        int64
			Outcome, Error                              string
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &line), "%s", lines.Bytes())
		assert.Equal(t, quarryslog.Message, line.Msg)
		level := "DEBUG"
		if line.Outcome != string(observe.OutcomeOK) {
			level = "WARN"
		}
		assert.Equal(t, level, line.Level, "%s", lines.Bytes())
		require.NotNil(t, line.Duration, "%s", lines.Bytes())
		assert.GreaterOrEqual(t, *line.Duration, time.Duration(0))
		out = append(out, report{
			Provider: line.Provider, Table: line.Table, Operation: line.Operation, Stage: line.Stage, Relation: line.Relation,
			Attempt: line.Attempt, Reader: line.Reader, Params: line.Params, ParamTypes: strings.Join(line.ParamTypes, ","),
			Rows: line.Rows, Outcome: line.Outcome, Err: line.Error,
		})
	}
	require.NoError(t, lines.Err())
	return out
}

// traces are the spans ended, each once.
func (o *observed) traces(t testing.TB) []report {
	t.Helper()
	var out []report
	ended := map[string]bool{}
	for _, span := range o.spans.Ended() {
		id := span.SpanContext().SpanID().String()
		assert.False(t, ended[id], "span %s ends once", span.Name())
		ended[id] = true
		attrs := attribute.NewSet(span.Attributes()...)
		text := func(key attribute.Key) string {
			value, _ := attrs.Value(key)
			held := value.AsString()
			return held
		}
		number := func(key attribute.Key) int64 {
			value, _ := attrs.Value(key)
			held := value.AsInt64()
			return held
		}
		reader, _ := attrs.Value(quarryotel.KeyReader)
		types, _ := attrs.Value(quarryotel.KeyParamTypes)
		r := report{
			Provider: text(quarryotel.KeyProvider), Table: text(quarryotel.KeyTable), Operation: text(quarryotel.KeyOperation),
			Stage: text(quarryotel.KeyStage), Relation: text(quarryotel.KeyRelation), Attempt: int(number(quarryotel.KeyAttempt)),
			Reader: reader.AsBool(), Params: int(number(quarryotel.KeyParams)), ParamTypes: strings.Join(types.AsStringSlice(), ","),
			Rows: number(quarryotel.KeyRows), Outcome: text(quarryotel.KeyOutcome), Err: span.Status().Description,
		}
		code := codes.Unset
		if r.Outcome != string(observe.OutcomeOK) {
			code = codes.Error
		}
		assert.Equal(t, code, span.Status().Code, "span %s", span.Name())
		assert.Equal(t, r.Operation+" "+observe.StatementName(observe.StageName(r.Stage), r.Relation), span.Name())
		out = append(out, r)
	}
	return out
}

// metrics are the registry's series, by their labels.
func (o *observed) metrics(t testing.TB) map[labels]measured {
	t.Helper()
	families, err := o.registry.Gather()
	require.NoError(t, err)
	out := map[labels]measured{}
	for _, family := range families {
		name := family.GetName()
		for _, metric := range family.GetMetric() {
			held := map[string]string{}
			for _, pair := range metric.GetLabel() {
				held[pair.GetName()] = pair.GetValue()
			}
			require.Len(t, held, 7, "%s is labelled by what labels holds", name)
			l := labels{
				Provider: held[quarryprom.LabelProvider], Table: held[quarryprom.LabelTable], Operation: held[quarryprom.LabelOperation],
				Stage: held[quarryprom.LabelStage], Relation: held[quarryprom.LabelRelation], Reader: held[quarryprom.LabelReader],
				Outcome: held[quarryprom.LabelOutcome],
			}
			m := out[l]
			switch name {
			case quarryprom.DurationName:
				m.stages = metric.GetHistogram().GetSampleCount()
			case quarryprom.RowsName:
				m.rows = metric.GetCounter().GetValue()
			default:
				t.Fatalf("a metric of quarryprom's this test does not read: %s", name)
			}
			out[l] = m
		}
	}
	return out
}
