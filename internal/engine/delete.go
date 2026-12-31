package engine

import (
	"context"
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// deleteOption is an option only a delete takes.
type deleteOption func(*deleteConfig)

func (o deleteOption) applyDelete(c *deleteConfig) { o(c) }

// Hard deletes the target's rows on a resource with a deleted column.
func Hard() DeleteOption {
	hard := deleteOption(func(c *deleteConfig) { c.hard = true })
	return hard
}

// RequireAll refuses a delete of keys one of which names no row.
func RequireAll() DeleteOption {
	requireAll := deleteOption(func(c *deleteConfig) { c.requireAll = true })
	return requireAll
}

// newDeleteConfig is opts applied in order.
func newDeleteConfig(opts []DeleteOption) deleteConfig {
	var cfg deleteConfig
	for _, opt := range opts {
		opt.applyDelete(&cfg)
	}
	return cfg
}

// DeletePlan is a delete compiled for its resource's provider.
type DeletePlan struct {
	// Soft is the update a soft delete runs: the deleted column and
	// UpdatedAt stamped, the version counted. Nil for a hard delete.
	Soft *UpdatePlan
	// Lock, set for a hard delete of a filter target or of rows with pairs,
	// or of several rows on a dialect with row locks, reads the target's
	// rows, locked in key order on such a dialect, and returns their key
	// columns, at most MaxRows+1 rows of a filter target's: a caller that
	// runs the plan refuses the delete when it reads more, before anything
	// is deleted. It decides the delete's rows: Pairs and Owner are rendered
	// for the keys it returned, reach no other row and test the delete's
	// condition no more, which the removal of the pairs may have changed.
	Lock *Statement
	// MaxRows is the most rows a ByFilter target may hold (Limits), zero
	// for a target of keys.
	MaxRows int
	// Stale is UpdatePlan.Stale of a hard delete, run when Lock, or Owner
	// without it, returned no row.
	Stale *Statement

	compiled  *sqlplan.Delete
	table     string
	ownerKeys func([]Key) ([]core.Key, error)
}

// Reread reads the rows of locked as they stand, before Pairs.
func (p *DeletePlan) Reread(locked []Key) (*Statement, error) {
	if p.compiled == nil || p.compiled.Reread == nil {
		return nil, nil
	}
	stmt, err := boundStatement(*p.compiled.Reread, locked, p.ownerKeys)
	return stmt, err
}

// Pairs remove the pairs of the rows of locked, before Owner.
func (p *DeletePlan) Pairs(locked []Key) ([]Statement, error) {
	if p.compiled == nil {
		return nil, nil
	}
	var out []Statement
	for _, pairs := range p.compiled.Pairs {
		stmt, err := boundStatement(pairs, locked, p.ownerKeys)
		if err != nil || stmt == nil {
			return nil, err
		}
		out = append(out, *stmt)
	}
	return out, nil
}

// Owner deletes the target's rows of locked.
func (p *DeletePlan) Owner(locked []Key) (*Statement, error) {
	if p.compiled == nil {
		return nil, nil
	}
	stmt, err := boundStatement(p.compiled.Owner, locked, p.ownerKeys)
	return stmt, err
}

// StaleError is the delete's failure where Stale returned a row, a soft
// delete's its update's: E2094. Nil for a plan without Stale.
func (p *DeletePlan) StaleError() error {
	if p.Soft != nil {
		err := p.Soft.StaleError()
		return err
	}
	if p.compiled == nil {
		return nil
	}
	err := p.compiled.StaleError()
	return err
}

// BuildDelete compiles a delete of target under scope s as Delete runs it.
// It refuses RequireAll, which Delete judges on the rows its statements
// select.
func (a *Resource) BuildDelete(target Target, s Scope, opts ...DeleteOption) (*DeletePlan, error) {
	r := a.Core
	cfg := newDeleteConfig(opts)
	composed, err := r.composeDelete(target, s, cfg)
	if err != nil {
		return nil, err
	}
	if cfg.requireAll {
		err = fmt.Errorf("quarry: %s: quarryplan.Delete: RequireAll is judged on the rows the statements select, which no plan of statements holds: %w", r.Table, quarryerr.ErrUnsupported)
		return nil, err
	}
	if composed.soft != nil {
		var compiled *sqlplan.Update
		compiled, err = sqlplan.CompileUpdate(r.dialect, *composed.soft)
		if err != nil {
			return nil, err
		}
		soft := r.updatePlan(compiled, *composed.soft)
		plan := &DeletePlan{Soft: soft, MaxRows: compiled.MaxRows, table: r.Table}
		return plan, nil
	}
	compiled, err := sqlplan.CompileDelete(r.dialect, *composed.hard)
	if err != nil {
		return nil, err
	}
	plan := &DeletePlan{Lock: (*Statement)(compiled.Lock), MaxRows: compiled.MaxRows, Stale: (*Statement)(compiled.Stale), compiled: compiled, table: r.Table, ownerKeys: r.ownerKeys}
	return plan, nil
}

// RowsDelete is a DeleteResult as the core builds it, its rows untyped.
type RowsDelete struct {
	Deleted      RowSlice
	Missing      []Key
	RelationRows int64
	// Reached is an update's (RowsUpdate.Reached).
	Reached []bool
}

// Delete is quarry.Resource.Delete's result, its rows untyped.
func (r *Core) Delete(ctx context.Context, target Target, s Scope, opts []DeleteOption) (RowsDelete, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsDelete{}, err
	}
	cfg := newDeleteConfig(opts)
	composed, err := r.composeDelete(target, s, cfg)
	if err != nil {
		return RowsDelete{}, err
	}
	pairs := r.newKeyPairs(composed.keys)
	requireAll := cfg.requireAll && pairs != nil
	// A soft delete judges the targets as they stand, before it writes; a
	// hard delete judges the rows it deleted, before it commits.
	var res RowsDelete
	var match keyMatch
	if composed.soft != nil {
		sink := &updateSink{r: r, keys: len(composed.keys.ids), pairs: pairs}
		if requireAll {
			composed.soft.Judged = true
			sink.judge = func(RowSlice) error {
				judged := r.requireAll(composed.keys, sink.match)
				return judged
			}
		}
		err = r.exec.Update(ctx, *composed.soft, sink)
		if err != nil {
			return RowsDelete{}, err
		}
		res.Deleted, match = sink.changed, sink.match
	} else {
		sink := &deleteSink{r: r, pairs: pairs, requireAll: requireAll}
		err = r.exec.Delete(ctx, *composed.hard, sink)
		if err != nil {
			return RowsDelete{}, err
		}
		res.Deleted, res.RelationRows, match = sink.rows, sink.relations, sink.match
	}
	if pairs == nil {
		return res, nil
	}
	res.Reached = match.reached(composed.keys)
	for _, i := range match.missing() {
		res.Missing = append(res.Missing, target.keys[composed.keys.named[i]])
	}
	return res, nil
}

