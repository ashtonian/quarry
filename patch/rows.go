package patch

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// KeyedPatch is the update of one row of a table: its composed patch, and its
// key, a value per key column in its storage form (corevalue.StorageValue).
type KeyedPatch struct {
	Key   []any
	Patch *ComposedPatch
}

// RowsTable is the table whose rows a RowsSQL writes.
type RowsTable struct {
	Name string
	// Key are its key columns, and KeyTypes their types.
	Key      []string
	KeyTypes []core.TypeInfo
	// Alias names the FROM item each statement reads its rows from, and leads
	// every name in it: a name no column of the table starts with.
	Alias string
	// MaxParameters is the most parameters a statement binds.
	MaxParameters int
}

// RowsSQL is one UPDATE of several rows (BuildRowsSQL): of the table, FROM its
// rows, where each key column equals its Key expression.
type RowsSQL struct {
	// Rows are the rows it writes, by position among those BuildRowsSQL took.
	Rows []int
	// With is the WITH clause the statement starts with, "" for none, From the
	// FROM item, and Key the expression of each key column's value.
	With, From string
	Key        []string
	// Assignments, ChangePredicate and Args are PatchSQLResult's. Args are the
	// statement's first parameters.
	Assignments     []ColumnAssignment
	ChangePredicate string
	Args            []any
}

// BuildRowsSQL renders the updates of rows, each a row of its own, as
// statements that write several: the rows that assign the same columns in the
// same way share one, which reads each row's values from its FROM item. It
// takes WithChangePredicate, and the patches are composed with one set of
// options.
//
// A row no other shares a form with is in no statement, nor is one the
// database cannot write so (sqlwrite.Dialect.UpdateRows): ComposedPatch.SQL
// renders its own. Nor is a row whose update assigns nothing
// (ComposedPatch.Assigns). A row's preconditions and relation operations are
// in no statement either, so a patch with any is an error.
func BuildRowsSQL(d filtersql.Dialect, table RowsTable, rows []KeyedPatch, opts ...PatchSQLOption) ([]RowsSQL, error) {
	writes, err := sqlwrite.Of(d)
	if err != nil {
		return nil, err
	}
	b := &rowsBuilder{dialect: writes, table: table, cfg: newPatchSQLConfig(opts), forms: map[string]*rowsForm{}}
	for i, row := range rows {
		err = b.add(i, row)
		if err != nil {
			return nil, err
		}
	}
	var statements []RowsSQL
	for _, form := range b.ordered {
		rendered, err := b.render(form)
		if err != nil {
			return nil, err
		}
		statements = append(statements, rendered...)
	}
	return statements, nil
}

// rowsBuilder sorts rows by the form of their updates.
type rowsBuilder struct {
	dialect sqlwrite.Dialect
	table   RowsTable
	cfg     *patchSQLConfig
	forms   map[string]*rowsForm
	// ordered are the forms in the order of their first rows.
	ordered []*rowsForm
}

// rowsForm is how the updates of one or more rows write them.
type rowsForm struct {
	// server is what the update writes beside each row's patch, the same for
	// every row.
	server *ComposedPatch
	// columns are the columns the rows' patches write, by name.
	columns []rowsColumn
	// rows are the rows' positions, and values what each row holds: its key,
	// the value of each column written whole, then its texts.
	rows   []int
	values [][]any
	texts  int
}

// rowsColumn is a column a form writes: whole, from each row's value, or as
// write renders it over the stored one.
type rowsColumn struct {
	change *columnChange
	write  columnWrite
}

func (c rowsColumn) whole() bool {
	whole := c.change.kind == changeSet
	return whole
}

// rowTexts is a dialect whose parameters are a row's texts
// (dialect.UpdateRows), for the expressions written over a stored value.
type rowTexts struct {
	sqlwrite.Dialect
	alias string
}

func (r rowTexts) Placeholder(n int) string {
	text := dialect.RowText(r.alias, n)
	return text
}

