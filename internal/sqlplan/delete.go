package sqlplan

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
)

// Delete is a composed delete compiled for a dialect: Lock, when the plan
// has it, takes the target's rows first and returns their keys, Pairs
// remove their pairs, and Owner deletes them, RETURNING the resource's
// Columns. With Lock, the statements after it are Keyed to the rows it
// locked (Bound), which decides the delete's rows: none tests the delete's
// WHERE again.
type Delete struct {
	Lock *Statement
	// Reread reads the locked rows, of the resource's Columns, before Pairs
	// run, for a delete with Pairs of a resource with computed columns: one
	// that reads the pairs no longer reads them in Owner's RETURNING. Nil for
	// any other, whose Owner returns the rows as they stood.
	Reread *Bound
	// Pairs remove the pairs of the rows Owner deletes, a statement per
	// relation of backend.DeleteRequest.Pairs, in their order. A plan with
	// Pairs has Lock.
	Pairs []Bound
	Owner Bound
	// Left returns the keys of the rows of Lock's that are still there, for
	// a delete with Pairs whose Owner deleted fewer than Lock locked.
	Left Bound
	// MaxRows is the most rows a filter target may hold
	// (backend.DeleteRequest.MaxRows), zero for a key target: Lock reads at
	// most one more, so an executor that reads more refuses the delete
	// (TooManyRows) before Pairs and Owner run.
	MaxRows int
	// Stale is Update.Stale of a delete: an executor runs it when Lock, or
	// Owner without it, returned no row.
	Stale *Statement

	table    string
	expected *backend.Expectation
}

// StaleError is Update.StaleError of a delete.
func (d *Delete) StaleError() error {
	if d.expected == nil {
		return nil
	}
	err := d.expected.Stale(d.table)
	return err
}

// TooManyRows is the refusal of a filter target that holds more rows than
// MaxRows.
func (d *Delete) TooManyRows() error {
	err := backend.TooManyRows(d.table, d.MaxRows)
	return err
}

// Kept is the refusal of a delete that removed pairs and whose DELETE, run
// over rows rows that hold none, left them: a trigger on the table or a row
// security policy kept them.
func (d *Delete) Kept(rows int) error {
	err := fmt.Errorf("quarry: %s: delete: the database kept %d of the rows whose pairs the delete removes, as a trigger or a row security policy does: nothing is deleted", d.table, rows)
	return err
}

