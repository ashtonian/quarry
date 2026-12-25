//go:build unit

package patch_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

type unfitLine struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

type unfitBox struct {
	Depth int `json:"depth"`
}

// unfitDims holds a member of each kind a document's type takes a value
// for.
type unfitDims struct {
	W      int                 `json:"w"`
	Box    unfitBox            `json:"box"`
	Lines  []unfitLine         `json:"lines,omitempty"`
	ByKey  map[string]unfitBox `json:"by_key,omitempty"`
	Counts map[int]int         `json:"counts,omitempty"`
	Small  int8                `json:"small,omitempty"`
	Quoted int                 `json:"quoted,omitempty,string"`
	At     *time.Time          `json:"at,omitempty"`
	Pair   [2]int              `json:"pair"`
}

type unfitSigned struct {
	Name string `json:"name" required:"create,replace,patch"`
	W    int    `json:"w"`
}

type unfitRow struct {
	Dims   unfitDims   `json:"dims" db:"dims" quarry:"patch"`
	Stored unfitDims   `json:"stored" db:"stored" quarry:"patch" storage:"json"`
	Lines  []unfitLine `json:"lines" db:"lines" quarry:"patch" storage:"json"`
	Signed unfitSigned `json:"signed" db:"signed" quarry:"patch"`
}

// unfitWrites are the spellings of a write over unfitRow's schema.
type unfitWrites struct {
	create, replace, operations, merge func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
}

func newUnfitWrites(t *testing.T) unfitWrites {
	t.Helper()
	schema, err := patch.GeneratePatchSchema[unfitRow](core.NewSchemaGenerator())
	require.NoError(t, err)
	ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove}
	for _, column := range []string{"dims", "stored", "lines", "signed"} {
		require.NoError(t, schema.AddPath(core.FormatPointer(column, "**"), &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: column}))
	}
	writes := unfitWrites{
		create: func(body string, _ ...patch.ParseOption) (*patch.ParsedPatch, error) {
			parsed, err := patch.ParseCreateMembers(decoded(t, body).(map[string]any), schema, nil)
			return parsed, err
		},
		replace: func(body string, _ ...patch.ParseOption) (*patch.ParsedPatch, error) {
			var members []patch.RawPatchOp
			for name, value := range decoded(t, body).(map[string]any) {
				members = append(members, patch.RawPatchOp{Op: string(patch.PatchOpReplace), Path: core.FormatPointer(name), Value: value, HasValue: true})
			}
			parsed, err := patch.NewParser(schema, nil).ParseMembers(members)
			return parsed, err
		},
		operations: func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
			parsed, err := patch.NewParser(schema, nil, opts...).Parse([]byte(body))
			return parsed, err
		},
		merge: func(body string, opts ...patch.ParseOption) (*patch.ParsedPatch, error) {
			parsed, err := patch.ParseMergePatch([]byte(body), schema, nil, opts...)
			return parsed, err
		},
	}
	return writes
}

// unfitRefusal is one refusal a test expects: its path, and why.
type unfitRefusal struct {
	path, reason string
}

