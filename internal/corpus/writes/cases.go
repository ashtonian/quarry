//go:build integration

// Package writes holds the corpus's cases of writing rows: creates,
// upserts, replaces and deletes, the constraints, references and domains
// a write meets, relation and membership writes, and the statements each
// verb's builders send.
package writes

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "Create_ComposesTheRow", Covers: []kit.Capability{kit.Creates, kit.Lifecycle, kit.Stamps, kit.Tenants}, Run: createComposesTheRow},
		{Name: "Create_OfARowOfOneColumn", Covers: []kit.Capability{kit.Creates, kit.Upserts}, Run: createOfARowOfOneColumn},
		{Name: "Create_Conflicts", Covers: []kit.Capability{kit.UniqueConstraints}, Run: createConflicts},
		{Name: "Conflict_NamesItsMembers", Covers: []kit.Capability{kit.UniqueConstraints, kit.Tenants}, Run: conflictNamesItsMembers},
		{Name: "Create_NamesTheRefusedRow", Covers: []kit.Capability{kit.UniqueConstraints, kit.CreateBatches, kit.Upserts, kit.ProviderTx}, Run: createNamesTheRefusedRow},
		{Name: "Create_NamesTheRefusedRowAsCompared", Covers: []kit.Capability{kit.UniqueConstraints, kit.CreateBatches}, Run: createNamesTheRefusedRowAsCompared},
		{Name: "Create_GeneratesKeys", Covers: []kit.Capability{kit.GeneratedKeys}, Run: createGeneratesKeys},
		{Name: "Create_MakesUUIDv7Keys", Covers: []kit.Capability{kit.GeneratedKeys}, Run: createMakesUUIDv7Keys},
		{Name: "Create_RefusesAnInstantNoUUIDv7Holds", Covers: []kit.Capability{kit.GeneratedKeys}, Run: createRefusesAnInstantNoUUIDv7Holds},
		{Name: "Create_MakesUUIDv4Keys", Covers: []kit.Capability{kit.GeneratedKeys, kit.NamedOrGeneratedKeys}, Run: createMakesUUIDv4Keys},
		{Name: "Create_RefusesAnEntropyNoUUIDv4Fills", Covers: []kit.Capability{kit.GeneratedKeys}, Run: createRefusesAnEntropyNoUUIDv4Fills},
		{Name: "ByteBounds_HoldEveryWrite", Covers: []kit.Capability{kit.Creates, kit.MergePatch}, Run: byteBoundsHoldEveryWrite},
		{Name: "Create_NamesOrGeneratesKeys", Covers: []kit.Capability{kit.NamedOrGeneratedKeys, kit.CreateBatches, kit.Upserts}, Run: createNamesOrGeneratesKeys},
		{Name: "Create_DefaultsReadTheWriteTime", Covers: []kit.Capability{kit.Creates, kit.Lifecycle}, Run: createDefaultsReadTheWriteTime},
		{Name: "Create_BindsEachResourcesDependencies", Run: createBindsEachResourcesDependencies},
		{Name: "Create_HoldsThePolicy", Covers: []kit.Capability{kit.CreatePolicies, kit.Memberships}, Run: createHoldsThePolicy},
		{Name: "Create_InTheCallersTransaction", Covers: []kit.Capability{kit.ProviderTx, kit.CreateRelations}, Run: createInTheCallersTransaction},
		{Name: "Create_RefusesBeforeAnyStatement", Covers: []kit.Capability{kit.CreateBatches, kit.WriteLimits}, Run: createRefusesBeforeAnyStatement},
		{Name: "Create_RereadsComputedColumns", Covers: []kit.Capability{kit.ComputedColumns, kit.CreateRelations}, Run: createRereadsComputedColumns},
		{Name: "Create_StoresValuesAsAnUpdateDoes", Covers: []kit.Capability{kit.Creates, kit.MergePatch}, Run: createStoresValuesAsAnUpdateDoes},
		{Name: "Create_PreservesJSONNull", Covers: []kit.Capability{kit.Creates}, Run: createPreservesJSONNull},
		{Name: "Create_StampsTheDatabaseEvaluates", Covers: []kit.Capability{kit.DatabaseStamps}, Run: createStampsTheDatabaseEvaluates},
		{Name: "Create_TakesTheDatabasesKeys", Covers: []kit.Capability{kit.DatabaseFills, kit.CreateRelations}, Run: createTakesTheDatabasesKeys},
		{Name: "Create_KeepsTheFormOfAStoredKey", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.CreatePolicies, kit.Upserts}, Run: createKeepsTheFormOfAStoredKey},
		{Name: "Create_ReadsBackTheDatabasesDefaults", Covers: []kit.Capability{kit.DatabaseFills, kit.Upserts}, Run: createReadsBackTheDatabasesDefaults},
		{Name: "Create_WritesThePairs", Covers: []kit.Capability{kit.CreateRelations, kit.CreateBatches}, Run: createWritesThePairs},

		{Name: "ServerCreate_FromAStruct", Covers: []kit.Capability{kit.Creates, kit.CreateRelations}, Run: serverCreateFromAStruct},
		{Name: "ServerCreate_AStructIsRefusedAsItsMembersAre", Covers: []kit.Capability{kit.Creates}, Run: serverCreateStructRefusesWhatTheMapDoes},

		{Name: "CatalogCheck_HoldsTheDeleteRules", Covers: []kit.Capability{kit.DeleteRules}, Run: catalogHoldsTheDeleteRules},
		{Name: "BuildDeleteAndRestore_DescribeWhatRuns", Covers: []kit.Capability{kit.SQLBuilders, kit.Deletes, kit.HardDeletes, kit.Restores}, Run: buildDeleteAndRestoreDescribeWhatRuns},
		{Name: "Delete_ByAMembership", Covers: []kit.Capability{kit.HardDeletes, kit.Memberships, kit.RawPolicies}, Run: deleteByAMembership},
		{Name: "Delete_CarriesOutTheRules", Covers: []kit.Capability{kit.DeleteRules}, Run: deleteCarriesOutTheRules},
		{Name: "Delete_HardRemovesThePairs", Covers: []kit.Capability{kit.HardDeletes, kit.SoftDeletes, kit.Tenants}, Run: deleteHardRemovesThePairs},
		{Name: "Delete_HoldsItsBound", Covers: []kit.Capability{kit.Deletes, kit.HardDeletes, kit.WriteLimits}, Run: deleteHoldsItsBound},
		{Name: "Delete_KeepsThePairsOfARowItKeeps", Covers: []kit.Capability{kit.HardDeletes}, Run: deleteKeepsThePairsOfARowItKeeps},
		{Name: "Delete_SoftDeletes", Covers: []kit.Capability{kit.Deletes, kit.SoftDeletes, kit.Tenants}, Run: deleteSoftDeletes},
		{Name: "Delete_StagesUnderItsOperation", Covers: []kit.Capability{kit.Deletes, kit.HardDeletes, kit.Restores}, Run: deleteStagesUnderItsOperation},
		{Name: "Groups_WritePastTheBound", Covers: []kit.Capability{kit.GroupedWrites, kit.Deletes, kit.HardDeletes, kit.Restores, kit.WriteLimits, kit.Tenants}, Run: groupsWritePastTheBound},
		{Name: "Groups_VisitEachRowOnce", Covers: []kit.Capability{kit.GroupedWrites, kit.WriteLimits, kit.RelationWrites}, Run: groupsVisitEachRowOnce},
		{Name: "Groups_KeepWhatWasWritten", Covers: []kit.Capability{kit.GroupedWrites, kit.Judges}, Run: groupsKeepWhatWasWritten},
		{Name: "Groups_HoldTheirRowsToTheFilter", Covers: []kit.Capability{kit.GroupedWrites}, Run: groupsHoldTheirRowsToTheFilter},
		{Name: "Groups_RefuseWhatOneWriteDoes", Covers: []kit.Capability{kit.GroupedWrites}, Run: groupsRefuseWhatOneWriteDoes},
		{Name: "Groups_OfACompositeKey", Covers: []kit.Capability{kit.GroupedWrites}, Run: groupsOfACompositeKey},
		{Name: "Keys_NameTheRowTheDatabaseMatched", Covers: []kit.Capability{kit.Deletes, kit.HardDeletes, kit.SoftDeletes, kit.Batches}, Run: keysNameTheRowTheDatabaseMatched},
		{Name: "Restore_BringsRowsBack", Covers: []kit.Capability{kit.Restores, kit.SoftDeletes, kit.WriteLimits}, Run: restoreBringsRowsBack},

		{Name: "Writes_KeepADomainsWholeValue", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.Batches, kit.Upserts}, Run: writesKeepADomainsWholeValue},
		{Name: "Update_BindsADocumentsBytesAsText", Covers: []kit.Capability{kit.MergePatch}, Run: updatesBindADocumentsBytesAsText},

		{Name: "CatalogCheck_MatchesALiveUniqueToItsPartialIndex", Covers: []kit.Capability{kit.LiveUniqueConstraints}, Run: catalogLiveUniques},
		{Name: "LiveUnique_ConflictsWithLiveRowsAlone", Covers: []kit.Capability{kit.LiveUniqueConstraints, kit.SoftDeletes, kit.Restores}, Run: liveUniqueConflicts},
		{Name: "LiveUnique_UpsertsConflictWithLiveRowsAlone", Covers: []kit.Capability{kit.LiveUniqueConstraints, kit.Upserts}, Run: liveUniqueUpserts},

		{Name: "MembershipPairs_Bounded", Covers: []kit.Capability{kit.RelationWrites, kit.Creates}, Run: membershipPairsBounded},

		{Name: "MembershipWrites_StampTheOwner", Covers: []kit.Capability{kit.RelationWrites, kit.Lifecycle, kit.Versions, kit.Stamps}, Run: membershipWritesStampTheOwner},
		{Name: "MembershipWrites_LeaveWhatTheyDoNotMove", Covers: []kit.Capability{kit.RelationWrites, kit.Lifecycle, kit.Versions, kit.SkipUnchanged}, Run: membershipWritesLeaveWhatTheyDoNotMove},
		{Name: "Memberships_MoveTheRowAPairSpells", Covers: []kit.Capability{kit.RelationWrites}, Run: membershipsMoveTheRowAPairSpells},
		{Name: "MembershipWrites_OfOneTransaction", Covers: []kit.Capability{kit.RelationWrites, kit.Lifecycle, kit.Versions}, Run: membershipWritesOfOneTransaction},
		{Name: "MembershipWrites_StampOnlyTheRowsThatMove", Covers: []kit.Capability{kit.RelationWrites, kit.Lifecycle, kit.Versions}, Run: membershipWritesStampOnlyTheRowsThatMove},

		{Name: "CatalogCheck_HoldsTheReferences", Covers: []kit.Capability{kit.References}, Run: catalogHoldsTheReferences},
		{Name: "References_HoldTheRowsTheyName", Covers: []kit.Capability{kit.References, kit.Tenants}, Run: referencesHoldTheRowsTheyName},
		{Name: "References_NameTheirMembers", Covers: []kit.Capability{kit.References}, Run: referenceNamesItsMembers},
		{Name: "References_RestrictTheRowsTheyName", Covers: []kit.Capability{kit.References, kit.DeleteRules}, Run: referencesRestrictTheRowsTheyName},
		{Name: "References_PolicyScopedNamesAnyTenantsRow", Covers: []kit.Capability{kit.References}, Run: referencesPolicyScopedNamesAnyTenantsRow},
		{Name: "References_UnenforcedWritesAnyRow", Covers: []kit.Capability{kit.References}, Run: referencesUnenforcedWritesAnyRow},
		{Name: "References_ByAUniqueHoldingTheTenant", Covers: []kit.Capability{kit.References}, Run: referencesByAUniqueHoldingTheTenant},

		{Name: "RelationWrites_KeysBeyondStorage", Covers: []kit.Capability{kit.RelationWrites}, Run: relationWritesKeysBeyondStorage},
		{Name: "RelationWrites_TablesNamedAsAliases", Covers: []kit.Capability{kit.RelationWrites}, Run: relationWritesTablesNamedAsAliases},

		{Name: "Replace_InTheCallersTransaction", Covers: []kit.Capability{kit.Replaces, kit.ProviderTx}, Run: replaceInTheCallersTransaction},

		{Name: "Create_OnConflictSkips", Covers: []kit.Capability{kit.Upserts, kit.UniqueConstraints, kit.Tenants}, Run: createOnConflictSkips},
		{Name: "Create_OnConflictMerges", Covers: []kit.Capability{kit.Upserts, kit.Stamps, kit.SkipUnchanged, kit.ReplaceHolds}, Run: createOnConflictMerges},
		{Name: "Create_OnConflictHidesNoRow", Covers: []kit.Capability{kit.Upserts, kit.SoftDeletes, kit.Restores, kit.CreatePolicies}, Run: createOnConflictHidesNoRow},
		{Name: "Create_OnConflictRefusesBeforeAnyStatement", Covers: []kit.Capability{kit.Upserts, kit.GeneratedKeys, kit.CreateBatches}, Run: createOnConflictRefusesBeforeAnyStatement},
		{Name: "Create_OnConflictOnNullsThatConflict", Only: []kit.Kind{kit.Postgres}, Covers: []kit.Capability{kit.Upserts, kit.UniqueConstraints, kit.LiveUniqueConstraints}, Run: createOnConflictOnNullsThatConflict},
		{Name: "Create_OnConflictResolvesRaces", Covers: []kit.Capability{kit.Upserts}, Run: createOnConflictResolvesRaces},
		{Name: "Create_OnConflictInsertsInTheTargetsOrder", Only: []kit.Kind{kit.Postgres}, Covers: []kit.Capability{kit.Upserts}, Run: createOnConflictInsertsInTheTargetsOrder},
		{Name: "Create_OnConflictComparesAsTheTargetDoes", Covers: []kit.Capability{kit.Upserts, kit.UniqueConstraints, kit.LiveUniqueConstraints, kit.ReplaceHolds}, Run: createOnConflictComparesAsTheTargetDoes},
		{Name: "Create_OnConflictAsksNothingOfABytewiseTarget", Covers: []kit.Capability{kit.Upserts}, Run: createOnConflictAsksNothingOfABytewiseTarget},
		{Name: "Create_OnConflictInsertsInTheOrderTheTargetSorts", Only: []kit.Kind{kit.Postgres}, Covers: []kit.Capability{kit.Upserts}, Run: createOnConflictInsertsInTheOrderTheTargetSorts},
		{Name: "Create_OnConflictRefusesATargetItsIndexTellsApart", Only: []kit.Kind{kit.SQLite, kit.Postgres}, Covers: []kit.Capability{kit.Upserts}, Run: createOnConflictRefusesATargetItsIndexTellsApart},
		{Name: "Create_OnConflictTakesAsManyStatements", Covers: []kit.Capability{kit.Upserts, kit.Batches}, Run: createOnConflictTakesAsManyStatements},
		{Name: "Create_OnConflictWritesThePairs", Covers: []kit.Capability{kit.Upserts, kit.DatabaseFills, kit.CreateRelations, kit.RelationWrites}, Run: createOnConflictWritesThePairs},

		{Name: "BuildReplace_DescribesWhatRuns", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces, kit.ReplaceHolds, kit.SkipUnchanged}, Run: buildReplaceDescribesWhatRuns},
		{Name: "Replace_ByTheServer", Covers: []kit.Capability{kit.Replaces}, Run: replacedBy(byReplace, replaceByTheServer)},
		{Name: "Replace_ByTheServersMembers", Covers: []kit.Capability{kit.Replaces, kit.ReplaceHolds}, Run: replacedBy(byReplace, replaceByTheServersMembers)},
		{Name: "Replace_TakesTheKeyItIsAddressedBy", Covers: []kit.Capability{kit.Replaces, kit.ReplaceHolds, kit.SQLBuilders}, Run: replaceTakesTheKeyItIsAddressedBy},
		{Name: "Replace_HoldsWhatItDoesNotWrite", Covers: []kit.Capability{kit.ReplaceHolds}, Run: replacedBy(byReplace, replaceHoldsWhatItDoesNotWrite)},
		{Name: "Replace_HoldsANullItCannotClear", Covers: []kit.Capability{kit.ReplaceHolds}, Run: replacedBy(byReplace, replaceHoldsANullItCannotClear)},
		{Name: "Replace_HoldsItsResetsToThePolicy", Covers: []kit.Capability{kit.Replaces}, Run: replacedBy(byReplace, replaceHoldsItsResetsToThePolicy)},
		{Name: "Replace_RouteHoldsItsResetsToThePolicy", Covers: []kit.Capability{kit.Replaces}, Run: replaceRouteHoldsItsResetsToThePolicy},
		{Name: "Replace_KeepsWhatNoResponseCarries", Covers: []kit.Capability{kit.Replaces}, Run: replacedBy(byReplace, replaceKeepsWhatNoResponseCarries)},
		{Name: "Replace_LeavesWhatOnlyItsPatchesWrite", Covers: []kit.Capability{kit.ReplaceHolds}, Run: replacedBy(byReplace, replaceLeavesWhatOnlyItsPatchesWrite)},
		{Name: "Replace_NeverCreates", Covers: []kit.Capability{kit.Replaces, kit.Tenants, kit.SoftDeletes}, Run: replacedBy(byReplace, replaceNeverCreates)},
		{Name: "Replace_ResetsWhatTheBodyLeavesOut", Covers: []kit.Capability{kit.Replaces, kit.Lifecycle, kit.Stamps}, Run: replacedBy(byReplace, replaceResetsWhatTheBodyLeavesOut)},
		{Name: "Replace_SkipsWhatItLeaves", Covers: []kit.Capability{kit.Replaces, kit.SkipUnchanged}, Run: replacedBy(byReplace, replaceSkipsWhatItLeaves)},
		{Name: "ReplacePlan_ByTheServer", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces}, Run: replacedBy(byPlan, replaceByTheServer)},
		{Name: "ReplacePlan_ByTheServersMembers", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces, kit.ReplaceHolds}, Run: replacedBy(byPlan, replaceByTheServersMembers)},
		{Name: "ReplacePlan_HoldsWhatItDoesNotWrite", Covers: []kit.Capability{kit.SQLBuilders, kit.ReplaceHolds}, Run: replacedBy(byPlan, replaceHoldsWhatItDoesNotWrite)},
		{Name: "ReplacePlan_HoldsANullItCannotClear", Covers: []kit.Capability{kit.SQLBuilders, kit.ReplaceHolds}, Run: replacedBy(byPlan, replaceHoldsANullItCannotClear)},
		{Name: "ReplacePlan_HoldsItsResetsToThePolicy", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces}, Run: replacedBy(byPlan, replaceHoldsItsResetsToThePolicy)},
		{Name: "ReplacePlan_KeepsWhatNoResponseCarries", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces}, Run: replacedBy(byPlan, replaceKeepsWhatNoResponseCarries)},
		{Name: "ReplacePlan_LeavesWhatOnlyItsPatchesWrite", Covers: []kit.Capability{kit.SQLBuilders, kit.ReplaceHolds}, Run: replacedBy(byPlan, replaceLeavesWhatOnlyItsPatchesWrite)},
		{Name: "ReplacePlan_NeverCreates", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces, kit.Tenants, kit.SoftDeletes}, Run: replacedBy(byPlan, replaceNeverCreates)},
		{Name: "ReplacePlan_ResetsWhatTheBodyLeavesOut", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces, kit.Lifecycle, kit.Stamps}, Run: replacedBy(byPlan, replaceResetsWhatTheBodyLeavesOut)},
		{Name: "ReplacePlan_SkipsWhatItLeaves", Covers: []kit.Capability{kit.SQLBuilders, kit.Replaces, kit.SkipUnchanged}, Run: replacedBy(byPlan, replaceSkipsWhatItLeaves)},
		{Name: "BuildGet_DescribesWhatRuns", Covers: []kit.Capability{kit.SQLBuilders, kit.Gets, kit.GetRelations, kit.Existence, kit.LockingReads}, Run: buildGetDescribesWhatRuns},
	}
	return cases
}
