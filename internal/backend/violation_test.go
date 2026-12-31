//go:build unit

package backend

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// A NOT NULL violation names the member a body of the write gives its
// column's value by, for a column of the resource's own table alone.
func TestConstraintError_NamesTheMemberOfANotNullColumn(t *testing.T) {
	res := &Resource{Table: "items"}
	members := map[string]string{"title": "name", "note": "note"}
	for _, tc := range []struct {
		name    string
		v       Violation
		members map[string]string
		want    string
	}{
		{"a member's column", Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"title"}}, members, "name"},
		{"the resource's table named", Violation{Kind: quarryerr.ConstraintNotNull, Table: "items", Columns: []string{"title"}}, members, "name"},
		{"another table's column of the same name", Violation{Kind: quarryerr.ConstraintNotNull, Table: "item_tags", Columns: []string{"title"}}, members, ""},
		{"a column no member is stored in", Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"stamp"}}, members, ""},
		{"no column reported", Violation{Kind: quarryerr.ConstraintNotNull}, members, ""},
		{"a write no body gives values to", Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"title"}}, nil, ""},
		{"another kind", Violation{Kind: quarryerr.ConstraintCheck, Columns: []string{"title"}}, members, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.v.Err = assert.AnError
			got := res.ConstraintError(tc.v, "", 2, tc.members)
			want := &quarryerr.ConstraintError{Table: "items", Kind: tc.v.Kind, Columns: tc.v.Columns, Member: tc.want, Index: 2, Err: assert.AnError}
			assert.Equal(t, want, got)
		})
	}
}

// The members an update gives values to are those its patches write, a
// path below a member writing it; a member no patch writes keeps the
// value it had.
func TestWriteMembers_Patched(t *testing.T) {
	members := WriteMembers{
		Create: map[string]string{"sku": "sku"},
		Update: map[string]string{"title": "name", "note": "note", "attrs": "attrs"},
	}
	replace := []patch.PatchOp{patch.PatchOpReplace}
	schema, err := patch.NewPatchSchema("items", map[string]*patch.PathSchema{
		"/name":     {AllowedOps: replace, DataType: core.FieldTypeString, SQLColumn: "title"},
		"/note":     {AllowedOps: replace, DataType: core.FieldTypeString, SQLColumn: "note"},
		"/sku":      {AllowedOps: replace, DataType: core.FieldTypeString, SQLColumn: "sku"},
		"/tags":     {AllowedOps: replace, DataType: core.FieldTypeString, SQLColumn: "tags"},
		"/attrs/**": {AllowedOps: replace, DataType: core.FieldTypeAny, SQLColumn: "attrs"},
	})
	require.NoError(t, err)
	parser := patch.NewParser(schema, nil)
	writing := func(paths ...string) *patch.ParsedPatch {
		ops := make([]patch.RawPatchOp, len(paths))
		for i, path := range paths {
			ops[i] = patch.RawPatchOp{Op: "replace", Path: path, Value: "x", HasValue: true}
		}
		p, err := parser.ParseOps(ops)
		require.NoError(t, err)
		return p
	}
	for _, tc := range []struct {
		name    string
		patches []*patch.ParsedPatch
		want    map[string]string
	}{
		{"a member written whole", []*patch.ParsedPatch{writing("/name")}, map[string]string{"title": "name"}},
		{"a member written below", []*patch.ParsedPatch{writing("/attrs/color/0")}, map[string]string{"attrs": "attrs"}},
		{"every patch of a batch", []*patch.ParsedPatch{writing("/name"), writing("/note")}, map[string]string{"title": "name", "note": "note"}},
		{"a path of no member's column", []*patch.ParsedPatch{writing("/tags", "/sku")}, map[string]string{}},
		{"no patch", nil, map[string]string{}},
		{"a patch that is nil", []*patch.ParsedPatch{nil}, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, members.Patched(tc.patches...))
		})
	}
}
