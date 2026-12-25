package quarryclient

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/url"
	"strings"

	"github.com/ashtonian/quarry/client"
)

// Client is one collection of a quarry server. T is its row type, which
// gets, list pages and write answers decode into (a narrower type for a
// field mask, or json.RawMessage) and Replace sends whole; C the create body
// Create and CreateMany send (the members a create writes, those it may
// leave out client.Nullable members tagged omitzero); and P the merge-patch
// body Patch and PatchMany send (a struct of client.Nullable members tagged
// omitzero). It is safe for concurrent use.
//
// A Client's methods are the ones that name T, C or P. What the collection
// does apart from them, its schema document (Collection.Schema) and a call
// of the application's own route (Collection.Do), is its Collection's.
type Client[T, C, P any] struct {
	collection *Collection
}

// Collection is a Client apart from its row types: where the collection
// is, the requests its operations send and the answers' checks. It is not
// generic, so what it does compiles once: Go compiles a generic type's
// whole method set again for each set of type arguments, and a program
// with a client per resource would compile each request's building once
// per resource. It is safe for concurrent use.
type Collection struct {
	api *API
	// path is the collection's path below the base URL, escaped, and url
	// the collection's URL.
	path string
	url  string
	// schemaName is the resource's registry name, its schema document's
	// resource.
	schemaName string
	// checks is the schema document writes are checked against, nil without
	// WithWriteChecks.
	checks *writeChecks
}

// Collection is the collection c is a client of, apart from its row types.
func (c *Client[T, C, P]) Collection() *Collection { return c.collection }

// ClientOption configures NewClient.
type ClientOption func(*clientOptions)

type clientOptions struct {
	schemaName  string
	writeChecks bool
}

// WithSchemaName names the resource's schema document: the server's
// registry name for it (Go: its table), which relation targets name too.
// Without it the name is the path's last segment, for a collection served
// under its registry name.
func WithSchemaName(name string) ClientOption {
	clientOption := func(o *clientOptions) { o.schemaName = name }
	return clientOption
}

// WithWriteChecks checks each body and patch against the resource's schema
// document before it is sent (client.Schema.CheckCreate, CheckReplace,
// CheckMergePatch and CheckJSONPatch), so a write the server would refuse
// for what the document states fails without a request: the *client.Error
// the server would answer, with no Status (errors.AsType). The document is
// fetched on the first write and kept. A write it refuses is checked once
// more against the document as the server now serves it, and is sent where
// that cannot be fetched, since the server checks every write itself.
func WithWriteChecks() ClientOption {
	clientOption := func(o *clientOptions) { o.writeChecks = true }
	return clientOption
}

// NewClient is the collection at path below api's base URL. path is escaped
// path text, slashes at either end ignored: "devices", or
// "tenants/t1/work-orders" with WithSchemaName("work_orders").
func NewClient[T, C, P any](api *API, path string, opts ...ClientOption) (*Client[T, C, P], error) {
	collection, err := newCollection(api, path, opts)
	if err != nil {
		return nil, err
	}
	c := &Client[T, C, P]{collection: collection}
	return c, nil
}

// newCollection is NewClient's collection.
func newCollection(api *API, path string, opts []ClientOption) (*Collection, error) {
	if api == nil {
		err := errors.New("resource: a client needs the API its collection is below")
		return nil, err
	}
	below, err := pathBelow(path)
	if err != nil {
		err = fmt.Errorf("resource: collection path %q: %w", path, err)
		return nil, err
	}
	if below == "" {
		err = fmt.Errorf("resource: collection path %q names no collection", path)
		return nil, err
	}
	var o clientOptions
	for _, opt := range opts {
		opt(&o)
	}
	name := o.schemaName
	if name == "" {
		name, _ = url.PathUnescape(below[strings.LastIndexByte(below, '/')+1:])
	}
	if strings.Contains(name, "/") {
		err = fmt.Errorf("resource: schema name %q is one path segment, a registry name", name)
		return nil, err
	}
	c := &Collection{api: api, path: below, url: joinURL(api.base, below), schemaName: name}
	if o.writeChecks {
		c.checks = newWriteChecks(c.Schema)
	}
	return c, nil
}

