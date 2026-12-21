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
	resource *Resource[T]
	params   client.ListParams[T]
	takeZero bool
}

// Query starts a list with the resource's defaults.
func (r *Resource[T]) Query() Query[T] {
	q := Query[T]{resource: r}
	return q
}

// Where requires every condition, in addition to the preceding conditions.
func (q Query[T]) Where(conditions ...client.Cond[T]) Query[T] {
	all := append([]client.Cond[T]{q.params.Filter}, conditions...)
	q.params.Filter = client.And(all...)
	return q
}

// OrderBy appends sort keys in priority order.
func (q Query[T]) OrderBy(orders ...client.Order[T]) Query[T] {
	q.params.Sort = slices.Concat(q.params.Sort, orders)
	return q
}

// Take sets the requested page size. Zero has the list parser's no-rows semantics.
func (q Query[T]) Take(size int) Query[T] {
	q.params.PageSize = size
	q.takeZero = size == 0
	return q
}

// After continues from the given cursor.
func (q Query[T]) After(cursor filter.Cursor) Query[T] {
	q.params.Cursor = string(cursor)
	return q
}

// Request seals the expression through the same parser as a client request.
func (q Query[T]) Request() (*ListRequest, error) {
	if q.resource == nil {
		err := errors.New("quarry: query needs a resource")
		return nil, err
	}
	p := q.params
	p.NoRows = q.takeZero || p.NoRows
	values, err := p.Values()
	if err != nil {
		return nil, err
	}
	req, err := q.resource.table.ParseList(values)
	return req, err
}

// Page reads one page under scope.
func (q Query[T]) Page(ctx context.Context, scope Scope, opts ...ListOption) (*filter.Page[T], error) {
	req, err := q.Request()
	if err != nil {
		return nil, err
	}
	page, err := q.resource.List(ctx, req, scope, opts...)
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
	page, err := q.resource.List(ctx, req, scope, opts...)
	if err != nil || len(page.Items) == 0 {
		return zero, false, err
	}
	item := page.Items[0]
	return item, true, nil
}

// populationRequest preserves parser checks on any row-shaping options before
// removing them for the totals-only request that the list route executes.
func (q Query[T]) populationRequest(ctx context.Context, scope Scope, total client.Total, facets []string) (*ListRequest, error) {
	q.params.IncludeTotal = total
	q.params.Facets = facets
	p := q.params
	shapesRows := p.PageSize != 0 || p.Cursor != "" || len(p.Sort) != 0 || len(p.Include) != 0 || len(p.Expand) != 0
	if !shapesRows {
		q.takeZero = true
	}
	req, err := q.Request()
	if err != nil || req.NoRows() {
		return req, err
	}
	population, err := engine.Of(q.resource.table).Core.Population(ctx, (*engine.ListRequest)(req), engine.Scope(scope))
	converted := (*ListRequest)(population)
	return converted, err
}

// Count returns the size of the scoped matching population, counted as a
// request's exact total is: at most the resource's TotalsUpTo rows, a
// count that stops there reporting AtLeast, and E2067 on a resource that
// answers estimated totals alone (EstimatedTotalsOnly). Table.Count
// counts a nil request's rows unbounded.
func (q Query[T]) Count(ctx context.Context, scope Scope, opts ...ListOption) (RowCount, error) {
	req, err := q.populationRequest(ctx, scope, client.TotalExact, nil)
	if err != nil {
		return RowCount{}, err
	}
	page, err := q.resource.List(ctx, req, scope, opts...)
	if err != nil {
		return RowCount{}, err
	}
	if page.PageInfo.TotalCount == nil {
		err = fmt.Errorf("quarry: %s: exact count missing from page", q.resource.table.Name())
		return RowCount{}, err
	}
	total := RowCount{N: *page.PageInfo.TotalCount, AtLeast: page.PageInfo.TotalCountAtLeast}
	return total, nil
}

// All walks pages by cursor. Each iteration starts from the query's initial cursor.
func (q Query[T]) All(ctx context.Context, scope Scope, opts ...ListOption) iter.Seq2[T, error] {
	walk := func(yield func(T, error) bool) {
		req, err := q.Request()
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}
		for {
			page, readErr := q.resource.List(ctx, req, scope, opts...)
			if readErr != nil {
				var zero T
				yield(zero, readErr)
				return
			}
			for _, item := range page.Items {
				if !yield(item, nil) {
					return
				}
			}
			if !page.PageInfo.HasNextPage {
				return
			}
			// The filter stays fixed. Time-dependent scope policies apply at each read.
			now := engine.Of(q.resource.table).Core.Cfg.Now()
			engine.ContinueList((*engine.ListRequest)(req), string(page.PageInfo.EndCursor), now)
		}
	}
	return walk
}

// Matching targets the rows satisfying q's filter. A page boundary is refused:
// a write cannot interpret it as a bound on the rows it will change.
func Matching[T any](q Query[T]) Target {
	req, err := q.Request()
	if err != nil {
		target := engine.FailedTarget(err)
		return target
	}
	if q.params.PageSize != 0 || q.takeZero || q.params.Cursor != "" {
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
	if q.resource == nil {
		project.err = fmt.Errorf("quarry: projection needs a resource")
		return project
	}
	names, err := engine.Of(q.resource.table).Core.ProjectedFields(reflect.TypeFor[U]())
	if err != nil {
		project.err = err
		return project
	}
	project.query.params.Fields = append(project.query.params.Fields, names...)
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
	page, err := p.query.resource.ListPartial(ctx, req, scope, opts...)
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
	names := slices.Clone(q.params.Include)
	for _, f := range fields {
		name := string(f.IncludeField())
		names = append(names, name)
	}
	q.params.Include = names
	return q
}

// Expand adds relations whose target rows the page carries.
func (q Query[T]) Expand(fields ...interface{ ExpandField() client.ExpandField[T] }) Query[T] {
	names := slices.Clone(q.params.Expand)
	for _, f := range fields {
		name := string(f.ExpandField())
		names = append(names, name)
	}
	q.params.Expand = names
	return q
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
	req, err := q.populationRequest(ctx, scope, "", []string{name})
	if err != nil {
		return nil, err
	}
	page, err := q.resource.List(ctx, req, scope, opts...)
	if err != nil {
		return nil, err
	}
	result := page.Facets[name]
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
