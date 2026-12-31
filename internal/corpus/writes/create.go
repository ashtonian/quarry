//go:build integration

package writes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// createdTenantKey is the unique constraint over cr_items' tenant and key,
// the conflict target a create keyed within its tenant resolves on: the key
// alone ($key) is refused on a tenant-scoped resource, since another
// tenant's row could hold it.
const createdTenantKey = "cr_items_tenant_key"

// openCreates opens a create fixture on b, cr_items declared with opts.
func openCreates(t *testing.T, b kit.SQLBackend, opts ...quarry.Option) kit.CreateFixture {
	t.Helper()
	f := openCreatesOn(t, b, kit.CreatedItemTable(), opts...)
	return f
}

// openCreatesOn is openCreates with cr_items created as items.
func openCreatesOn(t *testing.T, b kit.SQLBackend, items kit.SQLTable, opts ...quarry.Option) kit.CreateFixture {
	t.Helper()
	p, db := b.Open(t)
	at := kit.CreateClock
	b.Load(t, db, items, [][]any{{"i0", "t1", "zero", "held", "open", 1, nil, nil, at, at, nil}})
	b.Load(t, db, kit.CreatedTagTable(), [][]any{{"red", "t1", nil}, {"blue", "t1", nil}, {"gone", "t1", at}, {"other", "t2", nil}})
	b.Create(t, db, kit.CreatedItemTagTable())
	bound := kit.BindCreatedItems[kit.CreatedItem](t, p, opts, quarry.Writable(), quarry.Includable())
	require.NoError(t, p.Check(t.Context()))
	f := kit.CreateFixture{Provider: p, DB: db, Items: bound}
	return f
}

// loneKey is a row of a table that holds its key alone.
type loneKey struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// createOfARowOfOneColumn: a table of one column takes a create's rows, a row
// it holds already kept, as one of several does.
func createOfARowOfOneColumn(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "lone_keys", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id").Required()}}, [][]any{{"a"}})
		keys := quarry.MustNew[loneKey](p, "lone_keys", quarry.ClientKeys())
		require.NoError(t, p.Check(t.Context()))
		res, err := keys.Create(t.Context(), kit.Batch(t, keys, `[{"id":"b"},{"id":"a"},{"id":"c"}]`), quarry.Scope{}, quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
		require.NoError(t, err)
		assert.Equal(t, []loneKey{{ID: "b"}, {ID: "c"}}, res.Created)
		assert.Equal(t, []loneKey{{ID: "a"}}, res.Existing)
	})
}

// createComposesTheRow: a created row holds what its request names, and
// for each member it leaves out, its default: Default's value, the
// GeneratedDefault function's, or NULL. Its tenant is the scope's, its
// CreatedAt and UpdatedAt the resource clock's (a call's Stamp of
// UpdatedAt stamps it instead), and it is live. The server's create writes
// the server's own fields and leaves nothing to a default. Create returns
// each row as a get then reads it, in the order of the requests.
func createComposesTheRow(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		res, err := f.Items.Create(ctx, kit.Batch(t, f.Items, `[
			{"id":"b","name":"two","state":"closed","rank":2,"sku":"s-b","kind":"k"},
			{"id":"a","name":"one","sku":null}
		]`), t1)
		require.NoError(t, err)
		require.Len(t, res.Created, 2)
		assert.Zero(t, res.RelationRows)
		stamped := func(t *testing.T, item kit.CreatedItem, created, updated time.Time) {
			t.Helper()
			assert.True(t, created.Equal(item.CreatedAt), "%s created at %v", item.ID, item.CreatedAt)
			assert.True(t, updated.Equal(item.UpdatedAt), "%s updated at %v", item.ID, item.UpdatedAt)
			assert.Nil(t, item.DeletedAt, "%s is live", item.ID)
			assert.Equal(t, "t1", item.TenantID, "%s is the scope's tenant's", item.ID)
		}
		named, defaulted := res.Created[0], res.Created[1]
		assert.Equal(t, "b", named.ID, "in the order of the requests")
		assert.Equal(t, "two", named.Name)
		assert.Equal(t, "closed", named.State)
		assert.Equal(t, int64(2), named.Rank)
		assert.Equal(t, new("s-b"), named.SKU)
		assert.Equal(t, new("k"), named.Kind)
		assert.Nil(t, named.Secret)
		stamped(t, named, kit.CreateClock, kit.CreateClock)
		assert.Equal(t, "a", defaulted.ID)
		assert.Equal(t, "open", defaulted.State, "Default")
		assert.Equal(t, int64(kit.CreateRank), defaulted.Rank, "GeneratedDefault")
		assert.Nil(t, defaulted.SKU)
		assert.Nil(t, defaulted.Kind, "NULL")
		stamped(t, defaulted, kit.CreateClock, kit.CreateClock)
		for _, item := range res.Created {
			row, err := f.Items.Get(ctx, nil, quarry.Key{item.ID}, t1)
			require.NoError(t, err)
			assert.Equal(t, item, row.Item, "Create returns the row a get reads")
		}

		later := kit.CreateClock.Add(time.Hour)
		stampedRes, err := f.Items.Create(ctx, kit.Batch(t, f.Items, `[{"id":"c","name":"three"}]`), t1, quarry.Stamp("updated_at", later))
		require.NoError(t, err)
		require.Len(t, stampedRes.Created, 1)
		stamped(t, stampedRes.Created[0], kit.CreateClock, later)

		server, err := f.Items.Table().ServerCreateMap(map[string]any{"id": "d", "name": "four", "secret": "s"})
		require.NoError(t, err)
		whole, err := f.Items.ServerCreate(kit.CreatedItem{ID: "e", Name: "five", State: "closed", Rank: 3, Secret: new("x")})
		require.NoError(t, err)
		serverRes, err := f.Items.Create(ctx, []*quarry.CreateRequest{server, whole}, t1)
		require.NoError(t, err)
		require.Len(t, serverRes.Created, 2)
		assert.Equal(t, new("s"), serverRes.Created[0].Secret)
		assert.Equal(t, int64(kit.CreateRank), serverRes.Created[0].Rank, "a member the map leaves out takes its default")
		assert.Equal(t, new("x"), serverRes.Created[1].Secret)
		assert.Equal(t, "closed", serverRes.Created[1].State)
		assert.Equal(t, int64(3), serverRes.Created[1].Rank, "a row's every field as it is")
		assert.Equal(t, []string{"a", "b", "c", "d", "e", "i0"}, f.IDs(t))
	})
}

