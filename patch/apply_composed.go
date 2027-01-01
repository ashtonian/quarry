package patch

import (
	"fmt"
	"reflect"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/exactjson"
	"github.com/ashtonian/quarry/internal/patchplan"
	"github.com/ashtonian/quarry/quarryerr"
)

// RowReads is how a store reads back the rows an update writes
// (RowApplier.Apply).
type RowReads struct {
	// Column reports whether a read row holds column; nil reads every one.
	Column func(column string) bool
	// Text reports whether a read row holds a document of column as its
	// text, a string in an interface field, rather than decoded, as a driver
	// scans a text column; nil for a store that decodes every document.
	Text func(column string) bool
	// Time is at as a timestamp column of the store holds it: a database
	// that keeps microseconds rounds at to one. Nil keeps it as sent.
	Time func(column string, at time.Time) (time.Time, error)
}

// RowApplier applies patches to rows of an Applier's T held as
// reflect.Values, for a caller that does not compile for T: a composed
// patch as the store leaves the row (Apply), and a parsed one as
// Applier.Apply applies it (ApplyParsed). It is safe for concurrent use.
type RowApplier struct {
	applier *applier
}

// NewRowApplier builds the RowApplier of rows of typ, as NewApplier builds
// the Applier of T, for a caller that holds the row type as a value. It is
// not generic, so it compiles once for every row type a caller has.
func NewRowApplier(gen *core.SchemaGenerator, cfg *core.ParserConfig, typ reflect.Type) (RowApplier, error) {
	a, err := newApplier(gen, cfg, typ)
	if err != nil {
		return RowApplier{}, err
	}
	rows := RowApplier{applier: a}
	return rows, nil
}

// CheckSchema is Applier.CheckSchema.
func (a RowApplier) CheckSchema(schema *PatchSchema) error {
	err := a.applier.checkSchema(schema)
	return err
}

// ApplyParsed is Applier.Apply over out, a settable copy of the target that
// it patches: what out shares with the target, a pointer target's value or
// an embedded parent, it copies before writing. An out of another type than
// the applier's rows is an error.
func (a RowApplier) ApplyParsed(parsed *ParsedPatch, out reflect.Value) error {
	typ := out.Type()
	if typ != a.applier.typ {
		rows := gowalker.TypeText(a.applier.typ)
		given := gowalker.TypeText(typ)
		err := fmt.Errorf("patch: applying a patch of %s to a %s", rows, given)
		return err
	}
	err := a.applier.apply(parsed, out)
	return err
}

// Rows applies composed patches by a's rules to rows held as
// reflect.Values.
func (a *Applier[T]) Rows() RowApplier {
	rows := RowApplier{applier: a.applier}
	return rows
}

// Apply is the row update leaves of target, a T, as the store running it
// returns the row: each column the patch writes, folded as ComposedPatch
// folds it, and each the update sets (WithSetNull, WithSetTimestamp), in the
// field of T that holds the column, as reads says the store reads it.
//
// These keep the value target has: the stamps and the counters, which the
// store computes; a column the patch changes that the update also stamps or
// counts, whose patched value the store drops; and everything outside the
// patched columns, such as a computed column or a relation's memberships. A
// value the column's own type rewrites as it is stored, a decimal's scale or
// the padding of a fixed-length string, is the one the patch sent. A column
// no field of T holds, or the store does not read, is left as target has it.
//
// A row that does not hold what a member operation needs is the operation's
// Precondition.Err, the error the store fails the update with. A document
// read into a struct may hold a member the struct's encoding omits, such as
// an empty one: target then cannot tell, the member is written as if the
// operation applies, and the store's own check decides.
//
// Like Applier.Apply, it never writes target or anything target points to.
// Unlike it, it takes a patch with findings once it is composed
// (WithFindingsJudged), so that they can be judged against the row.
func (a RowApplier) Apply(update *ComposedPatch, target reflect.Value, reads RowReads) (reflect.Value, error) {
	out := reflect.New(target.Type()).Elem()
	out.Set(target)
	err := a.applier.applyComposed(update, out, reads)
	if err != nil {
		return reflect.Value{}, err
	}
	return out, nil
}

// asSent is the RowReads.Time of a store that keeps a timestamp whole.
func asSent(_ string, at time.Time) (time.Time, error) { return at, nil }

// decoded is the RowReads.Text of a store that decodes every document.
func decoded(string) bool { return false }

