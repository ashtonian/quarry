package filtersql

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/filterkit"
	"github.com/ashtonian/quarry/quarryerr"
)

// unknownSQL is how SQL writes its unknown (filter.OpUnknown).
const unknownSQL = "NULL"

// Dialect generates database-specific SQL: every piece of SQL whose form
// differs between databases is a method of the dialect. Dialect's own
// methods render filters, lists, facets and includes, and say what a row
// scan decodes (StoresAsText). Each dialect also renders the SQL a write
// needs, through methods only quarry's own packages consume, which is why
// patchsql.Render and the relation renderers take a Dialect. Those
// write methods are the internal write contract's (internal/sqlwrite),
// exported because Go needs exported names to satisfy an interface
// declared in another package: they are outside Dialect's contract and
// carry no compatibility promise. Nothing
// chooses SQL by which dialect it has, so a SQL provider is one type;
// Postgres, Cockroach and SQLite return the three there are, and KindOf
// tells one from another.
type Dialect interface {
	dialect.Dialect

	// Condition renders the predicate `field <op> value`. bind appends one
	// argument and returns its placeholder, so SQL text and arguments are
	// built together and cannot disagree in count or order. value is the
	// parser's normalized value (see filter.FilterParser.normalizeValue); a
	// shape the dialect cannot evaluate is a *quarryerr.Error (E2115 for
	// geo). Every predicate is NULL when the field is NULL, except the NULL
	// tests and an empty `$in` / `$nin`, so negation keeps SQL's
	// three-valued meaning.
	Condition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (string, error)

	// CTEMaterializeHint returns the dialect-specific hint string emitted
	// after a facet query's "WITH quarry__base AS" so the planner does not inline a CTE referenced
	// multiple times: " MATERIALIZED" on every dialect (PG ≥ 12, SQLite ≥ 3.35).
	//
	// Used by BuildFacetQuery when composing the single CTE + UNION ALL
	// facet plan; the filter scan must happen exactly once.
	CTEMaterializeHint() string

	// CodePointOrder returns expr under code-point (bytewise) collation, the
	// order string comparisons, keyset walks and filtermem.Evaluate share; a
	// column's linguistic collation would order "B" before "a".
	CodePointOrder(expr string) string

	// RowLock is the clause that locks the rows a SELECT reads until its
	// transaction ends — " FOR UPDATE" — or "" where the database locks
	// writers as a whole (SQLite).
	RowLock() string

	// EstimateRows renders the statement that reads the planner's estimate
	// of the rows query selects: one row of one column, the plan as a JSON
	// array whose first element's "Plan" node holds the estimate as "Plan
	// Rows" (PostgreSQL's EXPLAIN (FORMAT JSON)). False where the database
	// has no estimate in a form it promises to keep (SQLite, CockroachDB).
	EstimateRows(query string) (string, bool)

	// PathExpr renders a JSON path's typed value: the member when it has
	// type t's JSON kind (and shape), else NULL.
	PathExpr(p *filter.JSONPath, t core.FieldType) string

	// ReadColumn renders how a statement reads column, whose database type
	// the resource declared as t: an expression the column's string field
	// scans, or column itself when the database's own encoding scans.
	ReadColumn(column string, t core.SQLType) string

	// DecimalValue renders a decimal operand as the dialect's exact decimal
	// value: equal decimals are equal values, whether a column, a document
	// member (the value PathExpr reads a decimal member as) or a bound
	// canonical text holds them. FieldExpr reads a decimal through it. An
	// operand naming nothing to read, the zero DecimalOperand among them,
	// is ErrDecimalOperandInvalid.
	DecimalValue(o DecimalOperand) (string, error)

	// DecimalOrder renders a decimal operand as what compares and orders
	// decimals exactly: the exact value itself where the database's own
	// type orders it; where there is none, a key read from the operand that
	// orders as the value does and is equal exactly where the values are.
	// Filters and lookups compare decimals through it, equality and sets
	// included, as sorts and keyset seeks do, so one index on it serves
	// them all. An operand naming nothing to read, the zero DecimalOperand
	// among them, is ErrDecimalOperandInvalid.
	DecimalOrder(o DecimalOperand) (string, error)

	// TwoValuedCondition renders `field <op> value` a second way, one an
	// index serves better, True exactly where Condition's is True: it is
	// exact only where a predicate's Unknown and False select alike.
	// SQLBuilder uses it for a condition an even number of negations
	// (usually none) enclose within its statement or subquery: the
	// statement is then monotone in the condition (False < Unknown <
	// True), and a Kleene result that is True with the condition Unknown is
	// True whatever it is, so a row is selected exactly when it would be
	// with the condition False. ok is false when the dialect has no second
	// rendering of the predicate; it then binds nothing.
	TwoValuedCondition(field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (sql string, ok bool, err error)

	// MarshalValue converts a value to the form the dialect binds for a
	// column of type t: composite values (arrays, documents) as the
	// database's driver takes them, and on SQLite every value as a row
	// stores it (corevalue.StorageValue).
	MarshalValue(value any, t core.TypeInfo) (any, error)

	// WithCatalog is the dialect binding the parameters its database
	// cannot type itself as catalog, the database's own catalog of the
	// columns statements compare them with or write them to, declares
	// those columns typed: a SQL provider compiles each request for the
	// dialect its check's catalog types (quarry.Provider.Check), and a
	// statement compiled for the dialect without one binds as the database
	// types it. CockroachDB's dialect casts what CockroachDB types otherwise,
	// and it and PostgreSQL's write a document as the json or text its column
	// holds; a dialect that needs no column's type, SQLite's, is itself.
	WithCatalog(catalog core.Catalog) Dialect

	// Typed reports whether the dialect binds the parameters of a
	// statement over tables as its database takes them in every execution
	// mode: nil for a dialect whose database types every parameter itself,
	// and for CockroachDB's once its catalog (WithCatalog) holds each of
	// tables; otherwise an error wrapping core.ErrCatalogUnchecked that
	// names each table it lacks. The SQL providers compile no statement over
	// a resource's tables that it refuses. tables may name a table more
	// than once.
	Typed(tables iter.Seq[string]) error

	// catalogColumn is what the dialect's catalog (WithCatalog) declares of
	// column of table, which decides whether the column of a list type
	// that writes itself holds its elements (elementsHeld): none on SQLite,
	// whose catalog declares no type, and an error wrapping
	// core.ErrCatalogUnchecked where the dialect's catalog lacks table.
	catalogColumn(table, column string) (core.CatalogColumn, error)
	// boundKey binds the key a policy reads a document's member by
	// (filterbase.Path.BindsKey) and is what the dialect's member reads take
	// for it.
	boundKey(key string, bind func(any) string) string

	// elementRows is a FROM item and the condition under which a row of it,
	// aliased alias, is an element of the array f holds — a JSON array
	// document, an array path member or an array column — so that together
	// they yield none when f holds no array. The condition is empty where
	// the item yields elements alone, and comes first in the WHERE: the rest
	// reads an element. `$some` / `$none`, an array path's NULL tests and
	// `$contains`, and list facets read it.
	elementRows(f *filter.FieldSchema, alias string) (from, isElement string)
	// drivingJoin joins rows already bounded, on its left, to an indexed
	// table, so the statement reads no more of the table than those rows
	// name: the planner's own choice where it costs the join by statistics,
	// and the written order where it does not.
	drivingJoin() string
	// objectElement is row alias's element as the document its element
	// paths read, NULL for an element that is not an object.
	objectElement(alias string) string
	// scalarElement is row alias's element as a field of f's element type
	// (f.Element), NULL for an element of another kind.
	scalarElement(f *filter.FieldSchema, alias string) *filter.FieldSchema
	// containsElement answers `$some` of an element equal to a value, or to
	// one of a set, by containment, which an index on the document serves;
	// ok is false where the dialect reads the element table instead.
	containsElement(f *filter.FieldSchema, cond *filter.FilterNode, bind func(any) string) (sql string, ok bool, err error)
	// codePointColumn is expr, which reads the values of column, ordered by
	// code point: CodePointOrder(expr), or expr itself where the dialect's
	// catalog (WithCatalog) declares a column that holds that order already.
	// column is the zero ColumnRef for an expr that reads no stored column.
	codePointColumn(column filter.ColumnRef, expr string) string
	// codePointPair is expr, which reads the values of column, and operand,
	// an element pair of a row-value comparison, compared by code point
	// (codePointColumn). expr is a bare column, which declares at most an
	// implicit collation, so either side may carry the explicit one; the
	// dialect puts it where its planner still seeks an index on the column.
	// A key read through an expression is collated on the expression
	// instead (keyExpr).
	codePointPair(column filter.ColumnRef, expr, operand string) (string, string)
	// setRows binds a set's members as one parameter and reads them back
	// as rows of one column, v, of the type FieldExpr reads field as.
	setRows(field *filter.FieldSchema, members []any, bind func(any) string) (string, error)
	// memberSet tests field for membership in members (in) or absence
	// from them, the set bound as one parameter and compared as field's
	// equality compares: a decimal through DecimalOrder. `$in` / `$nin`
	// and a lookup's filter.WhereIn render through it.
	memberSet(field *filter.FieldSchema, members []any, in bool, bind func(any) string) (string, error)
	// KeyIn renders the key columns of table, each qualified by alias (none
	// when "") and typed by types, as a row IN keys — NOT IN when member is
	// false — the keys bound as one parameter whatever their number. Each
	// column and each key's value compare as a filter compares the
	// column's type: a decimal by value, a date by its calendar day. A key
	// constraint over several columns, an include's owners and a relation
	// patch's pairs render through it.
	KeyIn(table, alias string, columns []string, types []core.TypeInfo, keys []core.Key, member bool, bind func(any) string) (string, error)

	// KeyOperand renders what a key column, read as expr and typed t,
	// compares by: the operand a filter's equality on the type compares,
	// a decimal through DecimalOrder and a date by its calendar day. Two
	// key columns are equal where their operands are.
	KeyOperand(expr string, t core.TypeInfo) string
	// EquatedKey renders key column c, typed t, as a statement reads it
	// where it equates c with other, before KeyOperand: c.Expr, but on
	// CockroachDB, which compares no CITEXT with a STRING, a CITEXT
	// column equated with a column of another type is read as a STRING,
	// so the two compare as PostgreSQL resolves citext = text, byte for
	// byte. A key of a type that holds no text, or a side no column holds,
	// reads as it is; otherwise a CockroachDB dialect without the catalog
	// of either column's table refuses it with core.ErrCatalogUnchecked.
	EquatedKey(c, other core.KeyColumn, t core.TypeInfo) (string, error)

	// ComparedParam is param, the placeholder of one value compared with
	// column of table, as the database must be told it is typed to compare
	// it as the column does: param itself wherever the database types it.
	ComparedParam(table, column, param string) string
	// PlanHints write which condition of a statement finds its rows, where
	// the database cannot tell.
	PlanHints() PlanHints
	// widerNumber is the type a value of a field of type kind binds as to
	// compare with a column the catalog declares of type base, which may
	// not hold it: "" where the column's own type serves.
	widerNumber(kind core.FieldType, base string) string
	// numberParam is param, the placeholder of one number compared with f's
	// values, as the database must be told it is typed (widerNumber).
	numberParam(f *filter.FieldSchema, param string) string
	// StoredKeyValue is a key column of type t's canonical value
	// (corevalue.NormalizeScalar) as the database holds it, so two values the
	// database holds equal have one: a timestamp at the database's
	// precision, microseconds on PostgreSQL and CockroachDB and nanoseconds
	// on SQLite.
	StoredKeyValue(t core.TypeInfo, v any) (any, error)
	// readsAsNull reports a page boundary value v of a key of type t that
	// the database reads as NULL, so the boundary seeks as a NULL one: a
	// float's NaN where a float column stores NaN as NULL, a decimal's NaN
	// or infinity (corevalue.NonFinite) where a decimal column holds none.
	readsAsNull(t core.FieldType, v any) bool
	// param is v, a value of a column of type t in its canonical form, as
	// the dialect binds it in a parameter the column types: a seek's
	// bound, a relation table's tenant.
	param(t core.TypeInfo, v any) (any, error)
	// rangeBound is a range facet's bound, a finite number the schema
	// declares, as the argument placeholder ph binds and the operand a
	// number field's value compares with, by value: a fractional bound
	// meets an integer column as itself.
	rangeBound(bound float64, ph string) (arg any, operand string, err error)
	// pathNumberBound renders a seek's bound for an int or float path key,
	// bound at ph as the member's canonical decimal text
	// (filter.KeyValueOrder.Value), as the
	// dialect compares the member the key orders by.
	pathNumberBound(ph string) string
	// nanLast renders what orders expr, a float or decimal column's value of
	// type t or a bound of one, with NaN after +Infinity, as PostgreSQL and
	// filtermem.Evaluate order it: expr itself where the database orders NaN
	// so, or holds none.
	nanLast(expr string, t core.FieldType) string
	// nanOrdered is comparison, expr compared with a finite bound and
	// holding the values above it (>, >=) when above is set or below it
	// (<, <=) otherwise, with a NaN of field's float or decimal column
	// greater than every bound, as nanLast orders it.
	nanOrdered(field *filter.FieldSchema, expr string, above bool, comparison string) string
	// sortClasses splits key k's values, as keySQL reads them, into the classes
	// the dialect's indexes order apart from the order the keyset walks:
	// each class's rows an index orders as the walk does, the classes in
	// the walk's ascending order (sortSplit). nil where an index orders
	// all of k's values as the walk does, and on a dialect whose lists
	// read no segments.
	sortClasses(k filter.CursorKey) []keyClass
	// spansRanges reports whether the planner reads an OR of ranges of an
	// index's keys (seekRanges), ordered as the index and limited, as the
	// index's spans. Where it does not, it walks the index, or reads every row
	// of the ranges and sorts them, and a page past a cursor names each range
	// as a segment of its own (pageSegments).
	spansRanges() bool
	// segmentsHoldRows reports whether the scan that finds a segment's rows
	// (pageSegment) reads them whole, so that a statement selects from the
	// segments (ListResult.From). Where a scan finds keys, each row is another
	// read, and a page that merges the segments' keys first reads a page of
	// rows, not one a segment.
	segmentsHoldRows() bool

	// groupedValue renders what a statement groups f's rows by in place of
	// the key's text (termsKeyExpr): an expression two rows hold equal exactly
	// where their keys are, ordered as f's type is, NULL where f's value has
	// no key. ok is false where the database compares f's values otherwise, or
	// holds them as the text itself.
	groupedValue(f *filter.FieldSchema) (expr string, ok bool)
	// exactNumber renders f, an int, float or decimal field, as the exact
	// number its sums and buckets read: NULL where f holds no finite number.
	exactNumber(f *filter.FieldSchema) string
	// aggregateNumbers renders fn, sum, min or max, of expr, exactNumber's
	// values, over a group, exactly.
	aggregateNumbers(fn filter.AggregateFunc, expr string) string
	// numberBucket renders the greatest multiple of width, a decimal bound
	// at that placeholder, not above value, exactNumber's.
	numberBucket(value, width string) string
	// averageOrder renders what orders groups by sum over count: their
	// float64 quotient, which every provider computes alike.
	averageOrder(sum, count string) string
	// timeBucket renders the UTC bucket of unit holding f's date or
	// timestamp, which a statement groups by, and timeBucketKey the key of
	// one, as termsKeyExpr keys a value of f.
	timeBucket(f *filter.FieldSchema, unit filter.TimeUnit) string
	timeBucketKey(f *filter.FieldSchema, bucket string) string
	// checkTermsFacet refuses a terms facet on f whose keys the dialect
	// cannot render as filtermem.FacetKeys gives them, wrapping
	// ErrUnsupportedDialect; nil for any facet it keys.
	checkTermsFacet(f *filter.FieldSchema) error
	// checkKeyType refuses a key column of type t whose values the dialect
	// cannot order in the keyset's order (filter.KeyValueOrder), wrapping
	// ErrUnsupportedDialect; nil for any key it orders.
	checkKeyType(t core.FieldType) error
	// networkOrder renders expr, an inet or cidr value of type t (a key
	// column or a bound of one), as what orders it as corevalue.NetworkKey
	// does: the family, the network address, the prefix length, then the
	// address.
	networkOrder(expr string, t core.FieldType) string
	// intervalOrder renders o, an interval operand, as what compares
	// intervals as PostgreSQL does, by value (corevalue.IntervalKey): a month as
	// 30 days and a day as 24 hours, so P1M, P30D and PT720H are equal, and
	// in PostgreSQL's interval order. FieldExpr reads an interval through
	// it, and filters compare its bound values through it, so an index on
	// the column's rendering serves equality and sets.
	intervalOrder(o intervalOperand) string
	// decimalValue is DecimalValue of an operand this package built, which
	// is never invalid.
	decimalValue(o DecimalOperand) string
	// decimalOrder is DecimalOrder of an operand this package built.
	decimalOrder(o DecimalOperand) string
	// enumOrder renders expr, a label of database enum e (a column of it,
	// or a bound of one), as what orders it by its position among e's
	// labels.
	enumOrder(expr string, e *core.Enum) string
	// numberKey renders an int, float or decimal field's value as its
	// terms facet key: the canonical decimal text (core.DecimalText)
	// filtermem.FacetKeys gives the same value.
	numberKey(f *filter.FieldSchema) string
	// timestampKey renders a timestamp column's value as its terms facet
	// key: the canonical text (corevalue.FormatTimestamp)
	// filtermem.FacetKeys gives the same instant.
	timestampKey(expr string) string
	// textKey renders any other value's facet key as TEXT, so the UNION
	// ALL branches of a facet query share one key column type.
	textKey(expr string) string
	// keyText renders the text corevalue.KeyText gives a key of several
	// columns, the columns' values being exprs: includes and facets name a
	// row of such a key by it.
	keyText(exprs []string) string

	// includeSQL renders an include's statement (BuildIncludeQuery): r's
	// first pairs of each owner, each row an owner's text and a related
	// key's, an owner's rows together and in key order.
	// pairOrder preserves the equality a junction column applies before a cap.
	pairOrder(column core.KeyColumn, order string, t core.TypeInfo) (string, error)
	includeSQL(r *pairRead) (string, error)
	// expandSQL renders an expansion's statement (BuildExpandQuery): r's
	// first pairs of each owner, each with r's columns of the related row
	// its key names, read once per pair, and whether the owner has more.
	expandSQL(r *pairRead) (string, error)
	// pairSpelling is how includeSQL and expandSQL read a junction that
	// spells a target row's key otherwise than the row does.
	pairSpelling() pairSpelling

	// search renders a free-text search of schema's fields for query, its
	// parameters numbered after startIdx.
	search(schema *filter.SearchSchema, query string, startIdx int) (*searchCondition, error)
	// languageSearch reports whether search renders filter.SearchModeLanguage.
	languageSearch() bool

	// StoresAsText reports whether the database stores a value of type t,
	// in a column declared no JSON type, as text a row scan decodes rather
	// than the driver's own value. A scan decodes two such texts: a
	// timestamp's canonical text (corevalue.FormatTimestamp) and a document's or
	// an array's JSON, as SQLite stores them and MarshalValue writes them.
	// quarryplan.RowScanner refuses a dialect reporting true for any other type
	// a field the driver cannot scan itself holds.
	StoresAsText(t core.FieldType) bool
}

// DecimalOperand is what a decimal value is read from: a column, a document
// member or a bound parameter. A dialect renders it as the exact decimal
// value (Dialect.DecimalValue) or as what compares and orders it
// (Dialect.DecimalOrder), each from the operand itself, so the key of a
// value never re-reads the value's own SQL. Build one with DecimalColumn,
// DecimalMember or DecimalParam of an expression, a path or a placeholder;
// one naming nothing to read, the zero DecimalOperand among them, is
// ErrDecimalOperandInvalid.
type DecimalOperand struct {
	source decimalSource
	sql    string
	path   *filter.JSONPath
}

type decimalSource uint8

const (
	decimalFromColumn decimalSource = iota + 1
	decimalFromMember
	decimalFromParam
)

// DecimalColumn is a decimal column, or a column mapper's expression, as
// expr reads it: the database's own encoding of the value.
func DecimalColumn(expr string) DecimalOperand {
	decimalColumn := DecimalOperand{source: decimalFromColumn, sql: expr}
	return decimalColumn
}

// DecimalMember is a decimal member of a document: a JSON number, or a
// string holding a decimal.
func DecimalMember(p *filter.JSONPath) DecimalOperand {
	decimalMember := DecimalOperand{source: decimalFromMember, path: p}
	return decimalMember
}

// DecimalParam is a bound decimal's placeholder: its canonical text
// (core.DecimalText).
func DecimalParam(placeholder string) DecimalOperand {
	decimalParam := DecimalOperand{source: decimalFromParam, sql: placeholder}
	return decimalParam
}

// ErrUnsupportedDialect is a declaration the dialect has no rendering for:
// what a builder wraps for a key, a facet or a search the dialect cannot
// render as the others do, and what application SQL, such as a computed
// column's expression, returns for a dialect it does not serve.
var ErrUnsupportedDialect = errors.New("unsupported SQL dialect")

// ErrDecimalOperandInvalid is a DecimalOperand that names nothing to read:
// the zero value, a DecimalMember of no path, or a DecimalColumn or
// DecimalParam of no SQL.
var ErrDecimalOperandInvalid = errors.New("filter: a decimal operand is DecimalColumn, DecimalMember or DecimalParam of an expression, a path or a placeholder")

// check is ErrDecimalOperandInvalid for an operand that names nothing to
// read.
func (o DecimalOperand) check() error {
	var named bool
	switch o.source {
	case decimalFromColumn, decimalFromParam:
		named = o.sql != ""
	case decimalFromMember:
		named = o.path != nil
	}
	if named {
		return nil
	}
	return ErrDecimalOperandInvalid
}

// decimalSQL is render of o, refusing an operand that names nothing to
// read: the exported decimal methods of every dialect.
func decimalSQL(o DecimalOperand, render func(DecimalOperand) string) (string, error) {
	err := o.check()
	if err != nil {
		return "", err
	}
	sql := render(o)
	return sql, nil
}

// fieldDecimal is the operand a decimal field's value is read from.
func fieldDecimal(d Dialect, f *filter.FieldSchema) DecimalOperand {
	if f.Path != nil {
		decimal := DecimalMember(f.Path)
		return decimal
	}
	decimal := DecimalColumn(fieldSQL(f, d))
	return decimal
}

// decimalComparison renders a decimal field's equality or ordering: the
// field and its canonical text, bound as a parameter, both read through
// Dialect.DecimalOrder. ok is false for any other operator.
func decimalComparison(d Dialect, field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (sql string, ok bool, err error) {
	switch op {
	case filter.OpEq, filter.OpNe, filter.OpGt, filter.OpGte, filter.OpLt, filter.OpLte:
	default:
		return "", false, nil
	}
	if value != nil {
		value, err = core.DecimalText(value)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.ExternalName, err)
			return "", true, err
		}
	}
	param := func(v any) string {
		param := d.decimalOrder(DecimalParam(bind(v)))
		return param
	}
	sql, ok, err = comparison(d.decimalOrder(fieldDecimal(d, field)), op, value, param)
	return sql, ok, err
}

