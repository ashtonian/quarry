package filter

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/geo"
)

// geoPredicate is the test op makes of a stored point with value, its
// operand: a distance for $near, a box or polygon for $within and
// $intersects. Any other pairing is the error the dialects build.
func geoPredicate(op FilterOperator, value any) (func(geo.Point) bool, error) {
	switch v := value.(type) {
	case *GeoDistance:
		if op != OpNear {
			break
		}
		meters, err := filterbase.ParseDistance(v.Distance)
		if err != nil {
			return nil, err
		}
		center := geo.Point{Lat: v.Lat, Lon: v.Lon}
		predicate := func(p geo.Point) bool {
			predicate := geo.Near(p, center, meters)
			return predicate
		}
		return predicate, nil
	case *GeoBoundingBox:
		if op != OpWithin && op != OpIntersects {
			break
		}
		predicate := geoBox(v).Covers
		return predicate, nil
	case *GeoPolygon:
		if op != OpWithin && op != OpIntersects {
			break
		}
		ring := geoRing(v)
		predicate := func(p geo.Point) bool {
			predicate := geo.CoveredBy(p, ring)
			return predicate
		}
		return predicate, nil
	}
	err := fmt.Errorf("geo operator %s does not take %s", op, gowalker.TypeText(reflect.TypeOf(value)))
	return nil, err
}

// geoKeys are the members a JSONB point holds its latitude and longitude
// under: GeoFieldConfig's, a point's by default.
func geoKeys(f *FieldSchema) (lat, lon string) {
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

// geoBox is the envelope PostgresDialect builds for bb.
func geoBox(bb *GeoBoundingBox) geo.Box {
	box := geo.Box{South: bb.BottomRight.Lat, North: bb.TopLeft.Lat, West: bb.TopLeft.Lon, East: bb.BottomRight.Lon}
	return box
}

func geoRing(p *GeoPolygon) []geo.Point {
	ring := make([]geo.Point, len(p.Points))
	for i, pt := range p.Points {
		ring[i] = geo.Point{Lat: pt.Lat, Lon: pt.Lon}
	}
	return ring
}