// A write that holds a value its document's type does not take is refused at
// that value, by every spelling of a write and at any depth, in words that
// name no Go type: a member the type declares none for, a key its map does
// not take, and a value of another JSON type than its member's. Every such
// value is refused, where the decoder stops at the first, and none is a
// finding.
func TestParse_RefusesEachValueADocumentsTypeDoesNotTake(t *testing.T) {
	writes := newUnfitWrites(t)
	const nested = `{"w":1,"box":{"depth":1,"x":2},"lines":[{"sku":"a"},{"skuu":"b"}],"by_key":{"k/1":{"deep":1}}}`
	atNested := []unfitRefusal{
		{"/dims/box/x", `unknown member "x"`},
		{"/dims/by_key/k~11/deep", `unknown member "deep"`},
		{"/dims/lines/1/skuu", `unknown member "skuu"`},
	}
	unknown := []unfitRefusal{{"/dims/h", `unknown member "h"`}}
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
		want       []unfitRefusal
	}{
		{"a create", `{"dims":{"w":1,"h":2}}`, writes.create, unknown},
		{"a replace", `{"dims":{"w":1,"h":2}}`, writes.replace, unknown},
		{"a JSON Patch replace", `[{"op":"replace","path":"/dims","value":{"w":1,"h":2}}]`, writes.operations, unknown},
		{"a JSON Patch add", `[{"op":"add","path":"/dims","value":{"w":1,"h":2}}]`, writes.operations, unknown},
		{"a merge patch", `{"dims":{"h":2}}`, writes.merge, unknown},
		{"a column declared JSON", `{"stored":{"h":2}}`, writes.merge, []unfitRefusal{{"/stored/h", `unknown member "h"`}}},
		{"a create of nested members", `{"dims":` + nested + `}`, writes.create, atNested},
		{"a JSON Patch replace of nested members", `[{"op":"replace","path":"/dims","value":` + nested + `}]`, writes.operations, atNested},
		{"a merge patch of nested members", `{"dims":` + nested + `}`, writes.merge, atNested},
		{"a JSON Patch replace of a member", `[{"op":"replace","path":"/dims/box","value":{"depth":1,"x":2}}]`, writes.operations, []unfitRefusal{{"/dims/box/x", `unknown member "x"`}}},
		{"a JSON Patch add of an element", `[{"op":"add","path":"/dims/lines/0","value":{"skuu":"b"}}]`, writes.operations, []unfitRefusal{{"/dims/lines/0/skuu", `unknown member "skuu"`}}},
		{"an element of a list column", `[{"op":"replace","path":"/lines","value":[{"sku":"a"},{"skuu":"b"}]}]`, writes.operations, []unfitRefusal{{"/lines/1/skuu", `unknown member "skuu"`}}},
		{"a merge patch's member in another case", `{"dims":{"W":1}}`, writes.merge, []unfitRefusal{{"/dims/W", `unknown member "W": the member is named "w"`}}},
		{"several members", `{"dims":{"w":"one","h":1,"z":2,"lines":[{"sku":3}]}}`, writes.create, []unfitRefusal{
			{"/dims/h", `unknown member "h"`},
			{"/dims/lines/0/sku", "expected a string, got a number"},
			{"/dims/w", "expected an integer, got a string"},
			{"/dims/z", `unknown member "z"`},
		}},
		{"a string for an integer", `{"dims":{"w":"one"}}`, writes.merge, []unfitRefusal{{"/dims/w", "expected an integer, got a string"}}},
		{"a fraction for an integer", `{"dims":{"w":1.5}}`, writes.create, []unfitRefusal{{"/dims/w", "expected an integer, got the number 1.5"}}},
		{"an integer its member cannot hold", `{"dims":{"small":300}}`, writes.merge, []unfitRefusal{{"/dims/small", "the number 300 is out of range"}}},
		{"a string for an object", `{"dims":{"w":1,"box":"x"}}`, writes.create, []unfitRefusal{{"/dims/box", "expected an object, got a string"}}},
		{"an object for a list", `{"dims":{"w":1,"lines":{}}}`, writes.create, []unfitRefusal{{"/dims/lines", "expected an array, got an object"}}},
		{"a string for the document", `[{"op":"replace","path":"/dims","value":"x"}]`, writes.operations, []unfitRefusal{{"/dims", "expected an object, got a string"}}},
		{"an object for a list column", `[{"op":"replace","path":"/lines","value":{"sku":"a"}}]`, writes.operations, []unfitRefusal{{"/lines", "expected an array, got an object"}}},
		{"a merge patch's array of another length", `{"stored":{"pair":[1,2,3]}}`, writes.merge, []unfitRefusal{{"/stored/pair", "expected exactly 2 elements, got 3"}}},
		{"a key its map does not take", `{"dims":{"counts":{"x":1}}}`, writes.merge, []unfitRefusal{{"/dims/counts/x", `member "x" is no key of its map: expected an integer`}}},
		{"a bare number for a quoted one", `{"dims":{"w":1,"quoted":5}}`, writes.create, []unfitRefusal{{"/dims/quoted", `expected the value as a JSON string holding it (json:",string"), got the bare number 5`}}},
		{"a number for a type that reads text", `{"dims":{"w":1,"at":5}}`, writes.create, []unfitRefusal{{"/dims/at", "expected a string, got a number"}}},
		{"text its type's decoder refuses", `{"dims":{"at":"noon"}}`, writes.merge, []unfitRefusal{{"/dims/at", `parsing time "noon" as "2006-01-02T15:04:05Z07:00": cannot parse "noon" as "2006"`}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.body)
			assertUnfit(t, err, "invalid value for path", tt.want)
			_, err = tt.parse(tt.body, patch.WithFindings())
			assertUnfit(t, err, "invalid value for path", tt.want)
		})
	}
}

