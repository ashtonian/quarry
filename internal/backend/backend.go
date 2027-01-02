// Package backend is the contract between quarry's engine (internal/engine)
// and the SQL executor its providers share (internal/sqlexec). The engine
// composes every request (filtersql.ComposedList for a list; an update's
// filter, keys, patch and options) over the resource's descriptor
// (Resource), whose SQL text it renders for the provider's dialect, scans
// every row into the resource's type and builds every page and result. The
// executor (internal/sqlexec.Executor) compiles each request to SQL through
// internal/sqlplan, sends its statements over the transport of the
// provider's module (quarrysql, quarrypgx, quarrycrdb) and hands every
// result's rows to a sink the engine implements (ListSink, UpdateSink,
// BatchSink, InsertSink, DeleteSink, QuerySink), so it imports neither the
// engine nor the root package. Each request runs as a Request whose stages
// the executor and the transport report to the observer the provider was
// opened with (Observing). The package imports filter, patch, core and
// observe alone, and is internal so that only quarry's own packages open a
// provider.
package backend

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// Rows are one result's rows as a provider reads them.
type Rows interface {
	filtersql.Rows
	// Documents names the result's columns that hold JSON documents by the
	// type the database reports for each, which a row scan decodes as
	// documents whatever the resource declares: PostgreSQL's json and jsonb,
	// and a type of text for one of inText, the columns whose fields hold a
	// document no driver reads from text. Nil from a database that reports
	// no column types (SQLite).
	Documents(inText []string) []string
}

// Resource is a resource's descriptor: what an executor knows of the table
// every request it runs reads. The engine builds it once, when the
// resource is built (quarry.New, and quarry.Resource.WithPaths for a
// view), and nothing writes it after.
type Resource struct {
	Table string
	// Columns are the columns the resource reads, in scan order: every row
	// handed to a sink holds these, in this order.
	Columns []string
	// Key are the key columns, in key order, and KeyTypes their types with
	// the storage each declares.
	Key      []string
	KeyTypes []core.TypeInfo
	// TableColumns are every column of the resource's type, in field
	// order, each with its type and the storage it declares: the columns
	// the catalog check and an insert type. Columns are among them.
	TableColumns []Column
	// Tenant and Deleted are the tenant and soft-delete columns, "" for
	// none.
	Tenant  string
	Deleted string
	// Schema is the filter schema: the fields, system fields and relations
	// the composed filters name.
	Schema *filter.ResourceSchema
	// PatchRelations are the many-to-many relations the resource's patches
	// write that Schema does not hold, by field name: a field patched but
	// not filtered (`quarry:"patch"`), or a relation path a patch schema
	// was customized with. Schema holds every other relation a patch
	// writes, one a model declares (quarry.Related) included.
	PatchRelations map[string]*core.RelationSchema
	// Computed reports whether the resource reads a column through an
	// expression (quarry.ReadExpr).
	Computed bool
	// KeyOption is the option that declared Key, as a refusal names it, and
	// KeyUnverified reports a key declared for reads alone
	// (quarry.UnverifiedKey): the catalog check holds any other to a unique
	// index of the table (UniqueIndex.ProvesKey).
	KeyOption     string
	KeyUnverified bool
	// Unique are the unique constraints the resource declares
	// (quarry.Unique), which the application's migrations create: the
	// catalog check requires each, and every provider names a violation
	// by them (ConstraintError).
	Unique []Unique
	// References are the belongs-to relations the resource declares, by
	// field name: the rows its rows name, which an enforced reference's
	// foreign key holds.
	References []Reference
	// Filled are the columns of Table a create leaves to the database
	// (quarry.DatabaseKeys' key columns but the tenant's,
	// quarry.DatabaseDefault's), in field order: the catalog check requires
	// the database to fill each (core.CatalogColumn.HasDefault).
	Filled []FilledColumn
	// Members are the members a client's body may carry, by column, which
	// a NOT NULL violation names its member by (violation.Error).
	Members WriteMembers
	// SQL is the SQL text the resource's statements are compiled around,
	// which the engine renders for the provider's dialect.
	SQL SQLResource
}

// FilledColumn is a column a create leaves to the database, and the option
// that declares it so, as a refusal names it: DatabaseKeys(), or
// DatabaseDefault("state").
type FilledColumn struct {
	Column string
	Option string
}

// Reference is a belongs-to a resource declares (quarry.BelongsTo): each
// of its rows names the row of Table whose Referenced columns hold what
// its Columns hold, paired by position.
type Reference struct {
	// Relation is the relation's field name.
	Relation   string
	Columns    []string
	Table      string
	Referenced []string
	// Tenant is Table's tenant column, which holds the naming row's tenant
	// (Resource.Tenant) when the reference holds the tenant: both tables
	// are tenant-scoped and the relation is not policy-scoped. "" when it
	// holds none.
	Tenant string
	// Enforced reports a reference the schema's foreign key holds, one
	// that is not quarry.Unenforced: the catalog check requires the
	// foreign key.
	Enforced bool
	// Inverse reports that the model declares the has-many over the same
	// columns (core.RelationSchema.Inverse), whose OnDelete decides what
	// deleting a row of Table does to the rows naming it. Without one,
	// such a delete is restricted, as a foreign key's default restricts it.
	Inverse bool
}

// Unique is a unique constraint a resource declares: its name, as the
// database names it, and its columns, in declared order.
type Unique struct {
	Name    string
	Columns []string
	// LiveOn is the deleted column of a constraint among the live rows
	// alone (quarry.LiveUnique), whose index is partial on it being NULL;
	// empty for one over every row.
	LiveOn string
}

// Violation is a statement's violation of a constraint as its driver
// reports it: the constraint's name where the database reports one, its
// columns where it reports them instead (SQLite's unique constraints, and
// the column of a NOT NULL violation), and the driver's error. One of
// quarryerr.ConstraintRange reports neither, but for the index an entry was too
// long for, where the database names it.
type Violation struct {
	Kind       quarryerr.ConstraintKind
	Constraint string
	Columns    []string
	// Table is the table the database names, whose columns a violation
	// reported by them names; "" where it names none.
	Table string
	// TooLong marks a value refused by a size limit of the database's own, such
	// as an index entry's, whatever length its column declares.
	TooLong bool
	Err     error
}

