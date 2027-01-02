package filtersql

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/quarryerr"
)

// DefaultListLimit is the default page size when no limit is specified.
const DefaultListLimit = 50

// MaxListLimit is the maximum allowed page size.
const MaxListLimit = 1000

// ListQuery builds a complete SQL fragment for list endpoints.
type ListQuery struct {
	filterSchema *filter.ResourceSchema
	sortSchema   *filter.SortSchema
	searchSchema *filter.SearchSchema
	dialect      Dialect
	filterConfig *core.ParserConfig
	// keys are the schema's PrimaryKey columns, in key order: every keyset
	// ends with each one its sort does not order by.
	keys []filter.CursorKey
}

// NewListQuery creates a ListQuery builder for filterSchema's rows. The
// schema declares its key (PrimaryKey), whose columns are unique together
// among the rows, which ends every keyset so pages neither skip nor repeat
// rows. Each key column must be the typed column a field of sortSchema, the
// schema's Fields or its SystemFields reads, whatever that field's JSON name;
// a schema without a key, or with a key column that is repeated, computed,
// untyped, an interval (core.ErrIntervalKey), of a type dialect does not
// order as the other dialects do (CheckKeys, ErrUnsupportedDialect) or no
// field's, is an error.
func NewListQuery(filterSchema *filter.ResourceSchema, sortSchema *filter.SortSchema, dialect Dialect) (*ListQuery, error) {
	if filterSchema == nil {
		err := errors.New("filter: a list query needs a filter schema")
		return nil, err
	}
	keys, err := listKeys(filterSchema, sortSchema)
	if err == nil && dialect != nil {
		err = checkKeyTypes(dialect, keys)
	}
	if err != nil {
		err = fmt.Errorf("filter: list of %s: %w", filterSchema.Name, err)
		return nil, err
	}
	query := &ListQuery{filterSchema: filterSchema, sortSchema: sortSchema, dialect: dialect, keys: keys}
	return query, nil
}

// CheckKeys refuses schema's key (PrimaryKey) when d does not order one of
// its columns' values as the other dialects do (Dialect.checkKeyType),
// naming the column and wrapping ErrUnsupportedDialect, as well as a key
// NewListQuery refuses for any dialect: a resource checks its key when it
// is built, so a provider's refusal comes before any request. NewListQuery
// refuses the same keys. CockroachDB's dialect refuses an inet or cidr key,
// which CockroachDB orders by family and prefix length before the network
// address.
func CheckKeys(schema *filter.ResourceSchema, d Dialect) error {
	keys, err := listKeys(schema, nil)
	if err != nil {
		return err
	}
	err = checkKeyTypes(d, keys)
	return err
}

// checkKeyTypes refuses the first of keys whose type d does not order as
// the other dialects do.
func checkKeyTypes(d Dialect, keys []filter.CursorKey) error {
	for _, k := range keys {
		err := d.checkKeyType(k.DataType)
		if err != nil {
			err = fmt.Errorf("key column %q: %w", k.Name, err)
			return err
		}
	}
	return nil
}

// listKeys resolves the schema's key columns to the typed cursor keys that
// end every keyset, in key order.
func listKeys(fs *filter.ResourceSchema, ss *filter.SortSchema) ([]filter.CursorKey, error) {
	if len(fs.PrimaryKey) == 0 {
		err := errors.New("the schema declares no key (ResourceSchema.PrimaryKey)")
		return nil, err
	}
	keys := make([]filter.CursorKey, len(fs.PrimaryKey))
	for i, column := range fs.PrimaryKey {
		if slices.Contains(fs.PrimaryKey[:i], column) {
			err := fmt.Errorf("key column %q is listed twice", column)
			return nil, err
		}
		key, err := listKey(fs, ss, column)
		if err != nil {
			return nil, err
		}
		keys[i] = key
	}
	return keys, nil
}

