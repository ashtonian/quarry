package sqlplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
)

// List is a composed list compiled for a dialect: the statements a list
// runs before its includes, which need the page's keys (Includes).
type List struct {
	// Page selects the resource's Columns for the page: up to the list's
	// limit plus one rows, in keyset order.
	Page Statement
	// Fragment is the `WHERE … ORDER BY … LIMIT n` that selects Page's rows
	// from the resource's table, with Page.Args. Where the page is read as
	// segments of an index (filtersql.ListResult.From), it holds them by key.
	Fragment string
	// Count is the matched population's size (filter, policy and search,
	// no cursor) when the list counts.
	Count *Statement
	// Estimate is the planner's estimate of Count's population, when the
	// list asks for an estimated total and the dialect estimates
	// (filtersql.Dialect.EstimateRows); Count runs after it only for an
	// estimate below the list's EstimateThreshold.
	Estimate *Statement
	// Facets counts the same population by the list's facets.
	Facets *filter.FacetQuery
	// Groups groups the same population as the list asks.
	Groups *filtersql.GroupQuery
}

// CompileList compiles req's composed list for d
// (filtersql.ComposedList.Compile) over the resource's projection.
func CompileList(untyped filtersql.Dialect, req backend.ListRequest) (*List, error) {
	d, err := Typed(untyped, req.Catalog, req.Resource)
	if err != nil {
		return nil, err
	}
	res, err := req.List.Compile(d)
	if err != nil {
		return nil, err
	}
	from := res.From
	// SQL locks no row of a UNION, and a computed column may read what the
	// table alone has, a system column or the whole row.
	if req.Lock || req.Resource.Computed {
		from = "FROM " + d.QuoteIdent(req.Resource.Table) + " " + res.Fragment
	}
	page := "SELECT " + projection(req) + " " + from
	if req.Lock {
		if req.List.Count() || res.Facets != nil || res.Groups != nil {
			err = fmt.Errorf("quarry: %s: a locked read counts, facets and groups nothing", req.Resource.Table)
			return nil, err
		}
		page += d.RowLock()
	}
	list := &List{
		Page:     Statement{SQL: page, Args: res.Args},
		Fragment: res.Fragment,
		Facets:   res.Facets,
		Groups:   res.Groups,
	}
	if req.List.Count() {
		list.Count = &Statement{SQL: res.CountSQL, Args: res.CountArgs}
	}
	if res.EstimateSQL != "" {
		list.Estimate = &Statement{SQL: res.EstimateSQL, Args: res.EstimateArgs}
	}
	return list, nil
}

// CompilePredicate compiles what every row of req's composed list satisfies
// for d, typed as CompileList types the list, where at puts it
// (filtersql.ComposedList.Predicate).
func CompilePredicate(untyped filtersql.Dialect, req backend.ListRequest, at filtersql.Placement) (*filter.SQLResult, error) {
	d, err := Typed(untyped, req.Catalog, req.Resource)
	if err != nil {
		return nil, err
	}
	predicate, err := req.List.Predicate(d, at)
	return predicate, err
}

// projection is what the page selects (projectionOf).
func projection(req backend.ListRequest) string {
	s := projectionOf(req.Resource, req.Columns)
	return s
}

// projectionOf is what a statement over res selects: every column, or the
// terms of columns, a subsequence of res.Columns.
func projectionOf(res *backend.Resource, columns []string) string {
	if columns == nil {
		return res.SQL.Projection
	}
	read := readColumns(res, columns)
	terms := make([]string, len(read))
	for i, at := range read {
		terms[i] = res.SQL.Terms[at]
	}
	joined := strings.Join(terms, ", ")
	return joined
}

