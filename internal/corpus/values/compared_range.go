//go:build integration

package values

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of a number compared with a column too narrow to hold it: no row
// holds it, so every read and write answers as for a value no row has, on
// every database.

// Integers no int4 column holds, which an int64 field takes.
const (
	pastInt4  = int64(9_999_999_999)
	underInt4 = -pastInt4
)

// comparedItem is a row of cw_items, whose number columns are int4, int2 and
// float4.
type comparedItem struct {
	ID         int64     `json:"id"          db:"id"          quarry:"filter,sort"`
	TenantID   int64     `json:"tenant_id"   db:"tenant_id"`
	Size       int64     `json:"size"        db:"size"        quarry:"filter,sort,patch"`
	Name       string    `json:"name"        db:"name"        quarry:"filter,patch"`
	Marks      []int64   `json:"marks"       db:"marks"       quarry:"filter"`
	Rank       *int64    `json:"rank"        db:"rank"        quarry:"filter" filter_ops:"eq,ne,in,lt,not_null"`
	Ages       []int64   `json:"ages"        db:"ages"        quarry:"filter"`
	Price      float64   `json:"price"       db:"price"       quarry:"filter,sort"`
	Prices     []float64 `json:"prices"    db:"prices"      quarry:"filter"`
	NameLength int64     `json:"name_length" db:"name_length" quarry:"filter,sort"`
	Groups     []int64   `json:"groups"      db:"-"           quarry:"filter,include,patch" relation:"cw_item_groups,item_id,group_id" indexed:"true"`
}

// comparedSlot is a row of cw_slots, of a key of two narrow columns.
type comparedSlot struct {
	Shelf int64  `json:"shelf" db:"shelf" quarry:"filter,sort"`
	Slot  int64  `json:"slot"  db:"slot"  quarry:"filter,sort"`
	Name  string `json:"name"  db:"name"  quarry:"patch"`
}

// comparedOwner is a row of cw_owners, whose key is wider than the column
// that names it in cw_owner_groups.
type comparedOwner struct {
	ID     int64   `json:"id"     db:"id" quarry:"filter,sort"`
	Groups []int64 `json:"groups" db:"-"  quarry:"filter,include" relation:"cw_owner_groups,owner_id,group_id"`
}

// comparedFixture is cw_items' three rows of tenant 1, cw_slots' two and
// cw_owners' two.
type comparedFixture struct {
	items  *quarry.Resource[comparedItem]
	slots  *quarry.Resource[comparedSlot]
	owners *quarry.Resource[comparedOwner]
	scope  quarry.Scope
}

func openCompared(t *testing.T, b kit.SQLBackend) comparedFixture {
	t.Helper()
	p, db := b.Open(t)
	integer := func(name, declared string) kit.SQLColumn {
		column := narrow(kit.Column[int64](name).Required(), declared)
		return column
	}
	b.Load(t, db, kit.SQLTable{Name: "cw_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		integer("id", "int4"), integer("tenant_id", "int4"), integer("size", "int2"), kit.Column[string]("name").Required(),
		narrow(kit.Column[[]int64]("marks"), "int4[]"), narrow(kit.Column[*int64]("rank"), "int4"),
		narrow(kit.Column[float64]("price").Required(), "float4"), narrow(kit.Column[[]float64]("prices"), "float4[]"),
	}}, [][]any{
		{int64(1), int64(1), int64(10), "ab", []int64{1, 2}, int64(1), 0.1, []float64{0.5}},
		{int64(2), int64(1), int64(20), "abc", []int64{2}, int64(2), 2.5, []float64{2.5}},
		{int64(3), int64(1), int64(20), "abcd", nil, nil, 0.0, nil},
	})
	b.Load(t, db, kit.SQLTable{Name: "cw_item_groups", Key: []string{"item_id", "group_id"}, Columns: []kit.SQLColumn{
		integer("item_id", "int4"), integer("group_id", "int4"),
	}}, [][]any{{int64(1), int64(7)}, {int64(1), int64(8)}, {int64(2), int64(7)}})
	b.Load(t, db, kit.SQLTable{Name: "cw_slots", Key: []string{"shelf", "slot"}, Columns: []kit.SQLColumn{
		integer("shelf", "int2"), integer("slot", "int4"), kit.Column[string]("name").Required(),
	}}, [][]any{{int64(1), int64(1), "a"}, {int64(1), int64(2), "b"}})
	b.Load(t, db, kit.SQLTable{Name: "cw_owners", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[int64]("id").Required()}},
		[][]any{{int64(1)}, {pastInt4}})
	b.Load(t, db, kit.SQLTable{Name: "cw_owner_groups", Key: []string{"owner_id", "group_id"}, Columns: []kit.SQLColumn{
		integer("owner_id", "int4"), integer("group_id", "int4"),
	}}, [][]any{{int64(1), int64(7)}})
	list := "ARRAY[rank]"
	if b.Engine == kit.SQLite {
		list = "json_array(rank)"
	}
	fixture := comparedFixture{
		items: quarry.MustNew[comparedItem](p, "cw_items", quarry.TenantColumn("tenant_id"),
			quarry.ReadExpr("name_length", quarry.SQL("length(name)")),
			quarry.ReadExpr("ages", quarry.SQL("CASE WHEN rank IS NOT NULL THEN "+list+" END"))),
		slots:  quarry.MustNew[comparedSlot](p, "cw_slots", quarry.PrimaryKey("shelf", "slot")),
		owners: quarry.MustNew[comparedOwner](p, "cw_owners"),
		scope:  quarry.Scope{Tenant: "1"},
	}
	require.NoError(t, p.Check(t.Context()))
	return fixture
}