// listKey resolves one key column to its typed cursor key: the sort field
// that reads the column, else the request or system field that does.
func listKey(fs *filter.ResourceSchema, ss *filter.SortSchema, column string) (filter.CursorKey, error) {
	if column == "" {
		err := errors.New("the schema declares an empty key column (ResourceSchema.PrimaryKey)")
		return filter.CursorKey{}, err
	}
	key := filter.CursorKey{Name: column, Column: column}
	sf := sortFieldByColumn(ss, column)
	ff, declared := fs.FieldByColumn(column)
	if !declared {
		ff = fs.SystemFields[column]
	}
	switch {
	case sf != nil:
		key.Table, key.Expr, key.DataType = sf.Table, sf.Expr, sf.DataType
		key.NumberKind, key.Enum, key.Nullable = sf.NumberKind, sf.Enum, sf.Nullable
	case ff != nil:
		key.Table, key.Expr, key.DataType = ff.Table, ff.Expr, ff.DataType
		key.NumberKind, key.Enum = ff.NumberKind, ff.Enum
	default:
		err := fmt.Errorf("key column %q is no sort, filter or system field's", column)
		return filter.CursorKey{}, err
	}
	if key.DataType == "" {
		err := fmt.Errorf("key %q declares no type", column)
		return filter.CursorKey{}, err
	}
	if key.DataType == core.FieldTypeInterval {
		err := fmt.Errorf("key %q is interval: %w", column, core.ErrIntervalKey)
		return filter.CursorKey{}, err
	}
	if fs.Computes(column) {
		err := fmt.Errorf("key %q is computed; a keyset reads its key from a column", column)
		return filter.CursorKey{}, err
	}
	return key, nil
}

// sortFieldByColumn is the sort field of ss that reads column itself, no
// path into it, as filter.ResourceSchema.FieldByColumn finds a request field;
// nil for none.
func sortFieldByColumn(ss *filter.SortSchema, column string) *filter.SortFieldSchema {
	if ss == nil {
		return nil
	}
	var found *filter.SortFieldSchema
	foundName := ""
	for name, f := range ss.Fields {
		reads := f.Path == nil && f.RowColumn() == column
		if !reads {
			continue
		}
		if found == nil || name < foundName {
			found, foundName = f, name
		}
	}
	return found
}

// WithFilterConfig sets custom filter parsing config.
func (lq *ListQuery) WithFilterConfig(config *core.ParserConfig) *ListQuery {
	lq.filterConfig = config
	return lq
}

// WithSearchSchema sets the search schema. When set, a [ListSearch] query
// composes the dialect's search predicate, ANDed with the filter: each
// field matched by substring as `$ilike` matches, or under a schema with a
// Language the fields' text search vector (to_tsvector @@ plainto_tsquery)
// on PostgreSQL and CockroachDB, which SQLite refuses (SearchesLanguage).
// Search is WHERE-only — it never reorders results, so keyset (cursor)
// pagination stays stable on the configured sort.
func (lq *ListQuery) WithSearchSchema(schema *filter.SearchSchema) *ListQuery {
	lq.searchSchema = schema
	return lq
}

// ListOption configures a single Build call.
type ListOption func(*listConfig)

type listConfig struct {
	filterJSON string
	filterAST  *filter.FilterAST
	sortParam  string
	sortResult *filter.SortResult
	cursor     string
	offset     int
	limit      int
	maxLimit   int
	policy     *filter.PolicyConstraints
	now        time.Time
	total      filter.Total
	countUpTo  int64
	// maxAggregated is ListMaxAggregatedRows' bound, where the option set one.
	maxAggregated    int64
	boundsAggregated bool
	facetFields      []string
	grouping         *filter.Grouping
	searchQuery      string
	startParam       int
	scope            relationScope
	related          relatedPolicies
	readBack         []string
}

// ListFilter sets the JSON filter string.
func ListFilter(filterJSON string) ListOption {
	listOption := func(c *listConfig) { c.filterJSON = filterJSON }
	return listOption
}

// ListFilterAST sets a pre-parsed filter.FilterAST.
func ListFilterAST(ast *filter.FilterAST) ListOption {
	filterAST := func(c *listConfig) { c.filterAST = ast }
	return filterAST
}

// ListSort sets the sort parameter string.
func ListSort(sortParam string) ListOption {
	sort := func(c *listConfig) { c.sortParam = sortParam }
	return sort
}

// ListSortResult sets a pre-parsed filter.SortResult.
func ListSortResult(sr *filter.SortResult) ListOption {
	sortResult := func(c *listConfig) { c.sortResult = sr }
	return sortResult
}

// ListCursor sets the opaque cursor string.
func ListCursor(cursor string) ListOption {
	listOption := func(c *listConfig) { c.cursor = cursor }
	return listOption
}

// ListReadBack says whoever runs the list reads a row back by its key, whose
// columns these are, to place a cursor too long for its row's sort values
// (filter.CursorPlan.ReadBack). A list that takes such a cursor reads the
// row its key names and resumes from it (ComposedList.Resume) before it is
// compiled. Without it, a page whose edge needs one is E2065.
func ListReadBack(columns ...string) ListOption {
	readBack := func(c *listConfig) { c.readBack = columns }
	return readBack
}

