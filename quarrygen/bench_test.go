//go:build unit

package quarrygen

import (
	"testing"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrygen/testdata/shapes"
)

// BenchmarkWrite writes the catalog of one definition, over the one the last
// run wrote.
func BenchmarkWrite(b *testing.B) {
	crowded := quarry.MustDefine[shapes.Crowded]("crowded")
	dir := b.TempDir()
	b.ReportAllocs()
	for b.Loop() {
		err := Write(dir, crowded.Declaration())
		if err != nil {
			b.Fatal(err)
		}
	}
}
