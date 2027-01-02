package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/internal/violation"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// KeyConflict is the OnConflict target of the resource's key.
const KeyConflict = "$key"

// ConflictResolution is what a create does with a row that conflicts.
type ConflictResolution struct {
	merge bool
	// members limits the merge to these members, when limited
	// (MergeMembers).
	members []string
	limited bool
	revive  bool
}

// SkipExisting leaves the existing row of a row that conflicts as it stands.
func SkipExisting() ConflictResolution {
	return ConflictResolution{}
}

// MergeExisting writes a conflicting row's members into the existing row.
func MergeExisting(opts ...MergeOption) ConflictResolution {
	merge := ConflictResolution{merge: true}
	for _, opt := range opts {
		opt(&merge)
	}
	return merge
}

// MergeOption configures MergeExisting.
type MergeOption func(*ConflictResolution)

// MergeMembers limits a merge to members, by their JSON names.
func MergeMembers(members ...string) MergeOption {
	mergeMembers := MergeOption(func(c *ConflictResolution) {
		c.members = append(c.members, members...)
		c.limited = true
	})
	return mergeMembers
}

// Revive lets a merge bring back a soft-deleted existing row.
func Revive() MergeOption {
	revive := MergeOption(func(c *ConflictResolution) { c.revive = true })
	return revive
}

// OnConflict makes a create resolve a row that conflicts on target.
func OnConflict(target string, resolution ConflictResolution) CreateOption {
	onConflict := createOption(func(c *createConfig) {
		c.conflict = &conflictOption{target: target, resolution: resolution}
	})
	return onConflict
}

// conflictOption is what OnConflict set.
type conflictOption struct {
	target     string
	resolution ConflictResolution
}

// conflictTarget is an OnConflict target resolved against its resource:
// its name, its columns, and the unique constraint it is, nil for the key.
type conflictTarget struct {
	name    string
	columns []string
	unique  *uniqueConstraint
}

// live reports whether t holds among the live rows alone (LiveUnique).
func (t conflictTarget) live() bool {
	live := t.unique != nil && t.unique.live
	return live
}

// conflictTarget resolves name, an OnConflict target: KeyConflict, or a
// declared unique constraint's name (ErrConflictTarget otherwise).
func (r *Core) conflictTarget(name string) (conflictTarget, error) {
	if name == KeyConflict {
		key := conflictTarget{name: name, columns: r.PK}
		return key, nil
	}
	uniques := r.uniques()
	at := slices.IndexFunc(uniques, func(u uniqueConstraint) bool {
		named := u.name == name
		return named
	})
	if at < 0 {
		err := fmt.Errorf("quarry: %s: OnConflict %q: %w", r.Table, name, ErrConflictTarget)
		return conflictTarget{}, err
	}
	u := uniques[at]
	target := conflictTarget{name: name, columns: u.columns, unique: &u}
	return target, nil
}

// checkConflictTarget refuses server-filled target columns (E2104) and
// targets that reach past the tenant (E2103).
func (r *Core) checkConflictTarget(t conflictTarget, rows []*CreateRequest) error {
	scoped := r.tenant == "" || slices.Contains(t.columns, r.tenant)
	serverKeys := !r.writes.keys.bodyNames()
	if scoped && len(r.optionalKey) > 1 && !r.targetHoldsKey(t) {
		// Only a whole key can distinguish a generated key collision
		// from a conflict with a different row. Each body names all
		// key members or none, so the first member tells us which.
		serverKeys = slices.ContainsFunc(rows, func(row *CreateRequest) bool {
			_, named := row.members[r.optionalKey[0]]
			generated := !named
			return generated
		})
	}
	for _, column := range t.columns {
		keyFilled := serverKeys && column != r.tenant && slices.Contains(r.PK, column)
		def, defaulted := r.writes.defaults[column]
		databaseFilled := defaulted && def.kind == defaultDatabase
		if !keyFilled && !databaseFilled {
			continue
		}
		err := quarryerr.NewError(quarryerr.CodeConflictTargetFilled,
			fmt.Sprintf("conflict target %s holds column %s, which the server or the database fills for at least one row", t.name, column),
			conflictTargetDetail(t)...)
		return err
	}
	if scoped {
		return nil
	}
	err := quarryerr.NewError(quarryerr.CodeConflictTargetUnscoped,
		fmt.Sprintf("conflict target %s does not hold the tenant column %s, so another tenant's row could conflict", t.name, r.tenant),
		conflictTargetDetail(t)...)
	return err
}

