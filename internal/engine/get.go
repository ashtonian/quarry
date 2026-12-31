package engine

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
)

// A get reads rows by key on the list executor: the list of a filter on
// the keys under the floor a list in the same scope reads, its page size
// the number of keys. Its field mask, includes and expansions are a
// list's, so the executors take no operation of their own for it.

// GetInput is a get request in transport-neutral form.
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

// GetRequest is a get request validated against its resource.
type GetRequest struct {
	// list is the request as a list of one row reads it.
	list *ListRequest
}

// Include names the relation fields whose related keys the row carries.
func (req *GetRequest) Include() []string {
	include := req.list.Include()
	return include
}

// Expand names the relations whose related rows the row carries.
func (req *GetRequest) Expand() []string {
	expand := req.list.Expand()
	return expand
}

// ExpandFields is the field mask of an expanded relation's rows.
func (req *GetRequest) ExpandFields(relation string) []string {
	expandFields := req.list.ExpandFields(relation)
	return expandFields
}

// Fields is the response field mask.
func (req *GetRequest) Fields() []string {
	fields := req.list.Fields()
	return fields
}

// FieldMembers is the field mask as the JSON members its fields encode as.
func (req *GetRequest) FieldMembers() []string {
	members := req.list.FieldMembers()
	return members
}

// EveryField reports whether the request asks for every field of the
// response by name.
func (req *GetRequest) EveryField() bool {
	return req.list.everyField
}

// ParseGetInput validates a get request against its resource.
func (a *Resource) ParseGetInput(in GetInput) (*GetRequest, error) {
	list, err := a.ParseListInput(ListInput{Include: in.Include, Fields: in.Fields, Expand: in.Expand, ExpandFields: in.ExpandFields, PageSize: 1})
	if err != nil {
		return nil, err
	}
	req := &GetRequest{list: list}
	return req, nil
}

// ParseGet reads a get request's query parameters.
func (a *Resource) ParseGet(q url.Values) (*GetRequest, error) {
	r := a.Core
	var in GetInput
	for _, name := range slices.Sorted(maps.Keys(q)) {
		values := q[name]
		if len(values) == 0 || slices.Contains(r.accepted, name) {
			continue
		}
		relation, masks := filter.ExpandFieldsRelation(name)
		var dst *[]string
		switch {
		case masks:
		case name == filter.ParamInclude:
			dst = &in.Include
		case name == filter.ParamFields:
			dst = &in.Fields
		case name == filter.ParamExpand:
			dst = &in.Expand
		default:
			err := listParamError(name, fmt.Sprintf("a get reads one row by its key and takes no %s parameter", name))
			return nil, err
		}
		if len(values) > 1 {
			err := listParamError(name, fmt.Sprintf("%s is given %d times; a get parameter is given once", name, len(values)))
			return nil, err
		}
		names := splitNames(values[0])
		if dst != nil {
			*dst = names
			continue
		}
		if in.ExpandFields == nil {
			in.ExpandFields = map[string][]string{}
		}
		in.ExpandFields[relation] = names
	}
	req, err := a.ParseGetInput(in)
	return req, err
}

// GetPlan is a get compiled for its resource's provider.
type GetPlan struct {
	// Rows selects the rows of Keys the scope reaches, each key's at most
	// once unless the resource is declared UnverifiedKey,
	// under the floor a list in the scope reads: the resource's Columns, or
	// an existence check's key columns alone. Under ForUpdate it carries
	// the dialect's row lock (filtersql.Dialect.RowLock), which holds the rows
	// until the transaction it runs in ends. Nil for a get of no keys,
	// which reads nothing.
	Rows *Statement
	// Keys are the distinct keys the get reads, as the database holds
	// them, in the order first named: a key whose row Rows does not return
	// is one the scope reaches no row of (ErrNotFound, GetResult.Missing). The
	// database matches a row to a key as the key's columns compare, so under
	// a case-insensitive one the row carries a spelling of its own.
	Keys []Key
	// Include names the relation fields to read once the rows' keys are
	// known (IncludeQueries): the request's includes and IncludeKeys'.
	Include []string

	table     string
	operation Operation
	// request is the composed get the plan compiled, which its includes
	// read with (IncludeQueries).
	request backend.ListRequest
}

func (p *GetPlan) read() plannedRead {
	if p == nil {
		unbuilt := plannedRead{kind: "get"}
		return unbuilt
	}
	list := p.request
	list.Include = p.Include
	read := plannedRead{kind: "get", built: true, table: p.table, request: list}
	return read
}

