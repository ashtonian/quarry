package patch

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/core"
)

// DocumentValue is a value within a typed document as a whole write of one
// operation holds it, as a schema document publishes it: its type, and
// those of its members, elements or values that hold a rule on the
// operation, are a fixed-size array, or hold values that do or are.
type DocumentValue struct {
	// Type is the value's declared Go type, Info its type as a document
	// member (core.DocumentTypeOf), and Nullable whether it takes a JSON
	// null: a pointer, a map, a slice, an interface or a type that writes
	// null itself, but for a struct member's list that must hold an element
	// and that its type writes as null (memberRule.refusesNull).
	Type     reflect.Type
	Info     core.TypeInfo
	Nullable bool
	// Length is how many elements a fixed-size array holds, which a write
	// of it sends exactly; 0 for any other value.
	Length int
	// Members are a struct's members by JSON name.
	Members map[string]DocumentMember
	// Elem is a list's element, or a map's value.
	Elem *DocumentValue
	// Repeats is, for a value of a type that holds itself, how many values
	// above this one the value is whose Members or Elem are its own too; 0
	// for a value whose rules are stated here.
	Repeats int
}

// DocumentMember is one struct member of a DocumentValue: its value, and its
// rules on the operation.
type DocumentMember struct {
	DocumentValue
	// Wire is the form a quoted scalar travels in.
	Wire core.Wire
	// Default is the value a whole write of the operation that leaves the
	// member out gives it beyond its type's zero value, as its type writes
	// it, JSON: its default on the operation, or, for a struct or a
	// fixed-size array held by value, the document its own members' rules
	// fill. nil where there is none.
	Default json.RawMessage
	// Required reports a member a whole write of the operation refuses to
	// leave out: its required tag lists the operation, its type writes no
	// zero value (rowtype.Date's), a struct or a fixed-size array held by
	// value would be filled with a member that is required, or the zero
	// value it would be written with breaks its constraints.
	Required bool
	// RequiredAt are the members the refusal of leaving it out names, by
	// their pointers below it: its own members a struct held by value, or
	// each element of a fixed-size array, lacks or holds with a zero value
	// their constraints refuse. nil where the refusal names the member
	// itself.
	RequiredAt []string
	// RefusesEmpty reports a member whose empty value, "", 0 or a list of no
	// elements, breaks its constraints in a whole write. A member its type
	// leaves out when it is empty (omitempty, omitzero) is not one: the
	// document holds nothing its constraints could refuse.
	RefusesEmpty bool
	// Enum and Bounds are its constraint tags.
	Enum   []string
	Bounds core.Bounds
}

// DocumentRulesOf is what a whole write of op holds a typed document of type
// t to (DocumentValue), nil where it holds no rule on op. A type the walk
// reaches again below itself names the value that states its rules
// (DocumentValue.Repeats). A type whose rules cannot be compiled is the error
// Define gives for it (rulesOf).
func DocumentRulesOf(t reflect.Type, op core.WriteOperations) (*DocumentValue, error) {
	rules, err := rulesOf(t)
	if err != nil {
		return nil, err
	}
	walk := documentRulesWalk{op: op, onPath: map[*documentRules]int{}}
	value, err := walk.value(rules, t)
	return value, err
}

// documentRulesWalk builds the DocumentValues of op, onPath the rules of
// the documents being described, each at how many are above it.
type documentRulesWalk struct {
	op     core.WriteOperations
	onPath map[*documentRules]int
}

// holdsRule reports whether a value of rules, or one below it, holds a
// member with a rule on the operation, or is a fixed-size array, whose
// length a write is held to. Without one there is nothing to publish,
// however the type holds itself.
func (w documentRulesWalk) holdsRule(rules *documentRules, seen map[*documentRules]bool) (bool, error) {
	if rules == nil || seen[rules] {
		return false, nil
	}
	if rules.sized {
		return true, nil
	}
	seen[rules] = true
	for _, m := range rules.ordered {
		left, err := m.leftOut(w.op)
		if err != nil {
			err = fmt.Errorf("member %q: %w", m.name, err)
			return false, err
		}
		if left.ruled() || m.constrained() {
			return true, nil
		}
		below, err := w.holdsRule(m.doc, seen)
		if err != nil || below {
			return below, err
		}
	}
	holds, err := w.holdsRule(rules.elem, seen)
	return holds, err
}

// describe is the DocumentValue of a value of type t, of rules, without the
// rules below it.
func describe(t reflect.Type, rules *documentRules) DocumentValue {
	value := DocumentValue{Type: t, Info: core.DocumentTypeOf(t), Nullable: holdsJSONNull(t)}
	if rules != nil {
		value.Length = rules.length
	}
	return value
}

