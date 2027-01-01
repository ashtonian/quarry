//go:build integration

package reads

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtertest"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/geo"
)

// The cases holding internal/geo's measures to PostGIS's.

// Distance is what PostGIS measures between geography points, and ST_DWithin
// decides a radius as Distance <= radius does, a hair either side of it.
func distanceMatchesPostGIS(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, pg kit.SQLBackend) {
		db := pg.DB(t)
		rng := rand.New(rand.NewPCG(211, 219))
		var a, b []geo.Point
		add := func(p, q geo.Point) { a, b = append(a, p), append(b, q) }
		for range 2000 {
			add(geo.Point{Lat: rng.Float64()*180 - 90, Lon: rng.Float64()*360 - 180},
				geo.Point{Lat: rng.Float64()*180 - 90, Lon: rng.Float64()*360 - 180})
		}
		for range 200 { // nearly antipodal: the astroid start and Newton's method
			p := geo.Point{Lat: rng.Float64()*180 - 90, Lon: rng.Float64()*360 - 180}
			add(p, geo.Point{Lat: -p.Lat + rng.NormFloat64()*0.01, Lon: math.Remainder(p.Lon+180+rng.NormFloat64()*0.5, 360)})
		}
		for range 200 { // short lines, a few meters to a few kilometers
			p := geo.Point{Lat: rng.Float64()*178 - 89, Lon: rng.Float64()*360 - 180}
			add(p, geo.Point{Lat: p.Lat + rng.NormFloat64()*0.01, Lon: p.Lon + rng.NormFloat64()*0.01})
		}
		for _, pq := range [][2]geo.Point{
			{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 0}},
			{{Lat: 0, Lon: 0}, {Lat: 1, Lon: 0}},
			{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 1}},
			{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 180}},
			{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 179.5}},
			{{Lat: 90, Lon: 0}, {Lat: -90, Lon: 0}},
			{{Lat: 90, Lon: 0}, {Lat: 89, Lon: 123}},
			{{Lat: -10, Lon: 170}, {Lat: -10, Lon: -175}},
			{{Lat: 10, Lon: 10}, {Lat: 10.0000001, Lon: 10}},
		} {
			add(pq[0], pq[1])
		}

		want := dbtest.QueryRows[float64](t, db, `
			SELECT ST_Distance(ST_SetSRID(ST_MakePoint(lon1, lat1), 4326)::geography,
			                   ST_SetSRID(ST_MakePoint(lon2, lat2), 4326)::geography)
			FROM unnest($1::float8[], $2::float8[], $3::float8[], $4::float8[]) WITH ORDINALITY AS t(lat1, lon1, lat2, lon2, i)
			ORDER BY i`, lats(a), lons(a), lats(b), lons(b))
		require.Len(t, want, len(a))

		// Each pair twice, with a radius just inside and just outside its
		// distance.
		var pa, pb []geo.Point
		var radius []float64
		for i := range a {
			got := geo.Distance(a[i], b[i])
			assert.InDelta(t, want[i], got, 1e-6, "%v → %v", a[i], b[i])
			pa, pb = append(pa, a[i], a[i]), append(pb, b[i], b[i])
			radius = append(radius, got*(1-1e-9)-1e-9, got*(1+1e-9)+1e-9)
		}
		within := dbtest.QueryRows[bool](t, db, `
			SELECT ST_DWithin(ST_SetSRID(ST_MakePoint(lon1, lat1), 4326)::geography,
			                  ST_SetSRID(ST_MakePoint(lon2, lat2), 4326)::geography, r)
			FROM unnest($1::float8[], $2::float8[], $3::float8[], $4::float8[], $5::float8[]) WITH ORDINALITY AS t(lat1, lon1, lat2, lon2, r, i)
			ORDER BY i`, lats(pa), lons(pa), lats(pb), lons(pb), radius)
		require.Len(t, within, len(pa))
		for i := range pa {
			assert.Equal(t, geo.Distance(pa[i], pb[i]) <= radius[i], within[i], "%v → %v within %v", pa[i], pb[i], radius[i])
		}
	}, kit.OnPostGIS())
}

