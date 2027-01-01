package engine

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
)

// The sinks below are what a resource hands its provider's executor with
// each request: they scan the rows the executor reads (RowSlice) and build
// the result, returning what the executor needs next (the page's keys, the
// split of an update's targets).

// listSink builds a list's page (backend.ListSink).
type listSink struct {
	r    *Core
	list backend.ListRequest

	items RowSlice
	// total is the population's size, once Count has kept it, and atLeast
	// a counted total its bound stopped at.
	total   *int64
	atLeast bool
	// estimated is a total the planner estimated (Estimate).
	estimated bool
	facets    []filter.FacetResult
	groups    *filter.Groups
	includes  []pageInclude
	// expand are the request's expansions, and expanded what Expanded
	// scanned of each, by path.
	expand   []listExpansion
	expanded map[string]expandedSet
	// built is the page, once Keys or result has built it from items
	// (built.Page is then set).
	built RowsPage
}

// pageInclude is one include's related keys, attached to the page in the
// order the executor read them.
type pageInclude struct {
	field string
	rows  filter.IncludeRows
}

func (s *listSink) Page(rows backend.Rows) error {
	capacity := s.r.pageCapacity(s.list.List.Limit())
	items, err := s.r.scanRowsOver(rows, s.list.Columns, capacity)
	s.items = items
	return err
}

func (s *listSink) Count(n int64) {
	atLeast := s.list.List.CountAtLeast(n)
	s.total, s.estimated, s.atLeast = &n, false, atLeast
}

func (s *listSink) Estimate(n int64) { s.total, s.estimated, s.atLeast = &n, true, false }

func (s *listSink) Facets(results []filter.FacetResult) { s.facets = results }

func (s *listSink) Groups(groups *filter.Groups) { s.groups = groups }

func (s *listSink) Reset() { *s = listSink{r: s.r, list: s.list, expand: s.expand} }

func (s *listSink) Keys() ([]core.Key, error) {
	page, err := s.page()
	if err != nil {
		return nil, err
	}
	rows := page.Rows.Len()
	if (len(s.list.Include) == 0 && len(s.list.Expand) == 0) || rows == 0 {
		return nil, nil
	}
	keys, err := s.r.keys(page.Rows)
	if err != nil {
		return nil, err
	}
	ownerKeys, err := s.r.ownerKeys(keys)
	return ownerKeys, err
}

func (s *listSink) Include(field string, rows filter.IncludeRows) {
	i := expansionAt(s.expand, field)
	if i >= 0 && s.expand[i].parent >= 0 {
		parent := s.expand[s.expand[i].parent]
		rows = ownersNamed(rows, s.expanded[parent.path].names)
	}
	s.includes = append(s.includes, pageInclude{field: field, rows: rows})
}

// ownersNamed is rows with each owner named as the page names the row: a
// path's owners are the rows its parent read, which a statement names by
// their whole keys and the page as their own expansion does.
func ownersNamed(rows filter.IncludeRows, names map[string]string) filter.IncludeRows {
	named := filter.IncludeRows{IDs: make(map[string][]string, len(rows.IDs))}
	for owner, keys := range rows.IDs {
		name, ok := names[owner]
		if ok {
			named.IDs[name] = keys
		}
	}
	for _, owner := range rows.Truncated {
		name, ok := names[owner]
		if ok {
			named.Truncated = append(named.Truncated, name)
		}
	}
	slices.Sort(named.Truncated)
	return named
}

func (s *listSink) ExpandedKeys(path string) []core.Key {
	set := s.expanded[path]
	return set.keys
}

func (s *listSink) Expanded(path string, rows backend.Rows) error {
	i := expansionAt(s.expand, path)
	if i < 0 {
		err := fmt.Errorf("quarry: %s: related rows of %q, which the list does not expand", s.r.Table, path)
		return err
	}
	e := s.expand[i]
	scope := s.list.List.RelationScope()
	name := func(key core.Key) (string, error) {
		text, err := scope.KeyText(e.exp.relation.Relation, key)
		return text, err
	}
	read, err := e.exp.target.expandedRows(rows, e.columns, e.mask, name)
	if err != nil {
		return err
	}
	if s.expanded == nil {
		s.expanded = make(map[string]expandedSet, len(s.expand))
	}
	s.expanded[path] = read
	return nil
}

// page is the page built from the rows Page scanned, truncated to the
// list's limit and in presentation order (Page).
func (s *listSink) page() (RowsPage, error) {
	if s.built.Page != nil {
		return s.built, nil
	}
	page, err := s.r.page(s.items, s.list.List.Limit(), s.list.List.Plan())
	if err != nil {
		return RowsPage{}, err
	}
	s.built = page
	return page, nil
}

