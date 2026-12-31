package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/jsonmask"
	"github.com/ashtonian/quarry/quarryerr"
)

// Route is one entry of the route table: what a binding registers in its
// router's syntax, and the function that serves it. A description of the
// routes, such as quarryopenapi's OpenAPI document, reads the table
// instead of restating it.
type Route struct {
	// Operation is the verb the route serves; "" for a schema route.
	Operation quarry.Operation
	// Method is the HTTP method the route takes.
	Method string
	// Path is the route's path below where it is mounted: "" for the
	// collection, and otherwise segments separated by "/", each a literal
	// ("query", "restore", "schemas") or a parameter in braces named for
	// what it holds ("{id}", "{warehouse_id}/{sku}", "{resource}").
	Path string
	// Params are the names of Path's parameters, in order: an item route's
	// key columns, a schema route's "resource". The binding passes their
	// values, unescaped, as Request.Params.
	Params []string
	// BodyLimit is the most bytes of body the route reads, 0 for a route
	// that reads none; a longer body is E2136. A binding that reads a body
	// whole before the route does, to transcode it, reads at most one byte
	// more, so the route still refuses it.
	BodyLimit int
	// PageSize is the rows a list route answers a request that names no page
	// size, under the bounds WithListOptions gives; 0 for any other route.
	PageSize int
	// Tagged reports that the route names a row's state with an entity-tag
	// (WithTagger): a one-row answer sends it as ETag, a get answers 304
	// to an If-None-Match naming it, and a one-row write holds If-Match and
	// If-None-Match to it. False for a schema route, whose document's
	// revision is its tag whatever the options.
	Tagged bool
	// RequiresPrecondition reports that the route writes no existing row
	// whose state the request does not name (RequirePreconditions), each
	// refusal a 428:
	//
	//   - PUT, PATCH and DELETE {item} are refused without If-Match, E2095.
	//   - PATCH and DELETE {collection}, the batch routes, are refused
	//     without If-Match, E2095, and hold it only as "*", any state: one
	//     tag names one row's state, and is E2094.
	//   - POST {collection} with resolution=merge writes the existing row,
	//     and is held as a batch is. Any other create needs no If-Match,
	//     and the field is false where the resource serves no update, so
	//     no merge.
	//
	// False for a restore, whose row no response tags.
	RequiresPrecondition bool
	// Serve answers one request. A Response with no error is the answer,
	// or the problem a refusal is answered with. An error with no Response
	// is the application's to answer: its own error from the scope
	// function, or a failure no request is to blame for (a context that
	// ended, a database gone). A Response with an error is a server failure
	// Serve answered without disclosing it (a schema that did not encode):
	// send the Response, and report the error.
	Serve func(ctx context.Context, req Request) (Response, error)
}

// ScopeFunc is the application's authentication of a request: the scope
// its verbs run under, or an error the route returns as it is, for the
// application to answer (401, 403).
type ScopeFunc func(ctx context.Context, req Request) (quarry.Scope, error)

// PatchOptionsFunc gives the options a request's create, replace and
// patch bodies are parsed with: request-scoped validators and policies
// that close over the caller's identity (quarry.WithPatchConstraints,
// quarry.WithPatchValidators), and what a patch breaks left to the update's
// judge (quarry.WithPatchFindings, with WithUpdateOptions).
type PatchOptionsFunc func(ctx context.Context, req Request) ([]quarry.PatchOption, error)

// UpdateOptionsFunc gives the options a request's update, replace or
// restore runs with, such as the application's own judgment of the rows it
// would leave (quarry.Judge). The request's method tells them apart: PATCH,
// PUT and POST.
type UpdateOptionsFunc func(ctx context.Context, req Request) ([]quarry.UpdateOption, error)

// Option configures Routes.
type Option func(*options)

type options struct {
	// tagger is the Tagger WithTagger named, and views the ViewFunc
	// WithViews named, each without its row type: Routes holds the row type
	// to its resource's.
	tagger  *rowTagger
	views   *rowViews
	require bool
	patch   PatchOptionsFunc
	update  UpdateOptionsFunc
	list    []quarry.ListParseOption
}

// WithTagger has the routes name each row's state with tagger: a one-row
// answer sends its ETag, a GET answers 304 for an If-None-Match that names
// it, and a one-row write holds If-Match and If-None-Match to it: in the
// write's own statement where the tagger is an Expecter and If-Match names one
// tag, and under the row's lock otherwise (Conditional). Without one no route sends an ETag, and a
// request whose If-Match names a tag is 412. Routes refuses a tagger of
// another row type.
func WithTagger[T any](tagger Tagger[T]) Option {
	untyped := untypedTagger(tagger)
	withTagger := func(o *options) { o.tagger = untyped }
	return withTagger
}

// RequirePreconditions has every write of an existing row carry If-Match,
// and refuses one without it, 428 E2095: a one-row patch, replace or delete,
// a batch patch or delete, and a create that merges into the existing row.
// The header names the state the client read, or is "*" to write whatever
// state the row is in, so no client overwrites a change it has not seen
// without saying so. A batch and a merge hold it only as "*", since one tag
// names one row's state; their refusal names the item route, which takes a
// tag. A restore needs none: no response carries a soft-deleted row's tag, so
// a client has none to send. Route.RequiresPrecondition says which routes it
// holds.
// Routes refuses the option without a tagger.
func RequirePreconditions() Option {
	requirePreconditions := func(o *options) { o.require = true }
	return requirePreconditions
}

// WithPatchOptions has each create, replace and patch body parsed with
// the options fn gives for its request.
func WithPatchOptions(fn PatchOptionsFunc) Option {
	withPatchOptions := func(o *options) { o.patch = fn }
	return withPatchOptions
}

