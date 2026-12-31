//go:build unit

package engine_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"
	"uuid"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/sqlexec"
)

// keptCase is a kind of key and tenant, the values of each its columns take,
// and whether a statement over them is kept.
type keptCase struct {
	name    string
	open    func(t *testing.T, d filtersql.Dialect) *engine.Core
	keys    []quarry.Key
	tenants []string
	kept    bool
}

// single is the one-column key of each of values.
func single(values ...any) []quarry.Key {
	keys := make([]quarry.Key, len(values))
	for i, value := range values {
		keys[i] = quarry.Key{value}
	}
	return keys
}

func keptCases() []keptCase {
	texts := single("a", "", " ", "It's 50%_\\", "?1", "$1", "Stand-in É 1 ", "É", "0190a5f0-0000-7000-8000-000000000001", "84")
	cases := []keptCase{
		{"text in a tenant of text", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[string, string](t, d, "text", "text", quarry.TenantColumn("tenant_id"))
			return c
		}, texts, []string{"acme", "Stand-in É 0 ", "Stand-in É 1 ", "$2"}, true},
		{"an integer in a tenant of an integer", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[int64, int64](t, d, "bigint", "bigint", quarry.TenantColumn("tenant_id"))
			return c
		}, single(int64(0), int64(-1), int64(83), int64(84), int64(1<<63-1)), []string{"0", "83", "84", "-9"}, true},
		{"an unsigned integer in a tenant of text", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[uint64, string](t, d, "bigint", "text", quarry.TenantColumn("tenant_id"))
			return c
		}, single(uint64(0), uint64(84), uint64(1<<63-1)), []string{"acme"}, true},
		{"a UUID in a tenant of a UUID", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[uuid.UUID, uuid.UUID](t, d, "uuid", "uuid", quarry.TenantColumn("tenant_id"))
			return c
		}, single("0190A5F0-0000-7000-8000-000000000001", uuid.UUID{1, 2, 3}), []string{"0190a5f0-0000-7000-8000-000000000000", "0190A5F0-0000-7000-8000-000000000001"}, true},
		{"a small integer in a tenant of text", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[int8, string](t, d, "smallint", "text", quarry.TenantColumn("tenant_id"))
			return c
		}, single(int8(0), int8(-128), int8(127), int64(84)), []string{"acme", "84"}, true},
		{"text in no tenant", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[string, string](t, d, "text", "text")
			return c
		}, texts, []string{""}, true},
		{"text of every tenant's", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[string, string](t, d, "text", "text", quarry.Global())
			return c
		}, texts, []string{"", "acme"}, true},
		{"text and an integer in a tenant of text", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			lines := stockLines(t, d)
			c := engine.Of(lines.Table()).Core
			return c
		}, []quarry.Key{{"north", int64(7)}, {"84", int64(84)}, {"Stand-in É 1 ", int64(85)}, {"?2", int64(-1)}}, []string{"acme", "84"}, true},
		{"a time in a tenant of text", func(t *testing.T, d filtersql.Dialect) *engine.Core {
			c := keptResource[time.Time, string](t, d, "timestamp with time zone", "text", quarry.TenantColumn("tenant_id"))
			return c
		}, single(time.Date(2026, time.March, 4, 5, 6, 7, 8000, time.UTC)), []string{"acme"}, false},
	}
	return cases
}

// A statement a resource keeps is the one it would compose for the call: the
// same text and the same arguments for a get, an update, a soft delete, a
// restore and a create, whatever the key and the tenant hold, the stand-ins it
// was compiled for and a placeholder's text among them.
func TestKept_IsWhatEachCallComposes(t *testing.T) {
	for _, tt := range keptCases() {
		for _, d := range statementDialects() {
			t.Run(tt.name+", "+d.Name(), func(t *testing.T) {
				keeping := tt.open(t, d)
				composing := engine.Composing(keeping)
				for _, key := range tt.keys {
					for _, tenant := range tt.tenants {
						scope := engine.Scope{Tenant: tenant}
						label := fmt.Sprintf("%#v of %q", key, tenant)
						sameGets(t, keeping, composing, key, scope, tt.kept, label)
						sameWrites(t, keeping, composing, key, scope, tt.kept, label)
					}
				}
			})
		}
	}
}

