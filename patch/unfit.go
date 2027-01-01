package patch

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/jsonkeys"
	"github.com/ashtonian/quarry/quarryerr"
)

// misfit is one value of a document that the document's Go type does not
// take: a member no field of its struct takes, a key its map does not
// decode, or a value of another JSON type than its member's.
type misfit struct {
	// below is the value's JSON Pointer below the document decoded, empty
	// for the document itself.
	below  string
	reason string
	// cause is the decoder's refusal of the value, nil for a member or a key
	// the type does not take.
	cause error
}

func (m *misfit) Error() string { return m.reason }

func (m *misfit) Unwrap() error { return m.cause }

// unfitError is the refusal of a document that does not decode into its Go
// type, as each value in it the type does not take (misfitsOf), by its
// pointer below the document: a client reads the member it sent and where,
// never the name of a Go type, which is no part of the API. Where nothing
// in the document accounts for the decoder's refusal, it is that refusal,
// of the document itself.
//
// The pointers are below the document decoded. What holds that document as
// a member moves them with it (under, inside), and a failure made of an
// unfitError that another error's words wrap is placed by those words.
type unfitError struct {
	misfits []*misfit
}

func (e *unfitError) Error() string {
	parts := make([]string, len(e.misfits))
	for i, m := range e.misfits {
		parts[i] = m.reason
		if m.below != "" {
			parts[i] = m.reason + " at " + m.below
		}
	}
	text := strings.Join(parts, "; ")
	return text
}

// Unwrap is each misfit, which holds the decoder's refusal of its value.
func (e *unfitError) Unwrap() []error {
	causes := make([]error, len(e.misfits))
	for i, m := range e.misfits {
		causes[i] = m
	}
	return causes
}

// newUnfitError is the refusal of data, a document a decode into t refused
// as cause says.
func newUnfitError(t reflect.Type, data []byte, cause error) *unfitError {
	var document any
	err := decodeJSONDocument(data, &document)
	var misfits []*misfit
	if err == nil {
		misfits = misfitsOf(t, document)
	}
	if len(misfits) == 0 {
		misfits = []*misfit{{reason: decodeRefusal(cause), cause: cause}}
	}
	unfit := &unfitError{misfits: misfits}
	return unfit
}

// misfitValue is the refusal, for reason, of a value itself: what holds it
// as a member or an element places it (withinMember, withinElement).
func misfitValue(reason string) *unfitError {
	unfit := &unfitError{misfits: []*misfit{{reason: reason}}}
	return unfit
}

// unknownMember is the refusal of member name of an object, which its type
// declares no member for.
func unknownMember(name string) *unfitError {
	unfit := &unfitError{misfits: []*misfit{{below: core.FormatPointer(name), reason: unknownMemberReason(name)}}}
	return unfit
}

func unknownMemberReason(name string) string {
	reason := fmt.Sprintf("unknown member %q", name)
	return reason
}

// unknownMemberBelow is the refusal, for reason, of the member at tokens
// below a field, which a path names and the field's type declares none
// for.
func unknownMemberBelow(tokens []string, reason string) *unfitError {
	unfit := &unfitError{misfits: []*misfit{{below: core.FormatPointer(tokens...), reason: reason}}}
	return unfit
}

// unknownKey is the refusal of member name of an object that is a map
// whose key type t does not decode it.
func unknownKey(t reflect.Type, name string) *unfitError {
	unfit := &unfitError{misfits: []*misfit{{below: core.FormatPointer(name), reason: unknownKeyReason(t, name)}}}
	return unfit
}

// misnamedMember is the refusal of member name of a merge patch's object
// into a struct of rules, which names no member exactly: a merge names a
// member as its type writes it, where a decode also takes the name in
// another case.
func misnamedMember(rules *documentRules, name string) *unfitError {
	unfit := unknownMember(name)
	declared := rules.decoded(name)
	if declared != nil && !declared.field.Hidden() {
		unfit.misfits[0].reason = fmt.Sprintf("%s: the member is named %q", unknownMemberReason(name), declared.name)
	}
	return unfit
}

