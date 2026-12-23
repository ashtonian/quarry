//go:build unit

package core_test

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/rowtype"
	"github.com/stretchr/testify/assert"
)

func TestSQLTextValueTypes(t *testing.T) {
	for _, tt := range []struct {
		goType reflect.Type
		want   core.FieldType
	}{
		{reflect.TypeFor[rowtype.LocalTime](), core.FieldTypeTime},
		{reflect.TypeFor[*rowtype.Interval](), core.FieldTypeInterval},
		{reflect.TypeFor[rowtype.Inet](), core.FieldTypeInet},
		{reflect.TypeFor[rowtype.CIDR](), core.FieldTypeCIDR},
		{reflect.TypeFor[rowtype.MACAddr](), core.FieldTypeMACAddr},
	} {
		assert.Equal(t, core.TypeInfo{Type: tt.want}, core.TypeOf(tt.goType), tt.goType.String())
	}
	assert.Equal(t, core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeInet}, core.TypeOf(reflect.TypeFor[[]rowtype.Inet]()))
	assert.Equal(t, core.TypeInfo{Type: core.FieldTypeObject}, core.TypeOf(reflect.TypeFor[netip.Prefix]()), "only the value types carry the contract")
}
