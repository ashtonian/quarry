package pgxconn

import (
	"database/sql"
	"fmt"
	"net/netip"
	"reflect"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/rowtype"
)

// reader takes a column's values in place of the field point names, and puts
// each in it. It is a destination pgx decodes the wire's value into, through
// the scanner interface of pgx's codec for the column's type, or a wireReader.
type reader interface{ point(dest any) }

// wireReader is a reader that decodes the wire's value itself.
type wireReader interface {
	reader
	// readWire reads src, a value in binary that is valid until the next row;
	// nil is NULL.
	readWire(src []byte) error
}

// readerOf is a reader for a destination of type dest, a pointer to a field:
// one of a type below, of a pointer to it, or of a nullable wrapper of it
// (core.NullWrapperOf). Nil for any other.
func readerOf(dest reflect.Type) reader {
	known, ok := slots.Load(dest)
	if !ok {
		known = slotOf(dest)
		slots.Store(dest, known)
	}
	s, _ := known.(slot) // the only type stored
	if s.read == nil {
		return nil
	}
	held := s.read(s)
	return held
}

// slots holds slotOf's answer per destination type: reflect.Type -> slot.
var slots sync.Map //nolint:gochecknoglobals // process-wide cache of immutable per-type data, bounded by the program's types

// slot is where a reader puts a column's value.
type slot struct {
	// read makes the reader of the value's type; nil where there is none.
	read func(slot) reader
	// pointer and wrapped say what the field is: a pointer to the value, which
	// NULL leaves nil, or wrapper, its nullable wrapper. Otherwise it is the
	// value.
	pointer, wrapped bool
	wrapper          core.NullWrapper
	field            reflect.Value
}

func slotOf(dest reflect.Type) slot {
	var s slot
	if dest == nil {
		return s
	}
	target := dest.Kind()
	if target != reflect.Pointer {
		return s
	}
	t := dest.Elem()
	kind := t.Kind()
	s.wrapper, s.wrapped = core.NullWrapperOf(t)
	switch {
	case s.wrapped:
		t = s.wrapper.ValueType()
	case kind == reflect.Pointer:
		s.pointer = true
		t = t.Elem()
	}
	s.read = valueReaders[t]
	switch {
	case s.read != nil:
	case core.IsUUIDType(t) && scansUUIDInOrder(t):
		s.read = newReader[uuidReader]
	case core.IsDecimalType(t) && scansDecimalForm(t):
		s.read = newReader[decimalReader]
	}
	return s
}

func (s *slot) point(dest any) { s.field = reflect.ValueOf(dest).Elem() }

// value is a pointer to the field's value, which the field then holds.
func (s *slot) value() reflect.Value {
	held := s.field
	switch {
	case s.pointer:
		held.Set(reflect.New(held.Type().Elem()))
		held = held.Elem()
	case s.wrapped:
		held = s.wrapper.Set(held)
	}
	address := held.Addr()
	return address
}

// null puts NULL in the field: what its type's own Scan makes of it, an error
// for most, but for a pointer.
func (s *slot) null() error {
	if s.pointer {
		s.field.SetZero()
		return nil
	}
	scanner, ok := reflect.TypeAssert[sql.Scanner](s.field.Addr())
	if !ok {
		err := fmt.Errorf("NULL into %s", s.field.Type())
		return err
	}
	err := scanner.Scan(nil)
	return err
}

// valueReaders make the readers of quarry's own value types.
var valueReaders = map[reflect.Type]func(slot) reader{ //nolint:gochecknoglobals // read-only
	reflect.TypeFor[rowtype.Date]():      newReader[dateReader],
	reflect.TypeFor[rowtype.LocalTime](): newReader[timeReader],
	reflect.TypeFor[rowtype.Interval]():  newReader[intervalReader],
	reflect.TypeFor[rowtype.Inet]():      newReader[inetReader],
	reflect.TypeFor[rowtype.CIDR]():      newReader[cidrReader],
	reflect.TypeFor[rowtype.MACAddr]():   newReader[macReader],
}

// newReader makes an R, which embeds a slot, that reads into s.
func newReader[R any, P interface {
	*R
	reader
	fill(slot)
}](s slot) reader {
	made := P(new(R))
	made.fill(s)
	return made
}

func (s *slot) fill(of slot) { *s = of }

