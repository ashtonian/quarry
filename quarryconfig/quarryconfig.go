// Package quarryconfig holds the settings quarrypgx's and quarrycrdb's Config
// share, so an application names them: a function that returns one service's
// pool limits, a field that holds them, a Config written whole.
//
//	cfg := quarrypgx.Config{
//		DSN:      dsn,
//		MaxConns: 20,
//		Reader:   quarryconfig.ReaderSettings{DSN: replica, MaxConns: 40},
//	}
//
// They are data alone. Each provider's Open puts a zero setting at its default
// and refuses one out of its range, naming it by its configuration key,
// whichever way the settings were built: loaded through
// github.com/ashtonian/pkg/config, whose tags they carry, or written in code.
package quarryconfig

import "time"

// ProviderConfig is how a pgx provider settles a transaction, reads the
// catalog, bounds what the server runs for it and waits between the attempts of
// a transaction it runs again. Each provider's
// Config embeds it, squashed, so its keys are the Config's own in
// configuration, and its fields are set and written in a composite literal as
// the Config's own.
type ProviderConfig struct {
	SettleTimeout    time.Duration `config:"settle_timeout" default:"10s" validate:"gt=0" desc:"Bound on each statement that settles a transaction past the caller's cancellation: a write's commit, rollback and savepoint release, the commit and rollback of a transaction the provider began (Provider.Begin, Provider.Transact), and a failed one-snapshot list's rollback"`
	CatalogTimeout   time.Duration `config:"catalog_timeout" default:"5s" validate:"gt=0" desc:"Bound on each read of the database's catalog that checks what the resources declare of their columns, unique constraints and has-many rules (Provider.Check, or a resource's first request), and its only bound: the read answers every request waiting on it"`
	SkipCatalogCheck bool          `config:"skip_catalog_check" default:"false" desc:"Read no constraint from the catalog, for a role that cannot inspect the schema's indexes: no declared unique constraint or has-many rule is checked, and a violation of the key is not told from one of another unique constraint (SkipCatalogCheck)"`
	RetryBackoff     time.Duration `config:"retry_backoff" default:"10ms" validate:"gt=0" desc:"Bound on the random wait before a retried write's or one-snapshot list's second attempt; each later bound doubles"`
	RetryBackoffMax  time.Duration `config:"retry_backoff_max" default:"1s" validate:"gt=0" desc:"Largest bound on the wait between a retried write's or one-snapshot list's attempts; at least retry_backoff"`
	// StatementTimeout and the three session timeouts after it reach the server
	// as each connection starts, so they are unset by default: PgBouncer refuses
	// a connection that sends a startup parameter it neither tracks nor ignores.
	StatementTimeout                time.Duration `config:"statement_timeout" default:"0s" validate:"gte=0" desc:"How long the server runs a statement before it cancels it, set as the session parameter statement_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
	IdleInTransactionSessionTimeout time.Duration `config:"idle_in_transaction_session_timeout" default:"0s" validate:"gte=0" desc:"How long a session may sit in an open transaction between statements before the server ends it, set as the session parameter idle_in_transaction_session_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
	LockTimeout                     time.Duration `config:"lock_timeout" default:"0s" validate:"gte=0" desc:"How long a statement may wait for one lock before the server cancels it, set as the session parameter lock_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
	TransactionTimeout              time.Duration `config:"transaction_timeout" default:"0s" validate:"gte=0" desc:"How long a transaction may last before the server ends it, set as the session parameter transaction_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
}

// QueryExecMode is how pgx runs a statement that names no mode of its own: what
// it asks the server about the statement first, and what it keeps of the answer
// on the connection. Each is the pgx.QueryExecMode of the same name.
type QueryExecMode string

const (
	// QueryExecModeCacheStatement prepares a statement the first time a
	// connection runs it and keeps it prepared: one round trip after that.
	QueryExecModeCacheStatement QueryExecMode = "cache_statement"
	// QueryExecModeCacheDescribe asks for a statement's description the first
	// time a connection runs it and keeps that, with nothing prepared on the
	// server.
	QueryExecModeCacheDescribe QueryExecMode = "cache_describe"
	// QueryExecModeDescribeExec asks for a statement's description each time it
	// runs and keeps nothing: two round trips.
	QueryExecModeDescribeExec QueryExecMode = "describe_exec"
	// QueryExecModeExec sends a statement without asking for its description,
	// its arguments as text.
	QueryExecModeExec QueryExecMode = "exec"
	// QueryExecModeSimpleProtocol writes the arguments into the statement and
	// sends it as one simple query.
	QueryExecModeSimpleProtocol QueryExecMode = "simple_protocol"
)