// sameGets compares keeping's get of key under scope, of each shape, with
// composing's.
func sameGets(t *testing.T, keeping, composing *engine.Core, key quarry.Key, scope engine.Scope, kept bool, label string) {
	t.Helper()
	for _, deleted := range []bool{false, true} {
		for _, lock := range []bool{false, true} {
			scope.IncludeDeleted = deleted
			got, isKept, err := engine.KeptGet(keeping, key, scope, lock)
			require.NoError(t, err, label)
			require.Equal(t, kept, isKept, label)
			if !isKept {
				continue
			}
			var opts []engine.GetOption
			if lock {
				opts = append(opts, engine.ForUpdate())
			}
			want, err := (&engine.Resource{Core: composing}).BuildGet(nil, []engine.Key{key}, scope, opts...)
			require.NoError(t, err, label)
			assert.Equal(t, want.Rows.SQL, got.SQL, label)
			assert.Equal(t, want.Rows.Args, got.Args, label)
		}
	}
}

// sameWrites compares what keeping's writes of the row of key compile to under
// scope with composing's.
func sameWrites(t *testing.T, keeping, composing *engine.Core, key quarry.Key, scope engine.Scope, kept bool, label string) {
	t.Helper()
	isKept, err := engine.KeptRow(keeping, key, scope)
	require.NoError(t, err, label)
	require.Equal(t, kept, isKept, label)
	bodies := []string{`{"name":"x"}`, `{"name":"x","quantity":3}`, `{}`}
	optionSets := [][]engine.UpdateOption{nil, {engine.SkipUnchanged()}}
	build := func(c *engine.Core) []any {
		r := &engine.Resource{Core: c}
		var out []any
		for _, body := range bodies {
			for _, opts := range optionSets {
				parsed, buildErr := r.ParseMergePatch([]byte(body))
				require.NoError(t, buildErr, label)
				plan, buildErr := r.BuildUpdate(parsed, engine.ByKey(key), scope, opts...)
				require.NoError(t, buildErr, label)
				out = append(out, plannedUpdate(t, plan, key))
			}
		}
		deleted, buildErr := r.BuildDelete(engine.ByKey(key), scope)
		require.NoError(t, buildErr, label)
		restored, buildErr := r.BuildRestore(engine.ByKey(key), scope)
		require.NoError(t, buildErr, label)
		out = append(out, plannedUpdate(t, deleted.Soft, key), plannedUpdate(t, restored, key))
		return out
	}
	assert.Equal(t, build(composing), build(keeping), label)
}

// plannedUpdate is every statement plan runs before its relations.
func plannedUpdate(t *testing.T, plan *engine.UpdatePlan, key quarry.Key) []*engine.Statement {
	t.Helper()
	var locked []engine.Key
	if plan.Current != nil || plan.Lock != nil {
		locked = []engine.Key{key}
	}
	owner, err := plan.Owner(locked)
	require.NoError(t, err)
	statements := []*engine.Statement{plan.Current, plan.Lock, owner}
	return statements
}

// A key or a tenant its column cannot hold is refused as composing the call
// refuses it, not bound to the kept statement.
func TestKept_RefusesWhatEachCallRefuses(t *testing.T) {
	for _, d := range statementDialects() {
		text := keptResource[string, string](t, d, "text", "text", quarry.TenantColumn("tenant_id"))
		small := keptResource[int8, int64](t, d, "smallint", "bigint", quarry.TenantColumn("tenant_id"))
		for _, tt := range []struct {
			name   string
			c      *engine.Core
			key    any
			tenant string
		}{
			{"a key of NUL", text, "a\x00", "acme"},
			{"a key of no encoding", text, "\xff", "acme"},
			{"a key past its column", small, int64(128), "1"},
			{"a key of another type", small, "84", "1"},
			{"a tenant of no integer", small, int64(1), "acme"},
			{"no tenant", text, "a", ""},
		} {
			t.Run(tt.name+", "+d.Name(), func(t *testing.T) {
				key, scope := engine.Key{tt.key}, engine.Scope{Tenant: tt.tenant}
				_, want := (&engine.Resource{Core: engine.Composing(tt.c)}).BuildGet(nil, []engine.Key{key}, scope)
				require.Error(t, want)
				_, _, err := engine.KeptGet(tt.c, key, scope, false)
				require.EqualError(t, err, want.Error())
			})
		}
	}
}

