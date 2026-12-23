//go:build unit

package corevalue_test

import (
	"reflect"
	"testing"
	"uuid"

	googleuuid "github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

type md5Sum [16]byte

func TestUUIDValues_NormalizeToCanonicalText(t *testing.T) {
	const canonical = "0198a3c2-7a1e-7c00-8000-000000000001"
	for name, v := range map[string]any{
		"standard library": uuid.MustParse(canonical),
		"google/uuid":      googleuuid.MustParse(canonical),
		"upper-case text":  "0198A3C2-7A1E-7C00-8000-000000000001",
		"braced text":      "{" + canonical + "}",
		"urn text":         "urn:uuid:" + canonical,
		"undashed text":    "0198a3c27a1e7c008000000000000001",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := corevalue.NormalizeScalar(core.FieldTypeUUID, reflect.Invalid, v)
			require.NoError(t, err)
			assert.Equal(t, canonical, got)
		})
	}
	_, err := corevalue.NormalizeScalar(core.FieldTypeUUID, reflect.Invalid, "not-a-uuid")
	require.Error(t, err)

	text, ok := core.UUIDText(googleuuid.MustParse(canonical))
	assert.True(t, ok)
	assert.Equal(t, canonical, text)
	_, ok = core.UUIDText(md5Sum{})
	assert.False(t, ok)
}
