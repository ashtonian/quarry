//go:build unit

package quarrysql_test

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryprovider"
	"github.com/ashtonian/quarry/quarrysql"
)

type Device struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
	Status   string `json:"status"    db:"status"    quarry:"filter,patch" enum:"active,offline"`
}

type Tag struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Label     string     `json:"label"      db:"label"      quarry:"filter"`
	DeletedAt *time.Time `json:"-"          db:"deleted_at"`
}

// The quarry README's quick start: a list request read and a patch applied
// under the server's scope, on the in-memory SQLite database Config's
// defaults name.
func Example_quickStart() {
	ctx := context.Background()
	db, err := quarrysql.Open(ctx, quarrysql.Config{
		DSN:            ":memory:",
		MaxOpenConns:   1,
		BusyTimeout:    5 * time.Second,
		SettleTimeout:  core.DefaultSettleTimeout,
		CatalogTimeout: core.DefaultCatalogTimeout,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	_, err = db.DB().ExecContext(ctx, `CREATE TABLE devices (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL);
		INSERT INTO devices VALUES ('d1', 't1', 'switch', 'active'), ('d2', 't1', 'router', 'active'),
			('d3', 't1', 'spare', 'active'), ('d4', 't1', 'desk', 'offline'), ('d5', 't2', 'core', 'active')`)
	if err != nil {
		fmt.Println(err)
		return
	}

	devices := quarry.MustNew[Device](db.Provider(), "devices", quarry.TenantColumn("tenant_id"), quarry.PageSize(25, 100))
	// Once every resource is built, before serving: PostgreSQL's and
	// CockroachDB's providers refuse a declaration their catalog contradicts.
	err = db.Provider().Check(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	scope := quarry.Scope{Tenant: "t1"}

	q, _ := url.ParseQuery(`status=active&filter={"name":{"$ne":"spare"}}&sort=name&page_size=10`)
	req, err := devices.Table().ParseList(q)
	if err != nil {
		fmt.Println(err)
		return
	}
	page, err := devices.List(ctx, req, scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, d := range page.Items {
		fmt.Println(d.ID, d.Name)
	}

	patch, err := devices.Table().ParseMergePatch([]byte(`{"status":"offline"}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := devices.Update(ctx, patch, quarry.ByID("d1"), scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Changed[0].ID, res.Changed[0].Status)

	// d5 is another tenant's: the scope does not reach it, so it is not found.
	other, err := devices.Update(ctx, patch, quarry.ByID("d5"), scope)
	fmt.Println(len(other.Changed)+len(other.Unchanged), err)
	// Output:
	// d2 router
	// d1 switch
	// d1 offline
	// 0 <nil>
}

// A membership change pairs only owners and targets the request may relate:
// its INSERT selects both rows, live and in the tenant, rather than binding
// raw keys, so of red (live, in t1), blue (deleted) and green (in t2) the
// update pairs d1 with red alone.
func Example_updateMembership() {
	ctx := context.Background()
	db, err := quarrysql.Open(ctx, quarrysql.Config{
		DSN:            ":memory:",
		MaxOpenConns:   1,
		BusyTimeout:    5 * time.Second,
		SettleTimeout:  core.DefaultSettleTimeout,
		CatalogTimeout: core.DefaultCatalogTimeout,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	for _, stmt := range []string{
		`CREATE TABLE devices (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL)`,
		`CREATE TABLE tags (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, label TEXT NOT NULL, deleted_at TEXT)`,
		`CREATE TABLE device_tags (device_id TEXT NOT NULL, tag_id TEXT NOT NULL, tenant_id TEXT NOT NULL, PRIMARY KEY (device_id, tag_id))`,
		`INSERT INTO devices VALUES ('d1', 't1', 'sensor', 'active')`,
		`INSERT INTO tags VALUES ('red', 't1', 'Red', NULL), ('blue', 't1', 'Blue', '2026-01-01T00:00:00.000000000Z'), ('green', 't2', 'Green', NULL)`,
	} {
		_, err := db.DB().ExecContext(ctx, stmt)
		if err != nil {
			fmt.Println(err)
			return
		}
	}
	deviceDef := quarry.MustDefine[Device]("devices", quarry.TenantColumn("tenant_id"))
	tagDef := quarry.MustDefine[Tag]("tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	model := quarry.MustModel(quarry.Related(deviceDef, "tags",
		quarry.ManyToMany(tagDef, quarry.Junction{Table: "device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}, quarry.Writable())))
	bound, err := model.Bind(db.Provider())
	if err != nil {
		fmt.Println(err)
		return
	}
	devices := quarry.Of(bound, deviceDef)

	parsed, err := devices.Table().ParsePatch([]byte(`[{"op":"add","path":"/tags","value":["red","blue","green"]}]`))
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := devices.Update(ctx, parsed, quarry.ByID("d1"), quarry.Scope{Tenant: "t1"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("pairs written:", res.RelationRows)
	var device, tag, tenant string
	err = db.DB().QueryRowContext(ctx, `SELECT device_id, tag_id, tenant_id FROM device_tags`).Scan(&device, &tag, &tenant)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(device, tag, tenant)
	// Output:
	// pairs written: 1
	// d1 red t1
}

// The program the quarry package documentation opens with: the provider the
// configuration names, a resource declared and bound on it, a list, a get, a
// create and an update.
func Example_configuredProvider() {
	ctx := context.Background()
	settings := struct {
		Provider string
		SQLite   quarrysql.Config
	}{
		Provider: quarrysql.Name,
		SQLite: quarrysql.Config{
			DSN:            ":memory:",
			MaxOpenConns:   1,
			BusyTimeout:    5 * time.Second,
			SettleTimeout:  core.DefaultSettleTimeout,
			CatalogTimeout: core.DefaultCatalogTimeout,
		},
	}
	db, err := quarryprovider.Open(ctx, settings.Provider, quarrysql.Choice(settings.SQLite))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = db.Close() }()
	// The application's migrations create its tables; here, through the
	// SQLite handle the configuration chose.
	sqlite, ok := db.(*quarrysql.Database)
	if !ok {
		fmt.Println("not SQLite")
		return
	}
	_, err = sqlite.DB().ExecContext(ctx, `CREATE TABLE devices (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL);
		INSERT INTO devices VALUES ('d1', 't1', 'switch', 'active'), ('d2', 't1', 'router', 'offline'), ('d3', 't2', 'core', 'active')`)
	if err != nil {
		fmt.Println(err)
		return
	}

	def, err := quarry.Define[Device]("devices", quarry.TenantColumn("tenant_id"))
	if err != nil {
		fmt.Println(err)
		return
	}
	devices, err := def.Bind(db.Provider())
	if err != nil {
		fmt.Println(err)
		return
	}
	err = db.Provider().Check(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}

	// What a request carries: the caller's tenant, its query, a row's key,
	// and a create's and an update's body.
	tenant, id, body := "t1", "d1", []byte(`{"status":"offline"}`)
	query := url.Values{"status": {"active"}}
	newDevice := []byte(`{"id":"d4","name":"hub","status":"active"}`)
	scope := quarry.Scope{Tenant: tenant}
	req, err := devices.Table().ParseList(query)
	if err != nil {
		fmt.Println(err)
		return
	}
	page, err := devices.List(ctx, req, scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, d := range page.Items {
		fmt.Println(d.ID, d.Name, d.Status)
	}
	row, err := devices.Get(ctx, nil, quarry.Key{id}, scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(row.Item.ID, row.Item.Name, row.Item.Status)
	create, err := devices.Table().ParseCreate(newDevice)
	if err != nil {
		fmt.Println(err)
		return
	}
	created, err := devices.Create(ctx, []*quarry.CreateRequest{create}, scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The scope filled the tenant column, which the body does not carry.
	for _, d := range created.Created {
		fmt.Println(d.ID, d.Name, d.Status, d.TenantID)
	}
	change, err := devices.Table().ParseMergePatch(body)
	if err != nil {
		fmt.Println(err)
		return
	}
	updated, err := devices.Update(ctx, change, quarry.ByID(id), scope)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, d := range updated.Changed {
		fmt.Println(d.ID, d.Name, d.Status)
	}
	// Output:
	// d1 switch active
	// d1 switch active
	// d4 hub active t1
	// d1 switch offline
}
