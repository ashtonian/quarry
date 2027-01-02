package sqlplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// Batch is a composed update batch compiled for a dialect: the statements that
// read its rows, in key order, then those that write them.
type Batch struct {
	Chunks []Chunk
	Owners []Owner

	// pairs are the pairs its rows replace, by relation, and related the keys of
	// the rows that replace any.
	pairs   []patch.RelationPairs
	related []core.Key
	// touch writes a row whose pairs the batch moves and whose columns it did not
	// write; nil where it stamps and counts nothing.
	touch *patch.ComposedPatch
}

// Chunk is one read of a batch's rows as they stand, which locks them in key
// order.
type Chunk struct {
	Keys    []core.Key
	Current Statement
	// Stale reads the keys of the chunk's rows that expect something
	// (backend.BatchRow.Expected), Expecting of them, whatever they hold: it
	// returns a row for each unless the scope reaches one of them no row. Nil
	// for a chunk of none.
	Stale     *Statement
	Expecting int
}

// Owner is one write of a batch's rows with keys Keys, which returns those it
// changed.
type Owner struct {
	Keys []core.Key
	Statement
}

// CompileBatch compiles req's rows for d through the same typed expressions,
// floors and options as CompileUpdate, each statement binding at most
// req.MaxParameters parameters (the dialect's budget when zero). A row that
// changes relations, or whose JSON document the stored row must decide
// (backend.Resource.CheckBatchRow), is refused.
func CompileBatch(untyped filtersql.Dialect, req backend.UpdateBatchRequest) (*Batch, error) {
	d, err := Typed(untyped, req.Catalog, req.Resource)
	if err != nil {
		return nil, err
	}
	c := &batchCompiler{d: d, req: req, budget: req.MaxParameters, updates: make([]*patch.ComposedPatch, len(req.Rows))}
	if c.budget == 0 {
		c.budget = d.MaxParams()
	}
	for i, row := range req.Rows {
		update, err := req.Options.Compose(row.Patch)
		if err != nil {
			return nil, err
		}
		err = req.Resource.CheckBatchRow(row.Key, update, req.ReplacesPairs)
		if err != nil {
			return nil, err
		}
		c.updates[i] = update
	}
	batch := &Batch{Chunks: []Chunk{}}
	if len(req.Rows) == 0 {
		return batch, nil
	}
	batch.Chunks, err = c.reads()
	if err != nil {
		return nil, err
	}
	batch.Owners, err = c.writes()
	if err != nil {
		return nil, err
	}
	for i, update := range c.updates {
		batch.replace(req.Rows[i].Key, update)
	}
	return batch, nil
}

// batchCompiler compiles the batch req for d, its rows' composed patches
// updates, into statements of at most budget parameters.
type batchCompiler struct {
	d       filtersql.Dialect
	req     backend.UpdateBatchRequest
	budget  int
	updates []*patch.ComposedPatch
}

// reads are the chunks that read the rows: one that selects them all by their
// keys where the batch holds every row to the same conditions, as few as bind
// what the rows expect where some expect something, and otherwise as few as
// bind each row's own conditions.
func (c *batchCompiler) reads() ([]Chunk, error) {
	policed, expecting := false, false
	for _, row := range c.req.Rows {
		policed = policed || row.Where != nil
		expecting = expecting || row.Expected != nil
	}
	if !policed && !expecting {
		keys := rowKeys(c.req.Rows)
		where, args, err := c.scoped(keys, 0)
		if err != nil {
			return nil, err
		}
		err = c.fits(args)
		if err != nil {
			return nil, err
		}
		chunks := []Chunk{{Keys: keys, Current: c.current("", "", where, args)}}
		return chunks, nil
	}
	if !policed {
		chunks, ok, err := c.expecting()
		if err != nil || ok {
			return chunks, err
		}
	}
	var chunks []Chunk
	for first := 0; first < len(c.req.Rows); {
		chunk, err := c.chunk(c.req.Rows[first:])
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk)
		first += len(chunk.Keys)
	}
	return chunks, nil
}

func rowKeys(rows []backend.BatchRow) []core.Key {
	keys := make([]core.Key, len(rows))
	for i, row := range rows {
		keys[i] = row.Key
	}
	return keys
}

// chunk reads the first of rows, as many as the budget holds, each selected by
// a condition of its own.
func (c *batchCompiler) chunk(rows []backend.BatchRow) (Chunk, error) {
	var selected []string
	var args []any
	for _, row := range rows {
		where, bound, err := c.selects(row, row.Expected, len(args))
		if err != nil {
			return Chunk{}, err
		}
		if len(args)+len(bound) > c.budget && len(selected) > 0 {
			break
		}
		err = c.fits(bound)
		if err != nil {
			return Chunk{}, err
		}
		selected = append(selected, "("+where+")")
		args = append(args, bound...)
	}
	current := c.current("", "", strings.Join(selected, " OR "), args)
	chunk, err := c.chunkOf(rows[:len(selected)], current)
	return chunk, err
}

