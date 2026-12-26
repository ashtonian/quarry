//go:build unit

package client

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type byteKey uint8

// namedKey codes itself, through its pointer as a decoder must.
type namedKey uint8

func (k *namedKey) MarshalText() ([]byte, error) {
	name := map[namedKey][]byte{1: []byte("low"), 2: []byte("high")}[*k]
	return name, nil
}

func TestMembers_KeysOfAByteTypeAreAList(t *testing.T) {
	relation := NewRelation[struct{}, struct{}, uint8]("levels")
	tests := []struct {
		name string
		op   Operation
		want string
	}{
		{"add", relation.Add(1, 2), `{"op":"add","path":"/levels","value":[1,2]}`},
		{"remove", relation.Remove(1), `{"op":"remove","path":"/levels","value":[1]}`},
		{"replace", relation.Replace(3), `{"op":"replace","path":"/levels","value":[3]}`},
		{"replace with none", relation.Replace(), `{"op":"replace","path":"/levels","value":[]}`},
		{"an empty slice", ReplaceMembers("levels", []uint8{}), `{"op":"replace","path":"/levels","value":[]}`},
		{"a named key", AddMembers("levels", []byteKey{1, 2}), `{"op":"add","path":"/levels","value":[1,2]}`},
		{"a key that writes itself", AddMembers("levels", []namedKey{1, 2}), `{"op":"add","path":"/levels","value":["low","high"]}`},
		{"keys that are bytes", AddMembers("levels", [][]byte{{1, 2}}), `{"op":"add","path":"/levels","value":["AQI="]}`},
		{"keys that write themselves", AddMembers("levels", json.RawMessage(`[7]`)), `{"op":"add","path":"/levels","value":[7]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(tt.op)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))
		})
	}
}