// WithUpdateOptions has each update, replace and restore run with the
// options fn gives for its request. An error a quarry.Judge among them
// returns is answered as the verb's own errors are: a quarryerr.Error as its
// problem, and any other returned to the application (Route.Serve).
func WithUpdateOptions(fn UpdateOptionsFunc) Option {
	withUpdateOptions := func(o *options) { o.update = fn }
	return withUpdateOptions
}

// WithListOptions has every list parsed with opts, whichever form its
// request takes: quarry.PageBounds gives these routes a default page size of
// their own, above or below the resource's, and may lower its maximum, while
// lists the server reads for itself keep the resource's sizes. Routes refuses
// them for a resource that serves no list, and bounds that are none.
func WithListOptions(opts ...quarry.ListParseOption) Option {
	withListOptions := func(o *options) { o.list = append(o.list, opts...) }
	return withListOptions
}

// ViewFunc picks the view of a resource a request sees: the resource
// itself, or one of its views (quarry.Resource.WithPaths), such as its
// tenant's declared fields. It is the function RegisterResourceViews
// takes.
type ViewFunc[T any] func(ctx context.Context) (*quarry.Resource[T], error)

// rowViews is a ViewFunc without its row type (untypedViews).
type rowViews struct {
	// rowType is the function's T, and source its own type, which Routes
	// names when T is not its resource's.
	rowType reflect.Type
	source  reflect.Type
	// pick is the table of the view the function picks, nil when it picks
	// none; nil for a nil function.
	pick func(ctx context.Context) (*quarry.Table, error)
}

// untypedViews is view without its row type.
func untypedViews[T any](view ViewFunc[T]) *rowViews {
	views := &rowViews{rowType: reflect.TypeFor[T](), source: reflect.TypeOf(view)}
	if view == nil {
		return views
	}
	views.pick = func(ctx context.Context) (*quarry.Table, error) {
		res, err := view(ctx)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, nil
		}
		table := res.Table()
		return table, nil
	}
	return views
}

// WithViews has each request parsed and run with the view of the resource
// view picks for its context, after its scope: pass the function the
// resource was registered with (RegisterResourceViews), so a
// request names what its schema document advertises. view runs on every
// request, concurrently. A parse error from it is answered as its problem;
// any other error, and a resource that is neither the routes' nor a view
// of it, is returned for the application to answer. Routes refuses a
// function of another row type.
func WithViews[T any](view ViewFunc[T]) Option {
	untyped := untypedViews(view)
	withViews := func(o *options) { o.views = untyped }
	return withViews
}

// routes serves one resource's route table without its row type, so it is
// compiled once for every row type an application serves: it reads and
// writes through the engine, whose results hold their rows as an
// engine.RowSlice, and answers with each row a *T (engine.RowSlice.Items),
// or the *quarry.Partial[T] of a row read under a field mask
// (engine.Declared.PartialItems).
type routes struct {
	// table is the resource's table a request is served by: the one the
	// routes were built for, or the view of it the request sees (inView).
	table   *quarry.Table
	views   func(ctx context.Context) (*quarry.Table, error)
	scopeOf ScopeFunc
	tagger  *rowTagger
	require bool
	patch   PatchOptionsFunc
	update  UpdateOptionsFunc
	// listOptions are what each list is parsed with, and pageSize the rows
	// one that names no page size reads under them.
	listOptions []quarry.ListParseOption
	pageSize    int
	// serves are the operations the resource serves.
	serves map[quarry.Operation]bool
	// keyColumns are the key's columns, an item path's parameters, and
	// item that path.
	keyColumns []string
	item       string
}

// Routes is res's route table: the routes of the verbs its Operations
// names, each served under the scope scopeOf gives the request.
//
//   - list: GET {collection}, or a list body on QUERY {collection}
//     or POST {collection}/query. page_size=0 asks for the facets and the total alone,
//     a total alone counted by quarry.Table.Count; the facets
//     parameter needs the facets operation.
//   - get: GET {item}, one path segment per key column.
//   - create: POST {collection}, an object or an array.
//   - replace: PUT {item}.
//   - update: PATCH {item}, and PATCH {collection}?id[]=… for a batch.
//   - delete: DELETE {item}, and DELETE {collection}?id[]=… for a batch.
//   - restore: POST {item}/restore.
//
// A batch route names its rows by id[], one key column's text each, so it
// is served only for a key of one column. A key column whose name is no
// identifier, a resource that serves no operation or facets but not list,
// a tagger or a view function of another row type and RequirePreconditions
// without a tagger are refused.
//
// An answer that holds rows holds them without the row type: each row is a
// *T, or under a field mask a *quarry.Partial[T], in a filter.Page[any], a
// quarry.Row[any] or one of client's answers of any
// (client.CreateAnswer[any]). Its JSON is the typed value's.
func Routes[T any](res *quarry.Resource[T], scopeOf ScopeFunc, opts ...Option) ([]Route, error) {
	table := tableOf(res)
	built, err := buildRoutes(table, scopeOf, opts)
	return built, err
}

// tableOf is res's table; nil for a nil res.
func tableOf[T any](res *quarry.Resource[T]) *quarry.Table {
	if res == nil {
		return nil
	}
	table := res.Table()
	return table
}

