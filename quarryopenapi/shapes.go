package quarryopenapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
)

// shapes builds the JSON Schema of Go types as encoding/json writes them,
// which is how quarry's answers encode rows (quarry.Row, filter.Page and
// client's answers): each struct's members by their json names, a
// ,string number or bool as a string, a nil pointer, slice or map as null
// unless its member's omitempty or omitzero leaves it out, and a leaf typed
// as quarry types a document member (core.MemberTypeOf), so a row's member
// is described as the schema document describes it.
type shapes struct {
	// request describes documents a request sends rather than the ones an
	// answer writes: a member may be null there though an answer would leave
	// its nil out, since encoding/json reads null into any of them.
	request bool
	// name is the component a type is described as, once however many places
	// hold it, itself included; false for a type described where it is used,
	// which holds itself nowhere outside a component.
	name func(t reflect.Type) (string, bool, error)
	// add adds a component to the document.
	add func(name string, schema *Schema) (*Schema, error)
	// described are the types whose component is added, or being described.
	described map[reflect.Type]bool
}

func newShapes(request bool, name func(t reflect.Type) (string, bool, error), add func(name string, schema *Schema) (*Schema, error)) *shapes {
	s := &shapes{request: request, name: name, add: add, described: make(map[reflect.Type]bool)}
	return s
}

// row is the schema of t, a row type, as an answer encodes it: an object
// whose members are all optional, since a field mask leaves members out.
func (s *shapes) row(t reflect.Type) (*Schema, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := t.Kind()
	if kind != reflect.Struct {
		err := fmt.Errorf("quarryopenapi: a row is a struct, not %s", gowalker.TypeText(t))
		return nil, err
	}
	schema, err := s.object(t)
	return schema, err
}

// of is the schema of a value of t; quoted is a struct field's ,string
// option, which writes a number or bool as a string.
func (s *shapes) of(t reflect.Type, quoted bool) (*Schema, error) {
	kind := t.Kind()
	if kind == reflect.Pointer {
		elem, err := s.of(t.Elem(), quoted)
		if err != nil {
			return nil, err
		}
		pointer := nullable(elem)
		return pointer, nil
	}
	info := core.MemberTypeOf(t)
	leaf := leafType(info.Type)
	if leaf {
		v := value{dataType: info.Type}
		numeric := info.NumberKind != reflect.Invalid
		if numeric {
			v.numberKind = info.NumberKind.String()
		}
		scalarQuoted := quoted && (info.Type == core.FieldTypeInt || info.Type == core.FieldTypeFloat || info.Type == core.FieldTypeBool)
		if scalarQuoted {
			v.wire = core.WireString
		}
		leafSchema := v.schema()
		return leafSchema, nil
	}
	// A type that writes its own JSON writes what its method does, which
	// no reflection can tell.
	custom := core.MarshalsJSON(t)
	if custom {
		anything := &Schema{}
		return anything, nil
	}
	switch kind {
	case reflect.Struct, reflect.Array:
		schema, err := s.document(t)
		return schema, err
	case reflect.Slice, reflect.Map:
		schema, err := s.document(t)
		if err != nil {
			return nil, err
		}
		nilValue := nullable(schema)
		return nilValue, nil
	}
	// An interface holds whatever JSON its value writes.
	anything := &Schema{}
	return anything, nil
}

// document is the schema of a struct's, a slice's, an array's or a map's
// value, not nil: the reference to its component where t is described as
// one, the component added on first use.
func (s *shapes) document(t reflect.Type) (*Schema, error) {
	name, named, err := s.name(t)
	if err != nil {
		err = fmt.Errorf("quarryopenapi: %w", err)
		return nil, err
	}
	if !named {
		schema, err := s.inline(t)
		return schema, err
	}
	if s.described[t] {
		ref := RefTo(name)
		return ref, nil
	}
	s.described[t] = true
	schema, err := s.inline(t)
	if err != nil {
		return nil, err
	}
	ref, err := s.add(name, schema)
	return ref, err
}

// inline is document's schema itself.
func (s *shapes) inline(t reflect.Type) (*Schema, error) {
	kind := t.Kind()
	switch kind {
	case reflect.Struct:
		schema, err := s.object(t)
		return schema, err
	case reflect.Map:
		schema, err := s.mapping(t)
		return schema, err
	}
	schema, err := s.sequence(t)
	return schema, err
}

// leafType reports that a member of type ft is a scalar, typed by ft
// alone, rather than a document walked by its Go type.
func leafType(ft core.FieldType) bool {
	switch ft {
	case core.FieldTypeJSON, core.FieldTypeObject, core.FieldTypeAny, core.FieldTypeArray, core.FieldTypeGeo:
		return false
	}
	return true
}

