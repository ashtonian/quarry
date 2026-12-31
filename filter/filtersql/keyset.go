package filtersql

import (
	"fmt"
	"math"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// effectiveDirection is the direction a key is walked in: flipped for a
// backward seek.
func effectiveDirection(k filter.CursorKey, reverse bool) filter.SortDirection {
	if reverse {
		direction := reverseDirection(k.Direction)
		return direction
	}
	return k.Direction
}

// keyValue is a key's value expression: its column, or a path's typed
// extraction.
func keyValue(d Dialect, k filter.CursorKey) string {
	if k.Path != nil {
		pathExpr := d.PathExpr(k.Path, k.DataType)
		return pathExpr
	}
	switch k.DataType {
	case core.FieldTypeDate:
		column := d.ReadColumn(keySQL(k, d), core.SQLDate)
		return column
	case core.FieldTypeDecimal:
		decimalValue := d.decimalValue(keyDecimal(d, k))
		return decimalValue
	}
	sql := keySQL(k, d)
	return sql
}

// keyColumn is the column whose stored values k orders by, the one a
// catalog types (Dialect.WithCatalog), and the zero ColumnRef for a path or
// an expression.
func keyColumn(k filter.CursorKey) filter.ColumnRef {
	if k.Path != nil || k.Expr != "" {
		return filter.ColumnRef{}
	}
	column := filter.ColumnRef{Table: k.Table, Column: k.Column}
	return column
}

// keySQL is the SQL that reads the key's column (columnSQL).
func keySQL(k filter.CursorKey, d Dialect) string {
	sql := columnSQL(d, k.Table, k.Column, k.Expr)
	return sql
}

// keyDecimal is the operand a decimal key's value is read from.
func keyDecimal(d Dialect, k filter.CursorKey) DecimalOperand {
	if k.Path != nil {
		decimal := DecimalMember(k.Path)
		return decimal
	}
	decimal := DecimalColumn(keySQL(k, d))
	return decimal
}

// keyExpr is a key's ordering expression: text keys (codePointKey) order by
// code point, as filters, filtermem.Evaluate and cursors compare; decimals
// order through Dialect.DecimalOrder; network values as corevalue.NetworkKey
// orders them (networkKey); a database enum's labels by position (enumKey);
// and a float or decimal column's NaN after +Infinity (Dialect.nanLast).
func keyExpr(d Dialect, k filter.CursorKey) string {
	if codePointKey(k) {
		expr := valueOrder(d, k)
		return expr
	}
	expr := nanLast(k, d, valueOrder(d, k))
	return expr
}

// valueOrder is what orders a key's values but NaN: text by code point,
// decimals through Dialect.DecimalOrder, network values through
// Dialect.networkOrder, a database enum's labels through
// Dialect.enumOrder, any other value as it is. A segment that holds no NaN
// orders by it (sortSplit).
func valueOrder(d Dialect, k filter.CursorKey) string {
	switch {
	case enumKey(k):
		order := d.enumOrder(keyValue(d, k), k.Enum)
		return order
	case codePointKey(k):
		order := d.codePointColumn(keyColumn(k), keyValue(d, k))
		return order
	case k.DataType == core.FieldTypeDecimal:
		order := d.decimalOrder(keyDecimal(d, k))
		return order
	case networkKey(k):
		order := d.networkOrder(keyValue(d, k), k.DataType)
		return order
	}
	order := keyValue(d, k)
	return order
}

// networkKey reports whether k is a column of inet or cidr values, which
// order as corevalue.NetworkKey orders them on every dialect.
func networkKey(k filter.CursorKey) bool {
	ok := k.Path == nil && corevalue.IsNetworkType(k.DataType)
	return ok
}

// enumKey reports whether k is a column of a database enum, whose labels
// order by their position (core.Enum) on every dialect.
func enumKey(k filter.CursorKey) bool {
	enum := k.Path == nil && k.Enum != nil
	return enum
}

// nanLast is expr, k's value or a bound of it, ordered as Dialect.nanLast
// orders a float or decimal column's; a document member holds no NaN.
func nanLast(k filter.CursorKey, d Dialect, expr string) string {
	if k.Path != nil || (k.DataType != core.FieldTypeFloat && k.DataType != core.FieldTypeDecimal) {
		return expr
	}
	nanLast := d.nanLast(expr, k.DataType)
	return nanLast
}

// bareColumn reports whether k's seek element is its column itself, as an
// index on the column holds it: not a mapper's or a computed column's Expr,
// not a path, and not the column read through a function, such as a
// decimal's order key or a date's reading. A text column is bare: the
// dialect puts its code-point collation where the planner still seeks the
// column (codePointPair).
func bareColumn(d Dialect, k filter.CursorKey) bool {
	if k.Expr != "" || k.Path != nil {
		return false
	}
	ok := codePointKey(k) || keyExpr(d, k) == keySQL(k, d)
	return ok
}

// codePointKey reports whether k orders as text by code point: a string
// other than a database enum's label, or a path's timestamp or UUID
// member, which a document holds as text.
func codePointKey(k filter.CursorKey) bool {
	if enumKey(k) {
		return false
	}
	ok := k.DataType == core.FieldTypeString || (k.Path != nil && (k.DataType == core.FieldTypeTimestamp || k.DataType == core.FieldTypeUUID))
	return ok
}

// OrderByKeys renders the ORDER BY clause that walks keys forwards, or
// backwards when reverse is set, in the keyset's order: NULL greatest on
// nullable keys, text by code point, decimals through
// Dialect.DecimalOrder, network values as corevalue.NetworkKey orders them. It
// is "" for no keys. ListQuery orders its pages with it; a statement
// ListQuery does not build, such as one that also orders by a computed key
// (a filter.CursorKey whose Expr is the expression), pages the same way with
// OrderByKeys and SeekPredicate.
func OrderByKeys(d Dialect, keys []filter.CursorKey, reverse bool) string {
	if len(keys) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("ORDER BY ")
	for i, k := range keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(keyExpr(d, k))
		direction := effectiveDirection(k, reverse)
		if direction == filter.SortDesc {
			sb.WriteString(" DESC")
			if k.Nullable {
				sb.WriteString(" NULLS FIRST")
			}
		} else {
			sb.WriteString(" ASC")
			if k.Nullable {
				sb.WriteString(" NULLS LAST")
			}
		}
	}
	orderByKeys := sb.String()
	return orderByKeys
}

