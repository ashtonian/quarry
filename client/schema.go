package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// SchemaVersion is the schema document's format version: the one a quarry
// server writes and this client reads. It is raised when a member is
// removed, renamed or redefined; adding a member keeps it.
const SchemaVersion = 2

// SchemaVersionError is a schema document in a format version this client
// does not read. Decoding a Schema, alone or in a SchemaList, refuses it.
type SchemaVersionError struct {
	Resource string
	Version  int
}

func (e *SchemaVersionError) Error() string {
	msg := fmt.Sprintf("client: the schema document of %q is version %d; this client reads version %d", e.Resource, e.Version, SchemaVersion)
	return msg
}

// Schema is a resource's schema document, what quarry's registry builds
// (exchange.SchemaRegistry) and its schema route serves:
// the names a request may filter, sort, search and patch, and the values
// each takes. Types and operators are the server's names for them
// ("decimal", "has_key", "array_append").
type Schema struct {
	Version  int    `json:"version"`
	Resource string `json:"resource"`
	// Revision identifies the document's content, a hash the server
	// computes: Resource and Revision are the document's identity, the key
	// a client caches it by. A request's view of the resource
	// (exchange.RegisterResourceViews) has the revision of the paths it declares. The
	// schema route sends it as the document's ETag, so a GET with
	// If-None-Match: "<revision>" is answered 304 while it holds.
	Revision string `json:"revision"`
	// Key are the key columns, in key order: an item path has a segment per
	// column (ItemPath).
	Key []string `json:"key,omitempty"`
	// Operations are the verbs the server serves for the resource ("list",
	// "facets", "get", "create", "replace", "update", "delete",
	// "restore"; quarry.Operations): offer only those. Absent for a
	// resource that serves none.
	Operations []string `json:"operations,omitempty"`
	// KeySource is where a created row's key comes from: "client" (the
	// create body names it), "generated" (the server makes it),
	// "client_or_generated" (the create body names it, or the server makes
	// it for a body that names none, so the create section marks the key
	// members optional) or "database".
	KeySource string `json:"key_source,omitempty"`
	// Tenancy is whose rows the resource holds: "tenant" (a request reaches
	// its scope's tenant's rows alone), "global" (every row) or "none" (the
	// server refuses a tenant-scoped request, E2122).
	Tenancy string        `json:"tenancy,omitempty"`
	Filter  *FilterSchema `json:"filter,omitempty"`
	Patch   *PatchSchema  `json:"patch,omitempty"`
	// Create is a create body's members, those it writes and those it
	// refuses; absent when it neither writes nor refuses one.
	Create *BodySchema `json:"create,omitempty"`
	// Replace is a replace body's members, those it writes and those it
	// holds; absent when it neither writes nor holds one.
	Replace *ReplaceSchema `json:"replace,omitempty"`
	Sort    *SortSchema    `json:"sort,omitempty"`
	Search  *SearchSchema  `json:"search,omitempty"`
	// Mask is what a list's field mask (ListParams.Fields) may name: the
	// fields a response carries.
	Mask *MaskSchema `json:"mask,omitempty"`
	// List is a list's page bounds, whether it may ask for deleted rows and
	// the totals it may ask for.
	List *ListSchema `json:"list,omitempty"`
	// Write is the bounds of a multi-row write.
	Write *WriteSchema `json:"write,omitempty"`
	// Unique are the unique constraints the resource declares, in
	// declaration order: the conflict targets a create may name
	// (quarryclient.OnConflict) beside the key ("$key"). Absent when it
	// declares none.
	Unique []UniqueSchema `json:"unique,omitempty"`
}

// UniqueSchema is a declared unique constraint: its name, and the members
// a row holds its values in, in its column order. The tenant column,
// which the server's scope fills, is none of them.
type UniqueSchema struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
	// Live marks a constraint among the live rows alone: a soft-deleted
	// row's values are free for another row to take.
	Live bool `json:"live,omitempty"`
}