// CoveredBy is ST_CoveredBy, and ST_Intersects, of a point by a polygon:
// inside, outside, at vertices and at the midpoints of edges.
func coveredByMatchesPostGIS(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, pg kit.SQLBackend) {
		db := pg.DB(t)
		rng := rand.New(rand.NewPCG(220, 211))
		var wkbs [][]byte
		var rings [][]geo.Point
		var points []geo.Point
		var polygon []int
		for i := range 300 {
			ring := randomRing(rng, 3+rng.IntN(8), i%2 == 0)
			rings = append(rings, ring)
			wkbs = append(wkbs, geo.AppendPolygonWKB(nil, ring))
			probe := func(p geo.Point) { points, polygon = append(points, p), append(polygon, i+1) }
			for j, v := range ring {
				w := ring[(j+1)%len(ring)]
				probe(v)
				probe(geo.Point{Lat: (v.Lat + w.Lat) / 2, Lon: (v.Lon + w.Lon) / 2})
			}
			for range 10 {
				probe(geo.Point{Lat: rng.Float64()*24 - 12, Lon: rng.Float64()*24 - 12})
			}
		}

		want := dbtest.QueryRows[[]any](t, db, `
			SELECT ST_CoveredBy(pt, poly), ST_Intersects(pt, poly)
			FROM unnest($1::float8[], $2::float8[], $3::int[]) WITH ORDINALITY AS t(lat, lon, p, i),
			     LATERAL (SELECT ST_SetSRID(ST_MakePoint(lon, lat), 4326) AS pt,
			                     ST_SetSRID(ST_GeomFromWKB(($4::bytea[])[p]), 4326) AS poly) g
			ORDER BY i`, lats(points), lons(points), polygon, wkbs)
		require.Len(t, want, len(points))
		for i, p := range points {
			ring := rings[polygon[i]-1]
			got := geo.CoveredBy(p, ring)
			assert.Equal(t, want[i][0], got, "ST_CoveredBy(%v, %v)", p, ring)
			assert.Equal(t, want[i][1], got, "ST_Intersects(%v, %v)", p, ring)
		}
	}, kit.OnPostGIS())
}

// The same, in the shape a production plan has: one polygon bound once for
// every row of the statement, where PostGIS may decide the points through
// its cached, prepared polygon rather than one built per row.
func coveredByMatchesPostGISConstantPolygon(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, pg kit.SQLBackend) {
		db := pg.DB(t)
		rng := rand.New(rand.NewPCG(276, 10))
		for i := range 40 {
			ring := randomRing(rng, 3+rng.IntN(8), i%2 == 0)
			var points []geo.Point
			for j, v := range ring {
				w := ring[(j+1)%len(ring)]
				points = append(points, v, geo.Point{Lat: (v.Lat + w.Lat) / 2, Lon: (v.Lon + w.Lon) / 2})
			}
			for range 200 {
				points = append(points, geo.Point{Lat: rng.Float64()*24 - 12, Lon: rng.Float64()*24 - 12})
			}
			coveredBy := dbtest.QueryRows[bool](t, db, `
				SELECT ST_CoveredBy(ST_SetSRID(ST_MakePoint(lon, lat), 4326), ST_SetSRID(ST_GeomFromWKB($3::bytea), 4326))
				FROM unnest($1::float8[], $2::float8[]) WITH ORDINALITY AS t(lat, lon, i)
				ORDER BY i`, lats(points), lons(points), geo.AppendPolygonWKB(nil, ring))
			intersects := dbtest.QueryRows[bool](t, db, `
				SELECT ST_Intersects(ST_SetSRID(ST_MakePoint(lon, lat), 4326), ST_SetSRID(ST_GeomFromWKB($3::bytea), 4326))
				FROM unnest($1::float8[], $2::float8[]) WITH ORDINALITY AS t(lat, lon, i)
				ORDER BY i`, lats(points), lons(points), geo.AppendPolygonWKB(nil, ring))
			require.Len(t, coveredBy, len(points))
			require.Len(t, intersects, len(points))
			for k, p := range points {
				got := geo.CoveredBy(p, ring)
				assert.Equal(t, coveredBy[k], got, "ST_CoveredBy(%v, %v)", p, ring)
				assert.Equal(t, intersects[k], got, "ST_Intersects(%v, %v)", p, ring)
			}
		}
	}, kit.OnPostGIS())
}

