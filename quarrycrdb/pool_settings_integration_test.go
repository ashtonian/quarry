//go:build integration

package quarrycrdb_test

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarryconfig"
	"github.com/ashtonian/quarry/quarrycrdb"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
)

// The settings of a pool and of how pgx runs a statement reach the pools Open
// opens: a pool's limits its own, the reader's apart from the writer's, and the
// execution settings both.
func TestOpen_SetsThePoolsAsConfigured(t *testing.T) {
	dsn := newLedger(t).cockroachDSN(t)
	cfg := configOn(t, dsn)
	cfg.DefaultQueryExecMode = quarryconfig.QueryExecModeCacheDescribe
	cfg.StatementCacheCapacity = 64
	cfg.DescriptionCacheCapacity = 32
	cfg.MinIdleConns = 1
	cfg.PingIdleTime = time.Minute
	cfg.PingTimeout = 2 * time.Second
	cfg.Reader.DSN = dsn
	cfg.Reader.MinIdleConns = 2
	cfg.Reader.PingIdleTime = time.Hour
	cfg.Reader.PingTimeout = 3 * time.Second
	opened, err := quarrycrdb.Open(crdbtest.Context(t), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	for _, tc := range []struct {
		name     string
		pool     *pgxpool.Pool
		settings quarryconfig.PoolSettings
	}{
		{"the writer's", opened.Pool(), cfg.PoolSettings},
		{"the reader's", opened.Reader(), cfg.Reader.PoolSettings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := tc.pool.Config()
			assert.Equal(t, pgx.QueryExecModeCacheDescribe, config.ConnConfig.DefaultQueryExecMode)
			assert.Equal(t, 64, config.ConnConfig.StatementCacheCapacity)
			assert.Equal(t, 32, config.ConnConfig.DescriptionCacheCapacity)
			assert.Equal(t, tc.settings.MinIdleConns, config.MinIdleConns)
			assert.Equal(t, tc.settings.PingTimeout, config.PingTimeout)
			assert.False(t, config.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: tc.settings.PingIdleTime}))
			assert.True(t, config.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: tc.settings.PingIdleTime + 1}))
		})
	}
}

// calls counts what the application's functions ran for, from every pool's
// connections at once.
type calls struct {
	mu    sync.Mutex
	count map[string]int
}

func (c *calls) add(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count[name]++
}

func (c *calls) of(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.count[name]
	return n
}

// queryTracer counts the queries its pools run.
type queryTracer struct{ calls *calls }

func (q queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.calls.add("query")
	return ctx
}

func (q queryTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// The application's tracer and functions run on the connections of both pools:
// BeforeConnect names a connection its DSN does not,
// LookupFunc and DialFunc reach its server, and AfterConnect readies its
// session.
func TestOpen_RunsTheApplicationsHooksOnBothPools(t *testing.T) {
	ctx := crdbtest.Context(t)
	dsn := newLedger(t).cockroachDSN(t)
	for _, tc := range []struct {
		name string
		pool func(*quarrycrdb.Database) *pgxpool.Pool
	}{
		{"the writer's", (*quarrycrdb.Database).Pool},
		{"the reader's", (*quarrycrdb.Database).Reader},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configOn(t, dsn)
			cfg.Reader.DSN = dsn
			ran := &calls{count: map[string]int{}}
			opened, err := quarrycrdb.Open(ctx, cfg,
				quarrycrdb.SettleTimeout(time.Second),
				quarrycrdb.Tracer(queryTracer{calls: ran}),
				quarrycrdb.BeforeConnect(func(_ context.Context, config *pgx.ConnConfig) error {
					ran.add("before")
					config.RuntimeParams["application_name"] = "rotated"
					return nil
				}),
				quarrycrdb.AfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
					ran.add("after")
					_, err := conn.Exec(ctx, "SET lock_timeout = '3s'")
					return err
				}),
				quarrycrdb.LookupFunc(func(_ context.Context, host string) ([]string, error) {
					ran.add("lookup")
					addresses := []string{host}
					return addresses, nil
				}),
				quarrycrdb.DialFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
					ran.add("dial")
					conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
					return conn, err
				}),
			)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, opened.Close()) })
			pool := tc.pool(opened)
			pool.Reset()
			counted := []string{"query", "before", "after", "lookup", "dial"}
			was := map[string]int{}
			for _, name := range counted {
				was[name] = ran.of(name)
			}
			var application, lock string
			err = pool.QueryRow(ctx, "SELECT current_setting('application_name'), current_setting('lock_timeout')").Scan(&application, &lock)
			require.NoError(t, err)
			assert.Equal(t, "rotated", application)
			assert.Contains(t, []string{"3s", "3000"}, lock, "in the database's own form")
			for _, name := range counted {
				assert.Greater(t, ran.of(name), was[name], name)
			}
		})
	}
}

// A connection BeforeConnect fails is the error of what waited for it, here
// Open's first read.
func TestOpen_FailsAsBeforeConnectDoes(t *testing.T) {
	_, err := quarrycrdb.Open(crdbtest.Context(t), configOn(t, newLedger(t).cockroachDSN(t)), quarrycrdb.BeforeConnect(func(_ context.Context, config *pgx.ConnConfig) error {
		config.DefaultQueryExecMode = pgx.QueryExecModeExec
		return nil
	}))
	require.ErrorContains(t, err, "BeforeConnect: changed what the default_query_exec_mode setting sets; set it there")
}