// WriteSchema is a resource's multi-row write bounds.
type WriteSchema struct {
	// MaxRows is the most rows one write names: a create batch's rows
	// (CodeTooManyCreateRows, naming the row past it), and the keys a batch
	// patch or delete names (CodeTooManyRows).
	MaxRows int `json:"max_rows"`
	// MaxPairs is the most junction rows one write's membership changes
	// name: a create batch's relation members, counted over its rows, and
	// a patch's relation operations' keys times the rows it targets
	// (CodeTooManyRows).
	MaxPairs int `json:"max_pairs"`
}

// ExpandPerItem is the most rows of relation, a relation or a path p
// expands, each of its owners carries on p's page: its ExpandLimit, or its
// share of the page's expanded rows where that is smaller, the share the
// server gives it. MaxExpandRows is shared evenly among the paths p.Expand
// names and the shorter ones they run through; an owner is an item for a
// relation, and for a path a row the path one relation shorter carries. A
// to-many relation splits its share with the to-many relations after it.
//
// It reads p.PageSize under the resource's page sizes, the only ones the
// document states. An endpoint may set its own (quarry.PageBounds): make
// p.PageSize the rows of the page it reads, and the answer is the server's
// there too. Nothing holds a request to the answer before it is sent.
//
// It returns the server's refusal of p.Expand, read as either transport
// carries it (an element "a,b" names a and b, as its query does), as an
// *Error without a Status, in the server's order: a first name of no field
// (E2071), any other name that is no expandable relation or path (E2083),
// then a page too large to carry one row of each expansion per item (E2067
// on page_size). It counts neither p.ExpandFields nor p.Include: a mask of a
// relation p does not expand (E2067), and more than three relations
// included and expanded together (E2083), are the server's to refuse, and
// it refuses them before a page too large, so for those requests the
// server's answer is not the E2067 this returns. Zero, with no error, for a
// relation p does not expand or one the schema does not bound, a schema
// without List, or a negative page size, which the server refuses on its
// own. A Schema built by hand whose List no quarry server sends
// (ListSchema) is an error.
func (s *Schema) ExpandPerItem[T any](relation string, p ListParams[T]) (int, error) {
	if s.List == nil {
		return 0, nil
	}
	err := s.List.check(s.Resource)
	if err != nil {
		return 0, err
	}
	names := listNames(p.Expand)
	if p.PageSize < 0 || len(names) == 0 {
		return 0, nil
	}
	for _, name := range names {
		err = s.expandable(name)
		if err != nil {
			return 0, err
		}
	}
	page := s.List.DefaultPageSize
	if p.PageSize > 0 {
		page = min(p.PageSize, s.List.MaxPageSize)
	}
	paths := s.expandedPaths(names)
	share := s.List.MaxExpandRows / len(paths)
	if share < page {
		refused := &Error{
			Code: CodeInvalidListParam,
			Message: fmt.Sprintf("a page expanding %d relations holds at most %d rows, its share of the %d related rows a page expands; got page_size %d",
				len(paths), share, s.List.MaxExpandRows, page),
			Details: map[string]any{"parameter": paramPageSize},
		}
		return 0, refused
	}
	expandPerItem := perOwner(paths, relation, page, share)
	return expandPerItem, nil
}

// expandedPath is one expansion of a list, as ExpandPerItem shares the
// page's rows: its path, the index of the path one relation shorter (-1 for
// a relation), whether it is a belongs-to and its ExpandLimit.
type expandedPath struct {
	path   string
	parent int
	toOne  bool
	limit  int
}

// pathSegments are the relations of the name expand holds: the whole name on
// a resource that expands no path.
func (s *Schema) pathSegments(name string) []string {
	if s.List.ExpandDepth <= 1 {
		segments := []string{name}
		return segments
	}
	segments := strings.Split(name, ".")
	return segments
}

