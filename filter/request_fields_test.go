//go:build unit

package filter_test

import (
	"maps"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

type parityItem struct {
	Status string    `json:"status" db:"status" quarry:"filter" filter_ops:"eq,ne,gt,gte,lt,lte,in,nin,like,ilike,contains,null,not_null"`
	Count  int64     `json:"count"  db:"count"  quarry:"filter" filter_ops:"eq,ne,gt,gte,lt,lte,in,nin,null,not_null"`
	At     time.Time `json:"at"     db:"at"     quarry:"filter" filter_ops:"eq,gt,null"`
}

// paritySchema is parityItem's filter schema with the system fields a
// resource declares: its key, tenant and soft-delete columns.
func paritySchema(t *testing.T) *filter.ResourceSchema {
	t.Helper()
	s, err := filter.GenerateFilterSchema[parityItem](core.NewSchemaGenerator())
	require.NoError(t, err)
	s.PrimaryKey = []string{"id"}
	s.SystemFields = map[string]*filter.FieldSchema{
		"id": {ExternalName: "id", Table: "parity_items", Column: "id", DataType: core.FieldTypeString,
			AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpGt, filter.OpLt, filter.OpGte, filter.OpLte, filter.OpIn}},
		"tenant_id": {ExternalName: "tenant_id", Table: "parity_items", Column: "tenant_id", DataType: core.FieldTypeString,
			AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn}},
		"deleted_at": {ExternalName: "deleted_at", Table: "parity_items", Column: "deleted_at", DataType: core.FieldTypeTimestamp,
			AllowedOperators: []filter.FilterOperator{filter.OpNull, filter.OpNotNull}},
	}
	return s
}

func errorCode(t *testing.T, err error) string {
	t.Helper()
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	return pe.Code
}

// A request names the key; the tenant and soft-delete columns stay policy
// fields, in both grammars.
func TestRequestFields_SystemFields(t *testing.T) {
	schema := paritySchema(t)
	for _, name := range []string{"tenant_id", "deleted_at"} {
		_, err := filter.NewFilterParser(schema, nil).Parse(`{"` + name + `":{"$null":true}}`)
		assert.Equal(t, quarryerr.CodeUnknownField.String(), errorCode(t, err), name)
		_, err = queryParams(t, schema).Parse(url.Values{name + "_null": {"true"}})
		assert.Equal(t, quarryerr.CodeUnknownField.String(), errorCode(t, err), name)
	}
	f, ok := schema.RequestField("id")
	require.True(t, ok)
	assert.Same(t, schema.SystemFields["id"], f)
	_, ok = schema.RequestField("tenant_id")
	assert.False(t, ok)
}

// The tenant column of a key is a request field only where a field
// declares it; a policy and a keyset resolve it either way.
func TestRequestFields_TenantInTheKey(t *testing.T) {
	schema := paritySchema(t)
	schema.PrimaryKey = []string{"tenant_id", "id"}
	schema.TenantColumn = "tenant_id"
	_, ok := schema.RequestField("tenant_id")
	assert.False(t, ok)
	for name := range schema.RequestFields() {
		assert.NotEqual(t, "tenant_id", name)
	}
	_, ok = schema.RequestField("id")
	assert.True(t, ok)
	policed, ok, err := schema.PolicyField("tenant_id")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Same(t, schema.SystemFields["tenant_id"], policed)

	tagged := &filter.FieldSchema{ExternalName: "tenant_id", Column: "tenant_id", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}}
	schema.Fields["tenant_id"] = tagged
	f, ok := schema.RequestField("tenant_id")
	require.True(t, ok)
	assert.Same(t, tagged, f)
}

// A tenant column that is the whole key is the rows' only name, so a request
// names it, in both grammars, and the schema document lists it.
func TestRequestFields_TenantIsTheKey(t *testing.T) {
	schema := paritySchema(t)
	schema.PrimaryKey = []string{"tenant_id"}
	schema.TenantColumn = "tenant_id"
	f, ok := schema.RequestField("tenant_id")
	require.True(t, ok)
	assert.Same(t, schema.SystemFields["tenant_id"], f)
	listed := maps.Collect(schema.RequestFields())
	assert.Same(t, f, listed["tenant_id"])
	_, err := filter.NewFilterParser(schema, nil).Parse(`{"tenant_id":"t1"}`)
	require.NoError(t, err)
	_, err = queryParams(t, schema).Parse(url.Values{"tenant_id": {"t1"}})
	require.NoError(t, err)
}
