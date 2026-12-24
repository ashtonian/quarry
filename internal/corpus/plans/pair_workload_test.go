//go:build integration

package plans_test

import (
	"testing"

	"github.com/ashtonian/quarry/internal/corpus/plans"
)

func TestPairWorkReads(t *testing.T) {
	plans.CheckPairWorkReads(t)
}
