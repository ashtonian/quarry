package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// UpdatePlan is a patch compiled for its resource's provider (Update): the
// statements quarry.Resource.Update runs, in one transaction.
//
// Current or Lock, whichever the plan has, is its first statement: it
// locks the targets, and its rows decide them. Conflict and Owner are
// rendered for the keys of the rows it returned (Conflict, Owner) and
// reach no other row. Under READ COMMITTED each statement reads its own
// snapshot, so a row another transaction restores, or writes to match the
// target, after the first statement ran is not the update's: the
// statements that follow would otherwise lock it after rows of higher
// keys, outside the key order that keeps two updates from deadlocking,
// and write a row a judge (ReplacePlan.Judge) never saw.
type UpdatePlan struct {
	// Current, set when quarry.SkipUnchanged, a patch's precondition or a
	// judged replace guards Owner's UPDATE, selects every target row the
	// scope admits, as it stands, and locks it (filtersql.Dialect.RowLock):
	// Owner's WHERE without the change predicate and the patch's
	// precondition. It runs first, then Conflict, then Owner, in one
	// transaction: its lock holds every target while the others judge
	// them, so Owner and Current split one set of rows. The rows it
	// returns whose keys Owner's do not include are the ones the patch left
	// unchanged (quarry.UpdateResult.Unchanged); neither returning a row
	// means the target is not found. Nil when Owner returns every target
	// row.
	Current *Statement
	// Lock, set when Owner's UPDATE can write several target rows, or a
	// filter target is bounded (MaxRows), and no Current reads them first,
	// locks every target row the scope admits, in key order on a dialect
	// with row locks, and returns its key columns in key order: the keys
	// Owner is rendered for. It runs before Owner, in one transaction: an
	// UPDATE locks rows in the order its plan reads them, and two updates of
	// overlapping rows whose plans read them in opposite orders would each
	// hold a row the other waits for (40P01).
	Lock *Statement
	// Writes reports whether the plan changes anything: a column Owner
	// assigns, or a relation membership. False for an empty patch, whose
	// Owner is a scoped read.
	Writes bool
	// Assigns reports an Owner that is an UPDATE: the rows it returns are
	// the ones the update wrote (quarry.UpdateResult.Changed). An Owner
	// that is a SELECT, of a patch that changes relations alone or nothing,
	// returns the targets as they stand, unchanged unless Relations moves
	// their memberships (Touch).
	Assigns bool
	// MaxRows is the most rows a quarry.ByFilter target may hold
	// (quarry.Limits), zero for a target of keys, which Update bounds
	// itself. Current or Lock, whichever the plan has, and an Owner that is
	// a SELECT read at most one row more: a caller that runs the plan
	// refuses the update when one reads more than MaxRows, before Owner
	// writes, and rolls back.
	MaxRows int
	// Stale, set when the update expects something of its row
	// (quarry.Expect, quarry.ExpectVersion), reads the row's key whatever the
	// row holds. Run it, in the same transaction, when the first statement
	// that reaches the row, Current or a plan without it Owner, returned
	// none: a row it returns is the update's failure (StaleError), and no row
	// is a target the scope does not reach. Describe leaves it out, since an
	// update whose row holds what it expects never runs it.
	Stale *Statement

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.UpdatePlan
}

