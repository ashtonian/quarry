//go:build unit

package client

import (
	"encoding/json"
	"testing"
)

type byteLevel uint8

// quotedLevel codes itself, through its pointer as a decoder must.
type quotedLevel uint8

func (l *quotedLevel) MarshalText() ([]byte, error) {
	name := map[quotedLevel][]byte{1: []byte("low"), 2: []byte("high")}[*l]
	return name, nil
}

func TestCompareList_ValuesOfAByteTypeAreAList(t *testing.T) {
	tests := []struct {
		name   string
		values any
		want   string
	}{
		{"uint8", []uint8{1, 2}, `{"level":{"$in":[1,2]}}`},
		{"a named type", []byteLevel{1, 2}, `{"level":{"$in":[1,2]}}`},
		{"none", []uint8{}, `{"level":{"$in":[]}}`},
		{"nil", []uint8(nil), `{"level":{"$in":[]}}`},
		{"a value that writes itself", []quotedLevel{1, 2}, `{"level":{"$in":["low","high"]}}`},
		{"values that are bytes", [][]byte{{1, 2}}, `{"level":{"$in":["AQI="]}}`},
		{"values that write themselves", json.RawMessage(`[7]`), `{"level":{"$in":[7]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter := CompareList("level", OpIn, tt.values)
			requireFilter(t, filter, tt.want)
		})
	}
}

func TestFields_ListsOfAByteTypeAreLists(t *testing.T) {
	type row struct{}
	field := NewField[row, uint8]("level")
	ordered := NewOrdered[row, byteLevel]("level")
	array := NewArray[row, uint8]("levels")
	orderedArray := NewOrderedArray[row, uint8]("levels")
	digest := NewField[row, []byte]("digest")
	tests := []struct {
		name string
		cond Cond[row]
		want string
	}{
		{"Field.In", field.In(1, 2), `{"level":{"$in":[1,2]}}`},
		{"Field.In of none", field.In(), `{"level":{"$in":[]}}`},
		{"Field.Nin", field.Nin(1), `{"level":{"$nin":[1]}}`},
		{"Ordered.In", ordered.In(1, 2), `{"level":{"$in":[1,2]}}`},
		{"Ordered.Nin", ordered.Nin(1), `{"level":{"$nin":[1]}}`},
		{"Array.Contains", array.Contains(1, 2), `{"levels":{"$contains":[1,2]}}`},
		{"OrderedArray.Contains", orderedArray.Contains(1, 2), `{"levels":{"$contains":[1,2]}}`},
		{"a field of bytes", digest.Eq([]byte{1, 2}), `{"digest":{"$eq":"AQI="}}`},
		{"a list of bytes", digest.In([]byte{1, 2}), `{"digest":{"$in":["AQI="]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter := Filter(tt.cond)
			requireFilter(t, filter, tt.want)
		})
	}
}

func requireFilter(t *testing.T, filter Filter, want string) {
	t.Helper()
	data, err := json.Marshal(filter)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