// add sorts row, at position i, into the form its update has.
func (b *rowsBuilder) add(i int, row KeyedPatch) error {
	c := row.Patch
	if len(c.preconditions) > 0 || len(c.relations) > 0 {
		err := errors.New("patch: BuildRowsSQL renders no precondition or relation operation")
		return err
	}
	if !c.Assigns() {
		return nil
	}
	changes := slices.Clone(c.columns)
	slices.SortFunc(changes, func(a, b *columnChange) int {
		order := cmp.Compare(a.column, b.column)
		return order
	})
	texts := &setBuilder{dialect: rowTexts{Dialect: b.dialect, alias: b.table.Alias}, table: b.table.Name, next: 1}
	columns := make([]rowsColumn, len(changes))
	values := make([]any, 0, len(row.Key)+len(changes))
	values = append(values, row.Key...)
	var signature strings.Builder
	for j, ch := range changes {
		columns[j].change = ch
		signature.WriteString(ch.column)
		signature.WriteByte(0)
		if ch.kind == changeSet {
			value, err := ch.storedValue()
			if err != nil {
				return err
			}
			values = append(values, value)
			continue
		}
		write, err := texts.columnExpr(ch)
		if err != nil {
			return err
		}
		columns[j].write = write
		signature.WriteString(write.expr)
		signature.WriteByte(0)
	}
	for _, arg := range texts.args {
		_, isText := arg.(string)
		if !isText {
			return nil
		}
		values = append(values, arg)
	}
	form, ok := b.forms[signature.String()]
	if !ok {
		server := &ComposedPatch{sets: c.sets, stamps: c.stamps, increments: c.increments, touch: true}
		form = &rowsForm{server: server, columns: columns, texts: len(texts.args)}
		b.forms[signature.String()] = form
		b.ordered = append(b.ordered, form)
	}
	form.rows = append(form.rows, i)
	form.values = append(form.values, values)
	return nil
}

// storedValue is the value ch, a changeSet, writes in its storage form, nil for
// NULL.
func (ch *columnChange) storedValue() (any, error) {
	if ch.value == nil {
		return nil, nil
	}
	value, err := ch.stored()
	if err != nil {
		err = storageError(ch.base.Path, err)
		return nil, err
	}
	return value, nil
}

// render is form's rows as statements of two or more, each of at most the
// table's MaxParameters parameters.
func (b *rowsBuilder) render(form *rowsForm) ([]RowsSQL, error) {
	if len(form.rows) < 2 {
		return nil, nil
	}
	names, types := slices.Clone(b.table.Key), slices.Clone(b.table.KeyTypes)
	for _, column := range form.columns {
		if column.whole() {
			names = append(names, column.change.column)
			types = append(types, column.change.t)
		}
	}
	source, err := b.dialect.UpdateRows(b.table.Name, b.table.Alias, names, types, form.texts)
	if err != nil {
		err = fmt.Errorf("patch: rows of %s: %w", b.table.Name, err)
		return nil, err
	}
	if source == nil {
		return nil, nil
	}
	var statements []RowsSQL
	budget := b.table.MaxParameters - len(form.server.sets) - len(form.server.stamps)
	for first := 0; first < len(form.rows); {
		rows := dialect.RowsWithin(source, len(form.rows)-first, budget)
		if rows < 2 {
			break
		}
		statement, err := b.statement(form, source, first, rows)
		if err != nil {
			return nil, err
		}
		statements = append(statements, statement)
		first += rows
	}
	return statements, nil
}

// statement is the update of rows rows of form from first on.
func (b *rowsBuilder) statement(form *rowsForm, source dialect.UpdateRows, first, rows int) (RowsSQL, error) {
	args, err := source.Args(form.values[first : first+rows])
	if err != nil {
		err = fmt.Errorf("patch: rows of %s: %w", b.table.Name, err)
		return RowsSQL{}, err
	}
	statement := RowsSQL{Rows: form.rows[first : first+rows], With: source.With(rows), From: source.From(), Args: args}
	for i := range b.table.Key {
		statement.Key = append(statement.Key, source.Value(i))
	}
	value := len(b.table.Key)
	var changes []string
	for _, column := range form.columns {
		ch, write := column.change, column.write
		var assigned string
		if column.whole() {
			assigned = source.Value(value)
			write = columnWrite{expr: assigned, t: ch.t}
			value++
		} else {
			assigned = b.dialect.AssignedDocument(b.table.Name, ch.column, write.expr, ch.compareType())
		}
		statement.Assignments = append(statement.Assignments, ColumnAssignment{Column: ch.column, Expression: assigned})
		if b.cfg.changePredicate {
			changed, err := changedSQL(b.dialect, b.dialect.QuoteIdent(ch.column), write)
			if err != nil {
				err = dialectError("change predicate", fieldPath(ch.ops[0]), err)
				return RowsSQL{}, err
			}
			changes = append(changes, changed)
		}
	}
	cfg := &patchSQLConfig{table: b.table.Name, startParam: len(args), changePredicate: b.cfg.changePredicate}
	server, err := form.server.render(b.dialect, cfg)
	if err != nil {
		return RowsSQL{}, err
	}
	statement.Assignments = append(statement.Assignments, server.Assignments...)
	statement.Args = append(statement.Args, server.Args...)
	if server.ChangePredicate != "" {
		changes = append(changes, server.ChangePredicate)
	}
	if len(changes) > 0 {
		statement.ChangePredicate = "(" + strings.Join(changes, " OR ") + ")"
	}
	return statement, nil
}
