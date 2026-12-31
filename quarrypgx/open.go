package quarrypgx

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/pgxconn"
	"github.com/ashtonian/quarry/quarryconfig"
	"github.com/ashtonian/quarry/quarryprovider"
)

// Config sets up the PostgreSQL pool Open opens. Its tags are
// github.com/ashtonian/pkg/config's. A zero setting takes its default
// whichever way the Config was built, loaded through config or written in
// code, so a Config that names its DSN alone opens with every default;
// MaxConnLifetimeJitter, whose default is not zero, takes a negative value
// for none. The DSN has no default and no validate tag, so an
// application that links this provider beside another loads without one
// when configuration chooses the other; Open refuses it empty. The
// settle and catalog timeouts, skip_catalog_check and the retry backoffs
// are the embedded provider settings quarrycrdb's Config shares, and the
// pool's limits the embedded pool settings (max_conns, min_conns,
// max_conn_lifetime and the rest), both of package quarryconfig: keys of
// this Config's own in configuration and fields of its own in code
// (Config{DSN: dsn, MaxConns: 20}), so the DSN sets no pool_* parameter.
// Reader opens a reader handle's pool with limits of its own (Reader)
// when its DSN is set. Open checks every setting.
type Config struct {
	DSN                         string `config:"dsn" sensitive:"true" desc:"PostgreSQL connection string: a postgres:// URL or a keyword/value string; required when the application runs on PostgreSQL"`
	ContainmentMaxValues        int    `config:"containment_max_values" default:"0" desc:"Largest $in set a jsonb path compares by containment; 0 is filtersql.DefaultContainmentMaxValues, negative compares none"`
	MaxAttempts                 int    `config:"max_attempts" default:"1" validate:"min=1" desc:"Most times a write or a one-snapshot list in a transaction of its own, or a Provider.Transact function, runs, its first attempt included: again after a serialization failure (40001) or a deadlock (40P01), and a list after a COMMIT whose outcome is unknown too; 1 never retries"`
	quarryconfig.ProviderConfig `config:",squash"`
	quarryconfig.PoolSettings   `config:",squash"`
	// Reader is the pool of a read replica the reads outside a transaction
	// run on (Reader): reader.dsn, and its own limits, reader.max_conns
	// and the rest.
	Reader quarryconfig.ReaderSettings `config:"reader"`
}

// Database is the provider Open opened and the pools under it: Provider,
// the provider to build resources on (quarry.New); Pool, for the
// application's own SQL on it (its schema, its own statements, a
// transaction it shares with quarry through Tx); Reader, the reader
// handle's pool, nil without one; Ping, a readiness probe of both; and
// Close, which closes them once the work on them is done, waiting for every
// connection in use to be released.
type Database struct {
	pgxconn.Pools
	provider *quarry.Provider
}

// A Database value, as Open's caller may hold it, is a
// quarryprovider.Database.
var _ quarryprovider.Database = Database{}

// Provider is the provider to build resources on (quarry.New).
func (d Database) Provider() *quarry.Provider { return d.provider }

// Choice is the PostgreSQL provider opened from cfg and opts (Open), for
// quarryprovider.Open to choose among the providers a binary links.
func Choice(cfg Config, opts ...Option) quarryprovider.Choice {
	choice := quarryprovider.Choice{Name: Name, Open: func(ctx context.Context) (quarryprovider.Database, error) {
		db, err := Open(ctx, cfg, opts...)
		if err != nil {
			return nil, err
		}
		return db, nil
	}}
	return choice
}

// Open opens a pool on the database cfg.DSN names, with the limits cfg
// sets, one on cfg.Reader.DSN's with its own when it is set, and the
// provider on them (New, Reader) under ctx, configured by cfg and then by
// opts, such as Observer. It refuses, naming the setting, an empty DSN,
// one of another database or one pgx does not read, a DSN that sets the
// pool's limits, or a session timeout cfg sets, and a setting out of its
// range. A zero setting is its default (Config). Errors never quote a DSN.
// A failure closes the pools Open opened.
// An explicit Reader takes precedence over cfg.Reader. Open validates
// the configuration but opens no additional reader and leaves the
// supplied pool under the caller's ownership.
func Open(ctx context.Context, cfg Config, opts ...Option) (*Database, error) {
	cfg = cfg.withDefaults()
	poolConfig, err := cfg.pool()
	if err != nil {
		return nil, err
	}
	var readerConfig *pgxpool.Config
	if cfg.Reader.DSN != "" {
		readerConfig, err = poolFor(cfg.Reader.DSN, cfg.ProviderConfig, cfg.Reader.PoolSettings, pgxconn.ReaderPrefix)
		if err != nil {
			return nil, err
		}
	}
	configured := []Option{
		ContainmentMaxValues(cfg.ContainmentMaxValues),
		cfg.settings(),
	}
	resolved := resolveOptions(append(configured, opts...))
	pools, provider, err := pgxconn.Open(ctx, "quarrypgx", poolConfig, readerConfig, resolved.Settings, func(ctx context.Context, pool, reader *pgxpool.Pool) (*quarry.Provider, error) {
		if reader != nil {
			resolved.Reader, resolved.ReaderSet = reader, true
		}
		provider, newErr := resolved.newProvider(ctx, pool)
		return provider, newErr
	})
	if err != nil {
		return nil, err
	}
	opened := &Database{Pools: pools, provider: provider}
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

// pool is the pool configuration for cfg.DSN with cfg's limits. A DSN pgx
// cannot read is refused without pgx's error, which quotes it.
func (cfg Config) pool() (*pgxpool.Config, error) {
	if cfg.DSN == "" {
		err := errors.New("quarrypgx: dsn: empty")
		return nil, err
	}
	err := pgxconn.CheckConfig("quarrypgx", cfg.ProviderConfig, cfg.MaxAttempts)
	if err != nil {
		return nil, err
	}
	poolConfig, err := poolFor(cfg.DSN, cfg.ProviderConfig, cfg.PoolSettings, "")
	return poolConfig, err
}

// poolFor is the pool configuration for dsn with settings, each named in a
// refusal by its configuration key under prefix (pgxconn.PoolConfig).
func poolFor(dsn string, provider quarryconfig.ProviderConfig, settings quarryconfig.PoolSettings, prefix string) (*pgxpool.Config, error) {
	kind, kindErr := dialect.KindOfDSN(dsn)
	switch {
	case kindErr == nil && kind == dialect.KindCockroach:
		err := fmt.Errorf("quarrypgx: %sdsn: a %s connection string; open CockroachDB with quarrycrdb", prefix, kind)
		return nil, err
	case kindErr == nil && kind != dialect.KindPostgres:
		err := fmt.Errorf("quarrypgx: %sdsn: a %s connection string", prefix, kind)
		return nil, err
	}
	// A URL of another scheme is refused as KindOfDSN names it; pgx reads
	// the keyword/value form, which KindOfDSN does not judge.
	_, isURL := dialect.URLScheme(dsn)
	if isURL && kindErr != nil {
		err := fmt.Errorf("quarrypgx: %sdsn: %w", prefix, kindErr)
		return nil, err
	}
	poolConfig, err := pgxconn.PoolConfig(dsn, provider, settings, prefix)
	if err != nil {
		err = fmt.Errorf("quarrypgx: %w", err)
		return nil, err
	}
	return poolConfig, nil
}
