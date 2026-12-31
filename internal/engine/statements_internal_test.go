//go:build unit

package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/quarryplan"
)

// statementsPath holds the statements TestStatements_AreThePinnedOnes builds,
// which its -update rewrites.
const statementsPath = "testdata/statements.json"

// stockLine is a row keyed by a text and an integer, with a column of each
// kind a statement binds in a form of its own.
type stockLine struct {
	Warehouse string         `json:"warehouse"  db:"warehouse"  quarry:"filter,sort"`
	Number    int64          `json:"number"     db:"number"     quarry:"filter,sort"`
	TenantID  string         `json:"tenant_id"  db:"tenant_id"`
	Name      string         `json:"name"       db:"name"       quarry:"filter,sort,patch"`
	Note      *string        `json:"note"       db:"note"       quarry:"filter,patch"`
	Quantity  int64          `json:"quantity"   db:"quantity"   quarry:"filter,sort,patch"`
	Spec      map[string]any `json:"spec"       db:"spec"       quarry:"patch"`
	Version   int64          `json:"version"    db:"version"`
	CreatedAt time.Time      `json:"created_at" db:"created_at" quarry:"sort"`
	UpdatedAt *time.Time     `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time     `json:"deleted_at" db:"deleted_at"`
}

// stockCatalog is what a database holding stock_lines declares of it.
func stockCatalog() core.Catalog {
	column := func(name string) core.CatalogColumn {
		declared := core.CatalogColumn{Type: name, Base: name}
		return declared
	}
	catalog := core.Catalog{"stock_lines": {
		"warehouse": column("text"), "number": column("bigint"), "tenant_id": column("text"),
		"name": column("text"), "note": column("text"), "quantity": column("bigint"), "spec": column("jsonb"),
		"version": column("bigint"), "created_at": column("timestamp with time zone"),
		"updated_at": column("timestamp with time zone"), "deleted_at": column("timestamp with time zone"),
	}}
	return catalog
}

// stockLines are the stock lines on a provider for d that has no database,
// typed by stockCatalog where d's reads one.
func stockLines(t *testing.T, d filtersql.Dialect) *quarry.Resource[stockLine] {
	t.Helper()
	cfg := sqlexec.Config{Name: d.Name(), Dialect: d}
	sqlite := filtersql.SQLite()
	if d != sqlite {
		cfg.Catalog = &scriptedReader{read: func(context.Context, int, []string) (core.Catalog, error) {
			catalog := stockCatalog()
			return catalog, nil
		}}
	}
	provider := newTestProvider(t, cfg)
	noon := func() time.Time {
		now := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC)
		return now
	}
	definition, err := quarry.Define[stockLine]("stock_lines",
		quarry.PrimaryKey("warehouse", "number"), quarry.ClientKeys(), quarry.TenantColumn("tenant_id"),
		quarry.DeletedColumn("deleted_at"), quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
		quarry.VersionColumn("version"), quarry.ColumnType("spec", core.SQLJSONB))
	require.NoError(t, err)
	lines, err := definition.Bind(provider, quarry.WithClock(noon))
	require.NoError(t, err)
	require.NoError(t, provider.Check(t.Context()))
	return lines
}

// statementDialects are the dialects quarry compiles for, by name.
func statementDialects() []filtersql.Dialect {
	dialects := []filtersql.Dialect{filtersql.SQLite(), filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.Cockroach(filtersql.CockroachConfig{})}
	return dialects
}

// pinnedStatement is a statement as the file holds it, each argument with its
// type.
type pinnedStatement struct {
	SQL  string   `json:"sql"`
	Args []string `json:"args"`
}

func pinned(statements ...*quarryplan.Statement) []pinnedStatement {
	var out []pinnedStatement
	for _, st := range statements {
		if st == nil {
			continue
		}
		p := pinnedStatement{SQL: st.SQL, Args: make([]string, len(st.Args))}
		for i, arg := range st.Args {
			p.Args[i] = fmt.Sprintf("%T %v", arg, arg)
		}
		out = append(out, p)
	}
	return out
}

// stockStatements are what a get, a list, a create and an update of lines
// compile to under scope, by request.
func stockStatements(t *testing.T, lines *quarry.Resource[stockLine], scope quarry.Scope) map[string][]pinnedStatement {
	t.Helper()
	table := lines.Table()
	key := quarry.Key{"north", int64(7)}
	out := map[string][]pinnedStatement{}

	get := func(name string, scope quarry.Scope, keys []quarry.Key, opts ...quarry.GetOption) {
		plan, err := quarryplan.Get(table, nil, keys, scope, opts...)
		require.NoError(t, err, name)
		out[name] = pinned(plan.Rows)
	}
	get("get", scope, []quarry.Key{key})
	get("get for update", scope, []quarry.Key{key}, quarry.ForUpdate())
	get("get two", scope, []quarry.Key{key, {"south", int64(8)}})
	deleted := scope
	deleted.IncludeDeleted = true
	get("get, deleted rows included", deleted, []quarry.Key{key})

	for name, total := range map[string][]string{"list": nil, "list, counted": {"exact"}} {
		request, listErr := table.ParseList(url.Values{"filter": {`{"name":{"$contains":"bolt"},"quantity":{"$gt":3}}`}, "sort": {"-created_at"}, "include_total": total})
		require.NoError(t, listErr, name)
		list, listErr := quarryplan.List(table, request, scope)
		require.NoError(t, listErr, name)
		out[name] = pinned(&list.Page, list.Count)
	}

	rows, err := table.ParseCreateBatch([]byte(`[{"warehouse":"north","number":7,"name":"bolt","quantity":1,"spec":{"size":9007199254740993}},{"warehouse":"south","number":8,"name":"nut","quantity":2,"spec":null}]`))
	require.NoError(t, err)
	for name, count := range map[string]int{"create": 1, "create two": 2} {
		created, createErr := quarryplan.Create(t.Context(), table, rows[:count], scope)
		require.NoError(t, createErr, name)
		for _, insert := range created.Inserts {
			out[name] = append(out[name], pinned(&insert.Statement)...)
		}
		reread, createErr := created.Reread([]quarry.Key{key})
		require.NoError(t, createErr, name)
		out[name] = append(out[name], pinned(reread)...)
	}

	update := func(name, body string, target quarry.Target, opts ...quarry.UpdateOption) {
		parsed, updateErr := table.ParseMergePatch([]byte(body))
		require.NoError(t, updateErr, name)
		plan, updateErr := quarryplan.Update(table, parsed, target, scope, opts...)
		require.NoError(t, updateErr, name)
		var locked []quarry.Key
		if plan.Current != nil || plan.Lock != nil {
			locked = []quarry.Key{key}
		}
		owner, updateErr := plan.Owner(locked)
		require.NoError(t, updateErr, name)
		out[name] = pinned(plan.Current, plan.Lock, owner)
	}
	byName, err := table.ParseFilter(`{"name":"bolt"}`)
	require.NoError(t, err)
	update("update", `{"name":"washer"}`, quarry.ByKey(key))
	update("update of several members", `{"name":"washer","note":null,"quantity":12,"spec":{"size":2}}`, quarry.ByKey(key))
	update("update, unchanged rows skipped", `{"name":"washer"}`, quarry.ByKey(key), quarry.SkipUnchanged())
	update("update of two", `{"name":"washer"}`, quarry.ByKeys(key, quarry.Key{"south", int64(8)}))
	update("update by filter", `{"name":"washer"}`, quarry.ByFilter(byName))
	return out
}

// The statements a get, a list, a create and an update compile to are part of
// what a database plans and an application reads through quarryplan, so a
// change to one is made on purpose: with -update, and with the file's
// difference reviewed.
//
//	go test -tags=unit -run TestStatements_AreThePinnedOnes ./internal/engine/ -update
func TestStatements_AreThePinnedOnes(t *testing.T) {
	policy := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Field: "quantity", Operator: filter.OpGte, Value: 1}}}
	got := map[string]map[string]map[string][]pinnedStatement{}
	for _, d := range statementDialects() {
		lines := stockLines(t, d)
		got[d.Name()] = map[string]map[string][]pinnedStatement{
			"tenant":            stockStatements(t, lines, quarry.Scope{Tenant: "acme"}),
			"tenant and policy": stockStatements(t, lines, quarry.Scope{Tenant: "acme", Policy: policy}),
		}
	}
	if *updateRecorded {
		rendered, err := json.MarshalIndent(got, "", "  ")
		require.NoError(t, err)
		rendered = append(rendered, '\n')
		require.NoError(t, os.WriteFile(statementsPath, rendered, 0o644))
	}
	held, err := os.ReadFile(statementsPath)
	require.NoError(t, err)
	var want map[string]map[string]map[string][]pinnedStatement
	require.NoError(t, json.Unmarshal(held, &want))
	assert.Equal(t, want, got)
}