// checkConflictArbiters refuses a target the database resolves no conflict on
// (E2131), as the catalog reads found the table's unique constraints: one a
// deferrable constraint holds, whatever else holds it, a key the database
// holds by a constraint over fewer columns, and one held only by indexes that
// tell apart two values its column holds equal (backend.UniqueIndex.Finer),
// under which one create row could have two existing rows. A table whose
// constraints no read found is left to the database. It follows the scope's
// own refusals: a resource declared UnverifiedKey has no constraint to find
// either, and is refused as one that only reads.
func (r *Core) checkConflictArbiters(t conflictTarget) error {
	held, found := r.provider.uniqueHeld(r.Table)
	if !found {
		return nil
	}
	liveOn := ""
	if t.live() {
		liveOn = r.deleted
	}
	arbiters := held.arbiters(t.columns, liveOn)
	if len(arbiters) == 0 {
		about := append(conflictTargetDetail(t), quarryerr.WithParameter(paramOnConflict))
		err := quarryerr.NewError(quarryerr.CodeConflictTargetUnusable,
			fmt.Sprintf("the database resolves no conflict on target %s: no unique constraint is over exactly its columns (%s)", t.name, strings.Join(t.columns, ", ")),
			about...)
		return err
	}
	at := slices.IndexFunc(arbiters, func(index backend.UniqueIndex) bool { return index.Deferrable })
	if at >= 0 {
		err := quarryerr.NewError(quarryerr.CodeConflictTargetUnusable,
			fmt.Sprintf("the database resolves no conflict on target %s: the constraint %s, which holds it, is deferrable", t.name, arbiters[at].Name),
			quarryerr.WithDetail(quarryerr.DetailConstraint, arbiters[at].Name), quarryerr.WithParameter(paramOnConflict))
		return err
	}
	for _, index := range arbiters {
		if len(index.Finer) == 0 {
			return nil
		}
	}
	finer := arbiters[0]
	err := quarryerr.NewError(quarryerr.CodeConflictTargetUnusable,
		fmt.Sprintf("the database resolves no conflict on target %s as its columns compare: the index %s, which holds it, tells apart values that column %s holds equal", t.name, finer.Name, strings.Join(finer.Finer, ", ")),
		quarryerr.WithDetail(quarryerr.DetailConstraint, finer.Name), quarryerr.WithParameter(paramOnConflict))
	return err
}

// paramOnConflict is the parameter a create's route takes its target by
// (exchange.ParamOnConflict).
const paramOnConflict = "on_conflict"

// conflictTargetDetail names t's unique constraint in an error's details;
// the key has no name.
func conflictTargetDetail(t conflictTarget) []quarryerr.ErrorOption {
	if t.unique == nil {
		return nil
	}
	detail := []quarryerr.ErrorOption{quarryerr.WithDetail(quarryerr.DetailConstraint, t.unique.name)}
	return detail
}

// composedUpsert is the conflict handling of a create with OnConflict, as
// composeCreate composed it before any statement.
type composedUpsert struct {
	target     conflictTarget
	resolution ConflictResolution
	// identities are each row's identity on the target (targetIdentity),
	// "" for a row that conflicts with none: one holding NULL in one of its
	// columns, unless NULLs conflict on the target
	// (uniqueConstraint.nullsConflict), or one whose key the KeyGenerator made
	// on a target holding the key (generatedKeys). values are each row's
	// values of its columns as the database holds them, nil for such a row.
	identities []string
	values     []Key
	// generatedKeys marks the rows whose key the KeyGenerator made when the
	// target holds the key's columns: a stored row such a row conflicts
	// with holds the key the generator made, not one the client asked for,
	// so it fails the create as the key's conflict.
	generatedKeys []bool
	// merges are each row's merge, for MergeExisting.
	merges []rowMerge
	// update is the configuration of the merge's update batch and the
	// revival's restore: the create's stamps and limits, SkipUnchanged.
	update UpdateConfig
}

// rowMerge is what a merge writes of one row: patch, the members it writes,
// each whole, nil for none, and held, the members it does not
// write, each of which must hold the stored value (E2092). alone marks a
// patch no update batch writes (backend.Resource.CheckBatchRow): one of a member
// of a JSON document the stored row decides, which an update of its own writes as
// Update does.
type rowMerge struct {
	patch *patch.ParsedPatch
	held  []HeldMember
	alone bool
}

// checkConflict resolves option, a create's OnConflict, refusing it
// before any row is composed: an undeclared target, one no row's values
// decide a conflict on or that reaches past the tenant
// (checkConflictTarget), Revive without a deleted column or on a target
// among the live rows alone (LiveUnique), which no deleted row conflicts
// on, and a member MergeMembers names that the resource lacks. One the
// database resolves no conflict on is refused once the scope is bound
// (checkConflictArbiters).
func (r *Core) checkConflict(option conflictOption, rows []*CreateRequest) (conflictTarget, error) {
	target, err := r.conflictTarget(option.target)
	if err != nil {
		return conflictTarget{}, err
	}
	err = r.checkConflictTarget(target, rows)
	if err != nil {
		return conflictTarget{}, err
	}
	resolution := option.resolution
	if resolution.revive && r.deleted == "" {
		err = fmt.Errorf("quarry: %s: Revive: the resource declares no deleted column (DeletedColumn): %w", r.Table, quarryerr.ErrUnsupported)
		return conflictTarget{}, err
	}
	if resolution.revive && target.live() {
		err = fmt.Errorf("quarry: %s: Revive: conflict target %s holds among the live rows alone (LiveUnique), so no deleted row conflicts on it: %w", r.Table, target.name, quarryerr.ErrUnsupported)
		return conflictTarget{}, err
	}
	err = r.checkMergeMembers(resolution)
	if err != nil {
		return conflictTarget{}, err
	}
	return target, nil
}

