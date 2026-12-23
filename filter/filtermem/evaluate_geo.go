package filtermem

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/filterkit"
	"github.com/ashtonian/quarry/internal/geo"
)

// geoPredicate is the test op makes of a stored point with value, its
// operand: a distance for $near, a box or polygon for $within and
// $intersects. Any other pairing is the error the dialects build.
func geoPredicate(op filter.FilterOperator, value any) (func(geo.Point) bool, error) {
	switch v := value.(type) {
	case *filter.GeoDistance:
		if op != filter.OpNear {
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
	case *filter.GeoBoundingBox:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		predicate := filterkit.GeoBox(v).Covers
		return predicate, nil
	case *filter.GeoPolygon:
		if op != filter.OpWithin && op != filter.OpIntersects {
			break
		}
		ring := filterkit.GeoRing(v)
		predicate := func(p geo.Point) bool {
			predicate := geo.CoveredBy(p, ring)
			return predicate
		}
		return predicate, nil
	}
	err := fmt.Errorf("geo operator %s does not take %s", op, gowalker.TypeText(reflect.TypeOf(value)))
	return nil, err
}
