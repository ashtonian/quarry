//go:build unit

package read_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryplan"
)

// Every verb a SQL provider runs has a quarryplan function that compiles
// the statements it runs: each operation the resource serves (Operations,
// restore among them for a resource with a deleted column), and the verbs
// it runs without serving them to a client. A verb added without one fails
// its subtest. The widgets declare no field a patch writes, so the issues
// compile the updates.
func TestBuilders_EveryVerbHasOne(t *testing.T) {
	r := fixture.Widgets(t)
	issues, err := quarry.MustDefine[fixture.Issue]("issues", fixture.IssueOptions()...).Bind(fixture.OnSQLite)
	require.NoError(t, err)
	t1 := quarry.Scope{Tenant: "t1"}
	served := r.Table().Operations()
	require.Contains(t, served, quarry.OperationRestore, "a resource with a deleted column serves restore")
	verbs := slices.Concat(served, []quarry.Operation{observe.OperationCount, observe.OperationExists, observe.OperationUpdateBatch})

	facets, err := r.Table().ParseFacets(url.Values{"facets": {"name"}})
	require.NoError(t, err)
	created, err := r.ServerCreate(fixture.Widget{ID: "w9", Name: "new"})
	require.NoError(t, err)
	replaced, err := r.Table().ParseReplace([]byte(`{"name":"whole"}`))
	require.NoError(t, err)
	retitled, err := issues.Table().ParseMergePatch([]byte(`{"title":"retitled"}`))
	require.NoError(t, err)
	builders := map[quarry.Operation]func() (any, error){
		quarry.OperationList: func() (any, error) {
			plan, err := quarryplan.List(r.Table(), nil, t1)
			return plan, err
		},
		quarry.OperationFacets: func() (any, error) {
			query, err := quarryplan.Facets(r.Table(), facets, t1)
			return query, err
		},
		quarry.OperationGet: func() (any, error) {
			plan, err := quarryplan.Get(r.Table(), nil, []quarry.Key{{"w1"}}, t1)
			return plan, err
		},
		quarry.OperationCreate: func() (any, error) {
			plan, err := quarryplan.Create(t.Context(), r.Table(), []*quarry.CreateRequest{created}, t1)
			return plan, err
		},
		quarry.OperationReplace: func() (any, error) {
			plan, err := quarryplan.Replace(t.Context(), r, replaced, quarry.Key{"w1"}, t1)
			return plan, err
		},
		quarry.OperationUpdate: func() (any, error) {
			plan, err := quarryplan.Update(issues.Table(), retitled, quarry.ByID("i1"), t1)
			return plan, err
		},
		quarry.OperationDelete: func() (any, error) {
			plan, err := quarryplan.Delete(r.Table(), quarry.ByID("w1"), t1)
			return plan, err
		},
		quarry.OperationRestore: func() (any, error) {
			plan, err := quarryplan.Restore(r.Table(), quarry.ByID("w1"), t1)
			return plan, err
		},
		observe.OperationCount: func() (any, error) {
			plan, err := quarryplan.Count(r.Table(), nil, t1)
			return plan, err
		},
		observe.OperationExists: func() (any, error) {
			plan, err := quarryplan.Exists(r.Table(), quarry.Key{"w1"}, t1)
			return plan, err
		},
		observe.OperationUpdateBatch: func() (any, error) {
			plan, err := quarryplan.UpdateBatch(issues.Table(), []quarry.RowUpdate{{Key: quarry.Key{"i1"}, Patch: retitled}}, t1)
			return plan, err
		},
	}
	for _, op := range verbs {
		t.Run(string(op), func(t *testing.T) {
			build, ok := builders[op]
			require.True(t, ok, "%s has no quarryplan function", op)
			compiled, err := build()
			require.NoError(t, err)
			assert.NotNil(t, compiled)
		})
	}
}

