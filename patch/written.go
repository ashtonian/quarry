package patch

import (
	"encoding"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/coretext"
)

// A whole write of a typed document stores what the document's type writes of
// it: decoded into the type and encoded again, a member left out holds its
// zero value, one the type omits is gone, and a number has its type's one
// spelling. The type's compiled rules (documentRules) give that document
// straight from the decoded one. Three things take the round trip itself: a
// value within the document whose type codes itself, for that value alone
// (writing.ownForm); a document the type refuses, whose error the decode
// words (normalizeTyped); and a document that holds by value one whose
// pointer alone encodes it (encodedByPointer), since whether encoding/json
// calls that depends on all that holds it.

// form is how encoding/json writes the values of a Go type.
type form int8

const (
	// formOwn is the form of a type whose document only coding it tells: one
	// with methods of its own, bytes, or a kind JSON has no value for.
	formOwn form = iota
	// formOpen is an interface's, which holds any document as it is.
	formOpen
	formText
	formFlag
	formInteger
	formUnsigned
	formFloat
	// formMembers is a struct's, formEntries a map's with text for its keys,
	// and formElements a list's.
	formMembers
	formEntries
	formElements
)

// writing is how a value of one Go type is written within a document: t, its
// pointers stripped, in form. pointer reports a type declared as a pointer.
type writing struct {
	t       reflect.Type
	form    form
	pointer bool
}

// addressed reports a type held by value that its pointer alone encodes.
func (w writing) addressed() bool {
	addressed := w.t != nil && !w.pointer && encodedByPointer(w.t)
	return addressed
}

// writingOf is how t's values are written.
func writingOf(t reflect.Type) writing {
	held := derefType(t)
	w := writing{t: held, form: formOf(held), pointer: held != t}
	return w
}

// formOf is the form of t, no pointer.
func formOf(t reflect.Type) form {
	number := reflect.TypeFor[json.Number]()
	if t == number || core.CustomJSON(t) || codesText(t) {
		return formOwn
	}
	kind := t.Kind()
	switch kind {
	case reflect.Interface:
		methods := t.NumMethod()
		if methods == 0 {
			return formOpen
		}
	case reflect.String:
		return formText
	case reflect.Bool:
		return formFlag
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return formInteger
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return formUnsigned
	case reflect.Float32, reflect.Float64:
		return formFloat
	case reflect.Struct:
		return formMembers
	case reflect.Map:
		key := t.Key()
		keyKind := key.Kind()
		if keyKind == reflect.String && !core.CustomJSON(key) && !codesText(key) {
			return formEntries
		}
	case reflect.Slice, reflect.Array:
		elem := t.Elem().Kind()
		if elem != reflect.Uint8 {
			return formElements
		}
	}
	return formOwn
}

// encodedByPointer reports a type that encodes itself through its pointer
// alone. encoding/json calls such a method only where it can take the value's
// address, which it cannot of a map's value or anything that holds by value.
func encodedByPointer(t reflect.Type) bool {
	pointer := reflect.PointerTo(t)
	for _, method := range []reflect.Type{
		reflect.TypeFor[json.Marshaler](), reflect.TypeFor[jsonv2.MarshalerTo](), reflect.TypeFor[encoding.TextMarshaler](), reflect.TypeFor[encoding.TextAppender](),
	} {
		if pointer.Implements(method) && !t.Implements(method) {
			return true
		}
	}
	return false
}

// codesText reports a type encoding/json writes or reads as the text its own
// methods give, on the value or its pointer.
func codesText(t reflect.Type) bool {
	pointer := reflect.PointerTo(t)
	for _, method := range []reflect.Type{
		reflect.TypeFor[encoding.TextMarshaler](), reflect.TypeFor[encoding.TextAppender](), reflect.TypeFor[encoding.TextUnmarshaler](),
	} {
		if t.Implements(method) || pointer.Implements(method) {
			return true
		}
	}
	return false
}

// written is a value as its type writes it: its document, and whether the Go
// value is empty, as omitempty leaves one out, or its type's zero, as
// omitzero does.
type written struct {
	document    any
	empty, zero bool
}

// of is v, a value within a decoded document under depth levels of it, as w's
// type, of rules, writes it. It is false where the type does not take v, and
// for a document nested past maxDocumentDepth, which JSON does not hold.
func (w writing) of(rules *documentRules, v any, depth int) (written, bool) {
	v, ok := decodedValue(v)
	if !ok {
		return written{}, false
	}
	if v == nil && w.pointer {
		nilPointer := written{empty: true, zero: true}
		return nilPointer, true
	}
	value, ok := w.held(rules, v, depth)
	if w.pointer {
		value.empty, value.zero = false, false
	}
	return value, ok
}

