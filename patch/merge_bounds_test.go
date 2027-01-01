//go:build unit

package patch_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// A member nested d objects deep is a d-segment pointer, bounded like one.
func TestParseMergePatch_BoundsDepth(t *testing.T) {
	cfg := core.DefaultConfig()
	cfg.MaxDepth = 3
	_, err := patch.ParseMergePatch([]byte(`{"doc":{"a":{"b":1}}}`), patchtest.MergeSchema(""), cfg)
	require.NoError(t, err)
	_, err = patch.ParseMergePatch([]byte(`{"doc":{"a":{"b":{"c":1}}}}`), patchtest.MergeSchema(""), cfg)
	requireCode(t, err, quarryerr.CodeDepthExceeded.String())

	// Arrays replace whole; objects inside them do not merge.
	_, err = patch.ParseMergePatch([]byte(`{"doc":{"a":[[{"x":{"y":{"z":1}}}]]}}`), patchtest.MergeSchema(""), cfg)
	require.NoError(t, err)
}

// Every nested object that merges is an operation; scalar members are not.
func TestParseMergePatch_BoundsNestedObjects(t *testing.T) {
	objects := func(n int) string {
		members := make([]string, n)
		for i := range n {
			members[i] = fmt.Sprintf(`"o%d":{"x":%d}`, i, i)
		}
		objects := `{"doc":{` + strings.Join(members, ",") + `}}`
		return objects
	}
	_, err := patch.ParseMergePatch([]byte(objects(9)), patchtest.MergeSchema(""), nil) // 1 + 9 = MaxOperations
	require.NoError(t, err)
	_, err = patch.ParseMergePatch([]byte(objects(10)), patchtest.MergeSchema(""), nil)
	requireCode(t, err, quarryerr.CodeTooManyOps.String())

	scalars := make([]string, 1000)
	for i := range scalars {
		scalars[i] = fmt.Sprintf(`"k%d":%d`, i, i)
	}
	_, err = patch.ParseMergePatch([]byte(`{"doc":{`+strings.Join(scalars, ",")+`}}`), patchtest.MergeSchema(""), nil)
	require.NoError(t, err)
}
