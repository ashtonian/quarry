package filterbase

import (
	"fmt"
	"strconv"
	"strings"
)

// The members of a point in a geo filter value, as filter.GeoPoint's JSON
// tags name them. A JSONB point holds its coordinates under them unless
// its field's filter.GeoFieldConfig names others.
const (
	GeoMemberLat = "lat"
	GeoMemberLon = "lon"
)

// WGS84 is the SRID of every filter coordinate.
const WGS84 = 4326

// distanceUnits maps unit suffixes to their meter conversion factors.
var distanceUnits = map[string]float64{ //nolint:gochecknoglobals // read-only
	"m":  1,
	"km": 1000,
	"mi": 1609.344,
	"ft": 0.3048,
	"yd": 0.9144,
}

// maxDistanceMeters is the Earth's circumference — the upper bound for any
// distance.
const maxDistanceMeters = 40_075_000

// ParseDistance parses a distance string (e.g., "5km", "500m", "3mi") into
// meters.
func ParseDistance(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		err := fmt.Errorf("empty distance string")
		return 0, err
	}

	// Find where the numeric part ends and the unit begins.
	unitStart := len(s)
	for i := range s {
		c := s[i]
		if c != '.' && (c < '0' || c > '9') {
			unitStart = i
			break
		}
	}

	numStr := s[:unitStart]
	unit := strings.ToLower(s[unitStart:])

	if numStr == "" {
		err := fmt.Errorf("no numeric value in distance %q", s)
		return 0, err
	}

	value, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		err = fmt.Errorf("invalid numeric value in distance %q: %w", s, err)
		return 0, err
	}

	if value <= 0 {
		err = fmt.Errorf("distance must be positive, got %v", value)
		return 0, err
	}

	factor, ok := distanceUnits[unit]
	if !ok {
		err = fmt.Errorf("unknown distance unit %q (supported: m, km, mi, ft, yd)", unit)
		return 0, err
	}

	meters := value * factor
	if meters > maxDistanceMeters {
		err = fmt.Errorf("distance %.0fm exceeds Earth circumference (%.0fm)", meters, float64(maxDistanceMeters))
		return 0, err
	}

	return meters, nil
}
