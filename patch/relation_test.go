//go:build unit

package patch_test

import (
	"database/sql"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
	"github.com/ashtonian/quarry/quarryerr"
)

// Smoke test: a struct carrying both `quarry:"patch"` and `relation:"…"`
// is recognized by the schema generator and the path comes back with a
// non-nil Relation, restricted to the relation-verb subset.
type widgetPatch struct {
	ID   string   `db:"id" json:"id" quarry:"patch"`
	Tags []string `db:"-" json:"-" quarry:"patch" relation:"widget_tags,widget_id,tag_id"`
}

func TestGeneratePatchSchema_RelationField(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[widgetPatch](g)
	if err != nil {
		t.Fatalf("generate patch schema: %v", err)
	}
	tagsPath, ok := schema.Path("/tags")
	if !ok {
		t.Fatalf("expected /tags path in schema, got %v", keys(maps.Collect(schema.Paths())))
	}
	if tagsPath.Relation == nil {
		t.Fatalf("expected /tags Relation to be set")
	}
	if tagsPath.Relation.JoinTable != "widget_tags" {
		t.Fatalf("junction = %q, want widget_tags", tagsPath.Relation.JoinTable)
	}
	if tagsPath.SQLColumn != "" {
		t.Fatalf("relation paths should have no SQLColumn, got %q", tagsPath.SQLColumn)
	}
	wantOps := map[patch.PatchOp]bool{patch.PatchOpReplace: true, patch.PatchOpAdd: true, patch.PatchOpRemove: true}
	if len(tagsPath.AllowedOps) != len(wantOps) {
		t.Fatalf("relation allowed ops = %v, want %v", tagsPath.AllowedOps, wantOps)
	}
	for _, op := range tagsPath.AllowedOps {
		if !wantOps[op] {
			t.Errorf("unexpected op %q on relation path", op)
		}
	}
}

