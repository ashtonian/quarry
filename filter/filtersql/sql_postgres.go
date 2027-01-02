package filtersql

import (
	"database/sql/driver"
	"fmt"
	"iter"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/filterkit"
)

// PostgresConfig configures the dialect Postgres returns. Its zero value
// is each field's default.
type PostgresConfig struct {
	// ContainmentMaxValues bounds the `$in` sets a jsonb path compares by
	// containment, which a GIN index serves member by member
	// (Dialect.TwoValuedCondition): 0 is DefaultContainmentMaxValues, and
	// a negative value compares no set by containment.
	ContainmentMaxValues int
}

// Postgres is the dialect that generates PostgreSQL-compatible SQL, as cfg
// configures it. JSON documents are jsonb columns and arrays native array
// columns (core.TypeOf); geo operators use PostGIS.
func Postgres(cfg PostgresConfig) Dialect {
	d := postgresDialect{config: cfg}
	return d
}

// postgresDialect is the dialect Postgres returns.
//
// Its exported write methods (AssignedParam, MergePatch, InsertRows and
// the rest) are provider plumbing for the internal write contract
// (internal/sqlwrite), exported because Go needs exported names to
// satisfy an interface declared in another package; they stay outside
// Dialect's contract and carry no compatibility promise.
type postgresDialect struct {
	dialect.Postgres
	config PostgresConfig
	// catalog is what WithCatalog gave, nil for none: a pointer, so the
	// dialect stays comparable.
	catalog *core.Catalog
}

// DefaultContainmentMaxValues is the largest `$in` set a jsonb path
// compares by containment when PostgresConfig.ContainmentMaxValues is 0.
// A larger set joins its members as one unnested array, which a hash
// serves in any plan.
const DefaultContainmentMaxValues = 256

// Condition renders one predicate; see Dialect.Condition.
func (d postgresDialect) Condition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	condition, err := pgCondition(d, field, op, value, bind)
	return condition, err
}

func pgCondition(d postgresFamily, field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	expr := FieldExpr(d, field)
	if op == filter.OpNull || op == filter.OpNotNull {
		sql, _, err := comparison(expr, op, nil, bind)
		return sql, err
	}
	err := storedIntegers(field, value)
	if err != nil {
		return "", err
	}
	switch {
	case field.DataType == core.FieldTypeGeo:
		var condition string
		condition, err = d.geoCondition(field, op, value, bind)
		return condition, err
	case core.IsDocument(field.DataType):
		if op == filter.OpHasKey {
			key, err := filterkit.TextValue(op, value)
			if err != nil {
				return "", err
			}
			// The ? operator, not jsonb_exists(): only the operator can use a
			// GIN index on the column.
			condition := pgDocument(d, field) + " ? " + bind(key)
			return condition, nil
		}
		doc, err := coretext.Marshal(value)
		if err != nil {
			err = fmt.Errorf("marshal %s document: %w", field.ExternalName, err)
			return "", err
		}
		col := pgDocument(d, field)
		switch op {
		case filter.OpEq:
			condition := col + " = " + bind(string(doc)) + "::jsonb"
			return condition, nil
		case filter.OpNe:
			condition := col + " <> " + bind(string(doc)) + "::jsonb"
			return condition, nil
		case filter.OpContains:
			condition := col + " @> " + bind(string(doc)) + "::jsonb"
			return condition, nil
		}
		err = filterkit.UnsupportedOperator(field, op)
		return "", err
	case field.DataType == core.FieldTypeArray:
		if op != filter.OpContains {
			err = filterkit.UnsupportedOperator(field, op)
			return "", err
		}
		condition, err := pgArrayCondition(d, field, arrayContains, value, bind)
		return condition, err
	}

	switch op {
	case filter.OpContains:
		s, err := filterkit.TextValue(op, value)
		if err != nil {
			return "", err
		}
		compared := comparedBinder(d, field, bind)
		condition := expr + " LIKE " + compared("%"+filterbase.EscapeLike(s)+"%") + d.likeEscape()
		return condition, nil
	case filter.OpLike, filter.OpILike:
		s, err := filterkit.TextValue(op, value)
		if err != nil {
			return "", err
		}
		err = filterbase.CheckLike(s)
		if err != nil {
			return "", err
		}
		if op == filter.OpILike {
			condition := d.foldedLike(expr, s, bind)
			return condition, nil
		}
		compared := comparedBinder(d, field, bind)
		condition := expr + " LIKE " + compared(s) + d.likeEscape()
		return condition, nil
	}
	if op == filter.OpIn || op == filter.OpNin {
		var condition string
		condition, err = membership(op, value, func(members []any, in bool) (string, error) {
			memberSet, memberSetErr := d.memberSet(field, members, in, bind)
			return memberSet, memberSetErr
		})
		return condition, err
	}
	if isOrdering(op) && orderedAsText(field) {
		column, _ := storedColumn(field)
		expr = d.codePointColumn(column, expr)
	}
	compare := expr
	var sql string
	var ok bool
	switch field.DataType {
	case core.FieldTypeDecimal:
		compare = d.decimalOrder(fieldDecimal(d, field))
		sql, ok, err = decimalComparison(d, field, op, value, bind)
	case core.FieldTypeInterval:
		sql, ok, err = intervalComparison(d, field, op, value, bind)
	default:
		operand := value
		if core.IsKeyType(field.DataType) {
			operand, err = pgParam(core.TypeInfo{Type: field.DataType, NumberKind: field.NumberKind}, value)
			if err != nil {
				err = fmt.Errorf("field %s: %w", field.ExternalName, err)
				return "", err
			}
		}
		compared := bind
		if !isOrdering(op) || comparesNumbers(field) { // an ordering reads a column of text as plain text
			compared = comparedBinder(d, field, bind)
		}
		sql, ok, err = comparison(expr, op, operand, compared)
	}
	switch {
	case !ok:
		err = filterkit.UnsupportedOperator(field, op)
		return "", err
	case err != nil:
		return "", err
	case isOrdering(op):
		condition := d.nanOrdered(field, compare, op == filter.OpGt || op == filter.OpGte, sql)
		return condition, nil
	}
	return sql, nil
}

// membership renders a set, bound as one array parameter. A column compares
// with `= ANY` its members, each bound as `$eq` binds it (pgSetParam), the
// parameter taking the column's own array type, so the column's equality
// applies and its index serves the set. A path's value has the type PathExpr renders,
// so its set joins the array unnested to that type (setRows): a hash serves
// it in every plan, where under a generic plan `= ANY` probes a parameter's
// array member by member for each row.
func (d postgresDialect) memberSet(field *filter.FieldSchema, members []any, in bool, bind func(any) string) (string, error) {
	memberSet, err := pgMemberSet(d, field, members, in, bind)
	return memberSet, err
}

func pgMemberSet(d postgresFamily, field *filter.FieldSchema, members []any, in bool, bind func(any) string) (string, error) {
	expr := FieldExpr(d, field)
	if field.Path != nil {
		set, err := d.setRows(field, members, bind)
		if err != nil {
			return "", err
		}
		if in {
			memberSet := expr + " IN (" + set + ")"
			return memberSet, nil
		}
		memberSet := expr + " NOT IN (" + set + ")"
		return memberSet, nil
	}
	param, err := pgSetParam(d, field, members, bind)
	if err != nil {
		return "", err
	}
	if in {
		memberSet := expr + " = ANY(" + param + ")"
		return memberSet, nil
	}
	memberSet := expr + " <> ALL(" + param + ")"
	return memberSet, nil
}

