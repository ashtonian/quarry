//go:build unit || integration

package filtersql_test

import (
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

func mustListQuery(t testing.TB, fs *filter.ResourceSchema, ss *filter.SortSchema, d filtersql.Dialect) *filtersql.ListQuery {
	t.Helper()
	lq, err := filtersql.NewListQuery(fs, ss, d)
	if err != nil {
		t.Fatalf("NewListQuery: %v", err)
	}
	return lq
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
