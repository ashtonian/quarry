package engine

import (
	"context"
	"errors"
	"reflect"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/violation"
	"github.com/ashtonian/quarry/quarryerr"
)

// A database names no row of a statement that wrote several and violated a
// unique constraint. The rows stored under the values the create gave tell it.

// locateRefused completes err, the failure of an insert of composed, where it
// violates the key or a declared unique constraint in a statement of several
// rows: with the first row whose values another row holds, and the members
// that row's body gave them by. It reads the constraint's columns once the
// insert is rolled back, so a row it does not find, whose holder has changed
// since, and a read that fails, which an observer sees, leave err as it is:
// the refusal is the create's own answer.
func (r *Core) locateRefused(ctx context.Context, composed composedCreate, err error) {
	ce, violated := errors.AsType[*quarryerr.ConstraintError](err)
	if !violated || ce.Kind != quarryerr.ConstraintUnique || ce.Index >= 0 {
		return
	}
	name := ce.Constraint
	if ce.Key {
		name = KeyConflict
	}
	target, undeclared := r.conflictTarget(name)
	if undeclared != nil {
		return
	}
	at, readErr := r.refusedRow(ctx, composed, target)
	if readErr != nil || at < 0 {
		return
	}
	w := violation.OfInsert(composed.req, at, 1)
	ce.Index, ce.Members = at, w.Members(r.Table, ce.Columns)
}

// refusedRow is the position of the first row of composed whose values of
// target another row holds, a stored one or an earlier one of composed's, -1
// for none. A row an OnConflict create skips violates nothing, whatever it
// holds: one whose values of the conflict target a stored row holds.
func (r *Core) refusedRow(ctx context.Context, composed composedCreate, target conflictTarget) (int, error) {
	given, err := r.givenValues(composed, target)
	if err != nil || len(given.values) == 0 {
		return -1, err
	}
	var conflicting givenValues
	if composed.upsert != nil {
		conflicting, err = r.givenValues(composed, composed.upsert.target)
		if err != nil {
			return -1, err
		}
	}
	stored, err := r.holders(ctx, given, conflicting)
	if err != nil {
		return -1, err
	}
	compare := r.exec.CompareTexts(ctx, r.Desc, r.provider.typing(), OperationCreate)
	skipped, err := r.takenAsCompared(conflicting, stored, nil, compare)
	if err != nil {
		return -1, err
	}
	// Equal texts are one value to any index. Only where no row has them does
	// the column's own comparison decide, which costs a statement and which an
	// index may be finer than (backend.UniqueIndex.Finer).
	taken, err := r.taken(given, stored, skipped, nil)
	if err != nil {
		return -1, err
	}
	if len(taken) == 0 {
		taken, err = r.takenAsCompared(given, stored, skipped, compare)
		if err != nil {
			return -1, err
		}
	}
	for at := range composed.req.Rows {
		if taken[at] {
			return at, nil
		}
	}
	return -1, nil
}

// givenValues are a create's values of a target's columns.
type givenValues struct {
	target conflictTarget
	// texts are each row's canonical texts of them, by position, nil for a
	// row that conflicts with none: one that holds NULL in one of them, or
	// whose value the database makes.
	texts [][]string
	// values are those rows' values, as the database holds them.
	values []Key
}

// givenValues are the values composed's rows give target's columns.
func (r *Core) givenValues(composed composedCreate, target conflictTarget) (givenValues, error) {
	req := composed.req
	given := givenValues{target: target, texts: make([][]string, len(req.Rows))}
	for i, row := range req.Rows {
		var values Key
		var err error
		switch {
		case target.unique != nil:
			written := make(map[string]any, len(req.Columns))
			for j, column := range req.Columns {
				written[column] = row[j]
			}
			_, values, err = r.targetValues(*target.unique, written)
		case composed.keys != nil:
			values = composed.keys[i]
		}
		if err != nil {
			return givenValues{}, err
		}
		if values == nil {
			continue
		}
		given.texts[i], err = r.targetTexts(target, values)
		if err != nil {
			return givenValues{}, err
		}
		given.values = append(given.values, values)
	}
	return given, nil
}

// holders are the stored rows that hold the values a row of one of given gives,
// with the columns they are told by alone. No scope narrows them: the values
// are the create's own, and the constraint that refused them holds among every
// row, another tenant's included.
func (r *Core) holders(ctx context.Context, given ...givenValues) ([]reflect.Value, error) {
	policy := &filter.PolicyConstraints{}
	needed := map[string]bool{}
	most := 0
	for _, g := range given {
		if len(g.values) == 0 {
			continue
		}
		most += len(g.values)
		holding := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Fields: g.target.columns, Operator: filter.OpIn, Value: g.values}}}
		for _, column := range g.target.columns {
			needed[column] = true
		}
		if g.target.live() {
			holding.And = []*filter.PolicyConstraints{filter.BuildBaseConstraints("", nil, r.deleted, false)}
			needed[r.deleted] = true
		}
		policy.Or = append(policy.Or, holding)
	}
	read, err := r.composeRead(policy, most, r.Cfg.Now(), filtersql.RelationScope{})
	if err != nil {
		return nil, err
	}
	read.Columns, read.Op = r.pageColumns(needed), OperationCreate
	page, err := r.list(ctx, r.exec, read, nil)
	if err != nil {
		return nil, err
	}
	rows := make([]reflect.Value, page.Rows.Len())
	for i := range rows {
		rows[i] = page.Rows.at(i)
	}
	return rows, nil
}

// takenAsCompared is taken, two texts equal where the database holds them
// equal, which compare asks it.
func (r *Core) takenAsCompared(given givenValues, stored []reflect.Value, skipped map[int]bool, compare backend.CompareTexts) (map[int]bool, error) {
	var texts [][]string
	for _, row := range given.texts {
		if row != nil {
			texts = append(texts, row)
		}
	}
	if len(texts) == 0 {
		return nil, nil
	}
	held, err := r.heldTexts(given.target, stored)
	if err != nil {
		return nil, err
	}
	compared, err := r.compareTexts(given.target.columns, append(texts, held...), compare)
	if err != nil {
		return nil, err
	}
	taken, err := r.taken(given, stored, skipped, compared)
	return taken, err
}

// taken are the positions of the rows of given whose values one of stored
// holds, or an earlier row of given, as compared compares them; skipped are the
// positions of rows the create does not write.
func (r *Core) taken(given givenValues, stored []reflect.Value, skipped map[int]bool, compared *comparedTexts) (map[int]bool, error) {
	texts, err := r.heldTexts(given.target, stored)
	if err != nil {
		return nil, err
	}
	held := make(map[string]bool, len(texts))
	for _, row := range texts {
		id := compared.identity(row)
		held[id] = true
	}
	taken := map[int]bool{}
	for at, row := range given.texts {
		if row == nil || skipped[at] {
			continue
		}
		id := compared.identity(row)
		if held[id] {
			taken[at] = true
		}
		held[id] = true
	}
	return taken, nil
}

// heldTexts are the canonical texts of target's columns that stored hold: of
// each row the constraint is over, which a soft-deleted one is not where it
// holds among the live rows alone, and which holds no NULL in them.
func (r *Core) heldTexts(target conflictTarget, stored []reflect.Value) ([][]string, error) {
	var held [][]string
	for _, row := range stored {
		if target.live() {
			deleted, err := r.softDeleted(row)
			if err != nil {
				return nil, err
			}
			if deleted {
				continue
			}
		}
		texts, err := r.storedTargetTexts(target, row)
		if err != nil {
			return nil, err
		}
		if texts != nil {
			held = append(held, texts)
		}
	}
	return held, nil
}
