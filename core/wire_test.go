//go:build unit

package core_test

import (
	"encoding/json"
	"encoding/json/jsontext"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

type textCount int64

func (c textCount) MarshalText() ([]byte, error) {
	text := []byte(strconv.FormatInt(int64(c), 10))
	return text, nil
}

type jsonCount int64

func (c jsonCount) MarshalJSON() ([]byte, error) {
	data := []byte(strconv.FormatInt(int64(c), 10))
	return data, nil
}

// jsonToCount marshals itself through encoding/json/v2's method, which
// encoding/json honours as it does MarshalJSON.
type jsonToCount int64

func (c jsonToCount) MarshalJSONTo(enc *jsontext.Encoder) error {
	err := enc.WriteToken(jsontext.Int(int64(c)))
	return err
}

type countPtr *int64

type wired struct {
	ID     int64       `json:"id,string"`
	Big    uint64      `json:"big,string,omitempty"`
	Ratio  float64     `json:"ratio,string"`
	Small  float32     `json:"small,string"`
	On     bool        `json:"on,string"`
	Opt    *int64      `json:"opt,string"`
	Named  textCount   `json:"named,string"`
	Self   jsonCount   `json:"self,string"`
	SelfTo jsonToCount `json:"self_to,string"`
	Name   string      `json:"name,string"`
	Plain  int64       `json:"plain"`
	Omit   int64       `json:"omit,omitempty"`
	//lint:ignore SA5008 encoding/json ignores the option on a slice; so must Wire
	Tags     []int64  `json:"tags,string"` //nolint:staticcheck // SA5008: encoding/json ignores the option on a slice; so must Wire
	Indirect countPtr `json:"indirect,string"`
}

// Wire follows encoding/json: the string option quotes a bool, integer or
// float field, through one unnamed pointer, unless the type marshals itself.
func TestFieldWire(t *testing.T) {
	walk, err := core.StructFieldsOf(reflect.TypeFor[wired](), "json", "db")
	require.NoError(t, err)
	want := map[string]core.Wire{
		"id": core.WireString, "big": core.WireString, "ratio": core.WireString, "small": core.WireString,
		"on": core.WireString, "opt": core.WireString,
		"named": "", "self": "", "self_to": "", "name": "", "plain": "", "omit": "", "tags": "", "indirect": "",
	}
	quoted := map[string]bool{"id": true, "big": true, "ratio": true, "small": true, "on": true, "opt": true, "name": true}
	for f := range walk.Fields() {
		assert.Equal(t, want[f.External()], f.Wire(), f.External())
		assert.Equal(t, quoted[f.External()], f.Quoted(), f.External())
	}

	// Each WireString field reads in responses as a JSON string.
	data, err := json.Marshal(wired{ID: 1, Big: 2, Ratio: 0.5, Small: 0.25, On: true, Opt: new(int64(3))})
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	for name, w := range want {
		if w == core.WireString {
			assert.IsType(t, "", doc[name], name)
		}
	}
}

func TestFromWire(t *testing.T) {
	type rank int64
	count := new(int64(9007199254740993))
	tests := []struct {
		t    core.FieldType
		in   any
		want any
		err  string
	}{
		{core.FieldTypeInt, "9223372036854775807", json.Number("9223372036854775807"), ""},
		{core.FieldTypeInt, "-9223372036854775808", json.Number("-9223372036854775808"), ""},
		{core.FieldTypeInt, "18446744073709551615", json.Number("18446744073709551615"), ""},
		{core.FieldTypeInt, "0", json.Number("0"), ""},
		{core.FieldTypeFloat, "1.5e3", json.Number("1.5e3"), ""},
		{core.FieldTypeBool, "true", true, ""},
		{core.FieldTypeBool, "false", false, ""},
		{core.FieldTypeInt, nil, nil, ""},
		{core.FieldTypeInt, json.Number("9007199254740993"), nil, "got the bare number 9007199254740993"},
		{core.FieldTypeInt, []any{"1"}, nil, "got an array"},
		{core.FieldTypeInt, map[string]any{}, nil, "got an object"},
		// Go values, as code and policy pass them, are the value itself.
		{core.FieldTypeInt, int64(9007199254740993), int64(9007199254740993), ""},
		{core.FieldTypeInt, uint64(math.MaxUint64), uint64(math.MaxUint64), ""},
		{core.FieldTypeInt, 7, 7, ""},
		{core.FieldTypeFloat, 0.5, 0.5, ""},
		{core.FieldTypeBool, true, true, ""},
		{core.FieldTypeInt, count, count, ""},
		{core.FieldTypeInt, rank(3), rank(3), ""},
		{core.FieldTypeInt, (*int64)(nil), nil, ""},
		{core.FieldTypeInt, new("7"), json.Number("7"), ""},
		{core.FieldTypeInt, new(json.Number("7")), nil, "got the bare number 7"},
		{core.FieldTypeInt, new([]int{7}), nil, "got an array"},
		{core.FieldTypeInt, " 1", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "1 ", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "+1", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "01", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "1_0", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "0x10", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "", nil, "does not hold a JSON number"},
		{core.FieldTypeInt, "true", nil, "does not hold a JSON number"},
		{core.FieldTypeBool, "True", nil, "does not hold true or false"},
		{core.FieldTypeBool, "1", nil, "does not hold true or false"},
		{core.FieldTypeString, "x", nil, "no string wire form"},
	}
	for _, tt := range tests {
		got, err := core.FromWire(core.WireString, tt.t, tt.in)
		if tt.err != "" {
			require.ErrorContains(t, err, tt.err, "%v %#v", tt.t, tt.in)
			continue
		}
		require.NoError(t, err, "%v %#v", tt.t, tt.in)
		assert.Equal(t, tt.want, got, "%v %#v", tt.t, tt.in)
	}

	// The zero Wire passes every value through.
	got, err := core.FromWire("", core.FieldTypeInt, json.Number("1"))
	require.NoError(t, err)
	assert.Equal(t, json.Number("1"), got)
}

type quotedSpec struct {
	Qty  int64 `json:"qty,string"`
	Name string
}

type quotedDoc struct {
	Spec  quotedSpec  `json:"spec"`
	Ptr   *quotedSpec `json:"ptr"`
	Attrs map[string]any
}

// MemberWire follows a path through nested structs and pointers to them,
// and is the zero Wire where the path leaves structs.
func TestMemberWire(t *testing.T) {
	g := core.NewSchemaGenerator()
	for path, want := range map[string]core.Wire{
		"spec.qty": core.WireString, "ptr.qty": core.WireString, "spec.Name": "", "spec.missing": "",
		"Attrs.qty": "", "spec": "", "spec.qty.deeper": "",
	} {
		got, err := g.MemberWire(reflect.TypeFor[quotedDoc](), strings.Split(path, "."))
		require.NoError(t, err, path)
		assert.Equal(t, want, got, path)
	}
}
