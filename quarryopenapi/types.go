package quarryopenapi

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
)

// typeSuffixes are the suffixes of the components one application type is
// described as: the name alone as an answer writes it, and one for each
// body that holds a document's members to that write's rules.
var typeSuffixes = []string{"", suffixCreate, suffixReplace} //nolint:gochecknoglobals // read-only

// TypeName names the components of T, a type the documents of the
// described rows hold: name as an answer writes it, nameCreate and
// nameReplace in a create's and a replace's bodies. Without it they are
// named for the Go type, and Build refuses two types, or a type and a
// resource, whose names meet. A pointer names the type it points to. A type
// the document otherwise describes where it is used, a slice or an unnamed
// struct, is a component once it is named here.
func TypeName[T any](name string) Part {
	t := reflect.TypeFor[T]()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	p := Part{kind: partTypeName, document: t, name: name}
	return p
}

// typeNames are the names application types take as components: those
// declared with TypeName, and otherwise the Go types' own.
type typeNames struct {
	declared map[reflect.Type]string
}

// of is the component name of t, false for a type described where it is
// used: a struct of no name an identifier holds, or a slice, an array or a
// map, whose elements are described themselves. A type that holds itself
// has to be a component, so one of those without a name is an error.
func (n *typeNames) of(t reflect.Type) (string, bool, error) {
	name, declared := n.declared[t]
	if declared {
		return name, true, nil
	}
	name, named := typeStem(t)
	kind := t.Kind()
	if named && kind == reflect.Struct {
		return name, true, nil
	}
	recursive, err := n.holdsItself(t)
	if err != nil {
		return "", false, err
	}
	if !recursive {
		return "", false, nil
	}
	if !named {
		err = fmt.Errorf("%s holds itself, and its name is no identifier to name its component: name it with TypeName", gowalker.TypeText(t))
		return "", false, err
	}
	return name, true, nil
}

// holdsItself reports a type that describing where it is used would never
// end: one a value of t holds other than below a type that is a component.
func (n *typeNames) holdsItself(t reflect.Type) (bool, error) {
	seen := make(map[reflect.Type]bool)
	var holds func(at reflect.Type) (bool, error)
	below := func(at reflect.Type) (bool, error) {
		if at == t {
			return true, nil
		}
		_, declared := n.declared[at]
		_, named := typeStem(at)
		component := declared || named && at.Kind() == reflect.Struct
		if component || seen[at] || !isComposite(at) {
			return false, nil
		}
		seen[at] = true
		held, err := holds(at)
		return held, err
	}
	holds = func(at reflect.Type) (bool, error) {
		kind := at.Kind()
		if kind != reflect.Struct {
			held, err := below(at.Elem())
			return held, err
		}
		fields, err := core.JSONFieldsOf(at)
		if err != nil {
			err = fmt.Errorf("%s: %w", gowalker.TypeText(at), err)
			return false, err
		}
		for f := range fields.Fields() {
			held, err := below(f.Type())
			if held || err != nil {
				return held, err
			}
		}
		return false, nil
	}
	if !isComposite(t) {
		return false, nil
	}
	held, err := holds(t)
	return held, err
}

// isComposite reports a type whose schema follows from the types it holds,
// rather than a scalar, a type that writes its own JSON or an interface.
func isComposite(t reflect.Type) bool {
	kind := t.Kind()
	switch kind {
	case reflect.Pointer:
		return true
	case reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
		document := !leafType(core.MemberTypeOf(t).Type) && !core.MarshalsJSON(t)
		return document
	}
	return false
}

// typeStem is the identifier t is named for, its first letter upper case:
// its Go name, and for a generic instance its arguments' names after it, no
// package in either (Page[billing.Note] is PageNote). False for a type of no
// name, or of one no identifier holds.
func typeStem(t reflect.Type) (string, bool) {
	name, arguments, _ := strings.Cut(t.Name(), "[")
	if strings.ContainsAny(arguments, "{(") {
		// A struct, an interface or a function as its text spells it.
		return "", false
	}
	names := []string{exported(name)}
	separators := func(r rune) bool {
		separates := strings.ContainsRune("[]*, ", r)
		return separates
	}
	for argument := range strings.FieldsFuncSeq(arguments, separators) {
		// The compiler numbers the types a function declares: note·1.
		qualified, _, _ := strings.Cut(argument, "·")
		unqualified := qualified[strings.LastIndexByte(qualified, '.')+1:]
		names = append(names, exported(unqualified))
	}
	stem := strings.Join(names, "")
	if !componentStem.MatchString(stem) {
		return "", false
	}
	return stem, true
}

// componentOwner is whose a component name is: a resource's by its table, an
// application type's, or every document's.
type componentOwner struct {
	table    string
	document reflect.Type
}

func (o componentOwner) String() string {
	switch {
	case o.document != nil:
		text := gowalker.TypeText(o.document)
		pkg := o.document.PkgPath()
		if pkg != "" {
			// Two types that meet may share their package's name too.
			text = fmt.Sprintf("%s (%s)", text, pkg)
		}
		return text
	case o.table != "":
		return o.table
	}
	return "every document"
}

// claim takes name's components, one for each suffix, for owner, refusing a
// name another owner has.
func (b *builder) claim(name string, suffixes []string, owner componentOwner) error {
	for _, suffix := range suffixes {
		component := name + suffix
		other, taken := b.claimed[component]
		if !taken || other == owner {
			continue
		}
		remedy := "name the resource with Named"
		switch {
		case owner.document != nil && other.document != nil:
			remedy = "name one of the types with TypeName"
		case owner.document != nil || other.document != nil:
			remedy = "name the type with TypeName"
		}
		err := fmt.Errorf("%s's component %s is %s's too: %s", owner, component, other, remedy)
		return err
	}
	for _, suffix := range suffixes {
		b.claimed[name+suffix] = owner
	}
	return nil
}

// declareType names t's components name (TypeName).
func (b *builder) declareType(t reflect.Type, name string) error {
	if !isComposite(t) {
		err := fmt.Errorf("TypeName %q: %s is described where it is used, by the JSON it writes", name, gowalker.TypeText(t))
		return err
	}
	if !componentStem.MatchString(name) {
		err := fmt.Errorf("TypeName %q: %s's name is no identifier to name its components", name, gowalker.TypeText(t))
		return err
	}
	_, declared := b.types.declared[t]
	if declared {
		err := fmt.Errorf("TypeName %q: %s is named twice", name, gowalker.TypeText(t))
		return err
	}
	b.types.declared[t] = name
	err := b.claim(name, typeSuffixes, componentOwner{document: t})
	return err
}

// typeComponents names the component of each application type in one of its
// uses: suffix is that use's (typeSuffixes). A type claims every use's name
// with its first, so that whether two types meet does not depend on where
// each is used.
func (b *builder) typeComponents(suffix string) func(t reflect.Type) (string, bool, error) {
	component := func(t reflect.Type) (string, bool, error) {
		name, named, err := b.types.of(t)
		if err != nil || !named {
			return "", false, err
		}
		err = b.claim(name, typeSuffixes, componentOwner{document: t})
		if err != nil {
			return "", false, err
		}
		name += suffix
		return name, true, nil
	}
	return component
}
