//go:build integration

package corpus

import (
	"slices"

	"github.com/ashtonian/quarry/internal/corpus/documents"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/corpus/plans"
	"github.com/ashtonian/quarry/internal/corpus/provider"
	"github.com/ashtonian/quarry/internal/corpus/reads"
	"github.com/ashtonian/quarry/internal/corpus/relations"
	"github.com/ashtonian/quarry/internal/corpus/rules"
	"github.com/ashtonian/quarry/internal/corpus/tenancy"
	"github.com/ashtonian/quarry/internal/corpus/updates"
	"github.com/ashtonian/quarry/internal/corpus/valuers"
	"github.com/ashtonian/quarry/internal/corpus/values"
	"github.com/ashtonian/quarry/internal/corpus/walks"
	"github.com/ashtonian/quarry/internal/corpus/wire"
	"github.com/ashtonian/quarry/internal/corpus/writes"
)

// allCases are the corpus's cases, each package's in turn.
func allCases() []kit.Case {
	cases := slices.Concat(
		documents.Cases(),
		plans.Cases(),
		provider.Cases(),
		reads.Cases(),
		relations.Cases(),
		rules.Cases(),
		tenancy.Cases(),
		updates.Cases(),
		valuers.Cases(),
		values.Cases(),
		walks.Cases(),
		wire.Cases(),
		writes.Cases(),
	)
	return cases
}
