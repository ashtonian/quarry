//go:build unit

package coretext

import (
	"encoding/json"
	"testing"
	"time"
)

// BenchmarkMarshal encodes a decoded document of ten members, about 250
// bytes, a set of a hundred integers, as a filter binds one, and a document an
// application builds of its own Go types.
func BenchmarkMarshal(b *testing.B) {
	integers := make([]any, 100)
	for i := range integers {
		integers[i] = int64(i) * 1_000_003
	}
	for _, bench := range []struct {
		name  string
		value any
	}{
		{"decoded", map[string]any{
			"color": "blue", "count": json.Number("17"), "label": "item 17", "maker": "acme works",
			"dims":  map[string]any{"w": json.Number("10"), "h": json.Number("2.5"), "d": json.Number("4")},
			"notes": "a line of text about the item", "price": json.Number("19.95"), "stock": true,
			"tags": []any{"a", "b", "c"}, "tier": json.Number("3"),
		}},
		{"integers", integers},
		{"Go values", map[string]any{
			"color": "blue", "count": 17, "label": "item 17", "maker": "acme works",
			"dims":  map[string]int{"w": 10, "h": 2, "d": 4},
			"notes": "a line of text about the item", "price": 19.95, "stock": true,
			"tags": []string{"a", "b", "c"}, "since": time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
		}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, err := Marshal(bench.value)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