// composeUpsert composes the conflict handling of composed, a create of rows,
// on target (checkConflict), written being each row's composed columns and
// generated the rows whose key the KeyGenerator made (composeCreate): its
// rows' values of the target, and, for a merge, each row's merge, so a member
// no merge writes refuses the create before any statement whether or not its
// row conflicts.
func (r *Core) composeUpsert(target conflictTarget, rows []*CreateRequest, written []map[string]any, composed composedCreate, generated []bool, cfg createConfig) (*composedUpsert, error) {
	resolution := cfg.conflict.resolution
	var err error
	u := &composedUpsert{
		target: target, resolution: resolution,
		identities: make([]string, len(rows)), values: make([]Key, len(rows)), generatedKeys: make([]bool, len(rows)),
		update: UpdateConfig{writeConfig: cfg.writeConfig, skipUnchanged: true},
	}
	holdsKey := r.targetHoldsKey(target)
	for i, row := range written {
		if holdsKey && generated[i] {
			u.generatedKeys[i] = true
			continue
		}
		if target.unique == nil {
			u.identities[i], u.values[i] = composed.ids[i], composed.keys[i]
			continue
		}
		u.identities[i], u.values[i], err = r.targetValues(*target.unique, row)
		if err != nil {
			err = fmt.Errorf("quarry: %s: create row %d: %w", r.Table, i, err)
			return nil, err
		}
	}
	if !resolution.merge {
		return u, nil
	}
	u.merges = make([]rowMerge, len(rows))
	for i, row := range rows {
		u.merges[i], err = r.composeMerge(row, target, resolution)
		if err != nil {
			err = batchRowError(err, i)
			return nil, err
		}
	}
	return u, nil
}

// targetHoldsKey reports whether t holds every key column, so that a row
// conflicting on it holds the key of the row it conflicts with.
func (r *Core) targetHoldsKey(t conflictTarget) bool {
	for _, column := range r.PK {
		if !slices.Contains(t.columns, column) {
			return false
		}
	}
	return true
}

// targetValues are the identity and the values of the columns of u, a conflict
// target, in row, a create row's composed columns: "" and nil when it
// conflicts with none (uniqueTexts).
func (r *Core) targetValues(u uniqueConstraint, row map[string]any) (string, Key, error) {
	values := columnValues(row, u.columns)
	id, held, err := r.uniqueIdentity(u, values)
	if err != nil || !held {
		return "", nil, err
	}
	return id, values, nil
}

// targetTexts are the canonical texts of values, a create row's of target's
// columns (composedUpsert.values), in their order.
func (r *Core) targetTexts(target conflictTarget, values Key) ([]columnText, error) {
	if target.unique == nil {
		texts, err := r.keyColumns().texts(values)
		return texts, err
	}
	texts, _, err := r.uniqueTexts(*target.unique, values)
	return texts, err
}

// checkMergeMembers refuses a member MergeMembers named that no write
// takes and no response carries: a name no field has.
func (r *Core) checkMergeMembers(resolution ConflictResolution) error {
	for _, name := range resolution.members {
		_, created := r.members.create.byName[name]
		_, served := r.members.server.byName[name]
		_, responds := r.members.responds[name]
		if created || served || responds {
			continue
		}
		err := fmt.Errorf("quarry: %s: MergeMembers: %q is no member of the resource", r.Table, name)
		return err
	}
	return nil
}

// composeMerge composes what a merge writes of row (rowMerge): each member
// it names, unless MergeMembers leaves it out, as a replace sorts a body's
// members (replaceOf). A member the patch schema writes whole is
// written whole, as a replace writes it (patch.Parser.ParseMembers),
// validated by the patch schema, or by the server patch schema for a
// request the server made, and held to the request's own parse options; a
// null of a nullable field whose operations allow no remove, and a member
// the patch does not write that a response carries, the key and a
// `quarry:"create"` field among them, are held to the stored values, but for
// one of target's columns, by which the database has matched the two rows; any
// other member is E2091.
func (r *Core) composeMerge(row *CreateRequest, target conflictTarget, resolution ConflictResolution) (rowMerge, error) {
	schema := r.members.patch
	if row.serverMade {
		schema = r.members.server
	}
	var writes []patch.RawPatchOp
	var held []HeldMember
	for _, name := range corebase.SortedKeys(row.members) {
		if resolution.limited && !slices.Contains(resolution.members, name) {
			continue
		}
		value := row.members[name]
		pointer := core.FormatPointer(name)
		member := schema.byName[name]
		ps, writable := member.path, member.whole
		column, responds := r.members.responds[name]
		switch {
		case writable && responds && column != "" && ps.RefusesClear(value):
			held = append(held, HeldMember{name: name, column: column, clears: true})
		case writable:
			writes = append(writes, patch.RawPatchOp{Op: replaceOp, Path: pointer, Value: value, HasValue: true})
		case responds && slices.Contains(target.columns, column):
		case responds && column != "":
			held = append(held, HeldMember{name: name, column: column, value: value})
		default:
			err := quarryerr.NewError(quarryerr.CodeMemberNotWritable, fmt.Sprintf("member %q is not written by a merge into the existing row, nor held to it", name),
				quarryerr.WithPath(pointer), quarryerr.WithField(name))
			return rowMerge{}, err
		}
	}
	merge := rowMerge{held: held}
	if len(writes) == 0 {
		return merge, nil
	}
	parsed, err := patch.NewParser(schema.schema, r.Cfg).ParseMembers(writes)
	if err != nil {
		return rowMerge{}, err
	}
	merge.patch, err = applyPatchOptions(parsed, row.opts)
	if err != nil {
		return rowMerge{}, err
	}
	composed, err := patch.ComposePatch(merge.patch, patch.WithCatalogColumns(r.catalogColumns()))
	if err != nil {
		return rowMerge{}, err
	}
	merge.alone = len(composed.Preconditions()) > 0
	return merge, nil
}

