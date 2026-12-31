package engine

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/jsonmask"
)

// FieldMask is a list's field mask, which every item of its page shares.
type FieldMask struct {
	// Fields are the mask's names, as the request gave them.
	Fields []string
	Names  map[string]bool
	// Members encodes an item as the JSON members the fields encode as
	// (ListRequest.FieldMembers).
	Members *jsonmask.Mask
}

// NewFieldMask is the mask of fields, which encode as members.
func NewFieldMask(fields, members []string) *FieldMask {
	m := &FieldMask{Fields: fields, Names: make(map[string]bool, len(fields)), Members: jsonmask.New(members)}
	for _, name := range fields {
		m.Names[name] = true
	}
	return m
}

// Carries reports whether an item read under m carries field: one m
// names, or any field for a nil m, an item read without a mask.
func (m *FieldMask) Carries(field string) bool {
	carries := m == nil || m.Names[field]
	return carries
}

// Carried are the fields an item read under m carries, as m names them, in
// a slice of the caller's own; nil for a nil m, which carries every field.
func (m *FieldMask) Carried() []string {
	if m == nil {
		return nil
	}
	fields := slices.Clone(m.Fields)
	return fields
}

// MarshalMasked writes item, a *T, to enc as quarry.Partial.MarshalJSONTo
// writes a row read under mask: item's encoding whole for a nil mask, and
// otherwise the members of item's JSON object the mask's fields encode as.
func MarshalMasked(enc *jsontext.Encoder, item any, mask *FieldMask) error {
	if mask == nil {
		err := jsonv2.MarshalEncode(enc, item)
		return err
	}
	masked, err := mask.Members.Append(nil, item, enc.Options())
	if err != nil {
		return err
	}
	err = enc.WriteValue(masked)
	return err
}

// PartialItem is item, a *T read under mask, as the *Partial[T] of its row
// (PartialRow), for code that serves a row without T.
func (r *Declared) PartialItem(item any, mask *FieldMask) any {
	row := reflect.ValueOf(item).Elem()
	partial := r.PartialRow(row, mask)
	return partial
}

// PartialItems are rows read under mask, each the *Partial[T] of its row
// (PartialRow), for code that serves rows without T; never nil.
func (r *Declared) PartialItems(rows RowSlice, mask *FieldMask) []any {
	items := make([]any, rows.Len())
	for i := range items {
		row := rows.at(i)
		items[i] = r.PartialRow(row, mask)
	}
	return items
}

// maskColumns are the columns a page under the mask fields reads, in the
// order the resource reads them: each field's column, the key's and the
// keyset's, whose values the page's cursors and includes read from its
// items. Nil when that is every column the resource reads.
func (r *Core) maskColumns(fields []string, keyset filter.CursorPlan) []string {
	needed := make(map[string]bool, len(fields)+len(r.PK)+len(keyset.Keys))
	for _, name := range fields {
		column := r.maskable[name].column
		if column != "" {
			needed[column] = true
		}
	}
	for _, k := range keyset.Keys {
		needed[k.Column] = true
	}
	columns := r.pageColumns(needed)
	return columns
}

// pageColumns are needed and the key's columns, in the order the resource
// reads them: nil when that is every column it reads.
func (r *Core) pageColumns(needed map[string]bool) []string {
	for _, column := range r.PK {
		needed[column] = true
	}
	columns := make([]string, 0, len(needed))
	for _, column := range r.read {
		if needed[column] {
			columns = append(columns, column)
		}
	}
	if len(columns) == len(r.read) {
		return nil
	}
	return columns
}