// countingKeys gives each key a prefix ctx carries and a count.
type countingKeys struct{ n *atomic.Int64 }

type keyPrefix struct{}

func (k countingKeys) NewKey(ctx context.Context) (quarry.Key, error) {
	prefix, ok := ctx.Value(keyPrefix{}).(string)
	if !ok {
		err := errors.New("no key prefix in the context")
		return nil, err
	}
	n := k.n.Add(1)
	key := quarry.Key{fmt.Sprintf("%s-%d", prefix, n)}
	return key, nil
}

// createGeneratesKeys: under GeneratedKeys each row's key is the
// generator's, called with the create's context once a row, in the
// requests' order; a generator's failure fails the create before anything
// runs.
func createGeneratesKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b, quarry.GeneratedKeys(), quarry.WithKeyGenerator(countingKeys{n: &atomic.Int64{}}))
		t1 := quarry.Scope{Tenant: "t1"}
		ctx := context.WithValue(t.Context(), keyPrefix{}, "new")
		res, err := f.Items.Create(ctx, kit.Batch(t, f.Items, `[{"name":"one"},{"name":"two"}]`), t1)
		require.NoError(t, err)
		assert.Equal(t, []string{"new-1", "new-2"}, quarrytest.ItemIDs(res.Created, kit.CreatedItemID))
		assert.Equal(t, []string{"one", "two"}, quarrytest.ItemIDs(res.Created, func(item kit.CreatedItem) string { return item.Name }))

		_, err = f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"name":"three"}]`), t1)
		require.ErrorContains(t, err, "KeyGenerator: no key prefix in the context")
		assert.Equal(t, []string{"i0", "new-1", "new-2"}, f.IDs(t))
	})
}

// fixedKey gives every row the same key.
type fixedKey quarry.Key

func (k fixedKey) NewKey(context.Context) (quarry.Key, error) {
	key := quarry.Key(k)
	return key, nil
}

// createNamesOrGeneratesKeys: under ClientOrGeneratedKeys a row's key is
// the one its request names, or the generator's for a request that names
// none, called once for each such row in the requests' order, and one
// batch mixes both. A key a stored row holds conflicts as under ClientKeys,
// whether named or generated, and two rows naming one key are E2097 before
// any statement. On a target that holds the key a row that names its key
// is resolved against the row holding it, so a client may retry a create;
// a row the generator keyed conflicts with no row, and a stored row holding
// its key fails the create as the key's conflict. cr_items is tenant-scoped
// and keyed by id alone, so KeyConflict is E2103 and the retry's target is
// the unique constraint over the tenant and the key (createdTenantKey).
func createNamesOrGeneratesKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b, quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(countingKeys{n: &atomic.Int64{}}))
		t1 := quarry.Scope{Tenant: "t1"}
		ctx := context.WithValue(t.Context(), keyPrefix{}, "auto")
		names := func(items []kit.CreatedItem) []string {
			named := quarrytest.ItemIDs(items, func(item kit.CreatedItem) string { return item.Name })
			return named
		}
		keyConflict := func(t *testing.T, err error) {
			t.Helper()
			require.ErrorIs(t, err, quarry.ErrConflict, "a generated key a stored row holds")
			ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, ok, "%v", err)
			assert.True(t, ce.Key, "the key's conflict")
		}

		res, err := f.Items.Create(ctx, kit.Batch(t, f.Items, `[{"name":"one"},{"id":"named","name":"two"},{"name":"three"}]`), t1)
		require.NoError(t, err)
		assert.Equal(t, []string{"auto-1", "named", "auto-2"}, quarrytest.ItemIDs(res.Created, kit.CreatedItemID))
		assert.Equal(t, []string{"one", "two", "three"}, names(res.Created))
		assert.Equal(t, []string{"auto-1", "auto-2", "i0", "named"}, f.IDs(t))

		_, err = f.Items.Create(ctx, kit.Batch(t, f.Items, `[{"name":"four"},{"id":"i0","name":"again"}]`), t1)
		assert.Equal(t, kit.Conflict{Table: "cr_items", Kind: quarryerr.ConstraintUnique, Key: true, Columns: []string{"id"}, Members: []string{"id"}, Index: 1},
			kit.ConflictOf(t, err, "insert"))
		_, err = f.Items.Create(ctx, kit.Batch(t, f.Items, `[{"id":"twice","name":"a"},{"name":"b"},{"id":"twice","name":"c"}]`), t1)
		pe, ok := errors.AsType[*quarryerr.Error](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, quarryerr.CodeDuplicateBatchRows.String(), pe.Code, pe.Message)
		assert.Equal(t, []string{"auto-1", "auto-2", "i0", "named"}, f.IDs(t), "nothing is kept")
		repeating := kit.BindCreatedItems[kit.CreatedItem](t, f.Provider, []quarry.Option{quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(fixedKey{"i0"})})
		_, err = repeating.Create(t.Context(), kit.Batch(t, repeating, `[{"name":"held"}]`), t1)
		keyConflict(t, err)

		// A table holding both the key and createdTenantKey reports a plain
		// create's collision on whichever index its database checks first,
		// so only the retries run on it.
		table := kit.CreatedItemTable()
		table.Unique = append(table.Unique, kit.SQLUnique{Name: createdTenantKey, Columns: []string{"tenant_id", "id"}})
		tenantKey := quarry.Unique(createdTenantKey, "tenant_id", "id")
		r := openCreatesOn(t, b, table, quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(countingKeys{n: &atomic.Int64{}}), tenantKey)
		onTenantKey := quarry.OnConflict(createdTenantKey, quarry.SkipExisting())
		first, err := r.Items.Create(ctx, kit.Batch(t, r.Items, `[{"id":"named","name":"two"}]`), t1, onTenantKey)
		require.NoError(t, err)
		assert.Equal(t, []string{"named"}, quarrytest.ItemIDs(first.Created, kit.CreatedItemID))
		retried, err := r.Items.Create(ctx, kit.Batch(t, r.Items, `[{"id":"named","name":"retried"},{"name":"five"}]`), t1, onTenantKey)
		require.NoError(t, err)
		require.Len(t, retried.Existing, 1)
		assert.Equal(t, "two", retried.Existing[0].Name, "the row its first create wrote")
		assert.Equal(t, []string{"five"}, names(retried.Created))
		assert.Equal(t, &quarry.CreateIndexes{Created: []int{1}, Existing: []int{0}}, retried.Indexes)
		assert.Equal(t, []string{"auto-1", "i0", "named"}, r.IDs(t))

		repeating = kit.BindCreatedItems[kit.CreatedItem](t, r.Provider, []quarry.Option{quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(fixedKey{"i0"}), tenantKey})
		_, err = repeating.Create(t.Context(), kit.Batch(t, repeating, `[{"name":"held"}]`), t1, onTenantKey)
		keyConflict(t, err)
		stored, err := r.Items.Get(ctx, nil, quarry.Key{"i0"}, t1)
		require.NoError(t, err)
		assert.Equal(t, "zero", stored.Item.Name, "the stored row is no generated row's to resolve")
	})
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		type stock struct {
			WarehouseID string `json:"warehouse_id" db:"warehouse_id"`
			SKU         string `json:"sku"          db:"sku"`
			Qty         int64  `json:"qty"          db:"qty" quarry:"patch"`
		}
		p, db := b.Open(t)
		table := kit.StockTable()
		const bySKU = "stock_sku"
		table.Unique = []kit.SQLUnique{{Name: bySKU, Columns: []string{"sku"}}}
		b.Load(t, db, table, [][]any{{"east", "a", int64(1)}})
		items := quarry.MustNew[stock](p, table.Name, quarry.PrimaryKey("warehouse_id", "sku"),
			quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(fixedKey{"west", "a"}), quarry.Unique(bySKU, "sku"))
		ctx := t.Context()
		require.NoError(t, p.Check(ctx))
		scope := quarry.Scope{}
		merge := quarry.OnConflict(bySKU, quarry.MergeExisting())
		mixed := kit.Batch(t, items, `[{"warehouse_id":"east","sku":"b","qty":2},{"qty":3}]`)
		_, err := items.Create(ctx, mixed, scope, merge)
		kit.RequireParseCode(t, err, quarryerr.CodeConflictTargetFilled)
		stored, err := items.Get(ctx, nil, quarry.Key{"east", "a"}, scope)
		require.NoError(t, err)
		assert.Equal(t, int64(1), stored.Item.Qty, "the generated SKU must not select another warehouse's row")
		_, err = items.Get(ctx, nil, quarry.Key{"east", "b"}, scope)
		require.ErrorIs(t, err, quarry.ErrNotFound)

		named := kit.Batch(t, items, `[{"warehouse_id":"east","sku":"a","qty":4}]`)
		retried, err := items.Create(ctx, named, scope, merge)
		require.NoError(t, err)
		require.Len(t, retried.Updated, 1)
		assert.Equal(t, int64(4), retried.Updated[0].Qty)
	})
}

// createBindsEachResourcesDependencies: one definition bound twice, each
// binding with a key generator, a clock and a default function of its own,
// creates rows with its own keys, stamps and defaults. The definition
// holds none of them, so a package-level one names no dependency.
func createBindsEachResourcesDependencies(t *testing.T, engine kit.Engine) {
	def := quarry.MustDefine[kit.CreatedItem]("cr_items",
		quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"),
		quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
		quarry.Default("state", "open"), quarry.GeneratedDefault("rank"), quarry.GeneratedKeys())
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		for _, binding := range []struct {
			prefix string
			at     time.Time
			rank   int64
		}{
			{"first", kit.CreateClock.Add(time.Hour), 1},
			{"second", kit.CreateClock.Add(2 * time.Hour), 2},
		} {
			at := binding.at
			rank := binding.rank
			r, err := def.Bind(f.Provider,
				quarry.WithKeyGenerator(countingKeys{n: &atomic.Int64{}}),
				quarry.WithClock(func() time.Time { return at }),
				quarry.WithDefaultFunc("rank", func(context.Context) (any, error) { return rank, nil }))
			require.NoError(t, err)
			ctx := context.WithValue(t.Context(), keyPrefix{}, binding.prefix)
			res, err := r.Create(ctx, kit.Batch(t, r, `[{"name":"one"}]`), t1)
			require.NoError(t, err)
			require.Len(t, res.Created, 1)
			row := res.Created[0]
			assert.Equal(t, binding.prefix+"-1", row.ID, "the binding's generator")
			assert.True(t, at.Equal(row.CreatedAt), "the binding's clock, not %v", row.CreatedAt)
			assert.True(t, at.Equal(row.UpdatedAt), "the binding's clock, not %v", row.UpdatedAt)
			assert.Equal(t, rank, row.Rank, "the binding's default function")
		}
		assert.Equal(t, []string{"first-1", "i0", "second-1"}, f.IDs(t))
	})
}

// writeTimed is a row of wt_items, whose submitted_at a GeneratedDefault
// fills with the write's instant (quarry.WriteTime).
type writeTimed struct {
	ID          string    `json:"id"           db:"id"           quarry:"filter,sort"`
	Name        string    `json:"name"         db:"name"         quarry:"patch" required:"create,replace"`
	SubmittedAt time.Time `json:"submitted_at" db:"submitted_at" quarry:"patch"`
	CreatedAt   time.Time `json:"created_at"   db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"   db:"updated_at"`
}

