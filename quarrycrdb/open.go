package quarrycrdb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/quarryconfig"
	"github.com/ashtonian/quarry/quarryprovider"
)

// Config sets up the CockroachDB pool Open opens. Its tags are
// github.com/ashtonian/pkg/config's. A zero setting takes its default
// whichever way the Config was built, loaded through config or written in
// code, so a Config that names its DSN alone opens with every default;
// MaxConnLifetimeJitter, whose default is not zero, takes a negative value
// for none. The DSN has no default and no validate tag, so an
// application that links this provider beside another loads without one
// when configuration chooses the other; Open refuses it empty. The
// settle and catalog timeouts, skip_catalog_check, the retry backoffs and the
// session timeouts are the embedded provider settings quarrypgx's Config
// shares; default_query_exec_mode and the capacities of pgx's two caches, the
// execution settings; and the pool's limits (max_conns, min_conns,
// max_conn_lifetime and the rest), the pool settings. All three are of package
// quarryconfig: keys of this Config's own in configuration and fields of its own
// in code (Config{DSN: dsn, MaxConns: 20}), so the DSN sets no limit of the
// pool's and no execution setting, and a session timeout only where its setting
// is unset.
// Reader opens a reader handle's pool with limits of its own (Reader)
// when its DSN is set. Open checks every setting.
type Config struct {
	DSN                            string        `config:"dsn" sensitive:"true" desc:"CockroachDB connection string: a postgresql://, cockroach://, cockroachdb:// or crdb:// URL, or a keyword/value string; required when the application runs on CockroachDB"`
	ContainmentMaxValues           int           `config:"containment_max_values" default:"0" desc:"Largest $in set a JSONB path compares in a form an inverted index serves; 0 is filtersql.DefaultContainmentMaxValues, negative compares none"`
	MaxAttempts                    int           `config:"max_attempts" default:"5" validate:"min=1" desc:"Most times a write or a one-snapshot list in a transaction of its own, or a Provider.Transact function, runs, its first attempt included: again after a serialization failure (40001), and a list after a COMMIT whose outcome is unknown too; 1 never retries"`
	FollowerReadStaleness          time.Duration `config:"follower_read_staleness" default:"0s" validate:"gte=0" desc:"How far in the past Database.FollowerRead reads, truncated to whole microseconds and at least 1us; 0 is follower_read_timestamp(), the newest time every replica serves"`
	quarryconfig.ProviderConfig    `config:",squash"`
	quarryconfig.ExecutionSettings `config:",squash"`
	quarryconfig.PoolSettings      `config:",squash"`
	// Reader is the pool of the reader handle the reads outside a
	// transaction run on (Reader): reader.dsn, and its own limits,
	// reader.max_conns and the rest.
	Reader quarryconfig.ReaderSettings `config:"reader"`
}

// Database is the provider Open opened and the pools under it: Provider,
// the provider to build resources on (quarry.New); Pool, for the
// application's own SQL on it (its schema, its own statements, a
// transaction it shares with quarry through Tx); Reader, the reader
// handle's pool, nil without one; FollowerRead; Ping, a readiness probe of
// both; and Close, which closes them once the work on them is done,
// waiting for every connection in use to be released.
type Database struct {
	pgxconn.Pools
	provider  *quarry.Provider
	staleness time.Duration
}

// A Database value, as Open's caller may hold it, is a
// quarryprovider.Database.
var _ quarryprovider.Database = Database{}

// Provider is the provider to build resources on (quarry.New).
func (d Database) Provider() *quarry.Provider { return d.provider }

// FollowerRead begins a follower read on the pool at the configured
// staleness (FollowerRead, Config.FollowerReadStaleness).
func (d *Database) FollowerRead(ctx context.Context) (*quarry.Tx, error) {
	followerRead, err := FollowerRead(ctx, d.Pool(), d.staleness)
	return followerRead, err
}

// Choice is the CockroachDB provider opened from cfg and opts (Open), for
// quarryprovider.Open to choose among the providers a binary links.
func Choice(cfg Config, opts ...OpenOption) quarryprovider.Choice {
	choice := quarryprovider.Choice{Name: Name, Open: func(ctx context.Context) (quarryprovider.Database, error) {
		db, err := Open(ctx, cfg, opts...)
		if err != nil {
			return nil, err
		}
		return db, nil
	}}
	return choice
}

// OpenOption configures Open: an Option of New's, or a PoolOption, which Open
// alone takes, since New is given pools that are built.
type OpenOption interface {
	open(to *opening)
}

// opening is what Open's options make of it: New's options, and what the pools'
// connections are given.
type opening struct {
	options []Option
	hooks   pgxconn.Hooks
}

func (o Option) open(to *opening) { to.options = append(to.options, o) }

