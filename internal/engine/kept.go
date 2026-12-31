package engine

import (
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
)

// What a request composes and compiles from its resource alone, and not from
// its values, a resource works out once and keeps: the get of one key and the
// WHERE of a write of one key, each in a scope of a tenant alone, and the
// insert of a create. The set of them is fixed by the resource, so no request
// adds to it: what a request chooses, a mask, a filter or the members a patch
// writes, is compiled on each call.

// keptStatements are what a bound resource keeps. They are the resource's
// own, shared by the views In makes of it, and end with it.
type keptStatements struct {
	gets   [getShapes]atomic.Pointer[keptGet]
	rows   [rowShapes]atomic.Pointer[keptRow]
	insert atomic.Pointer[keptInsert]
}

// Each kept statement holds the catalog it was typed by
// (Provider.published): one typed by an earlier read is composed again.

// rowShape is what the condition a statement selects one row by depends on
// beside its resource.
type rowShape struct {
	// tenant is whether the scope names a tenant, and deleted whether it
	// reaches deleted rows.
	tenant, deleted bool
}

// rowShapes is the number of rowShape's values, and getShapes of getShape's.
const (
	rowShapes = 4
	getShapes = 2 * rowShapes
)

func (s rowShape) index() int {
	index := 0
	if s.tenant {
		index |= 1
	}
	if s.deleted {
		index |= 2
	}
	return index
}

// getShape is what the text of a kept get depends on.
type getShape struct {
	rowShape
	// lock is ForUpdate's.
	lock bool
}

func (s getShape) index() int {
	index := s.rowShape.index()
	if s.lock {
		index += rowShapes
	}
	return index
}

// keptGet is the get of a shape: list composed for the stand-ins, of which a
// get's page reads what does not depend on them, and its statement. kept is
// false for a get composed on every call, one whose arguments are not its
// tenant and its key as they are (sqlplan.KeepStatement).
type keptGet struct {
	catalog   *core.Catalog
	list      composedList
	statement sqlplan.KeptStatement
	kept      bool
}

// keptGetOf is the kept get of key, normalized (keyTarget), under req, s and
// cfg. It is false for one that is composed: with a mask, an include or an
// expansion, or in a scope with governance, a policy or related policies.
func (r *Core) keptGetOf(req *GetRequest, key Key, s Scope, cfg getConfig) (composedList, bool, error) {
	plain := req == nil || req.plain()
	if r.kept == nil || !plain || s.governed() || !s.Policy.IsEmpty() || len(s.Related) > 0 || len(cfg.keys) > 0 {
		return composedList{}, false, nil
	}
	tenant, err := r.bindTenant(s)
	if err != nil {
		return composedList{}, false, err
	}
	shape := getShape{rowShape: rowShape{tenant: tenant != nil, deleted: s.IncludeDeleted}, lock: cfg.lock}
	at := &r.kept.gets[shape.index()]
	get := at.Load()
	catalog := r.provider.published()
	if get == nil || get.catalog != catalog {
		get = r.keepGet(shape)
		get.catalog = catalog
		at.Store(get)
	}
	if !get.kept {
		return composedList{}, false, nil
	}
	statement, err := get.statement.Of(r.rowValues(tenant, key))
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return composedList{}, false, err
	}
	list := get.list
	list.composed.Snapshot = cfg.snapshot
	list.page = &statement
	return list, true, nil
}

// keepGet composes and compiles the get of shape for its stand-ins. A get
// that does not compile for them is composed on every call, which then
// reports why.
func (r *Core) keepGet(shape getShape) *keptGet {
	composed := &keptGet{}
	row, ok := r.standInRow(shape.rowShape)
	if !ok {
		return composed
	}
	list, err := r.composeGetOf(nil, []Key{row.key}, row.scope, time.Time{})
	if err != nil {
		return composed
	}
	list.composed.Lock = shape.lock
	compiled, err := sqlplan.CompileList(r.dialect, list.composed)
	if err != nil {
		return composed
	}
	statement, ok := sqlplan.KeepStatement(compiled.Page, row.standIns)
	if !ok {
		return composed
	}
	get := &keptGet{list: list, statement: statement, kept: true}
	return get
}

// keptRow is the WHERE a write of one key selects its row by; kept is false
// for one composed on every call, as keptGet's is.
type keptRow struct {
	catalog *core.Catalog
	where   sqlplan.KeptWhere
	kept    bool
}

// keptRowOf is the WHERE of a write of the row of keys under scope
// (backend.UpdateRequest.WhereSQL), nil for one that is composed: of a filter
// or of several keys, in a scope with a policy or related policies, or of a
// row the write expects something of.
func (r *Core) keptRowOf(keys []Key, targetFilter *filter.FilterAST, scope updateScope, expect []Expectation) func(offset int) (string, []any, error) {
	if r.kept == nil || len(keys) != 1 || targetFilter != nil || !scope.policy.IsEmpty() || len(scope.related) > 0 || len(expect) > 0 {
		return nil
	}
	shape := rowShape{tenant: scope.tenant != nil, deleted: scope.includeDeleted}
	at := &r.kept.rows[shape.index()]
	row := at.Load()
	catalog := r.provider.published()
	if row == nil || row.catalog != catalog {
		row = r.keepRow(shape)
		row.catalog = catalog
		at.Store(row)
	}
	if !row.kept {
		return nil
	}
	values := r.rowValues(scope.tenant, keys[0])
	where := func(offset int) (string, []any, error) {
		sql, args, err := row.where.Of(values, offset)
		return sql, args, err
	}
	return where
}

