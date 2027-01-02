package filtersql

import (
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/decimals"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// pathDocument is the SQL that reads the path's document: its column, or the
// element row's alias.
func pathDocument(p *filter.JSONPath, d dialect.Dialect) string {
	record := filterbase.OfPath(p)
	if record.Element {
		return record.Alias
	}
	document := columnSQL(d, p.Table, p.Column, p.Expr)
	return document
}

// typedValue is a value of dataType as a statement finds it: column of table,
// or expr where that reads it, or the document member at path.
type typedValue struct {
	table, column, expr string
	path                *filter.JSONPath
	dataType            core.FieldType
}

// read is the SQL expression of v, for a filter, a facet and a sort alike, so
// that one index serves them: its column (a decimal column as the dialect's
// exact decimal, an interval as what compares it by value, its
// Dialect.intervalOrder, which no statement reads back), or for a path the
// dialect's typed extraction, an interval element's through intervalOrder too.
// An interval array column is the column itself, whose containment compares its
// elements by value.
func (v typedValue) read(d Dialect) string {
	var held string
	if v.path != nil {
		held = d.PathExpr(v.path, v.dataType)
	} else {
		held = columnSQL(d, v.table, v.column, v.expr)
	}
	switch {
	case v.dataType == core.FieldTypeInterval:
		order := d.intervalOrder(intervalColumn(held))
		return order
	case v.dataType == core.FieldTypeDecimal && v.path == nil:
		// A path's extraction is the exact decimal already.
		exact := d.decimalValue(DecimalColumn(held))
		return exact
	}
	return held
}

// FieldExpr is the SQL expression of a field's value (typedValue.read).
func FieldExpr(d Dialect, f *filter.FieldSchema) string {
	v := typedValue{table: f.Table, column: f.Column, expr: f.Expr, path: f.Path, dataType: f.DataType}
	expr := v.read(d)
	return expr
}

const (
	timestampRegex = `^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`
	uuidRegex      = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
)

// pgMember is the jsonb member of doc at p's segments, read one object member
// at a time with ->, and pgMemberText its text, the last member read with ->>.
// Both operators take a text key, which reads an object's member and is NULL
// on an array or a scalar: no segment is read as an array subscript or a
// NULL element, as a text[] path given to #> reads `0` or `null`, so
// PostgreSQL reads the member the reference rule (jsondoc.MemberAt) reads.
// Each key is a string literal (QuoteLiteral), whatever its segment holds,
// or the placeholder of a key the builder bound (filterbase.Path.BindsKey).
func pgMember(d dialect.Dialect, doc string, p *filter.JSONPath) string {
	member := doc + " -> " + strings.Join(pgKeys(d, p), " -> ")
	return member
}

func pgMemberText(d dialect.Dialect, doc string, p *filter.JSONPath) string {
	keys := pgKeys(d, p)
	last := len(keys) - 1
	parent := strings.Join(append([]string{doc}, keys[:last]...), " -> ")
	memberText := parent + " ->> " + keys[last]
	return memberText
}

// pgKeys are the keys pgMember and pgMemberText read p's document by.
func pgKeys(d dialect.Dialect, p *filter.JSONPath) []string {
	record := filterbase.OfPath(p)
	if record.BindsKey {
		bound := []string{record.Key}
		return bound
	}
	keys := make([]string, len(p.Segments))
	for i, s := range p.Segments {
		keys[i] = d.QuoteLiteral(s)
	}
	return keys
}

// sqlitePathLiteral is the JSON path of a path's segments
// (dialect.SQLiteJSONPath) as a string literal: every label quoted, so a
// hyphen is a name character, and escaped.
func sqlitePathLiteral(d dialect.Dialect, segs []string) string {
	pathLiteral := d.QuoteLiteral(dialect.SQLiteJSONPath(segs))
	return pathLiteral
}

// orderedAsText reports whether ordering comparisons on f compare text and so
// need code-point collation: strings, and a path's timestamp and UUID members,
// which compare as canonical text.
func orderedAsText(f *filter.FieldSchema) bool {
	if f.DataType == core.FieldTypeString {
		return true
	}
	ok := f.Path != nil && (f.DataType == core.FieldTypeTimestamp || f.DataType == core.FieldTypeUUID)
	return ok
}

// pgPathDocument is p's document as jsonb.
func pgPathDocument(d dialect.Dialect, p *filter.JSONPath) string {
	if p.Storage != filter.StorageJSONB {
		pathDocument := "(" + pathDocument(p, d) + ")::jsonb"
		return pathDocument
	}
	pathDocument := pathDocument(p, d)
	return pathDocument
}

// pgTypedMember is a JSON value of type t, NULL when it has another kind:
// kind is its jsonb_typeof, text its text (->> or #>> '{}').
func pgTypedMember(d postgresFamily, t core.FieldType, kind, text string) string {
	switch t {
	case core.FieldTypeString:
		member := "(CASE WHEN " + kind + " = 'string' THEN " + text + " END)"
		return member
	case core.FieldTypeInt, core.FieldTypeFloat:
		member := "(CASE WHEN " + d.numberMember(kind, text) + " THEN " + text + "::numeric END)"
		return member
	case core.FieldTypeDecimal:
		member := "(CASE WHEN " + d.numberMember(kind, text) + " THEN " + text + "::numeric WHEN " + kind + " = 'string' AND length" + text + " <= " + strconv.Itoa(decimals.MaxMemberLength) +
			" AND " + text + " ~ '" + decimals.PlainRegex + "' THEN " + text + "::numeric END)"
		return member
	case core.FieldTypeBool:
		member := "(CASE WHEN " + kind + " = 'boolean' THEN " + text + "::boolean END)"
		return member
	case core.FieldTypeTimestamp:
		// Pad the fraction to nine digits: the canonical text request values carry.
		member := "(CASE WHEN " + kind + " = 'string' AND " + text + " ~ '" + timestampRegex + "' THEN substr(" + text + ", 1, 19) || '.' || rpad(coalesce(substring(" + text + " from '[.]([0-9]+)Z$'), ''), 9, '0') || 'Z' END)"
		return member
	case core.FieldTypeUUID:
		member := "(CASE WHEN " + kind + " = 'string' AND lower" + text + " ~ '" + uuidRegex + "' THEN lower" + text + " END)"
		return member
	}
	return "NULL"
}

// pgNumberMember holds for a number member (decimals.Number): kind is
// 'number' and text, the member's numeric output (plain notation, the scale
// it was written with kept), has at most core.MaxDecimalDigits digits once
// its fraction's trailing zeros are dropped.
func pgNumberMember(kind, text string) string {
	numberMember := "(" + kind + " = 'number' AND " + pgDigits(text) + " <= " + strconv.Itoa(core.MaxDecimalDigits) + ")"
	return numberMember
}

// pgDigits counts the digits of text, a number in plain notation, but its
// fraction's trailing zeros.
func pgDigits(text string) string {
	digits := "length(split_part(ltrim(" + text + ", '-'), '.', 1)) + length(rtrim(split_part(" + text + ", '.', 2), '0'))"
	return digits
}

// sqliteNumber holds for a JSON number of kind; for a document member
// (member) only for a number member (decimals.Number): literal, its JSON
// text as written, has at most core.MaxDecimalDigits digits in plain
// notation. A literal of at most that many characters and no exponent has,
// so only another reaches parse_decimal, which reads it as decimals.Number
// does.
func sqliteNumber(kind, literal string, member bool) string {
	number := kind + " IN ('integer', 'real')"
	if !member {
		return number
	}
	literal = "(" + literal + ")"
	s := "(" + number + " AND ((length(" + literal + ") <= " + strconv.Itoa(core.MaxDecimalDigits) + " AND " + literal + " NOT GLOB '*[eE]*') OR " +
		decimals.SQLiteValueFunc + "(" + literal + ") IS NOT NULL))"
	return s
}

// sqliteTimestampGlob and sqliteUUIDGlob are the canonical shapes as GLOB
// patterns; SQLite has no built-in regular expressions.
const sqliteTimestampGlob = "[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z"

var sqliteUUIDGlob = hexGlob(8) + "-" + hexGlob(4) + "-" + hexGlob(4) + "-" + hexGlob(4) + "-" + hexGlob(12) //nolint:gochecknoglobals // read-only

// sqliteTimestamp is the canonical text of a UTC RFC 3339 member val, or
// NULL: the 19-character date-time, then "Z" alone (length 20) or a "."
// and one to nine digits, the fraction padded to nine.
func sqliteTimestamp(kind, val string) string {
	frac := "substr(" + val + ", 21, length(" + val + ") - 21)"
	timestamp := "(CASE WHEN " + kind + " = 'text' AND " + val + " GLOB '" + sqliteTimestampGlob + "' AND (length(" + val + ") = 20 OR (substr(" + val + ", 20, 1) = '.' AND length(" + val + ") BETWEEN 22 AND 30 AND " + frac + " NOT GLOB '*[^0-9]*'))" +
		" THEN substr(" + val + ", 1, 19) || '.' || substr((CASE WHEN length(" + val + ") = 20 THEN '' ELSE " + frac + " END) || '000000000', 1, 9) || 'Z' END)"
	return timestamp
}

func hexGlob(n int) string {
	glob := strings.Repeat("[0-9a-f]", n)
	return glob
}

// sqlitePathMember is p's member as SQLite reads it: its json_type, its
// json_extract value and its JSON text as written (`->`). An element path's
// are its json_each row's type and value, and the source document's text at
// the row's fullkey.
func sqlitePathMember(d dialect.Dialect, p *filter.JSONPath) (kind, val, literal string) {
	doc := pathDocument(p, d)
	state := filterbase.OfPath(p)
	if state.Element {
		kind = doc + ".type"
		val = doc + ".value"
		literal = doc + ".json -> " + doc + ".fullkey"
		return kind, val, literal
	}
	path := sqlitePathLiteral(d, p.Segments)
	if state.BindsKey {
		path = state.Key
	}
	kind = "json_type(" + doc + ", " + path + ")"
	val = "json_extract(" + doc + ", " + path + ")"
	literal = doc + " -> " + path
	return kind, val, literal
}

// sqliteTypedMember is a JSON value of type t, NULL when it has another
// kind: kind is its json_type, val its json_extract and literal its JSON
// text as written (`->`); member is false for an array column's element
// (filter.JSONPath.columnElement). A date, time, interval or network element
// of SQLite's JSON text array column is the canonical text the column was
// written with.
func sqliteTypedMember(t core.FieldType, kind, val, literal string, member bool) string {
	switch t {
	case core.FieldTypeString:
		s := "(CASE WHEN " + kind + " = 'text' THEN " + val + " END)"
		return s
	case core.FieldTypeInt, core.FieldTypeFloat:
		s := "(CASE WHEN " + sqliteNumber(kind, literal, member) + " THEN " + val + " END)"
		return s
	case core.FieldTypeDecimal:
		s := decimals.SQLiteValueFunc + "(" + literal + ")"
		return s
	case core.FieldTypeDate, core.FieldTypeTime, core.FieldTypeInterval, core.FieldTypeInet, core.FieldTypeCIDR, core.FieldTypeMACAddr:
		s := "(CASE WHEN " + kind + " = 'text' THEN " + val + " END)"
		return s
	case core.FieldTypeBool:
		s := "(CASE " + kind + " WHEN 'true' THEN 1 WHEN 'false' THEN 0 END)"
		return s
	case core.FieldTypeTimestamp:
		timestamp := sqliteTimestamp(kind, val)
		return timestamp
	case core.FieldTypeUUID:
		s := "(CASE WHEN " + kind + " = 'text' AND lower(" + val + ") GLOB '" + sqliteUUIDGlob + "' THEN lower(" + val + ") END)"
		return s
	}
	return "NULL"
}

// elementPath is the path that reads one array element from alias, a row of
// the dialect's element table (Dialect.elementRows). columnElement marks an
// array column's element (filterbase.Path.ColumnElement).
func elementPath(alias string, columnElement bool) *filter.JSONPath {
	path := &filter.JSONPath{Storage: filter.StorageJSONB}
	record := filterbase.OfPath(path)
	record.Element = true
	record.ColumnElement = columnElement
	record.Alias = alias
	return path
}