// setRows is a path's set members, bound as one text array parameter,
// unnested to rows of v, the type PathExpr reads the path as.
func (d postgresDialect) setRows(field *filter.FieldSchema, members []any, bind func(any) string) (string, error) {
	setRows, err := pgSetRows(d, field, members, bind)
	return setRows, err
}

func pgSetRows(d postgresFamily, field *filter.FieldSchema, members []any, bind func(any) string) (string, error) {
	if field.Path == nil {
		err := fmt.Errorf("field %s: a set is read as rows only for a path", field.ExternalName)
		return "", err
	}
	var text func(any) (string, error)
	cast := ""
	switch field.DataType {
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		// Exact decimal text, cast as the path's number is.
		text, cast = core.DecimalText, "::numeric"
	case core.FieldTypeBool:
		text = func(v any) (string, error) {
			conv, canonicalTextErr := corevalue.CanonicalText(core.TypeInfo{Type: core.FieldTypeBool}, v)
			return conv, canonicalTextErr
		}
		cast = "::boolean"
	default: // string, timestamp and UUID members compare as their canonical text
		text = func(v any) (string, error) {
			conv, textValueErr := filterkit.TextValue(filter.OpIn, v)
			return conv, textValueErr
		}
	}
	texts, err := typedSlice(members, text)
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.ExternalName, err)
		return "", err
	}
	array := pgArray(texts)
	set := "unnest(" + bind(array) + "::text[])" + cast
	setRows := "SELECT " + set + " AS v"
	return setRows, nil
}

// TwoValuedCondition compares a string, boolean or number member of a jsonb
// path by containment, which a GIN index on the document serves: `$eq` as
// `doc @> fragment`, and `$in` with at most ContainmentMaxValues members as
// `doc @> ANY(fragments)`, each fragment the path's objects down to the
// value. Containment is False where the typed comparison is Unknown (a
// missing member, or one of another JSON type), and compares numbers by
// value and a member holding an array apart from its elements, as the typed
// comparison does. An array member of such elements takes `$contains` as
// `doc @> fragment`, the fragment's array holding the listed elements: it is
// False where the member has no element of its type, where `$contains` is
// Unknown. Decimals keep the typed comparison (a decimal member may be held
// as a string), as does an array's element: containment of a scalar holds
// for an element that is an array holding it. A fragment's members are
// object keys, as the typed comparison's are (pgMember).
func (d postgresDialect) TwoValuedCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, bool, error) {
	twoValuedCondition, valuedCondition, err := pgTwoValuedCondition(d, field, op, value, bind)
	return twoValuedCondition, valuedCondition, err
}

func pgTwoValuedCondition(d postgresFamily, field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, bool, error) {
	p := field.Path
	if p == nil {
		return "", false, nil
	}
	state := filterbase.OfPath(p)
	if state.Element || p.Storage != filter.StorageJSONB {
		return "", false, nil
	}
	if field.DataType == core.FieldTypeArray {
		elems, ok := corevalue.AnySlice(value)
		if op != filter.OpContains || !containable(field.Elem) || !ok || len(elems) == 0 || slices.Contains(elems, nil) {
			return "", false, nil // `[]` is in every array, an empty one too
		}
		fragment, err := containmentFragment(p.Segments, elems)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.ExternalName, err)
			return "", false, err
		}
		s := pathDocument(p, d) + " @> " + bind(fragment) + "::jsonb"
		return s, true, nil
	}
	if !containable(field.DataType) {
		return "", false, nil
	}
	switch op {
	case filter.OpEq:
		if value == nil {
			return "", false, nil // `= NULL` is Unknown; {"k": null} would hold
		}
		fragment, err := containmentFragment(p.Segments, value)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.ExternalName, err)
			return "", false, err
		}
		s := pathDocument(p, d) + " @> " + bind(fragment) + "::jsonb"
		return s, true, nil
	case filter.OpIn:
		members, ok := corevalue.AnySlice(value)
		matched := !ok || len(members) == 0 || len(members) > d.containmentMaxValues() || slices.Contains(members, nil)
		if matched {
			return "", false, nil
		}
		sql, err := d.memberIn(p, members, bind)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.ExternalName, err)
			return "", false, err
		}
		return sql, true, nil
	}
	return "", false, nil
}

// memberIn compares the member by containment of one of members'
// fragments, `doc @> ANY(fragments)` (containsAny).
func (d postgresDialect) memberIn(p *filter.JSONPath, members []any, bind func(any) string) (string, error) {
	fragments, err := typedSlice(members, func(v any) (string, error) {
		conv, err := containmentFragment(p.Segments, v)
		return conv, err
	})
	if err != nil {
		return "", err
	}
	memberIn := d.containsAny(pathDocument(p, d), fragments, bind)
	return memberIn, nil
}

// containsAny renders doc containing one of fragments, bound as one array
// literal (pgArray): `doc @> ANY(fragments)`, which a GIN index on doc
// serves.
func (postgresDialect) containsAny(doc string, fragments []string, bind func(any) string) string {
	array := pgArray(fragments)
	containsAny := doc + " @> ANY(" + bind(array) + "::jsonb[])"
	return containsAny
}

func (d postgresDialect) containmentMaxValues() int {
	if d.config.ContainmentMaxValues == 0 {
		return DefaultContainmentMaxValues
	}
	return d.config.ContainmentMaxValues // negative: no set qualifies
}

// containable reports the member types whose typed comparison containment
// reproduces.
func containable(t core.FieldType) bool {
	switch t {
	case core.FieldTypeString, core.FieldTypeBool, core.FieldTypeInt, core.FieldTypeFloat:
		return true
	}
	return false
}

// containmentFragment is the JSON document holding value at segs, objects
// nested from the outermost member down.
func containmentFragment(segs []string, value any) (string, error) {
	doc := value
	for _, seg := range slices.Backward(segs) {
		doc = map[string]any{seg: doc}
	}
	b, err := coretext.Marshal(doc)
	if err != nil {
		err = fmt.Errorf("marshal containment fragment: %w", err)
		return "", err
	}
	fragment := string(b)
	return fragment, nil
}

// pgParam is v, a value of a column of type t, as a PostgreSQL parameter
// carries it: NULL, or the value's text (pgText), which the parameter's
// type — the column's, or a cast's where no column types it — reads
// whatever type stores the field (a date in a text column, an integer in
// a text one). pgx encodes a typed Go value only into its own type's
// column, and into another as a text that differs by query mode (a
// time.Time's Go String in a text column), so no field value binds as one.
func pgParam(t core.TypeInfo, v any) (any, error) {
	text, present, err := pgValueText(t, v)
	if err != nil || !present {
		return nil, err
	}
	return text, nil
}

