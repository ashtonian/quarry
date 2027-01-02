package filtersql

import (
	"encoding/json"
	"fmt"
	"iter"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/filterkit"
	"github.com/ashtonian/quarry/internal/geo"
	"github.com/ashtonian/quarry/internal/jsonmerge"
)

// CockroachConfig configures the dialect Cockroach returns. Its zero value
// is the field's default.
type CockroachConfig struct {
	// ContainmentMaxValues bounds the `$in` sets a JSONB path, or a `$some`
	// of its array's elements, compares in a form an inverted index
	// serves, as PostgresConfig.ContainmentMaxValues bounds containment: 0
	// is DefaultContainmentMaxValues, and a negative value compares no set
	// so.
	ContainmentMaxValues int
}

// Cockroach is the dialect that generates SQL for CockroachDB, as cfg
// configures it. CockroachDB reads PostgreSQL's SQL with a few
// differences: every method is the PostgreSQL dialect's (Postgres) but
// those that render what CockroachDB reads otherwise, each saying how. JSON
// documents are JSONB columns and arrays native array columns, as on
// PostgreSQL; geo operators decide a JSONB point as PostGIS does
// (geoCondition), and native geometry storage is refused. Strings compare by
// code point under CockroachDB's default STRING order, so no collation is
// configured, and `$ilike` lower-cases as filtermem.MatchLike does
// (foldedLike). A terms facet on float32 values is refused
// (checkTermsFacet).
//
// CockroachDB types a parameter from where it stands, and types two kinds
// of column so that a parameter pgx binds cannot reach them in every
// execution mode: under the simple protocol pgx writes an array, bound as
// one array literal (pgArray), into the statement as an untyped string
// ('{bob,CAROL}'), which CockroachDB types as STRING, and
// no array of a CITEXT column, nor a CITEXT[] column, compares with or
// takes a STRING; in the other modes it types as the domain a parameter
// written to a domain-typed column (SET code = $1), or compared with a
// column of a domain over CITEXT (code = $1), and reads a domain
// parameter in no format pgx sends. The dialect a catalog types
// (WithCatalog) casts those parameters to the type the catalog declares:
// an array compared with a CITEXT column's values, or a CITEXT[] column,
// to CITEXT[] (castArray), one value compared with a column of a domain
// over CITEXT to CITEXT (ComparedParam), and a value written whole to a
// domain-typed column to the domain's base type, or one written to a
// CITEXT[] column to CITEXT[] (AssignedParam). It casts a value written to a
// column that declares a length too, which is cut to it otherwise
// (AssignedParam, ArrayAppend), and to INT8[] an array of integers compared
// with a narrower column's values (comparedType). A document a patch builds
// over the stored one is cast to a column of text (AssignedDocument), where
// it has the catalog. It casts nothing else: a value compared with an enum,
// a STRING or a CITEXT column, or with one of a domain over any other type,
// types itself, and a cast to STRING would refuse an enum's. The catalog
// tells it a CITEXT[] column apart too, which CockroachDB appends to through
// no function, in any mode (ArrayAppend). Without the catalog of a table it
// can tell none of these apart, so each render that may need the cast
// over a table its catalog lacks, or with no catalog at all, is an error
// wrapping core.ErrCatalogUnchecked (columnType): an array of text
// compared with a column's values, a value written whole and an append.
// One value compared binds uncast there, which every column but one of a
// domain over CITEXT takes; CockroachDB refuses that one.
// The SQL providers compile no statement over such a table at all
// (Typed). Every other render needs no column's type and works without a
// catalog. A caller compiling for the dialect itself reads one with
// quarrycrdb.ReadCatalog.
func Cockroach(cfg CockroachConfig) Dialect {
	d := cockroachDialect{config: cfg}
	return d
}

// cockroachDialect is the dialect Cockroach returns.
//
// Its exported write methods (AssignedParam, MergePatch, InsertRows and
// the rest) are provider plumbing for the internal write contract
// (internal/sqlwrite), exported because Go needs exported names to
// satisfy an interface declared in another package; they stay outside
// Dialect's contract and carry no compatibility promise.
type cockroachDialect struct {
	dialect.Cockroach
	config CockroachConfig
	// catalog is the catalog the dialect types parameters by, nil for
	// none: a pointer, so the dialect stays comparable.
	catalog *core.Catalog
}

// WithCatalog is the dialect typing the parameters CockroachDB cannot
// type itself by catalog (cockroachDialect).
func (d cockroachDialect) WithCatalog(catalog core.Catalog) Dialect {
	d.catalog = &catalog
	return d
}

// Typed is nil once the dialect's catalog (WithCatalog) holds each of
// tables, and otherwise an error wrapping core.ErrCatalogUnchecked that
// names the tables it lacks: the providers' check, before they compile a
// statement, that no render over tables will need a column's type the
// catalog cannot give (columnType), asked through the same lookup.
func (d cockroachDialect) Typed(tables iter.Seq[string]) error {
	var unchecked []string
	for table := range tables {
		_, held := d.catalogTable(table)
		if !held {
			unchecked = append(unchecked, table)
		}
	}
	if len(unchecked) == 0 {
		return nil
	}
	refused := uncheckedTables(unchecked)
	return refused
}

// catalogTable is what the dialect's catalog declares of table's columns,
// and whether it holds table: none without a catalog. It is the one lookup
// columnType and Typed both read, so a render and the providers' check
// cannot disagree on which tables the dialect can type.
func (d cockroachDialect) catalogTable(table string) (map[string]core.CatalogColumn, bool) {
	if d.catalog == nil {
		return nil, false
	}
	columns, held := (*d.catalog)[table]
	return columns, held
}

// catalogHolds reports whether the dialect's catalog holds table, which no
// name a statement chooses for its own rows may take (statementNames).
func (d cockroachDialect) catalogHolds(table string) bool {
	_, held := d.catalogTable(table)
	return held
}

// columnType is what the dialect's catalog declares of column of table,
// for a render whose SQL depends on it: none for a column the table lacks,
// which fails the statement that names it whatever it binds, and an error
// wrapping core.ErrCatalogUnchecked when the catalog lacks table, whose
// columns the dialect cannot tell apart (cockroachDialect).
func (d cockroachDialect) columnType(table, column string) (core.CatalogColumn, error) {
	columns, held := d.catalogTable(table)
	if !held {
		refused := uncheckedTables([]string{table})
		return core.CatalogColumn{}, refused
	}
	declared := columns[column]
	return declared, nil
}

// catalogColumn is columnType's: what the dialect's catalog declares of
// column of table.
func (d cockroachDialect) catalogColumn(table, column string) (core.CatalogColumn, error) {
	declared, err := d.columnType(table, column)
	return declared, err
}

// uncheckedTables is core.ErrCatalogUnchecked naming tables, those the
// dialect's catalog lacks, each once and in order; "" is the table a
// statement left unnamed (patchsql.WithTable).
func uncheckedTables(tables []string) error {
	slices.Sort(tables)
	tables = slices.Compact(tables)
	names := make([]string, len(tables))
	for i, table := range tables {
		names[i] = table
		if table == "" {
			names[i] = `""`
		}
	}
	named := "table " + names[0]
	if len(names) > 1 {
		named = "tables " + strings.Join(names, ", ")
	}
	refused := fmt.Errorf("%s: %w", named, core.ErrCatalogUnchecked)
	return refused
}

// castArray is param, an array bound to compare with f's values, cast to
// CITEXT[] where the catalog declares f's column CITEXT or CITEXT[],
// directly or through a domain (cockroachDialect), and to INT8[] for integers
// compared with a narrower column's (comparedType). Only an array of text
// can be compared with a CITEXT column's values, so param binds as it is,
// with no catalog asked, for any other (boundAsText), and for a field that
// reads a path or an expression, which compares no column.
func (d cockroachDialect) castArray(f *filter.FieldSchema, param string) (string, error) {
	wider := comparedType(d, f)
	if wider != "" {
		cast := param + "::" + wider + "[]"
		return cast, nil
	}
	ref, stored := storedColumn(f)
	if !stored || !boundAsText(f) {
		return param, nil
	}
	declared, err := d.columnType(ref.Table, ref.Column)
	if err != nil {
		err = fmt.Errorf("field %s: %w", f.ExternalName, err)
		return "", err
	}
	switch declared.Base {
	case "citext", "citext[]":
		cast := param + "::CITEXT[]"
		return cast, nil
	}
	return param, nil
}

