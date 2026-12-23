package filterbase

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
)

// WrittenText is a column that holds whatever text its Go type's
// driver.Valuer writes (core.TypeInfo.WritesItself), which need not be JSON
// or an array: the database can test it for NULL and reach nothing inside
// it. A document's column holds that text by its resource's declaration
// (Settled), so its field takes the NULL tests alone and offers no path,
// element or member sort key. A list of scalars' column holds it unless the
// database's catalog declares the column a native array
// (core.TypeInfo.StoredIn), which only a compiled statement's dialect
// knows.
type WrittenText struct {
	// Type is the field's type as its resource declares the column.
	Type core.TypeInfo
	// Column is the field's column, and GoType its Go type, as a refusal
	// names them.
	Column, GoType string
	// Elements reports a list of documents whose element paths generation
	// withheld, which `$some`, `$none` and `$every` would test were the
	// column JSON.
	Elements bool
}

// Settled reports a document's column, which holds the written text by
// its declaration alone; a list's catalog may declare its column a native
// array.
func (w *WrittenText) Settled() bool {
	settled := w != nil && core.IsDocument(w.Type.Type)
	return settled
}

// Reason is why the database reaches nothing inside the column, and the
// declaration that makes it hold what the database reads: JSON for a
// document, as a JSON Patch below one names, and a native array of its
// elements for a list, as an append to one names.
func (w *WrittenText) Reason() string {
	if w.Settled() {
		reason := fmt.Sprintf("column %q holds whatever text %s's Value method writes, which need not be JSON, so the database cannot reach inside it; "+
			"declare the column JSON so that it holds the value's JSON: quarry.ColumnType(%q, core.SQLJSONB), or storage:%q or storage:%q on the field for a column of text or json",
			w.Column, w.GoType, w.Column, core.StorageText, core.StorageJSON)
		return reason
	}
	reason := fmt.Sprintf("column %q holds whatever text %s's Value method writes, which need not be an array, so the database cannot reach its elements; "+
		"keep it in a native array of its elements, as the column's type in the database or quarry.ColumnType(%q, core.SQLTextArray) for text declares it",
		w.Column, w.GoType, w.Column)
	return reason
}
