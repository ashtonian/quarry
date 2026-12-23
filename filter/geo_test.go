//go:build unit

package filter_test

import (
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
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

// --- FilterParser: Geo $near ---

func TestFilterParser_GeoNear(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	ast, err := fp.Parse(`{"location":{"$near":{"lat":40.7128,"lon":-74.006,"distance":"5km"}}}`)
	require.NoError(t, err)
	require.NotNil(t, ast)
	require.NotNil(t, ast.Root)
	assert.Equal(t, filter.OpNear, ast.Root.Op)

	gd, ok := ast.Root.Value.(*filter.GeoDistance)
	require.True(t, ok, "expected *GeoDistance, got %T", ast.Root.Value)
	assert.InDelta(t, 40.7128, gd.Lat, 0.0001)
	assert.InDelta(t, -74.006, gd.Lon, 0.0001)
	assert.Equal(t, "5km", gd.Distance)
}

// --- FilterParser: Geo $within bbox ---

func TestFilterParser_GeoWithinBBox(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	input := `{"location":{"$within":{"top_left":{"lat":40.80,"lon":-74.10},"bottom_right":{"lat":40.65,"lon":-73.70}}}}`
	ast, err := fp.Parse(input)
	require.NoError(t, err)
	require.NotNil(t, ast.Root)
	assert.Equal(t, filter.OpWithin, ast.Root.Op)

	bb, ok := ast.Root.Value.(*filter.GeoBoundingBox)
	require.True(t, ok, "expected *GeoBoundingBox, got %T", ast.Root.Value)
	assert.InDelta(t, 40.80, bb.TopLeft.Lat, 0.01)
	assert.InDelta(t, -74.10, bb.TopLeft.Lon, 0.01)
}

// --- FilterParser: Geo $within polygon ---

func TestFilterParser_GeoWithinPolygon(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	input := `{"location":{"$within":{"points":[{"lat":40.77,"lon":-73.98},{"lat":40.73,"lon":-74.02},{"lat":40.71,"lon":-73.95}]}}}`
	ast, err := fp.Parse(input)
	require.NoError(t, err)
	require.NotNil(t, ast.Root)

	poly, ok := ast.Root.Value.(*filter.GeoPolygon)
	require.True(t, ok, "expected *GeoPolygon, got %T", ast.Root.Value)
	assert.Len(t, poly.Points, 3)
}

// --- FilterParser: Geo validation errors ---

func TestFilterParser_GeoNear_InvalidCoords(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	_, err := fp.Parse(`{"location":{"$near":{"lat":999,"lon":-74.006,"distance":"5km"}}}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "E2112")
}

func TestFilterParser_GeoNear_InvalidDistance(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	_, err := fp.Parse(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5parsecs"}}}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "E2113")
}

func TestFilterParser_GeoNear_MissingDistance(t *testing.T) {
	fp := filter.NewFilterParser(geoTestSchema(), nil)
	_, err := fp.Parse(`{"location":{"$near":{"lat":40.71,"lon":-74.00}}}`)
	assert.Error(t, err)
}

// --- Schema Generator: geo tag ---

func TestGenerateFilterSchema_GeoTag(t *testing.T) {
	type GeoDevice struct {
		ID       string         `json:"id" quarry:"filter" filter_ops:"eq"`
		Location map[string]any `json:"location" quarry:"filter" filter_ops:"near,within" geo:"jsonb" geo_srid:"4326"`
	}

	gen := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[GeoDevice](gen)
	require.NoError(t, err)

	locField, ok := schema.Fields["location"]
	require.True(t, ok, "location field should be in schema")
	assert.Equal(t, core.FieldTypeGeo, locField.DataType)
	require.NotNil(t, locField.GeoConfig)
	assert.Equal(t, filter.GeoStorageJSONB, locField.GeoConfig.StorageType)
	assert.Equal(t, 4326, locField.GeoConfig.SRID)
	assert.Contains(t, locField.AllowedOperators, filter.OpNear)
	assert.Contains(t, locField.AllowedOperators, filter.OpWithin)
}

// --- Cost Estimation ---

func TestGeoCostEstimation(t *testing.T) {
	schema := geoTestSchema()
	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5km"}}}`)
	require.NoError(t, err)

	pf := filter.NewParsedFilter(ast)
	// Unindexed geo field should have high cost (50x base).
	assert.GreaterOrEqual(t, pf.EstimatedCost(), 50, "expected geo cost >= 50, got %d", pf.EstimatedCost())
}

func TestGeoCostEstimation_Indexed(t *testing.T) {
	schema := geoTestSchema()
	schema.Fields["location"].Indexed = true
	fp := filter.NewFilterParser(schema, nil)
	ast, err := fp.Parse(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5km"}}}`)
	require.NoError(t, err)

	pf := filter.NewParsedFilter(ast)
	// Indexed geo field should have moderate cost (5x base).
	assert.True(t, pf.EstimatedCost() >= 5 && pf.EstimatedCost() < 50,
		"expected indexed geo cost in [5, 50), got %d", pf.EstimatedCost())
}
