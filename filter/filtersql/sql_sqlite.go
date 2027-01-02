package filtersql

import (
	"encoding/json"
	"fmt"
	"iter"
	"reflect"
	"strconv"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/decimals"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/filterkit"
	"github.com/ashtonian/quarry/internal/geo"
	"github.com/ashtonian/quarry/quarryerr"
)

// SQLite is the dialect that generates SQLite-compatible SQL. JSON
// documents and arrays are stored as JSON text; document operators compile
// the needle into json_each predicates with PostgreSQL jsonb semantics.
func SQLite() Dialect {
	return sqliteDialect{}
}

// sqliteDialect is the dialect SQLite returns.
//
// Its exported write methods (AssignedParam, MergePatch, InsertRows and
// the rest) are provider plumbing for the internal write contract
// (internal/sqlwrite), exported because Go needs exported names to
// satisfy an interface declared in another package; they stay outside
// Dialect's contract and carry no compatibility promise.
type sqliteDialect struct{ dialect.SQLite }

// WithCatalog is d: SQLite has no catalog of column types to type a
// parameter by, and reads every value it binds as its column's affinity
// takes it.
func (d sqliteDialect) WithCatalog(core.Catalog) Dialect { return d }

// Typed is nil: SQLite needs no catalog to bind a parameter (WithCatalog).
func (sqliteDialect) Typed(iter.Seq[string]) error { return nil }

// catalogColumn declares nothing: SQLite's catalog declares no column a
// type, and SQLite has no native array.
func (sqliteDialect) catalogColumn(string, string) (core.CatalogColumn, error) {
	return core.CatalogColumn{}, nil
}

// AssignedParam is param: SQLite stores a written value as its column's
// affinity takes it.
func (sqliteDialect) AssignedParam(_, _, param string) (string, error) { return param, nil }

// Condition renders one predicate; see Dialect.Condition.
func (d sqliteDialect) Condition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	expr := FieldExpr(d, field)
	if op == filter.OpNull || op == filter.OpNotNull {
		sql, _, err := comparison(expr, op, nil, bind)
		return sql, err
	}
	if field.DataType != core.FieldTypeGeo && !core.IsDocument(field.DataType) {
		err := sqliteIntegers(field, value)
		if err != nil {
			return "", err
		}
	}
	switch {
	case field.DataType == core.FieldTypeGeo:
		condition, err := d.geoCondition(field, op, value, bind)
		return condition, err
	case core.IsDocument(field.DataType):
		switch op {
		case filter.OpEq:
			condition := sqliteJSONMatch(expr, value, false, bind)
			return condition, nil
		case filter.OpNe:
			condition := "NOT " + sqliteJSONMatch(expr, value, false, bind)
			return condition, nil
		case filter.OpContains:
			condition := sqliteJSONMatch(expr, value, true, bind)
			return condition, nil
		case filter.OpHasKey:
			key, err := filterkit.TextValue(op, value)
			if err != nil {
				return "", err
			}
			condition := sqliteHasKey(expr, key, bind)
			return condition, nil
		}
		err := filterkit.UnsupportedOperator(field, op)
		return "", err
	case field.DataType == core.FieldTypeArray:
		if op != filter.OpContains {
			err := filterkit.UnsupportedOperator(field, op)
			return "", err
		}
		elems, ok := corevalue.AnySlice(value)
		if !ok {
			err := fmt.Errorf("$contains on an array requires an array value, got %s", corebase.JSONKind(value))
			return "", err
		}
		// The column's JSON text is read as its element type, as `$some`
		// reads it; a NULL column is Unknown, as PostgreSQL's `@>` is.
		held, err := containsAll(d, field, elems, "elem1__", bind)
		if err != nil {
			return "", err
		}
		condition := "(CASE WHEN " + expr + " IS NULL THEN NULL WHEN json_type(" + expr + ") = 'array' THEN " + held + " ELSE 0 END)"
		return condition, nil
	}

	switch op {
	case filter.OpContains:
		s, err := filterkit.TextValue(op, value)
		if err != nil {
			return "", err
		}
		condition := "instr(" + expr + ", " + bind(s) + ") > 0"
		return condition, nil
	case filter.OpLike:
		s, err := filterkit.TextValue(op, value)
		if err != nil {
			return "", err
		}
		// SQLite's LIKE ignores ASCII case; GLOB is the case-sensitive form.
		glob, err := filterbase.LikeToGlob(s)
		if err != nil {
			return "", err
		}
		condition := expr + " GLOB " + bind(glob)
		return condition, nil
	case filter.OpILike:
		s, err := filterkit.TextValue(op, value)
		if err != nil {
			return "", err
		}
		err = filterbase.CheckLike(s)
		if err != nil {
			return "", err
		}
		// SQLite's LIKE folds ASCII letters alone; both sides folded by
		// Unicode's simple mapping, as filtermem.MatchLike compares them,
		// leave it nothing to fold. Folding changes no %, _ or \.
		folded := corevalue.FoldText(s)
		condition := d.fold(expr) + " LIKE " + bind(folded) + ` ESCAPE '\'`
		return condition, nil
	}
	if op == filter.OpIn || op == filter.OpNin {
		condition, err := membership(op, value, func(members []any, in bool) (string, error) {
			memberSet, err := d.memberSet(field, members, in, bind)
			return memberSet, err
		})
		return condition, err
	}
	if isOrdering(op) && orderedAsText(field) {
		column, _ := storedColumn(field)
		expr = d.codePointColumn(column, expr)
	}
	if field.DataType == core.FieldTypeDecimal {
		sql, ok, err := decimalComparison(d, field, op, value, bind)
		if ok {
			return sql, err
		}
		err = filterkit.UnsupportedOperator(field, op)
		return "", err
	}
	if field.DataType == core.FieldTypeInterval {
		sql, ok, err := intervalComparison(d, field, op, value, bind)
		if ok {
			return sql, err
		}
		err = filterkit.UnsupportedOperator(field, op)
		return "", err
	}
	sql, ok, err := comparison(expr, op, value, bind)
	if ok {
		return sql, err
	}
	err = filterkit.UnsupportedOperator(field, op)
	return "", err
}

