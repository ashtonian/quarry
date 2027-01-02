//go:build unit || integration

package quarrytest

import (
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
)

// DistantTable creates distant_rows, the table of BenchDistantWrites.
const DistantTable = `CREATE TABLE distant_rows (id TEXT PRIMARY KEY, name TEXT NOT NULL)`

// distantDelay is what a distant benchmark adds to each round trip: about what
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

// DistantRelations creates the tables of BenchDistantReads, and their rows: 200
// owners of three tags each.
const DistantRelations = `CREATE TABLE distant_owners (id BIGINT PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE distant_tags (id BIGINT PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE distant_pairs (owner_id BIGINT NOT NULL, tag_id BIGINT NOT NULL, PRIMARY KEY (owner_id, tag_id));
INSERT INTO distant_owners SELECT n, 'owner ' || n::TEXT FROM generate_series(1, 200) AS n;
INSERT INTO distant_tags SELECT n, 'tag ' || n::TEXT FROM generate_series(1, 20) AS n;
INSERT INTO distant_pairs SELECT n, (n * 7 + k * 3) % 20 + 1 FROM generate_series(1, 200) AS n, generate_series(1, 3) AS k`

// distantOwner is a row of distant_owners, and distantTag of distant_tags.
type distantOwner struct {
	ID   int64  `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

type distantTag struct {
	ID   int64  `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

// BenchDistantReads benchmarks, on p's DistantRelations, a list of 20 owners and
// a get of one with each owner's tags, their keys alone and their rows, with
// distantDelay added to each round trip p's connections take over wire, and
// reports the round trips of each.
func BenchDistantReads(b *testing.B, p *quarry.Provider, wire *dbtest.Wire) {
	b.Helper()
	ctx := b.Context()
	owners := quarry.MustDefine[distantOwner]("distant_owners")
	tags := quarry.MustDefine[distantTag]("distant_tags")
	pairs := quarry.Through("distant_pairs", "owner_id", "tag_id")
	model := quarry.MustModel(quarry.Related(owners, "tags", quarry.ManyToMany(tags, pairs, quarry.Includable(), quarry.Expandable())))
	bound, err := model.Bind(p)
	if err != nil {
		b.Fatal(err)
	}
	r := quarry.Of(bound, owners)
	for _, relation := range []string{filter.ParamInclude, filter.ParamExpand} {
		related := url.Values{relation: {"tags"}}
		got, err := r.Table().ParseGet(related)
		if err != nil {
			b.Fatal(err)
		}
		related.Set(filter.ParamPageSize, "20")
		listed, err := r.Table().ParseList(related)
		if err != nil {
			b.Fatal(err)
		}
		for name, read := range map[string]func() error{
			"list": func() error {
				_, err := r.List(ctx, listed, quarry.Scope{})
				return err
			},
			"get": func() error {
				_, err := r.Get(ctx, got, quarry.Key{int64(7)}, quarry.Scope{})
				return err
			},
		} {
			// The connection prepares each statement before any is counted.
			err = read()
			if err != nil {
				b.Fatal(err)
			}
			b.Run(name+" "+relation, func(b *testing.B) {
				wire.Delay = distantDelay
				defer func() { wire.Delay = 0 }()
				b.ReportAllocs()
				trips := wire.Trips(func() {
					for b.Loop() {
						err := read()
						if err != nil {
							b.Fatal(err)
						}
					}
				})
				b.ReportMetric(float64(trips)/float64(b.N), "trips/op")
			})
		}
	}
}
