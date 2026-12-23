//go:build unit

package corevalue_test

import (
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/rowtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSQLTextValues(t *testing.T) {
	for _, tt := range []struct {
		name      string
		fieldType core.FieldType
		in        any
		canonical string
	}{
		{"time string", core.FieldTypeTime, "10:30:00.500", "10:30:00.5"},
		{"time value", core.FieldTypeTime, new(rowtype.LocalTime("10:30:00")), "10:30:00"},
		{"interval string", core.FieldTypeInterval, "PT90M", "PT1H30M"},
		{"interval value", core.FieldTypeInterval, rowtype.Interval{Months: 1}, "P1M"},
		{"inet string", core.FieldTypeInet, "2001:0db8::0001", "2001:db8::1"},
		{"inet addr", core.FieldTypeInet, netip.MustParseAddr("10.0.0.1"), "10.0.0.1"},
		{"inet prefix", core.FieldTypeInet, netip.MustParsePrefix("10.0.0.1/8"), "10.0.0.1/8"},
		{"cidr prefix", core.FieldTypeCIDR, netip.MustParsePrefix("10.0.0.0/8"), "10.0.0.0/8"},
		{"mac hardware address", core.FieldTypeMACAddr, net.HardwareAddr{8, 0, 0x2b, 1, 2, 3}, "08:00:2b:01:02:03"},
		{"mac string", core.FieldTypeMACAddr, "08-00-2B-01-02-03", "08:00:2b:01:02:03"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := corevalue.NormalizeScalar(tt.fieldType, reflect.Invalid, tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.canonical, got)
		})
	}
	for _, tt := range []struct {
		fieldType core.FieldType
		in        any
	}{
		{core.FieldTypeTime, "24:00:00"}, {core.FieldTypeTime, 1030}, {core.FieldTypeTime, nil},
		{core.FieldTypeInterval, "1 day"}, {core.FieldTypeInterval, time.Hour},
		{core.FieldTypeInet, "fe80::1%eth0"}, {core.FieldTypeInet, net.ParseIP("10.0.0.1")},
		{core.FieldTypeCIDR, "10.0.0.1/8"}, {core.FieldTypeCIDR, netip.MustParseAddr("10.0.0.0")},
		{core.FieldTypeMACAddr, net.HardwareAddr{1, 2, 3, 4, 5, 6, 7, 8}},
	} {
		_, err := corevalue.NormalizeScalar(tt.fieldType, reflect.Invalid, tt.in)
		assert.Error(t, err, "%s %v", tt.fieldType, tt.in)
	}
}
