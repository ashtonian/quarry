//go:build unit

package decimals

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTotal_AddsExactly(t *testing.T) {
	var total Total
	_, ok, err := total.Text()
	require.NoError(t, err)
	assert.False(t, ok, "a total of nothing is none")

	for _, x := range []string{"100000000000000000000", "0.00000000000000000001", "-100000000000000000000", "0.1", "0.2"} {
		total.Add(x)
	}
	text, ok, err := total.Text()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "0.30000000000000000001", text)
}

func TestDivPlaces_RoundsHalfAwayFromZero(t *testing.T) {
	for _, tt := range []struct {
		x, y   string
		places int
		want   string
	}{
		{"10.75", "2", 16, "5.375"},
		{"2", "3", 4, "0.6667"},
		{"-2", "3", 4, "-0.6667"},
		{"5", "2", 0, "3"},
		{"-5", "2", 0, "-3"},
		{"100.00000000000000000001", "2", 16, "50"},
	} {
		got, err := DivPlaces(tt.x, tt.y, tt.places)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%s / %s", tt.x, tt.y)
	}
	_, err := DivPlaces("1", "0", 16)
	assert.ErrorIs(t, err, ErrDivisionByZero)
}

func TestBucket_IsTheGreatestMultipleNotAbove(t *testing.T) {
	for _, tt := range []struct{ x, width, want string }{
		{"7", "5", "5"},
		{"-7", "5", "-10"},
		{"10", "5", "10"},
		{"0.25", "0.5", "0"},
		{"-0.25", "0.5", "-0.5"},
		{"100000000000000000007", "10", "100000000000000000000"},
	} {
		got, err := Bucket(tt.x, tt.width)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%s by %s", tt.x, tt.width)
	}
}
