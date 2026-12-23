//go:build unit

package filter_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

const (
	pgTagCount = "SELECT count(*) FROM tags WHERE tags.item_id = items.id"
	labelExpr  = "lower(items.label)"
)

// computedItems computes count through countSQL, the tag count in the
// dialect the schema compiles for, and name alike in every dialect.
func computedItems(countSQL string) (*filter.ResourceSchema, *filter.SortSchema, *filter.SearchSchema) {
	fs := testSchema()
	fs.Fields["count"].Facetable = true
	fs.Computed = []filter.ComputedColumn{
		{Column: "count", SQL: countSQL},
		{Column: "name", SQL: labelExpr},
	}
	ss := testSortSchema()
	ss.Fields["count"] = &filter.SortFieldSchema{Table: "items", Column: "count", DataType: core.FieldTypeInt}
	searchSchema := testSearchSchema()
	return fs, ss, searchSchema
}

// A copy computes what the schema computes.
func TestComputed_Clone(t *testing.T) {
	fs, _, _ := computedItems(pgTagCount)
	clone := fs.Clone()
	clone.Computed[0].Column = "other"
	assert.Equal(t, "count", fs.Computed[0].Column)
	exprs := fs.Clone().ComputedSQL()
	assert.Equal(t, map[string]string{"count": "(" + pgTagCount + ")", "name": "(" + labelExpr + ")"}, exprs)
}
