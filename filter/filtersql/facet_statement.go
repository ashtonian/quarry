package filtersql

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// buildFacetQuery renders one facet statement (BuildFacetQuery): the filtered
// rows as a CTE that holds what each facet reads of them, and a branch for
// each facet that counts its buckets.
func buildFacetQuery(schema *filter.ResourceSchema, dialect Dialect, filterWhere string, filterArgs []any, facets []FacetRequest, cfg facetConfig) (filter.FacetQuery, error) {
	err := checkFacetQuery(schema, dialect, filterWhere, filterArgs, facets, cfg)
	if err != nil {
		return filter.FacetQuery{}, err
	}
	plans, ownerKeys, err := planFacets(schema, dialect, facets)
	if err != nil {
		return filter.FacetQuery{}, err
	}
	names := newFacetNames(dialect, schema)
	projected, err := projectFacets(schema, dialect, names, plans, ownerKeys, cfg.scope, len(filterArgs))
	if err != nil {
		return filter.FacetQuery{}, err
	}

	args := make([]any, len(filterArgs), len(filterArgs)+len(projected.args))
	copy(args, filterArgs)
	args = append(args, projected.args...)
	state := &buildState{paramIndex: len(args), args: args}
	b := facetBranches{
		schema: schema, dialect: dialect, names: names,
		scope: projected.scope, related: cfg.related,
		state: state, bindTenant: boundOnce(state.binder(dialect)),
	}
	// Each branch carries its facet's ordinal and a bucket rank so the outer
	// ORDER BY fixes the row order: facets in request order; terms by count,
	// ties by value in the type's order (numbers by value, other keys by
	// code point), the order that also picks the buckets a terms LIMIT
	// keeps; ranges in declared order. UNION ALL alone guarantees no order.
	branches := make([]string, len(plans))
	for i, p := range plans {
		branches[i], err = b.branch(strconv.Itoa(i), p)
		if err != nil {
			return filter.FacetQuery{}, err
		}
	}
	if cfg.maxRows > 0 {
		branches = append(branches, aggregatedPast(cfg.maxRows, names.base))
	}

	base := facetBase(schema, dialect, projected, filterWhere, plans, cfg)
	sql := "WITH " + names.base + " AS" + dialect.CTEMaterializeHint() + " (" + base + ") " +
		"SELECT facet_field, facet_key, facet_count FROM (" + strings.Join(branches, " UNION ALL ") + ") facets__ ORDER BY facet_ord, facet_rank"
	query := filter.FacetQuery{SQL: sql, Args: state.args}
	return query, nil
}

// checkFacetQuery refuses a statement BuildFacetQuery has nothing to build
// from, or whose filter's placeholders are not numbered from 1.
func checkFacetQuery(schema *filter.ResourceSchema, dialect Dialect, filterWhere string, filterArgs []any, facets []FacetRequest, cfg facetConfig) error {
	if schema == nil {
		err := fmt.Errorf("BuildFacetQuery: schema is required")
		return err
	}
	if dialect == nil {
		err := fmt.Errorf("BuildFacetQuery: dialect is required")
		return err
	}
	if len(facets) == 0 {
		err := fmt.Errorf("BuildFacetQuery: at least one facet is required")
		return err
	}
	err := cfg.scope.check()
	if err != nil {
		err = fmt.Errorf("BuildFacetQuery: %w", err)
		return err
	}
	err = cfg.related.check()
	if err != nil {
		err = fmt.Errorf("BuildFacetQuery: %w", err)
		return err
	}
	n := highestPlaceholder(dialect, filterWhere)
	if n > len(filterArgs) {
		err = fmt.Errorf("BuildFacetQuery: filterWhere names placeholder %d with %d arguments; number its placeholders from 1", n, len(filterArgs))
		return err
	}
	return nil
}

// facetPlan is a requested facet as its statement counts it.
type facetPlan struct {
	req   FacetRequest
	field *filter.FieldSchema
	cfg   *filter.FacetSchema
	// column is the base column that holds a scalar facet's value or bucket,
	// or a list facet's array. The external name is request data and need not
	// be an SQL identifier ("display-name"), so it travels only as a quoted
	// literal.
	column string
	// list facets count each distinct element of an array column once per row,
	// as filtermem.FacetKeys keys a row's elements.
	list bool
	// grouped is what a scalar terms facet's buckets group rows by.
	grouped grouping
	// order orders a scalar terms facet's keys as their values' type does,
	// projected beside the bucket (orderColumn); "" where the bucket's value or
	// its text does.
	order string
	// owner are the base columns a relation facet's junction joins on: its
	// relation's owner key, projected once per distinct key.
	owner []string
}

