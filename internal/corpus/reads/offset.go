//go:build integration

package reads

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// A resource that offers offset paging skips rows of the list its scope
// admits, under every read of it: the page, its includes, facets and total, a
// partial read, an expansion and the typed query's walk.
func offsetLists(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runOffsetLists)
}

func runOffsetLists(t *testing.T, b kit.SQLBackend) {
	p, _ := loadWidgets(t, b)
	r, err := newWidgets(p, quarry.OffsetPaging(10))
	require.NoError(t, err)
	tenant := quarry.Scope{Tenant: "t1"}
	parse := func(t *testing.T, query string) *quarry.ListRequest {
		t.Helper()
		values, err := url.ParseQuery(query)
		require.NoError(t, err)
		req, err := r.Table().ParseList(values)
		require.NoError(t, err)
		return req
	}

	t.Run("the page, its includes, facets and total", func(t *testing.T) {
		req := parse(t, "sort=rank&offset=1&page_size=2&include=tags&include_total=exact&facets=name")
		page := kit.ListPage(t, r, req, tenant)
		assert.Equal(t, []string{"w2", "w3"}, quarrytest.ItemIDs(page.Items, widgetID))
		assert.True(t, page.PageInfo.HasPrevPage)
		assert.True(t, page.PageInfo.HasNextPage)
		require.NotNil(t, page.PageInfo.TotalCount)
		assert.Equal(t, int64(4), *page.PageInfo.TotalCount, "the total counts the rows skipped")
		assert.ElementsMatch(t, []string{"red"}, page.Relations["tags"]["w2"])
		assert.Equal(t, []filter.FacetBucket{{Key: "beta", Count: 2}, {Key: "alpha", Count: 1}, {Key: "gamma", Count: 1}}, page.Facets["name"])
	})

	t.Run("the rows the scope admits are the rows skipped", func(t *testing.T) {
		for name, tc := range map[string]struct {
			scope quarry.Scope
			query string
			want  []string
		}{
			"a policy": {quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{
				Constraints: []*filter.PolicyConstraint{{Field: "id", Operator: filter.OpNe, Value: "w2"}},
			}}, "sort=rank&offset=1", []string{"w3", "w5"}},
			"deleted rows":   {quarry.Scope{Tenant: "t1", IncludeDeleted: true}, "sort=rank&offset=3", []string{"w4", "w5"}},
			"another tenant": {quarry.Scope{Tenant: "t2"}, "offset=1", nil},
			"past the end":   {tenant, "offset=10", nil},
		} {
			t.Run(name, func(t *testing.T) {
				page := kit.ListPage(t, r, parse(t, tc.query), tc.scope)
				assert.Equal(t, tc.want, quarrytest.ItemIDs(page.Items, widgetID))
				if len(tc.want) == 0 {
					assert.Equal(t, filter.PageInfo{}, page.PageInfo, "a page past the last row goes neither way")
				}
			})
		}
	})

	t.Run("a partial read", func(t *testing.T) {
		page, err := r.ListPartial(t.Context(), parse(t, "sort=rank&offset=2&page_size=2&fields=name"), tenant)
		require.NoError(t, err)
		data, err := json.Marshal(page.Items)
		require.NoError(t, err)
		assert.JSONEq(t, `[{"name":"gamma"},{"name":"beta"}]`, string(data))
		assert.True(t, page.PageInfo.HasPrevPage)
	})

	t.Run("the typed query", func(t *testing.T) {
		q := r.Query().OrderBy(client.NewSortKey[pagedWidget]("rank").Asc()).Offset(1).Take(2)
		page, err := q.Page(t.Context(), tenant)
		require.NoError(t, err)
		assert.Equal(t, []string{"w2", "w3"}, quarrytest.ItemIDs(page.Items, widgetID))
		total, err := q.Count(t.Context(), tenant)
		require.NoError(t, err)
		assert.Equal(t, quarry.RowCount{N: 4}, total)
		var walked []pagedWidget
		for row, err := range q.All(t.Context(), tenant) {
			require.NoError(t, err)
			walked = append(walked, row)
		}
		assert.Equal(t, []string{"w2", "w3", "w5"}, quarrytest.ItemIDs(walked, widgetID), "the walk skips once")
		beta := r.Query().Where(client.NewSortableText[pagedWidget]("name").Eq("beta")).Offset(1)
		_, err = r.Delete(t.Context(), quarry.Matching(beta), tenant)
		require.ErrorContains(t, err, "cannot specify a page size, cursor or offset", "a write would reach the skipped rows")
	})

	t.Run("an expansion", func(t *testing.T) {
		runOffsetExpansion(t, b)
	})
}

// offsetRow and offsetTag are the widget tables with the tags relation
// expandable.
type offsetRow struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
}

type offsetTag struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
}

// runOffsetExpansion reads the related rows of the page an offset names, and
// of no row it skips: blue is w1's alone.
func runOffsetExpansion(t *testing.T, b kit.SQLBackend) {
	p, db := loadWidgets(t, b)
	b.Load(t, db, kit.SQLTable{Name: "tags", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id"), kit.Column[string]("tenant_id")}},
		[][]any{{"red", "t1"}, {"blue", "t1"}})
	widgets := quarry.MustDefine[offsetRow]("widgets", quarry.TenantColumn("tenant_id"), quarry.OffsetPaging(0))
	tags := quarry.MustDefine[offsetTag]("tags", quarry.TenantColumn("tenant_id"))
	junction := quarry.Junction{Table: "widget_tags", Source: []string{"widget_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model := quarry.MustModel(quarry.Related(widgets, "tags", quarry.ManyToMany(tags, junction, quarry.Indexed(), quarry.Includable(), quarry.Expandable())))
	r := quarry.Of(quarrytest.BindModel(t, model, p), widgets)

	req, err := r.Table().ParseList(url.Values{"offset": {"1"}, "page_size": {"2"}, "expand": {"tags"}})
	require.NoError(t, err)
	page, err := r.List(t.Context(), req, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	assert.Equal(t, []string{"w2", "w3"}, quarrytest.ItemIDs(page.Items, func(w offsetRow) string { return w.ID }))
	kit.AssertExpanded(t, map[string]string{"tags": `{"red":{"id":"red","tenant_id":"t1"}}`}, kit.EncodedExpansion(t, page))
}
