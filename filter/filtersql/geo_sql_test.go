//go:build unit

package filtersql

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/filter"
)

func TestPolygonWKT_ClosesRingWithoutAliasing(t *testing.T) {
	pts := make([]filter.GeoPoint, 3, 8) // spare capacity: appending the closing point must not write into it
	pts[0], pts[1], pts[2] = filter.GeoPoint{Lat: 0, Lon: 0}, filter.GeoPoint{Lat: 1, Lon: 1.5}, filter.GeoPoint{Lat: 0, Lon: 1}
	assert.Equal(t, "POLYGON((0 0, 1.5 1, 1 0, 0 0))", polygonWKT(&filter.GeoPolygon{Points: pts}))
	assert.Len(t, pts, 3)
}
