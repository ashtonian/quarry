//go:build unit

package corevalue_test

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

// Example is the rules every backend agrees on for a column's value: a
// request number read exactly against its field's kind, a value's one
// canonical text, and the order values of a type compare in.
func Example() {
	n, err := corevalue.NormalizeInt(json.Number("9007199254740993"), reflect.Int64)
	fmt.Println(n, err)
	_, err = corevalue.NormalizeUint(json.Number("300"), reflect.Uint8)
	fmt.Println(err)

	stamp, err := corevalue.NormalizeScalar(core.FieldTypeTimestamp, reflect.Invalid, "2026-03-01T09:30:00+02:00")
	fmt.Println(stamp, err)

	decimal := core.TypeInfo{Type: core.FieldTypeDecimal}
	text, err := corevalue.CanonicalText(decimal, "1.50")
	fmt.Println(text, err)
	order, err := corevalue.CompareCanonical(decimal, "1.50", "1.5")
	fmt.Println(order, err)
	// Output:
	// 9007199254740993 <nil>
	// 300 overflows uint8
	// 2026-03-01T07:30:00.000000000Z <nil>
	// 1.5 <nil>
	// 0 <nil>
}
