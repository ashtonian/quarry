package client

import (
	"encoding/json"
	"reflect"
)

// encoded is v, a value a caller gave as its own type, as encoding/json
// writes it through a pointer: it calls a MarshalJSON or a MarshalText
// declared on the pointer of v's type, or of a type v holds in a field or
// an array, only for a value it can address.
func encoded(v any) ([]byte, error) {
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	composite := kind == reflect.Struct || kind == reflect.Array
	// A predeclared or an unnamed type declares no method.
	named := rv.IsValid() && rv.Type().PkgPath() != ""
	if kind != reflect.Pointer && (composite || named) {
		held := reflect.New(rv.Type())
		held.Elem().Set(rv)
		v = held.Interface()
	}
	data, err := json.Marshal(v)
	return data, err
}
