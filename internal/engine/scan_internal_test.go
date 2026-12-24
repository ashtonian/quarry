//go:build unit

package engine_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/jsonkeys"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
	"github.com/ashtonian/quarry/rowtype"
)

type decodedJSON struct {
	Value string
	Calls int
}

var errJSONDecode = errors.New("custom JSON decoder rejected value")

func (v *decodedJSON) UnmarshalJSON(raw []byte) error {
	v.Calls++
	err := json.Unmarshal(raw, &v.Value)
	if err != nil {
		return err
	}
	if v.Value == "reject" {
		return errJSONDecode
	}
	return nil
}

// decodeHeld decodes src, a driver's value of a document column, into
// target's zero value as a row scan does: held through the driver's scan,
// then decoded.
func decodeHeld(t *testing.T, target any, src any) error {
	t.Helper()
	field := reflect.ValueOf(target).Elem()
	keys, err := jsonkeys.ValidatorFor(field.Type())
	require.NoError(t, err)
	held := engine.NewHeldDocument("doc", keys)
	engine.PointHeld(&held, field)
	err = held.Scan(src)
	if err != nil {
		return err
	}
	err = engine.DecodeHeld(&held)
	return err
}

func TestHeldDocument_DecodesOnlyPresentCanonicalDocuments(t *testing.T) {
	var value map[int]string
	require.NoError(t, decodeHeld(t, &value, `{"1":"one"}`))
	assert.Equal(t, map[int]string{1: "one"}, value)
	for _, input := range []string{`{"01":"lossy"}`, `{"1":"one","01":"collision"}`, `{"1":"one","1":"duplicate"}`, `{"2":`, `null`} {
		var value map[int]string
		require.Error(t, decodeHeld(t, &value, input), input)
	}
	var null map[int]string
	require.NoError(t, decodeHeld(t, &null, nil))
	assert.Nil(t, null)
	assert.ErrorContains(t, decodeHeld(t, &null, 7), "JSON scan source must be string or []byte, got int")
}

func TestHeldDocument_CustomDecoderAndPresence(t *testing.T) {
	var value decodedJSON
	require.NoError(t, decodeHeld(t, &value, []byte(`"accepted"`)))
	assert.Equal(t, decodedJSON{Value: "accepted", Calls: 1}, value)
	var rejected decodedJSON
	require.ErrorIs(t, decodeHeld(t, &rejected, `"reject"`), errJSONDecode)

	var raw json.RawMessage
	require.NoError(t, decodeHeld(t, &raw, `null`))
	assert.Equal(t, json.RawMessage(`null`), raw)
	var dynamic any
	require.Error(t, decodeHeld(t, &dynamic, `null`))
	var pointer *string
	require.Error(t, decodeHeld(t, &pointer, `null`))
	require.NoError(t, decodeHeld(t, &pointer, nil))
	assert.Nil(t, pointer)
}

// pgx hands a json or jsonb column's bytes, its own memory, to ScanBytes;
// the document decoded from them shares none of it.
func TestHeldDocument_ScanBytesCopiesTheDriversMemory(t *testing.T) {
	var raw json.RawMessage
	field := reflect.ValueOf(&raw).Elem()
	held := engine.NewHeldDocument("doc", jsonkeys.Validator{})
	engine.PointHeld(&held, field)
	driver := []byte(`{"a":1}`)
	require.NoError(t, held.ScanBytes(driver))
	copy(driver, `{"b":2}`)
	require.NoError(t, engine.DecodeHeld(&held))
	assert.JSONEq(t, `{"a":1}`, string(raw))

	engine.PointHeld(&held, field)
	require.NoError(t, held.ScanBytes(nil))
	require.NoError(t, engine.DecodeHeld(&held))
}

