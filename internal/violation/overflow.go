package violation

import (
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// A database that stores another value in place of one its column cannot hold
// raises nothing, and no answer can carry what it stored: JSON has no
// infinity, a timestamp no year past 9999 and a time of day no 24:00:00. Such
// a value is refused before the write's first statement.

var (
	errRealOverflow      = errors.New("the database would store an infinity or zero in its place")
	errTimestampOverflow = errors.New("the database would round it past the year 9999")
	errTimeOverflow      = errors.New("the database would round it to 24:00:00")
)

// Overflows finds the values a write of Resource's table gives columns that
// Dialect's database would overflow, by what Catalog declares of them.
type Overflows struct {
	Resource *backend.Resource
	Catalog  core.Catalog
	Dialect  sqlwrite.Dialect
}

// Insert is the violation of r, nil for none.
func (o Overflows) Insert(r backend.InsertRequest) *quarryerr.ConstraintError {
	if o.insertOverflows(r) {
		w := OfInsert(r, 0, len(r.Rows))
		err := o.find(w)
		return err
	}
	if len(r.Relations) == 0 || !o.pairsOverflow() {
		return nil
	}
	err := o.find(OfInsertRelations(r))
	return err
}

// Update is the violation of r, nil for none.
func (o Overflows) Update(r backend.UpdateRequest) *quarryerr.ConstraintError {
	judged := o.judgedColumns()
	if o.patchOverflows(r.Patch, judged) {
		err := o.find(OfUpdate(r))
		return err
	}
	if !o.pairsOverflow() {
		return nil
	}
	err := o.find(OfUpdateRelations(r))
	return err
}

// UpdateBatch is the violation of r, nil for none.
func (o Overflows) UpdateBatch(r backend.UpdateBatchRequest) *quarryerr.ConstraintError {
	judged := o.judgedColumns()
	for _, row := range r.Rows {
		if o.patchOverflows(row.Patch, judged) {
			err := o.find(OfUpdateBatch(r))
			return err
		}
	}
	return nil
}

// find is the violation of w: of a value a body gave before one the server
// filled, as blameRange has it.
func (o Overflows) find(w Written) *quarryerr.ConstraintError {
	var filled *quarryerr.ConstraintError
	for _, row := range w.Rows {
		for _, v := range row.Values {
			v.Declared = o.declared(row.Table, v.Column)
			judge, cause := o.judge(v.Declared)
			if judge == nil {
				continue
			}
			verdict := v.judged(judge)
			if verdict != fitRefused {
				continue
			}
			err := &quarryerr.ConstraintError{Table: o.Resource.Table, Kind: quarryerr.ConstraintRange, Columns: []string{v.Column}, Index: row.Index, Err: cause}
			if v.Member != "" {
				err.Members = []string{v.Member}
				return err
			}
			if filled == nil {
				filled = err
			}
		}
	}
	return filled
}

// insertOverflows reports whether a row of r gives a column a value the
// database would overflow. It reads the values of the few columns that may,
// where OfInsert composes every one with its member: an insert of thousands
// of rows is held to it.
func (o Overflows) insertOverflows(r backend.InsertRequest) bool {
	for at, name := range r.Columns {
		column := o.declared(o.Resource.Table, name)
		judge, _ := o.judge(column)
		if judge == nil {
			continue
		}
		for _, row := range r.Rows {
			v := Value{Declared: column, Stored: row[at]}
			verdict := v.judged(judge)
			if verdict == fitRefused {
				return true
			}
		}
	}
	return false
}

// judgedColumn is a column the database may overflow: its type as the column
// stores it, what the catalog declares of it, and what judges its values
// (judge).
type judgedColumn struct {
	stored   core.TypeInfo
	declared core.CatalogColumn
	judge    func(string) fit
}

// judgedColumns are the table's, by name, which hold for every row of a write.
func (o Overflows) judgedColumns() map[string]judgedColumn {
	judged := map[string]judgedColumn{}
	for _, c := range o.Resource.TableColumns {
		declared := o.declared(o.Resource.Table, c.Name)
		judge, _ := o.judge(declared)
		if judge != nil {
			judged[c.Name] = judgedColumn{stored: c.Type.StoredIn(declared), declared: declared, judge: judge}
		}
	}
	return judged
}

// patchOverflows reports whether an operation of p gives one of the judged
// columns a value the database would overflow.
func (o Overflows) patchOverflows(p *patch.ParsedPatch, judged map[string]judgedColumn) bool {
	if len(judged) == 0 {
		return false
	}
	for _, op := range p.Operations() {
		column, ok := judged[op.Schema.SQLColumn]
		if !ok || op.Op == patch.PatchOpTest {
			continue
		}
		v := operationValue(op, column.stored)
		v.Declared = column.declared
		verdict := v.judged(column.judge)
		if verdict == fitRefused {
			return true
		}
	}
	return false
}

// pairsOverflow reports whether the table of one of the resource's relations
// has a column the database may overflow.
func (o Overflows) pairsOverflow() bool {
	for _, rel := range o.Resource.Relations() {
		for _, column := range o.Catalog[rel.JoinTable] {
			judge, _ := o.judge(column)
			if judge != nil {
				return true
			}
		}
	}
	return false
}

// judge is how a value of column is told from one the database would
// overflow, and why it refuses one; nil where the database holds its values
// to the column's type itself.
func (o Overflows) judge(column core.CatalogColumn) (judge func(string) fit, cause error) {
	base := strings.TrimSuffix(column.Base, "[]")
	switch base {
	case "real":
		if !o.Dialect.StoresOverflow() {
			return nil, nil
		}
		judge = floatRange(32)
		return judge, errRealOverflow
	case baseTimestamp, "timestamp without time zone":
		judge = func(text string) fit {
			verdict := o.timestampFit(column, text)
			return verdict
		}
		return judge, errTimestampOverflow
	case "time without time zone":
		// A time of day is sent to the microsecond (rowtype.ParseLocalTime).
		if column.Resolution <= time.Microsecond {
			return nil, nil
		}
		judge = func(text string) fit {
			verdict := timeFit(column, text)
			return verdict
		}
		return judge, errTimeOverflow
	}
	return nil, nil
}

// baseTimestamp is the catalog's name of a TIMESTAMPTZ.
const baseTimestamp = "timestamp with time zone"

// timestampFit is whether text, a timestamp in RFC 3339's form, is before the
// year 10000 as column holds it. Only one of the year's last days can round
// into the next, so no other is parsed.
//
// CockroachDB rounds to a coarser column at once or through the microsecond,
// and an appended element or a pair's key not to the column's precision at
// all, by the statement. A value one of them would carry past the year is
// refused for each, so that no write takes what another refuses.
func (o Overflows) timestampFit(column core.CatalogColumn, text string) fit {
	near := strings.HasPrefix(text, "9999-12-3")
	if !near {
		return fitHeld
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return fitUnknown
	}
	held := sqlwrite.HeldTimestamp(o.Dialect, column, at.UTC())
	_, err = corevalue.NormalizeScalar(core.FieldTypeTimestamp, reflect.Invalid, held)
	verdict := fitWhere(err == nil)
	return verdict
}

// timeFit is whether text, a time of day, is before midnight as column holds
// it.
func timeFit(column core.CatalogColumn, text string) fit {
	at, err := time.Parse(time.TimeOnly, text)
	if err != nil {
		return fitUnknown
	}
	held := at.Round(column.Resolution)
	verdict := fitWhere(held.Day() == at.Day())
	return verdict
}

// declared is what the catalog declares of column of table. Where it says
// nothing (a provider that skips the catalog check), a field that holds
// timestamps is taken to have a TIMESTAMPTZ column: its rounding needs no
// more than the field's type.
func (o Overflows) declared(table, column string) core.CatalogColumn {
	declared, ok := o.Catalog.Column(table, column)
	if ok || table != o.Resource.Table {
		return declared
	}
	t := o.typeOf(column)
	switch {
	case t.Type == core.FieldTypeTimestamp:
		declared.Base = baseTimestamp
	case t.Type == core.FieldTypeArray && t.Elem == core.FieldTypeTimestamp:
		declared.Base = baseTimestamp + "[]"
	}
	return declared
}

// typeOf is the type of the resource's column, zero for one it lacks.
func (o Overflows) typeOf(column string) core.TypeInfo {
	for _, c := range o.Resource.TableColumns {
		if c.Name == column {
			return c.Type
		}
	}
	return core.TypeInfo{}
}
