//go:build unit

package quarrysql_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/internal/routebench"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarrysql"
)

// BenchmarkListPartial lists a page of wide rows from an in-memory
// database, whole and under a field mask, through List and ListPartial
// (quarrytest.BenchWideLists): the cost of the columns a list reads, scans
// and decodes, without a network between.
func BenchmarkListPartial(b *testing.B) {
	db := quarrysql.MemoryDB(b)
	dbtest.Exec(b, db, quarrytest.WideTable("TEXT"))
	insert := quarrytest.WideInsert(func(n int) string {
		placeholder := "?" + strconv.Itoa(n)
		return placeholder
	})
	for i := range 1000 {
		_, err := db.ExecContext(b.Context(), insert, quarrytest.WideValues(b, i)...)
		if err != nil {
			b.Fatal(err)
		}
	}
	p, err := quarrysql.New(b.Context(), db)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchWideLists(b, quarry.MustNew[quarrytest.WideRow](p, "wide_rows", quarry.PageSize(100, 100)))
}

// BenchmarkListExpand lists a page of owners with their children from an
// in-memory database, as keys, as keys and then the children's own list,
// and as an expansion, whole and under a mask (quarrytest.BenchExpandLists).
func BenchmarkListExpand(b *testing.B) {
	quarrytest.BenchExpandLists(b, benchProvider(b))
}

// BenchmarkCommit inserts a row in a transaction of its own, on a file in each
// journal mode at each level of synchronous: what a commit waits for the disk.
// docs/operations/sqlite.md has its numbers on Linux.
func BenchmarkCommit(b *testing.B) {
	for _, journal := range []quarrysql.JournalMode{
		quarrysql.JournalModeWAL, quarrysql.JournalModeDelete, quarrysql.JournalModeTruncate, quarrysql.JournalModePersist, quarrysql.JournalModeMemory,
	} {
		for _, synchronous := range []quarrysql.Synchronous{
			quarrysql.SynchronousOff, quarrysql.SynchronousNormal, quarrysql.SynchronousFull, quarrysql.SynchronousExtra,
		} {
			name := fmt.Sprintf("journal_mode=%s/synchronous=%s", journal, synchronous)
			b.Run(name, func(b *testing.B) { benchCommit(b, journal, synchronous) })
		}
	}
}

func benchCommit(b *testing.B, journal quarrysql.JournalMode, synchronous quarrysql.Synchronous) {
	b.Helper()
	opened, err := quarrysql.Open(b.Context(), quarrysql.Config{DSN: filepath.Join(b.TempDir(), "commit.db"), JournalMode: journal, Synchronous: synchronous})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = opened.Close() })
	db := opened.DB()
	dbtest.Exec(b, db, `CREATE TABLE commits (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`)
	for b.Loop() {
		_, err = db.ExecContext(b.Context(), `INSERT INTO commits (body) VALUES ('one row of a transaction of its own')`)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// benchKeyed is a row of bench_keyed.
type benchKeyed struct {
	ID   int64  `json:"id"   db:"id"`
	Name string `json:"name" db:"name"`
}

// BenchmarkGetMany gets a hundred rows by their keys from an in-memory
// database, in one statement.
func BenchmarkGetMany(b *testing.B) {
	db := quarrysql.MemoryDB(b)
	dbtest.Exec(b, db, `CREATE TABLE bench_keyed (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`)
	keys := make([]quarry.Key, 100)
	for i := range keys {
		id := int64(i + 1)
		_, err := db.ExecContext(b.Context(), "INSERT INTO bench_keyed (id, name) VALUES (?, ?)", id, fmt.Sprintf("row %d", id))
		require.NoError(b, err)
		keys[i] = quarry.Key{id}
	}
	p, err := quarrysql.New(b.Context(), db)
	require.NoError(b, err)
	r := quarry.MustNew[benchKeyed](p, "bench_keyed")
	b.ReportAllocs()
	for b.Loop() {
		got, err := r.GetMany(b.Context(), nil, keys, quarry.Scope{})
		require.NoError(b, err)
		require.Len(b, got.Found, len(keys))
	}
}

// BenchmarkRoutes serves a resource's routes over an in-memory database, each
// from the HTTP request to its answer (routebench.Run).
func BenchmarkRoutes(b *testing.B) {
	db := quarrysql.MemoryDB(b)
	for _, statement := range routebench.Table("TEXT", "TEXT") {
		dbtest.Exec(b, db, statement)
	}
	p, err := quarrysql.New(b.Context(), db)
	if err != nil {
		b.Fatal(err)
	}
	routebench.Run(b, p)
}

// BenchmarkCompareDecimals compares two decimals as the collation of a decimal
// column does, once for every step of a sort or an index build.
func BenchmarkCompareDecimals(b *testing.B) {
	for _, bc := range []struct{ name, left, right string }{
		{"apart in length", "99.5", "12345678.9013"},
		{"apart in the last digit", "12345678.9012", "12345678.9013"},
		{"past a double", "9007199254740992.9", "9007199254740993.01"},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				quarrysql.CompareDecimals(bc.left, bc.right)
			}
		})
	}
}

