package engine

import (
	"context"
	"fmt"
	"iter"
	"slices"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/patch"
)

// groupWalk names the rows a filter's target selects in groups, in key
// order: each group's keys are read first (keysAfter), and the write of the
// group is held to them and to the filter, which the row may have left since.
// The next group starts after the last key read, whatever the write left in
// the filter, so a walk ends and visits no row twice.
type groupWalk struct {
	r      *Core
	target Target
	scope  Scope
	// size is the most rows of a group: the bound of one write of the target.
	size int
	// after is the last key read, or the key the walk starts after; nil
	// before the first row.
	after Key
	// more reports whether rows follow the last group read.
	more bool
}

// WrittenGroup is one group of a walk: its write's result, its rows untyped,
// and the key of the last row the group read.
type WrittenGroup[R any] struct {
	Result R
	Last   Key
}

// UpdateGroups is quarry.Groups.Update's walk.
func (r *Core) UpdateGroups(ctx context.Context, p patch.Input, target Target, after Key, s Scope, opts []UpdateOption) iter.Seq2[WrittenGroup[RowsUpdate], error] {
	bound := func() (int, error) {
		req, _, err := r.composeUpdate(p, target, s, newUpdateConfig(opts), r.Cfg.Now())
		if err != nil {
			return 0, err
		}
		size, err := r.updateBound(req)
		return size, err
	}
	write := func(group Target) (RowsUpdate, error) {
		updated, err := r.Update(ctx, p, group, s, opts)
		return updated, err
	}
	groups := inGroups(ctx, r, target, after, s, bound, write)
	return groups
}

// DeleteGroups is quarry.Groups.Delete's walk, as UpdateGroups is Update's.
func (r *Core) DeleteGroups(ctx context.Context, target Target, after Key, s Scope, opts []DeleteOption) iter.Seq2[WrittenGroup[RowsDelete], error] {
	bound := func() (int, error) {
		composed, err := r.composeDelete(target, s, newDeleteConfig(opts))
		if err != nil {
			return 0, err
		}
		if composed.hard != nil {
			return composed.hard.MaxRows, nil
		}
		size, err := r.updateBound(*composed.soft)
		return size, err
	}
	write := func(group Target) (RowsDelete, error) {
		deleted, err := r.Delete(ctx, group, s, opts)
		return deleted, err
	}
	groups := inGroups(ctx, r, target, after, s, bound, write)
	return groups
}

// RestoreGroups is quarry.Groups.Restore's walk, as UpdateGroups is
// Update's. A restore reaches rows deleted or not, so its groups are read
// so.
func (r *Core) RestoreGroups(ctx context.Context, target Target, after Key, s Scope, opts []UpdateOption) iter.Seq2[WrittenGroup[RowsUpdate], error] {
	bound := func() (int, error) {
		req, _, err := r.composeRestore(target, s, newUpdateConfig(opts))
		if err != nil {
			return 0, err
		}
		size, err := r.updateBound(req)
		return size, err
	}
	write := func(group Target) (RowsUpdate, error) {
		restored, err := r.Restore(ctx, group, s, opts)
		return restored, err
	}
	reads := s
	reads.IncludeDeleted = true
	groups := inGroups(ctx, r, target, after, reads, bound, write)
	return groups
}

// updateBound is the most rows req, an update of a filter's target, may
// reach: MaxRows, or fewer where MaxPairs bounds them
// (backend.UpdateRequest.PairBound).
func (r *Core) updateBound(req backend.UpdateRequest) (int, error) {
	compiled, err := sqlplan.CompileUpdate(r.dialect, req)
	if err != nil {
		return 0, err
	}
	return compiled.MaxRows, nil
}

// inGroups writes the rows of target, a filter's, in groups that start after
// after, reading each group's keys under reads, and yields each write's
// result as it completes. bound composes the whole write, which refuses what
// one write of target refuses before anything is read, and returns the most
// rows it reaches. The walk ends at the first failure, which it yields.
func inGroups[R any](ctx context.Context, r *Core, target Target, after Key, reads Scope, bound func() (int, error), write func(Target) (R, error)) iter.Seq2[WrittenGroup[R], error] {
	groups := func(yield func(WrittenGroup[R], error) bool) {
		var none WrittenGroup[R]
		walk, err := r.newGroupWalk(ctx, target, after, reads, bound)
		if err != nil {
			yield(none, err)
			return
		}
		for walk.more {
			var group Target
			group, err = walk.next(ctx)
			if err != nil {
				yield(none, err)
				return
			}
			if len(group.keys) == 0 {
				return
			}
			var written R
			written, err = write(group)
			if err != nil {
				yield(none, err)
				return
			}
			if !yield(WrittenGroup[R]{Result: written, Last: walk.after}, nil) {
				return
			}
		}
	}
	return groups
}