func writeTimedTable() kit.SQLTable {
	table := kit.SQLTable{Name: "wt_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("name").Required(), kit.Column[time.Time]("submitted_at").Required(),
		kit.Column[time.Time]("created_at").Required(), kit.Column[time.Time]("updated_at").Required(),
	}}
	return table
}

// tickingClock is a resource clock that moves a second and a nanosecond at
// each reading, finer than PostgreSQL's and CockroachDB's microseconds.
type tickingClock struct {
	next time.Time
}

func (c *tickingClock) now() time.Time {
	at := c.next
	c.next = c.next.Add(time.Second + time.Nanosecond)
	return at
}

// createDefaultsReadTheWriteTime: a GeneratedDefault function reads the
// write's instant from its context, the one reading of the resource clock
// the write stamps its rows with: a create's row, each row of a batch, an
// upsert's inserted row, and a replace's reset member, whose UpdatedAt
// stamp is that instant while it is past the row's stamp. Each stored
// default equals the row's stamps at whatever precision the provider
// stores them, and a later write's instant is its own.
func createDefaultsReadTheWriteTime(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Create(t, db, writeTimedTable())
		ctx := t.Context()
		clock := &tickingClock{next: time.Date(2026, 12, 1, 9, 0, 0, 123456789, time.UTC)}
		var seen []time.Time
		submitted := func(ctx context.Context) (any, error) {
			at, ok := quarry.WriteTime(ctx)
			if !ok {
				err := errors.New("the context belongs to no write")
				return nil, err
			}
			seen = append(seen, at)
			return at, nil
		}
		r := quarry.MustNew[writeTimed](p, "wt_items", quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
			quarry.GeneratedDefault("submitted_at"), quarry.WithDefaultFunc("submitted_at", submitted), quarry.WithClock(clock.now))
		require.NoError(t, p.Check(ctx))
		scope := quarry.Scope{}
		// write runs a write whose default function is called calls times,
		// and returns the one instant every call read.
		write := func(t *testing.T, calls int, run func() error) time.Time {
			t.Helper()
			seen = nil
			require.NoError(t, run())
			require.Len(t, seen, calls)
			at := seen[0]
			for i, read := range seen {
				assert.True(t, at.Equal(read), "call %d read %v, not the write's instant %v", i, read, at)
			}
			return at
		}
		stampedAt := func(t *testing.T, rows []writeTimed, at time.Time) {
			t.Helper()
			for _, row := range rows {
				assert.True(t, row.SubmittedAt.Equal(row.CreatedAt), "%s: submitted at %v, created at %v", row.ID, row.SubmittedAt, row.CreatedAt)
				assert.True(t, row.SubmittedAt.Equal(row.UpdatedAt), "%s: submitted at %v, updated at %v", row.ID, row.SubmittedAt, row.UpdatedAt)
				assert.WithinDuration(t, at, row.SubmittedAt, time.Microsecond, "%s: the write's instant as the column stores it", row.ID)
				stored, err := r.Get(ctx, nil, quarry.Key{row.ID}, scope)
				require.NoError(t, err)
				assert.Equal(t, row, stored.Item, "%s: as stored", row.ID)
			}
		}

		var one quarry.CreateResult[writeTimed]
		single := write(t, 1, func() error {
			var err error
			one, err = r.Create(ctx, kit.Batch(t, r, `[{"id":"a","name":"one"}]`), scope)
			return err
		})
		stampedAt(t, one.Created, single)

		var three quarry.CreateResult[writeTimed]
		batched := write(t, 3, func() error {
			var err error
			three, err = r.Create(ctx, kit.Batch(t, r, `[{"id":"b","name":"two"},{"id":"c","name":"three"},{"id":"d","name":"four"}]`), scope)
			return err
		})
		require.Len(t, three.Created, 3)
		stampedAt(t, three.Created, batched)
		assert.True(t, batched.After(single), "a later write's instant is its own")

		var upserted quarry.CreateResult[writeTimed]
		inserted := write(t, 2, func() error {
			var err error
			upserted, err = r.Create(ctx, kit.Batch(t, r, `[{"id":"a","name":"again"},{"id":"e","name":"five"}]`), scope,
				quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
			return err
		})
		require.Len(t, upserted.Created, 1)
		assert.Equal(t, "e", upserted.Created[0].ID)
		stampedAt(t, upserted.Created, inserted)
		assert.Equal(t, one.Created, upserted.Existing, "the existing row keeps its instant")

		var replaced quarry.UpdateResult[writeTimed]
		reset := write(t, 1, func() error {
			req, err := r.Table().ParseReplace([]byte(`{"name":"renamed"}`))
			if err != nil {
				return err
			}
			replaced, err = r.Replace(ctx, req, quarry.Key{"a"}, scope)
			return err
		})
		require.Len(t, replaced.Changed, 1)
		row := replaced.Changed[0]
		assert.True(t, row.SubmittedAt.Equal(row.UpdatedAt), "submitted at %v, updated at %v", row.SubmittedAt, row.UpdatedAt)
		assert.WithinDuration(t, reset, row.SubmittedAt, time.Microsecond)
		assert.Equal(t, one.Created[0].CreatedAt, row.CreatedAt, "a replace leaves the creation stamp")
	})
}

