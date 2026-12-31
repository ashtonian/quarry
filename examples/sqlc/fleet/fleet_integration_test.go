//go:build integration

package fleet

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
)

// registeredAt is the instant the tests' clock reads.
var registeredAt = time.Date(2026, time.November, 30, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // a test fixture

// clock reads registeredAt.
func clock() time.Time {
	return registeredAt
}

var (
	acme   = quarry.Scope{Tenant: "acme"}   //nolint:gochecknoglobals // a test fixture
	globex = quarry.Scope{Tenant: "globex"} //nolint:gochecknoglobals // a test fixture
)

// mergePatch is the media type of a JSON Merge Patch.
const mergePatch = "application/merge-patch+json"

func sensor(id, name string) Device {
	device := Device{ID: id, Name: name, Kind: "sensor", Firmware: "1.0.0"}
	return device
}

// ids are the keys of devices, in order.
func ids(devices []Device) []string {
	keys := make([]string, len(devices))
	for i, device := range devices {
		keys[i] = device.ID
	}
	return keys
}

// requireDevice holds got to want as a client reads them: the JSON each
// encodes, which a timestamp in another location changes though its
// instant is the same.
func requireDevice(t *testing.T, want, got Device) {
	t.Helper()
	wantJSON, err := json.Marshal(want)
	require.NoError(t, err)
	gotJSON, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, string(wantJSON), string(gotJSON))
	assert.Equal(t, want.TenantID, got.TenantID)
}

// A registration keeps the device quarry created and the audit entry sqlc
// wrote: both commit in the one transaction.
func TestRegister_KeepsTheDeviceAndItsAuditEntryTogether(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		registered, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)
		assert.Equal(t, "acme", registered.TenantID)
		assert.True(t, registeredAt.Equal(registered.CreatedAt))
		assert.Equal(t, int64(1), registered.Version)

		page, err := fleet.List(t.Context(), acme, url.Values{})
		require.NoError(t, err)
		require.Len(t, page.Items, 1)
		requireDevice(t, registered, page.Items[0])

		trail, err := fleet.AuditTrail(t.Context(), acme, "d1")
		require.NoError(t, err)
		require.Len(t, trail, 1)
		assert.Equal(t, ActionRegistered, trail[0].Action)
		assert.Equal(t, "ops@acme", trail[0].Actor)
		assert.True(t, registeredAt.Equal(trail[0].At))
	})
}

// An audit entry the database refuses rolls back the device quarry
// created before it in the same transaction: neither is kept, and the
// device registers afterwards as if it never had been.
func TestRegister_RollsBackTheDeviceWhenTheDatabaseRefusesItsAuditEntry(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "", sensor("d1", "Boiler sensor"))
		require.Error(t, err)
		assert.True(t, db.checkViolation(err), "the audit table's CHECK constraint refuses an entry with no actor: %v", err)

		page, err := fleet.List(t.Context(), acme, url.Values{})
		require.NoError(t, err)
		assert.Empty(t, page.Items, "the device quarry created is rolled back with the entry")
		trail, err := fleet.AuditTrail(t.Context(), acme, "d1")
		require.NoError(t, err)
		assert.Empty(t, trail)

		_, err = fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err, "no row of the rolled-back registration holds the key")
	})
}

// A device quarry refuses writes no audit entry: a second registration of
// a key is a conflict, and the trail holds the first alone.
func TestRegister_WritesNoAuditEntryForADeviceQuarryRefuses(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)
		_, err = fleet.Register(t.Context(), acme, "intruder@acme", sensor("d1", "Another"))
		require.ErrorIs(t, err, quarry.ErrConflict)

		trail, err := fleet.AuditTrail(t.Context(), acme, "d1")
		require.NoError(t, err)
		require.Len(t, trail, 1)
		assert.Equal(t, "ops@acme", trail[0].Actor)
	})
}

