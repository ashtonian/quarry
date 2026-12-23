//go:build unit

package filtersql

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

func policySchema() *filter.ResourceSchema {
	schema := &filter.ResourceSchema{
		Name:       "items",
		PrimaryKey: []string{"id"},
		Fields: map[string]*filter.FieldSchema{
			"name": {ExternalName: "name", Column: "name", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
		},
		SystemFields: map[string]*filter.FieldSchema{
			"id":         {ExternalName: "id", Column: "id", DataType: core.FieldTypeUUID, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
			"created_at": {ExternalName: "created_at", Column: "created_at", DataType: core.FieldTypeTimestamp},
			"deleted_at": {ExternalName: "deleted_at", Column: "deleted_at", DataType: core.FieldTypeTimestamp},
		},
	}
	return schema
}

func buildPolicy(t *testing.T, lq *ListQuery, cs ...*filter.PolicyConstraint) (*ListResult, error) {
	t.Helper()
	policy, err := lq.Build(ListPolicy(&filter.PolicyConstraints{Constraints: cs}))
	return policy, err
}

// Policy values reach the dialect in the canonical form request values have.
func TestPolicyConstraints_NormalizeValues(t *testing.T) {
	id := uuid.MustParse("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11")
	anchor := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	local := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	lq := policyListQuery(t, SQLiteDialect{}).WithFilterConfig(&core.ParserConfig{Clock: func() time.Time { return anchor }})

	tests := []struct {
		name  string
		c     *filter.PolicyConstraint
		where string
		args  []any
	}{
		{"uuid text canonical", &filter.PolicyConstraint{Field: "id", Operator: filter.OpEq, Value: "A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11"}, `"id" = ?1`, []any{id.String()}},
		{"typed uuid list", &filter.PolicyConstraint{Field: "id", Operator: filter.OpIn, Value: []uuid.UUID{id}}, `"id" IN (SELECT +value AS v FROM json_each(?1))`, []any{`["` + id.String() + `"]`}},
		{"time to UTC text", &filter.PolicyConstraint{Field: "created_at", Operator: filter.OpGte, Value: local}, `"created_at" >= ?1`, []any{"2026-01-02T02:04:05.000000000Z"}},
		{"relative time on the list clock", &filter.PolicyConstraint{Field: "created_at", Operator: filter.OpGte, Value: "now-1d"}, `"created_at" >= ?1`, []any{"2026-02-28T12:00:00.000000000Z"}},
		{"null drops its value", &filter.PolicyConstraint{Field: "deleted_at", Operator: filter.OpNull, Value: true}, `"deleted_at" IS NULL`, []any{}},
		{"null false is not null", &filter.PolicyConstraint{Field: "deleted_at", Operator: filter.OpNull, Value: false}, `"deleted_at" IS NOT NULL`, []any{}},
		{"not null false is null", &filter.PolicyConstraint{Field: "deleted_at", Operator: filter.OpNotNull, Value: false}, `"deleted_at" IS NULL`, []any{}},
		{"null without a value", &filter.PolicyConstraint{Field: "deleted_at", Operator: filter.OpNull}, `"deleted_at" IS NULL`, []any{}},
		{"exists is not null", &filter.PolicyConstraint{Field: "deleted_at", Operator: filter.OpExists, Value: true}, `"deleted_at" IS NOT NULL`, []any{}},
		{"declared operators do not bind policies", &filter.PolicyConstraint{Field: "id", Operator: filter.OpNin, Value: []any{id}}, `"id" NOT IN (SELECT +value AS v FROM json_each(?1))`, []any{`["` + id.String() + `"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := buildPolicy(t, lq, tt.c)
			require.NoError(t, err)
			assert.Equal(t, tt.where, res.Where)
			assert.Equal(t, tt.args, res.Args)
		})
	}
}

// Request limits bound callers, not policies: an allow-list may exceed MaxArraySize.
func TestPolicyConstraints_ListsAreUnbounded(t *testing.T) {
	ids := make([]string, core.DefaultConfig().MaxArraySize+50)
	for i := range ids {
		ids[i] = uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "item-%d", i)).String()
	}
	res, err := buildPolicy(t, policyListQuery(t, PostgresDialect{}), &filter.PolicyConstraint{Field: "id", Operator: filter.OpIn, Value: ids})
	require.NoError(t, err)
	assert.Equal(t, []any{pgArray(ids)}, res.Args, "one parameter holds the whole set")
}

// A value no row can hold compiles to unknown when the constraint asks: the
// alternative holding it admits no row, and its negation excludes the rows
// the rest of the negated group matches.
func TestPolicyConstraints_UnknownIfInvalid(t *testing.T) {
	lq := policyListQuery(t, SQLiteDialect{})
	for _, c := range []*filter.PolicyConstraint{
		{Field: "id", Operator: filter.OpEq, Value: "not-a-uuid", UnknownIfInvalid: true},
		{Field: "id", Operator: filter.OpLike, Value: "a%", UnknownIfInvalid: true},
		{Field: "id", Operator: filter.OpIn, Value: []any{"not-a-uuid"}, UnknownIfInvalid: true, Negate: true},
	} {
		res, err := buildPolicy(t, lq, c)
		require.NoError(t, err)
		assert.Equal(t, "NULL", res.Where)
		assert.Empty(t, res.Args)
	}

	res, err := lq.Build(ListPolicy(&filter.PolicyConstraints{Not: true, Constraints: []*filter.PolicyConstraint{
		{Field: "name", Operator: filter.OpEq, Value: "x"},
		{Field: "id", Operator: filter.OpEq, Value: "not-a-uuid", UnknownIfInvalid: true},
	}}))
	require.NoError(t, err)
	assert.Equal(t, `NOT (("name" = ?1 AND NULL))`, res.Where)

	_, err = filter.ApplyPolicyConstraints(policySchema(), nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
		{Field: "owner", Operator: filter.OpEq, Value: "x", UnknownIfInvalid: true},
	}})
	assert.Error(t, err, "an unknown field is the caller's error, never unknown")
}

func policyListQuery(t *testing.T, d Dialect) *ListQuery {
	t.Helper()
	lq, err := NewListQuery(policySchema(), nil, d)
	require.NoError(t, err)
	return lq
}
