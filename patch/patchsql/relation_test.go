//go:build unit

package patchsql_test

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

func TestRenderRelationOp_Replace_Clear(t *testing.T) {
	rel := &core.RelationSchema{
		JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}},
	}
	op := patch.RelationPatchOp{
		Field: "tags", Schema: rel, Verb: patch.RelationVerbReplace, Values: nil,
	}
	stmts, err := patchsql.RenderRelationOp(op, filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}}, patchsql.RelationOptions{})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("clear should emit one DELETE, got %d stmts", len(stmts))
	}
	if !strings.HasPrefix(stmts[0].SQL, `DELETE FROM "widget_tags"`) {
		t.Errorf("expected DELETE prefix, got %q", stmts[0].SQL)
	}
	if strings.Contains(stmts[0].SQL, "tag_id") {
		t.Errorf("clear-DELETE should not filter by tag_id, got %q", stmts[0].SQL)
	}
}

// RenderRelationOp refuses what it cannot render rather than trusting the
// operation: a tenant-scoped pair table without a tenant fails closed.
func TestRenderRelationOp_RefusesWhatItCannotRender(t *testing.T) {
	rel := &core.RelationSchema{JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"}, SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}}}
	scoped := &core.RelationSchema{JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"}, TenantColumn: "tenant_id", SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}}}
	for name, op := range map[string]patch.RelationPatchOp{
		"remove with no values":      {Field: "tags", Schema: rel, Verb: patch.RelationVerbRemove},
		"add with no values":         {Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{}},
		"a null value":               {Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"t1", nil}},
		"values of two types":        {Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"t1", 2}},
		"an unknown verb":            {Field: "tags", Schema: rel, Verb: "merge", Values: []any{"t1"}},
		"a tenant-scoped pair table": {Field: "tags", Schema: scoped, Verb: patch.RelationVerbAdd, Values: []any{"t1"}},
		"a value that is not a key":  {Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{map[string]any{}}},
	} {
		for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()} {
			_, err := patchsql.RenderRelationOp(op, d, []core.Key{{"w1"}}, patchsql.RelationOptions{})
			assert.Error(t, err, "%s on %s", name, d.Name())
		}
	}
}

// A pair table that names its tenant column in the owner's key is written
// only when that is known to be the owner's tenant column.
func TestRenderRelationOp_RefusesAPairColumnOfTwoValues(t *testing.T) {
	text := core.TypeInfo{Type: core.FieldTypeString}
	rel := &core.RelationSchema{JoinTable: "site_labels", SourceColumns: []string{"tenant_id", "site_id"}, OwnerKey: []string{"tenant_id", "id"}, TargetColumns: []string{"label"},
		TenantColumn: "tenant_id", SourceTypes: []core.TypeInfo{text, text}, TargetTypes: []core.TypeInfo{text}}
	op := patch.RelationPatchOp{Field: "labels", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"new"}}
	owners := []core.Key{{"t1", "s"}}
	_, err := patchsql.RenderRelationOp(op, filtersql.SQLite(), owners, patchsql.RelationOptions{TenantValue: "t1", Owner: patchsql.RelationOwner{Tenant: "tenant_id"}})
	require.NoError(t, err)
	_, err = patchsql.RenderRelationOp(op, filtersql.SQLite(), owners, patchsql.RelationOptions{TenantValue: "t1"})
	require.EqualError(t, err, "relation labels: pair table site_labels holds both its tenant and the owner's tenant_id in tenant_id, which may differ: give each a column")
}

// Values that name a target within the tenant are completed with it, and
// refused without one, whatever else the options leave unscoped.
func TestRenderRelationOp_CompletesKeysWithinTheTenant(t *testing.T) {
	text := core.TypeInfo{Type: core.FieldTypeString}
	rel := &core.RelationSchema{JoinTable: "site_tags", SourceColumns: []string{"site_id"}, TargetColumns: []string{"tag_tenant", "tag_id"},
		TargetTable: "tags", TargetKeys: []string{"tenant_id", "id"}, TargetTenant: "tenant_id", TargetKeyTenant: "tag_tenant",
		SourceTypes: []core.TypeInfo{text}, TargetTypes: []core.TypeInfo{text, text}}
	opts := patchsql.RelationOptions{Owner: patchsql.RelationOwner{Table: "sites", Key: []string{"id"}},
		TargetVisible: func(string, func(any) string) (string, error) { return "", nil }}
	op := patch.RelationPatchOp{Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"red"}}
	for _, unscoped := range []bool{false, true} {
		refused := opts
		refused.Unscoped = unscoped
		_, err := patchsql.RenderRelationOp(op, filtersql.SQLite(), []core.Key{{"s"}}, refused)
		require.EqualError(t, err, "relation tags: its keys name a row within the tenant site_tags.tag_tenant holds: set TenantValue")
	}
	opts.TenantValue = "t1"
	stmts, err := patchsql.RenderRelationOp(op, filtersql.SQLite(), []core.Key{{"s"}}, opts)
	require.NoError(t, err)
	require.Len(t, stmts, 1)
	assert.Contains(t, stmts[0].Args, any(`[["t1","red"]]`))
	op.Values = []any{core.Key{"t1", "red"}}
	_, err = patchsql.RenderRelationOp(op, filtersql.SQLite(), []core.Key{{"s"}}, opts)
	require.Error(t, err, "a whole key")
}

