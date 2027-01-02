package pgxconn

import (
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// rows are a statement's rows, which report the columns the database types
// json or jsonb, and those of inText pgx reads as text (readsText), once the
// first row is read.
//
// A scan reads a column through a reader where the server sent it in binary
// and the field is of a type readerOf has one for. pgx knows such a field only
// as an sql.Scanner, for which it would write the value as text for the
// field's Scan to parse.
type rows struct {
	pgx.Rows
	// planned is set once the first scan has chosen the columns in read.
	planned bool
	read    []readColumn
	// dest are the destinations pgx scans a row into where read holds any: the
	// caller's, with the readers in place of those they fill.
	dest []any
}

// readColumn is a column scanned through a reader.
type readColumn struct {
	index int
	// dest is the type of the destination the reader was chosen for.
	dest   reflect.Type
	reader reader
	// wire is the reader where it decodes the wire's value itself.
	wire wireReader
}

func (r *rows) Scan(dest ...any) error {
	if !r.planned || !r.fills(dest) {
		r.plan(dest)
	}
	if len(r.read) == 0 {
		err := r.Rows.Scan(dest...)
		return err
	}
	copy(r.dest, dest)
	for _, c := range r.read {
		c.reader.point(dest[c.index])
		r.dest[c.index] = c.reader
		if c.wire != nil {
			r.dest[c.index] = nil // pgx skips it
		}
	}
	err := r.Rows.Scan(r.dest...)
	if err != nil {
		return err
	}
	err = r.readWire()
	return err
}

// readWire reads the row's columns whose readers decode the wire's values
// themselves, an error naming the column as pgx's names one it scans.
func (r *rows) readWire() error {
	for _, c := range r.read {
		if c.wire == nil {
			continue
		}
		err := c.wire.readWire(r.RawValues()[c.index])
		if err != nil {
			err = pgx.ScanArgError{ColumnIndex: c.index, FieldName: r.FieldDescriptions()[c.index].Name, Err: err}
			return err
		}
	}
	return nil
}

// fills reports whether the readers chosen fill dest, which a caller may
// change the types of between rows.
func (r *rows) fills(dest []any) bool {
	if len(r.read) > 0 && len(r.dest) != len(dest) {
		return false
	}
	for _, c := range r.read {
		t := reflect.TypeOf(dest[c.index])
		if t != c.dest {
			return false
		}
	}
	return true
}

// plan chooses the columns a scan into dest reads through readers: those sent
// in binary whose codec, which the application may have registered its own of,
// decodes into the reader. Every other column is pgx's to scan as it is.
func (r *rows) plan(dest []any) {
	r.planned = true
	r.read = nil
	fields := r.FieldDescriptions()
	if len(fields) != len(dest) {
		return // pgx refuses the scan
	}
	types := r.Conn().TypeMap()
	for i, f := range fields {
		if f.Format != pgtype.BinaryFormatCode {
			continue
		}
		t := reflect.TypeOf(dest[i])
		held := readerOf(t)
		if held == nil {
			continue
		}
		registered, known := types.TypeForOID(f.DataTypeOID)
		if !known {
			continue
		}
		wire, decodes := held.(wireReader)
		if decodes {
			_, decodes = registered.Codec.(pgtype.NumericCodec)
		} else {
			decodes = registered.Codec.PlanScan(types, f.DataTypeOID, f.Format, held) != nil
		}
		if decodes {
			r.read = append(r.read, readColumn{index: i, dest: t, reader: held, wire: wire})
		}
	}
	if len(r.read) > 0 {
		r.dest = make([]any, len(dest))
	}
}

func (r *rows) Documents(inText []string) []string {
	var names []string
	for _, f := range r.FieldDescriptions() {
		document := f.DataTypeOID == pgtype.JSONOID || f.DataTypeOID == pgtype.JSONBOID
		if document || slices.Contains(inText, f.Name) && r.readsText(f.DataTypeOID) {
			names = append(names, f.Name)
		}
	}
	return names
}

// readsText reports whether pgx reads a value of type oid as its text: a type
// of text, or one the connection does not know, as citext is, and as every
// domain is on CockroachDB, which reports the domain where PostgreSQL reports
// its base type.
func (r *rows) readsText(oid uint32) bool {
	registered, known := r.Conn().TypeMap().TypeForOID(oid)
	if !known {
		return true
	}
	_, text := registered.Codec.(pgtype.TextCodec)
	return text
}
