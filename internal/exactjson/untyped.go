package exactjson

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
)

// untyped reads documents of no declared type: what an any, a map[string]any
// and a []any receive, at whatever depth a type holds one. It walks the
// decoder's tokens, where encoding/json builds each value by reflection, and
// makes the value encoding/json and numbers make, which stay the rule: a
// destination it does not take is theirs.
type untyped struct {
	// chain is the unmarshalers the decoder was compiled with, untyped's own
	// ahead of the number rule's.
	chain *jsonv2.Unmarshalers
}

// withUntyped is numbers, the number rule of a type an interface is reached
// in, with untyped's unmarshalers ahead of it.
func withUntyped(numbers *jsonv2.Unmarshalers) *jsonv2.Unmarshalers {
	u := &untyped{}
	u.chain = jsonv2.JoinUnmarshalers(
		jsonv2.UnmarshalFromFunc(u.readAny),
		jsonv2.UnmarshalFromFunc(u.readObject),
		jsonv2.UnmarshalFromFunc(u.readArray),
		numbers,
	)
	return u.chain
}

// decodes reports whether dec reads under the chain alone. A type that
// decodes itself may put unmarshalers of its own ahead of it, which are due
// every value within a document, so there the document is not walked.
func (u *untyped) decodes(dec *jsontext.Decoder) bool {
	current, _ := jsonv2.GetOption(dec.Options(), jsonv2.WithUnmarshalers)
	alone := current == u.chain
	return alone
}

// The three readers take a destination that holds nothing: what one already
// holds is merged into, or decoded through, as encoding/json does.

func (u *untyped) readAny(dec *jsontext.Decoder, into *any) error {
	if *into != nil || !u.decodes(dec) {
		return errors.ErrUnsupported
	}
	value, err := walkValue(dec)
	if err != nil {
		return err
	}
	*into = value
	return nil
}

func (u *untyped) readObject(dec *jsontext.Decoder, into *map[string]any) error {
	kind := dec.PeekKind()
	if *into != nil || kind != jsontext.KindBeginObject || !u.decodes(dec) {
		return errors.ErrUnsupported
	}
	object, err := walkObject(dec)
	if err != nil {
		return err
	}
	*into = object
	return nil
}

func (u *untyped) readArray(dec *jsontext.Decoder, into *[]any) error {
	kind := dec.PeekKind()
	if *into != nil || kind != jsontext.KindBeginArray || !u.decodes(dec) {
		return errors.ErrUnsupported
	}
	array, err := walkArray(dec)
	if err != nil {
		return err
	}
	*into = array
	return nil
}

// walkValue reads the next value of dec: nil, a bool, a string, a
// json.Number of its text, a map[string]any or a []any.
func walkValue(dec *jsontext.Decoder) (any, error) {
	kind := dec.PeekKind()
	switch kind {
	case jsontext.KindBeginObject:
		object, err := walkObject(dec)
		return object, err
	case jsontext.KindBeginArray:
		array, err := walkArray(dec)
		return array, err
	}
	token, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch kind {
	case jsontext.KindNull:
		return nil, nil
	case jsontext.KindTrue:
		return true, nil
	case jsontext.KindFalse:
		return false, nil
	case jsontext.KindNumber:
		number := json.Number(token.String())
		return number, nil
	}
	text := token.String()
	return text, nil
}

// walkObject reads the object next in dec. Where dec allows a member named
// twice, its last value stands.
func walkObject(dec *jsontext.Decoder) (map[string]any, error) {
	_, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	object := map[string]any{}
	for dec.PeekKind() != jsontext.KindEndObject {
		token, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		name := token.String()
		object[name], err = walkValue(dec)
		if err != nil {
			return nil, err
		}
	}
	_, err = dec.ReadToken()
	return object, err
}

// walkArray reads the array next in dec.
func walkArray(dec *jsontext.Decoder) ([]any, error) {
	_, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	// few holds the elements of a short array until their number is known, so
	// it is allocated once, at its length.
	var few [8]any
	var many []any
	length := 0
	for dec.PeekKind() != jsontext.KindEndArray {
		element, err := walkValue(dec)
		if err != nil {
			return nil, err
		}
		switch {
		case length < len(few):
			few[length] = element
		case length == len(few):
			many = make([]any, 0, 2*len(few))
			many = append(many, few[:]...)
			many = append(many, element)
		default:
			many = append(many, element)
		}
		length++
	}
	_, err = dec.ReadToken()
	if err != nil {
		return nil, err
	}
	if many != nil {
		return many, nil
	}
	array := make([]any, length)
	copy(array, few[:])
	return array, nil
}