// CommitViolation is v, a violation the COMMIT of a transaction a caller
// holds raised, as the error it returns. The transaction may hold any
// number of writes, so it names what the database reports and no resource's
// constraint, member or row.
func CommitViolation(v Violation) error {
	err := &quarryerr.ConstraintError{Table: v.Table, Kind: v.Kind, Constraint: v.Constraint, Columns: v.Columns, Index: -1, Err: v.Err}
	return err
}

// WriteMembers are the JSON names of the row's members a client's body
// may carry, by column: a create's body, and a patch's or a replace
// body's. A NOT NULL violation of a column among a write's names its
// member (Resource.ConstraintError), which the client left without a
// value; any other column is the server's to fill.
type WriteMembers struct {
	Create map[string]string
	Update map[string]string
}

// Patched are the members of Update the patches write, by column: those a
// path the patches' operations write (patch.ParsedPatch.AffectedPaths)
// starts with. An update leaves every other column as it found it, so a
// NULL the database refuses there is no value the update gave.
func (m WriteMembers) Patched(patches ...*patch.ParsedPatch) map[string]string {
	written := map[string]struct{}{}
	for _, p := range patches {
		if p == nil {
			continue
		}
		for _, path := range p.AffectedPaths() {
			tokens, err := core.ParsePointer(path)
			if err != nil || len(tokens) == 0 {
				continue
			}
			written[tokens[0]] = struct{}{}
		}
	}
	patched := map[string]string{}
	for column, member := range m.Update {
		_, wrote := written[member]
		if wrote {
			patched[column] = member
		}
	}
	return patched
}

// SameColumns reports whether a and b name the same columns, in any
// order: a unique index's columns hold one value however they are
// ordered.
func SameColumns(a, b []string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	sortedA := slices.Sorted(slices.Values(a))
	sortedB := slices.Sorted(slices.Values(b))
	same := slices.Equal(sortedA, sortedB)
	return same
}

// Relations yields the relations res's statements reach, by field name:
// Schema's relation fields, then PatchRelations, in no order.
func (r *Resource) Relations() iter.Seq2[string, *core.RelationSchema] {
	relations := func(yield func(string, *core.RelationSchema) bool) {
		if r.Schema != nil {
			for name, f := range r.Schema.Fields {
				if f.Relation != nil && !yield(name, f.Relation) {
					return
				}
			}
		}
		for name, rel := range r.PatchRelations {
			if !yield(name, rel) {
				return
			}
		}
	}
	return relations
}

// Tables yields the tables res's statements name: its own, then each
// relation's (Relations) join table and target table, a table several
// relations name once for each.
func (r *Resource) Tables() iter.Seq[string] {
	tables := func(yield func(string) bool) {
		if !yield(r.Table) {
			return
		}
		for _, rel := range r.Relations() {
			if !yield(rel.JoinTable) {
				return
			}
			if rel.TargetTable != "" && !yield(rel.TargetTable) {
				return
			}
		}
	}
	return tables
}

// Column is one column of a resource's table and the type its values hold.
type Column struct {
	Name string
	Type core.TypeInfo
	// Field is the Go field the column is read into, and MaxLen the most
	// characters the field declares of its string, or of each of its strings
	// (maxlen), nil for none.
	Field  string
	MaxLen *int
}

// SQLResource is the SQL text a resource's descriptor carries, rendered
// once for the provider's dialect.
type SQLResource struct {
	// Projection selects Columns, each table-qualified and quoted, a
	// computed column through its expression, each under its own name.
	Projection string
	// Terms are Projection's terms, one per Columns entry in its order,
	// for a list that reads some of the columns (ListRequest.Columns).
	Terms []string
}

// ListRequest is a composed list or facets request.
type ListRequest struct {
	Resource *Resource
	// List is the composed list: its filter with the floor and policy
	// merged in, keyset, cursor, limit, search, count and facets, and the
	// scope its relations are reached under.
	List *filtersql.ComposedList
	// NoRows asks for no page, only the count and the facets the list
	// asks for (quarry.ListRequest.NoRows): no page statement or stage
	// runs, and neither do the includes and expansions, which have no
	// owners.
	NoRows bool
	// Include names the relation fields whose related keys the page
	// carries.
	Include []string
	// IncludeLimits is the per-owner cap of each included relation that
	// is not filtersql.DefaultMaxIncludePerRelation (quarry.IncludeKeys).
	IncludeLimits map[string]int
	// EstimateThreshold is the estimate below which an estimated total is
	// counted exactly (quarry.EstimateThreshold, quarry.ExactBelow).
	EstimateThreshold int64
	// Snapshot asks for every part of a list (page, count, facets and
	// includes) to read one snapshot of the database (quarry.OneSnapshot).
	Snapshot bool
	// Lock asks for the page's rows to be locked until the transaction the
	// request runs in ends (quarry.ForUpdate): a get's, which counts and
	// facets nothing. An executor whose writer holds every other writer off
	// for a transaction's life takes no lock of its own.
	Lock bool
	// Columns are the columns the page's rows hold, a subsequence of
	// quarryplan.Columns, for a list read under a field mask
	// (quarry.Resource.ListPartial): the mask's columns and the ones the
	// page needs, its key and keyset columns. Nil holds every column.
	Columns []string
	// Expand are the relations whose related rows the page carries beside
	// their keys; none of them is in Include.
	Expand []Expansion
	// Catalog is what the database's catalog declares of the tables the
	// request's statements name, as the provider's check read it: a SQL
	// executor compiles for its dialect typed by it
	// (filtersql.Dialect.WithCatalog). Nil where the provider reads no
	// catalog, or has read none yet.
	Catalog core.Catalog
	// Op is the operation the list's stages report under: the verb that
	// composed it, quarry.Resource.Get's OperationGet for a get; empty for
	// a list (Operation).
	Op observe.Operation
}

