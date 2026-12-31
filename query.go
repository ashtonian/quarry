package quarry

import (
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/exactjson"
)

// Query is an immutable list expression bound to one resource: every
// method that refines it returns a new Query and leaves its receiver as it
// was, so queries refined from the same one share nothing they change. A
// Query comes from Resource.Query; the zero Query is bound to no resource,
// which Request refuses.
//
// A method that refines a Query is a copy and one call, which the compiler
// inlines into its caller: a chain that ends in a read keeps its queries on
// the caller's stack, and only a Query that outlives the function building
// it is allocated.
type Query[T any] struct {
	expr queryExpr
}

// queryExpr is a Query without its row type: the resource's table, the
// list request so far and whether it asks for no rows. A Query's methods
// convert their typed arguments and leave the rest to it, so what does not
// name T compiles once rather than for each row type an application binds.
type queryExpr struct {
	table    *Table
	params   client.ListQuery
	takeZero bool
}

// Query starts a list with the resource's defaults.
func (r *Resource[T]) Query() *Query[T] {
	q := &Query[T]{expr: queryExpr{table: r.table}}
	return q
}

// Where requires every condition, in addition to the preceding conditions.
func (q *Query[T]) Where(conditions ...client.Cond[T]) *Query[T] {
	next := &Query[T]{expr: q.expr}
	refineWhere(&next.expr, conditions)
	return next
}

// refineWhere is Where on e, a copy of the receiver's expression.
func refineWhere[T any](e *queryExpr, conditions []client.Cond[T]) {
	filters := make([]client.Filter, 0, len(conditions)+1)
	filters = append(filters, e.params.Filter)
	for _, condition := range conditions {
		filters = append(filters, client.Filter(condition))
	}
	e.params.Filter = client.AllOf(filters...)
}

// OrderBy appends sort keys in priority order.
func (q *Query[T]) OrderBy(orders ...client.Order[T]) *Query[T] {
	next := &Query[T]{expr: q.expr}
	refineOrderBy(&next.expr, orders)
	return next
}

// refineOrderBy is OrderBy on e, a copy of the receiver's expression.
func refineOrderBy[T any](e *queryExpr, orders []client.Order[T]) {
	// A new array: the queries refined from the same one share its sort.
	sort := make([]client.Ordering, 0, len(e.params.Sort)+len(orders))
	sort = append(sort, e.params.Sort...)
	for _, order := range orders {
		sort = append(sort, client.Ordering(order))
	}
	e.params.Sort = sort
}

// Take sets the requested page size. Zero has the list parser's no-rows semantics.
func (q *Query[T]) Take(size int) *Query[T] {
	next := &Query[T]{expr: q.expr}
	next.expr.params.PageSize = size
	next.expr.takeZero = size == 0
	return next
}

// Offset skips n rows of the query's order, on a resource that offers offset
// paging (OffsetPaging). All skips them once, then walks on by cursor.
func (q *Query[T]) Offset(n int) *Query[T] {
	next := &Query[T]{expr: q.expr}
	next.expr.params.Offset = n
	return next
}

// After continues from the given cursor.
func (q *Query[T]) After(cursor filter.Cursor) *Query[T] {
	next := &Query[T]{expr: q.expr}
	next.expr.params.Cursor = string(cursor)
	return next
}

// Request is the query as a list request, validated against its resource as
// a client's is, under the limits of a list the server builds
// (Table.ParseServerList): any number of values in a set and of conditions,
// at any cost.
func (q *Query[T]) Request() (*ListRequest, error) {
	req, err := q.expr.request()
	return req, err
}

// request is Query.Request.
func (e *queryExpr) request() (*ListRequest, error) {
	if e.table == nil {
		err := errors.New("quarry: query needs a resource")
		return nil, err
	}
	p := e.params
	p.NoRows = e.takeZero || p.NoRows
	values, err := p.Values()
	if err != nil {
		return nil, err
	}
	listRequest, err := engine.Of(e.table).ParseList(values, engine.ServerLimits())
	req := (*ListRequest)(listRequest)
	return req, err
}

