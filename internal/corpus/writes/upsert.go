//go:build integration

package writes

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of a create with quarry.OnConflict: the rows that conflict on
// its target left as they stand or merged into, under the create's scope,
// in one transaction; the refusals before any statement; creates racing on
// one target; the statements a large batch takes.

// upsertDevice is a row of up_devices, whose key and unique serial both
// hold the tenant, so a conflict on either stays in it: a patchable name
// and note, a create-only kind, the lifecycle columns and the soft-delete
// column.
type upsertDevice struct {
	TenantID  string     `json:"-"          db:"tenant_id"`
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	Serial    *string    `json:"serial"     db:"serial"     quarry:"filter,patch"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch" required:"create,replace"`
	Note      *string    `json:"note"       db:"note"       quarry:"filter,patch"`
	Kind      *string    `json:"kind"       db:"kind"       quarry:"filter,create"`
	CreatedAt time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt time.Time  `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

func upsertDeviceID(d upsertDevice) string { return d.ID }

// upsertSerial is up_devices' unique constraint over the tenant and the
// serial.
const upsertSerial = "up_devices_serial"

func upsertDeviceTable() kit.SQLTable {
	table := kit.SQLTable{Name: "up_devices", Key: []string{"tenant_id", "id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("tenant_id").Required(), kit.Column[string]("id").Required(), kit.Column[string]("serial"),
		kit.Column[string]("name").Required(), kit.Column[string]("note"), kit.Column[string]("kind"),
		kit.Column[time.Time]("created_at").Required(), kit.Column[time.Time]("updated_at").Required(), kit.Column[time.Time]("deleted_at"),
	}, Unique: []kit.SQLUnique{{Name: upsertSerial, Columns: []string{"tenant_id", "serial"}}}}
	return table
}

// upsertFixture is a fresh database of up_devices holding t1's d1 (S1,
// kind k1), d2 (S2, kind k2) and d3 (S3, deleted), and t2's d1 (S1).
type upsertFixture struct {
	p       *quarry.Provider
	db      *sql.DB
	devices *quarry.Resource[upsertDevice]
}

// openUpserts opens an upsert fixture on b, up_devices declared with opts
// beside its own declarations.
func openUpserts(t *testing.T, b kit.SQLBackend, opts ...quarry.Option) upsertFixture {
	t.Helper()
	p, db := b.Open(t)
	at := kit.CreateClock
	b.Load(t, db, upsertDeviceTable(), [][]any{
		{"t1", "d1", "S1", "one", "n1", "k1", at, at, nil},
		{"t1", "d2", "S2", "two", nil, "k2", at, at, nil},
		{"t1", "d3", "S3", "three", nil, nil, at, at, at},
		{"t2", "d1", "S1", "theirs", nil, nil, at, at, nil},
	})
	clock := func() time.Time { return kit.CreateClock }
	declared := []quarry.Option{
		quarry.PrimaryKey("tenant_id", "id"), quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"),
		quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
		quarry.Unique(upsertSerial, "tenant_id", "serial"), quarry.WithClock(clock),
	}
	devices, err := quarry.New[upsertDevice](p, "up_devices", slices.Concat(declared, opts)...)
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	f := upsertFixture{p: p, db: db, devices: devices}
	return f
}

// rows are tenant's rows of up_devices, deleted ones included, by id.
func (f upsertFixture) rows(t *testing.T, tenant string) map[string]upsertDevice {
	t.Helper()
	req, err := f.devices.Table().ParseListInput(quarry.ListInput{PageSize: 100})
	require.NoError(t, err)
	page := kit.ListPage(t, f.devices, req, quarry.Scope{Tenant: tenant, IncludeDeleted: true})
	require.False(t, page.PageInfo.HasNextPage, "every row on one page")
	byID := make(map[string]upsertDevice, len(page.Items))
	for _, item := range page.Items {
		byID[item.ID] = item
	}
	return byID
}

// upserted is a create's result as ids: the rows of each outcome and
// their positions among the requests.
type upserted struct {
	Created, Updated, Existing []string
	Indexes                    quarry.CreateIndexes
}

func upsertedOf(res quarry.CreateResult[upsertDevice]) upserted {
	ids := upserted{
		Created:  quarrytest.ItemIDs(res.Created, upsertDeviceID),
		Updated:  quarrytest.ItemIDs(res.Updated, upsertDeviceID),
		Existing: quarrytest.ItemIDs(res.Existing, upsertDeviceID),
	}
	if res.Indexes != nil {
		ids.Indexes = *res.Indexes
	}
	return ids
}

// requireRowCode requires err to be a *quarryerr.Error of code naming create
// row index.
func requireRowCode(t *testing.T, err error, code quarryerr.Code, index int) {
	t.Helper()
	kit.RequireParseCode(t, err, code)
	pe, _ := errors.AsType[*quarryerr.Error](err)
	require.NotNil(t, pe.Index, "%v names its row", err)
	assert.Equal(t, index, *pe.Index, "%v", err)
}

// requireHiddenConflict requires err to be the conflict on target's
// columns, given by members, a plain create's insert of row index reports, matching
// quarry.ErrConflict: the existing row the scope does not reach is not
// disclosed beyond it.
func requireHiddenConflict(t *testing.T, err error, constraint string, columns, members []string, index int) {
	t.Helper()
	require.ErrorIs(t, err, quarry.ErrConflict)
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	require.True(t, ok, "%v", err)
	got := kit.Conflict{Table: ce.Table, Kind: ce.Kind, Key: ce.Key, Constraint: ce.Constraint, Columns: ce.Columns, Members: ce.Members, Index: ce.Index}
	want := kit.Conflict{Table: "up_devices", Kind: quarryerr.ConstraintUnique, Key: constraint == "", Constraint: constraint, Columns: columns, Members: members, Index: index}
	assert.Equal(t, want, got)
}

// createOnConflictSkips: a create with OnConflict(target, SkipExisting())
// inserts the rows that conflict with no row on the target and leaves the
// existing row of each that does as it stands, reporting it in Existing as
// stored, at its request's position. A row holding NULL in a target
// column conflicts with none. A conflict stays in the scope's tenant:
// another tenant's row of the same values is none. A conflict on any other
// constraint fails the create, as a plain create's does, and keeps
// nothing.
func createOnConflictSkips(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openUpserts(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		before := f.rows(t, "t1")
		skipSerial := quarry.OnConflict(upsertSerial, quarry.SkipExisting())

		res, err := f.devices.Create(ctx, kit.Batch(t, f.devices, `[
			{"id":"n1","serial":"S1","name":"again"},
			{"id":"n2","serial":"S9","name":"new"},
			{"id":"n3","name":"no serial"}
		]`), t1, skipSerial)
		require.NoError(t, err)
		assert.Equal(t, upserted{
			Created: []string{"n2", "n3"}, Existing: []string{"d1"},
			Indexes: quarry.CreateIndexes{Created: []int{1, 2}, Existing: []int{0}},
		}, upsertedOf(res))
		require.Len(t, res.Existing, 1)
		assert.Equal(t, before["d1"], res.Existing[0], "the existing row as stored")
		after := f.rows(t, "t1")
		assert.Equal(t, before["d1"], after["d1"], "left as it stands")
		assert.Equal(t, []string{"d1", "d2", "d3", "n2", "n3"}, slices.Sorted(maps.Keys(after)))
		assert.Equal(t, "theirs", f.rows(t, "t2")["d1"].Name, "another tenant's row is untouched")

		t2 := quarry.Scope{Tenant: "t2"}
		res, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d2","serial":"S2","name":"their two"}]`), t2, skipSerial)
		require.NoError(t, err)
		assert.Equal(t, []string{"d2"}, upsertedOf(res).Created, "t1's S2 is no conflict in t2")

		res, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d2","name":"x"},{"id":"n4","name":"four"}]`), t1,
			quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
		require.NoError(t, err)
		assert.Equal(t, upserted{
			Created: []string{"n4"}, Existing: []string{"d2"},
			Indexes: quarry.CreateIndexes{Created: []int{1}, Existing: []int{0}},
		}, upsertedOf(res))
		assert.Equal(t, "two", f.rows(t, "t1")["d2"].Name)

		_, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"n5","serial":"S5","name":"five"},{"id":"d1","serial":"S6","name":"x"}]`), t1, skipSerial)
		assert.Equal(t, kit.Conflict{Table: "up_devices", Kind: quarryerr.ConstraintUnique, Key: true, Columns: []string{"tenant_id", "id"}, Members: []string{"id"}, Index: 1},
			kit.ConflictOf(t, err, "insert"), "the key is not the target")
		assert.NotContains(t, f.rows(t, "t1"), "n5", "nothing is kept")
	})
}

// createOnConflictMerges: a create with OnConflict(target, MergeExisting())
// writes each row that conflicts into its existing row as a merge patch of
// its members writes it, stamped as an update is (a call's Stamp
// included), and reports it in Updated as the merge left it; a merge that
// changes nothing writes nothing and reports the row in Existing. A member
// no patch writes, the key and a create-only member among them, is held
// to the existing row: one that differs is E2092 naming the row, and
// nothing is kept. MergeMembers limits the merge, and the comparison, to
// the members it names.
func createOnConflictMerges(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openUpserts(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		later := kit.CreateClock.Add(time.Hour)
		mergeKey := quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting())

		res, err := f.devices.Create(ctx, kit.Batch(t, f.devices, `[
			{"id":"d1","name":"renamed","note":null},
			{"id":"n1","name":"new","serial":"S5"},
			{"id":"d2","name":"two","serial":"S2","kind":"k2"}
		]`), t1, mergeKey, quarry.Stamp("updated_at", later))
		require.NoError(t, err)
		assert.Equal(t, upserted{
			Created: []string{"n1"}, Updated: []string{"d1"}, Existing: []string{"d2"},
			Indexes: quarry.CreateIndexes{Created: []int{1}, Updated: []int{0}, Existing: []int{2}},
		}, upsertedOf(res))
		require.Len(t, res.Updated, 1)
		merged := res.Updated[0]
		assert.Equal(t, "renamed", merged.Name)
		assert.Nil(t, merged.Note, "a null clears the member")
		assert.Equal(t, new("k1"), merged.Kind, "a member the row leaves out stays")
		assert.Equal(t, new("S1"), merged.Serial)
		assert.True(t, kit.CreateClock.Equal(merged.CreatedAt), "created at %v", merged.CreatedAt)
		assert.True(t, later.Equal(merged.UpdatedAt), "the call's stamp, not %v", merged.UpdatedAt)
		rows := f.rows(t, "t1")
		assert.Equal(t, merged, rows["d1"], "Create returns the row as stored")
		assert.True(t, kit.CreateClock.Equal(rows["d2"].UpdatedAt), "an unchanged row is not written")
		assert.Equal(t, rows["d2"], res.Existing[0])
		assert.True(t, later.Equal(res.Created[0].UpdatedAt))
		assert.Equal(t, "theirs", f.rows(t, "t2")["d1"].Name, "another tenant's row of the key is untouched")

		_, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"n2","name":"x"},{"id":"d1","name":"x","kind":"other"}]`), t1, mergeKey)
		requireRowCode(t, err, quarryerr.CodeStoredValueDiffers, 1)
		rows = f.rows(t, "t1")
		assert.Equal(t, "renamed", rows["d1"].Name, "nothing is kept")
		assert.NotContains(t, rows, "n2", "nothing is kept, the created row included")

		res, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d1","name":"limited","kind":"other","note":"n"}]`), t1,
			quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting(quarry.MergeMembers("name"))))
		require.NoError(t, err)
		require.Len(t, res.Updated, 1)
		assert.Equal(t, "limited", res.Updated[0].Name)
		assert.Nil(t, res.Updated[0].Note, "a member MergeMembers leaves out is not written")
		assert.Equal(t, new("k1"), res.Updated[0].Kind, "nor compared")

		mergeSerial := quarry.OnConflict(upsertSerial, quarry.MergeExisting())
		_, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"other","serial":"S2","name":"y"}]`), t1, mergeSerial)
		requireRowCode(t, err, quarryerr.CodeStoredValueDiffers, 0)
		res, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d2","serial":"S2","name":"by serial"}]`), t1, mergeSerial)
		require.NoError(t, err)
		assert.Equal(t, []string{"d2"}, upsertedOf(res).Updated, "a row naming the existing row's key merges into it")
		assert.Equal(t, "by serial", f.rows(t, "t1")["d2"].Name)

		server, err := f.devices.Table().ServerCreateMap(map[string]any{"id": "d2", "name": "by the server"})
		require.NoError(t, err)
		res, err = f.devices.Create(ctx, []*quarry.CreateRequest{server}, t1, mergeKey)
		require.NoError(t, err)
		assert.Equal(t, []string{"d2"}, upsertedOf(res).Updated, "the server's create merges as a client's does")
		assert.Equal(t, "by the server", res.Updated[0].Name)
	})
}

