package filtersql

import (
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/filter"
)

// polygonWKT renders a polygon as closed-ring WKT in lon/lat order.
func polygonWKT(p *filter.GeoPolygon) string {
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
