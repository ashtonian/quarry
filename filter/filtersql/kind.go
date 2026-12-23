package filtersql

import "github.com/ashtonian/quarry/internal/dialect"

// Kind is the database a dialect compiles SQL for.
type Kind dialect.Kind

// The databases a dialect compiles SQL for.
const (
	KindPostgres  = Kind(dialect.KindPostgres)
	KindSQLite    = Kind(dialect.KindSQLite)
	KindCockroach = Kind(dialect.KindCockroach)
)

// KindOf is d's kind, which application SQL that differs between
// databases, such as a computed column's expression, switches on.
func KindOf(d Dialect) Kind {
	kind := Kind(dialect.KindOf(d))
	return kind
}

// String is the kind's dialect name: "postgres", "sqlite" or "cockroachdb".
func (k Kind) String() string {
	name := dialect.Kind(k).String()
	return name
}
