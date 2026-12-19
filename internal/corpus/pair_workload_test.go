//go:build integration

package corpus_test

import (
	"testing"

	"github.com/ashtonian/quarry/internal/corpus"
)

func TestPairWorkReads(t *testing.T) {
	corpus.CheckPairWorkReads(t)
}
