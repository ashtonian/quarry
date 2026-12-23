//go:build unit || concurrency

package quarrytest

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/exactjson"
)

// DocRow holds the columns a scan decodes itself rather than the driver: a
// document, a list SQLite stores as a document and a timestamp SQLite
// stores as text.
type DocRow struct {
	ID   string          `json:"id"   db:"id"`
	Raw  json.RawMessage `json:"raw"  db:"raw"`
	Tags []string        `json:"tags" db:"tags"`
	At   time.Time       `json:"at"   db:"at"`
}

// RawDocRow holds one document and a timestamp, whose scan allocates only
// what decoding the document allocates.
type RawDocRow struct {
	ID  string          `json:"id"  db:"id"`
	Raw json.RawMessage `json:"raw" db:"raw"`
	At  time.Time       `json:"at"  db:"at"`
}

// RawDocText is a RawDocRow's columns as SQLite's text.
func RawDocText() []any {
	at := corevalue.FormatTimestamp(time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC))
	row := []any{"id", `{"n":1}`, at}
	return row
}

// RawDocDecodeAllocs is the allocations decoding RawDocText's document into
// a zero field takes (exactjson): what a row's scan may allocate.
func RawDocDecodeAllocs(t *testing.T) float64 {
	t.Helper()
	doc := []byte(RawDocText()[1].(string))
	decoder := exactjson.For(reflect.TypeFor[json.RawMessage]())
	var decoded json.RawMessage
	var decodeErr error
	decode := testing.AllocsPerRun(20, func() {
		decoded = nil
		decodeErr = decoder.UnmarshalPresent(doc, &decoded)
	})
	require.NoError(t, decodeErr)
	return decode
}

// HandOver is how a FakeDriver hands a column's text to the scan.
type HandOver int

const (
	// AsString hands it over as a string, as modernc.org/sqlite does TEXT.
	AsString HandOver = iota
	// AsReusedBytes hands it to Scan as bytes in one buffer every column
	// overwrites, which database/sql allows a driver's []byte.
	AsReusedBytes
	// AsScanBytes hands a document to ScanBytes in that buffer, as pgx does
	// its read buffer.
	AsScanBytes
)

func (h HandOver) String() string {
	s := [...]string{"string", "reused bytes", "ScanBytes"}[h]
	return s
}

// bytesScanner is pgx's pgtype.BytesScanner, which pgx plans ahead of
// sql.Scanner for a json or jsonb column.
type bytesScanner interface{ ScanBytes(v []byte) error }

// FakeDriver scans rows of text into a scan's destinations: a holder's
// column handed over as its mode says, through one buffer every column of
// every row reuses; a field's column as the string it is.
type FakeDriver struct {
	mode HandOver
	buf  []byte
}

// NewFakeDriver is a driver that hands columns over as mode says.
func NewFakeDriver(mode HandOver) *FakeDriver {
	driver := &FakeDriver{mode: mode, buf: make([]byte, 0, 256)}
	return driver
}

// Scan scans row's columns into dest, one destination per column.
func (d *FakeDriver) Scan(row []any, dest []any) error {
	for i, src := range row {
		err := d.column(src, dest[i])
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *FakeDriver) column(src any, dest any) error {
	field, isField := dest.(*string)
	if isField {
		*field = src.(string)
		return nil
	}
	holder, takesBytes := dest.(bytesScanner)
	if takesBytes && d.mode == AsScanBytes {
		err := holder.ScanBytes(d.reuse(src))
		return err
	}
	scanner := dest.(sql.Scanner)
	if d.mode == AsString || src == nil {
		err := scanner.Scan(src)
		return err
	}
	err := scanner.Scan(d.reuse(src))
	return err
}

// reuse copies src's text over the buffer's previous text; nil stays nil.
func (d *FakeDriver) reuse(src any) []byte {
	if src == nil {
		return nil
	}
	d.buf = append(d.buf[:0], src.(string)...)
	return d.buf
}

// Clobber overwrites the whole buffer, as a driver's next read would.
func (d *FakeDriver) Clobber() {
	d.buf = d.buf[:cap(d.buf)]
	for i := range d.buf {
		d.buf[i] = 'x'
	}
}