// unfitOf is err where it is an unfitError itself, whose pointers are below
// the value err refuses; false for one another error's words wrap.
func unfitOf(err error) (*unfitError, bool) {
	unfit, itself := err.(*unfitError) //nolint:errorlint // one that other words wrap is placed by them, not by its pointers
	return unfit, itself
}

// under is e as the refusal of the value that holds e's document as its
// member token.
func (e *unfitError) under(token string) *unfitError {
	prefix := core.FormatPointer(token)
	moved := make([]*misfit, len(e.misfits))
	for i, m := range e.misfits {
		moved[i] = &misfit{below: prefix + m.below, reason: m.reason, cause: m.cause}
	}
	unfit := &unfitError{misfits: moved}
	return unfit
}

// inside is e as the refusal of the one member e's document holds, where
// that document only wraps the member so that its tag options apply
// (memberWrapper, checkMemberFits).
func (e *unfitError) inside() *unfitError {
	moved := make([]*misfit, len(e.misfits))
	for i, m := range e.misfits {
		tokens, err := core.ParsePointer(m.below)
		below := m.below
		if err == nil && len(tokens) > 0 {
			below = core.FormatPointer(tokens[1:]...)
		}
		moved[i] = &misfit{below: below, reason: m.reason, cause: m.cause}
	}
	unfit := &unfitError{misfits: moved}
	return unfit
}

// failures are e's misfits as an operation's: each E2077, at its pointer
// below the operation's path.
func (e *unfitError) failures() []stepFailure {
	failures := make([]stepFailure, len(e.misfits))
	for i, m := range e.misfits {
		failures[i] = stepFailure{code: quarryerr.CodePatchValueInvalid, cause: m, below: m.below}
	}
	return failures
}

// withinMember is err, the failure of the value an object holds as member
// key, which a request names name: an unfitError moved below the member,
// and any other error named by it.
func withinMember(name, key string, err error) error {
	unfit, located := unfitOf(err)
	if located {
		moved := unfit.under(key)
		return moved
	}
	named := fmt.Errorf("member %q: %w", name, err)
	return named
}

// withinElement is err, the failure of element i of a list, as withinMember
// is a member's.
func withinElement(i int, err error) error {
	unfit, located := unfitOf(err)
	if located {
		moved := unfit.under(strconv.Itoa(i))
		return moved
	}
	named := fmt.Errorf("element %d: %w", i, err)
	return named
}

// decodeStrict decodes data into dst as a write's value is decoded into its
// Go type: numbers kept as written, and a member no field takes refused.
func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	err := dec.Decode(dst)
	return err
}

// misfitsOf are the values of document, decoded JSON, that a decode into t
// refuses, an object's members in name order and a list's elements in
// theirs: every one, where the decoder stops at the first. A struct's, a
// map's and a list's members are judged one by one, by the rules the
// document's type compiles to (rulesOf), and every other value by decoding
// it alone, so encoding/json stays the judge of what fits.
func misfitsOf(t reflect.Type, document any) []*misfit {
	finder := &misfitFinder{}
	finder.value(t, document, 0, nil)
	return finder.found
}

type misfitFinder struct {
	found []*misfit
}

func (f *misfitFinder) add(at []string, cause error, reason string) {
	f.found = append(f.found, &misfit{below: core.FormatPointer(at...), reason: reason, cause: cause})
}

// value judges v, the value at at, depth levels below the document, as one
// of type t.
func (f *misfitFinder) value(t reflect.Type, v any, depth int, at []string) {
	if depth > maxDocumentDepth {
		// Nothing decodes deeper.
		return
	}
	held := derefType(t)
	rules, err := rulesOf(held)
	if err != nil || rules == nil {
		f.leaf(t, v, at)
		return
	}
	obj, object := v.(map[string]any)
	items, list := v.([]any)
	switch {
	case object && rules.kind == reflect.Struct:
		f.object(rules, obj, depth, at)
	case object && rules.kind == reflect.Map:
		f.entries(held, rules, obj, depth, at)
	case list && rules.kind == reflect.Slice:
		f.list(rules, items, depth, at)
	case list && rules.kind == reflect.Array:
		kept := f.length(rules, items, at)
		f.list(rules, kept, depth, at)
	default:
		f.leaf(t, v, at)
	}
}