// CockroachDB decides `$near`, `$within` and `$intersects` on a JSONB point
// as internal/geo does, which is what Evaluate and SQLite decide and what
// PostGIS measures (the cases above): random points against random
// polygons, their vertices and the midpoints of their edges, boxes whose
// edges hold points, and radii a hair either side of a point's distance,
// with latitudes beyond the poles and longitudes past the antimeridian.
func geoFiltersCockroachDecidesAsGo(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		schema, err := filtertest.GeoSchema()
		require.NoError(t, err)
		rng := rand.New(rand.NewPCG(394, 26))

		var points []geo.Point
		var rings [][]geo.Point
		for i := range 40 {
			ring := randomRing(rng, 3+rng.IntN(8), i%2 == 0)
			rings = append(rings, ring)
			for j, v := range ring {
				w := ring[(j+1)%len(ring)]
				points = append(points, v, geo.Point{Lat: (v.Lat + w.Lat) / 2, Lon: (v.Lon + w.Lon) / 2})
			}
		}
		for range 400 {
			points = append(points, geo.Point{Lat: rng.Float64()*24 - 12, Lon: rng.Float64()*24 - 12})
		}
		for range 200 {
			points = append(points, geo.Point{Lat: rng.Float64()*800 - 400, Lon: rng.Float64()*1080 - 540})
		}
		records := make([]filtertest.GeoRecord, len(points))
		for i, p := range points {
			loc, err := json.Marshal(map[string]float64{"lat": p.Lat, "lon": p.Lon})
			require.NoError(t, err)
			records[i] = filtertest.GeoRecord{ID: strconv.Itoa(i), Loc: loc}
		}
		table := kit.SchemaTable(schema)
		b.Load(t, db, table, kit.RecordRows(t, table, records))
		selected := b.FilterIDs(t, db, schema)
		decides := func(t *testing.T, query string, holds func(geo.Point) bool) {
			t.Helper()
			ast, err := filter.NewFilterParser(schema, nil).Parse(query)
			require.NoError(t, err, query)
			got, err := selected(t, filter.NewParsedFilter(ast))
			require.NoError(t, err, query)
			var want []string
			for i, p := range points {
				if holds(p) {
					want = append(want, strconv.Itoa(i))
				}
			}
			assert.ElementsMatch(t, want, got, query)
		}
		shape := func(ring []geo.Point) string {
			vertices := make([]map[string]float64, len(ring))
			for i, v := range ring {
				vertices[i] = map[string]float64{"lat": v.Lat, "lon": v.Lon}
			}
			text, err := json.Marshal(map[string]any{"points": vertices})
			require.NoError(t, err)
			shape := string(text)
			return shape
		}

		for i, ring := range rings {
			op := "$within"
			if i%2 == 1 {
				op = "$intersects"
			}
			decides(t, `{"loc":{"`+op+`":`+shape(ring)+`}}`, func(p geo.Point) bool {
				holds := geo.CoveredBy(p, ring)
				return holds
			})
		}
		for _, box := range []geo.Box{{South: -5, North: 5, West: -5, East: 5}, {South: rings[0][0].Lat, North: 10, West: rings[0][1].Lon, East: 11.5}} {
			if box.South > box.North {
				box.South, box.North = box.North, box.South
			}
			if box.West > box.East {
				box.West, box.East = box.East, box.West
			}
			query := fmt.Sprintf(`{"loc":{"$within":{"top_left":{"lat":%v,"lon":%v},"bottom_right":{"lat":%v,"lon":%v}}}}`, box.North, box.West, box.South, box.East)
			decides(t, query, box.Covers)
		}
		for range 30 {
			center := geo.Point{Lat: rng.Float64()*180 - 90, Lon: rng.Float64()*360 - 180}
			d := geo.Distance(geo.Geodetic(points[rng.IntN(len(points))]), center)
			for _, radius := range []float64{d * (1 - 1e-9), d * (1 + 1e-9)} {
				query := fmt.Sprintf(`{"loc":{"$near":{"lat":%v,"lon":%v,"distance":"%sm"}}}`, center.Lat, center.Lon, strconv.FormatFloat(radius, 'f', -1, 64))
				decides(t, query, func(p geo.Point) bool {
					holds := geo.Near(p, center, radius)
					return holds
				})
			}
		}
	})
}

