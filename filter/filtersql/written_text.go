package filtersql

import (
	"fmt"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// elementsHeld refuses what, a condition on f's elements or f's facet,
// with code where f is a list of scalars that writes itself whose column
// the catalog d holds does not declare a native array, which would hold the
// elements (core.TypeInfo.StoredIn). A document's column holds the text by
// its declaration alone, so a filter reading inside it is refused when it
// parses.
func elementsHeld(d Dialect, f *filter.FieldSchema, code quarryerr.Code, what string) error {
	written := filterbase.OfField(f).Written
	if written == nil || written.Settled() {
		return nil
	}
	ref, stored := storedColumn(f)
	if !stored {
		ref = filter.ColumnRef{Table: f.Table, Column: f.Column}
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
