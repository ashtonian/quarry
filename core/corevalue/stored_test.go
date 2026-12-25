//go:build unit

package corevalue_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/rowtype"
	googleuuid "github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// upper is a codec whose stored value is not its Go value.
type upper string

func (u upper) Value() (driver.Value, error) {
	s := "UP:" + string(u)
	return s, nil
}

// pointerCodec has its Valuer on the pointer, as sort schema generation
// admits.
type pointerCodec struct{ n int64 }

func (p *pointerCodec) Value() (driver.Value, error) { return p.n, nil }

// chained is a Valuer whose value is another Valuer.
type chained struct{ next driver.Valuer }

func (c chained) Value() (driver.Value, error) { return c.next, nil }

// looping is a Valuer whose value is itself.
type looping struct{}

func (l looping) Value() (driver.Value, error) { return l, nil }

type failing struct{}

func (failing) Value() (driver.Value, error) {
	err := errors.New("boom")
	return nil, err
}

func TestStoredValue(t *testing.T) {
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	google := googleuuid.MustParse("0198a3c2-7a1e-7c00-8000-00000000000a")
	std := uuid.MustParse("0198a3c2-7a1e-7c00-8000-00000000000a")
	price := decimal.RequireFromString("1.50")
	text := "a"
	var scanned any = &text
	for name, tc := range map[string]struct {
		in   any
		want any
		null bool
	}{
		"nil":                         {in: nil, null: true},
		"a nil pointer":               {in: (*string)(nil), null: true},
		"a pointer":                   {in: &text, want: "a"},
		"an interface pointer":        {in: &scanned, want: "a"},
		"a nil interface pointer":     {in: new(any), null: true},
		"a Valuer":                    {in: sql.NullString{String: "a", Valid: true}, want: "a"},
		"a NULL Valuer":               {in: sql.NullInt64{}, null: true},
		"a pointer to a Valuer":       {in: &sql.NullInt64{Int64: 7, Valid: true}, want: int64(7)},
		"a named string's Valuer":     {in: upper("a"), want: "UP:a"},
		"a pointer-receiver Valuer":   {in: pointerCodec{n: 3}, want: int64(3)},
		"a Valuer's Valuer":           {in: chained{next: upper("b")}, want: "UP:b"},
		"a time is kept":              {in: at, want: at},
		"a Valuer's time is kept":     {in: sql.NullTime{Time: at, Valid: true}, want: at},
		"a decimal is kept":           {in: price, want: price},
		"a Valuer UUID is kept":       {in: google, want: google},
		"a UUID is kept":              {in: std, want: std},
		"a date is kept":              {in: rowtype.Date("2026-01-02"), want: rowtype.Date("2026-01-02")},
		"a network value is kept":     {in: inetOf(t, "10.0.0.1"), want: inetOf(t, "10.0.0.1")},
		"a plain value is itself":     {in: int32(4), want: int32(4)},
		"a pointer to a kept decimal": {in: &price, want: price},
	} {
		t.Run(name, func(t *testing.T) {
			got, null, err := corevalue.StoredValue(tc.in)
			require.NoError(t, err)
			assert.Equal(t, tc.null, null)
			assert.Equal(t, tc.want, got)
		})
	}

	_, _, err := corevalue.StoredValue(failing{})
	require.ErrorContains(t, err, "reading the value of corevalue_test.failing: boom")
	_, _, err = corevalue.StoredValue(looping{})
	require.ErrorContains(t, err, "more than 8 Valuers in a chain", "a Valuer returning itself cannot loop")
}

func inetOf(t *testing.T, s string) rowtype.Inet {
	t.Helper()
	v, err := rowtype.ParseInet(s)
	require.NoError(t, err)
	return v
}

// A pointer or interface that holds itself is refused by everything that
// follows one, past a bounded depth, instead of following it forever.
func TestDeref_RefusesASelfReference(t *testing.T) {
	self := new(any)
	*self = self
	for name, read := range map[string]func() error{
		"Deref":           func() error { _, err := core.Deref(self); return err },
		"StoredValue":     func() error { _, _, err := corevalue.StoredValue(self); return err },
		"NormalizeScalar": func() error { _, err := corevalue.NormalizeScalar(core.FieldTypeString, 0, self); return err },
		"NormalizeStored": func() error { _, err := corevalue.NormalizeStored(core.FieldTypeFloat, 0, self); return err },
		"DecimalText":     func() error { _, err := core.DecimalText(self); return err },
		"StoredInteger":   func() error { err := corevalue.StoredInteger(self); return err },
		"StorageValue of an int column": func() error {
			_, err := corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeInt}, self)
			return err
		},
		"StorageValue of a string column": func() error {
			_, err := corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeString}, self)
			return err
		},
		"StorageValue of a bool column": func() error {
			_, err := corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeBool}, self)
			return err
		},
		"StorageValue of a document column": func() error {
			_, err := corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeJSON}, self)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorContains(t, read(), "more than 32 pointers and interfaces")
		})
	}
}

