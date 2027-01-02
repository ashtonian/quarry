//go:build unit || integration

package quarrytest

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
)

// DistantTables creates the tables of BenchDistantWrites: distant_rows, the labels
// its rows carry, two of them, and their pairs.
const DistantTables = `CREATE TABLE distant_rows (id TEXT PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE distant_labels (id TEXT PRIMARY KEY);
CREATE TABLE distant_row_labels (row_id TEXT NOT NULL, label_id TEXT NOT NULL, PRIMARY KEY (row_id, label_id));
INSERT INTO distant_labels VALUES ('red'), ('blue')`

// distantDelay is what a distant benchmark adds to each round trip: about what
// the next data center of a region is away.
const distantDelay = time.Millisecond

// distantRow is a row of distant_rows.
type distantRow struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,patch"`
}

// distantLabel is a row of distant_labels.
type distantLabel struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// distantBatch is how many rows BenchDistantWrites' update of several keys and
// its upsert write.
const distantBatch = 20

// BenchDistantWrites benchmarks, on p's empty distant_rows, creates, updates, an
// upsert and a delete, with and without labels, with distantDelay added to each round trip p's connections take over
// wire, and reports the round trips of each: what a write costs an application
// whose database is not beside it.
func BenchDistantWrites(b *testing.B, p *quarry.Provider, wire *dbtest.Wire) {
	b.Helper()
	ctx := b.Context()
	owners := quarry.MustDefine[distantRow]("distant_rows", quarry.ClientKeys())
	labels := quarry.MustDefine[distantLabel]("distant_labels")
	pairs := quarry.Through("distant_row_labels", "row_id", "label_id")
	model := quarry.MustModel(quarry.Related(owners, "labels", quarry.ManyToMany(labels, pairs, quarry.Writable())))
	bound, err := model.Bind(p)
	if err != nil {
		b.Fatal(err)
	}
	rows := quarry.Of(bound, owners)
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
	// Each write's changes alternate between two, so that every run writes.
	colors := [2]string{"red", "blue"}
	parse := func(body func(i int) string) [2]*patch.ParsedPatch {
		b.Helper()
		var patches [2]*patch.ParsedPatch
		for i := range patches {
			parsed, err := rows.Table().ParseMergePatch([]byte(body(i)))
			if err != nil {
				b.Fatal(err)
			}
			patches[i] = parsed
		}
		return patches
	}
	renames := parse(func(i int) string {
		body := fmt.Sprintf(`{"name":"renamed %d"}`, i)
		return body
	})
	relabels := parse(func(i int) string {
		body := fmt.Sprintf(`{"labels":[%q]}`, colors[i])
		return body
	})
	labelled := func(b *testing.B, ids []string, i int, opts ...quarry.CreateOption) {
		b.Helper()
		bodies := make([]string, len(ids))
		for j, id := range ids {
			bodies[j] = fmt.Sprintf(`{"id":%q,"name":"row","labels":[%q]}`, id, colors[i%2])
		}
		reqs, err := rows.Table().ParseCreateBatch([]byte("[" + strings.Join(bodies, ",") + "]"))
		if err != nil {
			b.Fatal(err)
		}
		_, err = rows.Create(ctx, reqs, quarry.Scope{}, opts...)
		if err != nil {
			b.Fatal(err)
		}
	}
	batch := make([]quarry.Key, distantBatch)
	stored := make([]string, distantBatch)
	for i := range batch {
		stored[i] = create(b)
		batch[i] = quarry.Key{stored[i]}
	}
	one, several := quarry.ByKeys(batch[0]), quarry.ByKeys(batch...)
	update := func(b *testing.B, in *quarry.Resource[distantRow], changes [2]*patch.ParsedPatch, target quarry.Target, i int, opts ...quarry.UpdateOption) {
		b.Helper()
		_, err := in.Update(ctx, changes[i%2], target, quarry.Scope{}, opts...)
		if err != nil {
			b.Fatal(err)
		}
	}
	tx, err := p.Begin(ctx)
	if err != nil {
		b.Fatal(err)
	}
	within, err := rows.In(tx)
	if err != nil {
		b.Fatal(err)
	}
	inTransaction := func(b *testing.B, i int) { update(b, within, renames, one, i) }
	rollback := func() error {
		err := tx.Rollback(ctx)
		return err
	}
	writes := []struct {
		name string
		// run is the write, its i'th run, and settle what ends its runs, nil for
		// nothing.
		run    func(b *testing.B, i int)
		settle func() error
	}{
		// First, as the pool holds one connection and the transaction is open.
		{name: "update in a transaction", run: inTransaction, settle: rollback},
		{name: "create", run: func(b *testing.B, _ int) { create(b) }},
		{name: "update", run: func(b *testing.B, i int) { update(b, rows, renames, one, i) }},
		{name: "update of several keys", run: func(b *testing.B, i int) { update(b, rows, renames, several, i) }},
		{name: "update that skips unchanged", run: func(b *testing.B, i int) { update(b, rows, renames, one, i, quarry.SkipUnchanged()) }},
		{name: "create with a relation", run: func(b *testing.B, i int) {
			next++
			labelled(b, []string{strconv.Itoa(next)}, i)
		}},
		{name: "update of a relation", run: func(b *testing.B, i int) { update(b, rows, relabels, one, i) }},
		{name: "upsert of rows with a relation", run: func(b *testing.B, i int) {
			labelled(b, stored, i, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		}},
		{name: "create and delete", run: func(b *testing.B, _ int) { remove(b, create(b)) }},
	}
	for _, write := range writes {
		// The connection prepares each statement before any is counted: a
		// savepoint's the second time.
		for i := range 2 {
			write.run(b, i+1)
		}
		wire.Delay = distantDelay
		b.Run(write.name, func(b *testing.B) {
			i := 0
			trips := wire.Trips(func() {
				for b.Loop() {
					write.run(b, i)
					i++
				}
			})
			b.ReportMetric(float64(trips)/float64(b.N), "trips/op")
		})
		wire.Delay = 0
		if write.settle != nil {
			err = write.settle()
			if err != nil {
				b.Fatal(err)
			}
		}
	}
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
