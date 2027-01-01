//go:build unit

package exchange

import (
	"net/http"
	"testing"

	"github.com/ashtonian/quarry/quarryerr"
)

// BenchmarkParseQuery decodes a list request's query string.
func BenchmarkParseQuery(b *testing.B) {
	const raw = "status=active&rank_gte=3&sort=-rank,name&page_size=50&fields=id,name,status"
	b.ReportAllocs()
	for b.Loop() {
		_, err := ParseQuery(raw)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFound answers a get of a tagged row: its row, the 304 its ETag
// answers, and under the preferences a client sends with a write.
func BenchmarkFound(b *testing.B) {
	const etag = `"v7"`
	row := &paramItem{ID: "i1", Name: "pump"}
	for _, bb := range []struct {
		name   string
		header http.Header
		status int
	}{
		{"row", http.Header{}, http.StatusOK},
		{"not modified", http.Header{"If-None-Match": {etag}}, http.StatusNotModified},
		{"preferences", http.Header{"Prefer": {"return=representation, handling=lenient"}}, http.StatusOK},
	} {
		b.Run(bb.name, func(b *testing.B) {
			req := Request{Method: http.MethodGet, Collection: "/items", Params: []string{"i1"}, Header: bb.header}
			b.ReportAllocs()
			for b.Loop() {
				res := Found(req, row, etag)
				if res.Status != bb.status {
					b.Fatalf("answered %d, want %d", res.Status, bb.status)
				}
			}
		})
	}
}

// BenchmarkFailure answers a refused request with its problem document.
func BenchmarkFailure(b *testing.B) {
	refused := quarryerr.NewError(quarryerr.CodeInvalidEnumValue, "status is none of active, inactive")
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		_, err := Failure(ctx, refused)
		if err != nil {
			b.Fatal(err)
		}
	}
}