// memberSet renders a set bound as one JSON array. A decimal's set is
// compared as its equality is (decimalComparison): the field's key against
// each member's, both read through DecimalOrder, so the index that serves
// its ranges, sorts and seeks serves the set too. Any other set is its
// rows (setRows), an interval's its members' keys, which the field's key
// meets (intervalOrder).
func (d sqliteDialect) memberSet(field *filter.FieldSchema, members []any, in bool, bind func(any) string) (string, error) {
	keyword := " IN "
	if !in {
		keyword = " NOT IN "
	}
	if field.DataType == core.FieldTypeDecimal {
		param, err := sqliteSetParam(field, members, bind)
		if err != nil {
			return "", err
		}
		memberSet := d.decimalOrder(fieldDecimal(d, field)) + keyword + "(SELECT " + d.decimalOrder(DecimalParam("value")) + " FROM json_each(" + param + "))"
		return memberSet, nil
	}
	set, err := d.setRows(field, members, bind)
	if err != nil {
		return "", err
	}
	memberSet := FieldExpr(d, field) + keyword + "(" + set + ")"
	return memberSet, nil
}

// setRows is a set's members, bound as one JSON array, read back by
// json_each as rows of v holding the values a scalar parameter binds:
// integers as INTEGER, floats as REAL, booleans as 1 and 0, text as TEXT,
// decimals as their canonical text, the value FieldExpr reads a decimal
// as, and intervals as their key (intervalOrder), as FieldExpr reads an
// interval. Every other member is read as a member of no affinity
// (sqliteMember), so the column's affinity applies to it as to $eq's
// parameter.
func (d sqliteDialect) setRows(field *filter.FieldSchema, members []any, bind func(any) string) (string, error) {
	param, err := sqliteSetParam(field, members, bind)
	if err != nil {
		return "", err
	}
	if field.DataType == core.FieldTypeInterval {
		key := d.intervalOrder(intervalParam("value"))
		setRows := "SELECT " + key + " AS v FROM json_each(" + param + ")"
		return setRows, nil
	}
	setRows := "SELECT " + sqliteMember("value") + " AS v FROM json_each(" + param + ")"
	return setRows, nil
}

// sqliteMember is json_each's value column, value, read as an expression
// of no affinity, as a bound parameter is. The column itself has BLOB
// affinity, under which a TEXT column converts no member: an integer member
// would miss the text '42' that $eq's integer parameter finds. Of no
// affinity, a member takes the column's, TEXT as INTEGER, REAL or NUMERIC,
// so a set selects what $eq selects for each of its members.
func sqliteMember(value string) string {
	member := "+" + value
	return member
}

