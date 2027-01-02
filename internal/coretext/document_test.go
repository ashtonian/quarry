//go:build unit

package coretext

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/corebase"
)

// nested is a document of n lists, one in another, around value.
func nested(n int, value any) any {
	for range n {
		value = []any{value}
	}
	return value
}

// A document is written byte for byte as encoding/json writes it, alone, as a
// list's element and as a member, and one it refuses is refused in its words.
func TestMarshal_WritesADocumentAsEncodingJSONDoes(t *testing.T) {
	type named map[string]any
	tests := []struct {
		name  string
		value any
	}{
		{"null", nil},
		{"true", true},
		{"false", false},
		{"empty text", ""},
		{"text", "café \U0001F600"},
		{"HTML", `<a href="x">&amp;</a>`},
		{"line and paragraph separators", "a\u2028b\u2029c\u2027\u202a"},
		{"control characters", "\x00\x01\b\t\n\v\f\r\x1f\x7f"},
		{"a quote and a backslash", `"\`},
		{"U+FFFD itself", "a\uFFFDb"},
		{"a byte that is not UTF-8", "a\xffb"},
		{"a character cut short", "\xe2\x80"},
		{"a surrogate half", "\xed\xa0\x80"},
		{"an empty number", json.Number("")},
		{"zero", json.Number("0")},
		{"negative zero", json.Number("-0")},
		{"a number as written", json.Number("-12.500E+07")},
		{"a number past 64 bits", json.Number("123456789012345678901234567890.123")},
		{"a number with a leading zero", json.Number("01")},
		{"a number with a plus", json.Number("+1")},
		{"a number with no fraction", json.Number("1.")},
		{"a number with no whole", json.Number(".5")},
		{"a number with no exponent", json.Number("1e")},
		{"a number with a space", json.Number("1 ")},
		{"a number that is text", json.Number(`"1"`)},
		{"a number that is a word", json.Number("null")},
		{"a hexadecimal number", json.Number("0x1")},
		{"a number that is not UTF-8", json.Number("\xff")},
		{"the least integer", int64(math.MinInt64)},
		{"the greatest integer", uint64(math.MaxUint64)},
		{"zero float", 0.0},
		{"negative zero float", math.Copysign(0, -1)},
		{"a float", -123.456},
		{"a whole float", 1e20},
		{"the greatest float with no exponent", math.Nextafter(1e21, 0)},
		{"the least float with a positive exponent", 1e21},
		{"the least float with no exponent", 1e-6},
		{"the greatest float with a negative exponent", math.Nextafter(1e-6, 0)},
		{"a float with an exponent of one digit", -1.5e-9},
		{"a float with an exponent of two", 1e-10},
		{"the greatest float", math.MaxFloat64},
		{"the least float", math.SmallestNonzeroFloat64},
		{"not a number", math.NaN()},
		{"infinity", math.Inf(-1)},
		{"a nil map", map[string]any(nil)},
		{"an empty map", map[string]any{}},
		{"a nil list", []any(nil)},
		{"an empty list", []any{}},
		{"names in order", map[string]any{"b": true, "a": false, "B": nil, "": "", "é": 1.5, "aa": "x", "<": "y", "\u2028": "z"}},
		{"names that are not UTF-8", map[string]any{"\xff": true, "\xfe": false, "\uFFFD": nil}},
		{
			"nested maps and lists",
			map[string]any{
				"z": []any{map[string]any{"b": json.Number("2"), "a": []any{}}, []any{[]any{nil}, "x"}},
				"a": map[string]any{"d": map[string]any{"f": "<", "e": map[string]any{}}, "c": json.Number("1.0"), "b": []any{true}},
			},
		},
		{"a Go integer", 7},
		{"a Go list", []string{"<", "\xff"}},
		{"a named map", named{"b": 1, "a": []any{"x"}}},
		{"a struct", encodedDocument{Name: "n", Any: map[string]any{"b": 1, "a": nil}}},
		{"raw JSON", json.RawMessage(` { "b" : [ 1.0 , "<" ] } `)},
		{"raw text that is not JSON", json.RawMessage(`{`)},
		{"a time", time.Date(2027, 1, 2, 3, 4, 5, 6, time.UTC)},
		{"a pointer", new("text")},
		{"no JSON type", func() {}},
	}
	for _, tt := range tests {
		for where, value := range map[string]any{
			"alone":      tt.value,
			"an element": []any{"first", tt.value, "last"},
			"a member":   map[string]any{"m": tt.value, "a": "first", "z": []any{tt.value}},
		} {
			t.Run(tt.name+", "+where, func(t *testing.T) {
				want, wantErr := json.Marshal(value)
				got, err := Marshal(value)
				if wantErr != nil {
					require.EqualError(t, err, wantErr.Error())
					_, err = EncodeJSON(value)
					require.EqualError(t, err, wantErr.Error())
					return
				}
				require.NoError(t, err)
				assert.Equal(t, string(want), string(got))

				stored, within, err := MarshalStored(value)
				require.NoError(t, err)
				assert.True(t, within)
				assert.Equal(t, string(want), stored)
			})
		}
	}
}

// Each character of Unicode, and each pair of bytes, is written as
// encoding/json writes it. EncodeJSON writes the same where the text is valid
// UTF-8 and refuses it where it is not.
func TestMarshal_WritesEachCharacterAsEncodingJSONDoes(t *testing.T) {
	var characters strings.Builder
	for char := rune(0); char <= utf8.MaxRune; char++ {
		characters.WriteRune(char)
	}
	pairs := make([]any, 0, 1<<16)
	for first := range 1 << 8 {
		for second := range 1 << 8 {
			pairs = append(pairs, string([]byte{byte(first), byte(second)}))
		}
	}
	for name, value := range map[string]any{"characters": characters.String(), "pairs of bytes": pairs} {
		t.Run(name, func(t *testing.T) {
			want, err := json.Marshal(value)
			require.NoError(t, err)
			got, err := Marshal(value)
			require.NoError(t, err)
			same := bytes.Equal(want, got) // a difference of megabytes is not printed
			assert.True(t, same, "the two texts differ")
		})
	}
	got, err := EncodeJSON(characters.String())
	require.NoError(t, err)
	want, err := json.Marshal(characters.String())
	require.NoError(t, err)
	same := bytes.Equal(want, got)
	assert.True(t, same, "the two texts differ")
	for _, pair := range pairs {
		text, _ := pair.(string)
		_, err := EncodeJSON([]any{text})
		if utf8.ValidString(text) {
			require.NoErrorf(t, err, "%q", text)
			continue
		}
		require.ErrorIsf(t, err, ErrInvalidText, "%q", text)
	}
}

// EncodeJSON names where in a document the text it refuses stands.
func TestEncodeJSON_RefusesInvalidUTF8InADocument(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		pointer string
	}{
		{"a member", map[string]any{"a": "x", "b/c": []any{"y", "\xff"}}, "/b~1c/1"},
		{"a member's name, at its object", map[string]any{"a": map[string]any{"\xff": "x"}}, "/a"},
		{"inside a Go value", map[string]any{"a": []any{encodedDocument{Tags: []string{"\xff"}}}}, "/a/0/tags/0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EncodeJSON(tt.value)
			require.ErrorIs(t, err, ErrInvalidText)
			var refused *MemberError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, tt.pointer, refused.Pointer)
		})
	}
}

// A document is written at any depth encoding/json writes, and MarshalStored
// says where it is deeper than one may be stored, whatever wrote its levels.
func TestMarshalStored_SaysWhatNestsTooDeep(t *testing.T) {
	const limit = corebase.StoredDocumentDepth
	raw := func(n int) json.RawMessage {
		text := json.RawMessage(strings.Repeat("[", n) + `"[{"` + strings.Repeat("]", n))
		return text
	}
	tests := []struct {
		name   string
		value  any
		within bool
	}{
		{"lists at the limit", nested(limit, "["), true},
		{"lists past it", nested(limit+1, "["), false},
		{"an empty list at the limit", nested(limit-1, []any{}), true},
		{"an empty list past it", nested(limit, []any{}), false},
		{"an empty map past it", nested(limit, map[string]any{}), false},
		{"a nil list past it is no level", nested(limit, []any(nil)), true},
		{"a Go value at the limit", raw(limit), true},
		{"a Go value past it", raw(limit + 1), false},
		{"a Go value in lists, at the limit", nested(limit-10, raw(10)), true},
		{"a Go value in lists, past it", nested(limit-10, raw(11)), false},
		{"brackets in text are no level", nested(1, strings.Repeat("[", 4*limit)), true},
		{"long and shallow", nested(2, strings.Repeat(`\"{`, limit)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := json.Marshal(tt.value)
			require.NoError(t, err)
			text, within, err := MarshalStored(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.within, within)
			assert.Equal(t, string(want), text)
			data, err := Marshal(tt.value)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(data))
		})
	}
}

// What one document leaves behind, written or refused, is in no other's text.
func TestMarshal_KeepsNothingOfAnotherDocument(t *testing.T) {
	first := map[string]any{"b": "first", "a": []any{"x"}}
	firstText, err := json.Marshal(first)
	require.NoError(t, err)
	second := map[string]any{"b": "second"}
	secondText, err := json.Marshal(second)
	require.NoError(t, err)

	firstData, err := Marshal(first)
	require.NoError(t, err)
	_, err = Marshal(map[string]any{"c": map[string]any{"d": json.Number("no number")}})
	require.Error(t, err)
	secondData, err := Marshal(second)
	require.NoError(t, err)
	assert.Equal(t, string(firstText), string(firstData))
	assert.Equal(t, string(secondText), string(secondData))
}