// buildRoutes is Routes of the resource of table.
func buildRoutes(table *quarry.Table, scopeOf ScopeFunc, opts []Option) ([]Route, error) {
	if table == nil || scopeOf == nil {
		err := errors.New("exchange: routes need a resource and a scope function")
		return nil, err
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	name := table.Name()
	rowType := engine.Of(table).Core.RowType()
	r := &routes{table: table, scopeOf: scopeOf, require: o.require, patch: o.patch, update: o.update, listOptions: o.list, keyColumns: table.PrimaryKeyColumns()}
	if o.tagger != nil {
		if o.tagger.rowType != rowType {
			err := fmt.Errorf("exchange: %s: WithTagger: %s names rows of another type", name, gowalker.TypeText(o.tagger.source))
			return nil, err
		}
		r.tagger = o.tagger
	}
	if o.views != nil {
		if o.views.pick == nil || o.views.rowType != rowType {
			err := fmt.Errorf("exchange: %s: WithViews: %s picks views of another type", name, gowalker.TypeText(o.views.source))
			return nil, err
		}
		r.views = o.views.pick
	}
	if r.require && r.tagger == nil {
		err := fmt.Errorf("exchange: %s: RequirePreconditions needs a tagger (WithTagger)", name)
		return nil, err
	}
	operations := table.Operations()
	if len(operations) == 0 {
		err := fmt.Errorf("exchange: %s: the resource serves no operation (quarry.Operations names none)", name)
		return nil, err
	}
	r.serves = make(map[quarry.Operation]bool)
	for _, op := range operations {
		r.serves[op] = true
	}
	if r.serves[quarry.OperationFacets] && !r.serves[quarry.OperationList] {
		err := fmt.Errorf("exchange: %s: facets are served on the list route, and the resource serves no list", name)
		return nil, err
	}
	if len(o.list) > 0 && !r.serves[quarry.OperationList] {
		err := fmt.Errorf("exchange: %s: WithListOptions: the resource serves no list", name)
		return nil, err
	}
	if r.serves[quarry.OperationList] {
		// A list that names nothing shows what the options make of one.
		plain, err := table.ParseList(nil, o.list...)
		if err != nil {
			err = fmt.Errorf("exchange: a list of %s: %w", name, err)
			return nil, err
		}
		r.pageSize = plain.PageSize()
	}
	item, err := itemPath(name, r.keyColumns)
	if err != nil {
		return nil, err
	}
	r.item = item
	routeTable := r.routeTable()
	return routeTable, nil
}

// itemPath is an item route's path: a parameter per key column, in key
// order, so each key value is a path segment of its own and may hold "/"
// (as %2F).
func itemPath(table string, columns []string) (string, error) {
	if len(columns) == 0 {
		err := fmt.Errorf("exchange: %s has no key column", table)
		return "", err
	}
	params := make([]string, len(columns))
	for i, column := range columns {
		if !core.IsIdentifier(column) {
			err := fmt.Errorf("exchange: %s: key column %q is no path parameter name", table, column)
			return "", err
		}
		params[i] = "{" + column + "}"
	}
	path := strings.Join(params, "/")
	return path, nil
}

// routeTable is the route table of the operations r serves.
func (r *routes) routeTable() []Route {
	var table []Route
	item := r.item
	batch := len(r.keyColumns) == 1
	inner := engine.Of(r.table)
	listBody := inner.ListBodyLimit()
	writeBody := inner.WriteBodyLimit()
	add := func(op quarry.Operation, method, path string, params []string, body int, write bool, serve handler) {
		if !r.serves[op] {
			return
		}
		route := Route{
			Operation: op, Method: method, Path: path, Params: params, BodyLimit: body,
			Tagged: r.tagger != nil, RequiresPrecondition: r.requires(op), Serve: r.serve(write, serve),
		}
		if op == quarry.OperationList {
			route.PageSize = r.pageSize
		}
		table = append(table, route)
	}
	add(quarry.OperationList, "GET", "", nil, 0, false, (*routes).list)
	add(quarry.OperationList, "QUERY", "", nil, listBody, false, (*routes).list)
	add(quarry.OperationList, "POST", "query", nil, listBody, false, (*routes).list)
	add(quarry.OperationGet, "GET", item, r.keyColumns, 0, false, (*routes).get)
	add(quarry.OperationCreate, "POST", "", nil, writeBody, true, (*routes).create)
	add(quarry.OperationReplace, "PUT", item, r.keyColumns, writeBody, true, (*routes).replace)
	add(quarry.OperationUpdate, "PATCH", item, r.keyColumns, writeBody, true, (*routes).updateOne)
	if batch {
		add(quarry.OperationUpdate, "PATCH", "", nil, writeBody, true, (*routes).updateMany)
	}
	add(quarry.OperationDelete, "DELETE", item, r.keyColumns, 0, true, (*routes).deleteOne)
	if batch {
		add(quarry.OperationDelete, "DELETE", "", nil, 0, true, (*routes).deleteMany)
	}
	add(quarry.OperationRestore, "POST", item+"/restore", r.keyColumns, 0, true, (*routes).restore)
	return table
}

// requires is the RequiresPrecondition of the routes of op: whether they
// refuse a write of an existing row without If-Match (required,
// requiredAny).
func (r *routes) requires(op quarry.Operation) bool {
	if !r.require {
		return false
	}
	switch op {
	case quarry.OperationReplace, quarry.OperationUpdate, quarry.OperationDelete:
		return true
	case quarry.OperationCreate:
		merges := r.serves[quarry.OperationUpdate]
		return merges
	}
	return false
}

// handler serves one route's request under its scope, by in, the routes
// in the view the request sees.
type handler func(in *routes, ctx context.Context, req Request, scope quarry.Scope) (Response, error)

// serve is a route's Serve: the request's scope (scopeOf), then its
// answer (answer), or the problem quarry codes for answer's error. A
// problem is sent with what the preferences set on every response; h's
// answers set it themselves (Found, answerCreate…).
func (r *routes) serve(write bool, h handler) func(ctx context.Context, req Request) (Response, error) {
	serve := func(ctx context.Context, req Request) (Response, error) {
		scope, err := r.scopeOf(ctx, req)
		if err != nil {
			return Response{}, err
		}
		p := readPreferences(req, write)
		res, err := r.answer(ctx, req, scope, p, h)
		if err == nil {
			return res, nil
		}
		problem, unanswered := Problem(err)
		if problem.Status == 0 {
			return Response{}, unanswered
		}
		if len(problem.Header.Accepted.Media) > 0 {
			problem.Header.Accepted.Method = req.Method
		}
		p.minimal, p.representation = false, false
		p.apply(&problem.Header)
		return problem, unanswered
	}
	return serve
}

// answer is h's answer to req: its preferences held to handling=strict
// before anything runs, then h in the request's view.
func (r *routes) answer(ctx context.Context, req Request, scope quarry.Scope, p preferences, h handler) (Response, error) {
	err := p.check()
	if err != nil {
		return Response{}, err
	}
	in, err := r.inView(ctx)
	if err != nil {
		return Response{}, err
	}
	res, err := h(in, ctx, req, scope)
	return res, err
}

// inView is r serving the view of its resource the request sees
// (WithViews), or r itself without views.
func (r *routes) inView(ctx context.Context) (*routes, error) {
	if r.views == nil {
		return r, nil
	}
	name := r.table.Name()
	view, err := r.views(ctx)
	if err != nil {
		err = fmt.Errorf("exchange: %s: picking the request's view: %w", name, err)
		return nil, err
	}
	// A view function may return nil, which is no view of r's resource.
	isView := view != nil && engine.Of(view).IsViewOf(engine.Of(r.table))
	if !isView {
		err = fmt.Errorf("exchange: %s: the view function returned a resource that is neither %s nor a view of it", name, name)
		return nil, err
	}
	in := *r
	in.table = view
	viewed := &in
	return viewed, nil
}

// key is the key of the row an item route names: its path parameters,
// each its column's text (quarry.Table.ParseKey). Text no key column
// holds names no row: E2101.
func (r *routes) key(req Request) (quarry.Key, error) {
	key, err := r.table.ParseKey(req.Params...)
	return key, err
}

// patchOptions are the options req's bodies are parsed with.
func (r *routes) patchOptions(ctx context.Context, req Request) ([]quarry.PatchOption, error) {
	if r.patch == nil {
		return nil, nil
	}
	opts, err := r.patch(ctx, req)
	return opts, err
}

// updateOptions are the options req's update, replace or restore runs with.
func (r *routes) updateOptions(ctx context.Context, req Request) ([]quarry.UpdateOption, error) {
	if r.update == nil {
		return nil, nil
	}
	opts, err := r.update(ctx, req)
	return opts, err
}

func (r *routes) list(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	var (
		lr  *quarry.ListRequest
		err error
	)
	if req.Method == "POST" || req.Method == "QUERY" {
		lr, err = r.table.ParseListRequest(req.Query, req.Media, req.Body, r.listOptions...)
	} else {
		lr, err = r.table.ParseList(req.Query, r.listOptions...)
	}
	if err != nil {
		return Response{}, err
	}
	facets := lr.Facets()
	if len(facets) > 0 && !r.serves[quarry.OperationFacets] {
		err = quarryerr.NewError(quarryerr.CodeInvalidListParam, r.table.Name()+" serves no facets", quarryerr.WithParameter(filter.ParamFacets))
		return Response{}, err
	}
	page, err := r.page(ctx, lr, scope)
	if err != nil {
		return Response{}, err
	}
	listed, err := answerList(req, scope.Tenant, page)
	return listed, err
}

// page is the page a list answers: read under the request's field mask,
// its columns alone, when it has one. A request for no rows that asks for
// its total alone is counted (counted); one that asks for facets or groups
// reads them and its total together, as a list for no rows does.
func (r *routes) page(ctx context.Context, lr *quarry.ListRequest, scope quarry.Scope) (any, error) {
	facets := lr.Facets()
	grouping := lr.Grouping()
	if lr.NoRows() && len(facets) == 0 && grouping == nil {
		counted, err := r.counted(ctx, lr, scope)
		return counted, err
	}
	fields := lr.Fields()
	partial := len(fields) > 0
	c := engine.Of(r.table).Core
	read, mask, err := c.ListRows(ctx, (*engine.ListRequest)(lr), engine.Scope(scope), nil, partial)
	if err != nil {
		return nil, err
	}
	var items []any
	if partial {
		items = c.PartialItems(read.Rows, mask)
	} else {
		items = read.Rows.Items()
	}
	page := engine.WithItems(read.Page, items)
	return page, nil
}

// counted is the page of no rows a request for its total alone answers:
// its total as quarry.Table.Count counts it, as a list's would.
func (r *routes) counted(ctx context.Context, lr *quarry.ListRequest, scope quarry.Scope) (*filter.Page[any], error) {
	count, err := r.table.Count(ctx, lr, scope)
	if err != nil {
		return nil, err
	}
	page := &filter.Page[any]{
		Items:    []any{},
		PageInfo: filter.PageInfo{TotalCount: &count.N, TotalCountEstimated: count.Estimated, TotalCountAtLeast: count.AtLeast},
	}
	return page, nil
}

func (r *routes) get(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	key, err := r.key(req)
	if err != nil {
		return Response{}, err
	}
	gr, err := r.table.ParseGet(req.Query)
	if err != nil {
		return Response{}, err
	}
	if r.tagger == nil {
		var body quarry.Row[any]
		body, err = r.untagged(ctx, gr, key, scope)
		if err != nil {
			return Response{}, err
		}
		found := Found(req, body, "")
		return found, nil
	}
	reads := r.tagger.reads()
	var opts []quarry.GetOption
	if len(reads) > 0 {
		opts = append(opts, quarry.OneSnapshot())
		opts = append(opts, reads...)
	}
	got, err := engine.Of(r.table).Core.GetOne(ctx, (*engine.GetRequest)(gr), key, engine.Scope(scope), opts, false)
	if err != nil {
		return Response{}, err
	}
	row := rowOf(got)
	etag, err := r.tagger.named(row)
	if errors.Is(err, ErrNoTag) {
		etag, err = "", nil
	}
	if err != nil {
		return Response{}, err
	}
	shown := requestedRow(row, gr)
	etag, err = relatedTag(etag, shown)
	if err != nil {
		return Response{}, err
	}
	fields := gr.Fields()
	if len(fields) == 0 {
		found := Found(req, shown, etag)
		return found, nil
	}
	masked, err := maskRow(shown, gr.FieldMembers())
	if err != nil {
		return Response{}, err
	}
	found := Found(req, masked, etag)
	return found, nil
}

// untagged is the row a get without a tagger answers: read under the
// request's field mask, its columns alone when it has one.
func (r *routes) untagged(ctx context.Context, gr *quarry.GetRequest, key quarry.Key, scope quarry.Scope) (quarry.Row[any], error) {
	fields := gr.Fields()
	partial := len(fields) > 0
	c := engine.Of(r.table).Core
	got, err := c.GetOne(ctx, (*engine.GetRequest)(gr), key, engine.Scope(scope), nil, partial)
	if err != nil {
		return quarry.Row[any]{}, err
	}
	row := rowOf(got)
	if partial {
		row.Item = c.PartialItem(got.Item, got.Mask)
	}
	return row, nil
}

// requestedRow is row as the request asked for it: the relations it
// includes or expands alone, an include cut at the include's cap, as a
// read of the request alone would answer it, whatever more the tagger
// read.
func requestedRow(row quarry.Row[any], gr *quarry.GetRequest) quarry.Row[any] {
	included := gr.Include()
	expanded := gr.Expand()
	// A path is read only when asked for: a tagger reads relations alone.
	shown := quarry.Row[any]{Item: row.Item, PathRelations: row.PathRelations, PathTruncated: row.PathTruncated, Expanded: row.Expanded}
	for _, name := range slices.Sorted(maps.Keys(row.Relations)) {
		keys := row.Relations[name]
		asked := slices.Contains(included, name) || slices.Contains(expanded, name)
		if !asked {
			continue
		}
		cut := !slices.Contains(expanded, name) && len(keys) > filtersql.DefaultMaxIncludePerRelation
		if cut {
			keys = keys[:filtersql.DefaultMaxIncludePerRelation]
		}
		if shown.Relations == nil {
			shown.Relations = make(map[string][]string)
		}
		shown.Relations[name] = keys
		truncated := cut || slices.Contains(row.Truncated, name)
		if truncated {
			shown.Truncated = append(shown.Truncated, name)
		}
	}
	return shown
}

// rowMembers are the members a row's JSON carries beside its item's.
var rowMembers = []string{"_relations", "_truncated", "_path_relations", "_path_truncated", "_expanded"} //nolint:gochecknoglobals // read-only

// maskRow is row's JSON under a field mask: the item's members the mask
// names, and the row's own members.
func maskRow(row quarry.Row[any], members []string) (json.RawMessage, error) {
	mask := jsonmask.New(slices.Concat(members, rowMembers))
	masked, err := mask.Append(nil, &row, json.DefaultOptionsV1())
	if err != nil {
		err = fmt.Errorf("exchange: masking a row: %w", err)
		return nil, err
	}
	return masked, nil
}

func (r *routes) create(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	createOpts, err := r.createOptions(req)
	if err != nil {
		return Response{}, err
	}
	err = collectionPrecondition(req)
	if err != nil {
		return Response{}, err
	}
	opts, err := r.patchOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	rows, err := r.table.ParseCreateRequest(req.Media, req.Body, opts...)
	if err != nil {
		return Response{}, err
	}
	// Only a create of one row leaves a row to tag, so only it runs in the
	// tag's transaction.
	tagger := r.tagger
	if len(rows) != 1 {
		tagger = nil
	}
	var made tagged[engine.RowsCreate]
	err = tagging(ctx, r.table, tagger, r.creating(rows, scope, createOpts, &made))
	if errors.Is(err, quarry.ErrConflictTarget) {
		err = quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s declares no unique constraint %q", r.table.Name(), req.Query.Get(ParamOnConflict)),
			quarryerr.WithParameter(ParamOnConflict), quarryerr.WithCause(err))
	}
	if err != nil {
		return Response{}, err
	}
	location, err := r.location(req, made.result.Created)
	if err != nil {
		return Response{}, err
	}
	created := answerCreate(req, made.result, location, made.etag)
	return created, nil
}

