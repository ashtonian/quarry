//go:build unit

package filtersql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// A boundary whose value no class of its key holds, a NULL of a float key
// that is not nullable, has no place in the segments' walk: the segments
// refuse it as an invalid cursor, as filter.ValidateCursor does before them,
// rather than reading it before or after every segment.
func TestSortSplit_RefusesABoundaryOfNoClass(t *testing.T) {
	keys := []filter.CursorKey{
		{Name: "score", Table: "items", Column: "score", DataType: core.FieldTypeFloat, Direction: filter.SortAsc},
		{Name: "id", Table: "items", Column: "id", DataType: core.FieldTypeInt, Direction: filter.SortAsc},
	}
	split := splitSort(Cockroach(CockroachConfig{}), "items", keys)
	require.NotNil(t, split, "a float key reads its numbers and its NaNs as segments")

	_, err := split.pageSegments([]string{"1=1"}, false, &seekBounds{values: []any{nil, int64(1)}, bounds: []string{"$1", "$2"}})
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, quarryerr.CodeInvalidCursor.String(), pe.Code)
	assert.Equal(t, `invalid cursor value for field "score"`, pe.Message)

	segments, err := split.pageSegments([]string{"1=1"}, false, &seekBounds{values: []any{1.5, int64(1)}, bounds: []string{"$1", "$2"}})
	require.NoError(t, err, "a number is of the numbers' class")
	assert.Len(t, segments, 2, "the numbers after it, then the NaNs")
}
