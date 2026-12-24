//go:build unit

package filter_test

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// Example is the README's quick start: a query string parsed against a
// schema generated from struct tags, and the WHERE filtersql builds from it
// for a statement of the application's own.
func Example() {
	type Device struct {
		ID     string  `json:"id"     db:"id"     quarry:"filter"`
		Status string  `json:"status" db:"status" quarry:"filter" enum:"active,offline"`
		Price  float64 `json:"price"  db:"price"  quarry:"filter"`
	}
	schema, err := filter.GenerateFilterSchema[Device](core.NewSchemaGenerator())
	if err != nil {
		panic(err)
	}
	parser, err := filter.NewQueryParamParser(schema)
	if err != nil {
		panic(err)
	}

	query, err := url.ParseQuery("status=active&price_gte=50")
	if err != nil {
		panic(err)
	}
	parsed, err := parser.Parse(query)
	if err != nil {
		panic(err)
	}

	dialect := filtersql.Postgres(filtersql.PostgresConfig{})
	builder := filtersql.NewSQLBuilder(schema, dialect)
	where, err := builder.Build(parsed)
	if err != nil {
		panic(err)
	}
	fmt.Println("SELECT id FROM devices WHERE " + where.Where)
	fmt.Println(where.Args)
	// Output:
	// SELECT id FROM devices WHERE ("devices"."price" >= $1 AND "devices"."status" = $2)
	// [50 active]
}

func ExampleNewQueryParamParser() {
	schema := &filter.ResourceSchema{
		Name: "items",
		Fields: map[string]*filter.FieldSchema{
			"status": {
				ExternalName: "status", Table: "items", Column: "status",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq, filter.OpIn},
			},
			"price": {
				ExternalName: "price", Table: "items", Column: "price",
				DataType:         core.FieldTypeFloat,
				AllowedOperators: []filter.FilterOperator{filter.OpGte, filter.OpLte},
			},
		},
	}

	qp, err := filter.NewQueryParamParser(schema)
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	ast, err := qp.Parse(url.Values{
		"status":    {"active"},
		"price_gte": {"50"},
	})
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

	fmt.Println("arg count:", len(result.Args))
	fmt.Println("has AND:", strings.Contains(result.Where, "AND"))
	// Output:
	// arg count: 2
	// has AND: true
}

func ExampleParseSort() {
	schema := &filter.SortSchema{
		Fields: map[string]*filter.SortFieldSchema{
			"name":       {Table: "items", Column: "name"},
			"created_at": {Table: "items", Column: "created_at", Indexed: true},
		},
		DefaultField: "created_at",
		DefaultDir:   filter.SortDesc,
		MaxFields:    3,
	}

	result, err := filter.ParseSort(schema, "name,-created_at")
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("SQL:", filtersql.OrderBy(result, filtersql.Postgres(filtersql.PostgresConfig{})))
	// Output:
	// SQL: ORDER BY "items"."name" ASC, "items"."created_at" DESC
}

func ExampleNewPage() {
	items := []string{"a", "b", "c"} // limit+1 pattern: 3 items, limit=2

	// The plan comes from the Build call that produced the rows
	// (ListResult.Cursor); the getter resolves each key's value from the
	// boundary row by row column.
	plan := filter.CursorPlan{Keys: []filter.CursorKey{{Name: "id", Column: "id", Direction: filter.SortAsc}}}
	page, err := filter.NewPage(items, 2, plan, func(s string, _ string) (any, error) {
		return s, nil
	})
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("items:", len(page.Items))
	fmt.Println("has more:", page.PageInfo.HasNextPage)
	fmt.Println("has cursor:", !page.PageInfo.EndCursor.IsZero())
	// Output:
	// items: 2
	// has more: true
	// has cursor: true
}

func ExampleGenerateFilterSchema() {
	type Product struct {
		ID       string  `json:"id"       quarry:"filter"       filter_ops:"eq,in" indexed:"true"`
		Name     string  `json:"name"     quarry:"filter,search" filter_ops:"eq,ilike" label:"Name"`
		Category string  `json:"category" quarry:"filter,facet"  filter_ops:"eq,in" facet:"terms" enum:"electronics,books"`
		Price    float64 `json:"price"    quarry:"filter"        filter_ops:"gte,lte" db:"unit_price"`
	}

	gen := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[Product](gen)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("table:", schema.Name)
	fmt.Println("name label:", schema.Fields["name"].Label)
	fmt.Println("category facetable:", schema.Fields["category"].Facetable)
	fmt.Println("price SQL:", filtersql.FieldExpr(filtersql.Postgres(filtersql.PostgresConfig{}), schema.Fields["price"]))
	// Output:
	// table: products
	// name label: Name
	// category facetable: true
	// price SQL: "products"."unit_price"
}

func ExampleApplyPolicyConstraints() {
	schema := &filter.ResourceSchema{
		Name: "devices",
		Fields: map[string]*filter.FieldSchema{
			"status": {
				ExternalName: "status", Table: "devices", Column: "status",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq},
			},
		},
		SystemFields: map[string]*filter.FieldSchema{
			"tenant_id": {
				ExternalName: "tenant_id", Table: "devices", Column: "tenant_id",
				DataType:         core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq},
			},
		},
	}

	userAST := &filter.FilterAST{Root: &filter.FilterNode{
		Field: schema.Fields["status"], Op: filter.OpEq, Value: "active",
	}}

	pc := &filter.PolicyConstraints{
		Constraints: []*filter.PolicyConstraint{
			{Field: "tenant_id", Operator: filter.OpEq, Value: "t1"},
		},
	}

	merged, err := filter.ApplyPolicyConstraints(schema, userAST, pc)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	builder := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, _ := builder.Build(merged)

	fmt.Println("WHERE:", result.Where)
	fmt.Println("args:", result.Args)
	// Output:
	// WHERE: ("devices"."status" = $1 AND "devices"."tenant_id" = $2)
	// args: [active t1]
}