// A target key above int64's range is one no store holds: the renderer
// refuses it whatever the verb, and in the pairs a create writes, before
// any dialect binds it.
func TestRenderRelationOp_RefusesKeysBeyondStorage(t *testing.T) {
	rel := &core.RelationSchema{JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{core.TypeOf(reflect.TypeFor[uint64]())}}
	beyond := uint64(math.MaxInt64) + 1
	dialects := []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()}
	for _, verb := range []patch.RelationVerb{patch.RelationVerbReplace, patch.RelationVerbAdd, patch.RelationVerbRemove} {
		op := patch.RelationPatchOp{Field: "tags", Schema: rel, Verb: verb, Values: []any{uint64(2), beyond}}
		for _, d := range dialects {
			t.Run(string(verb)+" on "+d.Name(), func(t *testing.T) {
				_, err := patchsql.RenderRelationOp(op, d, []core.Key{{"w1"}}, patchsql.RelationOptions{})
				require.ErrorIs(t, err, corevalue.ErrIntegerBeyondStorage)
			})
		}
	}
	pairs := patch.RelationPairs{Field: "tags", Schema: rel, Owners: []core.Key{{"w1"}}, Targets: [][]any{{beyond}}}
	for _, d := range dialects {
		t.Run("a create's pairs on "+d.Name(), func(t *testing.T) {
			_, err := patchsql.RenderRelationPairs(pairs, d, patchsql.RelationOptions{})
			require.ErrorIs(t, err, corevalue.ErrIntegerBeyondStorage)
		})
	}
}

func TestRenderRelationOp_NoOwners(t *testing.T) {
	rel := &core.RelationSchema{
		JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}},
	}
	op := patch.RelationPatchOp{
		Field: "tags", Schema: rel, Verb: patch.RelationVerbReplace, Values: []any{"t1"},
	}
	stmts, err := patchsql.RenderRelationOp(op, filtersql.Postgres(filtersql.PostgresConfig{}), nil, patchsql.RelationOptions{})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(stmts) != 0 {
		t.Errorf("zero owner PKs should produce zero stmts, got %d", len(stmts))
	}
}

// Owners are named once: by their keys, or by a query of them.
func TestRenderRelations_OwnersNamedTwice(t *testing.T) {
	rel := &core.RelationSchema{
		JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}},
	}
	opts := patchsql.RelationOptions{OwnerRows: "SELECT id FROM widgets"}
	op := patch.RelationPatchOp{Field: "tags", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"t1"}}
	_, err := patchsql.RenderRelationOp(op, filtersql.SQLite(), []core.Key{{"w1"}}, opts)
	require.ErrorContains(t, err, "RelationOptions.OwnerRows")

	pairs := patch.RelationPairs{Field: "tags", Schema: rel, Owners: []core.Key{{"w1"}}, Targets: [][]any{{"t1"}}}
	_, err = patchsql.RenderRelationPairs(pairs, filtersql.SQLite(), opts)
	assert.ErrorContains(t, err, "RelationOptions.OwnerRows")
}

func TestRenderRelationOp_TenantOptOut(t *testing.T) {
	// Schema has TenantColumn empty; opts pass a tenant value but it must be ignored.
	rel := &core.RelationSchema{
		JoinTable: "system_tags", SourceColumns: []string{"tag_id"}, TargetColumns: []string{"alias_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}},
	}
	op := patch.RelationPatchOp{
		Field: "aliases", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"a1"},
	}
	stmts, err := patchsql.RenderRelationOp(op, filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"t1"}}, patchsql.RelationOptions{TenantValue: "ignored"})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, a := range stmts[0].Args {
		s, ok := a.(string)
		if ok && s == "ignored" {
			t.Errorf("tenant value bound despite empty TenantColumn: %q", stmts[0].SQL)
		}
	}
	if strings.Contains(stmts[0].SQL, "tenant") {
		t.Errorf("global junction SQL should not mention tenant: %q", stmts[0].SQL)
	}
}