func (a *applier) applyComposed(update *ComposedPatch, target reflect.Value, reads RowReads) error {
	if reads.Time == nil {
		reads.Time = asSent
	}
	if reads.Text == nil {
		reads.Text = decoded
	}
	stored, err := a.storedDocuments(update, target, reads)
	if err != nil {
		return err
	}
	for _, need := range update.preconditions {
		field, held := a.readField(need.Column, reads)
		if !held {
			continue
		}
		omits := omitsMembers(field.Type(), need.Member)
		if need.fails(stored[need.Column], omits) {
			unmet := need.Err()
			return unmet
		}
	}
	out := newWorkingCopy(target)
	for _, ch := range update.columns {
		field, held := a.readField(ch.Name, reads)
		if !held {
			continue
		}
		dst, err := out.field(field)
		if err != nil {
			err = fmt.Errorf("patch: writing column %s: %w", ch.Name, err)
			return err
		}
		err = a.writeChange(dst, field, ch, stored[ch.Name], reads.Text(ch.Name))
		if err != nil {
			path := patchplan.FieldPath(ch.First.Path)
			refused := quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("setting column %s: %v", ch.Name, err),
				quarryerr.WithPath(path), quarryerr.WithCause(err))
			return refused
		}
		if !ch.holdsTimestamps() {
			continue
		}
		err = settleTimes(dst, ch.Name, reads.Time)
		if err != nil {
			err = fmt.Errorf("patch: column %s: %w", ch.Name, err)
			return err
		}
	}
	for _, set := range update.sets {
		field, held := a.readField(set.Column, reads)
		if !held {
			continue
		}
		dst, err := out.field(field)
		if err != nil {
			err = fmt.Errorf("patch: setting column %s: %w", set.Column, err)
			return err
		}
		if set.Null {
			dst.SetZero()
			continue
		}
		err = assignValue(dst, set.At)
		if err != nil {
			err = fmt.Errorf("patch: setting column %s: %w", set.Column, err)
			return err
		}
		err = settleTimes(dst, set.Column, reads.Time)
		if err != nil {
			err = fmt.Errorf("patch: column %s: %w", set.Column, err)
			return err
		}
	}
	return nil
}

// readField is the field of T holding column, false for a column T has no
// field for or the store does not read.
func (a *applier) readField(column string, reads RowReads) (*core.Field, bool) {
	if reads.Column != nil && !reads.Column(column) {
		return nil, false
	}
	field, held := a.columns[column]
	return field, held
}

// storedDocuments are the documents of target's fields that update's
// changes and preconditions read, by column, as encoding/json writes them.
// A column behind a nil embedded pointer has none, like one holding NULL.
func (a *applier) storedDocuments(update *ComposedPatch, target reflect.Value, reads RowReads) (map[string]any, error) {
	// Read as the caller gave it: encoding/json runs a MarshalJSON with a
	// pointer receiver only where it reaches the field through a pointer.
	row := reflect.ValueOf(target.Interface())
	for row.Kind() == reflect.Pointer {
		if row.IsNil() {
			err := fmt.Errorf("patch: cannot apply a patch to a nil %s", gowalker.TypeText(row.Type()))
			return nil, err
		}
		row = row.Elem()
	}
	read := make(map[string]bool)
	for _, need := range update.preconditions {
		read[need.Column] = true
	}
	for _, ch := range update.columns {
		if ch.Kind != patchplan.KindSet {
			read[ch.Name] = true
		}
	}
	documents := make(map[string]any, len(read))
	for column := range read {
		field, held := a.readField(column, reads)
		if !held {
			continue
		}
		value, err := field.Value(row)
		if err != nil {
			continue // behind a nil embedded pointer
		}
		documents[column], err = a.fieldDocument(field, value)
		if err != nil {
			err = fmt.Errorf("patch: encoding column %s: %w", column, err)
			return nil, err
		}
		text, isText := documents[column].(string)
		if !isText || !reads.Text(column) {
			continue
		}
		documents[column] = nil
		document, err := exactjson.Document([]byte(text))
		if err != nil {
			err = fmt.Errorf("patch: decoding column %s's text: %w", column, err)
			return nil, err
		}
		documents[column] = document
	}
	return documents, nil
}

// writeChange sets dst, the field f holding ch's column, to what ch makes of
// stored, the column's document where ch reads it, or to that document's
// text.
func (a *applier) writeChange(dst reflect.Value, f *core.Field, ch *columnChange, stored any, text bool) error {
	if text {
		err := writeText(dst, ch, stored)
		return err
	}
	if ch.Kind == patchplan.KindSet {
		if ch.Value == nil {
			dst.SetZero()
			return nil
		}
		if ch.Type.SQLType.IsJSON() {
			err := assignStoredJSON(dst, ch.Value)
			return err
		}
		err := assignValue(dst, ch.Value)
		return err
	}
	changed, err := ch.applyDocument(stored)
	if err != nil {
		return err
	}
	info, err := a.gen.FieldType(f)
	if err != nil {
		return err
	}
	if info.SQLType.IsJSON() {
		err = assignStoredJSON(dst, changed)
		return err
	}
	err = a.setField(dst, f, changed)
	return err
}

// writeText sets dst, an interface field, to the text of the document ch
// makes of stored; a column set to NULL holds no text.
func writeText(dst reflect.Value, ch *columnChange, stored any) error {
	document := ch.Value
	if ch.Kind != patchplan.KindSet {
		var err error
		document, err = ch.applyDocument(stored)
		if err != nil {
			return err
		}
	}
	if document == nil && ch.Kind == patchplan.KindSet {
		dst.SetZero()
		return nil
	}
	data, err := encodeJSON(document)
	if err != nil {
		return err
	}
	dst.Set(reflect.ValueOf(string(data)))
	return nil
}

