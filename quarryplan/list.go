package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
)

// ListPlan is a list request compiled for its resource's provider (List),
// or a count (Count).
type ListPlan struct {
	// Page selects Columns for the page: up to Limit+1 rows, in keyset order.
	Page Statement
	// Fragment is the `WHERE … ORDER BY … LIMIT n` that selects Page's rows from
	// the resource's table, with Page.Args, for a caller that selects its own
	// projection of them. Page may read the same rows another way
	// (filtersql.ListResult.From).
	Fragment string
	// Count is the matched population's size — filter, policy and search,
	// no cursor — when the request asked for it: a count's own statement,
	// which reads at most the count's bound of rows when it has one
	// (quarry.TotalsUpTo, quarry.UpTo).
	Count *Statement
	// Estimate reads the planner's estimate of Count's population, when the
	// request asks for an estimated total and the dialect estimates
	// (filtersql.Dialect.EstimateRows, read by filtersql.ScanEstimate).
	// quarry.Resource.List runs Count after it only for an estimate below
	// EstimateThreshold.
	Estimate          *Statement
	EstimateThreshold int64
	// Facets counts the same population by the requested fields.
	Facets *filter.FacetQuery
	// Groups groups the same population as the request asks (group_by,
	// aggregate), nil when it asks for no grouping. Run its SQL with its
	// Args and read the rows with its Scan.
	Groups *filtersql.GroupQuery
	// Include names the relation fields to read once the page's keys are
	// known (IncludeQueries).
	Include []string
	// NoRows is a plan for no rows (quarry.ListRequest.NoRows), as a
	// count's is: Page, Fragment and Include are empty, and only Count,
	// Estimate, Facets and Groups run.
	NoRows bool
	// Keyset turns the fetched rows into a page (Page).
	Keyset filter.CursorPlan
	Limit  int

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.ListPlan
}