// The parameters a create reads: ParamOnConflict names the conflict
// target, a declared unique constraint or quarry.KeyConflict for the key,
// and ParamResolution what the create does with a row that conflicts on
// it, ResolutionMerge or ResolutionSkip.
const (
	ParamOnConflict = "on_conflict"
	ParamResolution = "resolution"
	ResolutionMerge = "merge"
	ResolutionSkip  = "skip"
)

// createOptions are the options a create's parameters name: OnConflict of
// on_conflict's target, resolved as resolution says, merge or skip, each
// named once and together. A merge writes the existing row as a patch
// does, so it needs the update operation, and If-Match on routes that
// require one (requiredAny). Any other parameter, value or combination is
// E2067, before anything runs.
func (r *routes) createOptions(req Request) ([]quarry.CreateOption, error) {
	for _, name := range slices.Sorted(maps.Keys(req.Query)) {
		if name != ParamOnConflict && name != ParamResolution {
			err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s %s reads no %q parameter, only %s and %s", req.Method, collectionTarget, name, ParamOnConflict, ParamResolution),
				quarryerr.WithParameter(name))
			return nil, err
		}
	}
	targets := req.Query[ParamOnConflict]
	resolutions := req.Query[ParamResolution]
	if len(targets) == 0 && len(resolutions) == 0 {
		return nil, nil
	}
	if len(targets) != 1 || targets[0] == "" {
		err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s names one conflict target: a unique constraint's name, or %s for the key", ParamOnConflict, quarry.KeyConflict),
			quarryerr.WithParameter(ParamOnConflict))
		return nil, err
	}
	if len(resolutions) != 1 {
		err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s names one resolution, %s or %s, beside %s", ParamResolution, ResolutionMerge, ResolutionSkip, ParamOnConflict),
			quarryerr.WithParameter(ParamResolution))
		return nil, err
	}
	var resolution quarry.ConflictResolution
	switch resolutions[0] {
	case ResolutionSkip:
		resolution = quarry.SkipExisting()
	case ResolutionMerge:
		if !r.serves[quarry.OperationUpdate] {
			err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s serves no update, which a merge into an existing row is", r.table.Name()),
				quarryerr.WithParameter(ParamResolution))
			return nil, err
		}
		err := r.requiredAny(req, fmt.Sprintf("%s %s with %s=%s", req.Method, collectionTarget, ParamResolution, ResolutionMerge), "PATCH")
		if err != nil {
			return nil, err
		}
		resolution = quarry.MergeExisting()
	default:
		err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s is %s or %s, not %q", ParamResolution, ResolutionMerge, ResolutionSkip, resolutions[0]),
			quarryerr.WithParameter(ParamResolution))
		return nil, err
	}
	onConflict := quarry.OnConflict(targets[0], resolution)
	opts := []quarry.CreateOption{onConflict}
	return opts, nil
}

