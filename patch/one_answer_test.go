//go:build unit

package patch_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

type answerStep struct {
	Name string `json:"name" required:"create,replace" maxlen:"3"`
	N    int    `json:"n" min:"1" default:"5"`
	Kind string `json:"kind" enum:"a,b" default:"a"`
}

type answerMust struct {
	Name string `json:"name" required:"patch"`
}

type answerDoc struct {
	Kind  string         `json:"kind" enum:"a,b"`
	Free  string         `json:"free"`
	Part  answerStep     `json:"part"`
	Loose map[string]any `json:"loose"`
	Tags  []string       `json:"tags" enum:"a,b"`
	Steps []answerStep   `json:"steps"`
	Pair  [2]string      `json:"pair"`
}

type answerRow struct {
	Name  string       `json:"name" db:"name" quarry:"patch" patch_ops:"add,replace,copy" enum:"a,b"`
	Text  string       `json:"text" db:"text" quarry:"patch" patch_ops:"replace,copy"`
	Tags  []string     `json:"tags" db:"tags" quarry:"patch" patch_ops:"add,replace,array_append" enum:"a,b"`
	Steps []answerStep `json:"steps" db:"steps" quarry:"patch" patch_ops:"add,replace,array_append"`
	Musts []answerMust `json:"musts" db:"musts" quarry:"patch" patch_ops:"replace,array_append"`
	Doc   answerDoc    `json:"doc" db:"doc" quarry:"patch" patch_ops:"add,replace"`
}

// heldAnswers is a row whose documents hold the values copies read: text
// and doc.free one Kind's enum refuses, doc.loose a step that breaks each
// of its members' constraints.
func heldAnswers() answerRow {
	row := answerRow{
		Name: "a", Text: "zzz", Tags: []string{"a"}, Steps: []answerStep{{Name: "s", N: 1, Kind: "a"}},
		Doc: answerDoc{
			Kind: "a", Free: "zzz", Tags: []string{"a"}, Steps: []answerStep{{Name: "s", N: 1, Kind: "a"}}, Pair: [2]string{"x", "y"},
			Loose: map[string]any{"bad": map[string]any{"name": "long", "n": 0, "kind": "q"}, "good": map[string]any{"name": "ok", "n": 2, "kind": "b"}, "empty": map[string]any{}},
		},
	}
	return row
}

// applyAnswers applies body to heldAnswers' row, opened below every field.
func applyAnswers(t *testing.T, body string) (answerRow, error) {
	t.Helper()
	generator := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[answerRow](generator)
	require.NoError(t, err)
	every := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpCopy, patch.PatchOpArrayAppend}
	for _, path := range []string{"/tags/*", "/steps/*", "/steps/*/*", "/doc/*", "/doc/*/*"} {
		require.NoError(t, schema.AddPath(path, &patch.PathSchema{AllowedOps: every}))
	}
	parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
	if err != nil {
		return answerRow{}, err
	}
	applier, err := patch.NewApplier[answerRow](generator, nil)
	require.NoError(t, err)
	row, err := applier.Apply(parsed, heldAnswers())
	return row, err
}

