//go:build unit

package backend

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/patch"
)

// The members an update gives values to are those its patches write, a
// path below a member writing it; a member no patch writes keeps the
// value it had.
func TestWriteMembers_Patched(t *testing.T) {
	members := WriteMembers{
		Create: map[string]string{"sku": "sku"},
		Update: map[string]string{"title": "name", "note": "note", "attrs": "attrs"},
	}
	writing := func(paths ...string) *patch.ParsedPatch {
		p := &patch.ParsedPatch{AffectedPaths: paths}
		return p
	}
	for _, tc := range []struct {
		name    string
		patches []*patch.ParsedPatch
		want    map[string]string
	}{
		{"a member written whole", []*patch.ParsedPatch{writing("/name")}, map[string]string{"title": "name"}},
		{"a member written below", []*patch.ParsedPatch{writing("/attrs/color/0")}, map[string]string{"attrs": "attrs"}},
		{"every patch of a batch", []*patch.ParsedPatch{writing("/name"), writing("/note")}, map[string]string{"title": "name", "note": "note"}},
		{"a path of no member's column", []*patch.ParsedPatch{writing("/tags", "/sku")}, map[string]string{}},
		{"no patch", nil, map[string]string{}},
		{"a patch that is nil", []*patch.ParsedPatch{nil}, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, members.Patched(tc.patches...))
		})
	}
}