// creating is the write a create runs into made: rows created under scope
// with opts, with the ETag of the one row a write of one leaves, created,
// merged into or left as it stood.
func (r *routes) creating(rows []*quarry.CreateRequest, scope quarry.Scope, opts []quarry.CreateOption, made *tagged[engine.RowsCreate]) txWrite {
	reqs := make([]*engine.CreateRequest, len(rows))
	for i, row := range rows {
		reqs[i] = (*engine.CreateRequest)(row)
	}
	write := func(ctx context.Context, tx *quarry.Tx) error {
		*made = tagged[engine.RowsCreate]{}
		in, err := bound(r.table, tx)
		if err != nil {
			return err
		}
		res, err := in.Core.Create(ctx, reqs, engine.Scope(scope), opts)
		if err != nil {
			return err
		}
		made.result = res
		written := res.Created.Len() + res.Updated.Len() + res.Existing.Len()
		if written != 1 {
			return nil
		}
		row := firstRow(res.Created, res.Updated, res.Existing)
		made.etag, err = tagRow(ctx, in, scope, r.tagger, row)
		return err
	}
	return write
}

// firstRow is the first row, a *T, of the slices in their order; nil when
// they hold none.
func firstRow(parts ...engine.RowSlice) any {
	for _, rows := range parts {
		n := rows.Len()
		if n > 0 {
			first := rows.Row(0)
			return first
		}
	}
	return nil
}

