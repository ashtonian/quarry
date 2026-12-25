package engine

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
)

// The members a Row writes after its item's (Row.MarshalJSONTo), named as
// a page names the same maps but for a path's, whose owners are rows the
// row expands and not the row itself; Define refuses them as members of T's
// (checkRowMembers).
const (
	RowRelationsMember     = "_relations"
	RowTruncatedMember     = "_truncated"
	RowPathRelationsMember = "_path_relations"
	RowPathTruncatedMember = "_path_truncated"
	RowExpandedMember      = "_expanded"
)

// CopyMembers writes the object dec holds to enc but for its closing
// brace: its opening brace, then each member's name and value as read.
func CopyMembers(enc *jsontext.Encoder, dec *jsontext.Decoder) error {
	start, err := dec.ReadToken()
	if err != nil {
		return err
	}
	err = enc.WriteToken(start)
	if err != nil {
		return err
	}
	var (
		name  jsontext.Token
		value jsontext.Value
	)
	for dec.PeekKind() != '}' {
		name, err = dec.ReadToken()
		if err != nil {
			return err
		}
		err = enc.WriteToken(name)
		if err != nil {
			return err
		}
		value, err = dec.ReadValue()
		if err != nil {
			return err
		}
		err = enc.WriteValue(value)
		if err != nil {
			return err
		}
	}
	return nil
}

// WriteMember writes the member name with value to enc, unless value is
// empty (size zero).
func WriteMember(enc *jsontext.Encoder, name string, value any, size int) error {
	if size == 0 {
		return nil
	}
	err := enc.WriteToken(jsontext.String(name))
	if err != nil {
		return err
	}
	err = jsonv2.MarshalEncode(enc, value)
	return err
}

// checkRowMembers refuses a field of t that encoding/json writes under a
// member a Row writes after its item's, so a get's row never holds a
// member twice.
func checkRowMembers(t reflect.Type) error {
	encoded, err := core.JSONFieldsOf(t)
	if err != nil {
		err = fmt.Errorf("reading the JSON member names of %s: %w", gowalker.TypeText(t), err)
		return err
	}
	for _, member := range []string{RowRelationsMember, RowTruncatedMember, RowPathRelationsMember, RowPathTruncatedMember, RowExpandedMember} {
		f, ok := encoded.External(member)
		if ok {
			err = fmt.Errorf("field %s encodes as member %q, which a get's row (Row) carries its related keys and rows in", f.GoName(), member)
			return err
		}
	}
	return nil
}