// A result's rows reuse one scan's destinations and document buffers, and
// the driver reuses its own buffer, yet no row's document shares memory
// with either: every row reads as its text was after the rows after it are
// scanned and the driver's buffer is overwritten, however the driver hands
// the text over. A row whose document fails fails the result.
func TestScanRowsOver_RowsShareNoDocumentMemory(t *testing.T) {
	r := quarry.MustNew[quarrytest.DocRow](compiling(t, filtersql.SQLite()), "scanned_docs")
	require.Equal(t, []string{"id", "raw", "tags", "at"}, quarryplan.ColumnNames(r.Table()))
	at := time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC)
	text := corevalue.FormatTimestamp(at)
	// Longest first: a later row's shorter text would show through an
	// earlier row aliasing a buffer.
	result := [][]any{
		{"a", `{"n":1,"note":"the longest document of the result"}`, `["x","y","w"]`, text},
		{"b", `{"n":22}`, `["z"]`, text},
		{"c", nil, nil, text},
		{"d", `{"n":3}`, `[]`, text},
	}
	for _, mode := range []quarrytest.HandOver{quarrytest.AsString, quarrytest.AsReusedBytes, quarrytest.AsScanBytes} {
		t.Run(mode.String(), func(t *testing.T) {
			driver := quarrytest.NewFakeDriver(mode)
			scanned, err := engine.ScanRowsOver(engine.Of(r.Table()).Core, &docRows{driver: driver, rows: result}, nil, 0)
			require.NoError(t, err)
			driver.Clobber()
			items := engine.TypedRows[quarrytest.DocRow](scanned)
			require.Len(t, items, 4)
			assert.JSONEq(t, `{"n":1,"note":"the longest document of the result"}`, string(items[0].Raw))
			assert.Equal(t, []string{"x", "y", "w"}, items[0].Tags)
			assert.JSONEq(t, `{"n":22}`, string(items[1].Raw))
			assert.Equal(t, []string{"z"}, items[1].Tags)
			assert.Nil(t, items[2].Raw)
			assert.Nil(t, items[2].Tags)
			assert.JSONEq(t, `{"n":3}`, string(items[3].Raw))
			assert.Equal(t, []string{}, items[3].Tags)
			for _, item := range items {
				assert.Equal(t, at, item.At)
			}
		})
	}

	failing := [][]any{{"a", `{"n":1}`, `["x"]`, text}, {"b", `{"n":`, `[]`, text}}
	scanned, err := engine.ScanRowsOver(engine.Of(r.Table()).Core, &docRows{driver: quarrytest.NewFakeDriver(quarrytest.AsString), rows: failing}, nil, 0)
	require.ErrorContains(t, err, "column raw")
	assert.Nil(t, engine.TypedRows[quarrytest.DocRow](scanned))
}

// A row scan allocates only what decoding the row's document allocates,
// and none of its destinations or holders, and a result allocated for its
// rows never grows: a result of ten times the rows, each allocated for its
// rows, allocates that decode's allocations a row more and nothing else.
// The decode's own count is measured (exactjson).
func TestScanRowsOver_AllocatesOnlyTheRowsValues(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's instrumentation allocates")
	}
	r := quarry.MustNew[quarrytest.RawDocRow](compiling(t, filtersql.SQLite()), "raw_docs")
	decode := quarrytest.RawDocDecodeAllocs(t)
	var scanErr error
	allocs := func(n int) float64 {
		result := make([][]any, n)
		for i := range result {
			result[i] = quarrytest.RawDocText()
		}
		allocs := testing.AllocsPerRun(20, func() {
			_, err := engine.ScanRowsOver(engine.Of(r.Table()).Core, &docRows{driver: quarrytest.NewFakeDriver(quarrytest.AsString), rows: result}, nil, n)
			if err != nil {
				scanErr = err
			}
		})
		return allocs
	}
	few, many := allocs(10), allocs(100)
	require.NoError(t, scanErr)
	perRow := (many - few) / 90
	assert.LessOrEqual(t, perRow, decode, "allocations a row: %.0f for 10 rows, %.0f for 100, %.0f a decode", few, many, decode)
}

