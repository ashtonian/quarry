//go:build unit || integration

package quarrytest

import (
	"github.com/shopspring/decimal"

	"github.com/ashtonian/quarry/rowtype"
)

type CivilTask struct {
	ID    string        `json:"id" db:"id" quarry:"filter,sort"`
	DueOn *rowtype.Date `json:"due_on" db:"due_on" quarry:"filter,patch,sort"`
}

type LedgerLine struct {
	ID     string           `json:"id"     db:"id"     quarry:"filter,sort"`
	Amount decimal.Decimal  `json:"amount" db:"amount" quarry:"filter,patch,sort"`
	Fee    *decimal.Decimal `json:"fee"    db:"fee"    quarry:"filter,patch,sort"`
}

// NetworkEvent has a column of each value type with one canonical text.
type NetworkEvent struct {
	ID         string             `json:"id" db:"id" quarry:"filter,sort"`
	At         *rowtype.LocalTime `json:"at" db:"at" quarry:"filter,patch,sort,facet"`
	Retention  *rowtype.Interval  `json:"retention" db:"retention" quarry:"filter,patch"`
	ActorIP    *rowtype.Inet      `json:"actor_ip" db:"actor_ip" quarry:"filter,patch"`
	Network    *rowtype.CIDR      `json:"network" db:"network" quarry:"filter,patch"`
	Device     *rowtype.MACAddr   `json:"device" db:"device" quarry:"filter,patch,facet"`
	AllowedIPs []rowtype.Inet     `json:"allowed_ips" db:"allowed_ips" quarry:"filter,patch"`
	Spans      []rowtype.Interval `json:"spans" db:"spans" quarry:"filter,patch"`
}
