//go:build integration

// Package valuers holds the corpus's cases of a column whose struct, map
// or list type writes itself (driver.Valuer): its storage, and the
// filters, sorts and facets that read inside it.
package valuers

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "Valuers_ListsStoreTheirOwnText", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.Batches, kit.Upserts}, Run: listValuersStoreTheirOwnText},
		{Name: "Valuers_ListsLeaveElementsToTheColumn", Run: listValuersLeaveElementsToTheColumn},
		{Name: "Valuers_ElementsAreTheColumnsText", Run: valuersElementsAreTheColumnsText},
		{Name: "Valuers_WriteArrayLiterals", Run: valuersWriteArrayLiterals},

		{Name: "Valuers_WholeWritesStoreWhatValueWrites", Covers: []kit.Capability{kit.Creates, kit.CreateBatches, kit.Upserts, kit.Replaces}, Run: valuersWholeWritesStoreWhatValueWrites},
		{Name: "Valuers_MembersOnlyAsJSON", Covers: []kit.Capability{kit.MergePatch, kit.DocumentMembers}, Run: valuersMembersOnlyAsJSON},

		{Name: "Valuers_FiltersOnMembersOnlyAsJSON", Run: valuersFiltersOnMembersOnlyAsJSON},

		{Name: "Valuers_StorageTagsDeclareJSON", Run: valuersStorageTagsDeclareJSON},
	}
	return cases
}
