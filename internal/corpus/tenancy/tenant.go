//go:build integration

package tenancy

import (
	"database/sql"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// Requests whose tenant columns are reached through relations at depth
// two, through pair tables and with mixed types, against rows of tenant 2
// that point at tenant 1's rows, on each backend.
func tenantKeyGraph(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runTenantKeyGraph)
}

func runTenantKeyGraph(t *testing.T, b kit.SQLBackend) {
	// setup opens a fresh database holding tables, with its provider.
	setup := func(t *testing.T, tables ...fixtureTable) (*quarry.Provider, *sql.DB) {
		t.Helper()
		p, db := b.Open(t)
		for _, f := range tables {
			b.Load(t, db, f.table, f.rows)
		}
		return p, db
	}
	id := func(name string) kit.SQLColumn {
		id := kit.Column[int64](name).Required()
		return id
	}
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}

	t.Run("an owner without a tenant binds a depth-two integer column and its pair tables", func(t *testing.T) {
		p, db := setup(t,
			fixtureTable{kit.SQLTable{Name: "devices", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), text("name")}},
				[][]any{{1, "alpha"}, {2, "beta"}}},
			fixtureTable{kit.SQLTable{Name: "commands", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("device_id"), text("status")}},
				[][]any{{10, 1, "sent"}, {11, 2, "sent"}}},
			fixtureTable{kit.SQLTable{Name: "logs", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), id("command_id"), text("level")}},
				[][]any{{100, 1, 10, "error"}, {101, 2, 11, "error"}, {102, 2, 10, "error"}}},
			fixtureTable{kit.SQLTable{Name: "tags", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), text("label")}},
				[][]any{{20, "red"}}},
			fixtureTable{kit.SQLTable{Name: "device_tags", Key: []string{"device_id", "tag_id"}, Columns: []kit.SQLColumn{id("device_id"), id("tag_id"), id("tenant_id")}},
				[][]any{{1, 20, 1}, {2, 20, 2}}},
		)
		devicesDef := quarrytest.Global[quarrytest.UntenantedDevice]("devices")
		commands := quarrytest.Global[quarrytest.UntenantedCommand]("commands")
		model := quarry.MustModel(
			quarry.Related(devicesDef, "commands", quarry.HasMany(commands, "device_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))),
			quarry.Related(devicesDef, "tags", quarry.ManyToMany(quarrytest.Global[quarrytest.UntenantedTag]("tags"),
				quarry.Junction{Table: "device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}, quarry.Indexed())),
			// Declared last: devices learns its key from a relation of its target.
			quarry.Related(commands, "logs", quarry.HasMany(quarrytest.Tenanted[quarrytest.GraphLog[int]]("logs"), "command_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))),
		)
		bound := quarrytest.BindModel(t, model, p)
		devices := quarry.Of(bound, devicesDef)

		assert.Equal(t, []int{1}, tenantIDs(t, db, devices, quarrytest.DepthTwoFilter, "1"))
		assert.Equal(t, []int{1, 2}, tenantIDs(t, db, devices, quarrytest.DepthTwoFilter, "2"), "tenant 2's error log on device 1's command is tenant 2's")
		assert.Equal(t, []int{1}, tenantIDs(t, db, devices, `{"tags":20}`, "1"))
		assert.Equal(t, []int{2}, tenantIDs(t, db, devices, `{"tags":20}`, "2"))
	})

	t.Run("integer columns of different widths bind the tenant both hold", func(t *testing.T) {
		p, db := setup(t,
			fixtureTable{kit.SQLTable{Name: "devices", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("name")}},
				[][]any{{1, 1, "alpha"}, {2, 1, "beta"}, {3, 2, "gamma"}}},
			fixtureTable{kit.SQLTable{Name: "commands", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), kit.Column[int32]("tenant_id").Required().Holding(kit.Postgres, "INTEGER"), id("device_id"), text("status")}},
				[][]any{{10, 1, 1, "sent"}, {11, 2, 2, "sent"}}},
		)
		devicesDef := quarrytest.Tenanted[quarrytest.GraphDevice[int64]]("devices")
		model := quarry.MustModel(quarry.Related(devicesDef, "commands", quarry.HasMany(quarrytest.Tenanted[quarrytest.GraphCommand[int32]]("commands"), "device_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))))
		bound := quarrytest.BindModel(t, model, p)
		devices := quarry.Of(bound, devicesDef)

		assert.Equal(t, []int{1}, tenantIDs(t, db, devices, `{"commands":{"$some":{"status":"sent"}}}`, "1"))
		quarrytest.Checked(t, devices.Table().Provider())
		_, err := quarryplan.List(devices.Table(), nil, quarry.Scope{Tenant: "3000000000"})
		assert.ErrorIs(t, err, quarry.ErrTenantInvalid, "commands.tenant_id cannot hold it")
	})

	t.Run("a string column beside a UUID one holds its canonical text", func(t *testing.T) {
		const tenant1, tenant2 = "3f2504e0-4f89-41d3-9a0c-0305e82c3301", "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
		p, db := setup(t,
			fixtureTable{kit.SQLTable{Name: "devices", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), kit.Column[uuid.UUID]("tenant_id").Required(), text("name")}},
				[][]any{{1, tenant1, "alpha"}, {2, tenant1, "beta"}, {3, tenant2, "gamma"}}},
			fixtureTable{kit.SQLTable{Name: "commands", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), text("tenant_id"), id("device_id"), text("status")}},
				[][]any{{10, tenant1, 1, "sent"}, {11, tenant2, 2, "sent"}}},
		)
		devicesDef := quarrytest.Tenanted[quarrytest.GraphDevice[uuid.UUID]]("devices")
		model := quarry.MustModel(quarry.Related(devicesDef, "commands", quarry.HasMany(quarrytest.Tenanted[quarrytest.GraphCommand[string]]("commands"), "device_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))))
		bound := quarrytest.BindModel(t, model, p)
		devices := quarry.Of(bound, devicesDef)

		upper := strings.ToUpper(tenant1)
		assert.Equal(t, []int{1}, tenantIDs(t, db, devices, `{"commands":{"$some":{"status":"sent"}}}`, upper))
		assert.Equal(t, []int{2}, tenantIDs(t, db, devices, `{"commands":{"$none":{"status":"sent"}}}`, upper),
			"tenant 2's command on device 2 is not tenant 1's")
	})
}

// fixtureTable is a fixture table and the rows it holds.
type fixtureTable struct {
	table kit.SQLTable
	rows  [][]any
}

// tenantIDs is the ids of the rows r lists for filterJSON in tenant: the
// rows of quarryplan.List's page statement, whose first column is the id.
func tenantIDs[T any](t *testing.T, db *sql.DB, r *quarry.Resource[T], filterJSON, tenant string) []int {
	t.Helper()
	req, err := r.Table().ParseListInput(quarry.ListInput{Filter: filterJSON})
	require.NoError(t, err)
	quarrytest.Checked(t, r.Table().Provider())
	plan, err := quarryplan.List(r.Table(), req, quarry.Scope{Tenant: tenant})
	require.NoError(t, err)
	iDs := quarrytest.ItemIDs(dbtest.QueryRows[[]any](t, db, plan.Page.SQL, plan.Page.Args...), func(row []any) int {
		n := int(kit.AsInt64(t, row[0]))
		return n
	})
	return iDs
}

type intTenantDevice struct {
	ID       int    `json:"id"   db:"id"   quarry:"filter,sort"`
	TenantID int    `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name" quarry:"filter,sort,patch"`
}

type intTenantTag struct {
	ID       int    `json:"id"    db:"id"    quarry:"filter,sort"`
	TenantID int    `json:"-"     db:"tenant_id"`
	Label    string `json:"label" db:"label" quarry:"filter"`
}

// loadIntTenants loads tenants 1 and 2 keyed by integer columns into db.
// Tenant 2's rows point at tenant 1's devices (a pending command on device
// 2, a pair of device 1 with tenant 2's tag) so a relation that lost its
// tenant floor would match them.
func loadIntTenants(t *testing.T, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	id := func(name string) kit.SQLColumn {
		id := kit.Column[int32](name).Required().Holding(kit.Postgres, "INTEGER")
		return id
	}
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	b.Load(t, db, kit.SQLTable{Name: "devices", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("name")}},
		[][]any{{1, 1, "alpha"}, {2, 1, "beta"}, {3, 2, "gamma"}})
	b.Load(t, db, kit.SQLTable{Name: "commands", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), id("device_id"), text("status")}},
		[][]any{{10, 1, 1, "pending"}, {11, 1, 2, "done"}, {12, 2, 2, "pending"}})
	b.Load(t, db, kit.SQLTable{Name: "tags", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("label")}},
		[][]any{{20, 1, "red"}, {21, 2, "blue"}})
	b.Load(t, db, kit.SQLTable{Name: "device_tags", Key: []string{"device_id", "tag_id"}, Columns: []kit.SQLColumn{id("device_id"), id("tag_id"), id("tenant_id")}},
		[][]any{{1, 20, 1}, {1, 21, 2}, {3, 21, 2}})
}

