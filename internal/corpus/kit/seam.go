//go:build integration

package kit

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/quarryplan"
)

// ExecScope is the executor contract's scope: tenant t1.
func ExecScope() quarry.Scope {
	scope := quarry.Scope{Tenant: "t1"}
	return scope
}

// ExecFixture: t1 holds e1 ("one", tagged red), e2 ("two") and a deleted
// e3; t2 holds f1. A junction row may not name the tag "forbidden".
func ExecFixture(timestamp string) []string {
	stmts := []string{
		`CREATE TABLE exec_items (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, version BIGINT NOT NULL DEFAULT 1, deleted_at ` + timestamp + `)`,
		`CREATE TABLE exec_tags (item_id TEXT NOT NULL, tag_id TEXT NOT NULL CHECK (tag_id <> 'forbidden'), tenant_id TEXT NOT NULL, PRIMARY KEY (item_id, tag_id, tenant_id))`,
		`INSERT INTO exec_items (id, tenant_id, name, deleted_at) VALUES ('e1','t1','one',NULL), ('e2','t1','two',NULL), ('e3','t1','gone','2026-01-01T00:00:00Z'), ('f1','t2','other',NULL)`,
		`INSERT INTO exec_tags VALUES ('e1','red','t1')`,
	}
	return stmts
}

// OpenExec opens a fresh database of b holding ExecFixture, and the
// contract's resource on its provider.
func OpenExec(t *testing.T, b SQLBackend) (*quarry.Resource[quarrytest.ExecItem], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	dbtest.Exec(t, db, ExecFixture(b.ColumnType(core.TypeInfo{Type: core.FieldTypeTimestamp}))...)
	r := quarrytest.ExecItems(p)
	require.NoError(t, p.Check(t.Context()), "the contract's resource agrees with the catalog")
	return r, db
}

// An application that runs a write's plan itself (quarryplan.Update,
// quarryplan.Replace, quarryplan.Delete) runs its first statement, Current
// or Lock, then the rest for the keys of the rows that statement locked
// (UpdatePlan.Owner). These run plans so, on the database a SQL provider
// runs on, through the row contract (RowScanner, KeyScanner).

// LockTargets runs plan's first statement in tx: Current's rows, scanned
// through r's RowScanner, and the keys of the rows the statement locked,
// Current's or Lock's (KeyScanner). A plan with neither locks nothing.
func LockTargets[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], plan *quarryplan.UpdatePlan) ([]T, []quarry.Key, error) {
	if plan.Current != nil {
		current, err := QueryRows(ctx, tx, r, *plan.Current)
		if err != nil {
			return nil, nil, err
		}
		locked, err := RowKeys(r, current)
		return current, locked, err
	}
	if plan.Lock != nil {
		locked, err := queryKeys(ctx, tx, r, *plan.Lock)
		return nil, locked, err
	}
	return nil, nil, nil
}

// QueryRows runs stmt in tx and scans its rows, of the resource's
// Columns, through r's RowScanner.
func QueryRows[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], stmt quarryplan.Statement) ([]T, error) {
	scanner, err := quarryplan.NewRowScanner(r)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		var item T
		item, err = scanner.Scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	err = rows.Err()
	if err != nil {
		return nil, err
	}
	return out, nil
}

