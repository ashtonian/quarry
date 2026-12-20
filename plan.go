package quarry

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// ColumnSQLType returns the SQL type a column is read and written as: its
// declaration (ColumnType); for a value type that declares none, the type
// its Go type implies (core.ImpliedSQLType: a civil date, an interval, an
// array of intervals); or the one its field's storage tag declares
// (core.SQLEnum for storage:"enum", and, for a document that writes
// itself, core.SQLJSONB for storage:"jsonb" and core.SQLJSON for
// storage:"json" or "text"). false means none: the column holds its Go
// type's own representation. The returned value cannot mutate the
// resource's metadata.
func (a *resourceAPI) ColumnSQLType(column string) (core.SQLType, bool) {
	sqlType, ok := engine.Of(a).ColumnSQLType(column)
	return sqlType, ok
}

// Columns is the projection every statement over the resource reads: a
// list's page, an update's RETURNING, and a repository's own reads of the
// table (Query). It is T's columns in field order, or the ReadColumns among
// them, table-qualified and quoted for the provider's dialect; a computed
// column (ReadExpr) is read through its expression and a column with a
// declared ColumnType as the dialect reads that type, each under the
// column's own name, so rows scan by name.
func (a *resourceAPI) Columns() []string {
	columns := engine.Of(a).Columns()
	return columns
}

// ColumnNames is the unqualified name of each Columns entry, in the same
// order: the name every row's value scans under.
func (a *resourceAPI) ColumnNames() []string {
	columnNames := engine.Of(a).ColumnNames()
	return columnNames
}

// PlanDescription describes a compiled plan for a log line or a trace
// attribute: its operation, its resource's table, and its stages in the
// order the provider runs them, each with the Go types of the parameters
// it binds. It holds no bound value and no SQL, which inlines
// request-derived numbers such as a page's LIMIT.
type PlanDescription = engine.PlanDescription

// Statement is one parameterized SQL statement.
type Statement = engine.Statement

// ListPlan is a list request compiled for its resource's provider
// (BuildList), or a count (BuildCount).
type ListPlan = engine.ListPlan

// BuildList compiles req under scope s into the statements List runs: the
// tenant floor (or governance), soft-delete masking and policy ANDed with
// the request's filter, the request's sort with the key as the final keyset
// column, the cursor's seek, search, and the count and facets when asked.
// The SQL is the provider's dialect's, its parameters typed by the catalog
// the provider's checks have read (Provider.Check), so that CockroachDB
// takes them in every pgx execution mode: on CockroachDB, a resource whose
// tables no check has read yet is ErrCatalogUnchecked, never a statement
// binding parameters CockroachDB types itself, so call Provider.Check once
// every resource is bound, then build. A nil req is a first page
// with no filter; a request another resource parsed, a WithPaths view's or
// its base's included, is ErrForeign. A request that expands relations
// (Expand) is refused: List and ListPartial read an expansion's rows,
// which BuildList compiles no statement for.
func (a *resourceAPI) BuildList(req *ListRequest, s Scope) (*ListPlan, error) {
	plan, err := engine.Of(a).BuildList((*engine.ListRequest)(req), engine.Scope(s))
	return plan, err
}

// Page builds the page from rows fetched with plan.Page, in query order:
// truncated to the limit, restored to presentation order after a backward
// seek, with has-next / has-previous and both cursors read from the rows'
// columns.
func (r *Resource[T]) Page(items []T, plan *ListPlan) (*filter.Page[T], error) {
	read, err := engine.Of(r).Core.PlanPage(engine.RowsOf(items), plan)
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[T](read)
	return page, nil
}

// PagePointers is Page for rows scanned as pointers.
func (r *Resource[T]) PagePointers(items []*T, plan *ListPlan) (*filter.Page[*T], error) {
	read, err := engine.Of(r).Core.PlanPage(engine.RowsOf(items), plan)
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[*T](read)
	return page, nil
}

// ReadPlan is a compiled read whose rows' related keys are read once the
// rows are known (IncludeQueries): a list's (ListPlan) or a get's
// (GetPlan).
type ReadPlan = engine.ReadPlan

// IncludeQueries returns, for each relation field plan includes, the
// statement reading its IDs for the owner keys (Key) of the rows plan
// read, a list's page or a get's rows, scoped as the read was. Read each
// one's rows with query.Scan, then attach the result with
// page.SetInclude(query.Field, rows). No keys need no statements.
func (a *resourceAPI) IncludeQueries(plan ReadPlan, ownerKeys []Key) ([]filter.IncludeQuery, error) {
	includeQueries, err := engine.Of(a).IncludeQueries(plan, ownerKeys)
	return includeQueries, err
}

