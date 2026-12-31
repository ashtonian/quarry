//go:build unit

package quarryotel

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/ashtonian/quarry/observe"
)

func included() observe.Stage {
	stage := observe.Stage{
		Provider: "postgres", Table: "devices", Operation: observe.OperationList, Attempt: 2, Reader: true,
		StageDescription: observe.StageDescription{Name: observe.StageInclude, Relation: "tags", Params: []string{"string"}},
	}
	return stage
}

func recording() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	return provider, spans
}

func TestObserver_ASpanAStage(t *testing.T) {
	fields := []attribute.KeyValue{
		attribute.String("quarry.provider", "postgres"), attribute.String("quarry.table", "devices"),
		attribute.String("quarry.operation", "list"), attribute.String("quarry.stage", "include"), attribute.String("quarry.relation", "tags"),
		attribute.Int("quarry.attempt", 2), attribute.Bool("quarry.reader", true),
		attribute.Int("quarry.params", 1), attribute.StringSlice("quarry.param_types", []string{"string"}),
	}
	for _, tt := range []struct {
		name   string
		end    observe.StageEnd
		ended  []attribute.KeyValue
		status sdktrace.Status
	}{
		{
			"a success", observe.StageEnd{Rows: 3},
			[]attribute.KeyValue{attribute.Int64("quarry.rows", 3), attribute.String("quarry.outcome", "ok")},
			sdktrace.Status{Code: codes.Unset},
		},
		{
			"a failure, its error the span's status", observe.StageEnd{Err: errors.New("refused")},
			[]attribute.KeyValue{attribute.Int64("quarry.rows", 0), attribute.String("quarry.outcome", "error")},
			sdktrace.Status{Code: codes.Error, Description: "refused"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider, spans := recording()
			o := New(provider)
			ctx, request := provider.Tracer("application").Start(t.Context(), "request")
			under := o.StageStart(ctx, included())
			o.StageEnd(under, included(), tt.end)

			ended := spans.Ended()
			require.Len(t, ended, 1, "the stage's span ends, and the application's stays open")
			span := ended[0]
			assert.Equal(t, "list include tags", span.Name())
			assert.Equal(t, trace.SpanKindInternal, span.SpanKind())
			assert.Equal(t, request.SpanContext().SpanID(), span.Parent().SpanID())
			assert.Equal(t, span.SpanContext(), trace.SpanContextFromContext(under), "the stage runs under its span")
			assert.Equal(t, slices.Concat(fields, tt.ended), span.Attributes())
			assert.Equal(t, tt.status, span.Status())
			assert.Equal(t, TracerName, span.InstrumentationScope().Name)
			assert.Equal(t, version, span.InstrumentationScope().Version)
		})
	}
}

func TestObserver_AContextWithNoSpan(t *testing.T) {
	provider, spans := recording()
	o := New(provider)
	o.StageEnd(o.StageStart(t.Context(), observe.Stage{}), observe.Stage{}, observe.StageEnd{})
	require.Len(t, spans.Ended(), 1)
	assert.False(t, spans.Ended()[0].Parent().IsValid(), "a root span")

	// The end of a stage it saw no start of ends nothing, the application's
	// span least of all.
	ctx, request := provider.Tracer("application").Start(t.Context(), "request")
	o.StageEnd(ctx, included(), observe.StageEnd{Err: errors.New("refused")})
	assert.True(t, request.IsRecording())
	assert.Len(t, spans.Ended(), 1)
}

func TestObserver_ATracerThatRecordsNothing(t *testing.T) {
	o := New(noop.NewTracerProvider())
	assert.NotPanics(t, func() {
		o.StageEnd(o.StageStart(t.Context(), included()), included(), observe.StageEnd{Err: errors.New("refused")})
	})
}

func TestObserver_ListsTheFirstParameterTypesAlone(t *testing.T) {
	provider, spans := recording()
	o := New(provider)
	stage := included()
	stage.Params = slices.Repeat([]string{"int64"}, 5000)
	o.StageEnd(o.StageStart(t.Context(), stage), stage, observe.StageEnd{})
	attrs := attribute.NewSet(spans.Ended()[0].Attributes()...)
	count, _ := attrs.Value(KeyParams)
	assert.Equal(t, int64(5000), count.AsInt64())
	types, _ := attrs.Value(KeyParamTypes)
	assert.Len(t, types.AsStringSlice(), MaxParamTypes)
}

func TestNew_ANilTracerProviderPanics(t *testing.T) {
	assert.PanicsWithValue(t, "quarryotel: nil tracer provider", func() { New(nil) })
}