// result is the list's page with its total when the list counted, its
// facet counts, its groups, its includes and its expansions' keys and rows, held to
// each other (agree).
func (s *listSink) result() (RowsPage, error) {
	page, err := s.page()
	if err != nil {
		return RowsPage{}, err
	}
	if s.total != nil {
		page.PageInfo.TotalCount = s.total
		page.PageInfo.TotalCountEstimated = s.estimated
		page.PageInfo.TotalCountAtLeast = s.atLeast
	}
	page.Facets = filter.FacetMap(s.facets)
	page.Groups = s.groups
	for _, include := range s.includes {
		filter.SetInclude(page.Page, include.field, include.rows)
	}
	// A path follows its parent, so the rows that own it are settled.
	for _, e := range s.expand {
		rows := s.expanded[e.path].rows
		if e.parent >= 0 {
			disown(page.Page, e.path, s.expanded[s.expand[e.parent].path].rows)
		}
		agree(page.Page, e.path, rows)
		filter.SetExpanded(page.Page, e.path, rows)
	}
	return page, nil
}

// querySink keeps a Query's rows (backend.QuerySink).
type querySink struct {
	r    *Core
	rows RowSlice
}

func (s *querySink) Rows(rows backend.Rows) error {
	items, err := s.r.scanRows(rows)
	s.rows = items
	return err
}

// updateSink splits an update's target rows (backend.UpdateSink).
type updateSink struct {
	r *Core
	// keys counts the target's keys, the most rows each of the update's
	// results holds; none for a filter's target.
	keys int
	// targets are the rows Targets read, every target as it stood, once
	// targetsRead.
	targets     RowSlice
	targetsRead bool
	// locked are the keys of the rows Lock locked, for an update without
	// Current: its Owner writes those rows and no other.
	locked    []core.Key
	changed   RowSlice
	unchanged RowSlice
	// ownerRead reports that the owner statement has run: the rows it
	// returned are changed's or unchanged's.
	ownerRead bool
	relations int64
	// paired are the owners of the pairs the update's relation changes moved,
	// by relation (Paired).
	paired []*pairedOwners
	// pairs are the target's keys, nil for a filter's target, and match the
	// rows they selected (Pair).
	pairs *keyPairs
	match keyMatch
	// require refuses the update when a key of pairs selected no row
	// (Require); nil requires none.
	require requirement
	// judge refuses the targets before the update writes them (Judge); nil
	// judges nothing.
	judge func(targets RowSlice) error
}

func (s *updateSink) Targets(rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.keys)
	s.targets, s.targetsRead = items, true
	return err
}

func (s *updateSink) Locked(rows backend.Rows) error {
	locked, err := s.r.lockedKeys(rows)
	s.locked = locked
	return err
}

// LockedKeys are the keys of the targets Current read, when the update
// read them, or of the rows Lock locked.
func (s *updateSink) LockedKeys() ([]core.Key, error) {
	if !s.targetsRead {
		return s.locked, nil
	}
	keys, err := s.r.normalizedKeys(s.targets)
	return keys, err
}

func (s *updateSink) Changed(rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.most())
	s.changed, s.ownerRead = items, true
	return err
}

func (s *updateSink) Unchanged(rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.most())
	s.unchanged, s.ownerRead = items, true
	return err
}

// most is the most rows an owner statement returns: one for each of the
// target's keys, or each row Lock locked; 0 for a filter's target nothing
// locked, whose SkipUnchanged update may write few of the rows it read.
func (s *updateSink) most() int {
	if s.keys > 0 {
		return s.keys
	}
	n := len(s.locked)
	return n
}

// Split adds to the unchanged rows the targets whose keys no changed row
// holds (unchangedRows): the rows a SkipUnchanged update matched and left
// as they were.
func (s *updateSink) Split() error {
	if !s.targetsRead {
		return nil
	}
	left, err := s.r.unchangedRows(s.changed, s.targets)
	if err != nil {
		return err
	}
	s.unchanged.pushAll(left)
	s.targets, s.targetsRead = RowSlice{}, false
	return nil
}

func (s *updateSink) Keys() (changed, unchanged []core.Key, err error) {
	owners, err := s.r.normalizedKeys(s.changed, s.unchanged)
	if err != nil || len(owners) == 0 {
		return nil, nil, err
	}
	changed = owners[:s.changed.Len()]
	unchanged = owners[s.changed.Len():]
	return changed, unchanged, nil
}

func (s *updateSink) RelationRows(n int64) { s.relations += n }

// Pair pairs the target's keys with the rows the update reached
// (reachedKeys).
func (s *updateSink) Pair(compare backend.CompareTexts) error {
	if s.pairs == nil || s.match.row != nil {
		return nil
	}
	keys, err := s.reachedKeys()
	if err != nil {
		return err
	}
	s.match, err = s.pairs.pair(keys, compare)
	return err
}