// BenchmarkStages lists and updates owners from an in-memory database on a
// provider without an observer and on one observed by a counter
// (quarrytest.BenchStages): what reporting the stages costs.
func BenchmarkStages(b *testing.B) {
	b.Run("unobserved", func(b *testing.B) { quarrytest.BenchStages(b, quarrytest.BenchStageOwners(b, benchProvider(b))) })
	b.Run("observed", func(b *testing.B) {
		counter := &quarrytest.StageCounter{}
		quarrytest.BenchStages(b, quarrytest.BenchStageOwners(b, benchProvider(b, quarrysql.Observer(counter))))
		ended := counter.Ended()
		if ended == 0 {
			b.Fatal("no stage was observed")
		}
	})
}

// benchDocument is a row of bench_documents: a document of ten members,
// about 250 bytes.
type benchDocument struct {
	ID    int64          `json:"id"    db:"id"    quarry:"filter"`
	Attrs map[string]any `json:"attrs" db:"attrs" quarry:"patch"`
}

// BenchmarkWriteDocuments writes a document in each of 4,096 rows of an
// in-memory database: the merge's UPDATE alone, the update that reads the
// rows back, the same skipping unchanged rows where each changes and where
// none does, and the rows' create.
func BenchmarkWriteDocuments(b *testing.B) {
	const rows = 4096
	db := quarrysql.MemoryDB(b)
	dbtest.Exec(b, db, `CREATE TABLE bench_documents (id INTEGER PRIMARY KEY, attrs TEXT)`)
	p, err := quarrysql.New(b.Context(), db)
	require.NoError(b, err)
	r := quarry.MustNew[benchDocument](p, "bench_documents", quarry.ClientKeys(), quarry.WriteLimits(quarry.Limits{MaxRows: rows}))
	creates := make([]*quarry.CreateRequest, rows)
	for i := range creates {
		body := fmt.Sprintf(`{"id":%d,"attrs":{"color":"blue","count":%d,"dims":{"w":10,"h":2.5,"d":4},"label":"item %d","maker":"acme works","notes":"a line of text about the item","price":19.95,"stock":true,"tags":["a","b","c"],"tier":3}}`, i+1, i, i)
		creates[i], err = r.Table().ParseCreate([]byte(body))
		require.NoError(b, err)
	}
	create := func(b *testing.B) {
		b.Helper()
		_, err := r.Create(b.Context(), creates, quarry.Scope{})
		require.NoError(b, err)
	}
	merges := make([]*patch.ParsedPatch, 2)
	for i := range merges {
		merges[i], err = r.Table().ParseMergePatch(fmt.Appendf(nil, `{"attrs":{"count":%d,"tier":%d}}`, -1-i, 4+i))
		require.NoError(b, err)
	}
	all, err := r.Table().ParseFilter(`{"id":{"$gte":0}}`)
	require.NoError(b, err)
	create(b)

	b.Run("merge statement", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			set, err := patchtest.Render(merges[i%2], filtersql.SQLite(), nil)
			require.NoError(b, err)
			_, err = db.ExecContext(b.Context(), "UPDATE bench_documents SET "+set.SetClause, set.Args...)
			require.NoError(b, err)
		}
	})
	for _, bench := range []struct {
		name   string
		merges []*patch.ParsedPatch
		opts   []quarry.UpdateOption
	}{
		{"merge", merges, nil},
		{"merge skipping unchanged, changed", merges, []quarry.UpdateOption{quarry.SkipUnchanged()}},
		{"merge skipping unchanged, unchanged", merges[1:], []quarry.UpdateOption{quarry.SkipUnchanged()}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			_, err := r.Update(b.Context(), merges[1], quarry.ByFilter(all), quarry.Scope{})
			require.NoError(b, err)
			for i := 0; b.Loop(); i++ {
				_, err := r.Update(b.Context(), bench.merges[i%len(bench.merges)], quarry.ByFilter(all), quarry.Scope{}, bench.opts...)
				require.NoError(b, err)
			}
		})
	}
	b.Run("create", func(b *testing.B) {
		for b.Loop() {
			b.StopTimer()
			dbtest.Exec(b, db, `DELETE FROM bench_documents`)
			b.StartTimer()
			create(b)
		}
	})
}

