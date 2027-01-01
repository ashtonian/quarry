package sqlplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// What a row expects of an expectedColumn, a text beside its value where the
// rows do not all expect a value: nothing, NULL, what no row holds, or the
// value.
const (
	expectsNothing = "nothing"
	expectsNull    = "null"
	expectsNever   = "never"
	expectsValue   = "value"
)

// expectedColumn is a column the rows expect something of. One a row expects
// two values of is two.
type expectedColumn struct {
	name string
	t    core.TypeInfo
	// mixed reports rows that expect something other than a value.
	mixed bool
}

// expecting are the chunks that read the rows where some expect something and
// none has a policy of its own: each matches its rows' keys and expected
// values with the rows of a FROM item (sqlwrite.Dialect.UpdateRows), so what a
// statement is to parse and plan does not grow with its rows. ok is false
// where the database cannot hold the values so: one of a column that is not a
// scalar of the table, or before the catalog has typed the columns.
func (c *batchCompiler) expecting() (chunks []Chunk, ok bool, err error) {
	columns, slots, ok := c.expectedColumns()
	if !ok {
		return nil, false, nil
	}
	writes, err := sqlwrite.Of(c.d)
	if err != nil {
		return nil, false, err
	}
	res := c.req.Resource
	names, types := slices.Clone(res.Key), slices.Clone(res.KeyTypes)
	texts := 0
	for _, column := range columns {
		names, types = append(names, column.name), append(types, column.t)
		if column.mixed {
			texts++
		}
	}
	alias := c.alias()
	source, err := writes.UpdateRows(res.Table, alias, names, types, texts)
	if err != nil {
		err = fmt.Errorf("quarry: %s: update batch: %w", res.Table, err)
		return nil, false, err
	}
	if source == nil {
		return nil, false, nil
	}
	values, err := c.expectedValues(columns, slots)
	if err != nil {
		return nil, false, err
	}
	key := make([]string, len(res.Key))
	for i := range key {
		key[i] = source.Value(i)
	}
	conditions := c.matches(key)
	text := 0
	for i, column := range columns {
		stored, given := c.compared(column.name, source.Value(len(res.Key)+i), column.t)
		condition := stored + " = " + given
		if column.mixed {
			text++
			expects := dialect.RowText(alias, text)
			condition = fmt.Sprintf("(%s OR %s = '%s' OR %s = '%s' AND %s IS NULL)", condition, expects, expectsNothing, expects, expectsNull, stored)
		}
		conditions = append(conditions, condition)
	}
	_, scopeArgs, err := c.scope(0)
	if err != nil {
		return nil, false, err
	}
	for first := 0; first < len(values); {
		rows := dialect.RowsWithin(source, len(values)-first, c.budget-len(scopeArgs))
		if rows == 0 {
			err := c.exceeds()
			return nil, false, err
		}
		chunk, err := c.matched(source, conditions, c.req.Rows[first:first+rows], values[first:first+rows])
		if err != nil {
			return nil, false, err
		}
		chunks = append(chunks, chunk)
		first += rows
	}
	return chunks, true, nil
}

// matched is the chunk that reads rows, whose keys and expected values are
// values, by conditions on the rows of source.
func (c *batchCompiler) matched(source dialect.UpdateRows, conditions []string, rows []backend.BatchRow, values [][]any) (Chunk, error) {
	args, err := source.Args(values)
	if err != nil {
		err = fmt.Errorf("quarry: %s: update batch: %w", c.req.Resource.Table, err)
		return Chunk{}, err
	}
	scope, scopeArgs, err := c.scope(len(args))
	if err != nil {
		return Chunk{}, err
	}
	held := slices.Clone(conditions)
	if scope != "" {
		residual := c.d.PlanHints().Over(c.req.Resource.KeyTypes).Residual(scope)
		held = append(held, residual)
	}
	current := c.current(source.With(len(rows)), source.From(), strings.Join(held, " AND "), slices.Concat(args, scopeArgs))
	chunk, err := c.chunkOf(rows, current)
	return chunk, err
}

// expectedColumns are the columns the rows expect something of, and for each
// row which of them each of its expected values is of. ok is false for a column
// that is not a scalar of the table.
func (c *batchCompiler) expectedColumns() (columns []expectedColumn, slots [][]int, ok bool) {
	// slot is a row's nth value of a column.
	type slot struct {
		column string
		nth    int
	}
	known := map[slot]int{}
	var valued []int
	slots = make([][]int, len(c.req.Rows))
	for i, row := range c.req.Rows {
		if row.Expected == nil {
			continue
		}
		stated := map[string]int{}
		for _, value := range row.Expected.Values {
			s := slot{column: value.Column, nth: stated[value.Column]}
			stated[value.Column]++
			at, seen := known[s]
			if !seen {
				column, scalar := c.scalarColumn(value.Column)
				if !scalar {
					return nil, nil, false
				}
				at = len(columns)
				known[s] = at
				columns, valued = append(columns, column), append(valued, 0)
			}
			slots[i] = append(slots[i], at)
			if value.Condition.Op == filter.OpEq {
				valued[at]++
			}
		}
	}
	for at := range columns {
		columns[at].mixed = valued[at] < len(c.req.Rows)
	}
	return columns, slots, true
}

// scalarColumn is the table's column name where its type is one a key may be
// (core.IsKeyType), which a statement compares as it compares a key.
func (c *batchCompiler) scalarColumn(name string) (expectedColumn, bool) {
	for _, column := range c.req.Resource.TableColumns {
		if column.Name == name {
			expected := expectedColumn{name: name, t: column.Type}
			scalar := core.IsKeyType(column.Type.Type)
			return expected, scalar
		}
	}
	return expectedColumn{}, false
}

// expectedValues are the rows of the FROM item: each row's key, what it expects
// of each of columns, and the texts of those that are mixed.
func (c *batchCompiler) expectedValues(columns []expectedColumn, slots [][]int) ([][]any, error) {
	rows := make([][]any, len(c.req.Rows))
	for i, row := range c.req.Rows {
		values, err := c.storedKey(row.Key)
		if err != nil {
			return nil, err
		}
		var texts []any
		for at, column := range columns {
			var value any
			expects := expectsNothing
			given := slices.Index(slots[i], at)
			if given >= 0 {
				value, expects, err = expectedValue(row.Expected.Values[given].Condition, column.t)
				if err != nil {
					err = fmt.Errorf("quarry: %s: expected column %q: %w", c.req.Resource.Table, column.name, err)
					return nil, err
				}
			}
			values = append(values, value)
			if column.mixed {
				texts = append(texts, expects)
			}
		}
		rows[i] = append(values, texts...)
	}
	return rows, nil
}

// expectedValue is what condition expects a column of type t to hold, in its
// storage form, and what kind of expectation it is.
func expectedValue(condition *filter.FilterNode, t core.TypeInfo) (value any, expects string, err error) {
	switch condition.Op {
	case filter.OpNull:
		return nil, expectsNull, nil
	case filter.OpUnknown:
		return nil, expectsNever, nil
	}
	value, err = corevalue.StorageValue(t, condition.Value)
	return value, expectsValue, err
}
