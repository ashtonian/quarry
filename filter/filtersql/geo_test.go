//go:build unit

package filtersql_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/geo"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Geo Schema ---

func geoTestSchema() *filter.ResourceSchema {
	schema := &filter.ResourceSchema{
		Name: "devices",
		Fields: map[string]*filter.FieldSchema{
			"location": {
				ExternalName: "location",
				Table:        "devices", Column: "location",
				DataType:         core.FieldTypeGeo,
				AllowedOperators: []filter.FilterOperator{filter.OpNear, filter.OpWithin},
				GeoConfig: &filter.GeoFieldConfig{
					StorageType: filter.GeoStorageJSONB,
					SRID:        4326,
					LatKey:      "lat",
					LonKey:      "lon",
				},
			},
		},
	}
	return schema
}

// --- SQL: Postgres $near ---

func TestGeoSQL_Postgres_Near(t *testing.T) {
	schema := geoTestSchema()
	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"location":{"$near":{"lat":40.7128,"lon":-74.006,"distance":"5km"}}}`)
	require.NoError(t, err)

	builder := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := builder.Build(ast)
	require.NoError(t, err)

	assert.Contains(t, result.Where, "ST_DWithin")
	assert.Contains(t, result.Where, "ST_MakePoint($1::double precision, $2::double precision)")
	// Args: lon, lat, distance_meters, each the text float8 reads exactly.
	assert.Equal(t, []any{"-74.006", "40.7128", "5000"}, result.Args)
}

// --- SQL: Postgres $within bbox ---

func TestGeoSQL_Postgres_WithinBBox(t *testing.T) {
	schema := geoTestSchema()
	fp := filter.NewFilterParser(schema, nil)
	input := `{"location":{"$within":{"top_left":{"lat":40.80,"lon":-74.10},"bottom_right":{"lat":40.65,"lon":-73.70}}}}`
	ast, err := fp.Parse(input)
	require.NoError(t, err)

	builder := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := builder.Build(ast)
	require.NoError(t, err)

	assert.Contains(t, result.Where, "ST_CoveredBy") // boundary-inclusive, like SQLite's BETWEEN
	assert.Contains(t, result.Where, "ST_MakeEnvelope($1::double precision, $2::double precision, $3::double precision, $4::double precision, 4326)")
	assert.Equal(t, []any{"-74.1", "40.65", "-73.7", "40.8"}, result.Args) // xmin, ymin, xmax, ymax
}

// A polygon binds one WKT ring, not an envelope's four corners.
func TestGeoSQL_Postgres_WithinPolygon(t *testing.T) {
	schema := geoTestSchema()
	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"location":{"$within":{"points":[{"lat":0,"lon":0},{"lat":1,"lon":1},{"lat":0,"lon":1}]}}}`)
	require.NoError(t, err)

	result, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
	require.NoError(t, err)
	assert.Contains(t, result.Where, "ST_CoveredBy(")
	assert.Contains(t, result.Where, "ST_GeomFromText($1, 4326)")
	assert.Equal(t, []any{"POLYGON((0 0, 1 1, 1 0, 0 0))"}, result.Args)
}

// --- SQL: CockroachDB ---

// CockroachDB binds a geo operand as PostgreSQL does: each coordinate and
// the distance as the text float8 reads back exactly, and a polygon's edges
// as four array literals of that text (each edge's start latitudes and
// longitudes, then its end's).
func TestGeoSQL_Cockroach_BindsText(t *testing.T) {
	schema := geoTestSchema()
	schema.Fields["location"].AllowedOperators = []filter.FilterOperator{filter.OpNear, filter.OpWithin, filter.OpIntersects}
	tests := []struct {
		name, input string
		args        []any
	}{
		{"near", `{"location":{"$near":{"lat":40.7128,"lon":-74.006,"distance":"5km"}}}`,
			[]any{"-74.006", "40.7128", "5000"}},
		{"within a box", `{"location":{"$within":{"top_left":{"lat":40.80,"lon":-74.10},"bottom_right":{"lat":40.65,"lon":-73.70}}}}`,
			[]any{"40.65", "40.8", "-74.1", "-73.7"}},
		{"within a polygon", `{"location":{"$within":{"points":[{"lat":0,"lon":0},{"lat":1,"lon":1},{"lat":0.5,"lon":1e-7}]}}}`,
			[]any{"{0,1,0.5}", "{0,1,1e-07}", "{1,0.5,0}", "{1,1e-07,0}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ast, err := filter.NewFilterParser(schema, nil).Parse(tt.input)
			require.NoError(t, err)
			result, err := filtersql.NewSQLBuilder(schema, filtersql.Cockroach(filtersql.CockroachConfig{})).Build(ast)
			require.NoError(t, err)
			assert.Equal(t, tt.args, result.Args)
		})
	}
}

// --- SQL: SQLite, through quarrysql's geo functions ---

