//go:build unit

package quarryplan_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryplan"
)

// tenantOne is the scope every plan here is built under.
var tenantOne = quarry.Scope{Tenant: "t1"} //nolint:gochecknoglobals // one scope, which every test builds under

// marked is a statement whose one parameter, a bool, no build here binds,
// so a stage describing it is the edited field's.
func marked() *quarryplan.Statement {
	statement := &quarryplan.Statement{SQL: "SELECT 1", Args: []any{true}}
	return statement
}

// stage is d's stage named name, and whether d has one.
func stage(d quarryplan.Description, name observe.StageName) (observe.StageDescription, bool) {
	for _, s := range d.Stages {
		if s.Name == name {
			return s, true
		}
	}
	return observe.StageDescription{}, false
}

// stageNames are d's stages' names, in order.
func stageNames(d quarryplan.Description) []observe.StageName {
	names := make([]observe.StageName, 0, len(d.Stages))
	for _, s := range d.Stages {
		names = append(names, s.Name)
	}
	return names
}

// issues is a resource whose rows a patch writes, which the widgets'
// are not.
func issues(t *testing.T) *quarry.Resource[fixture.Issue] {
	t.Helper()
	r, err := quarry.MustDefine[fixture.Issue]("issues", fixture.IssueOptions()...).Bind(fixture.OnSQLite)
	require.NoError(t, err)
	return r
}

// widgetList is a list of the widgets, two to a page, with the tags
// included and the total counted.
func widgetList(t *testing.T, widgets *quarry.Resource[fixture.Widget]) *quarryplan.ListPlan {
	t.Helper()
	req, err := widgets.Table().ParseList(url.Values{"include": {"tags"}, "include_total": {"exact"}})
	require.NoError(t, err)
	plan, err := quarryplan.List(widgets.Table(), req, tenantOne)
	require.NoError(t, err)
	return plan
}

