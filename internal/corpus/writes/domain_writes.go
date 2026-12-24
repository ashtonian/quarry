//go:build integration

package writes

import (
	"database/sql/driver"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
)

// fixedRow is a row of fm_fixed, whose columns are domains over the types a
// cast reads as one character or one bit when it names no length.
type fixedRow struct {
	ID   string  `json:"id"   db:"id"   quarry:"filter"`
	Code *string `json:"code" db:"code" quarry:"patch"`
	Bits *string `json:"bits" db:"bits" quarry:"patch"`
}

// A value written to a domain over CHAR(n) or BIT(n) is stored whole by every
// write, and one longer than n is refused, not cut.
func writesKeepADomainsWholeValue(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		if b.PostgresFamily() {
			dbtest.Exec(t, db, "CREATE DOMAIN fixed_char AS CHAR(5)", "CREATE DOMAIN fixed_bits AS BIT(4)")
		}
		b.Create(t, db, kit.SQLTable{Name: "fm_fixed", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[*string]("code").Holding(kit.Postgres, "fixed_char"), kit.Column[*string]("bits").Holding(kit.Postgres, "fixed_bits"),
		}})
		ctx := t.Context()
		r, err := quarry.New[fixedRow](provider, "fm_fixed", quarry.ClientKeys())
		require.NoError(t, err)
		require.NoError(t, provider.Check(ctx))
		for _, column := range []struct {
			name                           string
			created, updated, batched, put string
			long                           string
			value                          func(fixedRow) *string
		}{
			{"code", "abcde", "fghij", "klmno", "pqrst", "toolong", func(row fixedRow) *string { return row.Code }},
			{"bits", "0000", "1010", "0101", "1111", "10101", func(row fixedRow) *string { return row.Bits }},
		} {
			if column.name == "bits" && b.Engine == kit.Postgres {
				continue // pgx reads a PostgreSQL bit column into no string
			}
			t.Run(column.name, func(t *testing.T) {
				id := "row-" + column.name
				creating := func(value string) []*quarry.CreateRequest {
					reqs := kit.Batch(t, r, `[{"id":"`+id+`","`+column.name+`":"`+value+`"}]`)
					return reqs
				}
				patching := func(value string) *patch.ParsedPatch {
					parsed, err := r.Table().ParseMergePatch([]byte(`{"` + column.name + `":"` + value + `"}`))
					require.NoError(t, err)
					return parsed
				}
				holds := func(want, write string) {
					t.Helper()
					got, err := r.Get(ctx, nil, quarry.Key{id}, quarry.Scope{})
					require.NoError(t, err)
					value := column.value(got.Item)
					require.NotNil(t, value, "after %s", write)
					assert.Equal(t, want, *value, "after %s", write)
				}

				_, err := r.Create(ctx, creating(column.created), quarry.Scope{})
				require.NoError(t, err)
				holds(column.created, "a create")
				_, err = r.Update(ctx, patching(column.updated), quarry.ByID(id), quarry.Scope{})
				require.NoError(t, err)
				holds(column.updated, "an update")
				_, err = r.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{id}, Patch: patching(column.batched)}}, quarry.Scope{}, quarry.SkipUnchanged())
				require.NoError(t, err)
				holds(column.batched, "a batch")
				_, err = r.Create(ctx, creating(column.put), quarry.Scope{}, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
				require.NoError(t, err)
				holds(column.put, "an upsert")

				if !b.PostgresFamily() {
					return // SQLite declares no length
				}
				_, err = r.Update(ctx, patching(column.long), quarry.ByID(id), quarry.Scope{})
				require.Error(t, err)
				holds(column.put, "a value too long")
			})
		}
	})
}

// packedRow is a row of fm_packed: a document that writes its own column as
// bytes, in a column of each JSON type.
type packedRow struct {
	ID    string          `json:"id"    db:"id"    quarry:"filter"`
	Doc   *packedDocument `json:"doc"   db:"doc"   quarry:"patch"`
	Plain *packedDocument `json:"plain" db:"plain" quarry:"patch"`
	Held  *packedDocument `json:"held"  db:"held"  quarry:"patch"`
}

type packedDocument struct {
	N int `json:"n"`
}

func (d packedDocument) Value() (driver.Value, error) {
	type plain packedDocument
	text, err := json.Marshal(plain(d))
	return text, err
}

// A document a type writes as bytes is bound as its JSON text, in the
// protocol modes that tell the driver no parameter's type too.
func updatesBindADocumentsBytesAsText(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		if b.PostgresFamily() {
			dbtest.Exec(t, db, "CREATE DOMAIN packed_jsonb AS JSONB")
		}
		b.Create(t, db, kit.SQLTable{Name: "fm_packed", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[*packedDocument]("doc").Holding(kit.Postgres, "JSONB"),
			kit.Column[*packedDocument]("plain").Holding(kit.Postgres, "JSON"), kit.Column[*packedDocument]("held").Holding(kit.Postgres, "packed_jsonb"),
		}})
		ctx := t.Context()
		r, err := quarry.New[packedRow](provider, "fm_packed", quarry.ClientKeys())
		require.NoError(t, err)
		_, err = r.Create(ctx, kit.Batch(t, r, `[{"id":"a"}]`), quarry.Scope{})
		require.NoError(t, err)
		want := packedRow{ID: "a"}
		for _, column := range []struct {
			name string
			held **packedDocument
		}{{"doc", &want.Doc}, {"plain", &want.Plain}, {"held", &want.Held}} {
			*column.held = &packedDocument{N: 1}
			parsed, err := r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/` + column.name + `","value":{"n":1}}]`))
			require.NoError(t, err)
			_, err = r.Update(ctx, parsed, quarry.ByID("a"), quarry.Scope{})
			require.NoError(t, err, column.name)
			got, err := r.Get(ctx, nil, quarry.Key{"a"}, quarry.Scope{})
			require.NoError(t, err)
			assert.Equal(t, want, got.Item, column.name)
		}
	})
}
