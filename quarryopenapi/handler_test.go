//go:build unit

package quarryopenapi_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryopenapi"
)

func TestHandler_RefusesANilDocument(t *testing.T) {
	_, err := quarryopenapi.Handler(nil)
	require.EqualError(t, err, "quarryopenapi: nil document")
}