// A get's plan reads its keys' rows, each key once in the order first
// named, under the floor a list in the scope reads, and its includes once
// the rows' keys are known; a get of no keys reads nothing, and the plan
// describes no value.
func TestPlanGet_ReadsItsKeysRows(t *testing.T) {
	r := fixture.Widgets(t)
	t1 := quarry.Scope{Tenant: "t1"}
	req, err := r.Table().ParseGetInput(quarry.GetInput{Include: []string{"tags"}})
	require.NoError(t, err)
	plan, err := quarryplan.Get(r.Table(), req, []quarry.Key{{"w2"}, {"w1"}, {"w2"}}, t1)
	require.NoError(t, err)
	assert.Equal(t, []quarry.Key{{"w2"}, {"w1"}}, plan.Keys)
	require.NotNil(t, plan.Rows)
	assert.Contains(t, plan.Rows.SQL, `FROM "widgets"`)
	assert.Contains(t, plan.Rows.SQL, `"widgets"."tenant_id" = `)
	assert.Contains(t, plan.Rows.SQL, `"widgets"."deleted_at" IS NULL`)
	assert.Equal(t, []string{"tags"}, plan.Include)
	includes, err := quarryplan.IncludeQueries(r.Table(), plan, plan.Keys)
	require.NoError(t, err)
	require.Len(t, includes, 1)
	assert.Equal(t, "tags", includes[0].Field)

	described := plan.Describe()
	assert.Equal(t, quarry.OperationGet, described.Operation)
	assert.Equal(t, []observe.StageName{observe.StagePage, observe.StageInclude}, []observe.StageName{described.Stages[0].Name, described.Stages[1].Name})
	assert.NotContains(t, strings.Join(described.Stages[0].Params, ","), "w1", "a parameter is described by its type")

	none, err := quarryplan.Get(r.Table(), nil, nil, t1)
	require.NoError(t, err)
	assert.Nil(t, none.Rows, "no keys read nothing")
	assert.Empty(t, none.Describe().Stages)

	_, err = quarryplan.Get(r.Table(), nil, []quarry.Key{{"a"}, {"b"}, {"c"}, {"d"}}, t1)
	require.ErrorIs(t, err, quarry.ErrTooManyRows, "more keys than the maximum page size")
	_, err = quarryplan.Get(r.Table(), nil, []quarry.Key{{"w1", "w2"}}, t1)
	require.ErrorIs(t, err, quarry.ErrKeyInvalid)
	_, err = quarryplan.Get(r.Table(), nil, []quarry.Key{{"w1"}}, quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrTenantRequired)

	locked, err := quarryplan.Get(fixture.WidgetsOn(t, fixture.OnPostgres).Table(), nil, []quarry.Key{{"w1"}}, t1, quarry.ForUpdate())
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(locked.Rows.SQL, " FOR UPDATE"), "a locking get's rows are locked: %s", locked.Rows.SQL)
}

// An existence check's plan selects the key's columns alone, under the
// floor a get's does, and includes nothing.
func TestPlanExists_SelectsTheKeyAlone(t *testing.T) {
	r := fixture.Widgets(t)
	plan, err := quarryplan.Exists(r.Table(), quarry.Key{"w1"}, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	require.NotNil(t, plan.Rows)
	assert.True(t, strings.HasPrefix(plan.Rows.SQL, `SELECT "widgets"."id" FROM "widgets" WHERE `), plan.Rows.SQL)
	assert.Empty(t, plan.Include)
	assert.Equal(t, []quarry.Key{{"w1"}}, plan.Keys)
	described := plan.Describe()
	assert.Equal(t, observe.OperationExists, described.Operation)
	require.Len(t, described.Stages, 1)
	assert.Equal(t, observe.StagePage, described.Stages[0].Name)
}

// IncludeQueries refuses a get plan another resource built, and a nil
// one, as it refuses a list plan, and no plan at all.
func TestIncludeQueries_RefusesAnotherResourcesGetPlan(t *testing.T) {
	r := fixture.Widgets(t)
	other, err := quarry.New[fixture.Widget](fixture.OnSQLite, "other_widgets", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	plan, err := quarryplan.Get(other.Table(), nil, []quarry.Key{{"w1"}}, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	_, err = quarryplan.IncludeQueries(r.Table(), plan, []quarry.Key{{"w1"}})
	require.ErrorContains(t, err, `get plan built for "other_widgets"`)
	var none *quarryplan.GetPlan
	_, err = quarryplan.IncludeQueries(r.Table(), none, []quarry.Key{{"w1"}})
	require.ErrorContains(t, err, "nil get plan")
	var list *quarryplan.ListPlan
	_, err = quarryplan.IncludeQueries(r.Table(), list, []quarry.Key{{"w1"}})
	require.ErrorContains(t, err, "nil list plan")
	_, err = quarryplan.IncludeQueries(r.Table(), nil, []quarry.Key{{"w1"}})
	require.ErrorContains(t, err, "nil plan")
}
