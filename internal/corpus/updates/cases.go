//go:build integration

// Package updates holds the corpus's cases of changing stored rows:
// updates and JSON and merge patches, their statements and their agreement
// with patch's Applier over the stored row, conditional and concurrent
// writes, quarry.Judge, stamps, and the inserts and deletes run through
// the executor's write seam.
package updates

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "ChangedCondition_StaysInTheTenant", Run: changedConditionStaysInTheTenant},

		{Name: "Version_MovesWithEachWrite", Covers: []kit.Capability{kit.Versions}, Run: versionMovesWithEachWrite},
		{Name: "ForUpdate_LocksTheRows", Covers: []kit.Capability{kit.LockingReads}, Run: forUpdateLocksTheRows},
		{Name: "ForUpdate_HoldsOtherWriters", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.LockingReads}, Run: forUpdateHoldsOtherWriters},
		{Name: "Transact_CommitsOrRollsBack", Covers: []kit.Capability{kit.Transact}, Run: transactCommitsOrRollsBack},
		{Name: "Transact_RunsAgainOnlyWhereThePolicyDoes", Covers: []kit.Capability{kit.Transact}, Run: transactRunsAgainOnlyWhereThePolicyDoes},
		{Name: "Transact_RunsAgainAfterALostRace", Only: []kit.Kind{kit.Cockroach}, Covers: []kit.Capability{kit.Transact}, Run: transactRunsAgainAfterALostRace},

		{Name: "Conditional_WritesSerialize", Covers: []kit.Capability{kit.LockingReads, kit.ConditionalWrites}, Run: conditionalWritesSerialize},
		{Name: "Conditional_RefusesAStaleTag", Covers: []kit.Capability{kit.ConditionalWrites}, Run: conditionalRefusesAStaleTag},
		{Name: "Conditional_NamesTheState", Covers: []kit.Capability{kit.ConditionalWrites, kit.RowTags}, Run: conditionalNamesTheState},
		{Name: "Conditional_OnTheRoutes", Covers: []kit.Capability{kit.ConditionalWrites}, Run: conditionalOnTheRoutes},
		{Name: "Conditional_ExpectsAVersion", Covers: []kit.Capability{kit.ConditionalWrites, kit.ExpectedValues}, Run: conditionalExpectsAVersion},
		{Name: "Expect_HoldsEachWriteToItsRow", Covers: []kit.Capability{kit.ExpectedValues}, Run: expectHoldsEachWriteToItsRow},
		{Name: "Expect_NullHoldsAColumnWithoutAValue", Covers: []kit.Capability{kit.ExpectedValues}, Run: expectNullHoldsAColumnWithoutAValue},
		{Name: "Expect_BatchNamesItsStaleRows", Covers: []kit.Capability{kit.ExpectedValues, kit.Batches}, Run: expectBatchNamesItsStaleRows},
		{Name: "Expect_BatchJudgesAsAnUpdateDoes", Covers: []kit.Capability{kit.ExpectedValues, kit.Batches}, Run: expectBatchJudgesAsAnUpdateDoes},
		{Name: "Expect_SendsNoStatementMore", Covers: []kit.Capability{kit.ExpectedValues}, Run: expectSendsNoStatementMore},
		{Name: "Expect_IsRefusedWhereItCannotHold", Covers: []kit.Capability{kit.ExpectedValues}, Run: expectIsRefusedWhereItCannotHold},
		{Name: "Expect_PlansCompareTheColumn", Covers: []kit.Capability{kit.ExpectedValues, kit.SQLBuilders}, Run: expectPlansCompareTheColumn},
		{Name: "Expect_LetsOneWriterThrough", Covers: []kit.Capability{kit.ExpectedValues}, Run: expectLetsOneWriterThrough},
		{Name: "RowTags_NameTheState", Covers: []kit.Capability{kit.RowTags}, Run: rowTagsNameTheState},
		{Name: "RowTags_DigestWhatTheScopeRelates", Covers: []kit.Capability{kit.RowTags}, Run: rowTagsDigestWhatTheScopeRelates},
		{Name: "WithTransaction_CommitsTheApplicationsRowWithTheWrite", Covers: []kit.Capability{kit.ApplicationWrites}, Run: applicationsRowCommitsWithTheWrite},
		{Name: "WithTransaction_InTheDriversOwnTransaction", Covers: []kit.Capability{kit.ApplicationWrites, kit.ApplicationTx}, Run: routesWriteInTheDriversTransaction},
		{Name: "WithTransaction_AnswersWithTheWritesError", Covers: []kit.Capability{kit.ApplicationWrites}, Run: routesAnswerWithTheWritesError},
		{Name: "WithTransaction_CalledAgainForEachAttempt", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.ApplicationWrites, kit.Transact}, Run: applicationIsCalledForEachAttempt},
		{Name: "Conditional_CommitsTheHandlersOwnStatement", Covers: []kit.Capability{kit.ApplicationWrites, kit.ConditionalWrites}, Run: conditionalCommitsTheHandlersStatement},
		{Name: "RowTags_ExcludeServerFields", Covers: []kit.Capability{kit.RowTags, kit.ConditionalWrites}, Run: rowTagsExcludeServerFields},
		{Name: "RowTags_AnUnencodableAnswerCarriesNone", Run: unencodableAnswersCarryNoTag},

		{Name: "Definition_BindsEachProvider", Run: definitionBindsEachProvider},
		{Name: "LifecycleColumns_OnUpdate", Covers: []kit.Capability{kit.Lifecycle}, Run: lifecycleColumnsOnUpdate},
		{Name: "WriteLimits_BoundUpdates", Covers: []kit.Capability{kit.WriteLimits}, Run: writeLimitsBoundUpdates},

		{Name: "ServerPatch_WritesWholeMembers", Covers: []kit.Capability{kit.ServerPatches, kit.MergePatch, kit.RelationWrites}, Run: serverPatchWritesWholeMembers},
		{Name: "ServerPatch_RefusesByMember", Covers: []kit.Capability{kit.ServerPatches}, Run: serverPatchRefusesByMember},
		{Name: "RequireAll_RefusesAMissingKey", Covers: []kit.Capability{kit.RequiredKeys, kit.Restores, kit.Deletes, kit.HardDeletes}, Run: requireAllRefusesAMissingKey},
		{Name: "RequireAll_SendsNoStatementMore", Covers: []kit.Capability{kit.RequiredKeys}, Run: requireAllSendsNoStatementMore},
		{Name: "RequireAll_PassesWhatNamesNoKey", Covers: []kit.Capability{kit.RequiredKeys, kit.Judges}, Run: requireAllPassesWhatNamesNoKey},

		{Name: "DropEmptyMember_DropsOnlyAnEmptyMember", Run: dropEmptyMemberDropsOnlyAnEmptyMember},

		{Name: "Judge_RefusalWritesNothing", Covers: []kit.Capability{kit.Judges, kit.Batches, kit.Replaces, kit.Restores}, Run: judgeRefusalWritesNothing},
		{Name: "Judge_SeesTheRowsTheUpdateReturns", Covers: []kit.Capability{kit.Judges}, Run: judgeSeesTheRowsTheUpdateReturns},
		{Name: "Judge_SeesTimestampsAsTheDatabaseHoldsThem", Covers: []kit.Capability{kit.Judges}, Run: judgeSeesTimestampsAsTheDatabaseHoldsThem},
		{Name: "Judge_SeesReplacesAndRestores", Covers: []kit.Capability{kit.Judges, kit.Replaces, kit.Restores}, Run: judgeSeesReplacesAndRestores},
		{Name: "Judge_HoldsWritersOneAfterTheOther", Covers: []kit.Capability{kit.Judges}, Run: judgeHoldsWritersOneAfterTheOther},
		{Name: "Judge_SendsNoStatementMore", Covers: []kit.Capability{kit.Judges, kit.SkipUnchanged}, Run: judgeSendsNoStatementMore},
		{Name: "Judge_DecidesFindings", Covers: []kit.Capability{kit.Judges, kit.Findings}, Run: judgeDecidesFindings},
		{Name: "Judge_SeesTheDocumentItCannotAccept", Covers: []kit.Capability{kit.Judges, kit.Findings, kit.MergePatch, kit.DocumentMembers}, Run: judgeSeesTheDocumentItCannotAccept},
		{Name: "Judge_ThroughRoutes", Covers: []kit.Capability{kit.Judges, kit.Findings, kit.Replaces, kit.Restores}, Run: judgeThroughRoutes},
		{Name: "Judge_RunsAgainWithTheUpdate", Only: []kit.Kind{kit.Cockroach}, Covers: []kit.Capability{kit.Judges}, Run: judgeRunsAgainWithTheUpdate},

		{Name: "ArrayAppendKeepsElementTypes", Only: []kit.Kind{kit.SQLite}, Run: arrayAppendKeepsElementTypes},
		{Name: "BuildPatchSQL_ChangePredicate", Run: buildPatchSQLChangePredicate},
		{Name: "BuildPatchSQL_FoldsOrderedOps", Run: buildPatchSQLFoldsOrderedOps},
		{Name: "BuildPatchSQL_Members", Run: buildPatchSQLMembers},
		{Name: "BuildPatchSQL_Merge", Run: buildPatchSQLMerge},
		{Name: "BuildPatchSQL_SQLiteWritesAQuoteOrBackslashInAMember", Only: []kit.Kind{kit.SQLite}, Run: buildPatchSQLSQLiteWritesAQuoteOrBackslashInAMember},
		{Name: "PatchOperations", Covers: kit.PatchOps(patch.Ops()...), Run: patchOperations},
		{Name: "Patch_NullableWrapperColumns", Run: patchNullableWrapperColumns},
		{Name: "PathLabels_ReachTheMemberEncodingJSONNames", Run: pathLabelsReachTheMemberEncodingJSONNames},

		{Name: "Applier_AgreesWithTheDatabase", Run: applierAgreesWithTheDatabase},
		{Name: "Applier_FailingMemberOperationAgreesWithTheDatabase", Run: applierFailingMemberOperationAgreesWithTheDatabase},
		{Name: "Applier_MergesIntoARawMessageMember", Run: applierMergesIntoARawMessageMember},

		{Name: "RenderRelationOp_Executes", Run: renderRelationOpExecutes},
		{Name: "RenderRelationOp_FindsKeysByTheirColumnsText", Run: renderRelationOpFindsKeysByTheirColumnsText},
		{Name: "RenderRelationOp_WritesThePairColumnsAlone", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: renderRelationOpWritesThePairColumnsAlone},

		{Name: "ComposedPatch_ApplyAgreesWithTheDatabase", Covers: kit.PatchOps(patch.Ops()...), Run: composedPatchApplyAgreesWithTheDatabase},

		{Name: "BuildUpdate_AnEmptyPatchIsAScopedRead", Run: buildUpdateAnEmptyPatchIsAScopedRead},
		{Name: "BuildUpdate_ChangesOnlyTheScopedTargetRows", Run: buildUpdateChangesOnlyTheScopedTargetRows},
		{Name: "BuildUpdate_ColumnsAndRelationsTogether", Run: buildUpdateColumnsAndRelationsTogether},
		{Name: "BuildUpdate_Increments", Covers: []kit.Capability{kit.Counters}, Run: buildUpdateIncrements},
		{Name: "BuildUpdate_RelationChangeLocksItsOwners", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: buildUpdateRelationChangeLocksItsOwners},
		{Name: "BuildUpdate_RelationsChangeOnlyTheRowsTheOwnerMatched", Run: buildUpdateRelationsChangeOnlyTheRowsTheOwnerMatched},
		{Name: "BuildUpdate_Stamps", Covers: []kit.Capability{kit.Stamps, kit.DatabaseStamps}, Run: buildUpdateStamps},
		{Name: "MergePatch_MapKeys", Covers: []kit.Capability{kit.MergePatch}, Run: mergePatchMapKeys},
		{Name: "PathPatches", Covers: []kit.Capability{kit.DocumentMembers}, Run: pathPatches},
		{Name: "SkipUnchanged_Relations", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedRelations},
		{Name: "SkipUnchanged_RowKeys", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedRowKeys},
		{Name: "SkipUnchanged_WritesOnlyRowsThePatchChanges", Covers: []kit.Capability{kit.SkipUnchanged}, Run: skipUnchangedWritesOnlyRowsThePatchChanges},
		{Name: "TypedMergePatchPreservesSiblings", Covers: []kit.Capability{kit.MergePatch}, Run: typedMergePatchPreservesSiblings},
		{Name: "UpdateBatchDatabase", Covers: []kit.Capability{kit.Batches, kit.DatabaseStamps}, Run: updateBatchDatabase},
		{Name: "UpdateBatch_CanonicalKeys", Covers: []kit.Capability{kit.Batches}, Run: updateBatchCanonicalKeys},
		{Name: "UpdateBatch_WritesEachRowAsAnUpdateDoes", Covers: []kit.Capability{kit.Batches, kit.MergePatch, kit.DocumentMembers, kit.SkipUnchanged}, Run: updateBatchWritesEachRowAsAnUpdateDoes},
		{Name: "UpdateBatch_MissingTargetNamesItsResourceOnce", Run: updateBatchMissingTargetNamesItsResourceOnce},
		{Name: "UpdateClock_MembershipAtThePlansInstant", Run: updateClockMembershipAtThePlansInstant},
		{Name: "Update_Members", Covers: []kit.Capability{kit.DocumentMembers}, Run: updateMembers},

		{Name: "UpdatedAt_StepsPastTheStoredStamp", Covers: []kit.Capability{kit.Lifecycle, kit.Stamps, kit.Batches, kit.Replaces}, Run: updatedAtStepsPastTheStoredStamp},
		{Name: "UpdatedAt_OrdersWritersByTheRow", Covers: []kit.Capability{kit.Lifecycle}, Run: updatedAtOrdersWritersByTheRow},
		{Name: "UpdatedAt_StepsByTheColumnsResolution", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.Lifecycle}, Run: updatedAtStepsByTheColumnsResolution},

		{Name: "CatalogCheck_RefusesAUniqueTheSchemaLacks", Covers: []kit.Capability{kit.UniqueConstraints}, Run: catalogUniqueRefusals},
		{Name: "Delete_ReturnsTheRows", Run: deleteReturnsTheRows},
		{Name: "Insert_ChunksAtTheParameterBudget", Run: insertChunksAtTheParameterBudget},
		{Name: "Insert_Conflicts", Covers: []kit.Capability{kit.UniqueConstraints}, Run: insertConflicts},
		{Name: "Insert_DatabaseKeys", Run: insertDatabaseKeys},
		{Name: "Insert_ReturnsTheRows", Run: insertReturnsTheRows},
		{Name: "Insert_StoresEveryKind", Run: insertStoresEveryKind},
		{Name: "Update_UniqueConflicts", Covers: []kit.Capability{kit.UniqueConstraints}, Run: updateUniqueConflicts},
		{Name: "WriteStages", Run: writeStages},
		{Name: "Writes_InTheCallersTransaction", Run: writesInTheCallersTransaction},
	}
	return cases
}
