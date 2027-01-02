//go:build integration

package writes

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
)

// The cases of a membership change as a write of the row that owns it
// (ashtonian/pkg#547): a row's memberships are part of what a read with the
// relation answers, so an update whose relation operations add or remove a
// pair of a row writes that row as a write of its columns does. It stamps
// UpdatedAt past the row's stamp, moves its version and the call's stamps
// and counters, and reports it Changed; an update whose operations move no
// pair of a row, and write none of its columns, leaves it.

// memberItem is a row of mw_items, whose tags are a writable many-to-many
// to mw_tags through mw_item_tags.
type memberItem struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"-"          db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch"`
	Edits     int64      `json:"edits"      db:"edits"`
	Version   int64      `json:"version"    db:"version"`
	UpdatedAt *time.Time `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

func memberItemID(item memberItem) string { return item.ID }

// memberTag is a row of mw_tags.
type memberTag struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"-"          db:"tenant_id"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// memberFixture is mw_items on a fresh database: a, stamped at
// kit.StampedStart(); b, stamped an hour later and holding blue beside red; c,
// never stamped and holding no tag. Each is at version 1 with no edits.
// Tenant t1 holds the tags red, blue and green and the deleted gone; t2
// holds other.
type memberFixture struct {
	db    *sql.DB
	items *quarry.Resource[memberItem]
}

// openMembers opens a member fixture on b, mw_items declared with opts and
// reading clock.
func openMembers(t *testing.T, b kit.SQLBackend, clock func() time.Time, opts ...quarry.ResourceOption) memberFixture {
	t.Helper()
	p, db := b.Open(t)
	held := kit.StampedStart()
	b.Load(t, db, kit.SQLTable{Name: "mw_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(),
		kit.Column[int64]("edits").Required(), kit.Column[int64]("version").Required(),
		kit.Column[time.Time]("updated_at"), kit.Column[time.Time]("deleted_at"),
	}}, [][]any{
		{"a", "t1", "a", 0, 1, held, nil},
		{"b", "t1", "b", 0, 1, held.Add(time.Hour), nil},
		{"c", "t1", "c", 0, 1, nil, nil},
	})
	b.Load(t, db, kit.SQLTable{Name: "mw_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[time.Time]("deleted_at"),
	}}, [][]any{{"red", "t1", nil}, {"blue", "t1", nil}, {"green", "t1", nil}, {"gone", "t1", held}, {"other", "t2", nil}})
	b.Load(t, db, kit.SQLTable{Name: "mw_item_tags", Key: []string{"item_id", "tag_id", "tenant_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("item_id").Required(), kit.Column[string]("tag_id").Required(), kit.Column[string]("tenant_id").Required(),
	}}, [][]any{{"a", "red", "t1"}, {"b", "red", "t1"}, {"b", "blue", "t1"}})

	opts = append([]quarry.ResourceOption{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at")}, opts...)
	itemsDef, err := quarry.Define[memberItem]("mw_items", opts...)
	require.NoError(t, err)
	tags, err := quarry.Define[memberTag]("mw_tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	require.NoError(t, err)
	junction := quarry.Junction{Table: "mw_item_tags", Source: []string{"item_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model, err := quarry.NewModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, junction, quarry.Writable())))
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, p, quarry.For(itemsDef, quarry.WithClock(clock)))
	require.NoError(t, p.Check(t.Context()))
	f := memberFixture{db: db, items: quarry.Of(bound, itemsDef)}
	return f
}

// openStampedMembers is a member fixture whose resource declares
// UpdatedAt and VersionColumn.
func openStampedMembers(t *testing.T, b kit.SQLBackend, clock func() time.Time) memberFixture {
	t.Helper()
	f := openMembers(t, b, clock, quarry.UpdatedAt("updated_at"), quarry.VersionColumn("version"))
	return f
}

// update applies body, a JSON Patch when it is an array and a merge patch
// otherwise, to target under t1.
func (f memberFixture) update(t *testing.T, body string, target quarry.Target, opts ...quarry.UpdateOption) quarry.UpdateResult[memberItem] {
	t.Helper()
	parsed := f.parse(t, body)
	res, err := f.items.Update(t.Context(), parsed, target, quarry.Scope{Tenant: "t1"}, opts...)
	require.NoError(t, err, body)
	return res
}

// parse is body parsed as f's items parse it: a JSON Patch when it is an
// array, and a merge patch otherwise.
func (f memberFixture) parse(t *testing.T, body string) *patch.ParsedPatch {
	t.Helper()
	parse := f.items.Table().ParseMergePatch
	if body[0] == '[' {
		parse = f.items.Table().ParsePatch
	}
	parsed, err := parse([]byte(body))
	require.NoError(t, err, body)
	return parsed
}

// get is the row of id as t1 reads it.
func (f memberFixture) get(t *testing.T, id string) memberItem {
	t.Helper()
	row, err := f.items.Get(t.Context(), nil, quarry.Key{id}, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	return row.Item
}

// pairs are mw_item_tags' pairs as "item:tag", sorted.
func (f memberFixture) pairs(t *testing.T, b kit.SQLBackend) []string {
	t.Helper()
	var pairs []string
	for _, row := range b.TableRows(t, f.db, "mw_item_tags", "item_id", "tag_id") {
		pairs = append(pairs, kit.ColumnText(t, row[0])+":"+kit.ColumnText(t, row[1]))
	}
	slices.Sort(pairs)
	return pairs
}

// assertMemberRow asserts that row, and the row a get then reads of its
// key, carry the stamp want (none for nil), the version and the edits.
func (f memberFixture) assertMemberRow(t *testing.T, row memberItem, want *time.Time, version, edits int64, what string) {
	t.Helper()
	for _, got := range []memberItem{row, f.get(t, row.ID)} {
		if want == nil {
			assert.Nil(t, got.UpdatedAt, "%s: %s carries a stamp", what, got.ID)
		} else {
			require.NotNil(t, got.UpdatedAt, "%s: %s carries no stamp", what, got.ID)
			assert.True(t, want.Equal(*got.UpdatedAt), "%s: %s stamped %v, not %v", what, got.ID, got.UpdatedAt.UTC(), want.UTC())
		}
		assert.Equal(t, version, got.Version, "%s: %s's version", what, got.ID)
		assert.Equal(t, edits, got.Edits, "%s: %s's edits", what, got.ID)
	}
}

// membershipWritesStampTheOwner: a patch that adds or removes a pair of a
// row writes that row: its UpdatedAt stamp moves strictly past the stamp
// it held by the rule a column write follows, a microsecond past it under
// a clock at or behind it and the clock's reading under one ahead; its
// version moves by one; and it is Changed. A call's Stamp of UpdatedAt
// stamps it instead, and its Increment counts it. On a resource that
// declares no lifecycle column the row is Changed all the same, its
// columns as they were.
func membershipWritesStampTheOwner(t *testing.T, engine kit.Engine) {
	held := kit.StampedStart()
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a membership added, under a clock at the held stamp", func(t *testing.T) {
			f := openStampedMembers(t, b, func() time.Time { return held })
			res := f.update(t, `[{"op":"add","path":"/tags","value":["blue"]}]`, quarry.ByID("a"))
			require.Len(t, res.Changed, 1)
			assert.Empty(t, res.Unchanged)
			assert.Equal(t, int64(1), res.RelationRows)
			f.assertMemberRow(t, res.Changed[0], new(held.Add(time.Microsecond)), 2, 0, "an add")
			assert.Equal(t, []string{"a:blue", "a:red", "b:blue", "b:red"}, f.pairs(t, b))
		})

		t.Run("a membership removed, under a clock behind the held stamp and then ahead of it", func(t *testing.T) {
			now := held.Add(-time.Hour)
			f := openStampedMembers(t, b, func() time.Time { return now })
			res := f.update(t, `[{"op":"remove","path":"/tags","value":["red"]}]`, quarry.ByID("a"))
			require.Len(t, res.Changed, 1)
			assert.Empty(t, res.Unchanged)
			assert.Equal(t, int64(1), res.RelationRows)
			f.assertMemberRow(t, res.Changed[0], new(held.Add(time.Microsecond)), 2, 0, "a remove")
			assert.Equal(t, []string{"b:blue", "b:red"}, f.pairs(t, b))

			now = held.Add(2 * time.Hour)
			res = f.update(t, `{"tags":["green"]}`, quarry.ByID("a"))
			require.Len(t, res.Changed, 1)
			f.assertMemberRow(t, res.Changed[0], new(now), 3, 0, "a replace of the set, under a clock ahead")
		})

		t.Run("a call's stamp and increment", func(t *testing.T) {
			f := openStampedMembers(t, b, func() time.Time { return held })
			earlier := held.Add(-time.Hour)
			res := f.update(t, `[{"op":"add","path":"/tags","value":["green"]}]`, quarry.ByID("a"),
				quarry.Stamp("updated_at", earlier), quarry.Increment("edits"))
			require.Len(t, res.Changed, 1)
			f.assertMemberRow(t, res.Changed[0], new(earlier), 2, 1, "a call's Stamp, behind the held stamp, and its Increment")

			res = f.update(t, `[{"op":"add","path":"/tags","value":["green"]}]`, quarry.ByID("a"), quarry.Increment("edits"))
			require.Len(t, res.Unchanged, 1)
			f.assertMemberRow(t, res.Unchanged[0], new(earlier), 2, 1, "an add of a held membership counts nothing")
		})

		t.Run("a resource that declares no lifecycle column", func(t *testing.T) {
			f := openMembers(t, b, func() time.Time { return held })
			res := f.update(t, `[{"op":"add","path":"/tags","value":["blue"]}]`, quarry.ByID("a"))
			require.Len(t, res.Changed, 1, "a membership change changes the row")
			assert.Empty(t, res.Unchanged)
			f.assertMemberRow(t, res.Changed[0], new(held), 1, 0, "no column is written")

			res = f.update(t, `[{"op":"add","path":"/tags","value":["blue"]}]`, quarry.ByID("a"))
			assert.Empty(t, res.Changed)
			require.Len(t, res.Unchanged, 1, "no pair moved")
		})
	})
}

// membershipWritesLeaveWhatTheyDoNotMove: a patch whose relation operations
// move no pair of a row, and that writes none of its columns, leaves the
// row Unchanged with its stamp and version: an add of a held membership, a
// remove of an absent one, an add of targets the scope may not relate (a
// deleted one, another tenant's), a replace by the set the row holds, and
// under SkipUnchanged a patch whose columns hold their values. Columns
// that hold their values beside a membership that moves write the row
// once, under SkipUnchanged too, and so do columns and a membership that
// both move.
func membershipWritesLeaveWhatTheyDoNotMove(t *testing.T, engine kit.Engine) {
	held := kit.StampedStart()
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openStampedMembers(t, b, func() time.Time { return held })
		for _, tc := range []struct {
			name string
			body string
			opts []quarry.UpdateOption
		}{
			{name: "an add of a held membership and a remove of an absent one", body: `[{"op":"add","path":"/tags","value":["red"]},{"op":"remove","path":"/tags","value":["green"]}]`},
			{name: "an add of targets the scope may not relate", body: `[{"op":"add","path":"/tags","value":["gone","other"]}]`},
			{name: "a replace by the set the row holds", body: `{"tags":["red"]}`},
			{name: "held columns and a held membership, under SkipUnchanged", body: `{"name":"a","tags":["red"]}`, opts: []quarry.UpdateOption{quarry.SkipUnchanged()}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := f.update(t, tc.body, quarry.ByID("a"), tc.opts...)
				assert.Empty(t, res.Changed)
				require.Len(t, res.Unchanged, 1)
				assert.Zero(t, res.RelationRows)
				f.assertMemberRow(t, res.Unchanged[0], new(held), 1, 0, "left")
				assert.Equal(t, []string{"a:red", "b:blue", "b:red"}, f.pairs(t, b))
			})
		}

		t.Run("held columns and a moved membership, under SkipUnchanged", func(t *testing.T) {
			res := f.update(t, `{"name":"a","tags":["red","blue"]}`, quarry.ByID("a"), quarry.SkipUnchanged())
			require.Len(t, res.Changed, 1)
			assert.Empty(t, res.Unchanged)
			f.assertMemberRow(t, res.Changed[0], new(held.Add(time.Microsecond)), 2, 0, "written once")
		})

		t.Run("a column and a membership that both move", func(t *testing.T) {
			res := f.update(t, `{"name":"renamed","tags":["green"]}`, quarry.ByID("a"), quarry.SkipUnchanged())
			require.Len(t, res.Changed, 1)
			assert.Equal(t, "renamed", res.Changed[0].Name)
			f.assertMemberRow(t, res.Changed[0], new(held.Add(2*time.Microsecond)), 3, 0, "written once")
			assert.Equal(t, []string{"a:green", "b:blue", "b:red"}, f.pairs(t, b))
		})
	})
}

// membershipWritesOfOneTransaction: each write of a transaction changes and stamps
// its own rows, whatever the writes before it in the transaction reached, moved or
// left, one that reached none among them.
func membershipWritesOfOneTransaction(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openStampedMembers(t, b, kit.StampedStart)
		tx, err := f.items.Table().Provider().Begin(t.Context())
		require.NoError(t, err)
		defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
		in, err := f.items.In(tx)
		require.NoError(t, err)
		within := memberFixture{db: f.db, items: in}
		ids := func(items []memberItem) []string {
			var ids []string
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			return ids
		}
		for _, write := range []struct {
			name, body         string
			target             quarry.Target
			opts               []quarry.UpdateOption
			changed, unchanged []string
		}{
			{"two rows move", `{"tags":["green"]}`, quarry.ByIDs("a", "b"), nil, []string{"a", "b"}, nil},
			{"none of two moves", `{"tags":["green"]}`, quarry.ByIDs("a", "b"), nil, nil, []string{"a", "b"}},
			{"no row is there", `{"name":"x","tags":["red"]}`, quarry.ByIDs("nowhere"), nil, nil, nil},
			{"a row moves, its column as it was", `{"name":"c","tags":["red"]}`, quarry.ByID("c"), []quarry.UpdateOption{quarry.SkipUnchanged()}, []string{"c"}, nil},
			{"a column changes, no row moves", `{"name":"renamed","tags":["green"]}`, quarry.ByIDs("a"), []quarry.UpdateOption{quarry.SkipUnchanged()}, []string{"a"}, nil},
			{"one of two rows changes", `{"name":"renamed","tags":["green"]}`, quarry.ByIDs("a", "b"), []quarry.UpdateOption{quarry.SkipUnchanged()}, []string{"b"}, []string{"a"}},
		} {
			res := within.update(t, write.body, write.target, write.opts...)
			assert.ElementsMatch(t, write.changed, ids(res.Changed), write.name)
			assert.ElementsMatch(t, write.unchanged, ids(res.Unchanged), write.name)
		}
		require.NoError(t, tx.Commit(t.Context()))
		assert.Equal(t, []string{"a:green", "b:green", "c:red"}, f.pairs(t, b))
		versions := map[string]int64{"a": f.get(t, "a").Version, "b": f.get(t, "b").Version, "c": f.get(t, "c").Version}
		assert.Equal(t, map[string]int64{"a": 3, "b": 3, "c": 2}, versions, "each write that moved or wrote a row counted it once")
	})
}

// membershipWritesStampOnlyTheRowsThatMove: an update of several rows, by
// keys or by a filter, writes only the rows whose memberships or columns
// it moves, each stamped from the stamp it holds (the clock's reading for
// a row that holds none), and leaves the rest Unchanged with their stamps
// and versions.
func membershipWritesStampOnlyTheRowsThatMove(t *testing.T, engine kit.Engine) {
	held := kit.StampedStart()
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a batch whose every row moves", func(t *testing.T) {
			f := openStampedMembers(t, b, func() time.Time { return held })
			res := f.update(t, `[{"op":"add","path":"/tags","value":["green"]}]`, quarry.ByIDs("a", "b", "c"))
			assert.Equal(t, []string{"a", "b", "c"}, kit.SortedIDs(res.Changed, memberItemID))
			assert.Empty(t, res.Unchanged)
			assert.Equal(t, int64(3), res.RelationRows)
			want := map[string]time.Time{"a": held.Add(time.Microsecond), "b": held.Add(time.Hour + time.Microsecond), "c": held}
			for _, row := range res.Changed {
				f.assertMemberRow(t, row, new(want[row.ID]), 2, 0, "each row from its own stamp")
			}
		})

		t.Run("a batch of which one row moves", func(t *testing.T) {
			f := openStampedMembers(t, b, func() time.Time { return held })
			res := f.update(t, `[{"op":"add","path":"/tags","value":["blue"]}]`, quarry.ByIDs("a", "b"))
			assert.Equal(t, []string{"a"}, kit.SortedIDs(res.Changed, memberItemID))
			assert.Equal(t, []string{"b"}, kit.SortedIDs(res.Unchanged, memberItemID))
			assert.Equal(t, int64(1), res.RelationRows)
			f.assertMemberRow(t, res.Changed[0], new(held.Add(time.Microsecond)), 2, 0, "the row that moved")
			f.assertMemberRow(t, res.Unchanged[0], new(held.Add(time.Hour)), 1, 0, "the row that holds blue already")
		})

		t.Run("a filter target", func(t *testing.T) {
			f := openStampedMembers(t, b, func() time.Time { return held })
			matching, err := f.items.Table().ParseFilter(`{"id":{"$in":["a","b","c"]}}`)
			require.NoError(t, err)
			res := f.update(t, `[{"op":"remove","path":"/tags","value":["red"]}]`, quarry.ByFilter(matching))
			assert.Equal(t, []string{"a", "b"}, kit.SortedIDs(res.Changed, memberItemID))
			assert.Equal(t, []string{"c"}, kit.SortedIDs(res.Unchanged, memberItemID))
			assert.Equal(t, int64(2), res.RelationRows)
			want := map[string]time.Time{"a": held.Add(time.Microsecond), "b": held.Add(time.Hour + time.Microsecond)}
			for _, row := range res.Changed {
				f.assertMemberRow(t, row, new(want[row.ID]), 2, 0, "a row whose pair the filter's update removed")
			}
			f.assertMemberRow(t, res.Unchanged[0], nil, 1, 0, "a row that held no red")
			assert.Equal(t, []string{"b:blue"}, f.pairs(t, b))
		})
	})
}