// ListOffset skips n rows of the list, in its sort's order, before the page.
// It excludes a cursor: each says where the page starts.
func ListOffset(n int) ListOption {
	listOption := func(c *listConfig) { c.offset = n }
	return listOption
}

// ListLimit sets the page size.
func ListLimit(limit int) ListOption {
	listOption := func(c *listConfig) { c.limit = limit }
	return listOption
}

// ListMaxLimit overrides the maximum allowed limit.
func ListMaxLimit(limit int) ListOption {
	maxLimit := func(c *listConfig) { c.maxLimit = limit }
	return maxLimit
}

// ListPolicy sets policy constraints.
func ListPolicy(pc *filter.PolicyConstraints) ListOption {
	policy := func(c *listConfig) { c.policy = pc }
	return policy
}

// ListNow resolves the relative-time tokens of the filter JSON, the policy
// and the related tables' policies against now: the instant the request
// was parsed at, so they agree with its filter. Without it, Build reads the
// parser clock once. A RelationScope.Now holds for the related policies.
func ListNow(now time.Time) ListOption {
	listOption := func(c *listConfig) { c.now = now }
	return listOption
}

// ListWithTotal asks for the population's total: CountSQL, and for
// filter.TotalEstimated on a dialect that estimates, EstimateSQL beside it.
func ListWithTotal(t filter.Total) ListOption {
	listOption := func(c *listConfig) { c.total = t }
	return listOption
}

// ListCountUpTo bounds the total's count at n: CountSQL reads at most n
// rows of the matched population, so a population of n rows or more counts
// n, and a count of a large population costs at most n rows. It needs a
// total (ListWithTotal). Under filter.TotalEstimated it bounds the count alone:
// EstimateSQL plans the whole population, which reads no row, and CountSQL
// is the bounded count a caller runs in the estimate's place. An n below 1
// is an error.
func ListCountUpTo(n int64) ListOption {
	listOption := func(c *listConfig) { c.countUpTo = n }
	return listOption
}

// ListMaxAggregatedRows bounds at n the matched rows the facets and the groups
// aggregate, each statement for itself. A statement reads at most n rows and
// one more, whatever the population, and a population of more than n is
// refused: scanning the statement's rows (ScanFacetUnion, GroupQuery.Scan) is
// quarryerr.CodeQueryTooExpensive, its details naming n, and never the counts
// of part of the population. An n below 1 is an error. Without the option the
// statements read every matched row.
func ListMaxAggregatedRows(n int64) ListOption {
	listOption := func(c *listConfig) { c.maxAggregated, c.boundsAggregated = n, true }
	return listOption
}

// ListFacets requests facet aggregation queries.
func ListFacets(fields ...string) ListOption {
	facets := func(c *listConfig) { c.facetFields = fields }
	return facets
}

// ListGroups groups the matched population and computes aggregates over
// each group (filter.ParseGrouping); nil groups nothing.
func ListGroups(g *filter.Grouping) ListOption {
	groups := func(c *listConfig) { c.grouping = g }
	return groups
}

// ListSearch sets the per-request full-text search query. The schema comes
// from the ListQuery ([ListQuery.WithSearchSchema]); an empty query or an
// unset schema is a no-op.
func ListSearch(query string) ListOption {
	search := func(c *listConfig) { c.searchQuery = query }
	return search
}

// ListRelationScope scopes the relations the filter, count and facets
// reach (RelationScope).
func ListRelationScope(s RelationScope) ListOption {
	scope := func(c *listConfig) { c.scope, c.related = s.tenancy(), s.policies() }
	return scope
}

// ListStartParam sets the starting parameter index offset. Use this when the
// SQL query has preceding parameters (e.g., SET clause args in an UPDATE).
// The filter's first placeholder will be startParam+1. A negative offset is
// an error from Build.
func ListStartParam(n int) ListOption {
	startParam := func(c *listConfig) { c.startParam = n }
	return startParam
}

