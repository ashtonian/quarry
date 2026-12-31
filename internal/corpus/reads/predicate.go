//go:build integration

package reads

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// quarryplan.Predicate is the condition every list in a scope filters by: an
// application's own SELECT of the table that holds it reads the keys List
// reads in that scope, for a tenant, a governance over several, deleted rows
// and policies on a column, a membership and a relation, under the table's
// name and under an alias, one a table the predicate reads is named as and
// one the dialect must quote among them, and after parameters of the
// statement's own.
func predicateSelectsWhatAListReads(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runPredicate)
	kit.RunOn(t, engine, runPredicateOfRelated)
}

// A policy on a relation that takes its target's policy (PolicyScoped) reads
// the related rows that policy admits, as a list in the scope does.
func runPredicateOfRelated(t *testing.T, b kit.SQLBackend) {
	p, db := kit.LoadRelations(t, b)
	r := quarrytest.RelationResources(t, p).Devices
	require.NoError(t, p.Check(t.Context()))
	deviceID := func(d quarrytest.RelDevice) string { return d.ID }

	typed := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Field: "shared_types", Operator: filter.OpIn, Value: []string{"t1x", "t2x"}}}}
	scope := quarrytest.RelationScopeT1()
	scope.Policy = typed
	hidden := quarry.Scope{Tenant: "t1", Policy: typed, Related: map[string]*filter.PolicyConstraints{
		"device_types": {Constraints: []*filter.PolicyConstraint{filter.UnknownConstraint()}},
	}}
	for _, tt := range []struct {
		name  string
		scope quarry.Scope
		want  []string
	}{
		{"types the scope reaches", scope, []string{"d2"}},
		{"types it does not", hidden, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listed := kit.ListPage(t, r, nil, tt.scope)
			require.ElementsMatch(t, tt.want, quarrytest.ItemIDs(listed.Items, deviceID))
			predicate, err := quarryplan.Predicate(r.Table(), tt.scope, quarryplan.PredicateAlias("d"))
			require.NoError(t, err)
			got := dbtest.QueryRows[string](t, db, "SELECT d.id FROM devices AS d WHERE "+predicate.Where, predicate.Args...)
			assert.Equal(t, tt.want, got, predicate.Where)
		})
	}
	_, err := quarryplan.Predicate(r.Table(), quarry.Scope{Tenant: "t1", Policy: typed})
	assert.ErrorIs(t, err, filtersql.ErrRelatedPolicyRequired)
}

