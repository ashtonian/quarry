//go:build unit

package rowtype_test

import (
	"database/sql/driver"
	"encoding/json"
	"math"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/ashtonian/quarry/rowtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// textValue is the codec surface every value type shares.
type textValue interface {
	MarshalText() ([]byte, error)
	MarshalJSON() ([]byte, error)
	Value() (driver.Value, error)
}

// assertCanonical checks that v writes canonical as text, JSON and a SQL
// parameter.
func assertCanonical(t *testing.T, v textValue, canonical string) {
	t.Helper()
	text, err := v.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, canonical, string(text))
	encoded, err := v.MarshalJSON()
	require.NoError(t, err)
	assert.JSONEq(t, `"`+canonical+`"`, string(encoded))
	value, err := v.Value()
	require.NoError(t, err)
	assert.Equal(t, canonical, value)
}

func TestLocalTime(t *testing.T) {
	for _, tt := range []struct{ in, canonical string }{
		{"00:00:00", "00:00:00"},
		{"23:59:59", "23:59:59"},
		{"10:30:00.5", "10:30:00.5"},
		{"10:30:00.500", "10:30:00.5"},
		{"10:30:00.000000", "10:30:00"},
		{"10:30:00.123456", "10:30:00.123456"},
		{"10:30:00.123456000", "10:30:00.123456"},
	} {
		t.Run(tt.in, func(t *testing.T) {
			parsed, err := rowtype.ParseLocalTime(tt.in)
			require.NoError(t, err)
			assert.Equal(t, rowtype.LocalTime(tt.canonical), parsed)
			assertCanonical(t, rowtype.LocalTime(tt.in), tt.canonical)
			var decoded rowtype.LocalTime
			require.NoError(t, json.Unmarshal([]byte(`"`+tt.in+`"`), &decoded))
			assert.Equal(t, parsed, decoded)
			var scanned rowtype.LocalTime
			require.NoError(t, scanned.Scan([]byte(tt.in)))
			assert.Equal(t, parsed, scanned)
		})
	}
	for _, invalid := range []string{"", "24:00:00", "23:59:60", "10:60:00", "1:30:00", "10:30", "10:30:00Z",
		"10:30:00+02:00", "10:30:00.", "10:30:00.1234567", "10:30:00.1234567890", "T10:30:00", " 10:30:00", "10:30:00.-1"} {
		_, err := rowtype.ParseLocalTime(invalid)
		require.Error(t, err, invalid)
	}
	var missing rowtype.LocalTime
	require.Error(t, json.Unmarshal([]byte(`null`), &missing))
	_, err := missing.Value()
	require.Error(t, err, "the zero LocalTime is invalid")

	var fromDriver rowtype.LocalTime
	require.NoError(t, fromDriver.Scan(time.Date(0, 1, 1, 10, 30, 0, 500_000_000, time.FixedZone("x", 3600))))
	assert.Equal(t, rowtype.LocalTime("10:30:00.5"), fromDriver, "the clock as written, not converted")
	assert.Error(t, fromDriver.Scan(time.Date(0, 1, 1, 10, 30, 0, 1, time.UTC)), "nanoseconds have no TIME value")
}

// TestLocalTimeTextOrder checks that canonical text order is time order,
// which SQLite's TEXT comparison and keyset cursors rely on.
func TestLocalTimeTextOrder(t *testing.T) {
	ordered := []string{"00:00:00", "09:59:59.999999", "10:00:00", "10:00:00.000001", "10:00:00.05", "10:00:00.5", "10:00:01", "23:59:59.999999"}
	assert.True(t, slices.IsSorted(ordered))
	for _, text := range ordered {
		parsed, err := rowtype.ParseLocalTime(text)
		require.NoError(t, err)
		assert.Equal(t, text, string(parsed))
	}
}

