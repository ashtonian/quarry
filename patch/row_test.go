//go:build unit

package patch_test

import (
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// createdRow is a row of each kind of column a create writes.
type createdRow struct {
	Name   string            `json:"name"   db:"name"   quarry:"patch" minlen:"2"`
	Note   *string           `json:"note"   db:"note"   quarry:"patch"`
	Rank   int32             `json:"rank"   db:"rank"   quarry:"patch" max:"9"`
	At     time.Time         `json:"at"     db:"at"     quarry:"patch"`
	Labels map[string]string `json:"labels" db:"labels" quarry:"patch" storage:"jsonb"`
	Parts  []string          `json:"parts"  db:"parts"  quarry:"patch"`
	Price  amount            `json:"price"  db:"price"  quarry:"patch"`
	Words  joined            `json:"words"  db:"words"  quarry:"patch"`
}

// createdSchema is createdRow's schema, with two relations and a field, of
// which a relation and the field have names a pointer escapes, a field with
// no column, and one no path's text can name.
func createdSchema(t *testing.T) *patch.PatchSchema {
	t.Helper()
	schema, err := patch.GeneratePatchSchema[createdRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	relation := &core.RelationSchema{JoinTable: "row_tags", SourceColumns: []string{"row_id"}, TargetColumns: []string{"tag_id"}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeInt}}}
	tags, err := patch.RelationPath(relation, patch.RelationKey{Type: reflect.TypeFor[int64]()})
	require.NoError(t, err)
	require.NoError(t, schema.AddPath("/tags", tags))
	require.NoError(t, schema.AddPath("/t~1s", tags))
	replaces := []patch.PatchOp{patch.PatchOpReplace}
	require.NoError(t, schema.AddPath("/a~1b~0c", &patch.PathSchema{AllowedOps: replaces, DataType: core.FieldTypeString, SQLColumn: "escaped"}))
	require.NoError(t, schema.AddPath("/loose", &patch.PathSchema{AllowedOps: replaces, DataType: core.FieldTypeString}))
	require.NoError(t, schema.AddPath("/nul\x00", &patch.PathSchema{AllowedOps: replaces, DataType: core.FieldTypeString, SQLColumn: "nul"}))
	return schema
}