// tagged is a write's result with the ETag of the one row it left, "" for
// none.
type tagged[R any] struct {
	result R
	etag   string
}

// location is the Location of rows, a create's rows: the collection's
// path and the one row's key texts, each escaped as a path segment; "" for
// any other number of rows.
func (r *routes) location(req Request, rows engine.RowSlice) (string, error) {
	n := rows.Len()
	if n != 1 {
		return "", nil
	}
	key, err := r.table.Key(rows.Row(0))
	if err != nil {
		return "", err
	}
	texts, err := r.table.KeyTexts(key)
	if err != nil {
		return "", err
	}
	segments := make([]string, len(texts))
	for i, text := range texts {
		segments[i] = url.PathEscape(text)
	}
	location := strings.TrimSuffix(req.Collection, "/") + "/" + strings.Join(segments, "/")
	return location, nil
}

// required refuses a one-row write without If-Match on routes that
// require one.
func (r *routes) required(req Request) error {
	ifMatch := req.header("If-Match")
	if !r.require || len(ifMatch) > 0 {
		return nil
	}
	err := preconditionRequired()
	return err
}

// requiredAny refuses write, req's of rows no one tag names, without
// If-Match on routes that require one, naming the item route of method,
// which takes a row's tag. collectionPrecondition holds the If-Match it is
// given.
func (r *routes) requiredAny(req Request, write, method string) error {
	ifMatch := req.header("If-Match")
	if !r.require || len(ifMatch) > 0 {
		return nil
	}
	err := anyStateRequired(write, method+" "+collectionTarget+"/"+r.item)
	return err
}

func (r *routes) replace(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	key, err := r.key(req)
	if err != nil {
		return Response{}, err
	}
	err = r.required(req)
	if err != nil {
		return Response{}, err
	}
	err = noParameters(req, itemTarget)
	if err != nil {
		return Response{}, err
	}
	opts, err := r.patchOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	put, err := r.table.ParseReplaceRequest(req.Media, req.Body, opts...)
	if err != nil {
		return Response{}, err
	}
	writing, err := r.updateOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	var written tagged[engine.RowsUpdate]
	err = r.guarded(ctx, key, scope, req, func(expect []quarry.Expectation) txWrite {
		held := expectingUpdate(writing, expect)
		replacing := func(ctx context.Context, in *engine.Resource) (engine.RowsUpdate, error) {
			res, replaceErr := in.Core.Replace(ctx, (*engine.ReplaceRequest)(put), key, engine.Scope(scope), held)
			return res, replaceErr
		}
		write := r.taggedUpdates(scope, replacing, &written)
		return write
	})
	if err != nil {
		return Response{}, err
	}
	updated := answerUpdate(req, written.result, nil, written.etag)
	return updated, nil
}