// benchPaper is a row with a large JSON document in a typed column and in an
// untyped one.
type benchPaper struct {
	ID    int64          `json:"id"    db:"id"    quarry:"filter"`
	Body  benchPaperBody `json:"body"  db:"body"  quarry:"patch"`
	Attrs map[string]any `json:"attrs" db:"attrs" quarry:"patch"`
}

type benchPaperBody struct {
	Text  string   `json:"text"`
	Lines []string `json:"lines"`
}

// BenchmarkPatchLargeDocument patches one row's document with 1 MiB of text,
// as one string and as 1,024, from the request's body to the row read back.
func BenchmarkPatchLargeDocument(b *testing.B) {
	const size = 1 << 20
	db := quarrysql.MemoryDB(b)
	dbtest.Exec(b, db, `CREATE TABLE bench_papers (id INTEGER PRIMARY KEY, body TEXT NOT NULL, attrs TEXT NOT NULL)`)
	dbtest.Exec(b, db, `INSERT INTO bench_papers VALUES (1, '{"text":"","lines":[]}', '{}')`)
	p, err := quarrysql.New(b.Context(), db)
	require.NoError(b, err)
	r := quarry.MustNew[benchPaper](p, "bench_papers", quarry.ParserOptions(core.WithMaxInputSize(2*size)))
	text := strings.Repeat("a", size)
	lines := make([]string, 1024)
	for i := range lines {
		lines[i] = text[:size/len(lines)]
	}
	for _, bench := range []struct {
		name   string
		member string
		value  any
	}{
		{"typed, one string", "body", map[string]any{"text": text}},
		{"typed, 1024 strings", "body", map[string]any{"lines": lines}},
		{"untyped, one string", "attrs", map[string]any{"text": text}},
		{"untyped, 1024 strings", "attrs", map[string]any{"lines": lines}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			body, err := json.Marshal(map[string]any{bench.member: bench.value})
			require.NoError(b, err)
			b.ReportAllocs()
			for b.Loop() {
				parsed, err := r.Table().ParseMergePatch(body)
				require.NoError(b, err)
				_, err = r.Update(b.Context(), parsed, quarry.ByKey(quarry.Key{int64(1)}), quarry.Scope{})
				require.NoError(b, err)
			}
		})
	}
}

// BenchmarkTypedWrites creates and updates batches of rows of a column of each
// scalar type in an in-memory database (quarrytest.BenchTypedWrites).
func BenchmarkTypedWrites(b *testing.B) {
	db := quarrysql.MemoryDB(b)
	dbtest.Exec(b, db, quarrytest.TypedTableSQLite)
	p, err := quarrysql.New(b.Context(), db)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchTypedWrites(b, p)
}

// benchProvider is the provider over a new in-memory database holding the
// owners and children quarrytest.ExpandBenchData holds.
func benchProvider(b *testing.B, opts ...quarrysql.Option) *quarry.Provider {
	b.Helper()
	db := quarrysql.MemoryDB(b)
	for _, table := range quarrytest.ExpandBenchTables(filtersql.SQLite().CodePointOrder) {
		dbtest.Exec(b, db, table)
	}
	for insert, rows := range quarrytest.ExpandBenchRows(func(n int) string {
		placeholder := "?" + strconv.Itoa(n)
		return placeholder
	}) {
		for _, row := range rows {
			_, err := db.ExecContext(b.Context(), insert, row...)
			if err != nil {
				b.Fatal(err)
			}
		}
	}
	p, err := quarrysql.New(b.Context(), db, opts...)
	if err != nil {
		b.Fatal(err)
	}
	return p
}
