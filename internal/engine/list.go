package engine

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/quarryerr"
)

// ListRequest is a list request validated against its resource.
type ListRequest struct {
	filter   *filter.ParsedFilter
	sort     *filter.SortResult
	cursor   string
	offset   int
	pageSize int
	// grouping is what the request groups and aggregates by, nil for none.
	grouping *filter.Grouping
	// noRows is a request for no rows, only its facets, groups and total
	// (NoRows); pageSize stays the default the list composes with.
	noRows bool
	total  filter.Total
	// countUpTo is the most rows a count of the request reads: the
	// resource's TotalsUpTo for a request its parsers read, or Count's
	// UpTo; 0 counts every row.
	countUpTo      int64
	includeDeleted bool
	search         string
	facets         []string
	include        []string
	// fields are the response fields the mask names, none for a request
	// without a mask and for one of everyField.
	fields []string
	// members are the JSON members fields encode as (FieldMembers).
	members []string
	// everyField is a request whose mask is filter.EveryField (EveryField).
	everyField bool
	// expand are the relations whose related rows the page carries
	// (Expand).
	expand []listExpansion
	// now is the instant the request was parsed at: its filter's
	// relative-time tokens resolved against it, and BuildList resolves its
	// policy's, the related tables' policies' and its includes' against it.
	now time.Time
	// schema is the filter schema of the resource that parsed the request.
	schema *filter.ResourceSchema
	// maskable are the fields that resource's field masks may name.
	maskable map[string]maskField
}

// Grouping is what the request groups and aggregates the matched rows by
// (group_by, aggregate, group_sort, group_limit); nil for nothing.
func (req *ListRequest) Grouping() *filter.Grouping {
	grouping := req.grouping.Clone()
	return grouping
}

// Filter is the JSON filter parameter ANDed with the flat field parameters.
func (req *ListRequest) Filter() *filter.ParsedFilter { return req.filter }

// WithFilter returns a copy of the request filtered by f instead.
func (req *ListRequest) WithFilter(f *filter.ParsedFilter) (*ListRequest, error) {
	if f != nil && !f.ParsedFor(req.schema) {
		err := fmt.Errorf("quarry: %s: list request filter: %w", req.schema.Name, ErrForeign)
		return nil, err
	}
	out := *req
	out.filter = f
	listRequest := &out
	return listRequest, nil
}

// WithFields returns a copy of the request under the field mask names instead.
func (req *ListRequest) WithFields(names ...string) (*ListRequest, error) {
	if req.noRows && len(names) > 0 {
		err := listParamError(filter.ParamFields, "a field mask shapes rows, and the request asks for none")
		return nil, err
	}
	masked := new(*req)
	err := masked.mask(names)
	if err != nil {
		return nil, err
	}
	return masked, nil
}

// Sort is the requested order; nil orders by the key.
func (req *ListRequest) Sort() *filter.SortResult {
	if req.sort == nil {
		return nil
	}
	sort := &filter.SortResult{Fields: slices.Clone(req.sort.Fields)}
	return sort
}

// Cursor is the opaque cursor the request resumes after.
func (req *ListRequest) Cursor() string { return req.cursor }

// Offset is the rows the page skips; 0 skips none.
func (req *ListRequest) Offset() int { return req.offset }

// PageSize is the page size.
func (req *ListRequest) PageSize() int {
	if req.noRows {
		return 0
	}
	return req.pageSize
}

// NoRows reports whether the request asks for no rows.
func (req *ListRequest) NoRows() bool { return req.noRows }

// SetPageSize sets req's page size, unclamped: the root's Query.First reads
// one row.
func SetPageSize(req *ListRequest, size int) {
	req.pageSize = size
}

// RowsAlone leaves req's includes and expansions out: the root's Query.First
// and Query.All return no related row.
func RowsAlone(req *ListRequest) {
	req.include, req.expand = nil, nil
}

// ContinueList turns req into the request for the page after cursor, read
// at now: the root's Query.All walks pages this way, its filter fixed. The
// cursor says where the page starts, so a first page's offset goes.
func ContinueList(req *ListRequest, cursor string, now time.Time) {
	req.cursor = cursor
	req.offset = 0
	req.now = now
}

// Total is how the request asks for the matched population's size.
func (req *ListRequest) Total() filter.Total { return req.total }

// IncludeDeleted reports whether the request asks for soft-deleted rows too.
func (req *ListRequest) IncludeDeleted() bool { return req.includeDeleted }

// Search is the free-text search, trimmed; empty searches nothing.
func (req *ListRequest) Search() string { return req.search }

// Facets names facetable fields to count by.
func (req *ListRequest) Facets() []string {
	facets := slices.Clone(req.facets)
	return facets
}

// Include names relation fields whose IDs to project beside the page.
func (req *ListRequest) Include() []string {
	include := slices.Clone(req.include)
	return include
}

// Expand names the relations and paths whose related rows the page carries,
// each path after the shorter ones it runs through.
func (req *ListRequest) Expand() []string {
	paths := make([]string, len(req.expand))
	for i, e := range req.expand {
		paths[i] = e.path
	}
	return paths
}

// ExpandFields is the field mask of an expanded relation's or path's rows.
func (req *ListRequest) ExpandFields(path string) []string {
	i := expansionAt(req.expand, path)
	if i < 0 {
		return nil
	}
	expandFields := slices.Clone(req.expand[i].fields)
	return expandFields
}

// expansions are the request's expansions; none for a nil request.
func (req *ListRequest) expansions() []listExpansion {
	if req == nil {
		return nil
	}
	return req.expand
}

// Fields is the response field mask.
func (req *ListRequest) Fields() []string {
	fields := slices.Clone(req.fields)
	return fields
}

// FieldMembers is the field mask as the JSON members its fields encode as.
func (req *ListRequest) FieldMembers() []string {
	fieldMembers := slices.Clone(req.members)
	return fieldMembers
}

// EveryField reports whether the request asks for every field of the
// response by name (filter.EveryField).
func (req *ListRequest) EveryField() bool {
	return req.everyField
}

