package core

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/internal/corebase"
)

// maxDerefDepth bounds how many pointers and interfaces Deref follows, so
// one that holds itself (p := new(any); *p = p) cannot loop.
const maxDerefDepth = 32

// Deref follows pointers and interfaces to the value they hold; it is nil
// for a nil value, pointer or interface. More than maxDerefDepth of them
// in a chain is an error.
func Deref(v any) (any, error) {
	if corebase.HeldAsIs(v) {
		return v, nil
	}
	rv := reflect.ValueOf(v)
	for depth := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; depth++ {
		if rv.IsNil() {
			return nil, nil
		}
		if depth == maxDerefDepth {
			err := fmt.Errorf("dereferencing %s: more than %d pointers and interfaces", gowalker.TypeText(reflect.TypeOf(v)), maxDerefDepth)
			return nil, err
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil, nil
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
