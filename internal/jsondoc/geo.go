package jsondoc

import (
	"encoding/json"

	"github.com/ashtonian/quarry/internal/geo"
)

// A geo operator decides a JSONB point as PostGIS does (geoTruth): $near
// by the WGS 84 geodesic distance (ST_DWithin on geography), $within and
// $intersects a box or polygon planar in SRID 4326 (ST_CoveredBy and
// ST_Intersects), boundary included.

// Point is the JSONB point the document holds, read as geo.ReadPoint reads
// a decoded one: ok false unless it is an object whose latKey and lonKey
// members are coordinates.
func Point(d *Document, latKey, lonKey string) (geo.Point, bool) {
	kindAt := d.kindAt(Top(d))
	if kindAt != nodeObject {
		return geo.Point{}, false
	}
	lat, latOK := d.coordinate(latKey)
	lon, lonOK := d.coordinate(lonKey)
	p := geo.Point{Lat: lat, Lon: lon}
	ok := latOK && lonOK
	return p, ok
}

// coordinate is the root object's member key read as geo.Coordinate reads
// it: a number by its text, a string holding one.
func (d *Document) coordinate(key string) (float64, bool) {
	i, ok := d.member(Top(d), key)
	if !ok {
		return 0, false
	}
	n := &d.nodes[i]
	switch n.Kind {
	case nodeNumber:
		coordinate, matched := geo.Coordinate(json.Number(d.str(n)))
		return coordinate, matched
	case nodeString:
		coordinate, matched := geo.Coordinate(d.str(n))
		return coordinate, matched
	}
	return 0, false
}