// A timestamp column holds the instant the driver's time.Time or the stored
// text names, in whatever location, and NULL only in a pointer.
func TestTimestampColumn_HoldsTheInstant(t *testing.T) {
	at := time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC)
	elsewhere := at.In(time.FixedZone("CST", -6*60*60))
	var value time.Time
	column := engine.NewTimestampColumn(reflect.ValueOf(&value).Elem())
	for _, src := range []any{elsewhere, elsewhere.Format(time.RFC3339Nano), []byte(corevalue.FormatTimestamp(at))} {
		require.NoError(t, column.Scan(src))
		assert.True(t, at.Equal(value), "%v: scanned %v", src, value)
	}
	require.ErrorContains(t, column.Scan(nil), "NULL into time.Time")

	var pointer *time.Time
	column = engine.NewTimestampColumn(reflect.ValueOf(&pointer).Elem())
	require.NoError(t, column.Scan(elsewhere))
	require.NotNil(t, pointer)
	assert.True(t, at.Equal(*pointer), "scanned %v", pointer)
	require.NoError(t, column.Scan(nil))
	assert.Nil(t, pointer)
}

// textStoring is a dialect whose database holds the values of the types
// it names as text a row scan decodes, and every other value as the
// driver's own.
type textStoring struct {
	filtersql.Dialect
	texts map[core.FieldType]bool
}

// storingText is SQLite's dialect but that it holds the values of types as
// text.
func storingText(types ...core.FieldType) textStoring {
	texts := make(map[core.FieldType]bool, len(types))
	for _, t := range types {
		texts[t] = true
	}
	d := textStoring{Dialect: filtersql.SQLite(), texts: texts}
	return d
}

func (textStoring) Name() string { return "texty" }

func (s textStoring) StoresAsText(t core.FieldType) bool {
	storesAsText := s.texts[t]
	return storesAsText
}

