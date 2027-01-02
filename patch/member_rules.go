package patch

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/exactjson"
	"github.com/ashtonian/quarry/quarryerr"
)

// documentRules are what a write holds a typed document of one Go type to
// beyond what decoding it checks: the rules its struct members declare by
// their tags (core.Field's MemberRules, Enum and Bounds), at any depth. A
// struct's rules name each of its members; a map's or a list's are its
// values' or elements' rules. A type whose document is its own (an
// interface, json.RawMessage, a type that decodes itself), []byte and a
// scalar have none: nil. They are compiled once per type (rulesOf) and
// read-only after.
type documentRules struct {
	kind reflect.Kind
	// members are a struct's members by JSON name, every one encoding/json
	// writes, and ordered the same in name order, the order their failures
	// are reported in.
	members map[string]*memberRule
	ordered []*memberRule
	// elemType is a map's value type or a list's element type, and elem
	// its rules.
	elemType reflect.Type
	elem     *documentRules
	// self is how the type's own value is written, and element a map's
	// values or a list's elements (writing). valuer reports a database value
	// (driver.Valuer), which its column holds as the driver writes it.
	self, element writing
	valuer        bool
	// addressed reports a value held by value, the type's own or one at any
	// depth, that its pointer alone encodes (encodedByPointer).
	addressed bool
	// embedded counts a struct's embedded pointers, which members are
	// promoted through (memberRule.through).
	embedded int
	// fills reports a struct a whole write that leaves a member out gives
	// more than encoding/json's zero value, or refuses: a member with a
	// default, a required member, one whose zero value is written by no
	// value (memberRule.unwritten) and one opened as a document whose own
	// rules fill (memberRule.opens). A fixed-size array fills where its
	// elements, held by value, do.
	fills bool
	// constrained reports a member with a constraint tag at any depth.
	constrained bool
	// length is how many elements a fixed-size array holds, and sized
	// reports one at any depth, the type itself included: an array of
	// another length decodes, cut or filled, so a write is held to it apart
	// (checkArrayLengths).
	length int
	sized  bool
}

// memberRule is what a write holds one struct member to.
type memberRule struct {
	name  string
	field *core.Field
	// t is the member's declared type, doc its document's rules.
	t   reflect.Type
	doc *documentRules
	// rules are its default and the operations it is defaulted and
	// required on, and defaultValue the default decoded: a document no
	// write changes, copied where it is written.
	rules        core.MemberRules
	defaultValue any
	// info is its value's type as a document's member, wire the form a
	// quoted scalar travels in, validators its enum's and bounds' (as a
	// column's), and items its element counts.
	info       core.TypeInfo
	wire       core.Wire
	validators []Validator
	items      core.Bounds
	// writing is how its value is written, and tagged what its tag options
	// ask of that. omitsEmpty and omitsZero are its omitempty and omitzero.
	writing               writing
	tagged                tagging
	omitsEmpty, omitsZero bool
	// addressed is documentRules.addressed of the member.
	addressed bool
	// through are the struct's embedded pointers it is promoted through, by
	// number: nil ones leave it out.
	through []int
	// zero is its zero value as a document holds it, which no write changes,
	// and zeroOmitted reports the struct leaving that out. unwritten marks a
	// zero value a document holds by no value (zeroMember), as
	// rowtype.Date's: left out with no default the member needs one.
	zero                   any
	zeroOmitted, unwritten bool
	// opens marks a member held by value whose zero value its type writes
	// as a document of members: a struct, or a fixed-size array. Left out
	// with no default, a struct is written as an object naming no member
	// and an array as its elements, each so, which their own members'
	// rules fill.
	opens bool
}

// constrained reports a constraint on the member itself.
func (m *memberRule) constrained() bool {
	constrained := len(m.validators) > 0 || m.items.CountsItems()
	return constrained
}

// ruleEntry is rulesOf's answer for one type.
type ruleEntry struct {
	rules *documentRules
	err   error
}

// documentRuleCache keeps rulesOf's answer per type: types are finite and
// never unloaded.
var documentRuleCache sync.Map //nolint:gochecknoglobals // process-wide cache of immutable per-type data, bounded by the program's types