func (p facetPlan) orderColumn() string {
	column := p.column + "_o"
	return column
}

// planFacets are facets as a statement over schema counts them, and the owner
// keys their relation facets join junctions on, each once, in first use.
func planFacets(schema *filter.ResourceSchema, dialect Dialect, facets []FacetRequest) ([]facetPlan, [][]string, error) {
	exprs := columnExprs(schema.ComputedSQL())
	plans := make([]facetPlan, 0, len(facets))
	var ownerKeys [][]string
	for i, req := range facets {
		field, cfg, err := facetField(schema, req)
		if err != nil {
			err = facetRefusal(err)
			return nil, nil, err
		}
		field = exprs.field(field)
		err = checkDialectFacet(dialect, req.Field, field, cfg)
		if err != nil {
			err = fmt.Errorf("BuildFacetQuery: %w", err)
			return nil, nil, err
		}
		written := filterbase.OfField(field).Written
		if written != nil {
			err = elementsHeld(dialect, field, quarryerr.CodeUnknownField, fmt.Sprintf("facet field '%s' is not facetable", req.Field))
			if err != nil {
				err = facetRefusal(err)
				return nil, nil, err
			}
		}
		p := facetPlan{req: req, field: field, cfg: cfg, column: "facet__" + strconv.Itoa(i)}
		switch {
		case field.Relation != nil:
			p.owner, ownerKeys = facetOwner(field.Relation.OwnerColumns(), ownerKeys)
		case field.DataType == core.FieldTypeArray:
			p.list = true
		case cfg.Type == filter.FacetTerms:
			p.grouped = groupingOf(field, dialect)
			if p.grouped.field == nil {
				p.order = facetValueOrder(field, dialect)
			}
		}
		plans = append(plans, p)
	}
	return plans, ownerKeys, nil
}

// facetRefusal is err as BuildFacetQuery returns it: a coded error, which
// answers the request, as it is.
func facetRefusal(err error) error {
	_, coded := errors.AsType[*quarryerr.Error](err)
	if coded {
		return err
	}
	err = fmt.Errorf("BuildFacetQuery: %w", err)
	return err
}

// facetOwner is the base columns that hold the owner key key, and ownerKeys
// with key among them.
func facetOwner(key []string, ownerKeys [][]string) ([]string, [][]string) {
	i := slices.IndexFunc(ownerKeys, func(k []string) bool {
		equal := slices.Equal(k, key)
		return equal
	})
	if i < 0 {
		i = len(ownerKeys)
		ownerKeys = append(ownerKeys, key)
	}
	owner := facetOwnerAliases(i, len(key))
	return owner, ownerKeys
}

// facetProjection is what the base rows hold for the facets.
type facetProjection struct {
	columns []string
	// args are the range bounds columns binds, after the filter's arguments.
	args []any
	// scope is the relation facets' scope, its row tenant read from the base
	// rows: their branches do not read the owner's table.
	scope relationScope
}

// projectFacets projects each scalar facet's value or range bucket, each list
// facet's array, and the keys and the tenant relation facets join on. It binds
// from the placeholder after params.
func projectFacets(schema *filter.ResourceSchema, dialect Dialect, names facetNames, plans []facetPlan, ownerKeys [][]string, scope relationScope, params int) (facetProjection, error) {
	projected := facetProjection{scope: scope}
	for _, p := range plans {
		if p.field.Relation != nil {
			continue
		}
		value := p.grouped.row
		switch {
		case p.cfg.Type == filter.FacetTypeRange:
			bucket, args, _, err := rangeBucketProjection(p.field, p.cfg.Ranges, dialect, params+len(projected.args))
			if err != nil {
				return facetProjection{}, err
			}
			value = bucket
			projected.args = append(projected.args, args...)
		case p.list && p.field.Path != nil:
			// An array path's document; its branch reads the elements.
			value = pathDocument(p.field.Path, dialect)
		case p.list:
			value = fieldSQL(p.field, dialect)
		}
		projected.columns = append(projected.columns, value+" AS "+p.column)
		if p.order != "" {
			projected.columns = append(projected.columns, p.order+" AS "+p.orderColumn())
		}
	}
	for i, key := range ownerKeys {
		for j, alias := range facetOwnerAliases(i, len(key)) {
			projected.columns = append(projected.columns, qualified(dialect, schema.Name, key[j])+" AS "+alias)
		}
	}
	if len(ownerKeys) > 0 && scope.row.column != "" {
		owned := scope.over(dialect, schema)
		projected.columns = append(projected.columns, owned.row.expr+" AS __owner_tenant")
		owned.row.expr = names.base + ".__owner_tenant"
		projected.scope = owned
	}
	return projected, nil
}