// rowsRequest is the request of the query's rows alone, for a read that
// returns none of the rows related to them. What the query includes and
// expands is validated before it is left out.
func (e *queryExpr) rowsRequest() (*ListRequest, error) {
	req, err := e.request()
	if err != nil {
		return nil, err
	}
	engine.RowsAlone((*engine.ListRequest)(req))
	return req, nil
}

// Page reads one page under scope, as Resource.List reads the query's
// request: its rows, and the related keys and rows the query includes and
// expands, which First and All leave unread.
func (q *Query[T]) Page(ctx context.Context, scope Scope, opts ...ListOption) (*filter.Page[T], error) {
	req, err := q.expr.request()
	if err != nil {
		return nil, err
	}
	read, err := q.expr.table.listRows(ctx, req, scope, opts)
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[T](read)
	return page, nil
}

// First returns the first row and whether one matched. It reads that row
// alone: what the query includes and expands is read by Page.
func (q *Query[T]) First(ctx context.Context, scope Scope, opts ...ListOption) (T, bool, error) {
	var zero T
	req, err := q.expr.rowsRequest()
	if err != nil {
		return zero, false, err
	}
	engine.SetPageSize((*engine.ListRequest)(req), 1)
	read, err := q.expr.table.listRows(ctx, req, scope, opts)
	if err != nil {
		return zero, false, err
	}
	items := engine.TypedRows[T](read.Rows)
	if len(items) == 0 {
		return zero, false, nil
	}
	first := items[0]
	return first, true, nil
}

// populationRequest preserves parser checks on any row-shaping options before
// removing them for the totals-only request that the list route executes.
func (e *queryExpr) populationRequest(ctx context.Context, scope Scope, total client.Total, facets []string) (*ListRequest, error) {
	population := *e
	population.params.IncludeTotal = total
	population.params.Facets = facets
	p := population.params
	shapesRows := p.PageSize != 0 || p.Cursor != "" || p.Offset != 0 || len(p.Sort) != 0 || len(p.Include) != 0 || len(p.Expand) != 0
	if !shapesRows {
		population.takeZero = true
	}
	req, err := population.request()
	if err != nil || req.NoRows() {
		return req, err
	}
	req, err = e.table.population(ctx, req, scope)
	return req, err
}

// Count returns the size of the scoped matching population, counted as a
// request's exact total is: at most the resource's TotalsUpTo rows, a
// count that stops there reporting AtLeast, and E2067 on a resource that
// answers estimated totals alone (EstimatedTotalsOnly). Table.Count
// counts a nil request's rows unbounded.
func (q *Query[T]) Count(ctx context.Context, scope Scope, opts ...ListOption) (RowCount, error) {
	total, err := q.expr.count(ctx, scope, opts)
	return total, err
}

// count is Query.Count.
func (e *queryExpr) count(ctx context.Context, scope Scope, opts []ListOption) (RowCount, error) {
	req, err := e.populationRequest(ctx, scope, client.TotalExact, nil)
	if err != nil {
		return RowCount{}, err
	}
	total, err := e.table.listTotal(ctx, req, scope, opts)
	return total, err
}

// All walks pages by cursor. Each iteration starts from the query's initial
// cursor. It reads the rows alone: what the query includes and expands is
// read by Page.
func (q *Query[T]) All(ctx context.Context, scope Scope, opts ...ListOption) iter.Seq2[T, error] {
	walk := func(yield func(T, error) bool) {
		walkQuery(ctx, &q.expr, scope, opts, yield)
	}
	return walk
}

// walkQuery is All's iteration. It is a function rather than All's own
// closure: the compiler copies the closure into each wrapper of All it
// inlines, and the walk is compiled once for each row type.
func walkQuery[T any](ctx context.Context, e *queryExpr, scope Scope, opts []ListOption, yield func(T, error) bool) {
	var zero T
	req, err := e.rowsRequest()
	if err != nil {
		yield(zero, err)
		return
	}
	table := e.table
	for {
		read, readErr := table.listRows(ctx, req, scope, opts)
		if readErr != nil {
			yield(zero, readErr)
			return
		}
		for _, item := range engine.TypedRows[T](read.Rows) {
			if !yield(item, nil) {
				return
			}
		}
		if !read.PageInfo.HasNextPage {
			return
		}
		table.continueList(req, read.PageInfo.EndCursor)
	}
}