// ListInput is a list request in transport-neutral form.
type ListInput struct {
	// Filter is a filter document in the JSON grammar; empty filters nothing.
	Filter string
	// FilterMap is a filter document already decoded, ANDed with Filter.
	FilterMap map[string]any
	// ParsedFilter is a filter the resource parsed, ANDed with the others as
	// it is.
	ParsedFilter *filter.ParsedFilter
	// FieldFilters are flat filters, ANDed with Filter: a filterable field's
	// name, or the name with an operator suffix (rank_gte, tags_in), to its
	// values as text. Several values on an equality key match any of them.
	// Every key names a field; none is read as a list parameter.
	FieldFilters map[string][]string
	// Sort is the sort grammar: comma-separated fields, '-' for descending.
	Sort   string
	Cursor string
	// Offset skips that many rows of the list, in its sort's order, on a
	// resource that offers offset paging (OffsetPaging), up to its bound; 0
	// skips none. An offset on another resource, past the bound, negative or
	// beside a Cursor is E2067.
	Offset int
	// PageSize zero takes the resource's default; a size above its maximum is
	// clamped, and a negative one is E2067. PageBounds replaces the default
	// and may lower the maximum.
	PageSize int
	// NoRows asks for no rows, only the facets, the groups and the total,
	// and needs one of them (page_size=0 in a query or a body). A page
	// size, cursor, sort, include, field mask or expansion shapes rows, so
	// each is E2067 beside it, as is NoRows without facets, groups or a
	// total.
	NoRows bool
	// IncludeTotal asks for the matched population's size, counted
	// (filter.TotalExact) or estimated (filter.TotalEstimated); the zero
	// value asks for none, and another value is E2067, as is TotalExact
	// on a resource that answers estimated totals alone
	// (EstimatedTotalsOnly). A count reads at most the resource's
	// TotalsUpTo rows.
	IncludeTotal   filter.Total
	IncludeDeleted bool
	Search         string
	// Facets, Include, Fields and Expand are field names. Each name is
	// trimmed, and empty and repeated names are dropped.
	Facets  []string
	Include []string
	Fields  []string
	Expand  []string
	// GroupBy, Aggregate, GroupSort and GroupLimit group the matched rows
	// and aggregate each group's (filter.ParseGrouping), over fields the
	// resource declares groupable or aggregatable. GroupLimit 0 is the
	// resource's bound (MaxGroups).
	GroupBy    []string
	Aggregate  []string
	GroupSort  []string
	GroupLimit int
	// ExpandFields is the field mask of each expanded relation's rows, by
	// relation (`fields[relation]`): names of the related resource's
	// response fields, trimmed, empty and repeated ones dropped. Each
	// relation must be one Expand names.
	ExpandFields map[string][]string
}

// ListParseOption configures how one list request is read.
type ListParseOption func(*listParse)

// listParse is the bounds a list request is read under. maxPageSize is
// the least maximum in force, the resource's among them. pageSize is the
// least default the PageBounds read so far give, 0 for none: the resource's
// joins only after every option, so their order decides nothing. limits are
// the parser limits its filter and groups are held to. err is a
// bound the server misdeclared.
type listParse struct {
	pageSize, maxPageSize int
	limits                *core.ParserConfig
	err                   error
}

// PageBounds sets the page sizes of the request being read.
func PageBounds(def, max int) ListParseOption {
	pageBounds := func(p *listParse) {
		if def <= 0 || max < def {
			p.err = fmt.Errorf("PageBounds(%d, %d): the default must be positive and at most the maximum", def, max)
			return
		}
		p.maxPageSize = min(p.maxPageSize, max)
		if p.pageSize == 0 || def < p.pageSize {
			p.pageSize = def
		}
	}
	return pageBounds
}

// ServerLimits reads a list the server built (serverLimits). No option the
// root exports is this one: it gives it to Table.ParseServerList and to a
// Query alone, so no list read from a request takes it.
func ServerLimits() ListParseOption {
	server := func(p *listParse) { p.limits = serverLimits(p.limits) }
	return server
}

// serverLimits is cfg for a filter the server built, trusted as a policy's
// is: any number of values in a set, of conditions, of bytes and any cost.
// Its depth and its patterns' length, which the filter's shape and not its
// data decides, stay cfg's.
func serverLimits(cfg *core.ParserConfig) *core.ParserConfig {
	own := *cfg
	limits := &own
	limits.MaxArraySize = math.MaxInt
	limits.MaxConditions = math.MaxInt
	limits.MaxCost = math.MaxInt
	limits.MaxInputSize = 0
	return limits
}

// listParse is r's bounds under opts.
func (r *Core) listParse(opts []ListParseOption) (listParse, error) {
	parse := listParse{maxPageSize: r.maxPageSize, limits: r.Cfg}
	for _, opt := range opts {
		opt(&parse)
	}
	if parse.err != nil {
		err := fmt.Errorf("quarry: %s: %w", r.Table, parse.err)
		return listParse{}, err
	}
	if parse.pageSize == 0 {
		parse.pageSize = r.pageSize
	}
	parse.pageSize = min(parse.pageSize, parse.maxPageSize)
	return parse, nil
}

// ParseListInput validates a list request against its resource.
func (a *Resource) ParseListInput(in ListInput, opts ...ListParseOption) (*ListRequest, error) {
	r := a.Core
	now := r.Cfg.Now()
	req, err := r.parseListInputAt(in, now, opts...)
	return req, err
}

func (r *Core) parseListInputAt(in ListInput, now time.Time, opts ...ListParseOption) (*ListRequest, error) {
	parse, err := r.listParse(opts)
	if err != nil {
		return nil, err
	}
	req := &ListRequest{
		cursor: in.Cursor, pageSize: parse.pageSize,
		total: in.IncludeTotal, countUpTo: r.totals.upTo, includeDeleted: in.IncludeDeleted,
		now: now, schema: r.FilterSchema, maskable: r.maskable,
	}
	switch {
	case in.PageSize < 0:
		err = listParamError(filter.ParamPageSize, fmt.Sprintf("page_size must not be negative, got %d", in.PageSize))
		return nil, err
	case in.PageSize > 0:
		req.pageSize = min(in.PageSize, parse.maxPageSize)
	}
	if !in.IncludeTotal.Known() {
		err = listParamError(filter.ParamIncludeTotal, fmt.Sprintf("include_total must be %s or %s, got %q", filter.TotalExact, filter.TotalEstimated, in.IncludeTotal))
		return nil, err
	}
	if !r.totals.accepts(in.IncludeTotal) {
		err = listParamError(filter.ParamIncludeTotal, fmt.Sprintf("%s answers estimated totals alone: include_total must be %s, got %q", r.Table, filter.TotalEstimated, in.IncludeTotal))
		return nil, err
	}
	if in.NoRows {
		err = checkNoRows(in)
		if err != nil {
			return nil, err
		}
		req.noRows = true
	}
	req.offset, err = r.parseOffset(in)
	if err != nil {
		return nil, err
	}
	if req.includeDeleted && r.deleted == "" {
		err = listParamError(filter.ParamIncludeDeleted, r.Table+" has no deleted rows")
		return nil, err
	}
	req.search = strings.TrimSpace(in.Search)
	if req.search != "" && !r.searchable() {
		err = listParamError(filter.ParamSearch, r.Table+" has no search fields")
		return nil, err
	}
	if req.search != "" {
		err = filter.CheckSearchQuery(r.searchSchema, req.search, r.Cfg)
		if err != nil {
			return nil, err
		}
	}

	req.filter, err = r.parseListFilter(in, parse.limits, req.now)
	if err != nil {
		return nil, err
	}
	if in.Sort != "" {
		req.sort, err = filter.ParseSort(r.sortSchema, in.Sort)
		if err != nil {
			return nil, err
		}
	}
	req.include, err = filtersql.ParseIncludeNames(r.FilterSchema, in.Include)
	if err != nil {
		return nil, err
	}
	req.facets, err = listNames(in.Facets, r.facetName)
	if err != nil {
		return nil, err
	}
	err = req.mask(in.Fields)
	if err != nil {
		return nil, err
	}
	req.expand, err = r.parseExpand(in.Expand, in.ExpandFields, req.include, req.pageSize)
	if err != nil {
		return nil, err
	}
	req.grouping, err = r.parseGrouping(in, req.filter, parse.limits)
	if err != nil {
		return nil, err
	}
	return req, nil
}

