//go:build unit

package jsonmask

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type masked struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
	Note string `json:"note"`
}

// A mask encodes each value into scratch it reads back where it lies, so a
// value leaves nothing behind for the next, longer or shorter, and one that
// fails leaves the scratch fit for use.
func TestMask_AppendReusesItsScratch(t *testing.T) {
	mask := New([]string{"id", "text"})
	long := strings.Repeat("a", 100_000)
	for range 3 {
		out, err := mask.Append(nil, masked{ID: 1, Text: long, Note: "dropped"})
		require.NoError(t, err)
		assert.Equal(t, `{"id":1,"text":"`+long+`"}`, string(out))

		_, err = mask.Append(nil, 7)
		require.ErrorContains(t, err, "not an object")

		out, err = mask.Append([]byte("kept:"), masked{ID: 2, Text: "b", Note: "dropped"})
		require.NoError(t, err)
		assert.Equal(t, `kept:{"id":2,"text":"b"}`, string(out))
	}
}
