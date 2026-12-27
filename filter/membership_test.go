//go:build unit

package filter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

func memberSchema() *ResourceSchema {
	schema := &ResourceSchema{Name: "docs", Fields: map[string]*FieldSchema{
		"id":        {ExternalName: "id", Table: "docs", Column: "id", DataType: core.FieldTypeString},
		"parent_id": {ExternalName: "parent_id", Table: "docs", Column: "parent_id", DataType: core.FieldTypeUUID},
		"count":     {ExternalName: "count", Table: "docs", Column: "count", DataType: core.FieldTypeInt},
		"at":        {ExternalName: "at", Table: "docs", Column: "at", DataType: core.FieldTypeTimestamp},
		"doc":       {ExternalName: "doc", Table: "docs", Column: "doc", DataType: core.FieldTypeJSON},
	}}
	return schema
}

func stringType() []core.TypeInfo {
	types := []core.TypeInfo{{Type: core.FieldTypeString}}
	return types
}

// A policy's lookup tables are every table its lookups read, at any depth:
// a constraint's lookup, the lookups its conditions and its filter test
// membership in, and those of nested groups, each once.
func TestPolicyConstraints_LookupTables(t *testing.T) {
	inner := &Lookup{Table: "authz.kinds", Project: "kind"}
	filtered := NewParsedFilter(&FilterAST{Root: &FilterNode{Op: OpAnd, Children: []*FilterNode{
		{Field: &FieldSchema{ExternalName: "team"}, Op: OpMember, Member: &Lookup{Table: "teams", Project: "id"}},
	}}})
	pc := &PolicyConstraints{
		Constraints: []*PolicyConstraint{
			{Field: "id", Member: &Lookup{Table: "grants", Project: "person_id", Where: WhereAll(WhereEq("role", "admin"), WhereMember("badge", inner))}},
			{Field: "status", Operator: OpEq, Value: "open"},
		},
		Or: []*PolicyConstraints{{Constraints: []*PolicyConstraint{
			{Field: "owner_id", Member: &Lookup{Table: "owners", Project: "id", Filter: filtered}},
		}}},
		And: []*PolicyConstraints{{Not: true, Constraints: []*PolicyConstraint{
			{Field: "id", Member: &Lookup{Table: "grants", Project: "person_id"}},
			{Fields: []string{"tenant_id", "id"}, Member: &Lookup{Table: "shares", ProjectKey: []string{"owner_id", "resource_id"}}},
		}}},
	}
	assert.Equal(t, []string{"authz.kinds", "grants", "owners", "shares", "teams"}, pc.LookupTables())
	assert.Empty(t, (*PolicyConstraints)(nil).LookupTables())
	assert.Empty(t, (&PolicyConstraints{Constraints: []*PolicyConstraint{{Field: "id", Operator: OpEq, Value: "a"}}}).LookupTables())
}

