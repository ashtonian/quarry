//go:build unit || integration

package quarrytest

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/rowtype"
)

// TypedRow is a row of typed_rows: one column of each type a parameter binds
// in a form of its own, and a list, so a write of every column measures
// what binding its values costs.
type TypedRow struct {
	ID    int64             `json:"id"    db:"id"    quarry:"filter,sort"`
	I8    int64             `json:"i8"    db:"i8"    quarry:"patch"`
	F8    float64           `json:"f8"    db:"f8"    quarry:"patch"`
	Num   decimal.Decimal   `json:"num"   db:"num"   quarry:"patch"`
	At    time.Time         `json:"at"    db:"at"    quarry:"patch"`
	Local time.Time         `json:"local" db:"local" quarry:"patch"`
	Day   rowtype.Date      `json:"day"   db:"day"   quarry:"patch"`
	Clock rowtype.LocalTime `json:"clock" db:"clock" quarry:"patch"`
	Span  rowtype.Interval  `json:"span"  db:"span"  quarry:"patch"`
	U     uuid.UUID         `json:"u"     db:"u"     quarry:"patch"`
	Flag  bool              `json:"flag"  db:"flag"  quarry:"patch"`
	Names []string          `json:"names" db:"names" quarry:"patch"`
}

// TypedTable creates typed_rows on PostgreSQL and CockroachDB, and
// TypedTableSQLite on SQLite.
const (
	TypedTable = `CREATE TABLE typed_rows (
		id bigint PRIMARY KEY, i8 bigint NOT NULL, f8 double precision NOT NULL, num numeric NOT NULL,
		at timestamptz NOT NULL, local timestamp NOT NULL, day date NOT NULL, clock time NOT NULL, span interval NOT NULL,
		u uuid NOT NULL, flag boolean NOT NULL, names text[] NOT NULL)`
	TypedTableSQLite = `CREATE TABLE typed_rows (
		id INTEGER PRIMARY KEY, i8 INTEGER NOT NULL, f8 REAL NOT NULL, num TEXT NOT NULL,
		at DATETIME NOT NULL, local DATETIME NOT NULL, day TEXT NOT NULL, clock TEXT NOT NULL, span TEXT NOT NULL,
		u TEXT NOT NULL, flag BOOLEAN NOT NULL, names TEXT NOT NULL)`
)

// typedBenchMembers are the members of TypedRow but its key, for row id of
// one of the sets of values the benchmarks alternate between.
func typedBenchMembers(id int64, set int) string {
	members := fmt.Sprintf(`"i8":%d,"f8":%v,"num":"%d.%03d","at":"2026-0%d-02T03:04:05.123456Z","local":"2026-0%d-03T03:04:05.123456Z","day":"2026-0%d-%02d","clock":"10:3%d:%02d.000001","span":"P%dDT4H5M","names":["alpha","beta %d"],"u":"%s","flag":%t`,
		typedBenchInteger(id, set), float64(id)/float64(set+7), id, set+2, set+2, set+2, set+2, id%28+1, set, id%60, id%28+int64(set)+1, set,
		uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "%d/%d", set, id)), set == 0)
	return members
}

// typedBenchInteger is the i8 of row id in set.
func typedBenchInteger(id int64, set int) int64 {
	integer := 9007199254740993 + id*int64(set+2)
	return integer
}

// BenchTypedWrites benchmarks, on p's empty typed_rows, a Create and an
// UpdateBatch of each batch size that write every typed column of each row,
// and an UpdateBatch whose rows each expect the value they hold: composing the
// batch, binding its values, the statements' round trips and reading the rows
// back. The sizes run from one row, which most writes are, to the default
// write limit (quarry.DefaultMaxRows), where a cost that grows with the square
// of the rows shows.
func BenchTypedWrites(b *testing.B, p *quarry.Provider) {
	b.Helper()
	rows := quarry.MustNew[TypedRow](p, "typed_rows", quarry.ClientKeys())
	sizes := []int{1, 10, 100, 500}
	next := int64(1)
	create := func(b *testing.B, size int) {
		b.Helper()
		createTyped(b, rows, next, size)
		next += int64(size)
	}
	create(b, sizes[len(sizes)-1])
	for _, size := range sizes {
		b.Run("create/rows="+strconv.Itoa(size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				create(b, size)
			}
		})
	}
	for _, size := range sizes {
		batches := [2][]quarry.RowUpdate{typedUpdates(b, rows, size, 0), typedUpdates(b, rows, size, 1)}
		b.Run("update/rows="+strconv.Itoa(size), func(b *testing.B) {
			updateTyped(b, rows, batches)
		})
		for set, batch := range batches {
			for i := range batch {
				batch[i].Expect = []quarry.Expectation{quarry.Expect("i8", typedBenchInteger(int64(i+1), 1-set))}
			}
		}
		b.Run("expect/rows="+strconv.Itoa(size), func(b *testing.B) {
			updateTyped(b, rows, batches)
		})
	}
}

// updateTyped writes the two batches in turn, so each changes what it writes,
// and leaves the rows as the second does.
func updateTyped(b *testing.B, rows *quarry.Resource[TypedRow], batches [2][]quarry.RowUpdate) {
	b.Helper()
	b.ReportAllocs()
	set := 0
	write := func() {
		batch := batches[set]
		set = 1 - set
		res, err := rows.UpdateBatch(b.Context(), batch, quarry.Scope{})
		if err != nil {
			b.Fatal(err)
		}
		if len(res.Changed) != len(batch) {
			b.Fatalf("the batch changed %d rows, not %d", len(res.Changed), len(batch))
		}
	}
	for b.Loop() {
		write()
	}
	b.StopTimer()
	if set == 1 {
		write()
	}
}

// createTyped creates size rows, keyed from first.
func createTyped(b *testing.B, rows *quarry.Resource[TypedRow], first int64, size int) {
	b.Helper()
	batch := make([]*quarry.CreateRequest, size)
	for i := range batch {
		id := first + int64(i)
		row, err := rows.Table().ParseCreate(fmt.Appendf(nil, `{"id":%d,%s}`, id, typedBenchMembers(id, 1)))
		if err != nil {
			b.Fatal(err)
		}
		batch[i] = row
	}
	res, err := rows.Create(b.Context(), batch, quarry.Scope{})
	if err != nil {
		b.Fatal(err)
	}
	if len(res.Created) != size {
		b.Fatalf("the batch created %d rows, not %d", len(res.Created), size)
	}
}

// typedUpdates is a batch that writes set's values over the first size rows.
func typedUpdates(b *testing.B, rows *quarry.Resource[TypedRow], size, set int) []quarry.RowUpdate {
	b.Helper()
	updates := make([]quarry.RowUpdate, size)
	for i := range updates {
		id := int64(i + 1)
		p, err := rows.Table().ParseMergePatch([]byte("{" + typedBenchMembers(id, set) + "}"))
		if err != nil {
			b.Fatal(err)
		}
		updates[i] = quarry.RowUpdate{Key: quarry.Key{id}, Patch: p}
	}
	return updates
}
