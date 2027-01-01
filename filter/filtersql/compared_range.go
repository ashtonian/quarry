package filtersql

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
)

// A number compared with a column narrower than its field (a smallint or an
// integer one, a real one) binds as the widest type of its kind. Typed as the
// column, a number past the column's range fails the statement, where the
// comparison has an answer: no row holds the number, and each one's is less or
// greater. The operators between types of one kind are of one family, so the
// column's index serves the comparison as it does one of the column's type.

// widerNumber is the type a value of a field of type kind binds as to compare
// with a column of type base: "" for base itself, where it is no narrower.
func (postgresDialect) widerNumber(kind core.FieldType, base string) string {
	switch base {
	case "smallint", "integer":
		if kind == core.FieldTypeInt {
			return "bigint"
		}
	case "real":
		if kind == core.FieldTypeFloat {
			return "double precision"
		}
	}
	return ""
}

// widerNumber is postgresDialect.widerNumber, of integers alone: a FLOAT4 is a
// FLOAT8 in every expression.
func (cockroachDialect) widerNumber(kind core.FieldType, base string) string {
	narrow := base == "smallint" || base == "integer"
	if narrow && kind == core.FieldTypeInt {
		return "INT8"
	}
	return ""
}

// widerNumber is none: SQLite compares any two numbers.
func (sqliteDialect) widerNumber(core.FieldType, string) string { return "" }

// numberParam is param, one number compared with f's values, as PostgreSQL
// must be told it is typed (comparedType).
func (d postgresDialect) numberParam(f *filter.FieldSchema, param string) string {
	wider := comparedType(d, f)
	if wider == "" {
		return param
	}
	cast := param + "::" + wider
	return cast
}

// numberParam is param: CockroachDB compares one number with a column of any
// width, but where it folds an equality (unfoldedEquality).
func (cockroachDialect) numberParam(_ *filter.FieldSchema, param string) string { return param }

// numberParam is param: SQLite compares any two numbers.
func (sqliteDialect) numberParam(_ *filter.FieldSchema, param string) string { return param }

// numberKind is the type of the numbers f holds, itself or as an array's
// elements: "" for a field of another type, and for one that reads a path,
// whose member no column types.
func numberKind(f *filter.FieldSchema) core.FieldType {
	kind := f.DataType
	if kind == core.FieldTypeArray {
		kind = f.Elem
	}
	number := kind == core.FieldTypeInt || kind == core.FieldTypeFloat
	if f.Path != nil || !number {
		return ""
	}
	return kind
}

// comparesNumbers reports whether f's values are numbers a column types
// (numberKind).
func comparesNumbers(f *filter.FieldSchema) bool {
	kind := numberKind(f)
	compares := kind != ""
	return compares
}

// computedInteger reports whether f reads an integer, or an array of them,
// through an expression, whose type no catalog declares.
func computedInteger(f *filter.FieldSchema) bool {
	_, stored := storedColumn(f)
	computed := !stored && f.Expr != "" && numberKind(f) == core.FieldTypeInt
	return computed
}

// declaredBase is the type d's catalog declares of the column f compares, or
// of its elements: "" where f reads no column, and where the catalog lacks its
// table, whose column then types the value.
func declaredBase(d Dialect, f *filter.FieldSchema) string {
	ref, stored := storedColumn(f)
	if !stored {
		return ""
	}
	declared, err := d.catalogColumn(ref.Table, ref.Column)
	if err != nil {
		return ""
	}
	base := strings.TrimSuffix(declared.Base, "[]")
	return base
}

// comparedType is the type the numbers compared with f's values, one or a set,
// bind as (widerNumber): "" where f's column types them. An expression that
// reads an integer may be of any width.
func comparedType(d Dialect, f *filter.FieldSchema) string {
	kind := numberKind(f)
	switch {
	case kind == "":
		return ""
	case computedInteger(f):
		wider := d.widerNumber(kind, "integer")
		return wider
	}
	wider := d.widerNumber(kind, declaredBase(d, f))
	return wider
}