// SeekPredicate renders the predicate holding the rows strictly after token
// in the walk order of keys (token.Reverse walks backwards), for a statement
// ordered by OrderByKeys(d, keys, token.Reverse). It checks token against
// keys first (filter.ValidateCursor), normalizing its values, and refuses a
// token minted under another keyset with E2082 (quarryerr.CodeInvalidCursor).
// bind binds one value and returns its placeholder; every non-null value is
// bound, never spliced into the SQL.
func SeekPredicate(d Dialect, keys []filter.CursorKey, token *filter.PageToken, bind func(any) string) (string, error) {
	err := filter.ValidateCursor(token, keys)
	if err != nil {
		return "", err
	}
	predicate, err := seekPredicate(d, keys, token, bind)
	return predicate, err
}

// seekPredicate renders "rows strictly after the token" in the walk order.
// Keys that all walk one direction, none nullable and no value NULL, take a
// row-value comparison, (key_0, …, key_n) > (v_0, …, v_n), which every
// dialect has (SQLite from 3.15.0, below the release quarry supports) and
// which seeks an index on the keys to the cursor's row; led by a key that is
// no bare column (bareColumn), it also bounds key_0 on its own. Others take
// the lexicographic expansion, OR over depth i of (key_0 = v_0 AND … AND
// key_i after v_i), NULL-aware. bind binds one value and returns its
// placeholder; every non-null token value is bound once and its placeholder
// reused across depths. A boundary the database reads as NULL, a float's
// NaN or a decimal's NaN or infinity on SQLite, is a NULL boundary
// (readsAsNull); a number path's decimal text is read as the dialect
// compares the member (pathNumberBound). Each bound binds as the dialect
// binds a value of its key's column (Dialect.param).
func seekPredicate(d Dialect, keys []filter.CursorKey, token *filter.PageToken, bind func(any) string) (string, error) {
	b, err := bindSeek(d, keys, token, bind)
	if err != nil {
		return "", err
	}
	seek := seekFrom(d, keys, token.Reverse, b)
	return seek, nil
}

