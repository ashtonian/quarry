package core

import (
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"
	"uuid"

	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/rowtype"
)

var (
	timeType    = reflect.TypeFor[time.Time]()       //nolint:gochecknoglobals // read-only
	rawJSONType = reflect.TypeFor[json.RawMessage]() //nolint:gochecknoglobals // read-only
)

// IsUUIDType reports a UUID type: a named 16-byte array whose zero value
// writes the nil UUID's text, 00000000-0000-0000-0000-000000000000, as the
// standard library's uuid.UUID, github.com/google/uuid and
// github.com/gofrs/uuid do. A 16-byte array that writes other text, such as
// a ULID or a hexadecimal hash, is a text value (TypeOf), and one that
// writes none is binary.
func IsUUIDType(t reflect.Type) bool {
	isUUIDType := byteArrayKindOf(t) == uuidBytes
	return isUUIDType
}

// byteArrayKind is what a named 16-byte array holds.
type byteArrayKind uint8

const (
	notByteArray byteArrayKind = iota
	binaryBytes
	uuidBytes
	textBytes
)

// nilUUIDText is the text of the zero UUID.
const nilUUIDText = "00000000-0000-0000-0000-000000000000"

// byteArrayKindOf classifies t once by what its zero value writes.
func byteArrayKindOf(t reflect.Type) byteArrayKind {
	matched := t.Kind() != reflect.Array || t.Len() != 16 || t.Elem().Kind() != reflect.Uint8 || t.Name() == ""
	if matched {
		return notByteArray
	}
	known, ok := byteArrayKinds.Load(t)
	if ok {
		kind, _ := known.(byteArrayKind) // the only type stored
		return kind
	}
	kind := binaryBytes
	zeroTextText, ok := zeroText(t)
	if ok {
		kind = textBytes
		if zeroTextText == nilUUIDText {
			kind = uuidBytes
		}
	}
	byteArrayKinds.Store(t, kind)
	return kind
}

// byteArrayKinds holds byteArrayKindOf's answer per type: reflect.Type ->
// byteArrayKind.
var byteArrayKinds sync.Map //nolint:gochecknoglobals // process-wide cache of immutable per-type data, bounded by the program's types

// zeroText is the text t's zero value marshals to, through the value's or
// the pointer's MarshalText; ok is false when it has none or it fails.
func zeroText(t reflect.Type) (string, bool) {
	tm, ok := corebase.TextMarshalerOf(reflect.Zero(t).Interface())
	if !ok {
		return "", false
	}
	text, err := tm.MarshalText()
	s := string(text)
	matched := err == nil
	return s, matched
}

// UUIDText is v's canonical text when v is a UUID (IsUUIDType); ok is false
// for any other value.
func UUIDText(v any) (text string, ok bool) {
	u, isStd := v.(uuid.UUID)
	if isStd {
		text = u.String()
		return text, true
	}
	matched := v == nil || !IsUUIDType(reflect.TypeOf(v))
	if matched {
		return "", false
	}
	s, isStringer := v.(fmt.Stringer)
	if isStringer {
		text = s.String() // a UUID type's String is its canonical text
		return text, true
	}
	tm, ok := corebase.TextMarshalerOf(v)
	if !ok {
		return "", false
	}
	b, err := tm.MarshalText()
	if err != nil {
		return "", false
	}
	text = string(b)
	return text, true
}

// TypeInfo is how a Go field type is advertised and stored.
type TypeInfo struct {
	Type FieldType
	// SQLType is the explicit storage declaration: the column's
	// (WithColumnTypes), or the one its field's storage tag makes, a
	// database enum's or a JSON type for a document that writes itself
	// (SchemaGenerator.FieldType); empty for Go-only inference.
	SQLType SQLType
	// Elem is the element type of a FieldTypeArray; empty otherwise.
	Elem FieldType
	// NumberKind is the Go numeric kind of Type, or of Elem for an array;
	// reflect.Invalid when not numeric.
	NumberKind reflect.Kind
	// Enum is the labels of a string column declared a database enum
	// (SQLType SQLEnum), which order its values; nil for any other column.
	Enum *Enum
	// Valuer marks a document or array type that is a driver.Valuer, or
	// whose pointer is: a column of it that is neither declared a JSON type,
	// by its column type or its storage tag, nor a native array holds the
	// text the type writes, JSON or not (WritesItself, corevalue.StorageValue).
	Valuer bool
}

