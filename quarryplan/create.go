package quarryplan

import (
	"context"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// CreatePlan is a create compiled for its resource's provider (Create):
// the statements quarry.Resource.Create runs, in one transaction.
type CreatePlan struct {
	// Inserts are the INSERT … RETURNING statements of the rows, in the
	// create's order, each returning the resource's Columns of the rows
	// from First, Rows of them. Run them in order.
	Inserts []CreateChunk

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.CreatePlan
}

// CreateChunk is one INSERT of a create's rows: the rows from First, Rows
// of them.
type CreateChunk struct {
	First, Rows int
	Statement
}

// createPlan is e as a caller reads it.
func createPlan(e *engine.CreatePlan) *CreatePlan {
	if e == nil {
		return nil
	}
	var inserts []CreateChunk
	if e.Inserts != nil {
		inserts = make([]CreateChunk, len(e.Inserts))
	}
	for i, chunk := range e.Inserts {
		inserts[i] = CreateChunk{First: chunk.First, Rows: chunk.Rows, Statement: Statement(chunk.Statement)}
	}
	p := &CreatePlan{Inserts: inserts, inner: e}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now. It is nil for a nil p.
func (p *CreatePlan) enginePlan() *engine.CreatePlan {
	if p == nil {
		return nil
	}
	e := &engine.CreatePlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	var inserts []engine.CreateChunk
	if p.Inserts != nil {
		inserts = make([]engine.CreateChunk, len(p.Inserts))
	}
	for i, chunk := range p.Inserts {
		inserts[i] = engine.CreateChunk{First: chunk.First, Rows: chunk.Rows, Statement: engine.Statement(chunk.Statement)}
	}
	e.Inserts = inserts
	return e
}

// Describe describes the create's stages in the order
// quarry.Resource.Create runs them: every chunk's insert, then, when its
// rows name targets, the relations, then the reread, under a policy
// (Admits) or for a resource with computed columns whose rows the create
// wrote pairs of.
func (p *CreatePlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// HasRelations reports whether the plan writes pairs of a many-to-many
// relation once its rows are inserted (Relations).
func (p *CreatePlan) HasRelations() bool {
	hasRelations := p.enginePlan().HasRelations()
	return hasRelations
}

// Admits reports whether the plan's scope holds a policy, which every row
// must pass: Reread then reads the rows back under it, and a row it does
// not return must refuse the create (E2085) and roll it back.
func (p *CreatePlan) Admits() bool {
	admits := p.enginePlan().Admits()
	return admits
}

// Relations are the statements that write the pairs of the plan's rows,
// run after Inserts in their transaction: owners are the inserted rows'
// keys, in the create's order, as Inserts returned them, which a
// database-filled key (quarry.DatabaseKeys) is known by only then. One
// statement per relation whose rows name a target.
func (p *CreatePlan) Relations(owners []quarry.Key) ([]Statement, error) {
	relations, err := p.enginePlan().Relations(owners)
	if err != nil {
		return nil, err
	}
	converted := statements(relations)
	return converted, nil
}

// Reread is the statement that reads the rows with keys owners again once
// Relations has run. When the plan Admits, it selects the rows the scope's
// floor and policy pass, and a row it does not return is one the policy
// refuses. Otherwise it reads them for a resource whose computed columns
// (quarry.ReadExpr) may read the pairs, and is nil when the plan writes no
// pairs or the resource computes no column.
func (p *CreatePlan) Reread(owners []quarry.Key) (*Statement, error) {
	reread, err := p.enginePlan().Reread(owners)
	if err != nil {
		return nil, err
	}
	converted := (*Statement)(reread)
	return converted, nil
}

// Create compiles a create of rows under scope s for the resource's
// provider, composed as quarry.Resource.Create composes it, ctx passed to
// the resource's quarry.KeyGenerator and quarry.DefaultFunc calls:
// Inserts, then Relations for the inserted rows' keys, then Reread, which
// under a policy (Admits) must return every row. The SQL is the provider's
// dialect's, typed as List's is by the catalog the provider's checks have
// read.
func Create(ctx context.Context, table *quarry.Table, rows []*quarry.CreateRequest, s quarry.Scope, opts ...quarry.CreateOption) (*CreatePlan, error) {
	var reqs []*engine.CreateRequest
	if rows != nil {
		reqs = make([]*engine.CreateRequest, len(rows))
	}
	for i, row := range rows {
		reqs[i] = (*engine.CreateRequest)(row)
	}
	inner, err := engine.Of(table).BuildCreate(ctx, reqs, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := createPlan(inner)
	return plan, nil
}
