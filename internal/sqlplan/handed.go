package sqlplan

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
)

// unmetColumn is the one column of Update.Conflict's rows.
const unmetColumn = filtersql.ComputedColumnPrefix + "unmet"

// HandedUpdate are an update's statements up to its Owner in a form that runs in
// one batch: the first hands on the keys of the rows it locks, and those after it
// reach no other (filtersql.HandedKeys). None reaches a row the update is then
// refused for: the first hands on none of more rows than the plan's
// MaxRows, and a Conflict that returns a row withholds them all.
type HandedUpdate struct {
	// First is the plan's Current or Lock, whichever it has.
	First    Statement
	Conflict *Statement
	Owner    Statement
}

// HandUpdate is plan's HandedUpdate. It reports false for one whose statements wait
// for its first: where the dialect hands on no keys of req's resource, and where
// what the first read is judged by the application (Update.Judged) or must hold a
// row for each of several keys (Update.RequireAll) before any is written.
func HandUpdate(untyped filtersql.Dialect, req backend.UpdateRequest, plan *Update) (HandedUpdate, bool, error) {
	if !plan.Owner.Keyed() || plan.Judged || plan.RequireAll && len(req.Keys) > 1 {
		return HandedUpdate{}, false, nil
	}
	keys, ok, err := handedKeys(untyped, req.Catalog, req.Resource)
	if err != nil || !ok {
		return HandedUpdate{}, false, err
	}
	handed := HandedUpdate{}
	if plan.Current != nil {
		handed.First = Statement{SQL: keys.Hand(plan.Current.SQL, req.Resource.Columns, plan.MaxRows), Args: plan.Current.Args}
	} else {
		handed.First = Statement{SQL: keys.Hand(plan.Lock.SQL, req.Resource.Key, plan.MaxRows), Args: plan.Lock.Args}
	}
	if plan.Conflict != nil {
		var conflict Statement
		conflict, err = plan.Conflict.Handed(keys)
		if err != nil {
			return HandedUpdate{}, false, err
		}
		conflict.SQL = keys.Withhold(conflict.SQL, []string{unmetColumn})
		handed.Conflict = &conflict
	}
	handed.Owner, err = plan.Owner.Handed(keys)
	if err != nil {
		return HandedUpdate{}, false, err
	}
	return handed, true, nil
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
	keys, ok, err := handedKeys(untyped, req.Catalog, req.Resource)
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

// handedKeys are the handed keys of res's rows, reporting false where the dialect
// hands on none.
func handedKeys(untyped filtersql.Dialect, catalog core.Catalog, res *backend.Resource) (*filtersql.HandedKeys, bool, error) {
	d, err := Typed(untyped, catalog, res)
	if err != nil {
		return nil, false, err
	}
	keys, ok := filtersql.NewHandedKeys(d, res.Table, res.Key)
	return keys, ok, nil
}
