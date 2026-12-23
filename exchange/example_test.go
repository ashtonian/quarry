//go:build unit

package exchange_test

import (
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
)

// onPostgres compiles for PostgreSQL without a database.
var onPostgres = providertest.Compile(filtersql.Postgres(filtersql.PostgresConfig{})) //nolint:gochecknoglobals // one compiling provider, which every example binds on

// A registered resource's schema document: what a client may filter, sort,
// search and patch, with each field's label and facet.
func ExampleSchemaRegistry() {
	type Product struct {
		ID       string `json:"id"       quarry:"filter"       filter_ops:"eq" indexed:"true"`
		Name     string `json:"name"     quarry:"filter,patch,search" filter_ops:"eq,ilike" patch_ops:"replace" label:"Name"`
		Category string `json:"category" quarry:"filter,facet"  filter_ops:"eq,in" facet:"terms" enum:"electronics,books"`
	}

	products, err := quarry.New[Product](onPostgres, "products")
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	reg := exchange.NewSchemaRegistry()
	err = exchange.RegisterResource(reg, products)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	schema := reg.SchemaFor("products")
	fmt.Println("resource:", schema.Resource)
	fmt.Println("has filter:", schema.Filter != nil)
	fmt.Println("has patch:", schema.Patch != nil)
	fmt.Println("has search:", schema.Search != nil)
	fmt.Println("name label:", schema.Filter.Fields["name"].Label)
	fmt.Println("category facetable:", schema.Filter.Fields["category"].Facetable)
	// Output:
	// resource: products
	// has filter: true
	// has patch: true
	// has search: true
	// name label: Name
	// category facetable: true
}