// An update writes the device through quarry's merge patch, which names
// only the members it changes, and records the change through sqlc; a
// patch that changes nothing records nothing, and a key the scope does not
// reach is quarry.ErrNotFound.
func TestUpdate_RecordsWhatThePatchChanged(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)

		updated, err := fleet.Update(t.Context(), acme, "fw@acme", "d1", mergePatch, strings.NewReader(`{"firmware":"1.1.0","online":true}`))
		require.NoError(t, err)
		assert.Equal(t, "1.1.0", updated.Firmware)
		assert.True(t, updated.Online)
		assert.Equal(t, "Boiler sensor", updated.Name, "a member the patch leaves out keeps its value")
		assert.Equal(t, int64(2), updated.Version)

		unchanged, err := fleet.Update(t.Context(), acme, "fw@acme", "d1", mergePatch, strings.NewReader(`{}`))
		require.NoError(t, err)
		assert.Equal(t, int64(2), unchanged.Version)

		trail, err := fleet.AuditTrail(t.Context(), acme, "d1")
		require.NoError(t, err)
		require.Len(t, trail, 2)
		assert.Equal(t, ActionUpdated, trail[1].Action)
		assert.Equal(t, "fw@acme", trail[1].Actor)

		_, err = fleet.Update(t.Context(), globex, "fw@globex", "d1", mergePatch, strings.NewReader(`{"firmware":"9.9.9"}`))
		require.ErrorIs(t, err, quarry.ErrNotFound, "another tenant's update reaches no device")
	})
}

// An audit entry the database refuses rolls back the update quarry wrote
// before it.
func TestUpdate_RollsBackThePatchWhenTheDatabaseRefusesItsAuditEntry(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)
		_, err = fleet.Update(t.Context(), acme, "", "d1", mergePatch, strings.NewReader(`{"firmware":"2.0.0"}`))
		require.Error(t, err)
		assert.True(t, db.checkViolation(err), "%v", err)

		page, err := fleet.List(t.Context(), acme, url.Values{})
		require.NoError(t, err)
		require.Len(t, page.Items, 1)
		assert.Equal(t, "1.0.0", page.Items[0].Firmware)
		assert.Equal(t, int64(1), page.Items[0].Version)
	})
}

// What a client shapes is quarry's: flat and JSON filters, a sort, keyset
// pages and facets, each in one request where sqlc would need a query per
// combination or the workarounds docs/guides/sqlc.md maps.
func TestList_ShapesWhatAClientAsksFor(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		for _, device := range []Device{
			sensor("d1", "Boiler sensor"),
			sensor("d2", "Attic sensor"),
			{ID: "d3", Name: "Roof gateway", Kind: "gateway", Firmware: "3.0.0"},
			sensor("d4", "Cellar sensor"),
		} {
			_, err := fleet.Register(t.Context(), acme, "ops@acme", device)
			require.NoError(t, err)
		}

		query := url.Values{"kind": {"sensor"}, "sort": {"-name"}, "page_size": {"2"}}
		first, err := fleet.List(t.Context(), acme, query)
		require.NoError(t, err)
		assert.Equal(t, []string{"d4", "d1"}, ids(first.Items))
		require.True(t, first.PageInfo.HasNextPage)
		query.Set("cursor", string(first.PageInfo.EndCursor))
		second, err := fleet.List(t.Context(), acme, query)
		require.NoError(t, err)
		assert.Equal(t, []string{"d2"}, ids(second.Items))

		either := url.Values{"filter": {`{"$or":[{"kind":"gateway"},{"name":"Attic sensor"}]}`}, "sort": {"id"}}
		filtered, err := fleet.List(t.Context(), acme, either)
		require.NoError(t, err)
		assert.Equal(t, []string{"d2", "d3"}, ids(filtered.Items))

		faceted, err := fleet.List(t.Context(), acme, url.Values{"facets": {"kind"}, "page_size": {"0"}})
		require.NoError(t, err)
		counts := map[string]int64{}
		for _, bucket := range faceted.Facets["kind"] {
			counts[bucket.Key] = bucket.Count
		}
		assert.Equal(t, map[string]int64{"sensor": 3, "gateway": 1}, counts)
	})
}