func TestInterval(t *testing.T) {
	const second = int64(time.Second / time.Microsecond)
	// The canonical texts are PostgreSQL 19's under IntervalStyle iso_8601
	// for the same field values.
	for _, tt := range []struct {
		value     rowtype.Interval
		canonical string
	}{
		{rowtype.Interval{}, "PT0S"},
		{rowtype.Interval{Months: 14, Days: 3, Microseconds: 4*3600*second + 5*60*second + 6*second + 500_000}, "P1Y2M3DT4H5M6.5S"},
		{rowtype.Interval{Days: -1}, "P-1D"},
		{rowtype.Interval{Microseconds: -(4*3600*second + 5*60*second + 6*second)}, "PT-4H-5M-6S"},
		{rowtype.Interval{Microseconds: 36 * 3600 * second}, "PT36H"},
		{rowtype.Interval{Months: -14}, "P-1Y-2M"},
		{rowtype.Interval{Days: 1, Microseconds: -3600 * second}, "P1DT-1H"},
		{rowtype.Interval{Microseconds: -500_000}, "PT-0.5S"},
		{rowtype.Interval{Months: -1, Days: 1}, "P-1M1D"},
		{rowtype.Interval{Months: 1, Days: -30}, "P1M-30D"},
		{rowtype.Interval{Microseconds: 1}, "PT0.000001S"},
		{rowtype.Interval{Microseconds: 100*3600*second + 59*60*second + 59*second + 999_999}, "PT100H59M59.999999S"},
		{rowtype.Interval{Months: math.MinInt32 + 1, Days: math.MinInt32 + 1, Microseconds: math.MinInt64 + 1}, "P-178956970Y-7M-2147483647DT-2562047788H-54.775807S"},
	} {
		t.Run(tt.canonical, func(t *testing.T) {
			assert.Equal(t, tt.canonical, tt.value.String())
			assertCanonical(t, tt.value, tt.canonical)
			parsed, err := rowtype.ParseInterval(tt.canonical)
			require.NoError(t, err)
			assert.Equal(t, tt.value, parsed)
			var decoded rowtype.Interval
			require.NoError(t, json.Unmarshal([]byte(`"`+tt.canonical+`"`), &decoded))
			assert.Equal(t, tt.value, decoded)
		})
	}
	for _, tt := range []struct{ in, canonical string }{
		{"P1Y2M3W4DT5H6M7.5S", "P1Y2M25DT5H6M7.5S"},
		{"P14M", "P1Y2M"},
		{"PT90M", "PT1H30M"},
		{"PT100000S", "PT27H46M40S"},
		{"PT0.500000000S", "PT0.5S"},
		{"P0D", "PT0S"},
		{"PT-0S", "PT0S"},
		{"P2W", "P14D"},
	} {
		parsed, err := rowtype.ParseInterval(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.canonical, parsed.String(), tt.in)
	}
	for _, invalid := range []string{"", "P", "PT", "P1DT", "1D", "-P1D", "P+1D", "p1d", "P1.5D", "PT1.5H", "P1D2Y", "P1Y1Y",
		"P1H", "PT1D", "PT0.0000001S", "PT1.S", "P0001-02-03T04:05:06", "P2147483648D", "P178956971Y",
		"PT9223372036854775807S", "P178956970Y7M2147483647DT2562047788H54.775807S", "infinity"} {
		_, err := rowtype.ParseInterval(invalid)
		require.Error(t, err, invalid)
	}
	_, err := rowtype.Interval{Months: math.MaxInt32, Days: math.MaxInt32, Microseconds: math.MaxInt64}.Value()
	require.Error(t, err, "PostgreSQL would read the reserved fields back as infinity")
	var missing rowtype.Interval
	assert.Error(t, json.Unmarshal([]byte(`null`), &missing))
}