// sqliteSetParam binds a set's members as one JSON array (sqliteSetMembers)
// and returns its placeholder.
func sqliteSetParam(field *filter.FieldSchema, members []any, bind func(any) string) (string, error) {
	doc, err := sqliteSetMembers(field, members)
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.ExternalName, err)
		return "", err
	}
	arr, err := coretext.Marshal(doc)
	if err != nil {
		err = fmt.Errorf("field %s: marshal set: %w", field.ExternalName, err)
		return "", err
	}
	setParam := bind(string(arr))
	return setParam, nil
}

// sqliteIntegers refuses an unsigned operand above int64, alone or in a
// list (corevalue.ErrIntegerBeyondStorage), a document member's as well as a
// column's: SQLite's integers end there and its driver cannot bind one, so
// no row holds the value as an integer. It is E2073, the request's error,
// as a typed field whose Go kind cannot hold a value is.
func sqliteIntegers(field *filter.FieldSchema, value any) error {
	err := corevalue.StoredInteger(value)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return err
	}
	return nil
}

// sqliteSetMembers are a set's members, none NULL (membership), as its
// JSON array holds them.
func sqliteSetMembers(field *filter.FieldSchema, members []any) (any, error) {
	if field.DataType == core.FieldTypeDecimal {
		setMembers, err := typedSlice(members, core.DecimalText)
		return setMembers, err
	}
	err := sqliteIntegers(field, members)
	if err != nil {
		return nil, err
	}
	doc := make([]any, len(members))
	for i, m := range members {
		switch v := m.(type) {
		case float64:
			doc[i] = sqliteReal(v)
		default:
			doc[i] = v
		}
	}
	return doc, nil
}

// sqliteReal is f as the JSON literal json_each reads as the REAL f, as a
// bound float64 is: the shortest text that reads back as f, a fraction or
// an exponent always. An integral float's text has neither (100), which
// json_each reads as the INTEGER 100: equal to the REAL in a numeric
// column, but in a TEXT column, which holds a REAL's text ('100.0'), it
// finds nothing.
func sqliteReal(f float64) json.Number {
	text := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(text, ".e") {
		text += ".0"
	}
	number := json.Number(text)
	return number
}

// sqliteJSONMatch compiles document equality (contains=false) or jsonb
// containment (contains=true) of needle against the JSON text in expr. A
// NULL column yields NULL, as PostgreSQL's operators do.
func sqliteJSONMatch(expr string, needle any, contains bool, bind func(any) string) string {
	c := &jsonCompiler{bind: bind}
	t := jsonTarget{typ: "json_type(" + expr + ")", atom: "json_extract(" + expr + ", '$')", doc: expr}
	var body string
	if contains {
		body = c.contains(t, needle, true)
	} else {
		body = c.equal(t, needle)
	}
	jsonMatch := "(CASE WHEN " + expr + " IS NULL THEN NULL ELSE " + body + " END)"
	return jsonMatch
}

// jsonTarget is a JSON value in SQL: its json_type, its SQL atom (scalars)
// and its JSON text (containers). A column and a json_each row expose all
// three.
type jsonTarget struct{ typ, atom, doc string }

func rowTarget(alias string) jsonTarget {
	target := jsonTarget{typ: alias + ".type", atom: alias + ".atom", doc: alias + ".value"}
	return target
}

// jsonCompiler turns a needle document into SQL. Container tests sit in
// CASE branches so json_each only ever reads a value already known to be a
// container — SQLite may evaluate the terms of a WHERE conjunction in any
// order, and json_each on a scalar's text errors.
type jsonCompiler struct {
	bind func(any) string
	n    int
}

func (c *jsonCompiler) alias() string {
	c.n++
	alias := "je" + strconv.Itoa(c.n)
	return alias
}

func (c *jsonCompiler) each(t jsonTarget, alias string) string {
	each := "json_each(" + t.doc + ") " + alias
	return each
}

