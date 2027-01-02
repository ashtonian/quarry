//go:build integration

// Package relations holds the corpus's cases of relations: includes and
// expansions, junction tables under any name and key type, target keys
// compared case-insensitively, keys of every type and of several columns,
// keys within a tenant, and memberships.
package relations

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "Relation_CitextTargetOverATextJunction", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: relationCitextTargetOverATextJunction},

		{Name: "Expand_Caps", Covers: []kit.Capability{kit.Expansions}, Run: expandCaps},
		{Name: "Expand_Governed", Covers: []kit.Capability{kit.Expansions}, Run: expandGoverned},
		{Name: "Expand_Masks", Covers: []kit.Capability{kit.Expansions, kit.FieldMasks}, Run: expandMasks},
		{Name: "Expand_Paths", Covers: []kit.Capability{kit.Expansions, kit.FieldMasks}, Run: expandPaths},
		{Name: "Expand_PathsGoverned", Covers: []kit.Capability{kit.Expansions}, Run: expandPathsGoverned},
		{Name: "Expand_PathsKeyedWithinTenant", Covers: []kit.Capability{kit.Expansions}, Run: expandPathsKeyedWithinTenant},
		{Name: "Expand_PathsOfGets", Covers: []kit.Capability{kit.Expansions}, Run: expandPathsOfGets},
		{Name: "Expand_PathsOfGetsInStatements", Covers: []kit.Capability{kit.Expansions}, Run: expandPathsOfGetsInStatements},
		{Name: "Expand_Relations", Covers: []kit.Capability{kit.Expansions}, Run: expandRelations},
		{Name: "Expand_SelfRelations", Covers: []kit.Capability{kit.Expansions}, Run: expandSelfRelations},

		{Name: "Expand_TablesNamedAsAliases", Covers: []kit.Capability{kit.Expansions, kit.Includes}, Run: expandTablesNamedAsAliases},
		{Name: "Expand_PolicyTablesNamedAsAliases", Covers: []kit.Capability{kit.Expansions, kit.Includes}, Run: expandPolicyTablesNamedAsAliases},

		{Name: "BuildIncludeQuery_TextKeysUseCodePointOrder", Run: buildIncludeQueryTextKeysUseCodePointOrder},
		{Name: "BuildIncludeQuery_PairsOfNoKey", Run: buildIncludeQueryPairsOfNoKey},
		{Name: "RelationE2E_Facet_TenantScoped", Covers: []kit.Capability{kit.RelationFacets}, Run: relationE2EFacetTenantScoped},
		{Name: "RelationE2E_Filter_CrossTenantBlocked", Covers: []kit.Capability{kit.Tenants}, Run: relationE2EFilterCrossTenantBlocked},
		{Name: "RelationE2E_Filter_TenantScopedJunction", Covers: []kit.Capability{kit.RelationFilters}, Run: relationE2EFilterTenantScopedJunction},
		{Name: "Expand_LaterLevelFails", Covers: []kit.Capability{kit.Expansions}, Run: laterExpansionFails},
		{Name: "Includes_OfACollatedKey", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.Includes}, Run: includesOfACollatedKey},
		{Name: "Writes_OfACollatedKey", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.RelationWrites, kit.SkipUnchanged}, Run: writesOfACollatedKey},
		{Name: "Includes_OfALockingGet", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.LockingReads, kit.Includes}, Run: includesOfALockingGetReadAfterItsLock},
		{Name: "Includes_ReadWithTheirPage", Covers: []kit.Capability{kit.Includes}, Run: includesReadWithTheirPage},
		{Name: "RelationE2E_Include_CapPerOwner", Covers: []kit.Capability{kit.Includes}, Run: relationE2EIncludeCapPerOwner},
		{Name: "RelationE2E_Include_TenantScoped", Covers: []kit.Capability{kit.Includes}, Run: relationE2EIncludeTenantScoped},
		{Name: "RelationE2E_Patch_Replace_Add_Remove_Atomic", Run: relationE2EPatchReplaceAddRemoveAtomic},
		{Name: "Relation_TypedEdgesCountOnce", Run: relationTypedEdgesCountOnce},

		{Name: "CompositeKeyPaging", Covers: []kit.Capability{kit.CompositeKeys}, Run: compositeKeyPaging},
		{Name: "CompositeKeyUpdates", Covers: []kit.Capability{kit.CompositeKeys}, Run: compositeKeyUpdates},
		{Name: "KeyTypes", Run: keyTypes},
		{Name: "UUIDKeyRanges", Run: uuidKeyRangesCase},
		{Name: "ValuerKeys", Run: valuerKeys},

		{Name: "CatalogCheck_HoldsTheKey", Run: catalogHoldsTheKey},
		{Name: "UnverifiedKey_OnlyReads", Run: unverifiedKeyOnlyReads},
		{Name: "Get_RefusesAKeySeveralRowsHave", Run: getRefusesARepeatedKey},

		{Name: "Membership_ColumnTypes", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: membershipColumnTypes},
		{Name: "Membership_ProjectsText", Run: membershipProjectsText},
		{Name: "Membership_OfAKey", Covers: []kit.Capability{kit.Memberships}, Run: membershipOfAKey},

		{Name: "CompositeKeyRelations", Covers: []kit.Capability{kit.CompositeKeys, kit.RelationWrites}, Run: compositeKeyRelations},
		{Name: "DeclaredRelations", Covers: []kit.Capability{kit.RelationFilters}, Run: declaredRelations},
		{Name: "DeclaredRelations_Facets", Covers: []kit.Capability{kit.RelationFacets}, Run: declaredRelationsFacets},
		{Name: "DeclaredRelations_Includes", Covers: []kit.Capability{kit.Includes}, Run: declaredRelationsIncludes},
		{Name: "DeclaredRelations_UnknownPolicy", Run: declaredRelationsUnknownPolicy},
		{Name: "DeclaredRelations_Writes", Covers: []kit.Capability{kit.RelationWrites}, Run: declaredRelationsWrites},
		{Name: "RelationAlgebra", Covers: []kit.Capability{kit.RelationFilters}, Run: relationAlgebra},

		{Name: "RelationReads_TargetKeySpellings", Run: relationReadsTargetKeySpellings},
		{Name: "IncludeReads_CitextHasManyOrder", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: includeReadsCitextHasManyOrder},
		{Name: "RelationWrites_TargetKeySpelling", Run: relationWritesTargetKeySpelling},
		{Name: "RelationWrites_ApplyInMemory", Covers: []kit.Capability{kit.RelationWrites}, Run: relationWritesApplyInMemory},

		{Name: "RelationWrites_TenantHeldInTheOwnersKey", Covers: []kit.Capability{kit.RelationWrites, kit.CreateRelations}, Run: relationWritesATenantHeldInTheOwnersKey},
		{Name: "RelationKeys_WithinATenant", Covers: []kit.Capability{kit.RelationFacets, kit.Includes, kit.Expansions, kit.RelationWrites, kit.CreateRelations}, Run: relationKeysWithinATenant},
		{Name: "Restrict_HoldsWhereATriggerClears", Covers: []kit.Capability{kit.DeleteRules}, Only: []kit.Kind{kit.SQLite}, Run: restrictHoldsWhereATriggerClears},
		{Name: "SetNull_KeepsTheTenant", Covers: []kit.Capability{kit.DeleteRules}, Run: setNullKeepsTheTenant},
		{Name: "Tenant_IsTheWholeKey", Covers: []kit.Capability{kit.Tenants}, Run: tenantIsTheWholeKey},
	}
	return cases
}