// facetBase selects the base rows: projected of every row filterWhere holds, to
// cfg's bound.
func facetBase(schema *filter.ResourceSchema, dialect Dialect, projected facetProjection, filterWhere string, plans []facetPlan, cfg facetConfig) string {
	from := cfg.from
	if from == "" {
		from = dialect.QuoteIdent(schema.Name)
	}
	base := "SELECT " + strings.Join(projected.columns, ", ") + " FROM " + from + " WHERE " + filterWhere + boundedRows(cfg.maxRows)
	lists := func(p facetPlan) bool { return p.list }
	if !slices.ContainsFunc(plans, lists) {
		return base
	}
	// A row identity, so an element repeated in one row counts it once. It
	// numbers the rows the bound left: a window reads its input whole.
	numbered := "SELECT matched.*, ROW_NUMBER() OVER () AS __row FROM (" + base + ") AS matched"
	return numbered
}

// boundOnce is bind, whose first placeholder every later call returns: the
// tenant is bound after the range bounds, and every relation branch reads it.
func boundOnce(bind func(any) string) func(any) string {
	placeholder := ""
	once := func(v any) string {
		if placeholder == "" {
			placeholder = bind(v)
		}
		return placeholder
	}
	return once
}

// aggregatedPast is the branch of a population past the bound most, one row
// that names no facet and comes first (ScanFacetUnion).
func aggregatedPast(most int64, base string) string {
	branch := "SELECT CAST(NULL AS TEXT), CAST(NULL AS TEXT), c, -1, 0 FROM (SELECT COUNT(*) AS c FROM " +
		base + ") AS aggregated WHERE c > " + strconv.FormatInt(most, 10)
	return branch
}

// facetBranches renders the facets' branches over the base rows, each facet
// with its ordinal among them.
type facetBranches struct {
	schema  *filter.ResourceSchema
	dialect Dialect
	names   facetNames
	scope   relationScope
	related relatedPolicies
	state   *buildState
	// bindTenant binds the scope's tenant, once (boundOnce).
	bindTenant func(any) string
}

// branch is p's buckets as the statement's rows: facet_field, facet_key,
// facet_count, facet_ord and facet_rank.
func (b facetBranches) branch(ordinal string, p facetPlan) (string, error) {
	named := "SELECT '" + escapeSQLString(p.req.Field) + "' AS facet_field, "
	if p.field.Relation == nil && p.cfg.Type != filter.FacetTerms {
		branch := named + b.ranges(ordinal, p)
		return branch, nil
	}
	var buckets facetBuckets
	switch {
	case p.list:
		buckets = b.elements(ordinal, p)
	case p.field.Relation != nil:
		related, err := b.targets(p)
		if err != nil {
			err = fmt.Errorf("BuildFacetQuery: field %q: %w", p.req.Field, err)
			return "", err
		}
		buckets = related
	default:
		buckets = b.values(p)
	}
	branch := named + buckets.top(b.dialect, ordinal, p.req.termsLimit(p.cfg))
	return branch, nil
}

// facetBuckets is a terms or relation facet's buckets, one row each.
type facetBuckets struct {
	// key is the bucket's key as the buckets' own ORDER BY names it:
	// PostgreSQL's cannot collate an output alias.
	key string
	// terms follow the key: c, its count, and where the key's text does not
	// order the values, o, which does.
	terms string
	// from is what the buckets are counted over, and their GROUP BY.
	from    string
	ordered bool
}

// top is the first limit of the buckets, by count and then by value, ranked.
func (f facetBuckets) top(d Dialect, ordinal string, limit int) string {
	tieOrder := ""
	if f.ordered {
		tieOrder = "o, "
	}
	counted := "SELECT " + f.key + " AS k, " + f.terms + " FROM " + f.from +
		" ORDER BY c DESC, " + tieOrder + d.CodePointOrder(f.key) + " LIMIT " + strconv.Itoa(limit)
	ranked := "k AS facet_key, c AS facet_count, " + ordinal + " AS facet_ord, " +
		"ROW_NUMBER() OVER (ORDER BY c DESC, " + tieOrder + d.CodePointOrder("k") + ") AS facet_rank FROM (" + counted + ") s" + ordinal
	return ranked
}

// values are the buckets of a scalar field's values.
func (b facetBranches) values(p facetPlan) facetBuckets {
	order := p.grouped.order(p.column)
	if p.order != "" {
		order = "MIN(" + p.orderColumn() + ")"
	}
	buckets := facetBuckets{
		key:     p.grouped.key(p.column),
		terms:   "COUNT(*) AS c",
		from:    b.names.base + " WHERE " + p.column + " IS NOT NULL GROUP BY " + p.column,
		ordered: order != "",
	}
	if buckets.ordered {
		buckets.terms += ", " + order + " AS o"
	}
	return buckets
}