// value is the DocumentValue of rules, a document of type t's, nil where
// they hold nothing to publish.
func (w documentRulesWalk) value(rules *documentRules, t reflect.Type) (*DocumentValue, error) {
	holds, err := w.holdsRule(rules, map[*documentRules]bool{})
	if err != nil || !holds {
		return nil, err
	}
	value := describe(t, rules)
	level, repeated := w.onPath[rules]
	if repeated {
		value.Repeats = len(w.onPath) - level
		repeat := &value
		return repeat, nil
	}
	w.onPath[rules] = len(w.onPath)
	defer delete(w.onPath, rules)
	if rules.kind != reflect.Struct {
		value.Elem, err = w.value(rules.elem, rules.elemType)
		if err != nil {
			return nil, err
		}
		withElem := &value
		return withElem, nil
	}
	members := map[string]DocumentMember{}
	for _, m := range rules.ordered {
		member, published, err := w.member(m)
		if err != nil {
			err = fmt.Errorf("member %q: %w", m.name, err)
			return nil, err
		}
		if published {
			members[m.name] = member
		}
	}
	value.Members = members
	withMembers := &value
	return withMembers, nil
}

// member is m's DocumentMember, and whether it has anything to publish: a
// default or a requirement on the operation, a constraint, a fixed-size
// array's length, or a value below it that has one.
func (w documentRulesWalk) member(m *memberRule) (DocumentMember, bool, error) {
	member := DocumentMember{DocumentValue: describe(m.t, m.doc), Wire: m.wire, Enum: m.field.Enum(), Bounds: m.field.Bounds()}
	member.Nullable = member.Nullable && !m.refusesNull()
	left, err := m.leftOut(w.op)
	if err != nil {
		return DocumentMember{}, false, err
	}
	member.Default = left.value
	member.Required = len(left.refusedAt) > 0
	if member.Required && !slices.Equal(left.refusedAt, []string{""}) {
		member.RequiredAt = left.refusedAt
	}
	member.RefusesEmpty = m.refusesEmpty()
	below, err := w.value(m.doc, m.t)
	if err != nil {
		return DocumentMember{}, false, err
	}
	if below != nil {
		member.Members, member.Elem, member.Repeats = below.Members, below.Elem, below.Repeats
	}
	published := left.ruled() || m.constrained() || below != nil
	return member, published, nil
}

// leftOutMember is what a whole write that leaves a member out does with it.
type leftOutMember struct {
	// value is the value the write gives it beyond its type's zero value, as
	// its type writes it, JSON; nil for none.
	value json.RawMessage
	// refusedAt are the members the write refuses instead, by their pointers
	// below it, "" for the member itself: those it leaves without a value,
	// then those whose zero value breaks a constraint.
	refusedAt []string
}

// ruled reports a member the write does not leave to its type's zero value.
func (l leftOutMember) ruled() bool {
	ruled := l.value != nil || len(l.refusedAt) > 0
	return ruled
}

// leftOut is what a whole write of op does with m where it leaves m out, as
// resolveDocument and the constraint walk decide it.
func (m *memberRule) leftOut(op core.WriteOperations) (leftOutMember, error) {
	r := newDocumentResolver(op)
	r.root = m.name
	value, present, err := r.missing(m, 1, nil)
	if err != nil {
		return leftOutMember{}, err
	}
	refused := make([]stepFailure, 0, len(r.failures))
	for _, failure := range r.failures {
		refused = append(refused, stepFailure{cause: failure, below: failure.below})
	}
	written, kept, err := writtenMember(m.t, m.field.Tags().FieldNameOptions, value, present, false)
	if err != nil && len(refused) == 0 {
		return leftOutMember{}, err
	}
	if err == nil && kept {
		// A document its type cannot encode without the members it lacks is
		// refused for those alone.
		var broken []stepFailure
		m.check(written, nil, &broken)
		refused = append(refused, ofOtherMembers(broken, r.failures)...)
	}
	if len(refused) > 0 {
		left := leftOutMember{refusedAt: pointersOf(refused)}
		return left, nil
	}
	if !kept || !present {
		return leftOutMember{}, nil
	}
	encoded, err := encodeJSON(written)
	if err != nil {
		err = fmt.Errorf("encoding the value of member %q left out: %w", m.name, err)
		return leftOutMember{}, err
	}
	left := leftOutMember{value: encoded}
	return left, nil
}

// refusesEmpty is DocumentMember.RefusesEmpty: whether m's type writes its
// empty value, which a pointer to one always does, and a constraint of m
// refuses it.
func (m *memberRule) refusesEmpty() bool {
	pointer := m.t.Kind() == reflect.Pointer
	if !pointer && rewritesNothing(m.field) {
		return false
	}
	list := derefType(m.t).Kind() == reflect.Slice
	err := m.checkItems([]any{})
	if err != nil && list {
		return true
	}
	var empty any
	switch m.info.Type {
	case core.FieldTypeString, core.FieldTypeBytes:
		empty = ""
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		empty = json.Number("0")
		if m.wire == core.WireString {
			empty = "0"
		}
	default:
		return false
	}
	var broken []stepFailure
	m.checkValue(empty, m.t, nil, &broken)
	refuses := len(broken) > 0
	return refuses
}

// pointersOf are the members failures are of, by their pointers, each once.
func pointersOf(failures []stepFailure) []string {
	var pointers []string
	for _, failure := range failures {
		pointer := failure.below.pointer()
		if !slices.Contains(pointers, pointer) {
			pointers = append(pointers, pointer)
		}
	}
	return pointers
}
