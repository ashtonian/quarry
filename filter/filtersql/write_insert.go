package filtersql

import (
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/dialect"
)

// InsertRows is a VALUES list for one row, and for more one array per column,
// unnested in step (pgInsertRows).
func (d postgresDialect) InsertRows(table string, columns []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows, err := newPGInsertRows(d, table, columns, types, exprs)
	return insertRows, err
}

// ReturnsInsertOrder reports true: PostgreSQL inserts a VALUES list's rows,
// and those of arrays unnested in step, in their order, and returns them so.
func (postgresDialect) ReturnsInsertOrder() bool { return true }

// StoresOverflow reports false: PostgreSQL refuses the number (22003).
func (postgresDialect) StoresOverflow() bool { return false }

// declaredColumn is what the catalog the dialect holds declares of column of
// table, nothing without one.
func (d postgresDialect) declaredColumn(table, column string) (core.CatalogColumn, error) {
	if d.catalog == nil {
		return core.CatalogColumn{}, nil
	}
	declared, _ := d.catalog.Column(table, column)
	return declared, nil
}

// InsertRows is postgresDialect.InsertRows: CockroachDB reads the same
// SQL.
func (d cockroachDialect) InsertRows(table string, columns []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows, err := newPGInsertRows(d, table, columns, types, exprs)
	return insertRows, err
}

// ReturnsInsertOrder reports false: CockroachDB spreads an insert across
// ranges and promises no order of the rows RETURNING reports.
func (cockroachDialect) ReturnsInsertOrder() bool { return false }

// StoresOverflow reports true: CockroachDB rounds a number to a FLOAT4 without
// a check, 1e300 to +Inf and 1e-300 to 0.
func (cockroachDialect) StoresOverflow() bool { return true }

// declaredColumn is what the catalog declares of column of table, which a
// write must know (AssignedParam).
func (d cockroachDialect) declaredColumn(table, column string) (core.CatalogColumn, error) {
	declared, err := d.columnType(table, column)
	return declared, err
}

// pgInsertRows is an insert's rows on PostgreSQL and CockroachDB. One row is
// a VALUES list, which the database types by the columns it writes and plans
// without a function scan. More are one array per column, unnested in step,
// so one statement writes any number of them: a VALUES list of its own for
// each number of rows would fill every connection's cache of prepared
// statements. An array's type is its column's, which only the catalog tells,
// so without it every number of rows is a VALUES list.
type pgInsertRows struct {
	dialect postgresFamily
	columns writtenColumns
	exprs   []string
	// unnested reads the arrays, "" where the catalog lacks a column.
	unnested string
}

func newPGInsertRows(d postgresFamily, table string, columns []string, types []core.TypeInfo, exprs []string) (*pgInsertRows, error) {
	written, err := newWrittenColumns(d, table, columns, types)
	if err != nil {
		return nil, err
	}
	rows := &pgInsertRows{dialect: d, columns: written, exprs: exprs}
	if written.declared() {
		rows.unnested, err = rows.unnest(table)
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// unnest is the SELECT of the columns' arrays in step, then the expressions.
func (p *pgInsertRows) unnest(table string) (string, error) {
	names := make([]string, len(p.columns))
	selected := make([]string, len(p.columns), len(p.columns)+len(p.exprs))
	for j, column := range p.columns {
		name := "c" + strconv.Itoa(j+1)
		names[j] = name
		selected[j] = castTo(name, column.array.cast)
	}
	selected = append(selected, p.exprs...)
	from, err := p.columns.unnest(p.dialect, table, "v", names)
	if err != nil {
		return "", err
	}
	source := "SELECT " + strings.Join(selected, ", ") + " FROM " + from
	return source, nil
}

func (p *pgInsertRows) SQL(rows int) string {
	if p.unnests(rows) {
		return p.unnested
	}
	values := valuesList(rows, len(p.columns), p.exprs, func(column, number int) string {
		placeholder := castTo(p.dialect.Placeholder(number), p.columns[column].assigned)
		return placeholder
	})
	return values
}

// unnests reports whether rows rows are read from arrays.
func (p *pgInsertRows) unnests(rows int) bool {
	unnests := rows > 1 && p.unnested != ""
	return unnests
}

func (p *pgInsertRows) Params(rows int) int {
	if p.unnests(rows) {
		params := len(p.columns)
		return params
	}
	params := len(p.columns) * rows
	return params
}

func (p *pgInsertRows) Args(rows [][]any) ([]any, error) {
	if p.unnests(len(rows)) {
		args, err := p.columns.arrays(rows)
		return args, err
	}
	err := sameWidth(rows, len(p.columns))
	if err != nil {
		return nil, err
	}
	args := make([]any, 0, len(rows)*len(p.columns))
	for i, row := range rows {
		for j, stored := range row {
			param, err := p.columns[j].param(stored)
			if err != nil {
				err = p.columns.refused(i, j, err)
				return nil, err
			}
			args = append(args, param)
		}
	}
	return args, nil
}

// InsertRows is a VALUES list, a parameter per value, then exprs. Each value
// is in its storage form already, so it is bound as MarshalValue binds that
// form: as it is, but a document or an array in the one text of its value
// (canonical.Stored).
func (sqliteDialect) InsertRows(_ string, _ []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows := &sqliteInsertRows{types: types, exprs: exprs}
	return insertRows, nil
}

// sqliteInsertRows is the VALUES list of rows of a value per type. Its
// placeholders are "?", which SQLite numbers in the order it reads them, so no
// other placeholder comes before them in the statement. SQLite keeps "?n" as a
// name, which the driver asks for as it binds each parameter and SQLite finds
// by reading every name before it: a cost that grows with the square of the
// parameters.
type sqliteInsertRows struct {
	types []core.TypeInfo
	exprs []string
}

func (v *sqliteInsertRows) SQL(rows int) string {
	values := valuesList(rows, len(v.types), v.exprs, func(_, _ int) string { return "?" })
	return values
}

func (v *sqliteInsertRows) Params(rows int) int {
	params := len(v.types) * rows
	return params
}

func (v *sqliteInsertRows) Args(rows [][]any) ([]any, error) {
	err := sameWidth(rows, len(v.types))
	if err != nil {
		return nil, err
	}
	args := make([]any, 0, len(rows)*len(v.types))
	for _, row := range rows {
		for j, stored := range row {
			value := canonical.Stored(v.types[j], stored)
			args = append(args, value)
		}
	}
	return args, nil
}

// StoresOverflow reports false: SQLite's REAL is a double, which holds every
// number a float member does.
func (sqliteDialect) StoresOverflow() bool { return false }

// ReturnsInsertOrder reports false: SQLite documents no order of the rows
// RETURNING reports.
func (sqliteDialect) ReturnsInsertOrder() bool { return false }
