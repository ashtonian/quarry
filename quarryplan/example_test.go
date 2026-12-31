//go:build unit

package quarryplan_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryplan"
)

// onPostgres compiles for PostgreSQL without a database.
var onPostgres = providertest.Compile(filtersql.Postgres(filtersql.PostgresConfig{})) //nolint:gochecknoglobals // one compiling provider, which every example binds on

type Device struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
	Status   string `json:"status"    db:"status"    quarry:"filter,patch" enum:"active,offline"`
}

// A list request — flat and JSON filters, sort, page size — compiled for
// PostgreSQL under the server's tenant: the key is the final keyset column,
// and the page reads one row more than it returns to know there is a next.
func ExampleList() {
	devices := quarry.MustNew[Device](onPostgres, "devices", quarry.TenantColumn("tenant_id"), quarry.PageSize(25, 100))

	q, err := url.ParseQuery(`status=active&filter={"name":{"$ne":"spare"}}&sort=name&page_size=10`)
	if err != nil {
		fmt.Println(err)
		return
	}
	req, err := devices.Table().ParseList(q)
	if err != nil {
		fmt.Println(err)
		return
	}
	plan, err := quarryplan.List(devices.Table(), req, quarry.Scope{Tenant: "t1"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(plan.Page.SQL)
	fmt.Println(plan.Page.Args)
	// Output:
	// SELECT "devices"."id", "devices"."tenant_id", "devices"."name", "devices"."status" FROM "devices" WHERE (("devices"."name" <> $1 AND "devices"."status" = $2) AND "devices"."tenant_id" = $3) ORDER BY "devices"."name" COLLATE pg_c_utf8 ASC, "devices"."id" COLLATE pg_c_utf8 ASC LIMIT 11
	// [spare active t1]
}

// The rows a scope reaches, in a statement of the application's own: the
// tenant and the policy a list in that scope holds, numbered after the
// statement's parameter and read by its alias.
func ExamplePredicate() {
	devices := quarry.MustNew[Device](onPostgres, "devices", quarry.TenantColumn("tenant_id"))
	scope := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
		{Field: "status", Operator: filter.OpNe, Value: "offline"},
	}}}

	scoped, err := quarryplan.Predicate(devices.Table(), scope, quarryplan.PredicateStartParam(1), quarryplan.PredicateAlias("d"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("SELECT d.status, count(*) FROM devices AS d WHERE d.name <> $1 AND " + scoped.Where + " GROUP BY d.status")
	fmt.Println(append([]any{"spare"}, scoped.Args...))
	// Output:
	// SELECT d.status, count(*) FROM devices AS d WHERE d.name <> $1 AND ("d"."tenant_id" = $2 AND "d"."status" <> $3) GROUP BY d.status
	// [spare t1 offline]
}

// A plan describes the stages a provider runs for it, in their order, each
// with the Go types of the values it binds and never the values or the
// SQL: a log line's or a trace attribute's view of a request.
func ExampleListPlan_Describe() {
	devices := quarry.MustNew[Device](onPostgres, "devices", quarry.TenantColumn("tenant_id"))

	q, err := url.ParseQuery(`status=active&include_total=estimated&page_size=10`)
	if err != nil {
		fmt.Println(err)
		return
	}
	req, err := devices.Table().ParseList(q)
	if err != nil {
		fmt.Println(err)
		return
	}
	plan, err := quarryplan.List(devices.Table(), req, quarry.Scope{Tenant: "t1"})
	if err != nil {
		fmt.Println(err)
		return
	}
	described, err := json.Marshal(plan.Describe())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(described))
	// Output:
	// {"operation":"list","table":"devices","stages":[{"name":"page","params":["string","string"]},{"name":"estimate","params":["string","string"]},{"name":"count","params":["string","string"]}]}
}

// A merge patch applied to one device, compiled for PostgreSQL under the
// server's tenant: the SET placeholders come first, then the tenant floor and
// the target, and the statement returns the row as the update left it.
func ExampleUpdate() {
	devices := quarry.MustNew[Device](onPostgres, "devices", quarry.TenantColumn("tenant_id"))

	parsed, err := devices.Table().ParseMergePatch([]byte(`{"status":"offline"}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	plan, err := quarryplan.Update(devices.Table(), parsed, quarry.ByID("d1"), quarry.Scope{Tenant: "t1"})
	if err != nil {
		fmt.Println(err)
		return
	}
	// One key's update has no first statement to lock rows for it: Owner
	// takes no locked keys.
	owner, err := plan.Owner(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(owner.SQL)
	fmt.Println(owner.Args)
	// Output:
	// UPDATE "devices" SET "status" = $1 WHERE ("devices"."tenant_id" = $2 AND "devices"."id" = $3) RETURNING "devices"."id", "devices"."tenant_id", "devices"."name", "devices"."status"
	// [offline t1 d1]
}

// A list composed into the application's own SQL: the builder's WHERE,
// ORDER BY and fetch limit, combined with a condition of its own.
func ExampleListQuery_customComposition() {
	type Item struct {
		ID     string `json:"id,omitempty" db:"id"`
		Status string `json:"status" quarry:"filter" filter_ops:"eq"`
	}

	items := quarry.MustNew[Item](onPostgres, "items")
	lq, err := quarryplan.ListQuery(items.Table())
	if err != nil {
		fmt.Println(err)
		return
	}
	result, err := lq.Build(filtersql.ListFilter(`{"status":"active"}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	customSQL := fmt.Sprintf(
		"SELECT * FROM items WHERE %s AND custom_flag = true %s LIMIT %d",
		result.Where, result.OrderBy, result.FetchLimit,
	)
	fmt.Println("has custom:", strings.Contains(customSQL, "custom_flag"))
	fmt.Println("has filter:", strings.Contains(customSQL, `"items"."status"`))
	// Output:
	// has custom: true
	// has filter: true
}
