//go:build unit

package engine_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/observe"
)

type existsRow struct {
	Region   string `json:"region"    db:"region"    quarry:"filter,sort"`
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter"`
	Notes    string `json:"notes"     db:"notes"`
}

// An existence check reads the row of its key alone, of the key's
// columns: the statement a SQL provider runs selects nothing else, under
// the floor a get's does, and counts nothing.
func TestExists_SelectsTheKeysColumnsAlone(t *testing.T) {
	p := newTestProvider(t, sqlexec.Config{Name: "sqlite", Dialect: filtersql.SQLite()})
	rows, err := quarry.New[existsRow](p, "exists_rows", quarry.PrimaryKey("region", "id"), quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	list, target, err := engine.ComposeExists(engine.Of(rows.Table()).Core, quarry.Key{"eu", "a"}, engine.Scope{Tenant: "t1"})
	require.NoError(t, err)
	assert.Equal(t, observe.OperationExists, list.Operation())
	assert.Equal(t, []string{"region", "id"}, list.Columns)
	assert.Equal(t, []quarry.Key{{"eu", "a"}}, target.Keys)
	assert.False(t, list.Lock)

	compiled, err := sqlplan.CompileList(engine.DialectOf(engine.Of(rows.Table()).Core), list)
	require.NoError(t, err)
	assert.Regexp(t, `^SELECT "exists_rows"\."region", "exists_rows"\."id" FROM "exists_rows" WHERE \("exists_rows"\."tenant_id" = `, compiled.Page.SQL)
	assert.Nil(t, compiled.Count)
	assert.Nil(t, compiled.Facets)
}
