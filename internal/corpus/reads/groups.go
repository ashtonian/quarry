//go:build integration

package reads

import (
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
	"github.com/ashtonian/quarry/rowtype"
)

type sale struct {
	ID        string           `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string           `json:"tenant_id"  db:"tenant_id"`
	Region    *string          `json:"region"     db:"region"     quarry:"filter,group"`
	Qty       int64            `json:"qty"        db:"qty"        quarry:"filter,group,aggregate"`
	Price     *decimal.Decimal `json:"price"      db:"price"      quarry:"filter,group,aggregate"`
	Weight    *float64         `json:"weight"     db:"weight"     quarry:"filter,aggregate"`
	SoldAt    time.Time        `json:"sold_at"    db:"sold_at"    quarry:"filter,group,aggregate"`
	Day       rowtype.Date     `json:"day"        db:"day"        quarry:"filter,group,aggregate"`
	Attrs     map[string]any   `json:"attrs"      db:"attrs"      quarry:"filter" paths:"channel:string:group;units:int:group+aggregate"`
	DeletedAt *time.Time       `json:"deleted_at" db:"deleted_at"`
}

// loadSales loads tenant t1's five live sales and one deleted one, and
// tenant t2's one, into a fresh database of b. s1 is sold on a Sunday
// evening five hours behind UTC, which in UTC is February's first morning.
func loadSales(t *testing.T, b kit.SQLBackend) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	behind := time.FixedZone("", -5*60*60)
	at := func(month time.Month, day, hour, minute int) time.Time {
		instant := time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
		return instant
	}
	money := func(text string) *decimal.Decimal {
		value := decimal.RequireFromString(text)
		amount := &value
		return amount
	}
	b.Load(t, db, kit.SQLTable{Name: "sales", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id"), kit.Column[*string]("region"), kit.Column[int64]("qty"),
		kit.Column[*decimal.Decimal]("price"), kit.Column[*float64]("weight"), kit.Column[time.Time]("sold_at"), kit.Column[rowtype.Date]("day"),
		kit.Column[map[string]any]("attrs").Required(), kit.Column[*time.Time]("deleted_at"),
	}}, [][]any{
		{"s1", "t1", "eu", 2, money("10.50"), 0.1, time.Date(2026, time.January, 31, 23, 30, 0, 0, behind), rowtype.Date("2026-02-01"), map[string]any{"channel": "web", "units": 3}, nil},
		{"s2", "t1", "eu", 3, money("0.25"), 0.2, at(time.February, 2, 10, 0), rowtype.Date("2026-02-02"), map[string]any{"channel": "web", "units": 4}, nil},
		{"s3", "t1", "us", 10, money("100"), nil, at(time.March, 31, 12, 0), rowtype.Date("2026-03-31"), map[string]any{"channel": "store"}, nil},
		{"s4", "t1", nil, -7, nil, 2.5, at(time.April, 1, 0, 0), rowtype.Date("2026-04-01"), map[string]any{}, nil},
		{"s5", "t1", "us", 5, money("0.00000000000000000001"), 0.1, at(time.February, 15, 0, 0), rowtype.Date("2026-02-15"), map[string]any{"channel": "store", "units": 1}, nil},
		{"d1", "t1", "eu", 1000, money("1000"), 1.0, at(time.February, 2, 0, 0), rowtype.Date("2026-02-02"), map[string]any{}, at(time.May, 1, 0, 0)},
		{"x1", "t2", "eu", 5000, money("5000"), 5.0, at(time.February, 2, 0, 0), rowtype.Date("2026-02-02"), map[string]any{}, nil},
	})
	return p, db
}

func newSales(p *quarry.Provider, opts ...quarry.Option) (*quarry.Resource[sale], error) {
	all := append([]quarry.Option{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at")}, opts...)
	r, err := quarry.New[sale](p, "sales", all...)
	return r, err
}

// A list groups and aggregates the rows its filter and scope select, alike on
// every engine: exact sums and averages, calendar and numeric buckets in UTC,
// NULL last, and a bound on the groups.
func groupedLists(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runGroupedLists)
}

func runGroupedLists(t *testing.T, b kit.SQLBackend) {
	p, db := loadSales(t, b)
	r, err := newSales(p)
	require.NoError(t, err)
	tenant := quarry.Scope{Tenant: "t1"}
	parse := func(t *testing.T, query string) *quarry.ListRequest {
		t.Helper()
		values, err := url.ParseQuery(query)
		require.NoError(t, err)
		req, err := r.Table().ParseList(values)
		require.NoError(t, err)
		return req
	}
	groups := func(t *testing.T, query string, s quarry.Scope) *filter.Groups {
		t.Helper()
		page := kit.ListPage(t, r, parse(t, query), s)
		require.NotNil(t, page.Groups)
		return page.Groups
	}

	t.Run("by a column, each function of another", func(t *testing.T) {
		const query = "group_by=region&aggregate=qty:sum,price:count,price:sum,price:avg,price:min,price:max&group_sort=-count&page_size=2&include_total=exact"
		page := kit.ListPage(t, r, parse(t, query), tenant)
		assert.Len(t, page.Items, 2, "the groups come beside the page")
		require.NotNil(t, page.PageInfo.TotalCount)
		assert.Equal(t, int64(5), *page.PageInfo.TotalCount)
		assert.Equal(t, []string{
			"eu 5 2 10.75 5.375 0.25 10.5 #2",
			"us 15 2 100.00000000000000000001 50 0.00000000000000000001 100 #2",
			"null -7 0 null null null null #1",
		}, renderGroups(t, page.Groups, "region", "qty:sum", "price:count", "price:sum", "price:avg", "price:min", "price:max"))
		assert.False(t, page.Groups.Truncated)
	})

	t.Run("aggregates alone are one group of every row", func(t *testing.T) {
		nine, err := newSales(p, quarry.MaxAggregates(9))
		require.NoError(t, err)
		req, err := nine.Table().ParseList(url.Values{"aggregate": {"qty:sum,weight:sum,weight:avg,weight:min,weight:max,sold_at:min,sold_at:max,day:min,day:max"}, "page_size": {"0"}})
		require.NoError(t, err)
		page := kit.ListPage(t, nine, req, tenant)
		require.NotNil(t, page.Groups)
		got := page.Groups
		assert.Equal(t, []string{
			"13 2.9 0.725 0.1 2.5 2026-02-01T04:30:00.000000000Z 2026-04-01T00:00:00.000000000Z 2026-02-01 2026-04-01 #5",
		}, renderGroups(t, got, "qty:sum", "weight:sum", "weight:avg", "weight:min", "weight:max", "sold_at:min", "sold_at:max", "day:min", "day:max"))
		assert.Empty(t, got.Items[0].Key)
	})

	t.Run("by calendar bucket in UTC", func(t *testing.T) {
		for name, want := range map[string][]string{
			"sold_at:hour": {
				"2026-02-01T04:00:00.000000000Z #1", "2026-02-02T10:00:00.000000000Z #1", "2026-02-15T00:00:00.000000000Z #1",
				"2026-03-31T12:00:00.000000000Z #1", "2026-04-01T00:00:00.000000000Z #1",
			},
			"sold_at:week": {
				"2026-01-26T00:00:00.000000000Z #1", "2026-02-02T00:00:00.000000000Z #1", "2026-02-09T00:00:00.000000000Z #1",
				"2026-03-30T00:00:00.000000000Z #2",
			},
			"sold_at:month": {"2026-02-01T00:00:00.000000000Z #3", "2026-03-01T00:00:00.000000000Z #1", "2026-04-01T00:00:00.000000000Z #1"},
			"sold_at:year":  {"2026-01-01T00:00:00.000000000Z #5"},
			"day:week":      {"2026-01-26 #1", "2026-02-02 #1", "2026-02-09 #1", "2026-03-30 #2"},
			"day:quarter":   {"2026-01-01 #4", "2026-04-01 #1"},
			"sold_at:day":   {"2026-02-01T00:00:00.000000000Z #1", "2026-02-02T00:00:00.000000000Z #1", "2026-02-15T00:00:00.000000000Z #1", "2026-03-31T00:00:00.000000000Z #1", "2026-04-01T00:00:00.000000000Z #1"},
			"qty:5":         {"-10 #1", "0 #2", "5 #1", "10 #1"},
			"price:0.5":     {"0 #2", "10.5 #1", "100 #1", "null #1"},
			"qty":           {"-7 #1", "2 #1", "3 #1", "5 #1", "10 #1"},
			"attrs.units:2": {"0 #1", "2 #1", "4 #1", "null #2"},
			"attrs.channel": {"store #2", "web #2", "null #1"},
			"day":           {"2026-02-01 #1", "2026-02-02 #1", "2026-02-15 #1", "2026-03-31 #1", "2026-04-01 #1"},
		} {
			t.Run(name, func(t *testing.T) {
				got := groups(t, url.Values{"group_by": {name}, "page_size": {"0"}}.Encode(), tenant)
				assert.Equal(t, want, renderGroups(t, got, name))
			})
		}
	})

	t.Run("by two terms, bounded", func(t *testing.T) {
		got := groups(t, "group_by=region,day:month&group_limit=2", tenant)
		assert.Equal(t, []string{"eu 2026-02-01 #2", "us 2026-02-01 #1"}, renderGroups(t, got, "region", "day:month"))
		assert.True(t, got.Truncated)
		got = groups(t, "group_by=region,day:month&group_limit=4", tenant)
		assert.Equal(t, []string{"eu 2026-02-01 #2", "us 2026-02-01 #1", "us 2026-03-01 #1", "null 2026-04-01 #1"}, renderGroups(t, got, "region", "day:month"))
		assert.False(t, got.Truncated)
	})

	t.Run("ordered by an aggregate, NULL last either way", func(t *testing.T) {
		for sort, want := range map[string][]string{
			"-price:avg":  {"us #2", "eu #2", "null #1"},
			"price:avg":   {"eu #2", "us #2", "null #1"},
			"price:sum":   {"eu #2", "us #2", "null #1"},
			"-price:min":  {"eu #2", "us #2", "null #1"},
			"qty:sum":     {"null #1", "eu #2", "us #2"},
			"-qty:sum":    {"us #2", "eu #2", "null #1"},
			"-region":     {"us #2", "eu #2", "null #1"},
			"sold_at:max": {"eu #2", "us #2", "null #1"},
		} {
			t.Run(sort, func(t *testing.T) {
				query := url.Values{"group_by": {"region"}, "aggregate": {"price:avg,price:sum,price:min,qty:sum,sold_at:max"}, "group_sort": {sort}}
				got := groups(t, query.Encode(), tenant)
				assert.Equal(t, want, renderGroups(t, got, "region"))
			})
		}
	})

	t.Run("over the rows the filter and the scope select", func(t *testing.T) {
		for name, tc := range map[string]struct {
			query string
			scope quarry.Scope
			want  []string
		}{
			"a filter": {"filter=" + url.QueryEscape(`{"qty":{"$gt":2}}`), tenant, []string{"eu 3 #1", "us 15 #2"}},
			"a policy": {"", quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{
				Constraints: []*filter.PolicyConstraint{{Field: "region", Operator: filter.OpEq, Value: "us"}},
			}}, []string{"us 15 #2"}},
			"deleted rows":   {"", quarry.Scope{Tenant: "t1", IncludeDeleted: true}, []string{"eu 1005 #3", "us 15 #2", "null -7 #1"}},
			"another tenant": {"", quarry.Scope{Tenant: "t2"}, []string{"eu 5000 #1"}},
			"no row":         {"filter=" + url.QueryEscape(`{"qty":{"$gt":100000}}`), tenant, []string{}},
		} {
			t.Run(name, func(t *testing.T) {
				got := groups(t, "group_by=region&aggregate=qty:sum&page_size=0&"+tc.query, tc.scope)
				assert.Equal(t, tc.want, renderGroups(t, got, "region", "qty:sum"))
			})
		}
		none := groups(t, "aggregate=qty:sum,qty:count&page_size=0&filter="+url.QueryEscape(`{"qty":{"$gt":100000}}`), tenant)
		assert.Equal(t, []string{"null 0 #0"}, renderGroups(t, none, "qty:sum", "qty:count"), "one group of no row")
	})

	t.Run("the resource's bound", func(t *testing.T) {
		bounded, err := newSales(p, quarry.MaxGroups(2))
		require.NoError(t, err)
		req, err := bounded.Table().ParseList(url.Values{"group_by": {"region"}, "group_limit": {"50"}})
		require.NoError(t, err)
		page := kit.ListPage(t, bounded, req, tenant)
		require.NotNil(t, page.Groups)
		assert.Equal(t, []string{"eu #2", "us #2"}, renderGroups(t, page.Groups, "region"))
		assert.True(t, page.Groups.Truncated)
	})

	t.Run("the statement a plan holds", func(t *testing.T) {
		quarrytest.Checked(t, r.Table().Provider())
		plan, err := quarryplan.List(r.Table(), parse(t, "group_by=region&aggregate=price:avg&page_size=0"), tenant)
		require.NoError(t, err)
		require.NotNil(t, plan.Groups)
		rows, err := db.QueryContext(t.Context(), plan.Groups.SQL, plan.Groups.Args...)
		require.NoError(t, err, plan.Groups.SQL)
		defer func() { require.NoError(t, rows.Close()) }()
		got, err := plan.Groups.Scan(rows)
		require.NoError(t, err)
		require.NoError(t, rows.Err())
		assert.Equal(t, []string{"eu 5.375 #2", "us 50 #2", "null null #1"}, renderGroups(t, got, "region", "price:avg"))
	})

	if b.Engine != kit.SQLite {
		t.Run("an infinite date has no bucket", func(t *testing.T) {
			p, db := loadSales(t, b)
			r, err := newSales(p)
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), "UPDATE sales SET day = 'infinity' WHERE id = 's5'")
			require.NoError(t, err)
			req, err := r.Table().ParseList(url.Values{"group_by": {"day:quarter"}, "aggregate": {"day:max"}, "page_size": {"0"}})
			require.NoError(t, err)
			page := kit.ListPage(t, r, req, tenant)
			assert.Equal(t, []string{"2026-01-01 2026-03-31 #3", "2026-04-01 2026-04-01 #1", "null infinity #1"}, renderGroups(t, page.Groups, "day:quarter", "day:max"))
		})

		t.Run("equal numbers are one group, and NaN and an infinite instant no value", func(t *testing.T) {
			p, db := loadSales(t, b)
			r, err := newSales(p)
			require.NoError(t, err)
			for _, update := range []string{
				"UPDATE sales SET weight = 'NaN', sold_at = 'infinity' WHERE id = 's1'",
				"UPDATE sales SET weight = '-Infinity', price = 10.5 WHERE id = 's5'",
			} {
				_, err = db.ExecContext(t.Context(), update)
				require.NoError(t, err)
			}
			list := func(by, aggregates string) *filter.Groups {
				req, err := r.Table().ParseList(url.Values{"group_by": {by}, "aggregate": {aggregates}, "page_size": {"0"}})
				require.NoError(t, err)
				page := kit.ListPage(t, r, req, tenant)
				return page.Groups
			}
			assert.Equal(t, []string{"0.25 0.2 0.2 1 #1", "10.5 null null 1 #2", "100 null null 1 #1", "null 2.5 2.5 1 #1"},
				renderGroups(t, list("price", "weight:min,weight:sum,sold_at:count"), "price", "weight:min", "weight:sum", "sold_at:count"))
			assert.Equal(t, []string{"2026-02-01T00:00:00.000000000Z #2", "2026-03-01T00:00:00.000000000Z #1", "2026-04-01T00:00:00.000000000Z #1", "null #1"},
				renderGroups(t, list("sold_at:month", ""), "sold_at:month"))
		})
	}

	t.Run("a request the parser refuses", func(t *testing.T) {
		costly, err := newSales(p, quarry.ParserOptions(core.WithMaxCost(2)))
		require.NoError(t, err)
		_, err = costly.Table().ParseList(url.Values{"group_by": {"region"}, "aggregate": {"qty:sum,price:sum"}})
		refused, ok := errors.AsType[*quarryerr.Error](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, string(quarryerr.CodeQueryTooExpensive), refused.Code)
	})
}

// renderGroups writes each group as its values of names, a term's key or an
// aggregate, NULL as "null", then its count.
func renderGroups(t *testing.T, groups *filter.Groups, names ...string) []string {
	t.Helper()
	require.NotNil(t, groups)
	out := []string{}
	for _, group := range groups.Items {
		var parts []string
		for _, name := range names {
			value, ok := group.Key[name]
			if !ok {
				value, ok = group.Values[name]
			}
			require.True(t, ok, "%s in %v", name, group)
			text := "null"
			if value != nil {
				text = *value
			}
			parts = append(parts, text)
		}
		parts = append(parts, "#"+strconv.FormatInt(group.Count, 10))
		out = append(out, strings.Join(parts, " "))
	}
	return out
}