// A fixed query sqlc owns returns devices rows as sqlc's model, which the
// store maps to the resource's type: the same devices, field for field, as
// quarry returned.
func TestUnchangedDevices_MapsSqlcRowsToTheResourceType(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		var registered []Device
		for _, device := range []Device{sensor("d1", "Boiler sensor"), sensor("d2", "Attic sensor"), sensor("d3", "Cellar sensor")} {
			created, err := fleet.Register(t.Context(), acme, "ops@acme", device)
			require.NoError(t, err)
			registered = append(registered, created)
		}
		_, err := fleet.Update(t.Context(), acme, "fw@acme", "d2", mergePatch, strings.NewReader(`{"firmware":"1.1.0"}`))
		require.NoError(t, err)

		unchanged, err := fleet.UnchangedDevices(t.Context(), acme)
		require.NoError(t, err)
		require.Equal(t, []string{"d1", "d3"}, ids(unchanged))
		requireDevice(t, registered[0], unchanged[0])
		requireDevice(t, registered[2], unchanged[1])
	})
}

// A report sqlc owns counts each actor's changes, the most active first.
func TestActivity_CountsEachActorsChanges(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)
		_, err = fleet.Register(t.Context(), acme, "ops@acme", sensor("d2", "Attic sensor"))
		require.NoError(t, err)
		_, err = fleet.Update(t.Context(), acme, "fw@acme", "d1", mergePatch, strings.NewReader(`{"firmware":"1.1.0"}`))
		require.NoError(t, err)

		activity, err := fleet.Activity(t.Context(), acme)
		require.NoError(t, err)
		require.Len(t, activity, 2)
		assert.Equal(t, "ops@acme", activity[0].Actor)
		assert.Equal(t, int64(2), activity[0].Changes)
		assert.Equal(t, "fw@acme", activity[1].Actor)
		assert.Equal(t, int64(1), activity[1].Changes)
		assert.True(t, registeredAt.Equal(activity[1].LastChange))
	})
}

// quarry holds its statements to the scope's tenant; the fixed queries
// name the tenant themselves, so another tenant reaches neither, and a
// scope without a tenant is refused by both.
func TestTenants_ReachOnlyTheirOwnDevicesThroughEitherLayer(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		_, err := fleet.Register(t.Context(), acme, "ops@acme", sensor("d1", "Boiler sensor"))
		require.NoError(t, err)

		page, err := fleet.List(t.Context(), globex, url.Values{})
		require.NoError(t, err)
		assert.Empty(t, page.Items)
		trail, err := fleet.AuditTrail(t.Context(), globex, "d1")
		require.NoError(t, err)
		assert.Empty(t, trail)
		unchanged, err := fleet.UnchangedDevices(t.Context(), globex)
		require.NoError(t, err)
		assert.Empty(t, unchanged)

		_, err = fleet.List(t.Context(), quarry.Scope{}, url.Values{})
		require.ErrorIs(t, err, quarry.ErrTenantRequired)
		_, err = fleet.AuditTrail(t.Context(), quarry.Scope{}, "d1")
		require.ErrorIs(t, err, quarry.ErrTenantRequired)
	})
}

// A pool that decodes timestamptz in time.Local, pgx's default, is refused:
// sqlc's reads on it would encode a device's created_at with the host's
// offset where quarry's encode Z.
func TestNewPostgres_RefusesAPoolDecodingLocalTime(t *testing.T) {
	pool := openPool(t, nil)
	_, err := NewPostgres(t.Context(), pool, clock)
	require.ErrorIs(t, err, ErrLocalTimestamps)
}