// SQLite passes a JSONB point's text and member names to a parse_geo
// function, with the operand bound.
func TestGeoSQL_SQLite(t *testing.T) {
	schema := geoTestSchema()
	schema.Fields["location"].AllowedOperators = []filter.FilterOperator{filter.OpNear, filter.OpWithin, filter.OpIntersects}
	box := `{"top_left":{"lat":40.80,"lon":-74.10},"bottom_right":{"lat":40.65,"lon":-73.70}}`
	polygon := `{"points":[{"lat":0,"lon":0},{"lat":1,"lon":1},{"lat":0,"lon":1}]}`
	ring := geo.AppendPolygonWKB(nil, []geo.Point{{Lat: 0, Lon: 0}, {Lat: 1, Lon: 1}, {Lat: 0, Lon: 1}})
	tests := []struct {
		name, input, where string
		args               []any
	}{
		{"near", `{"location":{"$near":{"lat":40.7128,"lon":-74.006,"distance":"5km"}}}`,
			`parse_geo_near(json("devices"."location"), ?1, ?2, ?3, ?4, ?5)`, []any{"lat", "lon", 40.7128, -74.006, 5000.0}},
		{"within a box", `{"location":{"$within":` + box + `}}`,
			`parse_geo_in_box(json("devices"."location"), ?1, ?2, ?3, ?4, ?5, ?6)`, []any{"lat", "lon", 40.65, 40.80, -74.10, -73.70}},
		{"intersects a box", `{"location":{"$intersects":` + box + `}}`,
			`parse_geo_in_box(json("devices"."location"), ?1, ?2, ?3, ?4, ?5, ?6)`, []any{"lat", "lon", 40.65, 40.80, -74.10, -73.70}},
		{"within a polygon", `{"location":{"$within":` + polygon + `}}`,
			`parse_geo_covered_by(json("devices"."location"), ?1, ?2, ?3)`, []any{"lat", "lon", ring}},
		{"intersects a polygon", `{"location":{"$intersects":` + polygon + `}}`,
			`parse_geo_covered_by(json("devices"."location"), ?1, ?2, ?3)`, []any{"lat", "lon", ring}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ast, err := filter.NewFilterParser(schema, nil).Parse(tt.input)
			require.NoError(t, err)
			result, err := filtersql.NewSQLBuilder(schema, filtersql.SQLite()).Build(ast)
			require.NoError(t, err)
			assert.Equal(t, tt.where, result.Where)
			assert.Equal(t, tt.args, result.Args)
		})
	}
}

// A hand-built node pairing a geo operand with an operator that does not
// take it fails on both dialects, as Evaluate refuses it.
func TestGeoSQL_OperandMismatch(t *testing.T) {
	field := geoTestSchema().Fields["location"]
	box := &filter.GeoBoundingBox{TopLeft: filter.GeoPoint{Lat: 1, Lon: 0}, BottomRight: filter.GeoPoint{Lat: 0, Lon: 1}}
	polygon := &filter.GeoPolygon{Points: []filter.GeoPoint{{Lat: 0, Lon: 0}, {Lat: 1, Lon: 1}, {Lat: 0, Lon: 1}}}
	distance := &filter.GeoDistance{Lat: 0, Lon: 0, Distance: "1km"}
	for _, d := range []filtersql.Dialect{filtersql.SQLite(), filtersql.Postgres(filtersql.PostgresConfig{})} {
		for name, node := range map[string]*filter.FilterNode{
			"a box under $ne":          {Field: field, Op: filter.OpNe, Value: box},
			"a box under $near":        {Field: field, Op: filter.OpNear, Value: box},
			"a polygon under $eq":      {Field: field, Op: filter.OpEq, Value: polygon},
			"a distance under $within": {Field: field, Op: filter.OpWithin, Value: distance},
		} {
			t.Run(fmt.Sprintf("%T %s", d, name), func(t *testing.T) {
				_, err := d.Condition(field, node.Op, node.Value, func(any) string { return "?" })
				require.Error(t, err)
				_, err = filtermem.Evaluate(node, filtermem.RowFunc(func(*filter.FieldSchema) (any, bool, error) { return nil, false, nil }))
				assert.Error(t, err, "Evaluate on a NULL point")
			})
		}
	}
}

// Native geometry and geography storage need PostGIS; SQLite and
// CockroachDB refuse them with E2115.
func TestGeoSQL_NativeStorageNeedsPostGIS(t *testing.T) {
	for _, d := range []filtersql.Dialect{filtersql.SQLite(), filtersql.Cockroach(filtersql.CockroachConfig{})} {
		for _, storage := range []filter.GeoStorageType{filter.GeoStorageGeography, filter.GeoStorageGeometry} {
			t.Run(d.Name()+"/"+string(storage), func(t *testing.T) {
				schema := geoTestSchema()
				schema.Fields["location"].GeoConfig.StorageType = storage
				ast, err := filter.NewFilterParser(schema, nil).Parse(`{"location":{"$near":{"lat":1,"lon":1,"distance":"5km"}}}`)
				require.NoError(t, err)
				_, err = filtersql.NewSQLBuilder(schema, d).Build(ast)
				pe, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, quarryerr.CodeGeoNotSupported.String(), pe.Code)
			})
		}
	}
}

// --- SQL output format verification ---

func TestGeoSQL_Postgres_Near_Format(t *testing.T) {
	schema := geoTestSchema()
	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"1km"}}}`)
	require.NoError(t, err)

	builder := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := builder.Build(ast)
	require.NoError(t, err)

	// Verify SQL uses parameterized placeholders, not interpolated values.
	assert.Contains(t, result.Where, "$1")
	assert.Contains(t, result.Where, "$2")
	assert.Contains(t, result.Where, "$3")
	assert.NotContains(t, result.Where, "40.71", "SQL should not contain interpolated lat")
}