// createdSerial is a row of cr_serials, whose key the database fills.
type createdSerial struct {
	ID       int64  `json:"id"   db:"id"   quarry:"filter,sort"`
	TenantID string `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name" quarry:"filter,patch"`
}

// createTakesTheDatabasesKeys: under DatabaseKeys each row comes back with
// the key the database gave it, in the requests' order, and its pairs are
// written for that key.
func createTakesTheDatabasesKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		key := map[kit.Kind]string{
			kit.SQLite:    "id INTEGER PRIMARY KEY",
			kit.Postgres:  "id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
			kit.Cockroach: "id INT8 PRIMARY KEY DEFAULT unique_rowid()",
		}[b.Engine]
		dbtest.Exec(t, db, "CREATE TABLE cr_serials ("+key+", tenant_id TEXT NOT NULL, name TEXT NOT NULL)")
		b.Load(t, db, kit.CreatedTagTable(), [][]any{{"red", "t1", nil}, {"blue", "t1", nil}})
		b.Create(t, db, kit.SQLTable{Name: "cr_serial_tags", Key: []string{"serial_id", "tag_id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("serial_id").Required(), kit.Column[string]("tag_id").Required(),
		}})
		serialsDef, err := quarry.Define[createdSerial]("cr_serials", quarry.TenantColumn("tenant_id"), quarry.DatabaseKeys())
		require.NoError(t, err)
		tags, err := quarry.Define[kit.CreatedTag]("cr_tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		require.NoError(t, err)
		model, err := quarry.NewModel(quarry.Related(serialsDef, "tags", quarry.ManyToMany(tags, quarry.Through("cr_serial_tags", "serial_id", "tag_id"), quarry.Writable())))
		require.NoError(t, err)
		bound := quarrytest.BindModel(t, model, p)
		serials := quarry.Of(bound, serialsDef)
		require.NoError(t, p.Check(t.Context()))

		res, err := serials.Create(t.Context(), kit.Batch(t, serials, `[{"name":"a","tags":["red"]},{"name":"b"},{"name":"c","tags":["blue","red"]}]`), quarry.Scope{Tenant: "t1"})
		require.NoError(t, err)
		require.Len(t, res.Created, 3)
		names := quarrytest.ItemIDs(res.Created, func(s createdSerial) string { return s.Name })
		assert.Equal(t, []string{"a", "b", "c"}, names, "in the order of the requests")
		ids := map[int64]string{}
		for _, s := range res.Created {
			ids[s.ID] = s.Name
		}
		assert.Len(t, ids, 3, "each row its own key")
		assert.Equal(t, int64(3), res.RelationRows)
		var pairs []string
		for _, row := range b.TableRows(t, db, "cr_serial_tags", "serial_id", "tag_id") {
			id := kit.ComputedInt(t, row[0])
			pairs = append(pairs, ids[id]+":"+kit.ColumnText(t, row[1]))
		}
		slices.Sort(pairs)
		assert.Equal(t, []string{"a:red", "c:blue", "c:red"}, pairs, "each row's pairs written for the key the database gave it")
	})
}