// ListResult contains the composed SQL fragments.
type ListResult struct {
	// Fragment is WHERE … ORDER BY … LIMIT n [OFFSET m], appended to SELECT … FROM
	// <table>, the schema's Name. Where no index reads the page's rows as one
	// span in the walk's order, it also selects the rows whose key is among
	// the first page of each segment one does (pageSegments), so the page
	// reads a page per segment rather than every row before it, or every row
	// the filter selects.
	Fragment string
	// From is the page after its SELECT list: FROM <table> and Fragment, or,
	// where the page is read as segments whose scans read the rows
	// (Dialect.segmentsHoldRows), FROM the segments under the table's name, then
	// the order and the limit. It answers as Fragment does and reads each row
	// once, where Fragment finds a segment's row by its key again. It
	// reads the table's columns alone: a statement that joins another table,
	// selects an expression that reads more of the row (a system column, the
	// whole row) or locks the rows, which SQL takes from no UNION, appends
	// Fragment.
	From string
	// Where and OrderBy are the page's predicate and order alone, on every
	// dialect.
	Where   string
	OrderBy string
	// Args bind Fragment and Where.
	Args       []any
	FetchLimit int
	Limit      int
	// Offset is the rows the page skips (ListOffset), which Fragment does
	// and Where and OrderBy alone do not.
	Offset int
	Sort   *filter.SortResult
	// Cursor is the keyset plan for building the page from the fetched
	// rows: pass it with Limit to filter.NewPage.
	Cursor    filter.CursorPlan
	CountSQL  string
	CountArgs []any
	// EstimateSQL reads the planner's estimate of the population CountSQL
	// counts, the rows of the same WHERE bound to EstimateArgs, when the
	// list asks for filter.TotalEstimated and the dialect estimates
	// (Dialect.EstimateRows); empty otherwise.
	EstimateSQL  string
	EstimateArgs []any
	// Facets is the single CTE + UNION ALL facet query (see BuildFacetQuery)
	// when ListFacets was requested; scan its rows with ScanFacetUnion.
	Facets *filter.FacetQuery
	// Groups is the statement that groups the matched population when
	// ListGroups was requested; read its rows with GroupQuery.Scan.
	Groups *GroupQuery
}

// ComposedList is one list request over a ListQuery's rows, composed
// before any dialect is involved (Compose): the filter with the policy
// merged in, the effective keyset and the cursor's position on it, the
// clamped limit, the search query, and the count and facet requests, all at
// one instant. Compile renders it to SQL for a dialect; a backend that
// evaluates rows itself reads it through its accessors. It is read only:
// every list it describes is one Compose admitted.
type ComposedList struct {
	query *ListQuery
	// ast is the request's filter with the policy merged in; nil admits
	// every row.
	ast  *filter.FilterAST
	sort *filter.SortResult
	// keys are the effective keyset, its computed columns read through
	// their expressions.
	keys []filter.CursorKey
	// token is the decoded cursor, validated against keys; nil for a first
	// page.
	token  *filter.PageToken
	limit  int
	offset int
	search string
	total  filter.Total
	// countUpTo is the most rows the count reads (ListCountUpTo); 0 counts
	// every row.
	countUpTo int64
	// maxAggregated is the most rows the facets and the groups aggregate
	// (ListMaxAggregatedRows); 0 aggregates every row.
	maxAggregated int64
	facets        []string
	grouping      *filter.Grouping
	scope         RelationScope
	tenancy       relationScope
	related       relatedPolicies
	now           time.Time
	startParam    int
	// readBack are the key columns a cursor's row is read back by
	// (ListReadBack).
	readBack []string
}

// Filter is the request's filter with the policy merged in, as the page,
// count and facets select by it; nil admits every row.
func (c *ComposedList) Filter() *filter.FilterAST { return c.ast }

// Sort is the request's parsed sort; nil when the query has no sort schema.
func (c *ComposedList) Sort() *filter.SortResult { return c.sort }

// Keys is the effective keyset: the sort's fields, then the key columns it
// does not order by.
func (c *ComposedList) Keys() []filter.CursorKey {
	keys := slices.Clone(c.keys)
	return keys
}

// Cursor is the decoded cursor, validated against Keys: the page starts
// past its position, walking the keyset backward when its Reverse is set.
// Nil for a first page.
func (c *ComposedList) Cursor() *filter.PageToken { return c.token }

// Resume is c with its cursor's values whole (filter.CursorPlan.Resume),
// where it carries some cut short (filter.PageToken.Short), as Compile needs
// them. row is the token of the row the cursor's key names as it reads now
// (Plan's Token), nil for none.
func (c *ComposedList) Resume(row *filter.PageToken) (*ComposedList, error) {
	if !c.token.Short() {
		return c, nil
	}
	plan := c.Plan()
	token := plan.Resume(c.token, row)
	if token != nil {
		err := filter.ValidateCursor(token, c.keys)
		if err != nil {
			return nil, err
		}
	}
	positioned := *c
	positioned.token = token
	resumed := &positioned
	return resumed, nil
}