// CreateIndexes are the positions of a create result's rows.
type CreateIndexes struct {
	Created, Updated, Existing []int
}

// upsertOutcome is what a create with OnConflict did with one row.
type upsertOutcome int8

const (
	outcomePending upsertOutcome = iota
	outcomeCreated
	outcomeUpdated
	outcomeExisting
	// outcomeAsIs keeps a row's outcome as it is (upsertRun.keep).
	outcomeAsIs
)

// upsertRun is one run of a create with OnConflict inside its transaction
// (Resource.upsert): each row's outcome and the row it reports, built
// afresh for each attempt of the transaction.
type upsertRun struct {
	r        *Core
	composed composedCreate
	scope    Scope
	outcomes []upsertOutcome
	rows     RowSlice
	// texts are each row's texts of the target's columns, nil for a row that
	// conflicts with none, and compared how the database compares them
	// (compareTargets). texts is nil for a target that compares byte for byte.
	texts    [][]columnText
	compared *comparedTexts
	// found are the existing rows of the rows that conflicted, by position.
	found     map[int]reflect.Value
	relations int64
	// insertRefused marks a run whose insert failed, rather than the read or
	// the writes of the existing rows.
	insertRefused bool
}

func newUpsertRun(r *Core, composed composedCreate, s Scope) *upsertRun {
	n := len(composed.req.Rows)
	run := &upsertRun{r: r, composed: composed, scope: s, outcomes: make([]upsertOutcome, n), rows: newRowSlice(r.rowsType, n, n), found: map[int]reflect.Value{}}
	return run
}

// upsert runs a create with OnConflict (Create) in one transaction
// (sqlexec.Executor.Atomic), afresh on each attempt.
func (r *Core) upsert(ctx context.Context, composed composedCreate, s Scope) (RowsCreate, error) {
	if len(composed.req.Rows) == 0 {
		empty := RowsCreate{Indexes: &CreateIndexes{}}
		return empty, nil
	}
	var result RowsCreate
	var run *upsertRun
	err := r.exec.Atomic(ctx, composed.req.Resource, composed.req.Constraints, func(ctx context.Context, exec sqlexec.Executor) error {
		run = newUpsertRun(r, composed, s)
		runErr := run.execute(ctx, exec)
		if runErr != nil {
			return runErr
		}
		result = run.result()
		return nil
	})
	if err != nil {
		if run != nil && run.insertRefused {
			r.locateRefused(ctx, composed, err)
		}
		return RowsCreate{}, err
	}
	return result, nil
}

// execute asks how the target compares the rows' values, where that is not byte
// for byte, then inserts every row, skipping those that conflict on the target,
// reads the existing rows of those that did under the scope, locked in key
// order, and resolves them. A row that conflicted but whose existing row the
// read does not find, deleted meanwhile or hidden by the scope, is inserted
// once more; one that conflicts again and is still not found is a
// *quarryerr.ConstraintError matching quarryerr.ErrConflict, as a plain
// create's conflict is.
func (u *upsertRun) execute(ctx context.Context, exec sqlexec.Executor) error {
	err := u.compareTargets(exec.CompareTexts(ctx, u.r.Desc, u.r.provider.typing(), OperationCreate))
	if err != nil {
		return err
	}
	pending := u.insertOrder()
	for range 2 {
		if len(pending) == 0 {
			break
		}
		var conflicted []int
		conflicted, err = u.insert(ctx, exec, pending)
		if err != nil {
			return err
		}
		pending, err = u.lockExisting(ctx, exec, conflicted)
		if err != nil {
			return err
		}
	}
	if len(pending) > 0 {
		err = u.conflict(pending[0])
		return err
	}
	if len(u.found) == 0 {
		return nil
	}
	if !u.composed.upsert.resolution.merge {
		for at, row := range u.found {
			u.rows.at(at).Set(row)
			u.outcomes[at] = outcomeExisting
		}
		return nil
	}
	err = u.merge(ctx, exec)
	return err
}

