package core

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
)

// CheckDocument refuses a tag on a member of the documents field's column
// holds, at any depth, that quarry would pass over there: a key or a quarry
// value it reads on a row's field alone (StructFields), and a misspelt or
// retired one. A server tag that did nothing would leave its member open to
// every client that writes the document.
//
// It checks every stored document, written and filtered or not, but for a
// field tagged quarry:"-", whose type's tags are another resource's to read.
func (g *SchemaGenerator) CheckDocument(field *Field) error {
	if field.tags.Relation != "" || field.tags.Quarry.Excluded {
		return nil
	}
	_, stored, err := g.FieldColumn(field)
	if err != nil || !stored {
		return err
	}
	// A document names its members by the json tag, whatever names a row's.
	keys := fieldsKey{name: JSONTagKey, column: g.ColumnTagKey()}
	check := documentTagCheck{keys: keys, foreign: g.opts.ForeignTagKeys, seen: map[reflect.Type]bool{}}
	err = check.typ(field.typ)
	if err != nil {
		return err
	}
	err = errors.Join(check.refused...)
	return err
}

// documentTagCheck collects what CheckDocument refuses of a document's
// types, each walked once.
type documentTagCheck struct {
	keys    fieldsKey
	foreign []string
	seen    map[reflect.Type]bool
	refused []error
}

// typ checks the struct types a value of t writes members of: none below
// one that writes its own JSON.
func (c *documentTagCheck) typ(t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if c.seen[t] || CustomJSON(t) {
		return nil
	}
	c.seen[t] = true
	kind := t.Kind()
	switch kind {
	case reflect.Slice, reflect.Array, reflect.Map:
		err := c.typ(t.Elem())
		return err
	case reflect.Struct:
		err := c.members(t)
		return err
	}
	return nil
}

func (c *documentTagCheck) members(t reflect.Type) error {
	fields, err := JSONFieldsOf(t)
	if err != nil {
		return err
	}
	for _, d := range fields.view.Declarations() {
		var place tagPlace
		switch {
		case d.State == gowalker.Named:
			place = documentMember
		case d.State == gowalker.InlineOwner:
			place = embeddedStruct
		case d.State != gowalker.Skipped:
			continue
		case d.GoField.IsExported():
			place = hiddenMember
		default:
			place = unexportedField
		}
		refused := refusedTagKeys(d, c.keys)
		refused = append(refused, misplacedTagKeys(d, d.GoField.Name, d.GoField.Tag, c.keys, place)...)
		for _, m := range refused {
			if !m.foreign(c.foreign) {
				c.refused = append(c.refused, m.err())
			}
		}
		if d.State != gowalker.Named {
			continue
		}
		_, err = readTags(d.GoField.Tag, c.keys)
		if err != nil && len(refused) == 0 {
			c.refused = append(c.refused, fmt.Errorf("field %s of %s: %w", d.GoField.Name, gowalker.TypeText(d.DeclaringType), err))
		}
		err = c.typ(d.GoField.Type)
		if err != nil {
			return err
		}
	}
	return nil
}
