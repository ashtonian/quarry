//go:build unit

package corevalue_test

import (
	"reflect"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

func TestNormalizeScalar_Decimal(t *testing.T) {
	got, err := corevalue.NormalizeScalar(core.FieldTypeDecimal, reflect.Invalid, new(decimal.RequireFromString("1.50")))
	require.NoError(t, err)
	assert.Equal(t, "1.5", got)

	_, err = corevalue.NormalizeScalar(core.FieldTypeDecimal, reflect.Invalid, nil)
	require.ErrorContains(t, err, "expected decimal, got null")

	_, err = corevalue.NormalizeScalar(core.FieldTypeDecimal, reflect.Invalid, "1.5.0")
	assert.ErrorContains(t, err, `"1.5.0" is not a decimal number`)
}
