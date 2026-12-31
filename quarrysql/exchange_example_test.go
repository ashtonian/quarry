//go:build unit

package quarrysql_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/quarryhttp"
	"github.com/ashtonian/quarry/quarrysql"
)

type Product struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
}

// tenantKey is the context key of the tenant a request acts for.
type tenantKey struct{}

var errNoTenant = errors.New("the request names no tenant")

// The quick start of exchange's README: a tenant's resource served over
// net/http, and a list of it answered.
func Example_exchangeQuickStart() {
	ctx := context.Background()
	db, err := quarrysql.Open(ctx, quarrysql.Config{DSN: ":memory:"})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	_, err = db.DB().ExecContext(ctx, `CREATE TABLE products (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL);
		INSERT INTO products VALUES ('p1', 't1', 'lamp'), ('p2', 't2', 'desk')`)
	if err != nil {
		fmt.Println(err)
		return
	}

	products, err := quarry.New[Product](db.Provider(), "products",
		quarry.TenantColumn("tenant_id"),
		quarry.Operations(quarry.OperationList, quarry.OperationGet, quarry.OperationUpdate),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The scope is the server's to decide: here the tenant its middleware put
	// in the request's context.
	scopeOf := func(ctx context.Context, _ exchange.Request) (quarry.Scope, error) {
		tenant, ok := ctx.Value(tenantKey{}).(string)
		if !ok {
			refused := exchange.Unauthenticated(`Bearer realm="products"`, errNoTenant)
			return quarry.Scope{}, refused
		}
		scope := quarry.Scope{Tenant: tenant}
		return scope, nil
	}
	routes, err := exchange.Routes(products, scopeOf)
	if err != nil {
		fmt.Println(err)
		return
	}
	binding, err := quarryhttp.New()
	if err != nil {
		fmt.Println(err)
		return
	}
	mux := http.NewServeMux()
	err = binding.Mount(mux, "/api/products", routes)
	if err != nil {
		fmt.Println(err)
		return
	}

	// One request, as the tenant t1.
	request := httptest.NewRequestWithContext(context.WithValue(ctx, tenantKey{}, "t1"), http.MethodGet, "/api/products?fields=id,name", http.NoBody)
	answer := httptest.NewRecorder()
	mux.ServeHTTP(answer, request)
	fmt.Println(answer.Code, strings.TrimSpace(answer.Body.String()))
	// Output:
	// 200 {"items":[{"id":"p1","name":"lamp"}],"page_info":{"has_next_page":false,"has_prev_page":false}}
}
