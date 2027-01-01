//go:build unit

package quarryotel

import (
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/ashtonian/quarry/observe"
)

// BenchmarkStage traces one stage of a request: under a provider that records
// its span, one that samples none, and one that traces nothing.
func BenchmarkStage(b *testing.B) {
	for _, bb := range []struct {
		name     string
		provider trace.TracerProvider
	}{
		{"recorded", sdktrace.NewTracerProvider()},
		{"not sampled", sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample()))},
		{"no provider", noop.NewTracerProvider()},
	} {
		b.Run(bb.name, func(b *testing.B) {
			o := New(bb.provider)
			ctx := b.Context()
			stage := included()
			end := observe.StageEnd{Rows: 3}
			b.ReportAllocs()
			for b.Loop() {
				o.StageEnd(o.StageStart(ctx, stage), stage, end)
			}
		})
	}
}
