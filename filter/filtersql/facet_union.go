package filtersql

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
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

func buildFacetQuery(schema *filter.ResourceSchema, dialect Dialect, filterWhere string, filterArgs []any, facets []FacetRequest, cfg facetConfig) (filter.FacetQuery, error) {
	if schema == nil {
		err := fmt.Errorf("BuildFacetQuery: schema is required")
		return filter.FacetQuery{}, err
	}
	if dialect == nil {
		err := fmt.Errorf("BuildFacetQuery: dialect is required")
		return filter.FacetQuery{}, err
	}
	if len(facets) == 0 {
		err := fmt.Errorf("BuildFacetQuery: at least one facet is required")
		return filter.FacetQuery{}, err
	}
	checkErr := cfg.scope.check()
	if checkErr != nil {
		err := fmt.Errorf("BuildFacetQuery: %w", checkErr)
		return filter.FacetQuery{}, err
	}
	n := highestPlaceholder(dialect, filterWhere)
	if n > len(filterArgs) {
		err := fmt.Errorf("BuildFacetQuery: filterWhere names placeholder %d with %d arguments; number its placeholders from 1", n, len(filterArgs))
		return filter.FacetQuery{}, err
	}
	exprs := schema.ComputedSQL()
	names := newFacetNames(dialect, schema)

	type meta struct {
		req       FacetRequest
		field     *filter.FieldSchema
		cfg       *filter.FacetSchema
		bucketCol string // column name in the base CTE projection (scalar facets only)
		// list facets count each distinct element of an array column once
		// per row, as filtermem.FacetKeys keys a row's elements.
		list bool
		// grouped is what a scalar terms facet's buckets group rows by.
		grouped grouping
		// order orders a scalar terms facet's keys as their values' type does,
		// projected beside the bucket; "" where the bucket's value or its
		// text does.
		order string
		// owner are the base columns a relation facet's junction joins on:
		// its relation's owner key, projected once per distinct key.
		owner []string
	}
	metas := make([]meta, 0, len(facets))
	hasList := false
	// ownerKeys are the owner keys relation facets join their junctions
	// on, in first use; each key's columns are projected under its aliases.
	var ownerKeys [][]string
	for _, req := range facets {
		f, fcfg, err := facetField(schema, req)
		if err != nil {
			_, coded := errors.AsType[*quarryerr.Error](err)
			if coded {
				return filter.FacetQuery{}, err
			}
			err = fmt.Errorf("BuildFacetQuery: %w", err)
			return filter.FacetQuery{}, err
		}
		f = columnExprs(exprs).field(f)
		err = checkDialectFacet(dialect, req.Field, f, fcfg)
		if err != nil {
			err = fmt.Errorf("BuildFacetQuery: %w", err)
			return filter.FacetQuery{}, err
		}
		written := filterbase.OfField(f).Written
		if written != nil {
			err = elementsHeld(dialect, f, quarryerr.CodeUnknownField, fmt.Sprintf("facet field '%s' is not facetable", req.Field))
			if err != nil {
				_, coded := errors.AsType[*quarryerr.Error](err)
				if !coded {
					err = fmt.Errorf("BuildFacetQuery: %w", err)
				}
				return filter.FacetQuery{}, err
			}
		}
		var owner []string
		if f.Relation != nil {
			key := f.Relation.OwnerColumns()
			i := slices.IndexFunc(ownerKeys, func(k []string) bool {
				equal := slices.Equal(k, key)
				return equal
			})
			if i < 0 {
				i = len(ownerKeys)
				ownerKeys = append(ownerKeys, key)
			}
			owner = facetOwnerAliases(i, len(key))
		}
		list := f.DataType == core.FieldTypeArray && f.Relation == nil
		if list {
			hasList = true
		}
		// The external name is request data and need not be an SQL
		// identifier ("display-name"); the projection uses an internal
		// alias and the name travels only as a quoted literal.
		bucket := "facet__" + strconv.Itoa(len(metas))
		order := ""
		var grouped grouping
		if fcfg.Type == filter.FacetTerms && f.Relation == nil && !list {
			grouped = groupingOf(f, dialect)
			if grouped.field == nil {
				order = facetValueOrder(f, dialect)
			}
		}
		metas = append(metas, meta{req: req, field: f, cfg: fcfg, bucketCol: bucket, list: list, grouped: grouped, order: order, owner: owner})
	}

	args := make([]any, len(filterArgs))
	copy(args, filterArgs)
	paramOffset := len(filterArgs)

	// Base CTE projection. Scalar/range facets project the value/range
	// bucket; relation facets are not projected here — they JOIN against
	// the junction in their UNION-ALL leg using the owner-PK alias.
	var proj strings.Builder
	first := true
	for _, m := range metas {
		if m.field.Relation != nil {
			continue
		}
		if !first {
			proj.WriteString(", ")
		}
		first = false
		switch {
		case m.cfg.Type == filter.FacetTypeRange:
			caseSQL, rangeArgs, consumed, err := rangeBucketProjection(m.field, m.cfg.Ranges, dialect, paramOffset)
			if err != nil {
				return filter.FacetQuery{}, err
			}
			proj.WriteString(caseSQL)
			args = append(args, rangeArgs...)
			paramOffset += consumed
		case m.list:
			// The array, or an array path's document; its branch reads the
			// elements.
			if m.field.Path != nil {
				proj.WriteString(pathDocument(m.field.Path, dialect))
			} else {
				proj.WriteString(fieldSQL(m.field, dialect))
			}
		default:
			proj.WriteString(m.grouped.row)
		}
		proj.WriteString(" AS ")
		proj.WriteString(m.bucketCol)
		if m.order != "" {
			proj.WriteString(", ")
			proj.WriteString(m.order)
			proj.WriteString(" AS ")
			proj.WriteString(m.bucketCol)
			proj.WriteString("_o")
		}
	}
	scope := cfg.scope
	for i, key := range ownerKeys {
		for j, alias := range facetOwnerAliases(i, len(key)) {
			if !first {
				proj.WriteString(", ")
			}
			first = false
			proj.WriteString(qualified(dialect, schema.Name, key[j]))
			proj.WriteString(" AS " + alias)
		}
	}
	if len(ownerKeys) > 0 && scope.row.column != "" {
		// The relation branches read the base rows, not the owner's table.
		scope = scope.over(dialect, schema)
		proj.WriteString(", " + scope.row.expr + " AS __owner_tenant")
		scope.row.expr = names.base + ".__owner_tenant"
	}

	// The tenant is bound once, after the range args, and its placeholder
	// reused by every relation branch; policy values bind after it.
	st := &buildState{paramIndex: paramOffset, args: args}
	tenantPH := ""
	bindTenant := func(v any) string {
		if tenantPH == "" {
			tenantPH = st.binder(dialect)(v)
		}
		return tenantPH
	}

	var b strings.Builder
	from := cfg.from
	if from == "" {
		from = dialect.QuoteIdent(schema.Name)
	}
	base := "SELECT " + proj.String() + " FROM " + from + " WHERE " + filterWhere + boundedRows(cfg.maxRows)
	if hasList {
		// A row identity, so an element repeated in one row counts it once.
		// It numbers the rows the bound left: a window reads its input whole.
		base = "SELECT matched.*, ROW_NUMBER() OVER () AS __row FROM (" + base + ") AS matched"
	}
	b.WriteString("WITH " + names.base + " AS" + dialect.CTEMaterializeHint() + " (" + base + ") ")

	// Each branch carries its facet's ordinal and a bucket rank so the outer
	// ORDER BY fixes the row order: facets in request order; terms by count,
	// ties by value in the type's order (numbers by value, other keys by
	// code point), the order that also picks the buckets a terms LIMIT
	// keeps; ranges in declared order. UNION ALL alone guarantees no order.
	b.WriteString("SELECT facet_field, facet_key, facet_count FROM (")
	for i, m := range metas {
		if i > 0 {
			b.WriteString(" UNION ALL ")
		}
		ord := strconv.Itoa(i)
		b.WriteString("SELECT '")
		b.WriteString(escapeSQLString(m.req.Field))
		b.WriteString("' AS facet_field, ")

		if m.field.Relation != nil || m.cfg.Type == filter.FacetTerms {
			limit := m.req.termsLimit(m.cfg)
			// The branch's buckets: k, c and, where the key's text does not
			// order the values, o, which does.
			var in strings.Builder
			ordered := false
			// PostgreSQL's ORDER BY cannot collate an output alias, so the
			// tie-break names the key's expression.
			var key string
			if m.list {
				source := listSource(m.field, names.base+"."+m.bucketCol)
				elem := dialect.scalarElement(source, facetElementAlias)
				grouped := groupingOf(elem, dialect)
				key = grouped.key("k")
				in.WriteString(key)
				in.WriteString(" AS k, ")
				order, each := grouped.order("k"), ""
				if grouped.field == nil {
					each = facetValueOrder(elem, dialect)
				}
				ordered = order != "" || each != ""
				switch {
				case each != "":
					// Two elements of a row that name one key are one row.
					in.WriteString("COUNT(DISTINCT __row) AS c, MIN(v) AS o")
				case ordered:
					in.WriteString("COUNT(*) AS c, " + order + " AS o")
				default:
					in.WriteString("COUNT(*) AS c")
				}
				in.WriteString(" FROM (SELECT DISTINCT " + names.base + ".__row, ")
				in.WriteString(grouped.row)
				in.WriteString(" AS k")
				if each != "" {
					in.WriteString(", ")
					in.WriteString(each)
					in.WriteString(" AS v")
				}
				from, isElement := dialect.elementRows(source, facetElementAlias)
				in.WriteString(" FROM " + names.base + ", " + from + " WHERE ")
				if isElement != "" {
					in.WriteString(isElement + " AND ")
				}
				in.WriteString(FieldExpr(dialect, elem))
				in.WriteString(" IS NOT NULL) e")
				in.WriteString(ord)
				in.WriteString(" GROUP BY e" + ord + ".k")
			} else {
				rel := m.field.Relation
				if rel != nil {
					// Cast to TEXT so UNION ALL key columns line up with
					// scalar terms facets that already cast.
					shown := shownKey(rel, scope)
					key = relationKeyExpr(rel, dialect, names.junction, shown)
					in.WriteString(key)
					// Owners, not junction rows: two rows pairing one owner with
					// one target (typed edges) count the owner once.
					in.WriteString(" AS k, COUNT(DISTINCT " + facetOwnerCount(m.owner, dialect, names.base) + ") AS c")
					order := relationValueOrder(rel, dialect, names.junction, shown)
					ordered = order != ""
					if ordered {
						in.WriteString(", MIN(" + order + ") AS o")
					}
					in.WriteString(" FROM " + names.base + dialect.drivingJoin())
					in.WriteString(dialect.QuoteIdent(rel.JoinTable))
					in.WriteString(" " + names.junction + " ON ")
					ownerColumns := rel.OwnerColumns()
					for j, alias := range m.owner {
						if j > 0 {
							in.WriteString(" AND ")
						}
						// The base rows project the owner's key column under alias.
						source := core.KeyColumn{Table: rel.JoinTable, Column: rel.SourceColumns[j], Expr: qualified(dialect, names.junction, rel.SourceColumns[j])}
						owner := core.KeyColumn{Table: schema.Name, Column: ownerColumns[j], Expr: names.base + "." + alias}
						term, err := equated(dialect, source, owner, rel.SourceTypes[j])
						if err != nil {
							err = fmt.Errorf("BuildFacetQuery: field %q: %w", m.req.Field, err)
							return filter.FacetQuery{}, err
						}
						in.WriteString(PairHints(dialect, rel).PairTerm(rel, j, term))
					}
					joined, err := relatedJoin(dialect, rel, names.junction, names.target)
					if err != nil {
						err = fmt.Errorf("BuildFacetQuery: field %q: %w", m.req.Field, err)
						return filter.FacetQuery{}, err
					}
					in.WriteString(joined)
					clause, err := relatedScope(m.field, dialect, scope, cfg.related, st, bindTenant, names.junction, names.target, names.base)
					if err != nil {
						err = fmt.Errorf("BuildFacetQuery: field %q: %w", m.req.Field, err)
						return filter.FacetQuery{}, err
					}
					in.WriteString(clause)
					in.WriteString(pairKeyHeld(dialect, rel, names.junction))
					in.WriteString(" GROUP BY " + strings.Join(relationKeyColumns(rel, dialect, names.junction), ", "))
				} else {
					order := m.grouped.order(m.bucketCol)
					if m.order != "" {
						order = "MIN(" + m.bucketCol + "_o)"
					}
					ordered = order != ""
					key = m.grouped.key(m.bucketCol)
					in.WriteString(key)
					in.WriteString(" AS k, COUNT(*) AS c")
					if ordered {
						in.WriteString(", " + order + " AS o")
					}
					in.WriteString(" FROM " + names.base + " WHERE ")
					in.WriteString(m.bucketCol)
					in.WriteString(" IS NOT NULL GROUP BY ")
					in.WriteString(m.bucketCol)
				}
			}
			tieOrder := ""
			if ordered {
				tieOrder = "o, "
			}
			b.WriteString("k AS facet_key, c AS facet_count, ")
			b.WriteString(ord)
			b.WriteString(" AS facet_ord, ROW_NUMBER() OVER (ORDER BY c DESC, ")
			b.WriteString(tieOrder)
			b.WriteString(dialect.CodePointOrder("k"))
			b.WriteString(") AS facet_rank FROM (SELECT ")
			b.WriteString(in.String())
			b.WriteString(" ORDER BY c DESC, ")
			b.WriteString(tieOrder)
			b.WriteString(dialect.CodePointOrder(key))
			b.WriteString(" LIMIT ")
			b.WriteString(strconv.Itoa(limit))
			b.WriteString(") s")
			b.WriteString(ord)
			continue
		}

		b.WriteString(m.bucketCol)
		b.WriteString(" AS facet_key, COUNT(*) AS facet_count, ")
		b.WriteString(ord)
		b.WriteString(" AS facet_ord, CASE ")
		b.WriteString(m.bucketCol)
		for r, rng := range m.cfg.Ranges {
			b.WriteString(" WHEN '")
			b.WriteString(escapeSQLString(rng.Key))
			b.WriteString("' THEN ")
			b.WriteString(strconv.Itoa(r))
		}
		b.WriteString(" END AS facet_rank FROM " + names.base + " WHERE ")
		b.WriteString(m.bucketCol)
		b.WriteString(" IS NOT NULL GROUP BY ")
		b.WriteString(m.bucketCol)
	}
	if cfg.maxRows > 0 {
		// The row of a population past the bound, which names no facet and
		// comes first (ScanFacetUnion).
		b.WriteString(" UNION ALL SELECT CAST(NULL AS TEXT), CAST(NULL AS TEXT), c, -1, 0 FROM (SELECT COUNT(*) AS c FROM ")
		b.WriteString(names.base)
		b.WriteString(") AS aggregated WHERE c > ")
		b.WriteString(strconv.FormatInt(cfg.maxRows, 10))
	}
	b.WriteString(") facets__ ORDER BY facet_ord, facet_rank")

	facetQuery := filter.FacetQuery{SQL: b.String(), Args: st.args}
	return facetQuery, nil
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
