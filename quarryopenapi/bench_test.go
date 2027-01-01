//go:build unit

package quarryopenapi_test

import "testing"

// BenchmarkBuild builds the OpenAPI document of two related resources, which
// an application does once, as it starts.
func BenchmarkBuild(b *testing.B) {
	api := newDocAPI(b)
	b.ReportAllocs()
	for b.Loop() {
		api.build(b)
	}
}
