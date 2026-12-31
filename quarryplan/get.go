package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// GetPlan is a get compiled for its resource's provider (Get, Exists): the
// statement quarry.Resource.Get, quarry.Resource.GetMany or
// quarry.Table.Exists runs, and the relations to read once its rows'
// keys are known.
type GetPlan struct {
	// Rows selects the rows of Keys the scope reaches, each key's at most
	// once unless the resource is declared quarry.UnverifiedKey, under the
	// floor a list in the scope reads: the resource's Columns, or an
	// existence check's key columns alone. Under quarry.ForUpdate it
	// carries the dialect's row lock (filtersql.Dialect.RowLock), which holds
	// the rows until the transaction it runs in ends. Nil for a get of no
	// keys, which reads nothing.
	Rows *Statement
	// Keys are the distinct keys the get reads, as the database holds
	// them, in the order first named: a key whose row Rows does not return
	// is one the scope reaches no row of (quarry.ErrNotFound,
	// quarry.GetResult.Missing). The database matches a row to a key as the
	// key's columns compare, so under a case-insensitive one the row carries
	// a spelling of its own, "ABC" for "abc".
	Keys []quarry.Key
	// Include names the relation fields to read once the rows' keys are
	// known (IncludeQueries): the request's includes and
	// quarry.IncludeKeys'.
	Include []string

	// inner is the engine's plan this was built from: the state the
	// exported fields do not carry.
	inner *engine.GetPlan
}

// getPlan is e as a caller reads it.
func getPlan(e *engine.GetPlan) *GetPlan {
	if e == nil {
		return nil
	}
	p := &GetPlan{
		Rows:    (*Statement)(e.Rows),
		Keys:    e.Keys,
		Include: e.Include,
		inner:   e,
	}
	return p
}

// enginePlan is p as the engine takes it back: the state it was built with
// under p's exported fields as they are now. It is nil for a nil p.
func (p *GetPlan) enginePlan() *engine.GetPlan {
	if p == nil {
		return nil
	}
	e := &engine.GetPlan{}
	if p.inner != nil {
		*e = *p.inner
	}
	e.Rows = (*engine.Statement)(p.Rows)
	e.Keys = p.Keys
	e.Include = p.Include
	return e
}

// Describe describes the get's or the existence check's stages: page, the
// statement Rows is, unless the get has no keys, then an include for each
// relation the get includes, described without parameters as a list's
// are.
func (p *GetPlan) Describe() Description {
	description := Description(p.enginePlan().Describe())
	return description
}

// engineRead is p as the engine reads its includes: a nil p is the
// engine's nil get plan, which IncludeQueries refuses.
func (p *GetPlan) engineRead() engine.ReadPlan {
	read := p.enginePlan()
	return read
}

// Get compiles a get of keys under scope s into the statements
// quarry.Resource.Get and quarry.Resource.GetMany run, composed as they
// compose it, with opts: Rows, then IncludeQueries for Include once Rows'
// keys are known. quarry.ForUpdate locks the rows Rows returns until the
// transaction the caller runs it in ends. Get reads every column whatever
// req's field mask names, as List's page does; a request that expands
// relations is refused, as List refuses one, since quarry.Resource.Get
// reads an expansion's rows itself. A plan is one statement, so more
// distinct keys than the resource's maximum page size, which GetMany reads in
// several, is quarry.ErrTooManyRows, a key its columns cannot
// hold quarry.ErrKeyInvalid, a request another resource parsed
// quarry.ErrForeign. The SQL is the provider's dialect's, typed as List's
// is by the catalog the provider's checks have read.
func Get(table *quarry.Table, req *quarry.GetRequest, keys []quarry.Key, s quarry.Scope, opts ...quarry.GetOption) (*GetPlan, error) {
	inner, err := engine.Of(table).BuildGet((*engine.GetRequest)(req), keys, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := getPlan(inner)
	return plan, nil
}

// Exists compiles quarry.Table.Exists of key under s into the statement
// it runs, composed as quarry.Table.Exists composes it: a get plan
// whose Rows selects the key's columns alone, at most one row, which the
// check counts and never decodes, and which includes nothing, described
// under observe.OperationExists. It takes no lock. Its errors are Get's
// for one key.
func Exists(table *quarry.Table, key quarry.Key, s quarry.Scope, opts ...quarry.ExistsOption) (*GetPlan, error) {
	inner, err := engine.Of(table).BuildExists(key, engine.Scope(s), opts...)
	if err != nil {
		return nil, err
	}
	plan := getPlan(inner)
	return plan, nil
}