// pgValueText is v, a value of a column of type t, as its text (pgText),
// present false where v is NULL.
func pgValueText(t core.TypeInfo, v any) (text string, present bool, err error) {
	kind := t.NumberKind
	if t.Type == core.FieldTypeFloat {
		// The float as it is, not rounded to a float32 field's precision:
		// pgText writes it exactly, which a real column then rounds.
		kind = reflect.Invalid
	}
	held, present, err := corevalue.StoredScalar(t.Type, kind, v)
	if err != nil || !present {
		return "", false, err
	}
	text, err = pgText(t, held)
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

// pgText is held, a value of a column of type t in its canonical form
// (corevalue.StoredScalar), as text: its canonical text
// (corevalue.CanonicalText), but a float's shortest text that reads back as
// the same float64 (strconv's 'g', -1), -0 kept, and the non-finite values
// float8 holds as float8 and numeric spell them (NaN, Infinity, -Infinity),
// as is a decimal column's (corevalue.NonFinite).
func pgText(t core.TypeInfo, held any) (string, error) {
	switch {
	case t.Type == core.FieldTypeFloat:
		f, ok := held.(float64)
		if !ok {
			err := fmt.Errorf("float value %s has no text", gowalker.TypeText(reflect.TypeOf(held)))
			return "", err
		}
		text := pgFloatText(f)
		return text, nil
	case corevalue.NonFinite(t.Type, held):
		text := held.(string)
		return text, nil
	}
	text, err := corevalue.CanonicalText(t, held)
	return text, err
}

// pgFloatText is f as float8's input reads it back bit for bit: the
// shortest decimal that rounds to f, NaN and the infinities as float8
// spells them.
func pgFloatText(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	floatText := strconv.FormatFloat(f, 'g', -1, 64)
	return floatText
}

// pgFloatParam binds f, a geo filter's coordinate or distance, as the text
// float8 reads back as f (pgFloatText), cast since no column types it.
func pgFloatParam(f float64, bind func(any) string) string {
	param := bind(pgFloatText(f)) + "::double precision"
	return param
}

// pgTextArray is value, a list of elem values, as the array literal
// (pgArray) a parameter of the column's array type reads: each element's
// text (pgArrayTexts).
func pgTextArray(elem core.TypeInfo, value any) (string, error) {
	texts, err := pgArrayTexts(elem, value)
	if err != nil {
		return "", err
	}
	literal := pgArray(texts)
	return literal, nil
}

// pgArrayTexts are the elements of value, a list of elem values, each as
// its text (pgValueText). No element type has a text for NULL, so a NULL
// element is an error.
func pgArrayTexts(elem core.TypeInfo, value any) ([]string, error) {
	items, ok := corevalue.AnySlice(value)
	if !ok {
		err := fmt.Errorf("an array column requires an array value, got %s", corebase.JSONKind(value))
		return nil, err
	}
	texts := make([]string, len(items))
	for i, v := range items {
		text, present, err := pgValueText(elem, v)
		if err != nil {
			err = fmt.Errorf("array element %d: %w", i, err)
			return nil, err
		}
		if !present {
			err = fmt.Errorf("array element %d is NULL, which a %s array parameter cannot hold", i, elem.Type)
			return nil, err
		}
		texts[i] = text
	}
	return texts, nil
}

// pgArray is texts as one array literal, written as PostgreSQL writes an
// array (array_out): an element quoted, its quotes and backslashes
// escaped, where it is empty, spells NULL or holds a delimiter, a brace, a
// quote, a backslash or white space, and bare otherwise (`{a,"b c",""}`).
// Every array parameter binds as one, a string, which pgx sends in the
// text format a parameter of any array type reads; a []string bound for an
// array of another type (bigint[], uuid[]) pgx encodes in binary first,
// which fails, formatting the whole slice into an error it discards before
// it sends the text. The simple protocol writes the literal into the
// statement untyped, where a change predicate's `(param)::text` is the
// literal's own text: written as array_out writes it, it is the text of a
// column holding those elements.
func pgArray(texts []string) string {
	literal := pgArrayLiteral(texts, nil)
	return literal
}

// pgArrayLiteral is pgArray's, with NULL for each text null marks.
func pgArrayLiteral(texts []string, null []bool) string {
	size := len("{}")
	for _, text := range texts {
		size += len(`"",`) + len(text)
	}
	written := make([]byte, 0, size)
	written = append(written, '{')
	for i, text := range texts {
		if i > 0 {
			written = append(written, ',')
		}
		if null != nil && null[i] {
			written = append(written, "NULL"...)
			continue
		}
		written = appendArrayElement(written, text)
	}
	written = append(written, '}')
	literal := string(written)
	return literal
}

// appendArrayElement appends text to an array's literal as array_out writes an
// element (pgArray).
func appendArrayElement[T string | []byte](literal []byte, text T) []byte {
	if !pgArrayQuotes(text) {
		literal = append(literal, text...)
		return literal
	}
	literal = append(literal, '"')
	// A quote and a backslash are single bytes no UTF-8 sequence holds
	// otherwise, so the text is escaped byte by byte.
	for i := range len(text) {
		c := text[i]
		if c == '"' || c == '\\' {
			literal = append(literal, '\\')
		}
		literal = append(literal, c)
	}
	literal = append(literal, '"')
	return literal
}

// pgArrayQuotes reports whether array_out quotes text as an element: empty,
// NULL in any case, or holding a quote, a backslash, a brace, the comma
// delimiter or white space as PostgreSQL's scanner reads it.
func pgArrayQuotes[T string | []byte](text T) bool {
	if len(text) == 0 || len(text) == len("NULL") && strings.EqualFold(string(text), "NULL") {
		return true
	}
	for i := range len(text) {
		switch text[i] {
		case '"', '\\', '{', '}', ',', ' ', '\t', '\n', '\r', '\v', '\f':
			return true
		}
	}
	return false
}

// elementType is the one scalar type every normalized element of value has,
// or "" when they differ or value is not an array.
func elementType(value any) core.FieldType {
	items, ok := corevalue.AnySlice(value)
	if !ok {
		return ""
	}
	var elem core.FieldType
	for _, v := range items {
		var t core.FieldType
		switch v.(type) {
		case string:
			t = core.FieldTypeString
		case int64, uint64:
			t = core.FieldTypeInt
		case float64:
			t = core.FieldTypeFloat
		case bool:
			t = core.FieldTypeBool
		default:
			return ""
		}
		if elem != "" && t != elem {
			return ""
		}
		elem = t
	}
	return elem
}

func typedSlice[T any](items []any, conv func(any) (T, error)) ([]T, error) {
	out := make([]T, len(items))
	for i, v := range items {
		t, err := conv(v)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

// geoCondition renders PostGIS predicates. Filter coordinates are WGS 84:
// `$near` measures on the geography type (meters); `$within` (boundary
// inclusive) and `$intersects` compare planar geometry in the column's
// SRID. sqliteDialect and filtermem.Evaluate decide JSONB points alike through
// internal/geo.
func (d postgresDialect) geoCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	geoCondition, err := pgGeoCondition(d, field, op, value, bind)
	return geoCondition, err
}

func pgGeoCondition(d postgresFamily, field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	err := filter.ValidateGeoValue(field, value)
	if err != nil {
		return "", err
	}
	number := func(f float64) string {
		number := pgFloatParam(f, bind)
		return number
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
		center := "ST_SetSRID(ST_MakePoint(" + number(v.Lon) + ", " + number(v.Lat) + "), 4326)::geography"
		geoCondition := "ST_DWithin(" + pgGeography(d, field) + ", " + center + ", " + number(meters) + ")"
		return geoCondition, nil
	case *filter.GeoBoundingBox:
		envelope := "ST_MakeEnvelope(" + number(v.TopLeft.Lon) + ", " + number(v.BottomRight.Lat) + ", " +
			number(v.BottomRight.Lon) + ", " + number(v.TopLeft.Lat) + ", 4326)"
		geoCondition, pgShapePredicateErr := pgShapePredicate(d, field, op, envelope)
		return geoCondition, pgShapePredicateErr
	case *filter.GeoPolygon:
		geoCondition, pgShapePredicateErr := pgShapePredicate(d, field, op, "ST_GeomFromText("+bind(polygonWKT(v))+", 4326)")
		return geoCondition, pgShapePredicateErr
	}
	geoOperatorErr := fmt.Errorf("geo operator %s: unexpected value %s", op, gowalker.TypeText(reflect.TypeOf(value)))
	return "", geoOperatorErr
}

func pgShapePredicate(d dialect.Dialect, field *filter.FieldSchema, op filter.FilterOperator, shape string) (string, error) {
	geom, srid := pgGeometry(d, field)
	if srid != filterbase.WGS84 {
		shape = "ST_Transform(" + shape + ", " + strconv.Itoa(srid) + ")"
	}
	switch op {
	case filter.OpWithin:
		shapePredicate := "ST_CoveredBy(" + geom + ", " + shape + ")"
		return shapePredicate, nil
	case filter.OpIntersects:
		shapePredicate := "ST_Intersects(" + geom + ", " + shape + ")"
		return shapePredicate, nil
	}
	err := fmt.Errorf("geo operator %s does not take a shape", op)
	return "", err
}

// pgGeometry returns the field as geometry and the SRID it is in.
func pgGeometry(d dialect.Dialect, field *filter.FieldSchema) (string, int) {
	cfg := field.GeoConfig
	switch {
	case cfg == nil || cfg.StorageType == filter.GeoStorageJSONB:
		jsonbPoint := pgJSONBPoint(d, field)
		return jsonbPoint, filterbase.WGS84
	case cfg.StorageType == filter.GeoStorageGeography:
		s := fieldSQL(field, d) + "::geometry"
		return s, filterbase.WGS84
	}
	sql := fieldSQL(field, d)
	return sql, cfg.SRID
}

// pgGeography returns the field as WGS 84 geography.
func pgGeography(d dialect.Dialect, field *filter.FieldSchema) string {
	cfg := field.GeoConfig
	switch {
	case cfg == nil || cfg.StorageType == filter.GeoStorageJSONB:
		geography := pgJSONBPoint(d, field) + "::geography"
		return geography
	case cfg.StorageType == filter.GeoStorageGeography:
		geography := fieldSQL(field, d)
		return geography
	case cfg.SRID != filterbase.WGS84:
		geography := "ST_Transform(" + fieldSQL(field, d) + ", 4326)::geography"
		return geography
	}
	geography := fieldSQL(field, d) + "::geography"
	return geography
}

// pgJSONBPoint builds the point geometry of a JSONB {lat, lon} column, NULL
// where either member is no coordinate (pgCoordinate).
func pgJSONBPoint(d dialect.Dialect, field *filter.FieldSchema) string {
	latKey, lonKey := filterkit.GeoKeys(field)
	document := fieldSQL(field, d)
	lon := pgCoordinate(document, d.QuoteLiteral(lonKey))
	lat := pgCoordinate(document, d.QuoteLiteral(latKey))
	jsonbPoint := "ST_SetSRID(ST_MakePoint(" + lon + ", " + lat + "), 4326)"
	return jsonbPoint
}

// pgCoordinate reads the member key, a string literal, of document as
// geo.Coordinate does: NULL where it is no coordinate, which a bare cast to
// float8 would fail the statement on. jsonpath's double() is that cast with
// its error suppressed (silent), and it refuses NaN and the infinities,
// which are read before it is asked to. Every function is immutable, so an
// index can hold the expression; pg_input_is_valid is not.
func pgCoordinate(document, key string) string {
	text := "(" + document + "->>" + key + ")"
	coordinate := "CASE WHEN jsonb_path_exists(" + document + "->" + key + ", 'strict $.double()', '{}', true) THEN " + text + "::float8" +
		" WHEN " + text + " ~* '" + nonFiniteText + "' THEN 'NaN'::float8 END"
	return coordinate
}

// nonFiniteText matches, in any case, the texts float8's input reads as NaN
// or an infinity. A point that holds one is near, in and on nothing, so
// each reads as NaN.
const nonFiniteText = `^[ \t\n\v\f\r]*[+-]?(nan(\([0-9a-z_]*\))?|inf(inity)?)[ \t\n\v\f\r]*$`

// MarshalValue is value as a PostgreSQL parameter for a column of type t,
// which types the parameter: a scalar's text (pgParam), a native array's
// elements' texts, read by the column's array type, a document's JSON text,
// and bytes as they are.
// One text in every query mode, whatever type stores the field: pgx
// encodes a typed Go value only into its own type's column, and into any
// other as a text that differs by mode. A Valuer of an array or a
// document writes its own encoding, but to a native array
// (core.TypeInfo.NativeArray). An integer, or an integer array's
// element, above int64 is corevalue.ErrIntegerBeyondStorage: no PostgreSQL
// integer column holds it, so the write would fail once it ran.
func (postgresDialect) MarshalValue(value any, t core.TypeInfo) (any, error) {
	marshalValue, err := pgMarshalValue(value, t)
	return marshalValue, err
}

func pgMarshalValue(value any, t core.TypeInfo) (any, error) {
	if t.Type == core.FieldTypeInt || t.Type == core.FieldTypeArray && t.Elem == core.FieldTypeInt {
		err := corevalue.StoredInteger(value)
		if err != nil {
			return nil, err
		}
	}
	if core.IsKeyType(t.Type) {
		marshalValue, err := pgParam(t, value)
		return marshalValue, err
	}
	_, ok := value.(driver.Valuer)
	if ok && !t.SQLType.IsJSON() && !t.NativeArray() {
		return value, nil
	}
	switch t.Type {
	case core.FieldTypeBytes:
		raw, err := corevalue.StorageValue(t, value)
		return raw, err
	case core.FieldTypeJSON, core.FieldTypeObject:
		b, err := coretext.Marshal(value)
		if err != nil {
			return nil, err
		}
		marshalValue := string(b)
		return marshalValue, nil
	case core.FieldTypeArray:
		held, err := core.Deref(value)
		if err != nil || held == nil {
			return nil, err
		}
		elem := core.TypeInfo{Type: t.Elem, NumberKind: t.NumberKind}
		if elem.Type == "" {
			elem.Type = elementType(held) // a hand-built schema naming no element type
		}
		if !core.IsKeyType(elem.Type) {
			return value, nil
		}
		array, err := pgTextArray(elem, held)
		return array, err
	}
	return value, nil
}

// StoresAsText reports false: PostgreSQL stores every value in a type of
// its own, which the driver scans.
func (postgresDialect) StoresAsText(t core.FieldType) bool {
	storesAsText := pgStoresAsText(t)
	return storesAsText
}

func pgStoresAsText(core.FieldType) bool { return false }

// CTEMaterializeHint returns " MATERIALIZED" so PG ≥ 12 doesn't inline a
// multi-referenced CTE. Critical for BuildFacetQuery so the policy-merged
// filter scan happens exactly once for the whole facet response.
func (postgresDialect) CTEMaterializeHint() string {
	cteMaterializeHint := pgCTEMaterializeHint()
	return cteMaterializeHint
}

func pgCTEMaterializeHint() string { return " MATERIALIZED" }

func (postgresDialect) drivingJoin() string {
	drivingJoin := pgDrivingJoin()
	return drivingJoin
}

func pgDrivingJoin() string { return " INNER JOIN " }

// RowLock locks selected rows until the transaction ends.
func (postgresDialect) RowLock() string {
	rowLock := pgRowLock()
	return rowLock
}

func pgRowLock() string { return " FOR UPDATE" }

// EstimateRows is EXPLAIN (FORMAT JSON) of query, which plans it with its
// bound values without running it.
func (postgresDialect) EstimateRows(query string) (string, bool) {
	explain := "EXPLAIN (FORMAT JSON) " + query
	return explain, true
}

// ReadColumn reads network and interval values as text, since pgx scans
// their binary encoding into no string: an inet in its display form (abbrev
// drops a host's /32 or /128), a cidr in its output form, an interval as
// its canonical ISO 8601 text (isoInterval), and an array element by
// element, in order, with NULL kept.
func (d postgresDialect) ReadColumn(column string, t core.SQLType) string {
	s := pgReadColumn(d, column, t)
	return s
}

func pgReadColumn(d postgresFamily, column string, t core.SQLType) string {
	switch t {
	case core.SQLInet:
		s := "abbrev(" + column + ")"
		return s
	case core.SQLCIDR:
		s := column + "::text"
		return s
	case core.SQLInterval:
		intervalText := d.intervalText(column)
		return intervalText
	case core.SQLInetArray:
		arrayOf := pgArrayOf(column, "abbrev(a)")
		return arrayOf
	case core.SQLCIDRArray:
		s := column + "::text[]"
		return s
	case core.SQLIntervalArray:
		arrayOf := pgArrayOf(column, d.intervalText("a"))
		return arrayOf
	}
	return column
}

// pgArrayOf maps each element a of an array column through expr, in order,
// NULL elements and a NULL array kept.
func pgArrayOf(column, expr string) string {
	arrayOf := "CASE WHEN " + column + " IS NULL THEN NULL ELSE ARRAY(SELECT " + expr + " FROM unnest(" + column +
		") WITH ORDINALITY AS u(a, n) ORDER BY n) END"
	return arrayOf
}

// foldedLike is `$ilike`: ILIKE, which lower-cases each character as
// filtermem.MatchLike does on a column declared with pg_c_utf8, and ASCII
// letters alone on one declared with "C".
func (postgresDialect) foldedLike(expr, pattern string, bind func(any) string) string {
	foldedLike := expr + " ILIKE " + bind(pattern) + ` ESCAPE '\'`
	return foldedLike
}

// boundKey types the key: -> and ->> take an integer too.
func (postgresDialect) boundKey(key string, bind func(any) string) string {
	boundKey := pgBoundKey(key, bind)
	return boundKey
}

func pgBoundKey(key string, bind func(any) string) string {
	param := bind(key) + "::text"
	return param
}

// likeEscape names the escape PostgreSQL's LIKE has by default.
func (postgresDialect) likeEscape() string { return ` ESCAPE '\'` }

// intervalText reads an interval as its canonical ISO 8601 text
// (isoInterval). An infinite interval reads as "infinity" or "-infinity",
// which rowtype.Interval refuses.
func (postgresDialect) intervalText(column string) string {
	intervalText := isoInterval(column, "WHEN NOT isfinite("+column+") THEN "+column+"::text ", "", "")
	return intervalText
}

// isoInterval renders an interval as the text IntervalStyle iso_8601 writes,
// which is rowtype.Interval's canonical text, under whatever style the session
// has: a cast to text would follow the session. Each field is extracted and
// written with its own sign; trim_scale drops the seconds' trailing zeros.
// nonFinite is the CASE branch, if any, that reads an infinite interval;
// whole and seconds cast the extracted fields to the types that write as
// written here, where extract's own type does not ("" where it does).
func isoInterval(column, nonFinite, whole, seconds string) string {
	interval := "(SELECT CASE WHEN " + column + " IS NULL THEN NULL " + nonFinite +
		"WHEN iso_y = 0 AND iso_mo = 0 AND iso_d = 0 AND iso_h = 0 AND iso_mi = 0 AND iso_s = 0 THEN 'PT0S'" +
		" ELSE 'P' || CASE WHEN iso_y <> 0 THEN iso_y || 'Y' ELSE '' END || CASE WHEN iso_mo <> 0 THEN iso_mo || 'M' ELSE '' END" +
		" || CASE WHEN iso_d <> 0 THEN iso_d || 'D' ELSE '' END || CASE WHEN iso_h <> 0 OR iso_mi <> 0 OR iso_s <> 0 THEN 'T' ELSE '' END" +
		" || CASE WHEN iso_h <> 0 THEN iso_h || 'H' ELSE '' END || CASE WHEN iso_mi <> 0 THEN iso_mi || 'M' ELSE '' END" +
		" || CASE WHEN iso_s <> 0 THEN trim_scale(iso_s) || 'S' ELSE '' END END" +
		" FROM (SELECT extract(year FROM " + column + ")" + whole + " AS iso_y, extract(month FROM " + column + ")" + whole + " AS iso_mo," +
		" extract(day FROM " + column + ")" + whole + " AS iso_d, extract(hour FROM " + column + ")" + whole + " AS iso_h," +
		" extract(minute FROM " + column + ")" + whole + " AS iso_mi, extract(second FROM " + column + ")" + seconds + " AS iso_s) AS iso_fields)"
	return interval
}

// DecimalValue reads a decimal column as it is (numeric is exact), a member
// as PathExpr's numeric, and a parameter cast to numeric: pgx sends a string
// in text format, which numeric parses exactly.
func (d postgresDialect) DecimalValue(o DecimalOperand) (string, error) {
	decimalValue, err := decimalSQL(o, d.decimalValue)
	return decimalValue, err
}

func (d postgresDialect) decimalValue(o DecimalOperand) string {
	decimalValue := pgDecimalValue(d, o)
	return decimalValue
}

func pgDecimalValue(d postgresFamily, o DecimalOperand) string {
	switch o.source {
	case decimalFromMember:
		decimalValue := d.PathExpr(o.path, core.FieldTypeDecimal)
		return decimalValue
	case decimalFromParam:
		decimalValue := o.sql + "::numeric"
		return decimalValue
	}
	return o.sql
}

// DecimalOrder is DecimalValue: numeric orders exactly.
func (d postgresDialect) DecimalOrder(o DecimalOperand) (string, error) {
	decimalOrder, err := decimalSQL(o, d.decimalOrder)
	return decimalOrder, err
}

func (d postgresDialect) decimalOrder(o DecimalOperand) string {
	decimalOrder := pgDecimalValue(d, o)
	return decimalOrder
}

// codePointColumn is CodePointOrder: the catalog says of a column that its
// collation is deterministic, not that it orders by code point.
func (d postgresDialect) codePointColumn(_ filter.ColumnRef, expr string) string {
	codePointOrder := d.CodePointOrder(expr)
	return codePointOrder
}

// codePointPair collates the column, which an index in the same collation
// serves.
func (d postgresDialect) codePointPair(column filter.ColumnRef, expr, operand string) (string, string) {
	codePointColumn := d.codePointColumn(column, expr)
	return codePointColumn, operand
}

// CodePointOrder applies pg_c_utf8, which orders strings by code point: the
// order SQLite's BINARY, filtermem.Evaluate and cursor values use. A column
// declared with it is indexed in the order every keyset sort and string
// range filter compiles to.
func (postgresDialect) CodePointOrder(expr string) string {
	codePointOrder := expr + " COLLATE " + dialect.PostgresCollation
	return codePointOrder
}

// pgDocument is a document column read as jsonb, whatever its storage.
func pgDocument(d dialect.Dialect, field *filter.FieldSchema) string {
	if field.Storage == "" || field.Storage == filter.StorageJSONB {
		document := fieldSQL(field, d)
		return document
	}
	document := "(" + fieldSQL(field, d) + ")::jsonb"
	return document
}

// elementRows reads a JSON array as jsonb_array_elements, an array path's
// member when it is one, and an array column with unnest.
func (d postgresDialect) elementRows(f *filter.FieldSchema, alias string) (from, isElement string) {
	from = pgElementRows(d, f, alias)
	return from, ""
}

func pgElementRows(d postgresFamily, f *filter.FieldSchema, alias string) string {
	var array string
	switch {
	case f.Path != nil:
		array = pgMember(d, pgPathDocument(d, f.Path), f.Path)
	case f.DataType == core.FieldTypeArray:
		elementRows := "unnest(" + fieldSQL(f, d) + ") AS " + alias + "(v)"
		return elementRows
	default:
		array = pgDocument(d, f)
	}
	elementRows := "jsonb_array_elements(CASE WHEN jsonb_typeof(" + array + ") = 'array' THEN " + array + " END) AS " + alias + "(v)"
	return elementRows
}

func (postgresDialect) objectElement(alias string) string {
	objectElement := pgObjectElement(alias)
	return objectElement
}

func pgObjectElement(alias string) string {
	objectElement := alias + ".v"
	return objectElement
}

// scalarElement reads a native array column's element as it is, and a JSON
// array's as an element path (PathExpr).
func (postgresDialect) scalarElement(f *filter.FieldSchema, alias string) *filter.FieldSchema {
	scalarElement := pgScalarElement(f, alias)
	return scalarElement
}

func pgScalarElement(f *filter.FieldSchema, alias string) *filter.FieldSchema {
	e := bound(filter.ElementOf(f))
	if f.Path == nil {
		// Each element is a value of the array column, which types it.
		stored, _ := storedColumn(f)
		filterbase.OfField(&e).Stored = filterbase.Column(stored)
		e.Table, e.Column, e.Expr = "", "", alias+".v"
		scalarElement := &e
		return scalarElement
	}
	e.Table, e.Column, e.Expr = "", "", ""
	e.Path = elementPath(alias, false)
	scalarElement := &e
	return scalarElement
}

// The operators that compare an array column with an array of values.
const (
	arrayContains = " @> " // holds each of them
	arrayOverlaps = " && " // holds one of them
)

// arrayOverlapMaxValues is the largest set an array column is tested for by
// arrayOverlaps, which compares each element with each member. An element
// table hashes a larger set's members, and reads a table no index serves
// sooner.
const arrayOverlapMaxValues = 32

// pgArrayCondition compares the array column field reads with values by op.
// The parameter takes the column's array type, which reads the values' texts.
func pgArrayCondition(d postgresFamily, field *filter.FieldSchema, op string, values any, bind func(any) string) (string, error) {
	texts, err := pgArrayTexts(core.TypeInfo{Type: field.Elem, NumberKind: field.NumberKind}, values)
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.ExternalName, err)
		return "", err
	}
	expr := FieldExpr(d, field)
	if field.Elem == core.FieldTypeInterval {
		column := d.intervalArrayOrder(intervalColumn(expr))
		array := pgArray(texts)
		compared := d.intervalArrayOrder(intervalParam(bind(array)))
		condition := column + op + compared
		return condition, nil
	}
	if comparesNumbers(field) {
		condition := pgNumbersCondition(d, field, expr, op, texts, bind)
		return condition, nil
	}
	array := pgArray(texts)
	param, err := d.castArray(field, bind(array))
	if err != nil {
		return "", err
	}
	condition := expr + op + param
	return condition, nil
}