// ids are the keys of the items req lists under scope, in order.
func (f comparedFixture) ids(t *testing.T, query url.Values, scope quarry.Scope) []int64 {
	t.Helper()
	req, err := f.items.Table().ParseList(query)
	require.NoError(t, err)
	page, err := f.items.List(t.Context(), req, scope)
	require.NoError(t, err, query)
	ids := []int64{}
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

// comparedRangeOfAFilter: a comparison with an integer the column cannot hold
// answers what it means of the rows there are.
func comparedRangeOfAFilter(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCompared(t, b)
		every, none := []int64{1, 2, 3}, []int64{}
		for _, field := range []string{"id", "size", "name_length"} {
			held := map[string]string{"id": "1", "size": "10", "name_length": "2"}[field]
			for _, tc := range []struct {
				condition string
				want      []int64
			}{
				{fmt.Sprintf(`{"$eq":%d}`, pastInt4), none},
				{fmt.Sprintf(`{"$ne":%d}`, pastInt4), every},
				{fmt.Sprintf(`{"$lt":%d}`, pastInt4), every},
				{fmt.Sprintf(`{"$lte":%d}`, pastInt4), every},
				{fmt.Sprintf(`{"$gt":%d}`, pastInt4), none},
				{fmt.Sprintf(`{"$gte":%d}`, pastInt4), none},
				{fmt.Sprintf(`{"$lt":%d}`, underInt4), none},
				{fmt.Sprintf(`{"$gt":%d}`, underInt4), every},
				{fmt.Sprintf(`{"$in":[%s,%d]}`, held, pastInt4), []int64{1}},
				{fmt.Sprintf(`{"$nin":[%s,%d]}`, held, pastInt4), []int64{2, 3}},
				{fmt.Sprintf(`{"$eq":%s}`, held), []int64{1}},
			} {
				query := url.Values{filter.ParamFilter: {`{"` + field + `":` + tc.condition + `}`}, filter.ParamSort: {"id"}}
				assert.Equal(t, tc.want, f.ids(t, query, f.scope), "%s %s", field, tc.condition)
			}
		}
		for _, tc := range []struct {
			filter string
			want   []int64
		}{
			{fmt.Sprintf(`{"marks":{"$contains":[%d]}}`, pastInt4), none},
			{fmt.Sprintf(`{"marks":{"$contains":[2,%d]}}`, pastInt4), none},
			{`{"marks":{"$contains":[2]}}`, []int64{1, 2}},
			// An item without marks is neither.
			{fmt.Sprintf(`{"$not":{"marks":{"$contains":[2,%d]}}}`, pastInt4), []int64{1, 2}},
			{fmt.Sprintf(`{"marks":{"$some":{"$eq":%d}}}`, pastInt4), none},
			{fmt.Sprintf(`{"marks":{"$some":{"$lt":%d}}}`, pastInt4), []int64{1, 2}},
			{fmt.Sprintf(`{"marks":{"$some":{"$in":[1,%d]}}}`, pastInt4), []int64{1}},
			{fmt.Sprintf(`{"id":{"$gt":%d}}`, math.MinInt64), every},
			{fmt.Sprintf(`{"rank":{"$eq":%d,"$not_null":true}}`, pastInt4), none},
			{fmt.Sprintf(`{"rank":{"$eq":%d,"$lt":5}}`, underInt4), none},
			{fmt.Sprintf(`{"rank":{"$in":[%d],"$not_null":true}}`, pastInt4), none},
			{fmt.Sprintf(`{"rank":{"$ne":%d}}`, pastInt4), []int64{1, 2}},
			// An item without a rank is neither.
			{fmt.Sprintf(`{"$not":{"rank":%d}}`, pastInt4), []int64{1, 2}},
			{fmt.Sprintf(`{"$not":{"rank":{"$in":[%d]}}}`, pastInt4), []int64{1, 2}},
			{fmt.Sprintf(`{"ages":{"$contains":[1,%d]}}`, pastInt4), none},
			{`{"ages":{"$contains":[1]}}`, []int64{1}},
			{fmt.Sprintf(`{"ages":{"$some":{"$eq":%d}}}`, pastInt4), none},
			{fmt.Sprintf(`{"ages":{"$some":{"$in":[1,%d]}}}`, pastInt4), []int64{1}},
			{fmt.Sprintf(`{"name_length":{"$lt":%d}}`, math.MaxInt64), every},
			{`{"price":0.1}`, []int64{1}},
			{`{"price":{"$ne":0.1}}`, []int64{2, 3}},
			{`{"price":{"$gt":0.1}}`, []int64{2}},
			{`{"price":{"$in":[0.1,1e300]}}`, []int64{1}},
			{`{"price":1e300}`, none},
			{`{"price":{"$lt":1e300}}`, every},
			{`{"price":{"$lte":-1e300}}`, none},
			{`{"price":1e-60}`, none},
			{`{"price":{"$gt":1e-60}}`, []int64{1, 2}},
			{`{"prices":{"$contains":[0.5]}}`, []int64{1}},
			{`{"prices":{"$contains":[0.5,1e300]}}`, none},
			{`{"prices":{"$some":{"$gt":1e300}}}`, none},
			{`{"prices":{"$some":{"$in":[0.5,1e300]}}}`, []int64{1}},
			{`{"prices":{"$none":{"$in":[0.5,1e300]}}}`, []int64{2, 3}},
			{fmt.Sprintf(`{"groups":%d}`, pastInt4), none},
			{fmt.Sprintf(`{"groups":{"$in":[8,%d]}}`, pastInt4), []int64{1}},
			{fmt.Sprintf(`{"groups":{"$nin":[8,%d]}}`, pastInt4), []int64{2, 3}},
		} {
			query := url.Values{filter.ParamFilter: {tc.filter}, filter.ParamSort: {"id"}}
			assert.Equal(t, tc.want, f.ids(t, query, f.scope), tc.filter)
		}
		assert.Empty(t, f.ids(t, url.Values{}, quarry.Scope{Tenant: strconv.FormatInt(pastInt4, 10)}), "a tenant no row is of")
	})
}

