// Package quarrypgx is quarry's PostgreSQL provider. New opens a
// quarry.Provider over a pgx pool, and every resource built on it
// (quarry.New) compiles for filtersql.Postgres and runs its
// requests on that pool, and its reads outside a transaction on a
// replica's when it was opened with one (Reader); Tx wraps a transaction
// of the application's own for a resource to run in (quarry.Resource.In).
// The statements of one step go to the database in one pgx batch, one
// round trip, over the transport quarrycrdb shares (internal/pgxconn). Rows
// scan through the resource's row contract
// (quarryplan.RowScanner), and a column PostgreSQL reports as json or jsonb is
// decoded as a stored document whether or not the resource declares its
// type.
//
// A transaction PostgreSQL aborts to keep transactions serializable
// (SQLSTATE 40001, under REPEATABLE READ or SERIALIZABLE) or to break a
// deadlock (40P01) is quarry.ErrSerialization, and kept nothing. By default
// the provider returns it at once (DefaultMaxAttempts), so the caller
// decides whether to run the request again. Given a retry policy (Retries,
// Config.MaxAttempts) it runs a write or a one-snapshot list in a
// transaction of its own, and a quarry.Provider.Transact function, again
// from its start, as quarrycrdb does by default; a write whose COMMIT went
// unanswered (quarry.ErrCommitUnknown) is never run again, nor is one in a
// transaction the application holds (Tx).
package quarrypgx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
)

// Name is the provider's name in configuration (quarry.Provider.Name).
const Name = "postgres"

// savepoint names the savepoint a write takes in a caller's transaction.
const savepoint = "quarrypgx_update"

// transportConfig is what every pgx handle of the provider's shares
// (pgxconn.Config): its name and the savepoint a write takes. It names no
// SQLSTATE beyond 40003 as leaving a COMMIT's outcome unknown: PostgreSQL
// lifts statement_timeout before it commits, and its 57014 at COMMIT is a
// cancel during the deferred triggers, which rolled the transaction back.
func transportConfig() pgxconn.Config {
	cfg := pgxconn.Config{
		Provider: Name, Savepoint: savepoint,
		Columns: pgxconn.PostgreSQLColumns, Constraints: pgxconn.PostgreSQLConstraints,
	}
	return cfg
}

// DefaultMaxAttempts is the most times the provider runs a transaction of
// its own when it is given no retry policy (Retries): once, returning a
// serialization failure or a deadlock to the caller. Under READ COMMITTED,
// PostgreSQL's default, quarry's own writes lock their rows in key order
// and abort only beside a writer that locks in its own order.
const DefaultMaxAttempts = 1

// Option configures New.
type Option func(*config)

type config struct {
	pgxconn.Settings
	dialect filtersql.PostgresConfig
}

// Collation is the code-point collation string sorts, keyset seeks and
// string ranges compile under (filtersql.PostgresConfig.Collation): the
// default, filtersql.CollationPgCUTF8, needs PostgreSQL 17;
// filtersql.CollationC serves PostgreSQL 14 to 16. New refuses a collation
// the server lacks.
func Collation(c filtersql.PostgresCollation) Option {
	collation := func(cfg *config) { cfg.dialect.Collation = c }
	return collation
}

// ContainmentMaxValues bounds the `$in` sets a jsonb path compares by
// containment (filtersql.PostgresConfig.ContainmentMaxValues): 0, the
// default, is filtersql.DefaultContainmentMaxValues, and a negative value
// compares no set by containment.
func ContainmentMaxValues(n int) Option {
	containmentMaxValues := func(cfg *config) { cfg.dialect.ContainmentMaxValues = n }
	return containmentMaxValues
}

// SettleTimeout bounds each statement that settles a transaction past the
// caller's cancellation: a write's COMMIT, ROLLBACK, RELEASE SAVEPOINT
// and ROLLBACK TO SAVEPOINT, the COMMIT and ROLLBACK of a transaction the
// provider began (quarry.Provider.Begin, quarry.Provider.Transact), and the
// ROLLBACK of a one-snapshot list that failed. The COMMIT and ROLLBACK of
// the application's transaction (Tx) run under the context it gives. It
// must be positive; the default is core.DefaultSettleTimeout.
func SettleTimeout(d time.Duration) Option {
	settleTimeout := func(cfg *config) { cfg.Settle = d }
	return settleTimeout
}

