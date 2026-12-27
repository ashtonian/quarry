package filterbase

// ElementColumn is the SQL an unbound element field or element path reads
// until a predicate on the elements binds it to its own element alias. It
// only labels the placeholder: a field's Role, not this text, marks one.
const ElementColumn = "elem__"

// Role is what a field of an element condition stands for until it is
// bound to one element.
type Role uint8

const (
	// RoleNone is a field read from a row: a column or a path.
	RoleNone Role = iota
	// RoleElement is a scalar array's element.
	RoleElement
	// RoleElementPath is a path into one element of a JSON array document.
	RoleElementPath
)

// Column is a table's column, or the expression read in its place: the
// fields of filter.ColumnRef, which this package cannot name.
type Column struct {
	Table  string
	Column string
	Expr   string
}

// Field is quarry's own record on a field schema. No application reads or
// sets it, so it is no exported field of the schema.
type Field struct {
	// Role marks the fields `$some` / `$none` conditions stand on until the
	// builder or an evaluator binds them to one element. It is not a
	// field of the schema so that no declared column, whatever its name,
	// reads as one.
	Role Role
	// Stored is the table column a field that reads one through something
	// else holds its values in: the column of a key or a lookup read
	// through its qualified name, of a field moved onto an alias of its
	// table, or the array column of an element.
	Stored Column
	// Written is the text the field's column holds where its type writes
	// itself: a document's field takes the NULL tests alone, and a list's
	// operators but those read the column only where the catalog declares
	// it a native array. Nil for any other field.
	Written *WrittenText
}

// FieldState carries a Field inside the schema type that embeds it. It
// holds the record in an unexported field, since embedding the record
// itself would promote Role, Stored and Written into the schema type.
type FieldState struct{ field Field }

func (s *FieldState) fieldRecord() *Field {
	record := &s.field
	return record
}

// FieldHolder is a schema type that embeds a FieldState.
type FieldHolder interface{ fieldRecord() *Field }

// OfField is the record h carries, to read or to set.
func OfField(h FieldHolder) *Field {
	record := h.fieldRecord()
	return record
}

// IsElement reports the element field of a scalar array.
func IsElement(h FieldHolder) bool {
	ok := h.fieldRecord().Role == RoleElement
	return ok
}

// IsElementPath reports an element path of a JSON array document, which
// reads one element rather than a column.
func IsElementPath(h FieldHolder) bool {
	ok := h.fieldRecord().Role == RoleElementPath
	return ok
}

// Path is quarry's own record on a JSON path. The builder sets it for
// `$some` / `$none` conditions and facets on scalar arrays; no schema
// declares one.
type Path struct {
	// Element makes the path read one array element: Alias is a row of the
	// dialect's element table and the path has no segments.
	Element bool
	// ColumnElement marks an array column's element, which SQLite holds as
	// JSON text too: it reads as the column's value, not as a document
	// member, so a number element has no member bound.
	ColumnElement bool
	Alias         string
	// BindsKey marks a path a policy names by a key of its own
	// (filter.PolicyConstraint.Key), which may be any text: the builder binds
	// the key as a parameter, and Key is what the dialect reads the member
	// by, the placeholder. A path a schema declares is written into the SQL.
	BindsKey bool
	Key      string
}

// PathState carries a Path inside the path type that embeds it, as
// FieldState carries a Field.
type PathState struct{ path Path }

func (s *PathState) pathRecord() *Path {
	record := &s.path
	return record
}

// PathHolder is a path type that embeds a PathState.
type PathHolder interface{ pathRecord() *Path }

// OfPath is the record h carries, to read or to set.
func OfPath(h PathHolder) *Path {
	record := h.pathRecord()
	return record
}