// boundAsText reports whether the array castArray binds for f may hold
// text: f's values, or an array column's elements (mayHoldText).
func boundAsText(f *filter.FieldSchema) bool {
	bound := f.DataType
	if bound == core.FieldTypeArray {
		bound = f.Elem
	}
	text := mayHoldText(bound)
	return text
}

// mayHoldText reports whether a column of type t may be a CITEXT one, the
// only type whose catalog entry changes what cockroachDialect renders for
// a comparison: only a type that never holds text, a number or a
// timestamp say, rules it out; a string, a document or an undeclared type
// may.
func mayHoldText(t core.FieldType) bool {
	switch t {
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal, core.FieldTypeBool,
		core.FieldTypeTimestamp, core.FieldTypeDate, core.FieldTypeTime, core.FieldTypeInterval,
		core.FieldTypeInet, core.FieldTypeCIDR, core.FieldTypeMACAddr, core.FieldTypeUUID, core.FieldTypeGeo:
		return false
	}
	return true
}

// AssignedParam is param cast to the domain's base type (castable) when the
// catalog declares column of table a domain, and to CITEXT[] when it declares
// the column CITEXT[] (cockroachDialect); param for any other column. One that
// declares a length takes its type without it, as a domain does: a literal,
// which the simple protocol writes a parameter as, is read as the column's own
// type, and CockroachDB cuts a bit string and an array's elements to its
// length there, where the assignment of a typed value refuses one too long. An
// INT4 or INT2 column's is an INT8: CockroachDB types a bare one as the column,
// and an INSERT then stores a number past its range.
func (d cockroachDialect) AssignedParam(table, column, param string) (string, error) {
	declared, err := d.columnType(table, column)
	if err != nil {
		err = fmt.Errorf("column %s: %w", column, err)
		return "", err
	}
	assigned := castTo(param, d.assignedCast(declared))
	return assigned, nil
}

// readsTimesInBinary is false: CockroachDB reads each of them at least as fast
// from a text cast to its type.
func (cockroachDialect) readsTimesInBinary() bool { return false }

// assignedCast is the type AssignedParam casts a parameter of a column of type
// declared to, "" for none.
func (cockroachDialect) assignedCast(declared core.CatalogColumn) string {
	switch {
	case declared.Domain, declared.Length > 0:
		cast := castable(declared.Base)
		return cast
	case declared.Base == "citext[]":
		return "CITEXT[]"
	case declared.Base == "integer", declared.Base == "smallint":
		return "INT8"
	}
	return ""
}

// ComparedParam is param cast to CITEXT when the catalog declares column of
// table a domain over it, which types the parameter as the domain
// (cockroachDialect). A column of a table the catalog lacks, or of no
// catalog, compares with param itself: CockroachDB refuses it where the
// column is such a domain, and types it by any other.
func (d cockroachDialect) ComparedParam(table, column, param string) string {
	columns, _ := d.catalogTable(table)
	declared := columns[column]
	if declared.Domain && declared.Base == "citext" {
		cast := param + "::CITEXT"
		return cast
	}
	return param
}

// castable is base, a type named without its length
// (core.CatalogColumn.Base), as a cast that keeps a value whole: SQL reads
// CHARACTER and BIT with no length as a length of one, and cuts the value to
// it. The column's own type then holds the value to the length it declares.
// An array's elements are held so too.
func castable(base string) string {
	element, array := strings.CutSuffix(base, "[]")
	if array {
		elements := castable(element) + "[]"
		return elements
	}
	switch base {
	case "character":
		return "text"
	case "bit":
		return "bit varying"
	}
	return base
}

// postgresFamily is a dialect of a database that reads PostgreSQL's SQL:
// postgresDialect and cockroachDialect. The pg* functions render what they
// share, calling the dialect's own methods where its database differs, so
// each dialect's method set is one source of truth and no shared rendering
// reaches past an override.
type postgresFamily interface {
	Dialect
	// AssignedParam and MemberDocument are the write SQL's (quarry's
	// internal/sqlwrite), which the family's key sets and merges read
	// through too.
	AssignedParam(table, column, param string) (string, error)
	MemberDocument(expr string) (string, error)
	containmentMaxValues() int
	// memberIn holds where the string, boolean or number member at p, a
	// jsonb path, equals one of members, bound as one array: True exactly
	// where the typed comparison is (TwoValuedCondition).
	memberIn(p *filter.JSONPath, members []any, bind func(any) string) (string, error)
	// containsAny holds where doc, a jsonb document, contains one of
	// fragments, bound as one array.
	containsAny(doc string, fragments []string, bind func(any) string) string
	geoCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error)
	// foldedLike renders `$ilike`: expr matches pattern, a LIKE pattern
	// escaped by backslash, each character compared lower-cased.
	foldedLike(expr, pattern string, bind func(any) string) string
	// likeEscape follows a LIKE of a column as it is stored: the clause
	// that makes backslash the pattern's escape, or nothing where the
	// database takes no clause and backslash is its default.
	likeEscape() string
	// intervalText reads an interval column as its canonical ISO 8601 text.
	intervalText(column string) string
	// intervalArrayOrder renders o, an interval array column or a bound
	// array of canonical texts, as what an interval array's containment
	// compares by value, element by element as intervalOrder compares one.
	intervalArrayOrder(o intervalOperand) string
	// numberMember holds for a number member (decimals.Number) of jsonb
	// kind kind (jsonb_typeof) and text text (->>).
	numberMember(kind, text string) string
	// castArray is param, an array bound to compare with f's values (a set,
	// a key set, an array column's containment), as the database must be
	// told it is typed: param itself where the database types it, and an
	// error where the dialect cannot tell how it must be typed.
	castArray(f *filter.FieldSchema, param string) (string, error)
	// declaredColumn is what the catalog the dialect holds declares of
	// column of table, whose type decides how a write binds values to it
	// (writtenColumn): an error where the dialect must be told and is not.
	declaredColumn(table, column string) (core.CatalogColumn, error)
	// assignedCast is the type AssignedParam casts a parameter of a column of
	// type declared to, "" for none.
	assignedCast(declared core.CatalogColumn) string
	// readsTimesInBinary holds where the database reads an array of dates,
	// times of day, timestamps without a time zone or intervals faster in
	// binary than it parses their texts.
	readsTimesInBinary() bool
	// keyIn is KeyIn with each column read as read renders it (pgKeyIn).
	keyIn(table string, read func(column string) string, columns []string, types []core.TypeInfo, keys []core.Key, member bool, bind func(any) string) (string, error)
}

func (d cockroachDialect) containmentMaxValues() int {
	if d.config.ContainmentMaxValues == 0 {
		return DefaultContainmentMaxValues
	}
	return d.config.ContainmentMaxValues
}

// memberIn compares the member, read by `->`, with each member's JSON
// value, the values bound as one array literal (pgArray):
// `doc -> 'k' = ANY(values::JSONB[])`, which an inverted index on doc
// serves, and which CockroachDB estimates from the index's statistics, so
// it reads the index for a rare set and the sort's index for a common one.
// JSON equality is containment's on a scalar member: numbers by value, a
// member holding an array apart from its elements. It does not serve
// `doc @> ANY(fragments)`, and it plans a semi-join of containment over
// the unnested fragments as an inverted join, whatever the set's
// selectivity, which for a common set reads every match of every tenant.
func (d cockroachDialect) memberIn(p *filter.JSONPath, members []any, bind func(any) string) (string, error) {
	values, err := typedSlice(members, func(v any) (string, error) {
		b, err := coretext.Marshal(v)
		if err != nil {
			err = fmt.Errorf("marshal member value: %w", err)
			return "", err
		}
		conv := string(b)
		return conv, nil
	})
	if err != nil {
		return "", err
	}
	array := pgArray(values)
	memberIn := pgMember(d, pathDocument(p, d), p) + " = ANY(" + bind(array) + "::JSONB[])"
	return memberIn, nil
}

