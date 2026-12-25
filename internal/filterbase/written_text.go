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
	// Column is the field's column and GoType its Go type, which only
	// schema generation's errors name (Declaration).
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

// unread is what the text the column holds need not be, and so what the
// database cannot do with it.
func (w *WrittenText) unread() string {
	if w.Settled() {
		return "which need not be JSON, so the database cannot reach inside it"
	}
	return "which need not be an array, so the database cannot reach its elements"
}

// Reason is why the database reaches nothing inside the field, as a
// request's refusal says it: what the request cannot do, with no column,
// Go type or declaration, which are the server author's to read
// (Declaration).
func (w *WrittenText) Reason() string {
	reason := "the field is stored as the text its value writes for itself, " + w.unread()
	return reason
}

// Declaration is Reason as schema generation says it to the server's
// author: the column, the Go type whose Value method writes it, and the
// declaration that makes the column hold what the database reads, JSON for
// a document and a native array of its elements for a list.
func (w *WrittenText) Declaration() string {
	held := fmt.Sprintf("column %q holds the text its value writes for itself, %s: %s's Value method writes it", w.Column, w.unread(), w.GoType)
	if w.Settled() {
		declaration := fmt.Sprintf("%s; declare the column JSON so that it holds the value's JSON: quarry.ColumnType(%q, core.SQLJSONB), or storage:%q or storage:%q on the field for a column of text or json",
			held, w.Column, core.StorageText, core.StorageJSON)
		return declaration
	}
	declaration := fmt.Sprintf("%s; keep it in a native array of its elements, as the column's type in the database or quarry.ColumnType(%q, core.SQLTextArray) for text declares it",
		held, w.Column)
	return declaration
}