// equal is jsonb equality: objects by key set, arrays in order, numbers by
// value.
func (c *jsonCompiler) equal(t jsonTarget, v any) string {
	switch x := v.(type) {
	case map[string]any:
		terms := []string{"(SELECT count(*) FROM json_each(" + t.doc + ")) = " + strconv.Itoa(len(x))}
		for _, k := range corebase.SortedKeys(x) {
			a := c.alias()
			terms = append(terms, "EXISTS (SELECT 1 FROM "+c.each(t, a)+" WHERE "+a+".key = "+c.bind(k)+" AND "+c.equal(rowTarget(a), x[k])+")")
		}
		equal := caseWhen(t.typ+" = 'object'", terms)
		return equal
	case []any:
		terms := []string{"json_array_length(" + t.doc + ") = " + strconv.Itoa(len(x))}
		for i, e := range x {
			a := c.alias()
			terms = append(terms, "EXISTS (SELECT 1 FROM "+c.each(t, a)+" WHERE "+a+".key = "+strconv.Itoa(i)+" AND "+c.equal(rowTarget(a), e)+")")
		}
		equal := caseWhen(t.typ+" = 'array'", terms)
		return equal
	}
	equal := c.scalar(t, v)
	return equal
}

// contains is jsonb `@>`; top enables the rule that an array contains a
// scalar that is one of its elements.
func (c *jsonCompiler) contains(t jsonTarget, v any, top bool) string {
	switch x := v.(type) {
	case map[string]any:
		var terms []string
		for _, k := range corebase.SortedKeys(x) {
			a := c.alias()
			terms = append(terms, "EXISTS (SELECT 1 FROM "+c.each(t, a)+" WHERE "+a+".key = "+c.bind(k)+" AND "+c.contains(rowTarget(a), x[k], false)+")")
		}
		contains := caseWhen(t.typ+" = 'object'", terms)
		return contains
	case []any:
		var terms []string
		for _, e := range x {
			a := c.alias()
			terms = append(terms, "EXISTS (SELECT 1 FROM "+c.each(t, a)+" WHERE "+c.contains(rowTarget(a), e, false)+")")
		}
		contains := caseWhen(t.typ+" = 'array'", terms)
		return contains
	}
	eq := c.scalar(t, v)
	if !top {
		return eq
	}
	a := c.alias()
	member := caseWhen(t.typ+" = 'array'", []string{"EXISTS (SELECT 1 FROM " + c.each(t, a) + " WHERE " + c.scalar(rowTarget(a), v) + ")"})
	contains := "(" + eq + " OR " + member + ")"
	return contains
}

func (c *jsonCompiler) scalar(t jsonTarget, v any) string {
	switch x := v.(type) {
	case nil:
		scalar := "(" + t.typ + " = 'null')"
		return scalar
	case bool:
		if x {
			scalar := "(" + t.typ + " = 'true')"
			return scalar
		}
		scalar := "(" + t.typ + " = 'false')"
		return scalar
	case string:
		scalar := "(" + t.typ + " = 'text' AND " + t.atom + " = " + c.bind(x) + ")"
		return scalar
	}
	scalar := "(" + t.typ + " IN ('integer', 'real') AND " + t.atom + " = " + c.bind(v) + ")"
	return scalar
}

// caseWhen evaluates terms only when guard holds; no terms means the guard
// alone decides.
func caseWhen(guard string, terms []string) string {
	body := "1"
	if len(terms) > 0 {
		body = "(" + strings.Join(terms, " AND ") + ")"
	}
	when := "(CASE WHEN " + guard + " THEN " + body + " ELSE 0 END)"
	return when
}

// geoCondition renders the geo operators over a JSONB point through
// quarrysql's functions (internal/geo), so SQLite decides them as PostGIS
// and filtermem.Evaluate do: $near by the WGS 84 geodesic distance, $within and
// $intersects a box or polygon planar in lon/lat, boundary included. Each
// function reads the point from its JSON text, with the member names bound,
// and is NULL when the point is. Native geometry storage needs PostGIS:
// E2115.
func (d sqliteDialect) geoCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	err := filter.ValidateGeoValue(field, value)
	if err != nil {
		return "", err
	}
	if field.GeoConfig != nil && field.GeoConfig.StorageType != filter.GeoStorageJSONB {
		err = geoUnsupported(d, field, op, "native "+string(field.GeoConfig.StorageType)+" storage")
		return "", err
	}
	latKey, lonKey := filterkit.GeoKeys(field)
	call := func(fn string, operands ...any) string {
		args := []string{"json(" + fieldSQL(field, d) + ")", bind(latKey), bind(lonKey)}
		for _, o := range operands {
			args = append(args, bind(o))
		}
		s := fn + "(" + strings.Join(args, ", ") + ")"
		return s
	}
	switch v := value.(type) {
	case *filter.GeoDistance:
		if op != filter.OpNear {
			break
		}
		meters, err := filterbase.ParseDistance(v.Distance)
		if err != nil {
			return "", err
		}
		geoCondition := call(geo.SQLiteNearFunc, v.Lat, v.Lon, meters)
		return geoCondition, nil
	case *filter.GeoBoundingBox:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		box := filterkit.GeoBox(v)
		geoCondition := call(geo.SQLiteInBoxFunc, box.South, box.North, box.West, box.East)
		return geoCondition, nil
	case *filter.GeoPolygon:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		geoCondition := call(geo.SQLiteCoveredByFunc, geo.AppendPolygonWKB(nil, filterkit.GeoRing(v)))
		return geoCondition, nil
	}
	geoOperatorTakeErr := fmt.Errorf("geo operator %s does not take %s", op, gowalker.TypeText(reflect.TypeOf(value)))
	return "", geoOperatorTakeErr
}

