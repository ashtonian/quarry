//go:build unit

package patch_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

type ownedRow struct {
	Meta map[string]any `json:"meta" db:"meta" quarry:"patch"`
	Any  any            `json:"any"  db:"any"  quarry:"patch"`
	List []any          `json:"list" db:"list" quarry:"patch"`
}

// A parsed patch owns its values, and Apply gives each result values of its
// own: a caller changing what it parsed, or a handler changing a result,
// changes nothing the patch, another result or the SQL built from the patch
// holds.
func TestPatch_OwnsItsValues(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[ownedRow](gen)
	require.NoError(t, err)
	applier, err := patch.NewApplier[ownedRow](gen, nil)
	require.NoError(t, err)

	meta := map[string]any{"a": "x"}
	dynamic := map[string]any{"b": []any{"y"}}
	list := []any{map[string]any{"c": "z"}}
	parsed, err := patch.NewParser(schema, nil).ParseOps([]patch.RawPatchOp{
		{Op: "replace", Path: "/meta", Value: meta, HasValue: true},
		{Op: "replace", Path: "/any", Value: dynamic, HasValue: true},
		{Op: "replace", Path: "/list", Value: list, HasValue: true},
	})
	require.NoError(t, err)
	meta["a"] = "changed"
	dynamic["b"].([]any)[0] = "changed"
	list[0].(map[string]any)["c"] = "changed"

	want := ownedRow{
		Meta: map[string]any{"a": "x"},
		Any:  map[string]any{"b": []any{"y"}},
		List: []any{map[string]any{"c": "z"}},
	}
	first, err := applier.Apply(parsed, ownedRow{})
	require.NoError(t, err)
	assert.Equal(t, want, first, "the patch holds what it parsed")

	first.Meta["a"] = "mutated"
	first.Any.(map[string]any)["b"].([]any)[0] = "mutated"
	first.List[0].(map[string]any)["c"] = "mutated"
	second, err := applier.Apply(parsed, ownedRow{})
	require.NoError(t, err)
	assert.Equal(t, want, second, "a result's values are its own")

	res, err := patchtest.Render(parsed, filtersql.SQLite(), nil)
	require.NoError(t, err)
	args := fmt.Sprint(res.Args)
	assert.NotContains(t, args, "changed")
	assert.NotContains(t, args, "mutated")

	// An array path with no Go type binds a byte slice element as it is.
	untyped := newSchema("rows", 10, map[string]*patch.PathSchema{
		"/raw": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeArray, SQLColumn: "raw"},
	})
	blob := []byte("raw")
	parsed, err = patch.NewParser(untyped, nil).ParseOps([]patch.RawPatchOp{{Op: "replace", Path: "/raw", Value: []any{blob}, HasValue: true}})
	require.NoError(t, err)
	blob[0] = 'X'
	assert.Equal(t, []any{[]byte("raw")}, parsed.Operations()[0].Value)
}

// A Go value JSON cannot hold, a map that holds itself, is refused at parse:
// as a value JSON cannot hold in a JSON Patch, and in a merge patch as an
// object nested past the depth limit.
func TestParse_RefusesACyclicValue(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[ownedRow](gen)
	require.NoError(t, err)
	self := map[string]any{}
	self["self"] = self
	_, err = patch.NewParser(schema, nil).ParseOps([]patch.RawPatchOp{{Op: "replace", Path: "/any", Value: self, HasValue: true}})
	requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
	_, err = patch.ParseMergePatchMap(map[string]any{"meta": self}, schema, nil)
	requireCode(t, err, quarryerr.CodeDepthExceeded.String())
}

// A merge patch map's members are the patch's own once parsed.
func TestParseMergePatchMap_OwnsItsValues(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[ownedRow](gen)
	require.NoError(t, err)
	list := []any{"x"}
	parsed, err := patch.ParseMergePatchMap(map[string]any{"any": list}, schema, nil)
	require.NoError(t, err)
	list[0] = "changed"
	assert.Equal(t, []any{"x"}, parsed.Operations()[0].Value)
}

// sealedShape is a value a document column holds as a Go struct.
type sealedShape struct {
	Tags   []string          `json:"tags"`
	Labels map[string]string `json:"labels"`
	Next   *sealedShape      `json:"next"`
}

type sealedRow struct {
	Name  string         `json:"name"  db:"name"  quarry:"patch"`
	Meta  map[string]any `json:"meta"  db:"meta"  quarry:"patch"`
	Codes []string       `json:"codes" db:"codes" quarry:"patch"`
	Shape sealedShape    `json:"shape" db:"shape" quarry:"patch"`
	Note  *string        `json:"note"  db:"note"  quarry:"patch"`
}