// comparedNumber is text, a number compared with f's values as a parameter of
// comparedType: rounded as a real column rounds what it stores, so 0.1 meets
// the 0.1 the column holds, but for a number past the column's range, which
// has no such value.
func comparedNumber(d Dialect, f *filter.FieldSchema, text string) string {
	kind := numberKind(f)
	wider := comparedType(d, f)
	if kind != core.FieldTypeFloat || wider == "" {
		return text
	}
	beyond := beyondRange("real", text)
	if beyond != 0 {
		return text
	}
	number, err := strconv.ParseFloat(text, 32)
	if err != nil {
		return text
	}
	rounded := pgFloatText(number)
	return rounded
}

// beyondRange is where the number text stands to those a column of type base
// holds: below them (-1), above them (1), or among them (0), as for a base of
// no known range. A number so small that a real column holds it as zero is
// beyond it, on its own side of zero.
func beyondRange(base, text string) int {
	if base == "real" {
		number, err := strconv.ParseFloat(text, 64)
		if err != nil || number == 0 || math.IsInf(number, 0) || math.IsNaN(number) {
			return 0
		}
		rounded := float64(float32(number))
		if rounded != 0 && !math.IsInf(rounded, 0) {
			return 0
		}
		if number < 0 {
			return -1
		}
		return 1
	}
	least, greatest, integer := corebase.IntegerRange(base)
	if !integer {
		return 0
	}
	number, err := strconv.ParseInt(text, 10, 64)
	switch {
	case err != nil:
		return 0
	case number < least:
		return -1
	case number > greatest:
		return 1
	}
	return 0
}

// pgNumbersCondition compares expr, the array f reads, with texts, numbers, by
// op (pgArrayCondition). An array compares with one of its own type alone, so
// a number the column's elements cannot be binds as NULL, which no array
// contains or overlaps; an expression that reads integers, whose type is not known,
// is read as bigint[].
func pgNumbersCondition(d postgresFamily, f *filter.FieldSchema, expr, op string, texts []string, bind func(any) string) string {
	if computedInteger(f) {
		literal := pgArray(texts)
		condition := "(" + expr + ")::bigint[]" + op + bind(literal) + "::bigint[]"
		return condition
	}
	base := declaredBase(d, f)
	elements := make([]string, len(texts))
	for i, text := range texts {
		elements[i] = text
		beyond := beyondRange(base, text)
		if beyond != 0 {
			elements[i] = "NULL"
		}
	}
	literal := "{" + strings.Join(elements, ",") + "}"
	condition := expr + op + bind(literal)
	return condition
}

// unfoldedEquality is the operator `$eq` of value compares f's column by on
// CockroachDB: `>` for an integer above every one the column holds and `<` for
// one below, which are false of every row's number and Unknown of NULL, as
// `=` is. CockroachDB replaces a column that equals a constant by the constant
// in the statement's other conditions on it, cast to the column's type, which
// fails the statement for a number the type cannot hold.
func unfoldedEquality(d cockroachDialect, f *filter.FieldSchema, value any) (filter.FilterOperator, error) {
	wider := comparedType(d, f)
	if f.DataType != core.FieldTypeInt || wider == "" {
		return filter.OpEq, nil
	}
	text, present, err := pgValueText(core.TypeInfo{Type: f.DataType, NumberKind: f.NumberKind}, value)
	if err != nil {
		err = fmt.Errorf("field %s: %w", f.ExternalName, err)
		return "", err
	}
	if !present {
		return filter.OpEq, nil
	}
	base := declaredBase(d, f)
	beyond := beyondRange(base, text)
	switch beyond {
	case -1:
		return filter.OpLt, nil
	case 1:
		return filter.OpGt, nil
	}
	return filter.OpEq, nil
}