// elements are the buckets of an array's elements, each counted once a row.
func (b facetBranches) elements(ordinal string, p facetPlan) facetBuckets {
	source := listSource(p.field, b.names.base+"."+p.column)
	elem := b.dialect.scalarElement(source, facetElementAlias)
	grouped := groupingOf(elem, b.dialect)
	order, each := grouped.order("k"), ""
	if grouped.field == nil {
		each = facetValueOrder(elem, b.dialect)
	}
	terms := "COUNT(*) AS c"
	switch {
	case each != "":
		// Two elements of a row that name one key are one row.
		terms = "COUNT(DISTINCT __row) AS c, MIN(v) AS o"
	case order != "":
		terms += ", " + order + " AS o"
	}

	rows := "SELECT DISTINCT " + b.names.base + ".__row, " + grouped.row + " AS k"
	if each != "" {
		rows += ", " + each + " AS v"
	}
	from, isElement := b.dialect.elementRows(source, facetElementAlias)
	rows += " FROM " + b.names.base + ", " + from + " WHERE "
	if isElement != "" {
		rows += isElement + " AND "
	}
	rows += FieldExpr(b.dialect, elem) + " IS NOT NULL"

	alias := "e" + ordinal
	buckets := facetBuckets{
		key:     grouped.key("k"),
		terms:   terms,
		from:    "(" + rows + ") " + alias + " GROUP BY " + alias + ".k",
		ordered: order != "" || each != "",
	}
	return buckets
}

// targets are the buckets of a relation's targets, each counted once an owner.
func (b facetBranches) targets(p facetPlan) (facetBuckets, error) {
	rel, junction := p.field.Relation, b.names.junction
	hints := PairHints(b.dialect, rel)
	ownerColumns := rel.OwnerColumns()
	owned := make([]string, len(p.owner))
	for i, alias := range p.owner {
		// The base rows project the owner's key column under alias.
		source := core.KeyColumn{Table: rel.JoinTable, Column: rel.SourceColumns[i], Expr: qualified(b.dialect, junction, rel.SourceColumns[i])}
		owner := core.KeyColumn{Table: b.schema.Name, Column: ownerColumns[i], Expr: b.names.base + "." + alias}
		term, err := equated(b.dialect, source, owner, rel.SourceTypes[i])
		if err != nil {
			return facetBuckets{}, err
		}
		owned[i] = hints.PairTerm(rel, i, term)
	}
	joined, err := relatedJoin(b.dialect, rel, junction, b.names.target)
	if err != nil {
		return facetBuckets{}, err
	}
	scoped, err := relatedScope(p.field, b.dialect, b.scope, b.related, b.state, b.bindTenant, junction, b.names.target, b.names.base)
	if err != nil {
		return facetBuckets{}, err
	}
	from := b.names.base + b.dialect.drivingJoin() + b.dialect.QuoteIdent(rel.JoinTable) + " " + junction +
		" ON " + strings.Join(owned, " AND ") + joined + scoped + pairKeyHeld(b.dialect, rel, junction) +
		" GROUP BY " + strings.Join(relationKeyColumns(rel, b.dialect, junction), ", ")

	shown := shownKey(rel, b.scope)
	order := relationValueOrder(rel, b.dialect, junction, shown)
	buckets := facetBuckets{
		// As TEXT, so that the branches' keys are of one type.
		key: relationKeyExpr(rel, b.dialect, junction, shown),
		// Owners, not junction rows: two rows pairing one owner with one target
		// (typed edges) count the owner once.
		terms:   "COUNT(DISTINCT " + facetOwnerCount(p.owner, b.dialect, b.names.base) + ") AS c",
		from:    from,
		ordered: order != "",
	}
	if buckets.ordered {
		buckets.terms += ", MIN(" + order + ") AS o"
	}
	return buckets, nil
}

// ranges is a range facet's branch: the buckets its base column names, ranked
// as declared.
func (b facetBranches) ranges(ordinal string, p facetPlan) string {
	var rank strings.Builder
	for i, r := range p.cfg.Ranges {
		rank.WriteString(" WHEN '" + escapeSQLString(r.Key) + "' THEN " + strconv.Itoa(i))
	}
	branch := p.column + " AS facet_key, COUNT(*) AS facet_count, " + ordinal + " AS facet_ord, CASE " + p.column + rank.String() +
		" END AS facet_rank FROM " + b.names.base + " WHERE " + p.column + " IS NOT NULL GROUP BY " + p.column
	return branch
}
