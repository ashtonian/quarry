package corevalue

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
)

// ErrIntegerBeyondStorage is an integer above math.MaxInt64: a value an
// unsigned Go type holds and no provider stores. Every provider holds an
// integer column's values, and an integer array's elements, as 64-bit
// signed integers: PostgreSQL's bigint at most, SQLite's INTEGER, and the
// rows a provider holds itself (StorageValue). A filter operand, a cursor
// bound, a key or a written value beyond them is refused before any
// statement runs.
var ErrIntegerBeyondStorage = errors.New("integer beyond the 64-bit signed range every provider stores")

// ErrDocumentBeyondStorage is a document, an array or a geo shape whose
// JSON text nests more than 1,000 arrays and objects deep: SQLite's JSON
// functions read none deeper, so the form every provider's rows share
// (StorageValue) holds none. A request's value deeper than
// core.ParserConfig.MaxDocumentDepth, which its Validate holds to the same
// depth, is refused at parse first (E2074).
var ErrDocumentBeyondStorage = errors.New("document nested deeper than SQLite's JSON functions read")

// StoredInteger is ErrIntegerBeyondStorage for v, or any element of v, a
// list, that is an unsigned integer above math.MaxInt64; pointers and
// interfaces are followed as core.Deref follows them, and nil is nil. A
// value no row stores is an error before any integer is read: a chain
// core.Deref refuses, and lists nested deeper than a stored document
// (ErrDocumentBeyondStorage), as a list that holds itself is.
func StoredInteger(v any) error {
	err := storedInteger(v, 0)
	return err
}

