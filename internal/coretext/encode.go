package coretext

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/internal/corebase"
)

// MemberError is the refusal of a text inside a Go value written as JSON.
type MemberError struct {
	// Pointer is the JSON Pointer, below the value, of the text, or of the
	// object that holds it where the text is a member's name. It is empty for
	// the value itself.
	Pointer string
	// Err is why the text is refused, wrapping ErrInvalidText.
	Err error
}

func (e *MemberError) Error() string {
	text := e.Err.Error()
	if e.Pointer != "" {
		text += " at " + e.Pointer
	}
	return text
}

func (e *MemberError) Unwrap() error { return e.Err }

// maxAddressedDepth is how deep Addressed looks for values in a document
// of maps and lists: past encoding/json's own depth for finding one that
// holds itself, which it then refuses.
const maxAddressedDepth = 1000

// Addressed is v as encoding/json writes a value it can address: it calls a
// MarshalJSON or a MarshalText declared on a type's pointer only for a value
// it reaches through one, and writes the fields of any other. v, and each
// value a document of map[string]any and []any holds, comes back behind a
// pointer where its type may declare such a method or hold one that does; v
// itself is left as it was. What a map of another type holds stays as
// encoding/json writes it, without the method.
func Addressed(v any) any {
	addressed, _, ok := addressedWithin(v, maxAddressedDepth)
	if !ok {
		return v
	}
	return addressed
}

// addressedWithin is Addressed, to depth levels, and whether it changed v.
// It is not ok for a document that goes deeper.
func addressedWithin(v any, depth int) (addressed any, changed, ok bool) {
	if depth == 0 {
		return v, false, false
	}
	switch document := v.(type) {
	case nil, string, bool, json.Number, int64, float64:
		return v, false, true
	case map[string]any:
		held := document
		for name, member := range document {
			member, moved, ok := addressedWithin(member, depth-1)
			if !ok {
				return v, false, false
			}
			if !moved {
				continue
			}
			if !changed {
				held = maps.Clone(document)
				changed = true
			}
			held[name] = member
		}
		return held, changed, true
	case []any:
		held := document
		for i, element := range document {
			element, moved, ok := addressedWithin(element, depth-1)
			if !ok {
				return v, false, false
			}
			if !moved {
				continue
			}
			if !changed {
				held = slices.Clone(document)
				changed = true
			}
			held[i] = element
		}
		if !changed {
			return v, false, true
		}
		return held, true, true
	}
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	switch kind {
	case reflect.Pointer:
		return v, false, true
	case reflect.Struct, reflect.Array:
	default:
		// A predeclared or an unnamed type declares no method.
		declaredIn := rv.Type().PkgPath()
		if declaredIn == "" {
			return v, false, true
		}
	}
	held := reflect.New(rv.Type())
	held.Elem().Set(rv)
	pointer := held.Interface()
	return pointer, true, true
}

// Marshal is v as encoding/json writes a value it can address (Addressed).
func Marshal(v any) ([]byte, error) {
	e := newDocumentEncoder(false)
	defer e.release()
	if e.document(v) {
		data := bytes.Clone(e.text)
		return data, nil
	}
	data, err := json.Marshal(Addressed(v))
	return data, err
}

// MarshalStored is Marshal's text, and whether it nests no deeper than a
// stored document may (corebase.StoredDocumentDepth).
func MarshalStored(v any) (text string, within bool, err error) {
	e := newDocumentEncoder(false)
	defer e.release()
	if e.document(v) {
		text = string(e.text)
		return text, true, nil
	}
	data, err := json.Marshal(Addressed(v))
	if err != nil {
		return "", false, err
	}
	within = nestedWithin(data, corebase.StoredDocumentDepth)
	text = string(data)
	return text, within, nil
}

// EncodeJSON is Marshal, but for text that is not valid UTF-8, at any depth,
// which it refuses with a MemberError: encoding/json writes U+FFFD in the
// text's place, which no later check tells from what the caller meant. Every
// other error is encoding/json's.
func EncodeJSON(v any) ([]byte, error) {
	e := newDocumentEncoder(true)
	defer e.release()
	if e.document(v) {
		data := bytes.Clone(e.text)
		return data, nil
	}
	v = Addressed(v)
	strict := jsonv2.JoinOptions(json.DefaultOptionsV1(), jsontext.AllowInvalidUTF8(false))
	data, strictErr := jsonv2.Marshal(v, strict)
	if strictErr == nil {
		return data, nil
	}
	// The strict error names invalid text by no type a caller can tell. It is
	// of the text exactly where encoding/json writes the value.
	_, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	err = &MemberError{Pointer: invalidTextPointer(v, strict), Err: errNotUTF8()}
	return nil, err
}

// invalidTextPointer is where in v the text strict refuses stands. An error
// with encoding/json's own semantics holds no pointer, so v is encoded again
// without them.
func invalidTextPointer(v any, strict jsonv2.Options) string {
	_, err := jsonv2.Marshal(v, strict, json.ReportErrorsWithLegacySemantics(false))
	syntactic, ok := errors.AsType[*jsontext.SyntacticError](err)
	if !ok {
		return ""
	}
	pointer := string(syntactic.JSONPointer)
	return pointer
}
