//go:build integration

package writes

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// sealedRow is a row of bb_rows, whose text, bytes and document's bytes have
// one bound.
type sealedRow struct {
	ID    string      `json:"id"    db:"id"`
	Label string      `json:"label" db:"label" quarry:"patch" maxlen:"16"`
	Seal  []byte      `json:"seal"  db:"seal"  quarry:"patch" maxlen:"16"`
	Doc   *sealedMark `json:"doc"   db:"doc"   quarry:"patch"`
}

type sealedMark struct {
	Stamp []byte `json:"stamp" maxlen:"16"`
}

// byteBoundsHoldEveryWrite: a byte column and a document's byte member take as
// many bytes as their maxlen, whose base64 text is longer than it, and refuse
// one more in a create, a patch and a replace, with the code and constraint a
// string's bound has. Nothing a refused request names is written.
func byteBoundsHoldEveryWrite(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Create(t, db, kit.SQLTable{Name: "bb_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[string]("label").Required(), kit.Column[[]byte]("seal"), kit.Column[sealedMark]("doc"),
		}})
		rows, err := quarry.New[sealedRow](p, "bb_rows")
		require.NoError(t, err)
		require.NoError(t, p.Check(t.Context()))

		within, past := []byte(strings.Repeat("\xff", 16)), []byte(strings.Repeat("\xff", 17))
		quoted := func(raw []byte) string {
			text := `"` + base64.StdEncoding.EncodeToString(raw) + `"`
			return text
		}
		body := func(id string, raw []byte) string {
			members := `"seal":` + quoted(raw) + `,"doc":{"stamp":` + quoted(raw) + `}`
			if id != "" {
				members = `"id":"` + id + `","label":"l",` + members
			}
			object := "{" + members + "}"
			return object
		}
		created, err := rows.Create(t.Context(), kit.Batch(t, rows, "["+body("a", within)+"]"), quarry.Scope{})
		require.NoError(t, err)
		held := sealedRow{ID: "a", Label: "l", Seal: within, Doc: &sealedMark{Stamp: within}}
		assert.Equal(t, []sealedRow{held}, created.Created)
		p1, err := rows.Table().ParseMergePatch([]byte(body("", within[:3])))
		require.NoError(t, err)
		updated, err := rows.Update(t.Context(), p1, quarry.ByKeys(quarry.Key{"a"}), quarry.Scope{})
		require.NoError(t, err)
		assert.Equal(t, []sealedRow{{ID: "a", Label: "l", Seal: within[:3], Doc: &sealedMark{Stamp: within[:3]}}}, updated.Changed)

		creates := func(body string) error {
			_, err := rows.Table().ParseCreate([]byte(body))
			return err
		}
		patches := func(body string) error {
			_, err := rows.Table().ParseMergePatch([]byte(body))
			return err
		}
		replaces := func(body string) error {
			_, err := rows.Table().ParseReplace([]byte(body))
			return err
		}
		long := strings.Repeat("a", 17)
		for _, tt := range []struct {
			name  string
			parse func(body string) error
			key   string
		}{{"create", creates, "b"}, {"patch", patches, ""}, {"replace", replaces, "a"}} {
			t.Run(tt.name, func(t *testing.T) {
				require.NoError(t, tt.parse(body(tt.key, within)))
				label := `{"label":"` + long + `"}`
				if tt.key != "" {
					label = `{"id":"` + tt.key + `","label":"` + long + `"}`
				}
				want := refusalOf(t, tt.parse(label))
				got := refusalOf(t, tt.parse(body(tt.key, past)))
				assert.Equal(t, want.Code, got.Code, "a string's code")
				assert.Contains(t, got.Error(), "17 bytes is more than the maximum length 16")
			})
		}
	})
}