// WritesItself reports whether a column of type t holds what its type's
// driver.Valuer writes (Valuer). One declared a JSON type holds the value's
// JSON, and a native array the list's elements, which the database reads
// one by one, whatever the type would write.
func (t TypeInfo) WritesItself() bool {
	ok := t.Valuer && !t.SQLType.IsJSON() && !t.NativeArray()
	return ok
}

// NativeArray reports whether a column of type t is a native array by its
// declaration (SQLType) or, declared none, by its elements' type
// (ImpliedSQLType): an array of intervals is one. SQLite, which has no
// native array, holds one's elements as JSON.
func (t TypeInfo) NativeArray() bool {
	storage := t.SQLType
	if storage == "" {
		storage, _ = ImpliedSQLType(t)
	}
	native := storage.IsArray()
	return native
}

// StoredIn is t as column, which the database's catalog declares, holds it:
// a list type that writes itself is a native array of its elements in a
// column the catalog declares one, as in a column the resource declares one
// (SQLType), and any other type is t.
func (t TypeInfo) StoredIn(column CatalogColumn) TypeInfo {
	base := SQLType(column.Base)
	if t.Type == FieldTypeArray && t.WritesItself() && base.IsArray() {
		t.SQLType = base
	}
	return t
}

// TypeOf classifies the Go type of a field's column (pointers stripped).
// The classification is the storage model every backend shares:
//
//	string / int / float / bool kinds   string, int, float, bool
//	a 16-byte array writing other text  string, compared as its text
//	time.Time, a UUID type (IsUUIDType) timestamp, uuid
//	Date                                date
//	LocalTime, Interval                 time, interval
//	Inet, CIDR, MACAddr                 inet, cidr, macaddr
//	a decimal type (IsDecimalType)      decimal — PostgreSQL numeric; NUMERIC or REAL on SQLite
//	a nullable wrapper (NullWrapperOf)  its value's type: sql.NullInt64 int, sql.NullTime timestamp
//	slice or array of a scalar above,
//	other than decimal                  array — a PostgreSQL native array (TEXT[], BIGINT[], INET[], …); JSON text on SQLite
//	map, interface, json.RawMessage,
//	slice of anything else              json — a document: PostgreSQL jsonb; JSON text on SQLite
//	struct                              object — a JSON document with a fixed shape
//	[]byte (writesBase64)               bytes — PostgreSQL bytea, BYTES on CockroachDB; BLOB on SQLite
//	[N]byte, chan, func, …              any — no filter or patch semantics
//
// A document or array type that is a driver.Valuer is marked one
// (TypeInfo.Valuer). A document's members and elements are typed by
// MemberTypeOf.
func TypeOf(t reflect.Type) TypeInfo {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	w, wrapped := NullWrapperOf(t)
	if wrapped {
		typeOf := TypeOf(w.ValueType())
		return typeOf
	}
	if writesBase64(t) && !isValuer(t) {
		typeOf := TypeInfo{Type: FieldTypeBytes}
		return typeOf
	}
	typeOf := MemberTypeOf(t)
	if IsDocument(typeOf.Type) || typeOf.Type == FieldTypeArray {
		typeOf.Valuer = isValuer(t)
	}
	return typeOf
}

// writesBase64 reports whether encoding/json writes t as the base64 text of
// its bytes and reads it back: a slice of bytes, where neither it nor its
// element has a JSON or text encoding of its own.
func writesBase64(t reflect.Type) bool {
	bytes := corebase.IsByteSlice(t)
	if !bytes {
		return false
	}
	textUnmarshalerType := reflect.TypeFor[encoding.TextUnmarshaler]()
	for _, encoded := range []reflect.Type{t, t.Elem()} {
		if CustomJSON(encoded) || implementsOnValueOrPointer(encoded, corebase.TextMarshalerType, textUnmarshalerType) {
			return false
		}
	}
	return true
}

// isValuer reports whether t or a pointer to it is a driver.Valuer, as a
// write reads either (valuerOf).
func isValuer(t reflect.Type) bool {
	valuer := reflect.TypeFor[driver.Valuer]()
	ok := t.Implements(valuer) || reflect.PointerTo(t).Implements(valuer)
	return ok
}