// BuildGet compiles a get of keys under scope s into the statements it runs.
func (a *Resource) BuildGet(req *GetRequest, keys []Key, s Scope, opts ...GetOption) (*GetPlan, error) {
	r := a.Core
	var expanded []string
	if req != nil {
		expanded = req.Expand()
	}
	if len(expanded) > 0 {
		err := fmt.Errorf("quarry: %s: quarryplan.Get: the get request expands %s, whose rows Get and GetMany read", r.Table, strings.Join(expanded, ", "))
		return nil, err
	}
	get, target, err := r.composeGet(req, keys, s)
	if err != nil {
		return nil, err
	}
	if len(target.Keys) == 0 {
		empty := &GetPlan{table: r.Table, operation: OperationGet}
		return empty, nil
	}
	err = r.applyGetConfig(&get.composed, getConfigOf(opts))
	if err != nil {
		return nil, err
	}
	plan, err := r.getPlan(get.composed, target.Keys)
	return plan, err
}

// getPlan compiles list, a composed get or existence check of keys, into
// its plan.
func (r *Core) getPlan(list backend.ListRequest, keys []Key) (*GetPlan, error) {
	compiled, err := sqlplan.CompileList(r.dialect, list)
	if err != nil {
		return nil, err
	}
	rows := Statement(compiled.Page)
	plan := &GetPlan{
		Rows:      &rows,
		Keys:      keys,
		Include:   list.Include,
		table:     r.Table,
		operation: list.Operation(),
		request:   list,
	}
	return plan, nil
}

// GetRead is a get's page, read for its target.
type GetRead struct {
	Target keyTarget
	Page   RowsPage
	// match is the row of the page each of Target's keys selected.
	match keyMatch
	// rowIDs are the identities (keyColumns.identity) of the page's items'
	// keys, in the page's order.
	rowIDs []string
	// Mask is the field mask a partial get read the page under; nil for
	// every field.
	Mask *FieldMask
}

// Split is the page's rows of keys, the get's, in the order their keys
// were first named, each once, and the keys, as given and each once, it
// read no row of (GetMany).
func (g GetRead) Split(keys []Key) (found RowSlice, missing []Key) {
	for i, at := range g.match.row {
		if at != unmatched && !g.match.again[i] {
			found.push(g.Page.Rows.at(at))
		}
	}
	for _, i := range g.match.missing() {
		missing = append(missing, keys[g.Target.named[i]])
	}
	return found, missing
}

// Get reads the page of the rows of keys under s (composeGet), under the
// request's field mask when partial, with each item's key identity.
func (r *Core) Get(ctx context.Context, req *GetRequest, keys []Key, s Scope, opts []GetOption, partial bool) (GetRead, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return GetRead{}, err
	}
	list, target, err := r.composeGet(req, keys, s)
	if err != nil {
		return GetRead{}, err
	}
	if len(target.Keys) == 0 {
		empty := GetRead{Target: target, Page: RowsPage{Page: &filter.Page[int]{}}}
		return empty, nil
	}
	reads, err := r.getOptions(&list.composed, opts)
	if err != nil {
		return GetRead{}, err
	}
	var mask *FieldMask
	if partial && req != nil && len(req.list.fields) > 0 {
		mask = NewFieldMask(req.list.fields, req.list.members)
		list.composed.Columns = r.maskColumns(req.list.fields, list.composed.List.Plan())
	}
	page, err := r.list(ctx, reads, list.composed, list.expand)
	if err != nil {
		return GetRead{}, err
	}
	read := GetRead{Target: target, Page: page, rowIDs: make([]string, page.Rows.Len()), Mask: mask}
	stored, err := r.storedKeys(page.Rows)
	if err != nil {
		return GetRead{}, err
	}
	for i, key := range stored {
		read.rowIDs[i], err = r.keyColumns().identity(key)
		if err != nil {
			err = fmt.Errorf("quarry: %s: row key: %w", r.Table, err)
			return GetRead{}, err
		}
	}
	compare := reads.CompareTexts(ctx, r.Desc, r.provider.typing(), OperationGet)
	read.match, err = r.newKeyPairs(target).pair(stored, compare)
	if err != nil {
		return GetRead{}, err
	}
	err = read.unrepeated(r.Table)
	if err != nil {
		return GetRead{}, err
	}
	return read, nil
}