// A create's insert is the one the resource would compile for the call, for
// one row or several, with a column stamped by the call's own value, by its
// own expression, or by neither.
func TestKept_InsertIsWhatEachCallCompiles(t *testing.T) {
	for _, d := range statementDialects() {
		t.Run(d.Name(), func(t *testing.T) {
			keeping := keptResource[string, string](t, d, "text", "text", quarry.TenantColumn("tenant_id"))
			build := func(c *engine.Core) [][]engine.CreateChunk {
				r := &engine.Resource{Core: c}
				rows, err := r.ParseCreateBatch([]byte(`[{"id":"a","name":"x","quantity":1},{"id":"?1","name":"$1","quantity":2},{"id":"c","name":"","quantity":3}]`))
				require.NoError(t, err)
				stamped := time.Date(2025, time.May, 6, 7, 8, 9, 0, time.UTC)
				var out [][]engine.CreateChunk
				for _, count := range []int{1, 3, 1} {
					for _, opts := range [][]engine.CreateOption{nil, {engine.Stamp("updated_at", stamped)}, {engine.StampSQL("updated_at", "CURRENT_TIMESTAMP")}} {
						plan, err := r.BuildCreate(t.Context(), rows[:count], engine.Scope{Tenant: "acme"}, opts...)
						require.NoError(t, err)
						out = append(out, plan.Inserts)
					}
				}
				return out
			}
			assert.Equal(t, build(engine.Composing(keeping)), build(keeping))
			assert.Equal(t, 1, engine.KeptCount(keeping), "the insert of every column alone is kept")
		})
	}
}

// What a request chooses adds nothing to what a resource keeps: its members,
// options, filters, policies and values are compiled on each call, however
// many it sends.
func TestKept_IsBoundedWhateverRequestsAsk(t *testing.T) {
	for _, d := range statementDialects() {
		t.Run(d.Name(), func(t *testing.T) {
			c := keptResource[string, string](t, d, "text", "text", quarry.Global())
			r := &engine.Resource{Core: c}
			bodies := []string{`{"name":"x"}`, `{"quantity":1}`, `{"name":"x","quantity":1}`, `{}`}
			for i := range 200 {
				key := engine.Key{fmt.Sprintf("k%d", i)}
				scope := engine.Scope{}
				if i%2 == 0 {
					scope.Tenant = fmt.Sprintf("t%d", i)
				}
				if i%3 == 0 {
					scope.Policy = &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Field: "name", Operator: filter.OpEq, Value: fmt.Sprint(i)}}}
				}
				read := scope
				read.IncludeDeleted = i%4 >= 2
				for _, lock := range []bool{false, true} {
					_, _, err := engine.KeptGet(c, key, read, lock)
					require.NoError(t, err)
				}
				parsed, err := r.ParseMergePatch([]byte(bodies[i%len(bodies)]))
				require.NoError(t, err)
				_, err = r.BuildUpdate(parsed, engine.ByKey(key), scope, engine.StampSQL("updated_at", fmt.Sprintf("%d", i)))
				require.NoError(t, err)
				_, err = r.BuildRestore(engine.ByKey(key), scope)
				require.NoError(t, err)
				rows, err := r.ParseCreateBatch([]byte(`[{"id":"a","name":"x","quantity":1}]`))
				require.NoError(t, err)
				for _, opts := range [][]engine.CreateOption{nil, {engine.StampSQL("updated_at", fmt.Sprintf("%d", i))}} {
					_, err = r.BuildCreate(t.Context(), rows, scope, opts...)
					require.NoError(t, err)
				}
			}
			assert.Equal(t, engine.KeptMost, engine.KeptCount(c), "each form a resource has is kept once")
		})
	}
}

