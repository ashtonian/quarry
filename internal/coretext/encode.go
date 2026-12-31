package coretext

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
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

// EncodeJSON is v as encoding/json writes it, but for text that is not valid
// UTF-8, at any depth, which it refuses with a MemberError: encoding/json
// writes U+FFFD in the text's place, which no later check tells from what the
// caller meant. Every other error is encoding/json's.
func EncodeJSON(v any) ([]byte, error) {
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