// storedInteger is StoredInteger for v, an element nested lists deep.
func storedInteger(v any, nested int) error {
	rv, err := corebase.Follow(v)
	if err != nil || !rv.IsValid() {
		return err
	}
	kind := rv.Kind()
	switch kind {
	case reflect.Uint, reflect.Uint64, reflect.Uintptr:
		rvUint := rv.Uint()
		if rvUint > math.MaxInt64 {
			err = fmt.Errorf("%w: %d", ErrIntegerBeyondStorage, rv.Uint())
			return err
		}
	case reflect.Slice, reflect.Array:
		if nested == corebase.StoredDocumentDepth {
			err = errBeyondStorageDepth()
			return err
		}
		for i := range rv.Len() {
			err = storedInteger(rv.Index(i).Interface(), nested+1)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// errBeyondStorageDepth is ErrDocumentBeyondStorage, naming the depth.
func errBeyondStorageDepth() error {
	err := fmt.Errorf("%w: more than %d levels", ErrDocumentBeyondStorage, corebase.StoredDocumentDepth)
	return err
}

// chainBounded is the error core.Deref returns for v, a chain of more
// pointers and interfaces than it follows, and nil for any other value.
func chainBounded(v any) error {
	if corebase.HeldAsIs(v) {
		return nil
	}
	_, err := corebase.Follow(v)
	return err
}

// StorageValue is v, a Go value of a column of type t, as a row stores it:
// the one form every value a row holds is written in. SQLite's dialect
// binds it (filtersql.Dialect.MarshalValue), a document or an array in
// the one text of its value, and a provider that holds rows itself stores
// it. It is a driver.Value: nil, int64, float64, bool, []byte, string or
// time.Time.
//
//   - nil and a nil pointer are SQL NULL, as a driver writes them.
//   - A date and a timestamp are their canonical text (StoredScalar): a
//     Valuer read as the value it writes, a timestamp UTC at a fixed width
//     (TimestampLayout), so text order is time order.
//   - A driver.Valuer, unless the column declares JSON storage or is a
//     native array (core.TypeInfo.NativeArray), is the value it writes,
//     NULL for nil.
//   - A document (json, object), a geo shape (a point a JSONB column
//     holds, filter's geo tag) and an array are their JSON text, a list
//     of timestamps with each element its canonical text. A nil array is
//     NULL, as a driver writes a nil slice to a native array column, where
//     JSON null would be no array a read takes (filtermem.ColumnValue); a
//     document's nil map or slice is the JSON null encoding/json writes.
//     Text nested more than 1,000 levels is ErrDocumentBeyondStorage.
//   - Bytes are themselves, or those the base64 text a request holds them as
//     encodes (NormalizeScalar); a nil slice is NULL, as a driver writes it.
//   - Anything else is its driver.Value (driver.DefaultParameterConverter):
//     pointers followed, an integer as an int64, a float as a float64, a
//     named string as its string.
//
// An integer, or an integer array's element, above math.MaxInt64 is
// ErrIntegerBeyondStorage. A chain of pointers and interfaces core.Deref
// refuses is an error for a column of any type.
func StorageValue(t core.TypeInfo, v any) (driver.Value, error) {
	if v == nil {
		return nil, nil
	}
	if t.Type == core.FieldTypeInt || t.Type == core.FieldTypeArray && t.Elem == core.FieldTypeInt {
		err := StoredInteger(v)
		if err != nil {
			return nil, err
		}
	}
	switch t.Type {
	case core.FieldTypeDate, core.FieldTypeTimestamp:
		text, _, err := StoredScalar(t.Type, reflect.Invalid, v)
		return text, err
	}
	_, valuer := v.(driver.Valuer)
	if valuer && !t.SQLType.IsJSON() && !t.NativeArray() {
		storageValue, err := driver.DefaultParameterConverter.ConvertValue(v)
		return storageValue, err
	}
	switch t.Type {
	case core.FieldTypeBytes:
		held, err := core.Deref(v)
		if err != nil || held == nil {
			return nil, err
		}
		raw, err := bytesOf(held)
		if err != nil || raw == nil {
			return nil, err
		}
		return raw, nil
	case core.FieldTypeJSON, core.FieldTypeArray, core.FieldTypeObject, core.FieldTypeGeo:
		held, err := core.Deref(v)
		if err != nil || held == nil {
			return nil, err
		}
		if t.Type == core.FieldTypeArray && nilSlice(held) {
			return nil, nil
		}
		if t.Type == core.FieldTypeArray && t.Elem == core.FieldTypeTimestamp {
			v, err = timestampTexts(v)
			if err != nil {
				return nil, err
			}
		}
		text, err := coretext.Marshal(v)
		if err != nil {
			return nil, err
		}
		if !nestedWithin(text, corebase.StoredDocumentDepth) {
			err = errBeyondStorageDepth()
			return nil, err
		}
		storageValue := string(text)
		return storageValue, nil
	}
	// The converter follows pointers and interfaces without a bound.
	err := chainBounded(v)
	if err != nil {
		return nil, err
	}
	storageValue, err := driver.DefaultParameterConverter.ConvertValue(v)
	return storageValue, err
}

// nestedWithin reports whether text, valid JSON, nests at most limit arrays
// and objects deep.
func nestedWithin(text []byte, limit int) bool {
	depth := 0
	inString := false
	escaped := false
	for _, c := range text {
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[', '{':
			depth++
			if depth > limit {
				return false
			}
		case ']', '}':
			depth--
		}
	}
	return true
}

// nilSlice reports a nil slice.
func nilSlice(v any) bool {
	rv := reflect.ValueOf(v)
	ok := rv.Kind() == reflect.Slice && rv.IsNil()
	return ok
}

// timestampTexts is a list of timestamps, or a pointer to one, with each
// element its canonical text: json.Marshal writes a time.Time in its own
// offset, and an element reads as a timestamp only in UTC. A value that is
// no list is unchanged.
func timestampTexts(value any) (any, error) {
	list, err := core.Deref(value)
	if err != nil {
		return nil, err
	}
	items, ok := AnySlice(list)
	if !ok {
		return value, nil
	}
	out := make([]any, len(items))
	for i, item := range items {
		text, _, err := StoredScalar(core.FieldTypeTimestamp, reflect.Invalid, item)
		if err != nil {
			err = fmt.Errorf("timestamp element %d: %w", i, err)
			return nil, err
		}
		out[i] = text
	}
	return out, nil
}