// put sets s's field to value, of the field's own value type.
func put[T any](s *slot, value T) {
	held, _ := reflect.TypeAssert[*T](s.value()) // valueReaders keys the reader by T
	*held = value
}

// dateReader reads a date.
type dateReader struct{ slot }

func (r *dateReader) ScanDate(v pgtype.Date) error {
	if !v.Valid {
		err := r.null()
		return err
	}
	if v.InfinityModifier != pgtype.Finite {
		_, err := rowtype.ParseDate(v.InfinityModifier.String())
		return err
	}
	date, err := rowtype.DateOf(v.Time)
	if err != nil {
		return err
	}
	put(&r.slot, date)
	return nil
}

// timeReader reads a time of day.
type timeReader struct{ slot }

// microsPerDay is the end of the day, which a time column holds as 24:00:00
// and rowtype.LocalTime refuses.
const microsPerDay = int64(24 * time.Hour / time.Microsecond)

func (r *timeReader) ScanTime(v pgtype.Time) error {
	if !v.Valid {
		err := r.null()
		return err
	}
	if v.Microseconds >= microsPerDay {
		_, err := rowtype.ParseLocalTime("24:00:00")
		return err
	}
	clock, err := rowtype.LocalTimeOf(time.UnixMicro(v.Microseconds).UTC())
	if err != nil {
		return err
	}
	put(&r.slot, clock)
	return nil
}

// intervalReader reads an interval.
type intervalReader struct{ slot }

func (r *intervalReader) ScanInterval(v pgtype.Interval) error {
	if !v.Valid {
		err := r.null()
		return err
	}
	interval := rowtype.Interval{Months: v.Months, Days: v.Days, Microseconds: v.Microseconds}
	err := interval.Check()
	if err != nil {
		return err
	}
	put(&r.slot, interval)
	return nil
}

// inetReader reads an address.
type inetReader struct{ slot }

// ScanNetipPrefix takes the invalid prefix as NULL, which is how pgx hands it
// over.
func (r *inetReader) ScanNetipPrefix(v netip.Prefix) error {
	if !v.IsValid() {
		err := r.null()
		return err
	}
	inet, err := rowtype.InetFromPrefix(v)
	if err != nil {
		return err
	}
	put(&r.slot, inet)
	return nil
}

// cidrReader reads a network.
type cidrReader struct{ slot }

// ScanNetipPrefix is inetReader's.
func (r *cidrReader) ScanNetipPrefix(v netip.Prefix) error {
	if !v.IsValid() {
		err := r.null()
		return err
	}
	cidr, err := rowtype.CIDRFromPrefix(v)
	if err != nil {
		return err
	}
	put(&r.slot, cidr)
	return nil
}

// macReader reads a hardware address, whose text is what the field holds.
type macReader struct{ slot }

func (r *macReader) ScanText(v pgtype.Text) error {
	if !v.Valid {
		err := r.null()
		return err
	}
	put(&r.slot, rowtype.MACAddr(v.String))
	return nil
}

// uuidReader reads a UUID into a 16-byte array of any name
// (core.IsUUIDType).
type uuidReader struct{ slot }

var uuidBytes = reflect.TypeFor[*[16]byte]() //nolint:gochecknoglobals // read-only

func (r *uuidReader) ScanUUID(v pgtype.UUID) error {
	if !v.Valid {
		err := r.null()
		return err
	}
	held, _ := reflect.TypeAssert[*[16]byte](r.value().Convert(uuidBytes)) // the conversion's own type
	*held = v.Bytes
	return nil
}

// scansUUIDInOrder reports whether t, a UUID type, scans a UUID's text into
// its bytes in their order, so that the bytes may be set without the text. A
// type may hold them in another: SQL Server's driver swaps the first three
// groups.
func scansUUIDInOrder(t reflect.Type) bool {
	held := reflect.New(t)
	scanner, ok := reflect.TypeAssert[sql.Scanner](held)
	if !ok {
		return false
	}
	err := scanner.Scan("00010203-0405-0607-0809-0a0b0c0d0e0f")
	if err != nil {
		return false
	}
	scanned, _ := reflect.TypeAssert[*[16]byte](held.Convert(uuidBytes)) // the conversion's own type
	for i, b := range scanned {
		if int(b) != i {
			return false
		}
	}
	return true
}
