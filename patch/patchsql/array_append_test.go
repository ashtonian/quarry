//go:build unit || concurrency

package patchsql_test

import (
	"strings"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
)

// parseAppend parses an array_append of value to path, the column col.
func parseAppend(t *testing.T, path, col, value string) *patch.ParsedPatch {
	t.Helper()
	schema, err := patch.NewPatchSchema("items", map[string]*patch.PathSchema{
		path: {AllowedOps: []patch.PatchOp{patch.PatchOpArrayAppend}, DataType: core.FieldTypeArray, SQLColumn: col},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"array_append","path":"` + path + `","value":` + value + `}]`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestRender_ArrayAppend asserts the dialect-specific SET fragment
// for the PatchOpArrayAppend extension. The fragment must
// COALESCE NULL into the empty container so first-append against a
// freshly-inserted NULL column produces a one-element array.
func TestRender_ArrayAppend(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		dialect     filtersql.Dialect
		wantClause  string
		wantContain []string
	}{
		{
			name:    "postgres",
			dialect: filtersql.Postgres(filtersql.PostgresConfig{}),
			wantContain: []string{
				`"photo_blob_keys" = array_append`,
				`COALESCE("photo_blob_keys", '{}')`,
				"$1",
			},
		},
		{
			name:    "sqlite",
			dialect: filtersql.SQLite(),
			wantContain: []string{
				`"photo_blob_keys" = parse_canonical(json_insert(`,
				`COALESCE("photo_blob_keys", '[]')`,
				"'$[#]'",
				"?1",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := parseAppend(t, "/photo_blob_keys", "photo_blob_keys", `"tenants/x/work_orders/y/photos/abc.jpg"`)
			got, err := patchtest.Render(p, tc.dialect, nil)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if len(got.Args) != 1 {
				t.Fatalf("expected 1 arg, got %d", len(got.Args))
			}
			for _, want := range tc.wantContain {
				if !strings.Contains(got.SetClause, want) {
					t.Errorf("set clause %q missing %q", got.SetClause, want)
				}
			}
		})
	}
}
