//go:build integration

package writes

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// A delete whose condition reads the pairs it removes: a filter over a
// Writable many-to-many, or a scope policy that admits rows by a
// membership in its pair table.

type memberedItem struct {
	ID       string `json:"id"   db:"id"        quarry:"filter,sort"`
	TenantID string `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name"      quarry:"filter,sort,patch"`
	// Tags is computed: how many pairs the item holds.
	Tags int64 `json:"tag_count" db:"tag_count" quarry:"filter"`
}

type memberedTag struct {
	ID       string `json:"id" db:"id"        quarry:"filter,sort"`
	TenantID string `json:"-"  db:"tenant_id"`
}

// memberedFixture is a fresh database of dm_items d1 (tagged red and
// blue), d2 (tagged blue) and d3 of t1, related to dm_tags through
// dm_item_tags by a Writable many-to-many.
type memberedFixture struct {
	db    *sql.DB
	items *quarry.Resource[memberedItem]
}

func openMembered(t *testing.T, b kit.SQLBackend) memberedFixture {
	t.Helper()
	p, db := b.Open(t)
	b.Load(t, db, kit.SQLTable{Name: "dm_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(),
	}}, [][]any{{"d1", "t1", "one"}, {"d2", "t1", "two"}, {"d3", "t1", "three"}})
	b.Load(t, db, kit.SQLTable{Name: "dm_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(),
	}}, [][]any{{"red", "t1"}, {"blue", "t1"}})
	b.Load(t, db, kit.SQLTable{Name: "dm_item_tags", Key: []string{"item_id", "tag_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("item_id").Required(), kit.Column[string]("tag_id").Required(), kit.Column[string]("tenant_id").Required(),
	}}, [][]any{{"d1", "red", "t1"}, {"d1", "blue", "t1"}, {"d2", "blue", "t1"}})
	itemsDef := quarry.MustDefine[memberedItem]("dm_items", quarry.TenantColumn("tenant_id"),
		quarry.ReadExpr("tag_count", quarry.SQL("(SELECT count(*) FROM dm_item_tags pt WHERE pt.item_id = dm_items.id)")))
	tags := quarry.MustDefine[memberedTag]("dm_tags", quarry.TenantColumn("tenant_id"))
	junction := quarry.Junction{Table: "dm_item_tags", Source: []string{"item_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model, err := quarry.NewModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, junction, quarry.Indexed(), quarry.Writable())))
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, p)
	require.NoError(t, p.Check(t.Context()))
	f := memberedFixture{db: db, items: quarry.Of(bound, itemsDef)}
	return f
}

func memberedItemID(item memberedItem) string { return item.ID }

// ids are dm_items' rows' ids, sorted.
func (f memberedFixture) ids(t *testing.T, b kit.SQLBackend) []string {
	t.Helper()
	var ids []string
	for _, row := range b.TableRows(t, f.db, "dm_items", "id") {
		ids = append(ids, kit.ColumnText(t, row[0]))
	}
	slices.Sort(ids)
	return ids
}

// pairs are dm_item_tags' pairs as "item:tag", sorted.
func (f memberedFixture) pairs(t *testing.T, b kit.SQLBackend) []string {
	t.Helper()
	var pairs []string
	for _, row := range b.TableRows(t, f.db, "dm_item_tags", "item_id", "tag_id") {
		pairs = append(pairs, kit.ColumnText(t, row[0])+":"+kit.ColumnText(t, row[1]))
	}
	slices.Sort(pairs)
	return pairs
}

// onlyTheRed asserts d1, the item tagged red, and its two pairs are gone
// and nothing else is.
func (f memberedFixture) onlyTheRed(t *testing.T, b kit.SQLBackend) {
	t.Helper()
	assert.Equal(t, []string{"d2", "d3"}, f.ids(t, b))
	assert.Equal(t, []string{"d2:blue"}, f.pairs(t, b))
}

