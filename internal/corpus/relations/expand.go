//go:build integration

package relations

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// expandRelations lists t1's devices expanding a has-many, a policy-scoped
// belongs-to and a tenant-scoped many-to-many: each relation's keys name
// only the related rows the request may see (no deleted command or tag,
// no other tenant's, no device type the policy withholds), and the rows
// are those keys' rows, once each, whether the list reads the page as
// List or ListPartial does and whether or not it reads one snapshot.
func expandRelations(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, _ := kit.LoadRelations(t, b)
		r := quarrytest.RelationResources(t, p)
		req, err := r.Devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands,type,tags"}, filter.ParamPageSize: {"50"}})
		require.NoError(t, err)
		wantKeys := map[string]map[string][]string{
			"commands": {"d1": {"c1", "c2"}, "d2": {"c3"}}, // d3's is deleted, d4's another tenant's
			"type":     {"d1": {"pt"}, "d2": {"t1x"}},      // t2x is t2's own type; d4 has none
			"tags":     {"d1": {"red"}},                    // d2's tag is deleted, d3's another tenant's
		}
		wantRows := map[string]string{"commands": kit.ExpandCommands, "type": kit.ExpandTypes, "tags": kit.ExpandTags}
		for _, tc := range []struct {
			name string
			list func() (kit.ExpandedPage, error)
		}{
			{"List", func() (kit.ExpandedPage, error) {
				page, err := r.Devices.List(t.Context(), req, quarrytest.RelationScopeT1())
				if err != nil {
					return kit.ExpandedPage{}, err
				}
				expansion := kit.EncodedExpansion(t, page)
				return expansion, nil
			}},
			{"ListPartial", func() (kit.ExpandedPage, error) {
				page, err := r.Devices.ListPartial(t.Context(), req, quarrytest.RelationScopeT1())
				if err != nil {
					return kit.ExpandedPage{}, err
				}
				expansion := kit.EncodedExpansion(t, page)
				return expansion, nil
			}},
			{"OneSnapshot", func() (kit.ExpandedPage, error) {
				page, err := r.Devices.List(t.Context(), req, quarrytest.RelationScopeT1(), quarry.OneSnapshot())
				if err != nil {
					return kit.ExpandedPage{}, err
				}
				expansion := kit.EncodedExpansion(t, page)
				return expansion, nil
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := tc.list()
				require.NoError(t, err)
				assert.Equal(t, wantKeys, got.Relations)
				assert.Empty(t, got.Truncated)
				kit.AssertExpanded(t, wantRows, got)
			})
		}

		t.Run("typed rows", func(t *testing.T) {
			page := kit.ListPage(t, r.Devices, req, quarrytest.RelationScopeT1())
			commands, err := quarry.ExpandedRows[quarrytest.RelCommand](page, "commands")
			require.NoError(t, err)
			require.Len(t, commands, 3)
			assert.Equal(t, int64(5), commands["c2"].Item.Attempts)
			assert.True(t, commands["c2"].Has("attempts"), "a row read without a mask carries every field")
			_, err = quarry.ExpandedRows[quarrytest.RelDevice](page, "commands")
			require.Error(t, err, "the rows are commands")
		})

		t.Run("a policy-scoped expansion needs the target's policy", func(t *testing.T) {
			_, err := r.Devices.List(t.Context(), req, quarry.Scope{Tenant: "t1"})
			require.ErrorIs(t, err, filtersql.ErrRelatedPolicyRequired)
		})

		t.Run("an expansion with an include", func(t *testing.T) {
			// shared_types is a policy-scoped many-to-many; commands is both
			// included and expanded, and named once.
			both, err := r.Devices.Table().ParseList(url.Values{filter.ParamExpand: {"shared_types,commands"}, filter.ParamInclude: {"commands,tags"}})
			require.NoError(t, err)
			got := kit.EncodedExpansion(t, kit.ListPage(t, r.Devices, both, quarrytest.RelationScopeT1()))
			assert.Equal(t, map[string]map[string][]string{
				"commands":     wantKeys["commands"],
				"tags":         wantKeys["tags"],
				"shared_types": {"d1": {"pt"}, "d2": {"t1x"}}, // t2x is t2's own type
			}, got.Relations)
			kit.AssertExpanded(t, map[string]string{"commands": kit.ExpandCommands, "shared_types": kit.ExpandTypes}, got)
		})
	})
}