// After is c starting past the row of token (Plan's Token), as a cursor
// that carries it whole starts it: for a walk that keeps its position
// itself, whose rows' keys may be longer than a cursor holds
// (filter.EncodeCursor). Its page skips no offset.
func (c *ComposedList) After(token *filter.PageToken) (*ComposedList, error) {
	err := filter.ValidateCursor(token, c.keys)
	if err != nil {
		return nil, err
	}
	positioned := *c
	positioned.token = token
	positioned.offset = 0
	started := &positioned
	return started, nil
}

// Plan is the keyset plan that turns the fetched rows into a page
// (filter.NewPage).
func (c *ComposedList) Plan() filter.CursorPlan {
	plan := filter.CursorPlan{Keys: slices.Clone(c.keys), HasCursor: c.token != nil, Offset: c.offset, ReadBack: c.readBack}
	if c.token != nil {
		plan.Reverse = c.token.Reverse
	}
	return plan
}

// Limit is the page size, clamped to the query's maximum: a page fetches
// Limit+1 rows to tell whether another follows.
func (c *ComposedList) Limit() int { return c.limit }

// Offset is the rows the page skips; 0 skips none.
func (c *ComposedList) Offset() int { return c.offset }

// Search is the full-text search query, "" for none. It narrows the page,
// the count and the facets and never orders them.
func (c *ComposedList) Search() string { return c.search }

// SearchSchema is the query's search schema; nil when it has none.
func (c *ComposedList) SearchSchema() *filter.SearchSchema { return c.query.searchSchema }

// Count reports whether the request counts the matched population: the
// rows its filter and search select, with no cursor.
func (c *ComposedList) Count() bool {
	counts := c.total != filter.TotalNone
	return counts
}

// Total is how the request counts the matched population.
func (c *ComposedList) Total() filter.Total { return c.total }

// CountUpTo is the most rows the count reads (ListCountUpTo): a
// population of more counts this many. 0 counts every row.
func (c *ComposedList) CountUpTo() int64 { return c.countUpTo }

// CountAtLeast reports whether a count of n that CountSQL read stopped at
// its bound (ListCountUpTo), so the population holds n rows or more
// (filter.PageInfo.TotalCountAtLeast): a population of exactly the bound reads
// the same n as a larger one.
func (c *ComposedList) CountAtLeast(n int64) bool {
	atLeast := c.countUpTo > 0 && n >= c.countUpTo
	return atLeast
}

// Facets are the fields the request counts the matched population by.
func (c *ComposedList) Facets() []string {
	facets := slices.Clone(c.facets)
	return facets
}

// Grouping is what the request groups and aggregates the matched
// population by; nil for nothing.
func (c *ComposedList) Grouping() *filter.Grouping {
	grouping := c.grouping.Clone()
	return grouping
}

// RelationScope is how the filter, count, facets and includes reach related
// rows, its Now the list's instant.
func (c *ComposedList) RelationScope() RelationScope { return c.scope }

// Now is the instant the filter's, the policy's and the related policies'
// relative-time tokens resolved against.
func (c *ComposedList) Now() time.Time { return c.now }

// Schema is the filter schema of the rows the list reads.
func (c *ComposedList) Schema() *filter.ResourceSchema { return c.query.filterSchema }

// Build composes the request opts describe (Compose) and renders it for the
// query's dialect (Compile).
func (lq *ListQuery) Build(opts ...ListOption) (*ListResult, error) {
	c, err := lq.Compose(opts...)
	if err != nil {
		return nil, err
	}
	listResult, err := c.Compile(lq.dialect)
	return listResult, err
}

