//go:build integration

package walks

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

type article struct {
	ID    int64           `json:"id"    db:"id"    quarry:"filter,sort"`
	Desk  string          `json:"desk"  db:"desk"`
	Title *string         `json:"title" db:"title" quarry:"filter,sort,patch"`
	A     decimal.Decimal `json:"a"     db:"a"     quarry:"filter,sort"`
	B     decimal.Decimal `json:"b"     db:"b"     quarry:"filter,sort"`
	C     decimal.Decimal `json:"c"     db:"c"     quarry:"filter,sort"`
	Meta  json.RawMessage `json:"meta"  db:"meta"  quarry:"filter"`
}

func articleID(a article) int64 { return a.ID }

// longText is text no cursor holds whole, which every other such text shares
// but for its end.
func longText(end string) string {
	text := strings.Repeat("m", 3100) + end
	return text
}

// openArticles loads the news desk's articles, whose titles, decimals and
// document members are longer than a cursor carries, and one of the sport
// desk's, and binds them with the path meta.name declared.
func openArticles(t *testing.T, b kit.SQLBackend) *quarry.Resource[article] {
	t.Helper()
	p, db := b.Open(t)
	digits := func(last string) string {
		text := "1" + strings.Repeat("9", 997) + last
		return text
	}
	meta := func(name string) string {
		text := fmt.Sprintf(`{"name":%q}`, name)
		return text
	}
	b.Load(t, db, kit.SQLTable{Name: "articles", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[int64]("id"), kit.Column[string]("desk"), kit.Column[*string]("title"),
		kit.Column[decimal.Decimal]("a"), kit.Column[decimal.Decimal]("b"), kit.Column[decimal.Decimal]("c"),
		kit.Column[json.RawMessage]("meta"),
	}}, [][]any{
		{int64(1), "news", "a", digits("1"), digits("1"), digits("1"), meta("a")},
		{int64(2), "news", longText("1"), digits("1"), digits("1"), digits("2"), meta(longText("1"))},
		{int64(3), "news", longText("2"), digits("1"), digits("2"), digits("1"), meta(longText("2"))},
		{int64(4), "news", longText("2"), digits("2"), digits("2"), digits("2"), meta(longText("2"))},
		{int64(5), "news", longText("3"), "-" + digits("2"), digits("2"), digits("3"), meta(longText("3"))},
		{int64(6), "news", "z", "7", "8", "9", meta("z")},
		{int64(7), "news", nil, "7", "8", "9", `{}`},
		{int64(20), "sport", longText("2"), "7", "8", "9", `{}`},
	})
	r, err := quarry.New[article](p, "articles", quarry.TenantColumn("desk"), quarry.PageSize(10, 10))
	require.NoError(t, err)
	view, err := r.WithPaths(filter.PathDecl{Path: "meta.name", Type: core.FieldTypeString, Sort: true})
	require.NoError(t, err)
	return view
}

func articlePage(t *testing.T, r *quarry.Resource[article], scope quarry.Scope, sort string, size int, cursor filter.Cursor) *filter.Page[article] {
	t.Helper()
	req, err := r.Table().ParseList(url.Values{"sort": {sort}, "page_size": {fmt.Sprint(size)}, "cursor": {string(cursor)}})
	require.NoError(t, err)
	page, err := r.List(t.Context(), req, scope)
	require.NoError(t, err)
	return page
}

// A list pages by cursor past rows whose sort values no cursor holds whole:
// the cursor names the row by its key, and the next page reads the values
// back from it.
func longSortValues(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("walks", func(t *testing.T) { runLongSortValueWalks(t, b) })
		t.Run("typed and partial reads", func(t *testing.T) { runLongSortValueReads(t, b) })
		t.Run("the edge row is gone", func(t *testing.T) { runLongSortValueGone(t, b) })
		t.Run("another tenant's row", func(t *testing.T) { runLongSortValueTenants(t, b) })
		t.Run("a plan reads nothing back", func(t *testing.T) { runLongSortValuePlans(t, b) })
	})
}

func runLongSortValueWalks(t *testing.T, b kit.SQLBackend) {
	r := openArticles(t, b)
	news := quarry.Scope{Tenant: "news"}
	for _, sort := range []string{"title", "-title", "title,-a", "a,b,c", "-a,b,-c", "c,title", "meta.name", "-meta.name"} {
		want := quarrytest.ItemIDs(articlePage(t, r, news, sort, 10, "").Items, articleID)
		require.Len(t, want, 7)
		for size := 1; size <= len(want); size++ {
			t.Run(fmt.Sprintf("sort=%s/size=%d", sort, size), func(t *testing.T) {
				page := articlePage(t, r, news, sort, size, "")
				forward := quarrytest.ItemIDs(page.Items, articleID)
				for page.PageInfo.HasNextPage && len(forward) <= len(want) {
					page = articlePage(t, r, news, sort, size, page.PageInfo.EndCursor)
					forward = append(forward, quarrytest.ItemIDs(page.Items, articleID)...)
				}
				assert.Equal(t, want, forward)

				backward := quarrytest.ItemIDs(page.Items, articleID)
				for page.PageInfo.HasPrevPage && len(backward) <= len(want) {
					page = articlePage(t, r, news, sort, size, page.PageInfo.StartCursor)
					backward = append(quarrytest.ItemIDs(page.Items, articleID), backward...)
				}
				assert.Equal(t, want, backward)
			})
		}
	}
}