// sequence is a slice's or an array's schema: a JSON array of its
// elements, or base64 text for bytes.
func (s *shapes) sequence(t reflect.Type) (*Schema, error) {
	slice := t.Kind() == reflect.Slice
	bytes := slice && t.Elem().Kind() == reflect.Uint8
	if bytes {
		text := base64Schema()
		return text, nil
	}
	items, err := s.of(t.Elem(), false)
	if err != nil {
		return nil, err
	}
	array := &Schema{Type: Types{"array"}, Items: items}
	if !slice {
		length := t.Len()
		array.MinItems, array.MaxItems = &length, &length
	}
	return array, nil
}

// base64Schema is the schema of bytes as encoding/json writes them: their
// base64 text.
func base64Schema() *Schema {
	s := &Schema{Type: Types{"string"}, ContentEncoding: "base64"}
	return s
}

// base64Length is the length of the base64 text of n bytes, nil for no bound.
// The text pads each three bytes to four characters, so a bound on it admits
// up to two bytes past n, which the server refuses.
func base64Length(n *int) *int {
	if n == nil {
		return nil
	}
	length := base64.StdEncoding.EncodedLen(*n)
	bound := &length
	return bound
}

// mapping is a map's schema: an object whose members are its values.
func (s *shapes) mapping(t reflect.Type) (*Schema, error) {
	values, err := s.of(t.Elem(), false)
	if err != nil {
		return nil, err
	}
	object := &Schema{Type: Types{"object"}}
	if values.boolean == nil && !isEmptySchema(values) {
		object.AdditionalProperties = values
	}
	return object, nil
}

// object is a struct's schema: its members by their json names, each
// optional.
func (s *shapes) object(t reflect.Type) (*Schema, error) {
	fields, err := core.JSONFieldsOf(t)
	if err != nil {
		err = fmt.Errorf("quarryopenapi: %s: %w", gowalker.TypeText(t), err)
		return nil, err
	}
	object := &Schema{Type: Types{"object"}, Properties: make(map[string]*Schema, fields.Len())}
	for f := range fields.Fields() {
		if f.Hidden() {
			continue
		}
		member, err := s.member(f)
		if err != nil {
			err = fmt.Errorf("quarryopenapi: %s.%s: %w", gowalker.TypeText(t), f.GoName(), err)
			return nil, err
		}
		object.Properties[f.External()] = member
	}
	return object, nil
}

// member is the schema of struct member f. An answer never writes null for a
// nil pointer, slice or map its options leave out, so there it is that of
// the value alone.
func (s *shapes) member(f *core.Field) (*Schema, error) {
	quoted := f.HasFieldNameOption("string")
	t := f.Type()
	if s.request {
		schema, err := s.of(t, quoted)
		return schema, err
	}
	omitted, err := omitsNil(f)
	if err != nil {
		return nil, err
	}
	kind := t.Kind()
	if omitted && kind == reflect.Pointer {
		// What it points to may be null itself, as a pointer to a nil slice is.
		t = t.Elem()
	}
	schema, err := s.of(t, quoted)
	if err != nil {
		return nil, err
	}
	if omitted && kind != reflect.Pointer {
		schema = withoutNull(schema)
	}
	return schema, nil
}

// omitsNil reports that f is a pointer, slice or map whose nil encoding/json
// leaves out. It asks encoding/json, by encoding a struct of that one member:
// omitempty leaves out every nil, and omitzero each but one its type's
// IsZero method says is no zero.
func omitsNil(f *core.Field) (bool, error) {
	t := f.Type()
	kind := t.Kind()
	switch kind {
	case reflect.Pointer, reflect.Slice, reflect.Map:
	default:
		return false, nil
	}
	var options []string
	for _, option := range []string{"omitempty", "omitzero"} {
		if f.HasFieldNameOption(option) {
			options = append(options, option)
		}
	}
	if len(options) == 0 {
		return false, nil
	}
	tag := reflect.StructTag(`json:"m,` + strings.Join(options, ",") + `"`)
	holder := reflect.StructOf([]reflect.StructField{{Name: "M", Type: t, Tag: tag}})
	data, err := json.Marshal(reflect.Zero(holder).Interface())
	if err != nil {
		err = fmt.Errorf("encoding a nil %s: %w", gowalker.TypeText(t), err)
		return false, err
	}
	omitted := string(data) == "{}"
	return omitted, nil
}

// isEmptySchema reports that s admits every value: no keyword constrains
// it.
func isEmptySchema(s *Schema) bool {
	data, err := json.Marshal(s)
	empty := err == nil && string(data) == "{}"
	return empty
}