// rulesOf is the rules of a document of type t, compiled once: nil for a
// type that has none to hold (documentRules). A member's rule tag that
// cannot be read, a constraint its type cannot hold, and a default that
// does not decode into its member, breaks its constraints or leaves out a
// member its own rules require, on any operation it applies on, are
// errors, naming the member.
func rulesOf(t reflect.Type) (*documentRules, error) {
	t = derefType(t)
	if t == nil {
		return nil, nil
	}
	cached, ok := documentRuleCache.Load(t)
	if ok {
		entry, _ := cached.(ruleEntry) // the only type stored
		return entry.rules, entry.err
	}
	b := &rulesBuilder{built: map[reflect.Type]*documentRules{}}
	rules, err := b.of(t)
	if err == nil {
		b.settle()
		err = b.checkDefaults()
	}
	if err != nil {
		rules = nil
	}
	actual, _ := documentRuleCache.LoadOrStore(t, ruleEntry{rules: rules, err: err})
	entry, _ := actual.(ruleEntry)
	return entry.rules, entry.err
}

// holdsRules reports whether a document of t, its pointers stripped, can
// hold members with rules: a struct, a map, or a list, that is no untyped
// document and does not decode itself. A slice of bytes is base64 text, and
// an array whose type reads text (a UUID's) is that text: neither is a
// list.
func holdsRules(t reflect.Type) bool {
	if t == nil || untypedDocument(t) || core.CustomJSON(t) {
		return false
	}
	kind := t.Kind()
	switch kind {
	case reflect.Struct, reflect.Map:
		return true
	case reflect.Slice:
		holds := t.Elem().Kind() != reflect.Uint8
		return holds
	case reflect.Array:
		holds := !readsText(t)
		return holds
	}
	return false
}

// rulesBuilder compiles the rules of one type and of every type its
// document reaches, each once, a type that holds itself through a pointer
// or a list sharing its rules.
type rulesBuilder struct {
	built map[reflect.Type]*documentRules
	nodes []*documentRules
}

// of is the rules of t, compiled where they are not yet.
func (b *rulesBuilder) of(t reflect.Type) (*documentRules, error) {
	t = derefType(t)
	if !holdsRules(t) {
		return nil, nil
	}
	built, ok := b.built[t]
	if ok {
		return built, nil
	}
	rules := &documentRules{kind: t.Kind(), self: writingOf(t), valuer: isDatabaseValue(t)}
	b.built[t] = rules
	b.nodes = append(b.nodes, rules)
	if rules.kind == reflect.Array {
		rules.length = t.Len()
	}
	if rules.kind != reflect.Struct {
		rules.elemType = t.Elem()
		rules.element = writingOf(t.Elem())
		elem, err := b.of(t.Elem())
		if err != nil {
			return nil, err
		}
		rules.elem = elem
		return rules, nil
	}
	walk, err := core.JSONFieldsOf(t)
	if err != nil {
		return nil, err
	}
	rules.members = make(map[string]*memberRule, walk.Len())
	embedded := embeddedPointers{}
	for f := range walk.Fields() {
		member, err := b.member(f)
		if err != nil {
			err = fmt.Errorf("%s member %q: %w", gowalker.TypeText(t), f.External(), err)
			return nil, err
		}
		member.through = embedded.through(t, f.Route())
		rules.members[member.name] = member
	}
	rules.embedded = len(embedded)
	rules.ordered = slices.SortedFunc(maps.Values(rules.members), func(x, y *memberRule) int {
		order := strings.Compare(x.name, y.name)
		return order
	})
	return rules, nil
}

// member is the rule of struct member f: its rule tags read, its
// constraints held to its type, and its default decoded.
func (b *rulesBuilder) member(f *core.Field) (*memberRule, error) {
	err := f.CheckMemberRules()
	if err != nil {
		return nil, err
	}
	t := f.Type()
	member := &memberRule{name: f.External(), field: f, t: t, rules: f.MemberRules(), info: core.DocumentTypeOf(t), wire: f.Wire()}
	enum := f.Enum()
	if len(enum) > 0 {
		err = core.CheckEnumType(member.info)
		if err != nil {
			return nil, err
		}
		member.validators = append(member.validators, enumValidator(enum))
	}
	bounds := f.Bounds()
	if !bounds.IsZero() {
		err = bounds.CheckMember(t)
		if err != nil {
			return nil, err
		}
		if bounds.BoundsValues() {
			member.validators = append(member.validators, boundsValidator(bounds, member.info))
		}
		member.items = core.Bounds{MinItems: bounds.MinItems, MaxItems: bounds.MaxItems}
	}
	if member.rules.DefaultOn != 0 {
		member.defaultValue, err = exactjson.Document([]byte(member.rules.Default))
		if err != nil {
			err = fmt.Errorf("default %s: %w", member.rules.Default, err)
			return nil, err
		}
	}
	member.writing = writingOf(t)
	member.tagged = taggingOf(f)
	member.omitsEmpty = f.HasFieldNameOption(jsonOmitEmpty)
	member.omitsZero = f.HasFieldNameOption(jsonOmitZero)
	member.zeroOmitted = jsonFieldOmitted(f, reflect.Zero(t))
	member.zero, member.unwritten = zeroMember(f)
	member.opens = opensWhole(t) && !member.zeroOmitted
	member.doc, err = b.of(t)
	if err != nil {
		return nil, err
	}
	return member, nil
}