// createReadsBackTheDatabasesDefaults: under DatabaseDefault a create sends
// the column no value, and each row comes back with what the database's
// default stored. A merge on conflict and an update never write the
// column, so each returns the value the database holds, as a get does.
func createReadsBackTheDatabasesDefaults(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		ctx := t.Context()
		p, db := b.Open(t)
		dbtest.Exec(t, db, "CREATE TABLE cr_drafts (id TEXT PRIMARY KEY, name TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'draft')")
		drafts := quarry.MustNew[kit.CreatedDraft](p, "cr_drafts", quarry.DatabaseDefault("state"))
		require.NoError(t, p.Check(ctx))
		var all quarry.Scope

		res, err := drafts.Create(ctx, kit.Batch(t, drafts, `[{"id":"a","name":"one"},{"id":"b","name":"two"}]`), all)
		require.NoError(t, err)
		created := quarrytest.ItemIDs(res.Created, kit.CreatedDraftState)
		assert.Equal(t, []string{"a:one:draft", "b:two:draft"}, created, "each row as the database's default filled it")
		var stored []string
		for _, row := range b.TableRows(t, db, "cr_drafts", "id", "state") {
			stored = append(stored, kit.ColumnText(t, row[0])+":"+kit.ColumnText(t, row[1]))
		}
		slices.Sort(stored)
		assert.Equal(t, []string{"a:draft", "b:draft"}, stored)

		dbtest.Exec(t, db, "UPDATE cr_drafts SET state = 'published' WHERE id = 'a'")
		mergeKey := quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting())
		res, err = drafts.Create(ctx, kit.Batch(t, drafts, `[{"id":"a","name":"uno"}]`), all, mergeKey)
		require.NoError(t, err)
		merged := quarrytest.ItemIDs(res.Updated, kit.CreatedDraftState)
		assert.Equal(t, []string{"a:uno:published"}, merged, "a merge leaves the column as the database holds it")

		rename, err := drafts.Table().ParseMergePatch([]byte(`{"name":"dos"}`))
		require.NoError(t, err)
		updated, err := kit.ApplyUpdate(t, drafts, false, rename, quarry.ByID("b"), all)
		require.NoError(t, err)
		changed := quarrytest.ItemIDs(updated.Changed, kit.CreatedDraftState)
		assert.Equal(t, []string{"b:dos:draft"}, changed, "an update leaves the column as the database holds it")

		got, err := drafts.Get(ctx, nil, quarry.Key{"a"}, all)
		require.NoError(t, err)
		assert.Equal(t, "a:uno:published", kit.CreatedDraftState(got.Item), "a get reads what the database holds")
	})
}

// createRefusesBeforeAnyStatement: a create is refused, running no
// statement, when its batch holds more rows than MaxRows (E2096, also
// ErrTooManyRows) or two rows of one key or one declared unique value
// (E2097), or its scope reaches past its tenant's live rows.
func createRefusesBeforeAnyStatement(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		f := openCreates(t, b.With(kit.Observing(recorder)), quarry.WriteLimits(quarry.Limits{MaxRows: 2}))
		recorder.Take(t)
		t1 := quarry.Scope{Tenant: "t1"}
		_, err := f.Items.Table().ParseCreateBatch([]byte(`[{"id":"a","name":"one"},{"id":"b","name":"two"},{"id":"c","name":"three"}]`))
		require.ErrorIs(t, err, quarry.ErrTooManyRows, "a body of more rows than MaxRows is refused as it is read")
		// Three rows parsed apart, as a server may gather them.
		parsedThree := func(t *testing.T) []*quarry.CreateRequest {
			t.Helper()
			rows := kit.Batch(t, f.Items, `[{"id":"a","name":"one"},{"id":"b","name":"two"}]`)
			one, err := f.Items.Table().ParseCreate([]byte(`{"id":"c","name":"three"}`))
			require.NoError(t, err)
			rows = append(rows, one)
			return rows
		}

		// Each case's rows are its body parsed as one batch, or what parsed
		// makes of them.
		for _, tc := range []struct {
			name   string
			body   string
			parsed func(t *testing.T) []*quarry.CreateRequest
			scope  quarry.Scope
			opts   []quarry.CreateOption
			code   quarryerr.Code
			is     error
		}{
			{"more rows than MaxRows", "", parsedThree, t1, nil, quarryerr.CodeTooManyCreateRows, quarry.ErrTooManyRows},
			{"more rows than the call's MaxRows", `[{"id":"a","name":"one"},{"id":"b","name":"two"}]`, nil,
				t1, []quarry.CreateOption{quarry.WithLimits(quarry.Limits{MaxRows: 1})}, quarryerr.CodeTooManyCreateRows, quarry.ErrTooManyRows},
			{"two rows of one key", `[{"id":"a","name":"one"},{"id":"a","name":"two"}]`, nil, t1, nil, quarryerr.CodeDuplicateBatchRows, nil},
			{"two rows of one SKU", `[{"id":"a","name":"one","sku":"s"},{"id":"b","name":"two","sku":"s"}]`, nil, t1, nil, quarryerr.CodeDuplicateBatchRows, nil},
			{"governance", `[{"id":"a","name":"one"}]`, nil, quarry.Scope{Tenant: "t1", Governance: &filter.PolicyConstraints{}}, nil, "", quarry.ErrWriteScope},
			{"no tenant", `[{"id":"a","name":"one"}]`, nil, quarry.Scope{}, nil, "", quarry.ErrTenantRequired},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var rows []*quarry.CreateRequest
				if tc.parsed != nil {
					rows = tc.parsed(t)
				} else {
					rows = kit.Batch(t, f.Items, tc.body)
				}
				recorder.Take(t)
				_, err := f.Items.Create(t.Context(), rows, tc.scope, tc.opts...)
				require.Error(t, err)
				if tc.code != "" {
					pe, ok := errors.AsType[*quarryerr.Error](err)
					require.True(t, ok, "%v", err)
					assert.Equal(t, tc.code.String(), pe.Code, pe.Message)
				}
				if tc.is != nil {
					require.ErrorIs(t, err, tc.is)
				}
				assert.Empty(t, recorder.Take(t), "no statement runs")
			})
		}
		assert.Equal(t, []string{"i0"}, f.IDs(t))
	})
}