// intervalOperand is what an interval is compared from: a column, an array
// column's element or an element path's member, as the database holds the
// value (intervalColumn), or an expression holding an interval's canonical
// ISO 8601 text, a bound parameter or a set's member (intervalParam). A
// dialect renders either as what compares intervals by value
// (Dialect.intervalOrder).
type intervalOperand struct {
	sql  string
	text bool
}

// intervalColumn is the interval value expr reads as the database holds it.
func intervalColumn(expr string) intervalOperand {
	o := intervalOperand{sql: expr}
	return o
}

// intervalParam is expr, which holds an interval's canonical ISO 8601 text
// (rowtype.Interval.String).
func intervalParam(expr string) intervalOperand {
	o := intervalOperand{sql: expr, text: true}
	return o
}

// intervalComparison renders an interval field's equality: the field, which
// FieldExpr reads through Dialect.intervalOrder, and the value's canonical
// text, bound as a parameter and read through it too. ok is false for any
// other operator.
func intervalComparison(d Dialect, field *filter.FieldSchema, op filter.FilterOperator, value any, bind func(any) string) (sql string, ok bool, err error) {
	switch op {
	case filter.OpEq, filter.OpNe:
	default:
		return "", false, nil
	}
	param := func(v any) string {
		order := d.intervalOrder(intervalParam(bind(v)))
		return order
	}
	expr := FieldExpr(d, field)
	sql, ok, err = comparison(expr, op, value, param)
	return sql, ok, err
}