// Compose composes the request opts describe without a dialect: it clamps
// the limit, fixes the instant, parses the filter and merges the policy
// into it, parses the sort, derives the keyset, and decodes the cursor and
// validates it against the keyset. A request Compose refuses is refused
// whichever backend would run it.
func (lq *ListQuery) Compose(opts ...ListOption) (*ComposedList, error) {
	cfg := &listConfig{limit: DefaultListLimit, maxLimit: MaxListLimit}
	for _, opt := range opts {
		opt(cfg)
	}

	if cfg.limit <= 0 {
		cfg.limit = DefaultListLimit
	}
	if cfg.maxLimit <= 0 {
		cfg.maxLimit = MaxListLimit
	}
	if cfg.limit > cfg.maxLimit {
		cfg.limit = cfg.maxLimit
	}
	if !cfg.total.Known() {
		err := fmt.Errorf("composing a list: total %q is none of %q and %q", cfg.total, filter.TotalExact, filter.TotalEstimated)
		return nil, err
	}
	if cfg.countUpTo != 0 && (cfg.countUpTo < 1 || cfg.total == filter.TotalNone) {
		err := fmt.Errorf("composing a list: a count up to %d: the bound must be at least 1, on a total", cfg.countUpTo)
		return nil, err
	}

	if cfg.boundsAggregated && (cfg.maxAggregated < 1 || cfg.maxAggregated == math.MaxInt64) {
		err := fmt.Errorf("composing a list: at most %d aggregated rows: the bound must be at least 1 and below the greatest int64", cfg.maxAggregated)
		return nil, err
	}

	if cfg.offset < 0 {
		err := fmt.Errorf("composing a list: offset %d is negative", cfg.offset)
		return nil, err
	}
	if cfg.offset > 0 && cfg.cursor != "" {
		err := fmt.Errorf("composing a list: a cursor and an offset both say where the page starts")
		return nil, err
	}

	now := cfg.now
	if now.IsZero() {
		now = lq.filterConfig.Now()
	}
	related := cfg.related.at(now)
	ast := cfg.filterAST
	if ast == nil && cfg.filterJSON != "" {
		parsed, err := filter.NewFilterParser(lq.filterSchema, lq.filterConfig).At(now).Parse(cfg.filterJSON)
		if err != nil {
			return nil, err
		}
		ast = parsed
	}
	if cfg.policy != nil && !cfg.policy.IsEmpty() {
		merged, err := filter.ApplyPolicyConstraintsAnchored(lq.filterSchema, ast, cfg.policy, now)
		if err != nil {
			return nil, err
		}
		ast = merged
	}
	// The offset, the relation scope and the search term are checked with
	// the filter, before the sort and the cursor are read, so a list that
	// misstates one fails on it first whichever backend runs it.
	err := dialect.CheckStartParam(cfg.startParam)
	if err != nil {
		return nil, err
	}
	err = cfg.scope.check()
	if err != nil {
		return nil, err
	}
	if lq.searchSchema != nil && cfg.searchQuery != "" {
		err = filter.CheckSearchQuery(lq.searchSchema, cfg.searchQuery, lq.filterConfig)
		if err != nil {
			return nil, err
		}
	}

	sortResult := cfg.sortResult
	if sortResult == nil && lq.sortSchema != nil {
		sortResult, err = filter.ParseSort(lq.sortSchema, cfg.sortParam)
		if err != nil {
			return nil, err
		}
	}
	keys, err := lq.cursorKeys(sortResult)
	if err != nil {
		return nil, err
	}
	// The sort keys read computed columns as the filter does.
	exprs := columnExprs(lq.filterSchema.ComputedSQL())
	for i, k := range keys {
		keys[i] = exprs.key(k)
	}

	c := &ComposedList{
		query: lq, ast: ast, sort: sortResult, keys: keys, limit: cfg.limit, offset: cfg.offset,
		search: cfg.searchQuery, total: cfg.total, countUpTo: cfg.countUpTo, maxAggregated: cfg.maxAggregated, facets: slices.Clone(cfg.facetFields),
		grouping: cfg.grouping.Clone(), tenancy: cfg.scope, related: related, now: now, startParam: cfg.startParam,
		readBack: cfg.readBack,
	}
	c.scope = RelationScope{Tenant: cfg.scope.tenant, RowTenant: cfg.scope.row.column, Unscoped: cfg.scope.unscoped, Related: related.byTable, Now: related.now}
	if cfg.cursor != "" {
		token, err := filter.DecodeCursor(cfg.cursor)
		if err != nil {
			return nil, err
		}
		plan := filter.CursorPlan{Keys: keys, ReadBack: cfg.readBack}
		err = plan.Validate(token)
		if err != nil {
			return nil, err
		}
		c.token = token
	}
	return c, nil
}

// Placement is where an application's statement puts a predicate
// (ComposedList.Predicate). The zero value is a statement that reads the
// table by its name and binds nothing before the predicate.
type Placement struct {
	// StartParam is how many parameters the statement binds before the
	// predicate's (WithStartParam): under 2 the first is $3, or ?3.
	StartParam int
	// Alias is the name the statement reads the table by (WithTableAlias).
	Alias string
}