// parseGrouping reads in's grouping members against r's schema and bounds,
// and refuses one that costs more than limits' MaxCost beside the filter.
func (r *Core) parseGrouping(in ListInput, filtered *filter.ParsedFilter, limits *core.ParserConfig) (*filter.Grouping, error) {
	grouping, err := filter.ParseGrouping(r.FilterSchema, in.grouping(), r.groupBounds)
	if err != nil || grouping == nil {
		return nil, err
	}
	var root *filter.FilterNode
	ast := filtered.AST()
	if ast != nil {
		root = ast.Root
	}
	err = filter.CheckGroupingCost(grouping, root, limits)
	if err != nil {
		return nil, err
	}
	return grouping, nil
}

// grouping is in's grouping members.
func (in ListInput) grouping() filter.GroupingRequest {
	request := filter.GroupingRequest{GroupBy: in.GroupBy, Aggregate: in.Aggregate, Sort: in.GroupSort, Limit: in.GroupLimit}
	return request
}

// parseOffset is the rows in asks to skip: within the bound of a resource
// that offers offset paging, and in place of a cursor.
func (r *Core) parseOffset(in ListInput) (int, error) {
	switch {
	case in.Offset == 0:
		return 0, nil
	case r.maxOffset == 0:
		err := listParamError(filter.ParamOffset, r.Table+" does not offer offset paging: page by cursor")
		return 0, err
	case in.Offset < 0:
		err := listParamError(filter.ParamOffset, fmt.Sprintf("offset must not be negative, got %d", in.Offset))
		return 0, err
	case in.Cursor != "":
		err := listParamError(filter.ParamOffset, "offset and cursor both say where the page starts; give one")
		return 0, err
	case in.Offset > r.maxOffset:
		err := listParamError(filter.ParamOffset, fmt.Sprintf("offset must be at most %d, got %d: page past it by cursor", r.maxOffset, in.Offset))
		err.Details[quarryerr.DetailLimit] = r.maxOffset
		return 0, err
	}
	return in.Offset, nil
}

func (r *Core) facetName(name string) error {
	_, err := r.FilterSchema.FacetField(name)
	return err
}

// mask makes names the request's field mask. filter.EveryField reads as no
// mask does and marks the request; a name beside it would say the opposite of
// it, so it stands alone.
func (req *ListRequest) mask(names []string) error {
	fields, err := listNames(names, func(name string) error {
		if name == filter.EveryField {
			return nil
		}
		unknown := maskName(req.maskable, name)
		return unknown
	})
	if err != nil {
		return err
	}
	req.fields, req.members, req.everyField = nil, nil, false
	if slices.Contains(fields, filter.EveryField) {
		if len(fields) > 1 {
			err = listParamError(filter.ParamFields, filter.EveryField+" names every field, and stands alone in "+filter.ParamFields)
			return err
		}
		req.everyField = true
		return nil
	}
	req.fields = fields
	for _, name := range fields {
		member := req.maskable[name].member
		if member != "" {
			req.members = append(req.members, member)
		}
	}
	return nil
}

// maskName refuses a field mask name that is none of maskable, the fields of
// the response, without saying whether T has a field by that name its response
// withholds.
func maskName(maskable map[string]maskField, name string) error {
	_, ok := maskable[name]
	if ok {
		return nil
	}
	err := unknownListField(fmt.Sprintf("response field '%s' does not exist", name), name)
	return err
}

func unknownListField(msg, name string) *quarryerr.Error {
	listField := quarryerr.NewError(quarryerr.CodeUnknownField, msg, quarryerr.WithField(name))
	return listField
}

// ParseList reads a list request's query parameters.
func (a *Resource) ParseList(q url.Values, opts ...ListParseOption) (*ListRequest, error) {
	r := a.Core
	in, err := r.listInput(q)
	if err != nil {
		return nil, err
	}
	listInput, err := a.ParseListInput(in, opts...)
	return listInput, err
}

// checkNoRows refuses a request for no rows (ListInput.NoRows) that asks
// for no facets, groups or total, or that names a parameter shaping rows.
func checkNoRows(in ListInput) error {
	shaping := []struct {
		name  string
		named bool
	}{
		{filter.ParamPageSize, in.PageSize != 0},
		{filter.ParamCursor, in.Cursor != ""},
		{filter.ParamOffset, in.Offset != 0},
		{filter.ParamSort, in.Sort != ""},
		{filter.ParamInclude, len(in.Include) > 0},
		{filter.ParamFields, len(in.Fields) > 0},
		{filter.ParamExpand, len(in.Expand) > 0 || len(in.ExpandFields) > 0},
	}
	for _, p := range shaping {
		if p.named {
			err := listParamError(p.name, fmt.Sprintf("page_size=0 asks for no rows, and %s shapes rows", p.name))
			return err
		}
	}
	grouped := in.grouping().Requested()
	if len(in.Facets) == 0 && !grouped && in.IncludeTotal == filter.TotalNone {
		err := listParamError(filter.ParamPageSize, "page_size=0 asks for no rows, and needs facets, groups or include_total to answer anything")
		return err
	}
	return nil
}

