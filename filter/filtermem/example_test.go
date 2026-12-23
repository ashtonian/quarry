//go:build unit

package filtermem_test

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
)

// A filter decides a row held in memory as its SQL decides the stored row.
// The row's document column is decoded once, and every path reads it.
func ExampleEvaluate() {
	base := &filter.ResourceSchema{
		Name: "items",
		Fields: map[string]*filter.FieldSchema{
			"status": {
				ExternalName: "status", Table: "items", Column: "status",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn},
			},
			"attrs": {
				ExternalName: "attrs", Table: "items", Column: "attrs",
				DataType:         core.FieldTypeJSON,
				AllowedOperators: []filter.FilterOperator{filter.OpContains},
			},
		},
	}
	schema, err := base.WithPaths(filter.PathDecl{Path: "attrs.price", Type: core.FieldTypeFloat})
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	parser := filter.NewFilterParser(schema, core.DefaultConfig())
	parsed, err := parser.Parse(`{"status": "active", "attrs.price": {"$gte": 50}}`)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	rows := []struct{ status, attrs string }{
		{"active", `{"price": 79.5}`},
		{"active", `{"price": 12}`},
		{"active", `{}`},
	}
	for _, r := range rows {
		attrs, err := filtermem.DecodeDocumentString(r.attrs)
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		row := filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
			switch column.Column {
			case "status":
				return r.status, true
			case "attrs":
				document := &attrs
				return document, true
			}
			return nil, false
		})
		truth, err := filtermem.Evaluate(parsed.Root, row)
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Println(r.attrs, "is", truth)
	}
	// Output:
	// {"price": 79.5} is true
	// {"price": 12} is false
	// {} is unknown
}