// List is one page of the list p describes: a GET of the collection with p
// as its query, or, when that URL is longer than Config.MaxURLLength, p as
// the list body (client.ListQuery.Body) by Config.ListBodyMethod: a POST to
// {collection}/query, or a QUERY of the collection. Each answers the same
// page, and a cursor from one continues on another. p's error
// (client.ListQuery.Values) fails the call before anything is sent.
func (c *Client[T, C, P]) List(ctx context.Context, p client.ListParams[T]) (client.Page[T], error) {
	var page client.Page[T]
	_, err := c.collection.list(ctx, p.Untyped(), &page)
	if err != nil {
		return client.Page[T]{}, err
	}
	return page, nil
}

// ListInto is List with each item decoded into U: a projection of T's rows,
// such as the members p.Fields leaves. p stays a list of T's rows, so its
// conditions and sort are T's.
func (c *Client[T, C, P]) ListInto[U any](ctx context.Context, p client.ListParams[T]) (client.Page[U], error) {
	var page client.Page[U]
	_, err := c.collection.list(ctx, p.Untyped(), &page)
	if err != nil {
		return client.Page[U]{}, err
	}
	return page, nil
}

// list reads the page of q into page, a *client.Page of the caller's item
// type, and returns the request it sent, which PagesInto names in its
// errors.
func (c *Collection) list(ctx context.Context, q client.ListQuery, page any) (request, error) {
	r, err := c.listRequest(q)
	if err != nil {
		err = fmt.Errorf("resource: listing %s: %w", c.path, err)
		return request{}, err
	}
	_, err = c.api.call(ctx, r, page, pageShape)
	return r, err
}

// listRequest is the request that lists q: a GET of the collection with q
// as its query, or q's body by Config.ListBodyMethod when that URL is longer
// than Config.MaxURLLength. The POST reads as the GET does, so it is declared
// safe to replay, which httpx's retry.Transport otherwise refuses a POST; a
// QUERY is safe by its method.
func (c *Collection) listRequest(q client.ListQuery) (request, error) {
	values, err := q.Values()
	if err != nil {
		return request{}, err
	}
	r := request{method: http.MethodGet, url: withQuery(c.url, values)}
	if c.api.maxURLLength == 0 || len(r.url) <= c.api.maxURLLength {
		return r, nil
	}
	body, err := q.Body()
	if err != nil {
		return request{}, err
	}
	r = request{method: c.api.listBodyMethod, url: c.url, body: body, contentType: jsonMediaType}
	if r.method == http.MethodPost {
		r.url = joinURL(c.url, "query")
		r.replaySafe = true
	}
	return r, nil
}

// Pages walks the list p describes page by page, from p.Cursor (empty: the
// first page), each page on the transport List would take, following each
// page's end_cursor while it has a next page. A failed call yields its
// error and ends the walk, and so does a page that has a next page without
// an end_cursor or with the cursor it was asked with, which would end the
// walk early or page forever: a *ResponseError. Nothing is sent until the
// first iteration. Each range over the sequence is a walk of its own from
// p.Cursor, so it may be ranged again, and from several goroutines at once.
func (c *Client[T, C, P]) Pages(ctx context.Context, p client.ListParams[T]) iter.Seq2[client.Page[T], error] {
	pages := c.PagesInto[T](ctx, p)
	return pages
}

