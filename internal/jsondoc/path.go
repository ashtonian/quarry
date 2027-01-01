package jsondoc

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/decimals"
)

// timestampShape is a UTC RFC 3339 instant with up to nine fractional
// digits — what encoding/json writes for a UTC time.Time.
var timestampShape = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(\.([0-9]{1,9}))?Z$`)

var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ReadDocument is doc, a document column's value in any form
// filter.PathValue takes, as a Document: nil for SQL NULL.
func ReadDocument(doc any) (*Document, error) {
	var data []byte
	switch d := doc.(type) {
	case nil:
		return nil, nil
	case Document:
		document := &d
		return document, nil
	case *Document:
		return d, nil
	case string:
		read, err := DecodeDocumentString(d)
		if err != nil {
			return nil, err
		}
		document := &read
		return document, nil
	case []byte:
		data = d
	case json.RawMessage:
		data = d
	default:
		b, err := coretext.Marshal(d)
		if err != nil {
			err = fmt.Errorf("encode document: %w", err)
			return nil, err
		}
		data = b
	}
	read, err := DecodeDocument(data)
	if err != nil {
		return nil, err
	}
	document := &read
	return document, nil
}

// PathValue is the member at segs, of type t (elem an array's element
// type), as filter.PathValue reads a path field's.
func PathValue(d *Document, segs []string, t, elem core.FieldType) (any, bool, error) {
	i, ok := Path(d, segs)
	if !ok {
		return nil, false, nil
	}
	if t == core.FieldTypeArray {
		arrayValue, dArrayValue, err := d.arrayValue(i, elem)
		return arrayValue, dArrayValue, err
	}
	m, present, err := ReadPathScalar(ScalarAt(d, i), t)
	if err != nil || !present {
		return nil, false, err
	}
	member := BoxedMember(m, t)
	return member, true, nil
}

// arrayValue is entry i's elements of type elem, as arrayMember reads a
// decoded array's.
func (d *Document) arrayValue(i uint32, elem core.FieldType) (any, bool, error) {
	n, _ := Entry(d, i)
	if n.Kind != NodeArray {
		return nil, false, nil
	}
	var out []any
	for e := n.At; e < n.At+n.N; e++ {
		m, present, err := ReadPathScalar(ScalarAt(d, e), elem)
		if err != nil {
			return nil, false, err
		}
		if present {
			out = append(out, BoxedMember(m, elem))
		}
	}
	ok := len(out) > 0
	return out, ok, nil
}

// DecodedPathValue is the member of a document already decoded to generic
// JSON (decodeJSON's form, or encoding/json's without UseNumber) at segs,
// of type t (elem an array's element type).
func DecodedPathValue(root any, segs []string, t, elem core.FieldType) (any, bool, error) {
	v, ok := MemberAt(root, segs)
	if !ok {
		return nil, false, nil
	}
	if t == core.FieldTypeArray {
		member, matched, err := arrayMember(v, elem)
		return member, matched, err
	}
	member, matched, err := pathMember(v, t)
	return member, matched, err
}

// MemberAt is the JSON value at segs below root, a decoded document; ok is
// false when a segment is missing or crosses a non-object.
func MemberAt(root any, segs []string) (any, bool) {
	v := root
	for _, seg := range segs {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok = obj[seg]
		if !ok {
			return nil, false
		}
	}
	return v, true
}

// arrayMember is a JSON array's elements of type elem, absent when it has
// none. An array whose every element is already its value (pathMember) is
// returned as it is, shared with its document, since a filter reads it on
// every row and copying it would allocate there.
func arrayMember(v any, elem core.FieldType) (any, bool, error) {
	items, ok := v.([]any)
	if !ok {
		return nil, false, nil
	}
	// out stays nil while every element so far is held as it is.
	var out []any
	for i, item := range items {
		e, present, err := pathMember(item, elem)
		if err != nil {
			return nil, false, err
		}
		if out == nil && present && e == item {
			continue
		}
		if out == nil {
			out = make([]any, i, len(items))
			copy(out, items[:i])
		}
		if present {
			out = append(out, e)
		}
	}
	if out == nil {
		matched := len(items) > 0 // v holds items; boxing them again would allocate
		return v, matched, nil
	}
	matched := len(out) > 0
	return out, matched, nil
}

// DecodedDocument is doc, a document column's value in any form
// filter.PathValue takes, decoded to generic JSON (decodeJSON): a Document
// decoded on demand, which a reader on a hot path never asks for.
func DecodedDocument(doc any) (any, error) {
	d, held := AsDocument(doc)
	if held {
		document, err := d.decoded(Top(d))
		return document, err
	}
	var text string
	switch d := doc.(type) {
	case nil:
		return nil, nil
	case string:
		text = d
	case []byte:
		text = string(d)
	case json.RawMessage:
		text = string(d)
	default:
		b, err := coretext.Marshal(d)
		if err != nil {
			err = fmt.Errorf("encode document: %w", err)
			return nil, err
		}
		text = string(b)
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, nil
	}
	document, err := decodeJSON(text)
	return document, err
}

// scalarKind is a JSON scalar's kind as a path reads it.
type scalarKind uint8

const (
	scalarOther scalarKind = iota
	scalarString
	scalarNumber
	scalarBool
)

// Scalar is a document member as a path's type reads it: a string's
// text, a number member's canonical decimal text (decimals.Number), a
// boolean. A number beyond a decimal's digits, an object, an array and null
// are scalarOther, no member of any path type.
type Scalar struct {
	kind scalarKind
	text string
	b    bool
}

// ScalarOf is v, a member of a decoded document, as a Scalar.
func ScalarOf(v any) Scalar {
	var s Scalar
	switch x := v.(type) {
	case string:
		s.kind, s.text = scalarString, x
	case bool:
		s.kind, s.b = scalarBool, x
	default:
		if !corevalue.IsNumber(v) {
			break
		}
		text, ok := decimals.Number(v)
		if ok {
			s.kind, s.text = scalarNumber, text
		}
	}
	return s
}

// ScalarAt is entry i as a Scalar.
func ScalarAt(d *Document, i uint32) Scalar {
	var s Scalar
	n, ok := Entry(d, i)
	if !ok {
		return s
	}
	switch n.Kind {
	case nodeString:
		s.kind, s.text = scalarString, d.str(n)
	case nodeTrue, nodeFalse:
		s.kind, s.b = scalarBool, n.Kind == nodeTrue
	case nodeNumber:
		if n.flags&numberDecimal != 0 {
			s.kind, s.text = scalarNumber, d.str(n)
		}
	}
	return s
}

// BoxedMember is m, a member read as a path of type t reads it
// (ReadPathScalar), as filtermem.Row's domain holds it: a number member as its
// canonical decimal text, a json.Number; a boolean; any other as its text.
func BoxedMember(m corevalue.Scalar, t core.FieldType) any {
	switch t {
	case core.FieldTypeBool:
		ok := m.Bool()
		return ok
	case core.FieldTypeInt, core.FieldTypeFloat:
		member := json.Number(m.Text())
		return member
	}
	member := m.Text()
	return member
}

// ReadPathScalar is s read as a path of type t reads it, as the Scalar it
// compares as (corevalue.CompareScalars) in its member type: a number
// member's canonical decimal text as a decimal, the text of a
// string, a UUID (lower-case) or a timestamp (corevalue.TimestampLayout), a
// boolean. present is false when s holds no value of t.
func ReadPathScalar(s Scalar, t core.FieldType) (m corevalue.Scalar, present bool, err error) {
	switch t {
	case core.FieldTypeString:
		m = corevalue.TextScalar(s.text)
		present = s.kind == scalarString
		return m, present, nil
	case core.FieldTypeInt, core.FieldTypeFloat:
		m = corevalue.DecimalScalar(s.text)
		present = s.kind == scalarNumber
		return m, present, nil
	case core.FieldTypeDecimal:
		switch s.kind {
		case scalarNumber:
			m = corevalue.DecimalScalar(s.text)
			return m, true, nil
		case scalarString:
			text, ok := decimals.StringMember(s.text)
			m = corevalue.DecimalScalar(text)
			return m, ok, nil
		}
		return corevalue.Scalar{}, false, nil
	case core.FieldTypeBool:
		m = corevalue.BoolScalar(s.b)
		present = s.kind == scalarBool
		return m, present, nil
	case core.FieldTypeTimestamp:
		if s.kind != scalarString {
			return corevalue.Scalar{}, false, nil
		}
		text, ok := canonicalTimestamp(s.text)
		m = corevalue.TextScalar(text)
		return m, ok, nil
	case core.FieldTypeUUID:
		if s.kind != scalarString {
			return corevalue.Scalar{}, false, nil
		}
		text := asciiLower(s.text)
		m = corevalue.TextScalar(text)
		present = uuidShape.MatchString(text)
		return m, present, nil
	}
	err = fmt.Errorf("path type %s is not supported", t)
	return corevalue.Scalar{}, false, err
}

// pathMember is document member v read as a path of type t, in the domain
// filtermem.Row describes, and false when it holds no value of t. A member
// already in its canonical form is returned as the value it is, since a
// filter reads it on every row and boxing it again would allocate there.
func pathMember(v any, t core.FieldType) (any, bool, error) {
	m, present, err := ReadPathScalar(ScalarOf(v), t)
	if err != nil || !present {
		return nil, false, err
	}
	switch t {
	case core.FieldTypeBool:
		ok := m.Bool()
		return ok, true, nil
	case core.FieldTypeInt, core.FieldTypeFloat:
		value := heldAs[json.Number](v, m.Text())
		return value, true, nil
	}
	value := heldAs[string](v, m.Text())
	return value, true, nil
}

// heldAs is v itself when it already holds text as a T, and text as a T
// otherwise.
func heldAs[T ~string](v any, text string) any {
	held, ok := v.(T)
	if ok && string(held) == text {
		return v
	}
	t := T(text)
	return t
}

// canonicalTimestamp pads s, a UTC RFC 3339 member's text, to nine
// fractional digits — corevalue.TimestampLayout — so instants compare as
// text; another shape is absent. Text with nine fractional digits already is
// returned as it is.
func canonicalTimestamp(s string) (string, bool) {
	const canonicalWidth = len("2006-01-02T15:04:05.000000000Z")
	if len(s) == canonicalWidth && timestampShape.MatchString(s) {
		return s, true
	}
	m := timestampShape.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	text := m[1] + "." + (m[3] + "000000000")[:9] + "Z"
	return text, true
}

// asciiLower folds ASCII letters only, as SQLite's lower() does.
func asciiLower(s string) string {
	if !strings.ContainsFunc(s, isASCIIUpper) {
		return s
	}
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	lower := string(b)
	return lower
}

func isASCIIUpper(r rune) bool {
	ok := 'A' <= r && r <= 'Z'
	return ok
}