// comparison renders the operators every dialect spells alike: equality,
// ordering and the NULL tests. ok is false for the rest.
func comparison(expr string, op filter.FilterOperator, value any, bind func(any) string) (sql string, ok bool, err error) {
	switch op {
	case filter.OpEq:
		sql = expr + " = " + bind(value)
		return sql, true, nil
	case filter.OpNe:
		sql = expr + " <> " + bind(value)
		return sql, true, nil
	case filter.OpGt:
		sql = expr + " > " + bind(value)
		return sql, true, nil
	case filter.OpGte:
		sql = expr + " >= " + bind(value)
		return sql, true, nil
	case filter.OpLt:
		sql = expr + " < " + bind(value)
		return sql, true, nil
	case filter.OpLte:
		sql = expr + " <= " + bind(value)
		return sql, true, nil
	case filter.OpNull:
		sql = expr + " IS NULL"
		return sql, true, nil
	case filter.OpNotNull:
		sql = expr + " IS NOT NULL"
		return sql, true, nil
	}
	return "", false, nil
}

// membership renders `$in` / `$nin` through render, which receives the
// set's members, each as a parameter binds it (corevalue.StoredValue), none
// NULL and at least one, bound as one parameter so a statement's parameter
// count is independent of the set's size. An empty set matches nothing
// (`$in`) or everything (`$nin`), NULL or not. A NULL member — nil, a nil
// pointer or a NULL Valuer — makes a miss Unknown, as it does in
// `x IN (…, NULL)`, on every dialect: no typed array need hold it.
func membership(op filter.FilterOperator, value any, render func(members []any, in bool) (string, error)) (string, error) {
	arr, err := filterkit.MemberList(op, value)
	if err != nil {
		return "", err
	}
	if len(arr) == 0 {
		if op == filter.OpIn {
			return "1=0", nil
		}
		return "1=1", nil
	}
	members := make([]any, 0, len(arr))
	for i, m := range arr {
		stored, null, err := corevalue.StoredValue(m)
		if err != nil {
			err = fmt.Errorf("$%s member %d: %w", op, i, err)
			return "", err
		}
		if !null {
			members = append(members, stored)
		}
	}
	if len(members) == 0 {
		return unknownSQL, nil // x IN (NULL) and x NOT IN (NULL) are Unknown for every x
	}
	sql, err := render(members, op == filter.OpIn)
	if err != nil || len(members) == len(arr) {
		return sql, err
	}
	if op == filter.OpIn {
		s := "(" + sql + " OR NULL)"
		return s, nil
	}
	s := "(" + sql + " AND NULL)"
	return s, nil
}

