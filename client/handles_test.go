//go:build unit

package client

import (
	"reflect"
	"slices"
	"testing"
)

// A handle type declares its whole method set and embeds no other handle,
// so nothing but this keeps a type that extends another in step with it:
// each has the methods of the types it extends and the ones it adds, with
// the extended type's signatures, and each builds what the extended type's
// method builds.
func TestHandles_ExtendTheirBases(t *testing.T) {
	type related struct{}
	tests := []struct {
		name   string
		handle any
		bases  []any
		// adds are the methods the handle has beyond its bases'.
		adds []string
		// own are the base methods the handle declares with a result of its
		// own type.
		own []string
	}{
		{name: "Ordered", handle: NewOrdered[item, int]("f"), bases: []any{NewField[item, int]("f")}, adds: []string{"Gt", "Gte", "Lt", "Lte"}},
		{name: "Text", handle: NewText[item]("f"), bases: []any{NewOrdered[item, string]("f")}, adds: []string{"Like", "ILike", "Contains"}},
		{name: "SortableField", handle: NewSortableField[item, int]("f"), bases: []any{NewField[item, int]("f"), NewSortKey[item]("f")}},
		{name: "SortableOrdered", handle: NewSortableOrdered[item, int]("f"), bases: []any{NewOrdered[item, int]("f"), NewSortKey[item]("f")}},
		{name: "SortableText", handle: NewSortableText[item]("f"), bases: []any{NewText[item]("f"), NewSortKey[item]("f")}},
		{name: "Elements", handle: NewElements[item, related, []related]("f"), bases: []any{NewDocument[item, []related]("f")}, adds: []string{"Some", "None", "Every"}},
		{name: "Relation", handle: NewRelation[item, related, string]("f"), bases: []any{NewField[item, string]("f")}, adds: []string{"Some", "None", "Every", "Replace", "Add", "Remove"}},
		{name: "Reference", handle: NewReference[item, related, string]("f"), bases: []any{NewField[item, string]("f")}, adds: []string{"Is", "IsNot"}},
		{name: "OrderedArray", handle: NewOrderedArray[item, int]("f"), bases: []any{NewArray[item, int]("f")}, own: []string{"Element"}},
		{name: "TextArray", handle: NewTextArray[item]("f"), bases: []any{NewArray[item, string]("f")}, own: []string{"Element"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handle := reflect.ValueOf(tt.handle)
			want := slices.Clone(tt.adds)
			for _, b := range tt.bases {
				base := reflect.ValueOf(b)
				for i := range base.NumMethod() {
					name := base.Type().Method(i).Name
					want = append(want, name)
					extended := handle.MethodByName(name)
					if !extended.IsValid() {
						t.Errorf("%s has no %s, which %s has", handle.Type(), name, base.Type())
						continue
					}
					if slices.Contains(tt.own, name) {
						continue
					}
					inherited := base.Method(i)
					extendedType := extended.Type()
					inheritedType := inherited.Type()
					if extendedType != inheritedType {
						t.Errorf("%s.%s is a %s, and %s's is a %s", handle.Type(), name, extendedType, base.Type(), inheritedType)
						continue
					}
					args := sampleArguments(inherited.Type())
					built, expected := callHandle(extended, args), callHandle(inherited, args)
					if !reflect.DeepEqual(built, expected) {
						t.Errorf("%s.%s builds %+v, and %s's builds %+v", handle.Type(), name, built, base.Type(), expected)
					}
				}
			}
			got := make([]string, 0, handle.NumMethod())
			for i := range handle.NumMethod() {
				got = append(got, handle.Type().Method(i).Name)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s has the methods %v, want %v", handle.Type(), got, want)
			}
		})
	}
}

// sampleArguments are arguments for a method of type method: a value the
// result shows for a string, an integer and a boolean, and the zero value
// for the rest.
func sampleArguments(method reflect.Type) []reflect.Value {
	args := make([]reflect.Value, 0, method.NumIn())
	for i := range method.NumIn() {
		in := method.In(i)
		variadic := method.IsVariadic() && i == method.NumIn()-1
		if variadic {
			in = in.Elem()
		}
		arg := reflect.New(in).Elem()
		kind := in.Kind()
		switch kind {
		case reflect.String:
			arg.SetString("x")
		case reflect.Int:
			arg.SetInt(7)
		case reflect.Bool:
			arg.SetBool(true)
		default:
		}
		if variadic {
			list := reflect.MakeSlice(method.In(i), 0, 1)
			arg = reflect.Append(list, arg)
		}
		args = append(args, arg)
	}
	return args
}

// callHandle is what method returns for args, the last of them the list a
// variadic method takes.
func callHandle(method reflect.Value, args []reflect.Value) []any {
	var results []reflect.Value
	variadic := method.Type().IsVariadic()
	if variadic {
		results = method.CallSlice(args)
	} else {
		results = method.Call(args)
	}
	out := make([]any, 0, len(results))
	for _, result := range results {
		out = append(out, result.Interface())
	}
	return out
}