// comparedRangeOfACursor: a page starts at a boundary the sort's columns
// cannot hold, after or before every row, and walks from one they can.
func comparedRangeOfACursor(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCompared(t, b)
		at := func(name string, value any) filter.CursorField {
			field := filter.CursorField{Name: name, Value: value, Direction: filter.SortAsc}
			return field
		}
		for _, tc := range []struct {
			name string
			sort string
			from []filter.CursorField
			want []int64
		}{
			{"after a size no row has", "size", []filter.CursorField{at("size", pastInt4), at("id", int64(1))}, []int64{}},
			{"before every size", "size", []filter.CursorField{at("size", underInt4), at("id", int64(1))}, []int64{1, 2, 3}},
			{"after an id no row has, of a size two have", "size", []filter.CursorField{at("size", int64(20)), at("id", pastInt4)}, []int64{}},
			{"a computed key", "name_length", []filter.CursorField{at("name_length", underInt4), at("id", int64(1))}, []int64{1, 2, 3}},
			{"after a price no row has", "price", []filter.CursorField{at("price", 1e300), at("id", int64(1))}, []int64{}},
			{"of a row's price", "price", []filter.CursorField{at("price", 0.1), at("id", int64(1))}, []int64{2}},
			{"of a row", "size", []filter.CursorField{at("size", int64(20)), at("id", int64(2))}, []int64{3}},
		} {
			query := url.Values{filter.ParamSort: {tc.sort}, filter.ParamCursor: {kit.MintCursor(t, false, tc.from...)}}
			assert.Equal(t, tc.want, f.ids(t, query, f.scope), tc.name)
		}
	})
}