// BuildRestore compiles a restore of target under scope s as Restore runs it.
func (a *Resource) BuildRestore(target Target, s Scope, opts ...UpdateOption) (*UpdatePlan, error) {
	r := a.Core
	cfg := newUpdateConfig(opts)
	err := cfg.unjudged(r.Table, "quarryplan.Restore")
	if err != nil {
		return nil, err
	}
	req, _, err := r.composeRestore(target, s, cfg)
	if err != nil {
		return nil, err
	}
	compiled, err := sqlplan.CompileUpdate(r.dialect, req)
	if err != nil {
		return nil, err
	}
	plan := r.updatePlan(compiled, req)
	return plan, nil
}

// Restore is quarry.Resource.Restore's result, its rows untyped.
func (r *Core) Restore(ctx context.Context, target Target, s Scope, opts []UpdateOption) (RowsUpdate, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsUpdate{}, err
	}
	cfg := newUpdateConfig(opts)
	req, keys, err := r.composeRestore(target, s, cfg)
	if err != nil {
		return RowsUpdate{}, err
	}
	sink := &updateSink{r: r, keys: len(keys.ids), pairs: r.newKeyPairs(keys), judge: r.judging(ctx, cfg, req.Options, onePatch(req.Patch))}
	err = r.exec.Update(ctx, req, sink)
	if err != nil {
		err = refusedBy(err)
		return RowsUpdate{}, err
	}
	restored := sink.result()
	return restored, nil
}

// composedDelete is a delete as its provider's executor runs it: soft, an
// update, or hard; and the target's keys, each once.
type composedDelete struct {
	soft *backend.UpdateRequest
	hard *backend.DeleteRequest
	keys keyTarget
}

