package filterkit

import (
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/geo"
)

// GeoKeys are the members a JSONB point holds its latitude and longitude
// under: filter.GeoFieldConfig's, a point's by default.
func GeoKeys(f *filter.FieldSchema) (lat, lon string) {
	lat, lon = filterbase.GeoMemberLat, filterbase.GeoMemberLon
	cfg := f.GeoConfig
	if cfg != nil {
		if cfg.LatKey != "" {
			lat = cfg.LatKey
		}
		if cfg.LonKey != "" {
			lon = cfg.LonKey
		}
	}
	return lat, lon
}

// GeoBox is the envelope filtersql.PostgresDialect builds for bb.
func GeoBox(bb *filter.GeoBoundingBox) geo.Box {
	box := geo.Box{South: bb.BottomRight.Lat, North: bb.TopLeft.Lat, West: bb.TopLeft.Lon, East: bb.BottomRight.Lon}
	return box
}

// GeoRing is p's points as the ring a point is tested against.
func GeoRing(p *filter.GeoPolygon) []geo.Point {
	ring := make([]geo.Point, len(p.Points))
	for i, pt := range p.Points {
		ring[i] = geo.Point{Lat: pt.Lat, Lon: pt.Lon}
	}
	return ring
}
