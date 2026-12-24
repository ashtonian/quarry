//go:build integration

package kit

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// ExpandedPage is the part of a page's encoding expansions write: each
// relation's keys by owner, the owners cut at the cap and the rows.
type ExpandedPage struct {
	Relations map[string]map[string][]string `json:"_relations"`
	Truncated map[string][]string            `json:"_truncated"`
	Expanded  map[string]json.RawMessage     `json:"_expanded"`
}

// EncodedExpansion is page as a client reads it.
func EncodedExpansion[T any](t *testing.T, page *filter.Page[T]) ExpandedPage {
	t.Helper()
	data, err := json.Marshal(page)
	require.NoError(t, err)
	var out ExpandedPage
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

// AssertExpanded asserts each relation's rows on the wire, a JSON object
// of row encodings by key text.
func AssertExpanded(t *testing.T, want map[string]string, got ExpandedPage) {
	t.Helper()
	require.Len(t, got.Expanded, len(want), "the relations expanded")
	for relation, rows := range want {
		require.Contains(t, got.Expanded, relation)
		assert.JSONEq(t, rows, string(got.Expanded[relation]), "the rows of %s", relation)
	}
}

// The fixture's rows of each relation t1 may see, as they encode.
const (
	ExpandCommands = `{
		"c1": {"id":"c1","tenant_id":"t1","device_id":"d1","status":"pending","attempts":1,"exit_code":0,"deleted_at":null},
		"c2": {"id":"c2","tenant_id":"t1","device_id":"d1","status":"failed","attempts":5,"exit_code":null,"deleted_at":null},
		"c3": {"id":"c3","tenant_id":"t1","device_id":"d2","status":"pending","attempts":3,"exit_code":0,"deleted_at":null}}`
	ExpandTypes = `{
		"pt":  {"id":"pt","tenant_id":null,"name":"pump-type"},
		"t1x": {"id":"t1x","tenant_id":"t1","name":"fan-type"}}`
	ExpandTags = `{"red": {"id":"red","tenant_id":"t1","label":"red","deleted_at":null}}`
)

type ExpandOwner struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

type expandItem struct {
	ID      string `json:"id"       db:"id"       quarry:"filter,sort"`
	OwnerID string `json:"owner_id" db:"owner_id" quarry:"filter"`
}

type expandTag struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// ExpandCapsResources are owners with items (a has-many, two an owner) and
// tags (a many-to-many) on a fresh database of b, owners expanding at most
// maxRows related rows a page.
func ExpandCapsResources(t *testing.T, b SQLBackend, maxRows int) *quarry.Resource[ExpandOwner] {
	t.Helper()
	p, db := b.Open(t)
	text := func(name string) SQLColumn {
		text := Column[string](name).Required()
		return text
	}
	b.Load(t, db, SQLTable{Name: "xc_owners", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("name")}},
		[][]any{{"o1", "one"}, {"o2", "two"}, {"o3", "three"}})
	b.Load(t, db, SQLTable{Name: "xc_items", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("owner_id")}},
		[][]any{{"i1", "o1"}, {"i2", "o1"}, {"i3", "o1"}, {"i4", "o1"}, {"i5", "o2"}})
	b.Load(t, db, SQLTable{Name: "xc_tags", Key: []string{"id"}, Columns: []SQLColumn{text("id")}},
		[][]any{{"k1"}, {"k2"}, {"k3"}})
	b.Load(t, db, SQLTable{Name: "xc_owner_tags", Key: []string{"owner_id", "tag_id"}, Columns: []SQLColumn{text("owner_id"), text("tag_id")}},
		[][]any{{"o1", "k1"}, {"o1", "k2"}, {"o1", "k3"}, {"o2", "k1"}, {"o2", "k2"}, {"o3", "k1"}})
	ownersDef := quarry.MustDefine[ExpandOwner]("xc_owners", quarry.MaxExpandRows(maxRows))
	items := quarry.MustDefine[expandItem]("xc_items")
	tags := quarry.MustDefine[expandTag]("xc_tags")
	model := quarry.MustModel(
		quarry.Related(ownersDef, "items", quarry.HasMany(items, "owner_id", quarry.Expandable(), quarry.ExpandLimit(2), quarry.OnDelete(quarry.Orphan))),
		quarry.Related(ownersDef, "tags", quarry.ManyToMany(tags, quarry.Through("xc_owner_tags", "owner_id", "tag_id"), quarry.Expandable())),
	)
	bound := quarrytest.BindModel(t, model, p)
	owners := quarry.Of(bound, ownersDef)
	return owners
}

// TenantOwner and TenantItem are the rows of relations whose tables the
// case names: an item is both a child of the owner its owner_id names and
// a target its owner pairs to. Shout reads the item's name through the
// item table's own name where the engine computes columns.
type TenantOwner struct {
	ID       string `json:"id" db:"id" quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
}

type TenantItem struct {
	ID       string `json:"id" db:"id" quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	OwnerID  string `json:"owner_id" db:"owner_id"`
	Name     string `json:"name" db:"name"`
	Shout    string `json:"shout" db:"shout"`
}