// keepRow composes and compiles the WHERE of shape for its stand-ins, as
// keepGet does its get.
func (r *Core) keepRow(shape rowShape) *keptRow {
	composed := &keptRow{}
	row, ok := r.standInRow(shape)
	if !ok {
		return composed
	}
	scope := updateScope{tenant: row.tenant, includeDeleted: shape.deleted}
	filtered, err := r.updateFilter([]Key{row.key}, nil, scope)
	if err != nil {
		return composed
	}
	where, ok := sqlplan.KeepWhere(r.dialect, r.provider.typing(), r.Desc, filtered, scope.relations(), row.standIns)
	if !ok {
		return composed
	}
	kept := &keptRow{where: where, kept: true}
	return kept
}

// keptInsert is a create's insert: the columns it writes a value of, and its
// form over them.
type keptInsert struct {
	catalog *core.Catalog
	columns []string
	form    *sqlplan.InsertForm
}

// insertForm are the columns a create stamping stamps writes a value of
// (insertColumns), and the insert's form where the resource keeps it. It is
// nil for one compiled on every call: one that skips conflicts, or stamps a
// column by an expression of the call's, and one that does not compile, which
// then reports why.
func (r *Core) insertForm(stamps []backend.Stamp, skipsConflicts bool) ([]string, *sqlplan.InsertForm) {
	bySQL := slices.ContainsFunc(stamps, func(s backend.Stamp) bool {
		expressed := s.SQL != ""
		return expressed
	})
	if r.kept == nil || skipsConflicts || bySQL {
		columns := r.insertColumns(stamps)
		return columns, nil
	}
	insert := r.kept.insert.Load()
	catalog := r.provider.published()
	if insert == nil || insert.catalog != catalog {
		insert = r.keepInsert()
		insert.catalog = catalog
		r.kept.insert.Store(insert)
	}
	return insert.columns, insert.form
}

func (r *Core) keepInsert() *keptInsert {
	insert := &keptInsert{columns: r.insertColumns(nil)}
	req := backend.InsertRequest{Resource: r.Desc, Columns: insert.columns, Catalog: r.provider.typing()}
	form, err := sqlplan.CompileInsertForm(r.dialect, req)
	if err != nil {
		return insert
	}
	insert.form = form
	return insert
}

// standInRow is a row's key, under a scope and its tenant, that stand for
// each call's, and the same values as what a statement is compiled for, in
// the order of rowValues.
type standInRow struct {
	scope    Scope
	tenant   any
	key      Key
	standIns []sqlplan.StandIn
}

// standInRow is the row a statement of shape is composed for, bound as a
// call's scope and key are. It is false for a resource that takes none, whose
// statements are composed on every call.
func (r *Core) standInRow(shape rowShape) (standInRow, bool) {
	row := standInRow{scope: Scope{IncludeDeleted: shape.deleted}}
	if shape.tenant {
		row.scope.Tenant = r.standInTenant()
		tenant, err := r.bindTenant(row.scope)
		if err != nil {
			return standInRow{}, false
		}
		row.tenant = tenant
	}
	kc := r.keyColumns()
	key := make(Key, len(kc.types))
	for i, info := range kc.types {
		key[i] = standIn(info.Type, i+1)
	}
	target, err := r.keyTarget([]Key{key}, "stand-in key")
	if err != nil {
		return standInRow{}, false
	}
	row.key = target.Keys[0]
	infos := kc.types
	if row.tenant != nil && r.tenant != "" {
		tenant := r.columnTypeInfo(r.tenant)
		infos = slices.Concat([]core.TypeInfo{tenant}, infos)
	}
	for i, value := range r.rowValues(row.tenant, row.key) {
		row.standIns = append(row.standIns, sqlplan.StandIn{Value: value, Info: infos[i]})
	}
	return row, true
}

// rowValues are the values a statement of one row of r binds: the tenant,
// nil for none, where r's table holds it, then the key's.
func (r *Core) rowValues(tenant any, key Key) []any {
	values := make([]any, 0, len(key)+1)
	if tenant != nil && r.tenant != "" {
		values = append(values, tenant)
	}
	values = append(values, key...)
	return values
}

// standInTenant is a tenant every tenant column the resource reaches holds
// (tenantKey).
func (r *Core) standInTenant() string {
	kind := core.FieldTypeString
	for _, column := range r.tenantNode.key.columns {
		if column.info.Type != core.FieldTypeString {
			kind = column.info.Type
		}
	}
	text := fmt.Sprint(standIn(kind, 0))
	return text
}

// firstStandInInteger is the first stand-in integer: every integer column
// holds it and those after it.
const firstStandInInteger int64 = 83

// standIn is the n-th value that stands for a call's in a column of type t: no
// two are alike as text, whatever their types.
func standIn(t core.FieldType, n int) any {
	switch t {
	case core.FieldTypeInt:
		value := firstStandInInteger + int64(n)
		return value
	case core.FieldTypeUUID:
		value := fmt.Sprintf("0190a5f0-0000-7000-8000-%012d", n)
		return value
	}
	value := fmt.Sprintf("Stand-in É %d ", n)
	return value
}