// createConflicts: a create of a key or a unique value the table holds is
// a *ConstraintError matching ErrConflict that names the row and its member,
// and keeps none of its rows.
func createConflicts(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		for _, tc := range []struct {
			name string
			body string
			want kit.Conflict
		}{
			{"a held key", `[{"id":"n1","name":"new"},{"id":"i0","name":"again"}]`,
				kit.Conflict{Table: "cr_items", Kind: quarryerr.ConstraintUnique, Key: true, Columns: []string{"id"}, Members: []string{"id"}, Index: 1}},
			{"a held unique value", `[{"id":"n1","name":"new"},{"id":"n2","name":"again","sku":"held"}]`,
				kit.Conflict{Table: "cr_items", Kind: quarryerr.ConstraintUnique, Constraint: kit.CreatedSKU, Columns: []string{"sku"}, Members: []string{"sku"}, Index: 1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, tc.body), t1)
				assert.Equal(t, tc.want, kit.ConflictOf(t, err, "insert"))
				assert.Equal(t, []string{"i0"}, f.IDs(t), "nothing is kept")
			})
		}
	})
}

// createWritesThePairs: the targets a created row names of a Writable
// many-to-many relation are its pairs, each in its tenant; a target the
// scope cannot relate (another tenant's, a deleted one, none) is skipped
// as a membership add skips it. Every row's pairs of a relation go in one
// statement after the rows' inserts, however many chunks those take, and
// RelationRows counts the pairs written.
func createWritesThePairs(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		f := openCreates(t, b.With(kit.Observing(recorder)))
		recorder.Take(t)
		t1 := quarry.Scope{Tenant: "t1"}
		res, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[
			{"id":"a","name":"one","tags":["red","gone","other","nope","blue"]},
			{"id":"b","name":"two"},
			{"id":"c","name":"three","tags":["red"]},
			{"id":"d","name":"four","tags":[]}
		]`), t1)
		require.NoError(t, err)
		assert.Equal(t, int64(3), res.RelationRows)
		assert.Equal(t, []string{"a:blue@t1", "a:red@t1", "c:red@t1"}, f.Pairs(t, b))
		created := writeStageNames(recorder.Take(t))
		assert.Equal(t, []observe.StageName{observe.StageInsert, observe.StageRelations}, created, "one insert of the rows and one statement of their pairs")

		get, err := f.Items.Table().ParseGet(url.Values{filter.ParamInclude: {"tags"}})
		require.NoError(t, err)
		row, err := f.Items.Get(t.Context(), get, quarry.Key{"a"}, t1)
		require.NoError(t, err)
		tagsOfA := slices.Sorted(slices.Values(row.Relations["tags"]))
		assert.Equal(t, []string{"blue", "red"}, tagsOfA)

		var body []string
		for i := range 40 {
			body = append(body, fmt.Sprintf(`{"id":"bulk%02d","name":"bulk","tags":["blue"]}`, i))
		}
		bulk, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, "["+strings.Join(body, ",")+"]"), t1, quarry.WithLimits(quarry.Limits{MaxParameters: 40}))
		require.NoError(t, err)
		assert.Equal(t, int64(40), bulk.RelationRows)
		assert.Len(t, bulk.Created, 40)
		stages := writeStageNames(recorder.Take(t))
		inserts := 0
		for _, name := range stages {
			if name == observe.StageInsert {
				inserts++
			}
		}
		if b.Engine == kit.SQLite {
			assert.Greater(t, inserts, 1, "SQLite binds every value, so the budget splits the rows")
		}
		assert.Equal(t, observe.StageRelations, stages[len(stages)-1])
		assert.Len(t, stages, inserts+1, "one statement of every chunk's pairs")
	})
}

// writeStageNames are the names of the create's statements of stages, in
// order: its inserts, relations and reread, leaving out the transaction's.
func writeStageNames(stages []kit.ObservedStage) []observe.StageName {
	statements := []observe.StageName{observe.StageInsert, observe.StageRelations, observe.StageReread}
	var names []observe.StageName
	for _, s := range stages {
		if s.Operation == quarry.OperationCreate && slices.Contains(statements, s.Name) {
			names = append(names, s.Name)
		}
	}
	return names
}

// createHoldsThePolicy: a create under a policy makes only rows its scope
// then lists. The rows are read back under the floor and the policy once
// their pairs are written, in the create's transaction, in one statement:
// a row the read does not return is E2085 naming the first, and nothing is
// kept, the rows the policy admits included. The policy judges the row as
// stored, its defaults included, and a membership it reads sees the pairs
// the create just wrote.
func createHoldsThePolicy(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		f := openCreates(t, b.With(kit.Observing(recorder)))
		recorder.Take(t)
		refused := func(t *testing.T, err error, index int) {
			t.Helper()
			kit.RequireParseCode(t, err, quarryerr.CodePatchPolicyValue)
			pe, _ := errors.AsType[*quarryerr.Error](err)
			require.NotNil(t, pe.Index)
			assert.Equal(t, index, *pe.Index, "the first row the policy refuses")
		}

		open := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "state", Operator: filter.OpEq, Value: "open"},
		}}}
		_, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"id":"a","name":"one","tags":["red"]},{"id":"b","name":"two","state":"closed"}]`), open)
		refused(t, err, 1)
		assert.Equal(t, []string{"i0"}, f.IDs(t), "nothing is kept, the row the policy admits included")
		assert.Empty(t, f.Pairs(t, b))
		recorder.Take(t)

		res, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"id":"a","name":"one"}]`), open)
		require.NoError(t, err)
		require.Len(t, res.Created, 1)
		assert.Equal(t, "open", res.Created[0].State, "the default the policy admits")
		assert.Equal(t, []observe.StageName{observe.StageInsert, observe.StageReread}, writeStageNames(recorder.Take(t)), "one statement reads the rows back")

		tagged := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "id", Member: &filter.Lookup{Table: "cr_item_tags", Project: "item_id", Where: filter.WhereEq("tag_id", "red")}},
		}}}
		_, err = f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"id":"c","name":"three","tags":["blue"]}]`), tagged)
		refused(t, err, 0)
		res, err = f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"id":"c","name":"three","tags":["red","blue"]}]`), tagged)
		require.NoError(t, err, "the membership reads the pairs the create wrote")
		assert.Equal(t, int64(2), res.RelationRows)
		assert.Equal(t, []string{"a", "c", "i0"}, f.IDs(t))
		assert.Equal(t, []string{"c:blue@t1", "c:red@t1"}, f.Pairs(t, b))
	})
}

// createStampsTheDatabaseEvaluates: a create stamped by StampSQL writes
// the expression's value, which the database evaluates, and the resource
// clock's time to CreatedAt.
func createStampsTheDatabaseEvaluates(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		stamp := quarry.StampSQL("updated_at", b.Clock())
		res, err := f.Items.Create(t.Context(), kit.Batch(t, f.Items, `[{"id":"a","name":"one"},{"id":"b","name":"two"}]`), t1, stamp)
		require.NoError(t, err)
		require.Len(t, res.Created, 2)
		for _, item := range res.Created {
			assert.True(t, kit.CreateClock.Equal(item.CreatedAt), "%s created at the resource clock", item.ID)
			assert.WithinDuration(t, time.Now(), item.UpdatedAt, time.Minute, "%s stamped at the database clock", item.ID)
		}
	})
}

// createInTheCallersTransaction: a create in a transaction runs under a
// savepoint of it, so one that fails leaves it usable, holding what it
// wrote before; what the transaction rolls back is not kept.
func createInTheCallersTransaction(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openCreates(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}

		tx, err := f.Provider.Begin(ctx)
		require.NoError(t, err)
		scoped, err := f.Items.In(tx)
		require.NoError(t, err)
		_, err = scoped.Create(ctx, kit.Batch(t, f.Items, `[{"id":"a","name":"one","tags":["red"]}]`), t1)
		require.NoError(t, err)
		_, err = scoped.Create(ctx, kit.Batch(t, f.Items, `[{"id":"b","name":"two"},{"id":"a","name":"again"}]`), t1)
		require.ErrorIs(t, err, quarry.ErrConflict)
		_, err = scoped.Create(ctx, kit.Batch(t, f.Items, `[{"id":"c","name":"three"}]`), t1)
		require.NoError(t, err, "the transaction is still usable")
		page := kit.ListPage(t, scoped, kit.ListAll(t, scoped), t1)
		assert.Equal(t, []string{"a", "c", "i0"}, kit.SortedIDs(page.Items, kit.CreatedItemID), "the failed create kept nothing")
		require.NoError(t, tx.Rollback(ctx))
		assert.Equal(t, []string{"i0"}, f.IDs(t))
		assert.Empty(t, f.Pairs(t, b))

		tx, err = f.Provider.Begin(ctx)
		require.NoError(t, err)
		scoped, err = f.Items.In(tx)
		require.NoError(t, err)
		_, err = scoped.Create(ctx, kit.Batch(t, f.Items, `[{"id":"d","name":"four","tags":["blue"]}]`), t1)
		require.NoError(t, err)
		require.NoError(t, tx.Commit(ctx))
		assert.Equal(t, []string{"d", "i0"}, f.IDs(t))
		assert.Equal(t, []string{"d:blue@t1"}, f.Pairs(t, b))
	})
}

// createRereadsComputedColumns: a create that writes pairs reads its rows
// again after them, in its transaction, so a computed column that reads
// the pairs returns them; a create of no pairs reads nothing again.
func createRereadsComputedColumns(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		provider, db := b.With(kit.Observing(recorder)).Open(t)
		dbtest.Exec(t, db, quarrytest.ComputedAccountFixture()...)
		_, accounts, _, _ := quarrytest.NewComputedResources(t, provider)
		require.NoError(t, provider.Check(t.Context()))
		recorder.Take(t)
		t1 := quarry.Scope{Tenant: "t1"}

		res, err := accounts.Create(t.Context(), kit.Batch(t, accounts, `[{"id":7,"name":"g","groups":[30,10]},{"id":8,"name":"h"}]`), t1)
		require.NoError(t, err)
		require.Len(t, res.Created, 2)
		assert.Equal(t, []int64{10, 30}, res.Created[0].GroupIDs, "the pairs the relation statement wrote")
		assert.Empty(t, res.Created[1].GroupIDs)
		assert.Equal(t, []observe.StageName{observe.StageInsert, observe.StageRelations, observe.StageReread}, writeStageNames(recorder.Take(t)))

		plain, err := accounts.Create(t.Context(), kit.Batch(t, accounts, `[{"id":9,"name":"i"}]`), t1)
		require.NoError(t, err)
		require.Len(t, plain.Created, 1)
		assert.Empty(t, plain.Created[0].GroupIDs)
		assert.Equal(t, []observe.StageName{observe.StageInsert}, writeStageNames(recorder.Take(t)))
	})
}

// createdDoc is a row of cr_docs, whose columns hold each kind of value
// a column stores as JSON on some engine: a map, a struct, raw JSON, and
// arrays of text, integers and timestamps, native on PostgreSQL and
// CockroachDB.
type createdDoc struct {
	ID     string          `json:"id"     db:"id"     quarry:"filter"`
	Attrs  map[string]any  `json:"attrs"  db:"attrs"  quarry:"patch"`
	Dims   *createdDims    `json:"dims"   db:"dims"   quarry:"patch"`
	Raw    json.RawMessage `json:"raw"    db:"raw"    quarry:"patch"`
	Tags   []string        `json:"tags"   db:"tags"   quarry:"patch"`
	Scores []int64         `json:"scores" db:"scores" quarry:"patch"`
	Seen   []time.Time     `json:"seen"   db:"seen"   quarry:"patch"`
}

type createdDims struct {
	W    int    `json:"w"`
	Unit string `json:"unit"`
}

// createStoresValuesAsAnUpdateDoes: a create stores each value once, as
// an update writing the same members stores it, so a created document is
// the document and not its text as a JSON string: the row Create returns,
// a get of it and its stored columns are those of a row the update wrote.
func createStoresValuesAsAnUpdateDoes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Create(t, db, kit.SQLTable{Name: "cr_docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id"), kit.Column[map[string]any]("attrs"), kit.Column[*createdDims]("dims"), kit.Column[json.RawMessage]("raw"),
			kit.Column[[]string]("tags"), kit.Column[[]int64]("scores"), kit.Column[[]time.Time]("seen"),
		}})
		docs, err := quarry.New[createdDoc](p, "cr_docs")
		require.NoError(t, err)
		require.NoError(t, p.Check(t.Context()))
		ctx := t.Context()
		const members = `"attrs":{"env":"prod","n":2},"dims":{"w":3,"unit":"cm"},"raw":{"k":[1,2]},"tags":["x","y"],"scores":[1,2],"seen":["2026-11-20T09:00:00Z"]`
		want := createdDoc{
			ID: "a", Attrs: map[string]any{"env": "prod", "n": json.Number("2")}, Dims: &createdDims{W: 3, Unit: "cm"},
			Raw: json.RawMessage(`{"k":[1,2]}`), Tags: []string{"x", "y"}, Scores: []int64{1, 2}, Seen: []time.Time{kit.CreateClock},
		}

		made, err := docs.Create(ctx, kit.Batch(t, docs, `[{"id":"a",`+members+`},{"id":"b"}]`), quarry.Scope{})
		require.NoError(t, err)
		require.Len(t, made.Created, 2)
		assertSameDoc(t, want, made.Created[0], "the row the create read back")
		got, err := docs.Get(ctx, nil, quarry.Key{"a"}, quarry.Scope{})
		require.NoError(t, err)
		assertSameDoc(t, want, got.Item, "a get of the created row")

		parsed, err := docs.Table().ParseMergePatch([]byte(`{` + members + `}`))
		require.NoError(t, err)
		_, err = docs.Update(ctx, parsed, quarry.ByID("b"), quarry.Scope{})
		require.NoError(t, err)
		stored := b.TableRows(t, db, "cr_docs", "id", "attrs", "dims", "raw", "tags", "scores", "seen")
		require.Len(t, stored, 2)
		byID := map[string][]any{}
		for _, row := range stored {
			byID[kit.ColumnText(t, row[0])] = row[1:]
		}
		assert.Equal(t, byID["b"], byID["a"], "the created row's columns are the updated row's")
	})
}

// SQL NULL, the JSON null document and a JSON string must round-trip
// together, including a JSON null default on a NOT NULL column.
func createPreservesJSONNull(t *testing.T, engine kit.Engine) {
	type nullableDocument struct {
		ID       string          `json:"id" db:"id" quarry:"filter"`
		Raw      json.RawMessage `json:"raw" db:"raw" quarry:"patch"`
		Required json.RawMessage `json:"required" db:"required" quarry:"patch"`
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		raw := kit.Column[json.RawMessage]("raw")
		raw.Kind.SQLType = core.SQLJSONB
		required := kit.Column[json.RawMessage]("required").Holding(kit.Postgres, "JSON").Required()
		required.Kind.SQLType = core.SQLJSON
		b.Create(t, db, kit.SQLTable{Name: "cr_nullable", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id"), raw, required}})
		ctx := t.Context()
		null := json.RawMessage(`null`)
		withDefault, err := quarry.New[nullableDocument](p, "cr_nullable",
			quarry.ColumnType("raw", core.SQLJSONB), quarry.Default("raw", null),
			quarry.ColumnType("required", core.SQLJSON), quarry.Default("required", null))
		require.NoError(t, err)
		var requests []*quarry.CreateRequest
		for _, values := range []map[string]any{
			{"id": "default"},
			{"id": "sql-null", "raw": nil},
			{"id": "explicit", "raw": null},
			{"id": "string", "raw": json.RawMessage(`"null"`)},
			{"id": "array", "raw": json.RawMessage(`[null]`)},
		} {
			request, makeErr := withDefault.Table().ServerCreateMap(values)
			require.NoError(t, makeErr)
			requests = append(requests, request)
		}
		batchResult, err := withDefault.Create(ctx, requests, quarry.Scope{})
		require.NoError(t, err)
		require.Len(t, batchResult.Created, len(requests))
		for i, wantRaw := range []json.RawMessage{null, nil, null, json.RawMessage(`"null"`), json.RawMessage(`[null]`)} {
			item := batchResult.Created[i]
			assert.Equal(t, null, item.Required, "NOT NULL document")
			assert.Equal(t, wantRaw, item.Raw, "created %s", item.ID)
			saved, getErr := withDefault.Get(ctx, nil, quarry.Key{item.ID}, quarry.Scope{})
			require.NoError(t, getErr)
			assert.Equal(t, wantRaw, saved.Item.Raw, "stored %s", item.ID)
		}
	})
}

// assertSameDoc holds got to want member by member, the raw document by its
// JSON.
func assertSameDoc(t *testing.T, want, got createdDoc, msg string) {
	t.Helper()
	assert.JSONEq(t, string(want.Raw), string(got.Raw), "%s: raw", msg)
	want.Raw, got.Raw = nil, nil
	assert.Equal(t, want, got, msg)
}