// compareTargets asks compare which of the rows' values of the target the
// database holds equal, for a target with a column that may hold two texts
// equal (loose), and refuses two rows of one value: E2097, as composeCreate
// refuses two of one text. Inserted, the second would conflict with the first.
func (u *upsertRun) compareTargets(compare backend.CompareTexts) error {
	upsert := u.composed.upsert
	target := upsert.target
	loose := slices.ContainsFunc(target.columns, u.r.loose)
	if !loose {
		return nil
	}
	u.texts = make([][]columnText, len(upsert.values))
	var held []int
	for at, values := range upsert.values {
		if values == nil {
			continue
		}
		texts, err := u.r.targetTexts(target, values)
		if err != nil {
			return err
		}
		u.texts[at] = texts
		held = append(held, at)
	}
	compared, err := u.r.compareTexts(target.columns, pick(u.texts, held), compare)
	if err != nil || compared == nil {
		return err
	}
	u.compared = compared
	first := make(map[string]int, len(held))
	for _, at := range held {
		id := compared.identity(u.texts[at])
		earlier, twice := first[id]
		if !twice {
			first[id] = at
			continue
		}
		constraint := ""
		if target.unique != nil {
			constraint = target.unique.name
		}
		err = duplicateRows(earlier, at, constraint)
		return err
	}
	return nil
}

// insertOrder is the rows' positions in the order of their values of the
// target, those that conflict with none first: as the database sorts the values
// where it may hold two texts equal, and by identity otherwise. Inserting a row
// whose target values another uncommitted transaction inserted waits for that
// transaction, so two creates that insert rows of the same values in opposite
// orders would each wait on the other; inserting in one order, as every create
// on the target does, however it spells the values, makes one wait for the
// other instead.
func (u *upsertRun) insertOrder() []int {
	identities := u.composed.upsert.identities
	order := make([]int, len(identities))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if u.texts == nil {
			byIdentity := strings.Compare(identities[a], identities[b])
			return byIdentity
		}
		if u.texts[a] == nil || u.texts[b] == nil {
			heldLast := cmp.Compare(len(u.texts[a]), len(u.texts[b]))
			return heldLast
		}
		compared := u.compared.compare(u.texts[a], u.texts[b])
		return compared
	})
	return order
}

// insert inserts the rows at positions, skipping those that conflict on
// the target, and returns the positions of the rows it skipped.
func (u *upsertRun) insert(ctx context.Context, exec sqlexec.Executor, positions []int) ([]int, error) {
	part := u.composed.subset(positions)
	sink := newCreateSink(u.r, part)
	err := exec.Insert(ctx, part.req, part.form, sink)
	if err != nil {
		u.insertRefused = true
		reindex(err, positions)
		return nil, err
	}
	u.relations += sink.relations
	var conflicted []int
	for j, at := range positions {
		if !sink.filled[j] {
			conflicted = append(conflicted, at)
			continue
		}
		u.rows.at(at).Set(sink.created.at(j))
		u.outcomes[at] = outcomeCreated
	}
	return conflicted, nil
}

// reindex sets the batch rows an insert of the rows at positions names in
// err, a *quarryerr.ConstraintError's or a *quarryerr.Error's, to the
// positions of those rows among the create's requests.
func reindex(err error, positions []int) {
	ce, constraint := errors.AsType[*quarryerr.ConstraintError](err)
	if constraint && ce.Index >= 0 && ce.Index < len(positions) {
		ce.Index = positions[ce.Index]
	}
	pe, coded := errors.AsType[*quarryerr.Error](err)
	if !coded {
		return
	}
	if pe.Index != nil && *pe.Index >= 0 && *pe.Index < len(positions) {
		at := positions[*pe.Index]
		pe.Index = &at
	}
	rows, named := pe.Details[quarryerr.DetailRows].([]int)
	if named {
		pe.Details[quarryerr.DetailRows] = pick(positions, rows)
	}
}

// lockExisting reads, locking them, the existing rows of the rows at
// positions, which conflicted, by their values of the target, under the
// create's scope (composeConflictRead), and keeps each in found: the row of a
// position whose values it holds, or that the database holds equal to them
// (tellRows). It returns the positions of the rows whose existing row it did
// not read.
func (u *upsertRun) lockExisting(ctx context.Context, exec sqlexec.Executor, positions []int) ([]int, error) {
	if len(positions) == 0 {
		return nil, nil
	}
	upsert := u.composed.upsert
	byIdentity := make(map[string]int, len(positions))
	values := make([]Key, 0, len(positions))
	for _, at := range positions {
		id := upsert.identities[at]
		if id == "" {
			continue
		}
		byIdentity[id] = at
		values = append(values, upsert.values[at])
	}
	if len(values) > 0 {
		read, err := u.r.composeConflictRead(u.scope, upsert, values)
		if err != nil {
			return nil, err
		}
		page, err := u.r.list(ctx, exec, read, nil)
		if err != nil {
			return nil, err
		}
		var strays []reflect.Value
		for i := range page.Rows.Len() {
			item := page.Rows.at(i)
			var id string
			id, err = u.r.targetIdentity(upsert.target, item)
			if err != nil {
				return nil, err
			}
			at, matched := byIdentity[id]
			if !matched {
				strays = append(strays, item)
				continue
			}
			u.found[at] = item
		}
		err = u.findStrays(ctx, exec, positions, strays)
		if err != nil {
			return nil, err
		}
	}
	missing := u.unfound(positions)
	return missing, nil
}

