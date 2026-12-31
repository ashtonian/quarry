package corebase

import "math"

// IntegerRange is the least and the greatest number an integer column of type
// base (core.CatalogColumn.Base) holds, and whether base is an integer type.
func IntegerRange(base string) (least, greatest int64, integer bool) {
	switch base {
	case "smallint":
		return math.MinInt16, math.MaxInt16, true
	case "integer":
		return math.MinInt32, math.MaxInt32, true
	case "bigint":
		return math.MinInt64, math.MaxInt64, true
	}
	return 0, 0, false
}
