//go:build integration

package kit

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// The capability matrix (docs/reference/capabilities.md): what a request asks of a
// provider, against each engine, each cell linking the cases that execute
// it there. A case declares the capabilities it executes (Case.Covers),
// and a capability declares the engines that do not implement it
// (CapabilityRow.Support). A case that asserts a refusal asks the
// declaration whether to expect one (SQLBackend.Supports) instead of
// naming an engine, so the matrix cannot claim what an engine does not do.

// Capability is a row of the capability matrix, as the matrix names it.
type Capability string

// Support is what an engine does with a capability.
type Support string

const (
	// Implemented means the engine runs the capability as the guides
	// describe.
	Implemented Support = "implemented"
	// Experimental means the engine runs it under a contract that may
	// still change.
	Experimental Support = "experimental"
	// Unsupported means the engine refuses it before anything runs.
	Unsupported Support = "unsupported"
)

// The capabilities that are neither a field type's filters (FilterOn) nor
// a JSON Patch operation (PatchOp).
const (
	Logical       Capability = "`$and`, `$or`, `$not`"
	JSONPaths     Capability = "Declared JSON paths"
	SortsAndPages Capability = "Sorts and keyset pages, both ways"
	OffsetPages   Capability = "Offset paging (`quarry.OffsetPaging`)"
	CompositeKeys Capability = "Composite primary keys"
	NetworkKeys   Capability = "Primary keys of inet or cidr values"
	IntervalKeys  Capability = "Primary keys of interval values"
	EnumColumns   Capability = "Database enum columns (`storage:\"enum\"`), keys among them"
	Totals        Capability = "Totals (`include_total`)"
	// EstimatedTotals is the planner's estimate on PostgreSQL, and the
	// count on every other engine.
	EstimatedTotals Capability = "Estimated totals (`include_total=estimated`)"
	// Counts is a list's total alone, which equals the list's, and a
	// count bounded at n rows.
	Counts         Capability = "Counts alone, bounded or not (`Table.Count`, `quarry.UpTo`)"
	Search         Capability = "Substring search (`search`)"
	LanguageSearch Capability = "Stemmed full-text search (`SearchLanguage`)"
	Facets         Capability = "Terms and range facets"
	RelationFacets Capability = "Relation facets"
	PathFacets     Capability = "JSON path facets"
	Groups         Capability = "Groups and aggregates (`group_by`, `aggregate`)"
	Includes       Capability = "Includes (`include`)"
	Expansions     Capability = "Expansions (`expand`)"
	FieldMasks     Capability = "Field masks (`fields`)"
	ListBodies     Capability = "A list in a POST body"
	OneSnapshot    Capability = "One snapshot per list (`quarry.OneSnapshot`)"
	// Gets is a get's rows by key, reached as a list in its scope reaches
	// them.
	Gets         Capability = "Rows by key (`Resource.Get`, `Resource.GetMany`)"
	GetRelations Capability = "Includes and expansions of a get's rows (`quarry.Row`)"
	GetMasks     Capability = "Field masks of a get (`Resource.GetPartial`)"
	// Existence is whether a get would find a key's row, read without
	// the row.
	Existence Capability = "Existence by key, as a get finds the row (`Table.Exists`)"
	// Creates is a created row's composition: its request's members, its
	// defaults, its tenant and its stamps.
	Creates       Capability = "Rows from a create body or the server's, with their defaults (`Resource.Create`)"
	CreateBatches Capability = "Batches of rows, refused whole before any statement (`Table.ParseCreateBatch`)"
	GeneratedKeys Capability = "Keys a generator gives (`quarry.GeneratedKeys`)"
	// NamedOrGeneratedKeys is a created row's key named by its request or
	// given by the generator, one batch mixing both.
	NamedOrGeneratedKeys Capability = "Keys a create names or a generator gives (`quarry.ClientOrGeneratedKeys`)"
	CreateRelations      Capability = "The pairs of a created row's many-to-many relations"
	// CreatePolicies is a create held to its scope's policy: its rows read
	// back with their pairs, and refused unless the policy admits each.
	CreatePolicies Capability = "Rows the scope's policy admits, read back with their pairs (`quarry.Scope.Policy`)"
	// Upserts is a create's rows that conflict on its target, the key or
	// a declared unique constraint, left as they stand or merged into
	// under the create's scope, in one transaction.
	Upserts Capability = "Rows that conflict on the key or a unique constraint left or merged (`quarry.OnConflict`)"
	// Replaces is a row written whole: the members a body names, the
	// writable members it leaves out reset, its relations set exactly.
	Replaces Capability = "Rows replaced from a body or the server's row, absent members reset (`Resource.Replace`)"
	// ReplaceHolds is a replace body's members the replace does not write,
	// held to the stored row under its lock.
	ReplaceHolds Capability = "Members a replace does not write, held to the stored values (E2092)"
	// Deletes is a delete of rows by keys or a filter: soft-deleted, the
	// deleted column and UpdatedAt stamped, on a resource with a deleted
	// column; the keys it reaches no row of missing.
	Deletes Capability = "Rows soft-deleted by keys or a filter, the keys of none missing (`Resource.Delete`)"
	// HardDeletes is a delete that removes rows and their pairs.
	HardDeletes Capability = "Rows deleted with their pairs, soft-deleted rows purged (`quarry.Hard`)"
	// DeleteRules is what a hard delete does to a has-many's rows, and the
	// rule held to the schema's foreign key.
	DeleteRules Capability = "A has-many's rows restricted, cascaded, set to NULL or left (`quarry.OnDelete`)"
	// Restores is soft-deleted rows brought back.
	Restores   Capability = "Soft-deleted rows brought back, live rows left unchanged (`Resource.Restore`)"
	MergePatch Capability = "Merge Patch"
	// ServerPatches is a patch the server makes of a map, each member it names
	// written whole.
	ServerPatches   Capability = "The server's patches of whole members (`Table.ServerPatchMap`)"
	DocumentMembers Capability = "Document members (`/attrs/color`)"
	RelationWrites  Capability = "Relation membership changes"
	Batches         Capability = "Batches (`Resource.UpdateBatch`)"
	SkipUnchanged   Capability = "Skipping unchanged rows (`quarry.SkipUnchanged`)"
	Judges          Capability = "Rows judged before they are written (`quarry.Judge`)"
	Findings        Capability = "Broken constraints left to the judge (`quarry.WithPatchFindings`)"
	Stamps          Capability = "Stamps (`quarry.Stamp`)"
	DatabaseStamps  Capability = "Stamps the database evaluates (`quarry.StampSQL`)"
	Counters        Capability = "Counters (`quarry.Increment`)"
	Lifecycle       Capability = "Lifecycle columns (`quarry.UpdatedAt`)"
	Versions        Capability = "Version columns every change moves (`quarry.VersionColumn`)"
	WriteLimits     Capability = "Row bounds (`quarry.WriteLimits`, `quarry.WithLimits`)"
	// UniqueConstraints is a declared unique constraint: a write's
	// conflict with it, or with the key, reported alike by every provider,
	// and its declaration checked against the catalog.
	UniqueConstraints Capability = "Unique constraints and conflicts (`quarry.Unique`, `quarry.ErrConflict`)"
	// LiveUniqueConstraints is a unique constraint among the live rows
	// alone: a soft-deleted row's values free for another row, a restore
	// that would duplicate a live row's refused, an upsert conflicting
	// with live rows alone, and its partial index checked against the
	// catalog.
	LiveUniqueConstraints Capability = "Unique constraints among the live rows alone (`quarry.LiveUnique`)"
	// References is a belongs-to's foreign key: a write naming no row of
	// the target, or another tenant's, refused, and a hard delete of a row
	// one names restricted, by the schema's foreign key, held to the
	// declaration by the catalog check.
	References    Capability = "The rows a belongs-to names held to exist, in the writer's tenant (`quarry.BelongsTo`, `quarry.Unenforced`)"
	Tenants       Capability = "Tenants (`quarry.TenantColumn`)"
	SoftDeletes   Capability = "Soft-deleted rows (`quarry.DeletedColumn`)"
	FieldPolicies Capability = "Field policies (`filter.PolicyConstraint`)"
	Memberships   Capability = "Membership policies"
	RawPolicies   Capability = "Raw SQL policies (`filter.PolicyConstraint.RawSQL`)"
	ProviderTx    Capability = "The provider's (`Provider.Begin`, `Resource.In`)"
	ApplicationTx Capability = "The application's own (`quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`)"
	LockingReads  Capability = "Locking reads (`quarry.ForUpdate`)"
	Transact      Capability = "Transactions run again on a serialization failure (`Provider.Transact`)"
	// ApplicationWrites is the application's own statement committed with
	// what a route, or its own handler, writes.
	ApplicationWrites Capability = "A route's write beside the application's statements (`exchange.WithTransaction`, `StatementsIn`)"
	// RowTags is a row's state named for its ETag: alike for every read
	// of one state on every provider, and by the keys the scope relates.
	RowTags Capability = "Row tags (`rowtag.Version`, `rowtag.Digest`, an application's `exchange.Tagger`)"
	// ExpectedValues is a write of one key held, by its own statement, to
	// the values its caller read.
	ExpectedValues Capability = "Writes held to a version or a column's value (`quarry.ExpectVersion`, `quarry.Expect`, `RowUpdate.Expect`)"
	// GroupedWrites is a write of a filter's rows walked in bounded groups.
	GroupedWrites Capability = "Writes of a filter's rows in bounded groups (`quarry.Groups`)"
	// RequiredKeys is a write of keys refused whole when one names no row.
	RequiredKeys Capability = "Writes refused when a key names no row (`quarry.RequireAll`)"
	// ConditionalWrites is a write held to the If-Match and If-None-Match
	// its request names, against the state it replaces.
	ConditionalWrites Capability = "Writes under `If-Match` and `If-None-Match` (`exchange.Conditional`)"
	SQLBuilders       Capability = "SQL builders (`quarryplan.List`, `quarryplan.Facets`, `quarryplan.IncludeQueries`, `quarryplan.Page`, `quarryplan.PagePointers`, `quarryplan.ListQuery`, `quarryplan.Predicate`, `quarryplan.Get`, `quarryplan.Exists`, `quarryplan.Count`, `quarryplan.Create`, `quarryplan.Update`, `quarryplan.Replace`, `quarryplan.UpdateBatch`, `quarryplan.Delete`, `quarryplan.Restore`)"
	Statements        Capability = "The application's own statements (`quarryplan.QueryStatement`)"
	ComputedColumns   Capability = "Computed columns (`quarry.ReadExpr`)"
	DatabaseFills     Capability = "Columns the database fills (`quarry.DatabaseKeys`, `quarry.DatabaseDefault`)"
	// RelationFilters is the filters on a relation field, which take
	// its target key's operators.
	RelationFilters Capability = "relation"
)

