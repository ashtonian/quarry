//go:build integration

// Package reads holds the corpus's cases of reading rows: lists, gets,
// counts and totals, filters of every operator and type, search, geo
// measures against PostGIS, facets, field masks, scans into a row type,
// typed queries, and the application's own statements and builders.
package reads

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "QueryStatement_ScansItsRows", Covers: []kit.Capability{kit.Statements}, Run: queryStatementScansItsRows},
		{Name: "SQLBuilders_CompileEveryVerb", Covers: []kit.Capability{kit.SQLBuilders}, Run: sqlBuildersCompileEveryVerb},

		{Name: "BuildBaseConstraints_FailClosedWithoutATenant", Run: buildBaseConstraintsFailClosedWithoutATenant},
		{Name: "ComposeConstraints", Run: composeConstraints},
		{Name: "KeyConstraint_EmptySetAdmitsNoRow", Run: keyConstraintEmptySetAdmitsNoRow},
		{Name: "KeyConstraint_SelectsWholeKeys", Run: keyConstraintSelectsWholeKeys},
		{Name: "KeyNumberConstraint", Covers: []kit.Capability{kit.FieldPolicies}, Run: keyNumberConstraint},
		{Name: "ElementConstraint", Covers: []kit.Capability{kit.FieldPolicies}, Run: elementConstraint},
		{Name: "PolicyStoredValues", Run: policyStoredValues},

		{Name: "Exists_AgreesWithGet", Covers: []kit.Capability{kit.Existence, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies, kit.ProviderTx}, Run: existsAgreesWithGet},
		{Name: "Count_IsTheListsTotal", Covers: []kit.Capability{kit.Counts, kit.Totals, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies}, Run: countIsTheListsTotal},
		{Name: "Count_UpToStopsAtItsBound", Covers: []kit.Capability{kit.Counts}, Run: countUpToStopsAtItsBound},

		{Name: "OffsetPaging_ListsSkipRows", Covers: []kit.Capability{kit.OffsetPages, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies, kit.Includes, kit.Expansions, kit.Facets}, Run: offsetLists},

		{Name: "Groups_ListsGroupAndAggregate", Covers: []kit.Capability{kit.Groups, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies, kit.SQLBuilders}, Run: groupedLists},

		{Name: "Facet_TablesNamedAsAliases", Covers: []kit.Capability{kit.RelationFacets}, Run: facetTablesNamedAsAliases},

		{Name: "ArrayMatrix", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeArray)}, Run: arrayMatrix},
		{Name: "BuildFacetQuery_RelationFacet_KeysByCodePoint", Covers: []kit.Capability{kit.RelationFacets}, Run: buildFacetQueryRelationFacetKeysByCodePoint},
		{Name: "BuildFacetQuery_RelationFacet_NumbersTieByValue", Run: buildFacetQueryRelationFacetNumbersTieByValue},
		{Name: "BuildFacetQuery_RelationFacet_PairsOfNoKey", Run: buildFacetQueryRelationFacetPairsOfNoKey},
		{Name: "BuildFacetQuery_RelationFacet_TargetKeyOfSeveralColumns", Run: buildFacetQueryRelationFacetTargetKeyOfSeveralColumns},
		{Name: "BuildFacetQuery_RelationFacets_OwnKeyEach", Run: buildFacetQueryRelationFacetsOwnKeyEach},
		{Name: "BuildFacetQuery_RoundTrip_BooleanKeysAreJSONLiterals", Run: buildFacetQueryRoundTripBooleanKeysAreJSONLiterals},
		{Name: "BuildFacetQuery_RoundTrip_FacetFrom", Run: buildFacetQueryRoundTripFacetFrom},
		{Name: "BuildFacetQuery_RoundTrip_ListElements", Run: buildFacetQueryRoundTripListElements},
		{Name: "BuildFacetQuery_RoundTrip_NumbersTieByValue", Run: buildFacetQueryRoundTripNumbersTieByValue},
		{Name: "BuildFacetQuery_RoundTrip_Order", Covers: []kit.Capability{kit.Facets}, Run: buildFacetQueryRoundTripOrder},
		{Name: "BuildFacetQuery_RoundTrip_PerFacetLimit", Run: buildFacetQueryRoundTripPerFacetLimit},
		{Name: "BuildFacetQuery_RoundTrip_TenantScoped", Run: buildFacetQueryRoundTripTenantScoped},
		{Name: "NumberKeys", Run: numberKeys},
		{Name: "RangeFacet_FractionalBounds", Covers: []kit.Capability{kit.Facets}, Run: rangeFacetFractionalBounds},
		{Name: "PathFacets", Covers: []kit.Capability{kit.PathFacets}, Run: pathFacets},

		{Name: "DecimalMatrix", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeDecimal), kit.Facets}, Run: decimalMatrix},
		{Name: "ElementPredicates", Run: elementPredicates},
		{Name: "FilterMatrix", Covers: kit.FiltersOn(core.FieldTypeString, core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal, core.FieldTypeBool, core.FieldTypeTimestamp, core.FieldTypeUUID, core.FieldTypeJSON, core.FieldTypeArray, core.FieldTypeGeo), Run: filterMatrix},
		{Name: "FoldMatrix", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeString)}, Run: foldMatrix},
		{Name: "GeoMatrix", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeGeo)}, Run: geoMatrix},
		{Name: "HasKey", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeJSON)}, Run: hasKey},
		{Name: "JSONIntegerEdges_SameRowsOnEveryBackend", Run: jsonIntegerEdgesSameRowsOnEveryBackend},
		{Name: "LookupSets", Run: lookupSets},
		{Name: "MembershipMatrix", Covers: []kit.Capability{kit.Memberships}, Run: membershipMatrix},
		{Name: "NullOperands", Run: nullOperands},
		{Name: "PathMatrix", Covers: []kit.Capability{kit.JSONPaths}, Run: pathMatrix},
		{Name: "PolicyMatrix", Covers: []kit.Capability{kit.FieldPolicies}, Run: policyMatrix},
		{Name: "QuotedMatrix", Run: quotedMatrix},
		{Name: "RefusedLeaf", Run: refusedLeaf},
		{Name: "SetMatrix", Run: setMatrix},
		{Name: "StructAndBinaryFilters", Covers: kit.FiltersOn(core.FieldTypeObject, core.FieldTypeBytes, core.FieldTypeAny), Run: structAndBinaryFilters},

		{Name: "CoveredByMatchesPostGIS", Only: []kit.Kind{kit.Postgres}, Run: coveredByMatchesPostGIS},
		{Name: "CoveredByMatchesPostGISConstantPolygon", Only: []kit.Kind{kit.Postgres}, Run: coveredByMatchesPostGISConstantPolygon},
		{Name: "DistanceMatchesPostGIS", Only: []kit.Kind{kit.Postgres}, Run: distanceMatchesPostGIS},
		{Name: "GeoFilters_CockroachDecidesAsGo", Only: []kit.Kind{kit.Cockroach}, Run: geoFiltersCockroachDecidesAsGo},
		{Name: "GeoFilters_ReadAnyStoredMember", Run: geoFiltersReadAnyStoredMember},

		{Name: "Get_BoundsItsReads", Covers: []kit.Capability{kit.Gets, kit.GetRelations}, Run: getBoundsItsReads},
		{Name: "Get_CarriesIncludesAndExpansions", Covers: []kit.Capability{kit.GetRelations, kit.GetMasks, kit.OneSnapshot}, Run: getCarriesIncludesAndExpansions},
		{Name: "Get_CompositeKeys", Covers: []kit.Capability{kit.Gets, kit.CompositeKeys}, Run: getCompositeKeys},
		{Name: "Get_ReachesWhatAListReaches", Covers: []kit.Capability{kit.Gets, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies, kit.ProviderTx}, Run: getReachesWhatAListReaches},
		{Name: "GetMany_ReadsAPageAStatement", Covers: []kit.Capability{kit.Gets, kit.OneSnapshot}, Run: getManyReadsAPageAStatement},
		{Name: "Get_ReportsTheGetOperation", Covers: []kit.Capability{kit.Gets}, Run: getReportsTheGetOperation},

		{Name: "GovernedLists", Run: governedLists},
		{Name: "GovernedMixedTypes", Run: governedMixedTypes},
		{Name: "ListBodyTransport", Covers: []kit.Capability{kit.ListBodies}, Run: listBodyTransport},
		{Name: "ListPageBounds", Run: listPageBounds},
		{Name: "ListOffsetDoesNotOffsetStandaloneQueries", Run: listOffsetDoesNotOffsetStandaloneQueries},

		{Name: "RequestViewPaths", Run: requestViewPaths},
		{Name: "WidgetLists", Covers: []kit.Capability{kit.Search, kit.SoftDeletes}, Run: widgetLists},

		{Name: "ListPartial_ReadsTheMaskAndWhatThePageNeeds", Covers: []kit.Capability{kit.FieldMasks}, Run: listPartialReadsTheMaskAndWhatThePageNeeds},

		{Name: "List_NamesAScanFailureOnce", Run: listNamesAScanFailureOnce},
		{Name: "RowScanner_AnswersTimestampsInUTC", Run: rowScannerAnswersTimestampsInUTC},
		{Name: "RowScanner_EmbeddedStructs", Run: rowScannerEmbeddedStructs},
		{Name: "RowScanner_RefusesWhatTheRowCannotHold", Run: rowScannerRefusesWhatTheRowCannotHold},
		{Name: "RowScanner_Storage", Run: rowScannerStorage},

		{Name: "SearchSubstring", Covers: []kit.Capability{kit.Search}, Run: searchSubstring},
		{Name: "SearchFolds", Covers: []kit.Capability{kit.Search}, Run: searchFolds},
		{Name: "SearchLanguage", Covers: []kit.Capability{kit.LanguageSearch}, Run: searchLanguage},
		{Name: "SearchLanguage_BesideATextPastItsLimit", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Covers: []kit.Capability{kit.LanguageSearch, kit.Creates, kit.CreateBatches}, Run: searchLanguageBesideATextPastItsLimit},

		{Name: "ServerList_HeldToNoRequestLimit", Run: serverListsAreHeldToNoRequestLimit},
		{Name: "List_FilterForms", Run: listFilterForms},

		{Name: "AggregatedRows_BoundedByTheResource", Covers: []kit.Capability{kit.Facets, kit.RelationFacets, kit.Groups, kit.Tenants, kit.SoftDeletes}, Run: aggregatedRowsBoundedByTheResource},
		{Name: "Predicate_SelectsWhatAListReads", Covers: []kit.Capability{kit.SQLBuilders, kit.Tenants, kit.SoftDeletes, kit.FieldPolicies, kit.Memberships}, Run: predicateSelectsWhatAListReads},
		{Name: "Totals_BoundedByDefault", Covers: []kit.Capability{kit.Totals, kit.Counts}, Run: totalsBoundedByDefault},
		{Name: "Totals_BoundedByTheResource", Covers: []kit.Capability{kit.Totals, kit.Counts}, Run: totalsBoundedByTheResource},

		{Name: "TypedQuery_WalkClock", Run: typedQueryWalkClock},
		{Name: "TypedQuery_Pages", Run: typedQueryPages},
		{Name: "TypedQuery_Relations", Run: typedQueryRelations},
		{Name: "TypedQuery_RowsAlone", Run: typedQueryRowsAlone},
		{Name: "TypedQuery_Matching", Run: typedQueryMatching},
		{Name: "TypedQuery_FacetKeys", Run: typedQueryFacetKeys},
	}
	return cases
}
