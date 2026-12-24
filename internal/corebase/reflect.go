package corebase

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/rowtype"
)

// Addressable returns a pointer to a copy of v, whose pointer methods it
// then has.
func Addressable(v reflect.Value) reflect.Value {
	p := reflect.New(v.Type())
	p.Elem().Set(v)
	return p
}

// TextMarshalerOf returns v's MarshalText, on the value or, for a value
// whose pointer has it, on a pointer to a copy.
func TextMarshalerOf(v any) (encoding.TextMarshaler, bool) {
	tm, ok := v.(encoding.TextMarshaler)
	if ok {
		return tm, true
	}
	rv := reflect.ValueOf(v)
	matched := !rv.IsValid() || !reflect.PointerTo(rv.Type()).Implements(TextMarshalerType)
	if matched {
		return nil, false
	}
	tm, ok = reflect.TypeAssert[encoding.TextMarshaler](Addressable(rv))
	return tm, ok
}

// Follow is the value v's pointers and interfaces lead to, and the zero
// Value for a nil value, pointer or interface. More than MaxDerefDepth of
// them in a chain is an error.
func Follow(v any) (reflect.Value, error) {
	rv := reflect.ValueOf(v)
	for depth := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; depth++ {
		if rv.IsNil() {
			return reflect.Value{}, nil
		}
		if depth == MaxDerefDepth {
			err := fmt.Errorf("dereferencing %s: more than %d pointers and interfaces", gowalker.TypeText(reflect.TypeOf(v)), MaxDerefDepth)
			return reflect.Value{}, err
		}
		rv = rv.Elem()
	}
	return rv, nil
}

// IsNumericKind reports a Go integer or float kind.
func IsNumericKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// TextMarshalerType is the type of encoding.TextMarshaler.
var TextMarshalerType = reflect.TypeFor[encoding.TextMarshaler]() //nolint:gochecknoglobals // read-only

// HeldAsIs reports a value every provider holds as it is: one of a builtin
// scalar type, which has no methods, or of json.Number, time.Time or one
// of rowtype's types, none of them a pointer. Every comparison and
// normalization reads its values through this, and reflecting on the
// scalar it is almost always handed costs more than the comparison
// itself.
func HeldAsIs(v any) bool {
	switch v.(type) {
	case string, bool, []byte,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64,
		json.Number, time.Time, rowtype.Date, rowtype.LocalTime, rowtype.Interval, rowtype.Inet, rowtype.CIDR, rowtype.MACAddr:
		return true
	}
	return false
}

// IsByteSlice reports whether t is a slice of bytes, named or not.
func IsByteSlice(t reflect.Type) bool {
	kind := t.Kind()
	if kind != reflect.Slice {
		return false
	}
	elem := t.Elem().Kind()
	bytes := elem == reflect.Uint8
	return bytes
}
