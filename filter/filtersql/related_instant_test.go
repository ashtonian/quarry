//go:build unit

package filtersql_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// sharedDocsSchema is events, each naming docs whose rows a policy holds.
func sharedDocsSchema() *filter.ResourceSchema {
	id := &filter.FieldSchema{ExternalName: "id", Table: "events", Column: "id", DataType: core.FieldTypeString}
	docs := &filter.FieldSchema{
		ExternalName: "docs", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpSome}, Indexed: true,
		Relation: &core.RelationSchema{
			Kind: core.ManyToMany, JoinTable: "event_docs", SourceColumns: []string{"event_id"}, SourceTypes: textKey(),
			TargetColumns: []string{"doc_id"}, TargetTypes: textKey(), OwnerKey: []string{"id"},
			TargetTable: "docs", TargetKeys: []string{"id"}, Policy: true,
		},
		RelatedBy: []*filter.FieldSchema{id},
		Related: &filter.ResourceSchema{Name: "docs", Fields: map[string]*filter.FieldSchema{
			"shared_at": {ExternalName: "shared_at", Table: "docs", Column: "shared_at", DataType: core.FieldTypeTimestamp, AllowedOperators: []filter.FilterOperator{filter.OpGte}},
		}},
	}
	schema := &filter.ResourceSchema{
		Name: "events", PrimaryKey: []string{"id"},
		Fields: map[string]*filter.FieldSchema{
			"docs":   docs,
			"status": {ExternalName: "status", Table: "events", Column: "status", DataType: core.FieldTypeString, Facetable: true, FacetSchema: &filter.FacetSchema{Type: filter.FacetTerms}},
		},
		SystemFields: map[string]*filter.FieldSchema{"id": id},
	}
	return schema
}

// sharedLately admits the docs shared in the last 30 days.
func sharedLately() map[string]*filter.PolicyConstraints {
	policies := map[string]*filter.PolicyConstraints{"docs": {Constraints: []*filter.PolicyConstraint{
		{Field: "shared_at", Operator: filter.OpGte, Value: "now-30d"},
	}}}
	return policies
}

// A scope's related policies resolve at the instant it names. A builder that
// takes no clock refuses a scope that names none, where a reading of its own
// would differ from the request's other statements': the server's mistake, so
// an error no client is answered with.
func TestRelatedPolicies_NeedAnInstant(t *testing.T) {
	schema, d := sharedDocsSchema(), filtersql.Postgres(filtersql.PostgresConfig{})
	ast, err := filter.NewFilterParser(schema, nil).Parse(`{"docs":{"$some":{}}}`)
	require.NoError(t, err)
	builders := map[string]func(s filtersql.RelationScope) error{
		"a filter": func(s filtersql.RelationScope) error {
			_, err := filtersql.NewSQLBuilder(schema, d, filtersql.WithRelationScope(s)).Build(ast)
			return err
		},
		"facets": func(s filtersql.RelationScope) error {
			_, err := filtersql.BuildFacetQuery(schema, d, "1=1", nil, []filtersql.FacetRequest{{Field: "status"}}, filtersql.WithFacetRelationScope(s))
			return err
		},
		"an include": func(s filtersql.RelationScope) error {
			_, err := filtersql.BuildIncludeQuery(schema.Fields["docs"], d, []core.Key{{"e1"}}, filtersql.WithIncludeRelationScope(s))
			return err
		},
		"the targets a write may relate": func(s filtersql.RelationScope) error {
			_, err := filtersql.VisibleRelated(schema.Fields["docs"], d, "docs", s, func(any) string { return "$1" })
			return err
		},
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			err := build(filtersql.RelationScope{Related: sharedLately()})
			require.ErrorContains(t, err, "RelationScope.Now")
			_, coded := errors.AsType[*quarryerr.Error](err)
			assert.False(t, coded, "%v", err)

			err = build(filtersql.RelationScope{Related: sharedLately(), Now: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)})
			assert.NoError(t, err)
		})
	}
}

// A list reads its configuration's clock where neither ListNow nor its scope
// names an instant, and its related policies resolve at that reading.
func TestRelatedPolicies_TakeTheListsInstant(t *testing.T) {
	clock := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	lq := mustListQuery(t, sharedDocsSchema(), nil, filtersql.Postgres(filtersql.PostgresConfig{}))
	lq = lq.WithFilterConfig(&core.ParserConfig{Clock: func() time.Time { return clock }})
	result, err := lq.Build(filtersql.ListFilter(`{"docs":{"$some":{}}}`), filtersql.ListRelationScope(filtersql.RelationScope{Related: sharedLately()}))
	require.NoError(t, err)
	assert.Equal(t, []any{corevalue.FormatTimestamp(clock.AddDate(0, 0, -30))}, result.Args)
}
