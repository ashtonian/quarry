package core

import (
	"reflect"
	"sync"

	"github.com/ashtonian/quarry/internal/shapes"
)

// CustomJSON reports a type that encodes or decodes itself as JSON: it has
// encoding/json's MarshalJSON or UnmarshalJSON, or encoding/json/v2's
// MarshalJSONTo or UnmarshalJSONFrom, which encoding/json honours too, on
// its value or its pointer. Its JSON need not follow its Go fields, so what
// a document of it holds is the type's own business. A nil type is false.
// It is the one test every reader of a document applies.
func CustomJSON(t reflect.Type) bool {
	methods := jsonMethodsOf(t)
	return methods.custom
}

// MarshalsJSON reports a type that encodes itself as JSON: CustomJSON's
// marshaling half, MarshalJSON or MarshalJSONTo on its value or its
// pointer. A nil type is false.
func MarshalsJSON(t reflect.Type) bool {
	methods := jsonMethodsOf(t)
	return methods.marshals
}

// jsonMethods are which of the JSON methods a type has: marshals one that
// encodes it, custom that or one that decodes it.
type jsonMethods struct {
	marshals, custom bool
}

var jsonMethodCache sync.Map //nolint:gochecknoglobals // process-wide cache of immutable per-type data, bounded by the program's types

func jsonMethodsOf(t reflect.Type) jsonMethods {
	if t == nil {
		return jsonMethods{}
	}
	cached, ok := jsonMethodCache.Load(t)
	if ok {
		methods, _ := cached.(jsonMethods) // the only type stored
		return methods
	}
	marshalers, unmarshalers := shapes.JSONMarshalers(), shapes.JSONUnmarshalers()
	marshals := implementsOnValueOrPointer(t, marshalers[:]...)
	custom := marshals || implementsOnValueOrPointer(t, unmarshalers[:]...)
	methods := jsonMethods{marshals: marshals, custom: custom}
	jsonMethodCache.Store(t, methods)
	return methods
}

// implementsOnValueOrPointer reports t or *t implementing one of ifaces, as
// encoding/json looks for a method on an addressable value's pointer.
func implementsOnValueOrPointer(t reflect.Type, ifaces ...reflect.Type) bool {
	if t == nil {
		return false
	}
	for _, iface := range ifaces {
		matched := t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
		if matched {
			return true
		}
	}
	return false
}