// IncludeLimit is the per-owner cap of the included relation field:
// IncludeLimits', or filtersql.DefaultMaxIncludePerRelation.
func (r ListRequest) IncludeLimit(field string) int {
	limit, ok := r.IncludeLimits[field]
	if !ok {
		return filtersql.DefaultMaxIncludePerRelation
	}
	return limit
}

// Operation is the operation the list's stages report under: Op, or
// OperationList for a list.
func (r ListRequest) Operation() observe.Operation {
	if r.Op == "" {
		return observe.OperationList
	}
	return r.Op
}

// Expansion is a relation a list expands (quarry.Expandable): the related
// keys of the page's rows, read as an include of Relation is read and
// capped at PerOwner keys an owner, and the rows of Target those keys
// name. An executor reads both from the page's keys (ListSink.Keys) and
// one snapshot, hands the rows, of Columns, to ListSink.Expanded and the
// keys to ListSink.Include.
type Expansion struct {
	// Path names the expansion on the page (_relations, _expanded): the
	// relation, or a path's relations joined by ".".
	Path string
	// Parent is the index in ListRequest.Expand of the expansion whose rows
	// own this one's, and -1 where the page's rows do. A parent precedes the
	// expansions of its rows.
	Parent int
	// RowTenant is the owner's column holding its tenant, which holds the
	// related rows to that tenant under a list whose rows span tenants
	// (filtersql.RelationScope.RowTenant); empty where the owner holds none
	// or the list scopes relations another way.
	RowTenant string
	// Relation is the relation as an include reads it, its name the
	// field's ExternalName: the resource's has-many or many-to-many field,
	// or for a belongs-to a relation of the owner's key with the target's
	// key its foreign key holds, through the owner's own table.
	Relation *filter.FieldSchema
	// Target is the related resource's descriptor.
	Target *Resource
	// Columns are the columns the related rows hold, a subsequence of
	// Target.Columns holding its key; nil holds every column.
	Columns []string
	// PerOwner is the most related keys, and rows, an owner carries.
	PerOwner int
}

// QueryRequest is a statement of the application's own over the resource's
// table, selecting its Columns (quarryplan.QueryStatement).
type QueryRequest struct {
	Resource *Resource
	SQL      string
	Args     []any
}

// UpdateRequest is a composed update.
type UpdateRequest struct {
	Resource *Resource
	// Where selects the target rows: the floor a list in the same scope
	// reads (the tenant, live rows, the policy), ANDed with the target.
	Where *filter.FilterAST
	// WhereSQL is Where compiled, for an update whose resource keeps it
	// compiled: the condition, its placeholders after offset ones, and its
	// arguments. Where is then nil, and where WhereSQL is nil the executor
	// compiles Where.
	WhereSQL func(offset int) (string, []any, error)
	// Expected is what Where holds the row of a one-key target to beyond
	// the target itself, nil for an update that expects nothing.
	Expected *Expectation
	// Keys are the target's keys, each normalized to its key columns'
	// types, when the target is keys; nil when it is a filter.
	Keys []core.Key
	// Relations is the scope Where's relation predicates and the patch's
	// relation changes reach related rows under.
	Relations filtersql.RelationScope
	Patch     *patch.ParsedPatch
	Options   UpdateOptions
	// MaxRows bounds a filter target, when Keys is nil: the executor reads
	// at most MaxRows+1 of its rows, under the lock it takes, before it
	// writes, and refuses the update with quarry.ErrTooManyRows when it
	// finds more, as it does an update that would write more. Positive for
	// a filter target; a key target names a row a key, and the resource
	// bounds its keys before composing it.
	MaxRows int
	// MaxPairs bounds the junction rows the patch's relation operations
	// name: the target's rows times the keys the operations name, summed.
	// A key target past it is refused before any statement runs; a filter
	// target holds at most MaxPairs over those keys rows, a tighter bound
	// than MaxRows that the executor holds it to as it holds MaxRows. Zero
	// bounds nothing.
	MaxPairs int
	// Catalog types the update's statements (ListRequest.Catalog).
	Catalog core.Catalog
	// Constraints name what a violation the database reports by its
	// constraint alone violated (Resource.ConstraintError).
	Constraints Constraints
	// Operation is the operation the update's stages are reported under: a
	// replace's (observe.OperationReplace), or observe.OperationUpdate when
	// it is empty.
	Operation observe.Operation
	// Judged asks the executor to hand the sink the target rows as they
	// stand, under the update's lock and before anything is written, and
	// to stop when the sink refuses them (UpdateSink.Judge). A batch's are
	// always handed over, since it reads them all (BatchSink.Judge).
	Judged bool
	// RequireAll asks the executor to stop when the sink finds a key of Keys
	// that reached no row (UpdateSink.Require), once the statement that
	// reaches the rows has run: before anything is written where that
	// statement locks them, and before the transaction commits where the
	// write's own statement reaches the row of a single key.
	RequireAll bool
}

// Op is the operation the update's stages are reported under
// (UpdateRequest.Operation).
func (r UpdateRequest) Op() observe.Operation {
	if r.Operation == "" {
		return observe.OperationUpdate
	}
	return r.Operation
}

// ErrTooManyRows is a write whose target holds more rows than its bound
// (UpdateRequest.MaxRows), refused with nothing written, or a get of more
// keys than one page reads (quarry.ErrTooManyRows).
var ErrTooManyRows = errors.New("more rows than the call's bound")

// TooManyRows is ErrTooManyRows for an update of table bounded at max rows.
func TooManyRows(table string, max int) error {
	err := fmt.Errorf("quarry: %s: the target holds more than %d rows: %w", table, max, ErrTooManyRows)
	return err
}