// redPolicies are the scopes of t1 whose policy admits the items tagged
// red, by a membership and by raw SQL over the pair table.
func redPolicies() map[string]quarry.Scope {
	member := &filter.PolicyConstraint{Field: "id", Member: &filter.Lookup{Table: "dm_item_tags", Project: "item_id", Where: filter.WhereEq("tag_id", "red")}}
	raw := &filter.PolicyConstraint{RawSQL: "EXISTS (SELECT 1 FROM dm_item_tags pt WHERE pt.item_id = dm_items.id AND pt.tag_id = $1)", RawArgs: []any{"red"}}
	scopes := map[string]quarry.Scope{
		"a membership policy": {Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{member}}},
		"a raw SQL policy":    {Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{raw}}},
	}
	return scopes
}

// deleteByAMembership: a delete whose filter, or whose scope's policy,
// reads the pairs it removes deletes the rows it selected with their pairs,
// and leaves every other row its pairs: which rows go is decided before the
// first pair does. The item and batch routes answer the same.
func deleteByAMembership(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a filter over the relation", func(t *testing.T) {
			f := openMembered(t, b)
			red := parsedFilter(t, f.items, map[string]any{"tags": map[string]any{"$some": map[string]any{"id": "red"}}})
			res, err := f.items.Delete(t.Context(), quarry.ByFilter(red), quarry.Scope{Tenant: "t1"})
			require.NoError(t, err)
			require.Equal(t, []string{"d1"}, quarrytest.ItemIDs(res.Deleted, memberedItemID))
			assert.Equal(t, int64(2), res.Deleted[0].Tags, "the row as it stood, its pairs counted")
			assert.Equal(t, int64(2), res.RelationRows)
			f.onlyTheRed(t, b)
		})
		t.Run("a filter over a computed column that counts the pairs", func(t *testing.T) {
			f := openMembered(t, b)
			paired := parsedFilter(t, f.items, map[string]any{"tag_count": 2})
			res, err := f.items.Delete(t.Context(), quarry.ByFilter(paired), quarry.Scope{Tenant: "t1"})
			require.NoError(t, err)
			assert.Equal(t, []string{"d1"}, quarrytest.ItemIDs(res.Deleted, memberedItemID))
			f.onlyTheRed(t, b)
		})
		t.Run("a filter no row matches", func(t *testing.T) {
			f := openMembered(t, b)
			none := parsedFilter(t, f.items, map[string]any{"name": "three", "tags": map[string]any{"$some": map[string]any{"id": "red"}}})
			res, err := f.items.Delete(t.Context(), quarry.ByFilter(none), quarry.Scope{Tenant: "t1"})
			require.NoError(t, err)
			assert.Empty(t, res.Deleted)
			assert.Zero(t, res.RelationRows)
			assert.Equal(t, []string{"d1:blue", "d1:red", "d2:blue"}, f.pairs(t, b), "a delete that removes no row removes no pair")
		})
		for name, scope := range redPolicies() {
			t.Run(name, func(t *testing.T) { deleteUnderARedPolicy(t, b, scope) })
		}
	})
}

