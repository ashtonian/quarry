//go:build unit

package corevalue

import (
	"reflect"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A value already canonical is its own canonical value, read without
// allocating: a compiled set reads every row's value through it.
func TestCanonicalValue_HeldWithoutAllocating(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's instrumentation allocates")
	}
	for _, tc := range []struct {
		typ core.TypeInfo
		v   any
	}{
		{core.TypeInfo{Type: core.FieldTypeString}, "a"},
		{core.TypeInfo{Type: core.FieldTypeInt, NumberKind: reflect.Int64}, int64(123456)},
		{core.TypeInfo{Type: core.FieldTypeInt, NumberKind: reflect.Uint64}, uint64(123456)},
		{core.TypeInfo{Type: core.FieldTypeFloat, NumberKind: reflect.Float64}, 1.1},
		{core.TypeInfo{Type: core.FieldTypeFloat, NumberKind: reflect.Float32}, 1.25},
		{core.TypeInfo{Type: core.FieldTypeDecimal}, "-12.5"},
		{core.TypeInfo{Type: core.FieldTypeBool}, true},
		{core.TypeInfo{Type: core.FieldTypeUUID}, "0f8fad5b-d9cb-469f-a165-70867728950e"},
		{core.TypeInfo{Type: core.FieldTypeTimestamp}, "2026-01-02T03:04:05.000000000Z"},
		{core.TypeInfo{Type: core.FieldTypeDate}, "2026-01-02"},
	} {
		got, err := CanonicalValue(tc.typ, tc.v)
		require.NoError(t, err)
		assert.Equal(t, tc.v, got, "%s", tc.typ.Type)
		allocs := testing.AllocsPerRun(100, func() { _, _ = CanonicalValue(tc.typ, tc.v) })
		assert.Zero(t, allocs, "%s %#v", tc.typ.Type, tc.v)
	}
}

// Only a UUID's canonical text is read as it is; any other spelling is
// parsed and written in it.
func TestCanonicalUUID(t *testing.T) {
	for _, tc := range []struct {
		text      string
		canonical bool
	}{
		{"0f8fad5b-d9cb-469f-a165-70867728950e", true},
		{"0F8FAD5B-D9CB-469F-A165-70867728950E", false},
		{"0f8fad5bd9cb469fa16570867728950e", false},
		{"{0f8fad5b-d9cb-469f-a165-70867728950e}", false},
		{"0f8fad5b-d9cb-469f-a165-70867728950g", false},
		{"0f8fad5b_d9cb-469f-a165-70867728950e", false},
	} {
		assert.Equal(t, tc.canonical, canonicalUUID(tc.text), tc.text)
	}
	text, err := CanonicalText(core.TypeInfo{Type: core.FieldTypeUUID}, "0F8FAD5B-D9CB-469F-A165-70867728950E")
	require.NoError(t, err)
	assert.Equal(t, "0f8fad5b-d9cb-469f-a165-70867728950e", text)
}