// intTenantResources binds the devices, with their relations, on p.
func intTenantResources(t *testing.T, p *quarry.Provider) *quarry.Resource[intTenantDevice] {
	t.Helper()
	devicesDef := quarry.MustDefine[intTenantDevice]("devices", quarry.TenantColumn("tenant_id"))
	commands := quarry.MustDefine[quarrytest.TenantKeyCommand]("commands", quarry.TenantColumn("tenant_id"))
	tags := quarry.MustDefine[intTenantTag]("tags", quarry.TenantColumn("tenant_id"))
	model := quarry.MustModel(
		quarry.Related(devicesDef, "commands", quarry.HasMany(commands, "device_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))),
		quarry.Related(devicesDef, "tags", quarry.ManyToMany(tags,
			quarry.Junction{Table: "device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"},
			quarry.Indexed(), quarry.Includable(), quarry.Writable())),
	)
	bound := quarrytest.BindModel(t, model, p)
	devices := quarry.Of(bound, devicesDef)
	return devices
}

func integerTenantKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runIntegerTenantKeys)
}

func runIntegerTenantKeys(t *testing.T, b kit.SQLBackend) {
	provider, db := b.Open(t)
	loadIntTenants(t, b, db)
	devices := intTenantResources(t, provider)
	list := func(tenant string, q url.Values) *filter.Page[intTenantDevice] {
		t.Helper()
		req, err := devices.Table().ParseList(q)
		require.NoError(t, err)
		page := kit.ListPage(t, devices, req, quarry.Scope{Tenant: tenant})
		return page
	}
	ids := func(page *filter.Page[intTenantDevice]) []int {
		ids := quarrytest.ItemIDs(page.Items, func(dev intTenantDevice) int { return dev.ID })
		return ids
	}

	t.Run("lists and counts the tenant's rows", func(t *testing.T) {
		page := list("1", url.Values{filter.ParamIncludeTotal: {"exact"}})
		assert.Equal(t, []int{1, 2}, ids(page))
		require.NotNil(t, page.PageInfo.TotalCount)
		assert.Equal(t, int64(2), *page.PageInfo.TotalCount)
		assert.Equal(t, []int{3}, ids(list("2", nil)))
	})

	t.Run("relation predicates reach only the tenant's related rows", func(t *testing.T) {
		page := list("1", url.Values{filter.ParamFilter: {`{"commands":{"$some":{"status":"pending"}}}`}})
		assert.Equal(t, []int{1}, ids(page), "tenant 2's pending command on device 2 is not tenant 1's")
		page = list("1", url.Values{filter.ParamFilter: {`{"tags":21}`}})
		assert.Empty(t, ids(page), "device 1's pair with tenant 2's tag is not tenant 1's")
	})

	t.Run("includes return only the tenant's pairs", func(t *testing.T) {
		page := list("1", url.Values{filter.ParamInclude: {"tags"}})
		assert.Equal(t, []int{1, 2}, ids(page))
		assert.Equal(t, map[string][]string{"1": {"20"}}, page.Relations["tags"], "not device 1's pair with tenant 2's tag")
	})

	t.Run("updates and membership writes stay in the tenant", func(t *testing.T) {
		p, err := devices.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		res, err := devices.Update(t.Context(), p, quarry.ByID(3), quarry.Scope{Tenant: "1"})
		require.NoError(t, err)
		assert.Empty(t, res.Changed, "device 3 is tenant 2's")
		assert.Len(t, res.Missing, 1)

		p, err = devices.Table().ParseMergePatch([]byte(`{"tags":[20, 21]}`))
		require.NoError(t, err)
		res, err = devices.Update(t.Context(), p, quarry.ByID(2), quarry.Scope{Tenant: "1"})
		require.NoError(t, err)
		require.Len(t, res.Changed, 1, "its memberships moved")
		assert.Equal(t, int64(1), res.RelationRows, "only tenant 1's tag 20 is paired")
		var pairs [][]any
		for _, row := range kit.NormalizeInts(t, b.TableRows(t, db, "device_tags", "device_id", "tag_id", "tenant_id")) {
			if row[0] == int64(2) {
				pairs = append(pairs, row)
			}
		}
		assert.Equal(t, [][]any{{int64(2), int64(20), int64(1)}}, pairs, "tenant 2's tag is not paired")
	})
}

