package quarry

import (
	"encoding/json"
	"io"
	"net/url"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
)

// ParseKey reads a key from its columns' texts, one per key column in key
// order, as an item route's path segments carry them (exchange.Routes).
// An integer column's text is decimal digits with an optional minus sign, a
// float column's a JSON number, a bool column's what strconv.ParseBool
// reads, as a filter's query parameter is read, and every other column's
// its value's text: a string as itself, a UUID, decimal, date, time,
// timestamp, interval or network address in any spelling NormalizeScalar
// reads. The key is then normalized as ByKey's is, so ParseKey's key and
// ByKey's name a row alike. A text its column cannot hold, or an integer
// beyond the int64 every provider stores (corevalue.ErrIntegerBeyondStorage), is
// ErrNoSuchKey naming the column; another number of texts than key columns
// is the caller's ErrKeyInvalid.
func (t *Table) ParseKey(texts ...string) (Key, error) {
	key, err := engine.Of(t).ParseKey(texts...)
	return key, err
}

// ListRequest is a list request validated against its resource: what the
// caller asked for. Nothing in it is trusted — the server's decisions travel
// in a Scope. Only a resource's parsers make one (ParseList, ParseListInput,
// ParseListBody, ParseListRequest or ParseListPost), only quarryplan.List of
// that resource compiles it (ErrForeign), and its fields are read through
// methods: a server that wants another request parses another ListInput.
type ListRequest engine.ListRequest

// Filter is the JSON filter parameter ANDed with the flat field
// parameters, bounded as one expression; nil filters nothing.
func (req *ListRequest) Filter() *filter.ParsedFilter {
	parsedFilter := (*engine.ListRequest)(req).Filter()
	return parsedFilter
}

