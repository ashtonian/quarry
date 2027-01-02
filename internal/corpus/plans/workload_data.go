//go:build integration

package plans

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/rowtype"
)

// The workload's catalog: wlTenants tenants, each with its own suppliers,
// tags and products, every product's tags in a pair table. A tenant holds
// enough products that an engine's planner prefers an index to a scan
// where one serves the request, and the catalog stays under PostgreSQL's
// ANALYZE sample (30,000 rows a table at the default statistics target),
// so every run plans from the same statistics. A tenant's tags are a
// vocabulary of wlTagsEach, of which its products carry the first
// wlTagsCarried: a planner reads a table of a page or two whole, once for
// each row of a loop where it would read a larger one by key, and the tag
// table is as large as a catalog's vocabulary, so the plans read it as
// they would in production, while each carried tag marks some hundreds of
// a tenant's products.
const (
	wlTenants       = 4
	wlProductsEach  = 6000
	wlSuppliersEach = 50
	wlTagsEach      = 2500
	wlTagsCarried   = 20
)

// wlProduct is a catalog product: a tenant's row, its supplier's key, a
// status of three, a price, a rating that may be missing, its creation
// time and a document of attributes: a color, a size, labels, and the
// product's own sku, which makes each document distinct, as a catalog's
// are, so no planner estimates a containment from a list of common
// documents. It has a column of each value type whose filter, sort or read
// takes a form of its own on some engine: the date it was released, the time
// of day orders for it close, its cost, the interval it takes to arrive, the
// address it was entered from and the id another system knows it by.
type wlProduct struct {
	ID         int64           `json:"id"          db:"id"          quarry:"filter,sort"`
	TenantID   int64           `json:"tenant_id"   db:"tenant_id"`
	SupplierID int64           `json:"supplier_id" db:"supplier_id" quarry:"filter,facet,create" facet:"terms"`
	Name       string          `json:"name"        db:"name"        quarry:"filter,sort,patch"`
	Status     string          `json:"status"      db:"status"      quarry:"filter,facet,patch" enum:"active,draft,archived" facet:"terms"`
	Price      float64         `json:"price"       db:"price"       quarry:"filter,sort,patch"`
	Rating     *float64        `json:"rating"      db:"rating"      quarry:"filter,sort,create"`
	CreatedAt  time.Time       `json:"created_at"  db:"created_at"  quarry:"filter,sort,create"`
	Attrs      json.RawMessage `json:"attrs"       db:"attrs"       quarry:"filter,create" paths:"color:string:filter+facet+indexed;size:int;labels:[]string:filter+indexed"`

	ReleasedOn rowtype.Date      `json:"released_on" db:"released_on" quarry:"filter,sort,create"`
	Cutoff     rowtype.LocalTime `json:"cutoff"      db:"cutoff"      quarry:"filter,sort,create"`
	Cost       decimal.Decimal   `json:"cost"        db:"cost"        quarry:"filter,sort,create"`
	LeadTime   rowtype.Interval  `json:"lead_time"   db:"lead_time"   quarry:"filter,create"`
	SourceIP   rowtype.Inet      `json:"source_ip"   db:"source_ip"   quarry:"filter,create"`
	ExternalID uuid.UUID         `json:"external_id" db:"external_id" quarry:"filter,sort,create"`
}

type wlSupplier struct {
	ID       int64  `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID int64  `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort"`
	Country  string `json:"country"   db:"country"   quarry:"filter,facet"`
}

type wlTag struct {
	ID       int64  `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID int64  `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter"`
}

// wlCatalog is the catalog's resources on one provider: a product belongs
// to its supplier and has its tags through wl_product_tags, each held to
// the request's tenant.
type wlCatalog struct {
	products  *quarry.Resource[wlProduct]
	suppliers *quarry.Resource[wlSupplier]
	tags      *quarry.Resource[wlTag]
}

func wlResources(t testing.TB, p *quarry.Provider) wlCatalog {
	t.Helper()
	products := quarry.MustDefine[wlProduct]("wl_products", quarry.TenantColumn("tenant_id"), quarry.PageSize(wlPageLen, 100))
	suppliers := quarry.MustDefine[wlSupplier]("wl_suppliers", quarry.TenantColumn("tenant_id"))
	tags := quarry.MustDefine[wlTag]("wl_tags", quarry.TenantColumn("tenant_id"))
	pairs := quarry.Junction{Table: "wl_product_tags", Source: []string{"product_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model, err := quarry.NewModel(
		quarry.Related(products, "supplier", quarry.BelongsTo(suppliers, "supplier_id", quarry.Unenforced())),
		quarry.Related(products, "tags", quarry.ManyToMany(tags, pairs, quarry.Indexed(), quarry.Includable(), quarry.Facetable(), quarry.Writable())),
	)
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, p)
	c := wlCatalog{
		products:  quarry.Of(bound, products),
		suppliers: quarry.Of(bound, suppliers),
		tags:      quarry.Of(bound, tags),
	}
	return c
}

