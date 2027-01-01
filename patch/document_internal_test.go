//go:build unit

package patch

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

type namedLabels map[string]string

// nestedMaps is levels maps, each the one member of the last.
func nestedMaps(levels int) map[string]any {
	document := map[string]any{}
	for range levels - 1 {
		document = map[string]any{"a": document}
	}
	return document
}

// A value asWritten takes is the one its type's decode and encode leave, and
// one they change or refuse it leaves to them.
func TestAsWritten_IsTheValueItsTypeWrites(t *testing.T) {
	open := reflect.TypeFor[map[string]any]()
	labels := reflect.TypeFor[map[string]string]()
	tests := []struct {
		name  string
		t     reflect.Type
		value any
		taken bool
	}{
		{"an open document", open, map[string]any{"a": "x", "n": json.Number("-1.50e+3"), "ok": true, "none": nil, "in": map[string]any{"l": []any{json.Number("1"), "<&>"}}}, true},
		{"an empty document", open, map[string]any{}, true},
		{"labels", labels, map[string]any{"site": "south", "é": "\u2028"}, true},
		{"lists of text", reflect.TypeFor[map[string][]string](), map[string]any{"a": []any{"x"}, "b": []any{}}, true},
		{"flags", reflect.TypeFor[map[string]bool](), map[string]any{"a": true}, true},
		{"a document at the depth JSON nests to", open, nestedMaps(maxDocumentDepth), true},
		{"a document past it", open, nestedMaps(maxDocumentDepth + 1), false},
		{"null for text", labels, map[string]any{"a": nil}, false},
		{"a number for text", labels, map[string]any{"a": json.Number("1")}, false},
		{"a number a Go type reads", reflect.TypeFor[map[string]float64](), map[string]any{"a": json.Number("1.0")}, false},
		{"keys a Go type reads", reflect.TypeFor[map[int]string](), map[string]any{"1": "x"}, false},
		{"a named type", reflect.TypeFor[namedLabels](), map[string]any{"a": "x"}, false},
		{"a Go map", labels, map[string]string{"a": "x"}, false},
		{"a Go value within", open, map[string]any{"a": 1}, false},
		{"a nil map within", open, map[string]any{"a": map[string]any(nil)}, false},
		{"a nil list within", open, map[string]any{"a": []any(nil)}, false},
		{"text that is not UTF-8", open, map[string]any{"a": "\xff"}, false},
		{"a name that is not UTF-8", labels, map[string]any{"\xff": "a"}, false},
		{"a json.Number of no text", open, map[string]any{"a": json.Number("")}, false},
		{"a json.Number that is none", open, map[string]any{"a": json.Number(" 1")}, false},
		{"another kind", labels, []any{"a"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			written, taken := asWritten(tt.t, tt.value, 0)
			require.Equal(t, tt.taken, taken)
			if !taken {
				return
			}
			decoded, err := decodeTyped(tt.t, tt.value)
			require.NoError(t, err)
			data, err := encodeJSON(decoded.Interface())
			require.NoError(t, err)
			var want any
			err = core.StdlibJSON{}.Decode(data, &want)
			require.NoError(t, err)
			assert.Equal(t, want, written)
		})
	}
}