// BuildFacets compiles a facets request (ParseFacets) under scope s into
// the facet statement Facets runs, the one BuildList compiles for a page
// asking for the same facets: the same filter, search, tenant floor,
// soft-delete masking and policy. A request naming no facets compiles to
// nil.
func (a *resourceAPI) BuildFacets(req *ListRequest, s Scope) (*filter.FacetQuery, error) {
	facetQuery, err := engine.Of(a).BuildFacets((*engine.ListRequest)(req), engine.Scope(s))
	return facetQuery, err
}

// ListQuery returns a ListQuery builder for the provider's dialect,
// pre-loaded with this type's filter, sort, and search schemas and the
// parser's config, so ListFilter input is held to the same limits, codec
// and clock as ParseFilter. When the type declares `quarry:"...,search"`
// fields, a ListSearch query composes the dialect's search predicate. A
// computed column (ReadExpr) compiles as its expression. Its parameters are
// typed as BuildList's are, by the catalog the provider's checks have read
// when it is called, and on CockroachDB it is ErrCatalogUnchecked until
// Provider.Check has read the resource's tables. The error is otherwise
// filter.NewListQuery's, for a key the list cannot end its keyset on.
func (a *resourceAPI) ListQuery() (*filter.ListQuery, error) {
	listQuery, err := engine.Of(a).ListQuery()
	return listQuery, err
}

// GetPlan is a get compiled for its resource's provider (BuildGet,
// BuildExists): the statement Get, GetMany or Exists runs, and the
// relations to read once its rows' keys are known.
type GetPlan = engine.GetPlan

// BuildGet compiles a get of keys under scope s into the statements Get
// and GetMany run, composed as they compose it, with opts: Rows, then
// IncludeQueries for Include once Rows' keys are known. ForUpdate locks
// the rows Rows returns until the transaction the caller runs it in ends.
// Get reads every column whatever req's field mask names, as BuildList's
// page does; a request that expands relations is refused, as BuildList
// refuses one, since Get reads an expansion's rows itself. More distinct
// keys than the resource's maximum page size is ErrTooManyRows, a key its
// columns cannot hold ErrKeyInvalid, a request another resource parsed
// ErrForeign. The SQL is the provider's dialect's, typed as BuildList's
// is by the catalog the provider's checks have read.
func (a *resourceAPI) BuildGet(req *GetRequest, keys []Key, s Scope, opts ...GetOption) (*GetPlan, error) {
	plan, err := engine.Of(a).BuildGet((*engine.GetRequest)(req), keys, engine.Scope(s), opts...)
	return plan, err
}

// ReplacePlan is a replace compiled for its resource's provider
// (BuildReplace): the update Replace runs, described under
// OperationReplace, and the judgment of the members its body named that
// it does not write (Judge).
type ReplacePlan[T any] struct {
	*UpdatePlan
	core *engine.Core
	held []engine.HeldMember
}

// Judges reports whether the replace's body named members it does not
// write, which Judge compares with the row as it stands: the plan then has
// Current, unless Owner writes no column (Assigns), when Owner's SELECT
// reads and locks the row Judge compares.
func (p *ReplacePlan[T]) Judges() bool {
	judges := len(p.held) > 0
	return judges
}

// Judge refuses the replace when a member its body named that it does not
// write differs from the stored value of targets, the row as it stands
// under its lock: E2092, or E2064 for a null that would clear a value no
// patch may clear, naming the first in member order, and nothing is to be
// written. Call it with the rows Current returned, before Owner runs, or
// for a plan without Current with the rows Owner returned, before
// Relations; then roll back on its error. A plan that judges nothing
// (Judges) passes every row.
func (p *ReplacePlan[T]) Judge(targets []T) error {
	err := p.core.JudgeHeld(p.held, engine.RowsOf(targets))
	return err
}

