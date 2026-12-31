//go:build unit

package patch_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

func requestTextSchema() *patch.PatchSchema {
	ops := []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpAdd, patch.PatchOpRemove, patch.PatchOpCopy, patch.PatchOpMove, patch.PatchOpArrayAppend}
	textSchema := newSchema("items", 20, map[string]*patch.PathSchema{
		"/name":   {AllowedOps: ops, DataType: core.FieldTypeString, GoType: reflect.TypeFor[string](), SQLColumn: "name"},
		"/doc":    {AllowedOps: ops, DataType: core.FieldTypeJSON, SQLColumn: "doc"},
		"/doc/**": {AllowedOps: ops, DataType: core.FieldTypeAny},
		"/tags":   {AllowedOps: ops, DataType: core.FieldTypeArray, GoType: reflect.TypeFor[[]string](), SQLColumn: "tags"},
	})
	return textSchema
}

// A patch's text — every string of its values, a document's member names,
// its paths — is valid UTF-8 without U+0000, whichever way it arrives: a
// JSON body (whose decoder refuses invalid UTF-8 itself, and reads \u0000 as
// the character), Go values, or a merge patch. PostgreSQL refuses either in
// a text or jsonb parameter, so the patch is refused at parse instead.
func TestParse_RefusesInvalidText(t *testing.T) {
	refused := func(t *testing.T, err error, code string) {
		t.Helper()
		requireCode(t, err, code)
		assert.ErrorIs(t, err, corevalue.ErrInvalidText)
	}
	for _, bad := range []struct{ name, text string }{{"U+0000", "\x00"}, {"invalid UTF-8", "\xff"}} {
		t.Run(bad.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				op   patch.RawPatchOp
				code string
			}{
				{"a field's value", patch.RawPatchOp{Op: "replace", Path: "/name", Value: "a" + bad.text, HasValue: true}, "E2077"},
				{"a document's member", patch.RawPatchOp{Op: "replace", Path: "/doc", Value: map[string]any{"k": "v" + bad.text}, HasValue: true}, "E2077"},
				{"a document's member name", patch.RawPatchOp{Op: "replace", Path: "/doc", Value: map[string]any{"k" + bad.text: "v"}, HasValue: true}, "E2077"},
				{"a list's element", patch.RawPatchOp{Op: "replace", Path: "/tags", Value: []any{"a", "b" + bad.text}, HasValue: true}, "E2077"},
				{"an appended element", patch.RawPatchOp{Op: "array_append", Path: "/tags", Value: "b" + bad.text, HasValue: true}, "E2077"},
				{"a member's path", patch.RawPatchOp{Op: "add", Path: "/doc/a" + bad.text, Value: 1, HasValue: true}, quarryerr.CodeInvalidPatchOp.String()},
				{"a copy's source", patch.RawPatchOp{Op: "copy", From: "/doc/a" + bad.text, Path: "/doc/b"}, quarryerr.CodeInvalidPatchOp.String()},
			} {
				t.Run(tc.name, func(t *testing.T) {
					_, err := patch.NewParser(requestTextSchema(), nil).ParseOps([]patch.RawPatchOp{tc.op})
					refused(t, err, tc.code)
				})
			}
			t.Run("merge patch", func(t *testing.T) {
				for _, body := range []map[string]any{
					{"name": "a" + bad.text},
					{"doc": map[string]any{"k": map[string]any{"k" + bad.text: "v"}}},
					{"tags": []any{"b" + bad.text}},
				} {
					_, err := patch.ParseMergePatchMap(body, requestTextSchema(), nil)
					refused(t, err, "E2077")
				}
				_, err := patch.ParseMergePatchMap(map[string]any{"na" + bad.text + "me": "x"}, requestTextSchema(), nil)
				refused(t, err, quarryerr.CodePatchFieldNotFound.String())
			})
		})
	}

	t.Run("a JSON body's \\u0000", func(t *testing.T) {
		for _, body := range []string{
			`[{"op":"replace","path":"/name","value":"a\u0000b"}]`,
			`[{"op":"replace","path":"/doc","value":{"k\u0000":"v"}}]`,
			`[{"op":"add","path":"/doc/a\u0000b","value":1}]`,
		} {
			_, err := patch.NewParser(requestTextSchema(), nil).Parse([]byte(body))
			require.Error(t, err, body)
			require.ErrorIs(t, err, corevalue.ErrInvalidText, body)
		}
		_, err := patch.ParseMergePatch([]byte(`{"doc":{"k":"v\u0000"}}`), requestTextSchema(), nil)
		refused(t, err, "E2077")
	})
	t.Run("valid text", func(t *testing.T) {
		_, err := patch.NewParser(requestTextSchema(), nil).ParseOps([]patch.RawPatchOp{
			{Op: "replace", Path: "/name", Value: "café \U0001F600 \x01", HasValue: true},
			{Op: "add", Path: "/doc/é", Value: map[string]any{"�": "v"}, HasValue: true},
		})
		require.NoError(t, err)
	})
}