// isOrdering reports the range operators; on strings they compare by code
// point on every backend.
func isOrdering(op filter.FilterOperator) bool {
	ok := op == filter.OpGt || op == filter.OpGte || op == filter.OpLt || op == filter.OpLte
	return ok
}

// SQLBuilderOption configures a SQLBuilder.
type SQLBuilderOption func(*sqlBuilderConfig)

type sqlBuilderConfig struct {
	startParam int
	alias      string
	scope      relationScope
	related    relatedPolicies
}

// RelationScope is how a statement reaches related rows: which tenant's
// rows a tenant-scoped relation holds, and which rows of a policy-scoped
// relation's target the server's policy admits. Every builder takes one
// (WithRelationScope, ListRelationScope, WithFacetRelationScope,
// WithIncludeRelationScope), so a list's page, count, facets and includes
// are scoped alike. The zero value scopes no
// tenant, and a relation declaring a tenant column fails closed.
type RelationScope struct {
	// Tenant binds every tenant-scoped relation, at every depth, to one
	// tenant, in its tenant column's type. Nil or an empty string binds
	// none, as filter.BuildBaseConstraints reads them.
	Tenant any
	// RowTenant holds every tenant-scoped relation to the tenant of the
	// row it hangs from, read from this column of the owner's table: for
	// rows of more than one tenant, such as a governed list's
	// (filter.ComposeConstraints). It excludes Tenant and Unscoped.
	RowTenant string
	// Unscoped deliberately reaches tenant-scoped relations without a
	// tenant predicate, for platform tooling that works across tenants.
	// Never set it on a request path.
	Unscoped bool
	// Related is the server's policy for each policy-scoped relation's
	// target table (core.RelationSchema.Policy), by table. A relation
	// predicate on one without its table's policy is
	// ErrRelatedPolicyRequired.
	Related map[string]*filter.PolicyConstraints
	// Now is the instant Related's relative-time tokens (`now-30d`)
	// resolve against: the request's, so its page, count, facets and
	// includes admit the same related rows. Zero is one reading per
	// statement: the list's own instant (ListNow), the wall clock
	// elsewhere.
	Now time.Time
}