func geoUnsupported(d dialect.Dialect, field *filter.FieldSchema, op filter.FilterOperator, shape string) error {
	err := quarryerr.NewError(quarryerr.CodeGeoNotSupported, fmt.Sprintf("geo operator '%s' on %s is not supported by the %s dialect", op, shape, d.Name()),
		quarryerr.WithField(field.ExternalName))
	return err
}

// MarshalValue is value as a SQLite column of type t stores it
// (corevalue.StorageValue), which the driver binds as it is: a timestamp as its
// canonical text, so text order is time order, and a document or an array
// as the one JSON text of its value (canonical.Stored), so a UNIQUE column,
// which compares text, holds equal ones equal.
func (sqliteDialect) MarshalValue(value any, t core.TypeInfo) (any, error) {
	storageValue, err := corevalue.StorageValue(t, value)
	if err != nil {
		return nil, err
	}
	stored := canonical.Stored(t, storageValue)
	return stored, nil
}

// StoresAsText reports the values MarshalValue writes as text: a
// timestamp's canonical text, a document's or an array's JSON.
func (sqliteDialect) StoresAsText(t core.FieldType) bool {
	storesAsText := t == core.FieldTypeTimestamp || core.IsDocument(t) || t == core.FieldTypeArray
	return storesAsText
}

// CTEMaterializeHint returns " MATERIALIZED": without it SQLite folds a CTE
// into each of its readers, which reads its rows once for each.
func (sqliteDialect) CTEMaterializeHint() string { return " MATERIALIZED" }

// drivingJoin is a CROSS JOIN, whose order SQLite keeps: under an INNER JOIN
// to rows it holds no statistics of, it may read the indexed table whole.
func (sqliteDialect) drivingJoin() string { return " CROSS JOIN " }

// RowLock is empty: SQLite serializes writers, so a write transaction
// already holds what a row lock would.
func (sqliteDialect) RowLock() string { return "" }

// EstimateRows is false: SQLite's query plan holds no row estimate, so an
// estimated total counts exactly.
func (sqliteDialect) EstimateRows(string) (string, bool) { return "", false }

// ReadColumn returns column: SQLite stores date, network and interval
// values as TEXT, which the field scans, and an index on the column serves.
func (sqliteDialect) ReadColumn(column string, _ core.SQLType) string { return column }

// DecimalValue reads a column or a member through parse_decimal
// (quarrysql): its canonical decimal text, exact for an INTEGER or for
// TEXT holding the number, where CAST(… AS NUMERIC) keeps 15 significant
// digits. A parameter is the canonical text already.
func (d sqliteDialect) DecimalValue(o DecimalOperand) (string, error) {
	decimalValue, err := decimalSQL(o, d.decimalValue)
	return decimalValue, err
}

func (d sqliteDialect) decimalValue(o DecimalOperand) string {
	switch o.source {
	case decimalFromMember:
		decimalValue := d.PathExpr(o.path, core.FieldTypeDecimal)
		return decimalValue
	case decimalFromParam:
		return o.sql
	}
	decimalValue := decimals.SQLiteValueFunc + "(" + o.sql + ")"
	return decimalValue
}

// DecimalOrder reads the operand through parse_decimal_key (quarrysql), a
// BLOB that orders bytewise as the decimal does. parse_decimal_key reads
// what parse_decimal reads, so a column and a member are keyed from their
// own text, one function call per row, not two.
func (d sqliteDialect) DecimalOrder(o DecimalOperand) (string, error) {
	decimalOrder, err := decimalSQL(o, d.decimalOrder)
	return decimalOrder, err
}

