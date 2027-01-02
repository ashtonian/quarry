// Package quarryprom measures what a quarry provider runs with Prometheus: an
// observer that times each stage into a histogram and counts the rows it read
// or changed.
//
//	stages, err := quarryprom.New(registry)
//	db, err := quarrypgx.Open(ctx, cfg, quarrypgx.Observer(stages))
//
// Every label's values come from a set the application declares or quarry
// closes, so the series do not grow with the requests: no label holds a key, a
// value or an error's text.
package quarryprom

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ashtonian/quarry/observe"
)

// The metrics. Pool saturation on PostgreSQL and CockroachDB shows in the
// duration of the stage acquire; SQLite reports no such stage.
const (
	// DurationName is the histogram of how long each stage took, in seconds.
	DurationName = "quarry_stage_duration_seconds"
	// RowsName is the counter of the rows each stage read or changed.
	RowsName = "quarry_stage_rows_total"
)

// The labels of both metrics, and the set each one's values come from.
const (
	// LabelProvider is the database: sqlite, postgres or cockroachdb.
	LabelProvider = "provider"
	// LabelTable is a table the application declares a resource on, "" for a
	// transaction's own begin, commit or rollback.
	LabelTable = "table"
	// LabelOperation is an observe.Operation.
	LabelOperation = "operation"
	// LabelStage is an observe.StageName.
	LabelStage = "stage"
	// LabelRelation is a relation the application declares, for a stage that
	// reads one included or expanded, "" for every other.
	LabelRelation = "relation"
	// LabelReader is whether the stage ran on the provider's reader handle:
	// true or false.
	LabelReader = "reader"
	// LabelOutcome is an observe.Outcome.
	LabelOutcome = "outcome"
)

// DefaultBuckets are the duration histogram's upper bounds in seconds, half
// decades from 100µs, a statement of an in-memory SQLite database, to 10s.
func DefaultBuckets() []float64 {
	buckets := []float64{0.0001, 0.0003, 0.001, 0.003, 0.01, 0.03, 0.1, 0.3, 1, 3, 10}
	return buckets
}

// Observer measures each stage as it ends. It is safe for concurrent use.
type Observer struct {
	duration *prometheus.HistogramVec
	rows     *prometheus.CounterVec
	now      func() time.Time
}

var _ observe.Observer = (*Observer)(nil)

var (
	errNoRegisterer = errors.New("quarryprom: nil registerer")
	errNoClock      = errors.New("quarryprom: nil clock")
)

// config is what New's options set.
type config struct {
	buckets []float64
	now     func() time.Time
}

// Option configures an Observer.
type Option func(*config)

// Buckets are the duration histogram's upper bounds in seconds, each greater
// than the one before; DefaultBuckets unless one is given.
func Buckets(bounds ...float64) Option {
	option := func(c *config) { c.buckets = slices.Clone(bounds) }
	return option
}

// Clock is what a stage is timed by; time.Now unless set.
func Clock(now func() time.Time) Option {
	option := func(c *config) { c.now = now }
	return option
}

// New is an observer whose metrics are registered on reg. Providers of
// different kinds share one: a second on the same registerer is refused, as
// prometheus refuses the metrics' second registration. A registerer that wraps
// another (prometheus.WrapRegistererWithPrefix, WrapRegistererWith) gives the
// metrics a prefix or labels of the application's own, and so tells apart two
// databases of one kind, each with an observer of its own. A nil registerer, a
// nil Clock and Buckets that do not ascend are refused.
func New(reg prometheus.Registerer, opts ...Option) (*Observer, error) {
	if reg == nil {
		return nil, errNoRegisterer
	}
	c := config{buckets: DefaultBuckets(), now: time.Now}
	for _, opt := range opts {
		opt(&c)
	}
	if c.now == nil {
		return nil, errNoClock
	}
	if len(c.buckets) == 0 {
		c.buckets = DefaultBuckets()
	}
	err := checkBuckets(c.buckets)
	if err != nil {
		return nil, err
	}
	labels := []string{LabelProvider, LabelTable, LabelOperation, LabelStage, LabelRelation, LabelReader, LabelOutcome}
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    DurationName,
		Help:    "Time each stage a quarry provider runs takes: a statement, or the wait for a pool's connection (acquire).",
		Buckets: c.buckets,
	}, labels)
	rows := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: RowsName,
		Help: "Rows each stage a quarry provider runs read or changed.",
	}, labels)
	err = reg.Register(duration)
	if err != nil {
		err = fmt.Errorf("quarryprom: registering %s: %w", DurationName, err)
		return nil, err
	}
	err = reg.Register(rows)
	if err != nil {
		reg.Unregister(duration)
		err = fmt.Errorf("quarryprom: registering %s: %w", RowsName, err)
		return nil, err
	}
	o := &Observer{duration: duration, rows: rows, now: c.now}
	return o, nil
}

// checkBuckets refuses bounds that do not ascend, which prometheus panics on
// once a stage is measured, inside a request.
func checkBuckets(bounds []float64) error {
	for i, bound := range bounds {
		if i == 0 {
			continue
		}
		ascends := bound > bounds[i-1]
		if !ascends {
			err := fmt.Errorf("quarryprom: buckets do not ascend: %g follows %g", bound, bounds[i-1])
			return err
		}
	}
	return nil
}

// startKey holds, in the context a stage runs under, when it started by the
// observer's own clock: a provider may have several observers.
type startKey struct{ observer *Observer }

// StageStart returns ctx with the stage's start.
func (o *Observer) StageStart(ctx context.Context, _ observe.Stage) context.Context {
	started := context.WithValue(ctx, startKey{o}, o.now())
	return started
}

// StageEnd measures the stage.
func (o *Observer) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	labels := []string{s.Provider, s.Table, string(s.Operation), string(s.Name), s.Relation, strconv.FormatBool(s.Reader), string(end.Outcome())}
	o.rows.WithLabelValues(labels...).Add(float64(max(end.Rows, 0)))
	start, started := ctx.Value(startKey{o}).(time.Time)
	if !started {
		return
	}
	elapsed := o.now().Sub(start)
	o.duration.WithLabelValues(labels...).Observe(elapsed.Seconds())
}
