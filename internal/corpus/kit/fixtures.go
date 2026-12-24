//go:build integration

package kit

import (
	"time"

	"github.com/ashtonian/quarry/rowtype"
)

// StampedStart is the instant the UpdatedAt cases start their clocks at.
func StampedStart() time.Time {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	return start
}

func NetworkEventTable() SQLTable {
	table := SQLTable{Name: "network_events", Key: []string{"id"}, Columns: []SQLColumn{
		Column[string]("id"), Column[rowtype.LocalTime]("at"), Column[rowtype.Interval]("retention"), Column[rowtype.Inet]("actor_ip"),
		Column[rowtype.CIDR]("network"), Column[rowtype.MACAddr]("device"), Column[[]rowtype.Inet]("allowed_ips"), Column[[]rowtype.Interval]("spans"),
	}}
	return table
}
