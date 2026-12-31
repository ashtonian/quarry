//go:build integration

package values

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of a column that takes no NULL: a write that leaves one
// without a value is refused alike on every provider, naming the member
// when the write's body gives the column its value.

// requiredItem is a row of nn_items, whose columns all take no NULL: a
// title a create's body may leave out, and a note a body may set to null.
type requiredItem struct {
	ID    string  `json:"id"    db:"id"    quarry:"filter,sort"`
	Title string  `json:"title" db:"title" quarry:"filter,patch"`
	Note  *string `json:"note"  db:"note"  quarry:"patch"`
}

// stampedItem is a row of nn_stamped, whose stamp takes no NULL and is the
// server's to write.
type stampedItem struct {
	ID    string  `json:"id"    db:"id"    quarry:"filter,sort"`
	Stamp *string `json:"stamp" db:"stamp" quarry:"server"`
}

// withoutValue is what every provider reports alike of a NOT NULL
// violation's *quarryerr.ConstraintError: all but the driver's error under it.
type withoutValue struct {
	Table   string
	Kind    quarryerr.ConstraintKind
	Columns []string
	Member  string
	Index   int
}

// withoutValueOf is the NOT NULL violation err holds, under the
// *quarryerr.StatementError of the stage statement. It is no conflict.
func withoutValueOf(t *testing.T, err error, statement string) withoutValue {
	t.Helper()
	stmt, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, statement, stmt.Statement, "the stage whose statement the database refused")
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	require.True(t, ok, "%v", err)
	assert.NotErrorIs(t, err, quarry.ErrConflict)
	got := withoutValue{Table: ce.Table, Kind: ce.Kind, Columns: ce.Columns, Index: ce.Index}
	if len(ce.Members) > 0 {
		require.Len(t, ce.Members, 1, "the one member of the column")
		got.Member = ce.Members[0]
	}
	return got
}

// assertMemberCoded asserts err is coded E2124 naming member, and the
// batch row index when it is not negative.
func assertMemberCoded(t *testing.T, err error, member string, index int) {
	t.Helper()
	coded, ok := exchange.Coded(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodeNotNullViolated.String(), coded.Code)
	assert.Equal(t, "/"+member, coded.Path)
	assert.Equal(t, member, coded.Details[quarryerr.DetailField])
	if index < 0 {
		assert.Nil(t, coded.Index)
		return
	}
	require.NotNil(t, coded.Index)
	assert.Equal(t, index, *coded.Index)
}

// notNullNamesTheMember: a create whose body leaves out a member no
// default fills, or sets one to null, and a patch, a batch update or a
// replace that clears one, are refused on every provider with the same
// *ConstraintError of kind ConstraintNotNull naming the column and its
// member, coded E2124, and write nothing. A column the server alone
// writes names no member, and is not coded.
func notNullNamesTheMember(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "nn_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[string]("title").Required(), kit.Column[string]("note").Required(),
		}}, [][]any{{"r1", "one", "kept"}, {"r2", "two", "kept"}})
		b.Load(t, db, kit.SQLTable{Name: "nn_stamped", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[string]("stamp").Required(),
		}}, nil)
		items := quarry.MustNew[requiredItem](p, "nn_items")
		stamped := quarry.MustNew[stampedItem](p, "nn_stamped")
		require.NoError(t, p.Check(t.Context()))
		ctx := t.Context()
		scope := quarry.Scope{}
		stored := func() []string {
			page := kit.ListPage(t, items, kit.ListAll(t, items), scope)
			rows := make([]string, len(page.Items))
			for i, item := range page.Items {
				note := "<nil>"
				if item.Note != nil {
					note = *item.Note
				}
				rows[i] = item.ID + ":" + item.Title + ":" + note
			}
			return rows
		}
		unchanged := []string{"r1:one:kept", "r2:two:kept"}
		title := withoutValue{Table: "nn_items", Kind: quarryerr.ConstraintNotNull, Columns: []string{"title"}, Member: "title"}
		note := withoutValue{Table: "nn_items", Kind: quarryerr.ConstraintNotNull, Columns: []string{"note"}, Member: "note"}
		at := func(v withoutValue, index int) withoutValue {
			v.Index = index
			return v
		}

		for _, tc := range []struct {
			name string
			body string
			want withoutValue
		}{
			{"a member the body leaves out", `[{"id":"n1","note":"n"}]`, at(title, 0)},
			{"a member the body sets to null", `[{"id":"n1","title":"new","note":null}]`, at(note, 0)},
			{"a row of a batch", `[{"id":"n1","title":"new","note":"n"},{"id":"n2","note":"n"}]`, at(title, -1)},
		} {
			t.Run("a create of "+tc.name, func(t *testing.T) {
				_, err := items.Create(ctx, kit.Batch(t, items, tc.body), scope)
				assert.Equal(t, tc.want, withoutValueOf(t, err, "insert"))
				assertMemberCoded(t, err, tc.want.Member, tc.want.Index)
				assert.Equal(t, unchanged, stored(), "nothing is written")
			})
		}

		clear, err := items.Table().ParseMergePatch([]byte(`{"note":null}`))
		require.NoError(t, err)
		rename, err := items.Table().ParseMergePatch([]byte(`{"title":"renamed"}`))
		require.NoError(t, err)
		t.Run("a patch that clears a member", func(t *testing.T) {
			_, updateErr := items.Update(ctx, clear, quarry.ByID("r1"), scope)
			assert.Equal(t, at(note, -1), withoutValueOf(t, updateErr, "owner"))
			assertMemberCoded(t, updateErr, "note", -1)
			assert.Equal(t, unchanged, stored(), "nothing is written")
		})
		t.Run("a row of a batch update", func(t *testing.T) {
			_, batchErr := items.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"r1"}, Patch: rename}, {Key: quarry.Key{"r2"}, Patch: clear}}, scope)
			assert.Equal(t, at(note, -1), withoutValueOf(t, batchErr, "owner"))
			assertMemberCoded(t, batchErr, "note", -1)
			assert.Equal(t, unchanged, stored(), "nothing of the batch is written")
		})
		t.Run("a replace that leaves a member out", func(t *testing.T) {
			replace, parseErr := items.Table().ParseReplace([]byte(`{"title":"replaced"}`))
			require.NoError(t, parseErr)
			_, replaceErr := items.Replace(ctx, replace, quarry.Key{"r1"}, scope)
			assert.Equal(t, at(note, -1), withoutValueOf(t, replaceErr, "owner"))
			assertMemberCoded(t, replaceErr, "note", -1)
			assert.Equal(t, unchanged, stored(), "nothing is written")
		})
		t.Run("a column the server alone writes", func(t *testing.T) {
			_, createErr := stamped.Create(ctx, kit.Batch(t, stamped, `[{"id":"s1"}]`), scope)
			want := withoutValue{Table: "nn_stamped", Kind: quarryerr.ConstraintNotNull, Columns: []string{"stamp"}}
			assert.Equal(t, want, withoutValueOf(t, createErr, "insert"))
			_, coded := exchange.Coded(createErr)
			assert.False(t, coded, "the server's to fill, so no client's refusal")
		})
	})
}
