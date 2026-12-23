package quarry

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/observe"
)

// Key is a row's key: a value per key column, in the order PrimaryKey
// names the columns. A one-column key holds one value.
type Key = core.Key

// Operation is a request: a verb a resource serves, and the request a
// stage is part of (observe.Operation).
type Operation = observe.Operation

// The verbs a resource serves a client, which Operations names and the
// schema document lists (observe.OperationList…). The operations only a
// stage reports, such as a query or a transaction, are observe's.
const (
	OperationList    = observe.OperationList
	OperationFacets  = observe.OperationFacets
	OperationGet     = observe.OperationGet
	OperationCreate  = observe.OperationCreate
	OperationReplace = observe.OperationReplace
	OperationUpdate  = observe.OperationUpdate
	OperationDelete  = observe.OperationDelete
	OperationRestore = observe.OperationRestore
)

// Scope is what the server decides about a list; nothing in it comes from
// the request.
type Scope struct {
	// Tenant holds rows, and tenant-scoped relation junctions, to one tenant.
	// Required for a resource with a tenant column, unless Governance is
	// set. It is the tenant key's text, normalized once to the type of
	// every tenant column the resource reaches: the key of a string column,
	// a UUID's canonical text, or an integer's decimal digits ("44"). Text
	// one of them cannot hold is ErrTenantInvalid.
	Tenant string
	// Governance, when set and not empty (filter.PolicyConstraints.IsEmpty:
	// no constraint at any depth), replaces the tenant floor: it decides
	// which rows of which tenants the list reads, grants included
	// (filter.ComposeConstraints). A row's relations are its own tenant's:
	// relation predicates, counts, facets and includes hold every
	// tenant-scoped related row, at every depth, to the tenant of the listed
	// row it hangs from (filtersql.RelationScope.RowTenant), so a granted
	// row of another tenant is filtered and included by its own related
	// rows. Tenant is then not used; on a resource without a tenant column,
	// whose rows have no tenant, relations stay held to Tenant.
	Governance *filter.PolicyConstraints
	// Policy is the authorization constraint, ANDed with everything else.
	// A constraint names a system field, or exactly one of a request field
	// by name, a field without the filter capability by external name, or
	// any field by its column, hidden ones included; a name designating
	// more than one is filter.ErrAmbiguousPolicyField
	// (filter.ResourceSchema.PolicyField).
	Policy *filter.PolicyConstraints
	// Related is the caller's policy for the target table of each
	// policy-scoped relation (PolicyScoped), keyed by table: the related
	// rows a relation predicate may reach. A predicate on such a relation
	// without its table's policy is filtersql.ErrRelatedPolicyRequired.
	Related map[string]*filter.PolicyConstraints
	// IncludeDeleted shows soft-deleted rows.
	IncludeDeleted bool
}