// length judges items as the elements of a fixed-size array of the rules,
// which a decode cuts or fills to its length, refusing neither, and is the
// elements the decode reads: none past the array's length.
func (f *misfitFinder) length(rules *documentRules, items []any, at []string) []any {
	if len(items) != rules.length {
		f.add(at, nil, arrayLengthReason(rules.length, len(items)))
	}
	kept := items[:min(len(items), rules.length)]
	return kept
}

// lengths judges the fixed-size arrays within v alone, a document that
// decodes into the rules' type: the one value a type does not take that
// its decode does not refuse. It reads only the members that hold an array
// (documentRules.sized), named as encoding/json matches a member and placed
// and ordered as object places one.
func (f *misfitFinder) lengths(rules *documentRules, v any, depth int, at []string) {
	if rules == nil || !rules.sized || depth > maxDocumentDepth {
		return
	}
	obj, object := v.(map[string]any)
	items, list := v.([]any)
	switch {
	case object && rules.kind == reflect.Struct:
		sent := rules.sent(obj)
		for i, s := range sent {
			// A member sent twice is the decode's to refuse (object).
			if s.member != nil && !sentTwice(sent, i) {
				f.lengths(s.member.doc, obj[s.name], depth+1, append(slices.Clip(at), s.member.name))
			}
		}
	case object && rules.kind == reflect.Map:
		for _, name := range slices.Sorted(maps.Keys(obj)) {
			f.lengths(rules.elem, obj[name], depth+1, append(slices.Clip(at), name))
		}
	case list && (rules.kind == reflect.Slice || rules.kind == reflect.Array):
		if rules.kind == reflect.Array {
			items = f.length(rules, items, at)
		}
		for i, item := range items {
			f.lengths(rules.elem, item, depth+1, append(slices.Clip(at), strconv.Itoa(i)))
		}
	}
}

// holdsFixedArray reports whether a document of type t holds a fixed-size
// array at any depth, decided once for the type with its rules (rulesOf).
func holdsFixedArray(t reflect.Type) bool {
	rules, err := rulesOf(t)
	holds := err == nil && rules != nil && rules.sized
	return holds
}

// checkArrayLengths refuses document, which decodes into t, where it
// holds a fixed-size array of another length than its type's, which the
// decode would store cut or filled: an unfitError of every value in it t
// does not take (misfitsOf), so that a member sent twice beside such an
// array is refused with it, as a client that checks the write refuses
// both.
func checkArrayLengths(t reflect.Type, document any) error {
	rules, err := rulesOf(t)
	if err != nil {
		return err
	}
	finder := &misfitFinder{}
	finder.lengths(rules, document, 0, nil)
	if len(finder.found) == 0 {
		return nil
	}
	unfit := &unfitError{misfits: misfitsOf(t, document)}
	return unfit
}

// arrayLengthReason is why got elements are no value of a fixed-size array
// of want.
func arrayLengthReason(want, got int) string {
	reason := fmt.Sprintf("expected exactly %d elements, got %d", want, got)
	return reason
}

// object judges obj as a struct of the rules: each member by the field
// encoding/json decodes it into, placed by the name its type declares and
// in those names' order (documentRules.sent), as a member left out or one
// that breaks a constraint is, whatever case it was sent in. A member sent
// twice is refused once, at the member, and neither value is judged.
func (f *misfitFinder) object(rules *documentRules, obj map[string]any, depth int, at []string) {
	sent := rules.sent(obj)
	for i, s := range sent {
		name, member := s.name, s.member
		if member == nil || member.field.Hidden() {
			f.add(append(slices.Clip(at), name), nil, unknownMemberReason(name))
			continue
		}
		below := append(slices.Clip(at), member.name)
		if sentTwice(sent, i) {
			first := i == 0 || sent[i-1].member != member
			if first {
				f.add(below, nil, sentTwiceReason(sent, i))
			}
			continue
		}
		if member.field.Quoted() {
			f.quoted(member, obj[name], below)
			continue
		}
		f.value(member.t, obj[name], depth+1, below)
	}
}