// expandMasks narrows each expanded relation's rows to its own field mask
// (fields[relation]) beside the list's own (fields), on a query and in a
// body alike, and reads only the columns the mask names and the key.
func expandMasks(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, _ := kit.LoadRelations(t, b)
		r := quarrytest.RelationResources(t, p)
		query, err := r.Devices.Table().ParseList(url.Values{
			filter.ParamExpand: {"commands,type"}, filter.ExpandFieldsParam("commands"): {"status"},
			filter.ExpandFieldsParam("type"): {"name,id"}, filter.ParamFields: {"name"},
		})
		require.NoError(t, err)
		body, err := r.Devices.Table().ParseListBody(strings.NewReader(
			`{"expand":["commands","type"],"fields[commands]":["status"],"fields[type]":["name","id"],"fields":["name"]}`))
		require.NoError(t, err)
		want := map[string]string{
			"commands": `{"c1":{"status":"pending"},"c2":{"status":"failed"},"c3":{"status":"pending"}}`,
			"type":     `{"pt":{"id":"pt","name":"pump-type"},"t1x":{"id":"t1x","name":"fan-type"}}`,
		}
		for name, req := range map[string]*quarry.ListRequest{"query": query, "body": body} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, []string{"name"}, req.Fields(), "the list's own mask")
				assert.Equal(t, []string{"status"}, req.ExpandFields("commands"))
				assert.Equal(t, []string{"name", "id"}, req.ExpandFields("type"))
				partial, err := r.Devices.ListPartial(t.Context(), req, quarrytest.RelationScopeT1())
				require.NoError(t, err)
				kit.AssertExpanded(t, want, kit.EncodedExpansion(t, partial))
				data, err := json.Marshal(partial.Items)
				require.NoError(t, err)
				var items []map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(data, &items))
				require.NotEmpty(t, items)
				for _, item := range items {
					assert.Equal(t, []string{"name"}, slices.Sorted(maps.Keys(item)), "an item carries the list's mask")
				}
				page := kit.ListPage(t, r.Devices, req, quarrytest.RelationScopeT1())
				kit.AssertExpanded(t, want, kit.EncodedExpansion(t, page))

				commands, err := quarry.ExpandedRows[quarrytest.RelCommand](page, "commands")
				require.NoError(t, err)
				c1 := commands["c1"]
				assert.Equal(t, []string{"status"}, c1.Fields())
				assert.False(t, c1.Has("attempts"))
				assert.Equal(t, quarrytest.RelCommand{ID: "c1", Status: "pending"}, c1.Item, "the row holds the mask's columns and the key")
			})
		}
	})
}

// expandSelfRelations expands a belongs-to and a has-many back to the
// owner's own table, the has-many capped at one row an owner.
func expandSelfRelations(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := kit.LoadRelations(t, b)
		b.Insert(t, db, kit.SQLTable{Name: "assets", Columns: []kit.SQLColumn{kit.Column[string]("id"), kit.Column[string]("tenant_id"), kit.Column[string]("name"), kit.Column[string]("parent_id")}},
			[]any{"a4", "t1", "twig", "a1"}, []any{"x1", "t2", "foreign", "a1"})
		r := quarrytest.RelationResources(t, p)
		req, err := r.Assets.Table().ParseList(url.Values{filter.ParamExpand: {"parent,children"}, filter.ExpandFieldsParam("children"): {"name"}, filter.ExpandFieldsParam("parent"): {"name"}})
		require.NoError(t, err)
		got := kit.EncodedExpansion(t, kit.ListPage(t, r.Assets, req, quarry.Scope{Tenant: "t1"}))
		assert.Equal(t, map[string]map[string][]string{
			"parent":   {"a2": {"a1"}, "a4": {"a1"}},
			"children": {"a1": {"a2"}}, // a4 is cut at one an owner; x1 is t2's
		}, got.Relations)
		assert.Equal(t, map[string][]string{"children": {"a1"}}, got.Truncated)
		kit.AssertExpanded(t, map[string]string{
			"parent":   `{"a1":{"name":"root"}}`,
			"children": `{"a2":{"name":"leaf"}}`,
		}, got)
	})
}

