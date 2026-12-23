//go:build unit

package rowtype_test

import (
	"fmt"

	"github.com/ashtonian/quarry/rowtype"
)

// Each type's parser reads the forms its SQL type reads and returns the one
// canonical text, which JSON, SQL parameters and cursors use.
func Example() {
	date, err := rowtype.ParseDate("2026-03-01")
	fmt.Println(date, err)

	opens, err := rowtype.ParseLocalTime("09:30:00.250000")
	fmt.Println(opens, err)

	notice, err := rowtype.ParseInterval("P14M3DT90M")
	fmt.Println(notice, notice.Months, notice.Days, notice.Microseconds, err)

	host, err := rowtype.ParseInet("192.168.0.5/24")
	fmt.Println(host, err)

	network, err := rowtype.ParseCIDR("2001:db8::/32")
	fmt.Println(network, err)

	_, err = rowtype.ParseCIDR("192.168.0.5/24")
	fmt.Println(err)

	hardware, err := rowtype.ParseMACAddr("08-00-2B-01-02-03")
	fmt.Println(hardware, err)
	// Output:
	// 2026-03-01 <nil>
	// 09:30:00.25 <nil>
	// P1Y2M3DT1H30M 14 3 5400000000 <nil>
	// 192.168.0.5/24 <nil>
	// 2001:db8::/32 <nil>
	// invalid cidr "192.168.0.5/24": 192.168.0.5/24 has bits set to the right of the mask; the network is 192.168.0.0/24
	// 08:00:2b:01:02:03 <nil>
}