// containsAny tests the fragments of one bound array literal (pgArray)
// each by containment,
// `doc @> (fragments)[1] OR … OR doc @> (fragments)[n]`, a disjunction
// CockroachDB serves by the union of an inverted index's spans and
// estimates fragment by fragment, so it reads the index for a rare set and
// the sort's index for a common one (memberIn). n is at most
// ContainmentMaxValues.
func (cockroachDialect) containsAny(doc string, fragments []string, bind func(any) string) string {
	literal := pgArray(fragments)
	array := "(" + bind(literal) + "::JSONB[])"
	terms := make([]string, len(fragments))
	for i := range fragments {
		terms[i] = doc + " @> " + array + "[" + strconv.Itoa(i+1) + "]"
	}
	containsAny := "(" + strings.Join(terms, " OR ") + ")"
	return containsAny
}

// CodePointOrder reads expr as a plain STRING, which CockroachDB orders by
// its UTF-8 bytes, so by code point: a column of a linguistic collation
// (STRING COLLATE de) compares in that collation's order otherwise, and a
// COLLATE "C" on it keeps that order. CockroachDB drops the cast of a STRING
// column alone, so codePointColumn leaves it out for the other columns that
// need none.
func (cockroachDialect) CodePointOrder(expr string) string {
	codePointOrder := "(" + expr + ")::STRING"
	return codePointOrder
}

// codePointColumn is expr as it stands for a column of text the catalog
// declares bytewise, which is one of the default collation: CockroachDB
// orders it by its UTF-8 bytes. No index serves the cast of a VARCHAR or a
// STRING(n) column, whose type is not STRING's, so a sort or a range over
// one would read the whole table. An enum is bytewise too, and orders by
// its labels' position.
func (d cockroachDialect) codePointColumn(column filter.ColumnRef, expr string) string {
	columns, _ := d.catalogTable(column.Table)
	declared := columns[column.Column]
	if declared.Bytewise && !declared.Enum {
		return expr
	}
	codePointOrder := d.CodePointOrder(expr)
	return codePointOrder
}

// intervalText reads an interval as its canonical ISO 8601 text
// (isoInterval). CockroachDB holds no infinite interval, and its extract is
// a float8, whose text turns exponential at a million: the whole fields are
// read as integers, the seconds as an exact decimal (microseconds are six
// places).
func (cockroachDialect) intervalText(column string) string {
	intervalText := isoInterval(column, "", "::INT8", "::DECIMAL")
	return intervalText
}

// foldedLike lower-cases the value and the pattern, as filtermem.MatchLike
// compares them: CockroachDB's ILIKE folds case as Unicode does, so ſ
// matches s and ς σ, which no letter's lower case equates. lower is Go's, as
// filtermem.MatchLike's is, and takes no collated string, so a collated
// column is read as a plain STRING first; lower-casing a pattern changes no
// %, _ or \.
func (cockroachDialect) foldedLike(expr, pattern string, bind func(any) string) string {
	foldedLike := "lower((" + expr + ")::STRING) LIKE " + bind(strings.ToLower(pattern)) + ` ESCAPE '\'`
	return foldedLike
}

func (cockroachDialect) boundKey(key string, bind func(any) string) string {
	boundKey := pgBoundKey(key, bind)
	return boundKey
}

// likeEscape is empty: CockroachDB has no LIKE … ESCAPE of a CITEXT column or
// a domain over one ("unknown signature: like_escape(citext, string,
// string)"), and a LIKE without the clause escapes by backslash.
func (cockroachDialect) likeEscape() string { return "" }

// numberMember counts a number member's digits as pgNumberMember does,
// over the text CockroachDB writes a JSONB number in: plain notation, or
// d.dddE±n where the exponent is positive or the adjusted exponent n is
// below -6, a mantissa whose first digit is nonzero but for a zero. Written
// plain, such a number has n + 1 digits for n >= 0, all before the point;
// below, its zeros after "0." and its mantissa's digits but their trailing
// zeros, -n in all with the mantissa's; a zero has one.
func (cockroachDialect) numberMember(kind, text string) string {
	adjusted := "split_part(" + text + ", 'E', 2)::INT8"
	significant := "length(rtrim(replace(replace(split_part(" + text + ", 'E', 1), '-', ''), '.', ''), '0'))"
	digits := "CASE WHEN " + text + " NOT LIKE '%E%' THEN " + pgDigits(text) +
		" WHEN " + significant + " = 0 THEN 1 WHEN " + adjusted + " >= 0 THEN " + adjusted + " + 1" +
		" ELSE " + significant + " - " + adjusted + " END"
	numberMember := "(" + kind + " = 'number' AND " + digits + " <= " + strconv.Itoa(core.MaxDecimalDigits) + ")"
	return numberMember
}

// nanLast orders NaN after +Infinity as the pair (expr is NaN, expr):
// CockroachDB orders a float's and a decimal's NaN before every number,
// and equal to NaN. A NULL is a pair of NULLs, which orders and tests as
// the NULL it is; an index on the pair's two expressions serves it.
func (cockroachDialect) nanLast(expr string, t core.FieldType) string {
	nanLast := "(" + expr + " = " + crdbNaN(t) + ", " + expr + ")"
	return nanLast
}

// nanOrdered holds NaN, which CockroachDB orders before every number,
// above every bound: a comparison above it holds NaN too, one below it
// does not. A document member holds no NaN.
func (cockroachDialect) nanOrdered(field *filter.FieldSchema, expr string, above bool, comparison string) string {
	if field.Path != nil || (field.DataType != core.FieldTypeFloat && field.DataType != core.FieldTypeDecimal) {
		return comparison
	}
	if above {
		nanOrdered := "(" + comparison + " OR " + expr + " = " + crdbNaN(field.DataType) + ")"
		return nanOrdered
	}
	nanOrdered := "(" + comparison + " AND " + expr + " <> " + crdbNaN(field.DataType) + ")"
	return nanOrdered
}

// sortClasses splits what no CockroachDB index orders as the walk does: a
// float's or decimal's numbers, which an index orders with NaN before them
// (crdbNumbers), from its NaN, ordered after +Infinity; and a nullable
// key's values from its NULLs, which an index orders first ascending and
// no index takes NULLS LAST for. A key of any other type, NOT NULL, is one
// class.
func (d cockroachDialect) sortClasses(k filter.CursorKey) []keyClass {
	number := k.DataType == core.FieldTypeFloat || k.DataType == core.FieldTypeDecimal
	if !number && !k.Nullable {
		return nil
	}
	expr := keySQL(k, d)
	var classes []keyClass
	if number {
		classes = append(classes,
			keyClass{kind: classValues, where: crdbNumbers(expr, k.DataType)},
			keyClass{kind: classNaN, where: expr + " = " + crdbNaN(k.DataType)})
	} else {
		classes = append(classes, keyClass{kind: classValues, where: expr + " IS NOT NULL"})
	}
	if k.Nullable {
		classes = append(classes, keyClass{kind: classNull, where: expr + " IS NULL"})
	}
	return classes
}

// spansRanges is true: CockroachDB constrains one ordered scan to the spans an
// OR of ranges holds.
func (cockroachDialect) spansRanges() bool { return true }

// segmentsHoldRows is false: a secondary index holds its columns and the
// primary key, and a join reads the row by that.
func (cockroachDialect) segmentsHoldRows() bool { return false }

// crdbNumbers holds expr's numbers, the infinities included, and neither
// NaN nor NULL: CockroachDB compares NaN below -Infinity, so the bound is
// one index span.
func crdbNumbers(expr string, t core.FieldType) string {
	if t == core.FieldTypeDecimal {
		numbers := expr + " >= '-Infinity'::DECIMAL"
		return numbers
	}
	numbers := expr + " >= '-Infinity'::FLOAT8"
	return numbers
}

// crdbNaN is NaN as a value of t, a float or a decimal.
func crdbNaN(t core.FieldType) string {
	if t == core.FieldTypeDecimal {
		return "'NaN'::DECIMAL"
	}
	return "'NaN'::FLOAT8"
}

// checkTermsFacet refuses a terms facet on float32 values. Its key is the
// value's shortest text at float32 precision (0.1), and CockroachDB has no
// float32 in SQL to render it from: a FLOAT4 is a float8 in every
// expression, cast and text, rounded only on the wire, so it would key
// 0.1f as 0.10000000149011612.
func (cockroachDialect) checkTermsFacet(f *filter.FieldSchema) error {
	valueType := filter.FacetValueType(f)
	if valueType == core.FieldTypeFloat && f.NumberKind == reflect.Float32 {
		err := fmt.Errorf("float32 values have no key cockroachdb renders as the other providers do: %w", ErrUnsupportedDialect)
		return err
	}
	return nil
}