// FilterOn is the capability of filtering a field of type ft by the
// operators its type takes (filter.OperatorsFor).
func FilterOn(ft core.FieldType) Capability {
	capability := Capability(ft)
	return capability
}

// PatchOp is the capability of updating a row by op.
func PatchOp(op patch.PatchOp) Capability {
	capability := Capability("JSON Patch `" + string(op) + "`")
	return capability
}

// CapabilityRow is a capability and what each engine does with it.
type CapabilityRow struct {
	Capability Capability
	// Support is what the engines it names do; every other engine
	// implements the capability.
	Support map[Kind]Support
}

// CapabilityTable is one table of the matrix: its rendered region in the
// guide and the name of its first column.
type CapabilityTable struct {
	Name, Header string
	Rows         []CapabilityRow
}

// refusedBy is the support of a capability the engines of each kind in ks
// refuse.
func refusedBy(ks ...Kind) map[Kind]Support {
	support := map[Kind]Support{}
	for _, k := range ks {
		support[k] = Unsupported
	}
	return support
}

// CapabilityTables are the matrix's tables, in the guide's order.
func CapabilityTables() []CapabilityTable {
	var filters []CapabilityRow
	for _, ft := range FieldTypes() {
		filters = append(filters, CapabilityRow{Capability: FilterOn(ft)})
	}
	filters = append(filters, CapabilityRow{Capability: RelationFilters})
	var patches []CapabilityRow
	for _, op := range patch.Ops() {
		row := CapabilityRow{Capability: PatchOp(op)}
		switch op {
		case patch.PatchOpMove, patch.PatchOpCopy, patch.PatchOpTest:
			// An update composes into one statement per row, which none
			// of them compiles to: each is refused (E2070, E2068).
			row.Support = refusedBy(Kinds()...)
		}
		patches = append(patches, row)
	}
	tables := []CapabilityTable{
		{Name: "capabilities-filters", Header: "Type", Rows: filters},
		{Name: "capabilities-lists", Header: "List", Rows: []CapabilityRow{
			{Capability: Logical},
			{Capability: JSONPaths},
			{Capability: SortsAndPages},
			{Capability: OffsetPages},
			{Capability: CompositeKeys},
			// CockroachDB orders an INET by its prefix length before its
			// network (filtersql.Cockroach); no backend shares an
			// interval's equality (core.ErrIntervalKey).
			{Capability: NetworkKeys, Support: refusedBy(Cockroach)},
			{Capability: IntervalKeys, Support: refusedBy(Kinds()...)},
			{Capability: EnumColumns},
			{Capability: Totals},
			{Capability: EstimatedTotals},
			{Capability: Counts},
			{Capability: Search},
			{Capability: LanguageSearch, Support: refusedBy(SQLite)},
			{Capability: Facets},
			{Capability: RelationFacets},
			{Capability: PathFacets},
			{Capability: Groups},
			{Capability: Includes},
			{Capability: Expansions},
			{Capability: FieldMasks},
			{Capability: ListBodies},
			{Capability: OneSnapshot},
		}},
		{Name: "capabilities-gets", Header: "Get", Rows: []CapabilityRow{
			{Capability: Gets},
			{Capability: GetRelations},
			{Capability: GetMasks},
			{Capability: Existence},
		}},
		{Name: "capabilities-creates", Header: "Create", Rows: []CapabilityRow{
			{Capability: Creates},
			{Capability: CreateBatches},
			{Capability: GeneratedKeys},
			{Capability: NamedOrGeneratedKeys},
			{Capability: CreateRelations},
			{Capability: CreatePolicies},
			{Capability: Upserts},
		}},
		{Name: "capabilities-replaces", Header: "Replace", Rows: []CapabilityRow{
			{Capability: Replaces},
			{Capability: ReplaceHolds},
		}},
		{Name: "capabilities-deletes", Header: "Delete", Rows: []CapabilityRow{
			{Capability: Deletes},
			{Capability: HardDeletes},
			{Capability: DeleteRules},
		}},
		{Name: "capabilities-restores", Header: "Restore", Rows: []CapabilityRow{
			{Capability: Restores},
		}},
		{Name: "capabilities-updates", Header: "Update", Rows: append(patches, []CapabilityRow{
			{Capability: MergePatch},
			{Capability: DocumentMembers},
			{Capability: ServerPatches},
			{Capability: RelationWrites},
			{Capability: Batches},
			{Capability: SkipUnchanged},
			{Capability: Judges},
			{Capability: Findings},
			{Capability: Stamps},
			{Capability: DatabaseStamps},
			{Capability: Counters},
			{Capability: Lifecycle},
			{Capability: Versions},
			{Capability: WriteLimits},
			{Capability: UniqueConstraints},
			{Capability: LiveUniqueConstraints},
			{Capability: References},
		}...)},
		{Name: "capabilities-scopes", Header: "Scope", Rows: []CapabilityRow{
			{Capability: Tenants},
			{Capability: SoftDeletes},
			{Capability: FieldPolicies},
			{Capability: Memberships},
			{Capability: RawPolicies},
		}},
		{Name: "capabilities-transactions", Header: "Transaction", Rows: []CapabilityRow{
			{Capability: ProviderTx},
			{Capability: ApplicationTx},
			{Capability: LockingReads},
			{Capability: Transact},
			{Capability: ApplicationWrites},
		}},
		{Name: "capabilities-conditions", Header: "Condition", Rows: []CapabilityRow{
			{Capability: RowTags},
			{Capability: ExpectedValues},
			{Capability: RequiredKeys},
			{Capability: GroupedWrites},
			{Capability: ConditionalWrites},
		}},
		{Name: "capabilities-sql", Header: "Operation", Rows: []CapabilityRow{
			{Capability: SQLBuilders},
			{Capability: Statements},
			{Capability: ComputedColumns},
			{Capability: DatabaseFills},
		}},
	}
	return tables
}