// decodedValue is v as a decoded document holds it: v itself, or what a Go
// value within the document encodes as. It is false for one that does not
// encode.
func decodedValue(v any) (any, bool) {
	switch held := v.(type) {
	case nil, string, bool, json.Number:
		return v, true
	case map[string]any:
		if held != nil {
			return v, true
		}
	case []any:
		if held != nil {
			return v, true
		}
	}
	document, err := documentOf(v)
	if err != nil {
		return nil, false
	}
	return document, true
}

// held is of for a decoded value of what w's type holds, behind its pointer
// where it is one.
func (w writing) held(rules *documentRules, v any, depth int) (written, bool) {
	if w.form == formOwn {
		own, ok := w.ownForm(v, depth)
		return own, ok
	}
	switch held := v.(type) {
	case nil:
		value, ok := w.ofNull(rules, depth)
		return value, ok
	case string:
		takes := w.form == formText || w.form == formOpen
		ok := takes && utf8.ValidString(held)
		blank := w.form == formText && held == ""
		text := written{document: v, empty: blank, zero: blank}
		return text, ok
	case bool:
		takes := w.form == formFlag || w.form == formOpen
		unset := w.form == formFlag && !held
		flag := written{document: v, empty: unset, zero: unset}
		return flag, takes
	case json.Number:
		value, ok := w.ofNumber(held)
		return value, ok
	case map[string]any:
		value, ok := w.ofObject(rules, held, depth)
		return value, ok
	case []any:
		value, ok := w.ofList(rules, held, depth)
		return value, ok
	}
	return written{}, false
}

// ofNull is a JSON null as w's type, no pointer, writes it: its nil where it
// has one, and the zero value a decode leaves it where it has none.
func (w writing) ofNull(rules *documentRules, depth int) (written, bool) {
	zero := written{empty: true, zero: true}
	switch w.form {
	case formText:
		zero.document = ""
	case formFlag:
		zero.document = false
	case formInteger, formUnsigned, formFloat:
		zero.document = json.Number("0")
	case formMembers:
		value, ok := rules.object(map[string]any{}, depth)
		return value, ok
	case formElements:
		kind := w.t.Kind()
		if kind != reflect.Array {
			break
		}
		value, ok := w.ofList(rules, make([]any, w.t.Len()), depth)
		return value, ok
	}
	return zero, true
}

// ofNumber is n as w's type writes it: the digits of an integer, and the
// shortest text that reads back as a float.
func (w writing) ofNumber(n json.Number) (written, bool) {
	if n == "" {
		n = "0" // as encoding/json writes it
	}
	text := string(n)
	_, scanned := coretext.ScanNumber(text)
	if !scanned {
		return written{}, false
	}
	var spelled string
	var unset bool
	switch w.form {
	case formOpen:
		open := written{document: n}
		return open, true
	case formInteger:
		value, err := strconv.ParseInt(text, 10, w.t.Bits())
		if err != nil {
			return written{}, false
		}
		spelled, unset = text, value == 0
		if unset {
			spelled = "0" // -0
		}
	case formUnsigned:
		value, err := strconv.ParseUint(text, 10, w.t.Bits())
		if err != nil {
			return written{}, false
		}
		spelled, unset = text, value == 0
	case formFloat:
		bits := w.t.Bits()
		value, err := strconv.ParseFloat(text, bits)
		if err != nil {
			return written{}, false
		}
		var digits [32]byte
		spelled, unset = string(coretext.AppendFloat(digits[:0], value, bits)), value == 0
	default:
		return written{}, false
	}
	number := written{document: json.Number(spelled), empty: unset, zero: unset}
	return number, true
}

// ofObject is members as w's type, a struct or a map, writes them.
func (w writing) ofObject(rules *documentRules, members map[string]any, depth int) (written, bool) {
	if w.form == formMembers {
		value, ok := rules.object(members, depth)
		return value, ok
	}
	entry, entryRules, holds := w.content(rules, formEntries)
	if !holds || depth == maxDocumentDepth {
		return written{}, false
	}
	out := make(map[string]any, len(members))
	for name, v := range members {
		value, ok := entry.of(entryRules, v, depth+1)
		if !ok || !utf8.ValidString(name) {
			return written{}, false
		}
		out[name] = value.document
	}
	empty := w.form == formEntries && len(members) == 0
	entries := written{document: out, empty: empty}
	return entries, true
}

