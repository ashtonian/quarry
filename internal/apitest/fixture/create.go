//go:build unit

package fixture

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// NewOptions are opts as New's options.
func NewOptions[O quarry.Option](opts ...O) []quarry.Option {
	all := make([]quarry.Option, len(opts))
	for i, opt := range opts {
		all[i] = opt
	}
	return all
}

// RequireFieldCode requires err to be a *quarryerr.Error of code, naming field
// (none when field is empty).
func RequireFieldCode(t *testing.T, err error, code quarryerr.Code, field string) {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, code.String(), pe.Code, pe.Message)
	if field != "" {
		assert.Equal(t, field, pe.Details[quarryerr.DetailField], pe.Message)
	}
}