func TestReports_RetainDeviceStateAfterPruning(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		ctx := t.Context()
		for _, id := range []string{"a", "b"} {
			_, err := fleet.Register(ctx, acme, "ops", sensor(id, id))
			require.NoError(t, err)
		}
		_, err := fleet.Register(ctx, globex, "other", sensor("c", "c"))
		require.NoError(t, err)
		_, err = fleet.Update(ctx, acme, "ops", "a", mergePatch, strings.NewReader(`{"online":true}`))
		require.NoError(t, err)
		count, err := fleet.devices.Table().Count(ctx, nil, acme)
		require.NoError(t, err)
		assert.EqualValues(t, 2, count.N)
		check := func() {
			t.Helper()
			own, ownErr := fleet.UnchangedDevices(ctx, acme)
			require.NoError(t, ownErr)
			assert.Equal(t, []string{"b"}, ids(own))
			other, otherErr := fleet.UnchangedDevices(ctx, globex)
			require.NoError(t, otherErr)
			assert.Equal(t, []string{"c"}, ids(other))
		}
		check()
		const purge = "DELETE FROM device_audit WHERE tenant_id = 'acme'"
		switch store := fleet.store.(type) {
		case *postgresStore:
			_, err = store.pool.Exec(ctx, purge)
		case *sqliteStore:
			_, err = store.db.ExecContext(ctx, purge)
		default:
			t.Fatal("unknown store")
		}
		require.NoError(t, err)
		check()
		trail, err := fleet.AuditTrail(ctx, acme, "a")
		require.NoError(t, err)
		assert.Empty(t, trail)
		activity, err := fleet.Activity(ctx, globex)
		require.NoError(t, err)
		require.Len(t, activity, 1)
		assert.Equal(t, "other", activity[0].Actor)
	})
}

func TestReports_BoundHistoryAndPages(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		ctx := t.Context()
		for i := range 102 {
			id := fmt.Sprintf("d%03d", i)
			_, err := fleet.Register(ctx, acme, "ops", sensor(id, id))
			require.NoError(t, err)
		}
		for i := range 101 {
			patch := fmt.Sprintf(`{"name":"sensor %d"}`, i)
			_, err := fleet.Update(ctx, acme, "editor", "d000", mergePatch, strings.NewReader(patch))
			require.NoError(t, err)
		}
		first, err := fleet.UnchangedDevices(ctx, acme)
		require.NoError(t, err)
		require.Len(t, first, 100)
		next, err := fleet.UnchangedDevicesAfter(ctx, acme, first[99].ID)
		require.NoError(t, err)
		assert.Equal(t, []string{"d101"}, ids(next))

		const count = "SELECT count(*) FROM device_audit WHERE tenant_id = 'acme' AND device_id = 'd000'"
		var stored int
		switch store := fleet.store.(type) {
		case *postgresStore:
			err = store.pool.QueryRow(ctx, count).Scan(&stored)
		case *sqliteStore:
			err = store.db.QueryRowContext(ctx, count).Scan(&stored)
		}
		require.NoError(t, err)
		assert.Equal(t, 100, stored)
		trail, err := fleet.AuditTrail(ctx, acme, "d000")
		require.NoError(t, err)
		require.Len(t, trail, 100)
		assert.Equal(t, ActionUpdated, trail[0].Action)
		assert.Less(t, trail[0].ID, trail[99].ID)
		activity, err := fleet.Activity(ctx, acme)
		require.NoError(t, err)
		require.Len(t, activity, 1)
		assert.Equal(t, int64(100), activity[0].Changes)
		assert.Equal(t, "editor", activity[0].Actor)
	})
}

func TestListPartial_EncodesTheFieldMask(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		ctx := t.Context()
		_, err := fleet.Register(ctx, acme, "ops", sensor("a", "Boiler"))
		require.NoError(t, err)
		page, err := fleet.ListPartial(ctx, acme, url.Values{"fields": {"name"}, "sort": {"id"}})
		require.NoError(t, err)
		data, err := json.Marshal(page.Items)
		require.NoError(t, err)
		assert.JSONEq(t, `[{"name":"Boiler"}]`, string(data))
	})
}

func TestUnchangedDevices_EmptyKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db database) {
		fleet := db.open(t, clock)
		ctx := t.Context()
		_, err := fleet.Register(ctx, acme, "ops", sensor("", "Boiler"))
		require.NoError(t, err)
		devices, err := fleet.UnchangedDevices(ctx, acme)
		require.NoError(t, err)
		assert.Equal(t, []string{""}, ids(devices))
		next, err := fleet.UnchangedDevicesAfter(ctx, acme, "")
		require.NoError(t, err)
		assert.Empty(t, next)
	})
}
