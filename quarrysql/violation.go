package quarrysql

import (
	"errors"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// SQLite's extended result codes of the constraint violations the
// provider classifies.
const (
	constraintCheck      = 275
	constraintForeignKey = 787
	constraintNotNull    = 1299
	constraintPrimaryKey = 1555
	constraintTrigger    = 1811
	constraintUnique     = 2067
)

// The messages SQLite writes for the violations it classifies
// (sqlite3_errmsg), which every driver's error carries: a unique
// violation's names its columns as table.column, or the index over an
// expression it violated; a check's names its constraint, or its
// expression when it has no name; a NOT NULL's names its column as
// table.column; a foreign key's names nothing.
const (
	uniqueFailed     = "UNIQUE constraint failed: "
	checkFailed      = "CHECK constraint failed: "
	notNullFailed    = "NOT NULL constraint failed: "
	foreignKeyFailed = "FOREIGN KEY constraint failed"
)

// coded is a driver's error that reports SQLite's extended result code,
// as modernc.org/sqlite's does, and appends it to SQLite's message as
// " (2067)".
type coded interface {
	error
	Code() int
}

// violation is the constraint violation err, a statement's failure,
// reports. Its kind is the extended result code's where the driver
// reports one (SQLITE_CONSTRAINT_UNIQUE and _PRIMARYKEY, _FOREIGNKEY,
// _CHECK, _NOTNULL), so a trigger's RAISE of the same text is none, and
// the message's otherwise. SQLite carries out ON DELETE RESTRICT as a
// trigger, so a foreign key's message under SQLITE_CONSTRAINT_TRIGGER is a
// reference's violation, a RAISE of that text included: nothing tells the
// two apart. Its columns and their table, or the constraint's name, are the
// message's: the driver's own, without the code it appends.
func violation(err error) (backend.Violation, bool) {
	msg := err.Error()
	driver, hasCode := errors.AsType[coded](err)
	if hasCode {
		appended := " (" + strconv.Itoa(driver.Code()) + ")"
		msg = strings.TrimSuffix(driver.Error(), appended)
	}
	kind, detail, found := constraintMessage(msg)
	if !found {
		return backend.Violation{}, false
	}
	if hasCode {
		codedKind, ok := constraintKind(driver.Code())
		restricts := driver.Code() == constraintTrigger && kind == quarryerr.ConstraintReference
		if !ok && !restricts {
			return backend.Violation{}, false
		}
		if ok {
			kind = codedKind
		}
	}
	v := backend.Violation{Kind: kind, Err: err}
	switch kind {
	case quarryerr.ConstraintUnique:
		v.Constraint, v.Table, v.Columns = uniqueDetail(detail)
	case quarryerr.ConstraintCheck:
		v.Constraint = detail
	case quarryerr.ConstraintNotNull:
		table, column := qualifiedColumn(detail)
		v.Table, v.Columns = table, []string{column}
	}
	return v, true
}

// constraintKind is the kind of violation an extended result code
// reports.
func constraintKind(code int) (quarryerr.ConstraintKind, bool) {
	switch code {
	case constraintUnique, constraintPrimaryKey:
		return quarryerr.ConstraintUnique, true
	case constraintForeignKey:
		return quarryerr.ConstraintReference, true
	case constraintCheck:
		return quarryerr.ConstraintCheck, true
	case constraintNotNull:
		return quarryerr.ConstraintNotNull, true
	}
	return 0, false
}

// constraintMessage finds SQLite's message of a violation in msg, a
// driver's error text ending with it, and is its kind and what follows
// the message's prefix.
func constraintMessage(msg string) (quarryerr.ConstraintKind, string, bool) {
	if strings.Contains(msg, foreignKeyFailed) {
		return quarryerr.ConstraintReference, "", true
	}
	for _, m := range []struct {
		prefix string
		kind   quarryerr.ConstraintKind
	}{{uniqueFailed, quarryerr.ConstraintUnique}, {checkFailed, quarryerr.ConstraintCheck}, {notNullFailed, quarryerr.ConstraintNotNull}} {
		_, detail, found := strings.Cut(msg, m.prefix)
		if found {
			return m.kind, detail, true
		}
	}
	return 0, "", false
}

// uniqueDetail is a unique violation's detail as the index over an
// expression it names (index 'name'), or as the table and columns it names,
// each column written table.column.
func uniqueDetail(detail string) (index, table string, columns []string) {
	name, isIndex := strings.CutPrefix(detail, "index '")
	if isIndex {
		name = strings.TrimSuffix(name, "'")
		return name, "", nil
	}
	parts := strings.Split(detail, ", ")
	columns = make([]string, len(parts))
	for i, part := range parts {
		table, columns[i] = qualifiedColumn(part)
	}
	return "", table, columns
}

// qualifiedColumn is the table, "" for none, and the column of name, a column
// as SQLite's messages write one: table.column.
func qualifiedColumn(name string) (table, column string) {
	table, column, qualified := strings.Cut(name, ".")
	if !qualified {
		return "", name
	}
	return table, column
}