// FieldTypes are core's field types, in its declaration order, each a row
// of the matrix's filters (TestCapabilityMatrix holds the list to core's).
func FieldTypes() []core.FieldType {
	types := []core.FieldType{
		core.FieldTypeString, core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal, core.FieldTypeBool,
		core.FieldTypeTimestamp, core.FieldTypeDate, core.FieldTypeTime, core.FieldTypeInterval,
		core.FieldTypeInet, core.FieldTypeCIDR, core.FieldTypeMACAddr, core.FieldTypeUUID, core.FieldTypeBytes,
		core.FieldTypeJSON, core.FieldTypeArray, core.FieldTypeObject, core.FieldTypeAny, core.FieldTypeGeo,
	}
	return types
}

// On is what engine k does with the row's capability.
func (r CapabilityRow) On(k Kind) Support {
	s, ok := r.Support[k]
	if !ok {
		return Implemented
	}
	return s
}

// Supports reports whether b's engine runs c, as the matrix declares: a
// case asserting a refusal asks this instead of naming the engine. A
// capability's first row stands for it; TestCapabilityMatrix holds each
// capability to one row.
func (b SQLBackend) Supports(c Capability) bool {
	for _, table := range CapabilityTables() {
		for _, row := range table.Rows {
			if row.Capability == c {
				supports := row.On(b.Engine) != Unsupported
				return supports
			}
		}
	}
	panic(fmt.Sprintf("corpus: the capability matrix has no row %q", c))
}