// BuildReplace compiles a replace of req over the row of key under scope s
// into the plan Replace runs, composed as Replace composes it, with opts
// and ctx passed to the DefaultFuncs of the members it resets. Run it in
// one transaction: Current, Lock and Conflict when the plan has them, then
// Judge of the rows Current returned, then Owner, then, for the keys of the
// rows Owner and Current returned, Relations, Touch and Reread (UpdatePlan);
// a plan without Current judges Owner's rows before Relations. Neither
// Current nor Owner returning a row is ErrNotFound: a replace never
// creates one. The SQL is the provider's dialect's, typed as BuildList's
// is by the catalog the provider's checks have read.
func (r *Resource[T]) BuildReplace(ctx context.Context, req *ReplaceRequest, key Key, s Scope, opts ...UpdateOption) (*ReplacePlan[T], error) {
	c := engine.Of(r).Core
	update, err := c.BuildReplace(ctx, req, key, engine.Scope(s), opts)
	if err != nil {
		return nil, err
	}
	plan := &ReplacePlan[T]{UpdatePlan: update, core: c, held: engine.HeldMembers(req)}
	return plan, nil
}

// QueryStatement runs st, a statement of the application's own over the
// resource's table that selects Columns, in the provider's dialect, and
// returns its rows scanned through the row contract (RowScanner). A row
// that fails to scan yields no rows at all.
func (r *Resource[T]) QueryStatement(ctx context.Context, st Statement) ([]T, error) {
	rows, err := engine.Of(r).Core.QueryStatement(ctx, st)
	if err != nil {
		return nil, err
	}
	items := engine.TypedRows[T](rows)
	return items, nil
}

// BuildCount compiles Count of req under s into the statements Count runs:
// a plan for no rows (ListPlan.NoRows) whose Count is the count, bounded by
// UpTo, or by the resource's TotalsUpTo for a parsed request, and whose
// Estimate reads the planner's estimate for a request for an estimated
// total, as BuildList's does. Its Describe names observe.OperationCount.
func (a *resourceAPI) BuildCount(req *ListRequest, s Scope, opts ...CountOption) (*ListPlan, error) {
	plan, err := engine.Of(a).BuildCount((*engine.ListRequest)(req), engine.Scope(s), opts...)
	return plan, err
}

// BuildExists compiles Exists of key under s into the statement it runs,
// composed as Exists composes it: a get plan whose Rows selects the key's
// columns alone, at most one row, which the check counts and never decodes,
// and which includes nothing, described under observe.OperationExists. It
// takes no lock. Its errors are BuildGet's for one key.
func (a *resourceAPI) BuildExists(key Key, s Scope, opts ...ExistsOption) (*GetPlan, error) {
	plan, err := engine.Of(a).BuildExists(key, engine.Scope(s), opts...)
	return plan, err
}

// CreatePlan is a create compiled for its resource's provider
// (BuildCreate): the statements Create runs, in one transaction.
type CreatePlan = engine.CreatePlan

// CreateChunk is one INSERT of a create's rows: the rows from First, Rows
// of them.
type CreateChunk = engine.CreateChunk

// BuildCreate compiles a create of rows under scope s for the resource's
// provider, composed as Create composes it, ctx passed to the resource's
// KeyGenerator and DefaultFuncs: Inserts, then Relations for the inserted
// rows' keys, then Reread, which under a policy (Admits) must return
// every row. The SQL is the provider's dialect's, typed as
// BuildList's is by the catalog the provider's checks have read.
func (a *resourceAPI) BuildCreate(ctx context.Context, rows []*CreateRequest, s Scope, opts ...CreateOption) (*CreatePlan, error) {
	plan, err := engine.Of(a).BuildCreate(ctx, rows, engine.Scope(s), opts...)
	return plan, err
}

// UpdatePlan is a patch compiled for its resource's provider
// (BuildUpdate): the statements Update runs, in one transaction.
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
type UpdatePlan = engine.UpdatePlan

// BuildUpdate compiles a patch into the statement that applies it to target
// under scope s: the patch's SET clause, then a WHERE of the floor a list in
// s reads (the tenant, live rows only, s.Policy) and the target, then
// RETURNING the resource's Columns; SkipUnchanged also ANDs the patch's
// change predicate into the WHERE. A patch that writes members of a JSON document ANDs in the
// precondition RFC 6902 sets those operations as well, and is planned with
// Current and Conflict, so a target row it does not apply to fails the
// update, as ApplyValidatedPatch fails it, rather than being skipped. A
// tenant-scoped resource needs s.Tenant (ErrTenantRequired), which
// every tenant column it reaches must hold (ErrTenantInvalid), and one
// that declares neither TenantColumn nor Global refuses it
// (ErrTenantUnbound); a patch or a
// ByFilter filter the resource did not parse is ErrForeign; a zero Target
// is ErrNoTarget, and a key the key columns cannot hold ErrKeyInvalid;
// Governance or IncludeDeleted is ErrWriteScope. Update runs the plan;
// the SQL is the provider's dialect's, typed as BuildList's is by the
// catalog the provider's checks have read, and refused as BuildList is
// with ErrCatalogUnchecked on CockroachDB before Provider.Check has read
// the resource's tables.
func (a *resourceAPI) BuildUpdate(p patch.Input, target Target, s Scope, opts ...UpdateOption) (*UpdatePlan, error) {
	plan, err := engine.Of(a).BuildUpdate(p, target, engine.Scope(s), opts...)
	return plan, err
}