// checkKeyType refuses an inet or cidr key. CockroachDB orders an INET by
// its family, prefix length and address, not by its network address
// first, as PostgreSQL and corevalue.NetworkKey do: 11.0.0.0/8 before
// 9.255.0.0/16, and 9.9.9.9 after 10.0.0.3/31. It has no network function
// to render that order from, and no index would serve the expression, so
// a walk of the key would disagree with the other providers' and with the
// cursor's.
func (cockroachDialect) checkKeyType(t core.FieldType) error {
	if corevalue.IsNetworkType(t) {
		err := fmt.Errorf("%s values have no key order cockroachdb renders as the other providers do: %w", t, ErrUnsupportedDialect)
		return err
	}
	return nil
}

// networkOrder is expr as CockroachDB orders an INET, which is not
// corevalue.NetworkKey's order: no key reaches it, since checkKeyType refuses
// a network key.
func (cockroachDialect) networkOrder(expr string, _ core.FieldType) string { return expr }

// intervalOrder is an interval as DECIMAL, its PostgreSQL comparison value
// in seconds, exact to the microsecond: CockroachDB's own interval equality
// and order are not PostgreSQL's for values whose fields carry mixed signs,
// in any plan, while the cast is plan-independent, and an expression index
// on (column::DECIMAL) serves equality and sets. A bound text is read as
// an INTERVAL first, which parses ISO 8601.
func (cockroachDialect) intervalOrder(o intervalOperand) string {
	if o.text {
		order := o.sql + "::INTERVAL::DECIMAL"
		return order
	}
	order := "(" + o.sql + ")::DECIMAL"
	return order
}

// intervalArrayOrder is an interval array as DECIMAL[], each element its
// comparison value (intervalOrder), so containment compares elements by
// value and an inverted index on (column::DECIMAL[]) serves it. A bound
// array literal of canonical texts (pgArray) is read as STRING[] first,
// which reads the literal, then as INTERVAL[], which parses each element.
func (cockroachDialect) intervalArrayOrder(o intervalOperand) string {
	if o.text {
		order := o.sql + "::STRING[]::INTERVAL[]::DECIMAL[]"
		return order
	}
	order := "(" + o.sql + ")::DECIMAL[]"
	return order
}

// enumOrder is postgresDialect.enumOrder: CockroachDB orders an ENUM by
// its labels' declared order too.
func (cockroachDialect) enumOrder(expr string, _ *core.Enum) string { return expr }

// ReadColumn reads network and interval values as text, as
// postgresDialect.ReadColumn does, an interval through intervalText.
func (d cockroachDialect) ReadColumn(column string, t core.SQLType) string {
	s := pgReadColumn(d, column, t)
	return s
}

// keyText is the compact JSON array of the expressions' texts, the text
// corevalue.KeyText gives a key of several columns. CockroachDB writes a JSON
// array with a space after each comma, so the array is joined here from
// each text's JSON string (crdbJSONString).
func (d cockroachDialect) keyText(exprs []string) string {
	texts := make([]string, len(exprs))
	for i, e := range exprs {
		texts[i] = "COALESCE(" + crdbJSONString(d.textKey(e)) + ", 'null')"
	}
	keyText := "('[' || " + strings.Join(texts, " || ',' || ") + " || ']')"
	return keyText
}

// crdbJSONString is the JSON string of text expr as corevalue.KeyText writes it.
// CockroachDB's to_json escapes as core does but for a backspace and a form
// feed, which it writes \u0008 and \u000c where core writes \b and \f. A
// backslash a JSON string escapes is always \\, so each \\ is set aside
// (as U+0001, which to_json always escapes) before the two are rewritten,
// and every \u0008 left is a backspace's escape.
func crdbJSONString(expr string) string {
	jsonString := `replace(replace(replace(replace(to_json(` + expr + `)::STRING, '\\', e'\x01'), '\u0008', '\b'), '\u000c', '\f'), e'\x01', '\\')`
	return jsonString
}

// numberKey is the value's canonical decimal text, as
// postgresDialect.numberKey's: a path member's or a decimal's exact value
// with no trailing zeros, a float's shortest text (float8 output, which is
// exact as a decimal), each written plain (crdbPlainDecimal), and NULL for
// a float's or a decimal's NaN or infinity. A float32's float8 text keys no
// facet (checkTermsFacet).
func (d cockroachDialect) numberKey(f *filter.FieldSchema) string {
	expr := FieldExpr(d, f)
	switch {
	case f.Path != nil:
		numberKey := crdbPlainDecimal(expr)
		return numberKey
	case f.DataType == core.FieldTypeDecimal:
		numberKey := finite(expr, crdbPlainDecimal(expr))
		return numberKey
	case f.DataType == core.FieldTypeInt:
		numberKey := "(" + expr + ")::STRING"
		return numberKey
	}
	numberKey := finite(expr, crdbPlainDecimal("("+expr+")::FLOAT8::DECIMAL"))
	return numberKey
}

// crdbPlainDecimal is decimal expr, a finite DECIMAL, as plain text with no
// trailing zeros (core.DecimalText). trim_scale drops them and any positive
// exponent, after which CockroachDB still writes a value under a millionth
// exponentially (1.5E-7), which is rewritten as its zeros and digits.
func crdbPlainDecimal(expr string) string {
	text := "trim_scale(" + expr + ")::STRING"
	plainDecimal := "(CASE WHEN " + text + " NOT LIKE '%E%' THEN " + text +
		" ELSE CASE WHEN " + text + " LIKE '-%' THEN '-' ELSE '' END || '0.' || repeat('0', -split_part(" + text + ", 'E', 2)::INT8 - 1)" +
		" || replace(replace(split_part(" + text + ", 'E', 1), '-', ''), '.', '') END)"
	return plainDecimal
}

// Condition is postgresDialect.Condition: CockroachDB reads the same SQL.
func (d cockroachDialect) Condition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	if op == filter.OpEq {
		unfolded, err := unfoldedEquality(d, field, value)
		if err != nil {
			return "", err
		}
		op = unfolded
	}
	condition, err := pgCondition(d, field, op, value, bind)
	return condition, err
}

// memberSet is postgresDialect.memberSet: CockroachDB reads the same SQL.
func (d cockroachDialect) memberSet(field *filter.FieldSchema, members []any, in bool, bind func(any) string) (string, error) {
	memberSet, err := pgMemberSet(d, field, members, in, bind)
	return memberSet, err
}

// setRows is postgresDialect.setRows: CockroachDB reads the same SQL.
func (d cockroachDialect) setRows(field *filter.FieldSchema, members []any, bind func(any) string) (string, error) {
	setRows, err := pgSetRows(d, field, members, bind)
	return setRows, err
}

// TwoValuedCondition is postgresDialect.TwoValuedCondition, a set by
// memberIn.
func (d cockroachDialect) TwoValuedCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, bool, error) {
	twoValuedCondition, valuedCondition, err := pgTwoValuedCondition(d, field, op, value, bind)
	return twoValuedCondition, valuedCondition, err
}