// A statement typed by a read of the catalog is compiled again once another
// read says a column is something else: CockroachDB's casts a value it
// compares with a domain over citext.
func TestKept_FollowsTheCatalog(t *testing.T) {
	declared := core.CatalogColumn{Type: "text", Base: "text"}
	reader := &scriptedReader{read: func(context.Context, int, []string) (core.Catalog, error) {
		catalog := core.Catalog{"kept_rows": {}}
		for _, name := range []string{"id", "tenant_id", "name"} {
			catalog["kept_rows"][name] = declared
		}
		for _, name := range []string{"updated_at", "deleted_at"} {
			catalog["kept_rows"][name] = core.CatalogColumn{Type: "timestamp with time zone", Base: "timestamp with time zone"}
		}
		catalog["kept_rows"]["quantity"] = core.CatalogColumn{Type: "bigint", Base: "bigint"}
		return catalog, nil
	}}
	provider := newTestProvider(t, sqlexec.Config{Name: "cockroachdb", Dialect: filtersql.Cockroach(filtersql.CockroachConfig{}), Catalog: reader})
	bind := func() *engine.Core {
		rows, err := quarry.New[keptRowOf[string, string]](provider, "kept_rows", quarry.ClientKeys(), quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		require.NoError(t, err)
		require.NoError(t, provider.Check(t.Context()))
		c := engine.Of(rows.Table()).Core
		return c
	}
	key, scope := engine.Key{"a"}, engine.Scope{Tenant: "acme"}
	first := bind()
	before, kept, err := engine.KeptGet(first, key, scope, false)
	require.NoError(t, err)
	require.True(t, kept)
	declared = core.CatalogColumn{Type: "handle", Domain: true, Base: "citext"}
	bind()
	after, kept, err := engine.KeptGet(first, key, scope, false)
	require.NoError(t, err)
	require.True(t, kept)
	want, err := (&engine.Resource{Core: engine.Composing(first)}).BuildGet(nil, []engine.Key{key}, scope)
	require.NoError(t, err)
	assert.Equal(t, want.Rows.SQL, after.SQL)
	assert.NotEqual(t, before.SQL, after.SQL, "the column's type is in the statement")
}

// A resource's view of a transaction shares what it keeps, and one with paths
// of its own, whose schema is another, keeps none.
func TestKept_BelongsToTheResource(t *testing.T) {
	c := keptResource[string, string](t, filtersql.SQLite(), "text", "text", quarry.TenantColumn("tenant_id"))
	view, err := c.WithPaths(nil)
	require.NoError(t, err)
	_, kept, err := engine.KeptGet(view, engine.Key{"a"}, engine.Scope{Tenant: "acme"}, false)
	require.NoError(t, err)
	assert.False(t, kept)
	assert.Zero(t, engine.KeptCount(c))
}

// A resource that was bound, used and dropped leaves nothing behind: what it
// kept is its own.
func TestKept_EndsWithItsResource(t *testing.T) {
	provider := compiling(t, filtersql.SQLite())
	definition, err := quarry.Define[keptRowOf[string, string]]("kept_rows", quarry.ClientKeys(), quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	require.NoError(t, err)
	use := func() weak.Pointer[engine.Core] {
		rows, bindErr := definition.Bind(provider)
		require.NoError(t, bindErr)
		c := engine.Of(rows.Table()).Core
		_, kept, getErr := engine.KeptGet(c, engine.Key{"a"}, engine.Scope{Tenant: "acme"}, false)
		require.NoError(t, getErr)
		require.True(t, kept)
		dropped := weak.Make(c)
		return dropped
	}
	dropped := use()
	collected := false
	for range 5 {
		runtime.GC()
		collected = dropped.Value() == nil
		if collected {
			break
		}
	}
	assert.True(t, collected, "nothing outside the resource holds what it kept")
	runtime.KeepAlive(provider)
	runtime.KeepAlive(definition)
}