// pgColumnContainsElement is pgContainsElement of an array column: `$eq` as
// `column @> ARRAY[value]`, and `$in` of at most arrayOverlapMaxValues values
// as `column && values`, which a GIN index on the column serves.
func pgColumnContainsElement(d postgresFamily, f *filter.FieldSchema, cond *filter.FilterNode, bind func(any) string) (string, bool, error) {
	op := arrayContains
	values := []any{cond.Value}
	switch cond.Op {
	case filter.OpEq:
	case filter.OpIn:
		members, ok := corevalue.AnySlice(cond.Value)
		if !ok || len(members) == 0 || len(members) > arrayOverlapMaxValues {
			return "", false, nil
		}
		op, values = arrayOverlaps, members
	default:
		return "", false, nil
	}
	if slices.Contains(values, nil) {
		return "", false, nil
	}
	held, err := pgArrayCondition(d, f, op, values, bind)
	if err != nil {
		return "", false, err
	}
	condition := "(" + FieldExpr(d, f) + " IS NOT NULL AND " + held + ")"
	return condition, true, nil
}

// containsElement renders `$some` of a string, boolean or number element of
// a jsonb array path equal to a value (`$eq`) as `doc @> fragment`, and to
// one of at most ContainmentMaxValues values (`$in`) as `doc @> ANY(...)`,
// each fragment the path's objects down to a one-element array. Containment
// holds exactly when the member is an array with an equal element; the
// document's NULL test keeps a NULL document False rather than Unknown, so
// `$some` stays two-valued under any negation. Decimals keep the element
// table (a decimal element may be held as a string). An array column's
// elements are pgColumnContainsElement's.
func (d postgresDialect) containsElement(f *filter.FieldSchema, cond *filter.FilterNode, bind func(any) string) (string, bool, error) {
	containsElement, element, err := pgContainsElement(d, f, cond, bind)
	return containsElement, element, err
}