// CompileDelete compiles req for d: DELETE FROM the table WHERE
// req.Where, RETURNING the resource's Columns. A target of several rows
// is locked first in key order, as an update's is, so two deletes over
// overlapping rows lock them in one order; a filter target is locked and
// counted to one row past its bound, on a dialect without row locks too.
//
// A delete that removes pairs (req.Pairs) reads its rows first on every
// dialect whatever its target, and locks them where the dialect has row
// locks, since an owner's row is the lock unit of its memberships. req.Where
// may read those very pairs, a filter over the relation or a policy that
// admits rows by a membership, and holds of no row once they are gone; so
// that first statement alone reads it. The delete then removes the pairs of
// the rows it found, then those of the rows that hold no pair: a write that
// does not lock the row, from the relation's other side without a foreign
// key, may have paired it in between, and the executor removes that pair
// too (Left).
func CompileDelete(untyped filtersql.Dialect, req backend.DeleteRequest) (*Delete, error) {
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	where, args, err := compileWhere(d, res, req.Where, req.Relations, 0)
	if err != nil {
		return nil, err
	}
	table := d.QuoteIdent(res.Table)
	deleting := "DELETE FROM " + table + " WHERE "
	returning := " RETURNING " + res.SQL.Projection
	stale, err := staleStatement(d, res, req.Relations, req.Expected)
	if err != nil {
		return nil, err
	}
	plan := &Delete{MaxRows: req.MaxRows, Stale: stale, table: res.Table, expected: req.Expected}
	lock := d.RowLock()
	several := len(req.Keys) != 1
	ordersLocks := lock != "" && (several || len(req.Pairs) > 0)
	if !ordersLocks && req.MaxRows == 0 && len(req.Pairs) == 0 {
		plan.Owner = unbound(res.Table, deleting+where, returning, args)
		return plan, nil
	}
	var order, bound string
	if ordersLocks {
		order = " ORDER BY " + keyOrder(d, res)
	}
	if req.MaxRows > 0 {
		bound = " LIMIT " + strconv.Itoa(req.MaxRows+1)
	}
	keys, err := keyProjection(res)
	if err != nil {
		return nil, err
	}
	reading := "SELECT " + keys + " FROM " + table + " WHERE "
	plan.Lock = &Statement{SQL: reading + where + order + bound + lock, Args: args}
	tenant := req.Relations.Tenant
	var unpaired strings.Builder
	var unpairedArgs []any
	for _, rel := range req.Pairs {
		var removal Bound
		removal, err = pairRemoval(d, res, rel, tenant)
		if err != nil {
			err = fmt.Errorf("quarry: %s: pairs of %s: %w", res.Table, rel.JoinTable, err)
			return nil, err
		}
		plan.Pairs = append(plan.Pairs, removal)
		var held string
		var heldArgs []any
		held, heldArgs, err = pairsHeld(d, res, rel, tenant, len(unpairedArgs))
		if err != nil {
			err = fmt.Errorf("quarry: %s: pairs of %s: %w", res.Table, rel.JoinTable, err)
			return nil, err
		}
		unpaired.WriteString(" AND NOT " + held)
		unpairedArgs = append(unpairedArgs, heldArgs...)
	}
	if res.Computed && len(req.Pairs) > 0 {
		plan.Reread = new(lockedRows(d, res, tenant, "SELECT "+res.SQL.Projection+" FROM "+table+" WHERE ", "", nil))
	}
	plan.Owner = lockedRows(d, res, tenant, deleting, unpaired.String()+returning, unpairedArgs)
	plan.Left = lockedRows(d, res, tenant, reading, "", nil)
	return plan, nil
}

// pairRemoval is the statement that removes rel's pairs of the rows of
// res's the delete's Lock locked: every pair whose source columns hold such
// a row's key, a soft-deleted pair's too, of the pair table's tenant tenant
// when it has a tenant column. Where the planner takes hints
// (filtersql.PlanHints) the rows are read first and find their pairs, since
// it would otherwise look up the owner of each of the tenant's pairs.
func pairRemoval(d filtersql.Dialect, res *backend.Resource, rel *core.RelationSchema, tenant any) (Bound, error) {
	pairs := d.QuoteIdent(rel.JoinTable)
	owner := d.QuoteIdent(res.Table)
	matches, err := pairMatches(d, res, rel)
	if err != nil {
		return Bound{}, err
	}
	hints := filtersql.PairHints(d, rel)
	head := "DELETE FROM " + pairs + " WHERE "
	tail := ")"
	if hints.Needed() {
		sources, owners := findingColumns(res, rel, matches)
		before, after := hints.AroundFinding()
		head += before + sources + " IN (SELECT " + owners + " FROM " + owner + " WHERE "
		tail += after
	} else {
		head += "EXISTS (SELECT 1 FROM " + owner + " WHERE " + correlated(hints, rel, matches) + " AND "
	}
	var args []any
	if rel.TenantColumn != "" {
		if tenant == nil {
			err = fmt.Errorf("the pair table's tenant column %s holds the scope's tenant, and the delete binds none", rel.TenantColumn)
			return Bound{}, err
		}
		args = append(args, tenant)
		tail += " AND " + pairTenant(d, rel, len(args))
	}
	removal := lockedRows(d, res, tenant, head, tail, args)
	return removal, nil
}

