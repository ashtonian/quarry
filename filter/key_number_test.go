//go:build unit

package filter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryerr"
)

// A constraint on a document's key compares one member of a JSON document
// with a number, and nothing else a constraint can say.
func TestKeyNumber_RefusesWhatComparesNoNumber(t *testing.T) {
	lookup := &Lookup{Table: "t", Project: "p"}
	for name, tc := range map[string]struct {
		c    PolicyConstraint
		says string
	}{
		"a string field":           {PolicyConstraint{Field: "id", Key: "rank", Operator: OpGt, Value: 5}, "compares a JSON document's member"},
		"equality":                 {PolicyConstraint{Field: "doc", Key: "rank", Operator: OpEq, Value: 5}, "a constraint on a key takes"},
		"no operator":              {PolicyConstraint{Field: "doc", Key: "rank", Value: 5}, "a constraint on a key takes"},
		"text that is no number":   {PolicyConstraint{Field: "doc", Key: "rank", Operator: OpGt, Value: "high"}, `field "doc": `},
		"a key no text column has": {PolicyConstraint{Field: "doc", Key: "a\x00b", Operator: OpGt, Value: 5}, `key "a\x00b": `},
		"a key of invalid UTF-8":   {PolicyConstraint{Field: "doc", Key: "a\xff", Operator: OpGt, Value: 5}, `key "a\xff": `},
		"a key beside Fields":      {PolicyConstraint{Fields: []string{"id"}, Key: "rank", Operator: OpGt, Value: 5}, "with no Fields or Member"},
		"a key beside Member":      {PolicyConstraint{Field: "doc", Key: "rank", Member: lookup}, "with no Fields or Member"},
		"an order of a document":   {PolicyConstraint{Field: "doc", Operator: OpGt, Value: 5}, "does not apply to json field"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ApplyPolicyConstraints(memberSchema(), nil, &PolicyConstraints{Constraints: []*PolicyConstraint{&tc.c}})
			require.ErrorIs(t, err, ErrPolicyInvalid)
			require.ErrorContains(t, err, tc.says)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError, "a constraint is the server's, never the request's")
		})
	}
}

// The key a server's policy names is no request's: a client filter on the
// same undeclared member is refused.
func TestKeyNumber_DeclaresNoMember(t *testing.T) {
	schema := memberSchema()
	_, err := ApplyPolicyConstraints(schema, nil, &PolicyConstraints{Constraints: []*PolicyConstraint{{Field: "doc", Key: "rank", Operator: OpGt, Value: 5}}})
	require.NoError(t, err)
	_, err = NewFilterParser(schema, nil).Parse(`{"doc.rank":{"$gt":5}}`)
	coded, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, string(quarryerr.CodeUnknownField), coded.Code)
}
