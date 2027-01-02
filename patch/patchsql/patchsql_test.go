//go:build unit

package patchsql_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// render is body, a JSON Patch of a device whose /name can be replaced and
// removed, rendered for dialect.
func render(t *testing.T, body string, dialect filtersql.Dialect) *patchsql.Result {
	t.Helper()
	schema, err := patch.NewPatchSchema("devices", map[string]*patch.PathSchema{
		"/name": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpRemove}, DataType: core.FieldTypeString, SQLColumn: "name"},
	})
	require.NoError(t, err)
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
	require.NoError(t, err)
	rendered, err := patchtest.Render(parsed, dialect, nil)
	require.NoError(t, err)
	return rendered
}

// A negative offset is the caller's mistake: Render refuses it with an error
// that names it, as filtersql's builder does, where the dialect would panic on
// placeholder 0.
func TestRender_NegativeStartParam(t *testing.T) {
	schema, err := patch.NewPatchSchema("devices", map[string]*patch.PathSchema{
		"/name": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "name"},
	})
	require.NoError(t, err)
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"replace","path":"/name","value":"new"}]`))
	require.NoError(t, err)
	_, err = patchtest.Render(parsed, filtersql.SQLite(), nil, patchsql.WithStartParam(-1))
	assert.ErrorContains(t, err, "start parameter -1 is negative")
}

// A value binds under the dialect's placeholder, and a removal is NULL, which
// binds nothing.
func TestRender_ScalarColumns(t *testing.T) {
	replaced := `[{"op":"replace","path":"/name","value":"new"}]`
	for _, tt := range []struct {
		name, body, set string
		dialect         filtersql.Dialect
		args            []any
	}{
		{"a value on postgres", replaced, `"name" = $1`, filtersql.Postgres(filtersql.PostgresConfig{}), []any{"new"}},
		{"a value on sqlite", replaced, `"name" = ?1`, filtersql.SQLite(), []any{"new"}},
		{"a removal", `[{"op":"remove","path":"/name"}]`, `"name" = NULL`, filtersql.Postgres(filtersql.PostgresConfig{}), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rendered := render(t, tt.body, tt.dialect)
			assert.Equal(t, tt.set, rendered.SetClause)
			assert.Equal(t, tt.args, rendered.Args)
			assert.Equal(t, len(tt.args), rendered.ParamCount)
		})
	}
}

// nestedMerge is a merge patch for /doc whose member chain is depth objects
// deep, each level also deleting and setting a member.
func nestedMerge(depth int) string {
	var b strings.Builder
	b.WriteString(`{"doc":`)
	for range depth {
		b.WriteString(`{"gone":null,"set":1,"a":`)
	}
	b.WriteString(`{}`)
	b.WriteString(strings.Repeat("}", depth+1))
	merge := b.String()
	return merge
}

// PostgreSQL merge SQL and its arguments grow linearly with depth.
func TestRender_PostgresMergeGrowsLinearly(t *testing.T) {
	cfg := core.DefaultConfig()
	cfg.MaxDepth = math.MaxInt
	schema := patchtest.MergeSchema("")
	schema.MaxOperations = 0
	size := func(depth int) (int, int) {
		parsed, err := patch.ParseMergePatch([]byte(nestedMerge(depth)), schema, cfg)
		require.NoError(t, err)
		res, err := patchtest.Render(parsed, filtersql.Postgres(filtersql.PostgresConfig{}), nil)
		require.NoError(t, err)
		n := len(res.SetClause)
		for _, a := range res.Args {
			n += len(fmt.Sprint(a))
		}
		return n, res.ParamCount
	}
	s10, p10 := size(10)
	s20, p20 := size(20)
	s40, p40 := size(40)
	assert.Less(t, float64(s20)/float64(s10), 2.2, "depth 10→20: %d→%d bytes", s10, s20)
	assert.Less(t, float64(s40)/float64(s20), 2.2, "depth 20→40: %d→%d bytes", s20, s40)
	for depth, params := range map[int]int{10: p10, 20: p20, 40: p40} {
		assert.LessOrEqual(t, params, 3*(depth+1), "depth %d binds", depth)
	}
}

// However wide a level is, its members bind as one value.
func TestRender_PostgresWideMergeBindsOnce(t *testing.T) {
	members := make([]string, 500)
	for i := range members {
		members[i] = fmt.Sprintf(`"k%d":%d`, i, i)
	}
	parsed, err := patch.ParseMergePatch([]byte(`{"doc":{`+strings.Join(members, ",")+`}}`), patchtest.MergeSchema(""), nil)
	require.NoError(t, err)
	res, err := patchtest.Render(parsed, filtersql.Postgres(filtersql.PostgresConfig{}), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.ParamCount, res.SetClause)
}
