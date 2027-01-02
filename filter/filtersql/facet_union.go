package filtersql

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// DefaultTermsLimit caps a terms facet's bucket count when neither
// FacetRequest.Limit nor filter.FacetSchema.Limit is set.
const DefaultTermsLimit = 50

// FacetRequest names a field to facet plus an optional per-request limit.
//
// Limit resolution: FacetRequest.Limit > 0 → that. Else
// filter.FieldSchema.FacetSchema.Limit > 0 → that. Else DefaultTermsLimit
// (50). Range facets ignore Limit (bucket count is fixed by
// filter.FacetSchema.Ranges).
type FacetRequest struct {
	Field string
	Limit int
}

// termsLimit is the bucket count a terms or relation facet on a field
// configured by cfg keeps for r: r's Limit, else cfg's, else
// DefaultTermsLimit.
func (r FacetRequest) termsLimit(cfg *filter.FacetSchema) int {
	if r.Limit > 0 {
		return r.Limit
	}
	if cfg != nil && cfg.Limit > 0 {
		return cfg.Limit
	}
	return DefaultTermsLimit
}

// BuildFacetQueryOption configures BuildFacetQuery behavior.
type BuildFacetQueryOption func(*facetConfig)

type facetConfig struct {
	scope   relationScope
	related relatedPolicies
	from    string
	// maxRows is the most base rows the facets aggregate, 0 for every one
	// (ListMaxAggregatedRows).
	maxRows int64
}

// WithFacetRelationScope scopes the relation facets' related rows
// (RelationScope). A RowTenant is a column of the schema's table.
func WithFacetRelationScope(s RelationScope) BuildFacetQueryOption {
	buildFacetQueryOption := func(c *facetConfig) { c.scope, c.related = s.tenancy(), s.policies() }
	return buildFacetQueryOption
}

// WithFacetFrom reads the facets' base rows FROM from instead of the
// schema's table: an aliased table or a join, whose columns filterWhere and
// the facet fields' expressions name. A relation facet projects the owner's
// primary key as schema.Name.<pk>, so from names the owner table
// schema.Name.
func WithFacetFrom(from string) BuildFacetQueryOption {
	buildFacetQueryOption := func(c *facetConfig) { c.from = from }
	return buildFacetQueryOption
}

// BuildFacetQuery composes a single CTE + UNION ALL query covering every
// requested facet. The policy-merged filter scans once in the base CTE;
// each facet aggregates over the materialized set.
//
// Result row shape (uniform across dialects):
//
//	facet_field  TEXT      – which facet a row belongs to
//	facet_key    TEXT      – bucket key
//	facet_count  BIGINT    – count of matching rows
//
// Range facets are pre-bucketed in the CTE projection so outer GROUP BYs
// are uniform. Terms facets enforce per-field LIMIT N via inline
// subqueries, keeping the highest counts and, among equal counts, the
// lowest values in the field's type order: numbers by value, other keys in
// code-point order. Rows come back facet by facet in request order: terms
// buckets in that order, range buckets as declared. Pair
// with [ScanFacetUnion] to re-group rows into per-field [filter.FacetResult]s.
//
// filterWhere numbers its placeholders from 1 to len(filterArgs), as a
// builder without WithStartParam numbers them: the range and tenant
// parameters follow. A fragment naming a higher placeholder is refused.
//
// Relation predicates in filterWhere are correlated EXISTS, so the base CTE
// holds one row per matching owner and every count is a count of owners.
// Relation-typed facet fields JOIN the junction inside
// their own UNION ALL branch. The base CTE projects the owner's
// PK under the alias `__owner_pk`; the relation branch joins on
// `j.<source> = quarry__base.__owner_pk` and aggregates over
// `j.<target>`, the CTE and the aliases named apart from the tables the
// statement reads (facetNames). A key of several columns is projected,
// joined and grouped column by column, and its bucket key is its text
// (corevalue.KeyText). Range facets on a relation field are rejected here.
//
// Errors when the schema is nil, no facets are requested, any requested
// field is missing or not [filter.FieldSchema.Facetable], or a facet is one
// filter.CheckFacet refuses: terms on a type with no key every backend
// reads alike, a range off a scalar number field, ranges that are
// unbounded, inverted or overlapping.
func BuildFacetQuery(
	schema *filter.ResourceSchema,
	dialect Dialect,
	filterWhere string,
	filterArgs []any,
	facets []FacetRequest,
	opts ...BuildFacetQueryOption,
) (filter.FacetQuery, error) {
	var cfg facetConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	cfg.related = cfg.related.at(time.Now().UTC())
	facetQuery, err := buildFacetQuery(schema, dialect, filterWhere, filterArgs, facets, cfg)
	return facetQuery, err
}

