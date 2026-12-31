package quarryplan

import (
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
)

// PredicateOption says where a statement puts Predicate's condition.
type PredicateOption func(*filtersql.Placement)

// PredicateStartParam is how many parameters the statement binds before the
// predicate's own, as filtersql.WithStartParam counts them: under
// PredicateStartParam(2) the predicate's first placeholder is $3, or ?3 on
// SQLite. A negative n is an error from Predicate.
func PredicateStartParam(n int) PredicateOption {
	option := func(at *filtersql.Placement) { at.StartParam = n }
	return option
}

// PredicateAlias is the name the statement reads the table by, which the
// predicate then qualifies its columns with, quoted: FROM devices AS d takes
// PredicateAlias("d"). A policy of raw SQL, or on a computed column
// (quarry.ReadExpr), names the table's columns itself, and Predicate refuses
// it under an alias.
func PredicateAlias(name string) PredicateOption {
	option := func(at *filtersql.Placement) { at.Alias = name }
	return option
}

// Predicate compiles the condition every list in scope s filters by, for a
// statement of the application's own over table, one quarry.Resource.List
// does not write: the tenant or the governance, live rows unless
// s.IncludeDeleted, the policy, and the policies of the related tables it
// reaches (s.Related), exactly as List composes them. A SELECT, an UPDATE or
// a DELETE of the table WHERE it holds reaches the rows a list in s does and
// no others:
//
//	SELECT d.status, count(*) FROM devices AS d WHERE d.seen_at > $1 AND <Where> GROUP BY d.status
//
// Where is one condition, to be ANDed as it stands, and 1=1 for a scope that
// holds the table to nothing. Args are its arguments in placeholder order, and
// ParamCount how many placeholders it takes: a parameter the statement binds
// after them is numbered from PredicateStartParam's n plus ParamCount.
//
// The SQL is the provider's dialect's, typed as List's is, so on CockroachDB
// a resource whose tables no check has read is quarry.ErrCatalogUnchecked
// (quarry.Provider.Check). A scope List refuses is refused with the same
// error: no tenant on a tenant-scoped resource, or a tenant on one that
// declares none.
func Predicate(table *quarry.Table, s quarry.Scope, opts ...PredicateOption) (*filter.SQLResult, error) {
	var at filtersql.Placement
	for _, opt := range opts {
		opt(&at)
	}
	predicate, err := engine.Of(table).BuildPredicate(engine.Scope(s), at)
	return predicate, err
}