// chunkOf is the chunk that reads rows by current.
func (c *batchCompiler) chunkOf(rows []backend.BatchRow, current Statement) (Chunk, error) {
	chunk := Chunk{Keys: rowKeys(rows), Current: current}
	var reached []string
	var args []any
	var keys []core.Key
	for _, row := range rows {
		if row.Expected == nil {
			continue
		}
		chunk.Expecting++
		if row.Where == nil {
			keys = append(keys, row.Key)
			continue
		}
		where, bound, err := c.selects(row, nil, len(args))
		if err != nil {
			return Chunk{}, err
		}
		reached = append(reached, "("+where+")")
		args = append(args, bound...)
	}
	if len(keys) > 0 {
		where, bound, err := c.scoped(keys, len(args))
		if err != nil {
			return Chunk{}, err
		}
		reached = append(reached, "("+where+")")
		args = append(args, bound...)
	}
	if len(reached) == 0 {
		return chunk, nil
	}
	stale, err := reachedKeys(c.d, c.req.Resource, strings.Join(reached, " OR "), args)
	if err != nil {
		return Chunk{}, err
	}
	chunk.Stale = stale
	return chunk, nil
}

// current reads and locks the rows where selects, in key order, each beside the
// row of from it matches unless from is "". It starts with the clause with.
func (c *batchCompiler) current(with, from, where string, args []any) Statement {
	res := c.req.Resource
	if from != "" {
		from = ", " + from
	}
	stmt := Statement{
		SQL:  leading(with) + "SELECT " + res.SQL.Projection + " FROM " + c.d.QuoteIdent(res.Table) + from + " WHERE " + where + " ORDER BY " + keyOrder(c.d, res) + c.d.RowLock(),
		Args: args,
	}
	return stmt
}

// selects is the condition that selects row, held to expected unless it is
// nil, its placeholders after offset ones: its own, or its key under the
// batch's.
func (c *batchCompiler) selects(row backend.BatchRow, expected *backend.Expectation, offset int) (string, []any, error) {
	target := row.Where
	if target == nil {
		keyed, err := c.keyed([]core.Key{row.Key})
		if err != nil {
			return "", nil, err
		}
		target = keyed
	}
	if expected != nil {
		target = expected.Within(target)
	}
	where, args, err := compileWhere(c.d, c.req.Resource, target, c.req.Relations, offset)
	return where, args, err
}

// scoped is the condition that selects the rows with keys under the batch's
// own, its placeholders after offset ones.
func (c *batchCompiler) scoped(keys []core.Key, offset int) (string, []any, error) {
	target, err := c.keyed(keys)
	if err != nil {
		return "", nil, err
	}
	where, args, err := compileWhere(c.d, c.req.Resource, target, c.req.Relations, offset)
	return where, args, err
}

// keyed is the batch's Where narrowed to the rows with keys.
func (c *batchCompiler) keyed(keys []core.Key) (*filter.FilterAST, error) {
	key := &filter.PolicyConstraint{Fields: c.req.Resource.Key, Operator: filter.OpIn, Value: keys}
	if len(keys) == 1 {
		key = &filter.PolicyConstraint{Fields: c.req.Resource.Key, Operator: filter.OpEq, Value: keys[0]}
	}
	named := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{key}}
	target, err := filter.ApplyPolicyConstraints(c.req.Resource.Schema, c.req.Where, named)
	return target, err
}

// fits refuses a statement whose one row binds more than the budget.
func (c *batchCompiler) fits(args []any) error {
	if len(args) > c.budget {
		err := c.exceeds()
		return err
	}
	return nil
}

func (c *batchCompiler) exceeds() error {
	err := fmt.Errorf("quarry: %s: one update exceeds the parameter budget", c.req.Resource.Table)
	return err
}

// writes are the statements that write the rows, which the reads have locked:
// one for the rows that assign the same columns (patchsql.RenderRows), and one
// for each row that shares its form with none, that the database cannot write
// so, or that a policy of its own holds.
func (c *batchCompiler) writes() ([]Owner, error) {
	owners, together, err := c.sets()
	if err != nil {
		return nil, err
	}
	options := renderOptions(c.req.Resource, c.req.Options)
	for i, row := range c.req.Rows {
		if together[i] || !c.updates[i].Assigns() {
			continue
		}
		set, err := patchsql.Render(c.updates[i], c.d, options...)
		if err != nil {
			return nil, err
		}
		// Not what the row expects, which the read held it to and its lock
		// keeps.
		where, args, err := c.selects(row, nil, set.ParamCount)
		if err != nil {
			return nil, err
		}
		if set.ChangePredicate != "" {
			where += " AND " + set.ChangePredicate
		}
		args = append(set.Args, args...)
		err = c.fits(args)
		if err != nil {
			return nil, err
		}
		owner := Owner{Keys: []core.Key{row.Key}, Statement: c.update("", set.SetClause, "", where, args)}
		owners = append(owners, owner)
	}
	return owners, nil
}

// leading is with, the WITH clause a statement starts with, "" for none, before
// the rest of it.
func leading(with string) string {
	if with == "" {
		return ""
	}
	clause := with + " "
	return clause
}

