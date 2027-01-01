//go:build integration

package writes

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// A unique constraint PostgreSQL declares NULLS NOT DISTINCT holds two NULLs
// equal, so a row holding NULL conflicts as any other does.

// nullNote is a row of nc_notes, unique by its group and slug, either of which
// may be NULL.
type nullNote struct {
	ID        string     `json:"id"    db:"id"    quarry:"filter,sort"`
	Group     *string    `json:"grp"   db:"grp"   quarry:"filter,patch"`
	Slug      *string    `json:"slug"  db:"slug"  quarry:"filter,patch"`
	Title     string     `json:"title" db:"title" quarry:"patch"`
	DeletedAt *time.Time `json:"-"     db:"deleted_at"`
}

const nullNoteSlug = "nc_notes_slug"

// openNullNotes is a fresh nc_notes under unique, its slugs of column's type,
// with the live rows xn (x, NULL), nn (NULL, NULL), ns (NULL, s) and xs (x, s),
// and the deleted dn (d, NULL).
func openNullNotes(t *testing.T, b kit.SQLBackend, unique kit.SQLUnique, column string) *quarry.Resource[nullNote] {
	t.Helper()
	p, db := b.Open(t)
	createLooseTypes(t, b, db)
	unique.Name, unique.Columns = nullNoteSlug, []string{"grp", "slug"}
	table := kit.SQLTable{Name: "nc_notes", Key: []string{"id"}, Unique: []kit.SQLUnique{unique}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[*string]("grp"), kit.Column[*string]("slug"),
		kit.Column[string]("title").Required(), kit.Column[*time.Time]("deleted_at"),
	}}
	table = table.Holding("slug", b.Engine, column)
	b.Load(t, db, table, [][]any{
		{"xn", "x", nil, "stored", nil}, {"nn", nil, nil, "stored", nil}, {"ns", nil, "s", "stored", nil}, {"xs", "x", "s", "stored", nil},
		{"dn", "d", nil, "stored", kit.CreateClock},
	})
	declared := quarry.Unique(nullNoteSlug, "grp", "slug")
	if unique.LiveOn != "" {
		declared = quarry.LiveUnique(nullNoteSlug, "grp", "slug")
	}
	notes, err := quarry.New[nullNote](p, "nc_notes", quarry.ClientKeys(), quarry.DeletedColumn("deleted_at"), declared)
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()), "such a constraint holds the declaration as any other does")
	return notes
}

func nullNoteIDs(notes []nullNote) []string {
	ids := quarrytest.ItemIDs(notes, func(n nullNote) string { return n.ID })
	return ids
}

func createOnConflictOnNullsThatConflict(t *testing.T, engine kit.Engine) {
	skip := quarry.OnConflict(nullNoteSlug, quarry.SkipExisting())
	merge := quarry.OnConflict(nullNoteSlug, quarry.MergeExisting(quarry.MergeMembers("title")))
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tt := range []struct {
			name   string
			unique kit.SQLUnique
			column string
		}{
			{"a constraint", kit.SQLUnique{NullsConflict: true}, "text"},
			{"a constraint over a column of no case", kit.SQLUnique{NullsConflict: true}, "citext"},
			{"an index among the live rows", kit.SQLUnique{NullsConflict: true, LiveOn: "deleted_at"}, "text"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				notes := openNullNotes(t, b, tt.unique, tt.column)
				ctx := t.Context()

				res, err := notes.Create(ctx, kit.Batch(t, notes, `[
					{"id":"n0","grp":"y","title":"new"},
					{"id":"n1","grp":"x","title":"new"},
					{"id":"n2","title":"new"},
					{"id":"n3","slug":"s","title":"new"},
					{"id":"n4","slug":"t","title":"new"},
					{"id":"n5","grp":"x","slug":"s","title":"new"}
				]`), quarry.Scope{}, skip)
				require.NoError(t, err)
				assert.Equal(t, []string{"n0", "n4"}, nullNoteIDs(res.Created))
				assert.Equal(t, []string{"xn", "nn", "ns", "xs"}, nullNoteIDs(res.Existing), "each row's own, as stored")
				assert.Equal(t, &quarry.CreateIndexes{Created: []int{0, 4}, Existing: []int{1, 2, 3, 5}}, res.Indexes)

				res, err = notes.Create(ctx, kit.Batch(t, notes, `[{"id":"m0","grp":"x","title":"merged"},{"id":"m1","grp":"z","title":"new"}]`), quarry.Scope{}, merge)
				require.NoError(t, err)
				assert.Equal(t, []string{"m1"}, nullNoteIDs(res.Created))
				require.Equal(t, []string{"xn"}, nullNoteIDs(res.Updated))
				assert.Equal(t, "merged", res.Updated[0].Title)

				alike := `[{"id":"a0","grp":"w","title":"new"},{"id":"a1","grp":"w","title":"new"}]`
				for _, opts := range [][]quarry.CreateOption{nil, {skip}, {merge}} {
					_, err = notes.Create(ctx, kit.Batch(t, notes, alike), quarry.Scope{}, opts...)
					coded, ok := errors.AsType[*quarryerr.Error](err)
					require.True(t, ok, "%v", err)
					kit.AssertCode(t, err, quarryerr.CodeDuplicateBatchRows)
					assert.Equal(t, []int{0, 1}, coded.Details[quarryerr.DetailRows])
					assert.Equal(t, nullNoteSlug, coded.Details[quarryerr.DetailConstraint])
				}

				_, err = notes.Create(ctx, kit.Batch(t, notes, `[{"id":"c0","grp":"v","title":"new"},{"id":"c1","grp":"x","title":"new"}]`), quarry.Scope{})
				require.ErrorIs(t, err, quarry.ErrConflict)
				violated, ok := errors.AsType[*quarryerr.ConstraintError](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, 1, violated.Index, "the row that holds the stored NULL")
				assert.Equal(t, nullNoteSlug, violated.Constraint)
			})
		}

		t.Run("a deleted row among the live ones is no conflict", func(t *testing.T) {
			notes := openNullNotes(t, b, kit.SQLUnique{NullsConflict: true, LiveOn: "deleted_at"}, "text")
			res, err := notes.Create(t.Context(), kit.Batch(t, notes, `[{"id":"n0","grp":"d","title":"new"}]`), quarry.Scope{}, skip)
			require.NoError(t, err)
			assert.Equal(t, []string{"n0"}, nullNoteIDs(res.Created))
		})

		t.Run("a constraint that holds NULLs apart", func(t *testing.T) {
			notes := openNullNotes(t, b, kit.SQLUnique{}, "text")
			res, err := notes.Create(t.Context(), kit.Batch(t, notes, `[
				{"id":"n0","grp":"x","title":"new"},{"id":"n1","grp":"x","title":"new"},{"id":"n2","grp":"x","slug":"s","title":"new"}
			]`), quarry.Scope{}, skip)
			require.NoError(t, err)
			assert.Equal(t, []string{"n0", "n1"}, nullNoteIDs(res.Created), "a row holding NULL conflicts with none")
			assert.Equal(t, []string{"xs"}, nullNoteIDs(res.Existing))
		})
	})
}
