package quarry

import (
	"context"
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

// Query is an immutable list expression bound to one resource.
type Query[T any] struct {
	// expr is never changed once a Query holds it: a method that refines
	// the expression changes a copy (refined). Held by pointer, a Query is
	// one word, so each of its methods, compiled again for every row type
	// an application binds, copies a word rather than the list parameters.
	expr *queryExpr[T]
}

// queryExpr is a Query's expression.
type queryExpr[T any] struct {
	resource *Resource[T]
	params   client.ListParams[T]
	takeZero bool
}

// refined is a copy of q's expression for a method to change; the zero
// Query's is bound to no resource, which Request refuses.
func refined[T any](q Query[T]) *queryExpr[T] {
	if q.expr == nil {
		empty := &queryExpr[T]{}
		return empty
	}
	copied := *q.expr
	expr := &copied
	return expr
}

// Query starts a list with the resource's defaults.
func (r *Resource[T]) Query() Query[T] {
	q := Query[T]{expr: &queryExpr[T]{resource: r}}
	return q
}

// Where requires every condition, in addition to the preceding conditions.
func (q Query[T]) Where(conditions ...client.Cond[T]) Query[T] {
	expr := refined(q)
	all := append([]client.Cond[T]{expr.params.Filter}, conditions...)
	expr.params.Filter = client.And(all...)
	next := Query[T]{expr: expr}
	return next
}

// OrderBy appends sort keys in priority order.
func (q Query[T]) OrderBy(orders ...client.Order[T]) Query[T] {
	expr := refined(q)
	// A new array: the queries refined from the same one share its sort.
	sort := make(client.Sort[T], 0, len(expr.params.Sort)+len(orders))
	sort = append(sort, expr.params.Sort...)
	sort = append(sort, orders...)
	expr.params.Sort = sort
	next := Query[T]{expr: expr}
	return next
}

// Take sets the requested page size. Zero has the list parser's no-rows semantics.
func (q Query[T]) Take(size int) Query[T] {
	expr := refined(q)
	expr.params.PageSize = size
	expr.takeZero = size == 0
	next := Query[T]{expr: expr}
	return next
}

// After continues from the given cursor.
func (q Query[T]) After(cursor filter.Cursor) Query[T] {
	expr := refined(q)
	expr.params.Cursor = string(cursor)
	next := Query[T]{expr: expr}
	return next
}

// Request seals the expression through the same parser as a client request.
func (q Query[T]) Request() (*ListRequest, error) {
	if q.expr == nil || q.expr.resource == nil {
		err := errors.New("quarry: query needs a resource")
		return nil, err
	}
	p := q.expr.params
	p.NoRows = q.expr.takeZero || p.NoRows
	values, err := p.Untyped().Values()
	if err != nil {
		return nil, err
	}
	req, err := q.expr.resource.table.ParseList(values)
	return req, err
}

// Page reads one page under scope.
func (q Query[T]) Page(ctx context.Context, scope Scope, opts ...ListOption) (*filter.Page[T], error) {
	req, err := q.Request()
	if err != nil {
		return nil, err
	}
	page, err := q.expr.resource.List(ctx, req, scope, opts...)
	return page, err
}

// First returns the first row and whether one matched.
func (q Query[T]) First(ctx context.Context, scope Scope, opts ...ListOption) (T, bool, error) {
	var zero T
	req, err := q.Request()
	if err != nil {
		return zero, false, err
	}
	engine.SetPageSize((*engine.ListRequest)(req), 1)
	read, err := q.expr.resource.table.listRows(ctx, req, scope, opts)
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
// It is a function rather than a method so that only the row types whose
// queries count or facet compile it, as a method would be for every one.
func populationRequest[T any](ctx context.Context, q Query[T], scope Scope, total client.Total, facets []string) (*ListRequest, error) {
	expr := refined(q)
	expr.params.IncludeTotal = total
	expr.params.Facets = facets
	p := expr.params
	shapesRows := p.PageSize != 0 || p.Cursor != "" || len(p.Sort) != 0 || len(p.Include) != 0 || len(p.Expand) != 0
	if !shapesRows {
		expr.takeZero = true
	}
	population := Query[T]{expr: expr}
	req, err := population.Request()
	if err != nil || req.NoRows() {
		return req, err
	}
	req, err = expr.resource.table.population(ctx, req, scope)
	return req, err
}

// Count returns the size of the scoped matching population, counted as a
// request's exact total is: at most the resource's TotalsUpTo rows, a
// count that stops there reporting AtLeast, and E2067 on a resource that
// answers estimated totals alone (EstimatedTotalsOnly). Table.Count
// counts a nil request's rows unbounded.
func (q Query[T]) Count(ctx context.Context, scope Scope, opts ...ListOption) (RowCount, error) {
	req, err := populationRequest(ctx, q, scope, client.TotalExact, nil)
	if err != nil {
		return RowCount{}, err
	}
	total, err := q.expr.resource.table.listTotal(ctx, req, scope, opts)
	return total, err
}

// All walks pages by cursor. Each iteration starts from the query's initial cursor.
func (q Query[T]) All(ctx context.Context, scope Scope, opts ...ListOption) iter.Seq2[T, error] {
	walk := func(yield func(T, error) bool) {
		walkQuery(ctx, q, scope, opts, yield)
	}
	return walk
}

// walkQuery is All's iteration. It is a function rather than All's own
// closure: the compiler copies the closure into each wrapper of All it
// inlines, and the walk is compiled once for each row type.
func walkQuery[T any](ctx context.Context, q Query[T], scope Scope, opts []ListOption, yield func(T, error) bool) {
	var zero T
	req, err := q.Request()
	if err != nil {
		yield(zero, err)
		return
	}
	table := q.expr.resource.table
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
func Matching[T any](q Query[T]) Target {
	req, err := q.Request()
	if err != nil {
		target := engine.FailedTarget(err)
		return target
	}
	if q.expr.params.PageSize != 0 || q.expr.takeZero || q.expr.params.Cursor != "" {
		err = errors.New("quarry: a matching write target cannot specify a page size or cursor")
		target := engine.FailedTarget(err)
		return target
	}
	target := ByFilter(req.Filter())
	return target
}

// Projection reads a query's page into U under the field mask derived from U.
type Projection[T, U any] struct {
	query Query[T]
	err   error
}

// Into selects the response members of U. The resource resolves their JSON names
// to its own field vocabulary before its list parser validates the mask.
func (q Query[T]) Into[U any]() Projection[T, U] {
	project := Projection[T, U]{query: q}
	if q.expr == nil || q.expr.resource == nil {
		project.err = fmt.Errorf("quarry: projection needs a resource")
		return project
	}
	names, err := engine.Of(q.expr.resource.table).Core.ProjectedFields(reflect.TypeFor[U]())
	if err != nil {
		project.err = err
		return project
	}
	expr := refined(q)
	expr.params.Fields = slices.Concat(expr.params.Fields, names)
	project.query = Query[T]{expr: expr}
	return project
}

// Page selects the projected columns and preserves every page envelope member.
func (p Projection[T, U]) Page(ctx context.Context, scope Scope, opts ...ListOption) (*filter.Page[U], error) {
	if p.err != nil {
		return nil, p.err
	}
	req, err := p.query.Request()
	if err != nil {
		return nil, err
	}
	page, err := p.query.expr.resource.ListPartial(ctx, req, scope, opts...)
	if err != nil {
		return nil, err
	}
	projected := make([]U, len(page.Items))
	out := engine.WithItems(page, projected)
	decoder := exactjson.For(reflect.TypeFor[U]())
	for i := range page.Items {
		data, encodeErr := json.Marshal(&page.Items[i])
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
func (q Query[T]) Include(fields ...interface{ IncludeField() client.IncludeField[T] }) Query[T] {
	expr := refined(q)
	names := slices.Clone(expr.params.Include)
	for _, f := range fields {
		name := string(f.IncludeField())
		names = append(names, name)
	}
	expr.params.Include = names
	next := Query[T]{expr: expr}
	return next
}

// Expand adds relations whose target rows the page carries.
func (q Query[T]) Expand(fields ...interface{ ExpandField() client.ExpandField[T] }) Query[T] {
	expr := refined(q)
	names := slices.Clone(expr.params.Expand)
	for _, f := range fields {
		name := string(f.ExpandField())
		names = append(names, name)
	}
	expr.params.Expand = names
	next := Query[T]{expr: expr}
	return next
}

// Bucket is the count of rows grouped under a typed facet key.
type Bucket[V any] struct {
	Key   V
	Count int64
}

// Facet counts the scoped matching population by field. Range buckets use
// their declared string labels. Terms buckets use the field's key type.
func (q Query[T]) Facet[V any](ctx context.Context, scope Scope, field interface {
	FacetField() client.FacetField[T, V]
}, opts ...ListOption) ([]Bucket[V], error) {
	name := string(field.FacetField())
	req, err := populationRequest(ctx, q, scope, "", []string{name})
	if err != nil {
		return nil, err
	}
	read, err := q.expr.resource.table.listRows(ctx, req, scope, opts)
	if err != nil {
		return nil, err
	}
	result := read.Facets[name]
	buckets := make([]Bucket[V], 0, len(result))
	for _, raw := range result {
		var key V
		value := reflect.ValueOf(&key).Elem()
		kind := value.Kind()
		if kind == reflect.String {
			value.SetString(raw.Key)
		} else {
			err = json.Unmarshal([]byte(raw.Key), &key)
			if err != nil {
				err = fmt.Errorf("quarry: decoding facet %s key %q: %w", name, raw.Key, err)
				return nil, err
			}
		}
		buckets = append(buckets, Bucket[V]{Key: key, Count: raw.Count})
	}
	return buckets, nil
}