// TooManyPairs is the E2098 of a write of table whose membership changes
// name pairs junction rows or more, past max (quarry.Limits.MaxPairs),
// relation's changes taking them past it (Details[quarryerr.DetailField]), with
// opts beside its details: it matches ErrTooManyRows, and nothing is
// written.
func TooManyPairs(table, relation string, pairs, max int, opts ...quarryerr.ErrorOption) error {
	cause := fmt.Errorf("quarry: %s: the write's membership changes name %d or more junction rows, past %d at relation %s: %w", table, pairs, max, relation, ErrTooManyRows)
	opts = append(opts, quarryerr.WithField(relation), quarryerr.WithDetail(quarryerr.DetailCount, pairs), quarryerr.WithDetail(quarryerr.DetailLimit, max), quarryerr.WithCause(cause))
	message := fmt.Sprintf("the write's membership changes name %d or more junction rows, past the %d one write names at relation %s", pairs, max, relation)
	refused := quarryerr.NewError(quarryerr.CodeTooManyRows, message, opts...)
	return refused
}

// RelationKeys are the keys ops name, summed: the junction rows they write
// or remove for each row they apply to. A replace's removal of the members
// it leaves out is not counted: the pairs stored bound it, not the
// request.
func RelationKeys(ops []patch.RelationPatchOp) int {
	keys := 0
	for _, op := range ops {
		keys += len(op.Values)
	}
	return keys
}

// RelationPairs are the junction rows ops name for rows rows, rows times
// each operation's keys summed in order, and the relation whose operation
// takes the sum past max: the relation TooManyPairs names, empty when the
// sum stays within max.
func RelationPairs(ops []patch.RelationPatchOp, rows, max int) (int, string) {
	pairs := 0
	relation := ""
	for _, op := range ops {
		pairs += rows * len(op.Values)
		if relation == "" && pairs > max {
			relation = op.Field
		}
	}
	return pairs, relation
}

// PairBound is the most rows r's target may hold when ops are its patch's
// relation operations, and whether MaxPairs rather than MaxRows sets it:
// MaxRows, or, for a filter target, MaxPairs over the keys ops name for
// each row (RelationKeys) where that is fewer. A key target whose rows'
// pairs pass MaxPairs, and one row's past it, are TooManyPairs.
func (r UpdateRequest) PairBound(ops []patch.RelationPatchOp) (int, bool, error) {
	keys := RelationKeys(ops)
	if r.MaxPairs == 0 || keys == 0 {
		return r.MaxRows, false, nil
	}
	if r.Keys != nil {
		pairs, relation := RelationPairs(ops, len(r.Keys), r.MaxPairs)
		if relation != "" {
			err := TooManyPairs(r.Resource.Table, relation, pairs, r.MaxPairs)
			return 0, false, err
		}
		return r.MaxRows, false, nil
	}
	rows := r.MaxPairs / keys
	if rows == 0 {
		pairs, relation := RelationPairs(ops, 1, r.MaxPairs)
		err := TooManyPairs(r.Resource.Table, relation, pairs, r.MaxPairs)
		return 0, false, err
	}
	if r.MaxRows > 0 && r.MaxRows <= rows {
		return r.MaxRows, false, nil
	}
	return rows, true, nil
}

// UpdateOptions are what an update writes beyond its patch.
type UpdateOptions struct {
	// SkipUnchanged writes only the target rows the patch's columns change.
	SkipUnchanged bool
	// Sets are columns the update writes as its own change, beyond the
	// patch: a soft delete's deleted column at its instant, a restore's
	// cleared. Unlike a stamp, each is a column the update assigns, so an
	// update whose patch assigns none still writes, stamps and counts the
	// rows it reaches, and SkipUnchanged compares it.
	Sets []Set
	// Stamps are the columns stamped on every update that writes one, each
	// named once, in the order the resource composed them: the declared
	// UpdatedAt column, then the caller's.
	Stamps []Stamp
	// Increments are integer columns moved one up on every update that
	// writes a column, in the order they were named.
	Increments []string
	// FindingsJudged admits a patch with findings (patch.WithFindings): the
	// sink's Judge holds the rows it would leave to the application's
	// judgment (quarry.Judge) before any is written.
	FindingsJudged bool
	// Columns are what the database's catalog declares of the resource's
	// columns, by name, which tell a native array from a column a list type
	// writes itself (patch.WithCatalogColumns). Nil where the provider reads
	// no catalog.
	Columns map[string]core.CatalogColumn
}

// Set is a column an update writes as its own change
// (patch.WithSetTimestamp, patch.WithSetNull): to NULL when Null, else to
// the instant At.
type Set struct {
	Column string
	At     time.Time
	Null   bool
}

// Stamp is the column an update stamps and what it stamps it with: At, or
// SQL, an expression the database evaluates (the server's, trusted) when
// it is set. A positive Step stamps the later of At and the stamp the row
// holds plus Step (patch.WithMonotonicTimestamp), as the declared
// UpdatedAt column is stamped on every update.
type Stamp struct {
	Column string
	At     time.Time
	SQL    string
	Step   time.Duration
}

// Expectation is what a write of one key holds its stored row to (quarry.Expect,
// quarry.ExpectVersion), which the write's Where carries. An executor whose
// statements reach no row under Where reads the row again under Reach: a row
// there holds something else, and the write fails (Stale), where no row is
// a key the scope does not reach.
type Expectation struct {
	// Reach is Where without the expected values; nil for a batch's row that
	// its key reaches under the batch's Where (BatchRow.Where).
	Reach *filter.FilterAST
	// Values are what Where holds the row to beyond Reach, at least one, in
	// the order they were stated.
	Values []ExpectedValue
}

// ExpectedValue is what a row is to hold in Column: Condition is an equality,
// a test for NULL, or one no row passes (filter.OpUnknown).
type ExpectedValue struct {
	Column    string
	Condition *filter.FilterNode
}

// Within is where narrowed to a row that holds what is expected.
func (e *Expectation) Within(where *filter.FilterAST) *filter.FilterAST {
	conditions := make([]*filter.FilterNode, len(e.Values))
	for i, value := range e.Values {
		conditions[i] = value.Condition
	}
	held := conditions[0]
	if len(conditions) > 1 {
		held = &filter.FilterNode{Op: filter.OpAnd, Children: conditions}
	}
	if where != nil && where.Root != nil {
		held = &filter.FilterNode{Op: filter.OpAnd, Children: []*filter.FilterNode{where.Root, held}}
	}
	narrowed := &filter.FilterAST{Root: held}
	return narrowed
}