// listInput is the transport half of ParseList: text to numbers and booleans,
// comma-separated names to lists, and the remaining parameters to field
// filters.
func (r *Core) listInput(q url.Values) (ListInput, error) {
	err := r.listParamsOnce(q)
	if err != nil {
		return ListInput{}, err
	}
	search, err := r.searchValue(q)
	if err != nil {
		return ListInput{}, err
	}
	in := ListInput{
		GroupBy:   splitNames(q.Get(filter.ParamGroupBy)),
		Aggregate: splitNames(q.Get(filter.ParamAggregate)),
		GroupSort: splitNames(q.Get(filter.ParamGroupSort)),

		Filter:  q.Get(filter.ParamFilter),
		Sort:    q.Get(filter.ParamSort),
		Cursor:  q.Get(filter.ParamCursor),
		Search:  search,
		Facets:  splitNames(q.Get(filter.ParamFacets)),
		Include: splitNames(q.Get(filter.ParamInclude)),
		Fields:  splitNames(q.Get(filter.ParamFields)),
		Expand:  splitNames(q.Get(filter.ParamExpand)),
	}
	in.Offset, err = r.offsetValue(q)
	if err != nil {
		return ListInput{}, err
	}
	rawLimit := q.Get(filter.ParamGroupLimit)
	if rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 {
			err = listParamError(filter.ParamGroupLimit, fmt.Sprintf("group_limit must be a positive integer, got %q", rawLimit))
			return ListInput{}, err
		}
		in.GroupLimit = n
	}
	raw := q.Get(filter.ParamPageSize)
	if raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			err = listParamError(filter.ParamPageSize, fmt.Sprintf("page_size must be a positive integer, or 0 for no rows, got %q", raw))
			return ListInput{}, err
		}
		in.PageSize = n
		in.NoRows = n == 0
	}
	in.IncludeTotal = filter.Total(q.Get(filter.ParamIncludeTotal))
	in.IncludeDeleted, err = boolParam(q, filter.ParamIncludeDeleted)
	if err != nil {
		return ListInput{}, err
	}
	for key, values := range q {
		relation, masks := filter.ExpandFieldsRelation(key)
		if masks && len(values) > 0 {
			if in.ExpandFields == nil {
				in.ExpandFields = map[string][]string{}
			}
			in.ExpandFields[relation] = splitNames(values[0])
			continue
		}
		offset := key == filter.ParamOffset && r.readsOffset()
		if len(values) == 0 || offset || r.isListParam(key) || slices.Contains(r.accepted, key) {
			continue
		}
		if in.FieldFilters == nil {
			in.FieldFilters = make(map[string][]string, len(q))
		}
		in.FieldFilters[key] = values
	}
	return in, nil
}

// readsOffset reports whether the query parameter offset is the list's: on a
// resource that offers offset paging, and on any other unless a field filter
// takes the name. A resource that reads it without offering it refuses an
// offset in place of an unknown field, as a ListInput of one does.
func (r *Core) readsOffset() bool {
	reads := r.maxOffset > 0 || filter.CheckAcceptedParam(r.FilterSchema, filter.ParamOffset) == nil
	return reads
}

// offsetValue reads the list's offset parameter.
func (r *Core) offsetValue(q url.Values) (int, error) {
	raw := q.Get(filter.ParamOffset)
	if raw == "" || !r.readsOffset() {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		err = listParamError(filter.ParamOffset, fmt.Sprintf("offset must be a non-negative integer, got %q", raw))
		return 0, err
	}
	return n, nil
}

// parseFieldFilters is the filter params' field filters make, nil without
// any.
func (r *Core) parseFieldFilters(params url.Values, limits *core.ParserConfig, now time.Time) (*filter.FilterAST, error) {
	if len(params) == 0 {
		return nil, nil
	}
	qp, err := filter.NewQueryParamParser(r.FilterSchema, filter.QueryParamFieldsOnly(), filter.QueryParamConfig(limits))
	if err != nil {
		return nil, err
	}
	ast, err := qp.At(now).Parse(params)
	return ast, err
}

// parseListFilter is in's filters ANDed, those it parses bounded by limits
// as one filter and strictly read: a field filter naming no field is E2071.
// A ParsedFilter was bounded when it was parsed, by the limits its caller
// chose (ParseFilterWithCost), and is not bounded again.
func (r *Core) parseListFilter(in ListInput, limits *core.ParserConfig, now time.Time) (*filter.ParsedFilter, error) {
	if in.ParsedFilter != nil && !in.ParsedFilter.ParsedFor(r.FilterSchema) {
		err := fmt.Errorf("quarry: %s: list filter: %w", r.Table, ErrForeign)
		return nil, err
	}
	filtered := in.Filter != "" || len(in.FilterMap) > 0 || len(in.FieldFilters) > 0
	if !filtered && in.ParsedFilter == nil {
		return nil, nil
	}
	fp := filter.NewFilterParser(r.FilterSchema, limits).At(now)
	jsonAST, err := fp.Parse(in.Filter)
	if err != nil {
		return nil, err
	}
	mapAST, err := fp.ParseMap(in.FilterMap)
	if err != nil {
		return nil, err
	}
	flatAST, err := r.parseFieldFilters(in.FieldFilters, limits, now)
	if err != nil {
		return nil, err
	}
	ast, err := fp.And(jsonAST, mapAST, flatAST)
	if err != nil {
		return nil, err
	}
	if in.ParsedFilter != nil {
		joined := serverLimits(limits)
		joined.MaxDepth = math.MaxInt
		ast, err = filter.NewFilterParser(r.FilterSchema, joined).And(ast, in.ParsedFilter.AST())
		if err != nil {
			return nil, err
		}
	}
	if ast == nil || ast.Root == nil {
		return nil, nil
	}
	listFilter := filter.NewParsedFilterFor(r.FilterSchema, ast)
	return listFilter, nil
}

func (r *Declared) searchable() bool {
	searchable := r.searchSchema != nil && len(r.searchSchema.Fields) > 0
	return searchable
}

// isListParam reports whether a query parameter is one of r's list
// parameters, which no flat filter reads: filter.Param*, offset where r
// offers offset paging, or the search parameter its search schema
// advertises.
func (r *Declared) isListParam(name string) bool {
	isListParam := r.takesListMember(name) || (r.searchParam != "" && name == r.searchParam)
	return isListParam
}