// wlHash is splitmix64's output for i: the catalog derives every value from
// it, so each run, on every engine, holds the same rows.
func wlHash(i uint64) uint64 {
	z := i + 0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	hash := z ^ (z >> 31)
	return hash
}

// wlEpoch is the earliest creation time. Times are whole seconds, which
// every engine's timestamp holds exactly.
func wlEpoch() time.Time {
	epoch := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	return epoch
}

// The catalog's vocabularies. Names mix cases and a non-ASCII letter, so a
// text sort's order is code point order only under quarry's collation.
func wlCountries() []string {
	countries := []string{"DE", "US", "FR", "JP", "BR"}
	return countries
}

func wlColors() []string {
	colors := []string{"red", "teal", "black", "white", "olive", "Ruby"}
	return colors
}

func wlLabels() []string {
	labels := []string{"eco", "sale", "new", "bulk", "fragile", "imported", "local", "promo"}
	return labels
}

func wlWords() []string {
	words := []string{"Anvil", "bracket", "Cog", "Écrou", "flange", "Gear", "hinge", "Lever"}
	return words
}

// wlStatus is a product's status: three in five active, a quarter draft,
// the rest archived.
func wlStatus(h uint64) string {
	n := h % 20
	switch {
	case n < 12:
		return "active"
	case n < 17:
		return "draft"
	}
	return "archived"
}

// wlTenantOf is the tenant product id belongs to: the tenants' products
// interleave, as rows inserted over time by every tenant do.
func wlTenantOf(id int64) int64 {
	tenantOf := (id-1)%wlTenants + 1
	return tenantOf
}

// wlProducts is every product of the catalog, by id.
func wlProducts() []wlProduct {
	n := wlTenants * wlProductsEach
	out := make([]wlProduct, 0, n)
	words, colors, labels := wlWords(), wlColors(), wlLabels()
	for id := int64(1); id <= int64(n); id++ {
		h := wlHash(uint64(id))
		tenant := wlTenantOf(id)
		p := wlProduct{
			ID:         id,
			TenantID:   tenant,
			SupplierID: (tenant-1)*wlSuppliersEach + int64(h%wlSuppliersEach) + 1,
			Name:       fmt.Sprintf("%s %s %05d", words[(h>>8)%8], words[(h>>12)%8], id),
			Status:     wlStatus(h >> 16),
			Price:      float64((h>>24)%20000) / 100,
			CreatedAt:  wlEpoch().Add(time.Duration((h>>32)%(365*24*3600)) * time.Second),
			Attrs:      wlAttrs(id, colors[(h>>40)%6], int((h>>44)%5), labels[(h>>56)%8], labels[(h>>60)%8]),
			ExternalID: uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "product/%d", id)),
		}
		typed := wlHash(h)
		p.ReleasedOn = wlReleasedOn(typed)
		p.Cutoff = wlCutoff(typed >> 12)
		p.Cost = decimal.New(int64((typed>>24)%1_000_000), -4)
		p.LeadTime = wlLeadTime(typed >> 44)
		p.SourceIP = wlSourceIP(typed >> 52)
		if (h>>48)%10 >= 2 {
			rating := float64((h>>52)%50) / 10
			p.Rating = &rating
		}
		out = append(out, p)
	}
	return out
}

// wlReleasedOn is a day of the four years before the earliest creation time.
func wlReleasedOn(h uint64) rowtype.Date {
	before := 1 + int(h%1461)
	day := wlEpoch().AddDate(0, 0, -before)
	released := rowtype.Date(day.Format(time.DateOnly))
	return released
}

// wlCutoff is a minute of the day.
func wlCutoff(h uint64) rowtype.LocalTime {
	minute := h % (24 * 60)
	cutoff := rowtype.LocalTime(fmt.Sprintf("%02d:%02d:00", minute/60, minute%60))
	return cutoff
}

// wlLeadTime is one to ninety days. Half of those of thirty, sixty and ninety
// are written in months, which an interval's filter holds equal to the days.
func wlLeadTime(h uint64) rowtype.Interval {
	days := 1 + int32(h%90)
	inMonths := days%30 == 0 && (h>>7)%2 == 0
	if inMonths {
		months := rowtype.Interval{Months: days / 30}
		return months
	}
	lead := rowtype.Interval{Days: days}
	return lead
}