// Stale is the E2094 of a write of table whose stored row does not hold what
// the write expects of it (Expectation), with opts beside its cause.
func (e *Expectation) Stale(table string, opts ...quarryerr.ErrorOption) error {
	var columns []string
	for _, value := range e.Values {
		if !slices.Contains(columns, value.Column) {
			columns = append(columns, value.Column)
		}
	}
	cause := fmt.Errorf("quarry: %s: the stored row does not hold the expected %s", table, strings.Join(columns, ", "))
	opts = append(opts, quarryerr.WithCause(cause))
	stale := quarryerr.NewError(quarryerr.CodePreconditionFailed, "the row is not in the state this write expects", opts...)
	return stale
}

// StaleRows is Stale of a batch of table whose rows at positions rows, in the
// order the call gave them, do not hold what the batch expects of each.
func StaleRows(table string, rows []int) error {
	sorted := slices.Sorted(slices.Values(rows))
	cause := fmt.Errorf("quarry: %s: update batch rows %v do not hold what each expects", table, sorted)
	stale := quarryerr.NewError(quarryerr.CodePreconditionFailed, "a row is not in the state this write expects",
		quarryerr.WithIndex(sorted[0]), quarryerr.WithDetail(quarryerr.DetailRows, sorted), quarryerr.WithCause(cause))
	return stale
}

// UpdateBatchRequest is a composed update batch.
type UpdateBatchRequest struct {
	Resource *Resource
	// Where is what every row is held to beside its key: the tenant, live
	// rows and the batch's policy; nil for nothing.
	Where *filter.FilterAST
	// Rows are the batch's rows in key order, their keys distinct as the
	// provider's database holds them.
	Rows []BatchRow
	// Relations is the scope every row's Where reaches related rows under, and its
	// relation changes write pairs under.
	Relations filtersql.RelationScope
	// ReplacesPairs admits rows whose patches replace a relation's pairs
	// (Resource.CheckBatchRow).
	ReplacesPairs bool
	// MaxParameters bounds the parameters of each statement an executor
	// that binds parameters sends; zero is its own default.
	MaxParameters int
	Options       UpdateOptions
	// Catalog types the batch's statements (ListRequest.Catalog).
	Catalog core.Catalog
	// Constraints name what a violation violated (UpdateRequest.Constraints).
	Constraints Constraints
}

// BatchRow is one row of an update batch: its key and its column patch.
type BatchRow struct {
	Key   core.Key
	Patch *patch.ParsedPatch
	// Where selects a row with a policy of its own, which its write is held
	// to as its read is: the batch's Where, that policy and the row's key.
	// Nil for a row its key selects under the batch's Where.
	Where *filter.FilterAST
	// Expected is what the row's read holds it to beyond Where, or beyond
	// its key and the batch's (UpdateRequest.Expected).
	Expected *Expectation
	// At is the row's position among the rows the call gave.
	At int
}

// InsertRequest is a composed insert: the rows a create writes.
type InsertRequest struct {
	Resource *Resource
	// Columns are the columns the insert writes, each once, every row's
	// values in their order: each of Resource.TableColumns the rows write,
	// the key's and the tenant's among them unless the database fills the
	// key (DatabaseKeys). A column left out takes the database's default,
	// which RETURNING reads back.
	Columns []string
	// Rows are the rows, in the create's order: a value per Columns entry,
	// each of its column's type as a patch writes it, nil for NULL.
	Rows [][]any
	// Bodies are the members each row's body gave, by the row's position in
	// Rows: the rest of its values are the server's (violation.Written).
	Bodies []*patch.ParsedPatch
	// Stamps are the columns the database stamps every row with, each by
	// its expression (Stamp.SQL, quarry.StampSQL), written after Columns: a
	// stamp at a time is a value of Rows.
	Stamps []Stamp
	// Relations are the many-to-many relations whose pairs the insert
	// writes for its rows, after them and in their transaction, in the
	// order the create named them.
	Relations []InsertRelation
	// RelationScope is the scope the pairs are written under: the tenant
	// a tenant-scoped pair table's pairs are written for, and the targets
	// the insert may relate, a pair to any other skipped as a membership
	// add skips it. Admit's relation predicates reach related rows under
	// it too.
	RelationScope filtersql.RelationScope
	// Admit is the floor and the policy of the create's scope, which every
	// inserted row must pass as a list in that scope would read it: the
	// rows are read back under it once their pairs are written, in the
	// insert's transaction (InsertSink.Reread), and the sink refuses the
	// insert when one is missing (InsertSink.Admitted). Nil when the scope
	// holds no policy.
	Admit *filter.FilterAST
	// MaxParameters bounds the parameters of each statement an executor
	// that binds parameters sends; zero is its own default.
	MaxParameters int
	// Catalog types the insert's statements (ListRequest.Catalog).
	Catalog core.Catalog
	// Constraints name what a violation violated (UpdateRequest.Constraints).
	Constraints Constraints
	// SkipConflicts are the columns of the key or of a unique constraint
	// the resource declares (Resource.Unique), in declared order: a row
	// whose values of them a row of the table holds is skipped, ON
	// CONFLICT (columns) DO NOTHING, as is a row an earlier one of the
	// request wrote them for. The insert then writes, pairs and rereads the
	// other rows alone (InsertSink.Keys), and a row that violates another
	// constraint fails it as ever. Nil skips no row.
	SkipConflicts []string
}

// HasPairs reports whether a row names a target of one of the insert's
// relations: the insert writes pairs.
func (r InsertRequest) HasPairs() bool {
	for _, rel := range r.Relations {
		if rel.HasPairs() {
			return true
		}
	}
	return false
}

// InsertRelation is one relation an insert writes pairs of: each row's
// targets, as patch.RelationPatchOp.Values holds them, by the row's
// position in InsertRequest.Rows, nil for a row that names none.
type InsertRelation struct {
	Field   string
	Schema  *core.RelationSchema
	Targets [][]any
}