// One value a tag refuses is refused alike by every operation that can set
// it: at a field, at an element and at a member, as it is parsed, or, for a
// copy, as it is applied.
func TestEveryWrite_IsHeldToTheTagsOfWhatItSets(t *testing.T) {
	const (
		text = `"zzz"`
		step = `{"name":"long","n":0,"kind":"q"}`
	)
	tests := []struct {
		name string
		ops  []string
		// at is the pointer each op writes the value at, and broken the
		// members of it that break their tags, with each one's reason.
		at     []string
		broken map[string]string
	}{
		{
			name:   "a field",
			ops:    []string{`{"op":"add","path":"/name","value":` + text + `}`, `{"op":"replace","path":"/name","value":` + text + `}`, `{"op":"copy","from":"/text","path":"/name"}`},
			at:     []string{"/name", "/name", "/name"},
			broken: map[string]string{"": `value "zzz" is not one of: a, b`},
		},
		{
			name: "an element of a list",
			ops: []string{
				`{"op":"replace","path":"/tags","value":[` + text + `]}`, `{"op":"add","path":"/tags/0","value":` + text + `}`, `{"op":"replace","path":"/tags/0","value":` + text + `}`,
				`{"op":"add","path":"/tags/-","value":` + text + `}`, `{"op":"array_append","path":"/tags","value":` + text + `}`, `{"op":"copy","from":"/text","path":"/tags/0"}`, `{"op":"copy","from":"/text","path":"/tags/-"}`,
			},
			at:     []string{"/tags", "/tags/0", "/tags/0", "/tags/-", "/tags", "/tags/0", "/tags/-"},
			broken: map[string]string{"": `value "zzz" is not one of: a, b`},
		},
		{
			name: "an element of a document's list",
			ops: []string{
				`{"op":"add","path":"/doc/tags/0","value":` + text + `}`, `{"op":"replace","path":"/doc/tags/0","value":` + text + `}`,
				`{"op":"add","path":"/doc/tags/-","value":` + text + `}`, `{"op":"array_append","path":"/doc/tags","value":` + text + `}`, `{"op":"copy","from":"/text","path":"/doc/tags/0"}`,
			},
			at:     []string{"/doc/tags/0", "/doc/tags/0", "/doc/tags/-", "/doc/tags", "/doc/tags/0"},
			broken: map[string]string{"": `value "zzz" is not one of: a, b`},
		},
		{
			name: "a member",
			ops: []string{
				`{"op":"add","path":"/doc/kind","value":` + text + `}`, `{"op":"replace","path":"/doc/kind","value":` + text + `}`,
				`{"op":"copy","from":"/doc/free","path":"/doc/kind"}`, `{"op":"copy","from":"/text","path":"/doc/kind"}`,
			},
			at:     []string{"/doc/kind", "/doc/kind", "/doc/kind", "/doc/kind"},
			broken: map[string]string{"": `value "zzz" is not one of: a, b`},
		},
		{
			name: "the members of a document",
			ops: []string{
				`{"op":"replace","path":"/steps","value":[` + step + `]}`, `{"op":"add","path":"/steps/0","value":` + step + `}`, `{"op":"replace","path":"/steps/0","value":` + step + `}`,
				`{"op":"add","path":"/steps/-","value":` + step + `}`, `{"op":"array_append","path":"/steps","value":` + step + `}`, `{"op":"copy","from":"/doc/loose/bad","path":"/steps/0"}`,
				`{"op":"add","path":"/doc/steps/-","value":` + step + `}`, `{"op":"array_append","path":"/doc/steps","value":` + step + `}`, `{"op":"copy","from":"/doc/loose/bad","path":"/doc/steps/0"}`,
				`{"op":"add","path":"/doc/part","value":` + step + `}`, `{"op":"copy","from":"/doc/loose/bad","path":"/doc/part"}`,
			},
			at: []string{
				"/steps/0", "/steps/0", "/steps/0", "/steps/-", "/steps/-", "/steps/0",
				"/doc/steps/-", "/doc/steps/-", "/doc/steps/0", "/doc/part", "/doc/part",
			},
			broken: map[string]string{
				"/kind": `value "q" is not one of: a, b`, "/n": "0 is less than the minimum 1", "/name": "4 characters is more than the maximum length 3",
			},
		},
	}
	for _, tt := range tests {
		for i, op := range tt.ops {
			t.Run(tt.name+"/"+op, func(t *testing.T) {
				_, err := applyAnswers(t, "["+op+"]")
				want, got := map[string]string{}, map[string]string{}
				for member, reason := range tt.broken {
					where := tt.at[i] + member
					want[where] = fmt.Sprintf("invalid value for path '%s' at index 0: %s", where, reason)
				}
				for _, refusal := range refusalsOf(err) {
					assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code)
					got[refusal.Path] = refusal.Message
				}
				assert.Equal(t, want, got, "%v", err)
			})
		}
	}
}

// An appended element, and a copied one, is a value its type writes: it
// takes its members' defaults and holds those a patch requires.
func TestAppend_ResolvesTheElementAsAWholeWriteDoes(t *testing.T) {
	filled := answerStep{N: 5, Kind: "a"}
	for _, op := range []string{
		`{"op":"array_append","path":"/steps","value":{}}`, `{"op":"add","path":"/steps/-","value":{}}`,
		`{"op":"array_append","path":"/doc/steps","value":{}}`, `{"op":"add","path":"/doc/steps/-","value":{}}`,
	} {
		row, err := applyAnswers(t, "["+op+"]")
		require.NoError(t, err, op)
		steps := row.Steps
		if strings.Contains(op, "/doc/") {
			steps = row.Doc.Steps
		}
		require.Len(t, steps, 2, op)
		assert.Equal(t, filled, steps[1], op)
	}

	row, err := applyAnswers(t, `[{"op":"array_append","path":"/doc/tags","value":"b"},{"op":"copy","from":"/doc/loose/good","path":"/doc/part"},{"op":"copy","from":"/name","path":"/doc/kind"}]`)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, row.Doc.Tags)
	assert.Equal(t, answerStep{Name: "ok", N: 2, Kind: "b"}, row.Doc.Part)

	for op, refused := range map[string]struct{ path, reason string }{
		`{"op":"array_append","path":"/musts","value":{}}`:            {"/musts/-/name", "is required on patch"},
		`{"op":"copy","from":"/text","path":"/doc/pair/0"}`:           {"/doc/pair", "the array holds exactly 2 elements"},
		`{"op":"array_append","path":"/doc/pair","value":"z"}`:        {"/doc/pair", "the array holds exactly 2 elements"},
		`{"op":"array_append","path":"/steps","value":{"name":7}}`:    {"/steps/-/name", "expected a string, got a number"},
		`{"op":"array_append","path":"/doc/steps","value":{"n":"x"}}`: {"/doc/steps/-/n", "expected an integer, got a string"},
	} {
		_, err = applyAnswers(t, "["+op+"]")
		refusals := refusalsOf(err)
		require.Len(t, refusals, 1, "%s: %v", op, err)
		assert.Equal(t, refused.path, refusals[0].Path, op)
		assert.Contains(t, refusals[0].Message, refused.reason, op)
	}
}
