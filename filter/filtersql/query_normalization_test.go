//go:build unit

package filtersql_test

import (
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// A programmatic AST bypasses parse-time validation; a box with swapped
// corners is rejected at build rather than reordered — reordering longitudes
// would turn an antimeridian-crossing intent into its complement.
func TestGeo_ProgrammaticInvalidBoxRejected(t *testing.T) {
	schema := &filter.ResourceSchema{
		Name: "sites",
		Fields: map[string]*filter.FieldSchema{
			"location": {
				ExternalName: "location", Table: "sites", Column: "location", DataType: core.FieldTypeGeo,
				AllowedOperators: []filter.FilterOperator{filter.OpWithin},
				GeoConfig: &filter.GeoFieldConfig{
					StorageType: filter.GeoStorageJSONB, SRID: 4326, LatKey: "lat", LonKey: "lon",
				},
			},
		},
	}
	inverted := &filter.FilterAST{Root: &filter.FilterNode{
		Field: schema.Fields["location"], Op: filter.OpWithin,
		Value: &filter.GeoBoundingBox{
			TopLeft:     filter.GeoPoint{Lat: 40.7, Lon: -73.9},
			BottomRight: filter.GeoPoint{Lat: 40.8, Lon: -74.1},
		},
	}}
	for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()} {
		_, err := filtersql.NewSQLBuilder(schema, d).Build(inverted)
		var pe *quarryerr.Error
		unexpected := !errors.As(err, &pe) || pe.Code != quarryerr.CodeInvalidGeoCoords.String()
		if unexpected {
			t.Errorf("%s: err = %v, want %s", d.Name(), err, quarryerr.CodeInvalidGeoCoords.String())
		}
	}
}

// TestDeterministicSQLText: map iteration in parseNode /
// parseOperatorObject produced unstable SQL text across runs
// (pg_stat_statements bloat, flaky snapshots). 50 parses of the same filter
// must build byte-identical SQL.
func TestDeterministicSQLText(t *testing.T) {
	schema := testSchema()
	input := `{"status": "active", "name": {"$like": "%x%"}, "count": {"$gte": 1, "$lte": 10}}`

	cfg := core.DefaultConfig()
	cfg.MaxCost = 1000

	var first string
	for i := range 50 {
		p := filter.NewFilterParser(schema, cfg)
		ast, err := p.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		res, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = res.Where
			continue
		}
		if res.Where != first {
			t.Fatalf("iteration %d: SQL text diverged:\n  %s\nvs\n  %s", i, res.Where, first)
		}
	}
}

// TestRepeatedQueryParamsBecomeIn: ?tag=a&tag=b silently dropped b.
func TestRepeatedQueryParamsBecomeIn(t *testing.T) {
	p := queryParams(t, testSchema())
	ast, err := p.Parse(url.Values{"status": {"active", "inactive"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := filtersql.NewSQLBuilder(testSchema(), filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Args, []any{`{active,inactive}`}) {
		t.Fatalf("args = %#v; want both values bound as one set", res.Args)
	}
	if res.Where != `"items"."status" = ANY($1)` {
		t.Errorf("WHERE %q; want = ANY over the set", res.Where)
	}
}
