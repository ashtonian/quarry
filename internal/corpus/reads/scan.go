//go:build integration

package reads

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/rowtype"
)

type hiddenColumns struct {
	Extra string `json:"extra" db:"extra"`
}

type hiddenColumnRow struct {
	ID string `json:"id" db:"id"`
	*hiddenColumns
}

type hiddenMembers struct {
	X string `json:"x"`
}

type byValueDoc struct {
	hiddenMembers
	Y string `json:"y"`
}

// byValueRow embeds an unexported struct by value, whose promoted fields
// reflection sets, as encoding/json does.
type byValueRow struct {
	ID string `json:"id" db:"id"`
	hiddenColumns
	Doc byValueDoc `json:"doc" db:"doc"`
}

// A row scans the fields an unexported struct embedded by value promotes,
// and leaves a column the resource does not read behind an unexported
// embedded pointer, which reflection cannot allocate.
func rowScannerEmbeddedStructs(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("promoted by value", func(t *testing.T) {
			p, db := b.Open(t)
			b.Load(t, db, kit.SQLTable{Name: "by_value", Columns: []kit.SQLColumn{
				kit.Column[string]("id"), kit.Column[string]("extra").Required(), kit.Column[byValueDoc]("doc").Required(),
			}, Key: []string{"id"}}, [][]any{{"a", "promoted", `{"x":"member","y":"own"}`}})
			r, err := quarry.New[byValueRow](p, "by_value")
			require.NoError(t, err)
			rows := kit.ReadRows(t, b, r, "by_value")
			want := byValueRow{ID: "a", hiddenColumns: hiddenColumns{Extra: "promoted"}, Doc: byValueDoc{hiddenMembers: hiddenMembers{X: "member"}, Y: "own"}}
			assert.Equal(t, []byValueRow{want}, rows)
		})
		t.Run("an unread column behind a pointer", func(t *testing.T) {
			p, db := b.Open(t)
			b.Load(t, db, kit.SQLTable{Name: "hidden_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id"), kit.Column[string]("extra")}}, [][]any{{"a", "unread"}})
			r, err := quarry.New[hiddenColumnRow](p, "hidden_rows", quarry.ReadColumns("id"))
			require.NoError(t, err, "a column the resource does not read is never scanned")
			rows := kit.ReadRows(t, b, r, "hidden_rows")
			assert.Equal(t, []hiddenColumnRow{{ID: "a"}}, rows)
		})
	})
}

type storedSettings struct {
	Theme string `json:"theme"`
}

// storedRow holds every kind of value a column stores apart from integers,
// floats and text: on SQLite as text (timestamps and intervals, and as JSON
// documents and arrays), on PostgreSQL in its native type.
type storedRow struct {
	ID       string             `json:"id"       db:"id"`
	At       time.Time          `json:"at"       db:"at"`
	Until    *time.Time         `json:"until"    db:"until"`
	Counts   map[string]int     `json:"counts"   db:"counts"`
	Settings *storedSettings    `json:"settings" db:"settings"`
	Tags     []string           `json:"tags"     db:"tags"`
	Spans    []rowtype.Interval `json:"spans"    db:"spans"`
	Raw      json.RawMessage    `json:"raw"      db:"raw"`
	Dynamic  any                `json:"dynamic"  db:"dynamic"`
	Every    rowtype.Interval   `json:"every"    db:"every"`
}

// storedTable is storedRow's table, every column but id and every
// nullable.
func storedTable() kit.SQLTable {
	table := kit.SQLTable{Name: "stored", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[time.Time]("at"), kit.Column[*time.Time]("until"), kit.Column[map[string]int]("counts"),
		kit.Column[*storedSettings]("settings"), kit.Column[[]string]("tags"), kit.Column[[]rowtype.Interval]("spans"),
		kit.Column[json.RawMessage]("raw"), kit.Column[any]("dynamic"), kit.Column[rowtype.Interval]("every"),
	}}
	return table
}

// A row scans what each column stores, and NULL leaves its field zero.
func rowScannerStorage(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		// SQLite's text keeps nanoseconds, PostgreSQL's timestamptz
		// microseconds.
		nanos := 6000
		if b.Engine == kit.SQLite {
			nanos = 6006
		}
		at := time.Date(2026, 1, 2, 3, 4, 5, nanos, time.UTC)
		until := at.Add(time.Hour)
		b.Load(t, db, storedTable(), [][]any{
			{"a", at, until, `{"x":1}`, `{"theme":"dark"}`, []string{"p", "q"}, []rowtype.Interval{{Days: 1}}, json.RawMessage(`null`), `[1,"two"]`, rowtype.Interval{Microseconds: 3_600_000_000}},
			{"b", at, nil, nil, nil, nil, nil, nil, nil, rowtype.Interval{Months: 1}},
		})
		r := quarry.MustNew[storedRow](p, "stored")
		rows := kit.ReadRows(t, b, r, "stored")
		require.Len(t, rows, 2)
		assert.Equal(t, storedRow{
			ID: "a", At: at, Until: &until, Counts: map[string]int{"x": 1}, Settings: &storedSettings{Theme: "dark"},
			Tags: []string{"p", "q"}, Spans: []rowtype.Interval{{Days: 1}}, Raw: json.RawMessage(`null`), Dynamic: []any{json.Number("1"), "two"},
			Every: rowtype.Interval{Microseconds: 3_600_000_000},
		}, rows[0])
		assert.Equal(t, storedRow{ID: "b", At: at, Every: rowtype.Interval{Months: 1}}, rows[1], "NULL leaves a field zero")
	})
}