// assertUnfit holds err to the refusals wanted, each E2077 at its own path
// under framing, in words that name no Go type.
func assertUnfit(t *testing.T, err error, framing string, want []unfitRefusal) {
	t.Helper()
	var got []unfitRefusal
	for _, refusal := range refusalsOf(err) {
		assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
		prefix := fmt.Sprintf("%s '%s'", framing, refusal.Path)
		require.True(t, strings.HasPrefix(refusal.Message, prefix), "%q does not start with %q", refusal.Message, prefix)
		_, reason, _ := strings.Cut(refusal.Message, ": ")
		got = append(got, unfitRefusal{path: refusal.Path, reason: reason})
		assert.NotContains(t, refusal.Message, "patch_test", "a Go type is no part of the API")
	}
	assert.Equal(t, want, got, "%v", err)
}

// A JSON Patch operation whose path names a member its document's type
// declares none for is refused at that member, which may be above the one
// the path ends at.
func TestParse_RefusesAPathToAnUnknownMemberAtTheMember(t *testing.T) {
	writes := newUnfitWrites(t)
	tests := []struct {
		name, path string
		want       unfitRefusal
	}{
		{"the member the path names", "/dims/h", unfitRefusal{"/dims/h", `unknown member "h"`}},
		{"a member above it", "/dims/h/x", unfitRefusal{"/dims/h", `unknown member "h"`}},
		{"below a value with no members", "/dims/w/x", unfitRefusal{"/dims/w/x", `unknown member "x": it is below a value that has no members`}},
		{"a key its map does not take", "/dims/counts/x", unfitRefusal{"/dims/counts/x", `member "x" is no key of its map: expected an integer`}},
		{"a key in another spelling", "/dims/counts/01", unfitRefusal{"/dims/counts/01", `member "01" is the key its map writes as "1"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := writes.operations(`[{"op":"replace","path":"` + tt.path + `","value":1}]`)
			assertUnfit(t, err, "invalid member", []unfitRefusal{tt.want})
		})
	}
}

// A document that holds an unknown member and leaves out one it requires is
// refused for both, and stays refused under WithFindings: the member left
// out alone would be a finding.
func TestParse_RefusesAnUnknownMemberBesideOneLeftOut(t *testing.T) {
	writes := newUnfitWrites(t)
	want := []string{"/signed/name", "/signed/h"}
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
	}{
		{"a create", `{"signed":{"w":1,"h":2}}`, writes.create},
		{"a JSON Patch replace", `[{"op":"replace","path":"/signed","value":{"w":1,"h":2}}]`, writes.operations},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, opts := range [][]patch.ParseOption{nil, {patch.WithFindings()}} {
				_, err := tt.parse(tt.body, opts...)
				var paths []string
				for _, refusal := range refusalsOf(err) {
					paths = append(paths, refusal.Path)
				}
				assert.Equal(t, want, paths, "%v", err)
			}
		})
	}
}

// An operation reports the first values its document's type does not take
// and how many there were, as it does any failures.
func TestParse_BoundsTheValuesADocumentsTypeDoesNotTake(t *testing.T) {
	writes := newUnfitWrites(t)
	members := make([]string, 12)
	for i := range members {
		members[i] = fmt.Sprintf(`"m%02d":1`, i)
	}
	_, err := writes.merge(`{"dims":{` + strings.Join(members, ",") + `}}`)
	refusals := refusalsOf(err)
	require.Len(t, refusals, 10)
	assert.Equal(t, "/dims/m00", refusals[0].Path)
	assert.Equal(t, 12, refusals[0].Details[patch.DetailFailureCount])
}
