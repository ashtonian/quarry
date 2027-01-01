//go:build unit

package patch_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

type membershipRow struct {
	ID     string          `json:"id" db:"id"`
	Name   string          `json:"name" db:"name" quarry:"patch"`
	Doc    map[string]any  `json:"doc" db:"doc" quarry:"patch"`
	Tags   []string        `json:"tags" db:"-" quarry:"patch" relation:"row_tags,row_id,tag_id"`
	Groups []int64         `json:"groups" db:"-" quarry:"patch" relation:"row_groups,row_id,group_id"`
	Stock  []membershipKey `json:"stock" db:"-" quarry:"patch" relation:"row_stock,row_id,warehouse_id+sku"`
	Hidden []string        `json:"-" db:"-" quarry:"patch" relation_name:"labels" relation:"row_labels,row_id,label"`
}

type membershipKey struct {
	WarehouseID int64  `json:"warehouse_id,string" db:"warehouse_id"`
	SKU         string `db:"sku"`
}

// A relation's add and remove name keys to add to or take from its set, as
// the pair rows an update writes hold it: each key once, compared as the
// target's keys are, and applied in the patch's order beside operations
// that write the row's document.
func TestApplier_ChangesARelationsMembership(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[membershipRow](gen)
	require.NoError(t, err)
	require.NoError(t, schema.AddPath("/doc/*", &patch.PathSchema{AllowedOps: []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpCopy}, DataType: core.FieldTypeAny, SQLColumn: "doc"}))
	parser := patch.NewParser(schema, nil)
	applier, err := patch.NewApplier[membershipRow](gen, nil)
	require.NoError(t, err)
	given := func() membershipRow {
		row := membershipRow{
			ID:     "r1",
			Name:   "n",
			Doc:    map[string]any{"k": "v"},
			Tags:   []string{"a", "b"},
			Groups: []int64{1, 2},
			Stock:  []membershipKey{{1, "x"}, {2, "y"}},
			Hidden: []string{"l"},
		}
		return row
	}
	tests := []struct {
		name, body string
		want       func(row *membershipRow)
	}{
		{"an add", `[{"op":"add","path":"/tags","value":["c"]}]`,
			func(row *membershipRow) { row.Tags = []string{"a", "b", "c"} }},
		{"an add of keys held and named twice", `[{"op":"add","path":"/tags","value":["b","c","c"]}]`,
			func(row *membershipRow) { row.Tags = []string{"a", "b", "c"} }},
		{"a remove", `[{"op":"remove","path":"/tags","value":["a"]}]`,
			func(row *membershipRow) { row.Tags = []string{"b"} }},
		{"a remove of keys absent and named twice", `[{"op":"remove","path":"/tags","value":["a","a","z"]}]`,
			func(row *membershipRow) { row.Tags = []string{"b"} }},
		{"a remove of every key", `[{"op":"remove","path":"/tags","value":["b","a"]}]`,
			func(row *membershipRow) { row.Tags = []string{} }},
		{"a replace naming a key twice", `[{"op":"replace","path":"/tags","value":["c","c","a"]}]`,
			func(row *membershipRow) { row.Tags = []string{"c", "a"} }},
		{"a replace by null", `[{"op":"replace","path":"/tags","value":null}]`,
			func(row *membershipRow) { row.Tags = []string{} }},
		{"operations in turn", `[{"op":"add","path":"/tags","value":["c"]},{"op":"remove","path":"/tags","value":["a","c"]},{"op":"add","path":"/tags","value":["a"]}]`,
			func(row *membershipRow) { row.Tags = []string{"b", "a"} }},
		{"keys that are numbers", `[{"op":"add","path":"/groups","value":[2,3]}]`,
			func(row *membershipRow) { row.Groups = []int64{1, 2, 3} }},
		{"keys of several columns", `[{"op":"add","path":"/stock","value":[["2","y"],["2","x"]]},{"op":"remove","path":"/stock","value":[["1","x"]]}]`,
			func(row *membershipRow) { row.Stock = []membershipKey{{2, "y"}, {2, "x"}} }},
		{"a relation the JSON tag hides", `[{"op":"add","path":"/labels","value":["m"]}]`,
			func(row *membershipRow) { row.Hidden = []string{"l", "m"} }},
		{"beside a write of a document's member", `[{"op":"add","path":"/tags","value":["c"]},{"op":"copy","from":"/tags","path":"/doc/t"},{"op":"remove","path":"/tags","value":["a"]}]`,
			func(row *membershipRow) {
				row.Tags = []string{"b", "c"}
				row.Doc = map[string]any{"k": "v", "t": []any{"a", "b", "c"}}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.Parse([]byte(tt.body))
			require.NoError(t, err)
			row, want := given(), given()
			tt.want(&want)
			applied, err := applier.Apply(parsed, row)
			require.NoError(t, err)
			assert.Equal(t, want, applied)
			assert.Equal(t, given(), row, "the caller's row")
		})
	}
}

// A key no store holds names no target, so it is refused as the update
// refuses it.
func TestApplier_RefusesAMembershipKeyNoStoreHolds(t *testing.T) {
	type row struct {
		ID     string   `json:"id" db:"id"`
		Groups []uint64 `json:"groups" db:"-" quarry:"patch" relation:"row_groups,row_id,group_id"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[row](gen)
	require.NoError(t, err)
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"add","path":"/groups","value":[18446744073709551615]}]`))
	require.NoError(t, err)
	applier, err := patch.NewApplier[row](gen, nil)
	require.NoError(t, err)
	_, err = applier.Apply(parsed, row{ID: "r1"})
	requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
}

// A relation no field of the row holds, as one declared between resources,
// has no set in memory to change: the apply says so.
func TestApplier_RefusesAMembershipTheRowDoesNotHold(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[membershipRow](gen)
	require.NoError(t, err)
	rel, err := core.ParseRelationTag("row_marks,row_id,mark_id")
	require.NoError(t, err)
	marks, err := patch.RelationPath(rel, patch.RelationKey{Type: reflect.TypeFor[string]()})
	require.NoError(t, err)
	require.NoError(t, schema.AddPath("/marks", marks))
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"add","path":"/marks","value":["m"]}]`))
	require.NoError(t, err)
	applier, err := patch.NewApplier[membershipRow](gen, nil)
	require.NoError(t, err)
	_, err = applier.Apply(parsed, membershipRow{ID: "r1"})
	requireCode(t, err, quarryerr.CodePatchFieldNotFound.String())
}