// CatalogTimeout bounds each read of the database's catalog that checks
// what resources declare of their columns, unique constraints and
// has-many rules
// (quarry.Provider.Check, and a resource's first request): its only bound, since one read answers every
// caller waiting on it, whatever the context of the one that started it.
// It must be positive; the default is core.DefaultCatalogTimeout.
func CatalogTimeout(d time.Duration) Option {
	option := func(cfg *config) { cfg.CatalogTimeout = d }
	return option
}

// SkipCatalogCheck reads no constraint from the database's catalog, for a
// role that cannot inspect the schema's indexes. The check then judges no
// unique constraint a resource declares (quarry.Unique), so one the
// migrations do not hold goes unnoticed until a write violates the index
// the database does hold, nor any has-many's OnDelete against the
// schema's foreign keys; and a violation of the key is not told from one
// of another unique constraint: its *quarryerr.ConstraintError has Key unset
// and the database's name of the key's constraint. A violation of a
// declared constraint is still named by it. The check still reads the
// columns and judges the enums resources declare and the columns they leave
// to the database (quarry.DatabaseDefault, quarry.DatabaseKeys).
func SkipCatalogCheck() Option {
	option := func(cfg *config) { cfg.SkipConstraints = true }
	return option
}

// Retries sets how a write, or a one-snapshot list, in a transaction of
// its own, and a quarry.Provider.Transact function, runs again after
// PostgreSQL aborts it with a serialization failure (40001) or a deadlock
// (40P01), and a list after a COMMIT whose outcome is unknown too
// (core.RetryPolicy). A database whose transactions run at REPEATABLE
// READ or SERIALIZABLE (default_transaction_isolation) meets 40001 as a
// matter of course, and wants more than one attempt. The default,
// DefaultMaxAttempts, runs each once, backing off from
// core.DefaultRetryBackoff to core.DefaultRetryBackoffMax when the
// policy allows more.
func Retries(p core.RetryPolicy) Option {
	retries := func(cfg *config) { cfg.Retry = p }
	return retries
}

// RequireTenancy holds every resource built on the provider to a tenancy
// decision: quarry.Definition.Bind, quarry.Model.Bind and quarry.New
// refuse one that declares neither quarry.TenantColumn nor quarry.Global
// with quarry.ErrTenancyUndeclared, so a multi-tenant application fails
// at startup rather than serve a table whose tenant column it forgot.
// Without it a resource may declare neither, as a single-tenant
// application's do.
func RequireTenancy() Option {
	option := func(cfg *config) { cfg.RequireTenancy = true }
	return option
}

// Observer reports every stage the provider runs to o: each statement of
// a resource's requests, each that begins or settles a transaction or
// savepoint, and each wait for a pool's connection (observe.StageAcquire)
// (observe.Observer). The statements of one batch are sent together, so
// their stages start together and each ends as its result is read. Each
// attempt of a transaction the provider runs again (Retries) reports its
// stages anew, its number as observe.Stage.Attempt. The commit and rollback
// of a transaction the application began and wrapped (Tx) are its own, and
// not reported. Without it nothing is reported, at
// the cost of one check a stage. A typed nil pointer is an observer, not
// none (observe.Observer).
func Observer(o observe.Observer) Option {
	observer := func(cfg *config) { cfg.Observer = o }
	return observer
}

// Reader runs the reads outside a transaction on pool, the pool of a read
// replica or of a pooler that routes to one: lists, facets and gets, and the
// read-only transaction of a one-snapshot read (quarry.OneSnapshot), which a
// hot standby holds at REPEATABLE READ. Every write, every read in a
// transaction (quarry.Resource.In), and every read that asks for the writer
// (quarry.Primary) runs on New's pool, as do the catalog check and the
// application's own statements (quarryplan.QueryStatement). A replica
// applies the primary's commits after they return, so a read there may miss
// the caller's own last write: read that one with quarry.Primary. New checks
// pool's server as it checks its own, and refuses a nil pool and New's own.
// pool is the application's, and stays open and owned by it. The stages that
// run on it report observe.Stage.Reader.
func Reader(pool *pgxpool.Pool) Option {
	reader := func(cfg *config) { cfg.Reader, cfg.ReaderSet = pool, true }
	return reader
}

