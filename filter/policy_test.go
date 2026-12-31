//go:build unit

package filter

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

func policySchema() *ResourceSchema {
	schema := &ResourceSchema{
		Name:       "items",
		PrimaryKey: []string{"id"},
		Fields: map[string]*FieldSchema{
			"name":   {ExternalName: "name", Column: "name", DataType: core.FieldTypeString, AllowedOperators: []FilterOperator{OpEq}},
			"scores": {ExternalName: "scores", Column: "scores", DataType: core.FieldTypeArray, Elem: core.FieldTypeInt, NumberKind: reflect.Int64},
			"owners": {ExternalName: "owners", Relation: &core.RelationSchema{}},
		},
		SystemFields: map[string]*FieldSchema{
			"id":         {ExternalName: "id", Column: "id", DataType: core.FieldTypeUUID, AllowedOperators: []FilterOperator{OpEq}},
			"created_at": {ExternalName: "created_at", Column: "created_at", DataType: core.FieldTypeTimestamp},
			"deleted_at": {ExternalName: "deleted_at", Column: "deleted_at", DataType: core.FieldTypeTimestamp},
		},
	}
	return schema
}

// A policy the schema cannot compile is the server's fault: ErrPolicyInvalid,
// never an Error, whose code would answer the request as at fault. The
// message names the field and what is wrong with it.
func TestPolicyConstraints_Rejects(t *testing.T) {
	tests := []struct {
		name string
		c    *PolicyConstraint
		want string
	}{
		{"malformed uuid", &PolicyConstraint{Field: "id", Operator: OpEq, Value: "not-a-uuid"}, `field "id": `},
		{"operator outside the type", &PolicyConstraint{Field: "id", Operator: OpLike, Value: "a%"}, "operator 'like' does not apply"},
		{"exists without a boolean", &PolicyConstraint{Field: "deleted_at", Operator: OpExists, Value: "yes"}, "$exists requires a boolean value"},
		{"unknown field", &PolicyConstraint{Field: "owner", Operator: OpEq, Value: "x"}, `field "owner" is not a field of`},
		{"a list of elements", &PolicyConstraint{Field: "scores", Operator: OpSome, Value: []int64{5, 6}}, "compares each element with one value, not a list"},
		{"a list of one element", &PolicyConstraint{Field: "scores", Operator: OpEvery, Value: []int64{5}}, "compares each element with one value, not a list"},
		{"no element", &PolicyConstraint{Field: "scores", Operator: OpNone}, `field "scores": `},
		{"a condition on an element", &PolicyConstraint{Field: "scores", Operator: OpSome, Value: map[string]any{"$gt": 5}}, `field "scores": `},
		{"an element of another type", &PolicyConstraint{Field: "scores", Operator: OpSome, Value: "high"}, `field "scores": `},
		{"a relation's rows", &PolicyConstraint{Field: "owners", Operator: OpSome, Value: "x"}, "takes a filter, which a constraint cannot hold"},
		{"a relation's row", &PolicyConstraint{Field: "owners", Operator: OpIs, Value: "x"}, "takes a filter, which a constraint cannot hold"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ApplyPolicyConstraints(policySchema(), nil, &PolicyConstraints{Constraints: []*PolicyConstraint{tt.c}})
			require.ErrorIs(t, err, ErrPolicyInvalid)
			require.ErrorContains(t, err, tt.want)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError, "%v", err)
		})
	}
}

