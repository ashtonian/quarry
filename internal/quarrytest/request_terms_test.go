//go:build unit

package quarrytest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/internal/quarrytest"
)

func TestRequestTermFaults(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    []string
	}{
		{"a JSON kind", `invalid value for path '/dims/w': expected an integer, got a string`, nil},
		{"a number kind the schema publishes", `300 overflows int8`, nil},
		{"a member and its path", `member "tags" is left out when it is empty; use null to delete it`, nil},
		{"a decimal and a sentence's end", `value 1.5 is out of range. Send 2.`, nil},
		{"a type of the test's package", `JSON member "lines" is omitted by rules.mrBounded when it is empty`,
			[]string{"names the package rules"}},
		{"a type of another package", `expected a time.Time`, []string{"names the Go type time.Time"}},
		{"a map type", `decodes to nil map[string]int`, []string{"names the Go type map["}},
		{"a slice type", `expected string, got []any`, []string{"names the Go type []a"}},
		{"an interface type", `got interface {}`, []string{"names the Go type interface {"}},
		{"a struct tag", `expected the value as a JSON string holding it (json:",string")`,
			[]string{`holds the struct tag json:"`}},
		{"a SQL column", `column "words" holds the text its value writes for itself`, []string{"names a SQL column"}},
		{"a key column unnamed", `not a value of the key column's type`, nil},
		{"a value its format did not take", `got %!s(int=5)`, []string{"is not formatted whole"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, quarrytest.RequestTermFaults(tt.message, "rules"))
		})
	}
}
