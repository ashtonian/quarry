//go:build integration

package plans

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryplan"
)

// The tenants the workload reads and writes: lists and facets read one,
// updates write another and creates add to a third, so a timed write never
// changes what another case answers. wlPageLen is the products' default page
// size.
const (
	wlReader  = 2
	wlWriter  = 3
	wlCreator = 4
	wlPageLen = 25
)

func wlReadScope() quarry.Scope {
	scope := quarry.Scope{Tenant: strconv.Itoa(wlReader)}
	return scope
}

func wlWriteScope() quarry.Scope {
	scope := quarry.Scope{Tenant: strconv.Itoa(wlWriter)}
	return scope
}

func wlCreateScope() quarry.Scope {
	scope := quarry.Scope{Tenant: strconv.Itoa(wlCreator)}
	return scope
}

// The writer's products the updates write, every fourth id being the
// writer's: update/price writes the first, update/status-batch the twenty
// after it. A timed update leaves its rows as its last run wrote them, one
// patch or the other, so the two write disjoint rows and neither's answer
// depends on how many times the other ran. update/tags-filter writes the
// memberships of the wlRetaggedLen products from wlRetaggedFirst, past them.
const (
	wlRepriced      = int64(wlWriter)
	wlRetaggedFirst = int64(4*100 + wlWriter)
	wlRetaggedLen   = quarry.DefaultMaxRows
	wlRetaggedLast  = wlRetaggedFirst + 4*(wlRetaggedLen-1)
)

func wlBatch() []int64 {
	ids := make([]int64, 20)
	for i := range ids {
		ids[i] = wlRepriced + int64(4*(i+1))
	}
	return ids
}