// wlSourceIP is a host of the address blocks reserved for documentation.
func wlSourceIP(h uint64) rowtype.Inet {
	blocks := [][3]byte{{192, 0, 2}, {198, 51, 100}, {203, 0, 113}}
	block := blocks[(h>>8)%3]
	host := netip.AddrFrom4([4]byte{block[0], block[1], block[2], byte(h)})
	source, err := rowtype.InetFromAddr(host)
	if err != nil {
		panic("corpus: an IPv4 address is an inet: " + err.Error())
	}
	return source
}

// wlAttrs is a product's document of attributes: one label, or two when
// they differ.
func wlAttrs(id int64, color string, size int, first, second string) json.RawMessage {
	labels := []string{first}
	if second != first {
		labels = append(labels, second)
	}
	doc, err := json.Marshal(map[string]any{"color": color, "size": size, "labels": labels, "sku": fmt.Sprintf("sku-%05d", id)})
	if err != nil {
		panic("corpus: a product's attributes marshal: " + err.Error())
	}
	return doc
}

// wlProductTags are each product's tags, none to two of its tenant's
// carried tags, as (tenant, product, tag) rows.
func wlProductTags(products []wlProduct) [][]any {
	var rows [][]any
	for _, p := range products {
		h := wlHash(uint64(p.ID) ^ 0x5bd1e995)
		first := h % wlTagsCarried
		count := (h >> 8) % 3
		for k := range count {
			tag := (p.TenantID-1)*wlTagsEach + int64((first+k*7)%wlTagsCarried) + 1
			rows = append(rows, []any{p.TenantID, p.ID, tag})
		}
	}
	return rows
}

// wlTables are the catalog's tables, as the resources read them.
func wlTables() (products, suppliers, tags, pairs kit.SQLTable) {
	id := func(name string) kit.SQLColumn {
		id := kit.Column[int64](name).Required()
		return id
	}
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	products = kit.SQLTable{Name: "wl_products", Key: []string{"id"}, Columns: []kit.SQLColumn{
		id("id"), id("tenant_id"), id("supplier_id"), text("name"), text("status"),
		kit.Column[float64]("price").Required(), kit.Column[*float64]("rating"),
		kit.Column[time.Time]("created_at").Required(), kit.Column[json.RawMessage]("attrs").Required(),
		kit.Column[rowtype.Date]("released_on").Required(), kit.Column[rowtype.LocalTime]("cutoff").Required(),
		kit.Column[decimal.Decimal]("cost").Required(), kit.Column[rowtype.Interval]("lead_time").Required(),
		kit.Column[rowtype.Inet]("source_ip").Required(), kit.Column[uuid.UUID]("external_id").Required(),
	}}
	suppliers = kit.SQLTable{Name: "wl_suppliers", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("name"), text("country")}}
	tags = kit.SQLTable{Name: "wl_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{id("id"), id("tenant_id"), text("name")}}
	pairs = kit.SQLTable{Name: "wl_product_tags", Key: []string{"product_id", "tag_id"}, Columns: []kit.SQLColumn{id("tenant_id"), id("product_id"), id("tag_id")}}
	return products, suppliers, tags, pairs
}