// ExecutionSettings are how pgx runs a statement on every connection of the
// pool and the reader's, and how many it keeps prepared or described on each.
// Each provider's Config embeds them as it does ProviderConfig. A zero setting
// takes its default.
type ExecutionSettings struct {
	DefaultQueryExecMode     QueryExecMode `config:"default_query_exec_mode" default:"cache_statement" validate:"oneof=cache_statement cache_describe describe_exec exec simple_protocol" desc:"How pgx runs a statement on every connection of the pool and the reader's: cache_statement, cache_describe, describe_exec, exec or simple_protocol"`
	StatementCacheCapacity   int           `config:"statement_cache_capacity" default:"512" validate:"min=1" desc:"Most statements each connection keeps prepared under cache_statement, the least recently used leaving first"`
	DescriptionCacheCapacity int           `config:"description_cache_capacity" default:"512" validate:"min=1" desc:"Most statement descriptions each connection keeps under cache_describe, the least recently used leaving first"`
}

// PoolSettings are a connection pool's limits: the writer's, embedded in each
// provider's Config as ProviderConfig is, and the reader's, in ReaderSettings.
// The two are set apart, each with its own defaults. A zero setting takes its
// default; MaxConnLifetimeJitter, whose default is not zero, takes a negative
// value for none.
type PoolSettings struct {
	MaxConns        int32         `config:"max_conns" default:"10" validate:"min=1" desc:"Most connections the pool opens"`
	MinConns        int32         `config:"min_conns" default:"0" validate:"min=0" desc:"Connections the pool keeps open while idle; at most max_conns"`
	MinIdleConns    int32         `config:"min_idle_conns" default:"0" validate:"min=0" desc:"Idle connections the pool keeps ready beside those in use, within max_conns, so a request in a burst does not wait for one to open; at most max_conns"`
	MaxConnLifetime time.Duration `config:"max_conn_lifetime" default:"1h" validate:"gt=0" desc:"Age at which the pool closes a connection once it is released"`
	// MaxConnLifetimeJitter spreads the connections' closing, so those a
	// pool opened together, as after a rolling restart, do not all close
	// and reconnect at once.
	MaxConnLifetimeJitter time.Duration `config:"max_conn_lifetime_jitter" default:"5m" desc:"Most time past max_conn_lifetime the pool adds at random to each connection's age limit; 0 takes the default and a negative value adds none"`
	MaxConnIdleTime       time.Duration `config:"max_conn_idle_time" default:"30m" validate:"gt=0" desc:"Idle time after which the pool closes a connection"`
	HealthCheckPeriod     time.Duration `config:"health_check_period" default:"1m" validate:"gt=0" desc:"How often the pool checks idle connections and closes expired ones"`
	ConnectTimeout        time.Duration `config:"connect_timeout" default:"5s" validate:"gt=0" desc:"Bound on opening one connection, its TLS and authentication included"`
	PingIdleTime          time.Duration `config:"ping_idle_time" default:"1s" validate:"gt=0" desc:"Idle time past which a connection is pinged, one round trip, before a request is given it"`
	PingTimeout           time.Duration `config:"ping_timeout" default:"0s" validate:"gte=0" desc:"Bound on that ping, after which the pool closes the connection and takes another; 0 bounds it by the request's own deadline alone"`
}

// ReaderSettings are the pool of the reader handle a provider's Open opens
// beside the writer's (quarrypgx.Reader, quarrycrdb.Reader): the reader key of
// each provider's Config, its limits its own. An empty DSN, the default, opens
// none, and every read runs on the writer.
type ReaderSettings struct {
	DSN          string `config:"dsn" sensitive:"true" desc:"Connection string of a read replica, or of a pooler that routes to one: lists, facets and gets outside a transaction read there; empty opens no reader and every read runs on the writer"`
	PoolSettings `config:",squash"`
}