// createOnConflictHidesNoRow: an existing row the create's scope does not
// reach, soft-deleted or outside its policy, is not written: the row that
// conflicts with it is the conflict a plain create reports (ErrConflict),
// naming its request, and nothing is kept. Revive brings a soft-deleted
// row back, as a restore does, before the merge writes it, and reports it
// in Updated.
func createOnConflictHidesNoRow(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openUpserts(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		key := []string{"tenant_id", "id"}

		_, err := f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"n1","name":"new"},{"id":"d3","name":"back"}]`), t1,
			quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		requireHiddenConflict(t, err, "", key, []string{"id"}, 1)
		_, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"n1","serial":"S3","name":"new"}]`), t1,
			quarry.OnConflict(upsertSerial, quarry.SkipExisting()))
		requireHiddenConflict(t, err, upsertSerial, []string{"tenant_id", "serial"}, []string{"serial"}, 0)
		rows := f.rows(t, "t1")
		assert.NotContains(t, rows, "n1", "nothing is kept")
		assert.NotNil(t, rows["d3"].DeletedAt, "the deleted row stays deleted")

		kindK1 := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "kind", Operator: filter.OpEq, Value: "k1"},
		}}}
		_, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d2","name":"x"}]`), kindK1,
			quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		requireHiddenConflict(t, err, "", key, []string{"id"}, 0)
		res, err := f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d1","name":"admitted"}]`), kindK1,
			quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		require.NoError(t, err)
		assert.Equal(t, []string{"d1"}, upsertedOf(res).Updated, "a row the policy admits merges")
		assert.Equal(t, "two", f.rows(t, "t1")["d2"].Name)

		revive := quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting(quarry.Revive()))
		res, err = f.devices.Create(ctx, kit.Batch(t, f.devices, `[{"id":"d3","name":"three"},{"id":"d2","name":"two"},{"id":"n2","name":"new"}]`), t1, revive)
		require.NoError(t, err)
		assert.Equal(t, upserted{
			Created: []string{"n2"}, Updated: []string{"d3"}, Existing: []string{"d2"},
			Indexes: quarry.CreateIndexes{Created: []int{2}, Updated: []int{0}, Existing: []int{1}},
		}, upsertedOf(res), "a revived row is updated though its merge changes nothing")
		require.Len(t, res.Updated, 1)
		assert.Nil(t, res.Updated[0].DeletedAt)
		assert.Nil(t, f.rows(t, "t1")["d3"].DeletedAt, "brought back")
	})
}

