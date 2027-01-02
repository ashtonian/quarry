//go:build integration

package quarrypgx_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// The statement that reads a page with its includes leaves PostgreSQL free to
// read the page in parallel, as it may the page alone: it calls nothing unsafe
// there, which would keep the whole statement to one process.
func TestList_PageWithIncludesReadsInParallel(t *testing.T) {
	c := newCatalog(t)
	ctx := testContext(t)
	traced := &statements{}
	products := newProducts(provider(t, ctx, c.open(t, ctx, pgx.QueryExecModeCacheStatement, func(cfg *pgxpool.Config) {
		cfg.ConnConfig.Tracer = traced
	})))
	_, err := products.List(ctx, listRequest(t, products, `sort=-price&include=labels`), c.scopeA)
	require.NoError(t, err)
	sent := traced.taken()
	require.NotEmpty(t, sent)
	page := sent[len(sent)-1]
	require.Contains(t, page, "product_labels")

	conn, err := c.pool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	for _, setting := range []string{"parallel_setup_cost", "parallel_tuple_cost", "min_parallel_table_scan_size"} {
		_, err = conn.Exec(ctx, "SET "+setting+" = 0")
		require.NoError(t, err)
	}
	// The pool serves no other test.
	_, err = conn.Exec(ctx, "ALTER TABLE products SET (parallel_workers = 2)")
	require.NoError(t, err)
	results, err := conn.Conn().PgConn().Exec(ctx, "EXPLAIN (GENERIC_PLAN, COSTS OFF) "+page).ReadAll()
	require.NoError(t, err)
	var plan strings.Builder
	for _, result := range results {
		for _, row := range result.Rows {
			plan.Write(row[0])
			plan.WriteByte('\n')
		}
	}
	assert.Contains(t, plan.String(), "Parallel Seq Scan on products")
}

// An include that fails as its rows are read, once its page's have been, ends
// its own stage with the failure and names itself, though the page's statement
// reads it.
func TestList_IncludeFailsAfterItsPage(t *testing.T) {
	c := newCatalog(t)
	ctx := testContext(t)
	log := &stageLog{}
	o := c.logged(t, 1, log)
	req := listRequest(t, o.products, `include=labels`)
	_, err := o.products.List(ctx, req, c.scopeA)
	require.NoError(t, err)
	log.take(t)

	for _, statement := range []string{
		`ALTER TABLE product_labels RENAME TO product_labels_kept`,
		`CREATE VIEW product_labels AS SELECT product_id, tenant_id, (1 / (length(label_id) - length(label_id)))::text AS label_id FROM product_labels_kept`,
	} {
		_, err = c.pool.Exec(ctx, statement)
		require.NoError(t, err)
	}
	page, err := o.products.List(ctx, req, c.scopeA)
	assert.Nil(t, page)
	failed, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "include labels", failed.Statement)
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "22012", pgErr.Code)
	names, stages := log.take(t)
	assert.Equal(t, []string{"acquire", "page", "include labels"}, names)
	for i, stage := range stages {
		if names[i] == string(observe.StagePage) {
			require.NoError(t, stage.Err, "the page had read")
		}
	}
}
