package engine

import (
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
	for _, column := range r.PK {
		needed[column] = true
	}
	for _, k := range keyset.Keys {
		needed[k.Column] = true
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