// sentTwiceReason is why the member sent[i] names is refused, the first of
// the names the object sends it under: each of them.
func sentTwiceReason(sent []sentMember, i int) string {
	member := sent[i].member
	var names []string
	for _, s := range sent[i:] {
		if s.member != member {
			break
		}
		names = append(names, strconv.Quote(s.name))
	}
	reason := fmt.Sprintf("member %q is sent more than once, as %s", member.name, strings.Join(names, " and "))
	return reason
}

// entries judges obj as a map of type t: each member's name as a key, then
// its value.
func (f *misfitFinder) entries(t reflect.Type, rules *documentRules, obj map[string]any, depth int, at []string) {
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		below := append(slices.Clip(at), name)
		_, _, err := jsonkeys.CanonicalMapKey(t.Key(), name)
		if err != nil {
			f.add(below, nil, unknownKeyReason(t.Key(), name))
			continue
		}
		f.value(rules.elemType, obj[name], depth+1, below)
	}
}

func (f *misfitFinder) list(rules *documentRules, items []any, depth int, at []string) {
	for i, item := range items {
		f.value(rules.elemType, item, depth+1, append(slices.Clip(at), strconv.Itoa(i)))
	}
}

// leaf judges v as a value of type t that holds no member with rules of its
// own, by decoding it alone.
func (f *misfitFinder) leaf(t reflect.Type, v any, at []string) {
	data, err := encodeJSON(v)
	if err != nil {
		return
	}
	err = decodeStrict(data, reflect.New(t).Interface())
	if err == nil {
		return
	}
	reason := decodeRefusal(err)
	_, isText := v.(string)
	held := heldText(t)
	if isText && held != "" {
		reason = "expected text holding " + held
	}
	f.add(at, err, reason)
}

// quoted judges v as member m, a scalar that travels as a JSON string
// holding it (json:",string"): decoded as the one member of a struct, where
// encoding/json applies the option.
func (f *misfitFinder) quoted(m *memberRule, v any, at []string) {
	wrapped := map[string]any{"value": v}
	data, err := encodeJSON(wrapped)
	if err != nil {
		return
	}
	wrapper := memberWrapper(m.t, m.field.Tags().FieldNameOptions)
	err = decodeStrict(data, reflect.New(wrapper).Interface())
	if err == nil {
		return
	}
	_, wireErr := core.FromWire(m.wire, m.info.Type, v)
	if wireErr != nil {
		f.add(at, err, wireErr.Error())
		return
	}
	f.add(at, err, "expected a JSON string holding the value, got "+corebase.JSONKind(v))
}

// unknownKeyReason is why name is no key of a map whose key type is t.
func unknownKeyReason(t reflect.Type, name string) string {
	reason := fmt.Sprintf("member %q is no key of its map", name)
	kind := t.Kind()
	if isIntegerKind(kind) {
		reason += ": expected an integer"
	}
	return reason
}

// errNoJSONForm refuses a Go value encoding/json writes no JSON of: one of
// a type JSON has no form for, or one that holds itself.
var errNoJSONForm = errors.New("the value has no JSON form")

// encodeJSON is v, an application's value or a document made of one, as
// encoding/json writes it through a pointer. Text that is not valid UTF-8 is refused where it
// stands (coretext.EncodeJSON), since encoding/json would write another in its
// place. Where there is no JSON of v, the error names no Go type
// (encodeRefusal).
func encodeJSON(v any) ([]byte, error) {
	data, err := coretext.EncodeJSON(v)
	if err == nil {
		return data, nil
	}
	text, isText := errors.AsType[*coretext.MemberError](err)
	if isText {
		unfit := &unfitError{misfits: []*misfit{{below: text.Pointer, reason: text.Err.Error(), cause: text.Err}}}
		return nil, unfit
	}
	err = encodeRefusal(err)
	return nil, err
}

// encodeStored is v, a value a row holds, as encoding/json writes it through a
// pointer. A stored text is not checked: SQLite keeps one that is not valid UTF-8, and the row
// that holds it can still be patched.
func encodeStored(v any) ([]byte, error) {
	data, err := coretext.Marshal(v)
	if err != nil {
		err = encodeRefusal(err)
		return nil, err
	}
	return data, nil
}

