package sqlplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// Insert is a composed insert compiled for a dialect: its rows in chunks,
// in the create's order, each one INSERT … RETURNING the resource's
// Columns.
type Insert struct {
	Chunks []InsertChunk
}

// InsertChunk is one statement of an insert: the rows from First, Rows of
// them.
type InsertChunk struct {
	First, Rows int
	Statement
}

// InsertForm is an insert compiled for its resource, its columns, its stamps
// and its conflict columns, before any of its rows is known: INSERT INTO the
// table (req.Columns, then the req.Stamps columns), the rows as the dialect
// reads them back (sqlwrite.Dialect.InsertRows), each stamped by the stamps'
// expressions, then, for an insert that skips conflicts (req.SkipConflicts),
// ON CONFLICT (its columns) DO NOTHING, RETURNING the resource's Columns. It
// is immutable and safe for concurrent use.
type InsertForm struct {
	dialect sqlwrite.Dialect
	table   string
	columns int
	rows    dialect.InsertRows
	// head and tail are the statement around the rows, and one the whole
	// statement of one row, which most inserts are.
	head, tail, one string
}

// CompileInsertForm compiles req for d but for its rows, which it does not
// read.
func CompileInsertForm(untyped filtersql.Dialect, req backend.InsertRequest) (*InsertForm, error) {
	res := req.Resource
	typed, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	d, err := sqlwrite.Of(typed)
	if err != nil {
		return nil, err
	}
	stamped := make([]string, len(req.Stamps))
	exprs := make([]string, len(req.Stamps))
	for i, stamp := range req.Stamps {
		if stamp.SQL == "" {
			err = fmt.Errorf("quarry: %s: an insert stamps %s with no expression; a stamp at a time is a value of its rows", res.Table, stamp.Column)
			return nil, err
		}
		stamped[i], exprs[i] = stamp.Column, stamp.SQL
	}
	_, err = insertTypes(res, slices.Concat(req.Columns, stamped))
	if err != nil {
		return nil, err
	}
	types, err := insertTypes(res, req.Columns)
	if err != nil {
		return nil, err
	}
	quoted := make([]string, 0, len(req.Columns)+len(stamped))
	for _, column := range slices.Concat(req.Columns, stamped) {
		quoted = append(quoted, d.QuoteIdent(column))
	}
	tail, err := onConflict(d, res, req.SkipConflicts)
	if err != nil {
		return nil, err
	}
	rows, err := d.InsertRows(res.Table, req.Columns, types, exprs)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", res.Table, err)
		return nil, err
	}
	form := &InsertForm{
		dialect: d, table: res.Table, columns: len(req.Columns), rows: rows,
		head: "INSERT INTO " + d.QuoteIdent(res.Table) + " (" + strings.Join(quoted, ", ") + ") ",
		tail: tail + " RETURNING " + res.SQL.Projection,
	}
	form.one = form.sql(1)
	return form, nil
}

func (f *InsertForm) sql(rows int) string {
	sql := f.head + f.rows.SQL(rows) + f.tail
	return sql
}

// Insert is req, whose form f is, compiled for its rows. They are chunked so
// that no statement binds more than req.MaxParameters parameters (the
// dialect's budget when zero): on PostgreSQL and CockroachDB a chunk binds an
// array per column where the catalog declares them, so every row is one
// statement. Where the database fills the
// keys (backend.InsertRequest.DatabaseKeys) on a database whose RETURNING
// keeps no order (sqlwrite.Dialect.ReturnsInsertOrder), each row is a
// statement of its own, so its returned row is told apart by the statement it
// is.
func (f *InsertForm) Insert(req backend.InsertRequest) (*Insert, error) {
	budget := req.MaxParameters
	if budget == 0 {
		budget = f.dialect.MaxParams()
	}
	perRow := req.DatabaseKeys() && !f.dialect.ReturnsInsertOrder()
	plan := &Insert{}
	for first := 0; first < len(req.Rows); {
		n := chunkRows(f.rows, f.columns, len(req.Rows)-first, budget, perRow)
		if n == 0 {
			err := fmt.Errorf("quarry: %s: one row of %d columns exceeds the parameter budget of %d", f.table, f.columns, budget)
			return nil, err
		}
		args, err := f.rows.Args(req.Rows[first : first+n])
		if err != nil {
			err = fmt.Errorf("quarry: %s: %w", f.table, err)
			return nil, err
		}
		sql := f.one
		if n > 1 {
			sql = f.sql(n)
		}
		chunk := InsertChunk{First: first, Rows: n, Statement: Statement{SQL: sql, Args: args}}
		plan.Chunks = append(plan.Chunks, chunk)
		first += n
	}
	return plan, nil
}

// CompileInsert compiles req for d in form, its form where the caller holds it
// (CompileInsertForm) and nil to compile it.
func CompileInsert(untyped filtersql.Dialect, req backend.InsertRequest, form *InsertForm) (*Insert, error) {
	if form == nil {
		compiled, err := CompileInsertForm(untyped, req)
		if err != nil {
			return nil, err
		}
		form = compiled
	}
	plan, err := form.Insert(req)
	return plan, err
}

