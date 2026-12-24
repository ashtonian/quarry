//go:build integration

package kit

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// The cases of Resource.Create: a row composed from its request, its
// defaults, its key source, its tenant and its stamps; a batch's
// conflicts, refusals and chunks; the pairs of its many-to-many relations.

// CreatedItem is a row of cr_items, which declares every column a create
// composes: a client key, a required member, a unique SKU, constant and
// computed defaults, a create-only and a server-only member, the tenant,
// the lifecycle columns and the soft-delete column.
type CreatedItem struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"-"          db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch" required:"create,replace"`
	SKU       *string    `json:"sku"        db:"sku"        quarry:"filter,patch"`
	State     string     `json:"state"      db:"state"      quarry:"filter,patch" enum:"open,closed"`
	Rank      int64      `json:"rank"       db:"rank"       quarry:"filter,patch"`
	Kind      *string    `json:"kind"       db:"kind"       quarry:"filter,create"`
	Secret    *string    `json:"secret"     db:"secret"     quarry:"server"`
	CreatedAt time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt time.Time  `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

func CreatedItemID(item CreatedItem) string { return item.ID }

// CreatedTag is a row of cr_tags, the target of cr_items' tags.
type CreatedTag struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"-"          db:"tenant_id"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// CreatedSKU is cr_items' unique constraint over sku.
const CreatedSKU = "cr_items_sku"

// CreateClock is the resource clock every create fixture stamps at.
var CreateClock = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // a constant instant; time.Time has no constant form

// CreateRank is the rank the GeneratedDefault function gives a row that
// names none.
const CreateRank = 7

func CreatedItemTable() SQLTable {
	table := SQLTable{Name: "cr_items", Key: []string{"id"}, Columns: []SQLColumn{
		Column[string]("id"), Column[string]("tenant_id").Required(), Column[string]("name").Required(),
		Column[string]("sku"), Column[string]("state").Required(), Column[int64]("rank").Required(),
		Column[string]("kind"), Column[string]("secret"),
		Column[time.Time]("created_at").Required(), Column[time.Time]("updated_at").Required(), Column[time.Time]("deleted_at"),
	}, Unique: []SQLUnique{{Name: CreatedSKU, Columns: []string{"sku"}}}}
	return table
}

func CreatedTagTable() SQLTable {
	table := SQLTable{Name: "cr_tags", Key: []string{"id"}, Columns: []SQLColumn{
		Column[string]("id"), Column[string]("tenant_id").Required(), Column[time.Time]("deleted_at"),
	}}
	return table
}

func CreatedItemTagTable() SQLTable {
	table := SQLTable{Name: "cr_item_tags", Key: []string{"item_id", "tag_id", "tenant_id"}, Columns: []SQLColumn{
		Column[string]("item_id").Required(), Column[string]("tag_id").Required(), Column[string]("tenant_id").Required(),
	}}
	return table
}

// CreateFixture is a fresh database of cr_items, holding i0 (SKU held) of
// t1, and cr_tags: t1's red and blue, t1's deleted gone, t2's other.
type CreateFixture struct {
	Provider *quarry.Provider
	DB       *sql.DB
	Items    *quarry.Resource[CreatedItem]
}

// CreatedItemOptions are cr_items' declarations and bindings, with opts.
func CreatedItemOptions(opts ...quarry.Option) []quarry.Option {
	rank := func(context.Context) (any, error) { return int64(CreateRank), nil }
	clock := func() time.Time { return CreateClock }
	base := []quarry.Option{
		quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"),
		quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
		quarry.Default("state", "open"), quarry.GeneratedDefault("rank"), quarry.WithDefaultFunc("rank", rank),
		quarry.Unique(CreatedSKU, "sku"), quarry.WithClock(clock),
	}
	all := slices.Concat(base, opts)
	return all
}

// splitOptions splits opts, a fixture's declarations and bindings, into
// Define's and Bind's.
func splitOptions(opts []quarry.Option) ([]quarry.ResourceOption, []quarry.BindOption) {
	var declared []quarry.ResourceOption
	var bindings []quarry.BindOption
	for _, opt := range opts {
		switch o := opt.(type) {
		case quarry.ResourceOption:
			declared = append(declared, o)
		case quarry.BindOption:
			bindings = append(bindings, o)
		}
	}
	return declared, bindings
}

// BindCreatedItems binds cr_items on p, rows of T declared and bound with
// CreatedItemOptions(opts...), related to cr_tags through cr_item_tags by
// a many-to-many declared with tagOpts.
func BindCreatedItems[T any](t *testing.T, p *quarry.Provider, opts []quarry.Option, tagOpts ...quarry.RelationOption) *quarry.Resource[T] {
	t.Helper()
	declared, bindings := splitOptions(CreatedItemOptions(opts...))
	itemsDef, err := quarry.Define[T]("cr_items", declared...)
	require.NoError(t, err)
	tags, err := quarry.Define[CreatedTag]("cr_tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	require.NoError(t, err)
	junction := quarry.Junction{Table: "cr_item_tags", Source: []string{"item_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}
	model, err := quarry.NewModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, junction, tagOpts...)))
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, p, quarry.For(itemsDef, bindings...))
	items := quarry.Of(bound, itemsDef)
	return items
}

// Batch is body, a create batch, parsed by r.
func Batch[T any](t *testing.T, r *quarry.Resource[T], body string) []*quarry.CreateRequest {
	t.Helper()
	rows, err := r.Table().ParseCreateBatch([]byte(body))
	require.NoError(t, err)
	return rows
}

// IDs are the keys of cr_items' live rows of every tenant, sorted.
func (f CreateFixture) IDs(t *testing.T) []string {
	t.Helper()
	governed := quarry.Scope{Governance: &filter.PolicyConstraints{Or: []*filter.PolicyConstraints{quarrytest.GovEq("tenant_id", "t1"), quarrytest.GovEq("tenant_id", "t2")}}}
	page := ListPage(t, f.Items, ListAll(t, f.Items), governed)
	ids := SortedIDs(page.Items, CreatedItemID)
	return ids
}

// Pairs are cr_item_tags' pairs as "item:tag@tenant", sorted.
func (f CreateFixture) Pairs(t *testing.T, b SQLBackend) []string {
	t.Helper()
	var pairs []string
	for _, row := range b.TableRows(t, f.DB, "cr_item_tags", "item_id", "tag_id", "tenant_id") {
		pairs = append(pairs, ColumnText(t, row[0])+":"+ColumnText(t, row[1])+"@"+ColumnText(t, row[2]))
	}
	slices.Sort(pairs)
	return pairs
}

// CreatedDraft is a row whose state the database fills (DatabaseDefault).
type CreatedDraft struct {
	ID    string `json:"id"    db:"id"    quarry:"filter,sort"`
	Name  string `json:"name"  db:"name"  quarry:"filter,patch"`
	State string `json:"state" db:"state"`
}

func CreatedDraftState(d CreatedDraft) string {
	state := d.ID + ":" + d.Name + ":" + d.State
	return state
}

// The cases of Resource.Delete and Resource.Restore: rows soft-deleted and
// brought back, rows deleted with their pairs, the keys a delete reaches
// no row of, the bound a filter target is held to, and what a hard delete
// does to a has-many's rows.

// DeleteFixture is a fresh database of cr_items holding i0 (tagged red
// and blue), i1 (tagged red) and i2 (closed) of t1, d0 of t1 deleted and
// tagged red, and o0 of t2, each written an hour before CreateClock, the
// resource clock a delete or a restore stamps; and cr_tags: t1's red and
// blue, t2's other.
type DeleteFixture struct {
	p     *quarry.Provider
	db    *sql.DB
	Items *quarry.Resource[CreatedItem]
}

// DeleteWritten is when a delete fixture's rows were written.
var DeleteWritten = CreateClock.Add(-time.Hour) //nolint:gochecknoglobals // a constant instant; time.Time has no constant form

// OpenDeletes opens a delete fixture on b.
func OpenDeletes(t *testing.T, b SQLBackend) DeleteFixture {
	t.Helper()
	p, db := b.Open(t)
	at := DeleteWritten
	b.Load(t, db, CreatedItemTable(), [][]any{
		{"i0", "t1", "zero", "s0", "open", 1, nil, nil, at, at, nil},
		{"i1", "t1", "one", "s1", "open", 1, nil, nil, at, at, nil},
		{"i2", "t1", "two", nil, "closed", 1, nil, nil, at, at, nil},
		{"d0", "t1", "deleted", nil, "open", 1, nil, nil, at, at, at},
		{"o0", "t2", "other", nil, "open", 1, nil, nil, at, at, nil},
	})
	b.Load(t, db, CreatedTagTable(), [][]any{{"red", "t1", nil}, {"blue", "t1", nil}, {"other", "t2", nil}})
	b.Load(t, db, CreatedItemTagTable(), [][]any{{"i0", "red", "t1"}, {"i0", "blue", "t1"}, {"i1", "red", "t1"}, {"d0", "red", "t1"}})
	items := BindCreatedItems[CreatedItem](t, p, nil, quarry.Writable())
	require.NoError(t, p.Check(t.Context()))
	f := DeleteFixture{p: p, db: db, Items: items}
	return f
}

// States are cr_items' rows, each its id, and " deleted" after it for a
// soft-deleted row, sorted.
func (f DeleteFixture) States(t *testing.T, b SQLBackend) []string {
	t.Helper()
	var states []string
	for _, row := range b.TableRows(t, f.db, "cr_items", "id", "deleted_at") {
		state := ColumnText(t, row[0])
		if row[1] != nil {
			state += " deleted"
		}
		states = append(states, state)
	}
	slices.Sort(states)
	return states
}

// Pairs are cr_item_tags' pairs as "item:tag@tenant", sorted.
func (f DeleteFixture) Pairs(t *testing.T, b SQLBackend) []string {
	t.Helper()
	pairs := CreateFixture{DB: f.db}.Pairs(t, b)
	return pairs
}