// listRows reads the page of req under s, as List does, without its row
// type.
func (t *Table) listRows(ctx context.Context, req *ListRequest, s Scope, opts []ListOption) (engine.RowsPage, error) {
	read, _, err := engine.Of(t).Core.ListRows(ctx, (*engine.ListRequest)(req), engine.Scope(s), opts, false)
	return read, err
}

// continueList turns req into the request for the page after cursor, read
// at the resource clock's time: the filter stays fixed, and time-dependent
// scope policies apply at each read.
func (t *Table) continueList(req *ListRequest, cursor filter.Cursor) {
	now := engine.Of(t).Core.Cfg.Now()
	engine.ContinueList((*engine.ListRequest)(req), string(cursor), now)
}

// population is req as the request for the population it matches, the
// totals-only request a count or a facet reads.
func (t *Table) population(ctx context.Context, req *ListRequest, s Scope) (*ListRequest, error) {
	population, err := engine.Of(t).Core.Population(ctx, (*engine.ListRequest)(req), engine.Scope(s))
	converted := (*ListRequest)(population)
	return converted, err
}

// listTotal is the exact total of the list of req under s.
func (t *Table) listTotal(ctx context.Context, req *ListRequest, s Scope, opts []ListOption) (RowCount, error) {
	read, err := t.listRows(ctx, req, s, opts)
	if err != nil {
		return RowCount{}, err
	}
	if read.PageInfo.TotalCount == nil {
		err = fmt.Errorf("quarry: %s: exact count missing from page", t.Name())
		return RowCount{}, err
	}
	total := RowCount{N: *read.PageInfo.TotalCount, AtLeast: read.PageInfo.TotalCountAtLeast}
	return total, nil
}

// Matching targets the rows satisfying q's filter. A page boundary is refused:
// a write cannot interpret it as a bound on the rows it will change.
func Matching[T any](q *Query[T]) Target {
	if q == nil {
		noQuery := errors.New("quarry: a matching write target needs a query")
		target := engine.FailedTarget(noQuery)
		return target
	}
	target := q.expr.matching()
	return target
}

// matching is Matching.
func (e *queryExpr) matching() Target {
	req, err := e.request()
	if err != nil {
		target := engine.FailedTarget(err)
		return target
	}
	if e.params.PageSize != 0 || e.takeZero || e.params.Cursor != "" || e.params.Offset != 0 {
		err = errors.New("quarry: a matching write target cannot specify a page size, cursor or offset")
		target := engine.FailedTarget(err)
		return target
	}
	target := ByFilter(req.Filter())
	return target
}

// Projection reads a query's page into U under the field mask derived from U.
type Projection[T, U any] struct {
	expr queryExpr
	err  error
}

// Into selects the response members of U. The resource resolves their JSON names
// to its own field vocabulary before its list parser validates the mask.
func (q *Query[T]) Into[U any]() Projection[T, U] {
	if q.expr.table == nil {
		unbound := errors.New("quarry: projection needs a resource")
		refused := Projection[T, U]{err: unbound}
		return refused
	}
	names, err := engine.Of(q.expr.table).Core.ProjectedFields(reflect.TypeFor[U]())
	if err != nil {
		refused := Projection[T, U]{err: err}
		return refused
	}
	project := Projection[T, U]{expr: q.expr}
	project.expr.params.Fields = slices.Concat(q.expr.params.Fields, names)
	return project
}

