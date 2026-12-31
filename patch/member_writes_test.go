//go:build unit

package patch_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

func memberWritesSchema() *patch.PatchSchema {
	transfer := []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpAdd, patch.PatchOpRemove, patch.PatchOpMove, patch.PatchOpCopy, patch.PatchOpTest}
	paths := map[string]*patch.PathSchema{
		"/tags":   {AllowedOps: []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpAdd, patch.PatchOpArrayAppend}, DataType: core.FieldTypeArray, SQLColumn: "tags"},
		"/tags/-": {AllowedOps: []patch.PatchOp{patch.PatchOpAdd}, DataType: core.FieldTypeString, SQLColumn: "tags"},
		"/labels": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpAdd, patch.PatchOpRemove}, DataType: core.FieldTypeString,
			Relation: &core.RelationSchema{JoinTable: "item_labels", SourceColumns: []string{"item_id"}, TargetColumns: []string{"label_id"}}},
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		paths["/"+name] = &patch.PathSchema{AllowedOps: transfer, DataType: core.FieldTypeJSON, SQLColumn: name}
		paths["/"+name+"/**"] = &patch.PathSchema{AllowedOps: transfer, DataType: core.FieldTypeAny}
	}
	schema := newSchema("items", 20, paths)
	return schema
}

// A patch tells a guard what it writes to a member, whichever operation
// writes it: at the member, above it, below it, or a move that takes it.
func TestParsedPatch_WritesTo(t *testing.T) {
	const five = `[
		{"op":"replace","path":"/a","value":{"x":1,"y":{"z":"deep"},"n":null}},
		{"op":"remove","path":"/c"},
		{"op":"move","from":"/d","path":"/e"},
		{"op":"test","path":"/f","value":{}}
	]`
	number := json.Number("1")
	for _, tt := range []struct {
		name  string
		merge bool
		body  string
		path  string
		want  []patch.MemberWrite
	}{
		{"a value", false, five, "/a", []patch.MemberWrite{{Path: "/a", Kind: patch.WriteValue, Value: map[string]any{"x": number, "y": map[string]any{"z": "deep"}, "n": nil}}}},
		{"a removal", false, five, "/c", []patch.MemberWrite{{Path: "/c", Kind: patch.WriteRemove}}},
		{"a move's source", false, five, "/d", []patch.MemberWrite{{Path: "/d", Kind: patch.WriteRemove}}},
		{"a move's destination", false, five, "/e", []patch.MemberWrite{{Path: "/e", Kind: patch.WriteFrom, From: "/d"}}},
		{"a test", false, five, "/f", nil},
		{"a member no operation names", false, five, "/b", nil},
		{"a name another starts with", false, five, "/ab", nil},

		{"below a value", false, five, "/a/y/z", []patch.MemberWrite{{Path: "/a/y/z", Kind: patch.WriteValue, Value: "deep"}}},
		{"below a value that lacks it", false, five, "/a/other", []patch.MemberWrite{{Path: "/a/other", Kind: patch.WriteRemove}}},
		{"below a value that holds null", false, five, "/a/n", []patch.MemberWrite{{Path: "/a/n", Kind: patch.WriteRemove}}},
		{"below a removal", false, five, "/c/x", []patch.MemberWrite{{Path: "/c/x", Kind: patch.WriteRemove}}},
		{"below a move's source", false, five, "/d/x", []patch.MemberWrite{{Path: "/d/x", Kind: patch.WriteRemove}}},
		{"below a move's destination", false, five, "/e/x/y", []patch.MemberWrite{{Path: "/e/x/y", Kind: patch.WriteFrom, From: "/d/x/y"}}},

		{"a merge", true, `{"b":{"x":1,"y":null}}`, "/b", []patch.MemberWrite{{Path: "/b", Kind: patch.WriteMerge, Value: map[string]any{"x": number, "y": nil}}}},
		{"a member a merge names", true, `{"b":{"x":{"y":1}}}`, "/b/x/y", []patch.MemberWrite{{Path: "/b/x/y", Kind: patch.WriteValue, Value: number}}},
		{"an object a merge merges", true, `{"b":{"x":{"y":1}}}`, "/b/x", []patch.MemberWrite{{Path: "/b/x", Kind: patch.WriteMerge, Value: map[string]any{"y": number}}}},
		{"a member a merge deletes", true, `{"b":{"x":null}}`, "/b/x", []patch.MemberWrite{{Path: "/b/x", Kind: patch.WriteRemove}}},
		{"a member a merge leaves", true, `{"b":{"x":{"y":1}}}`, "/b/x/z", nil},
		{"a merge patch's null", true, `{"c":null}`, "/c", []patch.MemberWrite{{Path: "/c", Kind: patch.WriteRemove}}},

		{"part of the member", false, `[{"op":"add","path":"/a/x","value":1},{"op":"copy","from":"/b","path":"/a/y"}]`, "/a", []patch.MemberWrite{
			{Path: "/a/x", Kind: patch.WriteValue, Value: number}, {Path: "/a/y", Kind: patch.WriteFrom, From: "/b"},
		}},
		{"in the order they apply", false, `[{"op":"replace","path":"/a","value":{}},{"op":"move","from":"/a","path":"/b"}]`, "/a", []patch.MemberWrite{
			{Path: "/a", Kind: patch.WriteValue, Value: map[string]any{}}, {Path: "/a", Kind: patch.WriteRemove},
		}},
		{"an escaped name", false, `[{"op":"add","path":"/a/x~1y","value":{"m~n":1}}]`, "/a/x~1y/m~0n", []patch.MemberWrite{{Path: "/a/x~1y/m~0n", Kind: patch.WriteValue, Value: number}}},
		{"an element of a list", false, `[{"op":"replace","path":"/a","value":{"l":["p","q"]}}]`, "/a/l/1", []patch.MemberWrite{{Path: "/a/l/1", Kind: patch.WriteValue, Value: "q"}}},

		{"an append", false, `[{"op":"array_append","path":"/tags","value":"x"}]`, "/tags", []patch.MemberWrite{{Path: "/tags", Kind: patch.WriteAddElements, Value: []any{"x"}}}},
		{"an add at the end", false, `[{"op":"add","path":"/tags/-","value":"x"}]`, "/tags", []patch.MemberWrite{{Path: "/tags", Kind: patch.WriteAddElements, Value: []any{"x"}}}},
		{"an append leaves the other elements", false, `[{"op":"array_append","path":"/tags","value":"x"}]`, "/tags/0", nil},
		{"keys added to a relation", false, `[{"op":"add","path":"/labels","value":["r"]}]`, "/labels", []patch.MemberWrite{{Path: "/labels", Kind: patch.WriteAddElements, Value: []any{"r"}}}},
		{"keys taken out of a relation", false, `[{"op":"remove","path":"/labels","value":["r"]}]`, "/labels", []patch.MemberWrite{{Path: "/labels", Kind: patch.WriteRemoveElements, Value: []any{"r"}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var parsed *patch.ParsedPatch
			var err error
			if tt.merge {
				parsed, err = patch.ParseMergePatch([]byte(tt.body), memberWritesSchema(), nil)
			} else {
				parsed, err = patch.NewParser(memberWritesSchema(), nil).Parse([]byte(tt.body))
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, parsed.WritesTo(tt.path))
		})
	}

	t.Run("what it returns is the caller's", func(t *testing.T) {
		parsed, err := patch.NewParser(memberWritesSchema(), nil).Parse([]byte(five))
		require.NoError(t, err)
		written, ok := parsed.WritesTo("/a")[0].Value.(map[string]any)
		require.True(t, ok)
		written["x"] = "changed"
		assert.Equal(t, number, parsed.WritesTo("/a/x")[0].Value)
	})
}
