//go:build unit

package patch_test

import (
	"encoding/json/jsontext"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// codedV1 and codedV2 write themselves as one string: through
// encoding/json's methods, and through encoding/json/v2's, which
// encoding/json honours too.
type (
	codedV1 struct{ A int }
	codedV2 struct{ A int }
)

func (codedV1) MarshalJSON() ([]byte, error) {
	json := []byte(`"coded"`)
	return json, nil
}
func (*codedV1) UnmarshalJSON([]byte) error { return nil }

func (codedV2) MarshalJSONTo(enc *jsontext.Encoder) error {
	err := enc.WriteToken(jsontext.String("coded"))
	return err
}

func (*codedV2) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	_, err := dec.ReadValue()
	return err
}

// An object a merge patch sends for a document whose type codes itself is
// written whole, as the type writes it, whichever encoding/json methods it
// codes itself through: it does not merge into fields the stored document
// lacks.
func TestMergePatch_ATypeThatCodesItselfIsReplaced(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[codedV1](), reflect.TypeFor[codedV2]()} {
		t.Run(typ.Name(), func(t *testing.T) {
			parsed, err := patch.ParseMergePatchMap(map[string]any{"value": map[string]any{"A": 3}}, declaredJSONSchema(typ), nil)
			require.NoError(t, err)
			require.Len(t, parsed.Operations(), 1)
			require.Equal(t, patch.PatchOpReplace, parsed.Operations()[0].Op)
			require.False(t, parsed.Operations()[0].Merge)
		})
	}
}

// texted writes itself as text, which encoding/json writes as a string, and
// reads no text back, so a decode of an object fills its fields.
type texted struct{ A int }

func (texted) MarshalText() ([]byte, error) {
	text := []byte("texted")
	return text, nil
}

// A document of a type that writes itself as text is a JSON string, which
// no object merges into, declared JSON or not.
func TestMergePatch_ATypeThatWritesTextIsNoObject(t *testing.T) {
	typ := reflect.TypeFor[texted]()
	schemas := map[string]*patch.PatchSchema{
		"declared": declaredJSONSchema(typ),
		"typed": newSchema("", 0, map[string]*patch.PathSchema{
			"/value": {GoType: typ, SQLColumn: "value", DataType: core.FieldTypeObject, AllowedOps: []patch.PatchOp{patch.PatchOpReplace, patch.PatchOpRemove}},
		}),
	}
	for name, schema := range schemas {
		t.Run(name, func(t *testing.T) {
			_, err := patch.ParseMergePatchMap(map[string]any{"value": map[string]any{"A": 3}}, schema, nil)
			require.ErrorContains(t, err, "merging an object into a value that is written as a string is not supported")
		})
	}
}

// pointerCoded writes itself through a method of its pointer, which
// encoding/json calls only for a value it can address.
type pointerCoded struct{ A int }

func (*pointerCoded) MarshalJSON() ([]byte, error) {
	json := []byte(`"coded"`)
	return json, nil
}

func (*pointerCoded) UnmarshalJSON([]byte) error { return nil }

// A written field whose map holds such a type by value is refused where it
// is declared: encoding/json would store the type's fields for each value.
func TestGeneratePatchSchema_RefusesAMapEncodedWithoutItsMethod(t *testing.T) {
	type refused struct {
		Named map[string]pointerCoded `json:"named" db:"named" quarry:"patch"`
	}
	type accepted struct {
		Held    pointerCoded             `json:"held" db:"held" quarry:"patch"`
		Named   map[string]*pointerCoded `json:"named" db:"named" quarry:"patch"`
		Unwrote map[string]pointerCoded  `json:"unwrote" db:"unwrote"`
	}
	generator := core.NewSchemaGenerator()
	_, err := patch.GeneratePatchSchema[refused](generator)
	require.ErrorContains(t, err, "field Named: a map holds patch_test.pointerCoded by value")
	_, err = patch.GeneratePatchSchema[accepted](generator)
	require.NoError(t, err)
}