func runLongSortValueReads(t *testing.T, b kit.SQLBackend) {
	r := openArticles(t, b)
	news := quarry.Scope{Tenant: "news"}
	title := client.NewSortKey[article]("title")
	var walked []article
	for row, err := range r.Query().OrderBy(title.Asc()).Take(2).All(t.Context(), news) {
		require.NoError(t, err)
		walked = append(walked, row)
	}
	assert.Equal(t, []int64{1, 2, 3, 4, 5, 6, 7}, quarrytest.ItemIDs(walked, articleID))

	first := articlePage(t, r, news, "title", 3, "")
	req, err := r.Table().ParseList(url.Values{"sort": {"title"}, "fields": {"id"}, "page_size": {"3"}, "cursor": {string(first.PageInfo.EndCursor)}})
	require.NoError(t, err)
	partial, err := r.ListPartial(t.Context(), req, news)
	require.NoError(t, err)
	data, err := json.Marshal(partial.Items)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"id":4},{"id":5},{"id":6}]`, string(data))

	count, err := r.Query().OrderBy(title.Asc()).After(first.PageInfo.EndCursor).Count(t.Context(), news)
	require.NoError(t, err)
	assert.Equal(t, int64(7), count.N, "a count is of the population, whatever page the request asks for")
}

// A cursor whose row was deleted or given another value since continues from
// the start of its value: no row the walk has yet to reach is passed over.
func runLongSortValueGone(t *testing.T, b kit.SQLBackend) {
	news := quarry.Scope{Tenant: "news"}
	remove := func(t *testing.T, r *quarry.Resource[article], id int64) {
		t.Helper()
		_, err := r.Delete(t.Context(), quarry.ByKey(quarry.Key{id}), news)
		require.NoError(t, err)
	}
	rename := func(t *testing.T, r *quarry.Resource[article], id int64) {
		t.Helper()
		parsed, err := r.Table().ParseMergePatch([]byte(`{"title":"` + longText("9") + `"}`))
		require.NoError(t, err)
		_, err = r.Update(t.Context(), parsed, quarry.ByKey(quarry.Key{id}), news)
		require.NoError(t, err)
	}
	for _, tt := range []struct {
		name, sort string
		size       int
		change     func(*testing.T, *quarry.Resource[article], int64)
		edge       int64
		rest       []int64
		repeated   []int64
	}{
		{"deleted, ascending", "title", 2, remove, 2, []int64{3, 4, 5, 6, 7}, nil},
		{"deleted, descending", "-title", 3, remove, 5, []int64{4, 3, 2, 1}, nil},
		{"deleted past rows that share its start", "title", 3, remove, 3, []int64{4, 5, 6, 7}, []int64{2}},
		{"given another value", "title", 2, rename, 2, []int64{3, 4, 5, 2, 6, 7}, nil},
		{"a number, which starts the walk again", "a,b,c", 5, remove, 2, []int64{3, 4}, []int64{5, 6, 7, 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := openArticles(t, b)
			page := articlePage(t, r, news, tt.sort, tt.size, "")
			require.Equal(t, tt.edge, page.Items[len(page.Items)-1].ID)
			tt.change(t, r, tt.edge)
			var seen []int64
			for range 10 {
				page = articlePage(t, r, news, tt.sort, 2, page.PageInfo.EndCursor)
				seen = append(seen, quarrytest.ItemIDs(page.Items, articleID)...)
				if !page.PageInfo.HasNextPage {
					break
				}
			}
			want := slices.Concat(tt.repeated, tt.rest)
			assert.Equal(t, want, seen)
		})
	}
}

// A cursor reads its row back under the caller's scope: one that names
// another tenant's row reads as one whose row is gone.
func runLongSortValueTenants(t *testing.T, b kit.SQLBackend) {
	r := openArticles(t, b)
	page := articlePage(t, r, quarry.Scope{Tenant: "news"}, "title", 3, "")
	require.Equal(t, int64(3), page.Items[2].ID)
	other := articlePage(t, r, quarry.Scope{Tenant: "sport"}, "title", 3, page.PageInfo.EndCursor)
	assert.Equal(t, []int64{20}, quarrytest.ItemIDs(other.Items, articleID))
}

func runLongSortValuePlans(t *testing.T, b kit.SQLBackend) {
	r := openArticles(t, b)
	news := quarry.Scope{Tenant: "news"}
	page := articlePage(t, r, news, "title", 3, "")
	req, err := r.Table().ParseList(url.Values{"sort": {"title"}, "page_size": {"3"}, "cursor": {string(page.PageInfo.EndCursor)}})
	require.NoError(t, err)
	_, err = quarryplan.List(r.Table(), req, news)
	kit.RequireParseCode(t, err, quarryerr.CodeInvalidCursor)

	req, err = r.Table().ParseList(url.Values{"sort": {"title"}, "page_size": {"3"}})
	require.NoError(t, err)
	plan, err := quarryplan.List(r.Table(), req, news)
	require.NoError(t, err)
	scanned := quarrytest.ResourceRows(t, r, plan.Page)
	_, err = quarryplan.Page(r, scanned, plan)
	kit.RequireParseCode(t, err, quarryerr.CodeCursorTooLarge)
}