// composeDelete composes a delete of target under scope s (BuildDelete).
func (r *Core) composeDelete(target Target, s Scope, cfg deleteConfig) (composedDelete, error) {
	limits, err := r.writeTarget(target, cfg.limits)
	if err != nil {
		return composedDelete{}, err
	}
	keys, err := r.keyTarget(target.keys, "target key")
	if err != nil {
		return composedDelete{}, err
	}
	targetFilter, maxRows := target.bound(limits)
	if r.deleted != "" && !cfg.hard {
		var soft backend.UpdateRequest
		soft, err = r.composeSoftDelete(keys.Keys, targetFilter, maxRows, s, cfg)
		if err != nil {
			return composedDelete{}, err
		}
		composed := composedDelete{soft: &soft, keys: keys}
		return composed, nil
	}
	if len(cfg.stamps) > 0 {
		err = fmt.Errorf("quarry: %s: a hard delete writes no column, so it stamps none", r.Table)
		return composedDelete{}, err
	}
	now := r.Cfg.Now()
	scope, err := r.bindWriteScope(s, now)
	if err != nil {
		return composedDelete{}, err
	}
	scope.includeDeleted = s.IncludeDeleted
	where, err := r.updateFilter(keys.Keys, targetFilter, scope)
	if err != nil {
		return composedDelete{}, err
	}
	where, expected, err := r.expecting(where, keys.Keys, cfg.expect, scope.now)
	if err != nil {
		return composedDelete{}, err
	}
	hard := backend.DeleteRequest{
		Resource: r.Desc, Where: where, Expected: expected, Keys: keys.Keys, Relations: scope.relations(), MaxRows: maxRows,
		Catalog: r.provider.typing(), KeyConstraint: r.provider.keyConstraint(r.Table), Pairs: r.deletePairs(),
	}
	composed := composedDelete{hard: &hard, keys: keys}
	return composed, nil
}

// composeSoftDelete is the update that soft-deletes the live rows of keys,
// or of targetFilter bounded at maxRows, under scope s with the call's
// stamps and expectations: the deleted column and the declared UpdatedAt at one instant,
// the version counted.
func (r *Core) composeSoftDelete(keys []Key, targetFilter *filter.FilterAST, maxRows int, s Scope, cfg deleteConfig) (backend.UpdateRequest, error) {
	now := r.Cfg.Now()
	scope, err := r.bindUpdateScope(s, now)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	options, err := r.updateOptions(UpdateConfig{writeConfig: cfg.writeConfig}, scope.now)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	options.Sets = []backend.Set{{Column: r.deleted, At: scope.now}}
	none, err := r.noPatch()
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	req, err := r.composeUpdateOf(none, keys, targetFilter, maxRows, scope, options)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	req.Where, req.Expected, err = r.expecting(req.Where, keys, cfg.expect, scope.now)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	req.Operation = OperationDelete
	return req, nil
}

