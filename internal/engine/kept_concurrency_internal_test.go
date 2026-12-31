//go:build unit || concurrency

package engine_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/sqlexec"
)

// keptRowOf is a row of a table of one key of type K in a tenant of type T.
type keptRowOf[K, T any] struct {
	ID        K          `json:"id"         db:"id"`
	TenantID  T          `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch"`
	Quantity  int64      `json:"quantity"   db:"quantity"   quarry:"patch"`
	UpdatedAt *time.Time `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// keptResource is a resource of keptRowOf on a provider for d without a
// database, whose catalog declares the key and the tenant as given, declared
// with opts.
func keptResource[K, T any](t *testing.T, d filtersql.Dialect, keyType, tenantType string, opts ...quarry.ResourceOption) *engine.Core {
	t.Helper()
	cfg := sqlexec.Config{Name: d.Name(), Dialect: d}
	sqlite := filtersql.SQLite()
	if d != sqlite {
		cfg.Catalog = &scriptedReader{read: func(context.Context, int, []string) (core.Catalog, error) {
			catalog := core.Catalog{"kept_rows": {}}
			for name, declared := range map[string]string{
				"id": keyType, "tenant_id": tenantType, "name": "text", "quantity": "bigint",
				"updated_at": "timestamp with time zone", "deleted_at": "timestamp with time zone",
			} {
				catalog["kept_rows"][name] = core.CatalogColumn{Type: declared, Base: declared}
			}
			return catalog, nil
		}}
	}
	provider := newTestProvider(t, cfg)
	all := []quarry.ResourceOption{quarry.ClientKeys(), quarry.DeletedColumn("deleted_at"), quarry.UpdatedAt("updated_at")}
	all = append(all, opts...)
	definition, err := quarry.Define[keptRowOf[K, T]]("kept_rows", all...)
	require.NoError(t, err)
	noon := func() time.Time {
		now := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC)
		return now
	}
	rows, err := definition.Bind(provider, quarry.WithClock(noon))
	require.NoError(t, err)
	require.NoError(t, provider.Check(t.Context()))
	kept := engine.Of(rows.Table()).Core
	return kept
}

// boundCall is what one request's statements bind.
type boundCall struct {
	tenant, key              string
	got, updated, createdRow []any
}

// Requests that meet a resource's first use at once, and those after them, each
// bind their own tenant and key to what it keeps.
func TestKept_IsSharedByConcurrentRequests(t *testing.T) {
	c := keptResource[string, string](t, filtersql.SQLite(), "text", "text", quarry.TenantColumn("tenant_id"))
	r := &engine.Resource{Core: c}
	parsed, err := r.ParseMergePatch([]byte(`{"name":"x"}`))
	require.NoError(t, err)
	rows, err := r.ParseCreateBatch([]byte(`[{"id":"a","name":"x","quantity":1}]`))
	require.NoError(t, err)
	call := func(tenant, key string) (boundCall, error) {
		scope := engine.Scope{Tenant: tenant}
		statement, kept, callErr := engine.KeptGet(c, engine.Key{key}, scope, false)
		if callErr != nil {
			return boundCall{}, callErr
		}
		if !kept {
			composed := errors.New("the get is composed")
			return boundCall{}, composed
		}
		plan, callErr := r.BuildUpdate(parsed, engine.ByKey(engine.Key{key}), scope)
		if callErr != nil {
			return boundCall{}, callErr
		}
		owner, callErr := plan.Owner(nil)
		if callErr != nil {
			return boundCall{}, callErr
		}
		created, callErr := r.BuildCreate(t.Context(), rows, scope)
		if callErr != nil {
			return boundCall{}, callErr
		}
		bound := boundCall{tenant: tenant, key: key, got: statement.Args, updated: owner.Args, createdRow: created.Inserts[0].Args}
		return bound, nil
	}
	const workers, calls = 8, 50
	bound := make([]boundCall, workers*calls)
	errs := make([]error, len(bound))
	start := make(chan struct{})
	var running sync.WaitGroup
	for w := range workers {
		running.Go(func() {
			<-start
			for i := range calls {
				at := w*calls + i
				bound[at], errs[at] = call(fmt.Sprintf("t%d", w), fmt.Sprintf("k%d", at))
			}
		})
	}
	close(start)
	running.Wait()
	for i, b := range bound {
		require.NoError(t, errs[i])
		assert.Equal(t, []any{b.tenant, b.key}, b.got)
		assert.Contains(t, b.updated, any(b.tenant))
		assert.Contains(t, b.updated, any(b.key))
		assert.Contains(t, b.createdRow, any(b.tenant))
	}
	assert.Equal(t, 3, engine.KeptCount(c), "a get, a write's row and an insert")
}
