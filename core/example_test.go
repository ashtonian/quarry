//go:build unit

package core_test

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/rowtype"
)

// Example is the type model: the limits every parser shares, a JSON
// Pointer path, and the table, columns and field types the schema generator
// reads from a row's struct.
func Example() {
	cfg := core.DefaultConfig()
	core.WithMaxDepth(3)(cfg)
	fmt.Println("depth", cfg.MaxDepth, "array", cfg.MaxArraySize)

	tokens, err := core.ParsePointer("/labels/a~1b")
	fmt.Println(tokens, err, core.FormatPointer("labels", "a/b"))

	type Booking struct {
		ID     string         `json:"id"`
		Day    rowtype.Date   `json:"day"`
		Seats  int32          `json:"seats"`
		Labels []string       `json:"labels"`
		Notes  map[string]any `json:"notes" db:"internal_notes"`
	}
	row := reflect.TypeFor[Booking]()
	gen := core.NewSchemaGenerator()
	table, err := gen.TableName(row)
	fmt.Println(table, err)
	fields, err := gen.StructFields(row)
	if err != nil {
		fmt.Println(err)
		return
	}
	for field := range fields.Fields() {
		column, _, columnErr := gen.FieldColumn(field)
		info, typeErr := gen.FieldType(field)
		fmt.Println(field.GoName(), column, info.Type, columnErr, typeErr)
	}
	// Output:
	// depth 3 array 100
	// [labels a/b] <nil> /labels/a~1b
	// bookings <nil>
	// ID id string <nil> <nil>
	// Day day date <nil> <nil>
	// Seats seats int <nil> <nil>
	// Labels labels array <nil> <nil>
	// Notes internal_notes json <nil> <nil>
}
