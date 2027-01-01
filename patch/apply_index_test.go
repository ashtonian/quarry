//go:build unit

package patch_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// An array's element has one spelling in a path, so a policy on it judges
// every write of it. Each other spelling a number has is refused where it
// meets an array, whichever path of an operation holds it, and is a name
// like any other in an object.
func TestApply_AnArrayIndexHasOneSpelling(t *testing.T) {
	type row struct {
		Doc map[string]any `json:"doc" quarry:"patch"`
	}
	transfer := []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpAdd, patch.PatchOpRemove, patch.PatchOpMove, patch.PatchOpCopy, patch.PatchOpTest}
	schema := newSchema("rows", 20, map[string]*patch.PathSchema{
		"/doc":    {AllowedOps: transfer, DataType: core.FieldTypeJSON, SQLColumn: "doc"},
		"/doc/**": {AllowedOps: transfer, DataType: core.FieldTypeAny},
	})
	policy := mustPolicy(t, patch.ForbidPaths("/doc/list/1"))
	applier, err := patch.NewApplier[row](core.NewSchemaGenerator(), nil)
	require.NoError(t, err)
	const held = `{"list":["p","q"],"object":{"01":"old","+1":"old"},"rows":[{"a":1},{"b":2},["x","y"]]}`

	apply := func(body string) (string, error) {
		parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
		require.NoError(t, err)
		err = patch.ApplyPolicy(parsed, policy)
		if err != nil {
			return "", err
		}
		var target row
		require.NoError(t, json.Unmarshal([]byte(held), &target.Doc))
		patched, err := applier.Apply(parsed, target)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(patched.Doc)
		require.NoError(t, err)
		text := string(encoded)
		return text, nil
	}

	_, err = apply(`[{"op":"replace","path":"/doc/list/1","value":"x"}]`)
	requireCode(t, err, quarryerr.CodePatchPolicyForbidden.String())
	for _, index := range []string{"01", "+1", "001"} {
		for _, body := range []string{
			`[{"op":"replace","path":"/doc/list/` + index + `","value":"x"}]`,
			`[{"op":"add","path":"/doc/list/` + index + `","value":"x"}]`,
			`[{"op":"remove","path":"/doc/list/` + index + `"}]`,
			`[{"op":"test","path":"/doc/list/` + index + `","value":"q"}]`,
			`[{"op":"copy","from":"/doc/list/` + index + `","path":"/doc/taken"}]`,
			`[{"op":"move","from":"/doc/list/` + index + `","path":"/doc/taken"}]`,
			`[{"op":"copy","from":"/doc/list/0","path":"/doc/list/` + index + `"}]`,
			// The array stands there only once an earlier operation, or the
			// move's own removal, has run.
			`[{"op":"replace","path":"/doc/object","value":["p","q"]},{"op":"replace","path":"/doc/object/` + index + `","value":"x"}]`,
			`[{"op":"move","from":"/doc/rows/0","path":"/doc/rows/1/` + index + `"}]`,
		} {
			_, err = apply(body)
			requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
			require.ErrorContains(t, err, "is no array index", body)
		}
	}

	written, err := apply(`[{"op":"replace","path":"/doc/object/01","value":"new"},{"op":"move","from":"/doc/list/0","path":"/doc/object/+1"},{"op":"test","path":"/doc/object/+1","value":"p"}]`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"list":["q"],"object":{"01":"new","+1":"p"},"rows":[{"a":1},{"b":2},["x","y"]]}`, written)
}
