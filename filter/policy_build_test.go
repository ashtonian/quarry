//go:build unit

package filter_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

func policySchema() *filter.ResourceSchema {
	field := func(name string, dataType core.FieldType) *filter.FieldSchema {
		f := &filter.FieldSchema{ExternalName: name, Table: "docs", Column: name, DataType: dataType}
		return f
	}
	scores := field("scores", core.FieldTypeArray)
	scores.Elem = core.FieldTypeInt
	at := field("at", core.FieldTypeGeo)
	at.GeoConfig = &filter.GeoFieldConfig{}
	owners := field("owners", core.FieldTypeString)
	owners.Relation = &core.RelationSchema{Kind: core.HasMany, JoinTable: "doc_owners", SourceColumns: []string{"doc_id"}, TargetColumns: []string{"owner_id"},
		SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}}}
	schema := &filter.ResourceSchema{Name: "docs", PrimaryKey: []string{"id"}, Fields: map[string]*filter.FieldSchema{
		"id": field("id", core.FieldTypeString), "team": field("team", core.FieldTypeString), "rank": field("rank", core.FieldTypeInt),
		"labels": field("labels", core.FieldTypeJSON), "scores": scores, "at": at, "owners": owners,
	}}
	return schema
}

// Each constructor compiles to the SQL and the arguments of the constraint
// it stands for, written out.
func TestPolicyConstructors_CompileAsTheirLiterals(t *testing.T) {
	compiled := func(t *testing.T, policy *filter.PolicyConstraints) *filter.SQLResult {
		t.Helper()
		schema := policySchema()
		ast, err := filter.ApplyPolicyConstraints(schema, nil, policy)
		require.NoError(t, err)
		sql, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
		require.NoError(t, err)
		return sql
	}
	one := func(c filter.PolicyConstraint) *filter.PolicyConstraints {
		policy := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{&c}}
		return policy
	}
	team, low := filter.PolicyConstraint{Field: "team", Operator: filter.OpEq, Value: "a"}, filter.PolicyConstraint{Field: "rank", Operator: filter.OpLt, Value: 5}
	near := &filter.GeoDistance{Lat: 1, Lon: 2, Distance: "5km"}
	box := &filter.GeoBoundingBox{TopLeft: filter.GeoPoint{Lat: 2, Lon: 1}, BottomRight: filter.GeoPoint{Lat: 1, Lon: 2}}
	triangle := &filter.GeoPolygon{Points: []filter.GeoPoint{{Lat: 1, Lon: 1}, {Lat: 1, Lon: 2}, {Lat: 2, Lon: 2}}}
	grants := &filter.Lookup{Table: "grants", Project: "doc_id", Where: filter.WhereEq("person_id", "p")}
	shares := &filter.Lookup{Table: "shares", ProjectKey: []string{"team", "doc_id"}}
	pair := []string{"team", "id"}
	for _, tt := range []struct {
		name    string
		built   *filter.PolicyConstraints
		literal *filter.PolicyConstraints
	}{
		{"eq", filter.PolicyEq("team", "a"), one(team)},
		{"ne", filter.PolicyNe("team", "a"), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpNe, Value: "a"})},
		{"gt", filter.PolicyGt("rank", 5), one(filter.PolicyConstraint{Field: "rank", Operator: filter.OpGt, Value: 5})},
		{"gte", filter.PolicyGte("rank", 5), one(filter.PolicyConstraint{Field: "rank", Operator: filter.OpGte, Value: 5})},
		{"lt", filter.PolicyLt("rank", 5), one(low)},
		{"lte", filter.PolicyLte("rank", 5), one(filter.PolicyConstraint{Field: "rank", Operator: filter.OpLte, Value: 5})},
		{"in", filter.PolicyIn("team", []string{"a", "b"}), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpIn, Value: []string{"a", "b"}})},
		{"in none", filter.PolicyIn[string]("team", nil), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpIn, Value: []string{}})},
		{"in a relation's keys", filter.PolicyIn("owners", []string{"p"}), one(filter.PolicyConstraint{Field: "owners", Operator: filter.OpIn, Value: []string{"p"}})},
		{"nin", filter.PolicyNin("rank", []int{1, 2}), one(filter.PolicyConstraint{Field: "rank", Operator: filter.OpNin, Value: []int{1, 2}})},
		{"like", filter.PolicyLike("team", "a%"), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpLike, Value: "a%"})},
		{"ilike", filter.PolicyILike("team", "a%"), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpILike, Value: "a%"})},
		{"null", filter.PolicyNull("team"), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpNull})},
		{"not null", filter.PolicyNotNull("team"), one(filter.PolicyConstraint{Field: "team", Operator: filter.OpNotNull})},
		{"contains", filter.PolicyContains("scores", []int64{1, 2}), one(filter.PolicyConstraint{Field: "scores", Operator: filter.OpContains, Value: []int64{1, 2}})},
		{"has key", filter.PolicyHasKey("labels", "floor"), one(filter.PolicyConstraint{Field: "labels", Operator: filter.OpHasKey, Value: "floor"})},
		{"some", filter.PolicySome("scores", 1), one(filter.PolicyConstraint{Field: "scores", Operator: filter.OpSome, Value: 1})},
		{"none", filter.PolicyNone("scores", 1), one(filter.PolicyConstraint{Field: "scores", Operator: filter.OpNone, Value: 1})},
		{"every", filter.PolicyEvery("scores", 1), one(filter.PolicyConstraint{Field: "scores", Operator: filter.OpEvery, Value: 1})},
		{"near", filter.PolicyNear("at", near), one(filter.PolicyConstraint{Field: "at", Operator: filter.OpNear, Value: near})},
		{"within", filter.PolicyWithin("at", box), one(filter.PolicyConstraint{Field: "at", Operator: filter.OpWithin, Value: box})},
		{"intersects", filter.PolicyIntersects("at", triangle), one(filter.PolicyConstraint{Field: "at", Operator: filter.OpIntersects, Value: triangle})},
		{"number", filter.PolicyNumber("labels", "rank", filter.OpGt, 5), one(filter.PolicyConstraint{Field: "labels", Key: "rank", Operator: filter.OpGt, Value: 5})},
		{"member", filter.PolicyMember("id", grants), one(filter.PolicyConstraint{Field: "id", Member: grants})},
		{"key eq", filter.PolicyKeyEq(pair, core.Key{"a", "x"}), one(filter.PolicyConstraint{Fields: pair, Operator: filter.OpEq, Value: core.Key{"a", "x"}})},
		{"key in", filter.PolicyKeyIn(pair, []core.Key{{"a", "x"}, {"b", "y"}}), one(filter.PolicyConstraint{Fields: pair, Operator: filter.OpIn, Value: []core.Key{{"a", "x"}, {"b", "y"}}})},
		{"key member", filter.PolicyKeyMember(pair, shares), one(filter.PolicyConstraint{Fields: pair, Member: shares})},
		{"sql", filter.PolicySQL("docs.rank = $1 OR docs.team = $2", 5, "a"), one(filter.PolicyConstraint{RawSQL: "docs.rank = $1 OR docs.team = $2", RawArgs: []any{5, "a"}})},

		{"all", filter.PolicyAll(filter.PolicyEq("team", "a"), filter.PolicyLt("rank", 5)), &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{&team, &low}}},
		{"any", filter.PolicyAny(filter.PolicyEq("team", "a"), filter.PolicyLt("rank", 5)), &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{one(team), one(low)}}},
		{"any of none", filter.PolicyAny(), one(*filter.UnknownConstraint())},
		{"not", filter.PolicyNot(filter.PolicyEq("team", "a")), &filter.PolicyConstraints{Not: true, Constraints: []*filter.PolicyConstraint{&team}}},
		{"not a not", filter.PolicyNot(filter.PolicyNot(filter.PolicyEq("team", "a"))), &filter.PolicyConstraints{Not: true, And: []*filter.PolicyConstraints{{Not: true, Constraints: []*filter.PolicyConstraint{&team}}}}},
		{"nested", filter.PolicyAll(filter.PolicyNot(filter.PolicyAny(filter.PolicyEq("team", "a"), filter.PolicyLt("rank", 5))), filter.PolicyNotNull("id")),
			&filter.PolicyConstraints{And: []*filter.PolicyConstraints{
				{Not: true, Or: []*filter.PolicyConstraints{one(team), one(low)}}, one(filter.PolicyConstraint{Field: "id", Operator: filter.OpNotNull}),
			}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := compiled(t, tt.literal)
			require.NotEmpty(t, want.Where)
			assert.Equal(t, want, compiled(t, tt.built))
		})
	}

	assert.True(t, filter.PolicyAll().IsEmpty())
	_, err := filter.ApplyPolicyConstraints(policySchema(), nil, filter.PolicyNot(filter.PolicyAll()))
	assert.ErrorIs(t, err, filter.ErrPolicyInvalid)
}