// geoCondition decides the geo operators on a JSONB point as
// filtermem.Evaluate and sqliteDialect do (internal/geo), PostGIS's answers,
// in arithmetic CockroachDB evaluates exactly; its own spatial predicates
// answer otherwise. Its ST_CoveredBy and ST_Intersects miss a point on some
// polygon vertices that ST_Relate puts on the boundary, so `$within` and
// `$intersects` count the ring's winding number around the point
// (crdbCoveredBy) or compare it with the box; its geography cast refuses a
// latitude beyond a pole, which PostGIS reflects, so `$near` reflects it
// first (crdbGeodeticLat) and measures with ST_DWithin, whose spheroid
// distance is PostGIS's. A coordinate is read as PostgreSQL's float8 reads
// it (crdbCoordinate); the operand's coordinates and distance bind as
// PostgreSQL's do (pgFloatParam). A NULL point is NULL; one with NaN or an
// infinity is near, in and on nothing. Native geometry and geography storage
// would need CockroachDB's predicates: E2115.
func (d cockroachDialect) geoCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error) {
	err := filter.ValidateGeoValue(field, value)
	if err != nil {
		return "", err
	}
	if field.GeoConfig != nil && field.GeoConfig.StorageType != filter.GeoStorageJSONB {
		err = geoUnsupported(d, field, op, "native "+string(field.GeoConfig.StorageType)+" storage")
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
		near := "ST_DWithin(ST_SetSRID(ST_MakePoint(quarry_pt.lon, " + crdbGeodeticLat("quarry_pt.r") + "), 4326)::geography, " +
			"ST_SetSRID(ST_MakePoint(" + number(v.Lon) + ", " + number(v.Lat) + "), 4326)::geography, " + number(meters) + ")"
		geoCondition := d.pointPredicate(field, near, true)
		return geoCondition, nil
	case *filter.GeoBoundingBox:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		box := filterkit.GeoBox(v)
		covers := "quarry_pt.lat >= " + number(box.South) + " AND quarry_pt.lat <= " + number(box.North) +
			" AND quarry_pt.lon >= " + number(box.West) + " AND quarry_pt.lon <= " + number(box.East)
		geoCondition := d.pointPredicate(field, covers, false)
		return geoCondition, nil
	case *filter.GeoPolygon:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		geoCondition := d.pointPredicate(field, crdbCoveredBy(filterkit.GeoRing(v), bind), false)
		return geoCondition, nil
	}
	geoOperatorTakeErr := fmt.Errorf("geo operator %s does not take %s", op, gowalker.TypeText(reflect.TypeOf(value)))
	return "", geoOperatorTakeErr
}

// pointPredicate is holds, a predicate of the field's point as quarry_pt.lat
// and quarry_pt.lon, NULL for a NULL point and false for a point with NaN or
// an infinity. The point is read once, in a scalar subquery
// (crdbCoordinates); with geodetic set it also holds quarry_pt.r, the
// latitude reduced to [-180, 180] for crdbGeodeticLat: fmod, then a turn
// either way, each exact.
func (d cockroachDialect) pointPredicate(field *filter.FieldSchema, holds string, geodetic bool) string {
	point := crdbCoordinates(d, field)
	if geodetic {
		point = "SELECT lat, lon, CASE WHEN m > 180 THEN m - 360 WHEN m < -180 THEN m + 360 ELSE m END AS r" +
			" FROM (SELECT lat, lon, lat % 360 AS m FROM (" + point + ") AS quarry_coords) AS quarry_coords"
	}
	pointPredicate := "(SELECT CASE WHEN quarry_pt.lat IS NULL OR quarry_pt.lon IS NULL THEN NULL" +
		" WHEN quarry_pt.lat = 'NaN' OR quarry_pt.lon = 'NaN' THEN false" +
		" ELSE " + holds + " END FROM (" + point + ") AS quarry_pt)"
	return pointPredicate
}

// crdbGeodeticLat is the latitude geo.Geodetic gives, PostGIS's reflection
// across a pole, of a latitude r already reduced to [-180, 180] by turns
// (pointPredicate). Every step subtracts values within a factor of two of
// each other, so each is exact and the result is geo.Geodetic's bit for bit.
func crdbGeodeticLat(r string) string {
	geodeticLat := "CASE WHEN " + r + " > 90 THEN 180 - " + r + " WHEN " + r + " < -90 THEN -180 - " + r + " ELSE " + r + " END"
	return geodeticLat
}

// crdbCoveredBy is geo.CoveredBy of the point quarry_pt by ring: the ring's
// edges are bound as four float8 array literals (pgArray) of each
// coordinate's text, which float8's input reads back bit for bit
// (pgFloatText), a repeated point's edge dropped, and each edge whose
// latitudes span the point's adds its winding (the cross product's sign,
// its two products each rounded as CockroachDB rounds every float8
// operation) or puts the point on the edge.
func crdbCoveredBy(ring []geo.Point, bind func(any) string) string {
	var aLat, aLon, bLat, bLon []string
	for i, a := range ring {
		b := ring[(i+1)%len(ring)]
		if a == b {
			continue
		}
		aLat = append(aLat, pgFloatText(a.Lat))
		aLon = append(aLon, pgFloatText(a.Lon))
		bLat = append(bLat, pgFloatText(b.Lat))
		bLon = append(bLon, pgFloatText(b.Lon))
	}
	edges := bind(pgArray(aLat)) + "::FLOAT8[], " + bind(pgArray(aLon)) + "::FLOAT8[], " +
		bind(pgArray(bLat)) + "::FLOAT8[], " + bind(pgArray(bLon)) + "::FLOAT8[]"
	onEdge := "e.a_lon <= quarry_pt.lon AND quarry_pt.lon < e.b_lon OR e.a_lon >= quarry_pt.lon AND quarry_pt.lon > e.b_lon" +
		" OR e.a_lat <= quarry_pt.lat AND quarry_pt.lat < e.b_lat OR e.a_lat >= quarry_pt.lat AND quarry_pt.lat > e.b_lat"
	winding := "CASE WHEN e.side < 0 AND e.a_lat <= quarry_pt.lat AND quarry_pt.lat < e.b_lat THEN 1" +
		" WHEN e.side > 0 AND e.b_lat <= quarry_pt.lat AND quarry_pt.lat < e.a_lat THEN -1 ELSE 0 END"
	coveredBy := "COALESCE((SELECT bool_or(e.side = 0 AND (" + onEdge + ")) OR sum(" + winding + ") <> 0" +
		" FROM (SELECT a_lat, a_lon, b_lat, b_lon, (quarry_pt.lon - a_lon) * (b_lat - a_lat) - (b_lon - a_lon) * (quarry_pt.lat - a_lat) AS side" +
		" FROM unnest(" + edges + ") AS edges(a_lat, a_lon, b_lat, b_lon)" +
		" WHERE quarry_pt.lat <= greatest(a_lat, b_lat) AND quarry_pt.lat >= least(a_lat, b_lat)) AS e), false)"
	return coveredBy
}

// crdbCoordinates is the statement reading the field's point as lat and lon,
// each member as geo.Coordinate reads it: NULL where it is no coordinate,
// NaN for an infinity too. CockroachDB's FLOAT8 input is Go's
// strconv.ParseFloat, which fails the statement on a text that is no number
// or past float8's range, and CockroachDB has no form of the cast that does
// not fail, nor jsonpath's double(). So each text is taken apart first, a
// step per subquery, and only one known to be a number in range is cast:
//
//	t         the text trimmed and lower-cased; NULL for one with a character no number has
//	hex, dec  whether t is a hexadecimal or a decimal number
//	m, x      its mantissa without sign or 0x, and its exponent
//	d, p      the mantissa's digits from the first that is not 0, and the power of its base the point before them stands at
func crdbCoordinates(d dialect.Dialect, field *filter.FieldSchema) string {
	latKey, lonKey := filterkit.GeoKeys(field)
	document := fieldSQL(field, d)
	members := [...]struct{ name, text string }{
		{"lat", "(" + document + "->>" + d.QuoteLiteral(latKey) + ")"},
		{"lon", "(" + document + "->>" + d.QuoteLiteral(lonKey) + ")"},
	}
	var texts, kinds, parts, scales, values []string
	for _, m := range members {
		t, hex, dec, mantissa, exponent, digits, point := m.name+"_t", m.name+"_hex", m.name+"_dec", m.name+"_m", m.name+"_x", m.name+"_d", m.name+"_p"
		texts = append(texts,
			"CASE WHEN "+m.text+` !~ '[^\x01-\x7f]|_' THEN lower(btrim(`+m.text+`, e' \t\n\x0b\f\r')) END AS `+t)
		kinds = append(kinds, t,
			t+` ~ '^[+-]?0x([0-9a-f]+\.?[0-9a-f]*|\.[0-9a-f]+)(p[+-]?[0-9]+)?$' AS `+hex,
			t+` ~ '^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)(e[+-]?[0-9]+)?$' AS `+dec)
		parts = append(parts, t, hex, dec,
			"CASE WHEN "+hex+" THEN substr(split_part(ltrim("+t+", '+-'), 'p', 1), 3) WHEN "+dec+" THEN split_part(ltrim("+t+", '+-'), 'e', 1) END AS "+mantissa,
			"CASE WHEN "+hex+" THEN split_part("+t+", 'p', 2) WHEN "+dec+" THEN split_part("+t+", 'e', 2) END AS "+exponent)
		scales = append(scales, t, hex, dec, exponent,
			"ltrim(replace("+mantissa+", '.', ''), '0') AS "+digits,
			"(length(ltrim(replace("+mantissa+", '.', ''), '0')) - length(split_part("+mantissa+", '.', 2))) * CASE WHEN "+hex+" THEN 4 ELSE 1 END"+
				" + CASE WHEN "+exponent+" = '' THEN 0 WHEN length(ltrim("+exponent+", '+-0')) < 10 THEN "+exponent+"::INT8"+
				" WHEN "+exponent+" LIKE '-%' THEN -1000000000 ELSE 1000000000 END AS "+point)
		values = append(values, crdbCoordinate(t, hex, dec, exponent, digits, point)+" AS "+m.name)
	}
	coordinates := "SELECT " + strings.Join(texts, ", ")
	for _, step := range [][]string{kinds, parts, scales, values} {
		coordinates = "SELECT " + strings.Join(step, ", ") + " FROM (" + coordinates + ") AS quarry_coords"
	}
	return coordinates
}