// encodeRefusal is why encoding/json wrote no JSON of a Go value, without
// the Go type its own text names, which is the server's and no part of a
// refusal: the words of a type that writes itself, the number JSON does
// not hold, and errNoJSONForm for anything else.
func encodeRefusal(err error) error {
	for {
		written, ok := errors.AsType[*json.MarshalerError](err)
		if !ok {
			break
		}
		err = written.Err
	}
	_, untyped := errors.AsType[*json.UnsupportedTypeError](err)
	if untyped {
		return errNoJSONForm
	}
	unsupported, ok := errors.AsType[*json.UnsupportedValueError](err)
	if !ok {
		return err
	}
	kind := unsupported.Value.Kind()
	if kind != reflect.Float32 && kind != reflect.Float64 {
		return errNoJSONForm
	}
	err = fmt.Errorf("the number %s has no JSON form", unsupported.Str)
	return err
}

// decodeRefusal is why encoding/json refused a value, in JSON's terms: what
// it expected for a value of another type, and the decoder's own words for
// anything else, which a type that decodes itself chooses (heldText).
func decodeRefusal(err error) string {
	mistyped, isType := errors.AsType[*json.UnmarshalTypeError](err)
	if !isType {
		reason := strings.TrimPrefix(err.Error(), "json: ")
		return reason
	}
	number, isNumber := strings.CutPrefix(mistyped.Value, "number ")
	integral := isNumber && !strings.ContainsAny(number, ".eE")
	kind := derefType(mistyped.Type).Kind()
	if integral && isIntegerKind(kind) {
		reason := fmt.Sprintf("the number %s is out of range", number)
		return reason
	}
	reason := fmt.Sprintf("expected %s, got %s", expectedJSON(mistyped.Type), sentJSON(mistyped.Value))
	return reason
}

// expectedJSON names the JSON value a Go value of type t decodes from.
func expectedJSON(t reflect.Type) string {
	t = derefType(t)
	if readsText(t) {
		return "a string"
	}
	kind := t.Kind()
	switch {
	case kind == reflect.Bool:
		return "a boolean"
	case isIntegerKind(kind):
		return "an integer"
	case kind == reflect.Float32 || kind == reflect.Float64:
		return "a number"
	case kind == reflect.String:
		return "a string"
	case kind == reflect.Struct || kind == reflect.Map:
		return "an object"
	case kind == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		return "base64 text"
	case kind == reflect.Slice || kind == reflect.Array:
		return "an array"
	}
	return "another value"
}

// heldText names what the text of a value of type t holds, for a type of the
// standard library or of a library quarry reads, whose decoder's words are
// about its own code. It is empty for any other type: one that decodes
// itself chooses the words of its refusal.
func heldText(t reflect.Type) string {
	t = derefType(t)
	switch t {
	case reflect.TypeFor[netip.Addr](), reflect.TypeFor[net.IP]():
		return "an IP address"
	case reflect.TypeFor[netip.AddrPort]():
		return "an IP address and port"
	case reflect.TypeFor[netip.Prefix]():
		return "an IP network (address/bits)"
	}
	info := core.MemberTypeOf(t)
	switch info.Type {
	case core.FieldTypeTimestamp:
		return "an RFC 3339 timestamp"
	case core.FieldTypeUUID:
		return "a UUID"
	case core.FieldTypeDecimal:
		return "a decimal number"
	}
	return ""
}

// readsText reports a type encoding/json decodes from a JSON string through
// its UnmarshalText, on the value or its pointer.
func readsText(t reflect.Type) bool {
	textUnmarshaler := reflect.TypeFor[encoding.TextUnmarshaler]()
	reads := t.Implements(textUnmarshaler) || reflect.PointerTo(t).Implements(textUnmarshaler)
	return reads
}

// sentJSON names the JSON value encoding/json reports it read
// (json.UnmarshalTypeError.Value).
func sentJSON(value string) string {
	number, isNumber := strings.CutPrefix(value, "number ")
	if isNumber {
		sent := "the number " + number
		return sent
	}
	switch value {
	case "string":
		return "a string"
	case "number":
		return "a number"
	case "bool":
		return "a boolean"
	case "object":
		return "an object"
	case "array":
		return "an array"
	}
	return value
}

func isIntegerKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return false
}
