//go:build unit

package coretext

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type encodedDocument struct {
	Name   string            `json:"name"`
	Tags   []string          `json:"tags,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Raw    json.RawMessage   `json:"raw,omitempty"`
	Any    any               `json:"any,omitempty"`
}

type textOf string

func (s textOf) MarshalText() ([]byte, error) {
	text := []byte(s)
	return text, nil
}

type jsonOf string

func (s jsonOf) MarshalJSON() ([]byte, error) {
	text := []byte(s)
	return text, nil
}

func TestEncodeJSON_RefusesInvalidUTF8WhereItStands(t *testing.T) {
	for _, tt := range []struct {
		name    string
		value   any
		pointer string
	}{
		{"the value itself", "a\xff", ""},
		{"a member", encodedDocument{Name: "a\xff"}, "/name"},
		{"a list's element", encodedDocument{Tags: []string{"a", "b\xff"}}, "/tags/1"},
		{"a typed map's value", encodedDocument{Labels: map[string]string{"a/b": "\xff"}}, "/labels/a~1b"},
		{"a member name, at its object", encodedDocument{Labels: map[string]string{"a\xff": "b"}}, "/labels"},
		{"inside raw JSON", encodedDocument{Raw: json.RawMessage("{\"k\":\"a\xff\"}")}, "/raw/k"},
		{"what a value writes as text", encodedDocument{Any: textOf("a\xff")}, "/any"},
		{"what a value writes as JSON", encodedDocument{Any: jsonOf("[\"a\xff\"]")}, "/any/0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EncodeJSON(tt.value)
			require.ErrorIs(t, err, ErrInvalidText)
			var refused *MemberError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, tt.pointer, refused.Pointer)
		})
	}
}

func TestEncodeJSON_IsEncodingJSONsOtherwise(t *testing.T) {
	for name, value := range map[string]any{
		"text":              "café \U0001F600 \u2028 <&> \x00 \uFFFD",
		"a document":        encodedDocument{Name: "n", Labels: map[string]string{"b": "2", "a": "1"}, Raw: json.RawMessage(` {"b": 1.0, "a": 2} `), Any: 1e21},
		"a nil pointer":     (*encodedDocument)(nil),
		"a nil slice":       []string(nil),
		"bytes":             []byte("\xff"),
		"no JSON number":    math.NaN(),
		"no JSON type":      map[string]any{"f": func() {}},
		"raw text not JSON": encodedDocument{Raw: json.RawMessage(`{`)},
	} {
		t.Run(name, func(t *testing.T) {
			want, wantErr := json.Marshal(value)
			got, err := EncodeJSON(value)
			assert.Equal(t, string(want), string(got))
			if wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, wantErr.Error())
			assert.Equal(t, reflect.TypeOf(wantErr), reflect.TypeOf(err))
		})
	}
}

// pointerCoded writes itself as "own" through a method of its pointer.
type pointerCoded struct{ N int }

func (*pointerCoded) MarshalJSON() ([]byte, error) {
	data := []byte(`"own"`)
	return data, nil
}

// A value, and each a document of maps and lists holds, is written as
// encoding/json writes it through a pointer, and is left as it was given.
func TestMarshal_CallsTheMethodsOfAPointer(t *testing.T) {
	type holder struct {
		Held pointerCoded `json:"held"`
	}
	var nilPointer *pointerCoded
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"itself", pointerCoded{}, `"own"`},
		{"a pointer", &pointerCoded{}, `"own"`},
		{"a nil pointer", nilPointer, `null`},
		{"nil", nil, `null`},
		{"a field", holder{}, `{"held":"own"}`},
		{"an array", [1]pointerCoded{}, `["own"]`},
		{"a document", map[string]any{"a": []any{pointerCoded{}, 1, nil}, "b": holder{}, "c": "text"}, `{"a":["own",1,null],"b":{"held":"own"},"c":"text"}`},
		{"a nil document", map[string]any(nil), `null`},
		{"a number", 7, `7`},
		{"bytes", []byte("a"), `"YQ=="`},
		{"raw JSON", json.RawMessage(`{"a":1}`), `{"a":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(data))
			data, err = EncodeJSON(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(data))
		})
	}

	document := map[string]any{"list": []any{pointerCoded{}}}
	_, err := Marshal(document)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"list": []any{pointerCoded{}}}, document, "the given document")
}

// A document that holds itself is refused, as encoding/json refuses it.
func TestMarshal_RefusesADocumentThatHoldsItself(t *testing.T) {
	document := map[string]any{"value": pointerCoded{}}
	document["itself"] = document
	_, err := Marshal(document)
	require.ErrorContains(t, err, "encountered a cycle")
	_, err = EncodeJSON(document)
	require.ErrorContains(t, err, "encountered a cycle")
}
