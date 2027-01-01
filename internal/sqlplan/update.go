package sqlplan

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// Update is a composed update compiled for a dialect: the statements that
// read, judge, lock and write its targets (quarryplan.UpdatePlan describes
// each), and what decides the statements that follow once its owners' keys
// are known (Relations, Reread).
//
// Current or Lock, whichever the plan has, is its first statement and
// decides its targets: it locks them in key order, and Conflict and Owner
// are Keyed to the rows it locked (Bound), so a row that comes to match
// after it ran is not the update's.
type Update struct {
	Owner    Bound
	Current  *Statement
	Lock     *Statement
	Conflict *Bound
	// Stale reads the key of the row an update expects something of
	// (backend.UpdateRequest.Expected), whatever the row holds: nil for an
	// update that expects nothing. An executor runs it when the first
	// statement that reaches the row, Current or Owner, returned none, and a
	// row it reads fails the update (StaleError).
	Stale *Statement
	// Writes reports whether the update changes anything: a column Owner
	// assigns, or a relation membership.
	Writes bool
	// Assigns reports whether Owner is an UPDATE: the patch assigns a
	// column, so the rows it returns are the ones it wrote.
	Assigns bool
	// Judged reports an update whose sink judges its targets before it
	// writes (backend.UpdateRequest.Judged): Current, which an Owner that
	// assigns always has then, or else Owner, reads them.
	Judged bool
	// RequireAll reports an update whose sink refuses it when a key reached no
	// row (backend.UpdateRequest.RequireAll): Lock counts the rows of several
	// keys before Owner writes them, on every dialect.
	RequireAll bool
	// MaxRows is the most rows a filter target may hold
	// (backend.UpdateRequest.PairBound: its MaxRows, or fewer where its
	// MaxPairs admits fewer), zero for a key target: Current or Lock,
	// whichever the plan has, reads at most one more, and so does an Owner
	// that is a SELECT, so an executor that reads more refuses the update
	// (TooManyRows) before Owner writes. An UPDATE Owner writes no row its
	// first statement did not lock, so it returns no more.
	MaxRows int

	// preconditions are what Conflict judges, by the position it returns
	// (ConflictError).
	preconditions []patch.Precondition
	relations     []patch.RelationPatchOp
	// pastPairs are the junction rows the relations name for a row past
	// MaxRows, pastRelation the relation whose changes take them past
	// maxPairs, and maxPairs the junction rows the update may name, when
	// they rather than the request's MaxRows set MaxRows; zero otherwise.
	pastPairs, maxPairs int
	pastRelation        string
	// touch writes a row whose memberships the relations move and whose
	// columns Owner did not write (Touch); nil when it assigns nothing.
	touch    *patch.ComposedPatch
	table    string
	expected *backend.Expectation
}

// StaleError is the failure of an update whose Stale statement returned a
// row: the row does not hold what the update expects of it. Nil for an
// update that expects nothing.
func (u *Update) StaleError() error {
	if u.expected == nil {
		return nil
	}
	err := u.expected.Stale(u.table)
	return err
}

// ConflictError is the failure of an update whose Conflict statement
// returned unmet, the position of the first precondition the row fails:
// its operation's E2077, as patch.Applier reports an operation
// that does not apply.
func (u *Update) ConflictError(unmet int64) error {
	if unmet < 0 || unmet >= int64(len(u.preconditions)) {
		err := fmt.Errorf("quarry: %s: the conflict statement returned precondition %d of %d", u.table, unmet, len(u.preconditions))
		return err
	}
	err := u.preconditions[unmet].Err()
	return err
}

// TooManyRows is the refusal of a filter target that holds more rows than
// MaxRows: backend.TooManyPairs, counting the row past it, where the
// request's MaxPairs set the bound, and backend.TooManyRows otherwise.
func (u *Update) TooManyRows() error {
	if u.pastRelation != "" {
		err := backend.TooManyPairs(u.table, u.pastRelation, u.pastPairs, u.maxPairs)
		return err
	}
	err := backend.TooManyRows(u.table, u.MaxRows)
	return err
}