// MemberTypeOf classifies the Go type of a JSON document's member or
// element as TypeOf classifies a column's, except that a nullable wrapper is
// the struct it is: a driver stores the wrapper's value through its Valuer,
// which encoding/json does not call, and a document holds what encoding/json
// writes ({"Int64":1,"Valid":true} for an sql.NullInt64). So are bytes,
// which a document holds as their base64 text: any, not FieldTypeBytes.
func MemberTypeOf(t reflect.Type) TypeInfo {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	ft, ok := scalarType(t)
	if ok {
		memberTypeOf := TypeInfo{Type: ft, NumberKind: NumericKind(t)}
		return memberTypeOf
	}
	kind := t.Kind()
	switch kind {
	case reflect.Slice, reflect.Array:
		if t == rawJSONType {
			memberTypeOf := TypeInfo{Type: FieldTypeJSON}
			return memberTypeOf
		}
		elemKind := t.Elem().Kind()
		if elemKind == reflect.Uint8 {
			memberTypeOf := TypeInfo{Type: FieldTypeAny} // binary
			return memberTypeOf
		}
		// A slice of decimals stays a document: their wire form is a string
		// per element, which no native array column holds as numbers.
		elem, scalarTypeOK := scalarType(t.Elem())
		if scalarTypeOK && elem != FieldTypeDecimal {
			memberTypeOf := TypeInfo{Type: FieldTypeArray, Elem: elem, NumberKind: NumericKind(t.Elem())}
			return memberTypeOf
		}
		memberTypeOf := TypeInfo{Type: FieldTypeJSON}
		return memberTypeOf
	case reflect.Map, reflect.Interface:
		memberTypeOf := TypeInfo{Type: FieldTypeJSON}
		return memberTypeOf
	case reflect.Struct:
		memberTypeOf := TypeInfo{Type: FieldTypeObject}
		return memberTypeOf
	}
	memberTypeOf := TypeInfo{Type: FieldTypeAny}
	return memberTypeOf
}

// DocumentTypeOf is MemberTypeOf as a member's bounds and its schema document
// read it: the bytes a document holds as their base64 text are
// FieldTypeBytes, so a length bound counts them.
func DocumentTypeOf(t reflect.Type) TypeInfo {
	info := MemberTypeOf(t)
	if info.Type != FieldTypeAny {
		return info
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if writesBase64(t) && !isValuer(t) {
		info.Type = FieldTypeBytes
	}
	return info
}

// scalarType maps the scalar Go types; pointers are not stripped.
func scalarType(t reflect.Type) (FieldType, bool) {
	ft, ok := valueTypes[t]
	if ok {
		return ft, true
	}
	if t == timeType {
		return FieldTypeTimestamp, true
	}
	arrayKindOf := byteArrayKindOf(t)
	switch arrayKindOf {
	case uuidBytes:
		return FieldTypeUUID, true
	case textBytes:
		return FieldTypeString, true
	}
	if IsDecimalType(t) {
		return FieldTypeDecimal, true
	}
	kind := t.Kind()
	switch kind {
	case reflect.String:
		return FieldTypeString, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return FieldTypeInt, true
	case reflect.Float32, reflect.Float64:
		return FieldTypeFloat, true
	case reflect.Bool:
		return FieldTypeBool, true
	}
	return "", false
}

// valueTypes are this package's value types, each with one canonical text.
var valueTypes = map[reflect.Type]FieldType{ //nolint:gochecknoglobals // read-only
	reflect.TypeFor[rowtype.Date]():      FieldTypeDate,
	reflect.TypeFor[rowtype.LocalTime](): FieldTypeTime,
	reflect.TypeFor[rowtype.Interval]():  FieldTypeInterval,
	reflect.TypeFor[rowtype.Inet]():      FieldTypeInet,
	reflect.TypeFor[rowtype.CIDR]():      FieldTypeCIDR,
	reflect.TypeFor[rowtype.MACAddr]():   FieldTypeMACAddr,
}

// IsDocument reports whether values of ft are JSON documents (json, object).
func IsDocument(ft FieldType) bool {
	isDocument := ft == FieldTypeJSON || ft == FieldTypeObject
	return isDocument
}

// NumericKind reports the numeric reflect.Kind a Go type decodes into
// (after pointer indirection), or reflect.Invalid for non-numeric types.
// Schemas record it so request values are range-checked against the real
// destination instead of a float64 approximation.
func NumericKind(t reflect.Type) reflect.Kind {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return reflect.Invalid
	}
	k := t.Kind()
	if corebase.IsNumericKind(k) {
		return k
	}
	return reflect.Invalid
}