// expandColumns are the columns an expansion reads of res's rows: every
// column, or columns, a subsequence of res.Columns, each under its name.
func expandColumns(res *backend.Resource, columns []string) []filtersql.ExpandColumn {
	read := readColumns(res, columns)
	out := make([]filtersql.ExpandColumn, len(read))
	for i, at := range read {
		out[i] = filtersql.ExpandColumn{Name: res.Columns[at], Term: res.SQL.Terms[at]}
	}
	return out
}

// readColumns are the positions in res.Columns of columns, a subsequence
// of it; every position for nil.
func readColumns(res *backend.Resource, columns []string) []int {
	out := make([]int, 0, len(res.Columns))
	if columns == nil {
		for i := range res.Columns {
			out = append(out, i)
		}
		return out
	}
	next := 0
	for i, column := range res.Columns {
		if next < len(columns) && columns[next] == column {
			out = append(out, i)
			next++
		}
	}
	return out
}

// Includes are the statements reading, for each relation field req
// includes, its related keys for owners, the page's rows' keys normalized
// (backend.ListSink.Keys), scoped as the list was. A field with nothing to
// read compiles to no statement, and no owners need none.
func Includes(untyped filtersql.Dialect, req backend.ListRequest, owners []core.Key) ([]filtersql.IncludeQuery, error) {
	if len(req.Include) == 0 || len(owners) == 0 {
		return nil, nil
	}
	d, err := Typed(untyped, req.Catalog, req.Resource)
	if err != nil {
		return nil, err
	}
	schema := req.Resource.Schema
	opts := []filtersql.IncludeQueryOption{filtersql.WithIncludeRelationScope(req.List.RelationScope()), filtersql.WithIncludeOwner(schema)}
	out := make([]filtersql.IncludeQuery, 0, len(req.Include))
	for _, name := range req.Include {
		capped := append(slices.Clip(opts), filtersql.WithMaxIncludePerRelation(req.IncludeLimit(name)))
		var q filtersql.IncludeQuery
		q, err = filtersql.BuildIncludeQuery(schema.Fields[name], d, owners, capped...)
		if err != nil {
			return nil, err
		}
		if q.SQL != "" {
			out = append(out, q)
		}
	}
	return out, nil
}

// Expansion is the statement one expansion of a list reads: its pairs,
// ranked as an include of its relation ranks them at its per-owner cap,
// each with the related row it names.
type Expansion struct {
	// Path is the expansion's (backend.Expansion.Path).
	Path  string
	Query filtersql.ExpandQuery
	Statement
}

// ExpansionOf is the statement of req's expansion at i
// (backend.ListRequest.Expand) for owners, the normalized keys of the rows
// that own it: the page's rows' (backend.ListSink.Keys), or those its
// parent read (backend.ListSink.ExpandedKeys). It is scoped as the list was
// (filtersql.BuildExpandQuery) and reads its target's columns. No owners
// need none, and the Expansion is then the zero value.
func ExpansionOf(untyped filtersql.Dialect, req backend.ListRequest, i int, owners []core.Key) (Expansion, error) {
	if len(owners) == 0 {
		return Expansion{}, nil
	}
	e := req.Expand[i]
	owner := req.Resource
	if e.Parent >= 0 {
		owner = req.Expand[e.Parent].Target
	}
	d, err := Typed(untyped, req.Catalog, owner)
	if err != nil {
		return Expansion{}, err
	}
	scope := req.List.RelationScope()
	// A list following its rows' tenants names the column on its own
	// table; each owner's is its own.
	if scope.RowTenant != "" {
		scope.RowTenant = e.RowTenant
	}
	q, err := filtersql.BuildExpandQuery(e.Relation, d, owners, expandColumns(e.Target, e.Columns),
		filtersql.WithIncludeRelationScope(scope), filtersql.WithIncludeOwner(owner.Schema),
		filtersql.WithMaxIncludePerRelation(e.PerOwner))
	if err != nil {
		return Expansion{}, err
	}
	compiled := Expansion{Path: e.Path, Query: q, Statement: Statement{SQL: q.SQL, Args: q.Args}}
	return compiled, nil
}
