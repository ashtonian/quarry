//go:build unit

package rowtag

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
)

type (
	signedRevision   int32
	unsignedRevision uint64
)

// versioned is a row whose version is a V.
type versioned[V any] struct {
	ID      string `json:"id"      db:"id"`
	Version V      `json:"version" db:"version"`
}

func versionedOf[V any]() (*quarry.Resource[versioned[V]], error) {
	provider := providertest.Compile(filtersql.SQLite())
	res, err := quarry.New[versioned[V]](provider, "versioned", quarry.VersionColumn("version"))
	return res, err
}

// versionTag is the tag Version names a row at version by.
func versionTag[V any](t *testing.T, version V) string {
	t.Helper()
	res, err := versionedOf[V]()
	require.NoError(t, err)
	tagger, err := Version(res)
	require.NoError(t, err)
	tag, err := tagger.Tag(quarry.Row[versioned[V]]{Item: versioned[V]{ID: "a", Version: version}})
	require.NoError(t, err)
	return tag
}

// Version writes a version field of any integer type in decimal, a named
// one as its underlying type, over its whole range.
func TestVersion_TagsEveryIntegerType(t *testing.T) {
	assert.Equal(t, "7", versionTag(t, int(7)))
	assert.Equal(t, "7", versionTag(t, int8(7)))
	assert.Equal(t, "7", versionTag(t, int16(7)))
	assert.Equal(t, "7", versionTag(t, int32(7)))
	assert.Equal(t, "9223372036854775807", versionTag(t, int64(math.MaxInt64)))
	assert.Equal(t, "7", versionTag(t, uint8(7)))
	assert.Equal(t, "7", versionTag(t, uint32(7)))
	assert.Equal(t, "18446744073709551615", versionTag(t, uint64(math.MaxUint64)))
	assert.Equal(t, "-2147483648", versionTag(t, signedRevision(math.MinInt32)))
	assert.Equal(t, "18446744073709551615", versionTag(t, unsignedRevision(math.MaxUint64)))
}

// A version field that is no integer is refused when its resource is built,
// so no tagger is built over one.
func TestVersion_RefusesAFieldThatIsNoInteger(t *testing.T) {
	_, err := versionedOf[string]()
	require.ErrorContains(t, err, `VersionColumn column "version" is string, not int`)
	_, err = versionedOf[float64]()
	require.ErrorContains(t, err, `VersionColumn column "version" is float, not int`)
	_, err = versionedOf[*int64]()
	require.ErrorContains(t, err, `VersionColumn column "version" holds NULL`)
}