// seekBounds is a cursor's boundary on a keyset, bound once for every
// predicate that seeks from it (seekFrom, sortSplit.seek): each key's value,
// nil where the database reads it as NULL (readsAsNull), and each non-null
// value's placeholder as the key's values compare, a decimal's through
// Dialect.DecimalOrder, a network value's through Dialect.networkOrder, an
// enum's label through Dialect.enumOrder and a number path's as
// pathNumberBound reads it, NaN not ordered last.
type seekBounds struct {
	values []any
	bounds []string
}

// bindSeek binds token's non-null values, in key order, each as the dialect
// binds a value of its key's column (Dialect.param), a number path's as its
// member's decimal text (KeyValue): bind binds one value and returns its
// placeholder. A value the dialect cannot bind is an invalid cursor (E2082).
func bindSeek(d Dialect, keys []filter.CursorKey, token *filter.PageToken, bind func(any) string) (seekBounds, error) {
	b := seekBounds{values: make([]any, len(keys)), bounds: make([]string, len(keys))}
	for i, k := range keys {
		v := token.Fields[i].Value
		if d.readsAsNull(k.DataType, v) {
			v = nil
		}
		b.values[i] = v
		if v == nil {
			continue
		}
		t := core.TypeInfo{Type: k.DataType, NumberKind: k.NumberKind}
		if k.NumberPath() {
			t = core.TypeInfo{Type: core.FieldTypeDecimal}
		}
		param, err := d.param(t, v)
		if err != nil {
			err = quarryerr.NewError(quarryerr.CodeInvalidCursor, fmt.Sprintf("invalid cursor value for field %q", k.Name), quarryerr.WithCause(err))
			return seekBounds{}, err
		}
		boundary := &filter.FieldSchema{Table: k.Table, Column: k.Column, Expr: k.Expr, Path: k.Path, DataType: k.DataType, NumberKind: k.NumberKind}
		compared := bind
		if comparesNumbers(boundary) {
			compared = comparedBinder(d, boundary, bind)
		}
		ph := compared(param)
		switch {
		case k.DataType == core.FieldTypeDecimal:
			ph = d.decimalOrder(DecimalParam(ph))
		case networkKey(k):
			ph = d.networkOrder(ph, k.DataType)
		case enumKey(k):
			ph = d.enumOrder(ph, k.Enum)
		case k.NumberPath():
			ph = d.pathNumberBound(ph)
		}
		b.bounds[i] = ph
	}
	return b, nil
}

// seekFrom renders the predicate holding the rows strictly after the
// boundary b in the walk order of keys, walked backwards when reverse is
// set (seekPredicate).
func seekFrom(d Dialect, keys []filter.CursorKey, reverse bool, b seekBounds) string {
	values := b.values
	phs := make([]string, len(keys))
	native := len(keys) > 1
	for i, k := range keys {
		if values[i] != nil {
			phs[i] = nanLast(k, d, b.bounds[i])
		}
		matched := k.Nullable || values[i] == nil || effectiveDirection(k, reverse) != effectiveDirection(keys[0], reverse)
		if matched {
			native = false
		}
	}
	if native {
		exprs := make([]string, len(keys))
		for i, k := range keys {
			// Only a bare column is left for the dialect to place the
			// collation: an expression may carry its own, which on SQLite
			// outranks the operand's.
			if codePointKey(k) && bareColumn(d, k) {
				exprs[i], phs[i] = d.codePointPair(keyColumn(k), keyValue(d, k), phs[i])
				continue
			}
			exprs[i] = keyExpr(d, k)
		}
		op := ">"
		direction := effectiveDirection(keys[0], reverse)
		if direction == filter.SortDesc {
			op = "<"
		}
		seek := "(" + strings.Join(exprs, ", ") + ") " + op + " (" + strings.Join(phs, ", ") + ")"
		if bareColumn(d, keys[0]) {
			return seek
		}
		// SQLite seeks a row value's index only from a bare leading column;
		// led by an expression, such as a decimal's parse_decimal_key, the
		// comparison scans the index, and so does the OR expansion over
		// three keys or more. The row value implies the bound, which an
		// index on the expression seeks on every dialect.
		s := "(" + exprs[0] + " " + op + "= " + phs[0] + " AND " + seek + ")"
		return s
	}

	var branches []string
	for i, k := range keys {
		after := afterExpr(keyExpr(d, k), k.Nullable, values[i], phs[i], effectiveDirection(k, reverse))
		if after == "" {
			continue // nothing orders after a NULL boundary on this key
		}
		parts := make([]string, 0, i+1)
		for j := range i {
			if values[j] == nil {
				parts = append(parts, keyValue(d, keys[j])+" IS NULL")
			} else {
				parts = append(parts, keyExpr(d, keys[j])+" = "+phs[j])
			}
		}
		parts = append(parts, after)
		branches = append(branches, "("+strings.Join(parts, " AND ")+")")
	}
	if len(branches) == 0 {
		return "1=0"
	}
	s := "(" + strings.Join(branches, " OR ") + ")"
	return s
}

