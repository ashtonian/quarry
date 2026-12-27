package quarryplan

import (
	"context"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// ReplacePlan is a replace compiled for its resource's provider (Replace):
// the update quarry.Resource.Replace runs, described under
// observe.OperationReplace, and the judgment of the members its body named
// that it does not write (Judge).
type ReplacePlan[T any] struct {
	*UpdatePlan
	core *engine.Core
	held []engine.HeldMember
}

// Judges reports whether the replace's body named members it does not
// write, which Judge compares with the row as it stands: the plan then has
// Current, unless Owner writes no column (Assigns), when Owner's SELECT
// reads and locks the row Judge compares.
func (p *ReplacePlan[T]) Judges() bool {
	judges := len(p.held) > 0
	return judges
}

// Judge refuses the replace when a member its body named that it does not
// write differs from the stored value of targets, the row as it stands
// under its lock, and is not the replace's own spelling of the key: E2092,
// or E2064 for a null that would clear a value no patch may clear, naming
// the first in member order, and nothing is to be written. Call it with the
// rows Current returned, before Owner runs, or for a plan without Current
// with the rows Owner returned, before Relations; then roll back on its
// error. A plan that judges nothing (Judges) passes every row.
func (p *ReplacePlan[T]) Judge(targets []T) error {
	err := p.core.JudgeHeld(p.held, engine.RowsOf(targets))
	return err
}

// Replace compiles a replace of req over the row of key under scope s
// into the plan quarry.Resource.Replace runs, composed as it composes it,
// with opts and ctx passed to the quarry.DefaultFunc calls of the members
// it resets. Run it in one transaction: Current, Lock and Conflict when
// the plan has them, then Judge of the rows Current returned, then Owner,
// then, for the keys of the rows Owner and Current returned, Relations,
// Touch and Reread (UpdatePlan); a plan without Current judges Owner's
// rows before Relations. Neither Current nor Owner returning a row is
// quarry.ErrNotFound: a replace never creates one. The SQL is the
// provider's dialect's, typed as List's is by the catalog the provider's
// checks have read.
func Replace[T any](ctx context.Context, res *quarry.Resource[T], req *quarry.ReplaceRequest, key quarry.Key, s quarry.Scope, opts ...quarry.UpdateOption) (*ReplacePlan[T], error) {
	c := engine.Of(res.Table()).Core
	inner := (*engine.ReplaceRequest)(req)
	update, err := c.BuildReplace(ctx, inner, key, engine.Scope(s), opts)
	if err != nil {
		return nil, err
	}
	held, err := c.HeldMembers(inner, engine.Key(key))
	if err != nil {
		return nil, err
	}
	plan := &ReplacePlan[T]{UpdatePlan: updatePlan(update), core: c, held: held}
	return plan, nil
}
