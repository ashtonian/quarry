//go:build unit

package patch

import "reflect"

// WrittenByRules and CodedAs are the two ways v is written as its type t
// writes it, for the test that holds one to the other. WrittenByRules is not
// ok where the rules leave it to the other.
func WrittenByRules(t reflect.Type, v any) (any, bool) {
	document, ok := writtenByRules(t, v)
	return document, ok
}

func CodedAs(t reflect.Type, v any) (any, error) {
	document, err := codedAs(t, v)
	return document, err
}

// MemberByRules and MemberCodedAs are the two ways struct t's member name is
// written alone, left out where present is false: its document, and whether t
// keeps it. MemberByRules is not ok where the rules leave it to the other.
func MemberByRules(t reflect.Type, name string, value any, present bool) (document any, kept, ok bool) {
	rules, err := rulesOf(t)
	if err != nil {
		return nil, false, false
	}
	document, kept, ok = rules.members[name].byRules(value, present)
	return document, kept, ok
}

func MemberCodedAs(t reflect.Type, name string, value any, present bool) (document any, kept bool, err error) {
	rules, err := rulesOf(t)
	if err != nil {
		return nil, false, err
	}
	member := rules.members[name]
	document, kept, err = writtenMember(member.t, member.field.Tags().FieldNameOptions, value, present, false)
	return document, kept, err
}
