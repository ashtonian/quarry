//go:build integration

package reads

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// A relation's tables may take any name, one a facet statement names its
// own rows by among them: the base CTE hid a table of its name from the
// whole statement, and on SQLite, which takes an identifier in any case,
// from its own body too. Each table of a has-many and a many-to-many — the
// owners, the related items, the pair table — takes each such name in
// turn, and the list counts its owners per related key exactly as it does
// for tables of names no statement uses: under a tenant, and across
// tenants, where each owner's items are its own tenant's. A list faceting
// the has-many alone and filtering on the many-to-many reads the pair
// table only within the CTE, from the filter.
func facetTablesNamedAsAliases(t *testing.T, engine kit.Engine) {
	// The names a facet statement gives the rows it reads, and a spelling
	// SQLite takes as one of them.
	aliases := []string{"base", "Base", "quarry__base", "Quarry__Base", "j", "target__", "facets__", "s0", "s1", "e0", "facet_elem__"}
	type tableNames struct{ name, owners, items, pairs string }
	cases := []tableNames{{name: "names no statement uses", owners: "owners", items: "items", pairs: "owner_items"}}
	for _, alias := range aliases {
		cases = append(cases,
			tableNames{name: "items named " + alias, owners: "owners", items: alias, pairs: "owner_items"},
			tableNames{name: "pairs named " + alias, owners: "owners", items: "items", pairs: alias},
			tableNames{name: "owners named " + alias, owners: alias, items: "items", pairs: "owner_items"},
		)
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				p, db := b.Open(t)
				text := func(name string) kit.SQLColumn {
					c := kit.Column[string](name).Required()
					return c
				}
				b.Load(t, db, kit.SQLTable{Name: tt.owners, Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id")}},
					[][]any{{"p", "t1"}, {"q", "t2"}})
				b.Load(t, db, kit.SQLTable{Name: tt.items, Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("owner_id"), text("name"), text("shout")}},
					[][]any{{"k", "t1", "p", "kay", "KAY"}, {"y", "t2", "p", "why", "WHY"}, {"m", "t2", "q", "em", "EM"}})
				b.Load(t, db, kit.SQLTable{Name: tt.pairs, Key: []string{"owner_id", "item_id"}, Columns: []kit.SQLColumn{text("owner_id"), text("item_id")}},
					[][]any{{"p", "k"}, {"p", "m"}, {"q", "m"}, {"q", "k"}})
				ownersDef := quarry.MustDefine[kit.TenantOwner](tt.owners, quarry.TenantColumn("tenant_id"))
				itemsDef := quarry.MustDefine[kit.TenantItem](tt.items, quarry.TenantColumn("tenant_id"))
				model := quarry.MustModel(
					quarry.Related(ownersDef, "children", quarry.HasMany(itemsDef, "owner_id", quarry.OnDelete(quarry.Orphan), quarry.Facetable())),
					quarry.Related(ownersDef, "targets", quarry.ManyToMany(itemsDef, quarry.Through(tt.pairs, "owner_id", "item_id"), quarry.Indexed(), quarry.Facetable())),
				)
				owners := quarry.Of(quarrytest.BindModel(t, model, p), ownersDef)
				// Each owner has a visible target, so the filter keeps both.
				filtered := url.Values{filter.ParamFacets: {"children"}, filter.ParamFilter: {`{"targets":{"$null":false}}`}}
				for _, sc := range []struct {
					name   string
					scope  quarry.Scope
					counts map[string]int64
				}{
					{name: "tenant", scope: quarry.Scope{Tenant: "t1"}, counts: map[string]int64{"k": 1}},
					{
						name:   "across tenants",
						scope:  quarry.Scope{Governance: &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}},
						counts: map[string]int64{"k": 1, "m": 1},
					},
				} {
					t.Run(sc.name, func(t *testing.T) {
						req, err := owners.Table().ParseList(url.Values{filter.ParamFacets: {"children,targets"}})
						require.NoError(t, err)
						got := kit.PageCounts(kit.ListPage(t, owners, req, sc.scope).Facets)
						assert.Equal(t, map[string]map[string]int64{"children": sc.counts, "targets": sc.counts}, got)

						req, err = owners.Table().ParseList(filtered)
						require.NoError(t, err)
						got = kit.PageCounts(kit.ListPage(t, owners, req, sc.scope).Facets)
						assert.Equal(t, map[string]map[string]int64{"children": sc.counts}, got, "filtered on targets")
					})
				}
			})
		}
	})
}