// HasRelations reports whether the patch changes relation memberships,
// which an update changes after Owner, in the same transaction.
func (u *Update) HasRelations() bool {
	hasRelations := len(u.relations) > 0
	return hasRelations
}

// Touches reports whether a row whose memberships the update moves, and
// whose columns Owner did not write, takes a statement of its own (Touch):
// the patch changes relations, and the update stamps or counts the rows
// it writes.
func (u *Update) Touches() bool {
	touches := u.touch != nil
	return touches
}

// CompileUpdate compiles req for d: the patch's SET clause, then a WHERE of
// req.Where, then RETURNING the resource's Columns; SkipUnchanged also ANDs
// the patch's change predicate into the WHERE. A patch that writes members
// of a JSON document ANDs in the precondition RFC 6902 sets those
// operations as well, and is compiled with Current and Conflict, so a
// target row it does not apply to fails the update rather than being
// skipped.
func CompileUpdate(untyped filtersql.Dialect, req backend.UpdateRequest) (*Update, error) {
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	update, err := req.Options.Compose(req.Patch)
	if err != nil {
		return nil, err
	}
	err = res.CheckUpdate(update)
	if err != nil {
		return nil, err
	}
	set, err := patchsql.Render(update, d, renderOptions(res, req.Options)...)
	if err != nil {
		return nil, err
	}

	where, args, err := updateWhere(d, req, set.ParamCount)
	if err != nil {
		return nil, err
	}
	columns := res.SQL.Projection
	table := d.QuoteIdent(res.Table)
	// A statement that locks rows of a target that can hold several takes
	// them in key order, as a batch's Current does, so two updates over
	// overlapping rows lock in one order and neither holds a row the other
	// waits for while it waits for one the other holds. A dialect without
	// row locks serializes writers in their transaction instead.
	lock := d.RowLock()
	var order string
	if lock != "" && len(req.Keys) != 1 {
		order = " ORDER BY " + keyOrder(d, res)
	}
	// A filter target's reads stop one row past its bound: that row tells
	// the executor the filter matches too many.
	relations := update.RelationOps()
	maxRows, byPairs, err := req.PairBound(relations)
	if err != nil {
		return nil, err
	}
	var bound string
	if maxRows > 0 {
		bound = " LIMIT " + strconv.Itoa(maxRows+1)
	}
	locked := order + bound + lock
	plan := &Update{relations: relations, table: res.Table, MaxRows: maxRows, Judged: req.Judged, RequireAll: req.RequireAll}
	if byPairs {
		plan.pastPairs, plan.pastRelation = backend.RelationPairs(relations, maxRows+1, req.MaxPairs)
		plan.maxPairs = req.MaxPairs
	}
	if len(relations) > 0 {
		touch := update.Touch()
		if touch.Assigns() {
			plan.touch = touch
		}
	}
	switch {
	case set.SetClause != "":
		// where's root is a group, which renders parenthesized, or one
		// condition, so each guard ANDs onto all of it.
		guarded := where
		if set.Precondition != "" {
			guarded += " AND " + set.Precondition
		}
		if req.Options.SkipUnchanged {
			guarded += " AND " + set.ChangePredicate
		}
		guardedByCurrent := req.Options.SkipUnchanged || set.Precondition != "" || req.Judged
		// Without Current, the UPDATE would take its own locks in the order
		// its plan reads the rows, so Lock takes them in key order first,
		// and counts a filter target's rows before the UPDATE writes them.
		ordersLocks := lock != "" && len(req.Keys) != 1
		// A missing key among several is found before the others are written.
		countsKeys := req.RequireAll && len(req.Keys) > 1
		if guardedByCurrent || ordersLocks || countsKeys || maxRows > 0 {
			bare, bareArgs, err := updateWhere(d, req, 0)
			if err != nil {
				return nil, err
			}
			if guardedByCurrent {
				plan.Current = &Statement{SQL: "SELECT " + columns + " FROM " + table + " WHERE " + bare + locked, Args: bareArgs}
			} else {
				var keys string
				keys, err = keyProjection(res)
				if err != nil {
					return nil, err
				}
				plan.Lock = &Statement{SQL: "SELECT " + keys + " FROM " + table + " WHERE " + bare + locked, Args: bareArgs}
			}
		}
		// The first statement decides the targets; what follows it reaches
		// the rows it locked and no other.
		first := plan.Current != nil || plan.Lock != nil
		if set.Precondition != "" {
			plan.preconditions = update.Preconditions()
			plan.Conflict, err = conflictStatement(d, req, plan.preconditions, first)
			if err != nil {
				return nil, err
			}
		}
		updating := "UPDATE " + table + " SET " + set.SetClause + " WHERE "
		returning := " RETURNING " + columns
		ownerArgs := set.Args
		ownerArgs = append(ownerArgs, args...)
		if first {
			plan.Owner = keyedTo(d, res, first, updating, guarded, returning, ownerArgs)
		} else {
			plan.Owner = unbound(res.Table, updating+guarded, returning, ownerArgs)
		}
		plan.Writes, plan.Assigns = true, true
	case len(relations) > 0:
		// No column changes: lock the owners so concurrent replacements of
		// one relation cannot interleave their DELETE and INSERT.
		plan.Owner = unbound(res.Table, "SELECT "+columns+" FROM "+table+" WHERE "+where+locked, "", args)
		plan.Writes = true
	default:
		plan.Owner = unbound(res.Table, "SELECT "+columns+" FROM "+table+" WHERE "+where+bound, "", args)
	}
	plan.expected = req.Expected
	plan.Stale, err = staleStatement(d, res, req.Relations, req.Expected)
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// staleStatement reads the keys of the rows of expectations' Reach
// (backend.Expectation): the rows a write that expects something of each
// reaches whatever they hold. Nil when none expects anything. It takes no
// lock: nothing is written once it runs.
func staleStatement(d filtersql.Dialect, res *backend.Resource, scope filtersql.RelationScope, expectations ...*backend.Expectation) (*Statement, error) {
	var reached []string
	var args []any
	for _, expected := range expectations {
		if expected == nil {
			continue
		}
		where, bound, err := compileWhere(d, res, expected.Reach, scope, len(args))
		if err != nil {
			return nil, err
		}
		reached = append(reached, "("+where+")")
		args = append(args, bound...)
	}
	if len(reached) == 0 {
		return nil, nil
	}
	keys, err := keyProjection(res)
	if err != nil {
		return nil, err
	}
	stmt := &Statement{SQL: "SELECT " + keys + " FROM " + d.QuoteIdent(res.Table) + " WHERE " + strings.Join(reached, " OR "), Args: args}
	return stmt, nil
}

// conflictStatement selects, from one target row the patch's preconditions
// do not all hold for, the position of the first that fails there:
// a row of those the update's first statement locked when first holds.
func conflictStatement(d filtersql.Dialect, req backend.UpdateRequest, pre []patch.Precondition, first bool) (*Bound, error) {
	where, args, err := updateWhere(d, req, 0)
	if err != nil {
		return nil, err
	}
	bind := func(v any) string {
		args = append(args, v)
		bind := d.Placeholder(len(args))
		return bind
	}
	all, firstUnmet, err := patchsql.RenderPreconditions(d, pre, bind)
	if err != nil {
		return nil, err
	}
	conflict := new(keyedTo(d, req.Resource, first, "SELECT "+firstUnmet+" FROM "+d.QuoteIdent(req.Resource.Table)+" WHERE ", where+" AND NOT "+all, " LIMIT 1", args))
	return conflict, nil
}

// updateWhere is the WHERE of req's target, its placeholders after offset
// ones: as its resource keeps it (backend.UpdateRequest.WhereSQL), or compiled
// (compileWhere).
func updateWhere(d filtersql.Dialect, req backend.UpdateRequest, offset int) (string, []any, error) {
	if req.WhereSQL != nil {
		where, args, err := req.WhereSQL(offset)
		return where, args, err
	}
	where, args, err := compileWhere(d, req.Resource, req.Where, req.Relations, offset)
	return where, args, err
}

// compileWhere is the WHERE an update statement carries: where, the floor a
// list in the update's scope reads ANDed with the target, compiled for d
// with its placeholders after offset ones, reaching related rows under
// scope.
func compileWhere(d filtersql.Dialect, res *backend.Resource, where *filter.FilterAST, scope filtersql.RelationScope, offset int) (string, []any, error) {
	built, err := filtersql.NewSQLBuilder(res.Schema, d, filtersql.WithStartParam(offset), filtersql.WithRelationScope(scope)).Build(where)
	if err != nil {
		return "", nil, err
	}
	return built.Where, built.Args, nil
}

// RelationStatement is a statement that changes the memberships of Relation.
type RelationStatement struct {
	Relation *core.RelationSchema
	Statement
}

// Relations renders the update's relation changes for owners: the keys of
// the rows plan's Owner, and Current when it has it, returned, changed then
// unchanged, normalized (backend.UpdateSink.Keys), never the requested
// keys, tenant-scoped as the update was. An update runs them after those
// statements, in their transaction. No owners need no statements.
//
// A replace or an add writes one junction row per owner and value, so a
// filter-targeted update that matches many rows writes as many pairs as its
// rows times the patch's values: bound the target as the batch it is.
//
// With returnOwners each statement returns the owner key of every pair it
// changes (patchsql.RelationOptions.ReturnOwners).
func Relations(untyped filtersql.Dialect, req backend.UpdateRequest, plan *Update, owners []core.Key, returnOwners bool) ([]RelationStatement, error) {
	if len(plan.relations) == 0 || len(owners) == 0 {
		return nil, nil
	}
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	var out []RelationStatement
	for _, op := range plan.relations {
		opts := relationOptions(d, res, req.Relations, op.Field, op.Schema)
		opts.ReturnOwners = returnOwners
		var stmts []patchsql.RelationStatement
		stmts, err = patchsql.RenderRelationOp(op, d, owners, opts)
		if err != nil {
			err = fmt.Errorf("quarry: %s: relation %q: %w", res.Table, op.Field, err)
			return nil, err
		}
		for _, stmt := range stmts {
			out = append(out, RelationStatement{Relation: op.Schema, Statement: Statement(stmt)})
		}
	}
	return out, nil
}

// relationOptions are what the pair statements of res's relation field,
// of schema rel, are rendered with under scope: res's rows as the owners,
// scope's tenant, and, through a target table, the targets scope may
// relate (filtersql.VisibleRelated).
func relationOptions(d filtersql.Dialect, res *backend.Resource, scope filtersql.RelationScope, field string, rel *core.RelationSchema) patchsql.RelationOptions {
	opts := patchsql.RelationOptions{Owner: patchsql.RelationOwner{Table: res.Table, Key: slices.Clone(res.Key), Tenant: res.Tenant}}
	opts.TenantValue = scope.Tenant
	if rel.TargetTable != "" {
		schema := res.Schema.Fields[field]
		opts.TargetVisible = func(alias string, bind func(any) string) (string, error) {
			visibleRelated, err := filtersql.VisibleRelated(schema, d, alias, scope, bind)
			return visibleRelated, err
		}
	}
	return opts
}

// Reread is the statement that reads the rows with keys owners, keys
// Relations was given, as the resource's Columns again: an update runs it
// after the relation statements, in their transaction, and its rows
// replace the ones Owner and Current returned, in no particular order. A
// computed column (quarry.ReadExpr) may read a relation's pairs, which Owner
// and Current read before the statements changed them. Nil when plan
// changes no relation, the resource has no computed column or there are no
// keys: the rows already read are current.
//
// The rows are held to the update's tenant and nothing else: the keys are
// the rows the update wrote, which RETURNING reports whatever their deleted
// column or the policy now say.
func Reread(untyped filtersql.Dialect, req backend.UpdateRequest, plan *Update, owners []core.Key) (*Statement, error) {
	if len(plan.relations) == 0 {
		return nil, nil
	}
	stmt, err := reread(untyped, req.Resource, req.Catalog, req.Relations.Tenant, owners)
	return stmt, err
}

// reread is the statement that reads res's rows of tenant with keys owners
// as its Columns, for a write whose relation statements a computed column
// may read; nil without computed columns or keys.
func reread(untyped filtersql.Dialect, res *backend.Resource, catalog core.Catalog, tenant any, owners []core.Key) (*Statement, error) {
	if !res.Computed || len(owners) == 0 {
		return nil, nil
	}
	d, err := Typed(untyped, catalog, res)
	if err != nil {
		return nil, err
	}
	where, args, err := ownersWhere(d, res, tenant, owners, 0)
	if err != nil {
		err = fmt.Errorf("quarry: %s: reread: %w", res.Table, err)
		return nil, err
	}
	stmt := &Statement{
		SQL:  "SELECT " + res.SQL.Projection + " FROM " + d.QuoteIdent(res.Table) + " WHERE " + where,
		Args: args,
	}
	return stmt, nil
}

// Touch is the statement that writes the rows of the update's tenant with
// keys owners, rows whose memberships the relation statements moved and
// whose columns Owner did not write: the patch's touch
// (patch.ComposedPatch.Touch), its stamps and counters alone, RETURNING
// the resource's Columns. An update runs it after its relation statements,
// in their transaction, so a membership change writes its row as a column
// write does: the UpdatedAt stamp past the row's own, by the rule Owner
// stamps it by, and the version one up. Nil when the update stamps and
// counts nothing (Touches) or there are no owners: the rows are written
// all the same, and nothing of them changes.
func Touch(untyped filtersql.Dialect, req backend.UpdateRequest, plan *Update, owners []core.Key) (*Statement, error) {
	if plan.touch == nil || len(owners) == 0 {
		return nil, nil
	}
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	set, err := patchsql.Render(plan.touch, d, patchsql.WithTable(res.Table))
	if err != nil {
		err = fmt.Errorf("quarry: %s: touch: %w", res.Table, err)
		return nil, err
	}
	where, args, err := ownersWhere(d, res, req.Relations.Tenant, owners, set.ParamCount)
	if err != nil {
		err = fmt.Errorf("quarry: %s: touch: %w", res.Table, err)
		return nil, err
	}
	// The SET clause's placeholders come first, then the WHERE's.
	bound := slices.Concat(set.Args, args)
	stmt := &Statement{
		SQL:  "UPDATE " + d.QuoteIdent(res.Table) + " SET " + set.SetClause + " WHERE " + where + " RETURNING " + res.SQL.Projection,
		Args: bound,
	}
	return stmt, nil
}

// ownersWhere is the WHERE that holds res's rows to tenant's with keys
// owners, compiled for d with its placeholders after offset ones. It reads
// no deleted column or policy: the owners are rows the write already
// reached.
func ownersWhere(d filtersql.Dialect, res *backend.Resource, tenant any, owners []core.Key, offset int) (string, []any, error) {
	base := filter.BuildBaseConstraints(res.Tenant, tenant, "", false)
	where, args, err := keysWhere(d, res, base, owners, offset)
	return where, args, err
}

// renderOptions are the options an update of res's SQL is rendered with
// beyond its placeholders' offset: the table it writes, whose columns the
// dialect types the values it binds by, and the change predicate, for an
// update that skips the rows it leaves unchanged.
func renderOptions(res *backend.Resource, o backend.UpdateOptions) []patchsql.Option {
	opts := []patchsql.Option{patchsql.WithTable(res.Table)}
	if o.SkipUnchanged {
		opts = append(opts, patchsql.WithChangePredicate())
	}
	return opts
}