// HasPairs reports whether a row names a target: an insert writes pairs
// of r.
func (r InsertRelation) HasPairs() bool {
	for _, targets := range r.Targets {
		if len(targets) > 0 {
			return true
		}
	}
	return false
}

// Pairs are r's pairs of owners, the request's rows' keys in its order
// (InsertSink.Keys): a row the insert skipped (InsertRequest.SkipConflicts),
// whose owner is nil, pairs nothing.
func (r InsertRelation) Pairs(owners []core.Key) (patch.RelationPairs, error) {
	if len(owners) != len(r.Targets) {
		err := fmt.Errorf("relation %s: %d owners for %d rows", r.Field, len(owners), len(r.Targets))
		return patch.RelationPairs{}, err
	}
	pairs := patch.RelationPairs{Field: r.Field, Schema: r.Schema}
	for i, owner := range owners {
		if owner == nil {
			continue
		}
		pairs.Owners = append(pairs.Owners, owner)
		pairs.Targets = append(pairs.Targets, r.Targets[i])
	}
	return pairs, nil
}

// Written are owners, the request's rows' keys (InsertSink.Keys), less
// the rows the insert skipped: the keys of the rows it wrote.
func Written(owners []core.Key) []core.Key {
	written := slices.DeleteFunc(slices.Clone(owners), func(k core.Key) bool {
		skipped := k == nil
		return skipped
	})
	return written
}

// DatabaseKeys reports whether the database fills the rows' keys: a key
// column is not among Columns.
func (r InsertRequest) DatabaseKeys() bool {
	for _, k := range r.Resource.Key {
		if !slices.Contains(r.Columns, k) {
			return true
		}
	}
	return false
}

// InsertSink keeps an insert's rows.
type InsertSink interface {
	// Inserted scans the rows one statement inserted, of the resource's
	// Columns: the request's rows from first on, as many as the statement
	// wrote, in their order when the database fills their keys
	// (InsertRequest.DatabaseKeys) and in any order otherwise, when the
	// sink matches each to its row by key. An insert that skips conflicts
	// (InsertRequest.SkipConflicts) leaves out the rows it skipped, so a
	// sink matches each row it scans to its request by its key, or, where
	// the database fills the keys, by its values of the conflict's columns.
	// Each call is the next part.
	Inserted(first int, rows Rows) error
	// Pair learns through compare whose each row is that Inserted scanned
	// under a text no request gives: a column may store a text in another
	// form (a char(5) one holds "ABC" as "ABC  "). The executor calls it once
	// every part has run, before Keys.
	Pair(compare CompareTexts) error
	// Keys are the keys of the rows Inserted scanned, in the request's
	// order, each as its row holds it, normalized to the key columns'
	// types: the owners of the insert's pairs. A row the insert skipped
	// (InsertRequest.SkipConflicts) has none, nil in its place (Written).
	Keys() ([]core.Key, error)
	// RelationRows counts pairs the insert wrote.
	RelationRows(int64)
	// Reread scans inserted rows read again once their pairs are written,
	// under InsertRequest.Admit when the insert has one, otherwise because
	// a computed column may read the pairs (Resource.Computed): each
	// replaces the row Inserted scanned with its key, in any order.
	Reread(rows Rows) error
	// Admitted refuses the insert unless Reread scanned every row it
	// wrote, for an insert under InsertRequest.Admit: a row the read did
	// not return is one the scope's policy refuses. The executor asks it
	// once the reread has run, inside the insert's transaction, and
	// returns its error, so nothing is kept.
	Admitted() error
	// Reset discards every part the sink kept (UpdateSink.Reset).
	Reset()
}

// DeleteRequest is a composed delete: the rows a hard delete removes.
type DeleteRequest struct {
	Resource *Resource
	// Where selects the target rows: the floor a list in the same scope
	// reads, ANDed with the target (UpdateRequest.Where).
	Where *filter.FilterAST
	// Expected is what Where holds the row of a one-key target to
	// (UpdateRequest.Expected).
	Expected *Expectation
	// Keys are the target's keys, each normalized to its key columns'
	// types, when the target is keys; nil when it is a filter.
	Keys []core.Key
	// Relations is the scope Where's relation predicates reach related
	// rows under.
	Relations filtersql.RelationScope
	// RequireAll says the sink refuses the delete when one of Keys reached no
	// row (DeleteSink.Judge).
	RequireAll bool
	// MaxRows bounds a filter target, as UpdateRequest.MaxRows does: the
	// executor reads at most MaxRows+1 of its rows, under the lock it
	// takes, and refuses the delete with quarry.ErrTooManyRows, deleting
	// nothing, when it finds more.
	MaxRows int
	// Catalog types the delete's statements (ListRequest.Catalog).
	Catalog core.Catalog
	// Constraints name what a violation violated (UpdateRequest.Constraints).
	Constraints Constraints
	// Pairs are the many-to-many relations whose pairs the delete removes
	// for the rows it deletes, before it deletes them: those the
	// resource's patches write (quarry.Writable), in field order. A pair
	// table's tenant column holds Relations.Tenant. What the delete does to
	// the rows of a has-many is the schema's foreign keys', which the
	// catalog check holds to the declared OnDelete.
	Pairs []*core.RelationSchema
}

// LockSink keeps the keys of the rows a write's first statement locks:
// an update's Current or Lock, a delete's Lock. The write's later
// statements reach those rows and no other (sqlplan.Bound), so a row that
// comes to match the write after that statement ran is not the write's,
// and none is locked out of the key order the first statement locked in.
type LockSink interface {
	// Locked scans the rows a write's Lock returned: the key columns
	// (Resource.Key), in key order, of each row it locked. Each scan
	// replaces the keys scanned before it.
	Locked(Rows) error
	// LockedKeys are the keys of the rows the write's first statement
	// locked, normalized to the key columns' types: the rows Locked
	// scanned, or the rows an update's Current read (UpdateSink.Targets).
	LockedKeys() ([]core.Key, error)
}

