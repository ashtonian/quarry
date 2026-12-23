//go:build unit

package quarrysql

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/internal/providertest"
)

// A zero Config's settings are the ones its default tags give it, so a
// Config written in code and one github.com/ashtonian/pkg/config loads
// open the same database.
func TestConfig_ZeroSettingsAreTheTagDefaults(t *testing.T) {
	tagged := providertest.Defaults[Config](t)
	assert.Equal(t, tagged, Config{}.withDefaults())
	assert.Equal(t, tagged, tagged.withDefaults(), "a default is not defaulted again")
}