// takesListMember reports whether name is one of the list parameters
// ListInput has a member for, on r.
func (r *Declared) takesListMember(name string) bool {
	offset := name == filter.ParamOffset && r.maxOffset > 0
	takes := filter.IsListParam(name) || offset
	return takes
}

// listParamsOnce refuses a list parameter (isListParam) given more than
// once. q.Get reads the first, so a second filter, sort or page size would
// be dropped without a word; flat field filters give a repeat its meaning, a
// set, and are not checked here.
func (r *Core) listParamsOnce(q url.Values) error {
	for _, name := range corebase.SortedKeys(q) {
		n := len(q[name])
		listParam := r.isListParam(name) || (name == filter.ParamOffset && r.readsOffset())
		if n > 1 && listParam {
			err := listParamError(name, fmt.Sprintf("%s is given %d times; a list parameter is given once", name, n))
			return err
		}
	}
	return nil
}

// searchValue reads the free-text search from q: from filter.ParamSearch,
// the parameter every client sends, or from the parameter the search schema
// advertises in its place (core.WithSearchParam). A request that names both
// gives the search twice, which is E2067, as a repeated list parameter is.
func (r *Core) searchValue(q url.Values) (string, error) {
	if r.searchParam == "" {
		searchValue := q.Get(filter.ParamSearch)
		return searchValue, nil
	}
	_, canonical := q[filter.ParamSearch]
	_, advertised := q[r.searchParam]
	switch {
	case canonical && advertised:
		err := listParamError(r.searchParam, fmt.Sprintf("%s and %s are the one search parameter; give it once", r.searchParam, filter.ParamSearch))
		return "", err
	case advertised:
		searchValue := q.Get(r.searchParam)
		return searchValue, nil
	}
	searchValue := q.Get(filter.ParamSearch)
	return searchValue, nil
}

// setSearchParam takes the query parameter the search schema advertises
// (core.WithSearchParam; empty is filter.ParamSearch), which ParseList reads
// as well as filter.ParamSearch.
func (r *Declared) setSearchParam() {
	if r.searchSchema == nil {
		return
	}
	if r.searchSchema.Param == "" {
		r.searchSchema.Param = filter.ParamSearch
	}
	if r.searchSchema.Param != filter.ParamSearch {
		r.searchParam = r.searchSchema.Param
	}
}

// checkQueryParams refuses a query parameter ParseList reads other than as
// a field filter that it would otherwise read as something else: the
// search parameter, or one the endpoint reads itself (AcceptParams), that
// is a list parameter or a flat filter on a request field of fs. ParseList
// would read the one meaning and drop the other: a flat filter it skipped
// would list every row its schema document says it narrows.
func (r *Declared) checkQueryParams(fs *filter.ResourceSchema) error {
	p := r.searchParam
	if p != "" && slices.Contains(r.accepted, p) {
		err := fmt.Errorf("search parameter %q is a parameter the endpoint reads itself (AcceptParams %q)", p, p)
		return err
	}
	if r.maxOffset > 0 && (p == filter.ParamOffset || slices.Contains(r.accepted, filter.ParamOffset)) {
		err := fmt.Errorf("offset paging reads the parameter %q, which the search parameter or AcceptParams names too", filter.ParamOffset)
		return err
	}
	for _, own := range r.ownParams() {
		err := filter.CheckAcceptedParam(fs, own.name)
		if err == nil {
			continue
		}
		collision, ok := errors.AsType[*filter.AcceptedParamError](err)
		switch {
		case !ok:
			err = fmt.Errorf("%s: %w", own, err)
			return err
		case collision.Field == "":
			err = fmt.Errorf("%s is the list parameter %s", own, own.name)
			return err
		}
		err = fmt.Errorf("%s is a flat filter on field %q", own, collision.Field)
		return err
	}
	return nil
}

// An ownParam is a query parameter ParseList reads other than as a field
// filter and that filter.IsListParam does not name, described as what
// declares it.
type ownParam struct {
	name, described string
}

func (p ownParam) String() string { return p.described }

// ownParams are r's search parameter, when its search schema advertises one
// other than filter.ParamSearch, its offset paging's and its AcceptParams
// names.
func (r *Declared) ownParams() []ownParam {
	params := make([]ownParam, 0, len(r.accepted)+2)
	if r.searchParam != "" {
		described := fmt.Sprintf("search parameter %q", r.searchParam)
		params = append(params, ownParam{name: r.searchParam, described: described})
	}
	if r.maxOffset > 0 {
		described := fmt.Sprintf("offset paging's parameter %q", filter.ParamOffset)
		params = append(params, ownParam{name: filter.ParamOffset, described: described})
	}
	for _, name := range r.accepted {
		described := fmt.Sprintf("accepted parameter %q (AcceptParams)", name)
		params = append(params, ownParam{name: name, described: described})
	}
	return params
}

func boolParam(q url.Values, name string) (bool, error) {
	raw := q.Get(name)
	if raw == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		err = listParamError(name, fmt.Sprintf("%s must be true or false, got %q", name, raw))
		return false, err
	}
	return b, nil
}

// splitNames splits a comma-separated parameter; an absent one is no names.
func splitNames(raw string) []string {
	if raw == "" {
		return nil
	}
	names := strings.Split(raw, ",")
	return names
}

// listNames trims names and drops empty and repeated ones, refusing a name
// check refuses. Each name is checked before it is kept, so the kept names,
// and the search for repeats among them, are bounded by the fields check
// admits rather than by the request.
func listNames(names []string, check func(name string) error) ([]string, error) {
	var out []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		err := check(name)
		if err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, nil
}

// listTotals are the totals a resource's list requests may ask for
// (EstimatedTotalsOnly) and the most rows their counts read (TotalsUpTo,
// TotalsUnbounded).
type listTotals struct {
	estimatedOnly bool
	// upTo is the most rows a total's count reads; 0 counts every row.
	upTo int64
}

// accepts reports whether a request may ask for total: none, or one the
// resource answers.
func (t listTotals) accepts(total filter.Total) bool {
	accepted := total != filter.TotalExact || !t.estimatedOnly
	return accepted
}

// offered are the include_total values a request may give, as the schema
// document's list.totals names them.
func (t listTotals) offered() []filter.Total {
	if t.estimatedOnly {
		estimated := []filter.Total{filter.TotalEstimated}
		return estimated
	}
	both := []filter.Total{filter.TotalExact, filter.TotalEstimated}
	return both
}

