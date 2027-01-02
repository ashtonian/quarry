// Package quarryslog logs what a quarry provider runs through log/slog: an
// observer that writes one record for each stage, with the stage's fields, how
// long it took, the rows it read or changed and its error as attributes.
//
//	db, err := quarrypgx.Open(ctx, cfg, quarrypgx.Observer(quarryslog.New(logger)))
//
// A record holds no value a request binds but what a stage's error quotes: the
// error is the driver's, which can name a value the database refused.
package quarryslog

import (
	"context"
	"log/slog"
	"time"

	"github.com/ashtonian/quarry/observe"
)

// Message is every record's message.
const Message = "quarry stage"

// The attributes of a record. Each is left out where the stage has none: a
// transaction's own begin, commit or rollback has no table, a stage that
// succeeded no error.
const (
	KeyProvider  = "provider"
	KeyTable     = "table"
	KeyOperation = "operation"
	KeyStage     = "stage"
	KeyRelation  = "relation"
	KeyAttempt   = "attempt"
	KeyReader    = "reader"
	// KeyParams is how many parameters the stage's statement binds, and
	// KeyParamTypes the Go types of the first of them (MaxParamTypes).
	KeyParams     = "params"
	KeyParamTypes = "param_types"
	KeyDuration   = "duration"
	KeyRows       = "rows"
	KeyOutcome    = "outcome"
	KeyError      = "error"
)

// MaxParamTypes is the most parameter types a record lists: a create of many
// rows binds thousands.
const MaxParamTypes = 32

// Observer writes a record for each stage as it ends. It is safe for
// concurrent use where its logger's handler is, as slog's own are.
type Observer struct {
	logger  *slog.Logger
	success slog.Level
	failure slog.Level
	now     func() time.Time
}

var _ observe.Observer = (*Observer)(nil)

// Option configures an Observer.
type Option func(*Observer)

// SuccessLevel is the level of a stage that succeeded; Debug unless set.
func SuccessLevel(level slog.Level) Option {
	option := func(o *Observer) { o.success = level }
	return option
}

// FailureLevel is the level of a stage that failed, one of a batch that never
// ran among them (observe.ErrStageNotRun); Warn unless set. A stage fails for
// what a client sent too, such as a value a unique constraint holds, and the
// request returns every failure to its caller.
func FailureLevel(level slog.Level) Option {
	option := func(o *Observer) { o.failure = level }
	return option
}

// Clock is what a stage is timed by; time.Now unless set.
func Clock(now func() time.Time) Option {
	option := func(o *Observer) { o.now = now }
	return option
}

// New is an observer that writes to logger, with the context the stage ran
// under, so a handler that adds a request's ids or a trace's finds them. A nil
// logger panics, as a nil Clock does.
func New(logger *slog.Logger, opts ...Option) *Observer {
	if logger == nil {
		panic("quarryslog: nil logger")
	}
	o := &Observer{logger: logger, success: slog.LevelDebug, failure: slog.LevelWarn, now: time.Now}
	for _, opt := range opts {
		opt(o)
	}
	if o.now == nil {
		panic("quarryslog: nil clock")
	}
	return o
}

// startKey holds, in the context a stage runs under, when it started by the
// observer's own clock: a provider may have several observers.
type startKey struct{ observer *Observer }

// StageStart returns ctx with the stage's start.
func (o *Observer) StageStart(ctx context.Context, _ observe.Stage) context.Context {
	started := context.WithValue(ctx, startKey{o}, o.now())
	return started
}

// StageEnd writes the stage's record.
func (o *Observer) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	level := o.success
	if end.Err != nil {
		level = o.failure
	}
	if !o.logger.Enabled(ctx, level) {
		return
	}
	attrs := stageAttrs(s)
	start, started := ctx.Value(startKey{o}).(time.Time)
	if started {
		elapsed := o.now().Sub(start)
		attrs = append(attrs, slog.Duration(KeyDuration, elapsed))
	}
	attrs = append(attrs, slog.Int64(KeyRows, end.Rows), slog.String(KeyOutcome, string(end.Outcome())))
	if end.Err != nil {
		attrs = append(attrs, slog.Any(KeyError, end.Err))
	}
	o.logger.LogAttrs(ctx, level, Message, attrs...)
}

// stageAttrs are s's fields.
func stageAttrs(s observe.Stage) []slog.Attr {
	attrs := make([]slog.Attr, 0, 13)
	attrs = append(attrs, slog.String(KeyProvider, s.Provider))
	if s.Table != "" {
		attrs = append(attrs, slog.String(KeyTable, s.Table))
	}
	attrs = append(attrs, slog.String(KeyOperation, string(s.Operation)), slog.String(KeyStage, string(s.Name)))
	if s.Relation != "" {
		attrs = append(attrs, slog.String(KeyRelation, s.Relation))
	}
	attrs = append(attrs, slog.Int(KeyAttempt, s.Attempt), slog.Bool(KeyReader, s.Reader))
	if len(s.Params) > 0 {
		types := s.Params[:min(len(s.Params), MaxParamTypes)]
		attrs = append(attrs, slog.Int(KeyParams, len(s.Params)), slog.Any(KeyParamTypes, types))
	}
	return attrs
}