// readsAsNull reports false: float8 and numeric hold NaN and the
// infinities, NaN after +Infinity and equal to NaN.
func (postgresDialect) readsAsNull(t core.FieldType, v any) bool {
	readsAsNull := pgReadsAsNull(t, v)
	return readsAsNull
}

func pgReadsAsNull(core.FieldType, any) bool { return false }

// param is v, a value of a column of type t, as its canonical text
// (pgParam), which the column's type reads in every query mode; a value of
// a type with no scalar text is bound as it is.
func (postgresDialect) param(t core.TypeInfo, v any) (any, error) {
	param, err := pgColumnParam(t, v)
	return param, err
}

func pgColumnParam(t core.TypeInfo, v any) (any, error) {
	if !core.IsKeyType(t.Type) {
		return v, nil
	}
	columnParam, err := pgParam(t, v)
	return columnParam, err
}

// param is v itself: SQLite's driver binds a column's canonical value as it
// is, and the column's affinity compares it.
func (sqliteDialect) param(_ core.TypeInfo, v any) (any, error) { return v, nil }

// readsAsNull reports a float's NaN, which SQLite stores as NULL, and a
// decimal key's NaN or infinity: a decimal column holds a number literal,
// and parse_decimal reads any other text as NULL.
func (sqliteDialect) readsAsNull(t core.FieldType, v any) bool {
	f, isFloat := v.(float64)
	readsAsNull := (isFloat && math.IsNaN(f)) || (t == core.FieldTypeDecimal && corevalue.NonFinite(t, v))
	return readsAsNull
}

// pathNumberBound reads the bound through DecimalOrder: a number member
// orders as numeric, exactly.
func (d postgresDialect) pathNumberBound(ph string) string {
	pathNumberBound := pgPathNumberBound(d, ph)
	return pathNumberBound
}

func pgPathNumberBound(d postgresFamily, ph string) string {
	pathNumberBound := d.decimalOrder(DecimalParam(ph))
	return pathNumberBound
}

// pathNumberBound casts the bound AS NUMERIC: an INTEGER where its text is
// one within 64 bits, otherwise the REAL nearest it, as json_extract reads
// a number member.
func (sqliteDialect) pathNumberBound(ph string) string {
	pathNumberBound := "CAST(" + ph + " AS NUMERIC)"
	return pathNumberBound
}

// afterExpr is "expr orders strictly after v" in direction dir, with NULL
// greatest; "" means no value orders after v.
func afterExpr(expr string, nullable bool, v any, ph string, dir filter.SortDirection) string {
	if dir == filter.SortAsc {
		if v == nil {
			return ""
		}
		if nullable {
			s := "(" + expr + " > " + ph + " OR " + expr + " IS NULL)"
			return s
		}
		s := expr + " > " + ph
		return s
	}
	if v == nil {
		s := expr + " IS NOT NULL"
		return s
	}
	s := expr + " < " + ph
	return s
}

// reverseDirection returns the opposite sort direction.
func reverseDirection(d filter.SortDirection) filter.SortDirection {
	if d == filter.SortDesc {
		return filter.SortAsc
	}
	return filter.SortDesc
}

// OrderBy renders the sort's ORDER BY in dialect d, as a keyset orders it:
// code-point text, NULL greatest on nullable keys, paths through
// Dialect.PathExpr. A list query appends its key columns itself.
func OrderBy(s *filter.SortResult, d Dialect) string {
	if s == nil || len(s.Fields) == 0 {
		return ""
	}
	sql := OrderByKeys(d, filter.Keyset(s), false)
	return sql
}