// ofList is elements as w's type, a list, writes them. A fixed-size array
// takes its own number of them.
func (w writing) ofList(rules *documentRules, elements []any, depth int) (written, bool) {
	element, elementRules, holds := w.content(rules, formElements)
	if !holds || depth == maxDocumentDepth {
		return written{}, false
	}
	fixed := w.t.Kind() == reflect.Array
	if fixed {
		length := w.t.Len()
		if len(elements) != length {
			return written{}, false
		}
	}
	out := make([]any, len(elements))
	zero := fixed
	for i, v := range elements {
		value, ok := element.of(elementRules, v, depth+1)
		if !ok {
			return written{}, false
		}
		out[i] = value.document
		zero = zero && value.zero
	}
	empty := w.form == formElements && len(elements) == 0
	list := written{document: out, empty: empty, zero: zero}
	return list, true
}

// content is how what w's type holds is written, as a container of kind
// container, and its rules: an interface's holds what the interface does. It
// is false for a type that is no such container.
func (w writing) content(rules *documentRules, container form) (writing, *documentRules, bool) {
	if w.form == formOpen {
		open := writing{t: w.t, form: formOpen}
		return open, nil, true
	}
	if w.form != container || rules == nil {
		return writing{}, nil, false
	}
	return rules.element, rules.elem, true
}

// ownForm is v decoded as w's type, which codes itself, and encoded again,
// under depth levels of the document it is part of.
func (w writing) ownForm(v any, depth int) (written, bool) {
	decoded, err := decodeTyped(w.t, v)
	if err != nil {
		return written{}, false
	}
	document, err := documentOf(decoded.Interface())
	if err != nil || !nestsUnder(document, depth) {
		return written{}, false
	}
	value := decoded.Elem()
	own := written{document: document, empty: emptyValue(value), zero: value.IsZero()}
	return own, true
}

// nestsUnder reports whether document, as a type writes it under depth levels,
// is one JSON holds: what a type writes can nest deeper than what it was sent.
func nestsUnder(document any, depth int) bool {
	within, err := documentWithin(document, maxDocumentDepth-depth)
	if err != nil {
		return false
	}
	return within
}

// object is sent, the members a document names, as the rules' struct writes
// them: each as its field does, and one left out as the field's zero value.
func (rules *documentRules) object(sent map[string]any, depth int) (written, bool) {
	if depth == maxDocumentDepth {
		return written{}, false
	}
	allocated := rules.allocated(sent)
	out := make(map[string]any, len(rules.ordered))
	named := 0
	zero := !slices.Contains(allocated, true)
	for _, m := range rules.ordered {
		v, present := sent[m.name]
		if present {
			named++
			value, omitted, ok := m.write(v, depth+1)
			if !ok {
				return written{}, false
			}
			zero = zero && value.zero
			if !omitted {
				out[m.name] = value.document
			}
			continue
		}
		if m.behindNil(allocated) {
			continue
		}
		if m.unwritten || !nestsUnder(m.zero, depth+1) {
			return written{}, false
		}
		if !m.zeroOmitted {
			out[m.name] = copiedValue(m.zero)
		}
	}
	if named < len(sent) {
		return written{}, false // a member no field takes by that name
	}
	object := written{document: out, zero: zero}
	return object, true
}

// allocated reports which of the struct's embedded pointers decoding sent
// allocates: those a member sent is promoted through.
func (rules *documentRules) allocated(sent map[string]any) []bool {
	if rules.embedded == 0 {
		return nil
	}
	allocated := make([]bool, rules.embedded)
	for name := range sent {
		m, named := rules.members[name]
		if !named {
			continue
		}
		for _, pointer := range m.through {
			allocated[pointer] = true
		}
	}
	return allocated
}

// behindNil reports a member promoted through an embedded pointer that is
// nil, which encoding/json leaves out.
func (m *memberRule) behindNil(allocated []bool) bool {
	for _, pointer := range m.through {
		if !allocated[pointer] {
			return true
		}
	}
	return false
}