// queryKeys runs stmt, a plan's Lock, in tx and scans its rows, the key
// columns alone, through r's KeyScanner.
func queryKeys[T any](ctx context.Context, tx *sql.Tx, r *quarry.Resource[T], stmt quarryplan.Statement) ([]quarry.Key, error) {
	scanner, err := quarryplan.NewKeyScanner(r)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []quarry.Key
	for rows.Next() {
		var key quarry.Key
		key, err = scanner.Scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// PlanOwnerRows runs plan, an update's, on db in one transaction it
// commits: the first statement, then Owner for the rows it locked. It
// returns Owner's rows, none when the first statement locked none.
func PlanOwnerRows[T any](t testing.TB, db *sql.DB, r *quarry.Resource[T], plan *quarryplan.UpdatePlan) []T {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, locked, err := LockTargets(ctx, tx, r, plan)
	require.NoError(t, errors.Join(err, rollbackOn(err, tx)))
	owner, err := plan.Owner(locked)
	require.NoError(t, errors.Join(err, rollbackOn(err, tx)))
	var rows []T
	if owner != nil {
		rows, err = QueryRows(ctx, tx, r, *owner)
		require.NoError(t, errors.Join(err, rollbackOn(err, tx)), owner.SQL)
	}
	require.NoError(t, tx.Commit())
	return rows
}

// rollbackOn rolls tx back when err is set, returning what the rollback
// returned; nothing otherwise.
func rollbackOn(err error, tx *sql.Tx) error {
	if err == nil {
		return nil
	}
	rollbackErr := tx.Rollback()
	return rollbackErr
}

// UnlockedOwner is Owner of plan, a plan with no first statement (one
// key's unguarded update): the statement as quarryplan.Update compiled it.
func UnlockedOwner(t testing.TB, plan *quarryplan.UpdatePlan) quarryplan.Statement {
	t.Helper()
	require.Nil(t, plan.Current, "a plan with no first statement")
	require.Nil(t, plan.Lock, "a plan with no first statement")
	owner, err := plan.Owner(nil)
	require.NoError(t, err)
	require.NotNil(t, owner)
	return *owner
}

// Seam is a provider a case opened (SQLBackend.OpenSeam), with the database
// under it: a case of a request no resource sends yet runs it through Exec,
// the database's writer, or in a transaction Database begins, against the
// descriptor the engine built for a resource bound to Provider
// (Descriptor), as a resource would.
type Seam struct {
	Provider *quarry.Provider
	DB       *sql.DB
	Database *sqlexec.Database
	Exec     sqlexec.Executor
	declared *declarations
	// catalog is the provider's catalog reader, nil for one that reads
	// none, and reads what it found, by table (read).
	catalog backend.CatalogReader
	readsMu sync.Mutex
	reads   map[string]backend.CatalogRead
}

// newSeam is the provider cfg describes, which hands every descriptor the
// engine builds to the seam (sqlexec.Config.OnBind), the database
// its requests run on, opened from cfg as the provider opens its own, and
// the handle db on it.
func newSeam(t testing.TB, cfg sqlexec.Config, db *sql.DB) *Seam {
	t.Helper()
	declared := &declarations{resources: map[string]*backend.Resource{}}
	cfg.OnBind = declared.keep
	provider, err := engine.NewProvider(cfg)
	require.NoError(t, err)
	under := sqlexec.Open(cfg)
	s := &Seam{Provider: (*quarry.Provider)(provider), DB: db, Database: under, Exec: under.Writer(), declared: declared, catalog: under.Catalog(), reads: map[string]backend.CatalogRead{}}
	return s
}

// Constraints are the constraints of table, which a write request a case
// builds carries as the engine's requests carry them
// (backend.UpdateRequest.Constraints): read through the provider's catalog
// reader on the first call for table, and none for a provider that reads no
// catalog.
func (s *Seam) Constraints(t testing.TB, table string) backend.Constraints {
	t.Helper()
	if s.catalog == nil {
		return backend.Constraints{}
	}
	found := s.read(t, table)
	columns, key := found.Constraints[table].Named()
	held := backend.Constraints{Key: key, Columns: map[string]map[string][]string{table: columns}}
	return held
}

// Catalog is what the database's catalog declares of table's columns, which
// types a write request a case hands the executor itself as the engine types
// its own (backend.InsertRequest.Catalog): read as Constraints is.
func (s *Seam) Catalog(t testing.TB, table string) core.Catalog {
	t.Helper()
	found := s.read(t, table)
	return found.Columns
}

// read is the provider's catalog read of table, its zero for a provider that
// reads none.
func (s *Seam) read(t testing.TB, table string) backend.CatalogRead {
	t.Helper()
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	found, read := s.reads[table]
	if read || s.catalog == nil {
		return found
	}
	found, err := s.catalog.ReadCatalog(t.Context(), table, []string{table})
	require.NoError(t, err)
	s.reads[table] = found
	return found
}

// Descriptor is the descriptor of the resource last declared on table: a
// resource bound to the seam's provider, or the one a relation it gained
// declared again.
func (s *Seam) Descriptor(t testing.TB, table string) *backend.Resource {
	t.Helper()
	desc := s.declared.of(table)
	require.NotNil(t, desc, "no resource declared %s", table)
	return desc
}

// declarations are the descriptors the engine declared, by table:
// the latest of each.
type declarations struct {
	mu        sync.Mutex
	resources map[string]*backend.Resource
}

func (d *declarations) keep(res *backend.Resource) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resources[res.Table] = res
}

func (d *declarations) of(table string) *backend.Resource {
	d.mu.Lock()
	defer d.mu.Unlock()
	res := d.resources[table]
	return res
}
