// Package patchplan is a composed patch (patch.ComposedPatch) as data: what
// the update assigns to each column and why, with no SQL and no database. The
// patch package decides it and applies it to rows a store holds itself, and
// patch/patchsql renders it for a dialect, so both write what one composition
// decided. It is internal so that the plan is no part of patch's contract: an
// application composes a patch with patch.ComposePatch and renders it with
// patchsql.Render.
package patchplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/jsonmerge"
	"github.com/ashtonian/quarry/quarryerr"
)

// Update is what a composed patch writes to a row: the columns in the order
// it assigns them, the patch's, then the sets, the stamps and the counters.
// One that does not write the row has none of them.
type Update struct {
	Columns []*Column
	Sets    []Set
	Stamps  []Stamp
	// Increments are the counted columns, each set to one more than it holds.
	Increments []string
}

// Kind is how a column's operations fold.
type Kind uint8

const (
	// KindSet writes the column whole: a value, or NULL.
	KindSet Kind = iota
	// KindMerge merges an RFC 7396 object into the stored document.
	KindMerge
	// KindAppend appends elements to the stored array.
	KindAppend
	// KindMembers adds, replaces and removes members of the stored document.
	KindMembers
)

// Operation names a patch's operation in an error: its op, as the request
// spells it, and its path.
type Operation struct {
	Op   string
	Path string
}

// Column is what one column's operations fold to.
type Column struct {
	Name string
	Kind Kind
	// First is the first of the column's operations. Its path is the field's,
	// or a member's of it.
	First Operation
	// Type is the column's type, as its path and the catalog declare it: a
	// column written whole is bound and compared as it (Compared).
	Type core.TypeInfo
	// Value is what KindSet writes, nil for NULL, and Base the operation that
	// wrote it.
	Value any
	Base  Operation
	// storing computes Stored once, in stored or storeErr: a composed patch
	// may be rendered and applied from several goroutines.
	storing  sync.Once
	stored   any
	storeErr error
	// Merge is KindMerge's object. Whole, for a merge into a typed document, is
	// the KindSet of the merged object written whole, which the merge writes
	// where the column holds no object to merge into.
	Merge map[string]any
	Whole *Column
	// Wholes are the merge's objects below the field it writes whole, each
	// the JSON text to write by its pointer below the field.
	Wholes jsonmerge.Wholes
	// Appends are KindAppend's elements, in patch order.
	Appends []Append
	// Edits are KindMembers' member writes, in patch order.
	Edits []Edit
	// Drops are the maps and lists, each by its members' names below the
	// field, that a merge or the member writes may leave empty and the
	// document's type leaves out when they are empty: the update drops each
	// one it leaves empty, after the merge or the last member write.
	Drops [][]string
}

// Stored is Value's storage form, computed when it is first asked for, and nil
// with Value.
func (c *Column) Stored() (any, error) {
	if c.Value == nil {
		return nil, nil
	}
	c.storing.Do(func() {
		c.stored, c.storeErr = corevalue.StorageValue(c.Type, c.Value)
	})
	return c.stored, c.storeErr
}

// Compared is the type the column is compared, and stored, as: a document
// where its members are written over the stored one.
func (c *Column) Compared() core.TypeInfo {
	switch c.Kind {
	case KindMerge, KindMembers:
		document := core.TypeInfo{Type: core.FieldTypeJSON}
		return document
	}
	return c.Type
}

// Append is an element appended to a stored array, and the operation that
// appends it.
type Append struct {
	Operation

	Element any
}

// Edit is one add, replace or remove of a member of a stored document: Member
// is the pointer's tokens below the field, and Value the JSON text an add or
// a replace sets it to.
type Edit struct {
	Operation

	Member []string
	Remove bool
	Value  json.RawMessage
}

// Set is a column the update writes as its own change: to NULL when Null,
// else to At.
type Set struct {
	Column string
	At     time.Time
	Null   bool
}

// Stored is the value a store writes the set as: the canonical timestamp
// text a stamp is written as (corevalue.FormatTimestamp), or nil for NULL.
func (s Set) Stored() any {
	if s.Null {
		return nil
	}
	stored := corevalue.FormatTimestamp(s.At)
	return stored
}

// Stamp is a column an update stamps: at At, or the later of At and the
// stored stamp plus Step when Step is positive, or by the SQL expression SQL
// when it is set.
type Stamp struct {
	Column string
	At     time.Time
	Step   time.Duration
	SQL    string
}

// StorageError is err, from writing the value at path as its column stores
// it, as the write's error: a value no provider stores is the request's,
// naming path, before any statement runs, E2077 for an integer
// (corevalue.ErrIntegerBeyondStorage) and E2074 for a document
// (corevalue.ErrDocumentBeyondStorage); anything else is the server's.
func StorageError(path string, err error) error {
	if errors.Is(err, corevalue.ErrIntegerBeyondStorage) {
		err = quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("value for %s: %v", path, err),
			quarryerr.WithPath(path), quarryerr.WithCause(err))
		return err
	}
	if errors.Is(err, corevalue.ErrDocumentBeyondStorage) {
		err = quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("value for %s: %v", path, err),
			quarryerr.WithPath(path), quarryerr.WithCause(err))
		return err
	}
	err = fmt.Errorf("marshaling value for %s: %w", path, err)
	return err
}

// FieldPath is the path of the field the operation at path writes, or a
// member of.
func FieldPath(path string) string {
	tokens, err := core.ParsePointer(path)
	if err != nil || len(tokens) == 0 {
		return path
	}
	field := core.FormatPointer(tokens[0])
	return field
}
