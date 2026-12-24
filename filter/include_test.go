//go:build unit

package filter_test

import (
	"encoding/json"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/stretchr/testify/require"
)

func TestPageSetInclude_ReplacesAndClearsOneField(t *testing.T) {
	page := filter.Page[string]{}
	filter.SetInclude(&page, "tags", filter.IncludeRows{IDs: map[string][]string{"a": {"old"}}, Truncated: []string{"a"}})
	filter.SetInclude(&page, "children", filter.IncludeRows{IDs: map[string][]string{"a": {"child"}}, Truncated: []string{"a"}})
	filter.SetInclude(&page, "tags", filter.IncludeRows{IDs: map[string][]string{"b": {"new"}}})
	require.Equal(t, map[string]map[string][]string{"tags": {"b": {"new"}}, "children": {"a": {"child"}}}, page.Relations)
	require.Equal(t, map[string][]string{"children": {"a"}}, page.Truncated)
	filter.SetInclude(&page, "tags", filter.IncludeRows{})
	require.Equal(t, map[string]map[string][]string{"children": {"a": {"child"}}}, page.Relations)
	require.Equal(t, map[string][]string{"children": {"a"}}, page.Truncated)
	filter.SetInclude(&page, "children", filter.IncludeRows{})
	body, err := json.Marshal(page)
	require.NoError(t, err)
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &wire))
	require.NotContains(t, wire, "_relations")
	require.NotContains(t, wire, "_truncated")
}

type widgetIncludable struct {
	ID   string   `db:"id" json:"id" quarry:"filter"`
	Tags []string `db:"-" json:"-" quarry:"filter,include" filter_ops:"eq,in" relation:"widget_tags,widget_id,tag_id,id,tenant_id"`
}

func TestGenerateFilterSchema_IncludableTagSets_Includable(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[widgetIncludable](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	tags := schema.Fields["tags"]
	if !tags.Includable {
		t.Errorf("expected Includable=true on quarry:\"filter,include\" field")
	}
}

// withOwnerKeys gives every relation field the owner's string key as its
// correlation field, as quarry.New does.
func withOwnerKeys(schema *filter.ResourceSchema) {
	for _, f := range schema.Fields {
		if f.Relation != nil && f.RelatedBy == nil {
			for _, key := range f.Relation.OwnerColumns() {
				f.RelatedBy = append(f.RelatedBy, &filter.FieldSchema{ExternalName: key, Table: schema.Name, Column: key, DataType: core.FieldTypeString})
			}
		}
	}
}