// write is v, a value a document gives m under depth levels of it, as m's
// struct writes it, and whether the struct leaves it out. ok is false where
// m does not take v.
func (m *memberRule) write(v any, depth int) (value written, omitted, ok bool) {
	err := m.field.CheckWritable()
	if m.addressed || err != nil {
		return written{}, false, false
	}
	switch m.tagged {
	case taggedQuoted:
		value, ok = m.quoted(v, depth)
		if ok {
			break
		}
		value, omitted, ok = m.ownForm(v, depth)
		return value, omitted, ok
	case taggedOwn:
		value, omitted, ok = m.ownForm(v, depth)
		return value, omitted, ok
	default:
		value, ok = m.writing.of(m.doc, v, depth)
	}
	omitted = (m.omitsEmpty && value.empty) || (m.omitsZero && value.zero)
	return value, omitted, ok
}

// quoted is v, the text of a number or a boolean, as m writes it where its
// string option quotes it. It is false for any other value, which only
// coding m tells.
func (m *memberRule) quoted(v any, depth int) (written, bool) {
	text, ok := v.(string)
	if !ok || text == "" {
		return written{}, false
	}
	var unquoted any = json.Number(text)
	if text == "true" || text == "false" {
		unquoted = text == "true"
	}
	value, ok := m.writing.of(nil, unquoted, depth)
	switch document := value.document.(type) {
	case json.Number:
		value.document = string(document)
	case bool:
		value.document = strconv.FormatBool(document)
	}
	return value, ok
}

// ownForm is v decoded as a member tagged as m is and encoded again, under
// depth levels of the document it is part of.
func (m *memberRule) ownForm(v any, depth int) (value written, omitted, ok bool) {
	wrapper := memberWrapper(m.t, m.field.Tags().FieldNameOptions)
	decoded, err := decodeTyped(wrapper, map[string]any{wrappedMember: v})
	if err != nil {
		return written{}, false, false
	}
	document, err := documentOf(decoded.Interface())
	if err != nil {
		return written{}, false, false
	}
	members, _ := document.(map[string]any)
	member, kept := members[wrappedMember]
	omitted = !kept
	if !nestsUnder(member, depth) {
		return written{}, false, false
	}
	value = written{document: member, zero: decoded.Elem().Field(0).IsZero()}
	return value, omitted, true
}

// written is value, or no value where present is false, as m's struct writes
// it, and false where the struct leaves m out.
func (m *memberRule) written(value any, present bool) (any, bool, error) {
	document, kept, ok := m.byRules(value, present)
	if ok {
		return document, kept, nil
	}
	document, kept, err := writtenMember(m.t, m.field.Tags().FieldNameOptions, value, present, false)
	return document, kept, err
}

// byRules is written where m takes the value, and ok is false where it does
// not, or has none to write.
func (m *memberRule) byRules(value any, present bool) (document any, kept, ok bool) {
	if !present {
		document = copiedValue(m.zero)
		kept = !m.zeroOmitted
		ok = !m.unwritten
		return document, kept, ok
	}
	member, omitted, ok := m.write(value, 1)
	kept = !omitted
	return member.document, kept, ok
}

// tagging is what a member's tag options ask of how its value is written.
type tagging int8

const (
	taggedPlain tagging = iota
	// taggedQuoted is a scalar the string option quotes.
	taggedQuoted
	// taggedOwn is a member whose options only encoding/json applies: one it
	// reads that quarry does not, the string option of a type that is no
	// scalar, and omitzero of a type with an IsZero of its own.
	taggedOwn
)

// taggingOf is what field f's options ask.
func taggingOf(f *core.Field) tagging {
	_, judges := reflect.PointerTo(f.Type()).MethodByName("IsZero")
	if judges && f.HasFieldNameOption(jsonOmitZero) {
		return taggedOwn
	}
	tagged := taggedPlain
	for option := range strings.SplitSeq(f.Tags().FieldNameOptions, ",") {
		switch option {
		case "", jsonOmitEmpty, jsonOmitZero:
		case jsonString:
			if !f.Quoted() {
				return taggedOwn
			}
			tagged = taggedQuoted
		default:
			return taggedOwn
		}
	}
	return tagged
}

// writtenByRules is v as t, a struct or a map, writes it, by t's rules. It is
// false where its rules do not tell: for a type that codes itself or is a
// database value, and for a value t refuses.
func writtenByRules(t reflect.Type, v any) (any, bool) {
	rules, err := rulesOf(t)
	if err != nil || rules == nil || rules.self.form == formOwn || rules.valuer || rules.addressed {
		return nil, false
	}
	value, ok := rules.self.of(rules, v, 0)
	if !ok {
		return nil, false
	}
	return value.document, true
}
