//go:build integration

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// After one list on PostgreSQL or CockroachDB, the metrics endpoint serves
// the list's acquire stage, where pool saturation shows, and the pool's
// statistics. TestMetrics_ServeTheStagesAndPoolsOfARequestOnSQLite covers
// SQLite.
func TestMetrics_ServeTheAcquireStageAndThePgxPool(t *testing.T) {
	sqlite := sqliteBackend().name
	for _, b := range backends() {
		if b.name == sqlite {
			continue
		}
		t.Run(b.name, func(t *testing.T) {
			cfg := b.config(t)
			samples := listThenScrape(t, cfg)
			acquire := `{operation="list",outcome="ok",provider="` + cfg.Provider + `",reader="false",relation="",stage="acquire",table="products"}`
			assert.GreaterOrEqual(t, samples.value(t, "quarry_stage_duration_seconds_count"+acquire), 1.0)
			assert.InDelta(t, 10, samples.value(t, `quarry_example_pgxpool_max_connections{pool="writer"}`), 0, "max_conns' default")
			assert.Positive(t, samples.value(t, `quarry_example_pgxpool_acquires_total{pool="writer"}`))
			assert.Contains(t, samples, `quarry_example_pgxpool_empty_acquire_wait_seconds_total{pool="writer"}`)
		})
	}
}