// wlCases are the workload's requests, each a page, facets, update or create
// a catalog API serves. The creates are last: each run of one adds rows, and
// the plans of the cases before them are read over the table as it was
// seeded.
func wlCases() []wlCase {
	ids := wlNewIDs()
	recent := func(q wlSQL) (string, []any) {
		args := []any{wlReader, "active"}
		return "WHERE tenant_id = {1} AND status = {2} ORDER BY created_at DESC, id DESC", args
	}
	byName := func(q wlSQL) (string, []any) {
		args := []any{wlReader}
		s := "WHERE tenant_id = {1} ORDER BY name" + q.codePoints() + ", id"
		return s, args
	}
	cases := []wlCase{
		wlListCase("list/recent-active", "status=active&sort=-created_at", recent,
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_status_created"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_status_created"}, rows: 30}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1150, kit.Postgres: 1550}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		// A seek past the first page is an index span, not a filter over
		// the rows before it: the second page reads as few rows as the first.
		wlNextPageCase("list/recent-active-next", "status=active&sort=-created_at", recent,
			func(q wlSQL, last wlRow) (string, []any) {
				args := []any{wlReader, "active", last.created, last.ID}
				return "WHERE tenant_id = {1} AND status = {2} AND (created_at, id) < ({3}, {4}) ORDER BY created_at DESC, id DESC", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_status_created"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_status_created"}, rows: 30}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1250, kit.Postgres: 1650}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlListCase("list/name", "sort=name", byName,
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_name"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_name"}, rows: 30}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1100, kit.Postgres: 1500}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		// A string key's seek compares in code-point order, as its sort
		// does (a collation on PostgreSQL, the column itself on CockroachDB),
		// so the index that serves the sort serves the seek as a span.
		wlNextPageCase("list/name-next", "sort=name", byName,
			func(q wlSQL, last wlRow) (string, []any) {
				args := []any{wlReader, last.Name, last.ID}
				name := "name" + q.codePoints()
				s := "WHERE tenant_id = {1} AND (" + name + ", id) > ({2}, {3}) ORDER BY " + name + ", id"
				return s, args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_name"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_name"}, rows: 30}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1200, kit.Postgres: 1600}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlListCase("list/price-range", `filter={"price":{"$gte":10,"$lt":50}}&sort=price`,
			func(q wlSQL) (string, []any) {
				args := []any{wlReader, 10.0, 50.0}
				return "WHERE tenant_id = {1} AND price >= {2} AND price < {3} ORDER BY price, id", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_price"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_price"}, rows: 30}},
				// The page reads the range's numbers and its NaNs as two
				// segments of a page each, the NaNs' empty: the filter holds
				// NaN above every number, past the range.
				kit.Cockroach: {"page": {indexes: []string{"wl_products_price"}, rows: 52,
					sorted: "a float key sorts NaN after +Infinity by an expression no index orders (cockroachdb/cockroach#98681): a sort of the segments' rows"}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1200, kit.Postgres: 1600, kit.Cockroach: 1700}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlListCase("list/rating", "sort=rating",
			func(q wlSQL) (string, []any) {
				args := []any{wlReader}
				return "WHERE tenant_id = {1} ORDER BY rating NULLS LAST, id", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_rating"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_rating"}, rows: 30}},
				// The numbers, the NaNs and the NULLs are three index spans of a
				// page each, whose keys the page then reads by the primary key.
				kit.Cockroach: {"page": {indexes: []string{"wl_products_rating", "wl_products_pkey"}, rows: 156,
					sorted: "no CockroachDB index orders NULLS LAST, nor a float key's NaN expression: a top-k of the segments' rows"}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1100, kit.Postgres: 1500, kit.Cockroach: 1600}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlListCase("list/supplier-country", `filter={"supplier":{"$is":{"country":"DE"}}}&sort=-created_at`,
			func(q wlSQL) (string, []any) {
				args := []any{wlReader, "DE"}
				return "WHERE tenant_id = {1} AND EXISTS (SELECT 1 FROM wl_suppliers s WHERE s.id = p.supplier_id AND s.tenant_id = {1} AND s.country = {2}) ORDER BY created_at DESC, id DESC", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:   {"page": {indexes: []string{"wl_products_created"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_products_created", "wl_suppliers_pkey"}, rows: 400}},
				kit.Cockroach: {"page": {indexes: []string{"wl_suppliers_country", "wl_products_supplier"}, rows: 1500,
					sorted: "CockroachDB joins the country's suppliers to their products, then takes the newest"}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1200, kit.Postgres: 1600}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlListCase("list/tag", `filter={"tags":{"$some":{"name":"tag-03"}}}&sort=-created_at`,
			func(q wlSQL) (string, []any) {
				args := []any{wlReader, "tag-03"}
				return "WHERE tenant_id = {1} AND EXISTS (SELECT 1 FROM wl_product_tags pt JOIN wl_tags t ON t.id = pt.tag_id WHERE pt.product_id = p.id AND pt.tenant_id = {1} AND t.tenant_id = {1} AND t.name = {2}) ORDER BY created_at DESC, id DESC", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite: {"page": {indexes: []string{"wl_products_created", "wl_product_tags_tenant"}}},
				kit.Postgres: {"page": {indexes: []string{"wl_product_tags_tag"}, rows: 1000,
					sorted:    "the tag's products, a few hundred, are found through the pair table, then the newest taken",
					estimates: "a pair's and a product's tenant follow from its tag and its id, which PostgreSQL's per-column statistics take as independent of the tenant floor"}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 1250, kit.Postgres: 1650}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		// A document's set matches a third of the rows (color) or nearly half
		// (labels), which the creation index walks for a page, or none, which
		// the document's index finds: each planner must tell them apart from
		// its statistics.
		wlDocCase("list/color", "color", false, []string{"red", "teal"}, map[kit.Kind]map[string]wlBudget{
			kit.SQLite:   {"page": {indexes: []string{"wl_products_created"}}},
			kit.Postgres: {"page": {indexes: []string{"wl_products_created"}, rows: 150}},
		}).allocating(map[kit.Kind]float64{kit.SQLite: 1200, kit.Postgres: 1600}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlDocCase("list/color-absent", "color", false, []string{"purple", "mauve"}, map[kit.Kind]map[string]wlBudget{
			kit.SQLite:   {"page": {indexes: []string{"wl_products_created"}}},
			kit.Postgres: {"page": {indexes: []string{"wl_products_attrs"}, rows: 10, sorted: "the document's index finds no row, and the sort orders none"}},
		}).allocating(map[kit.Kind]float64{kit.SQLite: 300, kit.Postgres: 250}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlDocCase("list/labels", "labels", true, []string{"eco", "promo"}, map[kit.Kind]map[string]wlBudget{
			kit.SQLite:   {"page": {indexes: []string{"wl_products_created"}}},
			kit.Postgres: {"page": {indexes: []string{"wl_products_created"}, rows: 150}},
		}).allocating(map[kit.Kind]float64{kit.SQLite: 1250, kit.Postgres: 1600, kit.Cockroach: 1650}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlDocCase("list/labels-absent", "labels", true, []string{"vintage", "clearance"}, map[kit.Kind]map[string]wlBudget{
			kit.SQLite:   {"page": {indexes: []string{"wl_products_created"}}},
			kit.Postgres: {"page": {indexes: []string{"wl_products_attrs"}, rows: 10, sorted: "the document's index finds no row, and the sort orders none"}},
		}).allocating(map[kit.Kind]float64{kit.SQLite: 300, kit.Postgres: 250}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlTotalCase().allocating(map[kit.Kind]float64{kit.SQLite: 1200, kit.Postgres: 1550}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlFacetsCase().allocating(map[kit.Kind]float64{kit.SQLite: 950, kit.Postgres: 1100}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlIncludeCase().allocating(map[kit.Kind]float64{kit.SQLite: 1850, kit.Postgres: 2100, kit.Cockroach: 2150}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 2, Acquires: 2}}),
		wlUpdateCase("update/price", []int64{wlRepriced}, `{"price":12.5}`, `{"price":13.5}`,
			func(q wlSQL, alt bool) (string, []any) {
				price := 12.5
				if alt {
					price = 13.5
				}
				args := []any{price, wlWriter, wlRepriced}
				return "SET price = {1} WHERE tenant_id = {2} AND id = {3}", args
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:    {"owner": {indexes: []string{"INTEGER PRIMARY KEY"}}},
				kit.Postgres:  {"owner": {indexes: []string{"wl_products_tenant"}, rows: 2}},
				kit.Cockroach: {"owner": {indexes: []string{"wl_products_pkey"}, rows: 2}},
			}).allocating(map[kit.Kind]float64{kit.SQLite: 250, kit.Postgres: 250, kit.Cockroach: 300}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 1, Acquires: 1}}),
		wlUpdateCase("update/status-batch", wlBatch(), `{"status":"draft"}`, `{"status":"active"}`,
			func(q wlSQL, alt bool) (string, []any) {
				status := "draft"
				if alt {
					status = "active"
				}
				in, args := q.inList(3, wlBatch())
				s := "SET status = {1} WHERE tenant_id = {2} AND id " + in
				values := append([]any{status, wlWriter}, args...)
				return s, values
			},
			map[kit.Kind]map[string]wlBudget{
				kit.SQLite:    {"owner": {indexes: []string{"wl_products_tenant"}}},
				kit.Postgres:  {"lock": {indexes: []string{"wl_products_pkey"}, rows: 25}, "owner": {indexes: []string{"wl_products_pkey"}, rows: 25}},
				kit.Cockroach: {"lock": {indexes: []string{"wl_products_tenant"}, rows: 25}, "owner": {indexes: []string{"wl_products_pkey"}, rows: 25}},
			}).
			// PostgreSQL's Lock returns the 25 rows' keys, which Owner binds
			// (locked targets): each key is scanned and normalized, and the key
			// set's condition compiled. SQLite takes no row locks and does none
			// of it.
			allocating(map[kit.Kind]float64{kit.SQLite: 1100, kit.Postgres: 1550}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 2, Acquires: 1}}),
		wlRetagCase(),
		wlCreateCase("create/row", 1, ids).allocating(map[kit.Kind]float64{kit.SQLite: 500, kit.Postgres: 550}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 2, Acquires: 1}}),
		wlCreateCase("create/batch", 10, ids).allocating(map[kit.Kind]float64{kit.SQLite: 3650, kit.Postgres: 4200}).
			sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 2, Acquires: 1}}),
	}
	return cases
}

