//go:build unit

package filter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/alloctest"
	"github.com/ashtonian/quarry/quarryerr"
)

type documentRow struct {
	Meta   json.RawMessage `json:"meta"   db:"meta"   quarry:"filter"`
	Scores []int64         `json:"scores" db:"scores" quarry:"filter"`
}

func documentParser(t *testing.T) *FilterParser {
	t.Helper()
	schema, err := GenerateFilterSchema[documentRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	parser := NewFilterParser(schema, core.DefaultConfig())
	return parser
}

// nestedOperand is a number no backend compares exactly, wrapped depth times.
func nestedOperand(depth int, wrap func(any) any) any {
	var operand any = json.Number("99999999999999999999")
	for range depth {
		operand = wrap(operand)
	}
	return operand
}

func inObject(v any) any {
	object := map[string]any{"a": v}
	return object
}

func inArray(v any) any {
	array := []any{v}
	return array
}

// An operand too deep is refused for its depth at the cost of the levels the
// parser admits, whatever stands at its leaves.
func TestParseMap_RefusesADeepOperandBeforeReadingIt(t *testing.T) {
	parser := documentParser(t)
	for _, tc := range []struct {
		name    string
		field   string
		op      string
		operand any
		want    quarryerr.Code
	}{
		{"objects, $eq", "meta", "$eq", nestedOperand(9_000, inObject), quarryerr.CodeDepthExceeded},
		{"objects, $ne", "meta", "$ne", nestedOperand(9_000, inObject), quarryerr.CodeDepthExceeded},
		{"objects, $contains", "meta", "$contains", nestedOperand(9_000, inObject), quarryerr.CodeDepthExceeded},
		{"arrays, $contains", "meta", "$contains", nestedOperand(9_000, inArray), quarryerr.CodeDepthExceeded},
		{"an array's element", "scores", "$contains", []any{nestedOperand(9_000, inObject)}, quarryerr.CodeValueTypeMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			allocated := alloctest.Bytes(func() {
				_, err = parser.ParseMap(map[string]any{tc.field: map[string]any{tc.op: tc.operand}})
			})

			var refused *quarryerr.Error
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, string(tc.want), refused.Code)
			assert.Less(t, len(refused.Message), 200)
			assert.Less(t, allocated, uint64(16<<10))
		})
	}
}

// A number refused inside an operand is named by its path, written once.
func TestParseMap_NamesAnUnportableNumberByItsPath(t *testing.T) {
	parser := documentParser(t)
	long := strings.Repeat("k", 1_000)

	_, err := parser.ParseMap(map[string]any{"meta": map[string]any{"$contains": map[string]any{
		long: []any{true, map[string]any{"b": json.Number("0.10000000000000001")}},
	}}})

	var refused *quarryerr.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, string(quarryerr.CodeValueTypeMismatch), refused.Code)
	assert.Contains(t, refused.Message, long+": [1]: b: 0.10000000000000001 has more precision than a float64 holds")
	assert.Equal(t, 1, strings.Count(refused.Message, long))
}

// A document at the bound is read, and one a level deeper is not.
func TestParseMap_HoldsAnOperandToMaxDepth(t *testing.T) {
	parser := documentParser(t)
	bound := core.DefaultConfig().MaxDepth
	at := func(depth int) error {
		var operand any = "leaf"
		for range depth {
			operand = inObject(operand)
		}
		_, err := parser.ParseMap(map[string]any{"meta": map[string]any{"$contains": operand}})
		return err
	}

	require.NoError(t, at(bound))
	var refused *quarryerr.Error
	require.ErrorAs(t, at(bound+1), &refused)
	assert.Equal(t, string(quarryerr.CodeDepthExceeded), refused.Code)
}