// storedMembers are a stored point's latitude as JSON, in every form a
// reader tells apart: what float8 reads, what it refuses, and a value a
// hair either side of what it holds.
func storedMembers() []string {
	// Halfway between the largest float64 and 2^1024, which rounds up.
	halfway := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 1024), new(big.Int).Lsh(big.NewInt(1), 970))
	overflows := halfway.String()
	largest := new(big.Int).Sub(halfway, big.NewInt(1)).String()
	members := []string{
		`10`, `1e1`, `"10"`, `" 10 "`, `"\t10\n"`, `"+10"`, `"10."`, `"00010"`, `"1E1"`, `"100e-1"`, `"0.0001e5"`, `0`, `-0`, `"-0"`, `".5"`,
		`"0xa"`, `"0XA"`, `"0xa.0"`, `"0x.ap4"`, `"0x1.4p3"`, `"0x1.4P+3"`, `"0x0p99999999999"`,
		`"0e99999999999"`, `"0.000e-99999999999"`, `"1e000000000000000000001"`,
		`"NaN"`, `" nan "`, `"-nan"`, `"nan(1)"`, `"inf"`, `"-Infinity"`, `"+INF"`,
		`null`, `true`, `{}`, `{"lat":1}`, `[10]`, `[]`,
		`""`, `" "`, `"north"`, `"1_0"`, `"10 x"`, `"1 0"`, `"1e"`, `"1e+"`, `"e1"`, `"."`, `"-"`, `"+-1"`, `"1.0.0"`, `"1,0"`,
		`"0x"`, `"0x."`, `"0x-1"`, `"0x1p"`, `"0xg"`, `"nan("`, `"nan(1"`, `"nan(-1)"`, `"infinit"`, `"\u00a010"`, `"\u0661"`, `"\u0130nf"`, `"10\n\n10"`,
		`1e400`, `-1e400`, `"1e400"`, `"-1e400"`, `"1e999999"`, `"1e99999999999"`, `"1e-400"`, `1e-400`, `"1e-99999999999"`, `"4.9e-324"`, `"2e-324"`, `"1e-320"`,
		`"1.7976931348623157e308"`, `"1.7976931348623158e308"`, `"1.7976931348623159e308"`, `"0.00017976931348623159e312"`, `"17976931348623158e292"`,
		`"` + largest + `"`, `"` + overflows + `"`, `"` + overflows + `.0"`, `"` + largest + `.99"`, `"00` + overflows + `"`,
		`"0x1p1023"`, `"0x1p1024"`, `"0x1P99999"`, `"0x1p-1074"`, `"0x1p-2000"`,
		`"0x1.fffffffffffff7p1023"`, `"0x1.fffffffffffff8p1023"`, `"0x3.fffffffffffffp1022"`, `"0x7.ffffffffffffep1021"`, `"0x7.ffffffffffffdp1021"`, `"0xf.ffffffffffffcp1020"`, `"0xf.ffffffffffffbp1020"`,
	}
	return members
}