// KeyText is the text an include, a facet or an expansion read under s names
// the row of rel's target with key, a value per target column, by: the key
// without its tenant column where s binds one tenant
// (core.RelationSchema.TargetKeyTenant), and the whole key where the rows
// read may be of several tenants, two of which may share the rest.
func (s RelationScope) KeyText(rel *core.RelationSchema, key core.Key) (string, error) {
	if len(key) != len(rel.TargetColumns) {
		err := fmt.Errorf("filter: relation %s: key of %d values for %d target columns", rel.JoinTable, len(key), len(rel.TargetColumns))
		return "", err
	}
	tenancy := s.tenancy()
	if tenancy.showsWholeKey(rel) {
		text, err := corevalue.KeyTextOf(rel.TargetTypes, key)
		return text, err
	}
	shown := rel.NamedKey()
	named := make(core.Key, len(shown))
	types := make([]core.TypeInfo, len(shown))
	for i, at := range shown {
		named[i], types[i] = key[at], rel.TargetTypes[at]
	}
	text, err := corevalue.KeyTextOf(types, named)
	return text, err
}

// tenancy is s's hold on tenant-scoped relations.
func (s RelationScope) tenancy() relationScope {
	tenancy := relationScope{tenant: s.Tenant, unscoped: s.Unscoped, row: rowTenant{column: s.RowTenant}}
	return tenancy
}

// policies is s's policy for policy-scoped relations.
func (s RelationScope) policies() relatedPolicies {
	policies := relatedPolicies{byTable: s.Related, now: s.Now}
	return policies
}

// relationScope is how a builder scopes tenant-scoped junctions: bound to a
// tenant, held to the tenant of the row they hang from, or explicitly
// unscoped. The zero value is none of them, and any relation declaring a
// TenantColumn fails closed.
type relationScope struct {
	tenant   any
	unscoped bool
	row      rowTenant
}

// rowTenant is the owner's tenant column a list whose rows span tenants
// holds every tenant-scoped relation to (RelationScope.RowTenant): each related row
// is in the tenant of the row it hangs from, at every depth.
type rowTenant struct {
	column string
	// typ is column's type, "" when the schema does not declare it.
	typ core.FieldType
	// expr names column where the statement can see the owner's row: the
	// owner's table in a filter, the facet base's projection, the include
	// query's join.
	expr string
}

// over is sc for a statement over schema's table: a row tenant names the
// table's column, typed as schema declares it.
func (sc relationScope) over(d Dialect, schema *filter.ResourceSchema) relationScope {
	if schema == nil {
		return sc
	}
	scope := sc.overAlias(d, schema, schema.Name)
	return scope
}

// overAlias is over for a statement that reads schema's table by alias.
func (sc relationScope) overAlias(d Dialect, schema *filter.ResourceSchema, alias string) relationScope {
	if sc.row.column != "" {
		sc.row.typ = tenantColumnType(schema, sc.row.column)
		sc.row.expr = qualified(d, alias, sc.row.column)
	}
	return sc
}

// tenantColumnType is the declared type of schema's column, "" when schema
// declares none: a pair table's tenant column, or a hand-built schema.
func tenantColumnType(schema *filter.ResourceSchema, column string) core.FieldType {
	if schema == nil {
		return ""
	}
	systemField, ok := schema.SystemFields[column]
	if ok {
		return systemField.DataType
	}
	field, ok := schema.FieldByColumn(column)
	if ok {
		return field.DataType
	}
	return ""
}

// check refuses a scope that holds relations two ways, or a row tenant
// column that is no identifier.
func (sc relationScope) check() error {
	if sc.row.column == "" {
		return nil
	}
	if sc.bindsTenant() || sc.unscoped {
		err := errors.New("filter: relations follow the row's tenant, a bound tenant or none; more than one was set")
		return err
	}
	if !core.IsIdentifier(sc.row.column) {
		err := fmt.Errorf("filter: row tenant column %q is not an identifier", sc.row.column)
		return err
	}
	return nil
}

// ErrRelationTenantRequired is a tenant-scoped pair table joined under a
// scope that names no tenant and does not opt out: the server built the
// list without the tenant it must hold relations to.
var ErrRelationTenantRequired = errors.New("filter: a tenant-scoped pair table is joined without a tenant; bind one or opt out with an unscoped relation scope")