// TestRowDecodeOf_DecodesOnlyTheTextItReads: a scan decodes the text a
// provider stores a timestamp, a document or an array as, leaves every
// other value to the driver where the provider stores it as its own, and
// refuses a provider that stores one of another type as text, which no
// decoder reads.
func TestRowDecodeOf_DecodesOnlyTheTextItReads(t *testing.T) {
	all := storingText(core.FieldTypeTimestamp, core.FieldTypeObject, core.FieldTypeJSON, core.FieldTypeArray, core.FieldTypeInt, core.FieldTypeString)
	for _, tc := range []struct {
		name    string
		t       reflect.Type
		json    bool
		array   bool
		d       textStoring
		want    engine.RowDecode
		refused bool
	}{
		{name: "a declared JSON column", t: reflect.TypeFor[string](), json: true, d: storingText(), want: engine.DecodeJSON},
		{name: "a timestamp stored as text", t: reflect.TypeFor[time.Time](), d: all, want: engine.DecodeTimestamp},
		{name: "a document stored as text", t: reflect.TypeFor[map[string]int](), d: all, want: engine.DecodeJSON},
		{name: "raw JSON stored as text", t: reflect.TypeFor[json.RawMessage](), d: all, want: engine.DecodeJSON},
		{name: "an array stored as text", t: reflect.TypeFor[[]string](), d: all, want: engine.DecodeJSON},
		{name: "a scanner the driver fills", t: reflect.TypeFor[rowtype.Interval](), d: all, want: engine.DecodeDriver},
		{name: "a list that scans itself", t: reflect.TypeFor[scannedWords](), d: storingText(), want: engine.DecodeDriver},
		{name: "a list that scans itself, stored as text", t: reflect.TypeFor[scannedWords](), d: all, want: engine.DecodeDriver},
		{name: "a native array of a list that scans itself", t: reflect.TypeFor[scannedWords](), array: true, d: storingText(), want: engine.DecodeElements},
		{name: "a native array stored as text of a list that scans itself", t: reflect.TypeFor[*scannedWords](), array: true, d: all, want: engine.DecodeJSON},
		{name: "a native array of a plain list", t: reflect.TypeFor[[]string](), array: true, d: storingText(), want: engine.DecodeDriver},
		{name: "a timestamp stored as itself", t: reflect.TypeFor[time.Time](), d: storingText(), want: engine.DecodeDriver},
		{name: "a nullable timestamp stored as itself", t: reflect.TypeFor[*time.Time](), d: storingText(), want: engine.DecodeDriver},
		{name: "a named slice of bytes", t: reflect.TypeFor[sql.RawBytes](), d: storingText(), want: engine.DecodeBytes},
		{name: "raw JSON the driver fills", t: reflect.TypeFor[json.RawMessage](), d: storingText(), want: engine.DecodeDriver},
		{name: "a timestamp wrapper the driver fills", t: reflect.TypeFor[sql.NullTime](), d: storingText(), want: engine.DecodeDriver},
		{name: "a document stored as itself", t: reflect.TypeFor[map[string]int](), d: storingText(), want: engine.DecodeDriver},
		{name: "an integer stored as text", t: reflect.TypeFor[int](), d: all, refused: true},
		{name: "a string stored as text", t: reflect.TypeFor[string](), d: all, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := engine.RowDecodeOf(tc.t, tc.json, tc.array, tc.d)
			if tc.refused {
				require.ErrorContains(t, err, "provider texty stores")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// bytesRead and textRead are documents with a method pgx hands a column's text
// to.
type (
	bytesRead struct{ N int }
	textRead  struct{ N int }
)

func (*bytesRead) ScanBytes([]byte) error { return nil }

func (*textRead) ScanText(any) error { return nil }

// A scan decodes, from a column the result reports one of text, only the
// documents no driver reads text into.
func TestTextDocuments_AreWhatNoDriverReadsFromText(t *testing.T) {
	type documentsRow struct {
		ID       string           `json:"id"       db:"id"`
		Map      map[string]int   `json:"map"      db:"map"`
		List     []decodedJSON    `json:"list"     db:"list"`
		Struct   decodedJSON      `json:"struct"   db:"struct"`
		Pointer  *decodedJSON     `json:"pointer"  db:"pointer"`
		Any      any              `json:"any"      db:"any"`
		Raw      json.RawMessage  `json:"raw"      db:"raw"`
		Scanner  rowtype.Interval `json:"scanner"  db:"scanner"`
		Bytes    bytesRead        `json:"bytes"    db:"bytes"`
		Text     *textRead        `json:"text"     db:"text"`
		Array    []string         `json:"array"    db:"array"`
		Declared map[string]int   `json:"declared" db:"declared"`
		Unread   map[string]int   `json:"unread"   db:"unread"`
	}
	r, err := quarry.New[documentsRow](compiling(t, filtersql.Postgres(filtersql.PostgresConfig{})), "documents",
		quarry.ColumnType("declared", core.SQLJSON), quarry.ReadColumns("id", "map", "list", "struct", "pointer", "any", "raw", "scanner", "bytes", "text", "array", "declared"))
	require.NoError(t, err)
	assert.Equal(t, []string{"map", "list", "struct", "pointer"}, engine.TextDocuments(engine.Of(r.Table()).Core))
}

// scannedWords is a list that scans itself.
type scannedWords []string

func (*scannedWords) Scan(any) error {
	err := errors.New("the driver scans the elements")
	return err
}

// docRows are a result a fake driver scans, of rows of text.
type docRows struct {
	driver *quarrytest.FakeDriver
	rows   [][]any
	next   int
}

func (r *docRows) Next() bool {
	r.next++
	ok := r.next <= len(r.rows)
	return ok
}

func (r *docRows) Scan(dest ...any) error {
	err := r.driver.Scan(r.rows[r.next-1], dest)
	return err
}

func (*docRows) Err() error { return nil }

func (*docRows) Documents([]string) []string { return nil }
