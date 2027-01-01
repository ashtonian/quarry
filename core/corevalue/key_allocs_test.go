//go:build unit

package corevalue_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

// KeyTextOf reads the key NormalizeKey gives it and keeps none of it, so the
// text of a key of texts, which is what a result's every row is named by, is
// read on the stack.
func TestKeyTextOf_AllocatesNothingForAKeyOfOneText(t *testing.T) {
	types := []core.TypeInfo{{Type: core.FieldTypeString}}
	key := core.Key{"device-1"}
	allocs := testing.AllocsPerRun(100, func() {
		_, err := corevalue.KeyTextOf(types, key)
		if err != nil {
			t.Error(err)
		}
	})
	assert.Zero(t, allocs)
}