// reachedKeys are the keys of the rows the update reached: the rows Targets
// read, until Split has given each to the changed or the unchanged, or those
// Lock locked, until the owner statement has returned them.
func (s *updateSink) reachedKeys() ([]Key, error) {
	if s.targetsRead {
		keys, err := s.r.storedKeys(s.targets)
		return keys, err
	}
	if !s.ownerRead {
		return s.locked, nil
	}
	keys, err := s.r.storedKeys(s.changed, s.unchanged)
	return keys, err
}

// Require refuses the update when one of its keys reached no row
// (requiring).
func (s *updateSink) Require() error {
	if s.require == nil {
		return nil
	}
	err := s.require(s.match)
	return err
}

// Judge refuses the targets as they stand: the rows Targets read, or the
// rows an owner statement that writes no column read (Unchanged).
func (s *updateSink) Judge() error {
	if s.judge == nil {
		return nil
	}
	targets := s.unchanged
	if s.targetsRead {
		targets = s.targets
	}
	err := s.judge(targets)
	return err
}

// Paired keeps the owner key of each pair rows holds (pairedOwners) and counts
// the pairs.
func (s *updateSink) Paired(relation *core.RelationSchema, rows backend.Rows) error {
	i := slices.IndexFunc(s.paired, func(p *pairedOwners) bool {
		same := p.relation == relation
		return same
	})
	if i < 0 {
		i = len(s.paired)
		s.paired = append(s.paired, newPairedOwners(s.r, relation))
	}
	n, err := s.paired[i].scan(rows)
	s.relations += n
	return err
}

// Moved moves the unchanged rows whose pairs the update's relation changes
// moved to the changed, which writes the row: the rows Paired scanned a pair
// of, or an update's one row where they moved any.
func (s *updateSink) Moved(compare func(table string) backend.CompareTexts) (moved, left []core.Key, err error) {
	changed, unchanged, err := s.Keys()
	if err != nil {
		return nil, nil, err
	}
	owners := slices.Concat(changed, unchanged)
	paired := make([]bool, len(owners))
	if len(owners) == 1 {
		paired[0] = s.relations > 0
	}
	for _, p := range s.paired {
		err = p.mark(owners, paired, compare)
		if err != nil {
			return nil, nil, err
		}
	}
	paired = paired[len(changed):]
	for i, owner := range unchanged {
		if paired[i] {
			moved = append(moved, owner)
			continue
		}
		left = append(left, owner)
	}
	if len(moved) > 0 {
		s.changed.reserve(s.unchanged.V.Type(), len(moved))
	}
	at := 0
	err = s.unchanged.retain(func(row reflect.Value) (bool, error) {
		stays := !paired[at]
		at++
		if !stays {
			s.changed.push(row)
		}
		return stays, nil
	})
	return moved, left, err
}

// Touched replaces the changed rows of the keys of the rows it scans with
// them: the rows as the update's touch of them left them.
func (s *updateSink) Touched(rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.changed.Len())
	if err != nil {
		return err
	}
	touched := make(map[string]int, items.Len())
	for i := range items.Len() {
		var id string
		id, err = s.r.rowKey(items.at(i))
		if err != nil {
			return err
		}
		touched[id] = i
	}
	for i := range s.changed.Len() {
		row := s.changed.at(i)
		var id string
		id, err = s.r.rowKey(row)
		if err != nil {
			return err
		}
		at, ok := touched[id]
		if ok {
			row.Set(items.at(at))
		}
	}
	return nil
}

func (s *updateSink) Reset() {
	*s = updateSink{r: s.r, keys: s.keys, pairs: s.pairs, require: s.require, judge: s.judge}
}

func (s *updateSink) result() RowsUpdate {
	res := RowsUpdate{Changed: s.changed, Unchanged: s.unchanged, RelationRows: s.relations}
	if s.pairs != nil {
		res.Reached, res.Missing = s.match.reached(s.pairs.target), s.match.missed(s.pairs.target)
	}
	return res
}

// RowsUpdate is an UpdateResult as the core builds it, its rows untyped
// (typedUpdate).
type RowsUpdate struct {
	Changed      RowSlice
	Unchanged    RowSlice
	Missing      []Key
	RelationRows int64
	// Reached reports, for each key the target names, as the caller gave
	// them, whether it selected a row; nil for a filter's target.
	Reached []bool
	// Indexes are the rows' positions in an update batch; nil for an
	// update of one target.
	Indexes *UpdateIndexes
}

// UpdateIndexes are the positions of an update batch's result's rows among
// the batch's (quarry.UpdateIndexes).
type UpdateIndexes struct {
	Changed, Unchanged []int
}