// A list plan's exported fields are the plan the engine reads back: an edit
// to one reaches Page, IncludeQueries and Describe as a build's value does,
// and the state the fields do not carry stays the build's.
func TestListPlan_EditsReachTheEngine(t *testing.T) {
	widgets := fixture.Widgets(t)
	rows := []fixture.Widget{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	keys := []quarry.Key{{"a"}, {"b"}}

	t.Run("Limit", func(t *testing.T) {
		plan := widgetList(t, widgets)
		require.Equal(t, 2, plan.Limit)
		built, err := quarryplan.Page(widgets, rows, plan)
		require.NoError(t, err)
		assert.Len(t, built.Items, 2)

		plan.Limit = 1
		edited, err := quarryplan.Page(widgets, rows, plan)
		require.NoError(t, err)
		require.Len(t, edited.Items, 1)
		assert.Equal(t, "a", edited.Items[0].ID)
		assert.True(t, edited.PageInfo.HasNextPage)
	})

	t.Run("Include", func(t *testing.T) {
		plan := widgetList(t, widgets)
		queries, err := quarryplan.IncludeQueries(widgets.Table(), plan, keys)
		require.NoError(t, err)
		require.Len(t, queries, 1)
		assert.Equal(t, "tags", queries[0].Field)

		plan.Include = nil
		queries, err = quarryplan.IncludeQueries(widgets.Table(), plan, keys)
		require.NoError(t, err)
		assert.Empty(t, queries)
		_, included := stage(plan.Describe(), observe.StageInclude)
		assert.False(t, included, "an include the plan no longer names is not described")
	})

	t.Run("NoRows and Count", func(t *testing.T) {
		plan := widgetList(t, widgets)
		assert.Equal(t, []observe.StageName{observe.StagePage, observe.StageCount, observe.StageInclude}, stageNames(plan.Describe()))

		plan.NoRows = true
		plan.Count = marked()
		described := plan.Describe()
		assert.Equal(t, []observe.StageName{observe.StageCount, observe.StageInclude}, stageNames(described))
		count, _ := stage(described, observe.StageCount)
		assert.Equal(t, []string{"bool"}, count.Params)
		assert.Equal(t, observe.OperationList, described.Operation, "the operation is the build's")
		assert.Equal(t, "widgets", described.Table, "the table is the build's")
	})

	t.Run("a plan made by hand", func(t *testing.T) {
		_, err := quarryplan.Page(widgets, rows, &quarryplan.ListPlan{Limit: 1})
		require.ErrorContains(t, err, `quarry: widgets: list plan built for ""`)
		_, err = quarryplan.IncludeQueries(widgets.Table(), &quarryplan.ListPlan{Include: []string{"tags"}}, keys)
		require.ErrorContains(t, err, `quarry: widgets: list plan built for ""`)
	})
}

// A get plan's Include and Rows are what the engine reads back.
func TestGetPlan_EditsReachTheEngine(t *testing.T) {
	widgets := fixture.Widgets(t)
	req, err := widgets.Table().ParseGet(url.Values{"include": {"tags"}})
	require.NoError(t, err)
	keys := []quarry.Key{{"a"}}
	plan, err := quarryplan.Get(widgets.Table(), req, keys, tenantOne)
	require.NoError(t, err)
	queries, err := quarryplan.IncludeQueries(widgets.Table(), plan, keys)
	require.NoError(t, err)
	require.Len(t, queries, 1)

	plan.Include = nil
	plan.Rows = marked()
	queries, err = quarryplan.IncludeQueries(widgets.Table(), plan, keys)
	require.NoError(t, err)
	assert.Empty(t, queries)
	described := plan.Describe()
	require.Equal(t, []observe.StageName{observe.StagePage}, stageNames(described))
	assert.Equal(t, []string{"bool"}, described.Stages[0].Params)
	assert.Equal(t, observe.OperationGet, described.Operation)
}

// An update plan's statements are what its description reads back, its
// compiled owner the build's.
func TestUpdatePlan_EditsReachTheEngine(t *testing.T) {
	r := issues(t)
	parsed, err := r.Table().ParseMergePatch([]byte(`{"title":"retitled"}`))
	require.NoError(t, err)
	plan, err := quarryplan.Update(r.Table(), parsed, quarry.ByID("a"), tenantOne)
	require.NoError(t, err)
	_, owned := stage(plan.Describe(), observe.StageOwner)
	require.True(t, owned)

	plan.Current = marked()
	plan.Lock = nil
	described := plan.Describe()
	names := stageNames(described)
	require.NotEmpty(t, names)
	assert.Equal(t, observe.StageCurrent, names[0])
	assert.Equal(t, []string{"bool"}, described.Stages[0].Params)
	assert.NotContains(t, names, observe.StageLock)
	assert.Contains(t, names, observe.StageOwner, "the owner is the build's")
}

// A soft delete's plan carries its update as Soft, converted both ways: an
// edit to Soft reaches the delete's description.
func TestDeletePlan_SoftEditsReachTheEngine(t *testing.T) {
	widgets := fixture.Widgets(t)
	plan, err := quarryplan.Delete(widgets.Table(), quarry.ByID("a"), tenantOne)
	require.NoError(t, err)
	require.NotNil(t, plan.Soft, "the widgets delete softly")
	assert.Equal(t, observe.OperationDelete, plan.Describe().Operation)

	plan.Soft.Current = marked()
	described := plan.Describe()
	require.NotEmpty(t, described.Stages)
	assert.Equal(t, observe.StageCurrent, described.Stages[0].Name)
	assert.Equal(t, []string{"bool"}, described.Stages[0].Params)
	assert.Equal(t, observe.OperationDelete, described.Operation, "the operation is the build's")
}

// A create's and a batch's chunks are what their descriptions read back.
func TestChunkedPlans_EditsReachTheEngine(t *testing.T) {
	widgets := fixture.Widgets(t)

	t.Run("create", func(t *testing.T) {
		row, err := widgets.ServerCreate(fixture.Widget{ID: "a", Name: "one"})
		require.NoError(t, err)
		plan, err := quarryplan.Create(t.Context(), widgets.Table(), []*quarry.CreateRequest{row}, tenantOne)
		require.NoError(t, err)
		require.Len(t, plan.Inserts, 1)
		inserted := plan.Inserts[0]
		inserted.Args = []any{true}
		plan.Inserts = append(plan.Inserts, inserted)

		described := plan.Describe()
		require.GreaterOrEqual(t, len(described.Stages), 2)
		assert.Equal(t, observe.StageInsert, described.Stages[0].Name)
		assert.Equal(t, observe.StageInsert, described.Stages[1].Name)
		assert.Equal(t, []string{"bool"}, described.Stages[1].Params)
	})

	t.Run("batch", func(t *testing.T) {
		r := issues(t)
		parsed, err := r.Table().ParseMergePatch([]byte(`{"title":"retitled"}`))
		require.NoError(t, err)
		plan, err := quarryplan.UpdateBatch(r.Table(), []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: parsed}}, tenantOne)
		require.NoError(t, err)
		require.Len(t, plan.Chunks, 1)

		plan.Chunks[0].Current = *marked()
		plan.Chunks[0].Owner = nil
		described := plan.Describe()
		require.Equal(t, []observe.StageName{observe.StageCurrent}, stageNames(described))
		assert.Equal(t, []string{"bool"}, described.Stages[0].Params)
		assert.Equal(t, observe.OperationUpdateBatch, described.Operation)
	})
}
