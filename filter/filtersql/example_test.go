//go:build unit

package filtersql_test

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// Example is the README Quick Start: a generated schema, a parsed filter
// and the SQL each dialect runs.
func Example() {
	type Device struct {
		ID     string         `json:"id"     db:"id"     quarry:"filter"`
		Status string         `json:"status" db:"status" quarry:"filter" enum:"active,offline"`
		Labels map[string]any `json:"labels" db:"labels" quarry:"filter" indexed:"true"`
	}
	schema, err := filter.GenerateFilterSchema[Device](core.NewSchemaGenerator())
	if err != nil {
		panic(err)
	}
	ast, err := filter.NewFilterParser(schema, nil).Parse(
		`{"status":{"$in":["active"]},"labels":{"$contains":{"env":"prod"}}}`)
	if err != nil {
		panic(err)
	}
	pg, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
	if err != nil {
		panic(err)
	}
	fmt.Println(pg.Where, pg.Args)
	lite, err := filtersql.NewSQLBuilder(schema, filtersql.SQLite()).Build(ast)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(lite.Args), "SQLite args")
	// Output:
	// ("devices"."labels" @> $1::jsonb AND "devices"."status" = ANY($2)) [{"env":"prod"} {active}]
	// 3 SQLite args
}

func ExampleNewSQLBuilder() {
	schema := &filter.ResourceSchema{
		Name: "users",
		Fields: map[string]*filter.FieldSchema{
			"status": {
				ExternalName: "status", Table: "users", Column: "status",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn},
				EnumValues:       []string{"active", "inactive"},
			},
		},
	}

	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"status":"active"}`)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	builder := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := builder.Build(ast)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("WHERE:", result.Where)
	fmt.Println("args:", result.Args)
	// Output:
	// WHERE: "users"."status" = $1
	// args: [active]
}

func ExampleNewListQuery() {
	schema := &filter.ResourceSchema{
		Name:       "products",
		PrimaryKey: []string{"id"}, // ends every keyset
		Fields: map[string]*filter.FieldSchema{
			"category": {
				ExternalName: "category", Table: "products", Column: "category",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn},
				Facetable:        true,
			},
			"price": {
				ExternalName: "price", Table: "products", Column: "price",
				DataType:         core.FieldTypeFloat,
				AllowedOperators: []filter.FilterOperator{filter.OpGte, filter.OpLte},
			},
		},
		SystemFields: map[string]*filter.FieldSchema{
			"id": {ExternalName: "id", Table: "products", Column: "id", DataType: core.FieldTypeInt},
		},
	}
	sortSchema := &filter.SortSchema{
		Fields: map[string]*filter.SortFieldSchema{
			"price": {Table: "products", Column: "price"},
		},
		DefaultField: "price",
		DefaultDir:   filter.SortDesc,
		MaxFields:    3,
	}

	lq, err := filtersql.NewListQuery(schema, sortSchema, filtersql.Postgres(filtersql.PostgresConfig{}))
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	result, err := lq.Build(
		filtersql.ListFilter(`{"category":"electronics"}`),
		filtersql.ListSort("-price"),
		filtersql.ListLimit(10),
		filtersql.ListWithTotal(filter.TotalExact),
		filtersql.ListFacets("category"),
	)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("has WHERE:", result.Where != "1=1")
	fmt.Println("has ORDER BY:", result.OrderBy != "")
	fmt.Println("limit:", result.Limit)
	fmt.Println("has count SQL:", result.CountSQL != "")
	fmt.Println("has facets:", result.Facets != nil)
	// Output:
	// has WHERE: true
	// has ORDER BY: true
	// limit: 10
	// has count SQL: true
	// has facets: true
}
