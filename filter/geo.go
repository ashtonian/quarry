package filter

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// --- Geo Types ---

// The members of a geo filter value beside a point's
// (filterbase.GeoMemberLat, filterbase.GeoMemberLon), as the Geo types'
// JSON tags name them.
const (
	geoMemberDistance    = "distance"
	geoMemberTopLeft     = "top_left"
	geoMemberBottomRight = "bottom_right"
	geoMemberPoints      = "points"
)

// GeoPoint represents a geographic coordinate.
type GeoPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// GeoDistance specifies a center point and radius for $near queries.
type GeoDistance struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Distance string  `json:"distance"` // "10km", "5mi", "500m"
}

// GeoBoundingBox specifies a rectangular area for $within queries.
type GeoBoundingBox struct {
	TopLeft     GeoPoint `json:"top_left"`
	BottomRight GeoPoint `json:"bottom_right"`
}

// GeoPolygon specifies a closed polygon area for $within queries.
type GeoPolygon struct {
	Points []GeoPoint `json:"points"` // min 3, auto-closed
}

// --- Storage Configuration ---

// GeoStorageType describes how geo data is stored in the database column.
type GeoStorageType string

const (
	GeoStorageJSONB     GeoStorageType = "jsonb"
	GeoStorageGeography GeoStorageType = "geography"
	GeoStorageGeometry  GeoStorageType = "geometry"
)

// GeoFieldConfig holds geo-specific metadata parsed from struct tags.
// Filter coordinates are always WGS 84 longitude/latitude (SRID 4326).
type GeoFieldConfig struct {
	StorageType GeoStorageType // jsonb, geography, geometry
	// SRID of a native geometry column; shapes are transformed into it.
	// JSONB points and geography are 4326.
	SRID   int
	LatKey string // JSONB member holding latitude (default "lat")
	LonKey string // JSONB member holding longitude (default "lon")
}

// --- Validation ---

// validateGeoPoint checks that lat/lon are within valid ranges.
func validateGeoPoint(lat, lon float64) error {
	if lat < -90 || lat > 90 {
		err := fmt.Errorf("latitude %v out of range [-90, 90]", lat)
		return err
	}
	if lon < -180 || lon > 180 {
		err := fmt.Errorf("longitude %v out of range [-180, 180]", lon)
		return err
	}
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) {
		err := fmt.Errorf("latitude and longitude must be finite numbers")
		return err
	}
	return nil
}

// validateGeoBoundingBox checks that the bounding box is valid.
func validateGeoBoundingBox(bb *GeoBoundingBox) error {
	err := validateGeoPoint(bb.TopLeft.Lat, bb.TopLeft.Lon)
	if err != nil {
		err = fmt.Errorf("top_left: %w", err)
		return err
	}
	err = validateGeoPoint(bb.BottomRight.Lat, bb.BottomRight.Lon)
	if err != nil {
		err = fmt.Errorf("bottom_right: %w", err)
		return err
	}
	if bb.TopLeft.Lat <= bb.BottomRight.Lat {
		err = fmt.Errorf("top_left.lat (%v) must be greater than bottom_right.lat (%v)", bb.TopLeft.Lat, bb.BottomRight.Lat)
		return err
	}
	// Reordering the longitudes would turn a box meant to cross the
	// antimeridian into its complement; such boxes are not supported.
	if bb.TopLeft.Lon >= bb.BottomRight.Lon {
		err = fmt.Errorf("top_left.lon (%v) must be less than bottom_right.lon (%v); boxes crossing the antimeridian are not supported", bb.TopLeft.Lon, bb.BottomRight.Lon)
		return err
	}
	return nil
}

// validateGeoPolygon checks that the polygon has valid points.
func validateGeoPolygon(p *GeoPolygon) error {
	if len(p.Points) < 3 {
		err := fmt.Errorf("polygon requires at least 3 points, got %d", len(p.Points))
		return err
	}
	if len(p.Points) > 100 {
		err := fmt.Errorf("polygon exceeds maximum of 100 points, got %d", len(p.Points))
		return err
	}
	for i, pt := range p.Points {
		err := validateGeoPoint(pt.Lat, pt.Lon)
		if err != nil {
			err = fmt.Errorf("point[%d]: %w", i, err)
			return err
		}
	}
	return nil
}

