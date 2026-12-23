package filter

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// fieldWrittenText is the written text field's column holds, field being
// filtered as dataType; nil where the column holds a value the database
// reads: a type that does not write itself, one declared JSON or a native
// array, one whose storage tag declares it a scalar (dataType), which
// compares as its text, and a relation, which reads its target's key.
func fieldWrittenText(g *core.SchemaGenerator, field *core.Field, dataType core.FieldType) (*filterbase.WrittenText, error) {
	held := core.IsDocument(dataType) || dataType == core.FieldTypeArray
	tags := field.Tags()
	if !held || tags.Relation != "" {
		return nil, nil
	}
	info, err := g.FieldType(field)
	if err != nil || !info.WritesItself() {
		return nil, err
	}
	column, ok, err := g.FieldColumn(field)
	if err != nil || !ok {
		return nil, err
	}
	w := &filterbase.WrittenText{Type: info, Column: column, GoType: gowalker.TypeText(valueType(field.Type()))}
	return w, nil
}

// valueType is t without its pointers and its nullable wrapper: the type
// whose Value writes the column.
func valueType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	w, wrapped := core.NullWrapperOf(t)
	if wrapped {
		value := valueType(w.ValueType())
		return value
	}
	return t
}

// refuses reports whether f does not take op because its column holds the
// text f's document type writes (filterbase.WrittenText.Settled): op is one
// f would take were the column JSON, its type's (OperatorsFor) and its
// withheld elements', and every one but the NULL tests reads more of the
// column than whether it is NULL.
func (f *FieldSchema) refuses(op FilterOperator) bool {
	written := filterbase.OfField(f).Written
	if !written.Settled() || op.IsNullTest() {
		return false
	}
	elements := written.Elements && (op == OpSome || op == OpNone || op == OpEvery)
	refuses := elements || slices.Contains(OperatorsFor(f.DataType, false), op)
	return refuses
}

// operatorRefusal is E2072 for op on f, a field that does not take it,
// saying why where f's column holds the text its type writes (refuses).
func operatorRefusal(f *FieldSchema, op FilterOperator) *quarryerr.Error {
	message := fmt.Sprintf("operator '%s' not allowed on field '%s'", op, f.ExternalName)
	if f.refuses(op) {
		message += ": " + filterbase.OfField(f).Written.Reason()
	}
	refusal := quarryerr.NewError(ECodeInvalidOperator, message, quarryerr.WithField(f.ExternalName))
	return refusal
}

// withheldReason is why s offers no field name, for a refusal's message to
// end with, where name is a member path generation withheld below a
// document column that holds the text its type writes; "" for any other
// name.
func (s *ResourceSchema) withheldReason(name string) string {
	w, ok := s.withheld[name]
	if !ok {
		return ""
	}
	reason := ": " + w.Reason()
	return reason
}

// withhold is withheld with names, paths below a column that holds w, the
// text its type writes, which the schema does not offer: a request naming
// one is refused with why.
func withhold(withheld map[string]*filterbase.WrittenText, w *filterbase.WrittenText, names []string) map[string]*filterbase.WrittenText {
	if len(names) == 0 {
		return withheld
	}
	if withheld == nil {
		withheld = map[string]*filterbase.WrittenText{}
	}
	for _, name := range names {
		withheld[name] = w
	}
	return withheld
}

// pathNames are the names a request filters paths by.
func pathNames(paths []*FieldSchema) []string {
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = p.ExternalName
	}
	return names
}

// declaresBelowWrittenText refuses the paths and elements tags, tags, of a
// document field whose column holds w, the text its type writes: each
// declares members the database cannot reach. The paths its type's
// members' own tags imply are withheld instead (withhold).
func declaresBelowWrittenText(w *filterbase.WrittenText, tags core.Tags) error {
	if !w.Settled() {
		return nil
	}
	for _, declared := range []struct{ key, value string }{{"paths", tags.Paths}, {"elements", tags.Elements}} {
		if declared.value != "" {
			err := fmt.Errorf("%s:%q: %s", declared.key, declared.value, w.Reason())
			return err
		}
	}
	return nil
}

// belowWrittenText refuses path, declared below doc, where doc's column
// holds the text its document type writes.
func belowWrittenText(path string, doc *FieldSchema) error {
	written := filterbase.OfField(doc).Written
	if !written.Settled() {
		return nil
	}
	err := fmt.Errorf("path %q: %s", path, written.Reason())
	return err
}

// elementsHeld refuses what, a condition on f's elements or f's facet,
// with code where f is a list of scalars that writes itself whose column
// the catalog d holds does not declare a native array, which would hold the
// elements (core.TypeInfo.StoredIn). A document's column holds the text by
// its declaration alone, so a filter reading inside it is refused when it
// parses.
func elementsHeld(d Dialect, f *FieldSchema, code quarryerr.Code, what string) error {
	written := filterbase.OfField(f).Written
	if written == nil || written.Settled() {
		return nil
	}
	ref, stored := f.storedColumn()
	if !stored {
		ref = ColumnRef{Table: f.Table, Column: f.Column}
	}
	declared, err := d.catalogColumn(ref.Table, ref.Column)
	if err != nil {
		err = fmt.Errorf("field %s: %w", f.ExternalName, err)
		return err
	}
	held := written.Type.StoredIn(declared)
	if !held.WritesItself() {
		return nil
	}
	message := what + ": " + written.Reason()
	refused := quarryerr.NewError(code, message, quarryerr.WithField(f.ExternalName))
	return refused
}
