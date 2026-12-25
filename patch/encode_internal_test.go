//go:build unit

package patch

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/rowtype"
)

type encodeDated struct {
	When rowtype.Date `json:"when"`
}

type encodeLoop struct {
	Next *encodeLoop `json:"next"`
}

// A Go value encoding/json writes no JSON of is refused without the Go
// type the encoder's own error names.
func TestEncodeJSON_ARefusalNamesNoGoType(t *testing.T) {
	loop := &encodeLoop{}
	loop.Next = loop
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"a member that writes itself and refuses", encodeDated{}, `invalid civil date "": expected YYYY-MM-DD`},
		{"a value that writes itself and refuses", new(rowtype.Date), `invalid civil date "": expected YYYY-MM-DD`},
		{"a number JSON does not hold", map[string]any{"n": math.NaN()}, "the number NaN has no JSON form"},
		{"a type JSON has no form for", map[string]any{"c": make(chan int)}, "the value has no JSON form"},
		{"a value that holds itself", loop, "the value has no JSON form"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := encodeJSON(tt.value)
			require.EqualError(t, err, tt.want)
		})
	}
	data, err := encodeJSON(map[string]any{"a": 1})
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(data))
}
