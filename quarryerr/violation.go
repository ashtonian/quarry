package quarryerr

import (
	"errors"
	"strconv"
	"strings"
)

// ErrConflict is a write refused because a unique constraint, or the key,
// already holds one of its rows' values (*ConstraintError of kind
// ConstraintUnique).
var ErrConflict = errors.New("a unique constraint already holds the value")

// ConstraintKind is the kind of database constraint a write violated.
type ConstraintKind uint8

const (
	// ConstraintUnique is a unique constraint or the key: the value is held
	// already. It matches ErrConflict.
	ConstraintUnique ConstraintKind = iota + 1
	// ConstraintReference is a foreign key: a delete its referencing rows
	// restrict, or a write naming a row the referenced table lacks.
	ConstraintReference
	// ConstraintCheck is a check constraint the row does not satisfy.
	ConstraintCheck
	// ConstraintNotNull is a column that takes no NULL and was given no
	// value: one a create's body left out with no default to fill it, or
	// one a body or a patch set to null.
	ConstraintNotNull
	// ConstraintRange is what a column's type holds: a string longer than
	// the length it declares, or a number outside its range. PostgreSQL and
	// CockroachDB refuse such a value, and quarry one they would store as a
	// value no answer carries: a timestamp they would round past the year
	// 9999, a time of day to 24:00:00, and a number CockroachDB would store
	// in a REAL column as an infinity or zero. SQLite stores it. It is
	// also a value past a size limit of PostgreSQL's own, such as an index
	// entry's, whatever length its column declares.
	ConstraintRange
)

func (k ConstraintKind) String() string {
	switch k {
	case ConstraintUnique:
		return "unique"
	case ConstraintReference:
		return "foreign key"
	case ConstraintCheck:
		return "check"
	case ConstraintNotNull:
		return "not null"
	case ConstraintRange:
		return "range"
	}
	unknown := "constraint kind " + strconv.Itoa(int(k))
	return unknown
}

// ConstraintError is a write the database refused for violating a
// constraint, as a provider classifies it: every provider classifies a
// unique constraint the resource declares (quarry.Unique) by its name
// and its columns, the key by its columns, and a column that takes no
// NULL by the member a body gives its value by (Members), alike. Err is
// the driver's error. It is the cause of the *StatementError naming
// the stage whose statement violated it, which names the table: the commit
// for a constraint the database checks only there. A value the database would
// store as one no answer carries (ConstraintRange) is refused before any
// statement: no *StatementError is above it, and Err says why.
type ConstraintError struct {
	// Table is the table of the resource whose write it was. The COMMIT of a
	// transaction a caller holds (quarry.Tx) may settle several resources'
	// writes, so its violation names the table the database reports, empty
	// where it reports none (SQLite), and no Key, Members or Index.
	Table string
	Kind  ConstraintKind
	// Key reports a violation of the key, whose Constraint is empty and
	// whose Columns are the key columns. A provider tells the key by the
	// columns the database reports (SQLite) or by the name of the key's
	// constraint its catalog read (PostgreSQL, CockroachDB), so one that
	// reads no constraint (SkipCatalogCheck) leaves it unset there and
	// names the database's constraint.
	Key bool
	// Constraint is the constraint's name: a declared unique constraint's,
	// or the name the database reports for any other; empty for the key,
	// and where the database reports none (SQLite's foreign keys and
	// undeclared unique indexes).
	Constraint string
	// Columns are the constraint's columns: a declared unique
	// constraint's or the key's, in their declared order; otherwise those
	// the database reports or its catalog declares for a table the write
	// wrote, nil where neither tells. A ConstraintNotNull
	// violation's is the column that takes no NULL, and a ConstraintRange
	// violation's the column that cannot hold the value written, nil where
	// that is not known.
	Columns []string
	// Members are the JSON names of the row's members that gave the refused
	// value. The write is then the client's to correct. They are none where
	// the server filled the column (a key it generates, a default, the
	// tenant, a lifecycle or server field), whose value is the server's
	// failure, for a column the update did not write, and for one the
	// database reports as another table's.
	//
	// A ConstraintUnique or ConstraintReference violation names the members of
	// the constraint's columns, in their order, those of the row Index names
	// or, where it names none, of any row the statement wrote. It names none
	// where the columns are not known: a foreign key of SQLite, which reports
	// neither its name nor its columns, or any constraint the database reports
	// by a name no read of the catalog found (SkipCatalogCheck). A
	// ConstraintNotNull violation names one member: one a create's body may
	// carry, for an insert, and one the patch or the replace body wrote, for
	// an update. A ConstraintRange violation names the member whose value its
	// column cannot hold, or a relation's whose keys the pair table cannot;
	// where the values written do not tell, as when a generated column
	// overflows, it names every member that may have given it. For a value
	// past a size limit of PostgreSQL's own, those are the members whose value
	// is long enough to pass one alone, or every member that gave text, an
	// array or a document where none is. They are none for a check.
	Members []string
	// Index is the row of the write's batch that violated it, from zero; -1
	// where it is not known. A database names no row of a statement that
	// wrote several. For the key and a declared unique constraint, a create
	// reads whose values are held once the database has refused it, and
	// Index is the first such row: -1 where the read finds none, the value
	// having been freed since. For a value out of range the values written
	// tell it.
	Index int
	Err   error
}