// wlListCase is a list of the reader's products: quarry's request is query,
// the hand-written statement selects the page by the WHERE … ORDER BY …
// that where writes for q's engine.
func wlListCase(name, query string, where func(q wlSQL) (string, []any), budgets map[kit.Kind]map[string]wlBudget) wlCase {
	c := wlCase{
		name: name,
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			q := wlQuery(t, query)
			fn := func(ctx context.Context) (wlAnswer, error) {
				answer, err := wlList(ctx, c, q)
				return answer, err
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			clause, args := where(q)
			hand := func(ctx context.Context) (wlAnswer, error) {
				_, answer, err := q.page(ctx, clause, args...)
				return answer, err
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			statements := wlListStatements(t, c, wlQuery(t, query))
			return statements
		},
		budgets: budgets,
	}
	return c
}

// wlDocCase is the reader's newest products whose attributes' member, a
// string or, when element, an array of strings, is or holds one of values:
// quarry's `$in`, or `$some` of an element `$in`. The hand-written statement
// tests the member as each engine's documents are indexed: by containment
// on PostgreSQL and CockroachDB, by its JSON value on SQLite.
func wlDocCase(name, member string, element bool, values []string, budgets map[kit.Kind]map[string]wlBudget) wlCase {
	set, err := json.Marshal(values)
	if err != nil {
		panic("corpus: a set of strings marshals: " + err.Error())
	}
	test := `{"attrs.` + member + `":{"$in":` + string(set) + `}}`
	if element {
		test = `{"attrs.` + member + `":{"$some":{"$in":` + string(set) + `}}}`
	}
	docCase := wlListCase(name, "filter="+test+"&sort=-created_at",
		func(q wlSQL) (string, []any) {
			test, args := q.docIn(2, member, element, values)
			s := "WHERE tenant_id = {1} AND " + test + " ORDER BY created_at DESC, id DESC"
			items := append([]any{wlReader}, args...)
			return s, items
		},
		budgets)
	return docCase
}

// wlNextPageCase is the second page of a list: quarry's request is query
// with the first page's end cursor, the hand-written statement seeks past
// the last row of the page first selects, by the WHERE … ORDER BY … that
// seek writes for q's engine.
func wlNextPageCase(name, query string, first func(q wlSQL) (string, []any), seek func(q wlSQL, last wlRow) (string, []any), budgets map[kit.Kind]map[string]wlBudget) wlCase {
	next := func(t testing.TB, c wlCatalog) url.Values {
		t.Helper()
		q := wlQuery(t, query)
		req, err := c.products.Table().ParseList(q)
		require.NoError(t, err)
		first, err := c.products.List(t.Context(), req, wlReadScope())
		require.NoError(t, err)
		require.True(t, first.PageInfo.HasNextPage)
		q.Set(filter.ParamCursor, string(first.PageInfo.EndCursor))
		return q
	}
	c := wlCase{
		name: name,
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			q := next(t, c)
			fn := func(ctx context.Context) (wlAnswer, error) {
				answer, err := wlList(ctx, c, q)
				return answer, err
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			clause, args := first(q)
			rows, _, err := q.page(t.Context(), clause, args...)
			require.NoError(t, err)
			require.Len(t, rows, wlPageLen, "%s's first page is full", name)
			clause, args = seek(q, rows[wlPageLen-1])
			hand := func(ctx context.Context) (wlAnswer, error) {
				_, answer, err := q.page(ctx, clause, args...)
				return answer, err
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			statements := wlListStatements(t, c, next(t, c))
			return statements
		},
		budgets: budgets,
	}
	return c
}

// wlTotalCase is a first page in key order with its total.
func wlTotalCase() wlCase {
	const query = "status=active&include_total=exact"
	c := wlCase{
		name: "list/total",
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			q := wlQuery(t, query)
			fn := func(ctx context.Context) (wlAnswer, error) {
				answer, err := wlList(ctx, c, q)
				return answer, err
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			hand := func(ctx context.Context) (wlAnswer, error) {
				_, answer, err := q.page(ctx, "WHERE tenant_id = {1} AND status = {2} ORDER BY id", wlReader, "active")
				if err != nil {
					return wlAnswer{}, err
				}
				var total int64
				err = q.db.QueryRowContext(ctx, q.rewrite("SELECT count(*) FROM wl_products WHERE tenant_id = {1} AND status = {2}"), wlReader, "active").Scan(&total)
				answer.Total = &total
				return answer, err
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			statements := wlListStatements(t, c, wlQuery(t, query))
			return statements
		},
		budgets: map[kit.Kind]map[string]wlBudget{
			kit.SQLite: {
				"page":  {indexes: []string{"wl_products_tenant"}},
				"count": {indexes: []string{"wl_products_status_created"}},
			},
			kit.Postgres: {
				"page":  {rows: 400},
				"count": {indexes: []string{"wl_products_status_created"}, rows: 4000},
			},
			kit.Cockroach: {
				"page": {rows: 1500, full: map[string]string{
					"wl_products": "CockroachDB walks the primary key in key order, filtering, rather than join the tenant index's rows to it, while one row in seven matches"}},
				"count": {indexes: []string{"wl_products_status_created"}, rows: 4000},
			},
		},
	}
	return c
}

// wlFacetsCase counts the reader's products under 100 by status, supplier
// and tag.
func wlFacetsCase() wlCase {
	const query = `filter={"price":{"$lt":100}}&facets=status,supplier_id,tags`
	c := wlCase{
		name: "facets/status-supplier-tags",
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			q := wlQuery(t, query)
			fn := func(ctx context.Context) (wlAnswer, error) {
				req, err := c.products.Table().ParseFacets(q)
				if err != nil {
					return wlAnswer{}, err
				}
				facets, err := c.products.Table().Facets(ctx, req, wlReadScope())
				answer := wlAnswer{Facets: facets}
				return answer, err
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			queries := map[string]string{
				"status":      "SELECT status, count(*) AS n FROM wl_products WHERE tenant_id = {1} AND price < {2} GROUP BY status ORDER BY n DESC, status" + q.codePoints(),
				"supplier_id": "SELECT supplier_id, count(*) AS n FROM wl_products WHERE tenant_id = {1} AND price < {2} GROUP BY supplier_id ORDER BY n DESC, supplier_id LIMIT 50",
				"tags": "SELECT pt.tag_id, count(DISTINCT p.id) AS n FROM wl_products p JOIN wl_product_tags pt ON pt.product_id = p.id AND pt.tenant_id = {1} JOIN wl_tags t ON t.id = pt.tag_id AND t.tenant_id = {1} " +
					"WHERE p.tenant_id = {1} AND p.price < {2} GROUP BY pt.tag_id ORDER BY n DESC, pt.tag_id LIMIT 50",
			}
			hand := func(ctx context.Context) (wlAnswer, error) {
				answer := wlAnswer{Facets: map[string][]filter.FacetBucket{}}
				for _, facet := range slices.Sorted(maps.Keys(queries)) {
					buckets, err := q.buckets(ctx, queries[facet], wlReader, 100.0)
					if err != nil {
						return wlAnswer{}, err
					}
					answer.Facets[facet] = buckets
				}
				return answer, nil
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			t.Helper()
			req, err := c.products.Table().ParseFacets(wlQuery(t, query))
			require.NoError(t, err)
			fq, err := quarryplan.Facets(c.products.Table(), req, wlReadScope())
			require.NoError(t, err)
			statements := map[string]quarryplan.Statement{"facets": {SQL: fq.SQL, Args: fq.Args}}
			return statements
		},
		budgets: map[kit.Kind]map[string]wlBudget{
			kit.SQLite: {"facets": {indexes: []string{"wl_products_price", "wl_product_tags_tenant"}, sorted: "each facet groups and orders its counts"}},
			kit.Postgres: {"facets": {indexes: []string{"wl_products_price", "wl_product_tags_tenant"}, rows: 10000,
				sorted:    "each facet groups and orders its counts",
				estimates: "the tags facet joins the pairs to the materialized base, whose keys PostgreSQL has no statistics for"}},
		},
	}
	return c
}

// wlIncludeCase is list/recent-active with each product's tags.
func wlIncludeCase() wlCase {
	const query = "status=active&sort=-created_at&include=tags"
	c := wlCase{
		name: "include/tags",
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			q := wlQuery(t, query)
			fn := func(ctx context.Context) (wlAnswer, error) {
				answer, err := wlList(ctx, c, q)
				return answer, err
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			hand := func(ctx context.Context) (wlAnswer, error) {
				_, answer, err := q.page(ctx, "WHERE tenant_id = {1} AND status = {2} ORDER BY created_at DESC, id DESC", wlReader, "active")
				if err != nil {
					return wlAnswer{}, err
				}
				in, ids := q.inList(2, answer.IDs)
				rows, err := q.db.QueryContext(ctx, q.rewrite("SELECT pt.product_id, pt.tag_id FROM wl_product_tags pt JOIN wl_tags t ON t.id = pt.tag_id AND t.tenant_id = {1} "+
					"WHERE pt.tenant_id = {1} AND pt.product_id "+in+" ORDER BY pt.product_id, pt.tag_id"), append([]any{wlReader}, ids...)...)
				if err != nil {
					return wlAnswer{}, err
				}
				defer func() { _ = rows.Close() }()
				answer.Includes = map[string][]string{}
				for rows.Next() {
					var product, tag int64
					err = rows.Scan(&product, &tag)
					if err != nil {
						return wlAnswer{}, err
					}
					key := strconv.FormatInt(product, 10)
					answer.Includes[key] = append(answer.Includes[key], strconv.FormatInt(tag, 10))
				}
				err = rows.Err()
				return answer, err
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			t.Helper()
			q := wlQuery(t, query)
			statements := wlListStatements(t, c, q)
			req, err := c.products.Table().ParseList(q)
			require.NoError(t, err)
			plan, err := quarryplan.List(c.products.Table(), req, wlReadScope())
			require.NoError(t, err)
			page, err := c.products.List(t.Context(), req, wlReadScope())
			require.NoError(t, err)
			keys := make([]quarry.Key, len(page.Items))
			for i, p := range page.Items {
				keys[i] = quarry.Key{p.ID}
			}
			includes, err := quarryplan.IncludeQueries(c.products.Table(), plan, keys)
			require.NoError(t, err)
			require.Len(t, includes, 1)
			statements["include"] = quarryplan.Statement{SQL: includes[0].SQL, Args: includes[0].Args}
			return statements
		},
		budgets: map[kit.Kind]map[string]wlBudget{
			kit.SQLite: {
				"page":    {indexes: []string{"wl_products_status_created"}},
				"include": {indexes: []string{"wl_product_tags_tenant"}, sorted: "the pairs are ranked per product, at most the include limit each"},
			},
			kit.Postgres: {
				"page":    {indexes: []string{"wl_products_status_created"}, rows: 30},
				"include": {indexes: []string{"wl_product_tags_tenant"}, rows: 150, sorted: "the pairs are ranked per product, at most the include limit each"},
			},
			// CockroachDB reads each product's pairs by a span of an index:
			// its custom plan the tenant's, (tenant_id, product_id, …), its
			// generic plan, which binds no tenant, the primary key's,
			// (product_id, tag_id).
			kit.Cockroach: {
				"page":    {indexes: []string{"wl_products_status_created"}, rows: 30},
				"include": {rows: 150, sorted: "the pairs are ranked per product, at most the include limit each"},
			},
		},
	}
	return c
}

// wlUpdateCase is a merge patch of the writer's products with ids: body,
// then, when timed, alternately other and body, so every run writes. set is
// the hand-written UPDATE's SET … WHERE … for the same change, the other
// one when alt. The plans judged are those of a write whose first
// statement locked every one of ids, which the fixture holds.
func wlUpdateCase(name string, ids []int64, body, other string, set func(q wlSQL, alt bool) (string, []any), budgets map[kit.Kind]map[string]wlBudget) wlCase {
	target := quarry.ByIDs(anys(ids)...)
	c := wlCase{
		name: name,
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			bodies := [][]byte{[]byte(body), []byte(other)}
			n := 0
			fn := func(ctx context.Context) (wlAnswer, error) {
				p, err := c.products.Table().ParseMergePatch(bodies[n%2])
				n++
				if err != nil {
					return wlAnswer{}, err
				}
				res, err := c.products.Update(ctx, p, target, wlWriteScope())
				if err != nil {
					return wlAnswer{}, err
				}
				updatedAnswer := wlUpdatedAnswer(slices.Concat(res.Changed, res.Unchanged))
				return updatedAnswer, nil
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			n := 0
			hand := func(ctx context.Context) (wlAnswer, error) {
				clause, args := set(q, n%2 == 1)
				n++
				rows, err := q.products(ctx, "UPDATE wl_products "+clause+" RETURNING "+wlColumns, args...)
				if err != nil {
					return wlAnswer{}, err
				}
				products := make([]wlProduct, len(rows))
				for i, r := range rows {
					products[i] = r.wlProduct
				}
				hand := wlUpdatedAnswer(products)
				return hand, nil
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			t.Helper()
			p, err := c.products.Table().ParseMergePatch([]byte(body))
			require.NoError(t, err)
			plan, err := quarryplan.Update(c.products.Table(), p, target, wlWriteScope())
			require.NoError(t, err)
			var locked []quarry.Key
			if plan.Current != nil || plan.Lock != nil {
				for _, id := range ids {
					locked = append(locked, quarry.Key{id})
				}
			}
			owner, err := plan.Owner(locked)
			require.NoError(t, err)
			require.NotNil(t, owner)
			statements := map[string]quarryplan.Statement{"owner": *owner}
			if plan.Lock != nil {
				statements["lock"] = *plan.Lock
			}
			if plan.Current != nil {
				statements["current"] = *plan.Current
			}
			return statements
		},
		budgets: budgets,
	}
	return c
}

// wlRetagCase changes the tags of as many of the writer's products as a
// filter reaches by default, and no column of theirs. A run replaces each
// product's two tags with one of them and another, then those with the first
// two again, so every run but the first writes the same pairs, and the answer
// is the second replacement's, which finds what the first left.
func wlRetagCase() wlCase {
	tag := func(n int64) int64 {
		id := int64(wlWriter-1)*wlTagsEach + n
		return id
	}
	swaps := [][2]int64{{tag(1), tag(2)}, {tag(1), tag(3)}}
	parse := func(c wlCatalog, tags [2]int64) (*patch.ParsedPatch, quarry.Target, error) {
		body := fmt.Sprintf(`{"tags":[%d,%d]}`, tags[0], tags[1])
		parsed, err := c.products.Table().ParseMergePatch([]byte(body))
		if err != nil {
			return nil, quarry.Target{}, err
		}
		where, err := c.products.Table().ParseFilter(fmt.Sprintf(`{"id":{"$gte":%d,"$lte":%d}}`, wlRetaggedFirst, wlRetaggedLast))
		target := quarry.ByFilter(where)
		return parsed, target, err
	}
	const tenantOfID = "a row's tenant follows from its id, which the statistics of one column each take as independent of it"
	c := wlCase{
		name: "update/tags-filter",
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			fn := func(ctx context.Context) (wlAnswer, error) {
				var answer wlAnswer
				for _, tags := range swaps {
					parsed, target, err := parse(c, tags)
					if err != nil {
						return wlAnswer{}, err
					}
					res, err := c.products.Update(ctx, parsed, target, wlWriteScope())
					if err != nil {
						return wlAnswer{}, err
					}
					answer.Retagged = &wlRetagged{Products: len(res.Changed), Pairs: res.RelationRows}
				}
				return answer, nil
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			hand := func(ctx context.Context) (wlAnswer, error) {
				var answer wlAnswer
				for _, tags := range swaps {
					retagged, err := q.retag(ctx, tags)
					if err != nil {
						return wlAnswer{}, err
					}
					answer.Retagged = &retagged
				}
				return answer, nil
			}
			return hand
		},
		statements: func(t testing.TB, c wlCatalog) map[string]quarryplan.Statement {
			t.Helper()
			parsed, target, err := parse(c, swaps[0])
			require.NoError(t, err)
			plan, err := quarryplan.Update(c.products.Table(), parsed, target, wlWriteScope())
			require.NoError(t, err)
			owners := make([]quarry.Key, wlRetaggedLen)
			for i := range owners {
				owners[i] = quarry.Key{wlRetaggedFirst + 4*int64(i)}
			}
			relations, err := plan.Relations(owners)
			require.NoError(t, err)
			require.Len(t, relations, 2)
			statements := map[string]quarryplan.Statement{"removed": relations[0], "written": relations[1]}
			return statements
		},
		budgets: map[kit.Kind]map[string]wlBudget{
			kit.SQLite: {
				"removed": {indexes: []string{"wl_product_tags_tenant"}},
				"written": {indexes: []string{"wl_products_tenant"}},
			},
			// The products, and the pairs they have, are read by their key or by
			// their tenant's index: each engine takes either, as its statistics
			// and its plan, custom or generic, have it, and reads as many rows.
			kit.Postgres: {
				"removed": {indexes: []string{"wl_tags_pkey"}, rows: 1100, estimates: tenantOfID},
				"written": {indexes: []string{"wl_tags_pkey"}, rows: 1600, estimates: tenantOfID},
			},
			kit.Cockroach: {
				"removed": {indexes: []string{"wl_tags_pkey"}, rows: 1100, estimates: tenantOfID},
				"written": {indexes: []string{"wl_tags_pkey"}, rows: 1600, estimates: tenantOfID},
			},
		},
	}
	c = c.allocating(map[kit.Kind]float64{kit.SQLite: 50650, kit.Postgres: 65650, kit.Cockroach: 65700}).
		sending(map[kit.Kind]kit.Traffic{kit.Postgres: {RoundTrips: 4, Acquires: 2}})
	return c
}

// wlNewIDs hands out the ids of products no row has yet, n in a row from the
// one it returns. Every create of one catalog takes its ids from the same one.
func wlNewIDs() func(n int) int64 {
	last := int64(wlTenants * wlProductsEach)
	take := func(n int) int64 {
		first := last + 1
		last += int64(n)
		return first
	}
	return take
}

// wlCreateCase creates n of the creator's products: copies of its first n
// under ids of their own, every column a client writes named in the body. One
// is sent as an object and several as an array, which the pgx providers bind
// each in a form of its own. Each run stores rows alike but for their ids.
func wlCreateCase(name string, n int, ids func(n int) int64) wlCase {
	c := wlCase{
		name: name,
		quarry: func(t testing.TB, c wlCatalog) wlRun {
			t.Helper()
			members := wlCreateMembers(t, n)
			fn := func(ctx context.Context) (wlAnswer, error) {
				first := ids(n)
				body := wlCreateBody(first, members)
				rows, err := c.products.Table().ParseCreateRequest("application/json", bytes.NewReader(body))
				if err != nil {
					return wlAnswer{}, err
				}
				res, err := c.products.Create(ctx, rows, wlCreateScope())
				if err != nil {
					return wlAnswer{}, err
				}
				created := wlCreatedAnswer(res.Created, first)
				return created, nil
			}
			return fn
		},
		hand: func(t testing.TB, q wlSQL) wlRun {
			copied := wlCreatedFrom(n)
			hand := func(ctx context.Context) (wlAnswer, error) {
				first := ids(n)
				products := slices.Clone(copied)
				for i := range products {
					products[i].ID = first + int64(i)
				}
				created, err := q.create(ctx, products)
				if err != nil {
					return wlAnswer{}, err
				}
				answer := wlCreatedAnswer(created, first)
				return answer, nil
			}
			return hand
		},
	}
	return c
}

// wlCreatedFrom are the products a create of n copies, the creator's first.
func wlCreatedFrom(n int) []wlProduct {
	products := slices.DeleteFunc(wlProducts(), func(p wlProduct) bool {
		other := p.TenantID != wlCreator
		return other
	})
	copied := products[:n]
	return copied
}

// wlCreateMembers are the members of a create's body for each product it
// copies but its id, which a run adds: the whole row but its tenant, which the
// scope names.
func wlCreateMembers(t testing.TB, n int) [][]byte {
	t.Helper()
	members := make([][]byte, n)
	for i, p := range wlCreatedFrom(n) {
		row, err := json.Marshal(p)
		require.NoError(t, err)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(row, &fields))
		delete(fields, "id")
		delete(fields, "tenant_id")
		members[i], err = json.Marshal(fields)
		require.NoError(t, err)
	}
	return members
}

// wlCreateBody is the body that creates a product of each of members, their
// ids counted from first: an object for one and an array for several.
func wlCreateBody(first int64, members [][]byte) []byte {
	size := len("[]")
	for _, m := range members {
		size += len(`{"id":,`) + len("9223372036854775807") + len(m)
	}
	body := make([]byte, 0, size)
	if len(members) > 1 {
		body = append(body, '[')
	}
	for i, m := range members {
		if i > 0 {
			body = append(body, ',')
		}
		body = append(body, `{"id":`...)
		body = strconv.AppendInt(body, first+int64(i), 10)
		body = append(body, ',')
		body = append(body, m[1:]...)
	}
	if len(members) > 1 {
		body = append(body, ']')
	}
	return body
}

// wlCreatedAnswer is the products a create stored, whose ids count from
// first, in the order of their ids, each with its place for its id.
func wlCreatedAnswer(products []wlProduct, first int64) wlAnswer {
	for i := range products {
		products[i].ID -= first - 1
		products[i].CreatedAt = products[i].CreatedAt.UTC()
	}
	answer := wlAnswer{Created: products}
	return answer
}

// create inserts products in one statement, as written by hand, and is the
// rows as stored, by id.
func (q wlSQL) create(ctx context.Context, products []wlProduct) ([]wlProduct, error) {
	tuples := make([]string, len(products))
	var args []any
	for i, p := range products {
		values, err := q.values(p)
		if err != nil {
			return nil, err
		}
		phs := make([]string, len(values))
		for j := range values {
			phs[j] = "{" + strconv.Itoa(len(args)+j+1) + "}"
		}
		tuples[i] = "(" + strings.Join(phs, ", ") + ")"
		args = append(args, values...)
	}
	rows, err := q.products(ctx, "INSERT INTO wl_products ("+wlColumns+") VALUES "+strings.Join(tuples, ", ")+" RETURNING "+wlColumns, args...)
	if err != nil {
		return nil, err
	}
	created := make([]wlProduct, len(rows))
	for i, r := range rows {
		created[i] = r.wlProduct
	}
	slices.SortFunc(created, func(a, b wlProduct) int {
		compare := cmp.Compare(a.ID, b.ID)
		return compare
	})
	return created, nil
}

// values are p's columns in wlColumns' order, as the engine's driver binds
// them: a creation time on SQLite as the text quarry stores.
func (q wlSQL) values(p wlProduct) ([]any, error) {
	created, err := q.dialect.MarshalValue(p.CreatedAt, core.TypeInfo{Type: core.FieldTypeTimestamp})
	if err != nil {
		return nil, err
	}
	values := []any{
		p.ID, p.TenantID, p.SupplierID, p.Name, p.Status, p.Price, p.Rating, created, string(p.Attrs),
		p.ReleasedOn, p.Cutoff, p.Cost, p.LeadTime, p.SourceIP, p.ExternalID,
	}
	return values, nil
}

// retag is a replacement of the tags of wlRetagCase's products with tags, as
// written by hand: the products read and locked, the pairs removed and
// written, each naming its product.
func (q wlSQL) retag(ctx context.Context, tags [2]int64) (retagged wlRetagged, err error) {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return wlRetagged{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	const products = "tenant_id = {1} AND id BETWEEN {2} AND {3}"
	lock := ""
	if q.kind != kit.SQLite {
		lock = " FOR UPDATE"
	}
	span := []any{wlWriter, wlRetaggedFirst, wlRetaggedLast}
	_, err = q.productsOf(ctx, tx, "SELECT "+wlColumns+" FROM wl_products WHERE "+products+" ORDER BY id"+lock, span...)
	if err != nil {
		return wlRetagged{}, err
	}
	args := append(slices.Clip(span), tags[0], tags[1])
	moved := map[int64]bool{}
	for _, change := range []string{
		"DELETE FROM wl_product_tags WHERE tenant_id = {1} AND product_id BETWEEN {2} AND {3} AND tag_id NOT IN ({4}, {5}) RETURNING product_id",
		"INSERT INTO wl_product_tags (tenant_id, product_id, tag_id) SELECT p.tenant_id, p.id, t.id FROM wl_products p, wl_tags t " +
			"WHERE p.tenant_id = {1} AND p.id BETWEEN {2} AND {3} AND t.tenant_id = {1} AND t.id IN ({4}, {5}) ON CONFLICT DO NOTHING RETURNING product_id",
	} {
		var pairs int64
		pairs, err = q.pairsOf(ctx, tx, moved, change, args...)
		if err != nil {
			return wlRetagged{}, err
		}
		retagged.Pairs += pairs
	}
	retagged.Products = len(moved)
	err = tx.Commit()
	return retagged, err
}

// pairsOf runs query, which returns the product of each pair it changes, adds
// the products to moved and returns how many pairs there were.
func (q wlSQL) pairsOf(ctx context.Context, tx *sql.Tx, moved map[int64]bool, query string, args ...any) (int64, error) {
	rows, err := tx.QueryContext(ctx, q.rewrite(query), args...)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var pairs int64
	for rows.Next() {
		var product int64
		err = rows.Scan(&product)
		if err != nil {
			return 0, err
		}
		moved[product] = true
		pairs++
	}
	err = rows.Err()
	return pairs, err
}

func wlUpdatedAnswer(products []wlProduct) wlAnswer {
	answer := wlAnswer{Updated: make([]wlUpdated, len(products))}
	for i, p := range products {
		answer.Updated[i] = wlUpdated{ID: p.ID, Status: p.Status, Price: p.Price}
	}
	slices.SortFunc(answer.Updated, func(a, b wlUpdated) int {
		compare := cmp.Compare(a.ID, b.ID)
		return compare
	})
	return answer
}

func wlQuery(t testing.TB, query string) url.Values {
	t.Helper()
	q, err := url.ParseQuery(query)
	require.NoError(t, err)
	return q
}

// wlList answers q as a list handler does: parsed, then listed for the
// reader.
func wlList(ctx context.Context, c wlCatalog, q url.Values) (wlAnswer, error) {
	req, err := c.products.Table().ParseList(q)
	if err != nil {
		return wlAnswer{}, err
	}
	page, err := c.products.List(ctx, req, wlReadScope())
	if err != nil {
		return wlAnswer{}, err
	}
	answer := wlAnswer{IDs: make([]int64, len(page.Items)), HasNext: page.PageInfo.HasNextPage, Total: page.PageInfo.TotalCount}
	for i, p := range page.Items {
		answer.IDs[i] = p.ID
	}
	tags, ok := page.Relations["tags"]
	if ok {
		answer.Includes = tags
	}
	return answer, nil
}

// wlListStatements are the statements quarryplan.List compiles q to for the
// reader: the page, and the count and facets when q asks.
func wlListStatements(t testing.TB, c wlCatalog, q url.Values) map[string]quarryplan.Statement {
	t.Helper()
	req, err := c.products.Table().ParseList(q)
	require.NoError(t, err)
	plan, err := quarryplan.List(c.products.Table(), req, wlReadScope())
	require.NoError(t, err)
	statements := map[string]quarryplan.Statement{"page": plan.Page}
	if plan.Count != nil {
		statements["count"] = *plan.Count
	}
	if plan.Facets != nil {
		statements["facets"] = quarryplan.Statement{SQL: plan.Facets.SQL, Args: plan.Facets.Args}
	}
	return statements
}

// wlColumns are the columns the hand-written statements select, as the
// products resource reads them.
const wlColumns = "id, tenant_id, supplier_id, name, status, price, rating, created_at, attrs, " +
	"released_on, cutoff, cost, lead_time, source_ip, external_id"

// wlSQL writes and runs the hand-written statements on one engine: as a
// developer writes them for that engine, scanning rows with database/sql.
type wlSQL struct {
	kind    kit.Kind
	db      *sql.DB
	dialect kit.SQLDialect
}

func (w wlWorld) sql(t testing.TB) wlSQL {
	t.Helper()
	q := wlSQL{kind: w.engine.Kind, db: w.db, dialect: kit.SQLBackendOf(w.engine).Dialect}
	return q
}

// rewrite replaces each {n} of query with the engine's nth placeholder.
func (q wlSQL) rewrite(query string) string {
	var out strings.Builder
	for {
		open := strings.IndexByte(query, '{')
		if open < 0 {
			out.WriteString(query)
			rewrite := out.String()
			return rewrite
		}
		end := strings.IndexByte(query[open:], '}')
		n, err := strconv.Atoi(query[open+1 : open+end])
		if err != nil {
			panic("corpus: a hand-written statement's placeholder is {n}: " + query)
		}
		out.WriteString(query[:open])
		out.WriteString(q.dialect.Placeholder(n))
		query = query[open+end+1:]
	}
}

// codePoints is the collation that orders text by code point on the
// engine: PostgreSQL's pg_c_utf8; SQLite's BINARY and CockroachDB's
// default order so already.
func (q wlSQL) codePoints() string {
	if q.kind == kit.Postgres {
		return " COLLATE pg_c_utf8"
	}
	return ""
}

// docIn tests attrs' member, a string or, when element, an array of
// strings, for one of values, whose first placeholder is the nth: on
// SQLite by the member's JSON value, on PostgreSQL and CockroachDB by an
// OR of containments, which their document indexes serve.
func (q wlSQL) docIn(n int, member string, element bool, values []string) (string, []any) {
	tests := make([]string, len(values))
	args := make([]any, len(values))
	for i, v := range values {
		ph := "{" + strconv.Itoa(n+i) + "}"
		if q.kind == kit.SQLite {
			tests[i], args[i] = ph, v
			continue
		}
		var fragment any = v
		if element {
			fragment = []string{v}
		}
		doc, err := json.Marshal(map[string]any{member: fragment})
		if err != nil {
			panic("corpus: a containment fragment marshals: " + err.Error())
		}
		tests[i], args[i] = "attrs @> "+ph+"::jsonb", string(doc)
	}
	if q.kind != kit.SQLite {
		s := "(" + strings.Join(tests, " OR ") + ")"
		return s, args
	}
	if element {
		s := "EXISTS (SELECT 1 FROM json_each(attrs, '$." + member + "') AS e WHERE e.type = 'text' AND e.value IN (" + strings.Join(tests, ", ") + "))"
		return s, args
	}
	s := "(CASE WHEN json_type(attrs, '$." + member + "') = 'text' THEN json_extract(attrs, '$." + member + "') END) IN (" + strings.Join(tests, ", ") + ")"
	return s, args
}

// inList is a membership test of ids whose first placeholder is the nth:
// PostgreSQL's and CockroachDB's = ANY of one array, SQLite's IN of a
// placeholder each.
func (q wlSQL) inList(n int, ids []int64) (string, []any) {
	if q.kind != kit.SQLite {
		args := []any{ids}
		s := "= ANY({" + strconv.Itoa(n) + "})"
		return s, args
	}
	phs := make([]string, len(ids))
	for i := range ids {
		phs[i] = "{" + strconv.Itoa(n+i) + "}"
	}
	s := "IN (" + strings.Join(phs, ", ") + ")"
	values := anys(ids)
	return s, values
}

// wlRow is a product as a hand-written statement scans it, with its
// creation time as the driver returned it, to seek past.
type wlRow struct {
	wlProduct
	created any
}

// products runs query, which selects wlColumns, and scans its rows.
func (q wlSQL) products(ctx context.Context, query string, args ...any) ([]wlRow, error) {
	products, err := q.productsOf(ctx, q.db, query, args...)
	return products, err
}

// wlReads is a database, or a transaction of one.
type wlReads interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// productsOf is products read through db.
func (q wlSQL) productsOf(ctx context.Context, db wlReads, query string, args ...any) ([]wlRow, error) {
	rows, err := db.QueryContext(ctx, q.rewrite(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []wlRow
	for rows.Next() {
		var r wlRow
		var rating sql.NullFloat64
		var attrs []byte
		err = rows.Scan(&r.ID, &r.TenantID, &r.SupplierID, &r.Name, &r.Status, &r.Price, &rating, &r.created, &attrs,
			&r.ReleasedOn, &r.Cutoff, &r.Cost, &r.LeadTime, &r.SourceIP, &r.ExternalID)
		if err != nil {
			return nil, err
		}
		if rating.Valid {
			r.Rating = &rating.Float64
		}
		r.Attrs = json.RawMessage(attrs)
		switch created := r.created.(type) {
		case time.Time:
			r.CreatedAt = created
		case string:
			r.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		default:
			err = fmt.Errorf("created_at scanned as %T", r.created)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	err = rows.Err()
	return out, err
}

// page is the page the reader's products under clause (WHERE … ORDER BY …)
// begin with: wlPageLen rows, and whether more follow.
func (q wlSQL) page(ctx context.Context, clause string, args ...any) ([]wlRow, wlAnswer, error) {
	rows, err := q.products(ctx, "SELECT "+wlColumns+" FROM wl_products p "+clause+" LIMIT "+strconv.Itoa(wlPageLen+1), args...)
	if err != nil {
		return nil, wlAnswer{}, err
	}
	answer := wlAnswer{HasNext: len(rows) > wlPageLen}
	rows = rows[:min(len(rows), wlPageLen)]
	answer.IDs = make([]int64, len(rows))
	for i, r := range rows {
		answer.IDs[i] = r.ID
	}
	return rows, answer, nil
}

// buckets are query's (key, count) rows as a facet's buckets.
func (q wlSQL) buckets(ctx context.Context, query string, args ...any) ([]filter.FacetBucket, error) {
	rows, err := q.db.QueryContext(ctx, q.rewrite(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []filter.FacetBucket
	for rows.Next() {
		var key any
		var b filter.FacetBucket
		err = rows.Scan(&key, &b.Count)
		if err != nil {
			return nil, err
		}
		switch k := key.(type) {
		case int64:
			b.Key = strconv.FormatInt(k, 10)
		case string:
			b.Key = k
		case []byte:
			b.Key = string(k)
		default:
			err = fmt.Errorf("a facet key scanned as %T", key)
			return nil, err
		}
		out = append(out, b)
	}
	err = rows.Err()
	return out, err
}

func anys[T any](vs []T) []any {
	out := make([]any, len(vs))
	for i, v := range vs {
		out[i] = v
	}
	return out
}
