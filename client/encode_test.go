//go:build unit

package client

import (
	"fmt"
	"testing"
)

// money writes itself as "1.23" through a method of its pointer, which
// encoding/json calls only for a value it can address.
type money struct{ Cents int64 }

func (m *money) MarshalJSON() ([]byte, error) {
	data := fmt.Appendf(nil, `"%d.%02d"`, m.Cents/100, m.Cents%100)
	return data, nil
}

type priced struct {
	Price money `json:"price"`
}

// What takes a value by its own type writes it by that type's method,
// though the method is declared on its pointer.
func TestValues_EncodeByTheMethodsOfTheirPointers(t *testing.T) {
	held := money{Cents: 123}
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"a set member", struct {
			Price Nullable[money] `json:"price"`
		}{Set(held)}, `{"price":"1.23"}`},
		{"an operation's value", Replace("/price", held), `{"op":"replace","path":"/price","value":"1.23"}`},
		{"a member of an operation's value", Add("/item", priced{Price: held}), `{"op":"add","path":"/item","value":{"price":"1.23"}}`},
		{"an appended element", Append("/prices", held), `{"op":"array_append","path":"/prices","value":"1.23"}`},
		{"an operand", Filter(NewDocument[item, money]("price").Eq(held)), `{"price":{"$eq":"1.23"}}`},
		{"a row's item", Row[priced]{Item: priced{Price: held}}, `{"price":"1.23"}`},
		{"a created row", CreateAnswer[priced]{Created: []priced{{Price: held}}}, `{"created":[{"price":"1.23"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := encode(t, tt.value)
			if sent != tt.want {
				t.Errorf("encodes as %s, want %s", sent, tt.want)
			}
		})
	}
}