type CKStock struct {
	WarehouseID string `json:"warehouse_id" db:"warehouse_id" quarry:"filter,sort"`
	SKU         string `json:"sku"          db:"sku"          quarry:"filter,sort"`
	Qty         int64  `json:"qty"          db:"qty"          quarry:"filter,sort,patch"`
	Name        string `json:"name"         db:"name"         quarry:"filter,sort"`
}

func CKStockResource(t *testing.T, p *quarry.Provider) *quarry.Resource[CKStock] {
	t.Helper()
	r, err := quarry.New[CKStock](p, "ck_stock", quarry.PrimaryKey("warehouse_id", "sku"))
	require.NoError(t, err)
	return r
}

// CKStockDB holds every warehouse's every SKU: either key column alone, the
// quantity and the name all tie across rows, so only the whole key orders
// and names one.
func CKStockDB(t *testing.T, b SQLBackend, db *sql.DB) {
	t.Helper()
	var rows [][]any
	i := 0
	for _, w := range []string{"w1", "w2", "w3"} {
		for _, sku := range []string{"a", "b", "c"} {
			rows = append(rows, []any{w, sku, int64(i % 2), []string{"x", "y"}[i%3%2]})
			i++
		}
	}
	text := func(name string) SQLColumn {
		text := Column[string](name).Required()
		return text
	}
	b.Load(t, db, SQLTable{Name: "ck_stock", Key: []string{"warehouse_id", "sku"}, Columns: []SQLColumn{text("warehouse_id"), text("sku"), Column[int64]("qty").Required(), text("name")}}, rows)
}

// PairField is an includable relation field over rel, its owner
// correlated on ownerTable's id.
func PairField(ownerTable string, rel *core.RelationSchema) *filter.FieldSchema {
	field := &filter.FieldSchema{
		ExternalName: "related", DataType: core.FieldTypeString, Includable: true, Relation: rel,
		RelatedBy: []*filter.FieldSchema{{ExternalName: "id", Table: ownerTable, Column: "id", DataType: core.FieldTypeString}},
	}
	return field
}

// HasManyOf is a has-many of table's rows, keyed by id, by their owner_id.
func HasManyOf(table string) *core.RelationSchema {
	rel := &core.RelationSchema{
		Kind: core.HasMany, JoinTable: table, SourceColumns: []string{"owner_id"}, TargetColumns: []string{"id"},
		SourceTypes: TextKey(), TargetTypes: TextKey(),
	}
	return rel
}

// CodePointIndexed is column as an index orders it in the include's order
// (CodePointOrder). CockroachDB's is the column itself: it orders a STRING
// by code point and reads the include's cast of a STRING as the column,
// while it keeps `((id)::STRING)` as an expression index on (id), from
// which its optimizer takes no ordering or span, so the include would scan
// the junction whole.
func (b SQLBackend) CodePointIndexed(column string) string {
	if b.Engine == Cockroach {
		return column
	}
	order := b.Dialect.CodePointOrder(column)
	return order
}

// ExpandedPairs reads q's statement on db, each row's n columns read as
// text: the include its pairs name (filtersql.ExpandPairs) and each row's
// columns, or the error the statement fails with.
func ExpandedPairs(t *testing.T, db *sql.DB, q filtersql.ExpandQuery, n int) (filter.IncludeRows, [][]string, error) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), q.SQL, q.Args...)
	if err != nil {
		return filter.IncludeRows{}, nil, err
	}
	defer func() { require.NoError(t, rows.Close()) }()
	pairs := q.Pairs()
	var values [][]string
	for rows.Next() {
		row := make([]string, n)
		dest := make([]any, n)
		for i := range row {
			dest[i] = &row[i]
		}
		require.NoError(t, pairs.Scan(rows, dest...), q.SQL)
		values = append(values, row)
	}
	include := pairs.Include()
	err = rows.Err()
	return include, values, err
}