// unfound are the ones of positions whose existing row no read found.
func (u *upsertRun) unfound(positions []int) []int {
	missing := slices.DeleteFunc(slices.Clone(positions), func(at int) bool {
		_, found := u.found[at]
		return found
	})
	return missing
}

// findStrays keeps in found strays, the rows lockExisting read for positions
// that hold none of their values as written.
func (u *upsertRun) findStrays(ctx context.Context, exec sqlexec.Executor, positions []int, strays []reflect.Value) error {
	if len(strays) == 0 {
		return nil
	}
	upsert := u.composed.upsert
	open := slices.DeleteFunc(u.unfound(positions), func(at int) bool {
		conflictsWithNone := upsert.values[at] == nil
		return conflictsWithNone
	})
	compare := exec.CompareTexts(ctx, u.r.Desc, u.r.provider.typing(), OperationCreate)
	told, err := u.r.tellRows(upsert.target, upsert.values, open, strays, compare)
	if err != nil {
		return err
	}
	for i, row := range strays {
		at := told[i]
		_, twice := u.found[at]
		if twice {
			err = fmt.Errorf("quarry: %s: the read of the conflicting rows returned two that create row %d conflicts with", u.r.Table, at)
			return err
		}
		u.found[at] = row
	}
	return nil
}

// conflict is the error of create row at, which conflicted on the target but
// whose existing row the scope does not reach, or whose key the KeyGenerator
// made (generatedKeys): the *quarryerr.ConstraintError a plain create's
// conflict on the target, or on the key, is, matching quarryerr.ErrConflict.
func (u *upsertRun) conflict(at int) error {
	upsert := u.composed.upsert
	target := upsert.target
	v := backend.Violation{Kind: quarryerr.ConstraintUnique, Columns: slices.Clone(target.columns)}
	if target.unique != nil {
		v.Constraint = target.unique.name
	}
	if upsert.generatedKeys[at] {
		v = backend.Violation{Kind: quarryerr.ConstraintUnique, Columns: slices.Clone(u.r.PK)}
	}
	err := violation.Error(u.r.Desc, v, violation.OfInsert(u.composed.req, at, 1))
	return err
}

// merge resolves the conflicting rows by MergeExisting: it holds each
// row's held members to its existing row (E2092), restores the
// soft-deleted ones under Revive, then writes each row's members into its
// existing row in one update batch with SkipUnchanged, reporting a row
// the batch changed, or the restore brought back, in Updated, and every
// other in Existing.
func (u *upsertRun) merge(ctx context.Context, exec sqlexec.Executor) error {
	upsert := u.composed.upsert
	positions := corebase.SortedKeys(u.found)
	for _, at := range positions {
		err := u.r.judgeRow(upsert.merges[at].held, u.found[at])
		if err != nil {
			err = batchRowError(err, at)
			return err
		}
		u.rows.at(at).Set(u.found[at])
		u.outcomes[at] = outcomeExisting
	}
	byKey := make(map[string]int, len(positions))
	keys := make([]Key, len(positions))
	for i, at := range positions {
		id, err := u.r.rowKey(u.found[at])
		if err != nil {
			return err
		}
		byKey[id] = at
		keys[i], err = u.r.KeyOf(u.found[at])
		if err != nil {
			return err
		}
	}
	if upsert.resolution.revive {
		err := u.revive(ctx, exec, positions, keys, byKey)
		if err != nil {
			return err
		}
	}
	var batch []RowUpdate
	var together, alone []int
	for i, at := range positions {
		m := upsert.merges[at]
		switch {
		case m.patch == nil:
		case m.alone:
			alone = append(alone, i)
		default:
			batch, together = append(batch, RowUpdate{Key: keys[i], Patch: m.patch}), append(together, at)
		}
	}
	err := u.mergeBatch(ctx, exec, batch, byKey)
	if err != nil {
		reindex(err, together)
		return err
	}
	for _, i := range alone {
		err = u.mergeAlone(ctx, exec, positions[i], keys[i], byKey)
		if err != nil {
			return err
		}
	}
	return nil
}