// updatePlan is e as a caller reads it.
func updatePlan(e *engine.UpdatePlan) *UpdatePlan {
	if e == nil {
		return nil
	}
	p := &UpdatePlan{
		Current: (*Statement)(e.Current),
		Lock:    (*Statement)(e.Lock),
		Writes:  e.Writes,
		Assigns: e.Assigns,
		MaxRows: e.MaxRows,
		Stale:   (*Statement)(e.Stale),
		inner:   e,
	}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now. It is nil for a nil p.
func (p *UpdatePlan) enginePlan() *engine.UpdatePlan {
	if p == nil {
		return nil
	}
	e := &engine.UpdatePlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	e.Current = (*engine.Statement)(p.Current)
	e.Lock = (*engine.Statement)(p.Lock)
	e.Writes = p.Writes
	e.Assigns = p.Assigns
	e.MaxRows = p.MaxRows
	e.Stale = (*engine.Statement)(p.Stale)
	return e
}

// Describe describes the update's stages in the order
// quarry.Resource.Update runs them: current or lock, whichever the plan
// has, conflict when it has it, then owner; then, for a patch that changes
// relations, relations, touch when the update stamps or counts the rows it
// writes (quarry.UpdatedAt, quarry.VersionColumn, a call's quarry.Stamp or
// quarry.Increment), and reread for a resource with computed columns.
// Conflict and owner are compiled once the first statement's rows are
// known when the plan has one, and the last three once Owner's are, so
// each of those is described without parameters, once however many
// statements it runs.
func (p *UpdatePlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// Owner is the statement that returns the target rows' Columns as the
// update leaves them: an UPDATE … RETURNING when the patch writes a
// column; a SELECT that locks the rows (filtersql.Dialect.RowLock) when it
// changes relations alone; a plain SELECT — a scoped read — when it
// changes nothing. It matches only rows the scope admits. Under
// quarry.SkipUnchanged the UPDATE returns only the rows it changed. It
// runs before the relation statements, so a computed column
// (quarry.ReadExpr) over a relation's pairs reads them as they were;
// quarry.Resource.Update reads the rows again once the pairs have changed.
//
// locked are the keys (quarry.Table.Key) of the rows the plan's first
// statement returned, Current's or Lock's, and Owner reaches those rows
// alone; nil when none returned a row, as the update then writes nothing.
// A plan with neither takes no keys and refuses them.
func (p *UpdatePlan) Owner(locked []quarry.Key) (*Statement, error) {
	owner, err := p.enginePlan().Owner(locked)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(owner)
	return converted, nil
}

// Conflict, set when the patch writes members of a JSON document (an add,
// replace or remove below a field) or merges an object whose whole write is
// refused where the document holds none, selects the position of the first
// precondition (patch.Precondition) a row of locked, Current's rows, fails:
// a member a replace or a remove names that is missing, an object an add
// sets a member of that is not there, or an object a merge needs that is
// not there. It returns at most one row; a row is the update's failure,
// ConflictError of the position it returns, whatever Owner, whose WHERE
// holds the same preconditions, did, so the caller rolls back. Nil without
// such an operation or without locked rows.
func (p *UpdatePlan) Conflict(locked []quarry.Key) (*Statement, error) {
	conflict, err := p.enginePlan().Conflict(locked)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(conflict)
	return converted, nil
}

// ConflictError is the update's failure where Conflict returned unmet: the
// E2077 of the operation whose precondition the row fails, with its Index,
// as quarry.Resource.Update reports it.
func (p *UpdatePlan) ConflictError(unmet int64) error {
	err := p.enginePlan().ConflictError(unmet)
	return err
}

// StaleError is the update's failure where Stale returned a row: E2094, as
// quarry.Resource.Update reports it. Nil for a plan without Stale.
func (p *UpdatePlan) StaleError() error {
	err := p.enginePlan().StaleError()
	return err
}

// HasConflict reports whether the plan judges a patch of document members
// (Conflict).
func (p *UpdatePlan) HasConflict() bool {
	hasConflict := p.enginePlan().HasConflict()
	return hasConflict
}

// HasRelations reports whether the patch changes relation memberships,
// which quarry.Resource.Update changes after Owner, in the same
// transaction (Relations).
func (p *UpdatePlan) HasRelations() bool {
	hasRelations := p.enginePlan().HasRelations()
	return hasRelations
}

// Relations are the statements that change the patch's relation
// memberships of owners, run after Owner in its transaction. owners are
// the keys (quarry.Table.Key) of the rows Owner returned and, when the
// plan has Current, of the rows Current returned that Owner did not,
// changed then unchanged: never the requested keys, which may name a row
// the scope does not admit. Each statement's affected rows are the
// junction rows it deleted or inserted (quarry.UpdateResult.RelationRows).
// None when the patch changes no relation (HasRelations) or there are no
// owners.
//
// An unchanged row whose memberships moved was written after all
// (quarry.UpdateResult.Changed), and Touch writes it. Affected rows say
// so for a statement of one owner alone, so a caller that needs to tell
// renders each unchanged row's statements apart. quarry.Resource.Update
// renders one set for every owner, which returns each pair's where some of
// several are unchanged.
func (p *UpdatePlan) Relations(owners []quarry.Key) ([]Statement, error) {
	relations, err := p.enginePlan().Relations(owners)
	if err != nil {
		return nil, err
	}
	converted := statements(relations)
	return converted, nil
}

// Touch is the statement that writes owners, RETURNING Columns, run once
// Relations has: owners are the keys of the unchanged rows whose
// memberships Relations moved, which the update changed after all
// (quarry.UpdateResult.Changed). A membership is part of the row a read
// answers, so its change writes the row as a write of its columns does:
// the quarry.UpdatedAt stamp past the row's own, the version one up, and
// the call's stamps and increments. Nil when the update stamps and counts
// nothing, or there are no owners: the rows are changed all the same, as
// Owner or Current returned them.
func (p *UpdatePlan) Touch(owners []quarry.Key) (*Statement, error) {
	touch, err := p.enginePlan().Touch(owners)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(touch)
	return converted, nil
}

// Reread is the statement that reads the rows of owners again once
// Relations and Touch have run, as Columns, its rows replacing the ones
// Owner, Current and Touch returned, in no particular order: a computed
// column (quarry.ReadExpr) may read the pairs Relations changed, which
// Owner read before. Read the changed rows and the unchanged apart, to
// keep them apart. The rows are held to the update's tenant alone: Owner
// has decided which rows the update writes. Nil when the patch changes no
// relation, the resource computes no column, or there are no owners.
func (p *UpdatePlan) Reread(owners []quarry.Key) (*Statement, error) {
	reread, err := p.enginePlan().Reread(owners)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(reread)
	return converted, nil
}

// Update compiles a patch into the statement that applies it to target under
// scope s: the patch's SET clause, then a WHERE of the floor a list in s
// reads (the tenant, live rows only, s.Policy) and the target, then
// RETURNING the resource's Columns; quarry.SkipUnchanged also ANDs the
// patch's change predicate into the WHERE. A patch that writes members of a
// JSON document ANDs in the precondition RFC 6902 sets those operations as
// well, and is planned with Current and Conflict, so a target row it does
// not apply to fails the update, as quarry.Resource.ApplyValidatedPatch
// fails it, rather than being skipped. A tenant-scoped resource needs
// s.Tenant (quarry.ErrTenantRequired), which every tenant column it reaches
// must hold (quarry.ErrTenantInvalid), and one that declares neither
// quarry.TenantColumn nor quarry.Global refuses it
// (quarry.ErrTenantUnbound); a patch or a quarry.ByFilter filter the
// resource did not parse is quarry.ErrForeign; a zero quarry.Target is
// quarry.ErrNoTarget, and a key the key columns cannot hold
// quarry.ErrKeyInvalid; Governance or IncludeDeleted is
// quarry.ErrWriteScope. quarry.Resource.Update runs the plan; the SQL is the
// provider's dialect's, typed as List's is by the catalog the provider's
// checks have read, and refused as List is with quarry.ErrCatalogUnchecked
// on CockroachDB before quarry.Provider.Check has read the resource's
// tables.
func Update(table *quarry.Table, p patch.Input, target quarry.Target, s quarry.Scope, opts ...quarry.UpdateOption) (*UpdatePlan, error) {
	inner, err := engine.Of(table).BuildUpdate(p, target, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := updatePlan(inner)
	return plan, nil
}

// Restore compiles a restore of target under scope s as
// quarry.Resource.Restore runs it: the update that clears the deleted
// column of the target's rows, deleted or not, stamps quarry.UpdatedAt and
// counts the version, guarded by its change predicate, so a live row is
// read (UpdatePlan.Current) and left unchanged. Its refusals are
// quarry.Resource.Restore's.
func Restore(table *quarry.Table, target quarry.Target, s quarry.Scope, opts ...quarry.UpdateOption) (*UpdatePlan, error) {
	inner, err := engine.Of(table).BuildRestore(target, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := updatePlan(inner)
	return plan, nil
}

// UpdateBatchPlan is a batch of row updates compiled for its resource's
// provider (UpdateBatch): the statements quarry.Resource.UpdateBatch runs,
// in one transaction, every chunk's Current read and checked before any of
// Owners.
type UpdateBatchPlan struct {
	Chunks []UpdateBatchChunk
	Owners []UpdateBatchOwner

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.UpdateBatchPlan
}

// UpdateBatchOwner is one write of the rows with keys Keys: those whose patches
// assign the same columns, or one row. It returns the rows it changed; a row it
// does not return stands as Current read it. A row whose patch assigns nothing
// is in none.
type UpdateBatchOwner struct {
	Keys []quarry.Key
	Statement
}

// UpdateBatchChunk is one read of the rows with keys Keys as they stand, which
// locks them in key order.
type UpdateBatchChunk struct {
	Keys    []quarry.Key
	Current Statement
	// Stale reads the keys of the chunk's rows that expect something
	// (quarry.RowUpdate.Expect), whatever they hold; nil when none does. Run
	// it when Current misses such a row: a key it returns that Current did not
	// is a row that holds something else, and one it does not return is a key
	// the scope does not reach.
	Stale *Statement
}

// updateBatchPlan is e as a caller reads it.
func updateBatchPlan(e *engine.UpdateBatchPlan) *UpdateBatchPlan {
	if e == nil {
		return nil
	}
	var chunks []UpdateBatchChunk
	if e.Chunks != nil {
		chunks = make([]UpdateBatchChunk, len(e.Chunks))
	}
	for i, chunk := range e.Chunks {
		chunks[i] = UpdateBatchChunk{Keys: chunk.Keys, Current: Statement(chunk.Current), Stale: (*Statement)(chunk.Stale)}
	}
	var owners []UpdateBatchOwner
	if e.Owners != nil {
		owners = make([]UpdateBatchOwner, len(e.Owners))
	}
	for i, owner := range e.Owners {
		owners[i] = UpdateBatchOwner{Keys: owner.Keys, Statement: Statement(owner.Statement)}
	}
	p := &UpdateBatchPlan{Chunks: chunks, Owners: owners, inner: e}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now. It is nil for a nil p.
func (p *UpdateBatchPlan) enginePlan() *engine.UpdateBatchPlan {
	if p == nil {
		return nil
	}
	e := &engine.UpdateBatchPlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	var chunks []engine.UpdateBatchChunk
	if p.Chunks != nil {
		chunks = make([]engine.UpdateBatchChunk, len(p.Chunks))
	}
	for i, chunk := range p.Chunks {
		chunks[i] = engine.UpdateBatchChunk{Keys: chunk.Keys, Current: engine.Statement(chunk.Current), Stale: (*engine.Statement)(chunk.Stale)}
	}
	var owners []engine.UpdateBatchOwner
	if p.Owners != nil {
		owners = make([]engine.UpdateBatchOwner, len(p.Owners))
	}
	for i, owner := range p.Owners {
		owners[i] = engine.UpdateBatchOwner{Keys: owner.Keys, Statement: engine.Statement(owner.Statement)}
	}
	e.Chunks, e.Owners = chunks, owners
	return e
}

// Describe describes the batch's stages in the order
// quarry.Resource.UpdateBatch runs them: every chunk's current, then every
// owner.
func (p *UpdateBatchPlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// UpdateBatch compiles distinct column patches through the same typed
// expressions, tenant and live floors, options and catalog as Update. A
// batch of more rows than its MaxRows (quarry.Limits) is
// quarry.ErrTooManyRows; a row's patch the resource did not parse is
// quarry.ErrForeign, and a row key the key column cannot hold
// quarry.ErrKeyInvalid; relation changes and identity-column writes fail
// before a plan is returned. Each statement binds at most the batch's
// MaxParameters, the dialect's budget when zero.
// quarry.Resource.UpdateBatch runs the plan.
func UpdateBatch(table *quarry.Table, rows []quarry.RowUpdate, s quarry.Scope, opts ...quarry.UpdateOption) (*UpdateBatchPlan, error) {
	var updates []engine.RowUpdate
	if rows != nil {
		updates = make([]engine.RowUpdate, len(rows))
	}
	for i, row := range rows {
		updates[i] = engine.RowUpdate(row)
	}
	inner, err := engine.Of(table).BuildUpdateBatch(updates, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := updateBatchPlan(inner)
	return plan, nil
}