// onConflict is the clause of an insert that skips the rows conflicting on
// columns, " ON CONFLICT (columns) DO NOTHING", which names the columns
// rather than the constraint, since PostgreSQL's ON CONSTRAINT names a
// constraint and not a unique index, which the catalog check accepts
// alike; "" for none. A constraint among the live rows alone
// (backend.Unique.LiveOn) is a partial index, which the database infers
// from the columns only with its predicate, so the clause carries it:
// " ON CONFLICT (columns) WHERE deleted_at IS NULL DO NOTHING". Columns no
// unique constraint of res, nor its key, holds are an error: the database
// would have no constraint to infer.
func onConflict(d filtersql.Dialect, res *backend.Resource, columns []string) (string, error) {
	if columns == nil {
		return "", nil
	}
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = d.QuoteIdent(column)
	}
	target := "(" + strings.Join(quoted, ", ") + ")"
	if backend.SameColumns(columns, res.Key) {
		clause := " ON CONFLICT " + target + " DO NOTHING"
		return clause, nil
	}
	at := slices.IndexFunc(res.Unique, func(u backend.Unique) bool {
		same := backend.SameColumns(columns, u.Columns)
		return same
	})
	if at < 0 {
		err := fmt.Errorf("quarry: %s: an insert skips conflicts on %s, which neither the key nor a unique constraint holds", res.Table, strings.Join(columns, ", "))
		return "", err
	}
	liveOn := res.Unique[at].LiveOn
	if liveOn != "" {
		target += " WHERE " + d.QuoteIdent(liveOn) + " IS NULL"
	}
	clause := " ON CONFLICT " + target + " DO NOTHING"
	return clause, nil
}

// InsertRelations are the statements that write req's pairs for owners,
// the inserted rows' keys in the request's order (backend.InsertSink.Keys):
// one per relation whose rows name a target, every row's pairs bound as
// one set (patchsql.RenderRelationPairs), so a create's statements for its
// pairs do not grow with its rows. An insert runs them after its rows, in
// their transaction.
func InsertRelations(untyped filtersql.Dialect, req backend.InsertRequest, owners []core.Key) ([]patchsql.RelationStatement, error) {
	if len(req.Relations) == 0 {
		return nil, nil
	}
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	var out []patchsql.RelationStatement
	for _, rel := range req.Relations {
		var pairs patch.RelationPairs
		pairs, err = rel.Pairs(owners)
		if err != nil {
			err = fmt.Errorf("quarry: %s: %w", res.Table, err)
			return nil, err
		}
		opts := relationOptions(d, res, req.RelationScope, rel.Field, rel.Schema)
		var st patchsql.RelationStatement
		st, err = patchsql.RenderRelationPairs(pairs, d, opts)
		if err != nil {
			err = fmt.Errorf("quarry: %s: %w", res.Table, err)
			return nil, err
		}
		if st.SQL != "" {
			out = append(out, st)
		}
	}
	return out, nil
}

// RereadInserted is the statement that reads the inserted rows with keys
// owners again (backend.InsertSink.Keys, of which a row the insert skipped
// holds none), in the insert's transaction once their pairs are written.
// Under the insert's Admit it selects the rows Admit passes, so a row it
// does not return is one the scope's policy refuses
// (backend.InsertSink.Admitted). Without Admit it reads them for a
// resource whose computed columns (quarry.ReadExpr) may read the pairs the
// insert wrote, held to the insert's tenant alone, and is nil when the
// insert writes no pairs or the resource computes no column. No keys read
// nothing.
func RereadInserted(untyped filtersql.Dialect, req backend.InsertRequest, owners []core.Key) (*Statement, error) {
	owners = backend.Written(owners)
	if req.Admit == nil {
		if !req.HasPairs() {
			return nil, nil
		}
		stmt, err := reread(untyped, req.Resource, req.Catalog, req.RelationScope.Tenant, owners)
		return stmt, err
	}
	if len(owners) == 0 {
		return nil, nil
	}
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	keys := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Fields: res.Key, Operator: filter.OpIn, Value: owners}}}
	admitted, err := filter.ApplyPolicyConstraints(res.Schema, req.Admit, keys)
	if err != nil {
		err = fmt.Errorf("quarry: %s: reread: %w", res.Table, err)
		return nil, err
	}
	where, args, err := compileWhere(d, res, admitted, req.RelationScope, 0)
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

// chunkRows is how many of the next left rows one statement inserts: one
// when each row is a statement of its own, otherwise as many as bind no
// more than budget parameters (dialect.InsertRows.Params) of columns columns
// each, none when not even one fits.
func chunkRows(rows dialect.InsertRows, columns, left, budget int, perRow bool) int {
	if perRow {
		left = 1
	}
	params := rows.Params(left)
	if params <= budget {
		return left
	}
	perStatement := budget / max(columns, 1)
	fitting := min(perStatement, left)
	return fitting
}

// insertTypes are the types of columns, the columns an insert of res
// writes, each a column of res's table named once; an insert writing no
// column is refused, as is one naming a computed column.
func insertTypes(res *backend.Resource, columns []string) ([]core.TypeInfo, error) {
	if len(columns) == 0 {
		err := fmt.Errorf("quarry: %s: an insert writes no column", res.Table)
		return nil, err
	}
	types := make([]core.TypeInfo, len(columns))
	for i, column := range columns {
		if slices.Contains(columns[:i], column) {
			err := fmt.Errorf("quarry: %s: an insert names column %s twice", res.Table, column)
			return nil, err
		}
		at := slices.IndexFunc(res.TableColumns, func(c backend.Column) bool {
			same := c.Name == column
			return same
		})
		if at < 0 {
			err := fmt.Errorf("quarry: %s: an insert names %s, which is not a column of the resource", res.Table, column)
			return nil, err
		}
		if computedColumn(res, column) {
			err := fmt.Errorf("quarry: %s: an insert names %s, which the resource computes", res.Table, column)
			return nil, err
		}
		types[i] = res.TableColumns[at].Type
	}
	return types, nil
}

// computedColumn reports whether res reads column through an expression
// (quarry.ReadExpr).
func computedColumn(res *backend.Resource, column string) bool {
	if res.Schema == nil {
		return false
	}
	for _, c := range res.Schema.Computed {
		if c.Column == column {
			return true
		}
	}
	return false
}
