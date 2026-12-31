//go:build unit

package patch_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// signedDocument is required on patch and defaulted on every operation.
type signedDocument struct {
	Title string `json:"title" required:"patch"`
	Mode  string `json:"mode" default:"auto"`
}

type signedRow struct {
	Doc *signedDocument `json:"doc" db:"doc" quarry:"patch"`
}

// A merge into a typed document writes its object whole where the row
// holds no document, with the patch's defaults, and refuses where that
// whole write leaves out a member the patch requires, as the SQL update
// does: a row that holds no document fails it with the refusal.
func TestComposedPatch_ApplyHoldsAMergeIntoNullToThePatchsRules(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[signedRow](core.NewSchemaGenerator())
	require.NoError(t, err)

	filled, err := patch.ParseMergePatch([]byte(`{"doc":{"title":"t"}}`), schema, nil)
	require.NoError(t, err)
	composed, err := patch.ComposePatch(filled)
	require.NoError(t, err)
	assert.Empty(t, composed.Preconditions())
	write, err := composed.Apply(storedRow(map[string]any{"doc": nil}))
	require.NoError(t, err)
	require.Len(t, write.Values, 1)
	assert.JSONEq(t, `{"title":"t","mode":"auto"}`, write.Values[0].(string))

	partial, err := patch.ParseMergePatch([]byte(`{"doc":{"mode":"m"}}`), schema, nil)
	require.NoError(t, err)
	composed, err = patch.ComposePatch(partial)
	require.NoError(t, err)
	require.Len(t, composed.Preconditions(), 1)
	_, err = composed.Apply(storedRow(map[string]any{"doc": nil}))
	refusal, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code)
	assert.Equal(t, "/doc/title", refusal.Path)
	assert.Contains(t, refusal.Message, `the field holds no document, so the merge writes its object whole: member "title" is required on patch`)

	write, err = composed.Apply(storedRow(map[string]any{"doc": `{"title":"s","mode":"x"}`}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"s","mode":"m"}`, write.Values[0].(string), "a stored document is merged into")
}

type titledDocument struct {
	Title string `json:"title,omitempty" required:"patch"`
	Note  string `json:"note,omitempty"`
}

type titledRow struct {
	Doc titledDocument `json:"doc" db:"doc" quarry:"patch"`
}

// A move removes its source, which a member a patch requires refuses.
func TestParse_RefusesAMoveFromAMemberAPatchRequires(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[titledRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove, patch.PatchOpMove}
	require.NoError(t, schema.AddPath("/doc/**", &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: "doc"}))
	parser := patch.NewParser(schema, nil)

	_, err = parser.Parse([]byte(`[{"op":"move","from":"/doc/title","path":"/doc/note"}]`))
	require.ErrorContains(t, err, `the move to '/doc/note' removes it: member "title" is required on patch, so it cannot be removed`)
	_, err = parser.Parse([]byte(`[{"op":"move","from":"/doc/note","path":"/doc/title"}]`))
	require.NoError(t, err)
}

type requiredLine struct {
	SKU  string `json:"sku" required:"create,replace,patch" minlen:"2"`
	Kind string `json:"kind" enum:"a,b" default:"a"`
}

type requiredSpec struct {
	Name  string                  `json:"name" required:"create,replace,patch" minlen:"1"`
	Owner string                  `json:"owner" required:"create,replace,patch"`
	Size  string                  `json:"size" enum:"small,large" default:"small"`
	Lines []requiredLine          `json:"lines"`
	ByKey map[string]requiredLine `json:"by_key"`
}

type requiredRow struct {
	Spec requiredSpec `json:"spec" db:"spec" quarry:"patch"`
}

// refusalsOf are the refusals err joins, in order.
func refusalsOf(err error) []*quarryerr.Error {
	refusal, ok := err.(*quarryerr.Error) //nolint:errorlint // each joined error is read on its own
	if ok {
		single := []*quarryerr.Error{refusal}
		return single
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil
	}
	var refusals []*quarryerr.Error
	for _, e := range joined.Unwrap() {
		refusals = append(refusals, refusalsOf(e)...)
	}
	return refusals
}

// A write that leaves a document without members it requires is refused for
// each, at the member's own path, beside the constraints the members it
// names break. A member is refused once: the zero value its type writes in
// its place is not held to the member's constraint too.
func TestParse_RefusesEachMemberADocumentIsLeftWithout(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[requiredRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove}
	require.NoError(t, schema.AddPath("/spec/**", &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: "spec"}))
	create := func(body string, _ ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseCreateMembers(decoded(t, body).(map[string]any), schema, nil)
		return parsed, err
	}
	operations := func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.NewParser(schema, nil, opts...).Parse([]byte(body))
		return parsed, err
	}
	merge := func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseMergePatch([]byte(body), schema, nil, opts...)
		return parsed, err
	}
	const spec = `{"name":"n","size":"huge","lines":[{},{"sku":"x"}],"by_key":{"a/b":null}}`
	atSpec := []string{"/spec/by_key/a~1b/sku", "/spec/lines/0/sku", "/spec/owner", "/spec/lines/1/sku", "/spec/size"}
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
		paths      []string
		findings   bool
	}{
		{"a create", `{"spec":{}}`, create, []string{"/spec/name", "/spec/owner"}, false},
		{"a create of nested members", `{"spec":` + spec + `}`, create, atSpec, false},
		{"a JSON Patch replace", `[{"op":"replace","path":"/spec","value":` + spec + `}]`, operations, atSpec, true},
		{"a JSON Patch add of an element", `[{"op":"add","path":"/spec/lines/0","value":{"kind":"z"}}]`, operations, []string{"/spec/lines/0/sku", "/spec/lines/0/kind"}, true},
		{"JSON Patch removes", `[{"op":"remove","path":"/spec/owner"},{"op":"remove","path":"/spec/name"}]`, operations, []string{"/spec/owner", "/spec/name"}, true},
		{"a merge's nulls", `{"spec":{"owner":null,"name":null,"size":"huge"}}`, merge, []string{"/spec/name", "/spec/owner", "/spec/size"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.body)
			var paths []string
			for _, refusal := range refusalsOf(err) {
				paths = append(paths, refusal.Path)
				assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
				assert.Contains(t, refusal.Message, "invalid value for path '"+refusal.Path+"'")
			}
			assert.Equal(t, tt.paths, paths, "%v", err)
			if !tt.findings {
				return
			}
			parsed, err := tt.parse(tt.body, patch.WithFindings())
			require.NoError(t, err)
			var found []string
			for _, finding := range parsed.Findings() {
				found = append(found, finding.Err.Path)
			}
			assert.Equal(t, tt.paths, found)
		})
	}
}

// An operation reports the first members its document is left without and
// how many there were, as it does any failures.
func TestParse_BoundsTheMembersADocumentIsLeftWithout(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[requiredRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	lines := strings.Repeat(`{},`, 11) + `{}`
	_, err = patch.NewParser(schema, nil).Parse([]byte(`[{"op":"replace","path":"/spec","value":{"name":"n","owner":"o","lines":[` + lines + `]}}]`))
	refusals := refusalsOf(err)
	require.Len(t, refusals, 10)
	assert.Equal(t, "/spec/lines/0/sku", refusals[0].Path)
	assert.Equal(t, 12, refusals[0].Details[patch.DetailFailureCount])
}

// taggedProfile holds a list its type leaves out when it is empty, one it
// always writes, and one a patch requires, each bound to hold an element.
type taggedProfile struct {
	Tags   []string `json:"tags,omitempty" minitems:"1"`
	Zones  []string `json:"zones" minitems:"1"`
	Owners []string `json:"owners,omitempty" minitems:"1" required:"patch"`
}

type taggedRow struct {
	Profile taggedProfile `json:"profile" db:"profile" quarry:"patch"`
	Labels  []string      `json:"labels" db:"labels" quarry:"patch" minitems:"1"`
}

// A null of a list its type leaves out when it is empty deletes the member,
// whatever its minitems, as a remove of it does: the counts bound a list
// that is there. It is refused where the type writes the member again,
// where a patch requires it, and for a list column, which a clear leaves
// holding an empty list. An empty list is refused by every spelling, and so
// is a JSON Patch replace with null, which would store a null the type
// never writes.
func TestParse_ANullDeletesAListItsTypeLeavesOut(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[taggedRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove}
	require.NoError(t, schema.AddPath("/profile/**", &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: "profile"}))
	create := func(body string, _ ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseCreateMembers(decoded(t, body).(map[string]any), schema, nil)
		return parsed, err
	}
	operations := func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.NewParser(schema, nil, opts...).Parse([]byte(body))
		return parsed, err
	}
	merge := func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseMergePatch([]byte(body), schema, nil, opts...)
		return parsed, err
	}
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
		// path and reason are the refusal's, empty for a write that is
		// accepted with no finding.
		path, reason string
	}{
		{"a merge's null of a list left out when empty", `{"profile":{"tags":null}}`, merge, "", ""},
		{"a JSON Patch remove of it", `[{"op":"remove","path":"/profile/tags"}]`, operations, "", ""},
		{"a create that sends it null", `{"profile":{"zones":["a"],"tags":null}}`, create, "", ""},
		{"a create that leaves it out", `{"profile":{"zones":["a"]}}`, create, "", ""},
		{"a JSON Patch replace of it with null", `[{"op":"replace","path":"/profile/tags","value":null}]`, operations, "/profile/tags", `member "tags" is left out when it is empty; remove it instead`},
		{"a JSON Patch add of null to it", `[{"op":"add","path":"/profile/tags","value":null}]`, operations, "/profile/tags", `member "tags" is left out when it is empty; remove it instead`},
		{"a merge's empty list", `{"profile":{"tags":[]}}`, merge, "/profile/tags", `member "tags" is left out when it is empty; use null to delete it`},
		{"a JSON Patch replace with an empty list", `[{"op":"replace","path":"/profile/tags","value":[]}]`, operations, "/profile/tags", `member "tags" is left out when it is empty; remove it instead`},
		{"a merge's null of a list its type writes again", `{"profile":{"zones":null}}`, merge, "/profile/zones", `deleting member "zones": it is written again as its zero value`},
		{"a create's null of a list its type writes", `{"profile":{"zones":null}}`, create, "/profile/zones", "0 elements is fewer than the minimum 1"},
		{"a merge's null of a list a patch requires", `{"profile":{"owners":null}}`, merge, "/profile/owners", `member "owners" is required on patch, so a merge cannot delete it`},
		{"a merge's null of a list column", `{"labels":null}`, merge, "/labels", "field cannot be cleared to an empty array (minitems 1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.body)
			if tt.path == "" {
				require.NoError(t, err)
				parsed, err := tt.parse(tt.body, patch.WithFindings())
				require.NoError(t, err)
				assert.Empty(t, parsed.Findings())
				return
			}
			refusals := refusalsOf(err)
			require.Len(t, refusals, 1, "%v", err)
			assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusals[0].Code)
			assert.Equal(t, tt.path, refusals[0].Path)
			assert.Contains(t, refusals[0].Message, tt.reason)
		})
	}
}

// The schema document says a list its type leaves out when it is empty
// takes a null, on every operation, and one its type writes does not.
func TestDocumentRulesOf_AListLeftOutWhenEmptyTakesANull(t *testing.T) {
	for _, op := range []core.WriteOperations{core.WriteCreate, core.WriteReplace, core.WritePatch} {
		document, err := patch.DocumentRulesOf(reflect.TypeFor[taggedProfile](), op)
		require.NoError(t, err)
		require.NotNil(t, document)
		assert.True(t, document.Members["tags"].Nullable, "tags on %s", op)
		assert.False(t, document.Members["zones"].Nullable, "zones on %s", op)
		assert.True(t, document.Members["owners"].Nullable, "owners on %s", op)
	}
}

type defaultedLine struct {
	Kind string `json:"kind" enum:"a,b" default:"a"`
}

// slottedDocument holds fixed-size arrays of structs whose members have
// rules: one of structs, one of arrays of them, one its type leaves out
// when zero, one of pointers, and one whose elements' rules only default.
type slottedDocument struct {
	Name  string             `json:"name,omitempty"`
	Pair  [2]requiredLine    `json:"pair"`
	Grid  [1][2]requiredLine `json:"grid"`
	Spare [2]requiredLine    `json:"spare,omitzero"`
	Refs  [2]*requiredLine   `json:"refs"`
	Kinds [2]defaultedLine   `json:"kinds"`
}

type slottedRow struct {
	Slots slottedDocument `json:"slots" db:"slots" quarry:"patch"`
}

// A fixed-size array held by value that a whole write leaves out, or sends
// as null, is written as its elements, each as a struct left out is: its
// required members are refused at their own paths and its defaults fill
// it. One its type leaves out when zero, and one of pointers, whose
// elements are null, hold no member to fill.
func TestParse_OpensAFixedSizeArrayLeftOut(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[slottedRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove}
	require.NoError(t, schema.AddPath("/slots/**", &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: "slots"}))
	create := func(body string) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseCreateMembers(decoded(t, body).(map[string]any), schema, nil)
		return parsed, err
	}
	operations := func(body string) (*patch.ParsedPatch, error) {
		parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
		return parsed, err
	}
	const (
		pair = `[{"sku":"ab","kind":"b"},{"sku":"cd","kind":"a"}]`
		grid = `[` + pair + `]`
	)
	atPair := []string{"/slots/pair/0/sku", "/slots/pair/1/sku"}
	atGrid := []string{"/slots/grid/0/0/sku", "/slots/grid/0/1/sku"}
	refused := []struct {
		name, body string
		parse      func(string) (*patch.ParsedPatch, error)
		paths      []string
	}{
		{"a create that leaves both out", `{"slots":{}}`, create, append(slices.Clone(atGrid), atPair...)},
		{"a create that leaves the array out", `{"slots":{"grid":` + grid + `}}`, create, atPair},
		{"a create that sends it as null", `{"slots":{"grid":` + grid + `,"pair":null}}`, create, atPair},
		{"a create that leaves the array of arrays out", `{"slots":{"pair":` + pair + `}}`, create, atGrid},
		{"an array of arrays' element sent as null", `{"slots":{"pair":` + pair + `,"grid":[null]}}`, create, atGrid},
		{"a JSON Patch replace", `[{"op":"replace","path":"/slots","value":{"grid":` + grid + `}}]`, operations, atPair},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.body)
			var paths []string
			for _, refusal := range refusalsOf(err) {
				paths = append(paths, refusal.Path)
				assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
				assert.Contains(t, refusal.Message, `member "sku" at `+strings.TrimPrefix(refusal.Path, "/slots")+` is required on`)
			}
			assert.Equal(t, tt.paths, paths, "%v", err)
		})
	}

	t.Run("its defaults fill it", func(t *testing.T) {
		parsed, err := create(`{"slots":{"pair":` + pair + `,"grid":` + grid + `}}`)
		require.NoError(t, err)
		require.Len(t, parsed.Operations(), 1)
		written, err := json.Marshal(parsed.Operations()[0].Value)
		require.NoError(t, err)
		assert.JSONEq(t, `{"pair":`+pair+`,"grid":`+grid+`,"refs":[null,null],"kinds":[{"kind":"a"},{"kind":"a"}]}`, string(written))
	})
}

// The schema document says what a write does with such an array left out:
// the members its refusal names, or the value its defaults give it.
func TestDocumentRulesOf_AFixedSizeArrayLeftOut(t *testing.T) {
	document, err := patch.DocumentRulesOf(reflect.TypeFor[slottedDocument](), core.WriteCreate)
	require.NoError(t, err)
	require.NotNil(t, document)
	pair := document.Members["pair"]
	assert.True(t, pair.Required)
	assert.Equal(t, []string{"/0/sku", "/1/sku"}, pair.RequiredAt)
	grid := document.Members["grid"]
	assert.True(t, grid.Required)
	assert.Equal(t, []string{"/0/0/sku", "/0/1/sku"}, grid.RequiredAt)
	assert.False(t, document.Members["spare"].Required, "left out when zero")
	assert.False(t, document.Members["refs"].Required, "its elements are null")
	kinds := document.Members["kinds"]
	assert.False(t, kinds.Required)
	assert.JSONEq(t, `[{"kind":"a"},{"kind":"a"}]`, string(kinds.Default))
}

type placedInner struct {
	Title string   `json:"title" required:"patch"`
	Tags  []string `json:"tags,omitempty"`
}

// placedDocument holds members with rules below a map, a list and a
// pointer, where a merge and a JSON Patch operation reach them at another
// depth than a whole write does.
type placedDocument struct {
	ByKey map[string][]requiredLine `json:"by_key,omitempty"`
	In    *placedInner              `json:"in,omitempty"`
}

type placedRow struct {
	Doc placedDocument `json:"doc" db:"doc" quarry:"patch"`
}

// A refusal names a member by its name and its pointer below the field's
// document, whichever write found it and however deep that write reached:
// a whole write from the field, a merge from the object it merges into, a
// JSON Patch operation from the value it writes.
func TestParse_NamesAMemberByItsPointerBelowTheDocument(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[placedRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove}
	require.NoError(t, schema.AddPath("/doc/**", &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: "doc"}))
	create := func(body string) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseCreateMembers(decoded(t, body).(map[string]any), schema, nil)
		return parsed, err
	}
	merge := func(body string) (*patch.ParsedPatch, error) {
		parsed, err := patch.ParseMergePatch([]byte(body), schema, nil)
		return parsed, err
	}
	operations := func(body string) (*patch.ParsedPatch, error) {
		parsed, err := patch.NewParser(schema, nil).Parse([]byte(body))
		return parsed, err
	}
	const lines = `[{"sku":"ab"},{}]`
	tests := []struct {
		name, body string
		parse      func(string) (*patch.ParsedPatch, error)
		path       string
		reason     string
	}{
		{"a create", `{"doc":{"by_key":{"k":` + lines + `}}}`, create,
			"/doc/by_key/k/1/sku", `member "sku" at /by_key/k/1/sku is required on create`},
		{"a merge into a map's entry", `{"doc":{"by_key":{"k":` + lines + `}}}`, merge,
			"/doc/by_key/k/1/sku", `member "sku" at /by_key/k/1/sku is required on patch`},
		{"a JSON Patch add of the entry", `[{"op":"add","path":"/doc/by_key/k","value":` + lines + `}]`, operations,
			"/doc/by_key/k/1/sku", `member "sku" at /by_key/k/1/sku is required on patch`},
		{"a JSON Patch add of an element", `[{"op":"add","path":"/doc/by_key/k/0","value":{}}]`, operations,
			"/doc/by_key/k/0/sku", `member "sku" at /by_key/k/0/sku is required on patch`},
		{"a merge's null below an object", `{"doc":{"in":{"title":null}}}`, merge,
			"/doc/in/title", `member "title" at /in/title is required on patch, so a merge cannot delete it`},
		{"a merge's empty list below an object", `{"doc":{"in":{"tags":[]}}}`, merge,
			"/doc/in/tags", `member "tags" at /in/tags is left out when it is empty; use null to delete it`},
		{"a JSON Patch remove below an object", `[{"op":"remove","path":"/doc/in/title"}]`, operations,
			"/doc/in/title", `member "title" at /in/title is required on patch, so it cannot be removed`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.body)
			refusals := refusalsOf(err)
			require.Len(t, refusals, 1, "%v", err)
			assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusals[0].Code)
			assert.Equal(t, tt.path, refusals[0].Path)
			assert.True(t, strings.HasSuffix(refusals[0].Message, ": "+tt.reason), refusals[0].Message)
		})
	}
}

type spelledPart struct {
	X string `json:"x" required:"create"`
}

// spelledDocument holds members a whole write may send in another case
// than their type declares, as encoding/json reads them.
type spelledDocument struct {
	A    spelledPart `json:"a"`
	B    spelledPart `json:"b"`
	W    int         `json:"w,omitempty"`
	H    int         `json:"h,omitempty"`
	D    int         `json:"d,omitempty"`
	Pair [2]int      `json:"pair,omitzero"`
	Trio [3]int      `json:"trio,omitzero"`
}

type spelledRow struct {
	Doc spelledDocument `json:"doc" db:"doc" quarry:"patch"`
}

// A whole write's refusals come in the order of the names the document's
// type declares, whatever case the write sent a name in, which is the
// order a client that checks the write first reports them in. A member
// sent under two names is refused once, at the member, and neither value
// is judged.
func TestParse_PlacesAMemberByTheNameDeclared(t *testing.T) {
	schema, err := patch.GeneratePatchSchema[spelledRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	const parts = `"a":{"x":"1"},"b":{"x":"1"}`
	tests := []struct {
		name, body string
		paths      []string
		reason     string
	}{
		{"values of another type", `{"doc":{` + parts + `,"H":"x","d":"y","W":"z"}}`,
			[]string{"/doc/d", "/doc/h", "/doc/w"}, "expected an integer, got a string"},
		{"arrays of another length", `{"doc":{` + parts + `,"TRIO":[1],"pair":[1]}}`,
			[]string{"/doc/pair", "/doc/trio"}, ""},
		{"members left out below", `{"doc":{"B":{},"a":{}}}`,
			[]string{"/doc/a/x", "/doc/b/x"}, ""},
		{"a member sent twice", `{"doc":{` + parts + `,"w":1,"W":2}}`,
			[]string{"/doc/w"}, `member "w" is sent more than once, as "W" and "w"`},
		{"an array sent twice", `{"doc":{` + parts + `,"pair":[1,2,3],"PAIR":[1]}}`,
			[]string{"/doc/pair"}, `member "pair" is sent more than once, as "PAIR" and "pair"`},
		{"an object sent twice", `{"doc":{"a":{},"A":{},"b":{"x":"1"}}}`,
			[]string{"/doc/a"}, `member "a" is sent more than once, as "A" and "a"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := patch.ParseCreateMembers(decoded(t, tt.body).(map[string]any), schema, nil)
			var paths []string
			for _, refusal := range refusalsOf(err) {
				paths = append(paths, refusal.Path)
				assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
				assert.True(t, strings.HasSuffix(refusal.Message, tt.reason), refusal.Message)
			}
			assert.Equal(t, tt.paths, paths, "%v", err)
		})
	}
}
