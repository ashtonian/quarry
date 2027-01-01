package engine

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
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

// plain reports a request for the row alone: no mask, include or expansion.
func (req *GetRequest) plain() bool {
	plain := len(req.list.fields) == 0 && len(req.list.include) == 0 && len(req.list.expand) == 0
	return plain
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
	for _, name := range corebase.SortedKeys(q) {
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

// Get reads the page of the rows of keys under s, under the request's field
// mask when partial, with each item's key identity. More keys than one
// statement reads (getKeys) are read by several, as one request whose pages
// it joins (joinPages).
func (r *Core) Get(ctx context.Context, req *GetRequest, keys []Key, s Scope, opts []GetOption, partial bool) (GetRead, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return GetRead{}, err
	}
	target, err := r.getTarget(req, keys)
	if err != nil {
		return GetRead{}, err
	}
	if len(target.Keys) == 0 {
		empty := GetRead{Target: target, Page: RowsPage{Page: &filter.Page[int]{}}}
		return empty, nil
	}
	var mask *FieldMask
	if partial && req != nil && len(req.list.fields) > 0 {
		mask = NewFieldMask(req.list.fields, req.list.members)
	}
	cfg := getConfigOf(opts)
	lists, err := r.composeGets(req, target, s, cfg, mask)
	if err != nil {
		return GetRead{}, err
	}
	reads := r.readsOn(cfg.listConfig)
	pages, err := r.lists(ctx, reads, lists)
	if err != nil {
		return GetRead{}, err
	}
	page, err := r.joinPages(pages)
	if err != nil {
		return GetRead{}, err
	}
	read := GetRead{Target: target, Page: page.RowsPage, rowIDs: page.ids, Mask: mask}
	compare := reads.CompareTexts(ctx, r.Desc, r.provider.typing(), OperationGet)
	read.match, err = r.newKeyPairs(target).pair(page.keys, compare)
	if err != nil {
		return GetRead{}, err
	}
	err = read.unrepeated(r.Table)
	if err != nil {
		return GetRead{}, err
	}
	return read, nil
}

// keyedPage is a page with its rows' keys, as the database stored them, and
// their identities (keyColumns.identity), in the rows' order.
type keyedPage struct {
	RowsPage
	keys []Key
	ids  []string
}

// joinPages is pages, one for each statement of a get, as the page one
// statement would have read: each row once, though two statements read it by
// two spellings of its key ("abc" and "ABC" under NOCASE). Rows of one
// statement that share a key all stay, for unrepeated to refuse.
func (r *Core) joinPages(pages []RowsPage) (keyedPage, error) {
	rows := 0
	for _, page := range pages {
		rows += page.Rows.Len()
	}
	joined := keyedPage{RowsPage: pages[0], keys: make([]Key, 0, rows), ids: make([]string, 0, rows)}
	several := len(pages) > 1
	var readBy map[string]int // the statement that read each row first
	if several {
		joined.RowsPage = RowsPage{Page: joinRelated(pages)}
		readBy = make(map[string]int, rows)
	}
	for statement, page := range pages {
		keys, err := r.storedKeys(page.Rows)
		if err != nil {
			return keyedPage{}, err
		}
		for at, key := range keys {
			id, err := r.keyColumns().identity(key)
			if err != nil {
				err = fmt.Errorf("quarry: %s: row key: %w", r.Table, err)
				return keyedPage{}, err
			}
			if several {
				first, again := readBy[id]
				if again && first != statement {
					continue
				}
				readBy[id] = statement
				joined.Rows.push(page.Rows.at(at))
			}
			joined.keys = append(joined.keys, key)
			joined.ids = append(joined.ids, id)
		}
	}
	return joined, nil
}

// relatedKeys are an owner's related keys, as one statement cut them at its
// share of MaxExpandRows.
type relatedKeys struct {
	keys []string
	cut  bool
}

// joinRelated is what pages, each a statement's of one get, carry beside
// their rows. Two of them name one owner when it is a related row that rows of
// both share, or a row named by two spellings of its key: it keeps the longer
// of its key lists, which the shorter one is the start of, since each
// statement cuts at a share of its own.
func joinRelated(pages []RowsPage) *filter.Page[int] {
	out := &filter.Page[int]{}
	related := map[string]map[string]relatedKeys{}
	expanded := map[string]map[string]any{}
	for _, page := range pages {
		out.PageInfo.HasNextPage = out.PageInfo.HasNextPage || page.PageInfo.HasNextPage
		for field, owners := range page.Relations {
			if related[field] == nil {
				related[field] = make(map[string]relatedKeys, len(owners))
			}
			joinOwners(related[field], owners, page.Truncated[field])
		}
		for field, rows := range page.Expanded {
			if expanded[field] == nil {
				expanded[field] = make(map[string]any, len(rows))
			}
			maps.Copy(expanded[field], rows)
		}
	}
	for field, owners := range related {
		rows := includeRows(owners)
		filter.SetInclude(out, field, rows)
	}
	for field, rows := range expanded {
		agree(out, field, rows)
		filter.SetExpanded(out, field, rows)
	}
	return out
}

// joinOwners adds to held a statement's related keys by owner, of which it
// cut those of the owners truncated names.
func joinOwners(held map[string]relatedKeys, owners map[string][]string, truncated []string) {
	for owner, keys := range owners {
		earlier := held[owner]
		if len(keys) > len(earlier.keys) {
			held[owner] = relatedKeys{keys: keys}
		}
	}
	for _, owner := range truncated {
		kept := held[owner]
		if len(owners[owner]) == len(kept.keys) {
			kept.cut = true
			held[owner] = kept
		}
	}
}

// includeRows is owners as one relation's rows of a page.
func includeRows(owners map[string]relatedKeys) filter.IncludeRows {
	rows := filter.IncludeRows{IDs: make(map[string][]string, len(owners))}
	for owner, kept := range owners {
		if len(kept.keys) > 0 {
			rows.IDs[owner] = kept.keys
		}
		if kept.cut {
			rows.Truncated = append(rows.Truncated, owner)
		}
	}
	slices.Sort(rows.Truncated)
	return rows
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
	for _, name := range corebase.SortedKeys(g.Page.Truncated) {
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

// composedList is a list as the executor reads it, with the expansions its
// page reads.
type composedList struct {
	composed backend.ListRequest
	expand   []listExpansion
	// page is its one statement, for a get that keeps it (keptGetOf); nil for
	// a list the executor compiles.
	page *sqlplan.Statement
}

// composeGets composes the statements of req's get of target, which holds a
// key, under s, cfg and mask: the one its resource keeps (keptGetOf), or one
// for each page of its keys. It refuses a lock (ForUpdate) outside a
// transaction.
func (r *Core) composeGets(req *GetRequest, target keyTarget, s Scope, cfg getConfig, mask *FieldMask) ([]composedList, error) {
	if len(target.Keys) == 1 {
		list, kept, err := r.keptGetOf(req, target.Keys[0], s, cfg)
		if err != nil {
			return nil, err
		}
		if kept {
			err = r.lockable(cfg)
			lists := []composedList{list}
			return lists, err
		}
	}
	now := r.Cfg.Now()
	var lists []composedList
	for statement := range slices.Chunk(target.Keys, r.getKeys(req)) {
		list, err := r.composeGetOf(req, statement, s, now)
		if err != nil {
			return nil, err
		}
		err = r.lockable(cfg)
		if err != nil {
			return nil, err
		}
		err = r.applyGetConfig(&list.composed, cfg)
		if err != nil {
			return nil, err
		}
		if mask != nil {
			list.composed.Columns = r.maskColumns(req.list.fields, list.composed.List.Plan())
		}
		lists = append(lists, list)
	}
	return lists, nil
}

// getTarget is keys, a get's by req, which another resource's request is
// ErrForeign of (keyTarget).
func (r *Core) getTarget(req *GetRequest, keys []Key) (keyTarget, error) {
	if req != nil && req.list.schema != r.FilterSchema {
		err := fmt.Errorf("quarry: %s: get request: %w", r.Table, ErrForeign)
		return keyTarget{}, err
	}
	target, err := r.keyTarget(keys, "get key")
	return target, err
}

// getKeys is the most keys one statement of a get by req reads: a page of
// them, and no more than its expansions hold a row each for (shareRows).
func (r *Core) getKeys(req *GetRequest) int {
	most := r.maxPageSize
	if req != nil && len(req.list.expand) > 0 {
		most = min(most, r.maxExpand/len(req.list.expand))
	}
	// expansionsOver refuses expansions that hold no row for one key.
	keys := max(most, 1)
	return keys
}

// composeGet composes req's read of the rows of keys under scope s as one
// statement (composeGetOf): more distinct keys than the resource's maximum
// page size is ErrTooManyRows.
func (r *Core) composeGet(req *GetRequest, keys []Key, s Scope) (composedList, keyTarget, error) {
	target, err := r.getTarget(req, keys)
	if err != nil {
		return composedList{}, keyTarget{}, err
	}
	if len(target.Keys) == 0 {
		return composedList{}, target, nil
	}
	rows := len(target.Keys)
	if rows > r.maxPageSize {
		err = fmt.Errorf("quarry: %s: get of %d keys in one statement: at most %d, the resource's maximum page size: %w", r.Table, rows, r.maxPageSize, ErrTooManyRows)
		return composedList{}, keyTarget{}, err
	}
	get, err := r.composeGetOf(req, target.Keys, s, r.Cfg.Now())
	if err != nil {
		return composedList{}, keyTarget{}, err
	}
	return get, target, nil
}

// composeGetOf composes one statement of req's get, read at now: the
// list of req's includes, mask and expansions, its page the keys' number
// of rows, its filter the keys, distinct and normalized (keyTarget), under
// the floor a list in the same scope reads (composeListOf). More keys than its
// expansions hold a row each for is ErrTooManyRows.
func (r *Core) composeGetOf(req *GetRequest, keys []Key, s Scope, now time.Time) (composedList, error) {
	rows := len(keys)
	list := ListRequest{now: now, schema: r.FilterSchema}
	if req != nil {
		list = *req.list
	}
	list.pageSize = rows
	if r.keyUnverified {
		// With room for one row more than keys, the page holds both rows
		// of a key two have (unrepeated).
		list.pageSize++
	}
	var err error
	list.expand, err = r.expansionsOver(list.expand, rows)
	if err != nil {
		return composedList{}, err
	}
	key := &filter.PolicyConstraint{Fields: r.PK, Operator: filter.OpEq, Value: keys[0]}
	if rows > 1 {
		key = &filter.PolicyConstraint{Fields: r.PK, Operator: filter.OpIn, Value: keys}
	}
	composed, err := r.composeListOf(&list, s, key)
	if err != nil {
		return composedList{}, err
	}
	composed.Op = OperationGet
	get := composedList{composed: composed, expand: list.expand}
	return get, nil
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
