//go:build unit

package patch_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// Removing a struct member encoding/json writes whatever it holds leaves a
// document the type never writes, which SQL would store and Apply would
// not: JSON Patch refuses it, as a merge patch does. A member the type
// omits when zero is removed.
func TestParse_RefusesRemovingAMemberTheTypeWrites(t *testing.T) {
	gen := core.NewSchemaGenerator()
	schema := patchtest.MemberPatchSchema(t, gen)
	parser := patch.NewParser(schema, nil)
	_, err := parser.Parse([]byte(`[{"op":"remove","path":"/dims/w"}]`))
	requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
	_, err = patch.ParseMergePatch([]byte(`{"dims":{"w":null}}`), schema, nil)
	requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
	for _, member := range []string{"note", "at"} {
		_, err = parser.Parse([]byte(`[{"op":"remove","path":"/dims/` + member + `"}]`))
		require.NoError(t, err, member)
	}
}

// An append takes an array: RFC 6902's add at an object's "-" would write a
// member of that name.
func TestApplier_AnAppendToADocumentThatIsNoArrayFails(t *testing.T) {
	type row struct {
		ID  int64 `json:"id" db:"id"`
		Doc any   `json:"doc" db:"doc" quarry:"patch" patch_ops:"replace,array_append"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[row](gen)
	require.NoError(t, err)
	parser := patch.NewParser(schema, nil)
	applier, err := patch.NewApplier[row](gen, nil)
	require.NoError(t, err)
	for _, tt := range []struct {
		name      string
		doc, want any
	}{
		{"an object", map[string]any{"a": "x"}, nil},
		{"a string", "x", nil},
		{"an array", []any{"a"}, []any{"a", "b"}},
		{"null", nil, []any{"b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.Parse([]byte(`[{"op":"array_append","path":"/doc","value":"b"}]`))
			require.NoError(t, err)
			applied, err := applier.Apply(parsed, row{ID: 1, Doc: tt.doc})
			if tt.want == nil {
				requireCode(t, err, quarryerr.CodePatchValueInvalid.String())
				require.ErrorContains(t, err, "the value at /doc is not an array to append to")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, applied.Doc)
		})
	}
}

// An add at the end of a native array a value holds as nil appends to an
// empty one, as an array_append does and as a store's NULL array takes it.
func TestApplier_AnAddAtANilArraysEndAppends(t *testing.T) {
	gen := core.NewSchemaGenerator()
	parser := patch.NewParser(patchtest.MemberPatchSchema(t, gen), nil)
	applier, err := patch.NewApplier[patchtest.ApplyRow](gen, nil)
	require.NoError(t, err)
	for _, body := range []string{`[{"op":"add","path":"/tags/-","value":"b"}]`, `[{"op":"array_append","path":"/tags","value":"b"}]`} {
		parsed, err := parser.Parse([]byte(body))
		require.NoError(t, err, body)
		applied, err := applier.Apply(parsed, patchtest.ApplyRow{ID: 1})
		require.NoError(t, err, body)
		assert.Equal(t, []string{"b"}, applied.Tags, body)
	}
}

// A ParsedPatch no parser produced is refused, never applied or compiled.
func TestApplier_RefusesUnparsedPatches(t *testing.T) {
	gen := core.NewSchemaGenerator()
	applier, err := patch.NewApplier[patchtest.ApplyRow](gen, nil)
	require.NoError(t, err)
	byHand := []*patch.ParsedPatch{
		nil,
		{Operations: []*patch.PatchOperation{{Op: patch.PatchOpReplace, Path: "/name", Value: "x"}}},
	}
	for _, p := range byHand {
		_, err := applier.Apply(p, patchtest.ApplyRow{})
		require.ErrorIs(t, err, patch.ErrUnparsed, "Apply: %v", err)
		_, err = patch.BuildPatchSQL(p, filtersql.SQLite())
		require.ErrorIs(t, err, patch.ErrUnparsed, "BuildPatchSQL: %v", err)
		err = patch.ApplyPolicy(p, nil)
		require.ErrorIs(t, err, patch.ErrUnparsed, "ApplyPolicy: %v", err)
	}
}

// applyDeclaredRow holds the documents of ApplyRow in columns declared
// JSON, which an apply decodes as a row read from the database is.
type applyDeclaredRow struct {
	ID   int64               `json:"id" db:"id"`
	Dims patchtest.ApplyDims `json:"dims" db:"dims" quarry:"patch" storage:"jsonb"`
	Meta map[string]any      `json:"meta" db:"meta" quarry:"patch" storage:"jsonb"`
}

// A copy or a move into a document's member writes a value no parse sees,
// so the apply judges it where the patched document decodes. It refuses
// each member left holding what its type does not take, at the member and
// in JSON's terms, as a parse refuses a value: a request reads no Go type.
func TestApplier_RefusesATransferTheMembersTypeDoesNotTake(t *testing.T) {
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove, patch.PatchOpMove, patch.PatchOpCopy}
	members := map[string]string{"/meta/**": "meta", "/dims/*": "dims"}
	meta := map[string]any{"text": "a", "part": map[string]any{"w": 1}}
	apply := map[string]func(t *testing.T, body string) error{
		"a column of its type's JSON": func(t *testing.T, body string) error {
			err := applyTransfer(t, ops, members, body, patchtest.ApplyRow{ID: 1, Dims: patchtest.ApplyDims{Note: "x"}, Meta: meta})
			return err
		},
		"a column declared JSON": func(t *testing.T, body string) error {
			err := applyTransfer(t, ops, members, body, applyDeclaredRow{ID: 1, Dims: patchtest.ApplyDims{Note: "x"}, Meta: meta})
			return err
		},
	}
	tests := []struct {
		name, body string
		refusals   map[string]string
	}{
		{"a copy within the document", `[{"op":"copy","from":"/dims/note","path":"/dims/w"}]`,
			map[string]string{"/dims/w": "invalid value for path '/dims/w': expected an integer, got a string"}},
		{"a move within the document", `[{"op":"move","from":"/dims/note","path":"/dims/w"}]`,
			map[string]string{"/dims/w": "invalid value for path '/dims/w': expected an integer, got a string"}},
		{"copies from another column", `[{"op":"copy","from":"/meta/text","path":"/dims/w"},{"op":"copy","from":"/meta/part","path":"/dims/h"}]`,
			map[string]string{
				"/dims/h": "invalid value for path '/dims/h': expected an integer, got an object",
				"/dims/w": "invalid value for path '/dims/w': expected an integer, got a string",
			}},
	}
	for column, run := range apply {
		for _, tt := range tests {
			t.Run(column+"/"+tt.name, func(t *testing.T) {
				err := run(t, tt.body)
				got := map[string]string{}
				for _, refusal := range refusalsOf(err) {
					assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code)
					got[refusal.Path] = refusal.Message
				}
				assert.Equal(t, tt.refusals, got, "%v", err)
			})
		}
	}
}

// applyTransfer applies body, a JSON Patch, to row, whose schema allows
// ops on the members of the documents columns names by pattern.
func applyTransfer[T any](t *testing.T, ops []patch.PatchOp, columns map[string]string, body string, row T) error {
	t.Helper()
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[T](gen)
	require.NoError(t, err)
	for path, column := range columns {
		require.NoError(t, schema.AddPath(path, &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: column}))
	}
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
	require.NoError(t, err)
	applier, err := patch.NewApplier[T](gen, nil)
	require.NoError(t, err)
	_, err = applier.Apply(parsed, row)
	return err
}