// crdbCoordinate is the coordinate of a member crdbCoordinates took apart,
// by its columns. A number overflows where its digits are not below those of
// the first value that rounds past the largest float64, at the power of the
// base they stand at; digits without leading zeros compare as texts. One
// that is not 0 and rounds to 0 underflows, which CockroachDB reads and
// float8's input refuses.
func crdbCoordinate(text, hex, dec, exponent, digits, point string) string {
	inRange := digits + " = '' OR " +
		"CASE WHEN " + hex + " THEN " + point + " < 1024 OR " + digits + " < CASE " + point +
		" WHEN 1024 THEN 'fffffffffffffc' WHEN 1025 THEN '7ffffffffffffe' WHEN 1026 THEN '3fffffffffffff' WHEN 1027 THEN '1fffffffffffff8' END" +
		" ELSE " + point + " < 309 OR " + point + " = 309 AND " + digits + " < '" + float64Overflow + "' END"
	// ParseFloat reads a hexadecimal number only with its exponent.
	value := "(" + text + " || CASE WHEN " + hex + " AND " + exponent + " = '' THEN 'p0' ELSE '' END)::FLOAT8"
	coordinate := "CASE WHEN " + text + ` ~ '^[+-]?(nan(\([0-9a-z_]*\))?|inf(inity)?)$' THEN 'NaN'::FLOAT8` +
		" WHEN (" + hex + " OR " + dec + ") AND (" + inRange + ") THEN" +
		" CASE WHEN " + digits + " = '' OR " + value + " <> 0 THEN " + value + " END END"
	return coordinate
}

// float64Overflow is overflowDigits' text.
var float64Overflow = overflowDigits() //nolint:gochecknoglobals // read-only

// overflowDigits are the digits of the least integer that rounds past the
// largest float64, halfway between it and 2^1024, without the trailing
// zeros.
func overflowDigits() string {
	past := new(big.Int).Lsh(big.NewInt(1), 1024)
	half := new(big.Int).Lsh(big.NewInt(1), 970)
	overflow := new(big.Int).Sub(past, half)
	digits := strings.TrimRight(overflow.String(), "0")
	return digits
}

// MarshalValue is postgresDialect.MarshalValue: CockroachDB reads the same SQL.
func (cockroachDialect) MarshalValue(value any, t core.TypeInfo) (any, error) {
	marshalValue, err := pgMarshalValue(value, t)
	return marshalValue, err
}

// StoresAsText is postgresDialect.StoresAsText: CockroachDB reads the same SQL.
func (cockroachDialect) StoresAsText(t core.FieldType) bool {
	storesAsText := pgStoresAsText(t)
	return storesAsText
}

// CTEMaterializeHint is postgresDialect.CTEMaterializeHint: CockroachDB
// reads the same SQL.
func (cockroachDialect) CTEMaterializeHint() string {
	cteMaterializeHint := pgCTEMaterializeHint()
	return cteMaterializeHint
}

// drivingJoin is postgresDialect.drivingJoin: CockroachDB reads the same SQL.
func (cockroachDialect) drivingJoin() string {
	drivingJoin := pgDrivingJoin()
	return drivingJoin
}

// RowLock is postgresDialect.RowLock: CockroachDB reads the same SQL.
func (cockroachDialect) RowLock() string {
	rowLock := pgRowLock()
	return rowLock
}

// EstimateRows is false: CockroachDB's EXPLAIN has no JSON format, and its
// text plan carries no format promise, so an estimated total counts
// exactly.
func (cockroachDialect) EstimateRows(string) (string, bool) { return "", false }

// DecimalValue is postgresDialect.DecimalValue: CockroachDB reads the same SQL.
func (d cockroachDialect) DecimalValue(o DecimalOperand) (string, error) {
	decimalValue, err := decimalSQL(o, d.decimalValue)
	return decimalValue, err
}

func (d cockroachDialect) decimalValue(o DecimalOperand) string {
	decimalValue := pgDecimalValue(d, o)
	return decimalValue
}

// DecimalOrder is postgresDialect.DecimalOrder: CockroachDB reads the same SQL.
func (d cockroachDialect) DecimalOrder(o DecimalOperand) (string, error) {
	decimalOrder, err := decimalSQL(o, d.decimalOrder)
	return decimalOrder, err
}

func (d cockroachDialect) decimalOrder(o DecimalOperand) string {
	decimalOrder := pgDecimalValue(d, o)
	return decimalOrder
}

// codePointPair orders the column by code point, which its index serves where
// codePointColumn reads it as it stands. The operand's text compares so either
// way.
func (d cockroachDialect) codePointPair(column filter.ColumnRef, expr, operand string) (string, string) {
	codePointColumn := d.codePointColumn(column, expr)
	return codePointColumn, operand
}

// elementRows is postgresDialect.elementRows: CockroachDB reads the same SQL.
func (d cockroachDialect) elementRows(f *filter.FieldSchema, alias string) (from, isElement string) {
	from = pgElementRows(d, f, alias)
	return from, ""
}

// objectElement is postgresDialect.objectElement: CockroachDB reads the same
// SQL.
func (cockroachDialect) objectElement(alias string) string {
	objectElement := pgObjectElement(alias)
	return objectElement
}

// scalarElement is postgresDialect.scalarElement: CockroachDB reads the same
// SQL.
func (cockroachDialect) scalarElement(f *filter.FieldSchema, alias string) *filter.FieldSchema {
	scalarElement := pgScalarElement(f, alias)
	if computedInteger(f) {
		// No catalog declares the array's type, so unfoldedEquality cannot
		// tell which integers it holds.
		scalarElement.Expr += "::INT8"
	}
	return scalarElement
}

// containsElement is postgresDialect.containsElement, a set by
// containsAny.
func (d cockroachDialect) containsElement(f *filter.FieldSchema, cond *filter.FilterNode, bind func(any) string) (string, bool, error) {
	containsElement, element, err := pgContainsElement(d, f, cond, bind)
	return containsElement, element, err
}

// timestampKey is postgresDialect.timestampKey: CockroachDB reads the same SQL.
func (cockroachDialect) timestampKey(expr string) string {
	timestampKey := pgTimestampKey(expr)
	return timestampKey
}

// groupedValue is postgresDialect.groupedValue: CockroachDB compares and
// hashes the same types by value.
func (d cockroachDialect) groupedValue(f *filter.FieldSchema) (string, bool) {
	value, ok := pgGroupedValue(d, f)
	return value, ok
}

// exactNumber is postgresDialect.exactNumber: CockroachDB reads the same
// SQL. It reads no float32 (checkTermsFacet).
func (d cockroachDialect) exactNumber(f *filter.FieldSchema) string {
	exactNumber := pgExactNumber(d, f)
	return exactNumber
}

// aggregateNumbers is postgresDialect.aggregateNumbers: CockroachDB's
// DECIMAL sum, min and max are exact.
func (cockroachDialect) aggregateNumbers(fn filter.AggregateFunc, expr string) string {
	aggregate := pgAggregateNumbers(fn, expr)
	return aggregate
}

// numberBucket is postgresDialect.numberBucket: CockroachDB's DECIMAL
// remainder is exact.
func (cockroachDialect) numberBucket(value, width string) string {
	bucket := pgNumberBucket(value, width)
	return bucket
}

