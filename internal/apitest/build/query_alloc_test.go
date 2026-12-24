//go:build unit && !race

// The race detector's instrumentation allocates, so the count below holds
// only without it.

package build_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/client"
)

// A query refined and read in one function allocates what its conditions
// and its sort hold, and no Query: each refinement is a copy the compiler
// keeps on the caller's stack.
func TestQuery_RefiningAllocatesNoQuery(t *testing.T) {
	r := benchWidgetResource(t)
	status := client.NewField[benchWidget, string]("status").Eq("active")
	ranked := client.NewSortKey[benchWidget]("rank").Desc()
	refined := r.Query().Where(status).OrderBy(ranked).Take(25)
	_, err := refined.Request()
	require.NoError(t, err)

	sealing := testing.AllocsPerRun(100, func() {
		_, _ = refined.Request()
	})
	refining := testing.AllocsPerRun(100, func() {
		_, _ = widgetQuery(r, status, ranked)
	})
	// The conditions Where joins, the list AllOf keeps of them, and the
	// sort keys OrderBy copies.
	assert.LessOrEqual(t, refining-sealing, 3.0)
}