func pgContainsElement(d postgresFamily, f *filter.FieldSchema, cond *filter.FilterNode, bind func(any) string) (string, bool, error) {
	if cond == nil || cond.Field == nil || !filterbase.IsElement(cond.Field) {
		return "", false, nil
	}
	p := f.Path
	if p == nil && f.DataType == core.FieldTypeArray {
		condition, ok, err := pgColumnContainsElement(d, f, cond, bind)
		return condition, ok, err
	}
	if p == nil || p.Storage != filter.StorageJSONB || !containable(f.Elem) {
		return "", false, nil
	}
	fragment := func(v any) (string, error) {
		fragment, err := containmentFragment(p.Segments, []any{v})
		return fragment, err
	}
	switch cond.Op {
	case filter.OpEq:
		if cond.Value == nil {
			return "", false, nil // `= NULL` holds for no element; [null] would contain it
		}
		frag, err := fragment(cond.Value)
		if err != nil {
			err = fmt.Errorf("field %s: %w", f.ExternalName, err)
			return "", false, err
		}
		s := "(" + pathDocument(p, d) + " IS NOT NULL AND " + pathDocument(p, d) + " @> " + bind(frag) + "::jsonb)"
		return s, true, nil
	case filter.OpIn:
		members, ok := corevalue.AnySlice(cond.Value)
		matched := !ok || len(members) == 0 || len(members) > d.containmentMaxValues() || slices.Contains(members, nil)
		if matched {
			return "", false, nil
		}
		frags, err := typedSlice(members, fragment)
		if err != nil {
			err = fmt.Errorf("field %s: %w", f.ExternalName, err)
			return "", false, err
		}
		s := "(" + pathDocument(p, d) + " IS NOT NULL AND " + d.containsAny(pathDocument(p, d), frags, bind) + ")"
		return s, true, nil
	}
	return "", false, nil
}

