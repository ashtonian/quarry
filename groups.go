package quarry

import (
	"context"
	"iter"

	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// Groups writes the rows a filter matches a bounded group at a time, for a
// target that may match more rows than one write takes (Limits.MaxRows).
//
// It is not atomic. Each group is a write of its own, in a transaction of its
// own: a failure leaves the groups before it written, and a reader sees some
// groups written and others not. A write that must be whole is one Update,
// Delete or Restore under a bound that holds it. On a resource scoped to a
// transaction (In), each group is under a savepoint of it, and all of them are
// kept or lost with it.
//
// The rows are ranged over as they are written:
//
//	var last quarry.Key
//	for group, err := range leases.Groups().After(last).Delete(ctx, target, scope) {
//		if err != nil {
//			return err // the groups before are deleted: start again after last
//		}
//		last = group.Last
//	}
//
// An error is the last value of the range, and leaving the range stops the walk
// before its next group. A group whose error is ErrCommitUnknown may have been
// written.
//
// # The walk
//
//   - It goes through the target's rows in key order. A group is the next
//     Limits.MaxRows rows (WithLimits; fewer where Limits.MaxPairs bounds a
//     patch of memberships).
//   - It goes on after a group's last key whatever the write did to its rows, so
//     it visits no row twice and ends though every row still matches.
//   - A row is written only if it still matches the filter, and the scope admits
//     it, once its group's write has locked it.
//   - A row that starts to match behind the walk is not visited.
//
// # Scope and options
//
// The scope, the policy and the options apply to each group as to one write of
// ByFilter: time is read again for each, Judge is handed each group's rows, and
// RequireAll, which holds keys the caller named, refuses nothing. A target of
// keys is refused.
type Groups[T any] struct {
	table *Table
	after Key
}

// Groups is r's writes of a filter's rows in bounded groups.
func (r *Resource[T]) Groups() *Groups[T] {
	groups := &Groups[T]{table: r.table}
	return groups
}

// After is g starting past the row with key, whether the row is there or
// not: the Last of the last group a walk reported, so the walk goes on where
// it stopped. A nil key starts at the first row.
func (g *Groups[T]) After(key Key) *Groups[T] {
	started := &Groups[T]{table: g.table, after: key}
	return started
}

// UpdateGroup is what an update of one group wrote.
type UpdateGroup[T any] struct {
	// UpdateResult is the group's, as Update reports one write.
	UpdateResult[T]
	// Last is the key of the last row the group read, where the next group
	// starts (Groups.After).
	Last Key
}

// DeleteGroup is what a delete of one group deleted.
type DeleteGroup[T any] struct {
	// DeleteResult is the group's, as Delete reports one write. Nothing is
	// Missing, since a filter names no key.
	DeleteResult[T]
	// Last is the key of the last row the group read, where the next group
	// starts (Groups.After).
	Last Key
}

// Update applies p to target's rows a group at a time, each group as
// Resource.Update applies it to a target.
func (g *Groups[T]) Update(ctx context.Context, p patch.Input, target Target, s Scope, opts ...UpdateOption) iter.Seq2[UpdateGroup[T], error] {
	walk := engine.Of(g.table).Core.UpdateGroups(ctx, p, target, g.after, engine.Scope(s), opts)
	groups := updateGroups[T](walk)
	return groups
}

// Restore brings target's soft-deleted rows back a group at a time, each
// group as Resource.Restore restores a target. Its groups hold the live rows
// the filter matches too, which are Unchanged: a filter that names the
// deleted rows alone walks fewer.
func (g *Groups[T]) Restore(ctx context.Context, target Target, s Scope, opts ...UpdateOption) iter.Seq2[UpdateGroup[T], error] {
	walk := engine.Of(g.table).Core.RestoreGroups(ctx, target, g.after, engine.Scope(s), opts)
	groups := updateGroups[T](walk)
	return groups
}

// Delete deletes target's rows a group at a time, soft or Hard, each group
// as Resource.Delete deletes a target.
func (g *Groups[T]) Delete(ctx context.Context, target Target, s Scope, opts ...DeleteOption) iter.Seq2[DeleteGroup[T], error] {
	walk := engine.Of(g.table).Core.DeleteGroups(ctx, target, g.after, engine.Scope(s), opts)
	groups := func(yield func(DeleteGroup[T], error) bool) {
		for deleted, err := range walk {
			group := DeleteGroup[T]{DeleteResult: typedDelete[T](deleted.Result), Last: deleted.Last}
			if !yield(group, err) {
				return
			}
		}
	}
	return groups
}

// updateGroups is walk, an update's or a restore's, with its rows typed.
func updateGroups[T any](walk iter.Seq2[engine.WrittenGroup[engine.RowsUpdate], error]) iter.Seq2[UpdateGroup[T], error] {
	groups := func(yield func(UpdateGroup[T], error) bool) {
		for updated, err := range walk {
			group := UpdateGroup[T]{UpdateResult: typedUpdate[T](updated.Result), Last: updated.Last}
			if !yield(group, err) {
				return
			}
		}
	}
	return groups
}