// guarded runs the one-row write of key that writing composes, under req's
// preconditions. The write holds the row to them itself when they name one
// value of its columns, which writing is given to expect (rowTagger.expected);
// otherwise the row is read and locked first (conditional), and the write
// expects nothing.
func (r *routes) guarded(ctx context.Context, key quarry.Key, scope quarry.Scope, req Request, writing func(expect []quarry.Expectation) txWrite) error {
	p, err := readPreconditions(req)
	if err != nil {
		return err
	}
	p = p.ofRow()
	expectation, ok := r.tagger.expected(p)
	if !ok {
		err = conditional(ctx, r.table, key, scope, req.Method, p, r.tagger, writing(nil))
		return err
	}
	err = tagging(ctx, r.table, r.tagger, writing([]quarry.Expectation{expectation}))
	if errors.Is(err, ErrPrecondition) {
		err = preconditionFailed(quarryerr.WithCause(err))
	}
	return err
}

// expectingUpdate is opts, and expect after them.
func expectingUpdate(opts []quarry.UpdateOption, expect []quarry.Expectation) []quarry.UpdateOption {
	all := slices.Clone(opts)
	for _, expectation := range expect {
		all = append(all, expectation)
	}
	return all
}

// taggedUpdates is write, a one-row write, run into written with the ETag
// of the row it left beside its result; quarry.ErrNotFound when it matched
// none.
func (r *routes) taggedUpdates(scope quarry.Scope, write func(ctx context.Context, in *engine.Resource) (engine.RowsUpdate, error), written *tagged[engine.RowsUpdate]) txWrite {
	run := func(ctx context.Context, tx *quarry.Tx) error {
		*written = tagged[engine.RowsUpdate]{}
		in, err := bound(r.table, tx)
		if err != nil {
			return err
		}
		res, err := write(ctx, in)
		if err != nil {
			return err
		}
		row := firstRow(res.Changed, res.Unchanged)
		if row == nil {
			err = fmt.Errorf("exchange: %s: %w", r.table.Name(), quarry.ErrNotFound)
			return err
		}
		written.result = res
		written.etag, err = tagRow(ctx, in, scope, r.tagger, row)
		return err
	}
	return run
}

func (r *routes) updateOne(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	key, err := r.key(req)
	if err != nil {
		return Response{}, err
	}
	err = r.required(req)
	if err != nil {
		return Response{}, err
	}
	err = noParameters(req, itemTarget)
	if err != nil {
		return Response{}, err
	}
	opts, err := r.patchOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	parsed, err := r.table.ParsePatchRequest(req.Media, req.Body, opts...)
	if err != nil {
		return Response{}, err
	}
	writing, err := r.updateOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	var written tagged[engine.RowsUpdate]
	err = r.guarded(ctx, key, scope, req, func(expect []quarry.Expectation) txWrite {
		held := expectingUpdate(writing, expect)
		updating := func(ctx context.Context, in *engine.Resource) (engine.RowsUpdate, error) {
			res, updateErr := in.Core.Update(ctx, parsed, quarry.ByKey(key), engine.Scope(scope), held)
			return res, updateErr
		}
		write := r.taggedUpdates(scope, updating, &written)
		return write
	})
	if err != nil {
		return Response{}, err
	}
	updated := answerUpdate(req, written.result, nil, written.etag)
	return updated, nil
}

func (r *routes) updateMany(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	err := r.requiredAny(req, req.Method+" "+collectionTarget, req.Method)
	if err != nil {
		return Response{}, err
	}
	targets, err := r.batch(req)
	if err != nil {
		return Response{}, err
	}
	opts, err := r.patchOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	parsed, err := r.table.ParsePatchRequest(req.Media, req.Body, opts...)
	if err != nil {
		return Response{}, err
	}
	writing, err := r.updateOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	var res engine.RowsUpdate
	if len(targets.keys) > 0 {
		res, err = engine.Of(r.table).Core.Update(ctx, parsed, quarry.ByKeys(targets.keys...), engine.Scope(scope), writing)
		if err != nil {
			return Response{}, err
		}
	}
	failed := targets.failures(res.Reached)
	updated := answerUpdate(req, res, failed, "")
	return updated, nil
}

func (r *routes) deleteOne(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	key, err := r.key(req)
	if err != nil {
		return Response{}, err
	}
	err = r.required(req)
	if err != nil {
		return Response{}, err
	}
	err = noParameters(req, itemTarget)
	if err != nil {
		return Response{}, err
	}
	var res engine.RowsDelete
	err = r.guarded(ctx, key, scope, req, func(expect []quarry.Expectation) txWrite {
		write := r.deleting(key, scope, expect, &res)
		return write
	})
	if err != nil {
		return Response{}, err
	}
	deleted := answerDelete(req, res, nil)
	return deleted, nil
}

// deleting is the write a one-row delete of key runs into deleted, under
// scope: every key named or nothing (quarry.RequireAll), its row holding what
// expect does.
func (r *routes) deleting(key quarry.Key, scope quarry.Scope, expect []quarry.Expectation, deleted *engine.RowsDelete) txWrite {
	opts := []quarry.DeleteOption{quarry.RequireAll()}
	for _, expectation := range expect {
		opts = append(opts, expectation)
	}
	write := func(ctx context.Context, tx *quarry.Tx) error {
		*deleted = engine.RowsDelete{}
		in, err := bound(r.table, tx)
		if err != nil {
			return err
		}
		*deleted, err = in.Core.Delete(ctx, quarry.ByKey(key), engine.Scope(scope), opts)
		return err
	}
	return write
}

func (r *routes) deleteMany(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	err := r.requiredAny(req, req.Method+" "+collectionTarget, req.Method)
	if err != nil {
		return Response{}, err
	}
	targets, err := r.batch(req)
	if err != nil {
		return Response{}, err
	}
	var res engine.RowsDelete
	if len(targets.keys) > 0 {
		res, err = engine.Of(r.table).Core.Delete(ctx, quarry.ByKeys(targets.keys...), engine.Scope(scope), nil)
		if err != nil {
			return Response{}, err
		}
	}
	failed := targets.failures(res.Reached)
	deleted := answerDelete(req, res, failed)
	return deleted, nil
}