// A Go value read through its JSON encoding is held to the same text: the
// encoding would write U+FFFD for what is not valid UTF-8, and the patch would
// store another text than the application gave.
func TestParse_RefusesInvalidTextOfATypedValue(t *testing.T) {
	type address struct {
		City  string            `json:"city"`
		Lines []string          `json:"lines,omitempty"`
		Notes map[string]string `json:"notes,omitempty"`
	}
	schema := newSchema("items", 20, map[string]*patch.PathSchema{
		"/name":    {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, GoType: reflect.TypeFor[string](), SQLColumn: "name"},
		"/doc":     {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeJSON, SQLColumn: "doc"},
		"/address": {AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeObject, GoType: reflect.TypeFor[address](), SQLColumn: "address"},
	})
	for _, tt := range []struct {
		name, member string
		value        any
		path         string
	}{
		{"a struct's member", "address", address{City: "a\xff"}, "/address/city"},
		{"a pointer's list", "address", &address{Lines: []string{"a", "b\xff"}}, "/address/lines/1"},
		{"a typed column's map", "address", map[string]any{"notes": map[string]any{"k": "\xff"}}, "/address/notes/k"},
		{"a member name", "address", address{Notes: map[string]string{"k\xff": "v"}}, "/address/notes"},
		{"a typed map", "doc", map[string]string{"k": "a\xff"}, "/doc/k"},
		{"a struct in an untyped document", "doc", address{City: "a\xff"}, "/doc/city"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			refused := func(t *testing.T, err error) {
				t.Helper()
				requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
				require.ErrorIs(t, err, corevalue.ErrInvalidText)
				pe, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok)
				assert.Equal(t, tt.path, pe.Path)
			}
			body := map[string]any{tt.member: tt.value}
			_, err := patch.ParseMergePatchMap(body, schema, nil)
			refused(t, err)
			_, err = patch.Prepare(patch.Merge(body), schema, nil)
			refused(t, err)
			_, err = patch.NewParser(schema, nil).ParseOps([]patch.RawPatchOp{{Op: "replace", Path: "/" + tt.member, Value: tt.value, HasValue: true}})
			refused(t, err)
		})
	}

	t.Run("Merge of a struct's own field", func(t *testing.T) {
		name := "caf\xe9"
		_, err := patch.Prepare(patch.Merge(struct {
			Name *string `json:"name,omitempty"`
		}{&name}), schema, nil)
		requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
		require.ErrorIs(t, err, corevalue.ErrInvalidText)
		require.ErrorContains(t, err, "invalid value for path '/name'")
	})
	t.Run("Merge of valid text", func(t *testing.T) {
		parsed, err := patch.Prepare(patch.Merge(map[string]any{"doc": address{City: "café \uFFFD"}}), schema, nil)
		require.NoError(t, err)
		operations := parsed.Operations()
		require.Len(t, operations, 1)
		assert.Equal(t, map[string]any{"city": "café \uFFFD"}, operations[0].Value)
	})
}

// A row that holds text SQLite stored and PostgreSQL refuses can still be
// patched: only the application's values are held to be valid.
func TestApplier_PatchesARowOfInvalidText(t *testing.T) {
	type row struct {
		ID   string            `json:"id"   db:"id"`
		Name string            `json:"name" db:"name" quarry:"patch"`
		Doc  map[string]string `json:"doc"  db:"doc"  quarry:"patch"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[row](gen)
	require.NoError(t, err)
	applier, err := patch.NewApplier[row](gen, nil)
	require.NoError(t, err)
	parsed, err := patch.ParseMergePatch([]byte(`{"doc":{"b":"new"}}`), schema, nil)
	require.NoError(t, err)
	got, err := applier.Apply(parsed, row{ID: "1", Name: "caf\xe9", Doc: map[string]string{"a": "caf\xe9"}})
	require.NoError(t, err)
	assert.Equal(t, "caf\xe9", got.Name)
	assert.Equal(t, "new", got.Doc["b"])
}
