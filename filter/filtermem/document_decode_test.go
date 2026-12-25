//go:build unit

package filtermem

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

// A Document compares as jsonb does, as corevalue.JSONEqual, JSONContains and
// JSONHasKey compare the document encoding/json decodes, with a filter
// value's numbers as json.Number or as float64.
func TestDocument_ComparesAsDecodedJSON(t *testing.T) {
	texts := []string{
		`{"a":1,"b":[1,2,{"c":"x"}],"d":null,"e":true}`, `[1,"a",{"k":2},[3],null]`, `"a"`, `1.0`, `1`, `null`, `true`,
		`{}`, `[]`, `{"a":{"b":{"c":1e0}}}`, `{"n":9007199254740993}`, `{"n":9007199254740992}`, `{"n":1e400}`,
		`{"a":1.0}`, `{"b":[2]}`, `{"b":[{"c":"x"}]}`, `{"b":[[1]]}`, `[1]`, `[[3]]`, `[{"k":2.0}]`, `{"a":"1"}`, `{"d":null}`,
		`{"a":1,"a":2}`, `{"a":2}`, `["a","k"]`,
	}
	for _, text := range texts {
		tree, err := encodingJSON(text)
		require.NoError(t, err, text)
		doc, err := DecodeDocumentString(text)
		require.NoError(t, err, text)
		for _, needle := range texts {
			exact, err := encodingJSON(needle)
			require.NoError(t, err, needle)
			lits := []any{exact}
			var float any
			err = json.Unmarshal([]byte(needle), &float) // 1e400 is no float64
			if err == nil {
				lits = append(lits, float)
			}
			for _, lit := range lits {
				for _, op := range []filter.FilterOperator{filter.OpEq, filter.OpNe, filter.OpContains} {
					want := documentTruth(op, lit, "", tree)
					assert.Equal(t, want, documentTruth(op, lit, "", &doc), "%s $%s %s (%T)", text, op, needle, lit)
				}
			}
		}
		for _, key := range []string{"a", "k", "x", "1", ""} {
			want := documentTruth(filter.OpHasKey, key, key, tree)
			assert.Equal(t, want, documentTruth(filter.OpHasKey, key, key, &doc), "%s $has_key %q", text, key)
		}
	}
	f := &filter.FieldSchema{ExternalName: "doc", Column: "doc", DataType: core.FieldTypeJSON}
	_, err := CompileFilter(&filter.FilterNode{Field: f, Op: filter.OpHasKey, Value: 1})
	require.EqualError(t, err, "$has_key requires a string value, got a number", "$has_key takes a string")
}

// encodingJSON is text as encoding/json's Decoder decodes one value, its
// numbers as json.Number.
func encodingJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var out any
	err := dec.Decode(&out)
	return out, err
}