// wlIndexes are the indexes an operator following the operations guide
// creates for the workload's requests, on each engine: a tenant-led index
// per sort, its key last; the foreign keys; the attributes' document, by
// PostgreSQL's GIN index and CockroachDB's inverted index (SQLite has no
// index a path's comparison reads); the pair table both ways. On
// PostgreSQL a text sort's index takes the collation quarry compares under,
// and a nullable key's the NULLS LAST its ascending order puts NULLs at. A
// decimal on SQLite, and an interval there and on CockroachDB, is indexed by
// the expression quarry compares it by. A sort of mixed directions takes an
// index of the same directions.
func wlIndexes(engine kit.Kind) []string {
	common := []string{
		"CREATE INDEX wl_products_tenant ON wl_products (tenant_id, id)",
		"CREATE INDEX wl_products_created ON wl_products (tenant_id, created_at, id)",
		"CREATE INDEX wl_products_status_created ON wl_products (tenant_id, status, created_at, id)",
		"CREATE INDEX wl_products_price ON wl_products (tenant_id, price, id)",
		"CREATE INDEX wl_products_supplier ON wl_products (tenant_id, supplier_id)",
		"CREATE INDEX wl_products_released ON wl_products (tenant_id, released_on, id)",
		"CREATE INDEX wl_products_cutoff ON wl_products (tenant_id, cutoff, id)",
		"CREATE INDEX wl_products_source ON wl_products (tenant_id, source_ip, id)",
		"CREATE INDEX wl_products_external ON wl_products (tenant_id, external_id, id)",
		"CREATE INDEX wl_suppliers_country ON wl_suppliers (tenant_id, country)",
		"CREATE INDEX wl_tags_name ON wl_tags (tenant_id, name)",
		"CREATE INDEX wl_product_tags_tenant ON wl_product_tags (tenant_id, product_id, tag_id)",
		"CREATE INDEX wl_product_tags_tag ON wl_product_tags (tag_id, product_id)",
	}
	switch engine {
	case kit.SQLite:
		common = append(common,
			"CREATE INDEX wl_products_name ON wl_products (tenant_id, name, id)",
			"CREATE INDEX wl_products_name_created ON wl_products (tenant_id, name, created_at DESC, id)",
			"CREATE INDEX wl_products_rating ON wl_products (tenant_id, rating, id)",
			"CREATE INDEX wl_products_rating_created ON wl_products (tenant_id, rating, created_at DESC, id)",
			"CREATE INDEX wl_products_cost ON wl_products (tenant_id, parse_decimal_key(cost), id)",
			"CREATE INDEX wl_products_lead ON wl_products (tenant_id, parse_interval_key(lead_time), id)")
		return common
	case kit.Postgres:
		common = append(common,
			"CREATE INDEX wl_products_name ON wl_products (tenant_id, name COLLATE pg_c_utf8, id)",
			"CREATE INDEX wl_products_name_created ON wl_products (tenant_id, name COLLATE pg_c_utf8, created_at DESC, id)",
			"CREATE INDEX wl_products_rating ON wl_products (tenant_id, rating NULLS LAST, id)",
			"CREATE INDEX wl_products_rating_created ON wl_products (tenant_id, rating NULLS LAST, created_at DESC, id)",
			"CREATE INDEX wl_products_cost ON wl_products (tenant_id, cost, id)",
			"CREATE INDEX wl_products_lead ON wl_products (tenant_id, lead_time, id)",
			"CREATE INDEX wl_products_attrs ON wl_products USING gin (attrs jsonb_path_ops)")
		return common
	case kit.Cockroach:
		common = append(common,
			"CREATE INDEX wl_products_name ON wl_products (tenant_id, name, id)",
			"CREATE INDEX wl_products_name_created ON wl_products (tenant_id, name, created_at DESC, id)",
			"CREATE INDEX wl_products_rating ON wl_products (tenant_id, rating, id)",
			"CREATE INDEX wl_products_rating_created ON wl_products (tenant_id, rating, created_at DESC, id)",
			"CREATE INDEX wl_products_cost ON wl_products (tenant_id, cost, id)",
			"CREATE INDEX wl_products_lead ON wl_products (tenant_id, (lead_time::DECIMAL), id)",
			"CREATE INVERTED INDEX wl_products_attrs ON wl_products (attrs)")
		return common
	}
	return nil
}

// wlSeed creates the catalog's tables and indexes on b, writes every row
// and gathers the statistics each planner reads.
func wlSeed(t testing.TB, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	productTable, supplierTable, tagTable, pairTable := wlTables()
	b.Create(t, db, productTable, supplierTable, tagTable, pairTable)
	dbtest.Exec(t, db, wlIndexes(b.Engine)...)

	var suppliers, tags [][]any
	countries := wlCountries()
	for tenant := int64(1); tenant <= wlTenants; tenant++ {
		for k := range int64(wlSuppliersEach) {
			id := (tenant-1)*wlSuppliersEach + k + 1
			suppliers = append(suppliers, []any{id, tenant, fmt.Sprintf("supplier %03d", id), countries[k%int64(len(countries))]})
		}
		for k := range int64(wlTagsEach) {
			tags = append(tags, []any{(tenant-1)*wlTagsEach + k + 1, tenant, fmt.Sprintf("tag-%02d", k)})
		}
	}
	products := wlProducts()
	b.InsertMany(t, db, supplierTable, suppliers)
	b.InsertMany(t, db, tagTable, tags)
	b.InsertMany(t, db, productTable, kit.RecordRows(t, productTable, products))
	b.InsertMany(t, db, pairTable, wlProductTags(products))

	// PostgreSQL's VACUUM also sets the visibility map, without which no
	// index-only scan skips the heap, as autovacuum would on a live table.
	tables := []kit.SQLTable{productTable, supplierTable, tagTable, pairTable}
	switch b.Engine {
	case kit.SQLite:
		dbtest.Exec(t, db, "ANALYZE")
	case kit.Postgres:
		for _, table := range tables {
			dbtest.Exec(t, db, "VACUUM (ANALYZE) "+table.Name)
		}
	case kit.Cockroach:
		for _, table := range tables {
			dbtest.Exec(t, db, "ANALYZE "+table.Name)
		}
	}
}
