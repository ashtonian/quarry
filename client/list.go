package client

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// The server's list parameters (quarry/filter's Param constants), held equal
// to the names quarry records in its testdata/sdk_wire.json by this module's
// tests.
const (
	paramFilter         = "filter"
	paramSort           = "sort"
	paramCursor         = "cursor"
	paramOffset         = "offset"
	paramPageSize       = "page_size"
	paramIncludeTotal   = "include_total"
	paramIncludeDeleted = "include_deleted"
	paramSearch         = "search"
	paramFacets         = "facets"
	paramFields         = "fields"
	paramInclude        = "include"
	paramExpand         = "expand"
	paramGroupBy        = "group_by"
	paramAggregate      = "aggregate"
	paramGroupSort      = "group_sort"
	paramGroupLimit     = "group_limit"
)

// Total is how a list asks for the number of rows it matches
// (ListParams.IncludeTotal), the include_total parameter's value.
type Total string

// The totals a list asks for.
const (
	// TotalExact counts every matching row, at most the resource's
	// ListSchema.TotalsUpTo; a resource whose ListSchema.Totals leaves it
	// out refuses it (E2067).
	TotalExact Total = "exact"
	// TotalEstimated answers the database planner's estimate where the
	// server estimates (PostgreSQL) and the estimate is at or above the
	// resource's threshold, flagged PageInfo.TotalCountEstimated, and the
	// count otherwise.
	TotalEstimated Total = "estimated"
)

// expandFieldsParam is the parameter naming the field mask of an expanded
// relation's rows (quarry/filter's ExpandFieldsParam).
func expandFieldsParam(relation string) string {
	fieldsParam := paramFields + "[" + relation + "]"
	return fieldsParam
}

// ListParams is one list request of T's rows: what quarry's
// Table.ParseList reads from a query string. Zero members are left out,
// so the server applies its defaults. Untyped is the request either
// transport sends (ListQuery.Values, ListQuery.Body).
type ListParams[T any] struct {
	Filter Cond[T]
	Sort   Sort[T]
	// Cursor is a cursor from an earlier page's page_info: its end_cursor
	// fetches the page after it, its start_cursor the page before it.
	// Empty fetches the first page.
	Cursor string
	// Offset skips that many rows, on a resource that offers offset paging,
	// up to its ListSchema.MaxOffset; 0 skips none. It excludes Cursor: a
	// walk goes on by the page's end_cursor alone.
	Offset int
	// PageSize is the number of rows per page; 0 is the server's default.
	PageSize int
	// NoRows asks for no rows, only the facets, the groups and the total
	// (page_size=0), so the server reads no page. It needs Facets, GroupBy,
	// Aggregate or IncludeTotal, and a PageSize, Cursor, Sort, Include, Fields, Expand or
	// ExpandFields beside it shapes rows: ListQuery's Values and Body refuse
	// each as the server does, with E2067 naming the parameter.
	NoRows bool
	// IncludeTotal asks for the number of matching rows, counted
	// (TotalExact) or, on a large population, the database's estimate
	// (TotalEstimated); the zero value asks for none.
	IncludeTotal Total
	// IncludeDeleted lists soft-deleted rows too.
	IncludeDeleted bool
	// Search is free text matched against the resource's search fields.
	Search string
	// Facets names the fields to count values of.
	Facets []string
	// Include names the relations to return with each row.
	Include []string
	// Fields names the members each row returns, the response field mask. A
	// name that is no field of the response is E2071; the schema document
	// lists the names it takes (Schema.Mask). "*" alone asks for every
	// member: a server that withholds fields from some callers refuses it
	// where it would leave one out. A server that lists with
	// quarry's ListPartial selects only the columns the mask and the page
	// need; one that lists with List reads every column and narrows the
	// rows it writes.
	Fields []string
	// Expand names the relations whose rows the page returns beside its
	// items (Page.Expanded), each declared expandable (the schema field's
	// Expandable), and the paths of relations where the resource offers
	// them (ListSchema.ExpandPaths), as "commands.receipts". A path's rows,
	// keys and truncated owners are under its name. Together with Include,
	// at most three relations and paths. The server caps the rows per item
	// and per page: an item whose rows were cut is in Page.Truncated, and a
	// page too large to carry one row per item is E2067 on page_size.
	Expand []string
	// ExpandFields is the field mask of each expanded relation's rows, by
	// relation: the members each of its rows returns, names of the target
	// resource's mask (Schema.Mask). A relation it does not name returns
	// every member; one the request does not expand is E2067.
	ExpandFields map[string][]string
	// GroupBy groups the matched rows by up to three terms, each a
	// groupable field's name (FilterFieldSchema.Groupable), or with a
	// bucket: "created_at:day" (hour, day, week, month, quarter or year, in
	// UTC; a date takes no hour) or "price:100", a number's width. The page
	// answers them as Page.Groups.
	GroupBy []string
	// Aggregate computes "field:function" over each group, of a field's
	// FilterFieldSchema.Aggregates, at most ListSchema.MaxAggregates;
	// without GroupBy, over every matched row as one group.
	Aggregate []string
	// GroupSort orders the groups by "count", a GroupBy term or an
	// Aggregate, '-' for descending, then by the terms, NULL last.
	GroupSort []string
	// GroupLimit is the most groups answered; 0, or more than
	// ListSchema.MaxGroups, is that many. Groups.Truncated reports more.
	GroupLimit int
}