// A list that holds itself nests without end. An integer column's check
// reads every element of a list, so it refuses one nested deeper than a
// stored document instead of reading it forever; a list of lists a row can
// hold is still read to its last element.
func TestStoredInteger_RefusesAListThatHoldsItself(t *testing.T) {
	self := make([]any, 1)
	self[0] = self
	ints := core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeInt}

	require.ErrorIs(t, corevalue.StoredInteger(self), corevalue.ErrDocumentBeyondStorage)
	_, err := corevalue.StorageValue(ints, self)
	require.ErrorIs(t, err, corevalue.ErrDocumentBeyondStorage)

	nested := [][]uint64{{1, 2}, {3, math.MaxUint64}}
	require.ErrorIs(t, corevalue.StoredInteger(nested), corevalue.ErrIntegerBeyondStorage)
	require.NoError(t, corevalue.StoredInteger([][]uint64{{1, 2}, {3, math.MaxInt64}}))
}

// A row's value reads as its column's stored value: a driver's spelling of
// it (a DATE's time.Time, a numeric's text, SQLite's 0 and 1 for a
// boolean) as the value, NULL as absent, and a value the column cannot
// hold as an error.
func TestStoredScalar(t *testing.T) {
	for _, tc := range []struct {
		name string
		t    core.FieldType
		kind reflect.Kind
		v    any
		want any
	}{
		{"a DATE's time.Time", core.FieldTypeDate, reflect.Invalid, time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC), "2026-01-02"},
		{"a TIME's time.Time", core.FieldTypeTime, reflect.Invalid, time.Date(0, time.January, 1, 3, 4, 5, 500000000, time.UTC), "03:04:05.5"},
		{"a numeric's text", core.FieldTypeInt, reflect.Int64, "42", int64(42)},
		{"SQLite's true", core.FieldTypeBool, reflect.Invalid, int64(1), true},
		{"SQLite's false", core.FieldTypeBool, reflect.Invalid, int64(0), false},
		{"a Valuer", core.FieldTypeString, reflect.Invalid, sql.NullString{String: "a", Valid: true}, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, present, err := corevalue.StoredScalar(tc.t, tc.kind, tc.v)
			require.NoError(t, err)
			assert.True(t, present)
			assert.Equal(t, tc.want, got)
		})
	}
	_, present, err := corevalue.StoredScalar(core.FieldTypeDate, reflect.Invalid, sql.NullTime{})
	require.NoError(t, err)
	assert.False(t, present, "NULL")
	_, _, err = corevalue.StoredScalar(core.FieldTypeBool, reflect.Invalid, int64(2))
	require.ErrorContains(t, err, "expected a boolean, got a number")
}