// timestampKey renders a TIMESTAMPTZ as its UTC wall time, which no session
// DateStyle or TimeZone changes, at microseconds, PostgreSQL's precision,
// padded to the canonical nine digits. An infinite timestamp has no key.
func (postgresDialect) timestampKey(expr string) string {
	timestampKey := pgTimestampKey(expr)
	return timestampKey
}

func pgTimestampKey(expr string) string {
	timestampKey := "to_char((" + expr + ") AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS.US\"000Z\"')"
	return timestampKey
}

// checkTermsFacet keys every terms facet.
func (postgresDialect) checkTermsFacet(*filter.FieldSchema) error { return nil }

// checkKeyType orders every key type.
func (postgresDialect) checkKeyType(core.FieldType) error { return nil }

// networkOrder is expr read as its type, inet or cidr, which PostgreSQL
// orders as corevalue.NetworkKey does (network_cmp). On a column of that type
// the cast is no expression at all, so the column's index, the primary
// key's included, serves the order; a text column holding the values is
// read as the type.
func (postgresDialect) networkOrder(expr string, t core.FieldType) string {
	order := "(" + expr + ")::" + string(t)
	return order
}

// intervalOrder is an interval column as it is: PostgreSQL compares its
// own type by value (interval_cmp_value), so the column's index serves
// equality and sets. A bound text is read as an interval, which parses ISO
// 8601.
func (postgresDialect) intervalOrder(o intervalOperand) string {
	if o.text {
		order := o.sql + "::interval"
		return order
	}
	return o.sql
}