// ValidateGeoValue checks value as the operand of a geo operator on field:
// a *GeoDistance's point and distance, a *GeoBoundingBox's corners, a
// *GeoPolygon's points, as the parser checks a request's. A tree built in
// code never met the parser, and a swapped corner or an out-of-range point
// would compile to a predicate that means something else, so whatever reads
// a tree checks its values again.
func ValidateGeoValue(field *FieldSchema, value any) error {
	var code = ECodeInvalidGeoCoords
	var err error
	switch v := value.(type) {
	case *GeoDistance:
		err = validateGeoPoint(v.Lat, v.Lon)
		if err == nil {
			code = ECodeInvalidDistance
			_, err = filterbase.ParseDistance(v.Distance)
		}
	case *GeoBoundingBox:
		err = validateGeoBoundingBox(v)
	case *GeoPolygon:
		code = ECodeInvalidGeoPolygon
		err = validateGeoPolygon(v)
	default:
		err = fmt.Errorf("unexpected geo value %s", gowalker.TypeText(reflect.TypeOf(value)))
	}
	if err != nil {
		err = quarryerr.NewError(code, err.Error(), quarryerr.WithField(field.ExternalName), quarryerr.WithCause(err))
		return err
	}
	return nil
}

// --- Value Parsing ---

// parseGeoValue decodes a raw JSON value into a typed geo struct and validates it.
// Returns the typed value (GeoDistance, GeoBoundingBox, or GeoPolygon) or an error.
func parseGeoValue(field *FieldSchema, op FilterOperator, value any) (any, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		err := filterbase.FieldError(ECodeInvalidGeoCoords, field.ExternalName, fmt.Sprintf("geo operator %s requires an object value", op))
		return nil, err
	}

	switch op {
	case OpNear:
		geoValue, err := parseGeoDistanceValue(field.ExternalName, obj)
		return geoValue, err
	case OpWithin:
		geoValue, err := parseGeoWithinValue(field.ExternalName, obj)
		return geoValue, err
	case OpIntersects:
		geoValue, err := parseGeoWithinValue(field.ExternalName, obj)
		return geoValue, err
	default:
		err := filterbase.FieldError(ECodeInvalidOperator, field.ExternalName, fmt.Sprintf("unknown geo operator %s", op))
		return nil, err
	}
}

func parseGeoDistanceValue(fieldName string, obj map[string]any) (*GeoDistance, error) {
	lat, ok := toFloat64(obj[filterbase.GeoMemberLat])
	if !ok {
		err := filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, "$near requires numeric 'lat'")
		return nil, err
	}
	lon, ok := toFloat64(obj[filterbase.GeoMemberLon])
	if !ok {
		err := filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, "$near requires numeric 'lon'")
		return nil, err
	}
	distStr, ok := obj[geoMemberDistance].(string)
	if !ok || distStr == "" {
		err := filterbase.FieldError(ECodeInvalidDistance, fieldName, "$near requires string 'distance' (e.g., \"5km\")")
		return nil, err
	}

	err := validateGeoPoint(lat, lon)
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, err.Error())
		return nil, err
	}
	_, err = filterbase.ParseDistance(distStr)
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidDistance, fieldName, err.Error())
		return nil, err
	}

	geoDistanceValue := &GeoDistance{Lat: lat, Lon: lon, Distance: distStr}
	return geoDistanceValue, nil
}

func parseGeoWithinValue(fieldName string, obj map[string]any) (any, error) {
	// Detect shape: bbox has "top_left"/"bottom_right", polygon has "points".
	_, hasTL := obj[geoMemberTopLeft]
	if hasTL {
		geoWithinValue, err := parseGeoBBoxValue(fieldName, obj)
		return geoWithinValue, err
	}
	_, hasPoints := obj[geoMemberPoints]
	if hasPoints {
		geoWithinValue, err := parseGeoPolygonValue(fieldName, obj)
		return geoWithinValue, err
	}
	err := filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, "$within requires 'top_left'/'bottom_right' (bbox) or 'points' (polygon)")
	return nil, err
}

func parseGeoBBoxValue(fieldName string, obj map[string]any) (*GeoBoundingBox, error) {
	tl, err := extractGeoPoint(obj[geoMemberTopLeft])
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, fmt.Sprintf("top_left: %v", err))
		return nil, err
	}
	br, err := extractGeoPoint(obj[geoMemberBottomRight])
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, fmt.Sprintf("bottom_right: %v", err))
		return nil, err
	}

	bb := &GeoBoundingBox{TopLeft: *tl, BottomRight: *br}
	err = validateGeoBoundingBox(bb)
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, err.Error())
		return nil, err
	}
	return bb, nil
}