// Untyped is p without its row type: its filter and sort as the Filter and
// Orderings they are, every other member as it is. It is ListParams' one
// method, so that a row type costs a program one: Go compiles every method
// of a generic type again for each row type, and everything a list request
// does but name its row type is ListQuery's.
func (p ListParams[T]) Untyped() ListQuery {
	orderings := make([]Ordering, len(p.Sort))
	for i, order := range p.Sort {
		orderings[i] = Ordering(order)
	}
	q := ListQuery{
		Filter: Filter(p.Filter), Sort: orderings, Cursor: p.Cursor, Offset: p.Offset, PageSize: p.PageSize, NoRows: p.NoRows,
		IncludeTotal: p.IncludeTotal, IncludeDeleted: p.IncludeDeleted, Search: p.Search,
		Facets: p.Facets, Include: p.Include, Fields: p.Fields, Expand: p.Expand, ExpandFields: p.ExpandFields,
		GroupBy: p.GroupBy, Aggregate: p.Aggregate, GroupSort: p.GroupSort, GroupLimit: p.GroupLimit,
	}
	return q
}

// ListQuery is one list request of no row type: ListParams apart from T,
// each member as ListParams documents it, the filter a Filter and the sort
// its Orderings. It is the request a field named at run time builds, and
// what either transport sends: Values is its query string and Body its
// document.
type ListQuery struct {
	Filter         Filter
	Sort           []Ordering
	Cursor         string
	Offset         int
	PageSize       int
	NoRows         bool
	IncludeTotal   Total
	IncludeDeleted bool
	Search         string
	Facets         []string
	Include        []string
	Fields         []string
	Expand         []string
	ExpandFields   map[string][]string
	GroupBy        []string
	Aggregate      []string
	GroupSort      []string
	GroupLimit     int
}

// checkNoRows refuses a list for no rows (NoRows) as quarry's list
// parsing does: beside a parameter that shapes rows, naming the first in
// the server's order, or asking for no facets, groups or total. A name
// list names something when either transport sends it (wireNames).
func (q ListQuery) checkNoRows() error {
	if !q.NoRows {
		return nil
	}
	shaping := []struct {
		name  string
		named bool
	}{
		{paramPageSize, q.PageSize != 0},
		{paramCursor, q.Cursor != ""},
		{paramOffset, q.Offset != 0},
		{paramSort, sortParam(q.Sort) != ""},
		{paramInclude, wireNames(q.Include) != nil},
		{paramFields, wireNames(q.Fields) != nil},
		{paramExpand, wireNames(q.Expand) != nil || len(expandMasks(q.ExpandFields)) > 0},
	}
	for _, param := range shaping {
		if param.named {
			refused := noRowsError(param.name, fmt.Sprintf("page_size=0 asks for no rows, and %s shapes rows", param.name))
			return refused
		}
	}
	facets := wireNames(q.Facets)
	if facets == nil && !q.grouped() && q.IncludeTotal == "" {
		refused := noRowsError(paramPageSize, "page_size=0 asks for no rows, and needs facets, groups or include_total to answer anything")
		return refused
	}
	return nil
}

// grouped reports that q names any part of a grouping.
func (q ListQuery) grouped() bool {
	named := wireNames(q.GroupBy) != nil || wireNames(q.Aggregate) != nil || wireNames(q.GroupSort) != nil
	grouped := named || q.GroupLimit != 0
	return grouped
}

// noRowsError is the server's refusal of a list for no rows, naming
// param, as it answers it.
func noRowsError(param, message string) *Error {
	refused := &Error{Code: CodeInvalidListParam, Message: message, Details: map[string]any{"parameter": param}}
	return refused
}

// filterDocument is the filter's JSON, nil for none.
func (q ListQuery) filterDocument() ([]byte, error) {
	if q.Filter.IsZero() {
		return nil, nil
	}
	doc, err := q.Filter.MarshalJSON()
	if err != nil {
		err = fmt.Errorf("client: encode filter: %w", err)
		return nil, err
	}
	return doc, nil
}

