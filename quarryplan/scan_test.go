//go:build unit && !race

// The race detector's instrumentation allocates, and sync.Pool drops
// entries at random under it, so allocations are counted without it.

package quarryplan_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// A row scanned on its own through a RowScanner allocates only what
// decoding its document allocates: its destinations, its holders and the
// row it is scanned into come from the scanner's pool.
func TestRowScanner_AllocatesOnlyTheRowsValues(t *testing.T) {
	r := quarry.MustNew[quarrytest.RawDocRow](providertest.Compile(filtersql.SQLiteDialect{}), "raw_docs")
	scanner, err := quarryplan.NewRowScanner(r)
	require.NoError(t, err)
	decode := quarrytest.RawDocDecodeAllocs(t)
	driver := quarrytest.NewFakeDriver(quarrytest.AsString)
	row := quarrytest.RawDocText()
	scanRow := func(dest ...any) error {
		scanErr := driver.Scan(row, dest)
		return scanErr
	}
	var scanErr error
	perRow := testing.AllocsPerRun(100, func() {
		_, scanErr = scanner.Scan(scanRow)
	})
	require.NoError(t, scanErr)
	assert.LessOrEqual(t, perRow, decode, "allocations a row: %.0f, %.0f a decode", perRow, decode)
}
