//go:build unit

package quarrybind

import (
	"bytes"
	"context"
	"io"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
)

// A UUIDv4 is its sixteen bytes of entropy with RFC 9562's version and
// variant written over six bits, and takes no write's instant.
func TestUUIDv4_HoldsTheEntropy(t *testing.T) {
	entropy := bytes.NewReader(bytes.Join([][]byte{
		bytes.Repeat([]byte{0x00}, 16),
		bytes.Repeat([]byte{0xff}, 16),
		[]byte("0123456789abcdef"),
	}, nil))
	keys := UUIDv4(entropy)
	for _, want := range []string{
		"00000000-0000-4000-8000-000000000000",
		"ffffffff-ffff-4fff-bfff-ffffffffffff",
		"30313233-3435-4637-b839-616263646566",
	} {
		key, err := keys.NewKey(context.Background())
		require.NoError(t, err)
		assert.Equal(t, quarry.Key{want}, key)
		_, err = uuid.Parse(want)
		require.NoError(t, err)
	}
}

func TestUUIDv4_RefusesAnEntropyWithoutSixteenBytes(t *testing.T) {
	assert.Nil(t, UUIDv4(nil), "Bind refuses a nil generator")
	for _, tt := range []struct {
		name    string
		entropy io.Reader
		want    error
	}{
		{"none left", bytes.NewReader(nil), io.EOF},
		{"short", bytes.NewReader(make([]byte, 15)), io.ErrUnexpectedEOF},
		{"failing", iotest.ErrReader(io.ErrClosedPipe), io.ErrClosedPipe},
	} {
		t.Run(tt.name, func(t *testing.T) {
			key, err := UUIDv4(tt.entropy).NewKey(t.Context())
			require.ErrorIs(t, err, tt.want)
			require.ErrorContains(t, err, "quarrybind: reading a UUIDv4's entropy")
			assert.Nil(t, key)
		})
	}
}
