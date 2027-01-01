package filter

import (
	"fmt"
	"iter"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// FilterOperator represents a comparison or logical operator. Its Op*
// constants name each operator of the grammar, the logical ones included,
// and the nodes only a policy or a builder makes (OpRawSQL, OpMember,
// OpKeyMember, OpKeyIn, OpUnknown, OpIsNotTrue).
type FilterOperator string

const (
	OpEq       FilterOperator = "eq"
	OpNe       FilterOperator = "ne"
	OpGt       FilterOperator = "gt"
	OpGte      FilterOperator = "gte"
	OpLt       FilterOperator = "lt"
	OpLte      FilterOperator = "lte"
	OpIn       FilterOperator = "in"
	OpNin      FilterOperator = "nin"
	OpLike     FilterOperator = "like"
	OpILike    FilterOperator = "ilike"
	OpNull     FilterOperator = "null"
	OpNotNull  FilterOperator = "not_null"
	OpExists   FilterOperator = "exists"
	OpRawSQL   FilterOperator = "raw_sql" // pre-built SQL expression (subqueries, etc.)
	OpContains FilterOperator = "contains"
	// OpHasKey tests a document for a top-level key, a string element of a
	// top-level array, or a scalar string equal to the key: jsonb `?`.
	OpHasKey FilterOperator = "has_key"
	// OpMember is a membership constraint (PolicyConstraint.Member): the
	// field is among the values a Lookup projects. Only policies build it.
	OpMember FilterOperator = "member"
	// OpKeyMember is a membership constraint on a key of several columns
	// (PolicyConstraint.Fields with Member): the columns, together, are
	// among the keys a Lookup projects. Only policies build it.
	OpKeyMember FilterOperator = "key_member"
	// OpKeyIn is a key set (PolicyConstraint.Fields under OpIn): the row's
	// key columns, together, equal one of the keys a KeySet lists. Only
	// policies build it.
	OpKeyIn FilterOperator = "key_in"
	// OpUnknown is SQL's unknown: no row satisfies it, nor its negation. It
	// names no field. Only policies build it (UnknownConstraint,
	// PolicyConstraint.UnknownIfInvalid, a membership resolved without a
	// lookup).
	OpUnknown FilterOperator = "unknown"
	// OpIsNotTrue is SQL's IS NOT TRUE of its one child: true where the
	// child is false or unknown, and never unknown. Only the parser builds
	// it, for `$every`.
	OpIsNotTrue FilterOperator = "is_not_true"

	// Relation predicates on a field with a Related schema:
	// some related row satisfies the node's child (the target's own
	// filter; no child means any row), or none does. `$is` / `$is_not` on
	// a belongs-to parse to OpSome / OpNone, and `$every` to OpNone of
	// OpIsNotTrue of its filter: no related row the filter is not true for.
	OpSome  FilterOperator = "some"
	OpNone  FilterOperator = "none"
	OpEvery FilterOperator = "every"
	OpIs    FilterOperator = "is"
	OpIsNot FilterOperator = "is_not"

	// Geo-spatial operators.
	OpNear       FilterOperator = "near"
	OpWithin     FilterOperator = "within"
	OpIntersects FilterOperator = "intersects"

	// Logical operators.
	OpAnd FilterOperator = "and"
	OpOr  FilterOperator = "or"
	OpNot FilterOperator = "not"
)

// --- Filter Schema ---

// UniqueColumns are columns that are together unique among a table's rows,
// or among its live rows alone: those LiveOn, the deleted column, is NULL
// of.
type UniqueColumns struct {
	Columns []string
	LiveOn  string
}

// ResourceSchema defines filterable fields for a resource.
type ResourceSchema struct {
	Name string
	// PrimaryKey are the key's columns, in key order: together they are
	// unique among the rows, and every list's keyset ends with each one its
	// sort does not order by. Resource construction declares them; they are
	// never request input.
	PrimaryKey []string
	// Unique are the other columns the resource declares unique, each set
	// by a constraint of the table (quarry.Unique, quarry.LiveUnique). A
	// statement that lists values of one finds its rows by them, as it does
	// by the key.
	Unique []UniqueColumns
	// TenantColumn is the column holding the rows' tenant, empty for none.
	// A request filters on it only where Fields declares it or it is the
	// whole key; policies, keysets and reads by key resolve it from
	// SystemFields.
	TenantColumn string
	Fields       map[string]*FieldSchema
	SystemFields map[string]*FieldSchema
	// PolicyFields are the names server policies may use besides Fields and
	// SystemFields (PolicyField): the external name of a field without the
	// filter capability, and the column of any field with one, hidden fields
	// included. A generated schema leaves out a name that designates more
	// than one field and a field whose type a filter field could not take;
	// PolicyField refuses both. A request never reaches these fields, and
	// schema documents leave them out.
	PolicyFields map[string]*FieldSchema
	// Computed are the columns the resource reads through an expression
	// (quarry.ReadExpr), in declaration order, each resolved for the dialect
	// the schema's statements compile for, once. A statement reads such a
	// column's fields, sort keys, facets and search fields through its
	// expression (ComputedSQL), and a relation's target the same way; the
	// schema itself, and filtersql.FieldExpr, name the column. A computed
	// column is no key: filtersql.NewListQuery refuses one.
	Computed []ComputedColumn

	// policyRefused are the names a generated schema refuses to policies,
	// with the error each returns (PolicyField).
	policyRefused map[string]error
	// withheld are the member paths generation offers none of, each below a
	// document column that holds the text its type writes
	// (filterbase.WrittenText), by the name a request would filter or facet
	// one by.
	withheld map[string]*filterbase.WrittenText
}

// RequestField resolves a field name a request filter uses, in either
// grammar: a request field (Fields), or a key column (PrimaryKey) from
// SystemFields. The tenant and soft-delete columns are system fields only
// policies reach: the scope names the tenant, and a request's handle on
// deleted rows is include_deleted. So is the tenant column of a key with
// other columns; one that is the whole key is the rows' only name.
func (s *ResourceSchema) RequestField(name string) (*FieldSchema, bool) {
	field, matched := s.Fields[name]
	if matched {
		return field, true
	}
	if s.namesKeyColumn(name) {
		f, ok := s.SystemFields[name]
		return f, ok
	}
	return nil, false
}

// FacetField is the field of s a list's facets name, which must be
// facetable: E2071 when s has no such field, saying why where name is a
// member path withheld below a document column that holds the text its
// type writes.
func (s *ResourceSchema) FacetField(name string) (*FieldSchema, error) {
	f, ok := s.Fields[name]
	if ok && f.Facetable {
		return f, nil
	}
	message := fmt.Sprintf("facet field '%s' does not exist or is not facetable", name) + s.withheldReason(name)
	err := quarryerr.NewError(quarryerr.CodeUnknownField, message, quarryerr.WithField(name))
	return nil, err
}

// FieldByColumn is the request field (Fields) that reads column of the
// schema's own rows, whatever its JSON name; a relation, whose values are
// another table's, and a path into a document column read none. A name in
// PrimaryKey or a relation's key is a column, which another field may have
// for its JSON name, so it is looked up here or in SystemFields, never in
// Fields by name. Of two fields over one column, which only a schema built by
// hand has, it is the one whose name sorts first.
func (s *ResourceSchema) FieldByColumn(column string) (*FieldSchema, bool) {
	var found *FieldSchema
	foundName := ""
	for name, f := range s.Fields {
		reads := column != "" && f.Path == nil && f.RowColumn() == column
		if !reads {
			continue
		}
		if found == nil || name < foundName {
			found, foundName = f, name
		}
	}
	ok := found != nil
	return found, ok
}

// namesKeyColumn reports that a request may name column as part of the key.
func (s *ResourceSchema) namesKeyColumn(column string) bool {
	scoped := column == s.TenantColumn && len(s.PrimaryKey) > 1
	names := column != "" && !scoped && slices.Contains(s.PrimaryKey, column)
	return names
}

// RequestFields yields every field a request filter may name, under the
// name it is named by: exactly the names RequestField resolves. A schema
// document lists these.
func (s *ResourceSchema) RequestFields() iter.Seq2[string, *FieldSchema] {
	requestFields := func(yield func(string, *FieldSchema) bool) {
		for name, f := range s.Fields {
			if !yield(name, f) {
				return
			}
		}
		for _, column := range s.PrimaryKey {
			_, shadowed := s.Fields[column]
			if shadowed || !s.namesKeyColumn(column) {
				continue
			}
			key, ok := s.SystemFields[column]
			if ok && !yield(column, key) {
				return
			}
		}
	}
	return requestFields
}

// FieldSchema defines a single filterable field.
//
// A field reads Column of Table, which the dialect quotes, unless Expr is
// set. Schema generation sets all three; a schema built by hand sets Table
// too, since SQLite reads a lone quoted name that names no column as a
// string literal, which a misspelt column would then compare as.
type FieldSchema struct {
	ExternalName string
	// Table is the table, or the statement's alias of it, whose Column the
	// field reads.
	Table string
	// Column is the row column the field reads: its own column, or a path's
	// document column. Schema generation sets it from the field's column
	// name, so it names the column even when a column mapper makes Expr a
	// computed expression.
	Column string
	// Expr is the field's SQL when it is not Column of Table: a column
	// mapper's expression (core.SQLColumnMapper) or a computed column's,
	// emitted as written.
	Expr     string
	DataType core.FieldType
	// NumberKind is the Go numeric kind the field decodes into
	// (reflect.Int8 … reflect.Float64). Integer and float values are
	// range-checked against it; reflect.Invalid (hand-built schemas)
	// validates against the widest domain, int64 / float64.
	NumberKind reflect.Kind
	// Wire is the form requests give the field's values in: core.WireString
	// for a bool, integer or float field tagged json:",string", whose
	// comparison and set operands are JSON strings ("42", not 42), as
	// encoding/json writes the field. The zero Wire is the data type's form.
	Wire core.Wire
	// Elem is the element type of a FieldTypeArray field; `$contains`
	// values normalize to it (and NumberKind is the element's kind).
	Elem             core.FieldType
	AllowedOperators []FilterOperator
	Indexed          bool
	// EnumValues are the values a string field, or each element of an
	// array of strings, may take; generation refuses them on other types.
	EnumValues []string
	// Enum is the database enum a string field's column holds
	// (storage:"enum", core.SQLEnum): its labels, EnumValues, order its
	// values by position on every dialect, and the field takes equality,
	// sets and NULL tests alone (FieldOperators). Nil for any other field.
	Enum     *core.Enum
	Validate func(value any) error
	Relation *core.RelationSchema
	// Related is the relation target's filter schema: requests filter the
	// related rows with it (`$some`, `$none`, `$is`, `$is_not`). Nil for a
	// relation compared by key alone.
	Related *ResourceSchema
	// RelatedBy are the owner's fields a relation correlates on (its key,
	// or a belongs-to's foreign key), one per owner key column in key
	// order, paired by position with Relation.OwnerColumns: they type the
	// owner keys of includes.
	RelatedBy []*FieldSchema
	// Path makes the field a typed member of a document column; its value
	// expression is filtersql.Dialect.PathExpr (render with
	// filtersql.FieldExpr), and Table, Column and Expr are the document's.
	Path *JSONPath
	// Storage is how a document column holds its JSON (storage tag);
	// empty means jsonb.
	Storage JSONStorage
	// Elements is a JSON array document's element schema: paths into one
	// element, which `$some` / `$none` filters test on one element at a
	// time. The paths come from a slice of structs' members or from the
	// elements tag. Nil for a document without element paths.
	Elements *ResourceSchema
	// Element is a scalar array's element, an array column's or an array
	// path's: `$some` / `$none` conditions compare it, one element at a
	// time, with the element type's operators but the NULL tests. Nil for
	// any other field.
	Element *FieldSchema

	// UI metadata (populated from struct tags, used by the schema document).
	Label       string
	Description string
	Facetable   bool
	Searchable  bool
	// Groupable lets a list group its rows by the field (group_by).
	Groupable bool
	// Aggregates are the functions a list may apply to the field's values
	// (aggregate), count among them; nil for a field that takes none.
	Aggregates []AggregateFunc
	// Includable opts a relation field into a request's include parameter
	// (filtersql.ParseIncludeNames). Valid only when Relation is non-nil. It
	// gates what a client may ask for, not what a server reads for itself.
	Includable bool
	// Expandable reports a relation field whose related rows a list may
	// carry beside their keys (`?expand=<field>`, Page.Expanded). Valid
	// only when Relation is non-nil.
	Expandable bool
	// ExpandLimit is the most related rows an expansion of an Expandable
	// relation carries per owner; fewer where the page's share is smaller.
	ExpandLimit int

	FacetSchema *FacetSchema    // Parsed facet configuration (from `facet` tag).
	GeoConfig   *GeoFieldConfig // Geo-spatial metadata (from `geo` tag). Non-nil when DataType == FieldTypeGeo.

	// fieldState is quarry's own record on the field (filterbase.Field):
	// its element role, the column it reads through something else, and
	// the text its column holds where its type writes itself.
	//
	//lint:ignore U1000 filterbase.OfField reads it through the method it promotes
	fieldState
}

// fieldState names the record FieldSchema embeds, so that the embedded
// field is unexported.
type fieldState = filterbase.FieldState

// allowsOperator checks whether op is in the field's allowed operators list.
// The NULL tests — null, not_null and exists — are one capability: each is
// the negation or alias of another, so a field that declares any of them
// allows all three.
func (f *FieldSchema) allowsOperator(op FilterOperator) bool {
	if op.IsNullTest() {
		allowsOperator := slices.ContainsFunc(f.AllowedOperators, FilterOperator.IsNullTest)
		return allowsOperator
	}
	allowsOperator := slices.Contains(f.AllowedOperators, op)
	return allowsOperator
}

// EffectiveOperators are the operators the field takes: AllowedOperators
// as declared, then the NULL tests a declared one implies, since null,
// not_null and exists are one capability.
// A schema document lists these, so a client reads the capability rather
// than re-deriving it.
func (f *FieldSchema) EffectiveOperators() []FilterOperator {
	ops := slices.Clone(f.AllowedOperators)
	if !slices.ContainsFunc(ops, FilterOperator.IsNullTest) {
		return ops
	}
	for _, op := range nullTests {
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	return ops
}

// nullTests are the NULL tests, in the order the vocabulary is documented.
var nullTests = []FilterOperator{OpNull, OpNotNull, OpExists} //nolint:gochecknoglobals // read-only

// IsNullTest reports whether op is one of the NULL tests: OpNull, OpNotNull
// or OpExists. The three are one capability, each the negation or the alias
// of another, so a field that declares any of them allows all three.
func (op FilterOperator) IsNullTest() bool {
	contains := slices.Contains(nullTests, op)
	return contains
}

// --- Filter AST ---

// FilterNode represents a node in the filter AST.
type FilterNode struct {
	Field    *FieldSchema
	Op       FilterOperator
	Value    any
	Children []*FilterNode

	// RawSQL/RawArgs hold a pre-built SQL expression for OpRawSQL nodes.
	// The SQL builder renders it in parentheses and rewrites every `$N` in
	// it, string literals included, to the dialect's parameter indices.
	RawSQL  string
	RawArgs []any

	// Member is the set an OpMember node tests Field against, and an
	// OpKeyMember node its KeyFields.
	Member *Lookup

	// KeyFields are the key's columns an OpKeyMember node tests, in key
	// order.
	KeyFields []*FieldSchema

	// Keys is the set an OpKeyIn node tests its key columns against.
	Keys *KeySet
}

// FilterAST is the root of a parsed filter tree.
type FilterAST struct {
	Root *FilterNode
}

// SQLResult contains the generated SQL WHERE clause and bound arguments.
// Where is a selection predicate: it selects exactly the rows the filter
// holds True, for a WHERE, ON or FILTER clause. On a row the filter holds
// Unknown it may be False (filtersql.Dialect.TwoValuedCondition), so it is
// not a value to negate or project. filtersql.SQLBuilder.Build returns it.
type SQLResult struct {
	Where      string
	Args       []any
	ParamCount int // Number of parameters consumed (highest param index minus start offset).
}

// ParsedFilter is a validated filter: its AST, with the AST's estimated cost
// and condition count. Its fields are read through methods, so a filter a
// resource parsed cannot be given other conditions afterwards.
type ParsedFilter struct {
	ast        *FilterAST
	cost       int
	conditions int
	// schema is the schema the filter was parsed against (ParsedFor); nil
	// for one NewParsedFilter wraps.
	schema *ResourceSchema
}

// AST returns the filter's syntax tree; nil filters nothing. The tree is
// the filter's own: read it, never change it.
func (f *ParsedFilter) AST() *FilterAST {
	if f == nil || f.ast == nil {
		return nil
	}
	// A copy, so assigning Root changes nothing the filter holds.
	ast := *f.ast
	filterAST := &ast
	return filterAST
}

// EstimatedCost is the filter's cost under the default cost factors.
func (f *ParsedFilter) EstimatedCost() int {
	if f == nil {
		return 0
	}
	return f.cost
}

// ConditionCount is the number of leaf conditions in the filter.
func (f *ParsedFilter) ConditionCount() int {
	if f == nil {
		return 0
	}
	return f.conditions
}

// ParsedFor reports whether the filter was parsed against schema
// (NewParsedFilterFor): a resource compiles only the filters it parsed.
func (f *ParsedFilter) ParsedFor(schema *ResourceSchema) bool {
	parsedFor := f != nil && schema != nil && f.schema == schema
	return parsedFor
}

// --- Sort Schema ---

// SortDirection represents ascending or descending sort order.
type SortDirection string

const (
	SortAsc  SortDirection = "asc"
	SortDesc SortDirection = "desc"
)

// SortSchema defines allowed sort fields for a resource.
type SortSchema struct {
	Fields       map[string]*SortFieldSchema
	DefaultField string
	DefaultDir   SortDirection
	MaxFields    int

	// withheld are the member sort keys generation offers none of, each
	// below a document column that holds the text its type writes
	// (filterbase.WrittenText), by name.
	withheld map[string]*filterbase.WrittenText
}

// SortFieldSchema defines a single sortable field. ORDER BY and keyset
// predicates read Column of Table, quoted by the dialect, unless Expr is set,
// as a FieldSchema does.
type SortFieldSchema struct {
	// Table is the table, or the statement's alias of it, whose Column the
	// key reads.
	Table string
	// Column is the row column the key's value is read from when a cursor
	// is minted. Generation sets it even under a column mapper.
	Column string
	// Expr is the key's SQL when it is not Column of Table (a column
	// mapper's or a computed column's), emitted as written.
	Expr string
	// DataType lets keyset values bind and compare by type (timestamps
	// chronologically, numbers exactly).
	DataType core.FieldType
	// NumberKind is the Go numeric kind used to range-check cursor values.
	NumberKind reflect.Kind
	// Enum is the database enum the key's column holds (FieldSchema.Enum),
	// whose labels order its values by position; nil for any other key.
	Enum *core.Enum
	// Nullable marks keys that can hold NULL; they order NULL-greatest with
	// explicit NULLS FIRST/LAST and a NULL-aware keyset predicate.
	Nullable bool
	Indexed  bool
	// Path makes the key a typed member of a document column: ORDER BY and
	// seeks render filtersql.Dialect.PathExpr, Column is the document's row
	// column and a cursor reads the member with the path value rule. Path
	// keys are nullable: an absent member sorts as NULL.
	Path *JSONPath
}

// RowColumn returns the row column the key's value is read from: Column,
// or a path's document column; "" for a computed key, which has none.
func (s *SortFieldSchema) RowColumn() string {
	if s.Column == "" && s.Path != nil {
		return s.Path.Column
	}
	return s.Column
}

// RowColumn returns the row column the field's values come from: Column, or
// a path's document column. It is "" for a relation, whose values are
// another table's, and for a computed expression.
func (f *FieldSchema) RowColumn() string {
	switch {
	case f.Relation != nil:
		return ""
	case f.Column == "" && f.Path != nil:
		return f.Path.Column
	}
	return f.Column
}

// SortResult holds parsed sort fields.
type SortResult struct {
	Fields []SortField
}

// SortField represents a single parsed sort field with direction.
type SortField struct {
	Name      string
	Schema    *SortFieldSchema
	Direction SortDirection
}

// ColumnRef is the stored column a field reads, as a filtermem.ColumnRow
// looks it up: Column of Table (a path's document column, for a path), or
// Expr alone for a computed field, whose Table and Column are then empty. It
// holds the field's own strings, so a lookup builds no name per row.
type ColumnRef struct {
	Table  string
	Column string
	Expr   string
}

// ColumnRef is the stored column a filtermem.ColumnRow reads f from: Column of
// Table, a path's document column, or Expr for a computed field.
func (f *FieldSchema) ColumnRef() ColumnRef {
	p := f.Path
	if p != nil {
		columnRef := columnOf(p.Table, p.Column, p.Expr)
		return columnRef
	}
	columnRef := columnOf(f.Table, f.Column, f.Expr)
	return columnRef
}

// columnOf is the column a field with these Table, Column and Expr reads.
func columnOf(table, column, expr string) ColumnRef {
	ref := ColumnRef{Table: table, Column: column}
	if expr != "" {
		ref = ColumnRef{Expr: expr}
	}
	return ref
}

// String is the name a row keyed by name holds c under: table.column,
// unquoted (records.name), the bare column without a table, or the
// expression of a computed field.
func (c ColumnRef) String() string {
	switch {
	case c.Expr != "":
		return c.Expr
	case c.Table == "":
		return c.Column
	}
	s := c.Table + "." + c.Column
	return s
}
