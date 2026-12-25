//go:build integration

package kit

import (
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// StockTable is stock_items, keyed by (warehouse_id, sku).
func StockTable() SQLTable {
	table := SQLTable{Name: "stock_items", Key: []string{"warehouse_id", "sku"}, Columns: []SQLColumn{
		Column[string]("warehouse_id").Required(), Column[string]("sku").Required(), Column[int64]("qty").Required(),
	}}
	return table
}

// RunKeyWalk stores values, ascending in the key's order, in table, keyed
// by key, the i-th named i and stored last to first so no order is the
// insertion order, and walks the resource T keyed by it in key order
// (ListWalk.Check), each row named by id: the walk meets the rows in the
// order values lists them.
func RunKeyWalk[T, K any](t *testing.T, b SQLBackend, p *quarry.Provider, db *sql.DB, table string, key SQLColumn, values []K, id func(T) int64) {
	t.Helper()
	rows := make([][]any, len(values))
	for i := range values {
		at := len(values) - 1 - i
		rows[i] = []any{values[at], int64(at)}
	}
	b.Load(t, db, SQLTable{Name: table, Key: []string{"key"}, Columns: []SQLColumn{key.Required(), Column[int64]("n").Required()}}, rows)

	want := make([]int64, len(values))
	for i := range want {
		want[i] = int64(i)
	}
	res := quarry.MustNew[T](p, table, quarry.PrimaryKey("key"), quarry.PageSize(1, len(values)))
	w := ResourceWalk(res, id)
	w.Check(t, "", want)
}

// WalkPage is the page size walks take: small enough that every fixture
// order crosses several pages.
const WalkPage = 2

// Walker lists a resource's rows on its provider; id names a row.
type Walker[T any] struct {
	Resource *quarry.Resource[T]
	ID       func(T) string
}

// WalkOrders pages through w's rows by every sort in orders, WalkPage rows
// at a time, forwards and then backwards from the last page's start
// cursor; both walks must give the order (row ids) the sort promises.
func WalkOrders[T any](t *testing.T, w Walker[T], orders map[string]string) {
	t.Helper()
	for sortParam, want := range orders {
		t.Run("sort="+sortParam, func(t *testing.T) {
			forward, lastStart := w.Walk(t, sortParam, "", false)
			assert.Equal(t, want, forward, "forward walk")
			last := len(forward) % WalkPage
			if last == 0 {
				last = WalkPage
			}
			backward, _ := w.Walk(t, sortParam, lastStart, true)
			assert.Equal(t, want, backward+forward[len(forward)-last:], "backward walk")
		})
	}
}

func (w Walker[T]) Walk(t *testing.T, sortParam, cursor string, backward bool) (string, string) {
	t.Helper()
	var pages []string
	var lastStart string
	for n := 0; ; n++ {
		require.Less(t, n, 20, "walk did not terminate")
		q := url.Values{"sort": {sortParam}, "page_size": {strconv.Itoa(WalkPage)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		req, err := w.Resource.Table().ParseList(q)
		require.NoError(t, err)
		page := ListPage(t, w.Resource, req, quarry.Scope{})
		var ids strings.Builder
		for _, it := range page.Items {
			ids.WriteString(w.ID(it))
		}
		pages = append(pages, ids.String())
		lastStart = string(page.PageInfo.StartCursor)
		if backward {
			if !page.PageInfo.HasPrevPage {
				break
			}
			cursor = string(page.PageInfo.StartCursor)
		} else {
			if !page.PageInfo.HasNextPage {
				break
			}
			cursor = string(page.PageInfo.EndCursor)
		}
	}
	out := ""
	if backward {
		for _, page := range slices.Backward(pages) {
			out += page
		}
		return out, lastStart
	}
	for _, s := range pages {
		out += s
	}
	return out, lastStart
}

type WalkItem struct {
	ID   int64  `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,sort"`
}

type StockItem struct {
	WarehouseID string `json:"warehouse_id" db:"warehouse_id" quarry:"filter,sort"`
	SKU         string `json:"sku"          db:"sku"          quarry:"filter,sort"`
	Qty         int64  `json:"qty"          db:"qty"          quarry:"filter,sort"`
}

// MintCursor is the cursor of a token holding fields.
func MintCursor(t *testing.T, reverse bool, fields ...filter.CursorField) string {
	t.Helper()
	cursor, err := filter.EncodeCursor(&filter.PageToken{Fields: fields, Reverse: reverse})
	require.NoError(t, err)
	return cursor
}

// RequireParseCode requires err to be a *quarryerr.Error of code.
func RequireParseCode(t *testing.T, err error, code quarryerr.Code) {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v is no Error", err)
	require.Equal(t, code.String(), pe.Code, "%v", err)
}

// ListWalk pages through a list's rows: page lists the page of at most
// limit rows by sort after cursor (from the start without one), and id
// names a row.
type ListWalk[T any] struct {
	Page func(t *testing.T, sort string, limit int, cursor string) *filter.Page[T]
	// From lists the page that skips offset rows; nil for a walk whose list
	// takes no offset.
	From func(t *testing.T, sort string, limit, offset int) *filter.Page[T]
	ID   func(T) int64
}

// ResourceWalk walks the pages res lists, as its provider lists them. res's
// largest page must hold as many rows as a walk's.
func ResourceWalk[T any](res *quarry.Resource[T], id func(T) int64) ListWalk[T] {
	page := func(t *testing.T, sort string, limit int, cursor string) *filter.Page[T] {
		t.Helper()
		req, err := res.Table().ParseListInput(quarry.ListInput{Sort: sort, PageSize: limit, Cursor: cursor})
		require.NoError(t, err)
		page := ListPage(t, res, req, quarry.Scope{})
		return page
	}
	walk := ListWalk[T]{Page: page, ID: id}
	return walk
}

// Check walks the list by sort at every page size, forwards from the first
// page and backwards from the last page's start cursor, and holds every
// walk to want, the ids in the order the sort gives: no row is repeated or
// skipped.
func (w ListWalk[T]) Check(t *testing.T, sort string, want []int64) {
	t.Helper()
	for limit := 1; limit <= len(want); limit++ {
		forward, lastStart := w.Walk(t, sort, limit, "", false, len(want))
		assert.Equal(t, want, forward, "sort=%s, %d a page, forwards", sort, limit)

		// The rows before the last page, walked back from its start
		// cursor, then the last page, are the forward walk. A single page
		// has no start cursor: nothing is before it.
		last := len(want) % limit
		if last == 0 {
			last = limit
		}
		var backward []int64
		if lastStart != "" {
			backward, _ = w.Walk(t, sort, limit, lastStart, true, len(want))
		}
		assert.Equal(t, want, append(backward, want[len(want)-last:]...), "sort=%s, %d a page, backwards", sort, limit)
	}
	if w.From != nil {
		w.offsets(t, sort, want)
	}
}

// offsets starts a walk at every offset, two rows a page, and holds the page
// there, the walk on from its end cursor and the walk back from its start
// cursor to want.
func (w ListWalk[T]) offsets(t *testing.T, sort string, want []int64) {
	t.Helper()
	const limit = 2
	for offset := 1; offset <= len(want); offset++ {
		page := w.From(t, sort, limit, offset)
		end := min(offset+limit, len(want))
		assert.Equal(t, want[offset:end], w.ids(page.Items), "sort=%s, offset %d", sort, offset)
		assert.Equal(t, offset < len(want), page.PageInfo.HasPrevPage, "sort=%s, offset %d", sort, offset)
		assert.Equal(t, end < len(want), page.PageInfo.HasNextPage, "sort=%s, offset %d", sort, offset)
		if page.PageInfo.HasNextPage {
			after, _ := w.Walk(t, sort, limit, string(page.PageInfo.EndCursor), false, len(want))
			assert.Equal(t, want[end:], after, "sort=%s, on from offset %d", sort, offset)
		}
		if page.PageInfo.HasPrevPage {
			before, _ := w.Walk(t, sort, limit, string(page.PageInfo.StartCursor), true, len(want))
			assert.Equal(t, want[:offset], before, "sort=%s, back from offset %d", sort, offset)
		}
	}
}

func (w ListWalk[T]) ids(rows []T) []int64 {
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = w.ID(r)
	}
	return ids
}

// Walk pages from cursor, following end cursors forwards or start cursors
// backwards, and returns the ids in presentation order and, forwards, the
// last page's start cursor. A walk of more pages than rows does not end.
func (w ListWalk[T]) Walk(t *testing.T, sort string, limit int, cursor string, backward bool, rows int) ([]int64, string) {
	t.Helper()
	var pages [][]int64
	var lastStart string
	for n := 0; ; n++ {
		require.LessOrEqual(t, n, rows, "sort=%s, %d a page: the walk does not end, pages %v", sort, limit, pages)
		page := w.Page(t, sort, limit, cursor)
		ids := w.ids(page.Items)
		pages = append(pages, ids)
		lastStart = string(page.PageInfo.StartCursor)
		next, more := page.PageInfo.EndCursor, page.PageInfo.HasNextPage
		if backward {
			next, more = page.PageInfo.StartCursor, page.PageInfo.HasPrevPage
		}
		if !more {
			break
		}
		cursor = string(next)
	}
	if backward {
		slices.Reverse(pages)
	}
	concat := slices.Concat(pages...)
	return concat, lastStart
}

// Boundaries walks the list by sort forwards, limit rows a page, and holds
// each page's cursors to the rows they bound (holds): its start cursor,
// a backward one, to its first row, and its end cursor to its last.
func (w ListWalk[T]) Boundaries(t *testing.T, sort string, limit, rows int, holds func(t *testing.T, row T, token *filter.PageToken)) {
	t.Helper()
	cursor := ""
	for n := 0; ; n++ {
		require.LessOrEqual(t, n, rows, "sort=%s, %d a page: the walk does not end", sort, limit)
		page := w.Page(t, sort, limit, cursor)
		require.NotEmpty(t, page.Items, "sort=%s, %d a page", sort, limit)
		if page.PageInfo.HasPrevPage {
			token, err := filter.DecodeCursor(string(page.PageInfo.StartCursor))
			require.NoError(t, err)
			assert.True(t, token.Reverse, "sort=%s, %d a page: a start cursor seeks backwards", sort, limit)
			holds(t, page.Items[0], token)
		}
		if !page.PageInfo.HasNextPage {
			return
		}
		token, err := filter.DecodeCursor(string(page.PageInfo.EndCursor))
		require.NoError(t, err)
		assert.False(t, token.Reverse, "sort=%s, %d a page: an end cursor seeks forwards", sort, limit)
		holds(t, page.Items[len(page.Items)-1], token)
		cursor = string(page.PageInfo.EndCursor)
	}
}