// A new row's members store, refuse and report what the same members do as
// the replaces of a patch, which ComposePatch composes and Apply writes over
// a row of NULLs.
func TestComposeRow_IsItsMembersAsReplaces(t *testing.T) {
	anyMember, err := patch.NewPatchSchema("rows", map[string]*patch.PathSchema{
		"/*":  {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "any"},
		"/**": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "deep"},
	})
	require.NoError(t, err)
	for _, tt := range []struct {
		name    string
		schema  *patch.PatchSchema
		members map[string]any
		refused bool
	}{
		{"every kind of column", nil, map[string]any{
			"name": "pump", "note": "n", "rank": 7, "at": "2026-01-02T03:04:05.60Z",
			"labels": map[string]any{"b": "1", "a": "2"}, "parts": []any{"x", "y"}, "price": "12.50", "words": []any{"u", "v"},
		}, false},
		{"nulls", nil, map[string]any{"note": nil, "labels": nil, "parts": nil}, false},
		{"Go's nil pointers", nil, map[string]any{"note": (*string)(nil), "labels": (*map[string]string)(nil), "parts": (*[]string)(nil)}, false},
		{"a relation", nil, map[string]any{"name": "pump", "tags": []any{3, 1, 3}}, false},
		{"a relation of no targets", nil, map[string]any{"tags": []any{}}, false},
		{"names a pointer escapes", nil, map[string]any{"a/b~c": "v", "t/s": []any{2}}, false},
		{"a name only a pattern covers", anyMember, map[string]any{"free": "v"}, false},
		{"a name spelled as a wildcard", anyMember, map[string]any{"*": "v"}, false},
		{"a name spelled as the wildcard of any depth", anyMember, map[string]any{"**": "v"}, false},
		{"no members", nil, map[string]any{}, false},
		{"no members at all", nil, nil, true},
		{"values out of bounds", nil, map[string]any{"rank": 10, "name": "p"}, true},
		{"members no field has", nil, map[string]any{"zz": 1, "a/x": 2, "name": "pump"}, true},
		{"a name that is no text", nil, map[string]any{"\xff": 1, "a\x00b": 2}, true},
		{"a field no path's text can name", nil, map[string]any{"nul\x00": "v"}, true},
		{"a null the column refuses", nil, map[string]any{"name": nil}, true},
		{"a nil pointer the column refuses", nil, map[string]any{"name": (*string)(nil)}, true},
		{"a field with no column", nil, map[string]any{"loose": "v"}, true},
		{"a relation's key no store holds", nil, map[string]any{"tags": []any{uint64(math.MaxUint64)}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schema := tt.schema
			if schema == nil {
				schema = createdSchema(t)
			}
			created, createErr := patch.ParseCreateMembers(tt.members, schema, nil)
			replaces := make([]patch.RawPatchOp, 0, len(tt.members))
			for _, name := range slices.Sorted(maps.Keys(tt.members)) {
				replaces = append(replaces, patch.RawPatchOp{Op: string(patch.PatchOpReplace), Path: core.FormatPointer(name), Value: tt.members[name], HasValue: true})
			}
			replaced, replaceErr := patch.NewParser(schema, nil).ParseMembers(replaces)
			if tt.members == nil {
				require.ErrorContains(t, createErr, "a document's members are an object")
				return
			}
			if replaceErr != nil {
				require.True(t, tt.refused)
				require.EqualError(t, createErr, replaceErr.Error())
				return
			}
			require.NoError(t, createErr)
			assert.Equal(t, replaced.Operations(), created.Operations())
			assert.Equal(t, replaced.AffectedPaths(), created.AffectedPaths())
			assert.Equal(t, replaced.AuditInfo(), created.AuditInfo())
			for _, path := range []string{"", "/name", "/labels", "/labels/a", "/tags", "/a~1b~0c", "/free", "/absent", "name"} {
				assert.Equal(t, replaced.WritesTo(path), created.WritesTo(path), path)
			}
			for _, catalog := range []map[string]core.CatalogColumn{nil, {"words": {Type: "text[]", Base: "text[]"}}} {
				row := map[string]any{}
				relations, rowErr := patch.ComposeRow(row, created, catalog)
				composed, err := patch.ComposePatch(replaced, patch.WithCatalogColumns(catalog))
				if err != nil {
					require.True(t, tt.refused)
					require.EqualError(t, rowErr, err.Error())
					continue
				}
				require.NoError(t, rowErr)
				require.False(t, tt.refused)
				write, err := composed.Apply(func(string) (any, bool) { return nil, true })
				require.NoError(t, err)
				stored := map[string]any{}
				for i, column := range composed.Columns() {
					stored[column] = write.Values[i]
				}
				assert.Equal(t, stored, row)
				assert.Equal(t, composed.RelationOps(), relations)
			}
		})
	}
}

// ComposeRow composes what ParseCreateMembers parsed and nothing else: a
// patch may merge into, append to or clear what a row holds, and a new row
// holds nothing.
func TestComposeRow_RefusesWhatIsNoRow(t *testing.T) {
	schema := createdSchema(t)
	merged, err := patch.ParseMergePatch([]byte(`{"name":"pump"}`), schema, nil)
	require.NoError(t, err)
	_, err = patch.ComposeRow(map[string]any{}, merged, nil)
	require.ErrorContains(t, err, "not the members of a new row")
	_, err = patch.ComposeRow(map[string]any{}, nil, nil)
	require.ErrorIs(t, err, patch.ErrUnparsed)
}

// A schema's paths changed after it is made are the ones a create resolves
// its members against.
func TestParseCreateMembers_ResolvesTheSchemasCurrentPaths(t *testing.T) {
	schema := createdSchema(t)
	members := map[string]any{"rank": 12}
	_, err := patch.ParseCreateMembers(members, schema, nil)
	require.Error(t, err)
	require.NoError(t, schema.UpdatePath("/rank", func(ps *patch.PathSchema) { ps.Validators, ps.Bounds = nil, core.Bounds{} }))
	_, err = patch.ParseCreateMembers(members, schema, nil)
	require.NoError(t, err)
	_, err = patch.ParseCreateMembers(members, schema.Clone(), nil)
	require.NoError(t, err)
}
