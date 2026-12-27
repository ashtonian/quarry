//go:build unit

package corevalue_test

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

// core.FromWire, then NormalizeScalar, reads a quoted integer exactly, past
// 2^53 and at both 64-bit ends.
func TestFromWireNormalizesExactly(t *testing.T) {
	for _, tt := range []struct {
		kind reflect.Kind
		text string
		want any
	}{
		{reflect.Int64, "9007199254740993", int64(9007199254740993)},
		{reflect.Int64, "9223372036854775807", int64(math.MaxInt64)},
		{reflect.Int64, "-9223372036854775808", int64(math.MinInt64)},
		{reflect.Uint64, "18446744073709551615", uint64(math.MaxUint64)},
	} {
		v, err := core.FromWire(core.WireString, core.FieldTypeInt, tt.text)
		require.NoError(t, err)
		got, err := corevalue.NormalizeScalar(core.FieldTypeInt, tt.kind, v)
		require.NoError(t, err, tt.text)
		assert.Equal(t, tt.want, got, tt.text)
	}
	v, err := core.FromWire(core.WireString, core.FieldTypeInt, "9223372036854775808")
	require.NoError(t, err)
	_, err = corevalue.NormalizeScalar(core.FieldTypeInt, reflect.Int64, v)
	assert.Error(t, err, "past int64")
}

// core.ToWire writes what encoding/json writes, so a document holding it decodes
// back into the field.
func TestToWire(t *testing.T) {
	for _, v := range []any{int64(math.MinInt64), int64(9007199254740993), uint64(math.MaxUint64), 0.1, 1e21, 2.5e-7, true, false} {
		got, err := core.ToWire(core.WireString, v)
		require.NoError(t, err, "%v", v)
		s, ok := got.(string)
		require.True(t, ok, "%v", v)
		back, err := core.FromWire(core.WireString, wireType(v), s)
		require.NoError(t, err, "%v as %q", v, s)
		norm, err := corevalue.NormalizeScalar(wireType(v), wireKind(v), back)
		require.NoError(t, err, "%v as %q", v, s)
		assert.Equal(t, v, norm, "%v as %q", v, s)
	}
	got, err := core.ToWire("", int64(1))
	require.NoError(t, err)
	assert.Equal(t, int64(1), got)
	got, err = core.ToWire(core.WireString, nil)
	require.NoError(t, err)
	assert.Nil(t, got)
	_, err = core.ToWire(core.WireString, "x")
	assert.Error(t, err)
}

// A quoted float's text is encoding/json's, exponents included, so a
// document's stored text and a JSON Patch test of it compare equal.
func TestToWire_FloatsAsEncodingJSON(t *testing.T) {
	type quoted struct {
		V float64 `json:"v,string"`
	}
	for _, v := range []float64{0, 1, -2.5, 1e6, 123456789.5, 1e20, 1e21, 2.5e-7, 1e-6, math.MaxFloat64, math.SmallestNonzeroFloat64} {
		document, err := json.Marshal(quoted{V: v})
		require.NoError(t, err)
		got, err := core.ToWire(core.WireString, v)
		require.NoError(t, err)
		assert.Equal(t, string(document), fmt.Sprintf(`{"v":%q}`, got))
	}
}

func wireType(v any) core.FieldType {
	switch v.(type) {
	case bool:
		return core.FieldTypeBool
	case float64:
		return core.FieldTypeFloat
	}
	return core.FieldTypeInt
}

func wireKind(v any) reflect.Kind {
	switch v.(type) {
	case uint64:
		return reflect.Uint64
	case float64:
		return reflect.Float64
	case bool:
		return reflect.Bool
	}
	return reflect.Int64
}
