package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
)

// Judge is one Judge option, its function over the core's untyped rows; run
// is nil for a nil function.
type Judge struct {
	Row reflect.Type
	Run func(ctx context.Context, rows []JudgedRow) error
}

// JudgedRow is a JudgedRow as the core builds it, its rows of the
// resource's type (Declared.rowType).
type JudgedRow struct {
	Key             Key
	Stored, Patched reflect.Value
	Patch           *patch.ParsedPatch
}

// check refuses a judge that cannot read r's rows.
func (j Judge) check(r *Core) error {
	if j.Run == nil {
		err := fmt.Errorf("quarry: %s: Judge needs a function", r.Table)
		return err
	}
	if j.Row != r.rowType {
		err := fmt.Errorf("quarry: %s: Judge takes rows of %s, and the resource's are %s", r.Table, gowalker.TypeText(j.Row), gowalker.TypeText(r.rowType))
		return err
	}
	return nil
}

// errJudgeBuilt is a Judge given to a build of an update's statements.
var errJudgeBuilt = errors.New("a build runs nothing, so it cannot call Judge's function: judge the rows its statements read, or run the verb")

// unjudged refuses c for build, one of the builds, when it holds a judge or
// RequireAll.
func (c UpdateConfig) unjudged(table, build string) error {
	if c.requireAll {
		err := errRequireAllBuilt(table, build)
		return err
	}
	if len(c.Judges) == 0 {
		return nil
	}
	err := fmt.Errorf("quarry: %s: %s: %w", table, build, errJudgeBuilt)
	return err
}

// rowPatch is the patch an update applies to one of its target rows.
type rowPatch func(row reflect.Value) (*patch.ParsedPatch, error)

// judging is the judgment, under ctx, of an update's target rows by c's
// judges, each row under its patch (patchOf) composed with options; nil
// without a judge.
func (r *Core) judging(ctx context.Context, c UpdateConfig, options backend.UpdateOptions, patchOf rowPatch) func(targets RowSlice) error {
	if len(c.Judges) == 0 {
		return nil
	}
	judging := func(targets RowSlice) error {
		none := targets.Len() == 0
		if none {
			return nil
		}
		rows, err := r.judgedRows(targets, options, patchOf)
		if err != nil {
			return err
		}
		for _, j := range c.Judges {
			err = j.Run(ctx, rows)
			if err != nil {
				refusal := &backend.Refusal{Err: err}
				return refusal
			}
		}
		err = refusedFinding(rows)
		return err
	}
	return judging
}

// onePatch is the patch of every row of an update that has one.
func onePatch(p *patch.ParsedPatch) rowPatch {
	patchOf := func(reflect.Value) (*patch.ParsedPatch, error) { return p, nil }
	return patchOf
}

// batchJudging is judging of req's rows, each under its own patch, which the
// key it is paired with names: pairs, once the batch's targets are read
// (batchSink.Pair).
func (r *Core) batchJudging(ctx context.Context, c UpdateConfig, req backend.UpdateBatchRequest, pairs *keyPairs) func(targets RowSlice) error {
	if len(c.Judges) == 0 {
		return nil
	}
	judging := func(targets RowSlice) error {
		patches := make(map[string]*patch.ParsedPatch, len(req.Rows))
		for _, row := range req.Rows {
			id, err := pairs.id(row.Key)
			if err != nil {
				err = fmt.Errorf("quarry: %s: update batch row key: %w", r.Table, err)
				return err
			}
			patches[id] = row.Patch
		}
		judge := r.judging(ctx, c, req.Options, func(row reflect.Value) (*patch.ParsedPatch, error) {
			key, err := r.storedKey(row)
			if err != nil {
				return nil, err
			}
			id, err := pairs.id(key)
			if err != nil {
				return nil, err
			}
			p := patches[id]
			return p, nil
		})
		err := judge(targets)
		return err
	}
	return judging
}

// judgedRows are targets as they stand and as their patches leave them.
func (r *Core) judgedRows(targets RowSlice, options backend.UpdateOptions, patchOf rowPatch) ([]JudgedRow, error) {
	// An update has one patch for every row, a batch one for each.
	composed := make(map[*patch.ParsedPatch]*patch.ComposedPatch)
	reads := patch.RowReads{Column: r.readsColumn, Text: targets.rules.leavesText, Time: r.heldTime}
	rows := make([]JudgedRow, targets.Len())
	for i := range rows {
		stored := targets.at(i)
		p, err := patchOf(stored)
		if err != nil {
			return nil, err
		}
		update, ok := composed[p]
		if !ok {
			update, err = options.Compose(p)
			if err != nil {
				return nil, err
			}
			composed[p] = update
		}
		key, err := r.storedKey(stored)
		if err != nil {
			return nil, err
		}
		patched, err := r.RowApplier.Apply(update, stored, reads)
		if err != nil {
			return nil, err
		}
		rows[i] = JudgedRow{Key: key, Stored: stored, Patched: patched, Patch: p}
	}
	return rows, nil
}

// refusedFinding is the refusal of the first finding of the rows' patches
// that no judge can accept: a null for a column that holds none, or a
// document member left as its type never writes it.
func refusedFinding(rows []JudgedRow) error {
	for _, row := range rows {
		for _, finding := range row.Patch.Findings() {
			if finding.Null || finding.Member != "" {
				return finding.Err
			}
		}
	}
	return nil
}

// refusedBy is err, an update's failure, as its caller gets it: a judge's
// own error as the judge returned it, unless undoing the transaction failed
// too and is joined to it.
func refusedBy(err error) error {
	refusal, alone := err.(*backend.Refusal) //nolint:errorlint // a refusal joined to a failed rollback is returned with it
	if alone {
		return refusal.Err
	}
	return err
}

// readsColumn reports whether a row the resource reads holds column
// (ReadColumns).
func (r *Core) readsColumn(column string) bool {
	reads := slices.Contains(r.read, column)
	return reads
}

// leavesText reports whether a scan leaves column, an interface field's, as
// the driver gives it: a document in a text column is then its text.
func (r *RowRules) leavesText(column string) bool {
	if r == nil {
		return false
	}
	leavesText := slices.ContainsFunc(r.columns, func(c rowColumn) bool {
		left := c.name == column && c.decode == decodeDriver && c.field.Type().Kind() == reflect.Interface
		return left
	})
	return leavesText
}

// heldTime is at as column of the resource's table holds it (patch.RowReads):
// at the database's precision (filtersql.Dialect.StoredKeyValue), or the
// column's own where the catalog check read a coarser one (stampStep).
func (r *Core) heldTime(column string, at time.Time) (time.Time, error) {
	held, err := r.dialect.StoredKeyValue(core.TypeInfo{Type: core.FieldTypeTimestamp}, corevalue.FormatTimestamp(at))
	if err != nil {
		return time.Time{}, err
	}
	text, ok := held.(string)
	if !ok {
		err = fmt.Errorf("the %s dialect holds a timestamp as %s, not text", r.provider.Name(), gowalker.TypeText(reflect.TypeOf(held)))
		return time.Time{}, err
	}
	stored, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, err
	}
	declared, _ := r.provider.typing().Column(r.Table, column)
	if declared.Resolution > time.Microsecond {
		stored = stored.Round(declared.Resolution)
	}
	return stored, nil
}
