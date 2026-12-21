package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// DeletePlan is a delete compiled for its resource's provider (Delete): a
// soft delete's update, or a hard delete's statements, which
// quarry.Resource.Delete runs in one transaction.
type DeletePlan struct {
	// Soft is the update a soft delete runs: the deleted column and
	// quarry.UpdatedAt stamped, the version counted. Nil for a hard delete.
	Soft *UpdatePlan
	// Lock, set for a hard delete of a filter target, or of several rows
	// or of rows with pairs on a dialect with row locks, locks the target's
	// rows, in key order on such a dialect, and returns their key columns
	// in key order, at most MaxRows+1 rows of a filter target's: a caller
	// that runs the plan refuses the delete when it reads more, before
	// anything is deleted. Pairs and Owner are rendered for the keys it
	// returned and reach no other row, as an update's statements reach
	// the rows its first statement locked (UpdatePlan).
	Lock *Statement
	// MaxRows is the most rows a quarry.ByFilter target may hold
	// (quarry.Limits), zero for a target of keys.
	MaxRows int

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.DeletePlan
}

// deletePlan is e as a caller reads it.
func deletePlan(e *engine.DeletePlan) *DeletePlan {
	if e == nil {
		return nil
	}
	p := &DeletePlan{
		Soft:    updatePlan(e.Soft),
		Lock:    (*Statement)(e.Lock),
		MaxRows: e.MaxRows,
		inner:   e,
	}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now. It is nil for a nil p.
func (p *DeletePlan) enginePlan() *engine.DeletePlan {
	if p == nil {
		return nil
	}
	e := &engine.DeletePlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	e.Soft = p.Soft.enginePlan()
	e.Lock = (*engine.Statement)(p.Lock)
	e.MaxRows = p.MaxRows
	return e
}

// Describe describes the delete's stages in the order
// quarry.Resource.Delete runs them: a soft delete's, its update's under
// observe.OperationDelete; a hard delete's, the lock, each relation's
// pairs, then the delete, the last two described without parameters when
// the plan has a lock, since they are compiled once its rows are known.
func (p *DeletePlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// Pairs remove the pairs of the rows Owner deletes, a statement per
// many-to-many relation declared quarry.Writable, each counted into
// quarry.DeleteResult.RelationRows; they run before Owner. locked are the
// keys (quarry.Table.Key) of the rows Lock returned, when the plan has
// it; nil when it returned none, as the delete then removes nothing. A
// plan without Lock takes no keys and refuses them.
func (p *DeletePlan) Pairs(locked []quarry.Key) ([]Statement, error) {
	pairs, err := p.enginePlan().Pairs(locked)
	if err != nil {
		return nil, err
	}
	converted := statements(pairs)
	return converted, nil
}

// Owner deletes the target's rows, RETURNING the resource's Columns as
// they stood; a hard delete that removes pairs deletes only the rows that
// hold none once Pairs ran. locked are as Pairs takes them: nil when Lock
// returned no row. Nil for a soft delete, whose statements are Soft's.
func (p *DeletePlan) Owner(locked []quarry.Key) (*Statement, error) {
	owner, err := p.enginePlan().Owner(locked)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(owner)
	return converted, nil
}

// Delete compiles a delete of target under scope s as
// quarry.Resource.Delete runs it: on a resource with a deleted column and
// without quarry.Hard, the update that soft-deletes the target's live rows
// (DeletePlan.Soft); otherwise the statements that remove the target's
// rows and their pairs, under the floor a list in s reads (the tenant,
// live rows unless s.IncludeDeleted, s.Policy). Its refusals are
// quarry.Resource.Delete's.
func Delete(table *quarry.Table, target quarry.Target, s quarry.Scope, opts ...quarry.DeleteOption) (*DeletePlan, error) {
	inner, err := engine.Of(table).BuildDelete(target, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := deletePlan(inner)
	return plan, nil
}