// facetField is req's field of schema and its facet configuration, as
// BuildFacetQuery facets it: refused, with quarryerr.CodeUnknownField, when
// schema has no such facetable field, and when its configuration counts
// nothing every backend counts alike (filter.CheckFacet) or its relation is
// invalid.
func facetField(schema *filter.ResourceSchema, req FacetRequest) (*filter.FieldSchema, *filter.FacetSchema, error) {
	f, err := schema.FacetField(req.Field)
	if err != nil {
		return nil, nil, err
	}
	cfg := f.FacetConfig()
	err = filter.CheckFacet(f, cfg)
	if err != nil {
		err = fmt.Errorf("facet %q: %w", req.Field, err)
		return nil, nil, err
	}
	if f.Relation != nil {
		err = f.Relation.Check()
		if err != nil {
			err = fmt.Errorf("facet %q: %w", req.Field, err)
			return nil, nil, err
		}
	}
	return f, cfg, nil
}

// facetNames are the names a facet statement reads its own rows by: the
// base CTE of the filtered owners, and a relation facet's pair table and
// target rows. Each is chosen apart from the tables the statement reads,
// the owner's and those its filter and its relation facets' policies may
// read (readableTables); the CTE hides a table of its name from all of
// the statement, raw SQL in a WithFacetFrom or a policy included, so its
// name begins with ComputedColumnPrefix.
type facetNames struct {
	base, junction, target string
}

func newFacetNames(d Dialect, schema *filter.ResourceSchema) facetNames {
	tables := []string{schema.Name}
	tables = append(tables, readableTables(schema)...)
	n := newStatementNames(d, tables...)
	names := facetNames{
		base:     n.name(ComputedColumnPrefix + "base"),
		junction: n.name(junctionAlias),
		target:   n.name(targetAlias),
	}
	return names
}

// grouping is what a terms facet or a group term groups its field's rows by
// (groupingOf): the values themselves, each group's key written from its one
// value, or the keys' text.
type grouping struct {
	dialect Dialect
	// row is selected for each row.
	row string
	// field is the values' field, read from a column that holds row; nil
	// where row is the key's text.
	field *filter.FieldSchema
}

func groupingOf(f *filter.FieldSchema, dialect Dialect) grouping {
	value, ok := dialect.groupedValue(f)
	if !ok {
		g := grouping{dialect: dialect, row: termsKeyExpr(f, dialect)}
		return g
	}
	held := *f
	held.Table, held.Column = "", ""
	if f.Path != nil {
		held.Path = nil
		if f.DataType != core.FieldTypeBool {
			// A member's number keeps the scale it was written with.
			held.DataType = core.FieldTypeDecimal
		}
	}
	g := grouping{dialect: dialect, row: value, field: &held}
	return g
}

// at is g's field read from column.
func (g grouping) at(column string) *filter.FieldSchema {
	f := new(*g.field)
	f.Expr = column
	return f
}

// key renders the key of the group whose rows hold column.
func (g grouping) key(column string) string {
	if g.field == nil {
		return column
	}
	key := termsKeyExpr(g.at(column), g.dialect)
	return key
}

// order renders what orders the groups by value: "" where their keys' text
// does, or where the rows hold that text alone.
func (g grouping) order(column string) string {
	if g.field == nil {
		return ""
	}
	order := facetValueOrder(g.at(column), g.dialect)
	return order
}

// facetValueOrder renders what orders f's values as their type does
// (filter.KeyValueOrder): a number exactly by value, a database enum's label by
// its position. It is "" for a type whose key text (termsKeyExpr) orders
// by code point as its values do.
func facetValueOrder(f *filter.FieldSchema, dialect Dialect) string {
	if f.Enum != nil && f.Path == nil {
		order := dialect.enumOrder(FieldExpr(dialect, f), f.Enum)
		return order
	}
	switch f.DataType {
	case core.FieldTypeInt, core.FieldTypeFloat:
		valueOrder := FieldExpr(dialect, f)
		return valueOrder
	case core.FieldTypeDecimal:
		valueOrder := dialect.decimalOrder(fieldDecimal(dialect, f))
		return valueOrder
	}
	return ""
}

