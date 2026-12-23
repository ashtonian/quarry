//go:build unit

package fixture

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryerr"
)

// TestDeviceMovable is TestDevice with two nullable fields that a patch may
// move and copy between.
type TestDeviceMovable struct {
	ID   string  `json:"id"   quarry:"filter" filter_ops:"eq"`
	Name *string `json:"name" quarry:"filter,patch" filter_ops:"eq" patch_ops:"replace,remove,move,copy"`
	Alt  *string `json:"alt"  quarry:"patch" patch_ops:"replace,remove,move,copy"`
}

// RequireCode requires err to be a *quarryerr.Error whose code is want.
func RequireCode(t *testing.T, err error, want string) {
	t.Helper()
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe, "want *quarryerr.Error, got %v", err)
	assert.Equal(t, want, pe.Code, pe.Message)
}
