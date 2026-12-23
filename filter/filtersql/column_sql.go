package filtersql

import (
	"strings"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// storedColumn is the table column whose values the field compares, the
// one a database's catalog types (Dialect.WithCatalog): Column of Table,
// or the column the field reads through an expression or an alias of it
// (filterbase.Field.Stored). A field that reads a path, or an expression
// of its own (a column mapper's, a computed column's), compares no stored
// column.
func storedColumn(f *filter.FieldSchema) (filter.ColumnRef, bool) {
	stored := filterbase.OfField(f).Stored
	switch {
	case stored != (filterbase.Column{}):
		ref := filter.ColumnRef(stored)
		return ref, true
	case f.Path != nil || f.Expr != "" || f.Table == "":
		return filter.ColumnRef{}, false
	}
	ref := filter.ColumnRef{Table: f.Table, Column: f.Column}
	return ref, true
}

// columnSQL is the SQL that reads column of table, each quoted by d, or
// expr when it is set: a column mapper's or a computed column's SQL, as
// written. A table qualifies every column, so on SQLite a misspelt one is
// an error rather than a string.
func columnSQL(d dialect.Dialect, table, column, expr string) string {
	switch {
	case expr != "":
		return expr
	case table == "":
		sql := d.QuoteIdent(column)
		return sql
	}
	sql := qualified(d, table, column)
	return sql
}

// qualified is column of qualifier, a table or a statement's alias of one,
// each quoted.
func qualified(d dialect.Dialect, qualifier, column string) string {
	s := d.QuoteIdent(qualifier) + "." + d.QuoteIdent(column)
	return s
}

// quoteTable is a table name that may name its schema, each part quoted.
func quoteTable(d dialect.Dialect, table string) string {
	parts := strings.Split(table, ".")
	for i, part := range parts {
		parts[i] = d.QuoteIdent(part)
	}
	joined := strings.Join(parts, ".")
	return joined
}

// fieldSQL is the SQL that reads the field's column (columnSQL): the document's,
// for a path.
func fieldSQL(f *filter.FieldSchema, d dialect.Dialect) string {
	sql := columnSQL(d, f.Table, f.Column, f.Expr)
	return sql
}
