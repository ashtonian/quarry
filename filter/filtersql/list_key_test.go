//go:build unit

package filtersql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// A list query cannot exist without a key it can end every keyset on: a
// typed column the schemas name.
func TestNewListQuery_RequiresATypedKey(t *testing.T) {
	keyed := func(edit func(s *filter.ResourceSchema)) *filter.ResourceSchema {
		s := testSchema()
		edit(s)
		return s
	}
	for name, tc := range map[string]struct {
		schema *filter.ResourceSchema
		sorts  *filter.SortSchema
		want   string
	}{
		"no schema":       {nil, nil, "needs a filter schema"},
		"no key":          {keyed(func(s *filter.ResourceSchema) { s.PrimaryKey = nil }), nil, "declares no key"},
		"no such field":   {keyed(func(s *filter.ResourceSchema) { s.PrimaryKey = []string{"id; DROP TABLE items"} }), nil, "is no sort, filter or system field's"},
		"repeated column": {keyed(func(s *filter.ResourceSchema) { s.PrimaryKey = []string{"id", "id"} }), nil, `key column "id" is listed twice`},
		"empty column":    {keyed(func(s *filter.ResourceSchema) { s.PrimaryKey = []string{"id", ""} }), nil, "empty key column"},
		"second unknown":  {keyed(func(s *filter.ResourceSchema) { s.PrimaryKey = []string{"id", "nope"} }), nil, `key column "nope" is no sort, filter or system field's`},
		"untyped":         {keyed(func(s *filter.ResourceSchema) { s.SystemFields["id"].DataType = "" }), nil, "declares no type"},
		"interval":        {keyed(func(s *filter.ResourceSchema) { s.SystemFields["id"].DataType = core.FieldTypeInterval }), nil, `key "id" is interval`},
		"computed": {keyed(func(s *filter.ResourceSchema) {
			s.Computed = []filter.ComputedColumn{{Column: "id", SQL: "lower(items.id)"}}
		}), nil, `key "id" is computed`},
		"only a field of the column's name": {keyed(func(s *filter.ResourceSchema) {
			delete(s.SystemFields, "id")
			s.Fields["id"] = &filter.FieldSchema{ExternalName: "id", Table: "items", Column: "ext_id", DataType: core.FieldTypeString}
		}), &filter.SortSchema{Fields: map[string]*filter.SortFieldSchema{
			"id": {Table: "items", Column: "ext_id", DataType: core.FieldTypeString},
		}}, `key column "id" is no sort, filter or system field's`},
	} {
		t.Run(name, func(t *testing.T) {
			lq, err := filtersql.NewListQuery(tc.schema, tc.sorts, filtersql.Postgres(filtersql.PostgresConfig{}))
			assert.Nil(t, lq)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

type walkItem struct {
	ID   int64  `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter,sort"`
}