// A value is stored in one form, whatever Go value spells it: a timestamp
// as its canonical text, a document, a geo shape and an array as their JSON text, a
// value type as its canonical text, anything else as its driver value.
func TestStorageValue(t *testing.T) {
	instant := time.Date(2026, 1, 2, 3, 4, 5, 500_000_000, time.FixedZone("", 2*60*60))
	const canonical = "2026-01-02T01:04:05.500000000Z"
	timestamps := core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeTimestamp}
	type named string
	for _, tc := range []struct {
		name  string
		t     core.TypeInfo
		value any
		want  driver.Value
	}{
		{"nil", core.TypeInfo{Type: core.FieldTypeString}, nil, nil},
		{"a nil pointer", core.TypeInfo{Type: core.FieldTypeInt}, (*int)(nil), nil},
		{"a NULL wrapper", core.TypeInfo{Type: core.FieldTypeInt}, sql.NullInt64{}, nil},
		{"a wrapper's value", core.TypeInfo{Type: core.FieldTypeInt}, sql.NullInt64{Int64: 3, Valid: true}, int64(3)},
		{"an int32", core.TypeInfo{Type: core.FieldTypeInt}, int32(7), int64(7)},
		{"a uint64 within int64", core.TypeInfo{Type: core.FieldTypeInt}, uint64(7), int64(7)},
		{"a float32", core.TypeInfo{Type: core.FieldTypeFloat}, float32(0.1), float64(float32(0.1))},
		{"a named string", core.TypeInfo{Type: core.FieldTypeString}, named("x"), "x"},
		{"a pointer to a string", core.TypeInfo{Type: core.FieldTypeString}, new("x"), "x"},
		{"a decimal", core.TypeInfo{Type: core.FieldTypeDecimal}, decimal.RequireFromString("1.50"), "1.5"},
		{"a UUID", core.TypeInfo{Type: core.FieldTypeUUID}, googleuuid.MustParse("0190A5B4-7C1E-7D8A-9B2C-3D4E5F6A7B8C"), "0190a5b4-7c1e-7d8a-9b2c-3d4e5f6a7b8c"},
		{"a timestamp in an offset", core.TypeInfo{Type: core.FieldTypeTimestamp}, instant, canonical},
		{"a timestamp's RFC 3339 text", core.TypeInfo{Type: core.FieldTypeTimestamp}, "2026-01-02T03:04:05.5+02:00", canonical},
		{"a valid NullTime", core.TypeInfo{Type: core.FieldTypeTimestamp}, sql.NullTime{Time: instant, Valid: true}, canonical},
		{"a date", core.TypeInfo{Type: core.FieldTypeDate}, rowtype.Date("2026-01-02"), "2026-01-02"},
		{"an interval", core.TypeInfo{Type: core.FieldTypeInterval}, rowtype.Interval{Microseconds: 5_400_000_000}, "PT1H30M"},
		{"a map", core.TypeInfo{Type: core.FieldTypeJSON}, map[string]any{"b": 1, "a": "<"}, `{"a":"\u003c","b":1}`},
		{"a nil map", core.TypeInfo{Type: core.FieldTypeJSON}, map[string]any(nil), `null`},
		{"raw JSON, compacted", core.TypeInfo{Type: core.FieldTypeJSON}, json.RawMessage(`{"a": 1}`), `{"a":1}`},
		{"a struct", core.TypeInfo{Type: core.FieldTypeObject}, struct{ W int }{W: 2}, `{"W":2}`},
		{"a geo point", core.TypeInfo{Type: core.FieldTypeGeo}, map[string]float64{"lon": 2, "lat": 1}, `{"lat":1,"lon":2}`},
		{"a geo point's raw JSON, compacted", core.TypeInfo{Type: core.FieldTypeGeo}, json.RawMessage(`{"lat": 1, "lon": 2}`), `{"lat":1,"lon":2}`},
		{"a declared json Valuer, as its JSON", core.TypeInfo{Type: core.FieldTypeJSON, SQLType: core.SQLJSON}, upper("a"), `"a"`},
		{"an array", core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString}, []string{"a", "b"}, `["a","b"]`},
		{"an empty array", core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString}, []string{}, `[]`},
		{"a nil array", core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString}, []string(nil), nil},
		{"timestamps, each in UTC", timestamps, []time.Time{instant, instant.UTC()}, `["` + canonical + `","` + canonical + `"]`},
		{"timestamps holding NULL", timestamps, []*time.Time{&instant, nil}, `["` + canonical + `",null]`},
		{"a pointer to timestamps", timestamps, &[]time.Time{instant}, `["` + canonical + `"]`},
		{"bytes", core.TypeInfo{Type: core.FieldTypeBytes}, []byte{0, 0xff}, []byte{0, 0xff}},
		{"no bytes", core.TypeInfo{Type: core.FieldTypeBytes}, []byte{}, []byte{}},
		{"a nil slice of bytes", core.TypeInfo{Type: core.FieldTypeBytes}, []byte(nil), nil},
		{"a named slice of bytes, by its pointer", core.TypeInfo{Type: core.FieldTypeBytes}, &sql.RawBytes{1}, []byte{1}},
		{"a wrapper's bytes", core.TypeInfo{Type: core.FieldTypeBytes}, sql.Null[[]byte]{V: []byte{1}, Valid: true}, []byte{1}},
		{"bytes' base64 text", core.TypeInfo{Type: core.FieldTypeBytes}, "AP8=", []byte{0, 0xff}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := corevalue.StorageValue(tc.t, tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	_, err := corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeInt}, uint64(1<<63))
	require.Error(t, err, "an unsigned integer above int64 has no driver value")
	_, err = corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeTimestamp}, instant.String())
	require.Error(t, err, "the driver's own text is no RFC 3339 timestamp")
	_, err = corevalue.StorageValue(timestamps, []string{"yesterday"})
	require.ErrorContains(t, err, "timestamp element 0")
	_, err = corevalue.StorageValue(core.TypeInfo{Type: core.FieldTypeBytes}, "AP8")
	require.ErrorContains(t, err, "expected base64 text")
}

// SQLite's JSON functions read no document nested past 1,000 levels,
// arrays and objects alike, so no row stores one; brackets inside a string
// nest nothing.
func TestStorageValue_BoundsDocumentDepth(t *testing.T) {
	nested := func(depth int, open, closing string) string {
		text := strings.Repeat(open, depth) + "1" + strings.Repeat(closing, depth)
		return text
	}
	for _, tt := range []struct {
		name string
		t    core.TypeInfo
		text string
		ok   bool
	}{
		{"arrays at the bound", core.TypeInfo{Type: core.FieldTypeJSON}, nested(1000, "[", "]"), true},
		{"objects at the bound", core.TypeInfo{Type: core.FieldTypeObject}, nested(1000, `{"k":`, "}"), true},
		{"arrays past it", core.TypeInfo{Type: core.FieldTypeJSON}, nested(1001, "[", "]"), false},
		{"objects past it", core.TypeInfo{Type: core.FieldTypeObject}, nested(1001, `{"k":`, "}"), false},
		{"an array column past it", core.TypeInfo{Type: core.FieldTypeArray}, nested(1001, "[", "]"), false},
		{"brackets in a string", core.TypeInfo{Type: core.FieldTypeJSON}, `["` + strings.Repeat(`[{\"`, 2000) + `"]`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stored, err := corevalue.StorageValue(tt.t, json.RawMessage(tt.text))
			if tt.ok {
				require.NoError(t, err)
				assert.Equal(t, tt.text, stored)
				return
			}
			require.ErrorIs(t, err, corevalue.ErrDocumentBeyondStorage)
			assert.Nil(t, stored)
		})
	}
}
