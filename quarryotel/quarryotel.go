// Package quarryotel traces what a quarry provider runs with OpenTelemetry: an
// observer that opens a span for each stage under the span of the request's
// context, and ends it with the stage's error.
//
//	db, err := quarrypgx.Open(ctx, cfg, quarrypgx.Observer(quarryotel.New(tracerProvider)))
//
// A span holds no value a request binds but what a stage's error quotes: the
// span's status is the driver's error, which can name a value the database
// refused.
package quarryotel

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/ashtonian/quarry/observe"
)

// TracerName is the name of the tracer the spans are of.
const TracerName = "github.com/ashtonian/quarry/quarryotel"

// The attributes of a span. Each is left out where the stage has none: a
// transaction's own begin, commit or rollback has no table.
const (
	KeyProvider  = attribute.Key("quarry.provider")
	KeyTable     = attribute.Key("quarry.table")
	KeyOperation = attribute.Key("quarry.operation")
	KeyStage     = attribute.Key("quarry.stage")
	KeyRelation  = attribute.Key("quarry.relation")
	KeyAttempt   = attribute.Key("quarry.attempt")
	KeyReader    = attribute.Key("quarry.reader")
	// KeyParams is how many parameters the stage's statement binds, and
	// KeyParamTypes the Go types of the first of them (MaxParamTypes).
	KeyParams     = attribute.Key("quarry.params")
	KeyParamTypes = attribute.Key("quarry.param_types")
	KeyRows       = attribute.Key("quarry.rows")
	KeyOutcome    = attribute.Key("quarry.outcome")
)

// MaxParamTypes is the most parameter types a span lists: a create of many rows
// binds thousands.
const MaxParamTypes = 32

// Observer opens a span for each stage. It is safe for concurrent use.
type Observer struct {
	tracer trace.Tracer
}

var _ observe.Observer = (*Observer)(nil)

// New is an observer whose spans are provider's, timed by its clock. A nil
// provider panics.
func New(provider trace.TracerProvider) *Observer {
	if provider == nil {
		panic("quarryotel: nil tracer provider")
	}
	tracer := provider.Tracer(TracerName, trace.WithInstrumentationVersion(version))
	o := &Observer{tracer: tracer}
	return o
}

// spanKey holds, in the context a stage runs under, the span the observer
// opened for it, so it ends that one alone and never the application's.
type spanKey struct{ observer *Observer }

// StageStart opens the stage's span under ctx's, a root span where ctx holds
// none, and returns the context that holds it: the driver's own spans of the
// stage's statement are its children. A stage is quarry's own work, so its span
// is internal, and a driver's is the client span.
func (o *Observer) StageStart(ctx context.Context, s observe.Stage) context.Context {
	name := string(s.Operation) + " " + s.Statement()
	spanned, span := o.tracer.Start(ctx, name, trace.WithSpanKind(trace.SpanKindInternal))
	if span.IsRecording() {
		span.SetAttributes(stageAttributes(s)...)
	}
	held := context.WithValue(spanned, spanKey{o}, span)
	return held
}

// StageEnd ends the stage's span, its status the stage's error.
func (o *Observer) StageEnd(ctx context.Context, _ observe.Stage, end observe.StageEnd) {
	span, opened := ctx.Value(spanKey{o}).(trace.Span)
	if !opened {
		return
	}
	if span.IsRecording() {
		span.SetAttributes(KeyRows.Int64(end.Rows), KeyOutcome.String(string(end.Outcome())))
		if end.Err != nil {
			span.SetStatus(codes.Error, end.Err.Error())
		}
	}
	span.End()
}

// stageAttributes are s's fields.
func stageAttributes(s observe.Stage) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, 9)
	attrs = append(attrs, KeyProvider.String(s.Provider))
	if s.Table != "" {
		attrs = append(attrs, KeyTable.String(s.Table))
	}
	attrs = append(attrs, KeyOperation.String(string(s.Operation)), KeyStage.String(string(s.Name)))
	if s.Relation != "" {
		attrs = append(attrs, KeyRelation.String(s.Relation))
	}
	attrs = append(attrs, KeyAttempt.Int(s.Attempt), KeyReader.Bool(s.Reader))
	if len(s.Params) > 0 {
		types := s.Params[:min(len(s.Params), MaxParamTypes)]
		attrs = append(attrs, KeyParams.Int(len(s.Params)), KeyParamTypes.StringSlice(types))
	}
	return attrs
}