func listParamError(param, msg string) *quarryerr.Error {
	paramError := quarryerr.NewError(quarryerr.CodeInvalidListParam, msg, quarryerr.WithParameter(param))
	return paramError
}

// Scope is what the server, not the request, decides about a list.
type Scope struct {
	// Tenant holds rows, and tenant-scoped relation junctions, to one tenant.
	// Required for a resource with a tenant column, unless Governance is
	// set. It is the tenant key's text, normalized once to the type of
	// every tenant column the resource reaches: the key of a string column,
	// a UUID's canonical text, or an integer's decimal digits ("44"). Text
	// one of them cannot hold is ErrTenantInvalid.
	Tenant string
	// Governance, when set and not empty (filter.PolicyConstraints.IsEmpty:
	// no constraint at any depth), replaces the tenant floor: it decides
	// which rows of which tenants the list reads, grants included
	// (filter.ComposeConstraints). A row's relations are its own tenant's:
	// relation predicates, counts, facets and includes hold every
	// tenant-scoped related row, at every depth, to the tenant of the listed
	// row it hangs from (filtersql.RelationScope.RowTenant), so a granted
	// row of another tenant is filtered and included by its own related
	// rows. Tenant is then not used; on a resource without a tenant column,
	// whose rows have no tenant, relations stay held to Tenant.
	Governance *filter.PolicyConstraints
	// Policy is the authorization constraint, ANDed with everything else.
	// A constraint names a system field, or exactly one of a request field
	// by name, a field without the filter capability by external name, or
	// any field by its column, hidden ones included; a name designating
	// more than one is filter.ErrAmbiguousPolicyField
	// (filter.ResourceSchema.PolicyField).
	Policy *filter.PolicyConstraints
	// Related is the caller's policy for the target table of each
	// policy-scoped relation (PolicyScoped), keyed by table: the related
	// rows a relation predicate may reach. A predicate on such a relation
	// without its table's policy is filtersql.ErrRelatedPolicyRequired.
	Related map[string]*filter.PolicyConstraints
	// IncludeDeleted shows soft-deleted rows.
	IncludeDeleted bool
}

// governed reports whether Governance replaces the tenant floor, as
// filter.ComposeConstraints decides: a nil or empty tree does not.
func (s Scope) governed() bool {
	governed := s.Governance != nil && !s.Governance.IsEmpty()
	return governed
}

// lookupTables are the tables s's policies read through their membership
// lookups (filter.PolicyConstraints.LookupTables), its governance's, its
// policy's and each related table's, sorted, each once: tables no resource
// need name, whose catalog a request reads before it compiles
// (Core.ready).
func (s Scope) lookupTables() []string {
	tables := slices.Concat(s.Governance.LookupTables(), s.Policy.LookupTables())
	for _, related := range s.Related {
		tables = append(tables, related.LookupTables()...)
	}
	slices.Sort(tables)
	tables = slices.Compact(tables)
	return tables
}

// Statement is one parameterized SQL statement.
type Statement struct {
	SQL  string
	Args []any
}

// ListPlan is a list request compiled for its resource's provider.
type ListPlan struct {
	// Page selects Columns for the page: up to Limit+1 rows, in keyset order.
	Page Statement
	// Fragment is Page's `WHERE … ORDER BY … LIMIT n` alone, with Page.Args,
	// for a caller that selects its own projection from the resource's table.
	Fragment string
	// Count is the matched population's size — filter, policy and search,
	// no cursor — when the request asked for it: a count's own statement,
	// which reads at most the count's bound of rows when it has one
	// (TotalsUpTo, UpTo).
	Count *Statement
	// Estimate reads the planner's estimate of Count's population, when the
	// request asks for an estimated total and the dialect estimates
	// (filtersql.Dialect.EstimateRows, read by filtersql.ScanEstimate). List
	// runs Count after it only for an estimate below EstimateThreshold.
	Estimate          *Statement
	EstimateThreshold int64
	// Facets counts the same population by the requested fields.
	Facets *filter.FacetQuery
	// Groups groups the same population as the request asks, nil when it
	// asks for no grouping.
	Groups *filtersql.GroupQuery
	// Include names the relation fields to read once the page's keys are
	// known (IncludeQueries).
	Include []string
	// NoRows is a plan for no rows (ListRequest.NoRows), as a count's is:
	// Page, Fragment and Include are empty, and only Count, Estimate,
	// Facets and Groups run.
	NoRows bool
	// Keyset turns the fetched rows into a page (Page).
	Keyset filter.CursorPlan
	Limit  int

	table string
	// request is the composed list the plan compiled, which its includes
	// read with (IncludeQueries).
	request backend.ListRequest
}

// BuildList compiles req under scope s into the statements List runs.
func (a *Resource) BuildList(req *ListRequest, s Scope) (*ListPlan, error) {
	r := a.Core
	expansions := req.expansions()
	if len(expansions) > 0 {
		err := fmt.Errorf("quarry: %s: quarryplan.List: the list request expands %s, whose rows List and ListPartial read", r.Table, strings.Join(req.Expand(), ", "))
		return nil, err
	}
	listPlan, err := r.buildList(req, s)
	return listPlan, err
}

// BuildPredicate compiles the predicate every list in scope s filters by,
// where at puts it: a list of no filter, composed as List composes one.
func (a *Resource) BuildPredicate(s Scope, at filtersql.Placement) (*filter.SQLResult, error) {
	r := a.Core
	list, err := r.composeList(nil, s)
	if err != nil {
		return nil, err
	}
	predicate, err := sqlplan.CompilePredicate(r.dialect, list, at)
	return predicate, err
}

// buildList is BuildList of every request, its expansions left unread.
func (r *Core) buildList(req *ListRequest, s Scope) (*ListPlan, error) {
	list, err := r.composeList(req, s)
	if err != nil {
		return nil, err
	}
	plan, err := r.listPlan(list)
	return plan, err
}

// listPlan compiles list, a composed list or count, into its plan.
func (r *Core) listPlan(list backend.ListRequest) (*ListPlan, error) {
	compiled, err := sqlplan.CompileList(r.dialect, list)
	if err != nil {
		return nil, err
	}
	keyset := list.List.Plan()
	// Whoever runs the plan reads no row back for the next one's cursor.
	keyset.ReadBack = nil
	plan := &ListPlan{
		Page:              Statement(compiled.Page),
		Fragment:          compiled.Fragment,
		Count:             (*Statement)(compiled.Count),
		Estimate:          (*Statement)(compiled.Estimate),
		EstimateThreshold: list.EstimateThreshold,
		Facets:            compiled.Facets,
		Groups:            compiled.Groups,
		Include:           list.Include,
		Keyset:            keyset,
		Limit:             list.List.Limit(),
		NoRows:            list.NoRows,
		table:             r.Table,
		request:           list,
	}
	if list.NoRows {
		plan.Page, plan.Fragment, plan.Include = Statement{}, "", nil
	}
	return plan, nil
}