// zeroMember is struct member f's zero value as a document holds it. It is
// unwritten where a document holds it by no value: encoding/json's encoder
// refuses it, or panics, or its decoder refuses what it writes, where the
// member's options do not leave it out.
func zeroMember(f *core.Field) (zero any, unwritten bool) {
	defer func() {
		r := recover()
		if r != nil {
			zero, unwritten = nil, true
		}
	}()
	zero, _, err := missingJSONMember(f, reflect.Zero(f.Type()))
	unwritten = err != nil
	return zero, unwritten
}

// embeddedPointers numbers a struct's embedded pointers, by where each is.
type embeddedPointers map[string]int

// through are the embedded pointers of t that a field at route is promoted
// through.
func (e embeddedPointers) through(t reflect.Type, route []int) []int {
	var through []int
	for depth, index := range route[:len(route)-1] {
		t = derefType(t).Field(index).Type
		kind := t.Kind()
		if kind != reflect.Pointer {
			continue
		}
		at := fmt.Sprint(route[:depth+1])
		number, numbered := e[at]
		if !numbered {
			number = len(e)
			e[at] = number
		}
		through = append(through, number)
	}
	return through
}

// opensWhole reports a type whose zero value, held by value, encoding/json
// writes as a document of members: a struct's object, or a fixed-size
// array's elements.
func opensWhole(t reflect.Type) bool {
	kind := t.Kind()
	opens := kind == reflect.Struct || kind == reflect.Array
	return opens
}

// settle decides each compiled type's fills, constrained, sized and
// addressed, which depend on the types its members reach and so on each
// other through a type that holds itself: each starts from the type's own
// members, or from the array it is, and spreads until nothing changes.
func (b *rulesBuilder) settle() {
	for _, rules := range b.nodes {
		rules.sized = rules.kind == reflect.Array
		rules.addressed = rules.element.addressed()
		for _, member := range rules.ordered {
			member.addressed = member.writing.addressed()
			rules.addressed = rules.addressed || member.addressed
			own := member.rules.DefaultOn != 0 || member.rules.Required != 0 || member.unwritten
			rules.fills = rules.fills || own
			rules.constrained = rules.constrained || member.constrained()
		}
	}
	for changed := true; changed; {
		changed = false
		for _, rules := range b.nodes {
			fills, constrained, sized, addressed := rules.fills, rules.constrained, rules.sized, rules.addressed
			for _, member := range rules.ordered {
				reached := member.doc != nil
				rules.fills = rules.fills || (member.opens && reached && member.doc.fills)
				rules.constrained = rules.constrained || (reached && member.doc.constrained)
				rules.sized = rules.sized || (reached && member.doc.sized)
				member.addressed = member.addressed || (reached && member.doc.addressed)
				rules.addressed = rules.addressed || member.addressed
			}
			if rules.elem != nil {
				rules.constrained = rules.constrained || rules.elem.constrained
				rules.sized = rules.sized || rules.elem.sized
				rules.addressed = rules.addressed || rules.elem.addressed
				heldByValue := rules.kind == reflect.Array && opensWhole(rules.elemType)
				rules.fills = rules.fills || (heldByValue && rules.elem.fills)
			}
			changed = changed || fills != rules.fills || constrained != rules.constrained || sized != rules.sized || addressed != rules.addressed
		}
	}
}

// checkDefaults holds each compiled member's default, on each operation it
// applies on, to what a write of it as the member takes: resolved as a
// whole write resolves its document (resolveDocument), then decoded into
// the member's type and held to its constraints. A default that refuses
// would refuse every write that leaves its member out.
func (b *rulesBuilder) checkDefaults() error {
	for _, rules := range b.nodes {
		for _, member := range rules.ordered {
			err := member.checkDefault()
			if err != nil {
				err = fmt.Errorf("member %q: default %s: %w", member.name, member.rules.Default, err)
				return err
			}
		}
	}
	return nil
}