// UpdateBatchPlan is a batch of row updates compiled for its resource's
// provider (BuildUpdateBatch): the statements UpdateBatch runs, in one
// transaction, every chunk's Current read and checked before any Owner.
type UpdateBatchPlan = engine.UpdateBatchPlan

// UpdateBatchChunk contains one bounded preimage read and its optional update.
// Owner returns changed rows; absent changed keys retain their Current images.
type UpdateBatchChunk = engine.UpdateBatchChunk

// BuildUpdateBatch compiles distinct column patches through the same typed
// expressions, tenant/live floors, options and catalog as BuildUpdate. A
// batch of more rows than its MaxRows (Limits) is ErrTooManyRows; a row's
// patch the resource did not parse is ErrForeign, and a row key the key
// column cannot hold ErrKeyInvalid; relation changes and identity-column
// writes fail before a plan is returned. Each statement binds at most the
// batch's MaxParameters, the dialect's budget when zero. UpdateBatch runs
// the plan.
func (a *resourceAPI) BuildUpdateBatch(rows []RowUpdate, scope Scope, opts ...UpdateOption) (*UpdateBatchPlan, error) {
	plan, err := engine.Of(a).BuildUpdateBatch(engineRowUpdates(rows), engine.Scope(scope), opts...)
	return plan, err
}

// DeletePlan is a delete compiled for its resource's provider
// (BuildDelete): a soft delete's update, or a hard delete's statements,
// which Delete runs in one transaction.
type DeletePlan = engine.DeletePlan

// BuildDelete compiles a delete of target under scope s as Delete runs it:
// on a resource with a deleted column and without Hard, the update that
// soft-deletes the target's live rows (DeletePlan.Soft); otherwise the
// statements that remove the target's rows and their pairs, under the
// floor a list in s reads (the tenant, live rows unless
// s.IncludeDeleted, s.Policy). Its refusals are Delete's.
func (a *resourceAPI) BuildDelete(target Target, s Scope, opts ...DeleteOption) (*DeletePlan, error) {
	plan, err := engine.Of(a).BuildDelete(target, engine.Scope(s), opts...)
	return plan, err
}

// BuildRestore compiles a restore of target under scope s as Restore runs
// it: the update that clears the deleted column of the target's rows,
// deleted or not, stamps UpdatedAt and counts the version, guarded by its
// change predicate, so a live row is read (UpdatePlan.Current) and left
// unchanged. Its refusals are Restore's.
func (a *resourceAPI) BuildRestore(target Target, s Scope, opts ...UpdateOption) (*UpdatePlan, error) {
	plan, err := engine.Of(a).BuildRestore(target, engine.Scope(s), opts...)
	return plan, err
}

// RowScanner reads the rows of one statement over the resource into T: a
// list's page, an update's RETURNING or Current, or a repository's own
// read of Columns. Every such statement reads ColumnNames in order, so
// the scanner holds one rule per column, decided once when it is built, and
// a row pays only for its values. The resource scans its own statements'
// rows with one; a caller running a statement of its own over Columns
// builds one and scans with it. It is safe for concurrent use.
//
// A column lands in the field the resource compiled it from: the column
// tag (core.WithColumnTag, default db), else the column convention over the
// field's JSON name, with embedded structs promoted as encoding/json
// promotes them and nil embedded pointers allocated. Fields of columns the
// resource does not read (ReadColumns) stay zero. New refuses a read
// column no row can hold.
//
// A JSON document is decoded into its field once the driver's scan has
// returned, with presence and the member spelling encoding/json writes for
// the field's type checked: a row whose document fails either is not
// returned. NULL leaves the field zero. That holds for a column declared
// JSON or JSONB (ColumnType), for the columns ScanJSON names, and on
// SQLite, which stores them as JSON text, for every document and array
// field (core.TypeOf) whose type is not an sql.Scanner. A native array,
// declared or found by the catalog check, fills a list field with its
// elements, and a list type's own Scan reads only what its Value writes. A
// timestamp on SQLite is its text (core.FormatTimestamp) and is parsed. The
// provider's dialect says which values it stores as text
// (filter.Dialect.StoresAsText); New refuses a column of a type the dialect
// stores so and no scan decodes. The driver scans every other column into
// its field.
type RowScanner[T any] struct {
	rules *engine.RowRules
	// scans keeps the scan slots (*scanSlot[T]) of rows scanned one at a
	// time (Scan), so a row reuses an earlier one's destinations and
	// concurrent callers each scan with their own.
	scans sync.Pool
}

