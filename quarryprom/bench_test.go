//go:build unit

package quarryprom

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ashtonian/quarry/observe"
)

// BenchmarkStage measures one stage of a request.
func BenchmarkStage(b *testing.B) {
	o, err := New(prometheus.NewRegistry())
	if err != nil {
		b.Fatal(err)
	}
	ctx := b.Context()
	stage := included()
	end := observe.StageEnd{Rows: 3}
	b.ReportAllocs()
	for b.Loop() {
		o.StageEnd(o.StageStart(ctx, stage), stage, end)
	}
}