// checkDefault holds m's default to what a write of it takes on each
// operation it applies on.
func (m *memberRule) checkDefault() error {
	for _, op := range []writeOperation{operationCreate, operationReplace, operationPatch} {
		if !m.rules.DefaultOn.Has(op) {
			continue
		}
		r := newDocumentResolver(op)
		value, _, err := r.missing(m, 1, pathOf(m.name))
		if err == nil && len(r.failures) > 0 {
			err = r.failures[0]
		}
		if err != nil {
			err = fmt.Errorf("on %s: %w", op, err)
			return err
		}
		written, _, err := m.written(value, true)
		if err != nil {
			err = fmt.Errorf("on %s: %w", op, err)
			return err
		}
		var failures []stepFailure
		m.check(written, nil, &failures)
		if len(failures) > 0 {
			err = fmt.Errorf("on %s: %w", op, failures[0].cause)
			return err
		}
	}
	return nil
}

// memberRuleOf is the rule of member name of struct type t, nil for one t
// does not name exactly.
func memberRuleOf(t reflect.Type, name string) (*memberRule, error) {
	rules, err := rulesOf(t)
	if err != nil || rules == nil {
		return nil, err
	}
	member := rules.members[name]
	return member, nil
}

// decoded is the rule of the member encoding/json decodes name into: the
// one named name, else one named name in another case. nil for none.
func (rules *documentRules) decoded(name string) *memberRule {
	member, exact := rules.members[name]
	if exact {
		return member
	}
	for _, candidate := range rules.ordered {
		if strings.EqualFold(candidate.name, name) {
			return candidate
		}
	}
	return nil
}

// sentMember is a member an object sends: the name it sent, and the rule
// of the struct member encoding/json decodes that name into, nil where no
// field takes it.
type sentMember struct {
	name   string
	member *memberRule
}

// placed is the name s is placed by: the one its type declares, or the one
// sent where the type declares none.
func (s sentMember) placed() string {
	if s.member == nil {
		return s.name
	}
	return s.member.name
}

// sent are obj's members as a struct of the rules decodes them, in the
// order of the names the type declares, whatever case the object sent one
// in: the order a member left out and a broken constraint are reported in
// (ordered), and the order a client judges the document in. A name no
// field takes is placed by itself, and the names one member takes, which
// the decode refuses (sentTwice), are neighbours.
func (rules *documentRules) sent(obj map[string]any) []sentMember {
	sent := make([]sentMember, 0, len(obj))
	for name := range obj {
		sent = append(sent, sentMember{name: name, member: rules.decoded(name)})
	}
	slices.SortFunc(sent, func(x, y sentMember) int {
		order := cmp.Or(cmp.Compare(x.placed(), y.placed()), cmp.Compare(x.name, y.name))
		return order
	})
	return sent
}

// sentTwice reports whether the object sends the member sent[i] names
// under another name too, as "w" and "W" are both a member named w. The
// decode refuses it: which of the values the member holds is not for a
// walk of the document to say.
func sentTwice(sent []sentMember, i int) bool {
	member := sent[i].member
	if member == nil {
		return false
	}
	before := i > 0 && sent[i-1].member == member
	after := i+1 < len(sent) && sent[i+1].member == member
	twice := before || after
	return twice
}

// violations are the constraints value, a document of the rules' type as a
// write leaves it, breaks: each member it holds against its member's tags,
// at any depth below at. A merge's object holds the members it writes, so
// its own members alone are checked.
func (rules *documentRules) violations(value any, at *valuePath, failures *[]stepFailure) {
	if rules == nil || !rules.constrained {
		return
	}
	switch rules.kind {
	case reflect.Struct:
		obj, ok := value.(map[string]any)
		if !ok {
			return
		}
		for _, member := range rules.ordered {
			v, present := obj[member.name]
			if !present {
				continue
			}
			member.check(v, at.member(member.name), failures)
		}
	case reflect.Map:
		obj, ok := value.(map[string]any)
		if !ok {
			return
		}
		for _, key := range corebase.SortedKeys(obj) {
			rules.elem.violations(obj[key], at.member(key), failures)
		}
	default:
		items, ok := value.([]any)
		if !ok {
			return
		}
		for i, item := range items {
			rules.elem.violations(item, at.member(strconv.Itoa(i)), failures)
		}
	}
}

// check holds v, the value of member m at at as a write leaves it, to m's
// constraints and its document's: a null holds no element, which a list
// that must hold one and that its type writes as null refuses
// (refusesNull), and passes every other.
func (m *memberRule) check(v any, at *valuePath, failures *[]stepFailure) {
	if m.items.CountsItems() {
		err := m.checkItems(v)
		if err != nil {
			*failures = append(*failures, stepFailure{code: quarryerr.CodePatchValueInvalid, cause: err, below: at})
		}
	}
	if len(m.validators) > 0 && v != nil {
		m.checkValue(v, m.t, at, failures)
	}
	m.doc.violations(v, at, failures)
}

