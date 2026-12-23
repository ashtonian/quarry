package core

import (
	"reflect"

	"github.com/ashtonian/quarry/internal/corebase"
)

// Deref follows pointers and interfaces to the value they hold; it is nil
// for a nil value, pointer or interface. More than 32 of them in a chain,
// as one that holds itself makes (p := new(any); *p = p), is an error.
func Deref(v any) (any, error) {
	if corebase.HeldAsIs(v) {
		return v, nil
	}
	rv, err := corebase.Follow(v)
	if err != nil || !rv.IsValid() {
		return nil, err
	}
	deref := rv.Interface()
	return deref, nil
}

// IsTypedScalar reports a type TypeOf classifies by the type itself rather
// than by its kind: one whose canonical form quarry defines, which a reader
// of stored values keeps as it is. They are time.Time, a UUID type
// (IsUUIDType), a decimal type (IsDecimalType) and rowtype's six.
func IsTypedScalar(t reflect.Type) bool {
	_, ok := valueTypes[t]
	if ok {
		return true
	}
	matched := t == timeType || IsUUIDType(t) || IsDecimalType(t)
	return matched
}