// PoolOption gives the connections of the pools Open opens, the pool's and
// cfg.Reader's alike, what neither a setting nor a DSN carries. The pool an
// application hands to Reader is its own, and takes none. Of two that set the
// same thing the later holds, and nil sets nothing.
//
// pgxpool's other hooks have none: PrepareConn, AfterRelease and BeforeClose run
// as a request takes or returns a connection, so they change which connection
// the provider's statements run on. An application that needs one, or hooks that
// differ between the two pools beyond what BeforeConnect tells apart by host,
// builds its pool and hands it to New.
type PoolOption func(*opening)

func (o PoolOption) open(to *opening) { o(to) }

// Tracer traces what pgx does on the pools' connections with t: each query, and
// each batch, connect, prepare and acquire where t has the method for it
// (pgx.BatchTracer, pgx.ConnectTracer, pgx.PrepareTracer, pgxpool.AcquireTracer).
// It sees SQL and arguments, the application's own statements on the pool among
// them, where an Observer is told of the provider's stages.
func Tracer(t pgx.QueryTracer) PoolOption {
	option := func(to *opening) { to.hooks.Tracer = t }
	return option
}

// BeforeConnect runs f before each connection opens, on a copy of its
// configuration that f may change: a password or token that rotates, a client
// certificate, an OAuth token provider (pgconn.Config.OAuthTokenProvider). The
// configuration's Host tells the pool's connections from the reader's. f has
// connect_timeout to return in, and the connection connect_timeout after it. Its
// error is the error of the request that waits for the connection, and so is a
// change to what a setting sets, which names it.
func BeforeConnect(f func(ctx context.Context, config *pgx.ConnConfig) error) PoolOption {
	option := func(to *opening) { to.hooks.BeforeConnect = f }
	return option
}

// AfterConnect runs f on each connection once it opens, before a request is
// given it: a type registered (pgx.Conn.TypeMap), a role set. f has
// connect_timeout to return in. Its error closes the connection and is the error
// of the request that waits for it. What f sets on the session holds over a
// setting's value and the DSN's, and nothing checks it.
func AfterConnect(f func(ctx context.Context, conn *pgx.Conn) error) PoolOption {
	option := func(to *opening) { to.hooks.AfterConnect = f }
	return option
}

// TLSConfig reaches every host the DSNs name over TCP by TLS under config, for
// roots or certificates no file holds. It takes the place of what the DSN's ssl
// parameters ask for: a host is never tried without TLS, as sslmode prefer, the
// default, and allow try it, and its certificate is verified as config has it,
// against the host's own name unless config sets ServerName. Open refuses a DSN
// with sslmode=disable beside it. config is not changed, and is not to be once
// it is given.
func TLSConfig(config *tls.Config) PoolOption {
	option := func(to *opening) { to.hooks.TLS = config }
	return option
}

// DialFunc opens the network connection under each of the pools' with dial, and
// each cancel request's: a tunnel, a proxy, a cloud provider's connector. Its
// address is one the DSN's host resolves to; give LookupFunc too where only the
// far side can resolve it.
func DialFunc(dial pgconn.DialFunc) PoolOption {
	option := func(to *opening) { to.hooks.Dial = dial }
	return option
}

// LookupFunc resolves the DSN's hosts with lookup in place of the system's
// resolver. Returning the host itself leaves resolving it to DialFunc's dial.
func LookupFunc(lookup pgconn.LookupFunc) PoolOption {
	option := func(to *opening) { to.hooks.Lookup = lookup }
	return option
}

// Open opens a pool on the cluster cfg.DSN names, with the limits cfg sets, one
// on cfg.Reader.DSN's with its own when it is set, and the provider on them
// (New, Reader) under ctx, configured by cfg and then by opts, such as Observer
// and Tracer. It refuses, naming the setting, an empty DSN, one of another
// database or one pgx does not read, a DSN that sets what a setting does, or a
// session timeout cfg sets, and a setting out of its range. A zero setting is
// its default (Config). Errors never quote a DSN. A failure closes the pools
// Open opened.
// An explicit Reader takes precedence over cfg.Reader. Open validates
// the configuration but opens no additional reader and leaves the
// supplied pool under the caller's ownership.
func Open(ctx context.Context, cfg Config, opts ...OpenOption) (*Database, error) {
	cfg = cfg.withDefaults()
	chosen := opening{options: []Option{
		ContainmentMaxValues(cfg.ContainmentMaxValues),
		cfg.settings(),
	}}
	for _, opt := range opts {
		opt.open(&chosen)
	}
	connection := cfg.connection(chosen.hooks)
	poolConfig, err := cfg.pool(connection)
	if err != nil {
		return nil, err
	}
	var readerConfig *pgxpool.Config
	if cfg.Reader.DSN != "" {
		readerConfig, err = poolFor(cfg.Reader.DSN, connection, cfg.Reader.PoolSettings, pgxconn.ReaderPrefix)
		if err != nil {
			return nil, err
		}
	}
	resolved := resolveOptions(chosen.options)
	pools, provider, err := pgxconn.Open(ctx, "quarrycrdb", poolConfig, readerConfig, resolved.Settings, func(ctx context.Context, pool, reader *pgxpool.Pool) (*quarry.Provider, error) {
		if reader != nil {
			resolved.Reader, resolved.ReaderSet = reader, true
		}
		provider, newErr := resolved.newProvider(ctx, pool)
		return provider, newErr
	})
	if err != nil {
		return nil, err
	}
	opened := &Database{Pools: pools, provider: provider, staleness: cfg.FollowerReadStaleness}
	return opened, nil
}

