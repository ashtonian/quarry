//go:build unit

package filtersql_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildFacetQuery_Postgres(t *testing.T) {
	q, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(),
		filtersql.Postgres(filtersql.PostgresConfig{}),
		`"items"."tenant_id" = $1`,
		[]any{"t1"},
		[]filtersql.FacetRequest{
			{Field: "status"},
			{Field: "owner_id", Limit: 10},
			{Field: "price"},
		},
	)
	if err != nil {
		t.Fatalf("BuildFacetQuery: %v", err)
	}

	want := []string{
		"WITH quarry__base AS MATERIALIZED",
		`"items"."status" AS facet__0`,
		`"items"."owner_id" AS facet__1`,
		`CASE WHEN "items"."price" >= $2::numeric AND "items"."price" < $3::numeric THEN '0-50'`,
		`"items"."price" >= $4::numeric AND "items"."price" < $5::numeric THEN '50-100'`,
		`"items"."price" >= $6::numeric THEN '100+' END AS facet__2`,
		`FROM "items" WHERE "items"."tenant_id" = $1)`,
		"SELECT 'status' AS facet_field",
		"ORDER BY c DESC, facet__0 COLLATE pg_c_utf8 LIMIT 25",
		"SELECT 'owner_id' AS facet_field",
		"SELECT facet__1::text AS k, COUNT(*) AS c FROM quarry__base WHERE facet__1 IS NOT NULL GROUP BY facet__1",
		"ORDER BY c DESC, facet__1::text COLLATE pg_c_utf8 LIMIT 10",
		"SELECT 'price' AS facet_field, facet__2 AS facet_key, COUNT(*) AS facet_count, 2 AS facet_ord, " +
			"CASE facet__2 WHEN '0-50' THEN 0 WHEN '50-100' THEN 1 WHEN '100+' THEN 2 END AS facet_rank FROM quarry__base WHERE facet__2 IS NOT NULL GROUP BY facet__2",
		"UNION ALL",
		"ROW_NUMBER() OVER (ORDER BY c DESC, k COLLATE pg_c_utf8) AS facet_rank",
		") facets__ ORDER BY facet_ord, facet_rank",
	}
	for _, sub := range want {
		if !strings.Contains(q.SQL, sub) {
			t.Errorf("missing substring %q\nGenerated SQL:\n%s", sub, q.SQL)
		}
	}

	// 1 tenant_id arg + 5 range bounds = 6 args.
	if len(q.Args) != 6 {
		t.Errorf("want 6 args, got %d: %v", len(q.Args), q.Args)
	}
	if q.Args[0] != "t1" {
		t.Errorf("first arg = %v, want t1", q.Args[0])
	}
	// The bounds bind as their decimal text, compared as numeric by value.
	assert.Equal(t, []any{"0", "50", "50", "100", "100"}, q.Args[1:])
}

func TestBuildFacetQuery_SQLite(t *testing.T) {
	q, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(),
		filtersql.SQLite(),
		`"items"."tenant_id" = ?1`,
		[]any{"t1"},
		[]filtersql.FacetRequest{
			{Field: "status"},
			{Field: "owner_id"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(q.SQL, "WITH quarry__base AS MATERIALIZED (") {
		t.Errorf("SQLite must read the matched rows once for every facet; got:\n%s", q.SQL)
	}
	if !strings.Contains(q.SQL, `CAST("items"."owner_id" AS TEXT)`) {
		t.Errorf("expected CAST(... AS TEXT) for SQLite uuid; got:\n%s", q.SQL)
	}
	// String fields shouldn't be cast.
	if strings.Contains(q.SQL, `CAST("items"."status" AS TEXT)`) {
		t.Errorf("string field should not be cast; got:\n%s", q.SQL)
	}
}

func TestBuildFacetQuery_RejectsNonFacetable(t *testing.T) {
	_, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(),
		filtersql.SQLite(),
		"1=1", nil,
		[]filtersql.FacetRequest{{Field: "name"}},
	)
	if err == nil {
		t.Fatal("expected error for non-facetable field")
	}
	msg := err.Error()
	if !strings.Contains(msg, "not facetable") || !errors.Is(err, quarryerr.CodeUnknownField) {
		t.Errorf("error %q should be E2071 naming the field not facetable", err)
	}
}

func TestBuildFacetQuery_RejectsUnknownField(t *testing.T) {
	_, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(),
		filtersql.SQLite(),
		"1=1", nil,
		[]filtersql.FacetRequest{{Field: "missing"}},
	)
	// A request naming an unknown facet is the caller's mistake (E2071, 422),
	// never a server error.
	if !errors.Is(err, quarryerr.CodeUnknownField) {
		t.Fatalf("expected E2071, got %v", err)
	}
}

func TestBuildFacetQuery_RejectsEmpty(t *testing.T) {
	_, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(), filtersql.SQLite(), "1=1", nil, nil,
	)
	if err == nil {
		t.Fatal("expected error for empty facets list")
	}
}

func TestBuildFacetQuery_DefaultLimit(t *testing.T) {
	// owner_id has no FacetSchema; should default to terms with limit 50.
	q, err := filtersql.BuildFacetQuery(
		quarrytest.FacetSchema(), filtersql.Postgres(filtersql.PostgresConfig{}), "1=1", nil,
		[]filtersql.FacetRequest{{Field: "owner_id"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q.SQL, "LIMIT 50") {
		t.Errorf("expected default LIMIT 50; got:\n%s", q.SQL)
	}
}

// BuildFacetQuery numbers its own parameters after filterArgs, so a
// fragment numbered from an offset would collide with them; it is refused.
func TestBuildFacetQuery_RefusesAnOffsetFragment(t *testing.T) {
	schema := quarrytest.FacetSchema()
	ast, err := filter.NewFilterParser(schema, nil).Parse(`{"status":"active"}`)
	require.NoError(t, err)
	for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()} {
		offset, err := filtersql.NewSQLBuilder(schema, d, filtersql.WithStartParam(3)).Build(ast)
		require.NoError(t, err)
		_, err = filtersql.BuildFacetQuery(schema, d, offset.Where, offset.Args, []filtersql.FacetRequest{{Field: "status"}})
		require.ErrorContains(t, err, "names placeholder 4 with 1 arguments", d.Name())

		plain, err := filtersql.NewSQLBuilder(schema, d).Build(ast)
		require.NoError(t, err)
		_, err = filtersql.BuildFacetQuery(schema, d, plain.Where, plain.Args, []filtersql.FacetRequest{{Field: "status"}})
		assert.NoError(t, err, d.Name())
	}
}
