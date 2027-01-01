//go:build unit

package quarryslog

import (
	"io"
	"log/slog"
	"testing"

	"github.com/ashtonian/quarry/observe"
)

// BenchmarkStage observes one stage: a success below the handler's level, as
// every stage is at a service's default level, and one it writes.
func BenchmarkStage(b *testing.B) {
	for _, bb := range []struct {
		name  string
		level slog.Level
	}{
		{"below the level", slog.LevelWarn},
		{"written", slog.LevelDebug},
	} {
		b.Run(bb.name, func(b *testing.B) {
			handler := slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: bb.level}) //nolint:sloglint // writing the entry is what is measured
			o := New(slog.New(handler))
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