// expandGoverned expands the rows of a list that spans tenants: each row's
// relations are its own tenant's.
func expandGoverned(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := kit.LoadRelations(t, b)
		b.Insert(t, db, kit.SQLTable{Name: "commands", Columns: []kit.SQLColumn{kit.Column[string]("id"), kit.Column[string]("tenant_id"), kit.Column[string]("device_id"), kit.Column[string]("status"), kit.Column[int64]("attempts"), kit.Column[string]("deleted_at")}},
			[]any{"c8", "t2", "e1", "pending", 2, nil})
		r := quarrytest.RelationResources(t, p)
		req, err := r.Devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands,type"}, filter.ExpandFieldsParam("commands"): {"id"}, filter.ExpandFieldsParam("type"): {"id"}})
		require.NoError(t, err)
		governance := &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}
		scope := quarry.Scope{Governance: governance, Related: quarrytest.RelationScopeT1().Related}
		got := kit.EncodedExpansion(t, kit.ListPage(t, r.Devices, req, scope))
		assert.Equal(t, map[string]map[string][]string{
			// c9 is t2's command for t1's d4: d4's commands are t1's.
			"commands": {"d1": {"c1", "c2"}, "d2": {"c3"}, "e1": {"c8"}},
			"type":     {"d1": {"pt"}, "d2": {"t1x"}, "e1": {"pt"}},
		}, got.Relations)
		kit.AssertExpanded(t, map[string]string{
			"commands": `{"c1":{"id":"c1"},"c2":{"id":"c2"},"c3":{"id":"c3"},"c8":{"id":"c8"}}`,
			"type":     `{"pt":{"id":"pt"},"t1x":{"id":"t1x"}}`,
		}, got)
	})
}

// expandCaps holds an expansion to its relation's limit an owner and to
// the owner's share of the rows a page expands, naming the owners cut at
// either, and refuses a page too large to expand one row an owner.
func expandCaps(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		list := func(t *testing.T, owners *quarry.Resource[kit.ExpandOwner], q url.Values) kit.ExpandedPage {
			t.Helper()
			req, err := owners.Table().ParseList(q)
			require.NoError(t, err)
			expansion := kit.EncodedExpansion(t, kit.ListPage(t, owners, req, quarry.Scope{}))
			return expansion
		}
		t.Run("per owner", func(t *testing.T) {
			got := list(t, kit.ExpandCapsResources(t, b, quarry.DefaultMaxExpandRows), url.Values{filter.ParamExpand: {"items,tags"}, filter.ParamPageSize: {"3"}})
			assert.Equal(t, map[string]map[string][]string{
				"items": {"o1": {"i1", "i2"}, "o2": {"i5"}},
				"tags":  {"o1": {"k1", "k2", "k3"}, "o2": {"k1", "k2"}, "o3": {"k1"}},
			}, got.Relations)
			assert.Equal(t, map[string][]string{"items": {"o1"}}, got.Truncated)
			kit.AssertExpanded(t, map[string]string{
				"items": `{"i1":{"id":"i1","owner_id":"o1"},"i2":{"id":"i2","owner_id":"o1"},"i5":{"id":"i5","owner_id":"o2"}}`,
				"tags":  `{"k1":{"id":"k1"},"k2":{"id":"k2"},"k3":{"id":"k3"}}`,
			}, got)
		})
		t.Run("per page", func(t *testing.T) {
			// Six rows a page over two relations and three owners: one row an
			// owner of each, and a tag several owners share is one row.
			owners := kit.ExpandCapsResources(t, b, 6)
			got := list(t, owners, url.Values{filter.ParamExpand: {"items,tags"}, filter.ParamPageSize: {"3"}})
			assert.Equal(t, map[string]map[string][]string{
				"items": {"o1": {"i1"}, "o2": {"i5"}},
				"tags":  {"o1": {"k1"}, "o2": {"k1"}, "o3": {"k1"}},
			}, got.Relations)
			assert.Equal(t, map[string][]string{"items": {"o1"}, "tags": {"o1", "o2"}}, got.Truncated)
			kit.AssertExpanded(t, map[string]string{
				"items": `{"i1":{"id":"i1","owner_id":"o1"},"i5":{"id":"i5","owner_id":"o2"}}`,
				"tags":  `{"k1":{"id":"k1"}}`,
			}, got)

			_, err := owners.Table().ParseList(url.Values{filter.ParamExpand: {"items,tags"}, filter.ParamPageSize: {"4"}})
			var pe *quarryerr.Error
			require.ErrorAs(t, err, &pe, "four owners take more than their share of three rows a relation")
			assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
			assert.Equal(t, filter.ParamPageSize, pe.Details[quarryerr.DetailParameter])
			_, err = owners.Table().ParseList(url.Values{filter.ParamExpand: {"items"}, filter.ParamPageSize: {"6"}})
			require.NoError(t, err, "one relation takes all six rows")
		})
	})
}
