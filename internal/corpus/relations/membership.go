//go:build integration

package relations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// memberOwner is a row whose memberships its own struct holds: of keys of
// one column and of two.
type memberOwner struct {
	ID    string       `json:"id"    db:"id"   quarry:"filter,sort"`
	Name  string       `json:"name"  db:"name" quarry:"filter,patch"`
	Tags  []string     `json:"tags"  db:"-"    quarry:"filter,patch" relation:"mo_owner_tags,owner_id,tag_id" indexed:"true"`
	Stock []memberSlot `json:"stock" db:"-"    quarry:"filter,patch" relation:"mo_owner_stock,owner_id,warehouse_id+sku" indexed:"true"`
}

type memberSlot struct {
	WarehouseID int64  `json:"warehouse_id" db:"warehouse_id"`
	SKU         string `json:"sku"          db:"sku"`
}

// relationWritesApplyInMemory: a patch of a relation's membership leaves the
// same keys in the row it is applied to in memory as its update leaves in
// the pair table, for a key named twice, one already paired and one that is
// not.
func relationWritesApplyInMemory(t *testing.T, engine kit.Engine) {
	tests := []struct{ id, body string }{
		{"add", `[{"op":"add","path":"/tags","value":["c"]}]`},
		{"add_held", `[{"op":"add","path":"/tags","value":["b","c","c"]}]`},
		{"remove", `[{"op":"remove","path":"/tags","value":["a"]}]`},
		{"remove_absent", `[{"op":"remove","path":"/tags","value":["a","a","z"]}]`},
		{"remove_all", `[{"op":"remove","path":"/tags","value":["b","a"]}]`},
		{"replace", `[{"op":"replace","path":"/tags","value":["c","a","c"]}]`},
		{"replace_null", `[{"op":"replace","path":"/tags","value":null}]`},
		{"in_turn", `[{"op":"add","path":"/tags","value":["c"]},{"op":"remove","path":"/tags","value":["a","c"]},{"op":"add","path":"/tags","value":["a"]}]`},
		{"merge", `{"tags":["b","d"],"name":"two"}`},
		{"stock_add", `[{"op":"add","path":"/stock","value":[[1,"x"],[1,"y"]]}]`},
		{"stock_remove", `[{"op":"remove","path":"/stock","value":[[2,"y"],[2,"x"]]}]`},
		{"stock_replace", `[{"op":"replace","path":"/stock","value":[[2,"x"]]}]`},
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		var rows, tags, stock [][]any
		for _, tt := range tests {
			rows = append(rows, []any{tt.id, "one"})
			tags = append(tags, []any{tt.id, "a"}, []any{tt.id, "b"})
			stock = append(stock, []any{tt.id, int64(1), "x"}, []any{tt.id, int64(2), "y"})
		}
		b.Load(t, db, kit.SQLTable{Name: "mo_owners", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id"), kit.Column[string]("name").Required(),
		}}, rows)
		b.Load(t, db, kit.SQLTable{Name: "mo_owner_tags", Key: []string{"owner_id", "tag_id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("owner_id").Required(), kit.Column[string]("tag_id").Required(),
		}}, tags)
		b.Load(t, db, kit.SQLTable{Name: "mo_owner_stock", Key: []string{"owner_id", "warehouse_id", "sku"}, Columns: []kit.SQLColumn{
			kit.Column[string]("owner_id").Required(), kit.Column[int64]("warehouse_id").Required(), kit.Column[string]("sku").Required(),
		}}, stock)
		owners, err := quarry.New[memberOwner](p, "mo_owners")
		require.NoError(t, err)
		require.NoError(t, p.Check(t.Context()))

		for _, tt := range tests {
			t.Run(tt.id, func(t *testing.T) {
				parse := owners.Table().ParsePatch
				if tt.body[0] == '{' {
					parse = owners.Table().ParseMergePatch
				}
				parsed, err := parse([]byte(tt.body))
				require.NoError(t, err)
				row := memberOwner{ID: tt.id, Name: "one", Tags: []string{"a", "b"}, Stock: []memberSlot{{1, "x"}, {2, "y"}}}
				applied, err := owners.ApplyValidatedPatch(parsed, row)
				require.NoError(t, err)
				_, err = owners.Update(t.Context(), parsed, quarry.ByID(tt.id), quarry.Scope{})
				require.NoError(t, err)

				stored := kit.ColumnOf(t, b, db, "mo_owner_tags", "tag_id", "owner_id", tt.id)
				assert.ElementsMatch(t, stored, applied.Tags, "the tags the update leaves")

				var slots []memberSlot
				for _, pair := range b.TableRows(t, db, "mo_owner_stock", "owner_id", "warehouse_id", "sku") {
					owner := kit.ColumnText(t, pair[0])
					if owner != tt.id {
						continue
					}
					warehouse, ok := pair[1].(int64)
					require.True(t, ok, "%T", pair[1])
					slots = append(slots, memberSlot{warehouse, kit.ColumnText(t, pair[2])})
				}
				assert.ElementsMatch(t, slots, applied.Stock, "the stock the update leaves")
			})
		}
	})
}