// DeleteSink keeps a delete's rows.
type DeleteSink interface {
	LockSink
	// Reread scans the rows a delete is about to remove the pairs of, of
	// the resource's Columns, for a resource with computed columns: the
	// rows as they stood, which stand for those of them Deleted scans.
	Reread(Rows) error
	// Deleted scans rows the delete removed, of the resource's Columns, in
	// any order. Each scan adds to the rows scanned before it.
	Deleted(Rows) error
	// Pair learns through compare which of the target's keys selected each row
	// Deleted scanned. The executor calls it before Judge.
	Pair(compare CompareTexts) error
	// Judge refuses the rows Deleted scanned, before the delete commits:
	// an error it returns fails the delete, which deletes nothing, as it
	// returns it.
	Judge() error
	// RelationRows adds n, how many pairs the delete removed
	// (DeleteRequest.Pairs).
	RelationRows(n int64)
	// Reset discards the rows the sink kept (UpdateSink.Reset).
	Reset()
}

// ListSink keeps a list's results and builds its page.
type ListSink interface {
	// Page scans the page's rows: up to the list's limit plus one, in the
	// keyset's order, or its reverse for a backward cursor.
	Page(Rows) error
	// Count keeps the size of the population the list matches without its
	// cursor, when it counts.
	Count(int64)
	// Estimate keeps the planner's estimate of that size, in place of a
	// count, for an estimated total at or above the list's
	// EstimateThreshold.
	Estimate(int64)
	// Facets keeps the population's facet counts, when the list asks for
	// them.
	Facets([]filter.FacetResult)
	// Groups keeps the population's groups and aggregates, when the list
	// asks for them.
	Groups(*filter.Groups)
	// Keys builds the page from the rows Page scanned and returns its rows'
	// keys, normalized to the key columns' types, for the list's includes
	// and expansions: none when the list includes and expands nothing or
	// the page holds no row. An executor that reads includes calls it once
	// the page's rows are read.
	Keys() ([]core.Key, error)
	// Include keeps the related keys of one relation field the list
	// includes, or of one path it expands, by owner key.
	Include(field string, rows filter.IncludeRows)
	// Expanded scans the related rows of one path the list expands
	// (Expansion.Path): the rows of its Expansion's target, of the
	// expansion's columns, in any order.
	Expanded(path string, rows Rows) error
	// ExpandedKeys are the keys of the rows Expanded scanned for path,
	// normalized to the key columns' types: the owners of the expansions
	// whose Parent it is.
	ExpandedKeys(path string) []core.Key
	// Reset discards everything the sink kept, for an executor that reads
	// a one-snapshot list again from its start after the database aborted
	// its transaction (quarry.ErrSerialization).
	Reset()
}

// QuerySink keeps the rows of a statement of the application's own.
type QuerySink interface {
	Rows(Rows) error
}

// CompareTexts asks the database how the resource's column named column
// compares texts: each one's rank among them, equal for two the column holds
// equal, in the order the column sorts them. The column's collation and type
// decide it, which Go cannot reproduce, and no row does, so the answer holds
// whatever else writes the table. It runs on the request's connection, in its
// transaction when it holds one.
type CompareTexts func(column string, texts []string) ([]int, error)

// UpdateSink keeps an update's rows. Each scan replaces the rows the same
// method scanned before it.
type UpdateSink interface {
	LockSink
	// Targets scans every target row the update's filter selects as it
	// stands before the update writes, the rows it will leave among them:
	// for an executor that reads the targets apart from the rows it writes.
	Targets(Rows) error
	// Changed scans the rows the update wrote, as it left them.
	Changed(Rows) error
	// Unchanged scans target rows the update left as they were.
	Unchanged(Rows) error
	// Split ends the reads that decide the update's targets, before its
	// relation changes: the changed rows are Changed's, the unchanged ones
	// Unchanged's, then Targets' whose keys none of Changed's rows hold.
	Split() error
	// Keys are the keys of the changed and the unchanged rows, once Split,
	// normalized to the key columns' types: the owners of the update's
	// relation changes.
	Keys() (changed, unchanged []core.Key, err error)
	// RelationRows counts junction rows the relation changes touched.
	RelationRows(int64)
	// Pair learns through compare which of the target's keys selected each row
	// the sink scanned. The executor calls it before Judge and once Split
	// has run, and before Require; a sink that has asked does not ask again.
	Pair(compare CompareTexts) error
	// Require refuses a request that asks (UpdateRequest.RequireAll) when one
	// of its keys reached no row. The executor calls it once, after Pair and
	// before Judge.
	Require() error
	// Judge refuses the target rows of a request that asks
	// (UpdateRequest.Judged) before the update writes them: the rows
	// Targets read, or, for an update whose owner statement writes no
	// column and reads them itself, the rows Unchanged read. The executor
	// calls it once, while the update's lock holds the rows, and returns its
	// error with nothing written.
	Judge() error
	// Paired scans the owner key of each pair of relation a statement removed
	// or wrote, one row for each, as the pair table holds the key, and counts
	// the pairs (RelationRows).
	Paired(relation *core.RelationSchema, rows Rows) error
	// Moved makes the unchanged rows whose keys Paired scanned, or an
	// update's one row where RelationRows counted a pair, changed rows
	// (Keys): the update's relation changes moved their memberships, which
	// writes the row (patch.ComposedPatch.Touch), though it wrote none of
	// their columns. It returns the keys of the rows that moved and of those
	// left unchanged. compare is how a pair table compares texts, asked where
	// a pair spells its owner's key otherwise than the row does.
	Moved(compare func(table string) CompareTexts) (moved, left []core.Key, err error)
	// Reread scans target rows as a statement after the relation changes read or
	// left them: those the update's touch (patch.ComposedPatch.Touch) wrote, and
	// those it read again. They are kept until Settle.
	Reread(Rows) error
	// Settle replaces each changed and unchanged row with the last Reread
	// scanned of its key, if any. The executor calls it once Split has run and,
	// where the update's relation changes may have moved rows, Moved.
	Settle() error
	// Reset discards everything the sink kept, for an executor that runs
	// the update again from its start after the database aborted its
	// transaction (quarry.ErrSerialization).
	Reset()
}