// clause returns " AND <alias>.<column>" compared with the tenant for
// table's tenant column of type typ ("" when undeclared): the bound tenant
// (through bind), or the owner row's tenant column. It is "" for a table
// without one or an unscoped scope, and an error when no scope was chosen.
func (sc relationScope) clause(d Dialect, hints PlanHints, table, column, alias string, typ core.FieldType, bind func(any) string) (string, error) {
	err := sc.tenantMissing(table, column)
	if err != nil {
		return "", err
	}
	switch {
	case column == "" || sc.unscoped:
		return "", nil
	case sc.row.column != "":
		clause := sc.row.match(hints, qualified(d, alias, column), typ)
		return clause, nil
	}
	t := core.TypeInfo{Type: typ}
	if typ == "" {
		t = core.TypeOf(reflect.TypeOf(sc.tenant))
	}
	tenant, err := d.param(t, sc.tenant)
	if err != nil {
		err = fmt.Errorf("relation table %s tenant: %w", table, err)
		return "", err
	}
	param := d.ComparedParam(table, column, bind(tenant))
	clause := " AND " + hints.Scoping(qualified(d, alias, column)+" = "+param)
	return clause, nil
}

// bindsTenant reports whether sc binds a tenant: its tenant names one
// (filterbase.NamesTenant).
func (sc relationScope) bindsTenant() bool {
	binds := filterbase.NamesTenant(sc.tenant)
	return binds
}

// shownKey are the positions in rel's target columns of the columns a
// statement held to sc names a related row by: the key requests name it by
// (core.RelationSchema.NamedKey) where sc binds one tenant, and the whole
// key where the rows read may be of several, whose named keys may repeat.
func shownKey(rel *core.RelationSchema, sc relationScope) []int {
	if !sc.showsWholeKey(rel) {
		named := rel.NamedKey()
		return named
	}
	whole := make([]int, len(rel.TargetColumns))
	for i := range whole {
		whole[i] = i
	}
	return whole
}

// showsWholeKey reports whether shownKey is every target column of rel.
func (sc relationScope) showsWholeKey(rel *core.RelationSchema) bool {
	whole := rel.TargetKeyTenant == "" || sc.unscoped || !sc.bindsTenant()
	return whole
}

// at are the values at positions.
func at(values []string, positions []int) []string {
	out := make([]string, len(positions))
	for i, p := range positions {
		out[i] = values[p]
	}
	return out
}

// tenantMissing is ErrRelationTenantRequired for a relation table whose
// tenant column sc holds to no tenant: sc binds none, follows no row's and
// does not opt out. Every statement reading a relation table refuses it
// alike.
func (sc relationScope) tenantMissing(table, column string) error {
	if column == "" || sc.unscoped || sc.row.column != "" || sc.bindsTenant() {
		return nil
	}
	err := fmt.Errorf("relation table %s (tenant column %s): %w", table, column, ErrRelationTenantRequired)
	return err
}

// match is " AND <col> = <the row's tenant>". A UUID column and a string
// column compare by the UUID's canonical text, which the string column
// holds (a tenant key binds a UUID's canonical text to both): PostgreSQL
// has no operator between the two types. The string side is left bare so
// its index serves the comparison.
func (rt rowTenant) match(hints PlanHints, col string, typ core.FieldType) string {
	row := rt.expr
	switch {
	case typ == core.FieldTypeUUID && rt.typ == core.FieldTypeString:
		col = "CAST(" + col + " AS TEXT)"
	case typ == core.FieldTypeString && rt.typ == core.FieldTypeUUID:
		row = "CAST(" + row + " AS TEXT)"
	}
	s := " AND " + hints.Scoping(col+" = "+row)
	return s
}

// WithStartParam sets the starting parameter index offset. The first generated
// placeholder will be startParam+1. For example, WithStartParam(3) produces
// $4, $5, ... (Postgres) or ?4, ?5, ... (SQLite). Default is 0 (first param $1).
// A negative offset is an error from Build.
func WithStartParam(n int) SQLBuilderOption {
	sqlBuilderOption := func(c *sqlBuilderConfig) { c.startParam = n }
	return sqlBuilderOption
}

// WithTableAlias has the predicate name the schema's table by alias, quoted,
// for a statement that reads the table under one: FROM "items" AS x takes
// WithTableAlias("x"). A relation's subquery correlates to that alias too, and
// names its own tables apart from it. Raw SQL and a computed column name the
// table's columns themselves, so a filter that holds either is an error from
// Build under an alias. "" and the table's own name are no alias.
func WithTableAlias(alias string) SQLBuilderOption {
	sqlBuilderOption := func(c *sqlBuilderConfig) { c.alias = alias }
	return sqlBuilderOption
}

// WithRelationScope scopes the relations the filter reaches
// (RelationScope).
func WithRelationScope(s RelationScope) SQLBuilderOption {
	sqlBuilderOption := func(c *sqlBuilderConfig) { c.scope, c.related = s.tenancy(), s.policies() }
	return sqlBuilderOption
}

// checkStartParam refuses a negative placeholder offset: the first
// placeholder, n+1, would be one no dialect numbers.
func checkStartParam(n int) error {
	if n < 0 {
		err := fmt.Errorf("filter: start parameter %d is negative: the first placeholder is the offset plus one", n)
		return err
	}
	return nil
}

// SQLBuilder generates parameterized SQL from a filter AST using a dialect.
type SQLBuilder struct {
	schema *filter.ResourceSchema
	// table is the table schema's rows are read from, as the catalog
	// knows it, where the statement reads it through an alias, schema's
	// Name: a relation's target under its predicate (rowsTable).
	table      string
	dialect    Dialect
	startParam int
	// alias is the name the statement reads schema's table by, "" for the
	// table's own (WithTableAlias).
	alias   string
	scope   relationScope
	related relatedPolicies
	// depth and visible are a relation predicate's nesting and the table
	// names its enclosing queries already use (buildRelated).
	depth   int
	visible []string
	// exprs are the computed columns of the schema the builder compiles,
	// resolved for its dialect.
	exprs columnExprs
}

type buildState struct {
	paramIndex int
	args       []any
	// bind, when set, binds values instead: a predicate rendered into a
	// statement another package numbers (VisibleRelated).
	bind func(any) string
	// negated is whether an odd number of $not enclose the node being built
	// within its statement or subquery, where a condition's Unknown and
	// False may select differently (Dialect.TwoValuedCondition).
	negated bool
}

// selecting builds a predicate a WHERE clause selects with: Unknown and
// False agree there, whatever negation encloses the subquery it filters.
func (s *buildState) selecting(build func() (string, error)) (string, error) {
	enclosing := s.negated
	s.negated = false
	defer func() { s.negated = enclosing }()
	selecting, err := build()
	return selecting, err
}

func (s *buildState) nextParam() int {
	s.paramIndex++
	return s.paramIndex
}

