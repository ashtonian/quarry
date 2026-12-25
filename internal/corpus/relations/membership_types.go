//go:build integration

package relations

import (
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

type membershipRow struct {
	ID      string  `json:"id" db:"id" quarry:"filter,sort"`
	Value   *string `json:"value" db:"value" quarry:"filter"`
	GroupID int64   `json:"group_id" db:"group_id" quarry:"filter"`
}

// A membership has the same column comparison as a relation join, even
// when the lookup is nested in a policy and no resource names its table.
func membershipColumnTypes(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, shape := range []struct {
			name, left, right string
			want              []string
		}{
			{"citext to text", "citext", "text", []string{"b"}},
			{"text to citext", "text", "citext", []string{"b"}},
			{"citext to citext", "citext", "citext", []string{"a", "b"}},
		} {
			t.Run(shape.name, func(t *testing.T) {
				p, db := b.Open(t)
				if b.Engine == kit.Postgres {
					dbtest.Exec(t, db, "CREATE EXTENSION IF NOT EXISTS citext SCHEMA public")
				}
				left := kit.SQLTable{Name: "member_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
					kit.Column[string]("id"), kit.Column[string]("value").Holding(b.Engine, shape.left), kit.Column[int64]("group_id"),
				}}
				right := kit.SQLTable{Name: "member_lookup", Columns: []kit.SQLColumn{
					kit.Column[string]("value").Holding(b.Engine, shape.right), kit.Column[int64]("group_id"),
				}}
				b.Load(t, db, left, [][]any{{"a", "ABC", 1}, {"b", "abc", 1}, {"c", "def", 1}, {"d", nil, 1}})
				b.Load(t, db, right, [][]any{{"abc", 1}})
				rows := quarry.MustNew[membershipRow](p, left.Name)
				req, err := rows.Table().ParseList(url.Values{filter.ParamSort: {"id"}})
				require.NoError(t, err)
				lookup := &filter.Lookup{Table: right.Name, Project: "value"}
				typed := filter.WhereMember("value", lookup)
				typed.Types = []core.TypeInfo{{Type: core.FieldTypeString}}
				tuple := filter.WhereKeyMember([]string{"value", "group_id"}, &filter.Lookup{
					Table: right.Name, ProjectKey: []string{"value", "group_id"},
				})
				tuple.Types = []core.TypeInfo{{Type: core.FieldTypeString}, {Type: core.FieldTypeInt}}
				for _, tc := range []struct {
					name       string
					constraint *filter.PolicyConstraint
				}{
					{"field", &filter.PolicyConstraint{Field: "value", Member: lookup}},
					{"policy member", &filter.PolicyConstraint{Field: "id", Member: &filter.Lookup{Table: left.Name, Project: "id", Where: filter.WhereMember("value", lookup)}}},
					{"typed policy member", &filter.PolicyConstraint{Field: "id", Member: &filter.Lookup{Table: left.Name, Project: "id", Where: typed}}},
					{"typed policy tuple", &filter.PolicyConstraint{Field: "id", Member: &filter.Lookup{Table: left.Name, Project: "id", Where: tuple}}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						scope := quarry.Scope{Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{tc.constraint}}}
						page := kit.ListPage(t, rows, req, scope)
						ids := quarrytest.ItemIDs(page.Items, func(row membershipRow) string { return row.ID })
						assert.Equal(t, shape.want, ids)
					})
				}
			})
		}
	})
}

// A text column is a member of the text a lookup projects of a UUID column,
// on a resource's own rows and on those a policy-scoped relation reaches: a
// filter, an include and a facet of it, each of which reads its target under
// an alias or beside a pair table.
func membershipProjectsText(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		const granted, hidden = "0190a2b4-0000-7000-8000-000000000001", "0190a2b4-0000-7000-8000-000000000002"
		ofTarget := func(table, onDelete string) kit.SQLForeign {
			foreign := kit.SQLForeign{Name: table + "_target", Columns: []string{"target_id"}, References: "text_targets", Referenced: []string{"id"}, OnDelete: onDelete}
			return foreign
		}
		b.Load(t, db, kit.SQLTable{Name: "text_targets", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{granted}, {hidden}})
		b.Load(t, db, kit.SQLTable{Name: "text_owners", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id"), kit.Column[string]("target_id"),
		}, Foreign: []kit.SQLForeign{ofTarget("text_owners", "RESTRICT")}}, [][]any{{"a", granted}, {"b", hidden}})
		b.Load(t, db, kit.SQLTable{Name: "text_pairs", Key: []string{"owner_id", "target_id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("owner_id"), kit.Column[string]("target_id"),
		}, Foreign: []kit.SQLForeign{
			ofTarget("text_pairs", "CASCADE"),
			{Name: "text_pairs_owner", Columns: []string{"owner_id"}, References: "text_owners", Referenced: []string{"id"}, OnDelete: "CASCADE"},
		}}, [][]any{{"a", granted}, {"a", hidden}, {"b", hidden}})
		b.Load(t, db, kit.SQLTable{Name: "uuid_grants", Columns: []kit.SQLColumn{kit.Column[uuid.UUID]("target_id")}}, [][]any{{uuid.MustParse(granted)}})

		targets := quarry.MustDefine[textTarget]("text_targets")
		owners := quarry.MustDefine[textOwner]("text_owners")
		model := quarry.MustModel(
			quarry.Related(owners, "target", quarry.BelongsTo(targets, "target_id", quarry.PolicyScoped(), quarry.Indexed())),
			quarry.Related(owners, "targets", quarry.ManyToMany(targets, quarry.Through("text_pairs", "owner_id", "target_id"),
				quarry.PolicyScoped(), quarry.Indexed(), quarry.Includable(), quarry.Facetable())),
		)
		bound, err := model.Bind(p)
		require.NoError(t, err)
		visible := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "id", Member: &filter.Lookup{Table: "uuid_grants", Project: "target_id", ProjectText: true}},
		}}

		own := quarry.Of(bound, targets)
		req, err := own.Table().ParseList(url.Values{})
		require.NoError(t, err)
		page := kit.ListPage(t, own, req, quarry.Scope{Policy: visible})
		assert.Equal(t, []string{granted}, quarrytest.ItemIDs(page.Items, func(row textTarget) string { return row.ID }))

		related := quarry.Of(bound, owners)
		scope := quarry.Scope{Related: map[string]*filter.PolicyConstraints{"text_targets": visible}}
		for _, predicate := range []string{`{"target":{"$is":{}}}`, `{"targets":{"$some":{}}}`} {
			req, err := related.Table().ParseList(url.Values{filter.ParamFilter: {predicate}, filter.ParamInclude: {"targets"}, filter.ParamSort: {"id"}})
			require.NoError(t, err)
			page := kit.ListPage(t, related, req, scope)
			assert.Equal(t, []string{"a"}, quarrytest.ItemIDs(page.Items, func(row textOwner) string { return row.ID }), predicate)
			assert.Equal(t, map[string]map[string][]string{"targets": {"a": {granted}}}, page.Relations, predicate)
		}
		req, err = related.Table().ParseList(url.Values{filter.ParamFacets: {"targets"}})
		require.NoError(t, err)
		facets, err := related.Table().Facets(t.Context(), req, scope)
		require.NoError(t, err)
		assert.Equal(t, map[string][]filter.FacetBucket{"targets": {{Key: granted, Count: 1}}}, facets)
	})
}

type textTarget struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

type textOwner struct {
	ID       string `json:"id" db:"id" quarry:"filter,sort"`
	TargetID string `json:"target_id" db:"target_id" quarry:"filter"`
}
