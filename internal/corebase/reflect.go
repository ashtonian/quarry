package corebase

import (
	"encoding"
	"reflect"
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
	tm, ok = Addressable(rv).Interface().(encoding.TextMarshaler)
	return tm, ok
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
