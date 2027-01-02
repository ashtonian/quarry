//go:build integration

// Package provider holds the corpus's cases of a provider itself: the
// catalog check, the executor a request runs through, observers and the
// stages they are told, transactions the provider or the application
// begins, the read-only reader handle and computed read expressions.
package provider

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "CatalogCheck_BuildersOnCockroachDBWaitForIt", Run: catalogBuildersBeforeCheck},
		{Name: "CatalogCheck_ConcurrentFirstRequestsShareOneRead", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: catalogSharedRead},
		{Name: "CatalogCheck_FindsAColumnAddedLater", Run: catalogColumnAddedLater},
		{Name: "CatalogCheck_FindsAColumnAsSQLiteNamesIt", Only: []kit.Kind{kit.SQLite}, Run: catalogSQLiteColumnNames},
		{Name: "CatalogCheck_FindsATableCreatedLater", Run: catalogTableCreatedLater},
		{Name: "CatalogCheck_ReadInTheRequestsTransaction", Only: []kit.Kind{kit.SQLite}, Run: catalogReadInTheTransaction},
		{Name: "CatalogCheck_ReadsOnlyWhatIsNew", Run: catalogIncremental},
		{Name: "CatalogCheck_RefusesWhatTheSchemaContradicts", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: catalogRefusals},
		{Name: "CatalogCheck_RetriesAFailedRead", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: catalogRetry},
		{Name: "CatalogCheck_RefusesAColumnTheDatabaseDoesNotFill", Covers: []kit.Capability{kit.DatabaseFills}, Run: catalogDatabaseFills},

		{Name: "ExecutorContract", Run: executorContract},

		{Name: "Observer", Run: observer},

		{Name: "ReadExpr", Covers: []kit.Capability{kit.ComputedColumns}, Run: readExpr},
		{Name: "ReadExpr_RelationIncludesCompileTheTargetsPolicy", Covers: []kit.Capability{kit.ComputedColumns}, Run: readExprRelationIncludesCompileTheTargetsPolicy},
		{Name: "ReadExpr_UpdateRereadsAfterRelationChanges", Covers: []kit.Capability{kit.ComputedColumns}, Run: readExprUpdateRereadsAfterRelationChanges},

		{Name: "Reader_ServesReadsOutsideATransaction", Run: readerServesReadsOutsideATransaction},

		{Name: "RoundTrips_OfWritesAreTheirStatements", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: writesTakeTheRoundTripsOfTheirStatements},
		{Name: "RoundTrips_OfAConnectionThePoolPings", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: requestsPastThePingThreshold},
		{Name: "RoundTrips_OfAnUpsertOfRelations", Covers: []kit.Capability{kit.Upserts, kit.RelationWrites, kit.Versions}, Run: upsertsOfRelations},
		{Name: "RoundTrips_InACallersTransaction", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: writesInACallersTransaction},
		{Name: "LastBatch_ReportsWhatItLeft", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: aWriteOfOneBatchReportsWhatItLeft},

		{Name: "In_TransactionsOfItsProvider", Covers: []kit.Capability{kit.ProviderTx, kit.ApplicationTx}, Run: inTransactionsOfItsProvider},
		{Name: "Tx_EndedByTheDatabaseTakesNoMoreStatements", Only: []kit.Kind{kit.SQLite}, Covers: []kit.Capability{kit.Transact, kit.ApplicationTx}, Run: aTransactionTheDatabaseEndedTakesNoMoreStatements},
		{Name: "OneSnapshot_ListsInTransactionsThatHoldOne", Covers: []kit.Capability{kit.OneSnapshot}, Run: oneSnapshotListsInTransactionsThatHoldOne},
	}
	return cases
}