func TestEscapeLike(t *testing.T) {
	assert.Equal(t, `50\%\_off\\`, EscapeLike(`50%_off\`))
}

// A negated empty group is refused wherever it stands: alone, merged into
// another policy or composed into a repository read. Nothing drops it as
// empty first, which would admit every row.
func TestPolicyConstraints_NegatedEmptyGroupIsRefused(t *testing.T) {
	name := &PolicyConstraints{Constraints: []*PolicyConstraint{{Field: "name", Operator: OpEq, Value: "x"}}}
	for label, pc := range map[string]*PolicyConstraints{
		"alone":               {Not: true},
		"merged":              name.Merge(&PolicyConstraints{Not: true}),
		"merged into":         (&PolicyConstraints{Not: true}).Merge(name),
		"composed":            ComposeConstraints(RepositoryScope{}, nil, &PolicyConstraints{Not: true}),
		"composed governance": ComposeConstraints(RepositoryScope{}, &PolicyConstraints{Not: true}, nil),
	} {
		t.Run(label, func(t *testing.T) {
			assert.False(t, pc.IsEmpty())
			_, err := ApplyPolicyConstraints(policySchema(), nil, pc)
			require.ErrorIs(t, err, ErrPolicyInvalid)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError)
		})
	}
}

// A tree with no constraint anywhere in it is empty however it nests, so
// composing it as governance keeps the tenant floor rather than replacing it
// with no predicate; one constraint at any depth makes it non-empty.
func TestPolicyConstraints_EmptyTreesAreEmpty(t *testing.T) {
	name := &PolicyConstraint{Field: "name", Operator: OpEq, Value: "x"}
	schema := policySchema()
	schema.SystemFields["tenant_id"] = &FieldSchema{ExternalName: "tenant_id", Column: "tenant_id", DataType: core.FieldTypeString}
	floor := RepositoryScope{TenantColumn: "tenant_id", TenantID: "t1"}
	for label, tc := range map[string]struct {
		pc    *PolicyConstraints
		empty bool
	}{
		"nil":                  {nil, true},
		"no groups":            {&PolicyConstraints{}, true},
		"an empty And":         {&PolicyConstraints{And: []*PolicyConstraints{{}}}, true},
		"an empty Or":          {&PolicyConstraints{Or: []*PolicyConstraints{{}}}, true},
		"nil groups":           {&PolicyConstraints{And: []*PolicyConstraints{nil}, Or: []*PolicyConstraints{nil}}, true},
		"nested empty groups":  {&PolicyConstraints{Or: []*PolicyConstraints{{And: []*PolicyConstraints{{}, {Or: []*PolicyConstraints{{}}}}}}}, true},
		"a deep constraint":    {&PolicyConstraints{Or: []*PolicyConstraints{{And: []*PolicyConstraints{{}, {Constraints: []*PolicyConstraint{name}}}}}}, false},
		"a deep negated group": {&PolicyConstraints{And: []*PolicyConstraints{{Or: []*PolicyConstraints{{Not: true}}}}}, false},
	} {
		t.Run(label, func(t *testing.T) {
			assert.Equal(t, tc.empty, tc.pc.IsEmpty())
			composed := ComposeConstraints(floor, tc.pc, nil)
			ast, err := ApplyPolicyConstraints(schema, nil, composed)
			if label == "a deep negated group" {
				require.ErrorIs(t, err, ErrPolicyInvalid)
				return
			}
			require.NoError(t, err)
			if tc.empty {
				require.NotNil(t, ast)
				require.NotNil(t, ast.Root.Field, "the tenant floor alone")
				assert.Equal(t, OpEq, ast.Root.Op)
				assert.Equal(t, "tenant_id", ast.Root.Field.Column)
				assert.Equal(t, "t1", ast.Root.Value)
			}
		})
	}
}

// A policy fault carries an Error's message and cause, never the
// Error itself, even when the cause holds one.
func TestPolicyFault_HoldsNoCodedError(t *testing.T) {
	cause := errors.New("bad value")
	for name, err := range map[string]error{
		"plain cause": quarryerr.NewError(quarryerr.CodeValueTypeMismatch, "m", quarryerr.WithCause(cause)),
		"Error cause": quarryerr.NewError(quarryerr.CodeValueTypeMismatch, "m", quarryerr.WithCause(quarryerr.NewError(quarryerr.CodeInvalidUUID, "inner"))),
		"wrapped":     fmt.Errorf("context: %w", quarryerr.NewError(quarryerr.CodeInvalidOperator, "m")),
	} {
		t.Run(name, func(t *testing.T) {
			fault := policyFault("owner", err)
			require.ErrorIs(t, fault, ErrPolicyInvalid)
			assert.Equal(t, `filter: invalid policy constraint: field "owner": m`, fault.Error())
			_, isCodedError := errors.AsType[*quarryerr.Error](fault)
			assert.False(t, isCodedError)
		})
	}
	assert.ErrorIs(t, policyFault("owner", quarryerr.NewError(quarryerr.CodeValueTypeMismatch, "m", quarryerr.WithCause(cause))), cause, "a plain cause stays in the chain")
}
