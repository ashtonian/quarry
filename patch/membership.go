package patch

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/pairkeys"
)

// changesMembership reports an operation that sets, extends or shrinks a
// relation's membership: one a RelationPatchOp is built from
// (relationVerbFromOp).
func (op *PatchOperation) changesMembership() bool {
	if op.Schema.Relation == nil {
		return false
	}
	_, err := relationVerbFromOp(op.Op)
	changes := err == nil
	return changes
}

// membership reads and writes a relation's field, a slice of target keys,
// as the set of them its pair rows hold.
type membership struct {
	columns []string
	types   []core.TypeInfo
	// fields are the fields of the slice's struct element holding each
	// column of a key of several, by position in columns; nil for a key of
	// one column, which is the element itself.
	fields []*core.Field
}

// membershipOf is the membership field holds of rel.
func (a *applier) membershipOf(field *core.Field, rel *core.RelationSchema) (membership, error) {
	columns, types := pairkeys.NamedColumns(rel)
	m := membership{columns: columns, types: types}
	targets, err := a.gen.RelationTargetFields(field, rel)
	if err != nil {
		return membership{}, err
	}
	if targets == nil {
		return m, nil
	}
	for _, at := range rel.NamedKey() {
		m.fields = append(m.fields, targets[at])
	}
	return m, nil
}

// changeMembership leaves dst, the field of op's relation, holding the keys
// the update leaves its pair rows: those op names for a replace, with them
// for an add and without them for a remove. Each key is there once, two
// spellings of one key being one (corevalue.NormalizeKey). The keys the
// field keeps come first, in their order, then the keys op adds in theirs:
// pair rows have no order to follow.
func (a *applier) changeMembership(dst reflect.Value, field *core.Field, op *PatchOperation) error {
	change, err := buildRelationPatchOp(op)
	if err != nil {
		return err
	}
	m, err := a.membershipOf(field, change.Schema)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: %w", change.Field, err)
		return err
	}
	named, err := pairkeys.OfValues(change.Values, m.columns)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: values: %w", change.Field, err)
		return err
	}
	namedTexts, err := m.texts(named)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: values: %w", change.Field, err)
		return err
	}
	elements, err := membershipElements(dst)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: %w", change.Field, err)
		return err
	}
	held, err := m.keys(elements)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: the row's keys: %w", change.Field, err)
		return err
	}
	heldTexts, err := m.texts(held)
	if err != nil {
		err = fmt.Errorf("patch: relation %s: the row's keys: %w", change.Field, err)
		return err
	}

	// A key is left out once it is dropped or there already.
	passed := make(map[string]struct{}, len(held)+len(named))
	if change.Verb == RelationVerbRemove {
		for _, text := range namedTexts {
			passed[text] = struct{}{}
		}
	}
	left := reflect.MakeSlice(elements.Type(), 0, len(held)+len(named))
	if change.Verb != RelationVerbReplace {
		for i, text := range heldTexts {
			_, pass := passed[text]
			if pass {
				continue
			}
			passed[text] = struct{}{}
			left = reflect.Append(left, elements.Index(i))
		}
	}
	if change.Verb != RelationVerbRemove {
		for i, text := range namedTexts {
			_, pass := passed[text]
			if pass {
				continue
			}
			passed[text] = struct{}{}
			element, err := m.element(left.Type().Elem(), named[i])
			if err != nil {
				refusal := unsetField(op.Path, err)
				return refusal
			}
			left = reflect.Append(left, element)
		}
	}
	setMembership(dst, left)
	return nil
}

// membershipElements is the slice of target keys dst, a relation's field,
// holds: an empty one behind a nil pointer.
func membershipElements(dst reflect.Value) (reflect.Value, error) {
	t := dst.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := t.Kind()
	if kind != reflect.Slice {
		err := fmt.Errorf("the row's field is %s, not a slice of the relation's keys", gowalker.TypeText(dst.Type()))
		return reflect.Value{}, err
	}
	held := dst
	for held.Kind() == reflect.Pointer {
		if held.IsNil() {
			none := reflect.Zero(t)
			return none, nil
		}
		held = held.Elem()
	}
	return held, nil
}

// setMembership sets dst, a relation's field, to elements, through pointers
// of its own.
func setMembership(dst, elements reflect.Value) {
	for dst.Kind() == reflect.Pointer {
		dst.Set(reflect.New(dst.Type().Elem()))
		dst = dst.Elem()
	}
	dst.Set(elements)
}

// keys are elements, a slice the field holds, as target keys.
func (m membership) keys(elements reflect.Value) ([]core.Key, error) {
	keys := make([]core.Key, elements.Len())
	for i := range keys {
		element := elements.Index(i)
		if m.fields == nil {
			keys[i] = core.Key{element.Interface()}
			continue
		}
		key := make(core.Key, len(m.fields))
		for c, field := range m.fields {
			value, err := field.Value(element)
			if err != nil {
				err = fmt.Errorf("key %d: %w", i, err)
				return nil, err
			}
			key[c] = value.Interface()
		}
		keys[i] = key
	}
	return keys, nil
}

// texts are the text of each of keys (corevalue.NormalizedKeyText), one for
// two keys a database holds equal.
func (m membership) texts(keys []core.Key) ([]string, error) {
	normalized, err := pairkeys.Normalized(keys, m.columns, m.types)
	if err != nil {
		return nil, err
	}
	texts := make([]string, len(normalized))
	for i, key := range normalized {
		texts[i], err = corevalue.NormalizedKeyText(m.types, key)
		if err != nil {
			err = fmt.Errorf("key %d: %w", i, err)
			return nil, err
		}
	}
	return texts, nil
}

// element is key as the element type t of the field's slice holds it.
func (m membership) element(t reflect.Type, key core.Key) (reflect.Value, error) {
	element := reflect.New(t).Elem()
	if m.fields == nil {
		err := assignValue(element, key[0])
		return element, err
	}
	for i, field := range m.fields {
		column, err := field.Settable(element)
		if err != nil {
			return reflect.Value{}, err
		}
		err = assignValue(column, key[i])
		if err != nil {
			err = fmt.Errorf("column %s: %w", m.columns[i], err)
			return reflect.Value{}, err
		}
	}
	return element, nil
}
