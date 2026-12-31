//go:build integration

// Package tenancy holds the corpus's cases of tenancy and policies: what
// each tenancy declaration answers in each scope, tenant keys reached
// through relations, and field and raw policies.
package tenancy

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "PolicyServerFields", Covers: []kit.Capability{kit.FieldPolicies}, Run: policyServerFields},
		{Name: "RawPolicy", Covers: []kit.Capability{kit.RawPolicies}, Run: rawPolicy},
		{Name: "RawPolicy_QuotedDollarIsText", Covers: []kit.Capability{kit.RawPolicies}, Run: rawPolicyQuotedDollarIsText},

		{Name: "Tenancy_EachDeclarationAnswersEachScope", Covers: []kit.Capability{kit.Tenants}, Run: tenancyEachDeclarationAnswersEachScope},
		{Name: "Tenancy_GlobalHoldsItsRelationsToTheTenant", Covers: []kit.Capability{kit.Tenants, kit.Includes, kit.RelationFilters}, Run: tenancyGlobalHoldsItsRelationsToTheTenant},
		{Name: "Tenancy_UnboundIsTheServers", Run: tenancyUnboundIsTheServers},
		{Name: "Tenancy_RequiredRefusesTheUndeclared", Covers: []kit.Capability{kit.Tenants}, Run: tenancyRequiredRefusesTheUndeclared},

		{Name: "IntegerTenantKeys", Covers: []kit.Capability{kit.Tenants}, Run: integerTenantKeys},
		{Name: "IntegerTenantKeys_PairsHoldTheBoundKey", Run: integerTenantKeysPairsHoldTheBoundKey},
		{Name: "TenantKeyGraph", Covers: []kit.Capability{kit.Tenants}, Run: tenantKeyGraph},
	}
	return cases
}
