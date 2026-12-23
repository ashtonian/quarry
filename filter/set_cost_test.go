//go:build unit

package filter

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/core"
)

var statusField = &FieldSchema{ExternalName: "status", Table: "items", Column: "status", DataType: core.FieldTypeString} //nolint:gochecknoglobals // read-only

func members(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("v%06d", i)
	}
	return out
}

func TestSetCostIsIndependentOfSize(t *testing.T) {
	cost := func(n int) int {
		cost := NewParsedFilter(&FilterAST{Root: &FilterNode{Field: statusField, Op: OpIn, Value: members(n)}}).EstimatedCost()
		return cost
	}
	assert.Equal(t, cost(1), cost(100_000))
}
