//go:build unit

package filtersql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter"
)

// The key a policy compares a document's number by is a parameter, so a key
// named at run time is never part of the statement's text, and two
// constraints on different keys compile to one statement.
func TestKeyNumber_BindsItsKey(t *testing.T) {
	build := func(t *testing.T, d Dialect, key string) *filter.SQLResult {
		t.Helper()
		ast, err := filter.ApplyPolicyConstraints(memberSchema(), nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "doc", Key: key, Operator: filter.OpGt, Value: 5},
		}})
		require.NoError(t, err)
		res, err := NewSQLBuilder(memberSchema(), d).Build(ast)
		require.NoError(t, err)
		return res
	}
	const quoted = `a'b"c`
	for name, tc := range map[string]struct {
		d     Dialect
		bound any
	}{
		"postgres":  {Postgres(PostgresConfig{}), quoted},
		"cockroach": {Cockroach(CockroachConfig{}), quoted},
		"sqlite":    {SQLite(), `$."a'b\"c"`},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := build(t, tc.d, quoted), build(t, tc.d, "rank")
			assert.Equal(t, first.Where, second.Where)
			assert.NotContains(t, second.Where, "rank")
			assert.Equal(t, []any{tc.bound, "5"}, first.Args)
		})
	}
}