// tenantKeyedItem is a row of cr_items, whose key the schema holds by id
// alone, keyed by its tenant and id.
type tenantKeyedItem struct {
	ID       string `json:"id"   db:"id"        quarry:"filter,sort"`
	TenantID string `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name"      quarry:"filter,patch"`
}

// createOnConflictRefusesBeforeAnyStatement: OnConflict names the key
// (KeyConflict) or a declared unique constraint, ErrConflictTarget
// otherwise. A tenant-scoped resource's target holds the tenant column, so
// a conflict stays in the tenant (E2103), and no target holds a column the
// server fills (E2104): a generated key's value is unknown before the
// insert. A target the database has no unique constraint over exactly the
// columns of, as a key a narrower constraint holds unique, is E2131: it
// resolves no conflict there.
// Two rows of a batch on one target value are E2097, MergeMembers
// names members of the resource. Each refuses the create before any
// statement.
func createOnConflictRefusesBeforeAnyStatement(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		observed := b.With(kit.Observing(recorder))
		f := openUpserts(t, observed)
		items := openCreates(t, observed)
		generated := kit.BindCreatedItems[kit.CreatedItem](t, items.Provider, []quarry.Option{quarry.GeneratedKeys(), quarry.WithKeyGenerator(countingKeys{})})
		byTenant := quarry.MustNew[tenantKeyedItem](items.Provider, "cr_items", quarry.TenantColumn("tenant_id"), quarry.PrimaryKey("tenant_id", "id"), quarry.ClientKeys())
		require.NoError(t, items.Provider.Check(t.Context()))
		t1 := quarry.Scope{Tenant: "t1"}
		recorder.Take(t)

		for _, tc := range []struct {
			name  string
			run   func() error
			code  quarryerr.Code
			cause error
		}{
			{name: "an undeclared target", cause: quarry.ErrConflictTarget, run: func() error {
				_, err := f.devices.Create(t.Context(), kit.Batch(t, f.devices, `[{"id":"a","name":"a"}]`), t1, quarry.OnConflict("nope", quarry.SkipExisting()))
				return err
			}},
			{name: "a unique constraint without the tenant", code: quarryerr.CodeConflictTargetUnscoped, run: func() error {
				_, err := items.Items.Create(t.Context(), kit.Batch(t, items.Items, `[{"id":"a","name":"a","sku":"s"}]`), t1, quarry.OnConflict(kit.CreatedSKU, quarry.MergeExisting()))
				return err
			}},
			{name: "a key without the tenant", code: quarryerr.CodeConflictTargetUnscoped, run: func() error {
				_, err := items.Items.Create(t.Context(), kit.Batch(t, items.Items, `[{"id":"a","name":"a"}]`), t1, quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
				return err
			}},
			{name: "a generated key", code: quarryerr.CodeConflictTargetFilled, run: func() error {
				_, err := generated.Create(t.Context(), kit.Batch(t, generated, `[{"name":"a"}]`), t1, quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
				return err
			}},
			{name: "a key a narrower constraint holds", code: quarryerr.CodeConflictTargetUnusable, run: func() error {
				_, err := byTenant.Create(t.Context(), kit.Batch(t, byTenant, `[{"id":"a","name":"a"}]`), t1, quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
				return err
			}},
			{name: "two rows of one target value", code: quarryerr.CodeDuplicateBatchRows, run: func() error {
				_, err := f.devices.Create(t.Context(), kit.Batch(t, f.devices, `[{"id":"a","name":"a","serial":"X"},{"id":"b","name":"b","serial":"X"}]`), t1,
					quarry.OnConflict(upsertSerial, quarry.MergeExisting()))
				return err
			}},
			{name: "two rows of one key", code: quarryerr.CodeDuplicateBatchRows, run: func() error {
				_, err := f.devices.Create(t.Context(), kit.Batch(t, f.devices, `[{"id":"d1","name":"a"},{"id":"d1","name":"b"}]`), t1,
					quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
				return err
			}},
			{name: "a merge of no member", cause: errors.New(`MergeMembers: "nope" is no member of the resource`), run: func() error {
				_, err := f.devices.Create(t.Context(), kit.Batch(t, f.devices, `[{"id":"d1","name":"a"}]`), t1,
					quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting(quarry.MergeMembers("name", "nope"))))
				return err
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.run()
				switch {
				case tc.code != "":
					kit.RequireParseCode(t, err, tc.code)
				case errors.Is(tc.cause, quarry.ErrConflictTarget):
					require.ErrorIs(t, err, quarry.ErrConflictTarget)
				default:
					require.ErrorContains(t, err, tc.cause.Error())
				}
				assert.Empty(t, statementStages(recorder.Take(t)), "refused before any statement")
			})
		}
		assert.Equal(t, []string{"d1", "d2", "d3"}, slices.Sorted(maps.Keys(f.rows(t, "t1"))))
	})
}

// statementStages are the stages of stages that ran a statement of the
// write: all but those that acquire a connection or begin, end or mark a
// transaction, which a write in another's transaction does not run.
func statementStages(stages []kit.ObservedStage) []kit.ObservedStage {
	control := []observe.StageName{
		observe.StageAcquire, observe.StageBegin, observe.StageSnapshot, observe.StageCommit, observe.StageRollback,
		observe.StageSavepoint, observe.StageReleaseSavepoint, observe.StageRollbackToSavepoint,
	}
	statements := slices.DeleteFunc(slices.Clone(stages), func(s kit.ObservedStage) bool {
		controls := slices.Contains(control, s.Name)
		return controls
	})
	return statements
}

// stageCounts counts stages by operation and name, as "operation/name".
func stageCounts(stages []kit.ObservedStage) map[string]int {
	counts := map[string]int{}
	for _, s := range statementStages(stages) {
		counts[string(s.Operation)+"/"+string(s.Name)]++
	}
	return counts
}

// createOnConflictResolvesRaces: creates racing to merge rows of the same
// new keys, each naming them in its own order, each succeed: one inserts
// each row and every other merges into it, so the row is created once and
// written by every create. None deadlocks, as every create inserts in the
// target's order and reads the rows that conflicted in key order. On
// PostgreSQL and CockroachDB the creates run at READ COMMITTED.
func createOnConflictResolvesRaces(t *testing.T, engine kit.Engine) {
	readCommitted := kit.SessionParams(kit.Cockroach, map[string]string{"default_transaction_isolation": "read committed"})
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openUpserts(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		const writers = 8
		results := make([]quarry.CreateResult[upsertDevice], writers)
		errs := make([]error, writers)
		var wg sync.WaitGroup
		for i := range writers {
			rows := []string{
				fmt.Sprintf(`{"id":"ra","name":"w%d"}`, i),
				fmt.Sprintf(`{"id":"rb","name":"w%d"}`, i),
				fmt.Sprintf(`{"id":"own%d","name":"w%d"}`, i, i),
			}
			if i%2 == 1 {
				slices.Reverse(rows)
			}
			reqs := kit.Batch(t, f.devices, "["+strings.Join(rows, ",")+"]")
			wg.Go(func() {
				results[i], errs[i] = f.devices.Create(t.Context(), reqs, t1, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
			})
		}
		wg.Wait()
		created := map[string]int{}
		updated := map[string]int{}
		for i := range writers {
			require.NoError(t, errs[i], "writer %d", i)
			for _, row := range results[i].Created {
				created[row.ID]++
			}
			for _, row := range results[i].Updated {
				updated[row.ID]++
			}
			assert.Empty(t, results[i].Existing, "writer %d's names differ from every other's, so each merge changes its row", i)
		}
		for _, id := range []string{"ra", "rb"} {
			assert.Equal(t, 1, created[id], "%s is created once", id)
			assert.Equal(t, writers-1, updated[id], "every other create merges into %s", id)
		}
		rows := f.rows(t, "t1")
		for i := range writers {
			assert.Equal(t, 1, created[fmt.Sprintf("own%d", i)])
			assert.Contains(t, rows, fmt.Sprintf("own%d", i))
		}
		assert.Len(t, rows, 3+2+writers)
	}, readCommitted)
}

// createOnConflictInsertsInTheTargetsOrder: a create with OnConflict
// inserts its rows in the order of their target values, whatever order its
// requests name them in. One that waits on a row another transaction
// inserted and has not committed therefore holds no row of a later value,
// so that transaction goes on to insert one without waiting on it, and
// neither is a deadlock: the create then merges into both rows. On
// PostgreSQL, which reports a deadlock (40P01) rather than running the
// transaction again.
func createOnConflictInsertsInTheTargetsOrder(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openUpserts(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		tx, err := f.p.Begin(ctx)
		require.NoError(t, err)
		in, err := f.devices.In(tx)
		require.NoError(t, err)
		_, err = in.Create(ctx, kit.Batch(t, f.devices, `[{"id":"ra","name":"first"}]`), t1)
		require.NoError(t, err)

		var res quarry.CreateResult[upsertDevice]
		var upsertErr error
		var wg sync.WaitGroup
		reqs := kit.Batch(t, f.devices, `[{"id":"rb","name":"second"},{"id":"ra","name":"second"}]`)
		wg.Go(func() {
			res, upsertErr = f.devices.Create(ctx, reqs, t1, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		})
		require.Eventually(t, func() bool {
			var waiting int
			row := f.db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%up_devices%'`)
			scanErr := row.Scan(&waiting)
			blocked := scanErr == nil && waiting > 0
			return blocked
		}, 10*time.Second, 10*time.Millisecond, "the create waits on the transaction's ra")

		_, err = in.Create(ctx, kit.Batch(t, f.devices, `[{"id":"rb","name":"first"}]`), t1)
		require.NoError(t, err, "the waiting create holds no rb")
		require.NoError(t, tx.Commit(ctx))
		wg.Wait()
		require.NoError(t, upsertErr)
		assert.Equal(t, upserted{Updated: []string{"rb", "ra"}, Indexes: quarry.CreateIndexes{Updated: []int{0, 1}}}, upsertedOf(res))
		rows := f.rows(t, "t1")
		assert.Equal(t, "second", rows["ra"].Name)
		assert.Equal(t, "second", rows["rb"].Name)
	})
}

// createOnConflictTakesAsManyStatements: a create with OnConflict of a
// large batch inserts in as many statements as a plain create of as many
// rows, reads the rows that conflicted in one statement, and merges them
// in as many statements as an update batch that assigns the same columns
// takes.
func createOnConflictTakesAsManyStatements(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		f := openUpserts(t, b.With(kit.Observing(recorder)))
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		const half = 250
		body := func(prefix, name string) string {
			rows := make([]string, half)
			for i := range half {
				rows[i] = fmt.Sprintf(`{"id":"%s%03d","serial":"%s%03d","name":"%s"}`, prefix, i, prefix, i, name)
			}
			joined := strings.Join(rows, ",")
			return joined
		}
		recorder.Take(t)
		plain, err := f.devices.Create(ctx, kit.Batch(t, f.devices, "["+body("p", "plain")+","+body("q", "plain")+"]"), t1)
		require.NoError(t, err)
		require.Nil(t, plain.Indexes, "a create without OnConflict reports no positions")
		plainInserts := stageCounts(recorder.Take(t))["create/insert"]
		require.Positive(t, plainInserts)

		updates := make([]quarry.RowUpdate, half)
		for i := range half {
			parsed, parseErr := f.devices.Table().ParseMergePatch(fmt.Appendf(nil, `{"name":"batched","serial":"p%03d"}`, i))
			require.NoError(t, parseErr)
			updates[i] = quarry.RowUpdate{Key: quarry.Key{"t1", fmt.Sprintf("p%03d", i)}, Patch: parsed}
		}
		_, err = f.devices.UpdateBatch(ctx, updates, t1)
		require.NoError(t, err)
		batchStages := stageCounts(recorder.Take(t))

		res, err := f.devices.Create(ctx, kit.Batch(t, f.devices, "["+body("p", "merged")+","+body("r", "new")+"]"), t1,
			quarry.OnConflict(upsertSerial, quarry.MergeExisting()))
		require.NoError(t, err)
		assert.Len(t, res.Created, half)
		assert.Len(t, res.Updated, half)
		upserts := stageCounts(recorder.Take(t))
		want := maps.Clone(batchStages)
		want["create/insert"] = plainInserts
		want["get/"+string(observe.StagePage)]++
		assert.Equal(t, want, upserts, "the plain create's inserts, one locked read, the update batch's statements")
	})
}