// batchSink splits an update batch's rows, part by part
// (backend.BatchSink).
type batchSink struct {
	r     *Core
	parts []batchPart
	res   RowsUpdate
	// pairs are the batch's keys, at each one's position among the rows the
	// call gave, and match the rows they selected (Pair).
	pairs *keyPairs
	at    []int
	match keyMatch
	// judge refuses the rows of every part as they stand (Judge); nil for a
	// batch nothing judges.
	judge func(targets RowSlice) error
}

// batchPart is one part of a batch: its keys, its targets as they stood,
// and the rows it wrote.
type batchPart struct {
	keys    []Key
	targets RowSlice
	changed RowSlice
}

func (s *batchSink) Targets(keys []core.Key, rows backend.Rows) error {
	// A part reads at most its keys' rows, a chunk's (Limits.MaxParameters).
	items, err := s.r.scanRowsOver(rows, nil, len(keys))
	s.parts = append(s.parts, batchPart{keys: keys, targets: items})
	return err
}

// targets are the targets of every part, in order: a batch of one part's are
// that part's own.
func (s *batchSink) targets() RowSlice {
	if len(s.parts) == 1 {
		only := s.parts[0].targets
		return only
	}
	var all RowSlice
	for _, part := range s.parts {
		all.pushAll(part.targets)
		// The parts read the same columns of one table.
		all.rules = part.targets.rules
	}
	return all
}

// Pair pairs the batch's keys with the targets of every part, since two
// parts may name one row by two spellings of its key.
func (s *batchSink) Pair(compare backend.CompareTexts) error {
	targets := s.targets()
	keys, err := s.r.storedKeys(targets)
	if err != nil {
		return err
	}
	s.match, err = s.pairs.pair(keys, compare)
	return err
}

// Missed are the batch's keys that selected no row, by position, which is
// their rows' in the request (Core.newBatchSink).
func (s *batchSink) Missed() []int {
	missed := s.match.missing()
	return missed
}

// Check refuses a batch whose targets are not its keys' rows, one each, so a
// batch with a missing target writes nothing: ErrUpdateBatchTargets.
func (s *batchSink) Check() error {
	keys := s.pairs.target.Keys
	spelledTwice := slices.Index(s.match.again, true)
	if spelledTwice >= 0 {
		err := fmt.Errorf("quarry: %s: key %s names the row of another of the batch's keys: %w", s.r.Table, corevalue.KeyText(keys[spelledTwice]), ErrUpdateBatchTargets)
		return err
	}
	missing := s.match.missing()
	if len(missing) > 0 || s.match.doubled != unmatched {
		err := fmt.Errorf("quarry: %s: %w", s.r.Table, ErrUpdateBatchTargets)
		return err
	}
	return nil
}

// Judge refuses the targets of every part together, so no part is written
// when one of another is refused.
func (s *batchSink) Judge() error {
	if s.judge == nil {
		return nil
	}
	targets := s.targets()
	err := s.judge(targets)
	return err
}

func (s *batchSink) Changed(part int, rows backend.Rows) error {
	if part < 0 || part >= len(s.parts) {
		err := fmt.Errorf("quarry: %s: update batch part %d of %d", s.r.Table, part, len(s.parts))
		return err
	}
	// A part writes at most the targets it read.
	items, err := s.r.scanRowsOver(rows, nil, s.parts[part].targets.Len())
	s.parts[part].changed = items
	return err
}

func (s *batchSink) Reset() { *s = batchSink{r: s.r, pairs: s.pairs, at: s.at, judge: s.judge} }

// Split builds the result: as Changed the rows each part wrote, part by
// part, and as Unchanged the targets each part's writes left, each at the
// position of the batch row that named it.
func (s *batchSink) Split() error {
	positions, err := s.positions()
	if err != nil {
		return err
	}
	indexes := &UpdateIndexes{}
	res := RowsUpdate{Indexes: indexes}
	for _, part := range s.parts {
		var unchanged RowSlice
		unchanged, err = s.r.unchangedRows(part.changed, part.targets)
		if err != nil {
			return err
		}
		res.Changed.pushAll(part.changed)
		res.Unchanged.pushAll(unchanged)
	}
	indexes.Changed, err = s.r.positionsOf(res.Changed, positions)
	if err != nil {
		return err
	}
	indexes.Unchanged, err = s.r.positionsOf(res.Unchanged, positions)
	if err != nil {
		return err
	}
	s.res = res
	return nil
}

// positions are the positions, among the rows the call gave, of the batch
// rows that named the targets, by each target's own key (Core.rowKey): the
// database may hold it in another spelling than the batch's (keyPairs).
func (s *batchSink) positions() (map[string]int, error) {
	targets := s.targets()
	positions := make(map[string]int, targets.Len())
	for key, row := range s.match.row {
		if row == unmatched || s.match.again[key] {
			continue
		}
		id, err := s.r.rowKey(targets.at(row))
		if err != nil {
			return nil, err
		}
		positions[id] = s.at[key]
	}
	return positions, nil
}