// Page selects the projected columns and preserves every page envelope
// member, as Resource.ListPartial reads the query's request.
func (p Projection[T, U]) Page(ctx context.Context, scope Scope, opts ...ListOption) (*filter.Page[U], error) {
	if p.err != nil {
		return nil, p.err
	}
	req, err := p.expr.request()
	if err != nil {
		return nil, err
	}
	read, mask, err := engine.Of(p.expr.table).Core.ListRows(ctx, (*engine.ListRequest)(req), engine.Scope(scope), opts, true)
	if err != nil {
		return nil, err
	}
	items := partialItems(engine.PageItems[T](read), mask)
	projected := make([]U, len(items))
	out := engine.WithItems(read.Page, projected)
	decoder := exactjson.For(reflect.TypeFor[U]())
	for i := range items {
		data, encodeErr := json.Marshal(&items[i])
		if encodeErr != nil {
			return nil, encodeErr
		}
		err = decoder.Unmarshal(data, &out.Items[i])
		if err != nil {
			typ := reflect.TypeFor[U]()
			name := gowalker.TypeText(typ)
			err = fmt.Errorf("quarry: projecting item %d into %s: %w", i, name, err)
			return nil, err
		}
	}
	return out, nil
}

// Include adds relations whose target keys the page carries.
func (q *Query[T]) Include(fields ...interface{ IncludeField() client.IncludeField[T] }) *Query[T] {
	next := &Query[T]{expr: q.expr}
	refineInclude(&next.expr, fields)
	return next
}

// refineInclude is Include on e, a copy of the receiver's expression.
func refineInclude[T any](e *queryExpr, fields []interface{ IncludeField() client.IncludeField[T] }) {
	names := slices.Clone(e.params.Include)
	for _, f := range fields {
		name := string(f.IncludeField())
		names = append(names, name)
	}
	e.params.Include = names
}

// Expand adds relations whose target rows the page carries.
func (q *Query[T]) Expand(fields ...interface{ ExpandField() client.ExpandField[T] }) *Query[T] {
	next := &Query[T]{expr: q.expr}
	refineExpand(&next.expr, fields)
	return next
}

// refineExpand is Expand on e, a copy of the receiver's expression.
func refineExpand[T any](e *queryExpr, fields []interface{ ExpandField() client.ExpandField[T] }) {
	names := slices.Clone(e.params.Expand)
	for _, f := range fields {
		name := string(f.ExpandField())
		names = append(names, name)
	}
	e.params.Expand = names
}

// Bucket is the count of rows grouped under a typed facet key.
type Bucket[V any] struct {
	Key   V
	Count int64
}

// Facet counts the scoped matching population by field. Range buckets use
// their declared string labels. Terms buckets use the field's key type: a
// string, a type that reads its text (time.Time, uuid.UUID), or one the key
// decodes into as JSON, such as a number. A key V does not take is an error
// that names both.
func (q *Query[T]) Facet[V any](ctx context.Context, scope Scope, field interface {
	FacetField() client.FacetField[T, V]
}, opts ...ListOption) ([]Bucket[V], error) {
	name := string(field.FacetField())
	req, err := q.expr.populationRequest(ctx, scope, "", []string{name})
	if err != nil {
		return nil, err
	}
	read, err := q.expr.table.listRows(ctx, req, scope, opts)
	if err != nil {
		return nil, err
	}
	result := read.Facets[name]
	buckets := make([]Bucket[V], 0, len(result))
	for _, raw := range result {
		var key V
		err = decodeFacetKey(raw.Key, &key)
		if err != nil {
			err = fmt.Errorf("quarry: decoding facet %s key %q as %s: %w", name, raw.Key, gowalker.TypeText(reflect.TypeFor[V]()), err)
			return nil, err
		}
		buckets = append(buckets, Bucket[V]{Key: key, Count: raw.Count})
	}
	return buckets, nil
}

// decodeFacetKey reads a bucket's key into the value key points to: as it is
// into a string, through a type's own text decoder, and as JSON otherwise.
func decodeFacetKey(text string, key any) error {
	value := reflect.ValueOf(key).Elem()
	kind := value.Kind()
	if kind == reflect.String {
		value.SetString(text)
		return nil
	}
	decoder, readsText := key.(encoding.TextUnmarshaler)
	if readsText {
		err := decoder.UnmarshalText([]byte(text))
		return err
	}
	err := json.Unmarshal([]byte(text), key)
	return err
}