// unrepeated refuses a page two of whose rows have one key, or with more
// rows than the get has keys: ErrKeyRepeated, naming the key, or how many
// keys the get has when the second row is past the page, which a resource
// not declared UnverifiedKey alone meets (composeGet).
func (g GetRead) unrepeated(table string) error {
	if g.match.doubled != unmatched {
		key := g.Target.Keys[g.match.doubled]
		err := fmt.Errorf("quarry: %s: key %s: %w", table, corevalue.KeyText(key), ErrKeyRepeated)
		return err
	}
	if !g.Page.PageInfo.HasNextPage {
		return nil
	}
	if len(g.Target.Keys) == 1 {
		err := fmt.Errorf("quarry: %s: key %s: %w", table, corevalue.KeyText(g.Target.Keys[0]), ErrKeyRepeated)
		return err
	}
	err := fmt.Errorf("quarry: %s: one of %d keys: %w", table, len(g.Target.Keys), ErrKeyRepeated)
	return err
}

// relatedTo sets on got what the page of a get of one key carries of its
// relations: of its row, the related keys by relation and the relations cut
// for it, and of each expanded path, whose owners are rows that row
// expands, the whole of both.
func (g GetRead) relatedTo(got *GotRow) {
	owner := g.rowIDs[0]
	for name, owners := range g.Page.Relations {
		path := isPath(name)
		if path {
			if got.PathRelations == nil {
				got.PathRelations = make(map[string]map[string][]string, len(g.Page.Relations))
			}
			got.PathRelations[name] = owners
			continue
		}
		keys, named := owners[owner]
		if !named {
			continue
		}
		if got.Relations == nil {
			got.Relations = make(map[string][]string, len(g.Page.Relations))
		}
		got.Relations[name] = keys
	}
	for _, name := range slices.Sorted(maps.Keys(g.Page.Truncated)) {
		owners := g.Page.Truncated[name]
		path := isPath(name)
		if path {
			if got.PathTruncated == nil {
				got.PathTruncated = make(map[string][]string, len(g.Page.Truncated))
			}
			got.PathTruncated[name] = owners
			continue
		}
		if slices.Contains(owners, owner) {
			got.Truncated = append(got.Truncated, name)
		}
	}
}

// GotRow is the row a get of one key read (GetOne), without its row type.
type GotRow struct {
	// Item is the row, a *T of the resource's row type T.
	Item any
	// Mask is the field mask a partial get read the row under; nil for
	// every field.
	Mask      *FieldMask
	Relations map[string][]string
	Truncated []string
	// PathRelations and PathTruncated are the related keys of each expanded
	// path, and its owners cut at their cap, by path.
	PathRelations map[string]map[string][]string
	PathTruncated map[string][]string
	Expanded      map[string]map[string]any
}

// GetOne reads the row of key under s, as quarry.Resource.Get does, or
// GetPartial when partial: a key the scope reaches no row of is
// ErrNotFound.
func (r *Core) GetOne(ctx context.Context, req *GetRequest, key Key, s Scope, opts []GetOption, partial bool) (GotRow, error) {
	read, err := r.Get(ctx, req, []Key{key}, s, opts, partial)
	if err != nil {
		return GotRow{}, err
	}
	rows := read.Page.Rows.Len()
	if rows == 0 {
		err = fmt.Errorf("quarry: %s: key %s: %w", r.Table, corevalue.KeyText(read.Target.Keys[0]), ErrNotFound)
		return GotRow{}, err
	}
	item := read.Page.Rows.Row(0)
	got := GotRow{Item: item, Mask: read.Mask, Expanded: read.Page.Expanded}
	read.relatedTo(&got)
	return got, nil
}

// keyTarget is a get's keys, or a delete's, as the database holds them,
// each once.
type keyTarget struct {
	// Keys are the distinct keys, normalized (keyColumns.requested) and as
	// the database holds them (keyColumns.stored), in the order first
	// named; ids are their identities.
	Keys []Key
	ids  []string
	// named is, for each of keys, the index of the caller's key that
	// first named it, and of is, for each of the caller's keys, the index of
	// its key in Keys.
	named []int
	of    []int
	// given are the caller's keys, as it gave them.
	given []Key
}