// intervalArrayOrder is an interval array column as it is, whose
// containment compares its elements by value, and a bound array literal of
// canonical texts (pgArray) read as one: text[] reads the literal, and
// interval parses each element.
func (postgresDialect) intervalArrayOrder(o intervalOperand) string {
	if o.text {
		order := o.sql + "::text[]::interval[]"
		return order
	}
	return o.sql
}

// enumOrder is expr: PostgreSQL orders an enum by its labels' sort order,
// the order its type declares them in, so the column itself orders and
// its index, the primary key's included, serves the order. A bound is
// read as the column's enum type.
func (postgresDialect) enumOrder(expr string, _ *core.Enum) string { return expr }

// numberMember is pgNumberMember: jsonb writes a number plain.
func (postgresDialect) numberMember(kind, text string) string {
	numberMember := pgNumberMember(kind, text)
	return numberMember
}

// WithCatalog is the dialect writing a document as the json or text catalog
// declares its column (AssignedDocument, AssignedValue and InsertRows), and
// comparing a number with a narrower column as the widest type of its kind
// (widerNumber). PostgreSQL types every parameter pgx binds itself, an
// untyped literal (the simple protocol's) by the column it meets, a domain
// parameter as its base type is read, so no other render reads the catalog.
func (d postgresDialect) WithCatalog(catalog core.Catalog) Dialect {
	d.catalog = &catalog
	return d
}

// Typed is nil, whatever catalog the dialect holds: PostgreSQL types the
// parameters of a table it lacks itself (WithCatalog).
func (postgresDialect) Typed(iter.Seq[string]) error { return nil }

// catalogColumn is what the dialect's catalog declares of column of table,
// and an error wrapping core.ErrCatalogUnchecked where it lacks table.
func (d postgresDialect) catalogColumn(table, column string) (core.CatalogColumn, error) {
	if d.catalog == nil {
		refused := uncheckedTables([]string{table})
		return core.CatalogColumn{}, refused
	}
	columns, held := (*d.catalog)[table]
	if !held {
		refused := uncheckedTables([]string{table})
		return core.CatalogColumn{}, refused
	}
	declared := columns[column]
	return declared, nil
}

// castArray is param, which PostgreSQL types by the column it meets, but as an
// array of the wider type for numbers compared with a narrower column's
// (comparedType).
func (d postgresDialect) castArray(f *filter.FieldSchema, param string) (string, error) {
	wider := comparedType(d, f)
	if wider != "" {
		cast := param + "::" + wider + "[]"
		return cast, nil
	}
	return param, nil
}

// AssignedParam is param: PostgreSQL types a written value by its column.
func (postgresDialect) AssignedParam(_, _, param string) (string, error) { return param, nil }

// assignedCast is none, as AssignedParam casts none.
func (postgresDialect) assignedCast(core.CatalogColumn) string { return "" }

func (postgresDialect) readsTimesInBinary() bool { return true }

// nanLast is expr: float8 and numeric order NaN after +Infinity.
func (postgresDialect) nanLast(expr string, _ core.FieldType) string { return expr }

// sortClasses is nil: an index orders NaN after +Infinity and NULLs last
// (CREATE INDEX … NULLS LAST), as the keyset walks.
func (postgresDialect) sortClasses(filter.CursorKey) []keyClass { return nil }

// spansRanges is false: PostgreSQL filters an index scan by an OR of ranges,
// or reads them all as a bitmap and sorts.
func (postgresDialect) spansRanges() bool { return false }

func (postgresDialect) segmentsHoldRows() bool { return true }

// nanOrdered is comparison: PostgreSQL holds NaN greater than every number.
func (postgresDialect) nanOrdered(_ *filter.FieldSchema, _ string, _ bool, comparison string) string {
	return comparison
}

// numberKey reads a path member and a decimal as the numeric FieldExpr
// renders, exactly; trim_scale drops the scale a literal was written with
// (7.0, 1.50). A float column's key is its shortest text at the field's
// precision, which float8 and float4 output give while extra_float_digits
// is positive (PostgreSQL's default), read as numeric for plain notation.
// A float's or a decimal column's NaN and infinities have none
// (corevalue.NonFinite); a JSON member holds none.
func (d postgresDialect) numberKey(f *filter.FieldSchema) string {
	numberKey := pgNumberKey(d, f)
	return numberKey
}

func pgNumberKey(d postgresFamily, f *filter.FieldSchema) string {
	expr := FieldExpr(d, f)
	switch {
	case f.Path != nil:
		numberKey := "trim_scale(" + expr + ")::text"
		return numberKey
	case f.DataType == core.FieldTypeDecimal:
		numberKey := finite(expr, "trim_scale("+expr+")::text")
		return numberKey
	case f.DataType == core.FieldTypeInt:
		numberKey := "(" + expr + ")::text"
		return numberKey
	}
	text := "(" + expr + ")::float8::text"
	if f.NumberKind == reflect.Float32 {
		text = "(" + expr + ")::float4::text"
	}
	numberKey := finite(expr, text+"::numeric::text")
	return numberKey
}