func (r *routes) restore(ctx context.Context, req Request, scope quarry.Scope) (Response, error) {
	key, err := r.key(req)
	if err != nil {
		return Response{}, err
	}
	err = noParameters(req, itemTarget)
	if err != nil {
		return Response{}, err
	}
	// No response carries a deleted row's tag, so none of its tags is one a
	// client read: only If-Match: * passes.
	refused := collectionPrecondition(req)
	if refused != nil {
		err = r.unrestorable(ctx, key, scope, refused)
		return Response{}, err
	}
	writing, err := r.updateOptions(ctx, req)
	if err != nil {
		return Response{}, err
	}
	restoring := func(ctx context.Context, in *engine.Resource) (engine.RowsUpdate, error) {
		res, restoreErr := in.Core.Restore(ctx, quarry.ByKey(key), engine.Scope(scope), writing)
		return res, restoreErr
	}
	var written tagged[engine.RowsUpdate]
	err = tagging(ctx, r.table, r.tagger, r.taggedUpdates(scope, restoring, &written))
	if err != nil {
		return Response{}, err
	}
	updated := answerUpdate(req, written.result, nil, written.etag)
	return updated, nil
}

// unrestorable is the answer to a restore of key whose preconditions
// refused it: quarry.ErrNotFound, as the restore would answer without them,
// when the scope reaches no row of key, deleted or live, since that answer
// takes precedence over a precondition's (RFC 9110 §13.2.1); refused
// otherwise. A malformed precondition (E2067) is refused before any read.
func (r *routes) unrestorable(ctx context.Context, key quarry.Key, scope quarry.Scope, refused error) error {
	if !errors.Is(refused, ErrPrecondition) {
		return refused
	}
	// Restore reaches the key's row deleted or not, under the tenant and
	// policy alone.
	reaching := scope
	reaching.IncludeDeleted = true
	exists, err := r.table.Exists(ctx, key, reaching, quarry.Primary())
	if err != nil {
		return err
	}
	if exists {
		return refused
	}
	err = fmt.Errorf("exchange: %s: %w", r.table.Name(), quarry.ErrNotFound)
	return err
}

// batchKeys are the keys a batch route's id[] names: ids is each text, and
// keys the key of each text a key column holds, of being that text.
type batchKeys struct {
	ids  []string
	keys []quarry.Key
	of   []string
}

// batch reads the keys a batch route's id[] names, refusing a query that
// names another parameter (a filter meant to narrow it, which a batch that
// ignored it would widen), names no id, or a request with If-Match tags:
// a batch has no one row's state to compare.
func (r *routes) batch(req Request) (batchKeys, error) {
	for _, name := range slices.Sorted(maps.Keys(req.Query)) {
		if name != ParamIDs {
			err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s %s reads no %q parameter, only %s", req.Method, collectionTarget, name, ParamIDs),
				quarryerr.WithParameter(name))
			return batchKeys{}, err
		}
	}
	ids := req.Query[ParamIDs]
	if len(ids) == 0 {
		err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s %s names its rows by %s", req.Method, collectionTarget, ParamIDs),
			quarryerr.WithParameter(ParamIDs))
		return batchKeys{}, err
	}
	refused := collectionPrecondition(req)
	if refused != nil {
		return batchKeys{}, refused
	}
	targets := batchKeys{ids: ids}
	for _, id := range ids {
		key, err := r.table.ParseKey(id)
		if errors.Is(err, quarry.ErrNoSuchKey) {
			continue
		}
		if err != nil {
			return batchKeys{}, err
		}
		targets.keys = append(targets.keys, key)
		targets.of = append(targets.of, id)
	}
	return targets, nil
}

// ParamIDs is the parameter a batch route names its rows by, one key's
// text per value.
const ParamIDs = "id[]"

// failures are the ids that name no row, each once, as E2101: those no key
// column holds, and those whose key, at its place in keys, selected none
// (engine.RowsUpdate.Reached).
func (k batchKeys) failures(reached []bool) []client.Failure {
	answered := make(map[string]bool, len(k.ids))
	for i, id := range k.of {
		answered[id] = reached[i]
	}
	var failed []client.Failure
	for _, id := range k.ids {
		if answered[id] {
			continue
		}
		answered[id] = true
		failure := client.Failure{ID: id, Code: quarryerr.CodeNotFound.String(), Message: "the scope reaches no row with key " + id}
		failed = append(failed, failure)
	}
	return failed
}

// The targets a write route's refusal names: the collection a create
// writes to, and the row a one-row write writes.
const (
	collectionTarget = "{collection}"
	itemTarget       = "{item}"
)

// noParameters refuses a query string on a write that reads none, a
// create or a one-row write of target: a parameter meant to narrow it
// would be ignored.
func noParameters(req Request, target string) error {
	if len(req.Query) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(req.Query))
	err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s %s reads no %q parameter", req.Method, target, names[0]),
		quarryerr.WithParameter(names[0]))
	return err
}

// collectionPrecondition holds a write that no one row's tag guards, a
// create, a batch or a restore, to its If-Match and If-None-Match: the
// target exists and has no tag a client read, so If-Match holds only as
// "*" and If-None-Match fails only as "*" (E2094). A malformed one of
// either is E2067.
func collectionPrecondition(req Request) error {
	p, err := readPreconditions(req)
	if err != nil {
		return err
	}
	verdict := p.evaluate(req.Method, "")
	if verdict != proceed {
		err = preconditionFailed()
		return err
	}
	return nil
}
