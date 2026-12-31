//go:build unit

package corevalue_test

import (
	"database/sql/driver"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

// ownList writes its own column value.
type ownList []string

func (o ownList) Value() (driver.Value, error) {
	text := strings.Join(o, ",")
	return text, nil
}

// A list that writes itself is stored as it writes it, and as the JSON of
// its elements where the column holds those.
func TestStorageValue_OfAListThatWritesItself(t *testing.T) {
	list := core.TypeOf(reflect.TypeFor[ownList]())
	for storage, want := range map[core.SQLType]string{"": "a,b", core.SQLJSONB: `["a","b"]`, core.SQLTextArray: `["a","b"]`} {
		list.SQLType = storage
		stored, err := corevalue.StorageValue(list, ownList{"a", "b"})
		require.NoError(t, err)
		assert.Equal(t, want, stored, "declared %q", storage)
	}
}

func TestNormalizeJSON(t *testing.T) {
	type doc struct {
		Name string            `json:"name"`
		Tags []string          `json:"tags"`
		Meta map[string]uint64 `json:"meta"`
	}
	tests := []struct {
		name string
		in   any
		want any
	}{
		{"decoder numbers", map[string]any{"a": json.Number("1"), "b": json.Number("2.5"), "c": json.Number("18446744073709551615")},
			map[string]any{"a": int64(1), "b": 2.5, "c": uint64(18446744073709551615)}},
		{"exact exponent integer", json.Number("1e2"), int64(100)},
		{"large exact decimal integer", json.Number("9007199254740993.0"), int64(9007199254740993)},
		{"portable fraction", json.Number("0.1"), 0.1},
		{"nested arrays", []any{json.Number("1"), []any{true, nil, "x"}}, []any{int64(1), []any{true, nil, "x"}}},
		{"typed struct", doc{Name: "n", Tags: []string{"a"}, Meta: map[string]uint64{"k": 7}},
			map[string]any{"name": "n", "tags": []any{"a"}, "meta": map[string]any{"k": int64(7)}}},
		{"typed slice", []string{"x", "y"}, []any{"x", "y"}},
		{"go int", 42, int64(42)},
		{"go float", float32(0.5), 0.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := corevalue.NormalizeJSON(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNormalizeJSON_Rejects(t *testing.T) {
	for name, in := range map[string]any{
		"integer beyond 64 bits":    json.Number("123456789012345678901234"),
		"rounded decimal":           json.Number("1.0000000000000000001"),
		"rounded large decimal":     json.Number("9007199254740992.5"),
		"exponent integer overflow": json.Number("18446744073709551616.0"),
		"unbounded exponent":        json.Number("1e-1000000000"),
		"infinite literal":          json.Number("1e400"),
		"nested overflow":           map[string]any{"a": []any{json.Number("99999999999999999999")}},
		"not JSON":                  func() {},
		"text of a typed map":       map[string]string{"k": "a\xff"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := corevalue.NormalizeJSON(in)
			assert.Error(t, err)
		})
	}
}