// expandable is nil for a name a list may expand, otherwise the server's
// refusal of it in expand, an *Error: E2071 for a first name of no field,
// E2083 for any other that is no expandable relation or path.
func (s *Schema) expandable(name string) error {
	segments := s.pathSegments(name)
	depth := max(s.List.ExpandDepth, 1)
	if len(segments) > depth {
		refused := &Error{
			Code: CodeInvalidRelation, Message: fmt.Sprintf("%s expands paths of at most %d relations, got %q", s.Resource, depth, name),
			Details: map[string]any{"field": name},
		}
		return refused
	}
	var field FilterFieldSchema
	ok := false
	if s.Filter != nil {
		field, ok = s.Filter.Fields[segments[0]]
	}
	if !ok {
		refused := &Error{Code: CodeUnknownField, Message: fmt.Sprintf("expand field '%s' does not exist", segments[0]), Details: map[string]any{"field": segments[0]}}
		return refused
	}
	for i := range segments {
		path := strings.Join(segments[:i+1], ".")
		expandable := field.Expandable
		if i > 0 {
			_, expandable = s.List.ExpandPaths[path]
		}
		if !expandable {
			refused := &Error{Code: CodeInvalidRelation, Message: fmt.Sprintf("field '%s' is not an expandable relation", path), Details: map[string]any{"field": path}}
			return refused
		}
	}
	return nil
}

// expandedPaths are the expansions of names, which expandable admitted: each
// path and every shorter one it runs through, once, a parent before its
// paths.
func (s *Schema) expandedPaths(names []string) []expandedPath {
	var out []expandedPath
	index := make(map[string]int)
	for depth := 1; depth <= max(s.List.ExpandDepth, 1); depth++ {
		for _, name := range names {
			segments := s.pathSegments(name)
			if len(segments) < depth {
				continue
			}
			path := strings.Join(segments[:depth], ".")
			_, seen := index[path]
			if seen {
				continue
			}
			expanded := expandedPath{path: path, parent: -1}
			if depth == 1 {
				field := s.Filter.Fields[path]
				expanded.toOne = field.Relation != nil && field.Relation.Kind == relationBelongsTo
				expanded.limit = field.ExpandLimit
			} else {
				expanded.parent = index[strings.Join(segments[:depth-1], ".")]
				related := s.List.ExpandPaths[path]
				expanded.toOne = related.Kind == relationBelongsTo
				expanded.limit = related.ExpandLimit
			}
			index[path] = len(out)
			out = append(out, expanded)
		}
	}
	return out
}

// relationBelongsTo is the RelationSchema.Kind of a belongs-to.
const relationBelongsTo = "belongs_to"

// perOwner is the most rows of relation each of its owners carries on a
// page of page rows whose expansions, paths, each take share rows, at least
// page of them, as the server shares them; 0 for a relation paths do not
// hold or one the schema does not bound.
func perOwner(paths []expandedPath, relation string, page, share int) int {
	toMany := make([]int, len(paths))
	for i := len(paths) - 1; i >= 0; i-- {
		if !paths[i].toOne {
			toMany[i]++
		}
		parent := paths[i].parent
		if parent >= 0 {
			toMany[parent] = max(toMany[parent], toMany[i])
		}
	}
	carried := make([]int, len(paths))
	for i, expanded := range paths {
		owners := page
		if expanded.parent >= 0 {
			owners = carried[expanded.parent]
		}
		most := share / owners
		if !expanded.toOne {
			most = integerRoot(most, toMany[i])
		}
		if expanded.limit > 0 {
			most = min(most, expanded.limit)
		}
		carried[i] = owners
		if !expanded.toOne {
			carried[i] = owners * most
		}
		if expanded.path == relation {
			if expanded.limit == 0 {
				return 0
			}
			return most
		}
	}
	return 0
}

// integerRoot is the largest number whose nth power is at most v; v and n
// are positive.
func integerRoot(v, n int) int {
	if n == 1 {
		return v
	}
	root := 1
	for powerFits(root+1, n, v) {
		root++
	}
	return root
}

// powerFits reports whether the nth power of base, positive, is at most v,
// without computing a power that would overflow.
func powerFits(base, n, v int) bool {
	for range n {
		v /= base
	}
	ok := v >= 1
	return ok
}

