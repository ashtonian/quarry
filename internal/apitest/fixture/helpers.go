//go:build unit || concurrency

package fixture

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryplan"
)

// OnSQLite and OnPostgres compile for SQLite and PostgreSQL without a
// database (providertest.Compile), for a test of what a resource parses
// and builds rather than of what its statements read.
var (
	OnSQLite   = providertest.Compile(filtersql.SQLite())                             //nolint:gochecknoglobals // one compiling provider per dialect, which every test binds on
	OnPostgres = providertest.Compile(filtersql.Postgres(filtersql.PostgresConfig{})) //nolint:gochecknoglobals // one compiling provider per dialect, which every test binds on
)

// ComputedDialect is a dialect the computed columns compile for, with its
// expressions.
type ComputedDialect struct {
	Dialect                  filtersql.Dialect
	Email, GroupIDs, Contact string
}

// ComputedDialects are the dialects the computed columns compile for, with
// each one's expressions.
func ComputedDialects() []ComputedDialect {
	dialects := []ComputedDialect{
		{filtersql.Postgres(filtersql.PostgresConfig{}), quarrytest.PgEmailExpr, quarrytest.PgGroupIDsExpr, quarrytest.PgContactExpr},
		{filtersql.SQLite(), quarrytest.SqliteEmailExpr, quarrytest.SqliteGroupIDsExpr, quarrytest.SqliteContactExpr},
	}
	return dialects
}

// QueryParams is filter.NewQueryParamParser over schema with options it
// accepts.
func QueryParams(t testing.TB, schema *filter.ResourceSchema, opts ...filter.QueryParamOption) *filter.QueryParamParser {
	t.Helper()
	qp, err := filter.NewQueryParamParser(schema, opts...)
	require.NoError(t, err)
	return qp
}

// NewSchema builds a test schema, which must be valid, holding at most
// maxOperations operations (0: any number).
func NewSchema(resource string, maxOperations int, paths map[string]*patch.PathSchema) *patch.PatchSchema {
	s, err := patch.NewPatchSchema(resource, paths)
	if err != nil {
		panic(err)
	}
	s.MaxOperations = maxOperations
	return s
}

// PathOf is the path schema s declares under key, or nil.
func PathOf(s *patch.PatchSchema, key string) *patch.PathSchema {
	ps, _ := s.Path(key)
	return ps
}

// OwnerOf is plan's Owner for the rows of locked, the keys its first
// statement, Current or Lock, returned (UpdatePlan.Owner); a plan without
// one takes none.
func OwnerOf(t testing.TB, plan *quarryplan.UpdatePlan, locked ...quarry.Key) quarryplan.Statement {
	t.Helper()
	owner, err := plan.Owner(locked)
	require.NoError(t, err)
	require.NotNil(t, owner, "a plan whose first statement locked rows writes them")
	return *owner
}
