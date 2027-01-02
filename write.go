package quarry

import (
	"context"
	"reflect"
	"time"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// ServerCreate is a create of row the server makes: every field a create
// body or the server writes (`quarry:"patch"`, `"create"`, `"server"`, the
// memberships of Writable relations T has a field of) and the key under
// ClientKeys, each taken from row as it is, none left to a default. Under
// ClientOrGeneratedKeys it takes the key too, unless each of the key's
// fields holds its type's zero value, which leaves the key to the
// KeyGenerator. A value its field does not take is refused as a body's
// would be.
func (r *Resource[T]) ServerCreate(row T) (*CreateRequest, error) {
	members, err := engine.Of(r.table).Core.ServerCreateMembers(reflect.ValueOf(&row).Elem())
	if err != nil {
		return nil, err
	}
	req, err := r.table.ServerCreateMap(members)
	return req, err
}

// ServerReplace is a replace the server makes of row: every field the
// server writes (`quarry:"patch"`, `"create"`, `"server"`, the
// memberships of Writable relations T has a field of), each taken from row
// as it is and held to what a server patch of its field takes, none left
// to a default; a nil relation field empties its memberships. The key, the
// tenant, the lifecycle columns, read-only fields and a field whose
// operations allow no replace (an append-only array's) are neither
// written nor compared, so row may be one the server read or built, and a
// Writable relation T has no field of keeps its memberships. A nil field
// whose operations allow no remove is held to the stored NULL, as
// ParseReplace holds a client's null (E2064 where a value is stored).
func (r *Resource[T]) ServerReplace(row T) (*ReplaceRequest, error) {
	rv := reflect.ValueOf(&row).Elem()
	req, err := engine.Of(r.table).Core.ServerReplace(rv)
	converted := (*ReplaceRequest)(req)
	return converted, err
}

// Replace writes req over the row of key under scope s, as Update writes a
// patch by key: under the floor a list in s reads (the tenant, live rows,
// s.Policy), in one transaction, or under a savepoint of the caller's
// (In), with the declared lifecycle columns, the call's options and the
// resource's observer, its stages reported as OperationReplace. A row
// whose columns the replace leaves as they are counts as written unless
// SkipUnchanged, which reports it Unchanged and leaves its stamps and
// version, so its ETag does not move, unless the replace moves its
// relation memberships: that writes the row. Members the body named that the
// replace does not write are compared with the stored row once the row is
// locked, before anything is written: one that differs is E2092 and
// nothing is written. A key column's may hold the value key gives it, which
// may be another spelling of the stored one. A key the scope reaches no row
// of is ErrNotFound: a replace never creates a row. A replace that holds
// only for the row as the caller read it takes ExpectVersion or Expect; one
// that must read the row to decide runs in the caller's own transaction after
// a get with ForUpdate (Provider.Transact).
func (r *Resource[T]) Replace(ctx context.Context, req *ReplaceRequest, key Key, s Scope, opts ...UpdateOption) (UpdateResult[T], error) {
	replaced, err := engine.Of(r.table).Core.Replace(ctx, (*engine.ReplaceRequest)(req), key, engine.Scope(s), opts)
	if err != nil {
		return UpdateResult[T]{}, err
	}
	res := typedUpdate[T](replaced)
	return res, nil
}

// Update composes p for target under scope s, as quarryplan.Update does,
// applies it, and reports the target rows as the update left them: split
// into the rows whose columns it wrote and the rows it left, with how many
// junction rows its membership changes touched. A key the scope reaches no row
// of is Missing, and the rest are written, unless RequireAll.
//
// The update runs in one transaction, or under a savepoint of the one the
// resource is scoped to (In), settled only once every row has scanned: an
// error means nothing it wrote is kept, unless errors.Is(err,
// ErrCommitUnknown). On SQL providers, Current or Lock, when present,
// fixes the target keys. Judge runs on Current's rows, or on the rows
// Owner selects before changing relations. Conflict and Owner can run in
// one batch. A document conflict (E2077) rolls back the update even if
// Owner ran. A ByFilter target exceeding MaxRows returns ErrTooManyRows
// and rolls back. Too many explicit keys are refused before execution.
// With ExpectVersion or Expect, the row of a one-key target that holds
// something else is E2094, and nothing is written.
//
// Membership changes apply to matched rows, including those whose scalar
// values were unchanged. A membership change moves the row to Changed.
// Resources with computed columns (ReadExpr) read those rows again so
// expressions over related rows reflect the final memberships.
func (r *Resource[T]) Update(ctx context.Context, p patch.Input, target Target, s Scope, opts ...UpdateOption) (UpdateResult[T], error) {
	updated, err := engine.Of(r.table).Core.Update(ctx, p, target, engine.Scope(s), opts)
	if err != nil {
		return UpdateResult[T]{}, err
	}
	res := typedUpdate[T](updated)
	return res, nil
}

// UpdateBatch composes rows under scope s within the call's limits
// (WithLimits, over the resource's WriteLimits), as quarryplan.UpdateBatch
// does, and applies them in one transaction, held as Update holds its own.
// On a SQL provider every chunk's Current goes first, locking its targets in
// key order, and each chunk's rows must be exactly its keys, as the key's
// columns compare them, each key's a row of its own
// (ErrUpdateBatchTargets otherwise, and nothing is written), each holding
// what its RowUpdate.Expect states (E2094 otherwise); then, with Judge, the
// application's function over every chunk's rows; every one of Owners then
// goes, each the write of the rows whose patches assign the same columns, or of
// one row. The result holds as Changed the rows the owners wrote, in key order,
// and as Unchanged the locked rows a SkipUnchanged owner left as they were.
func (r *Resource[T]) UpdateBatch(ctx context.Context, rows []RowUpdate, s Scope, opts ...UpdateOption) (UpdateResult[T], error) {
	updated, err := engine.Of(r.table).Core.UpdateBatch(ctx, engineRowUpdates(rows), engine.Scope(s), opts)
	if err != nil {
		return UpdateResult[T]{}, err
	}
	res := typedUpdate[T](updated)
	return res, nil
}

// CreateResult is what Create reports: the rows as the create stored them,
// their keys, defaults and stamps included, in the order of its requests,
// and how many pairs it wrote of their many-to-many relations. A create
// with OnConflict also reports, each in the order of its requests, the
// existing rows of the rows that conflicted: in Updated, those its merge
// changed (MergeExisting), a column or a pair, as it left them, and in
// Existing, those it left as they stood. Its Indexes holds the position
// of each row among the requests, and is nil for a create without
// OnConflict; its RelationRows counts the merge's pairs too.
type CreateResult[T any] struct {
	Created      []T
	Updated      []T
	Existing     []T
	Indexes      *CreateIndexes
	RelationRows int64
}

// Create composes rows under scope s, as quarryplan.Create does, and inserts
// them in one transaction, or under a savepoint of the one the resource is
// scoped to (In): an error means nothing it wrote is kept, unless
// errors.Is(err, ErrCommitUnknown).
//
// # What each row holds
//
// Each row is composed before anything runs, of these in turn:
//
//   - The members its request names.
//   - Each member it leaves out that has a default: Default's value, or that
//     of GeneratedDefault's DefaultFunc, called with ctx.
//   - The key: the request's under ClientKeys, KeyGenerator.NewKey(ctx)'s under
//     GeneratedKeys, and the database's under DatabaseKeys. Under
//     ClientOrGeneratedKeys it is the request's, or KeyGenerator.NewKey(ctx)'s
//     for a request that names none.
//   - The tenant, from s.Tenant.
//   - The CreatedAt and UpdatedAt columns, at the resource clock's time or a
//     call's Stamp.
//   - NULL for every other column, the soft-delete column included.
//
// The clock is read once for every row, and the DefaultFuncs and the
// KeyGenerator read that instant from their context (WriteTime).
//
// # What it refuses
//
// Before any statement:
//
//   - A tenant-scoped resource's create without s.Tenant (ErrTenantRequired), or
//     with one its tenant column cannot hold (ErrTenantInvalid), and a tenant
//     given to a resource that declares neither TenantColumn nor Global
//     (ErrTenantUnbound).
//   - Governance or IncludeDeleted in s (ErrWriteScope), since a create writes
//     its tenant's live rows.
//   - A request another resource parsed (ErrForeign).
//   - More rows than MaxRows (Limits): E2096, which also matches
//     ErrTooManyRows.
//   - Two rows with one key, or with the values of one declared Unique (NULLs
//     distinct): E2097, its details naming both rows.
//
// By the database, a key or a unique value the table already holds, or another
// of the rows does in a spelling its column holds equal ("abc" and "ABC" under
// a case-insensitive one): a *quarryerr.ConstraintError matching ErrConflict.
//
// Under a policy (s.Policy), the rows are read back once their pairs are
// written, in the create's transaction, under the floor and the policy a list
// in s reads. A row that read does not return is E2085, naming the first, and
// nothing is kept. A create therefore makes only rows its scope then lists,
// whatever the policy reaches: memberships, raw SQL, relation predicates over
// the pairs the create wrote, columns the database fills.
//
// # The statements it runs
//
// On a SQL provider:
//
//   - The rows go in chunks of at most MaxParameters parameters (Limits), each
//     one INSERT … RETURNING. On PostgreSQL and CockroachDB a chunk of several
//     rows binds one array per column, so one statement writes every row.
//   - Under DatabaseKeys, CockroachDB and SQLite insert one row a statement:
//     their RETURNING promises no order that would tell which row took which
//     key. PostgreSQL's does.
//   - Then each Writable many-to-many relation the rows name targets of writes
//     their pairs, one statement for every row's. A target the scope may not
//     relate is skipped, as a membership add skips it.
//   - A resource with computed columns (ReadExpr) reads its rows again.
func (r *Resource[T]) Create(ctx context.Context, rows []*CreateRequest, s Scope, opts ...CreateOption) (CreateResult[T], error) {
	created, err := engine.Of(r.table).Core.Create(ctx, engineCreateRequests(rows), engine.Scope(s), opts)
	if err != nil {
		return CreateResult[T]{}, err
	}
	res := typedCreate[T](created)
	return res, nil
}

// engineCreateRequests converts rows element by element: a slice of one
// pointer type does not convert to a slice of another.
func engineCreateRequests(rows []*CreateRequest) []*engine.CreateRequest {
	if rows == nil {
		return nil
	}
	converted := make([]*engine.CreateRequest, len(rows))
	for i, row := range rows {
		converted[i] = (*engine.CreateRequest)(row)
	}
	return converted
}

// typedCreate is c as the CreateResult of T its typed entry point
// returns.
func typedCreate[T any](c engine.RowsCreate) CreateResult[T] {
	res := CreateResult[T]{
		Created:      engine.TypedRows[T](c.Created),
		Updated:      engine.TypedRows[T](c.Updated),
		Existing:     engine.TypedRows[T](c.Existing),
		Indexes:      (*CreateIndexes)(c.Indexes),
		RelationRows: c.RelationRows,
	}
	return res
}

// Target names the rows an update changes: keys or a filter. The zero
// Target names none, and an update refuses it rather than change every row.
type Target = engine.Target

// ByID targets the row with key id, on a resource whose key is one column
// (ByKey names a key of several).
func ByID(id any) Target {
	target := engine.ByID(id)
	return target
}

// ByIDs targets the rows with these keys, on a resource whose key is one
// column (ByKeys names keys of several).
func ByIDs(ids ...any) Target {
	target := engine.ByIDs(ids...)
	return target
}

// ByKey targets the row with key k, a value per key column in key order.
func ByKey(k Key) Target {
	target := engine.ByKey(k)
	return target
}

// ByKeys targets the rows with these keys, each a value per key column in
// key order.
func ByKeys(ks ...Key) Target {
	target := engine.ByKeys(ks...)
	return target
}

// ByFilter targets the rows a filter matches.
func ByFilter(f *filter.ParsedFilter) Target {
	target := engine.ByFilter(f)
	return target
}

// UpdateResult is what Update and UpdateBatch report: the target rows the
// scope admits, as the update left them, split by whether it wrote them,
// the keys that reached none, and how many junction rows its membership
// changes touched.
type UpdateResult[T any] struct {
	// Changed are the rows the update wrote, stamped and counted: those
	// whose columns it wrote, and those whose relation memberships it
	// moved, a membership being part of the row a read answers. Emit a
	// per-row event for these.
	Changed []T
	// Unchanged are the target rows it left as they were: the rows a
	// SkipUnchanged update matched and left, and every row of an update that
	// assigns no column whose memberships it moved none of (an empty patch,
	// or relation operations that add held memberships and remove absent
	// ones).
	Unchanged []T
	// Missing are the keys of a key target, as given and each once, that
	// name no row the scope reaches: another tenant's, one the policy
	// refuses, one deleted already, or none. A filter target names no key,
	// so none is missing, and UpdateBatch refuses a batch with one
	// (ErrUpdateBatchTargets).
	Missing []Key
	// RelationRows is how many junction rows the relation statements
	// deleted and inserted: zero when no membership changed.
	RelationRows int64
	// Indexes are the positions of UpdateBatch's rows; nil for Update.
	Indexes *UpdateIndexes
}

// UpdateIndexes are the positions among an UpdateBatch's rows of the rows of
// its result: Changed[i] is the position of the RowUpdate that named
// UpdateResult.Changed[i], and Unchanged those of UpdateResult.Unchanged. A
// result is in key order, so they ascend only where the batch's keys did.
type UpdateIndexes struct {
	Changed, Unchanged []int
}

// RowUpdate narrows one row's key, a value per key column in key order, to
// its policy and applies its column patch.
type RowUpdate struct {
	Key    Key
	Patch  *patch.ParsedPatch
	Policy *filter.PolicyConstraints
	// Expect is what the stored row must hold for the batch to write it
	// (Expect, ExpectVersion). A row that holds something else fails the
	// batch with E2094, whose details name the positions of the rows that do
	// (quarryerr.DetailRows), unless a key of the batch reaches no row, which
	// is ErrUpdateBatchTargets.
	Expect []Expectation
}

// engineRowUpdates converts rows element by element: a slice of one struct
// type does not convert to a slice of another.
func engineRowUpdates(rows []RowUpdate) []engine.RowUpdate {
	if rows == nil {
		return nil
	}
	converted := make([]engine.RowUpdate, len(rows))
	for i, row := range rows {
		converted[i] = engine.RowUpdate(row)
	}
	return converted
}

// Hard deletes the target's rows on a resource with a deleted column,
// whose delete otherwise soft-deletes them. Under Scope.IncludeDeleted it
// also purges the soft-deleted rows the target names. It writes no column,
// so it takes no Stamp or StampSQL.
func Hard() DeleteOption {
	option := engine.Hard()
	return option
}

// RequireAll refuses an update, a restore or a delete of keys one of which
// names no row the scope reaches, such as one the tenant or the policy hides:
// ErrNotFound, naming the caller's index of the first, and nothing is
// written. A filter target names no key, so it is never refused. An update
// batch and a replace refuse such a key without it.
func RequireAll() TargetOption {
	option := engine.RequireAll()
	return option
}

// DeleteResult is what Delete reports.
type DeleteResult[T any] struct {
	// Deleted are the rows the delete removed: a soft delete's as it left
	// them, the deleted column and UpdatedAt stamped and the version
	// counted; a hard delete's as they stood. Emit a per-row event for
	// these.
	Deleted []T
	// Missing are the keys of a key target, as given and each once, that
	// name no row the scope reaches: another tenant's, one the policy
	// refuses, one a soft delete finds deleted already, or none. A filter
	// target names no key, so none is missing.
	Missing []Key
	// RelationRows is how many pairs a hard delete removed.
	RelationRows int64
}

// Delete deletes target's rows under scope s, in one transaction, or
// under a savepoint of the one the resource is scoped to (In), its stages
// reported as OperationDelete.
//
// On a resource with a deleted column it soft-deletes them: the update
// that stamps the deleted column and UpdatedAt with the resource clock's
// instant and counts the version, with the call's stamps, under the floor
// a list in s reads (the tenant, live rows, s.Policy), so a row deleted
// already is missing. Hard, or a resource without a deleted column,
// deletes them: their pairs of each Writable many-to-many first, then the
// rows, which the database's foreign keys then hold (OnDelete); under
// s.IncludeDeleted it purges soft-deleted rows too.
//
// A ByFilter target that matches more rows than its MaxRows (Limits)
// fails the delete with ErrTooManyRows, and nothing is deleted; a target
// naming more keys than MaxRows is refused before anything runs. A key
// target's keys the scope reaches no row of are Missing, and the rest are
// deleted, unless RequireAll. With ExpectVersion or Expect, the row of a
// one-key target that holds something else is E2094, and nothing is
// deleted. The zero Target is ErrNoTarget, Governance
// ErrWriteScope, and IncludeDeleted on a soft delete ErrWriteScope.
func (r *Resource[T]) Delete(ctx context.Context, target Target, s Scope, opts ...DeleteOption) (DeleteResult[T], error) {
	deleted, err := engine.Of(r.table).Core.Delete(ctx, target, engine.Scope(s), opts)
	if err != nil {
		return DeleteResult[T]{}, err
	}
	res := typedDelete[T](deleted)
	return res, nil
}

// typedDelete is d with its rows typed.
func typedDelete[T any](d engine.RowsDelete) DeleteResult[T] {
	res := DeleteResult[T]{Deleted: engine.TypedRows[T](d.Deleted), Missing: d.Missing, RelationRows: d.RelationRows}
	return res
}

// Restore brings target's soft-deleted rows back under scope s: the update
// that clears the deleted column, stamps UpdatedAt and counts the version,
// with the call's options, in one transaction, or under a savepoint of the
// one the resource is scoped to (In), its stages reported as
// OperationRestore. It reaches the target's rows deleted or not, as
// IncludeDeleted would, and nothing else of the scope's: the tenant,
// s.Policy, which judges each row as it stands, and the relations' rows,
// which stay live. A live target row is Unchanged and keeps its stamps
// and version, as SkipUnchanged leaves a row. A ByFilter target that
// matches more rows than its MaxRows fails it with ErrTooManyRows. With
// ExpectVersion or Expect, the row of a one-key target that holds something
// else is E2094, and nothing is written. A resource without a deleted column
// refuses it (ErrUnsupported); the zero Target is ErrNoTarget, and Governance
// ErrWriteScope. A key of no row is Missing, and the rest are restored, unless
// RequireAll.
func (r *Resource[T]) Restore(ctx context.Context, target Target, s Scope, opts ...UpdateOption) (UpdateResult[T], error) {
	restored, err := engine.Of(r.table).Core.Restore(ctx, target, engine.Scope(s), opts)
	if err != nil {
		return UpdateResult[T]{}, err
	}
	res := typedUpdate[T](restored)
	return res, nil
}

// JudgedRow is a target row of an update as the functions of its Judge
// options see it. It is read-only: the rows share memory with each other,
// with the patch and with the update's result, and changing one changes
// nothing the update writes.
type JudgedRow[T any] struct {
	// Key is the row's key, as Table.Key reads it.
	Key Key
	// Stored is the row as it stands.
	Stored T
	// Patched is the row as the update leaves it, as its RETURNING would
	// read it, but for the columns the database computes, which hold the
	// stored value: a computed column (ReadExpr), the UpdatedAt column and a
	// Stamp's or StampSQL's, and the version and an Increment's. A column
	// whose type rewrites what it is given holds the patch's value before
	// that: a NUMERIC(12,2) its scale, and a document its numbers' spelling
	// and its members' order. An untyped document in a text column is the
	// same document in text of its own. A column the resource does not read
	// (ReadColumns) and a relation field, whose memberships no update's row
	// holds, are empty here as in Stored: what the patch does to them is in
	// Patch alone.
	Patched T
	// Patch is the patch the update applies to the row, an UpdateBatch's its
	// own (RowUpdate.Patch) and a replace's the one its body makes. Findings
	// are the declared constraints it breaks and the document members it could
	// leave as their type never writes them (WithPatchFindings), and
	// AffectedPaths the fields it writes.
	Patch *patch.ParsedPatch
}

// Judge holds the rows an update writes to fn before it writes any: every
// target row the scope admits, as it stands and as the patch would leave it,
// the ones the patch leaves unchanged included. An error from fn stops the
// update, which writes nothing, and is returned as fn returned it.
//
// It applies to Update, UpdateBatch, Replace and Restore. The builds
// (quarryplan.Update, quarryplan.UpdateBatch, quarryplan.Replace,
// quarryplan.Restore) refuse it, since the caller runs their statements and
// nothing would call fn. T is the resource's row type, and any other is refused
// before a statement runs.
//
// # How fn is called
//
//   - Once, with every row of a filter's target or of a batch, in no set order
//     (JudgedRow.Key names each), and not at all when the target holds no row.
//   - With an UpdateBatch's chunks all read before the first is written, so a
//     refused row of the last leaves nothing to undo.
//   - After the functions of the Judges given before it: each Judge adds one,
//     and the first to refuse ends the update.
//   - Again, with the rows as the new attempt read them, when the provider runs
//     an update again after a serialization failure (core.RetryPolicy). A
//     refused update is never run again, whatever fn's error wraps.
//
// # What fn must hold to
//
// Fn runs inside the update's transaction, with its target rows locked:
//
//   - It must be quick.
//   - It must not use the resource's provider: a request of its own waits for a
//     connection or a lock this update holds. What it needs from the database,
//     read before the update.
//   - It must do nothing another call would repeat, since a retried update calls
//     it again.
//
// Inside Provider.Transact the error is the application's own to return, under
// Transact's rule.
//
// # With a patch's findings
//
// With Judge an update takes a patch parsed with findings (WithPatchFindings),
// which fn then decides: nothing else refuses them, but for two kinds that stay
// refused after fn accepts the rows, with the finding's own error:
//
//   - a null for a column that holds none (patch.Finding.Null);
//   - a member of a typed document that the patch could leave as the type never
//     writes it (patch.Finding.Member). Patched holds the document the patch
//     leaves, a missing member at its zero value, so fn can answer for it
//     first.
//
// # What it costs
//
// An update that already reads its targets apart from writing them
// (SkipUnchanged, a patch of document members, a filter's or several keys'
// target, a batch) sends no statement more for it. A one-key update sends one,
// the locking read (quarryplan.UpdatePlan.Current).
func Judge[T any](fn func(ctx context.Context, rows []JudgedRow[T]) error) UpdateOption {
	j := engine.Judge{Row: reflect.TypeFor[T]()}
	if fn != nil {
		j.Run = func(ctx context.Context, rows []engine.JudgedRow) error {
			typed := make([]JudgedRow[T], len(rows))
			for i, row := range rows {
				typed[i] = JudgedRow[T]{Key: row.Key, Patch: row.Patch}
				reflect.ValueOf(&typed[i].Stored).Elem().Set(row.Stored)
				reflect.ValueOf(&typed[i].Patched).Elem().Set(row.Patched)
			}
			err := fn(ctx, typed)
			return err
		}
	}
	option := engine.UpdateOnlyOption(func(c *engine.UpdateConfig) { c.Judges = append(c.Judges, j) })
	return option
}

// typedUpdate is u as the UpdateResult of T its typed entry point
// returns.
func typedUpdate[T any](u engine.RowsUpdate) UpdateResult[T] {
	res := UpdateResult[T]{
		Changed: engine.TypedRows[T](u.Changed), Unchanged: engine.TypedRows[T](u.Unchanged), Missing: u.Missing,
		RelationRows: u.RelationRows, Indexes: (*UpdateIndexes)(u.Indexes),
	}
	return res
}

// KeyConflict is the OnConflict target of the resource's key: a row whose
// key the table holds conflicts. Under ClientOrGeneratedKeys a row whose
// key the KeyGenerator made conflicts with no row on it, nor on any target
// that holds the key's columns; a stored row holding that key fails the
// create, as a plain create's conflict does.
const KeyConflict = engine.KeyConflict

// ConflictResolution is what a create does with a row that conflicts on
// its OnConflict target (SkipExisting, MergeExisting). The zero value
// skips.
type ConflictResolution = engine.ConflictResolution

// SkipExisting leaves the existing row of a row that conflicts as it
// stands: the create writes nothing for it and reports the row in
// CreateResult.Existing.
func SkipExisting() ConflictResolution {
	conflictResolution := engine.SkipExisting()
	return conflictResolution
}

// MergeExisting writes the members of a row that conflicts into the
// existing row, each written whole as a replace writes it: a typed
// document as its type writes it, an untyped one as sent, a relation's
// memberships as exactly the keys given. Members the row does not name keep
// their stored values. A column of the target the update does not write, the
// key's among them, keeps its stored text where the row spells it otherwise;
// one it does write takes the row's. The write runs under the update's rules, its stamps
// and its policy (UpdateBatch with SkipUnchanged). The row is reported in
// CreateResult.Updated when the write changes it, and in
// CreateResult.Existing when it does not. To merge into a stored document,
// update the row with a merge patch (ParseMergePatch).
func MergeExisting(opts ...MergeOption) ConflictResolution {
	conflictResolution := engine.MergeExisting(opts...)
	return conflictResolution
}

// MergeOption configures MergeExisting.
type MergeOption = engine.MergeOption

// MergeMembers limits a merge to members, by their JSON names: a member a
// row names that members leave out is the create's alone, neither written
// into the existing row nor compared with it. Each call adds members; a
// call of none limits the merge to the members others named, or to none.
func MergeMembers(members ...string) MergeOption {
	option := engine.MergeMembers(members...)
	return option
}

// Revive lets a merge bring back a soft-deleted existing row: the floor
// the create reads conflicting rows under reaches deleted rows too, and a
// deleted row is restored (Restore) before the merge writes it, which
// reports it in CreateResult.Updated. Without it, a soft-deleted row
// conflicts as a row the scope does not reach does. A resource without a
// deleted column (DeletedColumn) refuses it.
func Revive() MergeOption {
	option := engine.Revive()
	return option
}

// OnConflict makes a create resolve a row that conflicts on target, the
// name of a unique constraint the resource declares (Unique) or
// KeyConflict, as resolution says, rather than fail. A row conflicts when
// a row of the table holds its values of the target's columns, as the
// database compares them ("abc" and "ABC" under a case-insensitive column); a
// row holding NULL in one of them conflicts with none, as NULLs are distinct.
// Two rows of one create with one value of the target are
// quarryerr.CodeDuplicateBatchRows. A conflict on any other constraint fails
// the create as ever. A target the database resolves no conflict on is refused
// before any statement (quarryerr.CodeConflictTargetUnusable): one a PostgreSQL
// DEFERRABLE constraint holds, a key no constraint is over exactly the columns
// of, or one held only by an index that tells apart values its column holds
// equal. Create describes the statements.
func OnConflict(target string, resolution ConflictResolution) CreateOption {
	option := engine.OnConflict(target, resolution)
	return option
}

// CreateIndexes are the positions among a create's requests of the rows
// of its result (CreateResult), each in ascending order.
type CreateIndexes struct {
	Created, Updated, Existing []int
}

// An option names the writes it applies to by the interfaces it
// implements, so a call takes exactly the options that apply to it and the
// compiler refuses the rest.
type (
	// CreateOption configures a create.
	CreateOption = engine.CreateOption
	// UpdateOption configures an update: Update, UpdateBatch and their
	// builds (quarryplan.Update, quarryplan.UpdateBatch).
	UpdateOption = engine.UpdateOption
	// DeleteOption configures a delete: Delete and its build
	// (quarryplan.Delete).
	DeleteOption = engine.DeleteOption
	// WriteOption configures every write: a create, an update and a
	// delete.
	WriteOption = engine.WriteOption
	// TargetOption configures every write of a target: Update, Restore and
	// Delete (RequireAll).
	TargetOption = engine.TargetOption
)

// Stamp sets column to at on every row the write writes: an update's
// rows whose columns or relation memberships it writes, and a soft
// delete's rows; a hard delete writes no column and refuses it. A later
// Stamp or StampSQL of the same column replaces it; each column is
// stamped once. A Stamp of the UpdatedAt column replaces the resource
// clock's time for the call. The key, tenant, soft-delete and CreatedAt
// columns are quarry's and refused.
func Stamp(column string, at time.Time) WriteOption {
	option := engine.Stamp(column, at)
	return option
}

// StampSQL is Stamp with expr, trusted server SQL the database evaluates
// such as NOW(): the database's clock.
func StampSQL(column, expr string) WriteOption {
	option := engine.StampSQL(column, expr)
	return option
}

// WithLimits bounds the call's write (Limits), overriding the resource's
// WriteLimits limit by limit: a limit it leaves zero takes the resource's.
// A negative limit is refused.
func WithLimits(l Limits) WriteOption {
	option := engine.WithLimits(engine.Limits(l))
	return option
}

// Increment sets column, an integer column, to one more than it holds on
// every row an update writes, its columns or its relation memberships: a
// counter the server moves, whatever the patch says. The statement's
// RETURNING reports the moved value. Each Increment adds a column; it
// composes with the stamps. The key, tenant, soft-delete and lifecycle
// columns are refused.
func Increment(column string) UpdateOption {
	option := engine.Increment(column)
	return option
}

// Expectation is a value the stored row must hold for a write of one key to
// write it (Expect, ExpectVersion): an option of Update, Replace, Restore and
// Delete, or one row's of an UpdateBatch (RowUpdate.Expect).
//
// It is part of the write's own WHERE, so a row that holds it is written by
// the statements the write sends without it, and no other writer comes
// between the comparison and the write. A row that holds something else is
// E2094 (quarryerr.CodePreconditionFailed, a 412 through quarry/exchange) and
// nothing is written: read the row again, and decide again. Only then does the
// write send one statement more, a read that tells such a row from a key the
// scope reaches no row of, which is reported as it is without an expectation;
// a row s.Policy hides is one of those. A write takes several, and its row
// must hold them all.
//
// An expectation is one row's: a filter's target, a target of several keys and
// an UpdateBatch's own options refuse it before any statement.
type Expectation = engine.Expectation

// ExpectVersion expects the resource's version column (VersionColumn) to hold
// version, as the caller read it: no write has changed the row since. A
// resource without one refuses it; expect the value of another column that
// every write of the row moves (Expect).
func ExpectVersion(version int64) Expectation {
	expectation := engine.ExpectVersion(version)
	return expectation
}

// Expect expects column, one the resource reads, to hold value as the database
// compares them: an update stamp, a revision the application counts, the owner
// a transfer takes the row from. A nil value, a nil pointer or a
// driver.Valuer of nil expects NULL. A column the resource does not read and
// a value the column's type does not hold are refused before any statement.
func Expect(column string, value any) Expectation {
	expectation := engine.Expect(column, value)
	return expectation
}

// SkipUnchanged updates only the target rows the patch's columns change: the
// UPDATE's WHERE also requires one of them to read back other than it does,
// so a row the patch leaves as it is keeps its stamps and its counters, and
// RETURNING reports only the rows that changed. A row whose relation
// memberships the patch moves is changed all the same
// (quarryplan.UpdatePlan.Touch). quarryplan.UpdatePlan.Current, run first,
// reads every target row, changed or not. A patch that assigns no column is
// unaffected: its Owner returns every target row already.
func SkipUnchanged() UpdateOption {
	option := engine.SkipUnchanged()
	return option
}
