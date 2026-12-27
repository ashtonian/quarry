//go:build unit

package filter

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

// aliasedKeySchema declares its key column, id, as the field key alone, and
// another column as the field id.
func aliasedKeySchema() *ResourceSchema {
	schema := &ResourceSchema{Name: "items", PrimaryKey: []string{"id"}, Fields: map[string]*FieldSchema{
		"key": {ExternalName: "key", Table: "items", Column: "id", DataType: core.FieldTypeInt, NumberKind: reflect.Int64},
		"id":  {ExternalName: "id", Table: "items", Column: "ext_id", DataType: core.FieldTypeString},
	}}
	return schema
}

func TestResourceSchema_FieldByColumn(t *testing.T) {
	schema := aliasedKeySchema()
	schema.Fields["doc.id"] = &FieldSchema{ExternalName: "doc.id", Column: "doc", Path: &JSONPath{Column: "doc", Segments: []string{"id"}}}
	schema.Fields["owner"] = &FieldSchema{ExternalName: "owner", Column: "owner_id", Relation: &core.RelationSchema{}}

	field, ok := schema.FieldByColumn("id")
	require.True(t, ok)
	assert.Equal(t, "key", field.ExternalName)
	for _, column := range []string{"key", "doc", "owner_id", ""} {
		_, ok = schema.FieldByColumn(column)
		assert.False(t, ok, "%q is no field's own column", column)
	}
}

// A sort field covers a tie-breaker by reading its column, not by having its
// name.
func TestKeyset_CoversATieBreakerByColumn(t *testing.T) {
	id := CursorKey{Name: "id", Table: "items", Column: "id", DataType: core.FieldTypeInt}
	column := func(name string) *SortFieldSchema {
		field := &SortFieldSchema{Table: "items", Column: name, DataType: core.FieldTypeInt}
		return field
	}
	for name, tc := range map[string]struct {
		field *SortFieldSchema
		want  []string
	}{
		"key":     {column("id"), []string{"id"}},
		"id":      {column("ext_id"), []string{"ext_id", "id"}},
		"id.path": {&SortFieldSchema{Table: "items", Column: "id", Path: &JSONPath{Column: "id", Segments: []string{"path"}}}, []string{"id", "id"}},
	} {
		sort := &SortResult{Fields: []SortField{{Name: name, Schema: tc.field, Direction: SortDesc}}}
		keys := Keyset(sort, id)
		columns := make([]string, len(keys))
		for i, k := range keys {
			columns[i] = k.Column
			assert.Equal(t, SortDesc, k.Direction, name)
		}
		assert.Equal(t, tc.want, columns, name)
	}
}

// A key comparison on a relation tests the target's field over the key
// column, not the field of the column's name.
func TestRelatedShorthand_FindsTheTargetKeyByColumn(t *testing.T) {
	items := &FieldSchema{
		ExternalName: "items", Related: aliasedKeySchema(),
		Relation: &core.RelationSchema{Kind: core.HasMany, JoinTable: "items", SourceColumns: []string{"owner_id"}, TargetColumns: []string{"id"}},
	}
	some, err := RelatedShorthand(&FilterNode{Field: items, Op: OpEq, Value: int64(5)})
	require.NoError(t, err)
	require.Len(t, some.Children, 1)
	assert.Equal(t, "key", some.Children[0].Field.ExternalName)
}