// listSource is a list facet's array field reading expr, the base CTE's
// projection of its array or of its array path's document.
func listSource(f *filter.FieldSchema, expr string) *filter.FieldSchema {
	out := *f
	if f.Path != nil {
		p := *f.Path
		p.Table, p.Column, p.Expr = "", "", expr
		out.Path = &p
		source := &out
		return source
	}
	out.Table, out.Column, out.Expr = "", "", expr
	source := &out
	return source
}

// facetOwnerKey is the column of a facet query's base rows that holds each
// owner's key, which relation facets count distinct; facetElementAlias is
// the alias of a list facet's element rows.
const (
	facetOwnerKey     = "__owner_pk"
	facetElementAlias = "facet_elem__"
)

// facetOwnerAliases are the base columns holding the i-th distinct owner
// key relation facets join on, a column of n: facetOwnerKey, then
// facetOwnerKey_1, … for each key's first column, and that alias with
// __1, __2, … for a longer key's further columns.
func facetOwnerAliases(i, n int) []string {
	first := facetOwnerKey
	if i > 0 {
		first += "_" + strconv.Itoa(i)
	}
	out := make([]string, n)
	out[0] = first
	for j := 1; j < n; j++ {
		out[j] = first + "__" + strconv.Itoa(j)
	}
	return out
}

// facetOwnerCount is what a relation facet counts distinct to count owners
// once: the base rows' owner key column, or a longer key's text (keyText).
func facetOwnerCount(owner []string, dialect Dialect, base string) string {
	columns := make([]string, len(owner))
	for i, alias := range owner {
		columns[i] = base + "." + alias
	}
	if len(columns) == 1 {
		ownerCount := columns[0]
		return ownerCount
	}
	ownerCount := dialect.keyText(columns)
	return ownerCount
}

// relationKeyColumns are the target key columns of the junction, read as
// junction, as a relation facet groups them: a UUID or integer column
// itself, a string column by code point, any other type's its canonical
// text (keyValueText), so equal values, and only those, make one bucket.
func relationKeyColumns(rel *core.RelationSchema, dialect Dialect, junction string) []string {
	out := make([]string, len(rel.TargetColumns))
	for i, c := range rel.TargetColumns {
		key := includeKey(dialect, qualified(dialect, junction, c), rel.TargetTypes[i])
		if rel.TargetTypes[i].Type == core.FieldTypeString {
			// Grouped by code point, as an include names the keys: a column
			// collation that equates two texts must not merge their buckets.
			// The column's text is collated, not the column: the facet's key
			// is this expression's text (relationKeyExpr), and PostgreSQL
			// applies a cast of a collated citext beneath its COLLATE, so a
			// key of the collated column would not be the grouped expression.
			// Parenthesized, since the key's text casts it (PostgreSQL's
			// :: binds tighter than COLLATE).
			key = "(" + dialect.CodePointOrder(dialect.textKey(key)) + ")"
		}
		out[i] = key
	}
	return out
}

// relationValueOrder is the order of a relation facet's keys where their
// text is not it: a key shown by one numeric column, read on the
// junction, aliased junction, as facetValueOrder reads a column. A key of
// several columns is its text (corevalue.KeyText), and so is ordered by it, as
// filter.FacetBuckets orders it.
func relationValueOrder(rel *core.RelationSchema, dialect Dialect, junction string, shown []int) string {
	if len(shown) != 1 {
		return ""
	}
	column, t := rel.TargetColumns[shown[0]], rel.TargetTypes[shown[0]]
	valueOrder := facetValueOrder(keyField(column, qualified(dialect, junction, column), t), dialect)
	return valueOrder
}

// relationKeyExpr renders the shown columns of the junction's target key
// (shownKey) as TEXT so the UNION ALL key column lines up with scalar terms
// facets: one column's text, a longer key's (keyText), the text includes
// name the key by.
func relationKeyExpr(rel *core.RelationSchema, dialect Dialect, junction string, shown []int) string {
	columns := at(relationKeyColumns(rel, dialect, junction), shown)
	if len(columns) == 1 {
		expr := dialect.textKey(columns[0])
		return expr
	}
	expr := dialect.keyText(columns)
	return expr
}

