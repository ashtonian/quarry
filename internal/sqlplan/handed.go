package sqlplan

import (
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// unmetColumn is the one column of Update.Conflict's rows.
const unmetColumn = filtersql.ComputedColumnPrefix + "unmet"

// The sets of keys an update's statements hand on beside its targets', which are
// the owners of its relation changes.
const (
	// writtenKeys are those of the targets Owner wrote, where it may leave some.
	writtenKeys = "written"
	// movedKeys are those of the targets whose pairs a relation change moved.
	movedKeys = "moved"
)

// HandedUpdate are an update's statements in a form that runs in one batch, in the
// order of its fields: the first hands on the keys of the rows it locks, and those
// after it reach no other (filtersql.HandedKeys). None reaches a row the update is
// then refused for: the first hands on none of more rows than the plan's MaxRows,
// and a Conflict that returns a row withholds them all.
type HandedUpdate struct {
	// First is the plan's Current or Lock, whichever it has; nil for a plan with
	// neither, whose Owner is the first.
	First    *Statement
	Conflict *Statement
	Owner    Statement
	// Waits reports that the application decides, from the rows the first
	// statement read, whether the others may run: it judges them
	// (Update.Judged), or each of several keys must hold one
	// (Update.RequireAll).
	Waits bool

	// Related reports that the statements below are the update's relation
	// changes and what follows them. An update that changes relations has them
	// run for the keys its sink returns instead where it does not (Relations,
	// Touch, Reread).
	Related   bool
	Relations []RelationStatement
	// Splits reports that Owner may leave a target's columns as they were: each
	// of Relations then returns the owner of every pair it changes, and Touch
	// writes the targets whose pairs moved and whose columns Owner did not.
	Splits bool
	Touch  *Statement
	Reread *Statement
}

// HandUpdate is plan's HandedUpdate. It reports false for one that has nothing to
// hand on, and where the dialect hands on no keys of req's resource.
func HandUpdate(untyped filtersql.Dialect, req backend.UpdateRequest, plan *Update) (HandedUpdate, bool, error) {
	if !plan.Owner.Keyed() && !plan.HasRelations() {
		return HandedUpdate{}, false, nil
	}
	keys, d, ok, err := handedKeys(untyped, req.Catalog, req.Resource)
	if err != nil || !ok {
		return HandedUpdate{}, false, err
	}
	handed := HandedUpdate{Waits: plan.Judged || plan.RequireAll && len(req.Keys) > 1}
	handed.Splits = plan.HasRelations() && (req.Options.SkipUnchanged || !plan.Assigns)
	err = handed.relate(d, req, plan, keys)
	if err != nil {
		return HandedUpdate{}, false, err
	}
	if !plan.Owner.Keyed() && !handed.Related {
		return HandedUpdate{}, false, nil
	}
	err = handed.target(req.Resource, plan, keys)
	if err != nil {
		return HandedUpdate{}, false, err
	}
	return handed, true, nil
}

// target sets u's statements up to its Owner, which hand on keys.
func (u *HandedUpdate) target(res *backend.Resource, plan *Update, keys *filtersql.HandedKeys) error {
	switch {
	case plan.Current != nil:
		u.First = &Statement{SQL: keys.Hand(plan.Current.SQL, res.Columns, plan.MaxRows), Args: plan.Current.Args}
	case plan.Lock != nil:
		u.First = &Statement{SQL: keys.Hand(plan.Lock.SQL, res.Key, plan.MaxRows), Args: plan.Lock.Args}
	}
	if plan.Conflict != nil {
		conflict, err := plan.Conflict.Handed(keys)
		if err != nil {
			return err
		}
		conflict.SQL = keys.Withhold(conflict.SQL, []string{unmetColumn})
		u.Conflict = &conflict
	}
	var owner Statement
	var err error
	if plan.Owner.Keyed() {
		owner, err = plan.Owner.Handed(keys)
	} else {
		owner, err = plan.Owner.For(nil)
	}
	if err != nil {
		return err
	}
	if u.Related {
		// The owners of the relation changes are the rows Owner returns and, for an
		// update that skips unchanged rows, those Current read.
		if u.First != nil && u.Splits {
			owner.SQL = keys.Named(writtenKeys).Hand(owner.SQL, res.Columns, 0)
		} else {
			owner.SQL = keys.Hand(owner.SQL, res.Columns, plan.MaxRows)
		}
	}
	u.Owner = owner
	return nil
}

// relate sets u's relation changes, and what follows them, over the targets whose
// keys are handed on: not where a relation's pairs are not compared with them as
// bound keys are (filtersql.HandedKeys.OwnersOf).
func (u *HandedUpdate) relate(d filtersql.Dialect, req backend.UpdateRequest, plan *Update, keys *filtersql.HandedKeys) error {
	if !plan.HasRelations() {
		return nil
	}
	res := req.Resource
	moved := keys.Named(movedKeys)
	var relations []RelationStatement
	for _, op := range plan.relations {
		owners, ok := keys.OwnersOf(res.Schema.Fields[op.Field], false)
		if !ok {
			return nil
		}
		changes, err := relationStatements(d, req, op, nil, owners, u.Splits)
		if err != nil {
			return err
		}
		relations = append(relations, changes...)
	}
	if u.Splits {
		handMoved(relations, moved, res.Key)
	}
	u.Related, u.Relations = true, relations
	if u.Splits && plan.touch != nil {
		var unwritten string
		if plan.Assigns {
			unwritten = " AND NOT (" + keys.Named(writtenKeys).Condition(res.Table) + ")"
		}
		touches, err := touchStatement(d, res, req.Relations.Tenant, plan.touch, unwritten)
		if err != nil {
			return err
		}
		touch, err := touches.Handed(moved)
		if err != nil {
			return err
		}
		u.Touch = &touch
	}
	if res.Computed {
		reread, err := rereadStatement(d, res, req.Relations.Tenant).Handed(keys)
		if err != nil {
			return err
		}
		u.Reread = &reread
	}
	return nil
}

// handMoved has relations, statements that each return the owners, by the columns
// key, of the pairs they change, hand those on as moved.
func handMoved(relations []RelationStatement, moved *filtersql.HandedKeys, key []string) {
	for i, change := range relations {
		if i == 0 {
			relations[i].SQL = moved.Hand(change.SQL, key, 0)
			continue
		}
		relations[i].SQL = moved.Gather(change.SQL, key)
	}
}

// HandedDelete are a delete's statements, each of Delete's own name, in a form
// that runs in one batch, as HandedUpdate's do.
type HandedDelete struct {
	Lock   Statement
	Reread *Statement
	Pairs  []Statement
	Owner  Statement
}

// HandDelete is plan's HandedDelete. It reports false for one that locks nothing
// first, and where the dialect hands on no keys of req's resource.
func HandDelete(untyped filtersql.Dialect, req backend.DeleteRequest, plan *Delete) (HandedDelete, bool, error) {
	if plan.Lock == nil {
		return HandedDelete{}, false, nil
	}
	keys, _, ok, err := handedKeys(untyped, req.Catalog, req.Resource)
	if err != nil || !ok {
		return HandedDelete{}, false, err
	}
	handed := HandedDelete{Lock: Statement{SQL: keys.Hand(plan.Lock.SQL, req.Resource.Key, plan.MaxRows), Args: plan.Lock.Args}}
	if plan.Reread != nil {
		var reread Statement
		reread, err = plan.Reread.Handed(keys)
		if err != nil {
			return HandedDelete{}, false, err
		}
		handed.Reread = &reread
	}
	handed.Pairs = make([]Statement, len(plan.Pairs))
	for i, pairs := range plan.Pairs {
		handed.Pairs[i], err = pairs.Handed(keys)
		if err != nil {
			return HandedDelete{}, false, err
		}
	}
	handed.Owner, err = plan.Owner.Handed(keys)
	if err != nil {
		return HandedDelete{}, false, err
	}
	return handed, true, nil
}

// maxHandedInserts is the most statements of an insert that hand their rows' keys
// on: each adds to those before it, so what the server copies grows with their
// square, and past a few the round trip that saves is the least of the insert.
const maxHandedInserts = 64

// RelatedInsert are an insert's statements with those of its pairs, in a form that
// runs in one batch.
type RelatedInsert struct {
	Chunks    []Statement
	Relations []patchsql.RelationStatement
	Reread    *Statement
	// Handed reports that Chunks hand their rows' keys on (filtersql.HandedKeys),
	// so that each is a SELECT of the rows it inserts.
	Handed bool
}

// RelateInsert is plan, req's insert, with its pairs' statements. They need not wait
// for the inserted rows where the request holds the rows' keys as the table stores
// them (filtersql.StoresAsSent), or where the database fills the keys and returns
// the rows in the request's order. It reports false for any other insert, and for
// one whose rows the application refuses once it has read them: one a policy
// admits, and one that skips rows.
func RelateInsert(untyped filtersql.Dialect, req backend.InsertRequest, plan *Insert) (RelatedInsert, bool, error) {
	if !req.HasPairs() || req.Admit != nil || len(req.SkipConflicts) > 0 {
		return RelatedInsert{}, false, nil
	}
	related := RelatedInsert{Chunks: make([]Statement, len(plan.Chunks))}
	for i, chunk := range plan.Chunks {
		related.Chunks[i] = chunk.Statement
	}
	if !req.DatabaseKeys() {
		ok, err := related.sent(untyped, req)
		return related, ok, err
	}
	ok, err := related.handed(untyped, req, plan)
	return related, ok, err
}

// sent sets the statements of req's pairs for the keys its rows give.
func (r *RelatedInsert) sent(untyped filtersql.Dialect, req backend.InsertRequest) (bool, error) {
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return false, err
	}
	stored := filtersql.StoresAsSent(d, res.Table, res.Key)
	if !stored {
		return false, nil
	}
	at := make([]int, len(res.Key))
	for i, c := range res.Key {
		at[i] = slices.Index(req.Columns, c)
	}
	owners := make([]core.Key, len(req.Rows))
	for i, row := range req.Rows {
		key := make([]any, len(at))
		for j, column := range at {
			key[j] = row[column]
		}
		owners[i], err = corevalue.NormalizeKey(res.KeyTypes, key)
		if err != nil {
			// A value only the database reads as a key is known once it has.
			return false, nil //nolint:nilerr // the insert waits for its rows instead
		}
	}
	r.Relations, err = InsertRelations(untyped, req, owners)
	if err != nil {
		return false, err
	}
	r.Reread, err = RereadInserted(untyped, req, owners)
	if err != nil {
		return false, err
	}
	return true, nil
}

