//go:build integration

// Package plans holds the corpus's cases that judge the plans a database
// chooses for quarry's statements (the indexes the providers' READMEs
// advise, interval keys, the reads of a many-to-many's pairs), and the
// database workload: a seeded catalog whose requests RunWorkload answers
// against testdata/workload.json and hand-written SQL, holding every
// statement's plan to a budget, and BenchWorkload measures.
package plans

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		// SQLite's, PostgreSQL's and CockroachDB's plans, custom and generic.
		{Name: "GeoPointIndexes", Only: []kit.Kind{kit.Postgres}, Run: geoPointIndexes},
		{Name: "IntervalPlans", Run: intervalPlans},
		{Name: "SkipUnchanged_IntervalsCompareStoredText", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedIntervalsCompareStoredText},
		{Name: "IntervalGridSQL", Covers: kit.FiltersOn(core.FieldTypeInterval), Run: intervalGridSQL},

		{Name: "NarrowNumberPlans", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: narrowNumberPlans},

		{Name: "AggregatedRows_ReadNoMoreThanTheBound", Only: []kit.Kind{kit.Postgres}, Run: aggregatedRowsReadNoMoreThanTheBound},
		{Name: "ExpandReads_TableColumnsOfComputedNames", Run: expandReadsTableColumnsOfComputedNames},
		{Name: "ExpandReads_TargetKeyCollation", Only: []kit.Kind{kit.SQLite}, Run: expandReadsTargetKeyCollation},
		{Name: "ExpandReads_TermsReadTheTableAlone", Run: expandReadsTermsReadTheTableAlone},
		{Name: "IncludeReads_EachOwnerOnce", Run: includeReadsEachOwnerOnce},
		{Name: "IncludeReads_IntegerOwnersOfTextColumns", Run: includeReadsIntegerOwnersOfTextColumns},
		{Name: "IncludeReads_KeyColumnsAlone", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: includeReadsKeyColumnsAlone},
		{Name: "IncludeReads_OwnerTextOfDeclaredStorage", Run: includeReadsOwnerTextOfDeclaredStorage},
		{Name: "IncludeReads_SmallTablesByKey", Run: includeReadsSmallTablesByKey},
		{Name: "IncludeReads_StopAtTheCapPerOwner", Run: includeReadsStopAtTheCapPerOwner},

		{Name: "IncludeReads_WorkBudget", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: includeReadsWorkBudget},

		{Name: "RelationWrites_ReplacePairsReadsItsOwnersPairs", Run: relationWritesReplacePairsReadsItsOwnersPairs},
		{Name: "RelationWrites_OwnersFromSQLReadByKey", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: relationWritesOwnersFromSQLReadByKey},

		// SQLite's query plans (EXPLAIN QUERY PLAN).
		{Name: "KeysetSeek_SQLiteDecimalKeySearchesItsIndex", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteDecimalKeySearchesItsIndex},
		{Name: "KeysetSeek_SQLiteNetworkKeySearchesItsIndex", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteNetworkKeySearchesItsIndex},
		{Name: "KeysetSeek_SQLiteEnumOrderSearchesItsIndex", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteEnumOrderSearchesItsIndex},
		{Name: "KeysetSeek_SQLiteSearchesTheSortIndex", Only: []kit.Kind{kit.SQLite}, Run: keysetSeekSQLiteSearchesTheSortIndex},
		{Name: "KeyLists_SQLiteLooksEachKeyUp", Only: []kit.Kind{kit.SQLite}, Run: keyListsSQLiteLooksEachKeyUp},
		{Name: "SetPlans_SQLiteDecimalKeyIndex", Only: []kit.Kind{kit.SQLite}, Run: setPlansSQLiteDecimalKeyIndex},

		{Name: "Integration_EstimatedTotals", Covers: []kit.Capability{kit.EstimatedTotals}, Run: integrationEstimatedTotals},
		{Name: "Integration_Facets", Covers: []kit.Capability{kit.Facets}, Run: integrationFacets},
		{Name: "Integration_InOperator", Run: integrationInOperator},
		{Name: "Integration_ListQuery_PolicyConstraints", Covers: []kit.Capability{kit.FieldPolicies}, Run: integrationListQueryPolicyConstraints},
		{Name: "Integration_ListQuery_SortAndLimit", Run: integrationListQuerySortAndLimit},
		{Name: "Integration_ListQuery_WithCount", Covers: []kit.Capability{kit.Totals}, Run: integrationListQueryWithCount},
		{Name: "Integration_MultiCondition", Covers: []kit.Capability{kit.Logical}, Run: integrationMultiCondition},
		{Name: "Integration_NotOperator", Covers: []kit.Capability{kit.Logical}, Run: integrationNotOperator},
		{Name: "Integration_OrOperator", Covers: []kit.Capability{kit.Logical}, Run: integrationOrOperator},
		{Name: "Integration_SimpleEq", Run: integrationSimpleEq},
		{Name: "Integration_WithStartParam", Run: integrationWithStartParam},
	}
	return cases
}