// averageOrder is postgresDialect.averageOrder: CockroachDB reads the same
// SQL.
func (cockroachDialect) averageOrder(sum, count string) string {
	order := pgAverageOrder(sum, count)
	return order
}

// timeBucket is postgresDialect.timeBucket: CockroachDB reads the same SQL.
func (d cockroachDialect) timeBucket(f *filter.FieldSchema, unit filter.TimeUnit) string {
	bucket := pgTimeBucket(d, f, unit)
	return bucket
}

// timeBucketKey is postgresDialect.timeBucketKey: CockroachDB reads the same
// SQL.
func (cockroachDialect) timeBucketKey(f *filter.FieldSchema, bucket string) string {
	key := pgTimeBucketKey(f, bucket)
	return key
}

// PathExpr is postgresDialect.PathExpr: CockroachDB reads the same SQL.
func (d cockroachDialect) PathExpr(p *filter.JSONPath, t core.FieldType) string {
	pathExpr := pgPathExpr(d, p, t)
	return pathExpr
}

// textKey is postgresDialect.textKey: CockroachDB reads the same SQL.
func (cockroachDialect) textKey(expr string) string {
	textKey := pgTextKey(expr)
	return textKey
}

// languageSearch is postgresDialect.languageSearch: CockroachDB reads the
// same SQL.
func (cockroachDialect) languageSearch() bool { return true }

// search is postgresDialect.search: CockroachDB reads the same SQL.
func (d cockroachDialect) search(schema *filter.SearchSchema, query string, startIdx int) (*searchCondition, error) {
	search, err := pgSearch(d, schema, query, startIdx)
	return search, err
}

// ChangedCondition is postgresDialect.ChangedCondition but for the values
// whose CockroachDB text spells one value more than one way: a document,
// compared by its canonical form (crdbDocumentChanged), and a MAC address,
// which a STRING column holds as written, by its canonical text
// (crdbMACText), an array's element by element. The stored comparison goes
// first, so a row holding the very text written costs no rewrite. What a type
// writes itself is neither, and compares as it does on PostgreSQL.
func (cockroachDialect) ChangedCondition(column, expr string, t core.TypeInfo) (string, error) {
	if t.WritesItself() {
		changedCondition := pgStoredChanged(column, expr)
		return changedCondition, nil
	}
	kind, byForm := canonical.KindOf(t)
	switch {
	case byForm && kind == canonical.Document:
		// A placeholder cast to JSONB is a JSONB one, which assigns to no
		// STRING column a document may be stored in.
		written := pgTypedAs(column, expr)
		changedCondition := crdbDocumentChanged(column, written)
		return changedCondition, nil
	case t.Type == core.FieldTypeMACAddr:
		changedCondition := "(" + column + " IS DISTINCT FROM " + expr + " AND " + crdbMACText(column) + " IS DISTINCT FROM " + crdbMACText(expr) + ")"
		return changedCondition, nil
	case t.Type == core.FieldTypeArray && t.Elem == core.FieldTypeMACAddr:
		changedCondition := "(" + column + " IS DISTINCT FROM " + expr + " AND " + pgArrayOf(column, crdbMACText("a")) + " IS DISTINCT FROM " + pgArrayOf(expr, crdbMACText("a")) + ")"
		return changedCondition, nil
	}
	changedCondition, err := pgChangedCondition(column, expr, t)
	return changedCondition, err
}

// crdbMACText is text, a MAC address in a spelling rowtype.ParseMACAddr reads
// (colons, hyphens or dots between its hex digits, in either case), as its
// canonical text: the twelve digits lower-cased, in pairs joined by colons.
func crdbMACText(text string) string {
	macText := "regexp_replace(lower(translate(" + text + `, ':-.', '')), '^(..)(..)(..)(..)(..)(..)$', '\1:\2:\3:\4:\5:\6')`
	return macText
}

// crdbDocumentChanged compares a document column with written, a document
// expression, each read as JSONB, by PostgreSQL's canonical jsonb text, as
// pgDocumentChanged does. CockroachDB's JSONB text is not that form: it
// keeps a number's exponent and a negative zero (1E+2, -0), which
// PostgreSQL's numeric writes 100 and 0. Two documents share the form where
// they are equal as JSONB, which compares numbers by value, and each number
// has the same scale, PostgreSQL's display scale, which scale() reads
// (crdbNumberScales); the scales are read only for equal documents. A text
// column that holds no JSON fails the cast, and so the statement.
func crdbDocumentChanged(column, written string) string {
	stored := "(" + column + ")::JSONB"
	written = "(" + written + ")::JSONB"
	documentChanged := "(CASE WHEN " + stored + " IS DISTINCT FROM " + written + " THEN true ELSE " +
		crdbNumberScales(stored) + " IS DISTINCT FROM " + crdbNumberScales(written) + " END)"
	return documentChanged
}

// crdbNumberScales is the scale of every number in doc, a JSONB document,
// as one JSONB object keyed by each number's path, NULL for a document
// that holds none. A path is its keys' JSON strings and its indexes in
// brackets, one way to spell each place.
func crdbNumberScales(doc string) string {
	numberScales := "(WITH RECURSIVE quarry_walk(path, v) AS (SELECT ''::STRING, " + doc +
		" UNION ALL SELECT quarry_walk.path || c.k, c.x FROM quarry_walk, LATERAL (" +
		"SELECT to_json(key)::STRING, value FROM jsonb_each(CASE WHEN jsonb_typeof(quarry_walk.v) = 'object' THEN quarry_walk.v END)" +
		" UNION ALL SELECT '[' || (n - 1)::STRING || ']', value FROM jsonb_array_elements(CASE WHEN jsonb_typeof(quarry_walk.v) = 'array' THEN quarry_walk.v END)" +
		" WITH ORDINALITY AS e(value, n)) AS c(k, x))" +
		" SELECT jsonb_object_agg(path, scale(v::DECIMAL)) FROM quarry_walk WHERE jsonb_typeof(v) = 'number')"
	return numberScales
}

// ChangedDocumentCondition compares the column and the JSONB document a
// merge or the member methods built as ChangedCondition compares a document
// column (crdbDocumentChanged).
func (cockroachDialect) ChangedDocumentCondition(column, doc string) (string, error) {
	changedDocumentCondition := crdbDocumentChanged(column, doc)
	return changedDocumentCondition, nil
}

// MonotonicStamp is postgresDialect.MonotonicStamp: CockroachDB reads the
// same SQL (pgMonotonicStamp).
func (cockroachDialect) MonotonicStamp(column, bound string, step time.Duration) (string, error) {
	stamp := pgMonotonicStamp(column, bound, step)
	return stamp, nil
}

// AssignedValue is postgresDialect.AssignedValue.
func (d cockroachDialect) AssignedValue(table, column string, value any, t core.TypeInfo) (any, error) {
	bound, err := pgAssignedValue(d.catalog, table, column, value, t)
	return bound, err
}

// AssignedDocument is postgresDialect.AssignedDocument: CockroachDB reads the
// same SQL, and assigns a JSONB document where no catalog declares the column.
func (d cockroachDialect) AssignedDocument(table, column, doc string, t core.TypeInfo) string {
	assigned := pgAssignedDocument(d.catalog, table, column, doc, t)
	return assigned
}

// MergePatch is postgresDialect.MergePatch: CockroachDB reads the same SQL.
func (d cockroachDialect) MergePatch(doc string, patch map[string]any, wholes jsonmerge.Wholes, bind func(any) string) (string, error) {
	mergePatch, err := pgMergePatch(d, doc, patch, wholes, bind)
	return mergePatch, err
}

// ArrayAppend is postgresDialect.ArrayAppend, but for two columns the catalog
// declares (WithCatalog). CockroachDB appends to a CITEXT[] one through no
// function or operator, so it is appended to as STRING[] and cast back. One
// whose elements declare a length is appended to as its type without it, so
// an element too long is refused where the array is assigned, not cut to the
// length (AssignedParam).
func (d cockroachDialect) ArrayAppend(table, column, array string, element any, t core.TypeInfo, bind func(any) string) (string, error) {
	declared, err := d.columnType(table, column)
	if err != nil {
		err = fmt.Errorf("column %s: %w", column, err)
		return "", err
	}
	citext := declared.Base == "citext[]"
	switch {
	case citext:
		array += "::STRING[]"
	case declared.Length > 0:
		array += "::" + castable(declared.Base)
	}
	if citext {
		// The element is appended as the STRING it is.
		declared = core.CatalogColumn{}
	}
	appended, err := pgArrayAppend(d, declared, array, element, t, bind)
	if err != nil {
		return "", err
	}
	if !citext {
		return appended, nil
	}
	typed := appended + "::CITEXT[]"
	return typed, nil
}