// listPlan is e as a caller reads it.
func listPlan(e *engine.ListPlan) *ListPlan {
	if e == nil {
		return nil
	}
	p := &ListPlan{
		Page:              Statement(e.Page),
		Fragment:          e.Fragment,
		Count:             (*Statement)(e.Count),
		Estimate:          (*Statement)(e.Estimate),
		EstimateThreshold: e.EstimateThreshold,
		Facets:            e.Facets,
		Groups:            e.Groups,
		Include:           e.Include,
		NoRows:            e.NoRows,
		Keyset:            e.Keyset,
		Limit:             e.Limit,
		inner:             e,
	}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now, which the engine reads (a
// page's Limit and Keyset, the includes' Include). It is nil for a nil p.
func (p *ListPlan) enginePlan() *engine.ListPlan {
	if p == nil {
		return nil
	}
	e := &engine.ListPlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	e.Page = engine.Statement(p.Page)
	e.Fragment = p.Fragment
	e.Count = (*engine.Statement)(p.Count)
	e.Estimate = (*engine.Statement)(p.Estimate)
	e.EstimateThreshold = p.EstimateThreshold
	e.Facets = p.Facets
	e.Groups = p.Groups
	e.Include = p.Include
	e.NoRows = p.NoRows
	e.Keyset = p.Keyset
	e.Limit = p.Limit
	return e
}

// Describe describes the list's or the count's stages: page, unless the
// list asks for no rows (NoRows), as a count never does, then estimate,
// count, facets and groups when asked for, then an include for each relation the
// list includes. An estimated total's count runs only for an estimate
// below the threshold, and is described whether it runs or not. An include
// is compiled once the page's keys are known, so it is described without
// parameters.
func (p *ListPlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// engineRead is p as the engine reads its includes: a nil p is the
// engine's nil list plan, which IncludeQueries refuses.
func (p *ListPlan) engineRead() engine.ReadPlan {
	read := p.enginePlan()
	return read
}

// List compiles req under scope s into the statements quarry.Resource.List
// runs: the tenant floor (or governance), soft-delete masking and policy
// ANDed with the request's filter, the request's sort with the key as the
// final keyset column, the cursor's seek, search, and the count, facets and
// groups when asked. The SQL is the provider's dialect's, its parameters typed by
// the catalog the provider's checks have read (quarry.Provider.Check), so
// that CockroachDB takes them in every pgx execution mode: on CockroachDB,
// a resource whose tables no check has read yet is
// quarry.ErrCatalogUnchecked, never a statement binding parameters
// CockroachDB types itself, so call quarry.Provider.Check once every
// resource is bound, then build. A nil req is a first page with no filter;
// a request another resource parsed, a quarry.Resource.WithPaths view's or
// its base's included, is quarry.ErrForeign. A request that expands
// relations (quarry.ListRequest.Expand) is refused:
// quarry.Resource.List and quarry.Resource.ListPartial read an expansion's
// rows, which List compiles no statement for.
func List(table *quarry.Table, req *quarry.ListRequest, s quarry.Scope) (*ListPlan, error) {
	inner, err := engine.Of(table).BuildList((*engine.ListRequest)(req), engine.Scope(s))
	if err != nil {
		return nil, err
	}
	plan := listPlan(inner)
	return plan, nil
}

// Count compiles quarry.Table.Count of req under s into the statements
// it runs: a plan for no rows (ListPlan.NoRows) whose Count is the count,
// bounded by quarry.UpTo, or by the resource's quarry.TotalsUpTo for a
// parsed request, and whose Estimate reads the planner's estimate for a
// request for an estimated total, as List's does. Its Describe names
// observe.OperationCount.
func Count(table *quarry.Table, req *quarry.ListRequest, s quarry.Scope, opts ...quarry.CountOption) (*ListPlan, error) {
	inner, err := engine.Of(table).BuildCount((*engine.ListRequest)(req), engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := listPlan(inner)
	return plan, nil
}

// Facets compiles a facets request (quarry.Table.ParseFacets) under
// scope s into the facet statement quarry.Table.Facets runs, the one
// List compiles for a page asking for the same facets: the same filter,
// search, tenant floor, soft-delete masking and policy. A request naming
// no facets compiles to nil.
func Facets(table *quarry.Table, req *quarry.ListRequest, s quarry.Scope) (*filter.FacetQuery, error) {
	facetQuery, err := engine.Of(table).BuildFacets((*engine.ListRequest)(req), engine.Scope(s))
	return facetQuery, err
}

// Page builds the page from rows fetched with plan.Page, in query order:
// truncated to the limit, restored to presentation order after a backward
// seek, with has-next / has-previous and both cursors read from the rows'
// columns.
func Page[T any](res *quarry.Resource[T], items []T, plan *ListPlan) (*filter.Page[T], error) {
	read, err := engine.Of(res.Table()).Core.PlanPage(engine.RowsOf(items), plan.enginePlan())
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[T](read)
	return page, nil
}

// PagePointers is Page for rows scanned as pointers.
func PagePointers[T any](res *quarry.Resource[T], items []*T, plan *ListPlan) (*filter.Page[*T], error) {
	read, err := engine.Of(res.Table()).Core.PlanPage(engine.RowsOf(items), plan.enginePlan())
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[*T](read)
	return page, nil
}

// ReadPlan is a compiled read whose rows' related keys are read once the
// rows are known (IncludeQueries): a list's (*ListPlan) or a get's
// (*GetPlan).
type ReadPlan interface {
	engineRead() engine.ReadPlan
}

// IncludeQueries returns, for each relation field plan includes, the
// statement reading its IDs for the owner keys (quarry.Table.Key) of
// the rows plan read, a list's page or a get's rows, scoped as the read
// was. Read each one's rows with query.Scan, then attach the result with
// filter.SetInclude(page, query.Field, rows). No keys need no statements; a nil
// plan is an error.
func IncludeQueries(table *quarry.Table, plan ReadPlan, ownerKeys []quarry.Key) ([]filtersql.IncludeQuery, error) {
	var read engine.ReadPlan
	if plan != nil {
		read = plan.engineRead()
	}
	includeQueries, err := engine.Of(table).IncludeQueries(read, ownerKeys)
	return includeQueries, err
}
