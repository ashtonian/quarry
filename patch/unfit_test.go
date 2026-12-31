//go:build unit

package patch_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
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

	Addr  *netip.Addr           `json:"addr,omitempty"`
	Addrs []netip.Addr          `json:"addrs,omitempty"`
	Hosts map[string]netip.Addr `json:"hosts,omitempty"`
	Net   *netip.Prefix         `json:"net,omitempty"`
	Peer  *netip.AddrPort       `json:"peer,omitempty"`
	Ref   *uuid.UUID            `json:"ref,omitempty"`
	Cost  *decimal.Decimal      `json:"cost,omitempty"`
	Grade unfitGrade            `json:"grade,omitempty"`
}

// unfitGrade chooses the words of its own refusal.
type unfitGrade string

var errUnfitGrade = errors.New("a grade is one letter")

func (g *unfitGrade) UnmarshalText(text []byte) error {
	if len(text) != 1 {
		return errUnfitGrade
	}
	*g = unfitGrade(text)
	return nil
}

type unfitSigned struct {
	Name string `json:"name" required:"create,replace,patch"`
	W    int    `json:"w"`
}

type unfitCorner struct {
	At [2]int `json:"at"`
}

// unfitGrid holds a fixed-size array wherever a document holds a value.
type unfitGrid struct {
	Name  string            `json:"name,omitempty"`
	Pair  [2]int            `json:"pair"`
	RGB   [3]uint8          `json:"rgb"`
	Rows  [2][2]int         `json:"rows"`
	Cells [][2]int          `json:"cells,omitempty"`
	ByKey map[string][2]int `json:"by_key,omitempty"`
	Boxes []unfitCorner     `json:"boxes,omitempty"`
	Opt   *[2]int           `json:"opt,omitempty"`
}

