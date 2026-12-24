//go:build integration

package relations

import (
	"net/url"
	"testing"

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