// mergeBatch writes batch, the merges an update batch writes, in one
// update batch (UpdateBatch with SkipUnchanged).
func (u *upsertRun) mergeBatch(ctx context.Context, exec sqlexec.Executor, batch []RowUpdate, byKey map[string]int) error {
	if len(batch) == 0 {
		return nil
	}
	req, err := u.r.composeBatch(batch, u.scope, u.composed.upsert.update)
	if err != nil {
		return err
	}
	req.ReplacesPairs = true
	sink, err := u.r.newBatchSink(req)
	if err != nil {
		return err
	}
	err = exec.UpdateBatch(ctx, req, sink)
	if err != nil {
		return err
	}
	u.relations += sink.res.RelationRows
	err = u.keep(sink.res.Changed, byKey, outcomeUpdated)
	if err != nil {
		return err
	}
	err = u.keep(sink.res.Unchanged, byKey, outcomeAsIs)
	return err
}

// mergeAlone writes the merge of create row at, one no update batch
// writes (rowMerge.alone), into its existing row, of key, by an update of
// its own, which reports it in Updated when it wrote the row: a column or
// a membership.
func (u *upsertRun) mergeAlone(ctx context.Context, exec sqlexec.Executor, at int, key Key, byKey map[string]int) error {
	upsert := u.composed.upsert
	now := u.r.Cfg.Now()
	req, _, err := u.r.composeUpdate(upsert.merges[at].patch, ByKeys(key), u.scope, upsert.update, now)
	if err != nil {
		err = batchRowError(err, at)
		return err
	}
	sink := &updateSink{r: u.r, keys: len(req.Keys)}
	err = exec.Update(ctx, req, sink)
	if err != nil {
		err = batchRowError(err, at)
		return err
	}
	res := sink.result()
	u.relations += res.RelationRows
	err = u.keep(res.Changed, byKey, outcomeUpdated)
	if err != nil {
		return err
	}
	err = u.keep(res.Unchanged, byKey, outcomeAsIs)
	return err
}

// revive restores the existing rows of keys, at positions, that are
// soft-deleted (Restore, which leaves a live row unchanged), reporting
// each it brought back in Updated as the restore left it.
func (u *upsertRun) revive(ctx context.Context, exec sqlexec.Executor, positions []int, keys []Key, byKey map[string]int) error {
	var deleted []Key
	for i, at := range positions {
		gone, err := u.r.softDeleted(u.found[at])
		if err != nil {
			return err
		}
		if gone {
			deleted = append(deleted, keys[i])
		}
	}
	if len(deleted) == 0 {
		return nil
	}
	req, target, err := u.r.composeRestore(ByKeys(deleted...), u.scope, u.composed.upsert.update)
	if err != nil {
		return err
	}
	sink := &updateSink{r: u.r, keys: len(target.ids)}
	err = exec.Update(ctx, req, sink)
	if err != nil {
		return err
	}
	res := sink.result()
	u.relations += res.RelationRows
	err = u.keep(res.Changed, byKey, outcomeUpdated)
	return err
}

// keep reports rows, rows a write of the existing rows returned, at the
// positions of their keys (byKey), as the write left them, and as outcome
// unless it is outcomeAsIs, which keeps the position's.
func (u *upsertRun) keep(rows RowSlice, byKey map[string]int, outcome upsertOutcome) error {
	for i := range rows.Len() {
		row := rows.at(i)
		id, err := u.r.rowKey(row)
		if err != nil {
			return err
		}
		at, ok := byKey[id]
		if !ok {
			err = fmt.Errorf("quarry: %s: a merge returned a row no create row conflicted with", u.r.Table)
			return err
		}
		u.rows.at(at).Set(row)
		if outcome != outcomeAsIs {
			u.outcomes[at] = outcome
		}
	}
	return nil
}

// result is the run's rows by outcome, each in the order of its requests,
// with their positions.
func (u *upsertRun) result() RowsCreate {
	indexes := &CreateIndexes{}
	res := RowsCreate{RelationRows: u.relations, Indexes: indexes}
	for at, outcome := range u.outcomes {
		row := u.rows.at(at)
		switch outcome {
		case outcomeCreated:
			res.Created.push(row)
			indexes.Created = append(indexes.Created, at)
		case outcomeUpdated:
			res.Updated.push(row)
			indexes.Updated = append(indexes.Updated, at)
		case outcomeExisting:
			res.Existing.push(row)
			indexes.Existing = append(indexes.Existing, at)
		}
	}
	return res
}

// composeConflictRead composes the read of the existing rows holding
// values of the upsert's target under scope s: the floor a write in s
// selects its targets by (updateFilter), deleted rows included under
// Revive, every row in one page in key order and locked, so two creates
// resolving the same rows lock them in one order and neither waits on a
// lock the other holds. It is a get's read (OperationGet).
func (r *Core) composeConflictRead(s Scope, upsert *composedUpsert, values []Key) (backend.ListRequest, error) {
	now := r.Cfg.Now()
	scope, err := r.bindUpdateScope(s, now)
	if err != nil {
		return backend.ListRequest{}, err
	}
	deleted := r.deleted
	if upsert.resolution.revive {
		deleted = ""
	}
	policy := filter.ComposeConstraints(filter.RepositoryScope{TenantColumn: r.tenant, TenantID: scope.tenant, DeleteColumn: deleted}, nil, scope.policy)
	policy.And = append(policy.And, holdingAny(upsert.target.columns, values))
	read, err := r.composeRead(policy, len(values), scope.now, scope.relations())
	if err != nil {
		return backend.ListRequest{}, err
	}
	read.Lock, read.Op = true, OperationGet
	return read, nil
}

