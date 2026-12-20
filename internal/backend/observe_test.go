//go:build unit && !race

package backend

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/observe"
)

// A provider opened without an observer pays one nil check a stage: no
// stage it runs allocates for observing. The race detector's
// instrumentation allocates, so the file is left out of race builds.
func TestRequest_WithoutAnObserverAllocatesNothing(t *testing.T) {
	ctx := t.Context()
	op := (*Observing)(nil).Request("devices", observe.OperationUpdate)
	args := []any{"t1", int64(2)}
	run := func(context.Context) error { return nil }
	runSpan := func(context.Context, StageSpan) error { return nil }
	for _, tc := range []struct {
		name  string
		stage func()
	}{
		{"Start and End", func() {
			_, span := op.Start(ctx, observe.StagePage, "", args)
			span.SetRows(1)
			span.End(nil)
		}},
		{"Run", func() { _ = op.Run(ctx, observe.StageBegin, run) }},
		{"RunSpan", func() { _ = op.RunSpan(ctx, observe.StageInclude, "tags", args, runSpan) }},
		{"Settle", func() { _ = op.Settle(ctx, observe.StageCommit, run, run) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Zero(t, testing.AllocsPerRun(100, tc.stage))
		})
	}
}