type int32TenantDevice struct {
	ID       int    `json:"id"   db:"id"   quarry:"filter,sort"`
	TenantID int32  `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name" quarry:"filter,sort,patch"`
}

// A pair table's membership statements bind the tenant as the owner's
// tenant column holds it, an integer: on SQLite a pair table that declares
// no column types holds what was bound, and a tenant bound as text would
// delete no pair it replaces.
func integerTenantKeysPairsHoldTheBoundKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		id := func(name string) kit.SQLColumn {
			id := kit.Column[int64](name).Required()
			return id
		}
		text := func(name string) kit.SQLColumn {
			text := kit.Column[string](name).Required()
			return text
		}
		// untyped is a pair column SQLite declares no type for.
		untyped := func(name string) kit.SQLColumn {
			untyped := kit.Column[int64](name).Holding(kit.SQLite, "")
			return untyped
		}
		b.Load(t, db, kit.SQLTable{Name: "devices", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("name")}},
			[][]any{{1, 44, "alpha"}})
		b.Load(t, db, kit.SQLTable{Name: "commands", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), id("device_id"), text("status")}},
			[][]any{{7, 44, 1, "sent"}, {8, 44, 1, "sent"}})
		b.Load(t, db, kit.SQLTable{Name: "device_commands", Key: []string{"device_id", "command_id", "tenant_id"}, Columns: []kit.SQLColumn{untyped("device_id"), untyped("command_id"), untyped("tenant_id")}},
			[][]any{{1, 8, 44}})
		junction := quarry.Junction{Table: "device_commands", Source: []string{"device_id"}, Target: []string{"command_id"}, Tenant: "tenant_id"}
		devicesDef := quarry.MustDefine[int32TenantDevice]("devices", quarry.TenantColumn("tenant_id"))
		model := quarry.MustModel(quarry.Related(devicesDef, "commands", quarry.ManyToMany(quarry.MustDefine[quarrytest.TenantKeyCommand]("commands", quarry.TenantColumn("tenant_id")),
			junction, quarry.Includable(), quarry.Writable())))
		bound := quarrytest.BindModel(t, model, provider)
		devices := quarry.Of(bound, devicesDef)
		p, err := devices.Table().ParseMergePatch([]byte(`{"commands":[7]}`))
		require.NoError(t, err)
		res, err := devices.Update(t.Context(), p, quarry.ByID(1), quarry.Scope{Tenant: "44"})
		require.NoError(t, err)
		assert.Equal(t, int64(2), res.RelationRows, "the pair to 8 removed, the pair to 7 added")
		assert.Equal(t, [][]any{{int64(1), int64(7), int64(44)}},
			kit.NormalizeInts(t, b.TableRows(t, db, "device_commands", "device_id", "command_id", "tenant_id")))
		if b.Engine == kit.SQLite {
			assert.Equal(t, []string{"integer"}, dbtest.QueryRows[string](t, db, `SELECT typeof(tenant_id) FROM device_commands`))
		}
	})
}