// listNames are the names a list parameter lists, as the server reads
// those a request carries (wireNames): each trimmed, blank and repeated
// ones dropped.
func listNames(names []string) []string {
	var out []string
	for _, name := range wireNames(names) {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// ListSchema is a resource's list bounds: the page sizes and the related
// rows its expansions share (ListParams.PageSize, ListParams.Expand),
// whether a list may ask for deleted rows (ListParams.IncludeDeleted) and
// the totals it answers (ListParams.IncludeTotal). An endpoint may set page
// sizes of its own (quarry.PageBounds), which no document states. A quarry
// server's bounds are positive, the default page size at most the maximum;
// decoding a Schema refuses others, under which a page's share of the
// expanded rows is no number.
type ListSchema struct {
	// DefaultPageSize is the rows of a page that names no page size.
	DefaultPageSize int `json:"default_page_size"`
	// MaxPageSize is the most rows of a page; a larger page size is
	// clamped to it.
	MaxPageSize int `json:"max_page_size"`
	// MaxExpandRows is the most related rows one page's expansions carry
	// together, shared evenly among them (ExpandPerItem); a page too large
	// to carry one row of each per item is E2067 on page_size.
	MaxExpandRows int `json:"max_expand_rows"`
	// ExpandDepth is the most relations of a path ListParams.Expand names
	// (commands.receipts), each expandable on the resource the one before it
	// reaches; zero when the resource expands relations alone.
	ExpandDepth int `json:"expand_depth,omitempty"`
	// ExpandPaths are the paths of two relations or more a list expands, by
	// path; a path of one is a field of Schema.Filter.
	ExpandPaths map[string]ExpandPathSchema `json:"expand_paths,omitempty"`
	// DeletedRows reports a resource that keeps soft-deleted rows, which
	// ListParams.IncludeDeleted lists; a list of one that keeps none is
	// E2067 on include_deleted. A server always states it, false included;
	// nil is a document from a server that predates the member, which says
	// neither.
	DeletedRows *bool `json:"deleted_rows,omitempty"`
	// Totals are the ListParams.IncludeTotal values the resource answers:
	// TotalExact and TotalEstimated, or TotalEstimated alone, where
	// TotalExact is E2067 on include_total.
	Totals []Total `json:"totals"`
	// TotalsUpTo is the most rows a total's count reads: a counted
	// PageInfo.TotalCount of TotalsUpTo means that many or more. An
	// estimate (PageInfo.TotalCountEstimated) is unbounded. Zero when
	// the resource declares its counts unbounded.
	TotalsUpTo int64 `json:"totals_up_to,omitempty"`
	// MaxOffset is the most rows ListParams.Offset skips on a resource that
	// offers offset paging; a larger offset is E2067 on offset. Zero when
	// the resource pages by cursor alone, where any offset is.
	MaxOffset int `json:"max_offset,omitempty"`
	// MaxGroups is the most groups one list answers (ListParams.GroupBy); a
	// larger group limit is that many. Zero when no field is groupable or
	// aggregatable.
	MaxGroups int `json:"max_groups,omitempty"`
	// MaxAggregates is the most aggregates one list names
	// (ListParams.Aggregate); more are E2067 on aggregate. Zero when no
	// field is groupable or aggregatable.
	MaxAggregates int `json:"max_aggregates,omitempty"`
	// MaxAggregatedRows is the most matched rows a list's facets
	// (ListParams.Facets) and its groups (ListParams.GroupBy,
	// ListParams.Aggregate) aggregate: a list that matches more is E2061,
	// its details' limit this many, until its filter is narrower. Zero when
	// no field is facetable, groupable or aggregatable, and from a server
	// that predates the bound.
	MaxAggregatedRows int64 `json:"max_aggregated_rows,omitempty"`
}

// ExpandPathSchema is a path a list expands, as its last relation.
type ExpandPathSchema struct {
	// Kind and Target are the relation's, as RelationSchema states them.
	Kind   string `json:"kind"`
	Target string `json:"target"`
	// ExpandLimit is the most rows of it one owner carries.
	ExpandLimit int `json:"expand_limit"`
}

// check refuses bounds no quarry server sends, those of resource's document.
func (l *ListSchema) check(resource string) error {
	if l.DefaultPageSize > 0 && l.DefaultPageSize <= l.MaxPageSize && l.MaxExpandRows > 0 {
		return nil
	}
	err := fmt.Errorf("client: the schema document of %q bounds its lists with default_page_size %d, max_page_size %d and max_expand_rows %d; "+
		"a quarry server's are positive, the default at most the maximum", resource, l.DefaultPageSize, l.MaxPageSize, l.MaxExpandRows)
	return err
}

// UnmarshalJSON decodes a schema document, refusing a version other than
// SchemaVersion with a *SchemaVersionError, and what no quarry server sends:
// list bounds (ListSchema) that are not positive and a negative count of an
// array's elements (ValueSchema.ExactItems).
func (s *Schema) UnmarshalJSON(data []byte) error {
	type document Schema
	var doc document
	err := json.Unmarshal(data, &doc)
	if err != nil {
		return err
	}
	if doc.Version != SchemaVersion {
		refused := &SchemaVersionError{Resource: doc.Resource, Version: doc.Version}
		return refused
	}
	if doc.List != nil {
		err = doc.List.check(doc.Resource)
		if err != nil {
			return err
		}
	}
	read := Schema(doc)
	count, negative := read.negativeCount()
	if negative {
		err = fmt.Errorf("client: the schema document of %q holds an array to exact_items %d; a quarry server's count is never negative", doc.Resource, count)
		return err
	}
	*s = read
	return nil
}

// negativeCount is a negative element count a write section of s holds an
// array to (ValueSchema.ExactItems), and whether there is one.
func (s *Schema) negativeCount() (int, bool) {
	if s.Patch != nil {
		for _, path := range s.Patch.Paths {
			count, negative := path.negativeCount()
			if negative {
				return count, true
			}
		}
	}
	bodies := []map[string]BodyFieldSchema{}
	if s.Create != nil {
		bodies = append(bodies, s.Create.Fields)
	}
	if s.Replace != nil {
		bodies = append(bodies, s.Replace.Fields)
	}
	for _, fields := range bodies {
		count, negative := negativeMemberCount(fields)
		if negative {
			return count, true
		}
	}
	return 0, false
}

// negativeCount is Schema.negativeCount of v and the values below it.
func (v *ValueSchema) negativeCount() (int, bool) {
	if v.ExactItems != nil && *v.ExactItems < 0 {
		return *v.ExactItems, true
	}
	for _, below := range []*ValueSchema{v.Element, v.Values} {
		if below == nil {
			continue
		}
		count, negative := below.negativeCount()
		if negative {
			return count, true
		}
	}
	count, negative := negativeMemberCount(v.Members)
	return count, negative
}

func negativeMemberCount(members map[string]BodyFieldSchema) (int, bool) {
	for _, member := range members {
		count, negative := member.negativeCount()
		if negative {
			return count, true
		}
	}
	return 0, false
}

// SchemaList is the schema list route's answer: the document of every
// resource the server registers.
type SchemaList struct {
	Schemas []Schema `json:"schemas"`
}

// FilterSchema is the names a request filter may name: the filter fields
// and the key.
type FilterSchema struct {
	Fields map[string]FilterFieldSchema `json:"fields"`
}

// FilterFieldSchema is one filterable field, or an element path of one.
type FilterFieldSchema struct {
	Name        string `json:"name"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	DataType    string `json:"data_type"`
	// Wire is "string" for a bool, integer or float field whose operands
	// are JSON strings holding the value (Quoted); empty, operands take the
	// data type's own JSON form.
	Wire string `json:"wire,omitempty"`
	// Operators are the operators the server takes on the field, without
	// their $: those it declares, then the NULL tests a declared one
	// implies.
	Operators []string `json:"operators"`
	// Indexed is a field the server prices a filter on as indexed: the
	// key's, one a unique constraint's index serves, or one declared so.
	Indexed bool `json:"indexed,omitempty"`
	// Writable are the verbs that take the field from a client: "create",
	// "replace" and "update" for a patch field or a writable relation,
	// "update" alone for one whose operations allow no replace, which no
	// body writes whole, "create" alone for a create field and for a key a
	// create body names. Empty for a field no client writes, and on an
	// element's fields, which are written with their field.
	Writable   []string `json:"writable,omitempty"`
	EnumValues []string `json:"enum_values,omitempty"`
	// RangeFacet reports that bucket keys are declared range labels.
	RangeFacet bool `json:"range_facet,omitempty"`
	// NumberKind is a numeric field's Go kind, or its array element's.
	NumberKind string `json:"number_kind,omitempty"`
	// Facetable reports a field a list may count its rows by
	// (ListParams.Facets): declared facetable on a resource whose
	// Operations include "facets", or list none.
	Facetable bool `json:"facetable,omitempty"`
	// Groupable reports a field a list may group by (ListParams.GroupBy), a
	// date or a timestamp by calendar bucket and a number by width too:
	// declared groupable on a resource whose Operations include "list", or
	// list none.
	Groupable bool `json:"groupable,omitempty"`
	// Aggregates are the functions a list may aggregate the field by
	// (ListParams.Aggregate), of "count", "sum", "avg", "min" and "max";
	// none for a field that is not aggregatable, under the same operations
	// as Groupable.
	Aggregates []string `json:"aggregates,omitempty"`
	Searchable bool     `json:"searchable,omitempty"`
	Includable bool     `json:"includable,omitempty"`
	// Expandable reports a relation whose rows a list may return beside
	// their keys (ListParams.Expand), each a row of Relation.Target, whose
	// schema lists the names the relation's field mask may hold.
	Expandable bool `json:"expandable,omitempty"`
	// ExpandLimit is the most rows of an expandable relation an expansion
	// carries per item; fewer where the page's share is smaller
	// (Schema.ExpandPerItem).
	ExpandLimit int              `json:"expand_limit,omitempty"`
	GeoConfig   *GeoConfigSchema `json:"geo_config,omitempty"`
	// Relation is a relation field's kind and target resource.
	Relation *RelationSchema `json:"relation,omitempty"`
	// Elements are a JSON array's element paths, which Some and None
	// filter on one element.
	Elements map[string]FilterFieldSchema `json:"elements,omitempty"`
	// Elem is an array's element type.
	Elem string `json:"elem,omitempty"`
	// Element is a scalar array's element, which Some and None conditions
	// compare with its operators.
	Element *FilterFieldSchema `json:"element,omitempty"`
}

// RelationSchema is a relation field's kind (many_to_many, has_many or
// belongs_to) and the target resource whose schema its Some, None, Is and
// IsNot filters use; no target for a pair table compared by key alone.
type RelationSchema struct {
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

// GeoConfigSchema is a geographic field's storage and spatial reference.
type GeoConfigSchema struct {
	StorageType string `json:"storage_type"`
	SRID        int    `json:"srid"`
}

// PatchSchema is the paths a patch may write, by JSON Pointer, and its
// bounds.
type PatchSchema struct {
	Paths         map[string]PatchPathSchema `json:"paths"`
	MaxOperations int                        `json:"max_operations"`
	// MaxRelationValues is the most keys one operation on a relation path
	// names, repeats counted once; 0 is unlimited.
	MaxRelationValues int `json:"max_relation_values"`
}

// PatchPathSchema is one patchable path: the operations it takes and what
// the server checks a value against. Its Members are those a patch holds
// to their rules where it writes an object whole: a merge into a column
// that holds no document, and a JSON Patch add or replace of an object or
// of an element.
type PatchPathSchema struct {
	AllowedOps []string `json:"allowed_ops"`
	// Required reports a field required on patch: a patch can neither
	// remove it nor set it to null, so a column's AllowedOps holds no
	// "remove", and a merge's null, a "replace" or "add" of null at the
	// path and a "move" from it are refused (CodeOpNotAllowed). A
	// relation's "remove" names memberships to end, which a patch may. A
	// patch need not name it.
	Required bool `json:"required,omitempty"`
	ValueSchema
}

// BodySchema is a create or a replace body: the members it writes, and
// those it does not take. A member it names that
// is neither, and no member a replace holds (ReplaceSchema.Held), is no
// field of the resource (CodePatchFieldNotFound).
type BodySchema struct {
	// Fields are the members the body writes, by JSON name.
	Fields map[string]BodyFieldSchema `json:"fields"`
	// Refused are the members the body may not name, sorted
	// (CodeMemberNotWritable): a create's, each a response carries that it
	// does not write; a replace's, each the resource stores no column of;
	// either's, a field whose operations allow no replace that the replace
	// does not hold.
	Refused []string `json:"refused,omitempty"`
	// MaxRelationValues is the most keys one relation member names,
	// repeats counted once (CodeRelationPatchTooLarge); 0 is unlimited.
	MaxRelationValues int `json:"max_relation_values"`
}

// ReplaceSchema is a replace body: a body's members, and those it holds
// rather than writes.
type ReplaceSchema struct {
	BodySchema
	// Held are the members a response carries from a column that a replace
	// does not write, sorted (the key, a create, server or read-only
	// field, one whose operations allow no replace): a body may leave each
	// out or carry its stored value, which
	// the replace compares (CodeStoredValueDiffers otherwise).
	Held []string `json:"held,omitempty"`
}

// BodyFieldSchema is one member of a create or a replace body, or of a
// typed document a write sets whole (ValueSchema.Members): what the server
// checks its value against, whether the write must give it a value, and
// the value it takes when absent.
type BodyFieldSchema struct {
	ValueSchema
	// Required reports a member the write must give a value. A body must
	// name its member (CodeRequiredMember): one required on the section's
	// write, a key a create body names, and in a replace body one the
	// replace could not reset, whose field holds no NULL and declares no
	// default on replace. A whole write of the object that holds a
	// document member must give it one: one left out, or sent as a null
	// its type holds none of, is refused (CodePatchValueInvalid, at the
	// member's path), as is one whose type writes no zero value and that
	// takes no default.
	Required bool `json:"required,omitempty"`
	// RequiredAt are the members the refusal of leaving out a required
	// document member names (Error.Path), by JSON Pointer below it: those an
	// object it holds would be written without, or with a zero value their
	// constraints refuse. Absent where the refusal names the member itself,
	// and on a body's own member.
	RequiredAt []string `json:"required_at,omitempty"`
	// RefusesEmpty reports a document member whose empty value, "", 0 or a
	// list of no elements, breaks its constraints. Absent where they take it,
	// and where its type leaves an empty member out of the document, whose
	// constraints then hold nothing.
	RefusesEmpty bool `json:"refuses_empty,omitempty"`
	// Default is the value an absent member takes on the section's write,
	// as its type writes it, when the resource or the document's type
	// declares a constant one; empty otherwise.
	Default json.RawMessage `json:"default,omitempty"`
}

// ValueSchema is what the server checks a patch path's or a body member's
// value against.
type ValueSchema struct {
	DataType string `json:"data_type"`
	// Wire is "string" for a path whose value is a JSON string holding a
	// bool, integer or float (Quoted).
	Wire string `json:"wire,omitempty"`
	// Nullable reports that the path takes null (remove, or clear), or the
	// document member a JSON null.
	Nullable   bool     `json:"nullable,omitempty"`
	EnumValues []string `json:"enum_values,omitempty"`
	// MinLength and MaxLength bound a string path, or each element of an
	// array path, in Unicode code points, and a bytes path in the bytes its
	// base64 text encodes.
	MinLength *int `json:"min_length,omitempty"`
	MaxLength *int `json:"max_length,omitempty"`
	// Minimum and Maximum bound a number path, or each element of an array
	// path, inclusively, as exact decimal text.
	Minimum string `json:"minimum,omitempty"`
	Maximum string `json:"maximum,omitempty"`
	// Precision and Scale are the digits a decimal path's column holds: at
	// most Precision, Scale of them after the point, as
	// numeric(Precision,Scale). Both are set or neither.
	Precision *int `json:"precision,omitempty"`
	Scale     *int `json:"scale,omitempty"`
	// MinItems and MaxItems bound the element count of a list path: an
	// array path's, or a document path's that holds a list, such as a
	// column of structs.
	MinItems *int `json:"min_items,omitempty"`
	MaxItems *int `json:"max_items,omitempty"`
	// ExactItems is how many elements the value holds where its type is a
	// fixed-size array: a write of it sends exactly that many, at a path or
	// anywhere within a typed document.
	ExactItems *int `json:"exact_items,omitempty"`
	// Elem is an array path's element type.
	Elem string `json:"elem,omitempty"`
	// NumberKind is the Go kind of a number path or of its elements (int8
	// … int64, uint8 … uint64, float32, float64).
	NumberKind string `json:"number_kind,omitempty"`
	// Relation reports a relation's membership path, whose value is a list
	// of target keys.
	Relation bool `json:"relation,omitempty"`
	// Key are the target key's columns, in key order, of a membership path
	// whose target key has several: each key is then a JSON array of a
	// value per column.
	Key []RelationKeySchema `json:"key,omitempty"`
	// Members are a typed document's members that a whole write of the
	// section holds to a rule, by JSON name: a default or a requirement on
	// the section's write, a constraint (EnumValues and the bounds), a
	// fixed-size array's count (ExactItems), or members below it that hold
	// one. A member that holds none is not listed: it takes any value its
	// type does.
	Members map[string]BodyFieldSchema `json:"members,omitempty"`
	// Element is each element's schema of a list whose elements hold
	// members with rules or are fixed-size arrays, and Values each value's
	// of such a map.
	Element *ValueSchema `json:"element,omitempty"`
	Values  *ValueSchema `json:"values,omitempty"`
	// Repeats is set on a value of a type that holds itself, in place of its
	// Members, Element or Values: they are those of the value Repeats levels
	// above it in the document, 1 for the value that holds it.
	Repeats int `json:"repeats,omitempty"`
}

// RelationKeySchema is one target key column of a membership path: the type
// and wire form of its value in each key.
type RelationKeySchema struct {
	DataType   string `json:"data_type"`
	Wire       string `json:"wire,omitempty"`
	NumberKind string `json:"number_kind,omitempty"`
}

// SortSchema is the fields a sort may name and its bounds.
type SortSchema struct {
	Fields       map[string]SortFieldSchema `json:"fields"`
	DefaultField string                     `json:"default_field,omitempty"`
	// DefaultDir is "asc" or "desc".
	DefaultDir string `json:"default_dir,omitempty"`
	MaxFields  int    `json:"max_fields"`
}

// SortFieldSchema is one sortable field.
type SortFieldSchema struct {
	Indexed bool `json:"indexed,omitempty"`
}

// SearchSchema is the resource's free-text search.
type SearchSchema struct {
	Enabled bool     `json:"enabled"`
	Fields  []string `json:"fields"`
	// Param is the query parameter a GET list takes the search in. The
	// server reads "search" too, which ListParams sends.
	Param string `json:"param"`
	// Member is the list body member a POST list takes the search in.
	Member string `json:"member"`
	// Mode is how the server matches a search: "substring", a row whose
	// field holds the search as one string, case folded, so "rill" finds
	// "cordless drill" and "drill cordless" does not; or "language",
	// stemmed words under Language, every word required, in any order, so
	// "drills" finds "drill" and "rill" does not.
	Mode string `json:"mode"`
	// Language is a "language" search's text search configuration, such
	// as "english"; empty for "substring".
	Language string `json:"language,omitempty"`
}

// MaskSchema is a resource's field mask.
type MaskSchema struct {
	// Fields are the names a field mask may name, sorted.
	Fields []string `json:"fields"`
}
