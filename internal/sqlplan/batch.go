package sqlplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// Batch is a composed update batch compiled for a dialect: its rows in
// chunks, in key order, each chunk's statements bound by the parameters
// one statement binds.
type Batch struct {
	Chunks []Chunk
}

// Chunk is one bounded preimage read and its optional update. Owner
// returns the changed rows; a key Owner leaves keeps its Current image.
type Chunk struct {
	Keys    []core.Key
	Current Statement
	Owner   *Statement
	// Stale reads the keys of the chunk's rows that expect something
	// (backend.BatchRow.Expected), Expecting of them, whatever they hold: it
	// returns a row for each unless the scope reaches one of them no row. Nil
	// for a chunk of none.
	Stale     *Statement
	Expecting int
}

// CompileBatch compiles req's rows for d through the same typed
// expressions, floors and options as CompileUpdate, in chunks whose
// statements bind at most req.MaxParameters parameters (the dialect's
// conservative budget when zero). A row that changes relations, or whose
// JSON document the stored row must decide (backend.Resource.CheckBatchRow),
// is refused.
func CompileBatch(untyped filtersql.Dialect, req backend.UpdateBatchRequest) (*Batch, error) {
	d, err := Typed(untyped, req.Catalog, req.Resource)
	if err != nil {
		return nil, err
	}
	maxParameters := req.MaxParameters
	if maxParameters == 0 {
		maxParameters = d.MaxParams()
	}
	options := renderOptions(req.Resource, req.Options)
	batch := &Batch{Chunks: []Chunk{}}
	var compiled []compiledRow
	var offset int
	for _, row := range req.Rows {
		update, err := req.Options.Compose(row.Patch)
		if err != nil {
			return nil, err
		}
		err = req.Resource.CheckBatchRow(row.Key, update)
		if err != nil {
			return nil, err
		}
		item, err := compileRow(d, req, row, update, options, offset)
		if err != nil {
			return nil, err
		}
		if offset+len(item.args) > maxParameters {
			if len(compiled) == 0 {
				err = fmt.Errorf("quarry: %s: one update exceeds the parameter budget", req.Resource.Table)
				return nil, err
			}
			chunk, err := renderChunk(d, req, compiled)
			if err != nil {
				return nil, err
			}
			batch.Chunks = append(batch.Chunks, chunk)
			compiled, offset = nil, 0
			item, err = compileRow(d, req, row, update, options, 0)
			if err != nil {
				return nil, err
			}
			if len(item.args) > maxParameters {
				err = fmt.Errorf("quarry: %s: one update exceeds the parameter budget", req.Resource.Table)
				return nil, err
			}
		}
		compiled = append(compiled, item)
		offset += len(item.args)
	}
	if len(compiled) > 0 {
		chunk, err := renderChunk(d, req, compiled)
		if err != nil {
			return nil, err
		}
		batch.Chunks = append(batch.Chunks, chunk)
	}
	return batch, nil
}

type compiledRow struct {
	row         backend.BatchRow
	assignments []patchsql.ColumnAssignment
	where       string
	change      string
	args        []any
}

// compileRow renders row's update, which CheckBatchRow admitted, with its
// placeholders after offset ones.
func compileRow(d filtersql.Dialect, req backend.UpdateBatchRequest, row backend.BatchRow, update *patch.ComposedPatch, options []patchsql.Option, offset int) (compiledRow, error) {
	set, err := patchsql.Render(update, d, append(slices.Clone(options), patchsql.WithStartParam(offset))...)
	if err != nil {
		return compiledRow{}, err
	}
	where, args, err := compileWhere(d, req.Resource, row.Where, req.Relations, offset+set.ParamCount)
	if err != nil {
		return compiledRow{}, err
	}
	compiled := compiledRow{row: row, assignments: set.Assignments, where: where, change: set.ChangePredicate, args: append(set.Args, args...)}
	return compiled, nil
}

func renderChunk(d filtersql.Dialect, req backend.UpdateBatchRequest, rows []compiledRow) (Chunk, error) {
	res := req.Resource
	chunk := Chunk{Keys: make([]core.Key, len(rows))}
	var currentWhere, changedWhere []string
	var args []any
	assignments := map[string][]string{}
	expectations := make([]*backend.Expectation, len(rows))
	for i, row := range rows {
		chunk.Keys[i] = row.row.Key
		expectations[i] = row.row.Expected
		if row.row.Expected != nil {
			chunk.Expecting++
		}
		where, currentArgs, err := compileWhere(d, res, row.row.Where, req.Relations, len(chunk.Current.Args))
		if err != nil {
			return Chunk{}, err
		}
		currentWhere = append(currentWhere, "("+where+")")
		chunk.Current.Args = append(chunk.Current.Args, currentArgs...)
		args = append(args, row.args...)
		if len(row.assignments) == 0 {
			// Keep every bound predicate parameter typed even for a no-op item.
			changedWhere = append(changedWhere, "(("+row.where+") AND FALSE)")
			continue
		}
		guard := "(" + row.where + ")"
		if req.Options.SkipUnchanged {
			guard += " AND (" + row.change + ")"
		}
		changedWhere = append(changedWhere, "("+guard+")")
		for _, assignment := range row.assignments {
			assignments[assignment.Column] = append(assignments[assignment.Column], "WHEN ("+row.where+") THEN "+assignment.Expression)
		}
	}
	table := d.QuoteIdent(res.Table)
	chunk.Current.SQL = "SELECT " + res.SQL.Projection + " FROM " + table + " WHERE " + strings.Join(currentWhere, " OR ") + " ORDER BY " + keyOrder(d, res) + d.RowLock()
	if len(assignments) != 0 {
		clauses := make([]string, 0, len(assignments))
		for _, column := range corebase.SortedKeys(assignments) {
			quoted := d.QuoteIdent(column)
			clauses = append(clauses, quoted+" = CASE "+strings.Join(assignments[column], " ")+" ELSE "+quoted+" END")
		}
		chunk.Owner = &Statement{SQL: "UPDATE " + table + " SET " + strings.Join(clauses, ", ") + " WHERE " + strings.Join(changedWhere, " OR ") + " RETURNING " + res.SQL.Projection, Args: args}
	}
	var err error
	chunk.Stale, err = staleStatement(d, res, req.Relations, expectations...)
	if err != nil {
		return Chunk{}, err
	}
	return chunk, nil
}