// TestIntervalScan reads the texts drivers return for a PostgreSQL interval.
func TestIntervalScan(t *testing.T) {
	const second = int64(time.Second / time.Microsecond)
	for _, tt := range []struct {
		in   string
		want rowtype.Interval
	}{
		{"P1Y2M3DT4H5M6.5S", rowtype.Interval{Months: 14, Days: 3, Microseconds: 4*3600*second + 5*60*second + 6*second + 500_000}},
		// IntervalStyle postgres, the server's default.
		{"1 year 2 mons 3 days 04:05:06.5", rowtype.Interval{Months: 14, Days: 3, Microseconds: 4*3600*second + 5*60*second + 6*second + 500_000}},
		{"-1 days +02:00:00", rowtype.Interval{Days: -1, Microseconds: 2 * 3600 * second}},
		{"1 mon -30 days", rowtype.Interval{Months: 1, Days: -30}},
		{"-00:00:00.5", rowtype.Interval{Microseconds: -500_000}},
		{"00:00:00", rowtype.Interval{}},
		{"36:00:00", rowtype.Interval{Microseconds: 36 * 3600 * second}},
		{"-1 years -2 mons", rowtype.Interval{Months: -14}},
		// pgx's text.
		{"14 mon 3 day 04:05:06.500000", rowtype.Interval{Months: 14, Days: 3, Microseconds: 4*3600*second + 5*60*second + 6*second + 500_000}},
		{"-1 day -02:00:00", rowtype.Interval{Days: -1, Microseconds: -2 * 3600 * second}},
		// IntervalStyle sql_standard, whose leading sign holds for every field
		// but where each has its own.
		{"0", rowtype.Interval{}},
		{"1-2", rowtype.Interval{Months: 14}},
		{"-1-2", rowtype.Interval{Months: -14}},
		{"-0-2", rowtype.Interval{Months: -2}},
		{"3 4:05:06.5", rowtype.Interval{Days: 3, Microseconds: 4*3600*second + 5*60*second + 6*second + 500_000}},
		{"-3 4:05:06.5", rowtype.Interval{Days: -3, Microseconds: -(4*3600*second + 5*60*second + 6*second + 500_000)}},
		{"-4:05:06", rowtype.Interval{Microseconds: -(4*3600*second + 5*60*second + 6*second)}},
		{"+1-2 -3 +4:05:06.007", rowtype.Interval{Months: 14, Days: -3, Microseconds: 4*3600*second + 5*60*second + 6*second + 7_000}},
		{"+0-0 -1 +2:00:00", rowtype.Interval{Days: -1, Microseconds: 2 * 3600 * second}},
		{"-1 +2:00:00", rowtype.Interval{Days: -1, Microseconds: 2 * 3600 * second}}, // CockroachDB's
		{"+1 -2:00:00", rowtype.Interval{Days: 1, Microseconds: -2 * 3600 * second}},
		// IntervalStyle postgres_verbose, whose "ago" turns every sign.
		{"@ 0", rowtype.Interval{}},
		{"@ 1 mon", rowtype.Interval{Months: 1}},
		{"@ 1 year 2 mons ago", rowtype.Interval{Months: -14}},
		{"@ 1 year 2 mons -3 days 4 hours 5 mins 6.007 secs", rowtype.Interval{Months: 14, Days: -3, Microseconds: 4*3600*second + 5*60*second + 6*second + 7_000}},
		{"@ 1 day -2 hours ago", rowtype.Interval{Days: -1, Microseconds: 2 * 3600 * second}},
		{"@ 1 sec ago", rowtype.Interval{Microseconds: -second}},
		{"@ 2562047788 hours 54.775808 secs ago", rowtype.Interval{Microseconds: math.MinInt64}},
	} {
		var scanned rowtype.Interval
		require.NoError(t, scanned.Scan(tt.in), tt.in)
		assert.Equal(t, tt.want, scanned, tt.in)
	}
	for _, invalid := range []any{"infinity", "-infinity", "1-2 3 4:05:06", "1 mon 1 mon", "1 week", "1 day 25:61:00", "", 42,
		"1", "1-", "-", "@", "@ ", "1 mon ago", "--4:05:06", "4:05:60", "4:05:06.", "4:05", "1-2 4:05:06", "@ 2562047789 hours"} {
		var scanned rowtype.Interval
		assert.Error(t, scanned.Scan(invalid), invalid)
	}
}