// A geo filter reads any stored member as geo.Coordinate does: as a
// coordinate, or as none, so its point is NULL and the filter unknown. No
// member fails the query, which would take every other row's answer with it.
func geoFiltersReadAnyStoredMember(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		schema, err := filtertest.GeoSchema()
		require.NoError(t, err)
		members := storedMembers()
		var records []filtertest.GeoRecord
		for i, member := range members {
			records = append(records,
				filtertest.GeoRecord{ID: fmt.Sprintf("lat %d", i), Loc: json.RawMessage(`{"lat":` + member + `,"lon":10}`)},
				filtertest.GeoRecord{ID: fmt.Sprintf("lon %d", i), Loc: json.RawMessage(`{"lat":10,"lon":` + member + `}`)})
		}
		table := kit.SchemaTable(schema)
		b.Load(t, db, table, kit.RecordRows(t, table, records))
		selected := b.FilterIDs(t, db, schema)

		center := geo.Point{Lat: 10, Lon: 10}
		box := geo.Box{South: 5, North: 15, West: 5, East: 15}
		ring := []geo.Point{{Lat: 5, Lon: 5}, {Lat: 15, Lon: 5}, {Lat: 15, Lon: 15}, {Lat: 5, Lon: 15}}
		tests := []struct {
			name, filter string
			holds        func(geo.Point) bool
		}{
			{"near", `{"loc":{"$near":{"lat":10,"lon":10,"distance":"1km"}}}`, func(p geo.Point) bool {
				near := geo.Near(p, center, 1000)
				return near
			}},
			{"box", `{"loc":{"$within":{"top_left":{"lat":15,"lon":5},"bottom_right":{"lat":5,"lon":15}}}}`, box.Covers},
			{"polygon", `{"loc":{"$intersects":{"points":[{"lat":5,"lon":5},{"lat":15,"lon":5},{"lat":15,"lon":15},{"lat":5,"lon":15}]}}}`, func(p geo.Point) bool {
				covered := geo.CoveredBy(p, ring)
				return covered
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var holding, excluded []string
				for _, r := range records {
					p, known, err := geo.ReadPointJSON(r.Loc, "lat", "lon")
					require.NoError(t, err)
					switch {
					case !known:
					case tt.holds(p):
						holding = append(holding, r.ID+" "+string(r.Loc))
					default:
						excluded = append(excluded, r.ID+" "+string(r.Loc))
					}
				}
				stored := make(map[string]string, len(records))
				for _, r := range records {
					stored[r.ID] = r.ID + " " + string(r.Loc)
				}
				matches := func(query string) []string {
					ast, err := filter.NewFilterParser(schema, nil).Parse(query)
					require.NoError(t, err)
					ids, err := selected(t, filter.NewParsedFilter(ast))
					require.NoError(t, err)
					got := make([]string, len(ids))
					for i, id := range ids {
						got[i] = stored[id]
					}
					return got
				}
				assert.ElementsMatch(t, holding, matches(tt.filter))
				assert.ElementsMatch(t, excluded, matches(`{"$not":`+tt.filter+`}`))
			})
		}
	}, kit.OnPostGIS())
}

// randomRing is a simple polygon of n vertices around the origin, in angle
// order, on a grid of eighths when grid is set; others are concave.
func randomRing(rng *rand.Rand, n int, grid bool) []geo.Point {
	ring := make([]geo.Point, n)
	for i := range n {
		angle := 2 * math.Pi * (float64(i) + rng.Float64()*0.8) / float64(n)
		r := 2 + rng.Float64()*8
		p := geo.Point{Lat: r * math.Sin(angle), Lon: r * math.Cos(angle)}
		if grid {
			p = geo.Point{Lat: math.Round(p.Lat*8) / 8, Lon: math.Round(p.Lon*8) / 8}
		}
		ring[i] = p
	}
	return ring
}

func lats(ps []geo.Point) []float64 {
	out := make([]float64, len(ps))
	for i, p := range ps {
		out[i] = p.Lat
	}
	return out
}

func lons(ps []geo.Point) []float64 {
	out := make([]float64, len(ps))
	for i, p := range ps {
		out[i] = p.Lon
	}
	return out
}