// LoadRelations seeds a fresh database of b with the fixture, and returns
// its provider and the database.
func LoadRelations(t *testing.T, b SQLBackend) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	text := func(name string) SQLColumn {
		text := Column[string](name).Required()
		return text
	}
	nullable := Column[string]
	deletedAt := Column[time.Time]("deleted_at")
	deleted := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b.Load(t, db, SQLTable{Name: "device_shared_types", Key: []string{"device_id", "type_id"}, Columns: []SQLColumn{text("device_id"), text("type_id")}},
		[][]any{{"d1", "pt"}, {"d1", "t2x"}, {"d2", "t1x"}})
	b.Load(t, db, SQLTable{Name: "device_zones", Columns: []SQLColumn{text("device_id"), text("zone_id"), text("tenant_id")}},
		[][]any{{"d1", "z1", "t1"}, {"d2", "z2", "t1"}, {"d3", "z1", "t2"}})
	b.Load(t, db, SQLTable{Name: "devices", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("tenant_id"), text("name"), nullable("type_id"), deletedAt}},
		[][]any{{"d1", "t1", "pump", "pt", nil}, {"d2", "t1", "fan", "t1x", nil}, {"d3", "t1", "valve", "t2x", nil}, {"d4", "t1", "spare", nil, nil}, {"e1", "t2", "other", "pt", nil}})
	// t1: d1 pending/1 exiting 0 + failed/5 without an exit code; d2
	// pending/3 exiting 0; d3 only a deleted pending/9 exiting 9; d4
	// nothing. t2's c9 names t1's d4.
	b.Load(t, db, SQLTable{Name: "commands", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("tenant_id"), nullable("device_id"), text("status"), Column[int64]("attempts").Required(), Column[int64]("exit_code"), deletedAt}},
		[][]any{{"c1", "t1", "d1", "pending", 1, 0, nil}, {"c2", "t1", "d1", "failed", 5, nil, nil}, {"c3", "t1", "d2", "pending", 3, 0, nil}, {"c4", "t1", "d3", "pending", 9, 9, deleted}, {"c9", "t2", "d4", "pending", 7, 7, nil}})
	b.Load(t, db, SQLTable{Name: "receipts", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("tenant_id"), text("command_id"), Column[bool]("ok").Required()}},
		[][]any{{"r1", "t1", "c1", true}, {"r2", "t1", "c3", false}})
	// pt is a platform type, t1x t1's own, t2x t2's.
	b.Load(t, db, SQLTable{Name: "device_types", Key: []string{"id"}, Columns: []SQLColumn{text("id"), nullable("tenant_id"), text("name")}},
		[][]any{{"pt", nil, "pump-type"}, {"t1x", "t1", "fan-type"}, {"t2x", "t2", "valve-type"}})
	b.Load(t, db, SQLTable{Name: "tags", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("tenant_id"), text("label"), deletedAt}},
		[][]any{{"red", "t1", "red", nil}, {"old", "t1", "old", deleted}, {"t2red", "t2", "red", nil}})
	b.Load(t, db, SQLTable{Name: "device_tags", Key: []string{"device_id", "tag_id", "tenant_id"}, Columns: []SQLColumn{text("device_id"), text("tag_id"), text("tenant_id")}},
		[][]any{{"d1", "red", "t1"}, {"d2", "old", "t1"}, {"d3", "t2red", "t1"}, {"d4", "red", "t2"}})
	b.Load(t, db, SQLTable{Name: "assets", Key: []string{"id"}, Columns: []SQLColumn{text("id"), text("tenant_id"), text("name"), nullable("parent_id")}},
		[][]any{{"a1", "t1", "root", nil}, {"a2", "t1", "leaf", "a1"}, {"a3", "t1", "orphan", nil}})
	return p, db
}

// PageCounts are a page's facets as BucketCounts reads a facet query's.
func PageCounts(facets map[string][]filter.FacetBucket) map[string]map[string]int64 {
	got := map[string]map[string]int64{}
	for field, buckets := range facets {
		got[field] = map[string]int64{}
		for _, b := range buckets {
			got[field][b.Key] = b.Count
		}
	}
	return got
}

func gadgetTable() SQLTable {
	table := SQLTable{Name: "gadgets", Key: []string{"id"}, Columns: []SQLColumn{
		Column[string]("id"), Column[string]("tenant_id").Required(), Column[string]("name"), Column[int64]("rank"),
		Column[int64]("version").Required(), Column[time.Time]("updated_at"), Column[time.Time]("deleted_at"),
	}}
	return table
}

func gadgetTagTable() SQLTable {
	table := SQLTable{Name: "gadget_tags", Key: []string{"gadget_id", "tag_id", "tenant_id"}, Columns: []SQLColumn{
		Column[string]("gadget_id").Required(), Column[string]("tag_id").Required(), Column[string]("tenant_id").Required(),
	}}
	return table
}

// LoadGadgets seeds a fresh database of b, returned with its provider: t1
// holds g1, g2 and a deleted g3, t2 holds h1. Tags pair in each row's
// tenant.
func LoadGadgets(t *testing.T, b SQLBackend) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	b.Load(t, db, gadgetTable(), [][]any{
		{"g1", "t1", "one", 1, 1, nil, nil},
		{"g2", "t1", "two", 1, 1, nil, nil},
		{"g3", "t1", "three", 1, 1, nil, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"h1", "t2", "other", 1, 1, nil, nil},
	})
	b.Load(t, db, gadgetTagTable(), [][]any{{"g1", "red", "t1"}, {"h1", "red", "t2"}})
	return p, db
}