func parseGeoPolygonValue(fieldName string, obj map[string]any) (*GeoPolygon, error) {
	arr, ok := obj[geoMemberPoints].([]any)
	if !ok {
		err := filterbase.FieldError(ECodeInvalidGeoPolygon, fieldName, "'points' must be an array")
		return nil, err
	}

	points := make([]GeoPoint, 0, len(arr))
	for i, item := range arr {
		pt, err := extractGeoPoint(item)
		if err != nil {
			err = filterbase.FieldError(ECodeInvalidGeoCoords, fieldName, fmt.Sprintf("points[%d]: %v", i, err))
			return nil, err
		}
		points = append(points, *pt)
	}

	poly := &GeoPolygon{Points: points}
	err := validateGeoPolygon(poly)
	if err != nil {
		err = filterbase.FieldError(ECodeInvalidGeoPolygon, fieldName, err.Error())
		return nil, err
	}
	return poly, nil
}

func extractGeoPoint(v any) (*GeoPoint, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		err := fmt.Errorf("expected object with lat/lon, got %s", gowalker.TypeText(reflect.TypeOf(v)))
		return nil, err
	}
	lat, ok := toFloat64(obj[filterbase.GeoMemberLat])
	if !ok {
		err := fmt.Errorf("missing or invalid 'lat'")
		return nil, err
	}
	lon, ok := toFloat64(obj[filterbase.GeoMemberLon])
	if !ok {
		err := fmt.Errorf("missing or invalid 'lon'")
		return nil, err
	}
	err := validateGeoPoint(lat, lon)
	if err != nil {
		return nil, err
	}
	geoPoint := &GeoPoint{Lat: lat, Lon: lon}
	return geoPoint, nil
}

func toFloat64(v any) (float64, bool) {
	if !corevalue.IsNumber(v) {
		return 0, false
	}
	f, err := corevalue.NormalizeFloat(v, reflect.Float64)
	ok := err == nil
	return f, ok
}

// --- Tag Parsing ---

// geoKeyRe is the JSONB member name a geo_lat or geo_lon tag may give: an
// identifier.
var geoKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// parseGeoTag reads the geo struct tags: geo (jsonb | geography | geometry),
// geo_srid (native geometry only) and geo_lat / geo_lon (`$.member` of a
// JSONB point). Invalid tags fail schema generation.
func parseGeoTag(tags *core.Tags) (*GeoFieldConfig, error) {
	cfg := &GeoFieldConfig{
		StorageType: GeoStorageType(tags.Geo),
		SRID:        filterbase.WGS84,
		LatKey:      filterbase.GeoMemberLat,
		LonKey:      filterbase.GeoMemberLon,
	}
	switch cfg.StorageType {
	case GeoStorageJSONB, GeoStorageGeography, GeoStorageGeometry:
	default:
		err := fmt.Errorf("geo storage %q: want jsonb, geography or geometry", cfg.StorageType)
		return nil, err
	}
	geoSRID := tags.GeoSRID
	if geoSRID != "" {
		n, err := strconv.Atoi(geoSRID)
		if err != nil || n <= 0 {
			err = fmt.Errorf("geo_srid %q: want a positive integer", geoSRID)
			return nil, err
		}
		if n != filterbase.WGS84 && cfg.StorageType != GeoStorageGeometry {
			err = fmt.Errorf("geo_srid %d: %s storage holds WGS 84 (4326) coordinates", n, cfg.StorageType)
			return nil, err
		}
		cfg.SRID = n
	}
	for _, k := range []struct {
		tag, value string
		dst        *string
	}{{"geo_lat", tags.GeoLat, &cfg.LatKey}, {"geo_lon", tags.GeoLon, &cfg.LonKey}} {
		tag := k.value
		if tag == "" {
			continue
		}
		if cfg.StorageType != GeoStorageJSONB {
			err := fmt.Errorf("%s applies to jsonb storage only", k.tag)
			return nil, err
		}
		key := strings.TrimPrefix(tag, "$.")
		if key == tag || !geoKeyRe.MatchString(key) {
			err := fmt.Errorf("%s %q: want $.member with an identifier member name", k.tag, tag)
			return nil, err
		}
		*k.dst = key
	}
	return cfg, nil
}

// polygonWKT renders a polygon as closed-ring WKT in lon/lat order.
func polygonWKT(p *GeoPolygon) string {
	var b strings.Builder
	b.WriteString("POLYGON((")
	for i := range len(p.Points) + 1 {
		pt := p.Points[i%len(p.Points)]
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.FormatFloat(pt.Lon, 'g', -1, 64))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatFloat(pt.Lat, 'g', -1, 64))
	}
	b.WriteString("))")
	wkt := b.String()
	return wkt
}

// IsGeo reports whether op is a geo-spatial operator: OpNear, OpWithin or
// OpIntersects. Only a geo field takes one, and its value is one
// ValidateGeoValue accepts.
func (op FilterOperator) IsGeo() bool {
	ok := op == OpNear || op == OpWithin || op == OpIntersects
	return ok
}
