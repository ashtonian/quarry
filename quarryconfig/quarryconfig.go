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
	// StatementTimeout and IdleInTransactionSessionTimeout reach the server as
	// each connection starts, so they are unset by default: PgBouncer refuses a
	// connection that sends a startup parameter it neither tracks nor ignores.
	StatementTimeout                time.Duration `config:"statement_timeout" default:"0s" validate:"gte=0" desc:"How long the server runs a statement before it cancels it, set as the session parameter statement_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
	IdleInTransactionSessionTimeout time.Duration `config:"idle_in_transaction_session_timeout" default:"0s" validate:"gte=0" desc:"How long a session may sit in an open transaction between statements before the server ends it, set as the session parameter idle_in_transaction_session_timeout on every connection of the pool and the reader's; in whole milliseconds, at least 1ms; 0 sends none and leaves the server's own default"`
}

// PoolSettings are a connection pool's limits: the writer's, embedded in each
// provider's Config as ProviderConfig is, and the reader's, in ReaderSettings.
// The two are set apart, each with its own defaults. A zero setting takes its
// default; MaxConnLifetimeJitter, whose default is not zero, takes a negative
// value for none.
type PoolSettings struct {
	MaxConns        int32         `config:"max_conns" default:"10" validate:"min=1" desc:"Most connections the pool opens"`
	MinConns        int32         `config:"min_conns" default:"0" validate:"min=0" desc:"Connections the pool keeps open while idle; at most max_conns"`
	MaxConnLifetime time.Duration `config:"max_conn_lifetime" default:"1h" validate:"gt=0" desc:"Age at which the pool closes a connection once it is released"`
	// MaxConnLifetimeJitter spreads the connections' closing, so those a
	// pool opened together, as after a rolling restart, do not all close
	// and reconnect at once.
	MaxConnLifetimeJitter time.Duration `config:"max_conn_lifetime_jitter" default:"5m" desc:"Most time past max_conn_lifetime the pool adds at random to each connection's age limit; 0 takes the default and a negative value adds none"`
	MaxConnIdleTime       time.Duration `config:"max_conn_idle_time" default:"30m" validate:"gt=0" desc:"Idle time after which the pool closes a connection"`
	HealthCheckPeriod     time.Duration `config:"health_check_period" default:"1m" validate:"gt=0" desc:"How often the pool checks idle connections and closes expired ones"`
	ConnectTimeout        time.Duration `config:"connect_timeout" default:"5s" validate:"gt=0" desc:"Bound on opening one connection, its TLS and authentication included"`
}

// ReaderSettings are the pool of the reader handle a provider's Open opens
// beside the writer's (quarrypgx.Reader, quarrycrdb.Reader): the reader key of
// each provider's Config, its limits its own. An empty DSN, the default, opens
// none, and every read runs on the writer.
type ReaderSettings struct {
	DSN          string `config:"dsn" sensitive:"true" desc:"Connection string of a read replica, or of a pooler that routes to one: lists, facets and gets outside a transaction read there; empty opens no reader and every read runs on the writer"`
	PoolSettings `config:",squash"`
}