// Predicate compiles what every row of c satisfies, the filter with the
// policy ANDed into it, for a statement of the application's own: a WHERE
// condition and its arguments, without the search, the cursor's seek, the
// order or the limit. It reaches related rows as c does (ListRelationScope),
// and is 1=1 when c filters nothing.
func (c *ComposedList) Predicate(d Dialect, at Placement) (*filter.SQLResult, error) {
	lq := c.query
	if d == nil {
		err := fmt.Errorf("filter: predicate of %s: no dialect to compile for", lq.filterSchema.Name)
		return nil, err
	}
	predicate, err := c.predicate(d, at, lq.filterSchema.ComputedSQL())
	return predicate, err
}

// predicate is Predicate with the schema's computed columns read.
func (c *ComposedList) predicate(d Dialect, at Placement, exprs columnExprs) (*filter.SQLResult, error) {
	schema := c.query.filterSchema
	builder := &SQLBuilder{schema: schema, dialect: d, startParam: at.StartParam, alias: at.Alias, scope: c.tenancy.over(d, schema), related: c.related}
	predicate, err := builder.build(c.ast, exprs)
	return predicate, err
}

// Compile renders c for dialect d: the page's fragment (WHERE … ORDER BY …
// LIMIT Limit+1) and its arguments, and the count and facet statements over
// the matched population. The schema's computed columns (Expr) are SQL of
// the provider the schema was built for, which d must be.
func (c *ComposedList) Compile(d Dialect) (*ListResult, error) {
	lq := c.query
	if d == nil {
		err := fmt.Errorf("filter: list of %s: no dialect to compile for", lq.filterSchema.Name)
		return nil, err
	}
	if c.token.Short() {
		err := quarryerr.NewError(quarryerr.CodeInvalidCursor, "the cursor names a row whose sort values are read back from it, which a compiled list does not do")
		return nil, err
	}
	// The search fields read computed columns as the filter does; the
	// builder resolves its own.
	exprs := lq.filterSchema.ComputedSQL()
	search := columnExprs(exprs).search(lq.searchSchema)
	filterSQL, err := c.predicate(d, Placement{StartParam: c.startParam}, exprs)
	if err != nil {
		return nil, err
	}

	keys := c.keys
	plan := c.Plan()
	args := make([]any, len(filterSQL.Args))
	copy(args, filterSQL.Args)
	paramIdx := c.startParam + filterSQL.ParamCount

	whereParts := []string{filterSQL.Where}
	// matched selects the matched population, the filter and the search: a
	// segment's rows (pageSegments) are among them.
	matched := []string{filterSQL.Where}

	var bounds *seekBounds
	if c.token != nil {
		var b seekBounds
		b, err = bindSeek(d, keys, c.token, func(v any) string {
			paramIdx++
			args = append(args, v)
			bind := d.Placeholder(paramIdx)
			return bind
		})
		if err != nil {
			return nil, err
		}
		bounds = &b
		whereParts = append(whereParts, seekFrom(d, keys, c.token.Reverse, b))
	}

	// Search — WHERE-only, ANDed after filter + cursor. Never reorders the
	// result, so keyset pagination stays stable on the configured sort.
	if search != nil && c.search != "" {
		sc, searchErr := buildSearchCondition(search, d, c.search, paramIdx)
		if searchErr != nil {
			return nil, searchErr
		}
		if sc != nil {
			whereParts = append(whereParts, sc.Where)
			matched = append(matched, sc.Where)
			args = append(args, sc.Args...)
			// paramIdx is not read past this point — search is the last
			// param consumer — so no increment is needed here.
		}
	}

	var where string
	if len(whereParts) == 1 {
		where = whereParts[0]
	} else {
		where = "(" + strings.Join(whereParts, " AND ") + ")"
	}

	// ORDER BY derives from the effective keyset so the tie-breaker
	// participates and matches the seek predicate exactly; a backward seek
	// walks it inverted.
	orderBy := OrderByKeys(d, keys, plan.Reverse)

	fetchLimit := c.limit + 1

	// Written rather than bound, though each value is then a statement to
	// prepare: PostgreSQL costs a generic plan as if a bound offset skipped a
	// tenth of the rows, so a few deep pages would leave a connection's shallow
	// ones a plan made for reading far more.
	limits := fmt.Sprintf("LIMIT %d", fetchLimit)
	if c.offset > 0 {
		limits += fmt.Sprintf(" OFFSET %d", c.offset)
	}
	order := limits
	if orderBy != "" {
		order = orderBy + " " + limits
	}
	table := lq.filterSchema.Name
	fragment := "WHERE " + where + " " + order

	segments, err := pageSegments(d, table, keys, matched, plan.Reverse, bounds)
	if err != nil {
		return nil, err
	}
	// The page is among the first offset+fetchLimit rows of the walk, so each
	// segment reads that many.
	candidates := c.offset + fetchLimit
	if len(segments) > 0 {
		// The fragment keeps Where whole, so that every argument is read: a
		// segment none of whose rows follows the boundary is left out.
		members := segmentMembers(d, table, keys, lq.keys, segments, plan.Reverse, candidates)
		fragment = "WHERE " + strings.Join(append(slices.Clone(whereParts), members), " AND ") + " " + order
	}
	from := "FROM " + d.QuoteIdent(table) + " " + fragment
	if len(segments) > 0 && d.segmentsHoldRows() {
		from = segmentRows(d, table, keys, segments, plan.Reverse, candidates) + " " + limits
	}

	result := &ListResult{
		Fragment:   fragment,
		From:       from,
		Where:      where,
		OrderBy:    orderBy,
		Args:       args,
		FetchLimit: fetchLimit,
		Limit:      c.limit,
		Offset:     c.offset,
		Sort:       c.sort,
		Cursor:     plan,
	}

	// The matched population — filter plus search, no cursor — is what the
	// total and the facet counts describe. These are standalone queries
	// with their own arguments, independent of the main fragment's offset.
	population := filterSQL
	if c.startParam != 0 && (c.Count() || len(c.facets) > 0 || c.grouping != nil) {
		population, err = c.predicate(d, Placement{}, exprs)
		if err != nil {
			return nil, err
		}
	}
	popWhere, popArgs, err := andSearch(search, d, population.Where, population.Args, 0, c.search)
	if err != nil {
		return nil, err
	}

	if c.Count() {
		// Relation predicates are correlated EXISTS, so no join multiplies
		// owner rows and a plain COUNT(*) is exact.
		population := d.QuoteIdent(lq.filterSchema.Name) + " WHERE " + popWhere
		result.CountSQL = "SELECT COUNT(*) FROM " + population
		if c.countUpTo > 0 {
			// The derived table stops reading at the bound, where a
			// COUNT(*) of the population would read every row it matches.
			result.CountSQL = fmt.Sprintf("SELECT COUNT(*) FROM (SELECT 1 FROM %s LIMIT %d) AS bounded", population, c.countUpTo)
		}
		result.CountArgs = slices.Clone(popArgs)
		// The estimate reads the rows' plan, not the count's: a COUNT(*)
		// plan's top node is its aggregate, whose estimate is one row.
		estimate, estimates := d.EstimateRows("SELECT 1 FROM " + population)
		if c.total == filter.TotalEstimated && estimates {
			result.EstimateSQL = estimate
			result.EstimateArgs = slices.Clone(popArgs)
		}
	}

	if len(c.facets) > 0 {
		reqs := make([]FacetRequest, len(c.facets))
		for i, f := range c.facets {
			reqs[i] = FacetRequest{Field: f}
		}
		fq, err := buildFacetQuery(lq.filterSchema, d, popWhere, popArgs, reqs, facetConfig{scope: c.tenancy, related: c.related, maxRows: c.maxAggregated})
		if err != nil {
			return nil, err
		}
		result.Facets = &fq
	}

	if c.grouping != nil {
		groups, err := buildGroupQuery(lq.filterSchema, d, popWhere, popArgs, c.grouping, c.maxAggregated)
		if err != nil {
			return nil, err
		}
		result.Groups = groups
	}

	return result, nil
}

// cursorKeys derives the effective keyset: the parsed sort fields followed
// by the key columns it does not order by.
func (lq *ListQuery) cursorKeys(sort *filter.SortResult) ([]filter.CursorKey, error) {
	keys := filter.Keyset(sort, lq.keys...)
	for _, k := range keys {
		if k.Column == "" {
			err := quarryerr.NewError(quarryerr.CodeSortFieldNotAllowed, fmt.Sprintf("sort field '%s' is computed and cannot be used with cursor pagination", k.Name),
				quarryerr.WithField(k.Name))
			return nil, err
		}
	}
	return keys, nil
}