// ScanOption adjusts a RowScanner to what the driver learns from the
// statement's result.
type ScanOption = engine.ScanOption

// ScanJSON decodes the named columns as stored JSON documents, as a
// declared JSON column is. It is for a driver that learns from the result
// which columns hold JSON where the resource declares none: quarrypgx names
// the columns PostgreSQL reports as json or jsonb.
func ScanJSON(columns ...string) ScanOption {
	option := engine.ScanJSON(columns...)
	return option
}

// RowScanner builds the scanner for rows of a statement over Columns. A
// number an any receives in a JSON document is a json.Number of the stored
// digits. A ScanJSON column the resource does not read is an error.
func (r *Resource[T]) RowScanner(opts ...ScanOption) (*RowScanner[T], error) {
	c := engine.Of(r).Core
	rules, err := c.RowRules(opts...)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", c.Table, err)
		return nil, err
	}
	scanner := &RowScanner[T]{rules: &rules}
	return scanner, nil
}

// KeyScanner builds the scanner for rows that hold the key columns
// (PrimaryKey) alone, in key order: what a write plan's Lock returns
// (UpdatePlan.Lock, DeletePlan.Lock), whose rows' keys the plan's later
// statements are rendered for (UpdatePlan.Owner, DeletePlan.Owner).
func (r *Resource[T]) KeyScanner() (*KeyScanner[T], error) {
	c := engine.Of(r).Core
	rules, err := c.RowRulesOver(c.PK)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", c.Table, err)
		return nil, err
	}
	scanner := &KeyScanner[T]{core: c, rows: &RowScanner[T]{rules: &rules}}
	return scanner, nil
}

// KeyScanner reads rows of a resource's key columns as their keys
// (Resource.KeyScanner). It is safe for concurrent use, as RowScanner is.
type KeyScanner[T any] struct {
	core *engine.Core
	rows *RowScanner[T]
}

// Scan reads one row's key: each key column scanned as RowScanner scans a
// row's key fields, then the row's Key (Resource.Key).
func (s *KeyScanner[T]) Scan(scan func(dest ...any) error) (Key, error) {
	item, err := s.rows.Scan(scan)
	if err != nil {
		return nil, err
	}
	key, err := s.core.KeyOf(reflect.ValueOf(item))
	return key, err
}

// Scan reads one row. scan is the driver's row scan (sql.Rows.Scan,
// pgx.Rows.Scan), called once with one destination per column; drivers
// name the column that failed in its error. Stored documents are decoded
// once scan has returned, so a type's own UnmarshalJSON runs outside the
// driver's scan: a panic in it unwinds through rows the driver can still
// close (database/sql's Rows.Close waits forever after a panic inside
// Rows.Scan).
func (s *RowScanner[T]) Scan(scan func(dest ...any) error) (T, error) {
	slot, pooled := s.scans.Get().(*scanSlot[T])
	if !pooled {
		slot = &scanSlot[T]{scan: engine.NewRowScan(s.rules)}
	}
	err := slot.scan.Row(reflect.ValueOf(&slot.item).Elem(), scan)
	item := slot.item
	// A panic above drops slot rather than pool it part way through a row.
	var zero T
	slot.item = zero
	slot.scan.Release()
	s.scans.Put(slot)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", s.rules.Table, err)
		return zero, err
	}
	return item, nil
}

// scanSlot is a pooled scan state and the row it scans into, which Scan
// returns a copy of: a row scanned there, already on the heap, allocates
// only what its values hold.
type scanSlot[T any] struct {
	scan *engine.RowScan
	item T
}
