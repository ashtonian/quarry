//go:build integration

// Package walks holds the corpus's cases of walking a list page by page:
// every sort and key type forwards and backwards at every page size,
// keysets under a collation, and sorts over NULL and NaN.
package walks

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "KeyTypeWalks", Covers: []kit.Capability{kit.NetworkKeys, kit.IntervalKeys}, Run: keyTypeWalks},

		{Name: "Integration_CursorWalkNoLossNoDup", Covers: []kit.Capability{kit.SortsAndPages}, Run: integrationCursorWalkNoLossNoDup},
		{Name: "KeysetRender", Run: keysetRender},
		// NOCASE and an expression's own COLLATE are SQLite's; PostgreSQL's
		// counterpart is KeysetWalk_LinguisticCollationWalksByCodePoint.
		{Name: "KeysetSeek_SQLiteCollatedExpressionWalksByCodePoint", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteCollatedExpressionWalksByCodePoint},
		{Name: "KeysetSeek_SQLiteNoCaseKeyWalksByCodePoint", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteNoCaseKeyWalksByCodePoint},
		{Name: "KeysetWalk", Covers: []kit.Capability{kit.SortsAndPages}, Run: keysetWalk},
		{Name: "KeysetWalk_LinguisticCollationWalksByCodePoint", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: keysetWalkLinguisticCollationWalksByCodePoint},
		{Name: "ListQuery_CompositeKeyBreaksTies", Run: listQueryCompositeKeyBreaksTies},
		{Name: "ListQuery_KeyBreaksTies", Run: listQueryKeyBreaksTies},
		{Name: "ListQuery_KeyNamedAsAnotherField", Run: listQueryKeyNamedAsAnotherField},
		{Name: "PathWalks", Covers: []kit.Capability{kit.SortsAndPages}, Run: pathWalks},

		{Name: "CanonicalOrder", Run: canonicalOrder},
		{Name: "CanonicalOrder_SQLiteTimeColumns", Only: []kit.Kind{kit.SQLite}, Run: canonicalOrderSQLiteTimeColumns},

		{Name: "SegmentedWalks", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: segmentedWalks},
		{Name: "ListQuery_LongSortValues", Covers: []kit.Capability{kit.SortsAndPages}, Run: longSortValues},

		{Name: "CodedWalks", Run: codedWalks},
		{Name: "NonFiniteDecimal_SQLiteReadsThemAsNull", Only: []kit.Kind{kit.SQLite}, Run: nonFiniteDecimalSQLiteReadsThemAsNull},
		// SQLite stores a REAL NaN as NULL, PostgreSQL holds it after
		// +Infinity, so each engine walks its own order. NonFiniteFloatFacet
		// and NonFiniteFloatFilter are SQLite's REAL column under the helpers
		// NonFiniteFilterAndFacet runs on PostgreSQL's float8 and numeric.
		{Name: "NonFiniteFilterAndFacet", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: nonFiniteFilterAndFacet},
		{Name: "NonFiniteFloatFacet", Only: []kit.Kind{kit.SQLite}, Run: nonFiniteFloatFacet},
		{Name: "NonFiniteFloatFilter", Only: []kit.Kind{kit.SQLite}, Run: nonFiniteFloatFilter},
		{Name: "NonFiniteFloatSeek_SQLiteNaNIsNull", Only: []kit.Kind{kit.SQLite}, Run: nonFiniteFloatSeekSQLiteNaNIsNull},
		{Name: "NonFiniteFloatWalk", Only: []kit.Kind{kit.SQLite}, Run: nonFiniteFloatWalk},
		{Name: "NonFiniteWalk", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: nonFiniteWalk},
		{Name: "NullableWrappers", Run: nullableWrappers},
		{Name: "PathNumberFacets", Covers: []kit.Capability{kit.PathFacets}, Run: pathNumberFacets},
		{Name: "PathNumberFilters", Covers: []kit.Capability{kit.JSONPaths}, Run: pathNumberFilters},
		{Name: "PathNumberWalk", Run: pathNumberWalk},
		{Name: "PathNumberWalk_PostgresResumesAFloat64TokenFromItsRoundedValue", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: pathNumberWalkPostgresResumesAFloat64TokenFromItsRoundedValue},
	}
	return cases
}
