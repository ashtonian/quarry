//go:build unit

package quarryopenapi_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryopenapi"
)

// docOwner is the target of docItem's owner relation.
type docOwner struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,sort"`
}

// docItem declares a member of each shape the document describes: quoted
// numbers and bools, a document, an array, a nullable member, a relation,
// and the lifecycle columns a tagger and soft deletes read.
type docItem struct {
	ID        string         `json:"id"         db:"id"         quarry:"filter,sort"`
	Name      string         `json:"name"       db:"name"       quarry:"filter,sort,patch,facet,search" required:"create,replace" facet:"terms:5"`
	Serial    int64          `json:"serial,string" db:"serial"  quarry:"filter,patch"`
	Live      bool           `json:"live,string" db:"live"      quarry:"filter,patch"`
	Labels    map[string]any `json:"labels"     db:"labels"     quarry:"filter,patch"`
	Tags      []string       `json:"tags"       db:"tags"       quarry:"filter,patch"`
	Note      *string        `json:"note"       db:"note"       quarry:"patch"`
	OwnerID   string         `json:"owner_id"   db:"owner_id"   quarry:"filter,create"`
	OwnerName string         `json:"owner_name" db:"owner_name" quarry:"filter,create"`
	Version   int64          `json:"version"    db:"version"`
	DeletedAt *time.Time     `json:"-"          db:"deleted_at"`
}

// docAPI is a resource serving every operation, keyed by one column so
// its batch routes are served, its rows tagged by version and its writes
// requiring If-Match; a resource keyed by two columns; and the schema
// routes.
type docAPI struct {
	reg          *exchange.SchemaRegistry
	items        *quarry.Resource[docItem]
	owners       *quarry.Resource[docOwner]
	itemRoutes   []exchange.Route
	ownerRoutes  []exchange.Route
	schemaRoutes []exchange.Route
}

func newDocAPI(t *testing.T) docAPI {
	t.Helper()
	p := providertest.Compile(filtersql.SQLite())
	ownersDef := quarry.MustDefine[docOwner]("doc_owners", quarry.PrimaryKey("id", "name"))
	itemsDef := quarry.MustDefine[docItem]("doc_items", quarry.VersionColumn("version"), quarry.DeletedColumn("deleted_at"),
		quarry.Unique("doc_items_name", "name"), quarry.WriteLimits(quarry.Limits{MaxRows: 10}))
	model := quarry.MustModel(quarry.Related(itemsDef, "owner", quarry.BelongsTo(ownersDef, []string{"owner_id", "owner_name"})))
	bound, err := model.Bind(p)
	require.NoError(t, err)
	items := quarry.Of(bound, itemsDef)
	owners := quarry.Of(bound, ownersDef)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, items))
	require.NoError(t, exchange.RegisterResource(reg, owners))
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) {
		return quarry.Scope{}, nil
	}
	tagger, err := rowtag.Version(items)
	require.NoError(t, err)
	itemRoutes, err := exchange.Routes(items, scopeOf, exchange.WithTagger[docItem](tagger), exchange.RequirePreconditions())
	require.NoError(t, err)
	ownerRoutes, err := exchange.Routes(owners, scopeOf)
	require.NoError(t, err)
	schemaRoutes, err := exchange.SchemaRoutes(reg)
	require.NoError(t, err)
	api := docAPI{reg: reg, items: items, owners: owners, itemRoutes: itemRoutes, ownerRoutes: ownerRoutes, schemaRoutes: schemaRoutes}
	return api
}

func (api docAPI) build(t *testing.T, extra ...quarryopenapi.Part) *quarryopenapi.Document {
	t.Helper()
	parts := []quarryopenapi.Part{
		quarryopenapi.Resource("/api/items", api.items, api.itemRoutes),
		quarryopenapi.Resource("/api/owners", api.owners, api.ownerRoutes),
		quarryopenapi.Schemas("/api", api.schemaRoutes),
	}
	parts = append(parts, extra...)
	doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "items", Version: "1"}, api.reg, parts...)
	require.NoError(t, err)
	return doc
}

// operation is the operation of method on path, nil when doc has none.
func operation(doc *quarryopenapi.Document, method, path string) *quarryopenapi.Operation {
	item := doc.Paths[path]
	if item == nil {
		return nil
	}
	ops := map[string]*quarryopenapi.Operation{"QUERY": item.AdditionalOperations["QUERY"], "GET": item.Get, "PUT": item.Put, "POST": item.Post, "DELETE": item.Delete, "PATCH": item.Patch}
	op := ops[method]
	return op
}

// header is the parameter of op in the header named name, nil when none.
func header(op *quarryopenapi.Operation, name string) *quarryopenapi.Parameter {
	at := slices.IndexFunc(op.Parameters, func(p *quarryopenapi.Parameter) bool {
		named := p.In == "header" && p.Name == name
		return named
	})
	if at < 0 {
		return nil
	}
	param := op.Parameters[at]
	return param
}