// handed has the insert's statements hand their rows' keys on to those of its
// pairs.
func (r *RelatedInsert) handed(untyped filtersql.Dialect, req backend.InsertRequest, plan *Insert) (bool, error) {
	res := req.Resource
	keys, d, ok, err := handedKeys(untyped, req.Catalog, res)
	if err != nil || !ok || len(plan.Chunks) > maxHandedInserts {
		return false, err
	}
	for _, rel := range req.Relations {
		if !rel.HasPairs() {
			continue
		}
		owners, owned := keys.OwnersOf(res.Schema.Fields[rel.Field], true)
		if !owned {
			return false, nil
		}
		opts := relationOptions(d, res, req.RelationScope, rel.Field, rel.Schema)
		opts.OwnerRows = owners
		pairs := patch.RelationPairs{Field: rel.Field, Schema: rel.Schema, Targets: rel.Targets}
		stmt, err := patchsql.RenderRelationPairs(pairs, d, opts)
		if err != nil {
			err = fmt.Errorf("quarry: %s: %w", res.Table, err)
			return false, err
		}
		r.Relations = append(r.Relations, stmt)
	}
	for i, chunk := range plan.Chunks {
		if i == 0 {
			r.Chunks[i].SQL = keys.Hand(chunk.SQL, res.Columns, 0)
			continue
		}
		r.Chunks[i].SQL = keys.Gather(chunk.SQL, res.Columns)
	}
	if res.Computed {
		reread, err := rereadStatement(d, res, req.RelationScope.Tenant).Handed(keys)
		if err != nil {
			return false, err
		}
		r.Reread = &reread
	}
	r.Handed = true
	return true, nil
}

// handedKeys are the handed keys of res's rows and the dialect they are handed on
// in, typed for res, reporting false where it hands on none.
func handedKeys(untyped filtersql.Dialect, catalog core.Catalog, res *backend.Resource) (*filtersql.HandedKeys, filtersql.Dialect, bool, error) {
	d, err := Typed(untyped, catalog, res)
	if err != nil {
		return nil, nil, false, err
	}
	keys, ok := filtersql.NewHandedKeys(d, res.Table, res.Key)
	return keys, d, ok, nil
}