// WithFilter returns a copy of the request filtered by f instead: another
// filter its resource parsed; nil filters nothing. A filter parsed for
// another schema is ErrForeign.
func (req *ListRequest) WithFilter(f *filter.ParsedFilter) (*ListRequest, error) {
	listRequest, err := (*engine.ListRequest)(req).WithFilter(f)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// WithFields returns a copy of the request under the field mask names, each
// checked as ListInput.Fields is, in place of its own; no name masks nothing.
// A server that leaves fields out of an answer whatever the request asked, as
// one whose caller may not read them, reads no column of them with it: name
// the fields the answer shows and read the page with ListPartial. A mask on a
// request for no rows (NoRows) is E2067.
func (req *ListRequest) WithFields(names ...string) (*ListRequest, error) {
	listRequest, err := (*engine.ListRequest)(req).WithFields(names...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// Sort is the requested order; nil orders by the key.
func (req *ListRequest) Sort() *filter.SortResult {
	sortResult := (*engine.ListRequest)(req).Sort()
	return sortResult
}

// Cursor is the opaque cursor the request resumes after; empty is the first
// page.
func (req *ListRequest) Cursor() string {
	cursor := (*engine.ListRequest)(req).Cursor()
	return cursor
}

// Offset is the rows the page skips (OffsetPaging); 0 skips none.
func (req *ListRequest) Offset() int {
	offset := (*engine.ListRequest)(req).Offset()
	return offset
}

// PageSize is the page size: the request's, clamped to the maximum, or the
// default when it names none; 0 for a request for no rows (NoRows). Both are
// the resource's, or the PageBounds' it was parsed under.
func (req *ListRequest) PageSize() int {
	pageSize := (*engine.ListRequest)(req).PageSize()
	return pageSize
}

// NoRows reports whether the request asks for no rows, only its facets or
// its total (ListInput.NoRows, page_size=0): a list reads no page, and
// answers no items and no cursors.
func (req *ListRequest) NoRows() bool {
	noRows := (*engine.ListRequest)(req).NoRows()
	return noRows
}

// Total is how the request asks for the matched population's size:
// filter.TotalNone for none.
func (req *ListRequest) Total() filter.Total {
	total := (*engine.ListRequest)(req).Total()
	return total
}

// IncludeDeleted reports whether the request asks for soft-deleted rows too;
// Scope.IncludeDeleted decides whether the caller gets them.
func (req *ListRequest) IncludeDeleted() bool {
	includeDeleted := (*engine.ListRequest)(req).IncludeDeleted()
	return includeDeleted
}

// Search is the free-text search, trimmed; empty searches nothing.
func (req *ListRequest) Search() string {
	search := (*engine.ListRequest)(req).Search()
	return search
}

// Grouping is what the request groups and aggregates the matched rows by;
// nil for nothing. It is a copy.
func (req *ListRequest) Grouping() *filter.Grouping {
	grouping := (*engine.ListRequest)(req).Grouping()
	return grouping
}

// Facets names facetable fields to count by.
func (req *ListRequest) Facets() []string {
	facets := (*engine.ListRequest)(req).Facets()
	return facets
}

// Include names relation fields whose IDs to project beside the page.
func (req *ListRequest) Include() []string {
	include := (*engine.ListRequest)(req).Include()
	return include
}

// Expand names the Expandable relations whose related rows the page
// carries beside their keys, which it names in its Relations whether or
// not Include names them.
func (req *ListRequest) Expand() []string {
	expand := (*engine.ListRequest)(req).Expand()
	return expand
}

// ExpandFields is the field mask of an expanded relation's rows
// (`fields[relation]`): the fields of the related resource each row
// carries, by name under its field-name tag; empty is every field.
func (req *ListRequest) ExpandFields(relation string) []string {
	expandFields := (*engine.ListRequest)(req).ExpandFields(relation)
	return expandFields
}

// Fields is the response field mask: the fields each item returns, by name
// under the field-name tag; empty is every field. Each is a field a
// response carries, one whose column the resource reads or one with no
// column, which the service fills. ListPartial reads only the columns the
// mask and the page need, and its items carry the masked fields alone;
// List reads every column whatever the mask names, and a service that
// answers a List page applies the mask to the items it writes
// (FieldMembers).
func (req *ListRequest) Fields() []string {
	fields := (*engine.ListRequest)(req).Fields()
	return fields
}

// FieldMembers is the field mask as the JSON members its fields encode as,
// the names a JSON response narrows each item to. They
// are the Fields when the field-name tag is json. Under another tag each is
// the name encoding/json gives the same struct field, and a field it writes
// no member for has none, so a mask can name fields and have no members.
func (req *ListRequest) FieldMembers() []string {
	fieldMembers := (*engine.ListRequest)(req).FieldMembers()
	return fieldMembers
}

// EveryField reports whether the request asks for every field of the
// response by name: a mask of filter.EveryField, "*", alone. The request reads
// and answers as one without a mask, so Fields is empty. A server that leaves
// out of its answers the fields a caller may not read refuses this request
// instead when it would leave one out, so the client that sends it can rely
// on every member being there.
func (req *ListRequest) EveryField() bool {
	every := (*engine.ListRequest)(req).EveryField()
	return every
}

// ListInput is a list request in transport-neutral form: the parameters
// ParseList reads from a query string, already typed and split.
// ParseListInput validates it as ParseList validates a query, with the same
// limits and error codes, so an RPC or message handler serves the same lists
// as an HTTP endpoint. ParseServerList validates one the server built for
// itself, whose filter its own code may make as large as it needs.
type ListInput struct {
	// Filter is a filter document in the JSON grammar; empty filters nothing.
	// Filter, FilterMap, ParsedFilter and FieldFilters are ANDed.
	Filter string
	// FilterMap is a filter document as a map, read as ParseFilterMap reads
	// one: {"status": "active", "id": {"$in": ids}}, ids a slice of any type
	// the field takes. An empty map filters nothing.
	FilterMap map[string]any
	// ParsedFilter is a filter this resource parsed (ParseFilter,
	// ListRequest.Filter); one of another resource is ErrForeign. It was held
	// to the limits of the call that parsed it, and is held to no others here.
	ParsedFilter *filter.ParsedFilter
	// FieldFilters are flat filters: a filterable field's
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
	// NoRows asks for no rows, only the facets and the total, and needs one
	// of them (page_size=0 in a query or a body). A page size, cursor,
	// sort, include, field mask or expansion shapes rows, so each is E2067
	// beside it, as is NoRows without facets or a total.
	NoRows bool
	// IncludeTotal asks for the matched population's size, counted
	// (filter.TotalExact) or estimated (filter.TotalEstimated); the zero
	// value asks for none, and another value is E2067, as is TotalExact
	// on a resource that answers estimated totals alone
	// (EstimatedTotalsOnly). A count reads at most the resource's
	// TotalsUpTo rows, DefaultTotalsUpTo by default.
	IncludeTotal   filter.Total
	IncludeDeleted bool
	Search         string
	// Facets, Include, Fields and Expand are field names. Each name is
	// trimmed, and empty and repeated names are dropped. Fields may be
	// filter.EveryField alone (ListRequest.EveryField); a name beside it is
	// E2067.
	Facets  []string
	Include []string
	Fields  []string
	Expand  []string
	// GroupBy, Aggregate, GroupSort and GroupLimit group the matched rows
	// and aggregate each group's (group_by, aggregate, group_sort,
	// group_limit), over fields the resource declares groupable or
	// aggregatable; the page answers them as its Groups. A GroupBy term is
	// a field's name, "created_at:day" for a calendar bucket or
	// "price:100" for a numeric one; an Aggregate is "field:function", of
	// count, sum, avg, min and max; GroupSort names count, a term or an
	// aggregate, '-' for descending. GroupLimit 0, or one above the
	// resource's bound, is the bound (MaxGroups).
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

// ListParseOption configures how one client's list request is read:
// ParseList, ParseListInput, ParseListBody, ParseListRequest and
// ParseListPost take them.
type ListParseOption = engine.ListParseOption

// PageBounds gives the request being read a page of def rows when it names
// no size, and one of at most max when it does, a larger size being clamped
// as it is to the resource's own maximum. def replaces the resource's default
// (PageSize), smaller or larger: a client may ask for any page up to the
// maximum anyway. max only lowers the resource's maximum, and def is held to
// the lower of the two. Of several PageBounds the least def and the least max
// hold, whatever their order. The bound is the endpoint's, not the resource's:
// a list the server reads for itself (Query, GetMany, a parse without
// PageBounds) keeps the resource's sizes, and the schema document states
// them. A def that is not positive or is above max is the server's mistake,
// a plain error of the parse.
func PageBounds(def, max int) ListParseOption {
	option := engine.PageBounds(def, max)
	return option
}

// ParseListInput validates a list request against its resource: the JSON and
// flat filters, bounded as one expression, sort, cursor, page size, the total,
// deleted rows, search, facets, includes, the field mask and the expansions
// with their field masks. A negative page size, a total neither exact nor
// estimated, an exact total of a resource that answers estimated totals
// alone (EstimatedTotalsOnly), deleted rows of a resource without them, or
// search on a resource without search fields is E2067; a
// field filter, facet, include, expansion or field mask name that names no
// field it can serve is E2071 (an include or expansion that is no such
// relation, E2083). The page's rows share MaxExpandRows evenly among its
// expansions, and each owner carries at most its share over the page size,
// at most the relation's ExpandLimit; a page too large to carry one row
// per owner is E2067.
func (t *Table) ParseListInput(in ListInput, opts ...ListParseOption) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseListInput(engine.ListInput(in), opts...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseServerList validates a list the server built for itself: as
// ParseListInput does, but for the limits that hold a client's request to a
// size (WithMaxArraySize, WithMaxConditions, WithMaxInputSize and
// WithMaxCost). Its filter may name any number of values in a set and any
// number of conditions, and be of any size and cost, as a policy's may.
// Everything else holds: a field, operator, value or sort the schema
// does not take is refused with the code a request's is, the filter's depth
// and its patterns' length are the resource's (WithMaxDepth,
// WithMaxPatternLength), a PageSize above the resource's maximum is clamped,
// and the page's includes, expansions and groups keep their caps.
//
// Every filter in the input is the server's: it states the values it holds,
// and never passes on a filter a client sent. A handler that reads a client's
// request into a ListInput calls ParseListInput, and no query, body or
// member of one reaches this form through ParseList, ParseListBody,
// ParseListRequest or ParseListPost.
//
// The request reads a page. Rows named by their keys are read whole, however
// many, by Resource.GetMany; a list longer than its page is walked by
// Query.All, which is held to the same limits as this.
func (t *Table) ParseServerList(in ListInput) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseListInput(engine.ListInput(in), engine.ServerLimits())
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseList reads a list request's query parameters (filter.Param*) into a
// ListInput and validates it with ParseListInput. A list parameter given
// more than once, a page size that is not a positive integer, or a flag that
// is not a boolean, is E2067: facets, include, fields, expand and each
// expanded relation's fields[relation] are one comma-separated value, as
// the body form takes one member each. The search
// is read from filter.ParamSearch or from the parameter the search schema
// advertises (core.WithSearchParam), and a request naming both is E2067.
// Every other parameter that AcceptParams does not name is a field filter,
// so a misspelt filter is E2071 and cannot widen a list.
func (t *Table) ParseList(q url.Values, opts ...ListParseOption) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseList(q, opts...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseFacets reads a facets request's query parameters: facets, the JSON
// filter and the flat field filters, search and include_deleted, read and
// refused as ParseList reads and refuses them. A list parameter that shapes
// a page (cursor, sort, page_size, include_total, include, expand, fields,
// fields[relation]) is E2067, never accepted and ignored. quarryplan.Facets
// compiles the request.
func (t *Table) ParseFacets(q url.Values) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseFacets(q)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseFilter parses a filter query string.
func (t *Table) ParseFilter(query string) (*filter.ParsedFilter, error) {
	parsedFilter, err := engine.Of(t).ParseFilter(query)
	return parsedFilter, err
}

// ParseRequestFilter parses a list request's filter: the JSON filter
// parameter (filter.ParamFilter) and the flat field parameters
// (status=active&price_gte=10, see filter.QueryParamParser), ANDed and bounded
// by the parser's limits as one filter. A parameter that is neither a list
// parameter (filter.Param*), a name filter.QueryParamAccept lists, nor a
// filterable field is E2071. An accepted name the parser reads itself, a
// list parameter or a flat filter on a field, is refused with a plain
// error (filter.CheckAcceptedParam). A list parameter given more than once
// is E2067, as in ParseList. The search parameter the search schema
// advertises (core.WithSearchParam) is a list parameter too. The parser's
// own configuration bounds the flat parameters, whatever opts say.
func (t *Table) ParseRequestFilter(q url.Values, opts ...filter.QueryParamOption) (*filter.ParsedFilter, error) {
	parsedFilter, err := engine.Of(t).ParseRequestFilter(q, opts...)
	return parsedFilter, err
}

// ParseFilterMap parses a pre-decoded filter map into a ParsedFilter, skipping
// the JSON marshal/unmarshal roundtrip used by ParseFilter. Prefer this in
// adapter and service code that constructs filters from typed values:
//
//	parsed, err := sessions.Table().ParseFilterMap(map[string]any{"user_id": userID})
//
// instead of
//
//	body, _ := json.Marshal(map[string]any{"user_id": userID})
//	parsed, err := sessions.Table().ParseFilter(string(body))
func (t *Table) ParseFilterMap(m map[string]any) (*filter.ParsedFilter, error) {
	parsedFilter, err := engine.Of(t).ParseFilterMap(m)
	return parsedFilter, err
}

// ParseSort parses a sort parameter string.
func (t *Table) ParseSort(sortParam string) (*filter.SortResult, error) {
	sortResult, err := engine.Of(t).ParseSort(sortParam)
	return sortResult, err
}

// ParseFilterWithCost applies a caller-selected cost budget for this call while
// preserving the resource's schema, codec, clock and other parser limits. The
// positive budget comes from server policy; request parsing uses ParseFilter.
func (t *Table) ParseFilterWithCost(query string, maxCost int) (*filter.ParsedFilter, error) {
	parsedFilter, err := engine.Of(t).ParseFilterWithCost(query, maxCost)
	return parsedFilter, err
}

// ParseListBody validates a list request sent as one JSON document by QUERY
// or POST. Its members are the list
// parameters (filter.Param*): filter is the filter document itself, an
// object; sort, cursor and search are strings in their grammars; page_size
// is a positive integer; include_total is "exact" or "estimated";
// include_deleted is a boolean;
// facets, include, fields, expand and each expanded relation's
// fields[relation] are arrays of names. It is validated as
// ParseListInput validates, with the same limits and error codes. The
// search is the member search whatever query parameter the search schema
// advertises (core.WithSearchParam); the schema document states both.
//
// The filter member is bounded by MaxInputSize, as the filter parameter is.
// The whole body is bounded by the parser's list body limit
// (core.WithMaxListBodySize; by default MaxInputSize plus room for the
// other members), and a body over it is E2136, read no further. A body that
// is not JSON, one that names a member twice included, is E2137, and one
// that is JSON but no object E2086. An unknown member, or a member of the
// wrong JSON type, is E2067, so a misspelt member cannot widen a list. Flat field filters do not apply: a body has filter.
// A read that fails is a *quarryerr.BodyReadError, not a request error.
func (t *Table) ParseListBody(body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseListBody(body, opts...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseListPost validates the POST /query compatibility transport.
func (t *Table) ParseListPost(query url.Values, contentType string, body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseListPost(query, contentType, body, opts...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// ParseListRequest validates a QUERY or POST list with ParseListBody.
// Only AcceptParams may accompany the JSON document in the query string.
func (t *Table) ParseListRequest(query url.Values, contentType string, body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	listRequest, err := engine.Of(t).ParseListRequest(query, contentType, body, opts...)
	converted := (*ListRequest)(listRequest)
	return converted, err
}

// Accepts reports whether the endpoint reads query parameter name itself
// (AcceptParams), so ParseList leaves it alone.
func (t *Table) Accepts(name string) bool {
	accepts := engine.Of(t).Accepts(name)
	return accepts
}

// CreateRequest is one row a create writes, validated against its
// resource: the members its body names, each written whole and held to what
// a replace of its field takes (type, enum, bounds, document schema, patch
// policy). Only a resource's parsers make one (ParseCreate, ParseCreateBatch,
// ParseCreateRequest, ServerCreate, ServerCreateMap), and only that
// resource's creates write it (ErrForeign).
type CreateRequest engine.CreateRequest

// Members is the members the create writes, by their JSON names, as one
// JSON object, each as the row's JSON holds it: a typed document decoded
// into its Go type, its members' create defaults filled, and encoded
// again; any other column's value as the create stores it, normalized
// from whatever spelling ParseCreate reads, a quoted number (json:",string")
// a JSON string; and a relation's keys as given. A member the request
// leaves out is left out here too, and takes its default at the create.
//
// A server that decodes a create body into a type of its own, to validate
// it and run its hooks before ServerCreateMap, decodes Members of
// ParseCreate's request instead of the body: ParseCreate has refused what
// the create refuses, a member required on create included, and the
// members the type then holds write the row ParseCreate's request writes.
// Decoding the body itself leaves a document member the client left out at
// its zero value, which a type without omitempty or omitzero writes, so no
// default fills it and no required member is refused.
func (req *CreateRequest) Members() (json.RawMessage, error) {
	members, err := (*engine.CreateRequest)(req).Members()
	return members, err
}

// createRequests converts reqs element by element: a slice of one pointer
// type does not convert to a slice of another.
func createRequests(reqs []*engine.CreateRequest) []*CreateRequest {
	if reqs == nil {
		return nil
	}
	converted := make([]*CreateRequest, len(reqs))
	for i, req := range reqs {
		converted[i] = (*CreateRequest)(req)
	}
	return converted
}

// ParseCreate validates body, one JSON object, as a create of one row: its
// members by their JSON names, each written whole and held to what a
// replace of its field takes, the memberships of Writable relations
// included. A typed document is stored as its type writes it: decoded into
// its Go type and encoded again, a member it leaves out at its zero value,
// and a null where its type holds none is E2077, as in a replace. A member
// the client does not write on a create is E2091 naming it; a member no
// field has is E2076, as in a patch; a required member, or a key column
// under ClientKeys, that the body leaves out is E2090. Under
// ClientOrGeneratedKeys the body names every key
// column but the tenant's, or none and takes the KeyGenerator's key, and
// one naming part of the key is E2090. A key value whose text (KeyTexts)
// is "", "." or ".." is E2077 naming its member: URL parsing drops such a
// segment from a path, so no item route would reach the row, and
// client.ItemPath refuses the value alike. A `null` member clears a
// nullable field. A member left out takes its default at the create
// (Default, GeneratedDefault), or NULL.
func (t *Table) ParseCreate(body []byte, opts ...PatchOption) (*CreateRequest, error) {
	createRequest, err := engine.Of(t).ParseCreate(body, opts...)
	converted := (*CreateRequest)(createRequest)
	return converted, err
}

// ParseCreateBatch validates body, a JSON array of objects, as a create of
// a row an element, each validated as ParseCreate validates one, an
// element's error carrying its index. An array of more elements than the
// resource's MaxRows (WriteLimits) is E2096, refused as the element past
// the bound is read.
func (t *Table) ParseCreateBatch(body []byte, opts ...PatchOption) ([]*CreateRequest, error) {
	createBatch, err := engine.Of(t).ParseCreateBatch(body, opts...)
	converted := createRequests(createBatch)
	return converted, err
}

// ParseCreateRequest reads a create from an HTTP request body of
// contentType, application/json: one JSON object is a create of one row
// (ParseCreate), and a JSON array a batch (ParseCreateBatch). The body is
// read no further than its limit (core.ParserConfig's PatchBodyLimit), and
// a longer one is E2136; another media type is E2123. A read that fails is
// a *quarryerr.BodyReadError.
func (t *Table) ParseCreateRequest(contentType string, body io.Reader, opts ...PatchOption) ([]*CreateRequest, error) {
	createRequest, err := engine.Of(t).ParseCreateRequest(contentType, body, opts...)
	converted := createRequests(createRequest)
	return converted, err
}

// ServerCreateMap is a create the server makes of values, a body's members
// by their JSON names: those a create body takes, and those only the server
// writes (`quarry:"server"`), each written whole as ParseCreate writes it.
// A member left out takes its default at the create, or NULL; a
// required member or a key column under ClientKeys left out is E2090, as
// is part of the key under ClientOrGeneratedKeys, where values naming none
// of the key take the KeyGenerator's, and a member no write sets E2091.
func (t *Table) ServerCreateMap(values map[string]any) (*CreateRequest, error) {
	createRequest, err := engine.Of(t).ServerCreateMap(values)
	converted := (*CreateRequest)(createRequest)
	return converted, err
}

// ServerCreateStruct is ServerCreateMap of the members a struct of the
// caller's own encodes as JSON, each by its JSON name, so a create may leave
// members out without naming them by string: a member its omitzero or
// omitempty option leaves out is absent and takes its default, and a null is
// stored as a create body's is. The Go client's create structs are of this shape, their optional
// members a client.Nullable tagged omitzero. members is a struct or a pointer
// to one, and each value is spelled as a create body spells it. What
// ServerCreateMap refuses it refuses, with the same code and path; a member
// that does not encode, one of text that is not UTF-8 included, is an error.
func (t *Table) ServerCreateStruct(members any) (*CreateRequest, error) {
	createRequest, err := engine.Of(t).ServerCreateStruct(members)
	converted := (*CreateRequest)(createRequest)
	return converted, err
}

// GetInput is a get request in transport-neutral form: the parameters
// ParseGet reads from a query string, already split. ParseGetInput
// validates it as ParseGet validates a query, with the same limits and
// error codes, so an RPC or message handler serves the same gets as an
// HTTP endpoint.
type GetInput struct {
	// Include, Fields and Expand are field names, as ListInput's are: each
	// trimmed, and empty and repeated names dropped.
	Include []string
	Fields  []string
	Expand  []string
	// ExpandFields is the field mask of each expanded relation's rows, by
	// relation, as ListInput's is.
	ExpandFields map[string][]string
}

// GetRequest is a get request validated against its resource: the field
// mask, includes and expansions a list request reads, and nothing that
// shapes a page. Only a resource's parsers make one (ParseGet,
// ParseGetInput), and only that resource's gets read it (ErrForeign).
type GetRequest engine.GetRequest

// Include names the relation fields whose related keys the row carries.
func (req *GetRequest) Include() []string {
	include := (*engine.GetRequest)(req).Include()
	return include
}

// Expand names the Expandable relations whose related rows the row
// carries beside their keys.
func (req *GetRequest) Expand() []string {
	expand := (*engine.GetRequest)(req).Expand()
	return expand
}

// ExpandFields is the field mask of an expanded relation's rows, as
// ListRequest.ExpandFields is.
func (req *GetRequest) ExpandFields(relation string) []string {
	expandFields := (*engine.GetRequest)(req).ExpandFields(relation)
	return expandFields
}

// Fields is the response field mask, as ListRequest.Fields is; empty is
// every field.
func (req *GetRequest) Fields() []string {
	fields := (*engine.GetRequest)(req).Fields()
	return fields
}

// FieldMembers is the field mask as the JSON members its fields encode as,
// as ListRequest.FieldMembers is.
func (req *GetRequest) FieldMembers() []string {
	fieldMembers := (*engine.GetRequest)(req).FieldMembers()
	return fieldMembers
}

// EveryField reports whether the request asks for every field of the
// response by name, as ListRequest.EveryField does.
func (req *GetRequest) EveryField() bool {
	every := (*engine.GetRequest)(req).EveryField()
	return every
}

// ParseGetInput validates a get request against its resource as
// ParseListInput validates a list's: the includes, the field mask and the
// expansions with their field masks, for a page of one row.
func (t *Table) ParseGetInput(in GetInput) (*GetRequest, error) {
	getRequest, err := engine.Of(t).ParseGetInput(engine.GetInput(in))
	converted := (*GetRequest)(getRequest)
	return converted, err
}

// ParseGet reads a get request's query parameters into a GetInput and
// validates it with ParseGetInput: include, fields, expand and each
// expanded relation's fields[relation], each one comma-separated value
// given once, as ParseList reads them. A get reads one row by its key, so
// any other parameter, a list's (filter, sort, cursor, page_size…) or a
// field filter, is E2067 naming it, as is one given twice. The parameters
// AcceptParams names are the server's own, and read by it.
func (t *Table) ParseGet(q url.Values) (*GetRequest, error) {
	getRequest, err := engine.Of(t).ParseGet(q)
	converted := (*GetRequest)(getRequest)
	return converted, err
}

// ReplaceRequest is a row's replacement, validated against its resource:
// the members a replace writes, each held to what a patch of its field
// takes, the members it resets, and the members the body names that a
// replace does not write, which must hold the stored values. Only a
// resource's parsers make one (ParseReplace, ParseReplaceRequest,
// ServerReplace, ServerReplaceMap), and only that resource's replaces
// write it (ErrForeign).
type ReplaceRequest engine.ReplaceRequest

// Members is the members the request names, by their JSON names, as one
// JSON object: each member the replace writes as the row's JSON holds it,
// as CreateRequest.Members gives a create's, a typed document with its
// members' replace defaults filled and a relation's null as no keys; and
// each member the replace holds to the stored row as the body gave it. A
// member the body leaves out is left out here too, and the replace resets
// it, or keeps it where the parse's policy forbids it.
//
// A server that decodes a replace body into a type of its own, to
// validate it and run its hooks, decodes Members of ParseReplace's request
// instead of the body, then replaces with ServerReplaceMap of the members
// Members names, as the type holds them: ParseReplace has refused what the
// replace refuses, a member required on replace included, and
// ServerReplaceMap, given the options ParseReplace was, resets each member
// the body left out as ParseReplace's request resets it, so the row written
// is the one ParseReplace's request writes. ServerReplace would write a
// member the body left out at its zero value.
func (req *ReplaceRequest) Members() (json.RawMessage, error) {
	members, err := (*engine.ReplaceRequest)(req).Members()
	return members, err
}

// ParseReplace validates body, one JSON object, as the replacement of one row:
// what a get answers for it, every member by its JSON name.
//
// # Members the replace writes
//
// Each member a patch may replace (`quarry:"patch"` and the memberships of
// Writable relations, unless their operations allow no replace) is held to what
// a patch of its field takes, as a replace operation of the whole member: a
// document is replaced, not merged, and a relation's memberships become exactly
// the keys given, none for null, which a get answers for a relation field it
// does not fill.
//
// A null for a nullable field whose operations allow no remove
// (patch.PathSchema.RefusesClear) would clear what no patch may clear, so
// Replace holds it to the stored row as well: it passes where the stored value
// is NULL, so what a get answers goes back whole, and is E2064 where one is
// stored.
//
// # Members the replace does not write
//
//   - A member a response carries that the replace does not write may be left out
//     or carry the stored value, which Replace compares under the row's lock
//     (E2092 otherwise): the key, the tenant, a lifecycle column, a
//     `quarry:"create"`, `"server"`, computed or read-only field, a patch field
//     whose operations allow no replace (an append-only array's).
//   - A member the resource stores no column of (a field the service fills) is
//     E2091, as in a create: there is no stored value to hold it to. So is a
//     member no response carries whose operations allow no replace.
//   - A member no field has is E2076, as in a patch.
//
// # Members the body leaves out
//
//   - A writable member a response carries is reset at the replace: to its
//     default (Default, GeneratedDefault), or NULL, and a relation's
//     memberships emptied.
//   - One that is required, or that declares no default and whose field holds no
//     NULL or allows no remove, is E2090.
//   - A writable member no response carries is kept as stored, since it is not
//     part of what the client read: a Writable relation T has no field of, a
//     patch column the resource does not read (ReadColumns).
//
// # Under a policy or a validator
//
// opts hold the replace as they hold a patch, the members it resets included:
//
//   - One the body leaves out that the policy forbids
//     (patch.PatchPolicyConstraints.Forbids) keeps its stored value, a required
//     one too.
//   - Each other is judged as a replace operation of the value it is reset to
//     when the replace is composed, before any statement: one a value constraint
//     refuses is E2085, and one a validator refuses E2077.
func (t *Table) ParseReplace(body []byte, opts ...PatchOption) (*ReplaceRequest, error) {
	replaceRequest, err := engine.Of(t).ParseReplace(body, opts...)
	converted := (*ReplaceRequest)(replaceRequest)
	return converted, err
}

// ParseReplaceRequest validates a replace body by its media type: JSON, as
// ParseReplace validates it, read no further than its limit
// (core.ParserConfig's PatchBodyLimit), a longer one E2136; another media
// type is E2123. A read that fails is a *quarryerr.BodyReadError.
func (t *Table) ParseReplaceRequest(contentType string, body io.Reader, opts ...PatchOption) (*ReplaceRequest, error) {
	replaceRequest, err := engine.Of(t).ParseReplaceRequest(contentType, body, opts...)
	converted := (*ReplaceRequest)(replaceRequest)
	return converted, err
}

// ServerReplaceMap is a replace the server makes of values, a replace
// body's members by their JSON names: those a replace body writes, and
// those only the server writes (`quarry:"create"`, `"server"`), each
// written whole as ParseReplace writes it. Of the members a replace body
// writes, it resets, holds and refuses what ParseReplace does: one values
// leave out takes its default on replace, or NULL, and a relation's
// memberships are emptied; one required on replace left out, or one the
// replace could not reset, is E2090. A member values name that the
// replace does not write, the key, the tenant or a lifecycle column, is
// held to the stored row (E2092 at Replace); one the resource stores no
// column of, or whose operations allow no replace, is E2091; one no field
// has is E2076. A member only the server writes that values leave out
// keeps its stored value, as a client's replace keeps it.
//
// opts hold the members values leave out, as ParseReplace's hold them: give
// it the options the client's body was parsed with. The members values name
// are the server's own writes, held to no policy.
func (t *Table) ServerReplaceMap(values map[string]any, opts ...PatchOption) (*ReplaceRequest, error) {
	replaceRequest, err := engine.Of(t).ServerReplaceMap(values, opts...)
	converted := (*ReplaceRequest)(replaceRequest)
	return converted, err
}

// KeyTexts are key's column texts, one per key column in key order: each
// value's canonical text (corevalue.CanonicalText) once key is normalized as
// ByKey's is, the text ParseKey reads back as the same key. An item URL
// carries them, a path segment each. A key its columns cannot hold is
// ErrKeyInvalid.
func (t *Table) KeyTexts(key Key) ([]string, error) {
	keyTexts, err := engine.Of(t).KeyTexts(key)
	return keyTexts, err
}
