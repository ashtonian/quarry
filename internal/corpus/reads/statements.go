//go:build integration

package reads

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// queryStatementScansItsRows: a statement of the application's own,
// selecting the resource's columns, reads its rows through the resource's
// row contract.
func queryStatementScansItsRows(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		widgets, _ := widgetStore(t, b)
		statement := quarryplan.Statement{SQL: "SELECT " + quarrytest.JoinColumns(quarryplan.Columns(widgets)) + " FROM widgets WHERE id = 'w1'"}
		rows, err := quarryplan.QueryStatement(t.Context(), widgets, statement)
		require.NoError(t, err)
		assert.Equal(t, []string{"w1"}, quarrytest.ItemIDs(rows, widgetID))
	})
}

// sqlBuildersCompileEveryVerb: every SQL builder compiles for the caller
// to run: a list, its facets and includes and the list's query, which
// page the list's rows read by hand, then a create, an update, a batch, a
// get, an existence check, a count and a replace.
func sqlBuildersCompileEveryVerb(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		widgets, _ := widgetStore(t, b)
		quarrytest.Checked(t, widgets.Provider())
		scope := quarry.Scope{Tenant: "t1"}
		req, err := widgets.ParseList(url.Values{filter.ParamInclude: {"tags"}})
		require.NoError(t, err)
		plan, err := quarryplan.List(widgets, req, scope)
		require.NoError(t, err, "quarryplan.List")
		items := quarrytest.ResourceRows(t, widgets, plan.Page)
		pointers := make([]*pagedWidget, len(items))
		for i := range items {
			pointers[i] = &items[i]
		}
		facets, err := widgets.ParseFacets(url.Values{filter.ParamFacets: {"name"}})
		require.NoError(t, err)
		_, err = quarryplan.Facets(widgets, facets, scope)
		require.NoError(t, err, "quarryplan.Facets")
		_, err = quarryplan.IncludeQueries(widgets, plan, []quarry.Key{{"w1"}})
		require.NoError(t, err, "IncludeQueries")
		_, err = quarryplan.Page(widgets, items, plan)
		require.NoError(t, err, "Page")
		_, err = quarryplan.PagePointers(widgets, pointers, plan)
		require.NoError(t, err, "PagePointers")
		_, err = quarryplan.ListQuery(widgets)
		require.NoError(t, err, "ListQuery")

		provider, _ := kit.LoadGadgets(t, b)
		gadgets := quarrytest.Gadgets(t, provider)
		quarrytest.Checked(t, provider)
		rename, err := gadgets.ParseMergePatch([]byte(`{"name":"x"}`))
		require.NoError(t, err)
		_, err = quarryplan.Create(t.Context(), gadgets, kit.Batch(t, gadgets, `[{"id":"g9","name":"x"}]`), scope)
		require.NoError(t, err, "quarryplan.Create")
		_, err = quarryplan.Update(gadgets, rename, quarry.ByID("g1"), scope)
		require.NoError(t, err, "quarryplan.Update")
		_, err = quarryplan.UpdateBatch(gadgets, []quarry.RowUpdate{{Key: quarry.Key{"g1"}, Patch: rename}}, scope)
		require.NoError(t, err, "quarryplan.UpdateBatch")
		_, err = quarryplan.Get(gadgets, nil, []quarry.Key{{"g1"}}, scope)
		require.NoError(t, err, "quarryplan.Get")
		_, err = quarryplan.Exists(gadgets, quarry.Key{"g1"}, scope)
		require.NoError(t, err, "quarryplan.Exists")
		_, err = quarryplan.Count(gadgets, nil, scope)
		require.NoError(t, err, "quarryplan.Count")
		renamed, err := gadgets.ParseReplace([]byte(`{"name":"x","rank":1}`))
		require.NoError(t, err)
		_, err = quarryplan.Replace(t.Context(), gadgets, renamed, quarry.Key{"g1"}, scope)
		require.NoError(t, err, "quarryplan.Replace")
	})
}
