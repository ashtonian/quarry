//go:build unit

package jsonkeys

import (
	"encoding/json"
	"encoding/json/jsontext"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/coretext"
)

// Each of these writes itself as "own", by a method of its pointer but for
// valueCoded.
type (
	pointerCoded  struct{ N int }
	pointerStream struct{ N int }
	pointerText   struct{ N int }
	valueCoded    struct{ N int }
)

func (*pointerCoded) MarshalJSON() ([]byte, error) {
	data := []byte(`"own"`)
	return data, nil
}

func (*pointerStream) MarshalJSONTo(enc *jsontext.Encoder) error {
	err := enc.WriteToken(jsontext.String("own"))
	return err
}

func (*pointerText) MarshalText() ([]byte, error) {
	text := []byte("own")
	return text, nil
}

func (valueCoded) MarshalJSON() ([]byte, error) {
	data := []byte(`"own"`)
	return data, nil
}

type holdsCoded struct {
	Held pointerCoded `json:"held"`
}

type Embedded struct {
	Held pointerCoded `json:"held"`
}

type embedsByPointer struct{ *Embedded }

type recursiveDoc struct {
	Next  *recursiveDoc           `json:"next"`
	Named map[string]recursiveDoc `json:"named"`
}

// The check refuses exactly the types encoding/json writes by their fields
// in some place, holding each to what encoding/json writes of a value of it.
func TestCheckEncodable(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		refused string
	}{
		{"itself", pointerCoded{}, ""},
		{"a field", holdsCoded{}, ""},
		{"a slice's element", []pointerCoded{{}}, ""},
		{"an array's element", [1]pointerCoded{}, ""},
		{"a map's pointer", map[string]*pointerCoded{"a": {}}, ""},
		{"a slice in a map", map[string][]pointerCoded{"a": {{}}}, ""},
		{"a field behind an embedded pointer in a map", map[string]embedsByPointer{"a": {&Embedded{}}}, ""},
		{"a value receiver in a map", map[string]valueCoded{"a": {}}, ""},
		{"a map's value", map[string]pointerCoded{"a": {}}, "a map holds jsonkeys.pointerCoded by value"},
		{"a map's value of encoding/json/v2's method", map[string]pointerStream{"a": {}}, "a map holds jsonkeys.pointerStream by value"},
		{"a map's value that writes text", map[string]pointerText{"a": {}}, "a map holds jsonkeys.pointerText by value"},
		{"a field in a map", map[string]holdsCoded{"a": {}}, "jsonkeys.holdsCoded.Held: a map holds jsonkeys.pointerCoded by value"},
		{"an array in a map", map[string][1]pointerCoded{"a": {}}, "a map holds jsonkeys.pointerCoded by value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := coretext.Marshal(tt.value)
			require.NoError(t, err)
			err = CheckEncodable(reflect.TypeOf(tt.value))
			if tt.refused == "" {
				require.NoError(t, err)
				assert.Contains(t, string(data), `"own"`, "encoding/json calls the method")
				return
			}
			require.ErrorContains(t, err, tt.refused)
			assert.NotContains(t, string(data), `"own"`, "encoding/json does not call the method")
		})
	}
	for _, typ := range []reflect.Type{
		reflect.TypeFor[recursiveDoc](), reflect.TypeFor[cyclePointer](), reflect.TypeFor[map[string]any](), reflect.TypeFor[map[string]time.Time](),
		reflect.TypeFor[map[string]json.RawMessage](), reflect.TypeFor[string](), reflect.TypeFor[big.Int](),
	} {
		require.NoError(t, CheckEncodable(typ), typ.String())
	}
	require.ErrorContains(t, CheckEncodable(reflect.TypeFor[map[string]big.Int]()), "hold *big.Int")
}
