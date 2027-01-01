package patch

import (
	"encoding/json"
	"iter"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/exactjson"
)

// An operation's value is held in one of two forms. A path whose Go type
// fixes its value's shape (a scalar, a struct, a typed map or slice) holds the
// value normalized to that type. Everywhere else — members inside a
// document, an interface-typed field, a path with no Go type — it holds the
// decoded JSON document: map[string]any, []any, string, bool, json.Number
// and nil, as exactjson.Document reads the encoding SQL stores. Policy, SQL
// and apply read that one form, so a typed Go value (a map[string]string, a
// struct) cannot hide members from a constraint that SQL then writes.
//
// Either way the value is the operation's own: no map or slice of it is the
// caller's, so a caller changing what it parsed changes nothing the patch
// holds, and Apply gives each result its own copy (assignValue). The one
// exception is a field typed as an interface with methods, which no
// document decodes into: it holds the value it was given. A caller reading an
// operation is handed a copy (copiedValue).

// maxDocumentDepth is the nesting the JSON decoder reads a request body to
// (encoding/json/jsontext's limit); a Go value nested deeper, or holding
// itself, is read back through its encoding, which refuses it.
const maxDocumentDepth = 10000

// documentValue is v in the decoded JSON document form, the operation's
// own: a copy of v when it already is one, else v read back through its
// JSON encoding. A value JSON cannot hold (NaN, a channel, a map holding
// itself) is an error.
func documentValue(v any) (any, error) {
	doc, ok := copyDocument(v, 0)
	if ok {
		return doc, nil
	}
	value, err := documentOf(v)
	return value, err
}

// copyDocument is a copy of v when v is a decoded JSON document all the way
// down, within maxDocumentDepth, and false otherwise.
func copyDocument(v any, depth int) (any, bool) {
	if depth > maxDocumentDepth {
		return nil, false
	}
	switch x := v.(type) {
	case nil, string, bool, json.Number:
		return v, true
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			c, ok := copyDocument(e, depth+1)
			if !ok {
				return nil, false
			}
			out[k] = c
		}
		return out, true
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			c, ok := copyDocument(e, depth+1)
			if !ok {
				return nil, false
			}
			out[i] = c
		}
		return out, true
	}
	return nil, false
}

// asWritten is a copy of v where decoding v into a t and encoding that again
// would leave v as it is: v is a decoded JSON document, and t a map with string
// keys, a list, text, a boolean or an interface, all the way down. It is false
// for any other value, which only its encoding can tell, and for one the
// encoding refuses: text that is not valid UTF-8, a json.Number that is none,
// and a document nested past maxDocumentDepth, the levels above v counted as
// depth.
func asWritten(t reflect.Type, v any, depth int) (any, bool) {
	untyped := t.Kind() == reflect.Interface && t.NumMethod() == 0
	switch held := v.(type) {
	case nil:
		return nil, untyped
	case bool:
		ok := untyped || t == reflect.TypeFor[bool]()
		return v, ok
	case string:
		ok := (untyped || t == reflect.TypeFor[string]()) && utf8.ValidString(held)
		return v, ok
	case json.Number:
		ok := untyped && jsonNumber.MatchString(string(held))
		return v, ok
	case map[string]any:
		member, holds := contentType(t, reflect.Map)
		if !holds || held == nil || depth == maxDocumentDepth {
			return nil, false
		}
		out := make(map[string]any, len(held))
		for name, value := range held {
			written, ok := asWritten(member, value, depth+1)
			if !ok || !utf8.ValidString(name) {
				return nil, false
			}
			out[name] = written
		}
		return out, true
	case []any:
		element, holds := contentType(t, reflect.Slice)
		if !holds || held == nil || depth == maxDocumentDepth {
			return nil, false
		}
		out := make([]any, len(held))
		for i, value := range held {
			written, ok := asWritten(element, value, depth+1)
			if !ok {
				return nil, false
			}
			out[i] = written
		}
		return out, true
	}
	return nil, false
}

// contentType is the type of what a value of type t, a map with string keys or
// a list as container says, holds: t itself for an interface, which holds
// either. It is false for another type, and for a named one, which may write
// itself.
func contentType(t reflect.Type, container reflect.Kind) (reflect.Type, bool) {
	kind := t.Kind()
	if kind == reflect.Interface {
		open := t.NumMethod() == 0
		return t, open
	}
	name := t.Name()
	if kind != container || name != "" {
		return nil, false
	}
	content := t.Elem()
	if container != reflect.Map {
		return content, true
	}
	byText := t.Key() == reflect.TypeFor[string]()
	return content, byText
}

// jsonNumber matches a number as JSON writes one (RFC 8259, section 6).
var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// copiedValue is a copy of v, an operation's value in either form, that shares
// no map, slice or pointer with it, down to a value of a type with unexported
// fields: that type alone knows how to copy one, so it is v's own.
func copiedValue(v any) any {
	doc, ok := copyDocument(v, 0)
	if ok {
		return doc
	}
	copied := copyTyped(reflect.ValueOf(v), 0).Interface()
	return copied
}

