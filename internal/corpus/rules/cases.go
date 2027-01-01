//go:build integration

// Package rules holds the corpus's cases of the rules a write is held to:
// those the members of a typed document declare, under a create, a replace
// and each JSON Patch operation, and those a row's columns declare, a
// column that is a list of structs among them.
package rules

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "ColumnRules_CountAListOfStructs", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.Findings}, Run: columnRulesCountAListOfStructs},

		{Name: "ColumnRules_DefaultPerOperation", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.PatchOp(patch.PatchOpRemove), kit.PatchOp(patch.PatchOpReplace)}, Run: columnRulesDefaultPerOperation},
		{Name: "ColumnRules_RequiredPerOperation", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.PatchOp(patch.PatchOpRemove), kit.PatchOp(patch.PatchOpReplace), kit.PatchOp(patch.PatchOpAdd), kit.PatchOp(patch.PatchOpMove)}, Run: columnRulesRequiredPerOperation},
		{Name: "ColumnRules_DefineRefusals", Run: columnRulesDefineRefusals},

		{Name: "MemberRules_DefaultAndRequirePerOperation", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch}, Run: memberRulesDefaultAndRequirePerOperation},
		{Name: "MemberRules_HoldNestedListsAndMaps", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesHoldNestedListsAndMaps},
		{Name: "MemberRules_KeepPatchRequiredMembers", Covers: []kit.Capability{kit.DocumentMembers, kit.MergePatch, kit.Findings}, Run: memberRulesKeepPatchRequiredMembers},
		{Name: "MemberRules_MergeIntoNullFollowsPatch", Covers: []kit.Capability{kit.MergePatch, kit.SkipUnchanged}, Run: memberRulesMergeIntoNullFollowsPatch},
		{Name: "MemberRules_MergeIntoAbsentObjectFollowsPatch", Covers: []kit.Capability{kit.MergePatch, kit.SkipUnchanged}, Run: memberRulesMergeIntoAbsentObjectFollowsPatch},
		{Name: "MemberRules_PolicyJudgesAMergeWrittenWhole", Covers: []kit.Capability{kit.MergePatch, kit.SkipUnchanged}, Run: memberRulesPolicyJudgesAMergeWrittenWhole},
		{Name: "MemberRules_HoldConstraintsOnEveryPath", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesHoldConstraintsOnEveryPath},
		{Name: "MemberRules_CountOnlyAListThatIsThere", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings, kit.PatchOp(patch.PatchOpRemove)}, Run: memberRulesCountOnlyAListThatIsThere},
		{Name: "MemberRules_RefuseWhatTheTypeDoesNotTake", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesRefuseWhatTheTypeDoesNotTake},
		{Name: "MemberRules_HoldAnArrayToItsLength", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesHoldAnArrayToItsLength},
		{Name: "MemberRules_OpenAFixedSizeArrayLeftOut", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesOpenAFixedSizeArrayLeftOut},
		{Name: "MemberRules_NeedADateValue", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces, kit.MergePatch, kit.DocumentMembers, kit.Findings}, Run: memberRulesNeedADateValue},
		{Name: "MemberRules_MergeLeavesWhatItDoesNotName", Covers: []kit.Capability{kit.MergePatch, kit.Findings}, Run: memberRulesMergeLeavesWhatItDoesNotName},
		{Name: "MemberRules_DefineRefusals", Run: memberRulesDefineRefusals},

		{Name: "TypedMembers_WriteTheMemberWhole", Covers: []kit.Capability{kit.DocumentMembers, kit.Findings}, Run: typedMembersWriteTheMemberWhole},
		{Name: "TypedMembers_DropAMemberARemoveEmpties", Covers: []kit.Capability{kit.DocumentMembers, kit.MergePatch, kit.Findings}, Run: typedMembersDropAMemberARemoveEmpties},
		{Name: "TypedMembers_MoveHoldsItsSourceAsARemove", Covers: []kit.Capability{kit.DocumentMembers, kit.Findings, kit.PatchOp(patch.PatchOpMove)}, Run: typedMembersMoveHoldsItsSourceAsARemove},
		{Name: "TypedMembers_SpellNumbersAsTheTypeDoes", Covers: []kit.Capability{kit.DocumentMembers}, Run: typedMembersSpellNumbersAsTheTypeDoes},
		{Name: "TypedMembers_FoldNamesInAValue", Covers: []kit.Capability{kit.DocumentMembers}, Run: typedMembersFoldNamesInAValue},
		{Name: "TypedMembers_NameARemedyThatWorks", Covers: []kit.Capability{kit.DocumentMembers, kit.MergePatch}, Run: typedMembersNameARemedyThatWorks},
		{Name: "TypedMembers_MergeReplacesAValueThatCodesItself", Covers: []kit.Capability{kit.MergePatch, kit.SkipUnchanged}, Run: typedMembersMergeReplacesAValueThatCodesItself},

		{Name: "TypedWrites_StoreWhatTheTypeWrites", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces}, Run: typedWritesStoreWhatTheTypeWrites},
		{Name: "TypedWrites_UpsertsWriteEachMemberWhole", Covers: []kit.Capability{kit.Upserts, kit.Replaces}, Run: typedWritesUpsertsWriteEachMemberWhole},
		{Name: "TypedWrites_ValidateWhatTheTypeWrites", Covers: []kit.Capability{kit.Creates, kit.Replaces}, Run: typedWritesValidateWhatTheTypeWrites},
		{Name: "TypedWrites_DefaultWhatTheTypeWrites", Covers: []kit.Capability{kit.Creates, kit.Replaces}, Run: typedWritesDefaultWhatTheTypeWrites},
		{Name: "TypedWrites_MergeIntoNullWritesWhole", Covers: []kit.Capability{kit.MergePatch, kit.Batches, kit.SkipUnchanged}, Run: typedWritesMergeIntoNullWritesWhole},
		{Name: "TypedWrites_TakeNullsTheTypeHoldsNoneAsNoValue", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces}, Run: typedWritesTakeNullsTheTypeHoldsNoneAsNoValue},
		{Name: "TypedWrites_RefuseNullForANonNullableDocument", Covers: []kit.Capability{kit.Creates, kit.Replaces, kit.MergePatch}, Run: typedWritesRefuseNullForANonNullableDocument},
	}
	return cases
}
