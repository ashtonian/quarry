//go:build unit || concurrency

package quarryplan_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// Scans through one RowScanner from many goroutines at once each take a
// pooled state of their own: every row reads as its own driver wrote it,
// after every goroutine's scans and with each driver's buffer overwritten.
func TestRowScanner_ConcurrentScansShareNoState(t *testing.T) {
	r := quarry.MustNew[quarrytest.DocRow](providertest.Compile(filtersql.SQLiteDialect{}), "scanned_docs")
	scanner, err := quarryplan.NewRowScanner(r)
	require.NoError(t, err)
	text := corevalue.FormatTimestamp(time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC))
	const goroutines, rowsEach = 8, 50
	scanned := make([][]quarrytest.DocRow, goroutines)
	failures := make([]error, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			driver := quarrytest.NewFakeDriver(quarrytest.HandOver(g % 3))
			for i := range rowsEach {
				id := fmt.Sprintf("%d-%d", g, i)
				row := []any{id, fmt.Sprintf(`{"g":%d,"i":%d}`, g, i), fmt.Sprintf(`[%q]`, id), text}
				item, err := scanner.Scan(func(dest ...any) error {
					scanErr := driver.Scan(row, dest)
					return scanErr
				})
				if err != nil {
					failures[g] = err
					return
				}
				scanned[g] = append(scanned[g], item)
			}
			driver.Clobber()
		})
	}
	wg.Wait()
	for g := range goroutines {
		require.NoError(t, failures[g])
		require.Len(t, scanned[g], rowsEach)
		for i, item := range scanned[g] {
			id := fmt.Sprintf("%d-%d", g, i)
			assert.Equal(t, id, item.ID)
			assert.JSONEq(t, fmt.Sprintf(`{"g":%d,"i":%d}`, g, i), string(item.Raw))
			assert.Equal(t, []string{id}, item.Tags)
		}
	}
}