// newGroupWalk is the walk of target's rows after after, in groups of the
// bound of its write.
func (r *Core) newGroupWalk(ctx context.Context, target Target, after Key, reads Scope, bound func() (int, error)) (*groupWalk, error) {
	err := r.ready(ctx, reads)
	if err != nil {
		return nil, err
	}
	if len(target.keys) > 0 {
		err = fmt.Errorf("quarry: %s: groups walk the rows of a filter, and the target names keys: write them without groups", r.Table)
		return nil, err
	}
	size, err := bound()
	if err != nil {
		return nil, err
	}
	walk := &groupWalk{r: r, target: target, scope: reads, size: size, more: true}
	if len(after) == 0 {
		return walk, nil
	}
	start, err := r.keyTarget([]Key{after}, "the key groups start after")
	if err != nil {
		return nil, err
	}
	walk.after = start.Keys[0]
	return walk, nil
}

// next is the target of the walk's next group, no keys at its end.
func (w *groupWalk) next(ctx context.Context) (Target, error) {
	keys, err := w.r.keysAfter(ctx, w.target.filter, w.after, w.size, w.scope)
	if err != nil {
		return Target{}, err
	}
	w.more = len(keys) > w.size
	if w.more {
		keys = keys[:w.size]
	}
	if len(keys) > 0 {
		w.after = keys[len(keys)-1]
	}
	group := Target{keys: keys, filter: w.target.filter}
	return group, nil
}

// keysAfter reads the keys of the rows under s that f matches past the row of
// key after, in key order: up to size of them, and one more where rows
// follow, as a list reads its page. It reads on the writer, since a row a
// reader is yet to hold would be one the walk passed over.
func (r *Core) keysAfter(ctx context.Context, f *filter.ParsedFilter, after Key, size int, s Scope) ([]Key, error) {
	// A sort of no field orders by the key alone, where a nil one is the
	// resource's default sort.
	req := &ListRequest{filter: f, sort: &filter.SortResult{}, pageSize: size, now: r.Cfg.Now(), schema: r.FilterSchema}
	list, err := r.composeList(req, s)
	if err != nil {
		return nil, err
	}
	if after != nil {
		list.List, err = r.startAfter(list.List, after)
		if err != nil {
			return nil, err
		}
	}
	list.Columns = r.maskColumns(nil, list.List.Plan())
	sink := &keySink{r: r, columns: list.Columns, capacity: r.pageCapacity(size)}
	err = r.exec.List(ctx, list, sink)
	if err != nil {
		return nil, err
	}
	keys, err := r.storedKeys(sink.rows)
	return keys, err
}

// startAfter is list, one ordered by the key alone, from the row past key's.
func (r *Core) startAfter(list *filtersql.ComposedList, key Key) (*filtersql.ComposedList, error) {
	plan := list.Plan()
	token, err := plan.Token(false, func(column string) (any, error) {
		at := slices.Index(r.PK, column)
		if at < 0 {
			err := fmt.Errorf("quarry: %s: %s is not a key column", r.Table, column)
			return nil, err
		}
		value := key[at]
		return value, nil
	})
	if err != nil {
		return nil, err
	}
	started, err := list.After(token)
	return started, err
}

// keySink keeps the key columns of the rows a walk's group reads
// (backend.ListSink). It mints no cursor, so no key is too long for one.
type keySink struct {
	existsSink
	r        *Core
	columns  []string
	capacity int
	rows     RowSlice
}

func (s *keySink) Page(rows backend.Rows) error {
	scanned, err := s.r.scanRowsOver(rows, s.columns, s.capacity)
	s.rows = scanned
	return err
}

func (s *keySink) Reset() { s.rows = RowSlice{} }
