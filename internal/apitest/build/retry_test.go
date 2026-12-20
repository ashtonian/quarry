//go:build unit

package build_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

// A policy out of range is refused, naming its field; the defaults' waits
// are in range at any number of attempts.
func TestRetryPolicy_RefusesOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		policy core.RetryPolicy
		want   string
	}{
		{core.RetryPolicy{MaxAttempts: 0, Backoff: time.Millisecond, MaxBackoff: time.Second}, "retry max attempts 0: must be at least 1"},
		{core.RetryPolicy{MaxAttempts: 1, Backoff: 0, MaxBackoff: time.Second}, "retry backoff 0s: must be positive"},
		{core.RetryPolicy{MaxAttempts: 1, Backoff: -time.Second, MaxBackoff: time.Second}, "retry backoff -1s: must be positive"},
		{core.RetryPolicy{MaxAttempts: 1, Backoff: time.Second, MaxBackoff: time.Millisecond}, "retry backoff max 1ms: must be at least the backoff (1s)"},
	} {
		require.EqualError(t, tc.policy.Check(), tc.want)
	}
	for _, attempts := range []int{1, 5} {
		policy := core.RetryPolicy{MaxAttempts: attempts, Backoff: core.DefaultRetryBackoff, MaxBackoff: core.DefaultRetryBackoffMax}
		require.NoError(t, policy.Check())
	}
}