// The document is valid OpenAPI 3.1, and describes every route exchange
// builds at the path it is mounted at, with the preconditions it reads
// and the statuses it answers.
func TestBuild_DescribesEveryRoute(t *testing.T) {
	api := newDocAPI(t)
	doc := api.build(t)
	requireValidOpenAPI(t, doc)
	assert.Equal(t, quarryopenapi.Version, doc.OpenAPI)

	mounts := []struct {
		prefix string
		routes []exchange.Route
	}{{"/api/items", api.itemRoutes}, {"/api/owners", api.ownerRoutes}, {"/api", api.schemaRoutes}}
	var described int
	for _, m := range mounts {
		for _, route := range m.routes {
			path := m.prefix + "/" + route.Path
			if route.Path == "" {
				path = m.prefix
			}
			op := operation(doc, route.Method, path)
			require.NotNil(t, op, "%s %s", route.Method, path)
			described++
			assert.NotEmpty(t, op.OperationID)
			for _, param := range route.Params {
				assert.Contains(t, path, "{"+param+"}")
			}
			ifMatch := header(op, "If-Match")
			_, precondition := op.Responses["428"]
			assert.Equal(t, route.RequiresPrecondition, precondition, "%s %s answers 428 exactly when it requires If-Match", route.Method, path)
			if !route.RequiresPrecondition {
				continue
			}
			require.NotNil(t, ifMatch, "%s %s", route.Method, path)
			// A create needs it for a merge alone.
			assert.Equal(t, route.Method != "POST", ifMatch.Required, "%s %s", route.Method, path)
			// A collection's route has no one row whose tag it could name.
			var offered []any
			if len(route.Params) == 0 {
				offered = []any{"*"}
			}
			assert.Equal(t, offered, ifMatch.Schema.Enum, "%s %s", route.Method, path)
		}
	}
	assert.Equal(t, 11+8+2, described, "items serve every route; owners every route but the batch routes, keyed by two columns, and the restore of rows they do not delete softly; and the two schema routes")

	resolutions := func(path string) []any {
		op := operation(doc, "POST", path)
		at := slices.IndexFunc(op.Parameters, func(p *quarryopenapi.Parameter) bool {
			named := p.Name == exchange.ParamResolution
			return named
		})
		require.GreaterOrEqual(t, at, 0)
		offered := op.Parameters[at].Schema.Enum
		return offered
	}
	assert.Equal(t, []any{exchange.ResolutionSkip, exchange.ResolutionMerge}, resolutions("/api/items"))
	assert.Equal(t, []any{exchange.ResolutionSkip, exchange.ResolutionMerge}, resolutions("/api/owners"))

	get := operation(doc, "GET", "/api/items/{id}")
	assert.Contains(t, get.Responses["200"].Headers, "ETag", "a tagged route's one-row answer names its state")
	ownerGet := operation(doc, "GET", "/api/owners/{id}/{name}")
	assert.NotContains(t, ownerGet.Responses["200"].Headers, "ETag", "an untagged route's does not")
	assert.Nil(t, operation(doc, "PATCH", "/api/owners"), "a resource keyed by two columns serves no batch")
	assert.Nil(t, operation(doc, "POST", "/api/owners/{id}/{name}/restore"), "nor a restore without soft deletes")

	ids := map[string]bool{}
	for _, item := range doc.Paths {
		for _, op := range []*quarryopenapi.Operation{item.Get, item.Put, item.Post, item.Delete, item.Patch, item.AdditionalOperations["QUERY"]} {
			if op == nil {
				continue
			}
			assert.False(t, ids[op.OperationID], "operation ID %s is unique", op.OperationID)
			ids[op.OperationID] = true
		}
	}
}

func TestBuild_QueryOperationIDs(t *testing.T) {
	api := newDocAPI(t)
	doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "products", Version: "1"}, api.reg,
		quarryopenapi.Resource("/products", api.items, api.itemRoutes, quarryopenapi.Named("Product")),
		quarryopenapi.Resource("/others", api.owners, api.ownerRoutes, quarryopenapi.Named("ByQueryProduct")),
		quarryopenapi.Schemas("/api", api.schemaRoutes))
	require.NoError(t, err)
	products := doc.Paths["/products"]
	listID := doc.Paths["/others"].Get.OperationID
	assert.NotEqual(t, listID, products.AdditionalOperations["QUERY"].OperationID)
	doc.UseOpenAPI32()
	assert.NotEqual(t, listID, products.Query.OperationID)
}