// update is the UPDATE that assigns set of the rows where selects, FROM from
// unless it is "", and returns them. It starts with the clause with.
func (c *batchCompiler) update(with, set, from, where string, args []any) Statement {
	res := c.req.Resource
	if from != "" {
		from = " FROM " + from
	}
	stmt := Statement{
		SQL:  leading(with) + "UPDATE " + c.d.QuoteIdent(res.Table) + " SET " + set + from + " WHERE " + where + " RETURNING " + res.SQL.Projection,
		Args: args,
	}
	return stmt
}

// sets are the statements that write several rows each, and which of the rows
// they write.
func (c *batchCompiler) sets() (owners []Owner, together []bool, err error) {
	res := c.req.Resource
	together = make([]bool, len(c.req.Rows))
	scope, scopeArgs, err := c.scope(0)
	if err != nil {
		return nil, nil, err
	}
	var rows []patchsql.KeyedPatch
	var at []int
	for i, row := range c.req.Rows {
		if row.Where != nil {
			continue
		}
		key, err := c.storedKey(row.Key)
		if err != nil {
			return nil, nil, err
		}
		rows, at = append(rows, patchsql.KeyedPatch{Key: key, Patch: c.updates[i]}), append(at, i)
	}
	table := patchsql.RowsTable{Name: res.Table, Key: res.Key, KeyTypes: res.KeyTypes, Alias: c.alias(), MaxParameters: c.budget - len(scopeArgs)}
	statements, err := patchsql.RenderRows(rows, table, c.d, renderOptions(res, c.req.Options)...)
	if err != nil {
		return nil, nil, err
	}
	for _, st := range statements {
		conditions := c.matches(st.Key)
		if scope != "" {
			scope, scopeArgs, err = c.scope(len(st.Args))
			if err != nil {
				return nil, nil, err
			}
			held := c.d.PlanHints().Over(res.KeyTypes).Residual(scope)
			conditions = append(conditions, held)
		}
		if st.ChangePredicate != "" {
			conditions = append(conditions, st.ChangePredicate)
		}
		assigned := make([]string, len(st.Assignments))
		for j, assignment := range st.Assignments {
			assigned[j] = c.d.QuoteIdent(assignment.Column) + " = " + assignment.Expression
		}
		owner := Owner{
			Keys:      make([]core.Key, len(st.Rows)),
			Statement: c.update(st.With, strings.Join(assigned, ", "), st.From, strings.Join(conditions, " AND "), slices.Concat(st.Args, scopeArgs)),
		}
		for j, row := range st.Rows {
			owner.Keys[j] = c.req.Rows[at[row]].Key
			together[at[row]] = true
		}
		owners = append(owners, owner)
	}
	return owners, together, nil
}

// storedKey is key as its columns hold it (corevalue.StorageValue).
func (c *batchCompiler) storedKey(key core.Key) ([]any, error) {
	stored := make([]any, len(key))
	for i, value := range key {
		held, err := corevalue.StorageValue(c.req.Resource.KeyTypes[i], value)
		if err != nil {
			err = fmt.Errorf("quarry: %s: update batch key: %w", c.req.Resource.Table, err)
			return nil, err
		}
		stored[i] = held
	}
	return stored, nil
}

// matches equate the table's key with key, an expression per column of it.
func (c *batchCompiler) matches(key []string) []string {
	res := c.req.Resource
	conditions := make([]string, 0, len(res.Key)+2)
	for i, column := range res.Key {
		stored, given := c.compared(column, key[i], res.KeyTypes[i])
		conditions = append(conditions, stored+" = "+given)
	}
	return conditions
}

// compared are the table's column of type t and value, an expression of a
// value of it, as a filter's equality compares them.
func (c *batchCompiler) compared(column, value string, t core.TypeInfo) (stored, given string) {
	stored = c.d.KeyOperand(c.d.QuoteIdent(c.req.Resource.Table)+"."+c.d.QuoteIdent(column), t)
	given = c.d.KeyOperand(value, t)
	return stored, given
}

// scope is the condition every row of the batch is held to beside its key, its
// placeholders after offset ones; "" for none.
func (c *batchCompiler) scope(offset int) (string, []any, error) {
	if c.req.Where == nil {
		return "", nil, nil
	}
	where, args, err := compileWhere(c.d, c.req.Resource, c.req.Where, c.req.Relations, offset)
	return where, args, err
}

// alias names the rows a statement writes from: a name neither the table nor a
// column of it starts with, in any case, so no name in the statement reads two
// ways.
func (c *batchCompiler) alias() string {
	res := c.req.Resource
	names := []string{res.Table}
	for column := range c.req.Catalog[res.Table] {
		names = append(names, column)
	}
	for _, column := range res.TableColumns {
		names = append(names, column.Name)
	}
	alias := "quarry_row"
	for {
		taken := slices.ContainsFunc(names, func(name string) bool {
			starts := strings.HasPrefix(strings.ToLower(name), alias)
			return starts
		})
		if !taken {
			return alias
		}
		alias += "_"
	}
}