// composeRestore is the update that restores target under scope s
// (Restore, BuildRestore), and the target's keys, each once.
func (r *Core) composeRestore(target Target, s Scope, cfg UpdateConfig) (backend.UpdateRequest, keyTarget, error) {
	if r.deleted == "" {
		err := fmt.Errorf("quarry: %s: restore: the resource declares no deleted column (DeletedColumn): %w", r.Table, quarryerr.ErrUnsupported)
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	cfg.skipUnchanged = true
	limits, err := r.writeTarget(target, cfg.limits)
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	keys, err := r.keyTarget(target.keys, "target key")
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	now := r.Cfg.Now()
	scope, err := r.bindWriteScope(s, now)
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	scope.includeDeleted = true
	options, err := r.updateOptions(cfg, scope.now)
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	options.Sets = []backend.Set{{Column: r.deleted, Null: true}}
	none, err := r.noPatch()
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	targetFilter, maxRows := target.bound(limits)
	req, err := r.composeUpdateOf(none, keys.Keys, targetFilter, maxRows, scope, options)
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	req.Where, req.Expected, err = r.expecting(req.Where, keys.Keys, cfg.expect, scope.now)
	if err != nil {
		return backend.UpdateRequest{}, keyTarget{}, err
	}
	req.Operation = OperationRestore
	req.Judged = len(cfg.Judges) > 0
	return req, keys, nil
}

// noPatch is the patch of no operation a soft delete and a restore run
// under the options that write them (backend.UpdateOptions.Sets).
func (r *Core) noPatch() (*patch.ParsedPatch, error) {
	none, err := patch.NewParser(r.ServerPatchSchema, r.Cfg).ParseOps(nil)
	return none, err
}

// deletePairs are the many-to-many relations whose pairs a hard delete of
// r's rows removes: those its patches write (Writable), in field order.
func (r *Core) deletePairs() []*core.RelationSchema {
	var pairs []*core.RelationSchema
	for _, ps := range r.ServerPatchSchema.Paths() {
		if ps.Relation != nil && ps.Relation.Kind == core.ManyToMany {
			pairs = append(pairs, ps.Relation)
		}
	}
	return pairs
}

// requireAll refuses a delete of keys, matched with the rows found under its
// lock, when one selected none: ErrNotFound, naming the caller's index of the
// first.
func (r *Core) requireAll(keys keyTarget, match keyMatch) error {
	missing := match.missing()
	if len(missing) == 0 {
		return nil
	}
	err := fmt.Errorf("quarry: %s: delete: target key %d names no row the scope reaches: %w", r.Table, keys.named[missing[0]], ErrNotFound)
	return err
}

// deleteSink keeps a hard delete's rows (backend.DeleteSink).
type deleteSink struct {
	r *Core
	// locked are the keys of the rows Lock locked, which the delete's
	// pair removals and DELETE reach and no other.
	locked []core.Key
	// stood are the rows as they stood before their pairs went (Reread), by
	// their keys' identities (rowKey); nil when Deleted's rows are.
	stood     map[string]reflect.Value
	rows      RowSlice
	relations int64
	// pairs are the target's keys, nil for a filter's target, and match the
	// rows they selected (Pair).
	pairs *keyPairs
	match keyMatch
	// requireAll has Judge refuse a key that selected no row.
	requireAll bool
}

func (s *deleteSink) Locked(rows backend.Rows) error {
	locked, err := s.r.lockedKeys(rows)
	s.locked = locked
	return err
}

func (s *deleteSink) LockedKeys() ([]core.Key, error) { return s.locked, nil }

func (s *deleteSink) Reread(rows backend.Rows) error {
	items, err := s.r.scanRows(rows)
	if err != nil {
		return err
	}
	s.stood = make(map[string]reflect.Value, items.Len())
	for i := range items.Len() {
		row := items.at(i)
		var id string
		id, err = s.r.rowKey(row)
		if err != nil {
			return err
		}
		s.stood[id] = row
	}
	return nil
}

func (s *deleteSink) Deleted(rows backend.Rows) error {
	items, err := s.r.scanRows(rows)
	if err != nil {
		return err
	}
	if s.stood != nil {
		err = s.asTheyStood(items)
		if err != nil {
			return err
		}
	}
	scannedBefore := s.rows.Len()
	if scannedBefore == 0 {
		s.rows = items
		return nil
	}
	s.rows.pushAll(items)
	return nil
}

// asTheyStood sets each of rows, deleted, to the row Reread read under its
// key.
func (s *deleteSink) asTheyStood(rows RowSlice) error {
	for i := range rows.Len() {
		row := rows.at(i)
		id, err := s.r.rowKey(row)
		if err != nil {
			return err
		}
		stood, ok := s.stood[id]
		if !ok {
			err = fmt.Errorf("quarry: %s: delete: a row deleted was not among the rows read before its pairs went", s.r.Table)
			return err
		}
		row.Set(stood)
	}
	return nil
}

func (s *deleteSink) Pair(compare backend.CompareTexts) error {
	if s.pairs == nil {
		return nil
	}
	keys, err := s.r.storedKeys(s.rows)
	if err != nil {
		return err
	}
	s.match, err = s.pairs.pair(keys, compare)
	return err
}

func (s *deleteSink) Judge() error {
	if !s.requireAll {
		return nil
	}
	err := s.r.requireAll(s.pairs.target, s.match)
	return err
}

func (s *deleteSink) RelationRows(n int64) { s.relations += n }

func (s *deleteSink) Reset() {
	s.locked, s.stood, s.rows, s.relations, s.match = nil, nil, RowSlice{}, 0, keyMatch{}
}