// binder returns the bind callback Dialect.Condition uses: append the value,
// return its placeholder.
func (s *buildState) binder(d Dialect) func(any) string {
	if s.bind != nil {
		return s.bind
	}
	binder := func(v any) string {
		s.args = append(s.args, v)
		binder := d.Placeholder(s.nextParam())
		return binder
	}
	return binder
}

// NewSQLBuilder creates a new SQLBuilder for the given schema and dialect.
func NewSQLBuilder(schema *filter.ResourceSchema, dialect Dialect, opts ...SQLBuilderOption) *SQLBuilder {
	cfg := &sqlBuilderConfig{}
	for _, o := range opts {
		o(cfg)
	}
	sqlBuilder := &SQLBuilder{
		schema:     schema,
		dialect:    dialect,
		startParam: cfg.startParam,
		alias:      cfg.alias,
		scope:      cfg.scope.over(dialect, schema),
		related:    cfg.related,
	}
	return sqlBuilder
}

// rowsTable is the table b's schema reads its rows from, as the catalog
// knows it: the aliased table's (SQLBuilder.table), or the schema's Name.
func (b *SQLBuilder) rowsTable() string {
	if b.table != "" {
		return b.table
	}
	return b.schema.Name
}

// targetTable is the table rel's target rows are read from: its target
// table, or a has-many's join table, which holds them.
func targetTable(rel *core.RelationSchema) string {
	if rel.TargetTable != "" {
		return rel.TargetTable
	}
	return rel.JoinTable
}

// Build walks the AST and generates a parameterized SQL WHERE clause. A
// *quarryerr.Error means the request is at fault; anything the server
// supplied that cannot be built — scope, policy, a relation's declaration,
// a programmatic AST, the dialect — is a plain error wrapping its cause,
// such as ErrRelatedPolicyRequired or filter.ErrPolicyInvalid.
func (b *SQLBuilder) Build(ast *filter.FilterAST) (*filter.SQLResult, error) {
	sqlResult, err := b.build(ast, b.schema.ComputedSQL())
	return sqlResult, err
}

// build is Build with the schema's computed columns read (ComputedSQL).
func (b *SQLBuilder) build(ast *filter.FilterAST, exprs columnExprs) (*filter.SQLResult, error) {
	err := checkStartParam(b.startParam)
	if err != nil {
		return nil, err
	}
	err = b.scope.check()
	if err != nil {
		return nil, err
	}
	if ast == nil || ast.Root == nil {
		sqlResult := &filter.SQLResult{Where: "1=1"}
		return sqlResult, nil
	}
	root := *b
	root.exprs = exprs
	root.related = b.related.at(time.Now().UTC())

	filtered := ast.Root
	if b.alias != "" && b.alias != b.schema.Name {
		filtered, err = rebaseNode(ast.Root, b.schema.Name, b.alias, exprs)
		if err != nil {
			err = fmt.Errorf("the table under the alias %s: %w", b.alias, err)
			return nil, err
		}
		root.scope = b.scope.overAlias(b.dialect, b.schema, b.alias)
		root.schema, root.table = &filter.ResourceSchema{Name: b.alias}, b.schema.Name
	}

	s := &buildState{paramIndex: b.startParam, args: make([]any, 0, 8)}

	where, err := root.buildWhere(s, filtered, b.schema)
	if err != nil {
		pe, ok := errors.AsType[*quarryerr.Error](err)
		if ok {
			return nil, pe
		}
		err = fmt.Errorf("filter: building SQL: %w", err)
		return nil, err
	}

	sqlResult := &filter.SQLResult{
		Where:      where,
		Args:       s.args,
		ParamCount: s.paramIndex - b.startParam,
	}
	return sqlResult, nil
}

func (b *SQLBuilder) buildNode(s *buildState, node *filter.FilterNode) (string, error) {
	if node == nil { // backstop: the parser rejects nil-producing inputs, but programmatic ASTs may not
		return "", filterkit.ErrNilNode
	}
	switch node.Op {
	case filter.OpAnd:
		logical, err := b.buildLogical(s, node, " AND ")
		return logical, err
	case filter.OpOr:
		logical, err := b.buildLogical(s, node, " OR ")
		return logical, err
	case filter.OpNot:
		text, err := b.buildNot(s, node)
		return text, err
	case filter.OpIsNotTrue:
		text, err := b.buildIsNotTrue(s, node)
		return text, err
	case filter.OpRawSQL:
		rawSQL, err := b.buildRawSQL(s, node)
		return rawSQL, err
	case filter.OpUnknown:
		return unknownSQL, nil
	case filter.OpMember, filter.OpKeyMember:
		member, err := b.buildMember(s, node)
		return member, err
	case filter.OpKeyIn:
		keySet, err := b.buildKeySet(s, node)
		return keySet, err
	default:
		condition, err := b.buildCondition(s, node)
		return condition, err
	}
}

func (b *SQLBuilder) buildLogical(s *buildState, node *filter.FilterNode, joiner string) (string, error) {
	if len(node.Children) == 0 { // never emit `()` — parser rejects these; programmatic ASTs fail loud
		err := filterkit.NoChildren(node)
		return "", err
	}
	if len(node.Children) == 1 {
		logical, err := b.buildNode(s, node.Children[0])
		return logical, err
	}
	var sb strings.Builder
	sb.WriteByte('(')
	for i, child := range node.Children {
		if i > 0 {
			sb.WriteString(joiner)
		}
		sql, err := b.buildNode(s, child)
		if err != nil {
			return "", err
		}
		sb.WriteString(sql)
	}
	sb.WriteByte(')')
	logical := sb.String()
	return logical, nil
}

func (b *SQLBuilder) buildNot(s *buildState, node *filter.FilterNode) (string, error) {
	err := filterkit.CheckOneChild(node) // parser guarantees one child; programmatic ASTs fail loud
	if err != nil {
		return "", err
	}
	s.negated = !s.negated
	sql, err := b.buildNode(s, node.Children[0])
	s.negated = !s.negated
	if err != nil {
		return "", err
	}
	text := "NOT (" + sql + ")"
	return text, nil
}

// buildIsNotTrue compiles filter.OpIsNotTrue to `(child) IS NOT TRUE`, which
// maps the child's False and Unknown alike to true. Its child is therefore
// built as a selection predicate, whatever negation encloses it: where it is
// Unknown a two-valued rendering is False, which IS NOT TRUE reads the same.
func (b *SQLBuilder) buildIsNotTrue(s *buildState, node *filter.FilterNode) (string, error) {
	err := filterkit.CheckOneChild(node)
	if err != nil {
		return "", err
	}
	sql, err := s.selecting(func() (string, error) {
		child, buildErr := b.buildNode(s, node.Children[0])
		return child, buildErr
	})
	if err != nil {
		return "", err
	}
	text := "(" + sql + ") IS NOT TRUE"
	return text, nil
}