// A parsed patch writes what its parser validated: what Operations and
// AffectedPaths return, and the operation a validator is handed, are copies,
// so assigning to one, or into its value, changes nothing the patch applies,
// compiles or reports.
func TestParsedPatch_IsSealed(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[sealedRow](gen)
	require.NoError(t, err)
	applier, err := patch.NewApplier[sealedRow](gen, nil)
	require.NoError(t, err)
	next := &sealedShape{Tags: []string{"n"}}
	parsed, err := patch.NewParser(schema, nil).ParseOps([]patch.RawPatchOp{
		{Op: "replace", Path: "/name", Value: "approved", HasValue: true},
		{Op: "replace", Path: "/meta", Value: map[string]any{"a": []any{"x"}}, HasValue: true},
		{Op: "replace", Path: "/codes", Value: []string{"c"}, HasValue: true},
		{Op: "replace", Path: "/shape", Value: sealedShape{Tags: []string{"t"}, Labels: map[string]string{"k": "v"}, Next: next}, HasValue: true},
		{Op: "remove", Path: "/note"},
	})
	require.NoError(t, err)
	want, err := applier.Apply(parsed, sealedRow{Note: new("old")})
	require.NoError(t, err)
	compiled, err := patchtest.Render(parsed, filtersql.SQLite(), nil)
	require.NoError(t, err)
	paths := parsed.AffectedPaths()

	rewrite := func(op *patch.PatchOperation) {
		switch v := op.Value.(type) {
		case string:
			op.Value = "changed"
		case map[string]any:
			nested, ok := v["a"].([]any)
			if ok {
				nested[0] = "changed"
			}
			v["b"] = "changed"
		case []string:
			v[0] = "changed"
		case []any:
			v[0] = "changed"
		case sealedShape:
			v.Tags[0], v.Labels["k"], v.Next.Tags[0] = "changed", "changed", "changed"
		}
		op.Op, op.Path = patch.PatchOpRemove, "/changed"
	}
	operations := parsed.Operations()
	require.Len(t, operations, 5)
	for i, op := range operations {
		rewrite(op)
		operations[i] = nil
	}
	parsed.AffectedPaths()[0] = "/changed"
	audited, ok := parsed.AuditInfo()["affected_paths"].([]string)
	require.True(t, ok)
	audited[0] = "/changed"
	err = patch.ApplyPolicy(parsed, nil, func(op *patch.PatchOperation) error {
		rewrite(op)
		return nil
	})
	require.NoError(t, err)

	got, err := applier.Apply(parsed, sealedRow{Note: new("old")})
	require.NoError(t, err)
	assert.Equal(t, want, got)
	recompiled, err := patchtest.Render(parsed, filtersql.SQLite(), nil)
	require.NoError(t, err)
	assert.Equal(t, compiled, recompiled)
	assert.Equal(t, paths, parsed.AffectedPaths())
	assert.Equal(t, []string{"/codes", "/meta", "/name", "/note", "/shape"}, paths)
}

// reusedBuffer decodes text into the memory it already holds, as a type
// written to decode many values without allocating does.
type reusedBuffer struct{ b []byte }

func (v reusedBuffer) MarshalText() ([]byte, error) {
	text := slices.Clone(v.b)
	return text, nil
}

func (v *reusedBuffer) UnmarshalText(text []byte) error {
	v.b = append(v.b[:0], text...)
	return nil
}

// Apply writes a copy of the value it is given: a field whose type decodes
// into its own memory is decoded into memory of the result's, so the
// caller's value stays as it was, through a pointer and whether the patch
// applies or a later operation fails.
func TestApply_LeavesTheGivenValue(t *testing.T) {
	type row struct {
		Code reusedBuffer  `json:"code" db:"code" quarry:"patch"`
		Next *reusedBuffer `json:"next" db:"next" quarry:"patch"`
		Size int8          `json:"size" db:"size" quarry:"patch"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[row](gen)
	require.NoError(t, err)
	// A path of no declared type parses any value, which the field refuses
	// as the patch applies.
	err = schema.UpdatePath("/size", func(size *patch.PathSchema) { size.GoType, size.DataType = nil, core.FieldTypeAny })
	require.NoError(t, err)
	parser := patch.NewParser(schema, nil)
	applier, err := patch.NewApplier[row](gen, nil)
	require.NoError(t, err)
	given := row{Code: reusedBuffer{[]byte("held")}, Next: &reusedBuffer{[]byte("held")}}

	parsed, err := parser.Parse([]byte(`[{"op":"replace","path":"/code","value":"new"},{"op":"replace","path":"/next","value":"new"}]`))
	require.NoError(t, err)
	applied, err := applier.Apply(parsed, given)
	require.NoError(t, err)
	assert.Equal(t, "new", string(applied.Code.b))
	assert.Equal(t, "new", string(applied.Next.b))
	assert.Equal(t, "held", string(given.Code.b))
	assert.Equal(t, "held", string(given.Next.b))

	parsed, err = parser.Parse([]byte(`[{"op":"replace","path":"/code","value":"new"},{"op":"replace","path":"/size","value":"wide"}]`))
	require.NoError(t, err)
	_, err = applier.Apply(parsed, given)
	require.Error(t, err)
	assert.Equal(t, "held", string(given.Code.b), "after a patch that fails")
}
