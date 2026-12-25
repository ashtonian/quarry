package corebase

import (
	"encoding/json"
	"reflect"
)

// JSONKind names v by the kind of JSON value it is, for a message whoever
// sent the value reads: a decoded JSON value, or a Go value a server gave
// in its place, which is named by the kind its Go kind is written as. A
// message names no Go type: a type's name is no part of an API, and a
// client can act on none.
func JSONKind(v any) string {
	_, isNumber := v.(json.Number)
	if isNumber {
		return "a number"
	}
	held, err := Follow(v)
	if err != nil {
		return "another value"
	}
	if !held.IsValid() {
		return "null"
	}
	kind := held.Kind()
	switch {
	case kind == reflect.String:
		return "a string"
	case kind == reflect.Bool:
		return "a boolean"
	case IsNumericKind(kind) || kind == reflect.Uintptr:
		return "a number"
	case kind == reflect.Map || kind == reflect.Struct:
		return "an object"
	case kind == reflect.Slice || kind == reflect.Array:
		return "an array"
	}
	return "another value"
}