// termsKeyExpr renders a terms facet field's value as its key, the canonical
// text filtermem.FacetKeys gives it, as TEXT: UNION ALL branches share one
// key column type.
func termsKeyExpr(field *filter.FieldSchema, dialect Dialect) string {
	expr := FieldExpr(dialect, field)
	switch field.DataType {
	case core.FieldTypeString:
		if field.Enum != nil {
			// A PostgreSQL enum is no TEXT, which the branches share.
			key := dialect.textKey(expr)
			return key
		}
		return expr
	case core.FieldTypeBool:
		// The JSON literals: a text cast is "1" / "0" on SQLite.
		s := "CASE WHEN " + expr + " IS NULL THEN NULL WHEN " + expr + " THEN 'true' ELSE 'false' END"
		return s
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		numberKey := dialect.numberKey(field)
		return numberKey
	case core.FieldTypeTimestamp:
		if field.Path != nil {
			return expr // PathExpr reads it as canonical text
		}
		timestampKey := dialect.timestampKey(expr)
		return timestampKey
	case core.FieldTypeUUID:
		if field.Path != nil {
			return expr // PathExpr reads it as canonical text
		}
	}
	textKey := dialect.textKey(expr)
	return textKey
}

// ScanFacetUnion reads (facet_field, facet_key, facet_count) rows produced
// by [BuildFacetQuery] and groups them into per-field [filter.FacetResult]s
// in the query's order: facets as requested; a terms facet's buckets by
// count, ties in the field's type order; a range facet's as declared.
//
// NULL keys are dropped (BuildFacetQuery's WHERE filters them, but defense
// in depth).
//
// A list's facets over more rows than its bound (ListMaxAggregatedRows)
// are quarryerr.CodeQueryTooExpensive, and no counts.
//
// Caller owns the iterator's Close — sql.Rows.Close returns an error while
// pgx.Rows.Close does not, so the contract here stays narrow.
func ScanFacetUnion(rows Rows) ([]filter.FacetResult, error) {
	indexByField := make(map[string]int)
	var results []filter.FacetResult
	for rows.Next() {
		var field, key sql.NullString
		var count int64
		err := rows.Scan(&field, &key, &count)
		if err != nil {
			err = fmt.Errorf("scanning facet union row: %w", err)
			return nil, err
		}
		if !field.Valid {
			// The statement read one row past its bound and no further.
			err = tooManyAggregated(filter.ParamFacets, count-1)
			return nil, err
		}
		if !key.Valid {
			continue
		}
		idx, ok := indexByField[field.String]
		if !ok {
			idx = len(results)
			indexByField[field.String] = idx
			results = append(results, filter.FacetResult{Field: field.String})
		}
		results[idx].Buckets = append(results[idx].Buckets, filter.FacetBucket{
			Key:   key.String,
			Count: count,
		})
	}
	err := rows.Err()
	if err != nil {
		return nil, err
	}
	return results, nil
}

// boundedRows is the clause that stops a statement's matched rows one past
// most, the row that shows there are more; "" where most is 0, no bound.
func boundedRows(most int64) string {
	if most == 0 {
		return ""
	}
	clause := " LIMIT " + strconv.FormatInt(most+1, 10)
	return clause
}

// tooManyAggregated refuses the facets or the groups the list parameter
// parameter asks for, over more than most rows.
func tooManyAggregated(parameter string, most int64) error {
	err := quarryerr.NewError(quarryerr.CodeQueryTooExpensive,
		fmt.Sprintf("%s: the list matches more than %d rows, the most the resource aggregates: narrow the filter", parameter, most),
		quarryerr.WithParameter(parameter), quarryerr.WithDetail(quarryerr.DetailLimit, most))
	return err
}

// highestPlaceholder is the highest numbered placeholder d writes ($N, ?N)
// that where names, 0 for none.
func highestPlaceholder(d Dialect, where string) int {
	prefix := strings.TrimSuffix(d.Placeholder(1), "1")
	highest := 0
	for rest := where; ; {
		i := strings.Index(rest, prefix)
		if i < 0 {
			return highest
		}
		rest = rest[i+len(prefix):]
		j := 0
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		n, err := strconv.Atoi(rest[:j])
		if err == nil && n > highest {
			highest = n
		}
		rest = rest[j:]
	}
}