// composeList composes req under scope s (BuildList) as the provider's
// executor runs it: the floor, governance and policy merged into the
// request's filter (filter.ComposeConstraints), the keyset, cursor, limit,
// search, count and facets, at the request's instant, the scope its
// relations are reached under, and the catalog its statements are typed
// by, what the provider's checks have read so far (Provider.typing).
func (r *Core) composeList(req *ListRequest, s Scope) (backend.ListRequest, error) {
	if req == nil {
		req = &ListRequest{pageSize: r.pageSize, now: r.Cfg.Now(), schema: r.FilterSchema}
	}
	if req.schema != r.FilterSchema {
		err := fmt.Errorf("quarry: %s: list request: %w", r.Table, ErrForeign)
		return backend.ListRequest{}, err
	}
	composed, err := r.composeListOf(req, s, nil)
	return composed, err
}

// composeListOf is composeList of req, the resource's own, with target,
// when not nil, ANDed with the floor, governance and policy: a get's keys.
func (r *Core) composeListOf(req *ListRequest, s Scope, target *filter.PolicyConstraint) (backend.ListRequest, error) {
	// A governed list's rows span tenants; a resource with a tenant column
	// holds each row's relations to the row's own.
	rowTenant := s.governed() && r.tenant != ""
	var tenant any
	if !rowTenant {
		bound, err := r.bindTenant(s)
		if err != nil {
			return backend.ListRequest{}, err
		}
		tenant = bound
	}
	policy := filter.ComposeConstraints(filter.RepositoryScope{
		TenantColumn: r.tenant, TenantID: tenant,
		DeleteColumn: r.deleted, IncludeDeleted: s.IncludeDeleted && r.deleted != "",
	}, s.Governance, s.Policy)
	if target != nil {
		// ComposeConstraints returns a new root, so the target extends no
		// caller's policy tree.
		policy.And = append(policy.And, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{target}})
	}

	relations := filtersql.RelationScope{Tenant: tenant, Related: s.Related, Now: req.now}
	if rowTenant {
		relations.RowTenant = r.tenant
	}
	opts := []filtersql.ListOption{
		filtersql.ListLimit(req.pageSize),
		filtersql.ListMaxLimit(max(r.maxPageSize, req.pageSize)),
		filtersql.ListPolicy(policy),
		filtersql.ListNow(req.now),
		filtersql.ListCursor(req.cursor),
		filtersql.ListOffset(req.offset),
		filtersql.ListSearch(req.search),
		filtersql.ListWithTotal(req.total),
		filtersql.ListRelationScope(relations),
		filtersql.ListReadBack(r.PK...),
	}
	if req.filter != nil {
		opts = append(opts, filtersql.ListFilterAST(req.filter.AST()))
	}
	if req.sort != nil {
		opts = append(opts, filtersql.ListSortResult(req.sort))
	}
	if len(req.facets) > 0 {
		opts = append(opts, filtersql.ListFacets(req.facets...))
	}
	if req.grouping != nil {
		opts = append(opts, filtersql.ListGroups(req.grouping))
	}
	if len(req.facets) > 0 || req.grouping != nil {
		opts = append(opts, filtersql.ListMaxAggregatedRows(r.maxAggregatedRows))
	}
	if req.countUpTo > 0 && req.total != filter.TotalNone {
		opts = append(opts, filtersql.ListCountUpTo(req.countUpTo))
	}
	lq, err := newListQuery(r.FilterSchema, r.sortSchema, r.searchSchema, r.dialect, r.Cfg)
	if err != nil {
		return backend.ListRequest{}, err
	}
	list, err := lq.Compose(opts...)
	if err != nil {
		return backend.ListRequest{}, err
	}
	// An expanded relation's keys are its expansion's, at its own cap.
	include := slices.DeleteFunc(slices.Clone(req.include), func(name string) bool {
		expanded := expansionAt(req.expand, name) >= 0
		return expanded
	})
	expand := backendExpansions(req.expand)
	if rowTenant {
		err = r.followRowTenants(expand, req.expand)
		if err != nil {
			return backend.ListRequest{}, err
		}
	}
	composed := backend.ListRequest{
		Resource: r.Desc, List: list, Include: include, Expand: expand,
		Catalog: r.provider.typing(), NoRows: req.noRows, EstimateThreshold: r.estimateThreshold,
	}
	return composed, nil
}

// PlanPage is the page of rows fetched with plan.Page (Page,
// PagePointers).
func (r *Core) PlanPage(rows RowSlice, plan *ListPlan) (RowsPage, error) {
	err := r.ownsPlan(plan)
	if err != nil {
		return RowsPage{}, err
	}
	page, err := r.page(rows, plan.Limit, plan.Keyset)
	return page, err
}

// pageCapacity is the rows a list of limit allocates its result for: the
// limit+1 rows the list reads, but no more than a list of the resource's
// default page size reads. A larger page grows its result past that as its
// rows arrive, so a large limit over a short result allocates no more up
// front than a default page does.
func (r *Core) pageCapacity(limit int) int {
	capacity := min(limit, r.pageSize) + 1
	return capacity
}

// page builds the page of rows, fetched for a list of limit over keyset
// (Page), taking rows, which it may cut to the page's length:
// filter.NewPage builds it of the rows' indices, so the page's rules are
// filter's alone, and its rows are then held as filter.NewPage holds a
// page's items (RowsPage): none of rows' array for an empty page, which
// PageItems makes a new []T{}; a new slice in presentation order for a
// page read backward; and a prefix of rows, sharing their array, for one
// read forward.
func (r *Core) page(rows RowSlice, limit int, keyset filter.CursorPlan) (RowsPage, error) {
	page, err := filter.NewPage(indices(rows.Len()), limit, keyset, func(at int, column string) (any, error) {
		columnValue, err := r.ColumnValue(rows.at(at), column)
		return columnValue, err
	})
	if err != nil {
		return RowsPage{}, err
	}
	var held RowSlice
	switch {
	case len(page.Items) == 0:
	case keyset.Reverse:
		held = rows.gather(page.Items)
	default:
		held = rows
		held.truncate(len(page.Items))
	}
	page.Items = nil
	read := RowsPage{Rows: held, Page: page}
	return read, nil
}