func (d sqliteDialect) decimalOrder(o DecimalOperand) string {
	operand := o.sql
	if o.source == decimalFromMember {
		_, _, operand = sqlitePathMember(d, o.path)
	}
	decimalOrder := decimals.SQLiteKeyFunc + "(" + operand + ")"
	return decimalOrder
}

// codePointPair collates the operand: SQLite seeks an index only on a row
// value's bare columns, and BINARY on the operand still overrides a column
// declared NOCASE or RTRIM, an explicit collation outranking a column's.
// The index must be BINARY-collated to serve the seek.
func (d sqliteDialect) codePointPair(_ filter.ColumnRef, expr, operand string) (string, string) {
	codePointOrder := d.CodePointOrder(operand)
	return expr, codePointOrder
}

// codePointColumn is CodePointOrder: SQLite's planner serves a BINARY
// column's index under the collation it is declared with.
func (d sqliteDialect) codePointColumn(_ filter.ColumnRef, expr string) string {
	codePointOrder := d.CodePointOrder(expr)
	return codePointOrder
}

// CodePointOrder applies BINARY collation, overriding a column declared
// NOCASE or RTRIM.
func (sqliteDialect) CodePointOrder(expr string) string {
	codePointOrder := expr + " COLLATE BINARY"
	return codePointOrder
}

// sqliteHasKey is jsonb `?` over JSON text: a top-level object key, a
// string element of a top-level array, or a scalar string equal to key; a
// NULL column is NULL.
func sqliteHasKey(expr, key string, bind func(any) string) string {
	t := "json_type(" + expr + ")"
	hasKey := "(CASE WHEN " + expr + " IS NULL THEN NULL" +
		" WHEN " + t + " = 'object' THEN EXISTS (SELECT 1 FROM json_each(" + expr + ") hk WHERE hk.key = " + bind(key) + ")" +
		" WHEN " + t + " = 'array' THEN EXISTS (SELECT 1 FROM json_each(" + expr + ") hk WHERE hk.type = 'text' AND hk.value = " + bind(key) + ")" +
		" WHEN " + t + " = 'text' THEN json_extract(" + expr + ", '$') = " + bind(key) +
		" ELSE 0 END)"
	return hasKey
}

// elementRows reads a JSON array, an array path's member or an array
// column's JSON text, with json_each, which also reads an object's members,
// and a scalar as one row: an array's element alone has an integer key. A
// test of the value's type before the read would parse the document twice.
func (d sqliteDialect) elementRows(f *filter.FieldSchema, alias string) (from, isElement string) {
	isElement = "typeof(" + alias + ".key) = 'integer'"
	p := f.Path
	if p != nil {
		from = "json_each(" + pathDocument(p, d) + ", " + sqlitePathLiteral(d, p.Segments) + ") AS " + alias
		return from, isElement
	}
	from = "json_each(" + fieldSQL(f, d) + ") AS " + alias
	return from, isElement
}

// objectElement is an object element's JSON text; json_extract would refuse
// a scalar's text.
func (sqliteDialect) objectElement(alias string) string {
	objectElement := "(CASE WHEN " + alias + ".type = 'object' THEN " + alias + ".value END)"
	return objectElement
}

// scalarElement reads every element as an element path (PathExpr): an
// array column is JSON text too.
func (sqliteDialect) scalarElement(f *filter.FieldSchema, alias string) *filter.FieldSchema {
	e := bound(filter.ElementOf(f))
	e.Table, e.Column, e.Expr = "", "", ""
	e.Path = elementPath(alias, f.Path == nil)
	scalarElement := &e
	return scalarElement
}

// checkTermsFacet keys every terms facet.
func (sqliteDialect) checkTermsFacet(*filter.FieldSchema) error { return nil }

// checkKeyType orders every key type.
func (sqliteDialect) checkKeyType(core.FieldType) error { return nil }

// networkOrder reads expr, a network value's text, through
// parse_network_key (quarrysql): corevalue.NetworkKey as a BLOB, which SQLite
// orders bytewise, so an index on the expression serves the order.
func (sqliteDialect) networkOrder(expr string, _ core.FieldType) string {
	order := dialect.SQLiteNetworkKeyFunc + "(" + expr + ")"
	return order
}

// intervalOrder reads o, an interval's ISO 8601 text, column and bound value
// alike, through parse_interval_key (quarrysql): corevalue.IntervalKey as a
// BLOB, equal exactly where the values are, so an index on
// parse_interval_key(column) serves equality and sets. Text that is no
// interval is NULL.
func (sqliteDialect) intervalOrder(o intervalOperand) string {
	order := dialect.SQLiteIntervalKeyFunc + "(" + o.sql + ")"
	return order
}

