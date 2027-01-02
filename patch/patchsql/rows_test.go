//go:build unit

package patchsql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// composed is body, a merge patch of schema, composed.
func composed(t *testing.T, schema *patch.PatchSchema, body string) *patch.ComposedPatch {
	t.Helper()
	parsed, err := patch.ParseMergePatch([]byte(body), schema, nil)
	require.NoError(t, err)
	update, err := patch.ComposePatch(parsed)
	require.NoError(t, err)
	return update
}

// widgetsTable is a table keyed by one string, for RenderRows.
func widgetsTable() patchsql.RowsTable {
	table := patchsql.RowsTable{Name: "widgets", Key: []string{"id"}, KeyTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, Alias: "quarry__rows", MaxParameters: 100}
	return table
}

// A row's relation operations are its caller's to run, so they neither keep the
// row out of the statement its columns share nor appear in it, and a row of
// relation operations alone is in none.
func TestRenderRows_LeavesRelationOperationsToTheCaller(t *testing.T) {
	type widget struct {
		ID   string   `db:"id" json:"id"`
		Name string   `db:"name" json:"name" quarry:"patch"`
		Tags []string `db:"-" json:"tags" quarry:"patch" relation:"widget_tags,widget_id,tag_id"`
	}
	schema, err := patch.GeneratePatchSchema[widget](core.NewSchemaGenerator())
	require.NoError(t, err)
	related := composed(t, schema, `{"name":"two","tags":["t1"]}`)
	require.Len(t, related.RelationOps(), 1)
	rows := []patchsql.KeyedPatch{
		{Key: []any{"w1"}, Patch: composed(t, schema, `{"name":"one"}`)},
		{Key: []any{"w2"}, Patch: related},
		{Key: []any{"w3"}, Patch: composed(t, schema, `{"tags":["t2"]}`)},
	}
	columnsAlone := []patchsql.KeyedPatch{rows[0], {Key: []any{"w2"}, Patch: composed(t, schema, `{"name":"two"}`)}}
	text := core.CatalogColumn{Type: "text", Base: "text"}
	catalog := core.Catalog{"widgets": {"id": text, "name": text}}
	for _, tt := range []struct {
		name    string
		dialect filtersql.Dialect
	}{
		{"postgres", filtersql.Postgres(filtersql.PostgresConfig{})},
		{"cockroachdb", filtersql.Cockroach(filtersql.CockroachConfig{})},
		{"sqlite", filtersql.SQLite()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			typed := tt.dialect.WithCatalog(catalog)
			statements, err := patchsql.RenderRows(rows, widgetsTable(), typed)
			require.NoError(t, err)
			require.Len(t, statements, 1)
			assert.Equal(t, []int{0, 1}, statements[0].Rows)
			want, err := patchsql.RenderRows(columnsAlone, widgetsTable(), typed)
			require.NoError(t, err)
			assert.Equal(t, want, statements)
		})
	}
}

// What the stored row must hold is in no statement of several rows, so a patch
// that needs it is refused rather than written without the check.
func TestRenderRows_RefusesAPrecondition(t *testing.T) {
	parsed, err := patch.NewParser(seamSchema(t), nil).Parse([]byte(`[{"op":"replace","path":"/doc/a","value":1}]`))
	require.NoError(t, err)
	update, err := patch.ComposePatch(parsed)
	require.NoError(t, err)
	require.NotEmpty(t, update.Preconditions())
	_, err = patchsql.RenderRows([]patchsql.KeyedPatch{{Key: []any{"w1"}, Patch: update}}, widgetsTable(), filtersql.SQLite())
	assert.EqualError(t, err, "patchsql: RenderRows renders no precondition")
}