// refusesNull reports whether m's element counts refuse a null of it: a
// list that must hold an element (mustHoldElement) and that its type writes
// as null. One its type leaves out when it is empty (zeroOmitted) is
// left out instead, and a document without the list is one a create
// writes: the counts bound a list that is there, and a required tag says
// one must stay.
func (m *memberRule) refusesNull() bool {
	refuses := mustHoldElement(m.t, m.items) && !m.zeroOmitted
	return refuses
}

// checkItems holds v, m's list, to m's element counts.
func (m *memberRule) checkItems(v any) error {
	if v == nil {
		if !m.refusesNull() {
			return nil
		}
		err := itemCountFailure(m.items, 0)
		return err
	}
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	err := itemCountFailure(m.items, len(items))
	return err
}

// checkValue holds v, a value of type t as its document holds it, m's
// value or one of its list's elements, to m's enum and bounds, as a
// column's validators hold a column's value: normalized as t takes it
// first.
func (m *memberRule) checkValue(v any, t reflect.Type, below *valuePath, failures *[]stepFailure) {
	checked, err := m.normalized(v, t)
	if err != nil {
		*failures = append(*failures, stepFailure{code: quarryerr.CodePatchValueInvalid, cause: err, below: below})
		return
	}
	for _, validator := range m.validators {
		err = validator(checked)
		if err == nil {
			continue
		}
		for _, failure := range splitFailures(err) {
			failure.below = below
			*failures = append(*failures, failure)
		}
	}
}

// normalized is v, a value of type t as its document holds it, m's value
// or one of its list's elements, as t normalizes it (normalizeTyped): the
// form a validator reads. m's own value travels in m's wire form.
func (m *memberRule) normalized(v any, t reflect.Type) (any, error) {
	if m.wire != "" && t == m.t {
		wire, err := core.FromWire(m.wire, m.info.Type, v)
		if err != nil {
			return nil, err
		}
		v = wire
	}
	normalized, err := normalizeTyped(t, v)
	return normalized, err
}

// violations are the constraints value, as an add or a replace of m writes
// it, breaks: m's own, a struct member's, or its list's, which hold each
// element, and those of the members within it.
func (m *typedMember) violations(value any) ([]stepFailure, error) {
	var failures []stepFailure
	if m.rule != nil {
		m.rule.check(value, nil, &failures)
		return failures, nil
	}
	parentKind := m.parent.Kind()
	element := parentKind == reflect.Slice || parentKind == reflect.Array
	if element && m.holderRule != nil && len(m.holderRule.validators) > 0 && value != nil {
		m.holderRule.checkValue(value, m.t, nil, &failures)
	}
	rules, err := rulesOf(m.t)
	if err != nil {
		return nil, err
	}
	rules.violations(value, nil, &failures)
	return failures, nil
}

// transferFailures are the members value, which a copy or a move writes as
// m, leaves without a value they need, and the constraints it breaks, as an
// add of it is refused for them (valueChecker.writtenMember). One m's type
// leaves out is not refused, as an add of it is: the document is encoded
// again once the patch applies. Nor is one the type does not take, which
// the document's decode refuses then.
func (m *typedMember) transferFailures(value any) []stepFailure {
	parentKind := m.parent.Kind()
	if parentKind == reflect.Array {
		failures := invalidValue(m.resized())
		return failures
	}
	written, present, members, err := m.write(value)
	_, unfit := unfitOf(err)
	if unfit {
		return nil
	}
	if err != nil {
		failures := invalidValue(err)
		return failures
	}
	var failures []stepFailure
	for _, member := range members {
		failures = append(failures, invalidValue(member)...)
	}
	if !present {
		return failures
	}
	violations, err := m.violations(written)
	if err != nil {
		failures = append(failures, invalidValue(err)...)
		return failures
	}
	failures = append(failures, ofOtherMembers(violations, members)...)
	return failures
}

// checkedDocument is value, what a write sets a typed document to, as a
// decoded JSON document: as it is where it is one, decoded where it is a
// json.RawMessage, and encoded where it is a Go value, such as a database
// value of a type that writes itself.
func checkedDocument(value any) (any, error) {
	switch v := value.(type) {
	case nil, map[string]any, []any, string, bool, json.Number:
		return v, nil
	case json.RawMessage:
		doc, err := exactjson.Document(v)
		return doc, err
	}
	doc, err := documentOf(value)
	return doc, err
}