func TestMembership_RefusesMalformedLookups(t *testing.T) {
	for name, tc := range map[string]struct {
		field string
		l     *Lookup
	}{
		"table injection":         {"id", &Lookup{Table: "t; DROP TABLE docs", Project: "p"}},
		"three-part table":        {"id", &Lookup{Table: "a.b.c", Project: "p"}},
		"project injection":       {"id", &Lookup{Table: "t", Project: "p) OR (1=1"}},
		"column injection":        {"id", &Lookup{Table: "t", Project: "p", Where: WhereEq(`c" = c --`, "x")}},
		"comparison and group":    {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{Column: "c", Op: LookupOpNull, And: []*LookupCond{WhereNull("d")}}}},
		"And and Or":              {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{And: []*LookupCond{WhereNull("c")}, Or: []*LookupCond{WhereNull("d")}}}},
		"empty condition":         {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{}}},
		"nil child":               {"id", &Lookup{Table: "t", Project: "p", Where: WhereAny(nil)}},
		"equality with NULL":      {"id", &Lookup{Table: "t", Project: "p", Where: WhereEq("c", nil)}},
		"typed nil equality":      {"id", &Lookup{Table: "t", Project: "p", Where: WhereEq("c", (*string)(nil))}},
		"NULL in a list":          {"id", &Lookup{Table: "t", Project: "p", Where: WhereIn("c", "x", nil)}},
		"unknown operator":        {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{Column: "c", Op: "gt", Value: 1}}},
		"document field":          {"doc", &Lookup{Table: "t", Project: "p"}},
		"key projected":           {"id", &Lookup{Table: "t", ProjectKey: []string{"a", "b"}}},
		"both projections":        {"id", &Lookup{Table: "t", Project: "p", ProjectKey: []string{"a", "b"}}},
		"key of one column":       {"id", &Lookup{Table: "t", Project: "p", Where: WhereKeyMember([]string{"a"}, &Lookup{Table: "u", Project: "x"})}},
		"key column twice":        {"id", &Lookup{Table: "t", Project: "p", Where: WhereKeyMember([]string{"a", "a"}, &Lookup{Table: "u", ProjectKey: []string{"x", "y"}})}},
		"key column injection":    {"id", &Lookup{Table: "t", Project: "p", Where: WhereKeyMember([]string{"a", `b" --`}, &Lookup{Table: "u", ProjectKey: []string{"x", "y"}})}},
		"key and a column":        {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{Column: "c", Columns: []string{"a", "b"}, Op: LookupOpKeyMember, Lookup: &Lookup{Table: "u", ProjectKey: []string{"x", "y"}}}}},
		"columns on a column":     {"id", &Lookup{Table: "t", Project: "p", Where: &LookupCond{Column: "c", Columns: []string{"a", "b"}, Op: LookupOpEq, Value: 1}}},
		"key member of a column":  {"id", &Lookup{Table: "t", Project: "p", Where: WhereKeyMember([]string{"a", "b"}, &Lookup{Table: "u", Project: "x"})}},
		"key member of no lookup": {"id", &Lookup{Table: "t", Project: "p", Where: WhereKeyMember([]string{"a", "b"}, nil)}},
		"types on a NULL test":    {"id", &Lookup{Table: "t", Project: "p", Where: typedCond(WhereNull("c"), stringType())}},
		"types of another width":  {"id", &Lookup{Table: "t", Project: "p", Where: typedCond(WhereKeyMember([]string{"a", "b"}, &Lookup{Table: "u", ProjectKey: []string{"x", "y"}}), stringType())}},
		"typed as no scalar":      {"id", &Lookup{Table: "t", Project: "p", Where: typedCond(WhereEq("c", "x"), []core.TypeInfo{{Type: core.FieldTypeObject}})}},
		"value its type refuses":  {"id", &Lookup{Table: "t", Project: "p", Where: typedCond(WhereIn("c", "x"), []core.TypeInfo{{Type: core.FieldTypeInt}})}},
		"member of a key":         {"id", &Lookup{Table: "t", Project: "p", Where: WhereMember("a", &Lookup{Table: "u", ProjectKey: []string{"x", "y"}})}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ApplyPolicyConstraints(memberSchema(), nil, &PolicyConstraints{
				Constraints: []*PolicyConstraint{{Field: tc.field, Member: tc.l}},
			})
			require.ErrorIs(t, err, ErrPolicyInvalid)
			require.ErrorContains(t, err, `field "`+tc.field+`": `, "the constraint is named")
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError, "a lookup is the server's, never the request's")
		})
	}
	_, err := ApplyPolicyConstraints(memberSchema(), nil, &PolicyConstraints{
		Constraints: []*PolicyConstraint{{Field: "nope", Member: &Lookup{Table: "t", Project: "p"}}},
	})
	assert.ErrorIs(t, err, ErrPolicyInvalid)
}

// A membership of a key names each column once, by a scalar field, and its
// lookup projects as many.
func TestKeyMembership_RefusesWhatIsNoKey(t *testing.T) {
	pairs := &Lookup{Table: "shares", ProjectKey: []string{"owner_id", "resource_id"}}
	for name, tc := range map[string]struct {
		c    PolicyConstraint
		says string
	}{
		"a lookup of one column":    {PolicyConstraint{Fields: []string{"id", "count"}, Member: &Lookup{Table: "shares", Project: "resource_id"}}, `field "id, count": `},
		"a lookup of three columns": {PolicyConstraint{Fields: []string{"id", "count"}, Member: &Lookup{Table: "shares", ProjectKey: []string{"a", "b", "c"}}}, `field "id, count": `},
		"one column, a pair's":      {PolicyConstraint{Fields: []string{"id"}, Member: pairs}, `field "id": `},
		"Field beside Fields":       {PolicyConstraint{Field: "id", Fields: []string{"id", "count"}, Member: pairs}, "names its columns in Fields alone"},
		"a column twice":            {PolicyConstraint{Fields: []string{"id", "id"}, Member: pairs}, `names "id" twice`},
		"an unknown column":         {PolicyConstraint{Fields: []string{"id", "nope"}, Member: pairs}, `field "nope" is not a field of docs`},
		"a document column":         {PolicyConstraint{Fields: []string{"id", "doc"}, Member: pairs}, `field "doc": `},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ApplyPolicyConstraints(memberSchema(), nil, &PolicyConstraints{Constraints: []*PolicyConstraint{&tc.c}})
			require.ErrorIs(t, err, ErrPolicyInvalid)
			require.ErrorContains(t, err, tc.says)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError, "a constraint is the server's, never the request's")
		})
	}
}

// typedCond is c with its compared columns typed by types (LookupCond.Types).
func typedCond(c *LookupCond, types []core.TypeInfo) *LookupCond {
	c.Types = types
	return c
}
