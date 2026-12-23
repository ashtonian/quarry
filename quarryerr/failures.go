package quarryerr

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/observe"
)

// ErrUnsupported is an operation the provider, or the resource's
// declaration, does not support, refused before anything runs
// (quarry.ErrUnsupported).
var ErrUnsupported = errors.New("not supported")

// UnsupportedError is an operation a provider does not support
// (ErrUnsupported): Provider is the provider's name, Capability the
// operation, such as language search.
type UnsupportedError struct {
	Provider   string
	Capability string
}

func (e *UnsupportedError) Error() string {
	msg := "the " + e.Provider + " provider does not support " + e.Capability
	return msg
}

func (e *UnsupportedError) Unwrap() error { return ErrUnsupported }

// StatementError is the failure of one statement a resource ran on its
// provider, as the database or the scan of its rows reported it. Statement
// names it: a list's page, count, facets, include <field> or expand
// <field>; a query; an update's current, conflict, lock, owner, relations
// or reread; a step of the transaction an update runs in: begin,
// savepoint, release savepoint, rollback to savepoint, rollback or commit;
// or a step of the read a list asking for one snapshot runs in
// (quarry.OneSnapshot): begin, snapshot (the check that a transaction
// holds one), commit or rollback; or the read of the database's catalog
// that checks what the resources declare (quarry.Provider.Check): catalog.
// A provider with a pool names its wait for a connection acquire. Every
// provider names its statements so, for a log attribute or a metric label.
// Table is the table of the resource whose statement it is; empty for a
// transaction's own begin, commit or rollback (quarry.Provider.Begin,
// quarry.Tx), and for a read of the catalog that checks several resources.
// Err is the statement's error.
type StatementError struct {
	Table     string
	Statement string
	Err       error
}

func (e *StatementError) Error() string {
	if e.Table == "" {
		msg := e.Statement + ": " + e.Err.Error()
		return msg
	}
	msg := "quarry: " + e.Table + ": " + e.Statement + ": " + e.Err.Error()
	return msg
}

func (e *StatementError) Unwrap() error { return e.Err }

// CatalogPanicError is a read of the database's catalog
// (quarry.Provider.Check) that panicked, as an observer's panic in its
// stage does. The read answers every caller waiting on it: the caller that
// started it panics with this error while it waits, every other caller
// returns it as soon as the read ends, and no caller is answered with
// facts or a verdict, so the next check reads again. A read that panics
// once the caller that started it has stopped waiting, its ctx ended, and
// with no other caller waiting, is held: the next caller to claim the
// read, a request or a Check, returns this error, and the one after reads
// again. Value is what the panic raised, and Stack the read's goroutine's
// stack as it panicked, which a panic raised again on another goroutine
// would lose; Error reports both. errors.Is matches
// observe.ErrStagePanicked under it, and Value when it is an error.
type CatalogPanicError struct {
	// Provider is the name of the provider whose catalog was read.
	Provider string
	Value    any
	Stack    []byte
}

func (e *CatalogPanicError) Error() string {
	msg := fmt.Sprintf("quarry: %s: reading the catalog: panicked: %v\n\n%s", e.Provider, e.Value, e.Stack)
	return msg
}

func (e *CatalogPanicError) Unwrap() []error {
	unwrapped := []error{observe.ErrStagePanicked}
	value, ok := e.Value.(error)
	if ok {
		unwrapped = append(unwrapped, value)
	}
	return unwrapped
}

// DeclarationError is a constraint a resource declares that its table's
// catalog contradicts (quarry.Provider.Check): a key (quarry.PrimaryKey)
// no primary key or unique constraint of the table holds unique, a unique
// constraint (quarry.Unique) no unique index of the table holds, under its
// name and over its columns, a relation whose foreign keys do otherwise
// (quarry.OnDelete, quarry.BelongsTo), or a column a create leaves to the
// database (quarry.DatabaseDefault, quarry.DatabaseKeys) that the database
// does not fill. quarry creates no constraint, and names a write's
// violation by the declared one (ConstraintError), so the declaration and
// the migrations must agree. A database that names no unique index after
// its constraint (SQLite, which keeps no name of a UNIQUE clause) holds a
// declared constraint in any unique index over its columns. The resource
// is refused for its life, as for an *EnumMismatchError.
type DeclarationError struct {
	// Resource is the table of the resource whose declaration it is, and
	// Table the table whose catalog contradicts it.
	Resource string
	Table    string
	// Declared is the declaration, as its option is written:
	// Unique("gadgets_sku_key", "sku").
	Declared string
	// Database is what the catalog holds instead.
	Database string
}

func (e *DeclarationError) Error() string {
	msg := "quarry: " + e.Resource + ": declares " + e.Declared + ", which table " + e.Table + " does not hold: " + e.Database
	return msg
}

// EnumMismatchError is a column the resource and the database's catalog
// declare different enums of (quarry.Provider.Check): the database
// declares an enum the resource does not, the resource declares one the
// database does not, or the two list other labels or the same labels in
// another order. The resource is refused for its life.
type EnumMismatchError struct {
	// Resource is the table of the resource whose declaration it is, and
	// Relation the relation field whose table holds the column; empty for
	// a column of the resource's own table.
	Resource string
	Relation string
	// Table and Column name the column.
	Table  string
	Column string
	// Declared are the labels the resource declares (storage:"enum"), in
	// their order; nil when it declares no enum.
	Declared []string
	// Type is the type of the column's values in the database: the
	// column's type, or the type the domain it is is over. Enum reports
	// whether that is an enum, and Labels are its labels in their order.
	Type   string
	Enum   bool
	Labels []string
}

func (e *EnumMismatchError) Error() string {
	var b strings.Builder
	b.WriteString("quarry: ")
	if e.Relation != "" {
		b.WriteString(e.Resource + ": relation " + e.Relation + ": ")
	}
	b.WriteString(e.Table + "." + e.Column + ": ")
	labels := strings.Join(e.Labels, ", ")
	switch {
	case e.Declared == nil:
		fmt.Fprintf(&b, `the database declares enum %s (%s), and the resource declares no labels; declare it storage:"enum" with enum:"%s"`,
			e.Type, labels, coretext.FormatEnumTag(e.Labels))
	case !e.Enum:
		fmt.Fprintf(&b, "the resource declares enum labels (%s), and the database's column is %s, not an enum", strings.Join(e.Declared, ", "), e.Type)
	default:
		fmt.Fprintf(&b, "enum labels (%s) differ from the database's %s (%s) in members or order", strings.Join(e.Declared, ", "), e.Type, labels)
	}
	msg := b.String()
	return msg
}

// BodyReadError is a request body that could not be read to its end,
// usually a client that went away or sent less than it declared. It is no
// *Error, since no body arrived to be judged, and no defect of the server:
// a handler answers it as a bad request, or not at all when the client is
// gone. Err is the reader's error.
type BodyReadError struct {
	// Table is the resource's table.
	Table string
	// Request is the body's request: "list" or "patch".
	Request string
	Err     error
}

func (e *BodyReadError) Error() string {
	msg := fmt.Sprintf("quarry: %s: reading %s body: %v", e.Table, e.Request, e.Err)
	return msg
}

func (e *BodyReadError) Unwrap() error { return e.Err }