// groupedValue is the value itself: PostgreSQL compares and hashes each of
// these types as its key's text compares, in a fraction of what writing the
// text takes. A numeric's equal values (1.0 and 1.00) share the key
// trim_scale gives them, and a float's two zeros numeric's one.
func (d postgresDialect) groupedValue(f *filter.FieldSchema) (string, bool) {
	value, ok := pgGroupedValue(d, f)
	return value, ok
}

func pgGroupedValue(d postgresFamily, f *filter.FieldSchema) (string, bool) {
	expr := FieldExpr(d, f)
	number := f.DataType == core.FieldTypeInt || f.DataType == core.FieldTypeFloat || f.DataType == core.FieldTypeDecimal
	if f.Path != nil {
		// A member's number is jsonb's numeric, and its timestamp or UUID
		// the canonical text.
		grouped := number || f.DataType == core.FieldTypeBool
		return expr, grouped
	}
	switch f.DataType {
	case core.FieldTypeInt, core.FieldTypeBool, core.FieldTypeDate, core.FieldTypeUUID:
		return expr, true
	case core.FieldTypeFloat:
		value := expr
		if f.NumberKind == reflect.Float32 {
			value = "(" + expr + ")::float4"
		}
		value = finite(expr, value)
		return value, true
	case core.FieldTypeDecimal:
		value := finite(expr, expr)
		return value, true
	case core.FieldTypeTimestamp:
		value := finite(expr, expr)
		return value, true
	}
	return "", false
}

// exactNumber casts an int to numeric, whose remainders are exact, and reads
// a float through its shortest text at its precision, as numberKey does.
// jsonb's numbers are numeric.
func (d postgresDialect) exactNumber(f *filter.FieldSchema) string {
	exactNumber := pgExactNumber(d, f)
	return exactNumber
}

func pgExactNumber(d postgresFamily, f *filter.FieldSchema) string {
	expr := FieldExpr(d, f)
	switch {
	case f.Path != nil:
		return expr
	case f.DataType == core.FieldTypeDecimal:
		number := finite(expr, expr)
		return number
	case f.DataType == core.FieldTypeInt:
		number := "(" + expr + ")::numeric"
		return number
	}
	text := "(" + expr + ")::float8::text"
	if f.NumberKind == reflect.Float32 {
		text = "(" + expr + ")::float4::text"
	}
	number := finite(expr, "("+text+")::numeric")
	return number
}

// aggregateNumbers is numeric's sum, min or max, each exact.
func (postgresDialect) aggregateNumbers(fn filter.AggregateFunc, expr string) string {
	aggregate := pgAggregateNumbers(fn, expr)
	return aggregate
}

func pgAggregateNumbers(fn filter.AggregateFunc, expr string) string {
	aggregate := string(fn) + "(" + expr + ")"
	return aggregate
}

// numberBucket is value less its remainder over width, mod keeping the
// value's sign.
func (postgresDialect) numberBucket(value, width string) string {
	bucket := pgNumberBucket(value, width)
	return bucket
}

func pgNumberBucket(value, width string) string {
	step := "(" + width + "::text)::numeric"
	bucket := "((" + value + ") - mod(mod((" + value + "), " + step + ") + " + step + ", " + step + "))"
	return bucket
}

func (postgresDialect) averageOrder(sum, count string) string {
	order := pgAverageOrder(sum, count)
	return order
}

func pgAverageOrder(sum, count string) string {
	order := "(" + sum + ")::float8 / NULLIF(" + count + ", 0)::float8"
	return order
}

// timeBucket truncates the value's UTC wall time, which no session TimeZone
// changes; an infinite value has no bucket.
func (d postgresDialect) timeBucket(f *filter.FieldSchema, unit filter.TimeUnit) string {
	bucket := pgTimeBucket(d, f, unit)
	return bucket
}

func pgTimeBucket(d postgresFamily, f *filter.FieldSchema, unit filter.TimeUnit) string {
	expr := FieldExpr(d, f)
	var wall string
	switch {
	case f.Path != nil:
		// A member is canonical text: its seconds place it in every bucket.
		wall = "left(" + expr + ", 19)::timestamp"
	case f.DataType == core.FieldTypeDate:
		// CockroachDB refuses an infinite date's cast.
		wall = finite(expr, "("+expr+")::date::timestamp")
	default:
		wall = finite(expr, "("+expr+") AT TIME ZONE 'UTC'")
	}
	bucket := "date_trunc('" + string(unit) + "', " + wall + ")"
	return bucket
}

// timeBucketKey writes the bucket as timestampKey does, or a date's as its
// text.
func (postgresDialect) timeBucketKey(f *filter.FieldSchema, bucket string) string {
	key := pgTimeBucketKey(f, bucket)
	return key
}

func pgTimeBucketKey(f *filter.FieldSchema, bucket string) string {
	if f.DataType == core.FieldTypeDate {
		key := "to_char(" + bucket + ", 'YYYY-MM-DD')"
		return key
	}
	key := "to_char(" + bucket + ", 'YYYY-MM-DD\"T\"HH24:MI:SS.US\"000Z\"')"
	return key
}

// finite is result, or NULL where value, a number, a date or a timestamp, is
// an infinity or NaN, which no facet keys. NaN is past one infinity or the
// other: PostgreSQL orders it last, CockroachDB first.
func finite(value, result string) string {
	s := "(CASE WHEN (" + value + ") < 'infinity' AND (" + value + ") > '-infinity' THEN " + result + " END)"
	return s
}

// PathExpr renders p's typed value for PostgreSQL. The document is read as
// jsonb and the member one object key at a time (pgMember); jsonb_typeof
// selects the member's JSON kind before any cast, so a wrong-typed member is
// NULL rather than a cast error. An element path
// reads its row's element, jsonb_array_elements' v.
func (d postgresDialect) PathExpr(p *filter.JSONPath, t core.FieldType) string {
	pathExpr := pgPathExpr(d, p, t)
	return pathExpr
}

func pgPathExpr(d postgresFamily, p *filter.JSONPath, t core.FieldType) string {
	state := filterbase.OfPath(p)
	if state.Element {
		v := pathDocument(p, d) + ".v"
		pathExpr := pgTypedMember(d, t, "jsonb_typeof("+v+")", "("+v+" #>> '{}')")
		return pathExpr
	}
	doc := pgPathDocument(d, p)
	pathExpr := pgTypedMember(d, t, "jsonb_typeof("+pgMember(d, doc, p)+")", "("+pgMemberText(d, doc, p)+")")
	return pathExpr
}

func (postgresDialect) textKey(expr string) string {
	textKey := pgTextKey(expr)
	return textKey
}

func pgTextKey(expr string) string {
	textKey := expr + "::text"
	return textKey
}

// languageSearch is true: search renders filter.SearchModeLanguage.
func (postgresDialect) languageSearch() bool { return true }

// search matches each field as `$ilike` does, or the fields' text search
// vector against the query's under the schema's Language.
func (d postgresDialect) search(schema *filter.SearchSchema, query string, startIdx int) (*searchCondition, error) {
	search, err := pgSearch(d, schema, query, startIdx)
	return search, err
}

func pgSearch(d postgresFamily, schema *filter.SearchSchema, query string, startIdx int) (*searchCondition, error) {
	mode := schema.Mode()
	if mode == filter.SearchModeLanguage {
		search, err := buildLanguageSearch(schema, d, query, startIdx)
		return search, err
	}
	search := buildFoldedLikeSearch(schema, d, query, startIdx)
	return search, nil
}
