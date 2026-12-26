package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
)

// ColumnSQLType returns the SQL type a column of table is read and written
// as: its declaration (quarry.ColumnType); for a value type that declares
// none, the type its Go type implies (core.ImpliedSQLType: a civil date,
// an interval, an array of intervals); or the one its field's storage tag
// declares (core.SQLEnum for storage:"enum", and, for a document that
// writes itself, core.SQLJSONB for storage:"jsonb" and core.SQLJSON for
// storage:"json" or "text"). false means none: the column holds its Go
// type's own representation. The returned value cannot mutate the
// resource's metadata.
func ColumnSQLType(table *quarry.Table, column string) (core.SQLType, bool) {
	sqlType, ok := engine.Of(table).ColumnSQLType(column)
	return sqlType, ok
}

// Columns is the projection every statement over table reads: a list's
// page, an update's RETURNING, and an application's own reads of the
// table (QueryStatement, quarry.Resource.Query). It is T's columns in
// field order, or the quarry.ReadColumns among them, table-qualified and
// quoted for the provider's dialect; a computed column (quarry.ReadExpr)
// is read through its expression and a column with a declared
// quarry.ColumnType as the dialect reads that type, each under the
// column's own name, so rows scan by name.
func Columns(table *quarry.Table) []string {
	columns := engine.Of(table).Columns()
	return columns
}

// ColumnNames is the unqualified name of each Columns entry, in the same
// order: the name every row's value scans under.
func ColumnNames(table *quarry.Table) []string {
	columnNames := engine.Of(table).ColumnNames()
	return columnNames
}

// ListQuery returns a filtersql.ListQuery builder for the provider's dialect,
// pre-loaded with table's filter, sort, and search schemas and the parser's
// config, so filtersql.ListFilter input is held to the same limits, codec
// and clock as quarry.Table.ParseFilter. When the row type declares
// `quarry:"...,search"` fields, a filtersql.ListSearch query composes the
// dialect's search predicate. A computed column (quarry.ReadExpr) compiles
// as its expression.
//
// The builder takes no quarry.Scope, so a statement it builds reaches every
// row of the table that its filter does: another tenant's, the soft-deleted
// ones and those a policy withholds. The caller adds the tenant, the live
// rows and the policy (filtersql.ListPolicy) to its statement, and says how
// the filter reaches related rows (filtersql.ListRelationScope). List
// composes all of them from the scope.
//
// Its parameters are typed as List's are, by the catalog the provider's
// checks have read when it is called, and on CockroachDB it is
// quarry.ErrCatalogUnchecked until quarry.Provider.Check has read the
// resource's tables. The error is otherwise filtersql.NewListQuery's, for a
// key the list cannot end its keyset on.
func ListQuery(table *quarry.Table) (*filtersql.ListQuery, error) {
	listQuery, err := engine.Of(table).ListQuery()
	return listQuery, err
}