// enumOrder is expr's label's position among e's labels: SQLite holds an
// enum's labels as text, which orders by code point. The CASE names the
// labels as literals, so an index on the same expression serves the
// order; a text that is no label is NULL.
func (sqliteDialect) enumOrder(expr string, e *core.Enum) string {
	var b strings.Builder
	b.WriteString("CASE ")
	b.WriteString(expr)
	for i, label := range e.Labels() {
		b.WriteString(" WHEN '")
		b.WriteString(escapeSQLString(label))
		b.WriteString("' THEN ")
		b.WriteString(strconv.Itoa(i))
	}
	b.WriteString(" END")
	order := b.String()
	return order
}

// nanLast is expr: SQLite stores a float's NaN as NULL, and a decimal
// column holds no NaN (readsAsNull).
func (sqliteDialect) nanLast(expr string, _ core.FieldType) string { return expr }

// nanOrdered is comparison: SQLite holds no NaN.
func (sqliteDialect) nanOrdered(_ *filter.FieldSchema, _ string, _ bool, comparison string) string {
	return comparison
}

// sortClasses is nil: SQLite reads an index's NULLs after its values for
// NULLS LAST, as the keyset walks, and stores no NaN.
func (sqliteDialect) sortClasses(filter.CursorKey) []keyClass { return nil }

// spansRanges is false: SQLite reads an OR's ranges each on its own
// (MULTI-INDEX OR) and sorts their rows, or walks the index.
func (sqliteDialect) spansRanges() bool { return false }

func (sqliteDialect) segmentsHoldRows() bool { return true }

// numberKey reads a number member's JSON literal as written through
// parse_decimal, which json_extract would round to a double, and a REAL
// column through parse_decimal (a double) or parse_decimal_float32 (a
// float32 field's). A decimal's FieldExpr is already its canonical text.
func (d sqliteDialect) numberKey(f *filter.FieldSchema) string {
	switch {
	case f.DataType == core.FieldTypeDecimal:
		numberKey := FieldExpr(d, f)
		return numberKey
	case f.Path != nil:
		kind, _, literal := sqlitePathMember(d, f.Path)
		numberKey := "(CASE WHEN " + kind + " IN ('integer', 'real') THEN " + decimals.SQLiteValueFunc + "(" + literal + ") END)"
		return numberKey
	case f.DataType == core.FieldTypeInt:
		numberKey := "CAST(" + fieldSQL(f, d) + " AS TEXT)"
		return numberKey
	case f.NumberKind == reflect.Float32:
		numberKey := decimals.SQLiteFloat32Func + "(" + fieldSQL(f, d) + ")"
		return numberKey
	}
	numberKey := decimals.SQLiteValueFunc + "(" + fieldSQL(f, d) + ")"
	return numberKey
}

// groupedValue is an integer, a boolean's integer or a double itself, which
// SQLite compares by value; it holds every other type as text. The doubles of
// a float32 field share a key where they round to one float32, and a member's
// number has digits past a double's.
func (d sqliteDialect) groupedValue(f *filter.FieldSchema) (string, bool) {
	if f.Path != nil || f.NumberKind == reflect.Float32 {
		return "", false
	}
	expr := FieldExpr(d, f)
	switch f.DataType {
	case core.FieldTypeInt, core.FieldTypeBool:
		return expr, true
	case core.FieldTypeFloat:
		// 9e999 reads as infinity.
		value := "(CASE WHEN (" + expr + ") < 9e999 AND (" + expr + ") > -9e999 THEN " + expr + " END)"
		return value, true
	}
	return "", false
}

// exactNumber is the value's canonical decimal text, numberKey's, which
// quarry_sum, quarry_min and quarry_max read exactly.
func (d sqliteDialect) exactNumber(f *filter.FieldSchema) string {
	exactNumber := d.numberKey(f)
	return exactNumber
}

func (sqliteDialect) aggregateNumbers(fn filter.AggregateFunc, expr string) string {
	name := SQLiteSumFunc
	switch fn {
	case filter.AggregateMin:
		name = SQLiteMinFunc
	case filter.AggregateMax:
		name = SQLiteMaxFunc
	}
	aggregate := name + "(" + expr + ")"
	return aggregate
}

func (sqliteDialect) numberBucket(value, width string) string {
	bucket := SQLiteBucketFunc + "(" + value + ", " + width + ")"
	return bucket
}