// New opens the PostgreSQL provider over pool: it checks under ctx that the
// server is PostgreSQL, not CockroachDB (quarrycrdb), and has the provider's
// collation, so no string comparison meets one it lacks. pool is the
// application's, and stays open and owned by it; the
// provider runs every resource's statements on it.
func New(ctx context.Context, pool *pgxpool.Pool, opts ...Option) (*quarry.Provider, error) {
	p, err := newBackend(ctx, pool, opts)
	if err != nil {
		return nil, err
	}
	provider, err := engine.NewProvider(p)
	converted := (*quarry.Provider)(provider)
	return converted, err
}

// newBackend is the configuration New opens the provider from
// (sqlexec.Config): over pool, as opts configure it.
func newBackend(ctx context.Context, pool *pgxpool.Pool, opts []Option) (sqlexec.Config, error) {
	cfg := config{Settings: pgxconn.Settings{
		Settle:         core.DefaultSettleTimeout,
		CatalogTimeout: core.DefaultCatalogTimeout,
		Retry:          core.RetryPolicy{MaxAttempts: DefaultMaxAttempts, Backoff: core.DefaultRetryBackoff, MaxBackoff: core.DefaultRetryBackoffMax},
	}}
	for _, opt := range opts {
		opt(&cfg)
	}
	spec := pgxconn.Spec{
		Transport:    transportConfig(),
		Label:        "quarrypgx",
		Product:      pgxconn.ProductPostgreSQL,
		Dialect:      filtersql.Postgres(cfg.dialect),
		CheckOptions: cfg.checkCollationName,
		// A product quarry does not know is left to the collation check.
		CheckServer: func(ctx context.Context, label string, pool *pgxpool.Pool, _ string) error {
			err := checkCollation(ctx, label, pool, cfg.dialect.Collation)
			return err
		},
	}
	sqlConfig, err := pgxconn.Assemble(ctx, pool, spec, cfg.Settings)
	return sqlConfig, err
}

// checkCollationName refuses a collation the dialect has none of
// (Collation).
func (cfg config) checkCollationName() error {
	c := cfg.dialect.Collation
	if c == filtersql.CollationPgCUTF8 || c == filtersql.CollationC {
		return nil
	}
	err := fmt.Errorf("quarrypgx: collation %d: no such collation", c)
	return err
}

// checkCollation refuses a collation the database cannot compare its
// strings under, by comparing two strings under it as the plans' SQL does:
// pg_c_utf8 is missing before PostgreSQL 17 and in a database not encoded
// UTF8 (undefined_object, 42704). Its refusals start with name.
func checkCollation(ctx context.Context, name string, pool *pgxpool.Pool, c filtersql.PostgresCollation) error {
	const undefinedObject = "42704"
	var ok bool
	err := pool.QueryRow(ctx, "SELECT 'a' COLLATE "+c.String()+" < 'b'").Scan(&ok)
	pgErr, answered := errors.AsType[*pgconn.PgError](err)
	if answered && pgErr.Code == undefinedObject {
		err = fmt.Errorf("%s: collation %s: %s; on PostgreSQL 14 to 16 open the provider with Collation(filtersql.CollationC)", name, c, pgErr.Message)
		return err
	}
	if err != nil {
		err = fmt.Errorf("%s: checking collation %s: %w", name, c, err)
		return err
	}
	return nil
}

// Tx is tx, a transaction the application began on the provider's pool, as
// one a resource runs in (quarry.Resource.In), so that the application's
// statements and quarry's commit together. A write in it runs under a
// savepoint and is never run again (Retries): its quarry.ErrSerialization
// reaches the application, whose transaction is the unit to run again.
// Commit through the returned Tx, whose Commit reports a COMMIT that went
// unanswered as quarry.ErrCommitUnknown, as the provider's own transactions
// do; tx's own Commit returns pgx's error alone. Roll back through either.
func Tx(tx pgx.Tx) *quarry.Tx {
	wrapped := engine.NewTx(Name, pgxconn.NewTx(tx, transportConfig()))
	converted := (*quarry.Tx)(wrapped)
	return converted
}
