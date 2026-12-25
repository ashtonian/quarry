//go:build unit

package corebase_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/internal/corebase"
)

type namedText string

func TestJSONKind(t *testing.T) {
	text := "x"
	var noText *string
	var held any = &text
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"null", nil, "null"},
		{"a decoded string", "x", "a string"},
		{"a decoded boolean", true, "a boolean"},
		{"a decoded number", float64(1), "a number"},
		{"a number kept as its text", json.Number("1"), "a number"},
		{"a decoded object", map[string]any{}, "an object"},
		{"a decoded array", []any{}, "an array"},
		{"a named string", namedText("x"), "a string"},
		{"an integer", int8(1), "a number"},
		{"an unsigned integer", uint64(1), "a number"},
		{"a struct", time.Time{}, "an object"},
		{"a typed map", map[int]string{}, "an object"},
		{"bytes", []byte("x"), "an array"},
		{"a fixed-size array", [2]int{}, "an array"},
		{"a pointer to a value", &text, "a string"},
		{"an interface holding a pointer", &held, "a string"},
		{"a nil pointer", noText, "null"},
		{"a channel", make(chan int), "another value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, corebase.JSONKind(tt.value))
		})
	}
}