// createOnConflictWritesThePairs: a create with OnConflict on a unique
// constraint writes the pairs of the rows it inserts, none for a row it
// skips, and a merged row's pairs as a replace writes them, by an update
// of the row's own, reporting the row in Updated though only its pairs
// changed. Under DatabaseKeys it tells the rows it inserted by their
// values of the target, and KeyConflict is refused (E2104): the database
// fills the key.
func createOnConflictWritesThePairs(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		key := map[kit.Kind]string{
			kit.SQLite:    "id INTEGER PRIMARY KEY",
			kit.Postgres:  "id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
			kit.Cockroach: "id INT8 PRIMARY KEY DEFAULT unique_rowid()",
		}[b.Engine]
		dbtest.Exec(t, db, "CREATE TABLE up_serials ("+key+", tenant_id TEXT NOT NULL, name TEXT NOT NULL, CONSTRAINT up_serials_name UNIQUE (tenant_id, name))")
		keyOpts := []quarry.ResourceOption{quarry.TenantColumn("tenant_id"), quarry.Unique("up_serials_name", "tenant_id", "name"), quarry.DatabaseKeys()}
		b.Load(t, db, kit.CreatedTagTable(), [][]any{{"red", "t1", nil}, {"blue", "t1", nil}})
		b.Create(t, db, kit.SQLTable{Name: "up_serial_tags", Key: []string{"serial_id", "tag_id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("serial_id").Required(), kit.Column[string]("tag_id").Required(),
		}})
		serialsDef, err := quarry.Define[createdSerial]("up_serials", keyOpts...)
		require.NoError(t, err)
		tags, err := quarry.Define[kit.CreatedTag]("cr_tags", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		require.NoError(t, err)
		model, err := quarry.NewModel(quarry.Related(serialsDef, "tags", quarry.ManyToMany(tags, quarry.Through("up_serial_tags", "serial_id", "tag_id"), quarry.Writable())))
		require.NoError(t, err)
		bound := quarrytest.BindModel(t, model, p)
		serials := quarry.Of(bound, serialsDef)
		require.NoError(t, p.Check(t.Context()))
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		pairs := func(t *testing.T) []string {
			t.Helper()
			names := map[string]string{}
			for _, row := range b.TableRows(t, db, "up_serials", "id", "name") {
				names[kit.ColumnText(t, row[0])] = kit.ColumnText(t, row[1])
			}
			var out []string
			for _, row := range b.TableRows(t, db, "up_serial_tags", "serial_id", "tag_id") {
				out = append(out, names[kit.ColumnText(t, row[0])]+":"+kit.ColumnText(t, row[1]))
			}
			slices.Sort(out)
			return out
		}
		names := func(rows []createdSerial) []string {
			out := quarrytest.ItemIDs(rows, func(s createdSerial) string { return s.Name })
			return out
		}
		// body is rows, each "id:name:tag,tag", as a create body: the id
		// left out, since the database fills it.
		body := func(rows ...string) []*quarry.CreateRequest {
			members := make([]string, len(rows))
			for i, row := range rows {
				parts := strings.Split(row, ":")
				tags := ""
				if parts[2] != "" {
					tags = `,"tags":["` + strings.ReplaceAll(parts[2], ",", `","`) + `"]`
				}
				members[i] = `{"name":"` + parts[1] + `"` + tags + `}`
			}
			reqs := kit.Batch(t, serials, "["+strings.Join(members, ",")+"]")
			return reqs
		}

		_, err = serials.Create(ctx, body("1:a:red"), t1)
		require.NoError(t, err)
		skip := quarry.OnConflict("up_serials_name", quarry.SkipExisting())
		res, err := serials.Create(ctx, body("2:b:blue", "1:a:blue", "3:c:"), t1, skip)
		require.NoError(t, err)
		assert.Equal(t, []string{"b", "c"}, names(res.Created))
		assert.Equal(t, []string{"a"}, names(res.Existing))
		assert.Equal(t, &quarry.CreateIndexes{Created: []int{0, 2}, Existing: []int{1}}, res.Indexes)
		assert.Equal(t, int64(1), res.RelationRows)
		assert.Equal(t, []string{"a:red", "b:blue"}, pairs(t), "the skipped row writes no pair")

		merge := quarry.OnConflict("up_serials_name", quarry.MergeExisting())
		res, err = serials.Create(ctx, body("4:d:red", "1:a:blue", "2:b:blue"), t1, merge)
		require.NoError(t, err)
		assert.Equal(t, []string{"d"}, names(res.Created))
		assert.Equal(t, []string{"a"}, names(res.Updated), "a's pairs changed")
		assert.Equal(t, []string{"b"}, names(res.Existing), "b's merge changes nothing")
		assert.Equal(t, int64(3), res.RelationRows, "d's pair, and a's pair replaced")
		assert.Equal(t, []string{"a:blue", "b:blue", "d:red"}, pairs(t), "the merge replaces the row's pairs")

		keyConflict := quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting())
		_, err = serials.Create(ctx, body("5:e:"), t1, keyConflict)
		kit.RequireParseCode(t, err, quarryerr.CodeConflictTargetFilled)
	})
}
