//go:build integration

package relations

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// The path fixture: a tenant's devices stand on sites every tenant shares,
// their commands have receipts and tags, and each relation leads back.

type xpSite struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

type xpDevice struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	SiteID    *string    `json:"site_id"    db:"site_id"    quarry:"filter"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

type xpCommand struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	DeviceID  string     `json:"device_id"  db:"device_id"  quarry:"filter"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

type xpReceipt struct {
	ID        string `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string `json:"tenant_id"  db:"tenant_id"`
	CommandID string `json:"command_id" db:"command_id" quarry:"filter"`
	OK        bool   `json:"ok"         db:"ok"         quarry:"filter"`
}

type xpTag struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// loadPaths loads the path fixture on a fresh database of b and returns its
// devices, whose lists expand paths of three relations. Beside t1's rows it
// holds what no hop may show t1: a deleted row and t2's row at each, and
// t2's rows naming t1's.
func loadPaths(t *testing.T, b kit.SQLBackend, opts ...quarry.ResourceOption) *quarry.Resource[xpDevice] {
	t.Helper()
	p, db := b.Open(t)
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	deletedAt := kit.Column[time.Time]("deleted_at")
	gone := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b.Load(t, db, kit.SQLTable{Name: "xp_sites", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id")}},
		[][]any{{"s1"}, {"s2"}})
	b.Load(t, db, kit.SQLTable{Name: "xp_devices", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), kit.Column[string]("site_id"), deletedAt}},
		[][]any{{"d1", "t1", "s1", nil}, {"d2", "t1", "s1", nil}, {"d3", "t1", "s2", nil}, {"dx", "t1", "s1", gone}, {"e1", "t2", "s1", nil}})
	b.Load(t, db, kit.SQLTable{Name: "xp_commands", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("device_id"), deletedAt}},
		[][]any{{"c1", "t1", "d1", nil}, {"c2", "t1", "d1", nil}, {"c3", "t1", "d2", nil}, {"c4", "t1", "d2", gone}, {"c8", "t2", "e1", nil}, {"c9", "t2", "d1", nil}})
	b.Load(t, db, kit.SQLTable{Name: "xp_receipts", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("command_id"), kit.Column[bool]("ok").Required()}},
		[][]any{{"r1", "t1", "c1", true}, {"r2", "t1", "c1", false}, {"r3", "t1", "c1", true}, {"r4", "t1", "c3", true}, {"r5", "t1", "c4", true}, {"r6", "t2", "c1", true}, {"r7", "t2", "c8", true}, {"r8", "t1", "c8", true}})
	b.Load(t, db, kit.SQLTable{Name: "xp_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), deletedAt}},
		[][]any{{"old", "t1", gone}, {"red", "t1", nil}, {"t2red", "t2", nil}})
	b.Load(t, db, kit.SQLTable{Name: "xp_command_tags", Key: []string{"command_id", "tag_id", "tenant_id"}, Columns: []kit.SQLColumn{text("command_id"), text("tag_id"), text("tenant_id")}},
		[][]any{{"c1", "old", "t1"}, {"c1", "red", "t1"}, {"c2", "t2red", "t1"}, {"c3", "red", "t1"}, {"c3", "red", "t2"}})

	sites := quarry.MustDefine[xpSite]("xp_sites", quarry.Global())
	opts = append(opts, quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.ExpandDepth(3))
	devices := quarry.MustDefine[xpDevice]("xp_devices", opts...)
	commands := quarry.MustDefine[xpCommand]("xp_commands", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	receipts := quarry.MustDefine[xpReceipt]("xp_receipts", quarry.TenantColumn("tenant_id"))
	tags := quarry.MustDefine[xpTag]("xp_tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	junction := quarry.Junction{Table: "xp_command_tags", Source: []string{"command_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model := quarry.MustModel(
		quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Indexed(), quarry.Expandable(), quarry.OnDelete(quarry.Orphan))),
		quarry.Related(devices, "site", quarry.BelongsTo(sites, "site_id", quarry.Expandable(), quarry.Unenforced())),
		quarry.Related(sites, "devices", quarry.HasMany(devices, "site_id", quarry.Indexed(), quarry.Expandable(), quarry.OnDelete(quarry.Orphan))),
		quarry.Related(commands, "device", quarry.BelongsTo(devices, "device_id", quarry.Expandable(), quarry.Unenforced())),
		quarry.Related(commands, "receipts", quarry.HasMany(receipts, "command_id", quarry.Indexed(), quarry.Expandable(), quarry.ExpandLimit(2), quarry.OnDelete(quarry.Orphan))),
		quarry.Related(commands, "tags", quarry.ManyToMany(tags, junction, quarry.Expandable())),
		quarry.Related(receipts, "command", quarry.BelongsTo(commands, "command_id", quarry.Expandable(), quarry.Unenforced())),
	)
	bound := quarrytest.BindModel(t, model, p)
	resource := quarry.Of(bound, devices)
	return resource
}

// pathCommands and pathReceipts are the fixture's rows t1 reaches, as they
// encode.
const (
	pathCommands = `{
		"c1": {"id":"c1","tenant_id":"t1","device_id":"d1","deleted_at":null},
		"c2": {"id":"c2","tenant_id":"t1","device_id":"d1","deleted_at":null},
		"c3": {"id":"c3","tenant_id":"t1","device_id":"d2","deleted_at":null}}`
	pathReceipts = `{
		"r1": {"id":"r1","tenant_id":"t1","command_id":"c1","ok":true},
		"r2": {"id":"r2","tenant_id":"t1","command_id":"c1","ok":false},
		"r4": {"id":"r4","tenant_id":"t1","command_id":"c3","ok":true}}`
)

func pathList(t *testing.T, devices *quarry.Resource[xpDevice], q url.Values, scope quarry.Scope, opts ...quarry.ListOption) kit.ExpandedPage {
	t.Helper()
	req, err := devices.Table().ParseList(q)
	require.NoError(t, err)
	page, err := devices.List(t.Context(), req, scope, opts...)
	require.NoError(t, err)
	got := kit.EncodedExpansion(t, page)
	return got
}

// expandPaths expands relations of related rows: each hop's keys name only
// the rows the list's scope reaches from the hop before, each path's rows
// are its keys', once each, and a path's owners are named as the path one
// relation shorter names them.
func expandPaths(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		devices := loadPaths(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		commandKeys := map[string][]string{"d1": {"c1", "c2"}, "d2": {"c3"}}

		t.Run("three relations", func(t *testing.T) {
			query := url.Values{filter.ParamExpand: {"commands.receipts.command"}, filter.ParamPageSize: {"10"}}
			for name, opts := range map[string][]quarry.ListOption{"List": nil, "OneSnapshot": {quarry.OneSnapshot()}} {
				t.Run(name, func(t *testing.T) {
					got := pathList(t, devices, query, t1, opts...)
					assert.Equal(t, map[string]map[string][]string{
						"commands":                  commandKeys,
						"commands.receipts":         {"c1": {"r1", "r2"}, "c3": {"r4"}},
						"commands.receipts.command": {"r1": {"c1"}, "r2": {"c1"}, "r4": {"c3"}},
					}, got.Relations)
					assert.Equal(t, map[string][]string{"commands.receipts": {"c1"}}, got.Truncated, "a command carries two receipts")
					kit.AssertExpanded(t, map[string]string{
						"commands":          pathCommands,
						"commands.receipts": pathReceipts,
						"commands.receipts.command": `{
							"c1": {"id":"c1","tenant_id":"t1","device_id":"d1","deleted_at":null},
							"c3": {"id":"c3","tenant_id":"t1","device_id":"d2","deleted_at":null}}`,
					}, got)
				})
			}
		})

		t.Run("a pair table behind a relation", func(t *testing.T) {
			got := pathList(t, devices, url.Values{filter.ParamExpand: {"commands.tags"}}, t1)
			assert.Equal(t, map[string]map[string][]string{
				"commands":      commandKeys,
				"commands.tags": {"c1": {"red"}, "c3": {"red"}}, // c1's other tag is deleted, c2's is t2's
			}, got.Relations)
			kit.AssertExpanded(t, map[string]string{
				"commands":      pathCommands,
				"commands.tags": `{"red":{"id":"red","tenant_id":"t1","deleted_at":null}}`,
			}, got)
		})

		t.Run("to a shared row and back to the tenant's", func(t *testing.T) {
			got := pathList(t, devices, url.Values{
				filter.ParamExpand:                       {"site.devices"},
				filter.ExpandFieldsParam("site.devices"): {"id"},
				filter.ExpandFieldsParam("site"):         {"id"},
			}, t1)
			assert.Equal(t, map[string]map[string][]string{
				"site": {"d1": {"s1"}, "d2": {"s1"}, "d3": {"s2"}},
				// A shared site's devices are the list's tenant's: dx is
				// deleted and e1 t2's.
				"site.devices": {"s1": {"d1", "d2"}, "s2": {"d3"}},
			}, got.Relations)
			kit.AssertExpanded(t, map[string]string{
				"site":         `{"s1":{"id":"s1"},"s2":{"id":"s2"}}`,
				"site.devices": `{"d1":{"id":"d1"},"d2":{"id":"d2"},"d3":{"id":"d3"}}`,
			}, got)
		})

		t.Run("back through a belongs-to", func(t *testing.T) {
			got := pathList(t, devices, url.Values{
				filter.ParamExpand:                          {"commands.device"},
				filter.ExpandFieldsParam("commands"):        {"id"},
				filter.ExpandFieldsParam("commands.device"): {"id"},
			}, t1)
			assert.Equal(t, map[string]map[string][]string{
				"commands":        commandKeys,
				"commands.device": {"c1": {"d1"}, "c2": {"d1"}, "c3": {"d2"}},
			}, got.Relations)
			kit.AssertExpanded(t, map[string]string{
				"commands":        `{"c1":{"id":"c1"},"c2":{"id":"c2"},"c3":{"id":"c3"}}`,
				"commands.device": `{"d1":{"id":"d1"},"d2":{"id":"d2"}}`,
			}, got)
		})

		t.Run("masks by path", func(t *testing.T) {
			req, err := devices.Table().ParseListBody(strings.NewReader(`{"expand":["commands.receipts"],"fields":["id"],` +
				`"fields[commands]":["device_id"],"fields[commands.receipts]":["ok"]}`))
			require.NoError(t, err)
			assert.Equal(t, []string{"commands", "commands.receipts"}, req.Expand())
			assert.Equal(t, []string{"ok"}, req.ExpandFields("commands.receipts"))
			partial, err := devices.ListPartial(t.Context(), req, t1)
			require.NoError(t, err)
			kit.AssertExpanded(t, map[string]string{
				"commands":          `{"c1":{"device_id":"d1"},"c2":{"device_id":"d1"},"c3":{"device_id":"d2"}}`,
				"commands.receipts": `{"r1":{"ok":true},"r2":{"ok":false},"r4":{"ok":true}}`,
			}, kit.EncodedExpansion(t, partial))
		})

		t.Run("typed rows", func(t *testing.T) {
			req, err := devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands.receipts"}})
			require.NoError(t, err)
			page := kit.ListPage(t, devices, req, t1)
			receipts, err := quarry.ExpandedRows[xpReceipt](page, "commands.receipts")
			require.NoError(t, err)
			require.Len(t, receipts, 3)
			assert.Equal(t, "c3", receipts["r4"].Item.CommandID)
		})
	})
}

// expandPathsOfGets reads paths of one row and of several: a get names a
// path's owners beside its own keys, and a get of several rows carries
// paths as a page does.
func expandPathsOfGets(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		devices := loadPaths(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		req, err := devices.Table().ParseGet(url.Values{filter.ParamExpand: {"commands.receipts"}})
		require.NoError(t, err)

		row, err := devices.Get(t.Context(), req, quarry.Key{"d1"}, t1)
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"commands": {"c1", "c2"}}, row.Relations)
		assert.Empty(t, row.Truncated)
		assert.Equal(t, map[string]map[string][]string{"commands.receipts": {"c1": {"r1", "r2"}}}, row.PathRelations)
		assert.Equal(t, map[string][]string{"commands.receipts": {"c1"}}, row.PathTruncated)
		data, err := json.Marshal(row)
		require.NoError(t, err)
		var members map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &members))
		assert.JSONEq(t, `{"commands.receipts":{"c1":["r1","r2"]}}`, string(members["_path_relations"]))
		assert.JSONEq(t, `{"commands.receipts":["c1"]}`, string(members["_path_truncated"]))

		many, err := devices.GetMany(t.Context(), req, []quarry.Key{{"d1"}, {"d2"}}, t1)
		require.NoError(t, err)
		assert.Equal(t, map[string]map[string][]string{
			"commands":          {"d1": {"c1", "c2"}, "d2": {"c3"}},
			"commands.receipts": {"c1": {"r1", "r2"}, "c3": {"r4"}},
		}, many.Relations)
		assert.Equal(t, map[string][]string{"commands.receipts": {"c1"}}, many.Truncated)
		assert.Len(t, many.Expanded["commands.receipts"], 3)
	})
}

// expandPathsOfGetsInStatements reads what a get of several rows carries in one
// statement when it takes several: a related row that rows of two statements
// share owns what the statement that cut it least read.
func expandPathsOfGetsInStatements(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t1 := quarry.Scope{Tenant: "t1"}
		keys := []quarry.Key{{"d1"}, {"d3"}, {"d2"}, {"dx"}}
		whole := loadPaths(t, b)
		single := loadPaths(t, b, quarry.PageSize(1, 1))
		for _, expand := range []string{"commands", "commands.receipts,commands.tags", "site.devices"} {
			t.Run(expand, func(t *testing.T) {
				query := url.Values{filter.ParamExpand: {expand}}
				req, err := whole.Table().ParseGet(query)
				require.NoError(t, err)
				want, err := whole.GetMany(t.Context(), req, keys, t1)
				require.NoError(t, err)
				req, err = single.Table().ParseGet(query)
				require.NoError(t, err)
				got, err := single.GetMany(t.Context(), req, keys, t1)
				require.NoError(t, err)
				assert.Equal(t, want, got)
				assert.Equal(t, []quarry.Key{{"dx"}}, got.Missing)
			})
		}

		t.Run("cut at a share of each statement's own", func(t *testing.T) {
			// Two rows of each of two expansions: d1 and d3 take one each, and
			// d2, in a statement of its own, both devices of the site it shares
			// with d1.
			shared := loadPaths(t, b, quarry.MaxExpandRows(4))
			req, err := shared.Table().ParseGet(url.Values{filter.ParamExpand: {"site.devices"}})
			require.NoError(t, err)
			first, err := shared.GetMany(t.Context(), req, keys[:2], t1)
			require.NoError(t, err)
			assert.Equal(t, map[string][]string{"s1": {"d1"}, "s2": {"d3"}}, first.Relations["site.devices"])
			assert.Equal(t, map[string][]string{"site.devices": {"s1"}}, first.Truncated)
			both, err := shared.GetMany(t.Context(), req, keys[:3], t1)
			require.NoError(t, err)
			assert.Equal(t, map[string][]string{"s1": {"d1", "d2"}, "s2": {"d3"}}, both.Relations["site.devices"])
			assert.Empty(t, both.Truncated)
			assert.Len(t, both.Expanded["site.devices"], 3)
		})
	})
}

// expandPathsGoverned expands paths of a list whose rows span tenants: each
// hop holds to the tenant of the row before it, and a path whose next rows
// are a tenant's cannot run through rows every tenant shares.
func expandPathsGoverned(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		devices := loadPaths(t, b)
		governance := &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}
		scope := quarry.Scope{Governance: governance}

		got := pathList(t, devices, url.Values{
			filter.ParamExpand:                            {"commands.receipts"},
			filter.ExpandFieldsParam("commands"):          {"id"},
			filter.ExpandFieldsParam("commands.receipts"): {"id"},
		}, scope)
		assert.Equal(t, map[string]map[string][]string{
			// c9 is t2's command for t1's d1; r6 is t2's receipt for t1's c1
			// and r8 t1's for t2's c8.
			"commands":          {"d1": {"c1", "c2"}, "d2": {"c3"}, "e1": {"c8"}},
			"commands.receipts": {"c1": {"r1", "r2"}, "c3": {"r4"}, "c8": {"r7"}},
		}, got.Relations)
		assert.Equal(t, map[string][]string{"commands.receipts": {"c1"}}, got.Truncated)

		shared := pathList(t, devices, url.Values{filter.ParamExpand: {"commands.device.site"}}, scope)
		assert.Equal(t, map[string][]string{"d1": {"s1"}, "d2": {"s1"}, "e1": {"s1"}}, shared.Relations["commands.device.site"])

		req, err := devices.Table().ParseList(url.Values{filter.ParamExpand: {"site.devices"}})
		require.NoError(t, err)
		_, err = devices.List(t.Context(), req, scope)
		var pe *quarryerr.Error
		require.ErrorAs(t, err, &pe)
		assert.Equal(t, quarryerr.CodeInvalidRelation.String(), pe.Code)
		assert.Equal(t, "site.devices", pe.Details[quarryerr.DetailField])
	})
}

// expandPathsKeyedWithinTenant expands a path through rows keyed within
// their tenant, which a page names without it: the path's owners are named
// the same way.
func expandPathsKeyedWithinTenant(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadTk(t, db, "NO ACTION")
		rels := tkRelations{
			foreignKey: []string{"site_id"},
			pairs:      quarry.Junction{Table: "tk_device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"},
			onDelete:   quarry.Restrict,
		}
		g := tkResources(t, p, rels, quarry.ExpandDepth(2))
		req, err := g.sites.Table().ParseList(url.Values{filter.ParamExpand: {"devices.tags"}})
		require.NoError(t, err)

		got := kit.EncodedExpansion(t, kit.ListPage(t, g.sites, req, quarry.Scope{Tenant: "t1"}))
		assert.Equal(t, map[string][]string{"2": {"blue", "red"}, "10": {"red"}}, got.Relations["devices.tags"])

		// Spanning tenants, the page names each device with its tenant, and
		// so do the path's owners.
		governance := &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}
		spanning := kit.EncodedExpansion(t, kit.ListPage(t, g.sites, req, quarry.Scope{Governance: governance}))
		var devices map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(spanning.Expanded["devices"], &devices))
		require.Len(t, devices, 3)
		owners := slices.Sorted(maps.Keys(spanning.Relations["devices.tags"]))
		assert.Equal(t, slices.Sorted(maps.Keys(devices)), owners, "each device has tags")
		tags := 0
		for _, related := range spanning.Relations["devices.tags"] {
			tags += len(related)
		}
		assert.Equal(t, 5, tags, "t1's three pairs and t2's two")
	})
}