// MemberDocument is postgresDialect.MemberDocument: CockroachDB reads the
// same SQL.
func (cockroachDialect) MemberDocument(expr string) (string, error) {
	memberDocument, err := pgMemberDocument(expr)
	return memberDocument, err
}

// SetMember is postgresDialect.SetMember: CockroachDB reads the same SQL.
func (cockroachDialect) SetMember(doc string, member []string, value json.RawMessage, bind func(any) string) (string, error) {
	setMember, err := pgSetMember(doc, member, value, bind)
	return setMember, err
}

// RemoveMember is postgresDialect.RemoveMember: CockroachDB reads the same SQL.
func (cockroachDialect) RemoveMember(doc string, member []string, bind func(any) string) (string, error) {
	removeMember, err := pgRemoveMember(doc, member, bind)
	return removeMember, err
}

// HasMember is postgresDialect.HasMember: CockroachDB reads the same SQL.
func (cockroachDialect) HasMember(doc string, member []string, bind func(any) string) (string, error) {
	s, err := pgHasMember(doc, member, bind)
	return s, err
}

// IsObject is postgresDialect.IsObject: CockroachDB reads the same SQL.
func (cockroachDialect) IsObject(doc string, member []string, bind func(any) string) (string, error) {
	isObject, err := pgIsObject(doc, member, bind)
	return isObject, err
}

// DropEmptyMember is postgresDialect.DropEmptyMember: CockroachDB reads the
// same SQL.
func (cockroachDialect) DropEmptyMember(doc string, member []string, bind func(any) string) (string, error) {
	dropped, err := pgDropEmptyMember(doc, member, bind)
	return dropped, err
}

// RelationRows is postgresDialect.RelationRows: CockroachDB reads the same SQL.
func (d cockroachDialect) RelationRows(rel *core.RelationSchema, owners, values []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	relationRows, err := pgRelationRows(d, rel, owners, values, tenant, bind)
	return relationRows, err
}

// RelationPairRows is postgresDialect.RelationPairRows: CockroachDB reads
// the same SQL.
func (d cockroachDialect) RelationPairRows(rel *core.RelationSchema, pairs []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	pairRows, err := pgRelationPairRows(d, rel, pairs, tenant, bind)
	return pairRows, err
}

// RelationOwnerRows is postgresDialect.RelationOwnerRows: CockroachDB reads
// the same SQL.
func (d cockroachDialect) RelationOwnerRows(rel *core.RelationSchema, owners dialect.OwnerRows, targets []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	ownerRows, err := pgRelationOwnerRows(d, rel, owners, targets, tenant, bind)
	return ownerRows, err
}

// NoneOf is postgresDialect.NoneOf: CockroachDB reads the same SQL.
func (cockroachDialect) NoneOf(row, given []string, rows core.PairRows) string {
	none := pgNoneOf(row, given, rows)
	return none
}

// KeyOperand is postgresDialect.KeyOperand: CockroachDB reads the same SQL.
func (d cockroachDialect) KeyOperand(expr string, t core.TypeInfo) string {
	operand := pgKeyOperand(d, expr, t)
	return operand
}

// EquatedKey is c.Expr read as a STRING where the catalog declares c
// CITEXT and other, the column c is equated with, of another type:
// CockroachDB compares no CITEXT with a STRING (22023), and PostgreSQL
// resolves citext = text as text = text, byte for byte. Two CITEXT
// columns compare case-insensitively, as they are. A key of a type that
// holds no text, an enum's, or a side no column holds needs no catalog.
func (d cockroachDialect) EquatedKey(c, other core.KeyColumn, t core.TypeInfo) (string, error) {
	if !mayHoldText(t.Type) || t.Enum != nil || c.Table == "" || other.Table == "" {
		return c.Expr, nil
	}
	declared, err := d.columnType(c.Table, c.Column)
	if err != nil {
		err = fmt.Errorf("key column %s: %w", c.Column, err)
		return "", err
	}
	if declared.Base != "citext" {
		return c.Expr, nil
	}
	compared, err := d.columnType(other.Table, other.Column)
	if err != nil {
		err = fmt.Errorf("key column %s: %w", other.Column, err)
		return "", err
	}
	if compared.Base == "citext" {
		return c.Expr, nil
	}
	read := "(" + c.Expr + ")::STRING"
	return read, nil
}

// KeyIn is postgresDialect.KeyIn: CockroachDB reads the same SQL.
func (d cockroachDialect) KeyIn(table, alias string, columns []string, types []core.TypeInfo, keys []core.Key, member bool, bind func(any) string) (string, error) {
	keyIn, err := pgKeyIn(d, table, alias, columns, types, keys, member, bind)
	return keyIn, err
}

// keyIn is postgresDialect.keyIn: CockroachDB reads the same SQL.
func (d cockroachDialect) keyIn(table string, read func(column string) string, columns []string, types []core.TypeInfo, keys []core.Key, member bool, bind func(any) string) (string, error) {
	keyIn, err := pgKeyInRead(d, table, read, columns, types, keys, member, bind)
	return keyIn, err
}

// StoredKeyValue is a timestamp's canonical text as a TIMESTAMPTZ column
// holds it: CockroachDB rounds the nanoseconds it reads to the microsecond,
// half up (time.Round), where PostgreSQL rounds half to even. Any other
// value is held as it is.
func (d cockroachDialect) StoredKeyValue(t core.TypeInfo, v any) (any, error) {
	if t.Type != core.FieldTypeTimestamp {
		return v, nil
	}
	text, ok := v.(string)
	if !ok {
		err := fmt.Errorf("timestamp key %v is not canonical text", v)
		return nil, err
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	failed := err != nil || corevalue.FormatTimestamp(at) != text
	if failed {
		err = fmt.Errorf("timestamp %q is not canonical text", text)
		return nil, err
	}
	storedKeyValue := corevalue.FormatTimestamp(d.RoundTimestamp(at))
	return storedKeyValue, nil
}

// RoundTimestamp is at to the microsecond, half up, as StoredKeyValue has it.
func (cockroachDialect) RoundTimestamp(at time.Time) time.Time {
	held := at.Round(time.Microsecond)
	return held
}

// readsAsNull is postgresDialect.readsAsNull: CockroachDB reads the same SQL.
func (cockroachDialect) readsAsNull(t core.FieldType, v any) bool {
	readsAsNull := pgReadsAsNull(t, v)
	return readsAsNull
}

// pathNumberBound is postgresDialect.pathNumberBound: CockroachDB reads the
// same SQL.
func (d cockroachDialect) pathNumberBound(ph string) string {
	pathNumberBound := pgPathNumberBound(d, ph)
	return pathNumberBound
}

// param is postgresDialect.param: CockroachDB's column types read the same
// canonical text in every query mode.
func (cockroachDialect) param(t core.TypeInfo, v any) (any, error) {
	param, err := pgColumnParam(t, v)
	return param, err
}

// rangeBound is postgresDialect.rangeBound: CockroachDB compares a DECIMAL
// bound with an INT8 or a FLOAT8 column by value too.
func (cockroachDialect) rangeBound(bound float64, ph string) (any, string, error) {
	rangeBound, s, err := pgRangeBound(bound, ph)
	return rangeBound, s, err
}

// includeSQL reads a capped tuple array per owner.
func (d cockroachDialect) includeSQL(r *pairRead) (string, error) {
	includeSQL, err := cockroachPairs(d, r, false)
	return includeSQL, err
}

// expandSQL reads the related rows in a capped tuple array per owner.
func (d cockroachDialect) expandSQL(r *pairRead) (string, error) {
	expandSQL, err := cockroachPairs(d, r, true)
	return expandSQL, err
}

// pairSpelling is postgresDialect.pairSpelling: a junction column's own
// comparison merges spellings as PostgreSQL's does.
func (cockroachDialect) pairSpelling() pairSpelling {
	spelling := pgPairSpelling()
	return spelling
}