// applyDocument is what ch, a change that reads its column, makes of doc,
// the column's document as a Go value encodes it. Its member writes follow
// preconditions doc did not fail (Precondition.fails).
func (ch *columnChange) applyDocument(doc any) (any, error) {
	switch ch.Kind {
	case patchplan.KindMerge:
		_, object := doc.(map[string]any)
		if ch.whole != nil && !object {
			whole, err := documentOf(ch.whole.Value)
			return whole, err
		}
		merge, err := ch.mergeDocument()
		if err != nil {
			return nil, err
		}
		merged, err := mergeInto(ch.op, doc, merge)
		if err != nil {
			return nil, err
		}
		dropEmptied(merged, ch.Drops)
		return merged, nil
	case patchplan.KindAppend:
		elems, array := doc.([]any)
		if doc != nil && !array {
			err := fmt.Errorf("the row holds %s, not an array, to append to", corebase.JSONKind(doc))
			return nil, err
		}
		for _, added := range ch.Appends {
			elems = append(elems, added.Element)
		}
		return elems, nil
	case patchplan.KindMembers:
		for _, e := range ch.Edits {
			var value any
			if !e.Remove {
				var err error
				value, err = exactjson.Document(e.Value)
				if err != nil {
					return nil, err
				}
			}
			writeMember(doc, PatchOp(e.Op), e.Member, value)
		}
		dropEmptied(doc, ch.Drops)
	}
	return doc, nil
}

// writeMember writes op to member of doc in place, making the objects on
// the way to a member it sets: what doc lacks there, its struct omitted.
func writeMember(doc any, op PatchOp, member []string, value any) {
	last := len(member) - 1
	parent, object := doc.(map[string]any)
	for _, token := range member[:last] {
		if !object {
			return
		}
		child, exists := parent[token]
		if !exists && op == PatchOpRemove {
			return
		}
		if !exists {
			child = map[string]any{}
			parent[token] = child
		}
		parent, object = child.(map[string]any)
	}
	if !object {
		return
	}
	if op == PatchOpRemove {
		delete(parent, member[last])
		return
	}
	parent[member[last]] = value
}

// fails reports whether doc, a column's document as a Go value encodes it,
// shows that the stored document does not hold what p needs. A member doc
// lacks shows it unless the encoding omits members (omitsMembers), but for
// a merge's object, which the merge writes whole where doc holds none.
func (p Precondition) fails(doc any, omits bool) bool {
	if p.refusal != nil {
		// A merge's: where the value holds no object there, the merge
		// writes it whole over the value, whatever its encoding leaves out.
		held, _ := documentMember(doc, p.Member)
		_, object := held.(map[string]any)
		absent := !object
		return absent
	}
	need := p.Member
	if !p.Exists {
		need = p.Holder()
	}
	for _, token := range need {
		parent, object := doc.(map[string]any)
		if !object {
			return true
		}
		child, exists := parent[token]
		if !exists {
			shown := !omits
			return shown
		}
		doc = child
	}
	if p.Exists {
		return false
	}
	_, object := doc.(map[string]any)
	fails := !object
	return fails
}

// omitsMembers reports whether the encoding of a Go value of t may lack
// member, or an object on the way to it, where the document the value was
// read from holds it: a struct stands on the way, which leaves out what its
// tags omit. A map, an interface and a json.RawMessage keep every member.
func omitsMembers(t reflect.Type, member []string) bool {
	for range member {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		w, wrapped := core.NullWrapperOf(t)
		if wrapped {
			t = w.ValueType()
		}
		if untypedDocument(t) {
			return false
		}
		kind := t.Kind()
		if kind != reflect.Map {
			return true
		}
		t = t.Elem()
	}
	return false
}

// holdsTimestamps reports a change of a column that holds timestamps: one,
// or an array of them. A document holds their text as it was sent, and a
// list that writes itself what its type makes of them.
func (ch *columnChange) holdsTimestamps() bool {
	if ch.Kind != patchplan.KindSet && ch.Kind != patchplan.KindAppend {
		return false
	}
	element := ch.Type.Type == core.FieldTypeArray && ch.Type.Elem == core.FieldTypeTimestamp && !ch.Type.WritesItself()
	holds := ch.Type.Type == core.FieldTypeTimestamp || element
	return holds
}

// settleTimes replaces each time.Time v holds, behind a pointer, in a
// nullable wrapper or in a slice, with the one column holds. v is the
// patched row's own (assignValue), so it is written in place.
func settleTimes(v reflect.Value, column string, holds func(string, time.Time) (time.Time, error)) error {
	t := v.Type()
	isTime := t == reflect.TypeFor[time.Time]()
	if isTime {
		at := v.Interface().(time.Time)
		held, err := holds(column, at)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(held))
		return nil
	}
	w, wrapped := core.NullWrapperOf(t)
	if wrapped {
		value, valid := w.Held(v)
		if !valid {
			return nil
		}
		err := settleTimes(value, column, holds)
		return err
	}
	kind := t.Kind()
	switch kind {
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		err := settleTimes(v.Elem(), column, holds)
		return err
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			err := settleTimes(v.Index(i), column, holds)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