// PagesInto is Pages with each item decoded into U, as ListInto decodes
// them.
func (c *Client[T, C, P]) PagesInto[U any](ctx context.Context, p client.ListParams[T]) iter.Seq2[client.Page[U], error] {
	pages := func(yield func(client.Page[U], error) bool) {
		// The walk's own request: the cursor it advances is never p's.
		walk := p.Untyped()
		for {
			var page client.Page[U]
			r, err := c.collection.list(ctx, walk, &page)
			if err != nil {
				yield(client.Page[U]{}, err)
				return
			}
			if !yield(page, nil) || !page.PageInfo.HasNextPage {
				return
			}
			next := page.PageInfo.EndCursor
			switch next {
			case "":
				yield(client.Page[U]{}, r.unread(http.StatusOK, "page_info.has_next_page is true without an end_cursor to fetch it with", nil))
				return
			case walk.Cursor:
				yield(client.Page[U]{}, r.unread(http.StatusOK, "page_info.end_cursor repeats the cursor the request sent, so the next page would be this one", nil))
				return
			}
			// The cursor says where the next page starts, so the first
			// request's offset goes.
			walk.Cursor, walk.Offset = next, 0
		}
	}
	return pages
}

// FacetParams is a facets request of T's rows: the fields to count values
// of, over the rows the filter, search and soft-delete choice match. It
// holds only what a list for no rows reads; a page's own facets come with
// List (client.ListParams.Facets).
type FacetParams[T any] struct {
	Facets         []string
	Filter         client.Cond[T]
	Search         string
	IncludeDeleted bool
}

// Facets is the counts p asks for: the list of p for no rows
// (client.ListParams.NoRows), which the server answers with the facets
// alone. It is sent as List sends a list.
func (c *Client[T, C, P]) Facets(ctx context.Context, p FacetParams[T]) (client.FacetsAnswer, error) {
	q := client.ListQuery{Filter: client.Filter(p.Filter), Search: p.Search, IncludeDeleted: p.IncludeDeleted, Facets: p.Facets, NoRows: true}
	answer, err := c.collection.facets(ctx, q)
	return answer, err
}

// facets is Client.Facets of q, a list for no rows.
func (c *Collection) facets(ctx context.Context, q client.ListQuery) (client.FacetsAnswer, error) {
	r, err := c.listRequest(q)
	if err != nil {
		err = fmt.Errorf("resource: counting facets of %s: %w", c.path, err)
		return client.FacetsAnswer{}, err
	}
	var answer client.FacetsAnswer
	_, err = c.api.call(ctx, r, &answer, facetsShape)
	if err != nil {
		return client.FacetsAnswer{}, err
	}
	return answer, nil
}

// Schema is the resource's schema document, from
// {BaseURL}/{SchemaPrefix}/schemas/{name}. A document for another resource
// is a *SchemaResourceError, and one in a format version this module's
// client package does not read a *client.SchemaVersionError (errors.As).
func (c *Collection) Schema(ctx context.Context) (client.Schema, error) {
	r := request{method: http.MethodGet, url: joinURL(c.api.base, c.api.schemaPrefix, "schemas", url.PathEscape(c.schemaName))}
	var doc client.Schema
	_, err := c.api.call(ctx, r, &doc, nil)
	if err != nil {
		return client.Schema{}, err
	}
	if doc.Resource != c.schemaName {
		err = fmt.Errorf("resource: %s %s: %w", r.method, r.path(), &SchemaResourceError{Requested: c.schemaName, Resource: doc.Resource})
		return client.Schema{}, err
	}
	return doc, nil
}

// Do sends method to call.Path below the row key names, or below the
// collection when key is nil, and reads the answer as API.Do does: a route
// the application serves beside quarry's, or one of quarry's with a header
// field the methods do not send (a Prefer). key is written as Client.Patch
// writes it.
func (c *Collection) Do(ctx context.Context, method string, key Key, call Call, out any) error {
	target := c.url
	if key != nil {
		item, err := client.ItemPath(key...)
		if err != nil {
			err = fmt.Errorf("resource: %s %s: %w", method, c.url, err)
			return err
		}
		target = joinURL(c.url, item)
	}
	err := c.api.do(ctx, method, target, call, out)
	return err
}
