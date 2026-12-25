//go:build unit

package client

import (
	"encoding/json"
	"testing"
)

// A byte-typed list is a list of numbers, not one base64 string: the server
// reads an operand of $in, $nin and $contains as a list.
func TestCompareList_ByteSliceIsListOfNumbers(t *testing.T) {
	t.Parallel()

	type level uint8

	tests := []struct {
		name    string
		operand any
		want    string
	}{
		{name: "uint8", operand: []uint8{1, 2}, want: `{"level":{"$in":[1,2]}}`},
		{name: "named uint8", operand: []level{1, 2}, want: `{"level":{"$in":[1,2]}}`},
		{name: "empty uint8", operand: []uint8{}, want: `{"level":{"$in":[]}}`},
		{name: "nil uint8", operand: []uint8(nil), want: `{"level":{"$in":[]}}`},
		{name: "uint16 unchanged", operand: []uint16{1, 2}, want: `{"level":{"$in":[1,2]}}`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := json.Marshal(CompareList("level", OpIn, tc.operand))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