func (e *ConstraintError) Error() string {
	var b strings.Builder
	switch {
	case e.Key:
		b.WriteString("the key (" + strings.Join(e.Columns, ", ") + ") holds the value already" + e.givenBy())
	case e.Kind == ConstraintUnique:
		b.WriteString("the unique constraint " + e.described() + " holds the value already" + e.givenBy())
	case e.Kind == ConstraintReference:
		b.WriteString("the foreign key " + e.described() + " refuses the write" + e.givenBy())
	case e.Kind == ConstraintNotNull:
		b.WriteString(e.withoutValue())
	case e.Kind == ConstraintRange:
		b.WriteString(e.outOfRange())
	default:
		b.WriteString("the " + e.Kind.String() + " constraint " + e.described() + " refuses the row")
	}
	if e.Index >= 0 {
		b.WriteString(" (row " + strconv.Itoa(e.Index) + ")")
	}
	if e.Err != nil {
		b.WriteString(": " + e.Err.Error())
	}
	msg := b.String()
	return msg
}

// described is the constraint's name and its columns, as much of either
// as is known.
func (e *ConstraintError) described() string {
	name := e.Constraint
	if name == "" {
		name = "(unnamed)"
	}
	if len(e.Columns) == 0 {
		return name
	}
	described := name + " (" + strings.Join(e.Columns, ", ") + ")"
	return described
}

// withoutValue describes a ConstraintNotNull violation: the column as far
// as the database reports it, and the member a body gives its value by.
func (e *ConstraintError) withoutValue() string {
	described := "a column that takes no NULL has no value"
	if len(e.Columns) > 0 {
		described = "the column " + strings.Join(e.Columns, ", ") + " takes no NULL and has no value"
	}
	described += e.givenBy()
	return described
}

// outOfRange describes a ConstraintRange violation: the column, where the
// values written tell it, and the members that may have given the value.
func (e *ConstraintError) outOfRange() string {
	described := "a column cannot hold the value written"
	if len(e.Columns) > 0 {
		described = "the column " + strings.Join(e.Columns, ", ") + " cannot hold the value written"
	}
	described += e.givenBy()
	return described
}

// givenBy names Members after a description, nothing for none.
func (e *ConstraintError) givenBy() string {
	if len(e.Members) == 0 {
		return ""
	}
	quoted := make([]string, len(e.Members))
	for i, member := range e.Members {
		quoted[i] = strconv.Quote(member)
	}
	noun := " (member "
	if len(quoted) > 1 {
		noun = " (members "
	}
	if len(quoted) > 1 && e.Kind == ConstraintRange {
		noun = " (one of members "
	}
	named := noun + strings.Join(quoted, ", ") + ")"
	return named
}

// Is matches ErrConflict for a unique constraint.
func (e *ConstraintError) Is(target error) bool {
	matched := target == ErrConflict && e.Kind == ConstraintUnique
	return matched
}

func (e *ConstraintError) Unwrap() error { return e.Err }