// withDefaults is cfg with each zero setting at its default: the Config
// github.com/ashtonian/pkg/config loads from the same settings. The DSNs
// have none.
func (cfg Config) withDefaults() Config {
	if cfg.MaxAttempts == 0 {
		cfg.MaxAttempts = DefaultMaxAttempts
	}
	cfg.ProviderConfig = pgxconn.ProviderDefaults(cfg.ProviderConfig)
	cfg.ExecutionSettings = pgxconn.ExecutionDefaults(cfg.ExecutionSettings)
	cfg.PoolSettings = pgxconn.PoolDefaults(cfg.PoolSettings)
	cfg.Reader.PoolSettings = pgxconn.PoolDefaults(cfg.Reader.PoolSettings)
	return cfg
}

// settings is the option that sets what cfg's provider settings and
// max_attempts configure (pgxconn.Settings.Configure).
func (cfg Config) settings() Option {
	option := func(c *config) { c.Configure(cfg.ProviderConfig, cfg.MaxAttempts) }
	return option
}

// connection is what the connections of both pools share: cfg's settings of a
// session and of how pgx runs a statement on it, and hooks.
func (cfg Config) connection(hooks pgxconn.Hooks) pgxconn.Connection {
	connection := pgxconn.Connection{Provider: cfg.ProviderConfig, Execution: cfg.ExecutionSettings, Hooks: hooks}
	return connection
}

// pool is the pool configuration for cfg.DSN with cfg's limits, a
// cockroach://, cockroachdb:// or crdb:// URL read as the postgresql:// URL
// pgx reads. It checks the settings the pool does not, naming each by its
// key.
func (cfg Config) pool(connection pgxconn.Connection) (*pgxpool.Config, error) {
	if cfg.DSN == "" {
		err := errors.New("quarrycrdb: dsn: empty")
		return nil, err
	}
	err := pgxconn.CheckConfig("quarrycrdb", cfg.ProviderConfig, cfg.MaxAttempts)
	if err != nil {
		return nil, err
	}
	if cfg.FollowerReadStaleness < 0 {
		err = fmt.Errorf("quarrycrdb: follower_read_staleness: %s: must not be negative", cfg.FollowerReadStaleness)
		return nil, err
	}
	poolConfig, err := poolFor(cfg.DSN, connection, cfg.PoolSettings, "")
	return poolConfig, err
}

// poolFor is the pool configuration for dsn with settings, a cockroach://,
// cockroachdb:// or crdb:// URL read as the postgresql:// URL pgx reads,
// each setting named in a refusal by its configuration key under prefix
// (pgxconn.PoolConfig).
func poolFor(dsn string, connection pgxconn.Connection, settings quarryconfig.PoolSettings, prefix string) (*pgxpool.Config, error) {
	kind, kindErr := dialect.KindOfDSN(dsn)
	scheme, isURL := dialect.URLScheme(dsn)
	switch {
	case kindErr == nil && kind == dialect.KindSQLite:
		err := fmt.Errorf("quarrycrdb: %sdsn: a %s connection string", prefix, kind)
		return nil, err
	case kindErr == nil && kind == dialect.KindCockroach:
		// pgx reads PostgreSQL's schemes alone; CockroachDB's are the same
		// URL under its own name.
		dsn = "postgresql" + dsn[len(scheme):]
	case isURL && kindErr != nil:
		// A URL of another scheme is refused as KindOfDSN names it; pgx
		// reads the keyword/value form, which KindOfDSN does not judge.
		err := fmt.Errorf("quarrycrdb: %sdsn: %w", prefix, kindErr)
		return nil, err
	}
	poolConfig, err := pgxconn.PoolConfig(dsn, connection, settings, prefix)
	if err != nil {
		err = fmt.Errorf("quarrycrdb: %w", err)
		return nil, err
	}
	return poolConfig, nil
}