// Values encodes q as query parameters. It fails with the filter's error
// (Filter.Err), and with the *Error the server answers a list for no rows
// it refuses (NoRows).
func (q ListQuery) Values() (url.Values, error) {
	err := q.checkNoRows()
	if err != nil {
		return nil, err
	}
	doc, err := q.filterDocument()
	if err != nil {
		return nil, err
	}
	values := url.Values{}
	if doc != nil {
		values.Set(paramFilter, string(doc))
	}
	setNonEmpty(values, paramSort, sortParam(q.Sort))
	setNonEmpty(values, paramCursor, q.Cursor)
	if q.Offset != 0 {
		values.Set(paramOffset, strconv.Itoa(q.Offset))
	}
	if q.PageSize != 0 {
		values.Set(paramPageSize, strconv.Itoa(q.PageSize))
	}
	if q.NoRows {
		values.Set(paramPageSize, "0")
	}
	setNonEmpty(values, paramIncludeTotal, string(q.IncludeTotal))
	if q.IncludeDeleted {
		values.Set(paramIncludeDeleted, "true")
	}
	setNonEmpty(values, paramSearch, q.Search)
	setNonEmpty(values, paramFacets, strings.Join(q.Facets, ","))
	setNonEmpty(values, paramGroupBy, strings.Join(q.GroupBy, ","))
	setNonEmpty(values, paramAggregate, strings.Join(q.Aggregate, ","))
	setNonEmpty(values, paramGroupSort, strings.Join(q.GroupSort, ","))
	if q.GroupLimit != 0 {
		values.Set(paramGroupLimit, strconv.Itoa(q.GroupLimit))
	}
	rows := GetParams{Include: q.Include, Fields: q.Fields, Expand: q.Expand, ExpandFields: q.ExpandFields}
	rows.setOn(values)
	return values, nil
}

// Body encodes q as a list body: the JSON document a server reads from a
// POST (quarry's Table.ParseListBody), for a request too large for a URL.
// Its members are the query parameters Values sets, with the filter as a
// document and the name lists as arrays of the names the query lists
// (wireNames), each of ExpandFields under its parameter's name
// (fields[relation]); zero members are left out, and NoRows is page_size
// 0. It fails as Values does.
func (q ListQuery) Body() ([]byte, error) {
	err := q.checkNoRows()
	if err != nil {
		return nil, err
	}
	filterDoc, err := q.filterDocument()
	if err != nil {
		return nil, err
	}
	var b struct {
		Filter         json.RawMessage `json:"filter,omitempty"`
		Sort           string          `json:"sort,omitempty"`
		Cursor         string          `json:"cursor,omitempty"`
		Offset         int             `json:"offset,omitempty"`
		PageSize       *int            `json:"page_size,omitempty"`
		IncludeTotal   Total           `json:"include_total,omitempty"`
		IncludeDeleted bool            `json:"include_deleted,omitempty"`
		Search         string          `json:"search,omitempty"`
		Facets         []string        `json:"facets,omitempty"`
		Include        []string        `json:"include,omitempty"`
		Fields         []string        `json:"fields,omitempty"`
		Expand         []string        `json:"expand,omitempty"`
		GroupBy        []string        `json:"group_by,omitempty"`
		Aggregate      []string        `json:"aggregate,omitempty"`
		GroupSort      []string        `json:"group_sort,omitempty"`
		GroupLimit     int             `json:"group_limit,omitempty"`
	}
	b.Filter = filterDoc
	b.Sort, b.Cursor, b.Offset = sortParam(q.Sort), q.Cursor, q.Offset
	if q.PageSize != 0 || q.NoRows {
		size := q.PageSize
		b.PageSize = &size
	}
	b.IncludeTotal, b.IncludeDeleted, b.Search = q.IncludeTotal, q.IncludeDeleted, q.Search
	b.Facets, b.Include, b.Fields, b.Expand = wireNames(q.Facets), wireNames(q.Include), wireNames(q.Fields), wireNames(q.Expand)
	b.GroupBy, b.Aggregate, b.GroupSort = wireNames(q.GroupBy), wireNames(q.Aggregate), wireNames(q.GroupSort)
	b.GroupLimit = q.GroupLimit
	doc, err := json.Marshal(b)
	masks := expandMasks(q.ExpandFields)
	if err != nil || len(masks) == 0 {
		return doc, err
	}
	// A mask's member is named by its relation, so it has no struct field.
	members := map[string]json.RawMessage{}
	err = json.Unmarshal(doc, &members)
	if err != nil {
		err = fmt.Errorf("client: encode list body: %w", err)
		return nil, err
	}
	for relation, fields := range masks {
		mask, maskErr := json.Marshal(fields)
		if maskErr != nil {
			err = fmt.Errorf("client: encode fields of %s: %w", relation, maskErr)
			return nil, err
		}
		members[expandFieldsParam(relation)] = mask
	}
	body, marshalErr := json.Marshal(members)
	return body, marshalErr
}

// wireNames are names as either transport carries them: the query's value,
// the elements joined by commas, split at its commas as the server splits
// it, so Body names what Values' query names and the transport a client
// picks by URL length never changes the request. Names that join to
// nothing are nil: neither transport sends them.
func wireNames(names []string) []string {
	joined := strings.Join(names, ",")
	if joined == "" {
		return nil
	}
	split := strings.Split(joined, ",")
	return split
}

// expandMasks are the expanded relations' masks either transport sends, by
// relation: those whose names are sent (wireNames).
func expandMasks(masks map[string][]string) map[string][]string {
	sent := map[string][]string{}
	for relation, fields := range masks {
		names := wireNames(fields)
		if names != nil {
			sent[relation] = names
		}
	}
	return sent
}

func setNonEmpty(q url.Values, name, value string) {
	if value != "" {
		q.Set(name, value)
	}
}
