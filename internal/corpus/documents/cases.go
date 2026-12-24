//go:build integration

// Package documents holds the corpus's cases of JSON document columns:
// documents written whole and by member, their numbers and text as each
// engine stores them, how deep a tenant's document may nest, and unique
// constraints over a document or an array column.
package documents

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "DocumentDepth_LeavesOtherTenantsLists", Covers: []kit.Capability{kit.Tenants, kit.JSONPaths}, Run: documentDepthLeavesOtherTenantsLists},
		{Name: "DocumentDepth_RefusedBeforeAnyWrite", Covers: []kit.Capability{kit.Creates, kit.Replaces, kit.MergePatch, kit.PatchOp(patch.PatchOpReplace), kit.PatchOp(patch.PatchOpAdd), kit.JSONPaths}, Run: documentDepthRefusedBeforeAnyWrite},

		{Name: "Create_StoresUndeclaredDocuments", Covers: []kit.Capability{kit.Creates, kit.Upserts}, Run: createStoresUndeclaredDocuments},

		{Name: "DocumentNumbers_KeepTheirDigits", Run: documentNumbersKeepTheirDigits},
		{Name: "DocumentNumbers_KeepTheirDigitsThroughAPatch", Run: documentNumbersKeepTheirDigitsThroughAPatch},
		{Name: "DocumentNumbers_ResumeAWalk", Run: documentNumbersResumeAWalk},
		{Name: "DocumentNumbers_SurviveAReadAndAWrite", Run: documentNumbersSurviveAReadAndAWrite},

		{Name: "Create_StoresTheTextAnUpdateDoes", Covers: []kit.Capability{kit.Creates, kit.MergePatch}, Run: createStoresTheTextAnUpdateDoes},
		{Name: "Documents_MergeInEachColumnType", Covers: []kit.Capability{kit.MergePatch, kit.Batches, kit.Upserts, kit.SkipUnchanged}, Run: mergesWriteEachColumnType},
		{Name: "Documents_ReadBackFromEachColumnType", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.DocumentMembers, kit.Upserts, kit.SkipUnchanged}, Run: documentsReadBackFromEachColumnType},

		{Name: "UniqueDocuments_RefuseEqualValues", Covers: []kit.Capability{kit.MergePatch, kit.DocumentMembers}, Run: uniqueDocumentsRefuseEqualValues},
		{Name: "UniqueIntervals_CompareAsStored", Covers: []kit.Capability{kit.UniqueConstraints}, Run: uniqueIntervalsCompareAsStored},
		{Name: "Documents_StoreOneText", Only: []kit.Kind{kit.SQLite}, Run: documentsStoreOneText},
		{Name: "Valuers_StoreTheirOwnText", Run: valuersStoreTheirOwnText},
		{Name: "Valuers_JSONMergesIntoOneText", Only: []kit.Kind{kit.SQLite}, Run: valuersJSONMergesIntoOneText},
		{Name: "SkipUnchanged_ComparesWhatATypeWrites", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedComparesWhatATypeWrites},
		{Name: "SkipUnchanged_MergesCompareDocuments", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedMergesCompareDocuments},

		{Name: "Create_OnConflictMergesDocuments", Covers: []kit.Capability{kit.Upserts, kit.SkipUnchanged}, Run: createOnConflictMergesDocuments},
		{Name: "SkipUnchanged_BatchesReplaceDocuments", Covers: []kit.Capability{kit.SkipUnchanged, kit.Batches}, Run: skipUnchangedBatchesReplaceDocuments},
	}
	return cases
}