func (sqliteDialect) averageOrder(sum, count string) string {
	order := SQLiteAverageFunc + "(" + sum + ", " + count + ")"
	return order
}

// timeBucket cuts the bucket from the canonical text SQLite holds, whose
// date and hour are its first characters. A week's Monday is the Sunday on
// or after the day less six days.
func (d sqliteDialect) timeBucket(f *filter.FieldSchema, unit filter.TimeUnit) string {
	expr := FieldExpr(d, f)
	day := "substr(" + expr + ", 1, 10)"
	switch unit {
	case filter.UnitWeek:
		day = "date(" + day + ", 'weekday 0', '-6 days')"
	case filter.UnitMonth:
		day = "substr(" + expr + ", 1, 8) || '01'"
	case filter.UnitQuarter:
		month := "(CAST(substr(" + expr + ", 6, 2) AS INTEGER) - 1) / 3 * 3 + 1"
		day = "substr(" + expr + ", 1, 5) || printf('%02d', " + month + ") || '-01'"
	case filter.UnitYear:
		day = "substr(" + expr + ", 1, 5) || '01-01'"
	}
	if f.DataType == core.FieldTypeDate {
		return day
	}
	if unit == filter.UnitHour {
		bucket := "substr(" + expr + ", 1, 13) || ':00:00.000000000Z'"
		return bucket
	}
	bucket := day + " || 'T00:00:00.000000000Z'"
	return bucket
}

func (sqliteDialect) timeBucketKey(_ *filter.FieldSchema, bucket string) string { return bucket }

// PathExpr renders p's typed value for SQLite, whose documents are JSON
// text: json_type selects the member's kind; json_extract reads it. A
// decimal member is read as the JSON literal `->` returns, which keeps the
// number as written where json_extract would round it to a double, through
// parse_decimal (quarrysql). An element path reads its json_each row: its
// type and value are json_type's and json_extract's of the element, and
// its literal is the source document's (the hidden json column) at its
// fullkey.
func (d sqliteDialect) PathExpr(p *filter.JSONPath, t core.FieldType) string {
	kind, val, literal := sqlitePathMember(d, p)
	pathExpr := sqliteTypedMember(t, kind, val, literal, !filterbase.OfPath(p).ColumnElement)
	return pathExpr
}

// boundKey is the JSON path of the key, which json_type, json_extract and
// -> all read.
func (sqliteDialect) boundKey(key string, bind func(any) string) string {
	param := bind(dialect.SQLiteJSONPath([]string{key}))
	return param
}

// TwoValuedCondition has no second rendering on SQLite.
func (sqliteDialect) TwoValuedCondition(*filter.FieldSchema, filter.FilterOperator, any, func(any) string) (string, bool, error) {
	return "", false, nil
}

// containsElement reads the element table: SQLite has no containment an
// index serves.
func (sqliteDialect) containsElement(*filter.FieldSchema, *filter.FilterNode, func(any) string) (string, bool, error) {
	return "", false, nil
}

// timestampKey is the column's text: SQLite holds a timestamp as the
// canonical text (MarshalValue).
func (d sqliteDialect) timestampKey(expr string) string {
	timestampKey := d.textKey(expr)
	return timestampKey
}

func (sqliteDialect) textKey(expr string) string {
	textKey := "CAST(" + expr + " AS TEXT)"
	return textKey
}

// languageSearch is false: search refuses filter.SearchModeLanguage.
func (sqliteDialect) languageSearch() bool { return false }

// search matches each field by substring through quarry_fold. SQLite has
// no stemmed full-text search the module can assume, so a schema with a
// Language is refused.
func (d sqliteDialect) search(schema *filter.SearchSchema, query string, startIdx int) (*searchCondition, error) {
	mode := schema.Mode()
	if mode == filter.SearchModeLanguage {
		err := fmt.Errorf("search language %q: SQLite searches by substring alone: %w", schema.Language, ErrUnsupportedDialect)
		return nil, err
	}
	search := buildFoldSearch(schema, d, query, startIdx)
	return search, nil
}

// fold is expr lower-cased by Unicode's simple mapping (corevalue.FoldText)
// through quarry_fold, which a SQLite connection quarrysql opens registers;
// SQLite's own lower() folds ASCII letters alone.
func (sqliteDialect) fold(expr string) string {
	folded := dialect.SQLiteFoldFunc + "(" + expr + ")"
	return folded
}