func TestComposePatch_SplitsRelationsFromColumns(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[widgetPatch](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	parser := patch.NewParser(schema, nil)
	parsed, err := parser.ParseOps([]patch.RawPatchOp{
		{Op: "replace", Path: "/id", Value: "w1"},
		{Op: "replace", Path: "/tags", Value: []any{"t1", "t2"}},
		{Op: "add", Path: "/tags", Value: []any{"t3"}},
	})
	if err != nil {
		t.Fatalf("parse ops: %v", err)
	}
	update, err := patch.ComposePatch(parsed)
	require.NoError(t, err)
	assert.Equal(t, []string{"id"}, update.Columns(), "a relation is no column")
	changes := update.RelationOps()
	require.Len(t, changes, 2)
	assert.Equal(t, patch.RelationVerbReplace, changes[0].Verb)
	assert.Equal(t, patch.RelationVerbAdd, changes[1].Verb)
}

func TestComposePatch_RelationOnlyAssignsNothing(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[widgetPatch](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	parser := patch.NewParser(schema, nil)
	parsed, err := parser.ParseOps([]patch.RawPatchOp{
		{Op: "remove", Path: "/tags", Value: []any{"t1"}},
	})
	if err != nil {
		t.Fatalf("parse ops: %v", err)
	}
	update, err := patch.ComposePatch(parsed)
	require.NoError(t, err)
	assert.False(t, update.Assigns())
	changes := update.RelationOps()
	require.Len(t, changes, 1)
	assert.Equal(t, patch.RelationVerbRemove, changes[0].Verb)
	rendered, err := patchsql.Render(update, filtersql.Postgres(filtersql.PostgresConfig{}))
	require.NoError(t, err)
	assert.Empty(t, rendered.SetClause)
}

func TestParseOps_RelationRejectsMoveCopyTest(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[widgetPatch](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	parser := patch.NewParser(schema, nil)
	for _, badOp := range []string{"move", "copy", "test"} {
		_, err := parser.ParseOps([]patch.RawPatchOp{
			{Op: badOp, Path: "/tags", Value: []any{"t1"}, From: "/id"},
		})
		if err == nil {
			t.Errorf("op %q on relation should be rejected at parse time", badOp)
		}
	}
}

// A relation operation is decided when it parses: its value is a list of
// keys, none null; null replaces with the empty set, as [] does; an add or
// remove names at least one key. Whatever the parser accepts compiles and
// renders.
func TestRelationValuesAreDecidedAtParse(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[widgetPatch](core.NewSchemaGenerator())
	if err != nil {
		t.Fatal(err)
	}
	parser := patch.NewParser(schema, nil)
	parse := func(body string) (*patch.ParsedPatch, error) {
		if body[0] == '{' {
			mergePatch, parseMergePatchErr := patch.ParseMergePatch([]byte(body), schema, nil)
			return mergePatch, parseMergePatchErr
		}
		parsedPatch, parseErr := parser.Parse([]byte(body))
		return parsedPatch, parseErr
	}
	for _, tc := range []struct {
		body string
		code string // "" when accepted
		verb patch.RelationVerb
		keys []any
	}{
		{`{"tags":["a","b"]}`, "", patch.RelationVerbReplace, []any{"a", "b"}},
		{`{"tags":[]}`, "", patch.RelationVerbReplace, []any{}},
		{`{"tags":null}`, "", patch.RelationVerbReplace, []any{}},
		{`[{"op":"replace","path":"/tags","value":null}]`, "", patch.RelationVerbReplace, []any{}},
		{`[{"op":"add","path":"/tags","value":["a"]}]`, "", patch.RelationVerbAdd, []any{"a"}},
		{`[{"op":"remove","path":"/tags","value":["a"]}]`, "", patch.RelationVerbRemove, []any{"a"}},
		{`{"tags":["a",null]}`, "E2118", "", nil},
		{`[{"op":"add","path":"/tags","value":["a",null]}]`, "E2118", "", nil},
		{`[{"op":"remove","path":"/tags"}]`, "E2118", "", nil},
		{`[{"op":"remove","path":"/tags","value":[]}]`, "E2118", "", nil},
		{`[{"op":"add","path":"/tags","value":[]}]`, "E2118", "", nil},
		{`[{"op":"add","path":"/tags","value":null}]`, "E2118", "", nil},
		{`{"tags":"t1"}`, "E2077", "", nil},
		{`{"tags":[1]}`, "E2077", "", nil},
	} {
		t.Run(tc.body, func(t *testing.T) {
			parsed, err := parse(tc.body)
			if tc.code != "" {
				requireCode(t, err, tc.code)
				return
			}
			require.NoError(t, err)
			update, err := patch.ComposePatch(parsed)
			require.NoError(t, err)
			changes := update.RelationOps()
			require.Len(t, changes, 1)
			op := changes[0]
			assert.Equal(t, tc.verb, op.Verb)
			assert.Equal(t, tc.keys, op.Values)
			_, err = patchsql.RenderRelationOp(op, filtersql.SQLite(), []core.Key{{"w1"}}, patchsql.RelationOptions{})
			assert.NoError(t, err)
		})
	}
	tags, _ := schema.Path("/tags")
	assert.True(t, tags.Nullable(), "the schema document's nullable: null parses, as the clear")
}

// A relation's keys are never null, so a membership of a nullable type is
// refused when its path is built.
func TestRelationRefusesNullableKeys(t *testing.T) {
	type nullableKeys struct {
		ID    string    `db:"id" json:"id"`
		PTags []*string `db:"-" json:"ptags" quarry:"patch" relation:"widget_ptags,widget_id,tag_id"`
	}
	_, err := patch.GeneratePatchSchema[nullableKeys](core.NewSchemaGenerator())
	require.ErrorContains(t, err, "never null")
	_, err = patch.RelationPath(&core.RelationSchema{JoinTable: "j", SourceColumns: []string{"s"}, TargetColumns: []string{"t"}}, patch.RelationKey{Type: reflect.TypeFor[*string]()})
	require.ErrorContains(t, err, "never null")
	_, err = patch.RelationPath(&core.RelationSchema{JoinTable: "j", SourceColumns: []string{"s"}, TargetColumns: []string{"t"}}, patch.RelationKey{Type: reflect.TypeFor[sql.NullString]()})
	require.ErrorContains(t, err, "never null", "an sql.Null key holds NULL as a pointer does")
	path, err := patch.RelationPath(&core.RelationSchema{JoinTable: "j", SourceColumns: []string{"s"}, TargetColumns: []string{"t"}}, patch.RelationKey{Type: reflect.TypeFor[string]()})
	require.NoError(t, err)
	assert.NotNil(t, path)
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A relation operation names at most MaxRelationValues keys, repeats counted
// once: one more is E2119 (422) from either parser, with the count and the
// limit in Details, before any SQL exists.
func TestRelationValueLimit(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[widgetPatch](core.NewSchemaGenerator())
	if err != nil {
		t.Fatal(err)
	}
	schema.MaxRelationValues = 3
	keys := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = `"t` + string(rune('a'+i)) + `"`
		}
		s := "[" + strings.Join(parts, ",") + "]"
		return s
	}
	for _, body := range []string{`{"tags":` + keys(4) + `}`, `[{"op":"add","path":"/tags","value":` + keys(4) + `}]`} {
		var err error
		if body[0] == '{' {
			_, err = patch.ParseMergePatch([]byte(body), schema, nil)
		} else {
			_, err = patch.NewParser(schema, nil).Parse([]byte(body))
		}
		var pe *quarryerr.Error
		if assert.ErrorAs(t, err, &pe, body) {
			assert.Equal(t, quarryerr.CodeRelationPatchTooLarge.String(), pe.Code)
			assert.Equal(t, map[string]any{quarryerr.DetailField: "tags", patch.DetailValueCount: 4, patch.DetailValueLimit: 3}, pe.Details)
		}
	}

	parsed, err := patch.ParseMergePatch([]byte(`{"tags":["ta","tb","ta","tc","tb"]}`), schema, nil)
	if err != nil {
		t.Fatalf("repeated keys within the limit: %v", err)
	}
	assert.Equal(t, []any{"ta", "tb", "tc"}, parsed.Operations()[0].Value, "each key once, in the order first named")
	update, err := patch.ComposePatch(parsed)
	if err != nil {
		t.Fatal(err)
	}
	stmts, err := patchsql.RenderRelationOp(update.RelationOps()[0], filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}}, patchsql.RelationOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, `{ta,tb,tc}`, stmts[0].Args[1], "the replace's keys bind once")
}