// ReadPlan is a compiled read whose rows' related keys are read after them.
type ReadPlan interface {
	read() plannedRead
}

// plannedRead is what a read plan compiled: the composed read, its
// includes the plan's Include, and the table it reads. built is false for
// a nil plan, of kind.
type plannedRead struct {
	kind    string
	built   bool
	table   string
	request backend.ListRequest
}

func (p *ListPlan) read() plannedRead {
	if p == nil {
		unbuilt := plannedRead{kind: "list"}
		return unbuilt
	}
	list := p.request
	list.Include = p.Include
	read := plannedRead{kind: "list", built: true, table: p.table, request: list}
	return read
}

// IncludeQueries returns the statements reading the keys plan includes.
func (a *Resource) IncludeQueries(plan ReadPlan, ownerKeys []Key) ([]filtersql.IncludeQuery, error) {
	r := a.Core
	list, err := r.ownsRead(plan)
	if err != nil {
		return nil, err
	}
	if len(list.Include) == 0 || len(ownerKeys) == 0 {
		return nil, nil
	}
	owners, err := r.ownerKeys(ownerKeys)
	if err != nil {
		return nil, err
	}
	includeQueries, err := sqlplan.Includes(r.dialect, list, owners)
	return includeQueries, err
}

// facetParam reports whether name is a list parameter a facets request
// reads. The others shape a page, and a facets request has none.
func facetParam(name string) bool {
	switch name {
	case filter.ParamFacets, filter.ParamFilter, filter.ParamSearch, filter.ParamIncludeDeleted:
		return true
	}
	return false
}

// ParseFacets reads a facets request's query parameters.
func (a *Resource) ParseFacets(q url.Values) (*ListRequest, error) {
	for _, name := range corebase.SortedKeys(q) {
		if a.Core.takesListMember(name) && !facetParam(name) {
			err := listParamError(name, fmt.Sprintf("a facets request takes no %s: it counts the filtered rows and has no page", name))
			return nil, err
		}
	}
	facets, err := a.ParseList(q)
	return facets, err
}

// BuildFacets compiles a facets request.
func (a *Resource) BuildFacets(req *ListRequest, s Scope) (*filter.FacetQuery, error) {
	r := a.Core
	plan, err := r.buildList(req, s)
	if err != nil {
		return nil, err
	}
	return plan.Facets, nil
}

// ParseFilter parses a filter query string.
func (a *Resource) ParseFilter(query string) (*filter.ParsedFilter, error) {
	r := a.Core
	parsedFilter, err := r.parseFilter(query, r.Cfg)
	return parsedFilter, err
}

func (r *Core) parseFilter(query string, cfg *core.ParserConfig) (*filter.ParsedFilter, error) {
	fp := filter.NewFilterParser(r.FilterSchema, cfg)
	ast, err := fp.Parse(query)
	if err != nil {
		return nil, err
	}
	parsedFilterFor := filter.NewParsedFilterFor(r.FilterSchema, ast)
	return parsedFilterFor, nil
}

// ParseRequestFilter parses a list request's filter.
func (a *Resource) ParseRequestFilter(q url.Values, opts ...filter.QueryParamOption) (*filter.ParsedFilter, error) {
	r := a.Core
	err := r.listParamsOnce(q)
	if err != nil {
		return nil, err
	}
	now := r.Cfg.Now()
	fp := filter.NewFilterParser(r.FilterSchema, r.Cfg).At(now)
	jsonAST, err := fp.Parse(q.Get(filter.ParamFilter))
	if err != nil {
		return nil, err
	}
	flatOpts := append(slices.Clone(opts), filter.QueryParamConfig(r.Cfg))
	if r.searchParam != "" {
		flatOpts = append(flatOpts, filter.QueryParamAccept(r.searchParam))
	}
	if r.maxOffset > 0 {
		flatOpts = append(flatOpts, filter.QueryParamAccept(filter.ParamOffset))
	}
	qp, err := filter.NewQueryParamParser(r.FilterSchema, flatOpts...)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return nil, err
	}
	flatAST, err := qp.At(now).Parse(q)
	if err != nil {
		return nil, err
	}
	ast, err := fp.And(jsonAST, flatAST)
	if err != nil {
		return nil, err
	}
	requestFilter := filter.NewParsedFilterFor(r.FilterSchema, ast)
	return requestFilter, nil
}

// ParseFilterMap parses a pre-decoded filter map into a ParsedFilter.
func (a *Resource) ParseFilterMap(m map[string]any) (*filter.ParsedFilter, error) {
	r := a.Core
	fp := filter.NewFilterParser(r.FilterSchema, r.Cfg)
	ast, err := fp.ParseMap(m)
	if err != nil {
		return nil, err
	}
	filterMap := filter.NewParsedFilterFor(r.FilterSchema, ast)
	return filterMap, nil
}

// ParseSort parses a sort parameter string.
func (a *Resource) ParseSort(sortParam string) (*filter.SortResult, error) {
	r := a.Core
	sort, err := filter.ParseSort(r.sortSchema, sortParam)
	return sort, err
}

// ListQuery returns a ListQuery builder for the provider's dialect.
func (a *Resource) ListQuery() (*filtersql.ListQuery, error) {
	r := a.Core
	typed, err := sqlplan.Typed(r.dialect, r.provider.typing(), r.Desc)
	if err != nil {
		return nil, err
	}
	query, err := newListQuery(r.FilterSchema, r.sortSchema, r.searchSchema, typed, r.Cfg)
	return query, err
}

func newListQuery(fs *filter.ResourceSchema, ss *filter.SortSchema, search *filter.SearchSchema, d filtersql.Dialect, cfg *core.ParserConfig) (*filtersql.ListQuery, error) {
	lq, err := filtersql.NewListQuery(fs, ss, d)
	if err != nil {
		return nil, err
	}
	listQuery := lq.WithFilterConfig(cfg).WithSearchSchema(search)
	return listQuery, nil
}

// ParseFilterWithCost parses a filter under a cost budget for this call.
func (a *Resource) ParseFilterWithCost(query string, maxCost int) (*filter.ParsedFilter, error) {
	r := a.Core
	if maxCost <= 0 {
		err := fmt.Errorf("quarry: filter cost budget must be positive")
		return nil, err
	}
	cfg := *r.Cfg
	cfg.MaxCost = maxCost
	filterWithCost, err := r.parseFilter(query, &cfg)
	return filterWithCost, err
}