type unfitRow struct {
	Dims   unfitDims   `json:"dims" db:"dims" quarry:"patch"`
	Stored unfitDims   `json:"stored" db:"stored" quarry:"patch" storage:"json"`
	Lines  []unfitLine `json:"lines" db:"lines" quarry:"patch" storage:"json"`
	Signed unfitSigned `json:"signed" db:"signed" quarry:"patch"`
	Grid   unfitGrid   `json:"grid" db:"grid" quarry:"patch"`
	Kept   unfitGrid   `json:"kept" db:"kept" quarry:"patch" storage:"json"`
	Cells  [][2]int    `json:"cells" db:"cells" quarry:"patch" storage:"json"`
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
	for _, column := range []string{"dims", "stored", "lines", "signed", "grid", "kept", "cells"} {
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
		{"a bare number for a quoted one", `{"dims":{"w":1,"quoted":5}}`, writes.create, []unfitRefusal{{"/dims/quoted", `expected the value as a JSON string holding it ("5"), got the bare number 5`}}},
		{"a number for a type that reads text", `{"dims":{"w":1,"at":5}}`, writes.create, []unfitRefusal{{"/dims/at", "expected a string, got a number"}}},
		{"text its type's decoder refuses", `{"dims":{"at":"noon"}}`, writes.merge, []unfitRefusal{{"/dims/at", "expected text holding an RFC 3339 timestamp"}}},
		{"text that is no address", `{"dims":{"addr":"not an address"}}`, writes.merge, []unfitRefusal{{"/dims/addr", "expected text holding an IP address"}}},
		{"a list's text that is no address", `{"dims":{"w":1,"addrs":["192.0.2.1","x"]}}`, writes.create, []unfitRefusal{{"/dims/addrs/1", "expected text holding an IP address"}}},
		{"a map's text that is no address", `{"dims":{"hosts":{"a":"x"}}}`, writes.merge, []unfitRefusal{{"/dims/hosts/a", "expected text holding an IP address"}}},
		{"text that is no network", `{"dims":{"net":"192.0.2.1"}}`, writes.merge, []unfitRefusal{{"/dims/net", "expected text holding an IP network (address/bits)"}}},
		{"text that is no address and port", `{"dims":{"peer":"192.0.2.1"}}`, writes.merge, []unfitRefusal{{"/dims/peer", "expected text holding an IP address and port"}}},
		{"text that is no UUID", `{"dims":{"ref":"x"}}`, writes.merge, []unfitRefusal{{"/dims/ref", "expected text holding a UUID"}}},
		{"text that is no decimal", `{"dims":{"cost":"x"}}`, writes.merge, []unfitRefusal{{"/dims/cost", "expected text holding a decimal number"}}},
		{"text a type of the application's refuses", `{"dims":{"grade":"AB"}}`, writes.merge, []unfitRefusal{{"/dims/grade", "a grade is one letter"}}},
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

// A fixed-size array takes exactly as many elements as its type holds, at
// any depth and by every spelling of a write, whether its column is declared
// JSON or not: decoding one of another length would store it cut, or filled
// with zero values, where the request sent something else.
func TestParse_RefusesAnArrayOfAnotherLengthThanItsTypes(t *testing.T) {
	writes := newUnfitWrites(t)
	const every = `{"pair":[1,2,3],"rgb":[255,0],"rows":[[1,2],[3]],"cells":[[1,2],[]],"by_key":{"k":[1]},"boxes":[{"at":[1,2]},{"at":[1,2,3]}],"opt":[1]}`
	atEvery := func(column string) []unfitRefusal {
		refusals := []unfitRefusal{
			{column + "/boxes/1/at", "expected exactly 2 elements, got 3"},
			{column + "/by_key/k", "expected exactly 2 elements, got 1"},
			{column + "/cells/1", "expected exactly 2 elements, got 0"},
			{column + "/opt", "expected exactly 2 elements, got 1"},
			{column + "/pair", "expected exactly 2 elements, got 3"},
			{column + "/rgb", "expected exactly 3 elements, got 2"},
			{column + "/rows/1", "expected exactly 2 elements, got 1"},
		}
		return refusals
	}
	long := []unfitRefusal{{"/grid/pair", "expected exactly 2 elements, got 3"}}
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
		want       []unfitRefusal
	}{
		{"a create", `{"grid":{"pair":[1,2,3]}}`, writes.create, long},
		{"a replace", `{"grid":{"pair":[1,2,3]}}`, writes.replace, long},
		{"a JSON Patch replace", `[{"op":"replace","path":"/grid","value":{"pair":[1,2,3]}}]`, writes.operations, long},
		{"a JSON Patch add", `[{"op":"add","path":"/grid","value":{"pair":[1,2,3]}}]`, writes.operations, long},
		{"a merge patch", `{"grid":{"pair":[1,2,3]}}`, writes.merge, long},
		{"too few elements", `{"grid":{"pair":[1]}}`, writes.create, []unfitRefusal{{"/grid/pair", "expected exactly 2 elements, got 1"}}},
		{"an array of arrays", `{"grid":{"rows":[[1,2]]}}`, writes.create, []unfitRefusal{{"/grid/rows", "expected exactly 2 elements, got 1"}}},
		{"a member named in another case", `{"grid":{"PAIR":[1,2,3]}}`, writes.create, []unfitRefusal{{"/grid/pair", "expected exactly 2 elements, got 3"}}},
		{"every array of a create", `{"grid":` + every + `}`, writes.create, atEvery("/grid")},
		{"every array of a JSON Patch replace", `[{"op":"replace","path":"/grid","value":` + every + `}]`, writes.operations, atEvery("/grid")},
		{"every array of a column declared JSON", `{"kept":` + every + `}`, writes.create, atEvery("/kept")},
		{"a merge patch into a column declared JSON", `{"kept":{"cells":[[1,2,3]]}}`, writes.merge, []unfitRefusal{{"/kept/cells/0", "expected exactly 2 elements, got 3"}}},
		{"a merge patch of a member's list", `{"grid":{"boxes":[{"at":[1]}]}}`, writes.merge, []unfitRefusal{{"/grid/boxes/0/at", "expected exactly 2 elements, got 1"}}},
		{"beside an unknown member", `{"grid":{"pair":[1,2,3],"h":1}}`, writes.create, []unfitRefusal{
			{"/grid/h", `unknown member "h"`},
			{"/grid/pair", "expected exactly 2 elements, got 3"},
		}},
		{"a JSON Patch replace of the array", `[{"op":"replace","path":"/grid/pair","value":[1,2,3]}]`, writes.operations, long},
		{"a JSON Patch replace of a byte array", `[{"op":"replace","path":"/kept/rgb","value":[1,2,3,4]}]`, writes.operations, []unfitRefusal{{"/kept/rgb", "expected exactly 3 elements, got 4"}}},
		{"a JSON Patch replace of a member that holds one", `[{"op":"replace","path":"/grid/boxes/0","value":{"at":[1]}}]`, writes.operations, []unfitRefusal{{"/grid/boxes/0/at", "expected exactly 2 elements, got 1"}}},
		{"a JSON Patch add of an element that is one", `[{"op":"add","path":"/grid/cells/0","value":[1]}]`, writes.operations, []unfitRefusal{{"/grid/cells/0", "expected exactly 2 elements, got 1"}}},
		{"an element of a list column", `[{"op":"replace","path":"/cells","value":[[1,2],[3]]}]`, writes.operations, []unfitRefusal{{"/cells/1", "expected exactly 2 elements, got 1"}}},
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

// An array of its type's length is written as it was sent, and an element
// of one is replaced alone: the length is held where an array is written,
// not where one of its elements is.
func TestParse_TakesAnArrayOfItsTypesLength(t *testing.T) {
	writes := newUnfitWrites(t)
	const whole = `{"pair":[1,2],"rgb":[255,0,1],"rows":[[1,2],[3,4]],"cells":[[5,6]],"by_key":{"k":[7,8]},"boxes":[{"at":[9,10]}],"opt":[11,12]}`
	tests := []struct {
		name, body string
		parse      func(string, ...patch.ParseOption) (*patch.ParsedPatch, error)
		want       string
	}{
		{"a create", `{"grid":` + whole + `}`, writes.create, whole},
		{"a JSON Patch replace", `[{"op":"replace","path":"/grid","value":` + whole + `}]`, writes.operations, whole},
		{"a column declared JSON", `{"kept":` + whole + `}`, writes.create, whole},
		{"a JSON Patch replace of the array", `[{"op":"replace","path":"/grid/pair","value":[3,4]}]`, writes.operations, `[3,4]`},
		{"a JSON Patch replace of an element", `[{"op":"replace","path":"/grid/pair/1","value":5}]`, writes.operations, `5`},
		{"a JSON Patch replace of an element that is an array", `[{"op":"replace","path":"/grid/rows/0","value":[7,8]}]`, writes.operations, `[7,8]`},
		{"a JSON Patch replace of a byte array's element", `[{"op":"replace","path":"/kept/rgb/2","value":9}]`, writes.operations, `9`},
		{"a list column", `[{"op":"replace","path":"/cells","value":[[1,2],[3,4]]}]`, writes.operations, `[[1,2],[3,4]]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := tt.parse(tt.body)
			require.NoError(t, err)
			require.Len(t, parsed.Operations(), 1)
			written, err := json.Marshal(parsed.Operations()[0].Value)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(written))
		})
	}
}