// holdingAny admits the rows that hold one of values, each a row's values of
// columns. SQL's IN matches no NULL, so the values holding NULL in the same
// columns are a group of their own, which asks those columns to be NULL.
func holdingAny(columns []string, values []Key) *filter.PolicyConstraints {
	type group struct {
		nulls, present []string
		values         []Key
	}
	var groups []*group
	byNulls := map[string]*group{}
	for _, held := range values {
		var nulls, present []string
		var rest Key
		for i, column := range columns {
			if held[i] == nil {
				nulls = append(nulls, column)
				continue
			}
			present, rest = append(present, column), append(rest, held[i])
		}
		id := strings.Join(nulls, ",")
		g, seen := byNulls[id]
		if !seen {
			g = &group{nulls: nulls, present: present}
			byNulls[id] = g
			groups = append(groups, g)
		}
		g.values = append(g.values, rest)
	}
	holders := make([]*filter.PolicyConstraints, len(groups))
	for i, g := range groups {
		holders[i] = &filter.PolicyConstraints{}
		if len(g.present) > 0 {
			holders[i].Constraints = append(holders[i].Constraints, &filter.PolicyConstraint{Fields: g.present, Operator: filter.OpIn, Value: g.values})
		}
		for _, column := range g.nulls {
			holders[i].Constraints = append(holders[i].Constraints, &filter.PolicyConstraint{Field: column, Operator: filter.OpNull})
		}
	}
	if len(holders) == 1 {
		only := holders[0]
		return only
	}
	holding := &filter.PolicyConstraints{Or: holders}
	return holding
}

// composeRead composes the read of the rows policy admits at now, its
// relations reached under relations, in one page of at most rows in key order.
func (r *Core) composeRead(policy *filter.PolicyConstraints, rows int, now time.Time, relations filtersql.RelationScope) (backend.ListRequest, error) {
	lq, err := newListQuery(r.FilterSchema, r.sortSchema, r.searchSchema, r.dialect, r.Cfg)
	if err != nil {
		return backend.ListRequest{}, err
	}
	list, err := lq.Compose(
		filtersql.ListLimit(rows),
		filtersql.ListMaxLimit(rows),
		filtersql.ListPolicy(policy),
		filtersql.ListNow(now),
		filtersql.ListSortResult(&filter.SortResult{}),
		filtersql.ListRelationScope(relations),
	)
	if err != nil {
		return backend.ListRequest{}, err
	}
	read := backend.ListRequest{Resource: r.Desc, List: list, Catalog: r.provider.typing()}
	return read, nil
}

// targetIdentity is row's identity on target, as targetValues gives a
// create row's: its key's for KeyConflict, otherwise its values of the
// unique constraint's columns as the database holds them, "" when it
// conflicts with none.
func (r *Core) targetIdentity(target conflictTarget, row reflect.Value) (string, error) {
	if target.unique == nil {
		id, err := r.rowKey(row)
		return id, err
	}
	stored, err := r.storedValues(row, target.columns)
	if err != nil {
		return "", err
	}
	id, _, err := r.uniqueIdentity(*target.unique, stored)
	return id, err
}

// storedTargetTexts are row's canonical texts of target's columns, as
// targetTexts gives a create row's.
func (r *Core) storedTargetTexts(target conflictTarget, row reflect.Value) ([]columnText, error) {
	if target.unique == nil {
		key, err := r.storedKey(row)
		if err != nil {
			return nil, err
		}
		texts, err := r.keyColumns().texts(key)
		return texts, err
	}
	stored, err := r.storedValues(row, target.columns)
	if err != nil {
		return nil, err
	}
	texts, _, err := r.uniqueTexts(*target.unique, stored)
	return texts, err
}

// storedValues are row's values of columns, in their order, as the database
// holds them (corevalue.StorageValue).
func (r *Core) storedValues(row reflect.Value, columns []string) ([]any, error) {
	stored := make([]any, len(columns))
	for i, column := range columns {
		value, err := r.ColumnValue(row, column)
		if err != nil {
			return nil, err
		}
		stored[i], err = corevalue.StorageValue(r.columnTypeInfo(column), value)
		if err != nil {
			err = fmt.Errorf("quarry: %s: column %s: %w", r.Table, column, err)
			return nil, err
		}
	}
	return stored, nil
}

// softDeleted reports whether row holds a value in the resource's deleted
// column: whether a list reads it only with IncludeDeleted.
func (r *Core) softDeleted(row reflect.Value) (bool, error) {
	stored, err := r.storedValues(row, []string{r.deleted})
	if err != nil {
		return false, err
	}
	_, present, err := corevalue.StoredScalarOf(r.columnTypeInfo(r.deleted), stored[0])
	if err != nil {
		err = fmt.Errorf("quarry: %s: column %s: %w", r.Table, r.deleted, err)
		return false, err
	}
	return present, nil
}
