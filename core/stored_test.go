//go:build unit

package core_test

import (
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Deref follows a chain up to its bound.
func TestDeref_FollowsAChain(t *testing.T) {
	text := "a"
	v := any(&text)
	for range 15 {
		held := v
		v = &held
	}
	got, err := core.Deref(v)
	require.NoError(t, err)
	assert.Equal(t, "a", got)
}
