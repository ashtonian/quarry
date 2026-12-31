//go:build integration

package values

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// givenAddress is the typed document of a row of gt_people.
type givenAddress struct {
	City  string            `json:"city"`
	Notes map[string]string `json:"notes,omitempty"`
}

type givenPerson struct {
	ID      string       `json:"id"      db:"id"      quarry:"filter,sort"`
	Name    string       `json:"name"    db:"name"    quarry:"patch"`
	Address givenAddress `json:"address" db:"address" quarry:"patch"`
}

// givenTextNotUTF8IsRefused: a Go value the application writes with text that
// is not valid UTF-8, at any depth, is refused naming the member, and nothing
// is written, where its JSON encoding would store U+FFFD in the text's place.
func givenTextNotUTF8IsRefused(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ctx := t.Context()
		scope := quarry.Scope{}
		b.Load(t, db, kit.SQLTable{Name: "gt_people", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[string]("name").Required(), kit.Column[givenAddress]("address").Required(),
		}}, [][]any{{"p1", "Ada", `{"city":"Turin"}`}})
		people := quarry.MustNew[givenPerson](p, "gt_people", quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		table := people.Table()
		stored := b.TableRows(t, db, "gt_people", "id")
		refused := func(t *testing.T, err error, path string) {
			t.Helper()
			kit.RequireParseCode(t, err, quarryerr.CodePatchValueInvalid)
			require.ErrorIs(t, err, corevalue.ErrInvalidText)
			require.ErrorContains(t, err, "invalid value for path '"+path+"'")
			assert.Equal(t, stored, b.TableRows(t, db, "gt_people", "id"), "nothing is written")
		}
		for _, tt := range []struct {
			name, path string
			members    map[string]any
		}{
			{"a column's text", "/name", map[string]any{"name": "caf\xe9"}},
			{"a document's member", "/address/city", map[string]any{"address": givenAddress{City: "caf\xe9"}}},
			{"a document's member name", "/address/notes", map[string]any{"address": givenAddress{Notes: map[string]string{"caf\xe9": "x"}}}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, err := people.Update(ctx, quarry.Merge(tt.members), quarry.ByID("p1"), scope)
				refused(t, err, tt.path)
				_, err = quarryplan.Update(table, quarry.Merge(tt.members), quarry.ByID("p1"), scope)
				refused(t, err, tt.path)
				for _, parse := range []func(map[string]any) (*patch.ParsedPatch, error){table.ServerPatchMap, table.ServerMergePatchMap} {
					_, err = parse(tt.members)
					refused(t, err, tt.path)
				}
				created := map[string]any{"id": "p2", "name": "Bea", "address": givenAddress{City: "Rome"}}
				maps.Copy(created, tt.members)
				_, err = table.ServerCreateMap(created)
				refused(t, err, tt.path)
			})
		}

		_, err := people.Update(ctx, quarry.Merge(map[string]any{"address": givenAddress{City: "café \uFFFD"}}), quarry.ByID("p1"), scope)
		require.NoError(t, err)
		row, err := people.Get(ctx, nil, quarry.Key{"p1"}, scope)
		require.NoError(t, err)
		assert.Equal(t, "café \uFFFD", row.Item.Address.City, "valid text is stored as given, U+FFFD included")
	})
}