func TestInet(t *testing.T) {
	for _, tt := range []struct{ in, canonical string }{
		{"192.168.0.5", "192.168.0.5"},
		{"192.168.0.5/32", "192.168.0.5"},
		{"192.168.0.5/24", "192.168.0.5/24"},
		{"10.0.0.0/8", "10.0.0.0/8"},
		{"2001:0DB8:0000:0000:0000:0000:0000:0001", "2001:db8::1"},
		{"2001:db8::1/128", "2001:db8::1"},
		{"2001:db8::1/64", "2001:db8::1/64"},
		{"::ffff:1.2.3.4", "::ffff:1.2.3.4"},
		{"2001:db8:0:1:1:1:1:1", "2001:db8:0:1:1:1:1:1"},
		{"::0.2.0.3", "::2:3"}, // PostgreSQL's abbrev() of an IPv4-compatible address
	} {
		t.Run(tt.in, func(t *testing.T) {
			parsed, err := rowtype.ParseInet(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.canonical, parsed.String())
			assertCanonical(t, parsed, tt.canonical)
			var scanned rowtype.Inet
			require.NoError(t, scanned.Scan(tt.in))
			assert.Equal(t, parsed, scanned)
		})
	}
	host, err := rowtype.ParseInet("192.168.0.5")
	require.NoError(t, err)
	network, err := rowtype.ParseInet("192.168.0.5/24")
	require.NoError(t, err)
	assert.NotEqual(t, host, network, "the prefix length is part of the value, as in PostgreSQL")
	assert.Equal(t, netip.MustParseAddr("192.168.0.5"), network.Addr())

	for _, invalid := range []string{"", "not-an-ip", "fe80::1%eth0", "192.168.0.256", "192.168.000.5", "192.168.0.5/33", "2001:db8::/129", "10/8"} {
		_, err := rowtype.ParseInet(invalid)
		require.Error(t, err, invalid)
	}
	_, err = rowtype.InetFromAddr(netip.MustParseAddr("fe80::1%eth0"))
	require.Error(t, err)
	_, err = rowtype.Inet{}.Value()
	assert.Error(t, err, "the zero Inet is invalid")
}

func TestCIDR(t *testing.T) {
	for _, tt := range []struct{ in, canonical string }{
		{"10.0.0.0/8", "10.0.0.0/8"},
		{"192.168.0.5/32", "192.168.0.5/32"},
		{"2001:DB8::/32", "2001:db8::/32"},
		{"0.0.0.0/0", "0.0.0.0/0"},
	} {
		parsed, err := rowtype.ParseCIDR(tt.in)
		require.NoError(t, err, tt.in)
		assertCanonical(t, parsed, tt.canonical)
	}
	for _, invalid := range []string{"10.0.0.1/8", "10.0.0.0", "2001:db8::1/32", "not/8", ""} {
		_, err := rowtype.ParseCIDR(invalid)
		require.Error(t, err, invalid)
	}
	_, err := rowtype.CIDRFromPrefix(netip.MustParsePrefix("10.1.0.0/8"))
	assert.Error(t, err)
}

func TestMACAddr(t *testing.T) {
	for _, in := range []string{"08:00:2b:01:02:03", "08:00:2B:01:02:03", "08-00-2b-01-02-03", "0800.2b01.0203", "08002b010203"} {
		parsed, err := rowtype.ParseMACAddr(in)
		require.NoError(t, err, in)
		assert.Equal(t, rowtype.MACAddr("08:00:2b:01:02:03"), parsed)
		assertCanonical(t, rowtype.MACAddr(in), "08:00:2b:01:02:03")
	}
	for _, invalid := range []string{"", "0800-2b01-0203", "08:00:2b:ff:fe:01:02:03", "08:00:2b:01:02", "zz:00:2b:01:02:03"} {
		_, err := rowtype.ParseMACAddr(invalid)
		require.Error(t, err, invalid)
	}
	hw, err := rowtype.MACAddr("08-00-2B-01-02-03").HardwareAddr()
	require.NoError(t, err)
	assert.Equal(t, net.HardwareAddr{0x08, 0x00, 0x2b, 0x01, 0x02, 0x03}, hw)
}
