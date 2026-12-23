//go:build unit || concurrency

package patch_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryerr"
)

// requireCode asserts err is a *quarryerr.Error carrying code.
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var pe *quarryerr.Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, code, pe.Code, pe.Message)
}