// copyTyped is copiedValue for a value of any type, nested depth values deep.
func copyTyped(v reflect.Value, depth int) reflect.Value {
	t := v.Type()
	if depth > maxDocumentDepth || !sharesMemory(t) {
		return v
	}
	kind := t.Kind()
	switch kind {
	case reflect.Map, reflect.Slice, reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return v
		}
	}
	out := reflect.New(t).Elem()
	switch kind {
	case reflect.Map:
		out.Set(reflect.MakeMapWithSize(t, v.Len()))
		for key, value := range v.Seq2() {
			out.SetMapIndex(key, copyTyped(value, depth+1))
		}
	case reflect.Slice:
		out.Set(reflect.MakeSlice(t, v.Len(), v.Len()))
		elem := t.Elem()
		if !sharesMemory(elem) {
			reflect.Copy(out, v)
			return out
		}
		for i := range v.Len() {
			out.Index(i).Set(copyTyped(v.Index(i), depth+1))
		}
	case reflect.Array:
		for i := range v.Len() {
			out.Index(i).Set(copyTyped(v.Index(i), depth+1))
		}
	case reflect.Pointer:
		pointed := t.Elem()
		if opaque(pointed) {
			return v
		}
		out.Set(reflect.New(pointed))
		out.Elem().Set(copyTyped(v.Elem(), depth+1))
	case reflect.Interface:
		out.Set(copyTyped(v.Elem(), depth+1))
	case reflect.Struct:
		if opaque(t) {
			return v
		}
		for i := range v.NumField() {
			out.Field(i).Set(copyTyped(v.Field(i), depth+1))
		}
	default:
		return v
	}
	return out
}

// opaque reports a struct type with an unexported field.
func opaque(t reflect.Type) bool {
	kind := t.Kind()
	if kind != reflect.Struct {
		return false
	}
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			return true
		}
	}
	return false
}

// nestsWithin reports whether value, as a request's JSON decodes, nests at
// most limit arrays and objects deep. Any other Go value counts as none: its
// type says what it writes, which documentWithin measures.
func nestsWithin(value any, limit int) bool {
	if limit < 0 {
		return false
	}
	switch v := value.(type) {
	case map[string]any:
		for _, member := range v {
			if !nestsWithin(member, limit-1) {
				return false
			}
		}
		within := limit > 0
		return within
	case []any:
		for _, member := range v {
			if !nestsWithin(member, limit-1) {
				return false
			}
		}
		within := limit > 0
		return within
	}
	return true
}

// documentWithin reports whether value, an operation's value as it holds
// it, nests at most limit arrays and objects deep as JSON writes it. A Go
// value other than a decoded document or a scalar (a json.RawMessage, a
// struct a server passed) is measured by its JSON encoding.
func documentWithin(value any, limit int) (bool, error) {
	switch v := value.(type) {
	case nil, string, bool, json.Number:
		within := limit >= 0
		return within, nil
	case map[string]any:
		within, err := membersWithin(maps.Values(v), limit)
		return within, err
	case []any:
		within, err := membersWithin(slices.Values(v), limit)
		return within, err
	}
	kind := reflect.TypeOf(value).Kind()
	scalar := (kind >= reflect.Bool && kind <= reflect.Float64) || kind == reflect.String
	if scalar {
		within := limit >= 0
		return within, nil
	}
	doc, err := documentOf(value)
	if err != nil {
		return false, err
	}
	within, err := documentWithin(doc, limit)
	return within, err
}

// membersWithin reports whether a container of members nests at most limit
// levels deep: one for itself, the rest for its deepest member.
func membersWithin(members iter.Seq[any], limit int) (bool, error) {
	if limit < 1 {
		return false, nil
	}
	for member := range members {
		within, err := documentWithin(member, limit-1)
		if err != nil || !within {
			return false, err
		}
	}
	return true, nil
}

// untypedElements is the value of an array path with no Go type: a scalar
// element stays as the dialect binds it, a composite one (a map, a struct, a
// slice) becomes its document, so its members are what policy reads.
func untypedElements(v any) (any, error) {
	items, ok := corevalue.AnySlice(v)
	if !ok {
		elements, err := untypedElement(v)
		return elements, err
	}
	out := make([]any, len(items))
	for i, item := range items {
		e, err := untypedElement(item)
		if err != nil {
			return nil, err
		}
		out[i] = e
	}
	return out, nil
}

// untypedElement is one element of an array path with no Go type, as
// untypedElements holds it.
func untypedElement(v any) (any, error) {
	k := reflect.ValueOf(v)
	for k.Kind() == reflect.Pointer && !k.IsNil() {
		k = k.Elem()
	}
	kind := k.Kind()
	switch kind {
	case reflect.Map, reflect.Struct, reflect.Slice, reflect.Array:
		matched := k.Kind() == reflect.Slice && k.Type().Elem().Kind() == reflect.Uint8
		if matched {
			// Bound as the bytes it holds, a copy the operation owns.
			if k.IsNil() {
				return v, nil
			}
			c := reflect.MakeSlice(k.Type(), k.Len(), k.Len())
			reflect.Copy(c, k)
			element := c.Interface()
			return element, nil
		}
		element, err := documentValue(v)
		return element, err
	}
	return v, nil
}

// documentOf is v as encoding/json decodes its encoding, numbers kept as
// written: a value the fold owns and may change.
func documentOf(v any) (any, error) {
	raw, err := encodeJSON(v)
	if err != nil {
		return nil, err
	}
	doc, err := exactjson.Document(raw)
	return doc, err
}

// asDocument is value as a decoded JSON document holds it: a
// json.RawMessage decoded, a Go slice as []any, anything else as it is.
func asDocument(value any) any {
	switch v := value.(type) {
	case map[string]any, []any, nil, string, bool:
		return v
	case json.RawMessage:
		doc, err := exactjson.Document(v)
		if err != nil {
			return value
		}
		return doc
	}
	items, ok := corevalue.AnySlice(value)
	if ok {
		return items
	}
	return value
}