// comparedRangeOfAKey: a key its columns cannot hold is a key of no row, for a
// get and for every write by key.
func comparedRangeOfAKey(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCompared(t, b)
		ctx := t.Context()
		past := quarry.Key{pastInt4}
		_, err := f.items.Get(ctx, nil, past, f.scope)
		require.ErrorIs(t, err, quarry.ErrNotFound)
		many, err := f.items.GetMany(ctx, nil, []quarry.Key{{int64(1)}, past}, f.scope)
		require.NoError(t, err)
		require.Len(t, many.Found, 1)
		assert.Equal(t, []quarry.Key{past}, many.Missing)

		rename, err := f.items.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		updated, err := f.items.Update(ctx, rename, quarry.ByKey(past), f.scope)
		require.NoError(t, err)
		assert.Empty(t, updated.Changed)
		assert.Equal(t, []quarry.Key{past}, updated.Missing)
		_, err = f.items.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{int64(1)}, Patch: rename}, {Key: past, Patch: rename}}, f.scope)
		require.ErrorIs(t, err, quarry.ErrUpdateBatchTargets)
		_, err = f.items.Update(ctx, rename, quarry.ByKey(quarry.Key{int64(1)}), f.scope, quarry.Expect("size", pastInt4))
		kit.RequireParseCode(t, err, quarryerr.CodePreconditionFailed)
		deleted, err := f.items.Delete(ctx, quarry.ByKeys(past, quarry.Key{int64(3)}), f.scope)
		require.NoError(t, err)
		assert.Equal(t, []quarry.Key{past}, deleted.Missing)
		require.Len(t, deleted.Deleted, 1)

		regroup, err := f.items.Table().ParsePatch([]byte(fmt.Sprintf(`[{"op":"remove","path":"/groups","value":[%d]}]`, pastInt4)))
		require.NoError(t, err)
		_, err = f.items.Update(ctx, regroup, quarry.ByKey(quarry.Key{int64(1)}), f.scope)
		require.NoError(t, err, "a pair the table cannot hold is one it does not have")
		assert.Equal(t, []int64{1}, f.ids(t, url.Values{filter.ParamFilter: {`{"groups":8}`}}, f.scope))
	})
}

// comparedRangeOfAKeyOfSeveral: as comparedRangeOfAKey, of a key of several
// columns.
func comparedRangeOfAKeyOfSeveral(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCompared(t, b)
		ctx := t.Context()
		scope := quarry.Scope{}
		held, pastShelf, pastSlot := quarry.Key{int64(1), int64(1)}, quarry.Key{int64(40_000), int64(1)}, quarry.Key{int64(1), pastInt4}
		for _, key := range []quarry.Key{pastShelf, pastSlot} {
			_, err := f.slots.Get(ctx, nil, key, scope)
			require.ErrorIs(t, err, quarry.ErrNotFound)
		}
		many, err := f.slots.GetMany(ctx, nil, []quarry.Key{pastShelf, held, pastSlot}, scope)
		require.NoError(t, err)
		require.Len(t, many.Found, 1)
		assert.Equal(t, []quarry.Key{pastShelf, pastSlot}, many.Missing)
		deleted, err := f.slots.Delete(ctx, quarry.ByKeys(pastShelf, held, pastSlot), scope)
		require.NoError(t, err)
		require.Len(t, deleted.Deleted, 1)
		assert.Equal(t, []quarry.Key{pastShelf, pastSlot}, deleted.Missing)
	})
}

// comparedRangeOfAnOwner: an owner whose key the pairs' column cannot hold
// has no pairs.
func comparedRangeOfAnOwner(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCompared(t, b)
		req, err := f.owners.Table().ParseList(url.Values{filter.ParamInclude: {"groups"}, filter.ParamSort: {"id"}})
		require.NoError(t, err)
		page := kit.ListPage(t, f.owners, req, quarry.Scope{})
		require.Len(t, page.Items, 2)
		assert.Equal(t, map[string][]string{"1": {"7"}}, page.Relations["groups"])
	})
}
