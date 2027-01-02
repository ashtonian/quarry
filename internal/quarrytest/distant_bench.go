//go:build unit || integration

package quarrytest

import (
	"strconv"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
)

// DistantTable creates distant_rows, the table of BenchDistantWrites.
const DistantTable = `CREATE TABLE distant_rows (id TEXT PRIMARY KEY, name TEXT NOT NULL)`

// distantDelay is what BenchDistantWrites adds to each round trip: about what
// the next data center of a region is away.
const distantDelay = time.Millisecond

// distantRow is a row of distant_rows.
type distantRow struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,patch"`
}

// BenchDistantWrites benchmarks, on p's empty distant_rows, a create, an update
// and a delete of one row with distantDelay added to each round trip p's
// connections take over wire, and reports the round trips of each: what a write
// costs an application whose database is not beside it.
func BenchDistantWrites(b *testing.B, p *quarry.Provider, wire *dbtest.Wire) {
	b.Helper()
	ctx := b.Context()
	rows := quarry.MustNew[distantRow](p, "distant_rows", quarry.ClientKeys())
	next := 0
	create := func(b *testing.B) string {
		b.Helper()
		next++
		id := strconv.Itoa(next)
		row, err := rows.ServerCreate(distantRow{ID: id, Name: "row"})
		if err != nil {
			b.Fatal(err)
		}
		_, err = rows.Create(ctx, []*quarry.CreateRequest{row}, quarry.Scope{})
		if err != nil {
			b.Fatal(err)
		}
		return id
	}
	remove := func(b *testing.B, id string) {
		b.Helper()
		_, err := rows.Delete(ctx, quarry.ByID(id), quarry.Scope{})
		if err != nil {
			b.Fatal(err)
		}
	}
	var renames [2]*patch.ParsedPatch
	for i := range renames {
		rename, err := rows.Table().ParseMergePatch([]byte(`{"name":"renamed ` + strconv.Itoa(i) + `"}`))
		if err != nil {
			b.Fatal(err)
		}
		renames[i] = rename
	}
	updated := create(b)
	update := func(b *testing.B, i int) {
		b.Helper()
		_, err := rows.Update(ctx, renames[i%2], quarry.ByID(updated), quarry.Scope{})
		if err != nil {
			b.Fatal(err)
		}
	}
	// The connection prepares each statement before any is counted.
	update(b, 1)
	remove(b, create(b))
	wire.Delay = distantDelay
	b.Cleanup(func() { wire.Delay = 0 })

	b.Run("create", func(b *testing.B) {
		trips := wire.Trips(func() {
			for b.Loop() {
				create(b)
			}
		})
		b.ReportMetric(float64(trips)/float64(b.N), "trips/op")
	})
	b.Run("update", func(b *testing.B) {
		i := 0
		trips := wire.Trips(func() {
			for b.Loop() {
				update(b, i)
				i++
			}
		})
		b.ReportMetric(float64(trips)/float64(b.N), "trips/op")
	})
	b.Run("create and delete", func(b *testing.B) {
		trips := wire.Trips(func() {
			for b.Loop() {
				remove(b, create(b))
			}
		})
		b.ReportMetric(float64(trips)/float64(b.N), "trips/op")
	})
}