// pairsHeld is the condition that the owner row a DELETE of res's table
// reads holds a pair of rel, of the pair table's tenant tenant when it has
// a tenant column: an EXISTS whose placeholders follow offset ones.
func pairsHeld(d filtersql.Dialect, res *backend.Resource, rel *core.RelationSchema, tenant any, offset int) (string, []any, error) {
	matches, err := pairMatches(d, res, rel)
	if err != nil {
		return "", nil, err
	}
	held := "EXISTS (SELECT 1 FROM " + d.QuoteIdent(rel.JoinTable) + " WHERE " + correlated(filtersql.PairHints(d, rel), rel, matches)
	var args []any
	if rel.TenantColumn != "" {
		args = append(args, tenant)
		held += " AND " + pairTenant(d, rel, offset+1)
	}
	held += ")"
	return held, args, nil
}

// pairTenant is the condition that a pair of rel holds the tenant bound as
// placeholder n.
func pairTenant(d filtersql.Dialect, rel *core.RelationSchema, n int) string {
	param := d.ComparedParam(rel.JoinTable, rel.TenantColumn, d.Placeholder(n))
	tenant := filtersql.PairHints(d, rel).Scoping(d.QuoteIdent(rel.JoinTable) + "." + d.QuoteIdent(rel.TenantColumn) + " = " + param)
	return tenant
}

// pairMatch is a source column of a pair table and the owner column it
// holds, each as a comparison of the two reads it.
type pairMatch struct{ source, owner string }

// pairMatches are rel's source columns with the columns of a row of res's
// table they hold, compared as their key types compare
// (filtersql.Dialect.KeyOperand).
func pairMatches(d filtersql.Dialect, res *backend.Resource, rel *core.RelationSchema) ([]pairMatch, error) {
	pairs := d.QuoteIdent(rel.JoinTable)
	owner := d.QuoteIdent(res.Table)
	ownerColumns := rel.OwnerColumns()
	matches := make([]pairMatch, len(rel.SourceColumns))
	for i, source := range rel.SourceColumns {
		t := rel.SourceTypes[i]
		left := core.KeyColumn{Table: rel.JoinTable, Column: source, Expr: pairs + "." + d.QuoteIdent(source)}
		right := core.KeyColumn{Table: res.Table, Column: ownerColumns[i], Expr: owner + "." + d.QuoteIdent(ownerColumns[i])}
		l, err := d.EquatedKey(left, right, t)
		if err != nil {
			return nil, err
		}
		r, err := d.EquatedKey(right, left, t)
		if err != nil {
			return nil, err
		}
		matches[i] = pairMatch{source: d.KeyOperand(l, t), owner: d.KeyOperand(r, t)}
	}
	return matches, nil
}

// correlated is the condition that a pair of rel is an owner row's.
func correlated(hints filtersql.PlanHints, rel *core.RelationSchema, matches []pairMatch) string {
	terms := make([]string, len(matches))
	for i, m := range matches {
		terms[i] = hints.PairTerm(rel, i, m.source+" = "+m.owner)
	}
	condition := strings.Join(terms, " AND ")
	return condition
}

// findingColumns are the two sides of the comparison that finds the pairs of
// rows a statement has read: the source columns and the owner columns, each
// one operand. The tenant's are left out beside others when the statement
// holds both tables to the scope's tenant, since an index that leads with it
// would serve the comparison as well as the owner's.
func findingColumns(res *backend.Resource, rel *core.RelationSchema, matches []pairMatch) (sources, owners string) {
	ownerColumns := rel.OwnerColumns()
	var left, right []string
	for i, m := range matches {
		scoped := rel.TenantColumn != "" && rel.SourceColumns[i] == rel.TenantColumn && ownerColumns[i] == res.Tenant
		if scoped && len(matches) > 1 {
			continue
		}
		left, right = append(left, m.source), append(right, m.owner)
	}
	sources, owners = strings.Join(left, ", "), strings.Join(right, ", ")
	if len(left) > 1 {
		sources = "(" + sources + ")"
	}
	return sources, owners
}