// instantsRow holds a timestamp column in every type a field declares one:
// itself, behind a pointer, in a nullable wrapper and in a list.
type instantsRow struct {
	ID          string              `json:"id"           db:"id"`
	At          time.Time           `json:"at"           db:"at"`
	Until       *time.Time          `json:"until"        db:"until"`
	Seen        sql.NullTime        `json:"seen"         db:"seen"`
	SeenPointer *sql.NullTime       `json:"seen_pointer" db:"seen_pointer"`
	Held        sql.Null[time.Time] `json:"held"         db:"held"`
	Times       []time.Time         `json:"times"        db:"times"`
	Pointers    []*time.Time        `json:"pointers"     db:"pointers"`
}

// A row answers every timestamp it holds in UTC on every engine, whatever
// location its driver reads one in: pgx reads a timestamptz, and each element
// of an array of them, in the process's. Two time.Time values are equal here
// only in the same location.
func rowScannerAnswersTimestampsInUTC(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		table := kit.SQLTable{Name: "instants", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id"), kit.Column[time.Time]("at"), kit.Column[*time.Time]("until"),
			// SQLite's driver reads a time.Time, which these scan, from a
			// DATETIME column alone.
			kit.Column[sql.NullTime]("seen").Holding(kit.SQLite, "DATETIME"),
			kit.Column[*sql.NullTime]("seen_pointer").Holding(kit.SQLite, "DATETIME"),
			kit.Column[sql.Null[time.Time]]("held").Holding(kit.SQLite, "DATETIME"),
			kit.Column[[]time.Time]("times"), kit.Column[[]*time.Time]("pointers"),
		}}
		at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
		later := at.Add(time.Hour)
		times := []time.Time{at, later}
		b.Load(t, db, table, [][]any{
			{"a", at, later, at, later, at, times, []*time.Time{&at, nil}},
			{"b", at, nil, nil, nil, nil, nil, nil},
		})
		r := quarry.MustNew[instantsRow](p, "instants")
		rows := kit.ReadRows(t, b, r, "instants")
		require.Len(t, rows, 2)
		assert.Equal(t, instantsRow{
			ID: "a", At: at, Until: &later, Seen: sql.NullTime{Time: at, Valid: true}, SeenPointer: &sql.NullTime{Time: later, Valid: true},
			Held: sql.Null[time.Time]{V: at, Valid: true}, Times: times, Pointers: []*time.Time{&at, nil},
		}, rows[0])
		assert.Equal(t, instantsRow{ID: "b", At: at}, rows[1], "NULL leaves a field zero")
	})
}

// A row that cannot hold what a column stores fails the read. A timestamp
// column holding text that is no timestamp is SQLite's alone: PostgreSQL's
// column refuses it.
func rowScannerRefusesWhatTheRowCannotHold(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		hour := rowtype.Interval{Microseconds: 3_600_000_000}
		for name, row := range map[string][]any{
			"NULL into a time.Time":          {"a", nil, nil, nil, nil, nil, nil, nil, nil, hour},
			"a member spelt in another case": {"a", at, nil, nil, `{"Theme":"dark"}`, nil, nil, nil, nil, hour},
			"JSON null for a map":            {"a", at, nil, json.RawMessage(`null`), nil, nil, nil, nil, nil, hour},
		} {
			t.Run(name, func(t *testing.T) {
				p, db := b.Open(t)
				b.Load(t, db, storedTable(), [][]any{row})
				_, err := kit.ReadAll(t, b, quarry.MustNew[storedRow](p, "stored"), "stored")
				assert.Error(t, err)
			})
		}
		t.Run("timestamp text that is no timestamp", func(t *testing.T) {
			if b.Engine != kit.SQLite {
				t.Skip("only SQLite's timestamp column holds text that is no timestamp")
			}
			p, db := b.Open(t)
			b.Create(t, db, storedTable())
			dbtest.Exec(t, db, `INSERT INTO "stored" VALUES ('a', 'yesterday', NULL, NULL, NULL, NULL, NULL, NULL, NULL, 'PT1H')`)
			_, err := kit.ReadAll(t, b, quarry.MustNew[storedRow](p, "stored"), "stored")
			assert.Error(t, err)
		})
	})
}

type countedRow struct {
	ID     string         `json:"id"     db:"id"     quarry:"filter,sort"`
	Counts map[string]int `json:"counts" db:"counts"`
}

// A row that fails to scan fails the statement that read it, whose error
// names the table once, then the statement, then the column.
func listNamesAScanFailureOnce(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "counted", Columns: []kit.SQLColumn{kit.Column[string]("id"), kit.Column[map[string]int]("counts")}, Key: []string{"id"}},
			[][]any{{"a", json.RawMessage(`null`)}})
		r := quarry.MustNew[countedRow](p, "counted")
		_, err := r.List(t.Context(), nil, quarry.Scope{})
		require.EqualError(t, err, "quarry: counted: page: column counts: JSON document decodes to nil map[string]int; use json.RawMessage to preserve JSON null")
	})
}