func runPredicate(t *testing.T, b kit.SQLBackend) {
	p, db := kit.LoadGadgets(t, b)
	r := quarrytest.Gadgets(t, p)
	require.NoError(t, p.Check(t.Context()))
	gadgetID := func(g quarrytest.Gadget) string { return g.ID }

	policy := func(constraints ...*filter.PolicyConstraint) *filter.PolicyConstraints {
		constrained := &filter.PolicyConstraints{Constraints: constraints}
		return constrained
	}
	tagged := &filter.PolicyConstraint{Field: "id", Member: &filter.Lookup{Table: "gadget_tags", Project: "gadget_id", Where: filter.WhereEq("tag_id", "red")}}
	red := &filter.PolicyConstraint{Field: "tags", Operator: filter.OpIn, Value: []string{"red"}}
	notRed := &filter.PolicyConstraint{Field: "tags", Operator: filter.OpIn, Value: []string{"red"}, Negate: true}
	named := &filter.PolicyConstraint{Field: "name", Operator: filter.OpNe, Value: "two"}
	both := &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}
	for _, tt := range []struct {
		name  string
		scope quarry.Scope
		want  []string
	}{
		{"a tenant", quarry.Scope{Tenant: "t1"}, []string{"g1", "g2"}},
		{"deleted rows too", quarry.Scope{Tenant: "t1", IncludeDeleted: true}, []string{"g1", "g2", "g3"}},
		{"a policy on a column", quarry.Scope{Tenant: "t1", Policy: policy(named)}, []string{"g1"}},
		{"a policy of a membership", quarry.Scope{Tenant: "t1", Policy: policy(tagged)}, []string{"g1"}},
		{"a policy on a relation", quarry.Scope{Tenant: "t1", Policy: policy(red)}, []string{"g1"}},
		{"a policy on a relation, negated", quarry.Scope{Tenant: "t1", IncludeDeleted: true, Policy: policy(notRed)}, []string{"g2", "g3"}},
		{"a policy no row satisfies", quarry.Scope{Tenant: "t1", Policy: policy(tagged, notRed)}, nil},
		{"a governance", quarry.Scope{Governance: both}, []string{"g1", "g2", "h1"}},
		{"a governance whose relations follow each row's tenant", quarry.Scope{Governance: both, Policy: policy(red)}, []string{"g1", "h1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listed := kit.ListPage(t, r, nil, tt.scope)
			require.ElementsMatch(t, tt.want, quarrytest.ItemIDs(listed.Items, gadgetID))

			for _, alias := range []string{"", "gadgets", "g", "gadget_tags", "Order"} {
				from, name := b.Dialect.QuoteIdent("gadgets"), "gadgets"
				opts := []quarryplan.PredicateOption{}
				if alias != "" {
					opts = append(opts, quarryplan.PredicateAlias(alias))
					from, name = from+" AS "+b.Dialect.QuoteIdent(alias), alias
				}
				key := b.Dialect.QuoteIdent(name) + "." + b.Dialect.QuoteIdent("id")
				statement := "SELECT " + key + " FROM " + from + " WHERE "

				predicate, err := quarryplan.Predicate(r.Table(), tt.scope, opts...)
				require.NoError(t, err)
				assert.Len(t, predicate.Args, predicate.ParamCount)
				got := dbtest.QueryRows[string](t, db, statement+predicate.Where+" ORDER BY 1", predicate.Args...)
				assert.Equal(t, tt.want, got, "alias %q: %s", alias, predicate.Where)

				// Two parameters of the statement's own come first, the
				// predicate's from the third.
				offset, err := quarryplan.Predicate(r.Table(), tt.scope, append(opts, quarryplan.PredicateStartParam(2))...)
				require.NoError(t, err)
				assert.Equal(t, predicate.Args, offset.Args)
				assert.Equal(t, predicate.ParamCount, offset.ParamCount)
				if offset.ParamCount > 0 {
					assert.Contains(t, offset.Where, b.Dialect.Placeholder(3))
				}
				for _, own := range []int{1, 2} {
					assert.False(t, placeholderIn(offset.Where, b.Dialect.Placeholder(own)), "%s takes the statement's parameter %d", offset.Where, own)
				}
				after := key + " <> " + b.Dialect.Placeholder(1) + " AND " + key + " <> " + b.Dialect.Placeholder(2) + " AND "
				args := append([]any{"none", "g1"}, offset.Args...)
				got = dbtest.QueryRows[string](t, db, statement+after+offset.Where+" ORDER BY 1", args...)
				want := slices.DeleteFunc(slices.Clone(tt.want), func(id string) bool {
					excluded := id == "g1"
					return excluded
				})
				assert.ElementsMatch(t, want, got, "alias %q: %s", alias, offset.Where)
			}
		})
	}

	t.Run("a policy of raw SQL", func(t *testing.T) {
		raw := policy(&filter.PolicyConstraint{RawSQL: `gadgets.name = $1 OR gadgets.name = '$2'`, RawArgs: []any{"two"}})
		scope := quarry.Scope{Tenant: "t1", Policy: raw}
		predicate, err := quarryplan.Predicate(r.Table(), scope, quarryplan.PredicateStartParam(1))
		require.NoError(t, err)
		statement := "SELECT gadgets.id FROM gadgets WHERE gadgets.id <> " + b.Dialect.Placeholder(1) + " AND " + predicate.Where
		got := dbtest.QueryRows[string](t, db, statement, append([]any{"g1"}, predicate.Args...)...)
		assert.Equal(t, []string{"g2"}, got)

		_, err = quarryplan.Predicate(r.Table(), scope, quarryplan.PredicateAlias("g"))
		assert.ErrorContains(t, err, "the table under the alias g: raw SQL names the columns of gadgets itself")
	})

	t.Run("an update and a delete of the rows it holds", func(t *testing.T) {
		predicate, err := quarryplan.Predicate(r.Table(), quarry.Scope{Tenant: "t1", Policy: policy(red)}, quarryplan.PredicateStartParam(1))
		require.NoError(t, err)
		args := append([]any{int64(9)}, predicate.Args...)
		_, err = db.ExecContext(t.Context(), "UPDATE gadgets SET rank = "+b.Dialect.Placeholder(1)+" WHERE "+predicate.Where, args...)
		require.NoError(t, err)
		assert.Equal(t, []string{"g1"}, dbtest.QueryRows[string](t, db, "SELECT id FROM gadgets WHERE rank = 9"))

		predicate, err = quarryplan.Predicate(r.Table(), quarry.Scope{Tenant: "t2"})
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), "DELETE FROM gadgets WHERE "+predicate.Where, predicate.Args...)
		require.NoError(t, err)
		assert.Equal(t, []string{"g1", "g2", "g3"}, dbtest.QueryRows[string](t, db, "SELECT id FROM gadgets ORDER BY id"))
	})

	t.Run("a table no scope holds", func(t *testing.T) {
		open, err := quarry.New[quarrytest.Gadget](p, "gadgets")
		require.NoError(t, err)
		predicate, err := quarryplan.Predicate(open.Table(), quarry.Scope{}, quarryplan.PredicateAlias("g"))
		require.NoError(t, err)
		assert.Equal(t, &filter.SQLResult{Where: "1=1"}, predicate)
	})

	t.Run("a scope a list refuses", func(t *testing.T) {
		_, listErr := r.List(t.Context(), nil, quarry.Scope{})
		require.Error(t, listErr)
		_, err := quarryplan.Predicate(r.Table(), quarry.Scope{})
		require.EqualError(t, err, listErr.Error())
		_, err = quarryplan.Predicate(r.Table(), quarry.Scope{Tenant: "t1"}, quarryplan.PredicateStartParam(-1))
		assert.ErrorContains(t, err, "start parameter -1 is negative")
	})
}

// placeholderIn reports whether text holds placeholder, and not as the start
// of a longer one ($1 of $12).
func placeholderIn(text, placeholder string) bool {
	for rest := text; ; {
		_, after, found := strings.Cut(rest, placeholder)
		if !found {
			return false
		}
		if after == "" || after[0] < '0' || after[0] > '9' {
			return true
		}
		rest = after
	}
}
