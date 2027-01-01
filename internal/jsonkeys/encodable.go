package jsonkeys

import (
	"encoding"
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/internal/shapes"
)

// CheckEncodable refuses a document type holding, at any depth, a value
// encoding/json writes without the method its type declares: one a map holds
// by value, or a field or an array's element of one, whose MarshalJSON,
// MarshalJSONTo or MarshalText is declared on its pointer. encoding/json
// calls such a method only for a value it can address, which a map's is not,
// and writes the type's fields in its place, which the type may not read.
func CheckEncodable(t reflect.Type) error {
	shape, err := shapes.Document(t)
	if err != nil {
		return err
	}
	err = checkEncodable(shape, true, map[heldShape]bool{})
	return err
}

// heldShape is a shape a document reaches, and whether encoding/json can
// address the value it finds there.
type heldShape struct {
	shape       *gowalker.Shape
	addressable bool
}

func checkEncodable(shape *gowalker.Shape, addressable bool, seen map[heldShape]bool) error {
	at := heldShape{shape: shape, addressable: addressable}
	if seen[at] {
		return nil
	}
	seen[at] = true
	t := shape.Type()
	itself, byPointer := writesItself(t)
	if byPointer && !addressable {
		name := gowalker.TypeText(t)
		err := fmt.Errorf("a map holds %s by value, and the method that writes its JSON is declared on *%s, which encoding/json cannot call there: hold *%s, or declare the method on %s",
			name, name, name, name)
		return err
	}
	if itself || byPointer || shape.Atomic() {
		return nil
	}
	kind := shape.Kind()
	switch kind {
	case reflect.Pointer, reflect.Slice:
		err := checkEncodable(shape.Elem(), true, seen)
		return err
	case reflect.Array:
		err := checkEncodable(shape.Elem(), addressable, seen)
		return err
	case reflect.Map:
		err := checkEncodable(shape.Elem(), false, seen)
		return err
	case reflect.Struct:
		for _, f := range shape.Fields() {
			reached := addressable
			for _, parent := range f.InlineParents() {
				parentKind := parent.Type.Kind()
				reached = reached || parentKind == reflect.Pointer
			}
			err := checkEncodable(f.Shape(), reached, seen)
			if err != nil {
				err = fmt.Errorf("%s.%s: %w", gowalker.TypeText(t), f.GoField().Name, err)
				return err
			}
		}
	}
	return nil
}

// writesItself reports whether encoding/json writes t by a method of its
// own: one it calls on any t, or one of t's pointer, preferring as
// encoding/json does a JSON method to a text one.
func writesItself(t reflect.Type) (itself, byPointer bool) {
	pointer := reflect.PointerTo(t)
	marshalers := shapes.JSONMarshalers()
	for _, marshaler := range append(marshalers[:], reflect.TypeFor[encoding.TextMarshaler]()) {
		if t.Implements(marshaler) {
			return true, false
		}
		if pointer.Implements(marshaler) {
			return false, true
		}
	}
	return false, false
}