func (b *SQLBuilder) buildCondition(s *buildState, node *filter.FilterNode) (string, error) {
	if node.Field == nil {
		err := filterkit.NoFieldSchema(node)
		return "", err
	}
	node = b.computed(node)
	written := filterbase.OfField(node.Field).Written
	if written != nil && !node.Op.IsNullTest() {
		// Not by its operator: `$every` is `$none` here (every).
		what := fmt.Sprintf("field '%s' takes no condition on its elements", node.Field.ExternalName)
		err := elementsHeld(b.dialect, node.Field, quarryerr.CodeInvalidOperator, what)
		if err != nil {
			return "", err
		}
	}
	if node.Field.Relation == nil && (node.Op == filter.OpSome || node.Op == filter.OpNone) {
		if node.Field.Elements == nil && !node.Field.IsScalarArray() {
			err := filterkit.NoElements(node)
			return "", err
		}
		condition, err := b.buildElements(s, node)
		return condition, err
	}
	if node.Field.Relation != nil {
		if node.Field.Related != nil && node.Op != filter.OpSome && node.Op != filter.OpNone {
			// A key comparison built without the parser — a policy, a
			// programmatic AST — still reaches only the visible related rows.
			n, err := filter.RelatedShorthand(node)
			if err != nil {
				return "", err
			}
			node = n
		}
		if node.Field.Related == nil {
			condition, err := b.buildPairTable(s, node)
			return condition, err
		}
		condition, err := b.buildRelated(s, node)
		return condition, err
	}
	bind := s.binder(b.dialect)
	node = b.keyBound(node, bind)
	if !s.negated {
		sql, ok, err := b.dialect.TwoValuedCondition(node.Field, node.Op, node.Value, bind)
		if err != nil || ok {
			return sql, err
		}
	}
	if node.Field.Path != nil && node.Field.DataType == core.FieldTypeArray {
		condition, err := b.buildArrayPath(s, node)
		return condition, err
	}
	condition, err := b.dialect.Condition(node.Field, node.Op, node.Value, bind)
	return condition, err
}

// keyBound is n with the key its field's path reads a document by bound as a
// parameter (filterbase.Path.BindsKey), the document read through its
// column's expression when the column is computed; n itself for any other
// field.
func (b *SQLBuilder) keyBound(n *filter.FilterNode, bind func(any) string) *filter.FilterNode {
	if n.Field.Path == nil {
		return n
	}
	declared := filterbase.OfPath(n.Field.Path)
	if !declared.BindsKey {
		return n
	}
	out, field, path := *n, *n.Field, *n.Field.Path
	computed, ok := b.exprs[path.Column]
	if ok {
		path.Expr = computed
	}
	filterbase.OfPath(&path).Key = b.dialect.boundKey(path.Segments[0], bind)
	field.Path = &path
	out.Field = &field
	bound := &out
	return bound
}

// computed is n reading its field through the computed column's expression
// when the field is one.
func (b *SQLBuilder) computed(n *filter.FilterNode) *filter.FilterNode {
	f := b.exprs.field(n.Field)
	if f == n.Field {
		return n
	}
	out := *n
	out.Field = f
	computed := &out
	return computed
}

// buildPairTable compiles a key comparison on a pair table the relation tag
// declares as the relation predicate it is, through buildRelated: the pair
// table is the target, its typed key the target columns. A key of several
// columns takes only the NULL tests (checkPairKeyOp).
//
//	$eq / $in / other ops  EXISTS     (… AND <tgt> <op> …)
//	$ne / $nin             NOT EXISTS (… AND <tgt> = / IN …)
//	$null: true            NOT EXISTS (… AND <tgt> IS NOT NULL) — no related rows
//	$null: false           EXISTS     (… AND <tgt> IS NOT NULL) — at least one related row
//
// A pair whose key is NULL names no row, as in a facet and an include
// (pairKeyHeld), so the NULL tests read past it.
// An empty `$in` matches no owner and an empty `$nin` every owner, without
// a subquery.
func (b *SQLBuilder) buildPairTable(s *buildState, node *filter.FilterNode) (string, error) {
	f := node.Field
	rel := f.Relation
	err := checkPairKeyOp(f, node.Op)
	if err != nil {
		return "", err
	}
	op, cond := filter.OpSome, node.Op
	switch node.Op {
	case filter.OpNull:
		op, cond = filter.OpNone, filter.OpNotNull
	case filter.OpNe:
		op, cond = filter.OpNone, filter.OpEq
	case filter.OpIn, filter.OpNin:
		arr, ok := corevalue.AnySlice(node.Value)
		if !ok {
			err = fmt.Errorf("$%s requires an array value, got %s", node.Op, corebase.JSONKind(node.Value))
			return "", err
		}
		if len(arr) == 0 {
			if node.Op == filter.OpIn {
				return "1=0", nil
			}
			return "1=1", nil
		}
		if node.Op == filter.OpNin {
			op, cond = filter.OpNone, filter.OpIn
		}
	}
	pair := *f
	pair.Related = &filter.ResourceSchema{
		Name: rel.JoinTable, PrimaryKey: slices.Clone(rel.TargetColumns),
		SystemFields: make(map[string]*filter.FieldSchema, len(rel.TargetColumns)),
	}
	keys := make([]*filter.FieldSchema, len(rel.TargetColumns))
	for i, target := range rel.TargetColumns {
		key := &filter.FieldSchema{ExternalName: f.ExternalName, Table: rel.JoinTable, Column: target, DataType: f.DataType, NumberKind: f.NumberKind}
		if len(keys) > 1 {
			key.DataType, key.NumberKind = rel.TargetTypes[i].Type, rel.TargetTypes[i].NumberKind
		}
		pair.Related.SystemFields[target] = key
		keys[i] = key
	}
	condition := &filter.FilterNode{Field: keys[0], Op: cond, Value: node.Value}
	if cond == filter.OpNotNull && len(keys) > 1 {
		condition = &filter.FilterNode{Op: filter.OpAnd}
		for _, key := range keys {
			condition.Children = append(condition.Children, &filter.FilterNode{Field: key, Op: filter.OpNotNull})
		}
	}
	lowered := &filter.FilterNode{Field: &pair, Op: op, Children: []*filter.FilterNode{condition}}
	pairTable, err := b.buildRelated(s, lowered)
	return pairTable, err
}

// checkPairKeyOp refuses a comparison on a pair table compared by a target
// key of several columns, which one value cannot name: such a field takes
// only the NULL tests, whether the owner has pairs.
func checkPairKeyOp(f *filter.FieldSchema, op filter.FilterOperator) error {
	if len(f.Relation.TargetColumns) == 1 || op == filter.OpNull || op == filter.OpNotNull {
		return nil
	}
	err := filterbase.InvalidRelation(f.ExternalName, fmt.Sprintf("compares a key of several columns, which $%s cannot name; it takes $null", op))
	return err
}