// keyTarget is keys, a get's, an update's or a delete's, as the database
// holds them, each once: a key the key columns cannot hold is ErrKeyInvalid,
// refused as the key it is before any constraint binds it and named as what,
// and two keys the database holds equal, a timestamp's at its precision, are
// one row's. Nil keys, a filter target's, are the zero keyTarget, whose nil
// Keys tell a filter target from one of keys.
func (r *Core) keyTarget(keys []Key, what string) (keyTarget, error) {
	if keys == nil {
		return keyTarget{}, nil
	}
	kc := r.keyColumns()
	target := keyTarget{Keys: make([]Key, 0, len(keys)), ids: make([]string, 0, len(keys)), named: make([]int, 0, len(keys)), of: make([]int, len(keys)), given: keys}
	seen := make(map[string]int, len(keys))
	for i, key := range keys {
		normalized, err := kc.requested(key)
		if err == nil {
			normalized, err = kc.stored(r.dialect, normalized)
		}
		var id string
		if err == nil {
			id, err = kc.normalizedIdentity(normalized)
		}
		if err != nil {
			if len(keys) == 1 {
				err = fmt.Errorf("quarry: %s: %s: %w", r.Table, what, err)
				return keyTarget{}, err
			}
			err = fmt.Errorf("quarry: %s: %s %d: %w", r.Table, what, i, err)
			return keyTarget{}, err
		}
		at, again := seen[id]
		if again {
			target.of[i] = at
			continue
		}
		seen[id], target.of[i] = len(target.Keys), len(target.Keys)
		target.Keys = append(target.Keys, normalized)
		target.ids = append(target.ids, id)
		target.named = append(target.named, i)
	}
	return target, nil
}

// composedGet is the list a get composed (composeGet) and the expansions
// its page reads.
type composedGet struct {
	composed backend.ListRequest
	expand   []listExpansion
}

// composeGet composes req's read of the rows of keys under scope s: the
// list of req's includes, mask and expansions, its page the keys' number
// of rows, its filter the keys under the floor a list in the same scope
// reads (composeListOf). More distinct keys than the resource's maximum
// page size, or than its expansions hold a row each for, is
// ErrTooManyRows.
func (r *Core) composeGet(req *GetRequest, keys []Key, s Scope) (composedGet, keyTarget, error) {
	if req != nil && req.list.schema != r.FilterSchema {
		err := fmt.Errorf("quarry: %s: get request: %w", r.Table, ErrForeign)
		return composedGet{}, keyTarget{}, err
	}
	target, err := r.keyTarget(keys, "get key")
	if err != nil {
		return composedGet{}, keyTarget{}, err
	}
	if len(target.Keys) == 0 {
		return composedGet{}, target, nil
	}
	rows := len(target.Keys)
	if rows > r.maxPageSize {
		err = fmt.Errorf("quarry: %s: get of %d keys: at most %d, the resource's maximum page size: %w", r.Table, rows, r.maxPageSize, ErrTooManyRows)
		return composedGet{}, keyTarget{}, err
	}
	list := ListRequest{now: r.Cfg.Now(), schema: r.FilterSchema}
	if req != nil {
		list = *req.list
	}
	list.pageSize = rows
	if r.keyUnverified {
		// With room for one row more than keys, the page holds both rows
		// of a key two have (unrepeated).
		list.pageSize++
	}
	list.expand, err = r.expansionsOver(list.expand, rows)
	if err != nil {
		return composedGet{}, keyTarget{}, err
	}
	key := &filter.PolicyConstraint{Fields: r.PK, Operator: filter.OpEq, Value: target.Keys[0]}
	if rows > 1 {
		key = &filter.PolicyConstraint{Fields: r.PK, Operator: filter.OpIn, Value: target.Keys}
	}
	composed, err := r.composeListOf(&list, s, key)
	if err != nil {
		return composedGet{}, keyTarget{}, err
	}
	composed.Op = OperationGet
	get := composedGet{composed: composed, expand: list.expand}
	return get, target, nil
}

// expansionsOver are expand, a request's expansions, for a page of rows
// rows: each owner's share of the related rows a read expands (shareRows).
// ErrTooManyRows when the share holds no row an owner.
func (r *Core) expansionsOver(expand []listExpansion, rows int) ([]listExpansion, error) {
	if len(expand) == 0 {
		return nil, nil
	}
	out := slices.Clone(expand)
	shared := r.shareRows(out, rows)
	if !shared {
		share := r.maxExpand / len(expand)
		err := fmt.Errorf("quarry: %s: get of %d keys expanding %d relations: at most %d keys, its share of the %d related rows a read expands: %w",
			r.Table, rows, len(expand), share, r.maxExpand, ErrTooManyRows)
		return nil, err
	}
	return out, nil
}