// BatchSink keeps an update batch's rows. An executor may run the batch in
// parts, such as statements bounded by their parameters.
type BatchSink interface {
	// Targets scans the target rows of one part, the rows with keys keys
	// the rows' filters select, as they stand before the batch writes. Each
	// call is the next part, numbered from zero.
	Targets(keys []core.Key, rows Rows) error
	// Pair learns through compare which of the batch's keys selected each row
	// Targets scanned. The executor calls it before Check.
	Pair(compare CompareTexts) error
	// Missed are the rows of the request (UpdateBatchRequest.Rows), by
	// position, whose keys selected no row Targets scanned, once Pair has
	// run.
	Missed() []int
	// Check refuses the targets when the parts' rows are not exactly their
	// keys, before the batch writes (quarry.ErrUpdateBatchTargets).
	Check() error
	// Judge refuses the targets of every part together, once Check has
	// passed and before the batch writes any, while its locks hold them. The
	// executor returns its error with nothing written.
	Judge() error
	// Changed scans rows the batch wrote, as it left them: once per
	// statement that writes, in any order.
	Changed(rows Rows) error
	// Paired is UpdateSink.Paired, of the rows whose pairs the batch replaces.
	Paired(relation *core.RelationSchema, rows Rows) error
	// Moved makes the targets whose keys Paired scanned changed rows, as
	// UpdateSink.Moved does, and returns the keys of those Changed scanned none
	// of. The executor calls it once, before Split, for a batch that replaces
	// pairs.
	Moved(compare func(table string) CompareTexts) ([]core.Key, error)
	// Split ends the batch's reads: the unchanged rows are the targets whose
	// keys none of the changed rows hold and whose pairs did not move.
	Split() error
	// Reread and Settle are UpdateSink's.
	Reread(Rows) error
	Settle() error
	// Reset discards every part the sink kept, for an executor that runs
	// the batch again from its start (UpdateSink.Reset).
	Reset()
}

// Compose is p composed under o's writes beyond the patch: the sets, the
// stamps and the increments, in the order they were named
// (patch.ComposePatch), as internal/sqlplan renders an update
// (patchsql.Render).
func (o UpdateOptions) Compose(p *patch.ParsedPatch) (*patch.ComposedPatch, error) {
	var opts []patch.ComposeOption
	for _, set := range o.Sets {
		if set.Null {
			opts = append(opts, patch.WithSetNull(set.Column))
			continue
		}
		opts = append(opts, patch.WithSetTimestamp(set.Column, set.At))
	}
	for _, stamp := range o.Stamps {
		switch {
		case stamp.SQL != "":
			opts = append(opts, patch.WithAutoTimestampSQL(stamp.Column, stamp.SQL))
		case stamp.Step != 0:
			opts = append(opts, patch.WithMonotonicTimestamp(stamp.Column, stamp.At, stamp.Step))
		default:
			opts = append(opts, patch.WithAutoTimestampAt(stamp.Column, stamp.At))
		}
	}
	for _, column := range o.Increments {
		opts = append(opts, patch.WithIncrement(column))
	}
	if o.FindingsJudged {
		opts = append(opts, patch.WithFindingsJudged())
	}
	opts = append(opts, patch.WithCatalogColumns(o.Columns))
	compose, err := patch.ComposePatch(p, opts...)
	return compose, err
}

// CheckUpdate refuses an update that assigns a key column or the tenant
// column, to a row whose columns it writes or to one whose memberships it
// moves (patch.ComposedPatch.Touch). New refuses a patch path over either,
// so only a server column (quarry.Stamp, quarry.Increment) can name one
// here; every executor holds every update to the rule before it runs one,
// and an update that assigns nothing and changes no membership is never
// refused.
func (r *Resource) CheckUpdate(update *patch.ComposedPatch) error {
	err := r.checkIdentity(update, "update")
	if err != nil {
		return err
	}
	moves := update.RelationOps()
	if len(moves) == 0 {
		return nil
	}
	// A row whose memberships the update moves is written by its touch.
	err = r.checkIdentity(update.Touch(), "update")
	return err
}

// CheckBatchRow refuses a row of an update batch that the batch cannot
// write as one keyed row: one that changes relations, unless it replaces their
// pairs and the batch admits that (UpdateBatchRequest.ReplacesPairs), one whose
// JSON document the stored row must decide (patch.Precondition: a member write,
// or a merge whose object a whole write refuses where the column holds no
// document; a batch locks and checks its rows by key alone, and which
// operation a row's document fails is a single update's to report), and
// one that assigns an identity column (CheckUpdate).
func (r *Resource) CheckBatchRow(key core.Key, update *patch.ComposedPatch, replacesPairs bool) error {
	relationOps := update.RelationOps()
	for _, op := range relationOps {
		if !replacesPairs || op.Verb != patch.RelationVerbReplace {
			err := fmt.Errorf("quarry: %s: update batch relation mutations are unsupported", r.Table)
			return err
		}
	}
	if len(relationOps) > 0 {
		// A row whose memberships the batch moves is written by its touch.
		err := r.checkIdentity(update.Touch(), "update batch")
		if err != nil {
			return err
		}
	}
	preconditions := update.Preconditions()
	if len(preconditions) != 0 {
		refused := quarryerr.NewError(quarryerr.CodeOpNotSQLCompilable, fmt.Sprintf("row %v: a batch update does not compile an operation on a JSON document field that the stored row must decide, below the field or a merge whose object a whole write refuses; update the row on its own", key),
			quarryerr.WithPath(preconditions[0].Path))
		return refused
	}
	err := r.checkIdentity(update, "update batch")
	return err
}

func (r *Resource) checkIdentity(update *patch.ComposedPatch, builder string) error {
	for _, column := range update.Columns() {
		if slices.Contains(r.Key, column) || (r.Tenant != "" && column == r.Tenant) {
			err := fmt.Errorf("quarry: %s: %s cannot change identity column %s", r.Table, builder, column)
			return err
		}
	}
	return nil
}
