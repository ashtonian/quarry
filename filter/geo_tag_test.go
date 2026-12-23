//go:build unit

package filter

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

func geoField(tag reflect.StructTag) *core.Tags {
	field := &core.Tags{Geo: tag.Get("geo"), GeoSRID: tag.Get("geo_srid"), GeoLat: tag.Get("geo_lat"), GeoLon: tag.Get("geo_lon")}
	return field
}

func TestParseGeoTag(t *testing.T) {
	cfg, err := parseGeoTag(geoField(`geo:"jsonb" geo_lat:"$.latitude" geo_lon:"$.longitude"`))
	require.NoError(t, err)
	assert.Equal(t, &GeoFieldConfig{StorageType: GeoStorageJSONB, SRID: 4326, LatKey: "latitude", LonKey: "longitude"}, cfg)

	cfg, err = parseGeoTag(geoField(`geo:"geometry" geo_srid:"3857"`))
	require.NoError(t, err)
	assert.Equal(t, 3857, cfg.SRID)
}

// Keys are interpolated into ->>'key' and '$.key': anything but an
// identifier fails generation rather than falling back or reaching SQL.
func TestParseGeoTag_Rejects(t *testing.T) {
	for name, tag := range map[string]reflect.StructTag{
		"unknown storage":          `geo:"point"`,
		"quote injection":          `geo:"jsonb" geo_lat:"$.lat')::float8,(evil--"`,
		"space":                    `geo:"jsonb" geo_lat:"$.lat lon"`,
		"nested path":              `geo:"jsonb" geo_lat:"$.location.lat"`,
		"missing $. prefix":        `geo:"jsonb" geo_lat:"lat"`,
		"leading digit":            `geo:"jsonb" geo_lon:"$.1lon"`,
		"srid not numeric":         `geo:"geometry" geo_srid:"web"`,
		"projected jsonb":          `geo:"jsonb" geo_srid:"3857"`,
		"projected geography":      `geo:"geography" geo_srid:"3857"`,
		"member keys on geography": `geo:"geography" geo_lat:"$.lat"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseGeoTag(geoField(tag))
			assert.Error(t, err)
		})
	}
}