// deleteUnderARedPolicy holds the deletes of d1 under scope, whose policy
// admits it alone by its pair to red.
func deleteUnderARedPolicy(t *testing.T, b kit.SQLBackend, scope quarry.Scope) {
	for _, tc := range []struct {
		name    string
		target  quarry.Target
		opts    []quarry.DeleteOption
		missing []string
	}{
		{"by key", quarry.ByID("d1"), nil, nil},
		{"by key, RequireAll", quarry.ByID("d1"), []quarry.DeleteOption{quarry.RequireAll()}, nil},
		{"by keys", quarry.ByIDs("d2", "d1"), nil, []string{"d2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := openMembered(t, b)
			res, err := f.items.Delete(t.Context(), tc.target, scope, tc.opts...)
			require.NoError(t, err)
			assert.Equal(t, []string{"d1"}, quarrytest.ItemIDs(res.Deleted, memberedItemID))
			assert.ElementsMatch(t, tc.missing, keyTexts(t, res.Missing))
			assert.Equal(t, int64(2), res.RelationRows)
			f.onlyTheRed(t, b)
		})
	}
	t.Run("by filter", func(t *testing.T) {
		f := openMembered(t, b)
		named := parsedFilter(t, f.items, map[string]any{"name": map[string]any{"$in": []string{"one", "two"}}})
		res, err := f.items.Delete(t.Context(), quarry.ByFilter(named), scope)
		require.NoError(t, err)
		assert.Equal(t, []string{"d1"}, quarrytest.ItemIDs(res.Deleted, memberedItemID))
		f.onlyTheRed(t, b)
	})

	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return scope, nil }
	t.Run("the item route", func(t *testing.T) {
		f := openMembered(t, b)
		routes, err := exchange.Routes(f.items, scopeOf)
		require.NoError(t, err)
		refused := kit.ServeRoute(t, routes, "{id}", exchange.Request{Method: http.MethodDelete, Params: []string{"d2"}})
		assert.Equal(t, http.StatusNotFound, refused.Status, "the policy admits no d2")
		answer := kit.ServeRoute(t, routes, "{id}", exchange.Request{Method: http.MethodDelete, Params: []string{"d1"}})
		assert.Equal(t, http.StatusOK, answer.Status)
		f.onlyTheRed(t, b)
	})
	t.Run("the batch route", func(t *testing.T) {
		f := openMembered(t, b)
		routes, err := exchange.Routes(f.items, scopeOf)
		require.NoError(t, err)
		answer := kit.ServeRoute(t, routes, "", exchange.Request{Method: http.MethodDelete, Query: url.Values{"id[]": {"d1", "d2"}}})
		require.Equal(t, http.StatusOK, answer.Status)
		raw, err := json.Marshal(answer.Body)
		require.NoError(t, err)
		var got struct {
			Deleted []struct {
				ID string `json:"id"`
			} `json:"deleted"`
			Failed []struct {
				ID string `json:"id"`
			} `json:"failed"`
		}
		require.NoError(t, json.Unmarshal(raw, &got))
		require.Len(t, got.Deleted, 1)
		assert.Equal(t, "d1", got.Deleted[0].ID)
		require.Len(t, got.Failed, 1)
		assert.Equal(t, "d2", got.Failed[0].ID)
		f.onlyTheRed(t, b)
	})
}

// keepD1 are the statements that have the database keep dm_items' d1 from
// every delete, reporting no error.
func keepD1(engine kit.Kind) []string {
	if engine == kit.SQLite {
		ignored := []string{"CREATE TRIGGER dm_keep BEFORE DELETE ON dm_items WHEN OLD.id = 'd1' BEGIN SELECT RAISE(IGNORE); END"}
		return ignored
	}
	skipped := []string{
		"CREATE FUNCTION dm_keep() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$",
		"CREATE TRIGGER dm_keep BEFORE DELETE ON dm_items FOR EACH ROW WHEN ((OLD).id = 'd1') EXECUTE FUNCTION dm_keep()",
	}
	return skipped
}

// deleteKeepsThePairsOfARowItKeeps: a delete that removed the pairs of a row
// the database then keeps fails and removes nothing, the pairs included. A
// row that held none lost none, so it is missing, as on a resource without
// pairs.
func deleteKeepsThePairsOfARowItKeeps(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openMembered(t, b)
		dbtest.Exec(t, f.db, keepD1(b.Engine)...)
		t1 := quarry.Scope{Tenant: "t1"}

		_, err := f.items.Delete(t.Context(), quarry.ByIDs("d1", "d2"), t1)
		require.ErrorContains(t, err, "the database kept 1 of the rows")
		assert.Equal(t, []string{"d1", "d2", "d3"}, f.ids(t, b))
		assert.Equal(t, []string{"d1:blue", "d1:red", "d2:blue"}, f.pairs(t, b))

		dbtest.Exec(t, f.db, "DELETE FROM dm_item_tags WHERE item_id = 'd1'")
		res, err := f.items.Delete(t.Context(), quarry.ByID("d1"), t1)
		require.NoError(t, err)
		assert.Empty(t, res.Deleted)
		assert.Equal(t, []string{"d1"}, keyTexts(t, res.Missing))
	})
}