func TestBuild_QueryExtension(t *testing.T) {
	doc := newDocAPI(t).build(t)
	path := "/api/items"
	item := doc.Paths[path]
	query := item.AdditionalOperations["QUERY"]
	require.NotNil(t, query)
	post := operation(doc, "POST", path+"/query")
	assert.Equal(t, post.RequestBody, query.RequestBody)
	assert.Equal(t, item.Get.Responses["200"].Content, query.Responses["200"].Content)
	for _, status := range []string{"200", "304"} {
		assert.Contains(t, query.Responses[status].Headers, "ETag")
		assert.Contains(t, query.Responses[status].Headers, "Accept-Query")
	}
	assert.Contains(t, query.Responses, "406")
	assert.NotNil(t, header(query, "If-None-Match"))
	assert.NotNil(t, header(query, "If-Match"))
	wire, err := json.Marshal(item)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"x-oai-additionalOperations":{"QUERY":`)
	doc.UseOpenAPI32()
	assert.Equal(t, "3.2.0", doc.OpenAPI)
	wire, err = json.Marshal(item)
	require.NoError(t, err)
	assert.NotContains(t, string(wire), "x-oai-additionalOperations")
	assert.Contains(t, string(wire), `"query":{`)
	assert.Same(t, query, item.Query)
	h, err := quarryopenapi.Handler(doc)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/openapi.json", nil))
	assert.Equal(t, "application/vnd.oai.openapi+json;version=3.2", rec.Header().Get("Content-Type"))
	assert.Same(t, post, operation(doc, "POST", path+"/query"))
}

// facetedRow has a facetable field.
type facetedRow struct {
	ID       string `json:"id"       db:"id"       quarry:"filter,sort"`
	Category string `json:"category" db:"category" quarry:"filter,facet" facet:"terms"`
}

// The document offers a resource's facets, in the list's facets parameter
// and its x-quarry facetable list, exactly where the native document lists
// facetable fields: where the resource serves facets.
func TestBuild_OffersFacetsOnlyWhereTheResourceServesThem(t *testing.T) {
	cases := []struct {
		name   string
		opts   []quarry.ResourceOption
		facets bool
	}{
		{"every operation", nil, true},
		{"operations without facets", []quarry.ResourceOption{quarry.Operations(quarry.OperationList, quarry.OperationGet)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := quarry.MustDefine[facetedRow]("faceted_rows", tc.opts...)
			res, err := def.Bind(providertest.Compile(filtersql.SQLite()))
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, res))
			routes, err := exchange.Routes(res, func(context.Context, exchange.Request) (quarry.Scope, error) {
				return quarry.Scope{}, nil
			})
			require.NoError(t, err)
			doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "rows", Version: "1"}, reg, quarryopenapi.Resource("/rows", res, routes))
			require.NoError(t, err)
			requireValidOpenAPI(t, doc)

			native := reg.SchemaFor("faceted_rows")
			require.NotNil(t, native)
			assert.Equal(t, tc.facets, native.Filter.Fields["category"].Facetable)
			list := operation(doc, "GET", "/rows")
			require.NotNil(t, list)
			hasFacets := slices.ContainsFunc(list.Parameters, func(p *quarryopenapi.Parameter) bool {
				named := p.In == "query" && p.Name == filter.ParamFacets
				return named
			})
			assert.Equal(t, tc.facets, hasFacets, "the list's facets parameter")
			encoded, err := json.Marshal(doc.Components.Schemas)
			require.NoError(t, err)
			var schemas map[string]struct {
				Quarry *struct {
					Resource  string   `json:"resource"`
					Facetable []string `json:"facetable"`
				} `json:"x-quarry"`
			}
			require.NoError(t, json.Unmarshal(encoded, &schemas))
			var facetable []string
			var found bool
			for _, schema := range schemas {
				if schema.Quarry != nil && schema.Quarry.Resource == "faceted_rows" {
					facetable, found = schema.Quarry.Facetable, true
				}
			}
			require.True(t, found, "the row component carries x-quarry")
			assert.Equal(t, tc.facets, slices.Contains(facetable, "category"), "x-quarry's facetable list")
		})
	}
}

// archivedRow is a row a resource may keep soft-deleted.
type archivedRow struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// The document offers include_deleted, as a list parameter and a member of
// the list body, exactly where the native document's list.deleted_rows is
// true: a resource whose document says it keeps no deleted rows takes none.
func TestBuild_OffersIncludeDeletedWhereTheDocumentKeepsDeletedRows(t *testing.T) {
	cases := []struct {
		name    string
		opts    []quarry.ResourceOption
		deleted bool
	}{
		{"a deleted column", []quarry.ResourceOption{quarry.DeletedColumn("deleted_at")}, true},
		{"no deleted column", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			native, parameter, member := listDocuments(t, filter.ParamIncludeDeleted, tc.opts...)
			assert.Equal(t, &tc.deleted, native.DeletedRows, "the native document's list.deleted_rows")
			assert.Equal(t, tc.deleted, parameter != nil, "the list's include_deleted parameter")
			assert.Equal(t, tc.deleted, member != nil, "the list body's include_deleted member")
		})
	}
}

// listDocuments defines archived_rows with opts and builds its documents:
// the native list section, and the OpenAPI list's query parameter and list
// body member of that name, each nil where the document has none.
func listDocuments(t *testing.T, name string, opts ...quarry.ResourceOption) (*client.ListSchema, *quarryopenapi.Parameter, *quarryopenapi.Schema) {
	t.Helper()
	def := quarry.MustDefine[archivedRow]("archived_rows", opts...)
	res, err := def.Bind(providertest.Compile(filtersql.SQLite()))
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, res))
	routes, err := exchange.Routes(res, func(context.Context, exchange.Request) (quarry.Scope, error) {
		return quarry.Scope{}, nil
	})
	require.NoError(t, err)
	doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "rows", Version: "1"}, reg, quarryopenapi.Resource("/rows", res, routes))
	require.NoError(t, err)
	requireValidOpenAPI(t, doc)

	native := reg.SchemaFor("archived_rows")
	require.NotNil(t, native)
	require.NotNil(t, native.List)
	list := operation(doc, "GET", "/rows")
	require.NotNil(t, list)
	var parameter *quarryopenapi.Parameter
	at := slices.IndexFunc(list.Parameters, func(p *quarryopenapi.Parameter) bool {
		named := p.In == "query" && p.Name == name
		return named
	})
	if at >= 0 {
		parameter = list.Parameters[at]
	}
	query := operation(doc, "POST", "/rows/query")
	require.NotNil(t, query)
	require.NotNil(t, query.RequestBody)
	ref := query.RequestBody.Content["application/json"].Schema.Ref
	body := doc.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
	require.NotNil(t, body, "the list body component %s", ref)
	member := body.Properties[name]
	return native.List, parameter, member
}

// The document offers offset, as a list parameter and a member of the list
// body bounded as the native document's list.max_offset, exactly where the
// resource offers offset paging.
func TestBuild_OffersOffsetWhereTheResourcePagesByOffset(t *testing.T) {
	cases := []struct {
		name string
		opts []quarry.ResourceOption
		max  int
	}{
		{"the default bound", []quarry.ResourceOption{quarry.OffsetPaging(0)}, quarry.DefaultMaxOffset},
		{"a bound of its own", []quarry.ResourceOption{quarry.OffsetPaging(500)}, 500},
		{"cursors alone", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			native, parameter, member := listDocuments(t, filter.ParamOffset, tc.opts...)
			assert.Equal(t, tc.max, native.MaxOffset, "the native document's list.max_offset")
			if tc.max == 0 {
				assert.Nil(t, parameter)
				assert.Nil(t, member)
				return
			}
			bound := json.Number(strconv.Itoa(tc.max))
			require.NotNil(t, parameter)
			require.NotNil(t, parameter.Schema)
			assert.Equal(t, &bound, parameter.Schema.Maximum)
			require.NotNil(t, member)
			assert.Equal(t, &bound, member.Maximum)
		})
	}
}

// addressed is a row with a document whose members leave their nil out.
type addressed struct {
	ID      string  `json:"id"                db:"id"       quarry:"filter,sort"`
	Nick    *string `json:"nick,omitempty"    db:"nick"     quarry:"patch"`
	Address address `json:"address,omitempty" db:"address"  quarry:"patch"`
}

type address struct {
	Unit  *string  `json:"unit,omitempty"`
	Lines []string `json:"lines,omitzero"`
}

// A member that leaves its nil out is never null in an answer, in a document
// within the row too, and takes null in each body that writes it.
func TestBuild_AMemberThatLeavesItsNilOutTakesNullInBodiesAlone(t *testing.T) {
	rows, err := quarry.New[addressed](providertest.Compile(filtersql.SQLite()), "addressed")
	require.NoError(t, err)
	routes, err := exchange.Routes(rows, func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil })
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, rows))
	doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "rows", Version: "1"}, reg, quarryopenapi.Resource("/rows", rows, routes))
	require.NoError(t, err)
	requireValidOpenAPI(t, doc)
	for _, tt := range []struct{ suffix, text, list string }{
		{"", `"string"`, `"array"`},
		{"Create", `["string","null"]`, `["array","null"]`},
		{"Replace", `["string","null"]`, `["array","null"]`},
	} {
		t.Run("Addressed"+tt.suffix, func(t *testing.T) {
			schema := doc.Components.Schemas["Addressed"+tt.suffix]
			require.NotNil(t, schema)
			assert.JSONEq(t, tt.text, typesOf(t, schema.Properties["nick"]))
			held := schema.Properties["address"]
			require.NotNil(t, held)
			assert.Equal(t, "#/components/schemas/Address"+tt.suffix, held.Ref)
			within := doc.Components.Schemas["Address"+tt.suffix]
			require.NotNil(t, within)
			assert.JSONEq(t, tt.text, typesOf(t, within.Properties["unit"]))
			assert.JSONEq(t, tt.list, typesOf(t, within.Properties["lines"]))
		})
	}
	patched := doc.Components.Schemas["AddressedMergePatch"]
	require.NotNil(t, patched)
	assert.JSONEq(t, `["string","null"]`, typesOf(t, patched.Properties["nick"]), "a merge patch's null clears it")
}

// typesOf is s's type keyword as the document writes it.
func typesOf(t *testing.T, s *quarryopenapi.Schema) string {
	t.Helper()
	require.NotNil(t, s)
	data, err := json.Marshal(s.Type)
	require.NoError(t, err)
	types := string(data)
	return types
}

// page_size's default is the list route's, which the options the routes are
// built with may set.
func TestBuild_PageSizeDefaultsToTheRoutes(t *testing.T) {
	items, err := quarry.New[docOwner](providertest.Compile(filtersql.SQLite()), "owners", quarry.PageSize(20, 100))
	require.NoError(t, err)
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil }
	for _, tt := range []struct {
		name string
		opts []exchange.Option
		want string
	}{
		{"the resource's", nil, "20"},
		{"bounded routes", []exchange.Option{exchange.WithListOptions(quarry.PageBounds(5, 10))}, "5"},
		{"routes of a larger page", []exchange.Option{exchange.WithListOptions(quarry.PageBounds(50, 100))}, "50"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			routes, err := exchange.Routes(items, scopeOf, tt.opts...)
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, items))
			doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "owners", Version: "1"}, reg, quarryopenapi.Resource("/owners", items, routes))
			require.NoError(t, err)
			for _, param := range doc.Paths["/owners"].Get.Parameters {
				if param.Name == filter.ParamPageSize {
					assert.JSONEq(t, tt.want, string(param.Schema.Default))
					return
				}
			}
			t.Fatal("the list has no page_size")
		})
	}
}

// include_total offers the totals the schema document names, as a query
// parameter and as a list body's member alike, and states the most rows a
// count reads where the resource bounds it.
func TestBuild_IncludeTotalOffersTheResourcesTotals(t *testing.T) {
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) {
		return quarry.Scope{}, nil
	}
	for _, tt := range []struct {
		name  string
		opts  []quarry.Option
		enum  []any
		bound string
	}{
		{
			name: "every total, counted up to the default bound", enum: []any{"exact", "estimated"},
			bound: "A count reads at most 10000 rows, so a counted total of 10000 means 10000 or more.",
		},
		{name: "every total, counted whole", opts: []quarry.Option{quarry.TotalsUnbounded()}, enum: []any{"exact", "estimated"}},
		{
			name: "estimated alone, counted up to a bound", opts: []quarry.Option{quarry.EstimatedTotalsOnly(), quarry.TotalsUpTo(1000)},
			enum: []any{"estimated"}, bound: "A count reads at most 1000 rows, so a counted total of 1000 means 1000 or more.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := providertest.Compile(filtersql.SQLite())
			owners, err := quarry.New[docOwner](p, "doc_owners", append([]quarry.Option{quarry.PrimaryKey("id", "name")}, tt.opts...)...)
			require.NoError(t, err)
			reg := exchange.NewSchemaRegistry()
			require.NoError(t, exchange.RegisterResource(reg, owners))
			routes, err := exchange.Routes(owners, scopeOf)
			require.NoError(t, err)
			doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "owners", Version: "1"}, reg, quarryopenapi.Resource("/api/owners", owners, routes))
			require.NoError(t, err)
			requireValidOpenAPI(t, doc)

			list := operation(doc, "GET", "/api/owners")
			require.NotNil(t, list)
			at := slices.IndexFunc(list.Parameters, func(p *quarryopenapi.Parameter) bool {
				named := p.In == "query" && p.Name == filter.ParamIncludeTotal
				return named
			})
			require.GreaterOrEqual(t, at, 0)
			param := list.Parameters[at]
			body := doc.Components.Schemas["DocOwnerListBody"]
			require.NotNil(t, body)
			member := body.Properties[filter.ParamIncludeTotal]
			require.NotNil(t, member)
			for where, got := range map[string]struct {
				enum        []any
				description string
			}{"the parameter": {param.Schema.Enum, param.Description}, "the body member": {member.Enum, member.Description}} {
				assert.Equal(t, tt.enum, got.enum, where)
				assert.True(t, strings.HasPrefix(got.description, "Counts the rows the list matches in page_info.total_count."), where)
				if tt.bound == "" {
					assert.NotContains(t, got.description, "at most", where)
					continue
				}
				assert.True(t, strings.HasSuffix(got.description, tt.bound), "%s: %s", where, got.description)
			}
		})
	}
}

// The validation the tests rely on refuses what the OpenAPI schema
// refuses: another version, an operation with no responses, a schema
// keyword of the wrong type.
func TestValidateOpenAPI_RefusesAnInvalidDocument(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(doc *quarryopenapi.Document)
	}{
		{name: "OpenAPI 3.0", mutate: func(doc *quarryopenapi.Document) { doc.OpenAPI = "3.0.3" }},
		{name: "no responses", mutate: func(doc *quarryopenapi.Document) { doc.Paths["/api/items"].Get.Responses = nil }},
		{name: "negative minLength", mutate: func(doc *quarryopenapi.Document) {
			negative := -1
			doc.Components.Schemas["DocItemRow"].MinLength = &negative
		}},
	}
	api := newDocAPI(t)
	require.NoError(t, validateOpenAPI(t, api.build(t)))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := api.build(t)
			tt.mutate(doc)
			assert.Error(t, validateOpenAPI(t, doc))
		})
	}
}

// docNamed declares arrays under names no component can take, and one under
// the name that an element's own array is a component by.
type docNamed struct {
	ID     string          `json:"id"                 db:"id"     quarry:"filter"`
	Slash  []string        `json:"a/b~c"              db:"slash"  quarry:"filter"`
	Spelt  []string        `json:"a-2Fb-7Ec"          db:"spelt"  quarry:"filter"`
	Accent []string        `json:"étage 1"            db:"accent" quarry:"filter"`
	Lines  json.RawMessage `json:"lines"              db:"lines"  quarry:"filter" elements:"sku:string;tags:[]string"`
	Nested []string        `json:"lines.element.tags" db:"nested" quarry:"filter"`
}

// Every reference of a document names something it holds, and the document
// is valid, whatever a resource names its members.
func TestBuild_ReferencesResolve(t *testing.T) {
	p := providertest.Compile(filtersql.Postgres(filtersql.PostgresConfig{}))
	named, err := quarry.MustDefine[docNamed]("doc_named").Bind(p)
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, named))
	routes, err := exchange.Routes(named, func(context.Context, exchange.Request) (quarry.Scope, error) {
		return quarry.Scope{}, nil
	})
	require.NoError(t, err)
	doc, err := quarryopenapi.Build(quarryopenapi.Info{Title: "named", Version: "1"}, reg, quarryopenapi.Resource("/api/named", named, routes))
	require.NoError(t, err)
	requireValidOpenAPI(t, doc)

	api := newDocAPI(t)
	for _, doc := range []*quarryopenapi.Document{doc, api.build(t)} {
		data, err := json.Marshal(doc)
		require.NoError(t, err)
		var root any
		require.NoError(t, json.Unmarshal(data, &root))
		refs := references(root)
		require.NotEmpty(t, refs)
		for _, ref := range refs {
			assert.NotNil(t, referred(t, root, ref), "%s names nothing", ref)
		}
	}
	var elements []string
	for component := range doc.Components.Schemas {
		if strings.HasSuffix(component, ".element") {
			elements = append(elements, component)
		}
	}
	assert.Len(t, elements, 6, "one component an array: %v", elements)
}

// references are the references value holds, at any depth.
func references(value any) []string {
	var refs []string
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			refs = append(refs, references(item)...)
		}
	case map[string]any:
		for name, member := range value {
			ref, text := member.(string)
			if name == "$ref" && text {
				refs = append(refs, ref)
				continue
			}
			refs = append(refs, references(member)...)
		}
	}
	return refs
}

// referred is what ref, a URI whose fragment is a JSON Pointer (RFC 6901),
// names in root; nil when it names nothing.
func referred(t *testing.T, root any, ref string) any {
	t.Helper()
	uri, err := url.Parse(ref)
	require.NoError(t, err)
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	value := root
	for _, token := range strings.Split(uri.Fragment, "/")[1:] {
		object, _ := value.(map[string]any)
		value = object[unescape.Replace(token)]
	}
	return value
}

// Every status an operation answers a refusal with is the one exchange
// answers each of its codes with, and its codes are quarry's.
func TestBuild_RefusalsAnswerExchangeStatuses(t *testing.T) {
	doc := newDocAPI(t).build(t)
	known := make(map[string]bool)
	for _, code := range quarryerr.Codes() {
		known[code.String()] = true
	}
	require.NotEmpty(t, doc.Components.Responses)
	for name, response := range doc.Components.Responses {
		status, err := strconv.Atoi(name[len(name)-3:])
		require.NoError(t, err, name)
		schema := response.Content["application/json"].Schema
		assert.Equal(t, "#/components/schemas/Problem", schema.Ref)
		codes := schema.Properties["code"].Enum
		require.NotEmpty(t, codes, name)
		for _, code := range codes {
			text := code.(string)
			assert.True(t, known[text], "%s answers %s, no code of quarry's", name, text)
			assert.Equal(t, status, exchange.Status(quarryerr.Code(text)), "%s answers %s", name, text)
		}
	}
}

// A route that reads a body documents its 415, E2123 alone, with the
// fields exchange lists the media types it reads in: Accept, and
// Accept-Patch for a PATCH or Accept-Post for a POST.
func TestBuild_DocumentsAnUnsupportedMediaTypesFields(t *testing.T) {
	doc := newDocAPI(t).build(t)
	for name, fields := range map[string][]string{
		"Query415":      {"Accept", "Accept-Post"},
		"HttpQuery415":  {"Accept", "Accept-Query"},
		"Create415":     {"Accept", "Accept-Post"},
		"Replace415":    {"Accept"},
		"Update415":     {"Accept", "Accept-Patch"},
		"UpdateMany415": {"Accept", "Accept-Patch"},
	} {
		response, ok := doc.Components.Responses[name]
		require.True(t, ok, "no %s", name)
		assert.Equal(t, []any{"E2123"}, response.Content["application/json"].Schema.Properties["code"].Enum, name)
		assert.ElementsMatch(t, fields, slices.Collect(maps.Keys(response.Headers)), name)
	}
}

// Every operation documents the failures the binding answers for it
// (exchange.Failure): a resource's routes those of a request that waits on
// the database, the 503 with the field that says when to send the request
// again, and a route that reads a body the one it did not receive whole. A
// schema route documents the internal error alone. Between them the
// operations document every code of the catalog but a scope function's two,
// which are the application's to state (Refusals).
func TestBuild_DocumentsTheFailuresNoRequestIsToBlameFor(t *testing.T) {
	doc := newDocAPI(t).build(t)
	documented := make(map[string]bool)
	for _, response := range doc.Components.Responses {
		for _, code := range response.Content["application/json"].Schema.Properties["code"].Enum {
			documented[code.(string)] = true
		}
	}
	scope := []quarryerr.Code{quarryerr.CodeUnauthenticated, quarryerr.CodeForbidden}
	for _, code := range quarryerr.Codes() {
		stated := !slices.Contains(scope, code)
		assert.Equal(t, stated, documented[code.String()], "an operation documents %s", code)
	}

	for name, want := range map[string][]any{
		"Get499":         {"E2126"},
		"Get500":         {"E2122", "E2129", "E2130"},
		"Get503":         {"E2128"},
		"Get504":         {"E2127"},
		"UpdateMany499":  {"E2126"},
		"UpdateMany500":  {"E2122", "E2129", "E2130"},
		"UpdateMany503":  {"E2128"},
		"UpdateMany504":  {"E2127"},
		"GetSchema500":   {"E2120", "E2121", "E2130"},
		"ListSchemas500": {"E2120", "E2121", "E2130"},
	} {
		response, ok := doc.Components.Responses[name]
		require.True(t, ok, "no %s", name)
		assert.ElementsMatch(t, want, response.Content["application/json"].Schema.Properties["code"].Enum, name)
	}
	for _, name := range []string{"Get503", "List503", "Create503", "UpdateMany503", "Delete503"} {
		response, ok := doc.Components.Responses[name]
		require.True(t, ok, "no %s", name)
		assert.Equal(t, []string{"Retry-After"}, slices.Collect(maps.Keys(response.Headers)), name)
	}
	for _, name := range []string{"GetSchema499", "GetSchema503", "GetSchema504", "ListSchemas499", "ListSchemas503", "ListSchemas504"} {
		assert.NotContains(t, doc.Components.Responses, name, "a schema route waits on no database")
	}
	for name, reads := range map[string]bool{
		"Query400": true, "HttpQuery400": true, "Create400": true, "Replace400": true, "Update400": true, "UpdateMany400": true,
		"List400": false, "Get400": false, "Delete400": false, "DeleteMany400": false, "Restore400": false,
	} {
		response, ok := doc.Components.Responses[name]
		require.True(t, ok, "no %s", name)
		codes := response.Content["application/json"].Schema.Properties["code"].Enum
		if reads {
			assert.Contains(t, codes, "E2125", name)
			continue
		}
		assert.NotContains(t, codes, "E2125", "%s reads no body", name)
	}
}

// Refusals adds the application's codes to every operation's response of
// their status, beside quarry's, and Build refuses a refusal no problem
// answers.
func TestBuild_AddsTheApplicationsRefusals(t *testing.T) {
	api := newDocAPI(t)
	challenge := map[string]*quarryopenapi.Header{"WWW-Authenticate": {Schema: &quarryopenapi.Schema{Type: quarryopenapi.Types{"string"}}}}
	doc := api.build(t, quarryopenapi.Refusals(
		quarryopenapi.Refusal{Status: http.StatusUnauthorized, Code: quarryerr.CodeUnauthenticated.String(), Message: "no valid bearer token", Headers: challenge},
		quarryopenapi.Refusal{Status: http.StatusInternalServerError, Code: "E5001", Message: "internal error"},
	))
	requireValidOpenAPI(t, doc)
	for path, item := range doc.Paths {
		for _, op := range []*quarryopenapi.Operation{item.Get, item.Put, item.Post, item.Delete, item.Patch, item.AdditionalOperations["QUERY"]} {
			if op == nil {
				continue
			}
			unauthorized := op.Responses["401"]
			require.NotNil(t, unauthorized, "%s %s", path, op.OperationID)
			response := doc.Components.Responses[strings.TrimPrefix(unauthorized.Ref, "#/components/responses/")]
			require.NotNil(t, response)
			assert.Contains(t, response.Headers, "WWW-Authenticate")
		}
	}
	failed := doc.Components.Responses["List500"]
	require.NotNil(t, failed)
	assert.ElementsMatch(t, []any{"E2122", "E2129", "E2130", "E5001"}, failed.Content["application/json"].Schema.Properties["code"].Enum)

	for _, refusal := range []quarryopenapi.Refusal{{Status: 200, Code: "E4001"}, {Status: 400, Code: "bad"}} {
		_, err := quarryopenapi.Build(quarryopenapi.Info{Title: "items", Version: "1"}, api.reg, quarryopenapi.Refusals(refusal))
		assert.ErrorIs(t, err, quarryopenapi.ErrBuild)
	}
}

// Build refuses parts it cannot describe, naming what is wrong.
func TestBuild_RefusesWhatItCannotDescribe(t *testing.T) {
	api := newDocAPI(t)
	info := quarryopenapi.Info{Title: "items", Version: "1"}
	tests := []struct {
		name  string
		info  quarryopenapi.Info
		reg   *exchange.SchemaRegistry
		parts []quarryopenapi.Part
		want  string
	}{
		{name: "untitled", info: quarryopenapi.Info{Version: "1"}, reg: api.reg, want: "title"},
		{name: "no registry", info: info, want: "registry"},
		{
			name: "unregistered", info: info, reg: exchange.NewSchemaRegistry(),
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/items", api.items, api.itemRoutes)}, want: "no schema document of doc_items",
		},
		{
			name: "mounted twice", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/a", api.items, api.itemRoutes), quarryopenapi.Resource("/b", api.items, api.itemRoutes)}, want: "mounted twice",
		},
		{
			name: "named alike", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{
				quarryopenapi.Resource("/a", api.items, api.itemRoutes, quarryopenapi.Named("Thing")),
				quarryopenapi.Resource("/b", api.owners, api.ownerRoutes, quarryopenapi.Named("ThingFilter")),
			},
			want: "name the resource with Named",
		},
		{
			name: "duplicate operation ID", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{
				quarryopenapi.Resource("/a", api.items, api.itemRoutes, quarryopenapi.Named("Product")),
				quarryopenapi.Resource("/b", api.owners, api.ownerRoutes, quarryopenapi.Named("ManyProduct")),
			},
			want: "operationId",
		},
		{
			name: "named as a shared component", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/a", api.items, api.itemRoutes, quarryopenapi.Named("Problem"))},
			want:  "every document",
		},
		{
			name: "no identifier", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/a", api.items, api.itemRoutes, quarryopenapi.Named("doc-items"))},
			want:  "no identifier",
		},
		{
			name: "routed twice", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/a", api.items, api.itemRoutes), quarryopenapi.Resource("/a", api.owners, slices.Clone(api.itemRoutes[:1]))},
			want:  "routed twice",
		},
		{
			name: "no route of exchange's", info: info, reg: api.reg,
			parts: []quarryopenapi.Part{quarryopenapi.Resource("/a", api.items, []exchange.Route{{Operation: quarry.OperationList, Method: "PUT", Path: "x"}})},
			want:  "no route of exchange.Routes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := quarryopenapi.Build(tt.info, tt.reg, tt.parts...)
			require.ErrorIs(t, err, quarryopenapi.ErrBuild)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

// Handler serves the document with an ETag of its content, answers 304
// while If-None-Match names it, 412 when If-Match names another, refuses
// under handling=strict a preference a read does not apply, and refuses a
// method other than GET and HEAD.
func TestHandler_ServesTheDocument(t *testing.T) {
	doc := newDocAPI(t).build(t)
	h, err := quarryopenapi.Handler(doc)
	require.NoError(t, err)
	serve := func(method string, header http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, "/openapi.json", nil)
		maps.Copy(req.Header, header)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	got := serve(http.MethodGet, nil)
	require.Equal(t, http.StatusOK, got.Code)
	assert.Equal(t, quarryopenapi.DocumentMediaType, got.Header().Get("Content-Type"))
	etag := got.Header().Get("ETag")
	require.NotEmpty(t, etag)
	var served quarryopenapi.Document
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &served))
	assert.Equal(t, doc.Info, served.Info)
	again, err := json.Marshal(&served)
	require.NoError(t, err)
	assert.JSONEq(t, got.Body.String(), string(again), "the document reads back as it was written")

	assert.Equal(t, http.StatusNotModified, serve(http.MethodGet, http.Header{"If-None-Match": {etag}}).Code)
	assert.Equal(t, http.StatusOK, serve(http.MethodGet, http.Header{"If-None-Match": {`"other"`}}).Code)
	refused := serve(http.MethodGet, http.Header{"If-Match": {`"other"`}})
	assert.Equal(t, http.StatusPreconditionFailed, refused.Code)
	problem := client.DecodeError(refused.Code, refused.Body.Bytes())
	assert.Equal(t, client.Code(quarryerr.CodePreconditionFailed.String()), problem.Code)
	lenient := serve(http.MethodGet, http.Header{"Prefer": {"respond-async"}})
	assert.Equal(t, http.StatusOK, lenient.Code, "a preference no route applies is ignored without handling=strict")
	strict := serve(http.MethodGet, http.Header{"Prefer": {"handling=strict, respond-async"}, "If-None-Match": {etag}})
	assert.Equal(t, http.StatusBadRequest, strict.Code, "the preference is refused before the precondition is read")
	assert.Equal(t, "handling=strict", strict.Header().Get("Preference-Applied"))
	problem = client.DecodeError(strict.Code, strict.Body.Bytes())
	assert.Equal(t, client.Code(quarryerr.CodePreferenceRefused.String()), problem.Code)
	assert.Equal(t, []any{"respond-async"}, problem.Details["tokens"])
	head := serve(http.MethodHead, nil)
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, etag, head.Header().Get("ETag"))
	post := serve(http.MethodPost, nil)
	assert.Equal(t, http.StatusMethodNotAllowed, post.Code)
	assert.Equal(t, "GET, HEAD", post.Header().Get("Allow"))

	other := newDocAPI(t).build(t)
	other.Info.Version = "2"
	h2, err := quarryopenapi.Handler(other)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/openapi.json", nil))
	assert.NotEqual(t, etag, rec.Header().Get("ETag"), "another document has another ETag")
}
