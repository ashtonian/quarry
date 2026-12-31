package pgxconn

import (
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry/quarryconfig"
)

// The pool settings' defaults, as their default tags give them.
const (
	defaultMaxConns              = 10
	defaultMaxConnLifetime       = time.Hour
	defaultMaxConnLifetimeJitter = 5 * time.Minute
	defaultMaxConnIdleTime       = 30 * time.Minute
	defaultHealthCheckPeriod     = time.Minute
	defaultConnectTimeout        = 5 * time.Second
)

// PoolDefaults is s with each zero setting at its default: the settings
// github.com/ashtonian/pkg/config loads from the same values.
func PoolDefaults(s quarryconfig.PoolSettings) quarryconfig.PoolSettings {
	if s.MaxConns == 0 {
		s.MaxConns = defaultMaxConns
	}
	if s.MaxConnLifetime == 0 {
		s.MaxConnLifetime = defaultMaxConnLifetime
	}
	if s.MaxConnLifetimeJitter == 0 {
		s.MaxConnLifetimeJitter = defaultMaxConnLifetimeJitter
	}
	if s.MaxConnIdleTime == 0 {
		s.MaxConnIdleTime = defaultMaxConnIdleTime
	}
	if s.HealthCheckPeriod == 0 {
		s.HealthCheckPeriod = defaultHealthCheckPeriod
	}
	if s.ConnectTimeout == 0 {
		s.ConnectTimeout = defaultConnectTimeout
	}
	return s
}

// checkPool refuses a setting of s out of its range, naming it by its
// configuration key under prefix ("" for the writer's, ReaderPrefix for a
// reader's). The settings' zeros hold their defaults by then (PoolDefaults).
func checkPool(s quarryconfig.PoolSettings, prefix string) error {
	switch {
	case s.MaxConns < 1:
		err := fmt.Errorf("%smax_conns: %d: must be at least 1", prefix, s.MaxConns)
		return err
	case s.MinConns < 0 || s.MinConns > s.MaxConns:
		err := fmt.Errorf("%smin_conns: %d: must be from 0 to %smax_conns (%d)", prefix, s.MinConns, prefix, s.MaxConns)
		return err
	case s.MaxConnLifetime <= 0:
		err := fmt.Errorf("%smax_conn_lifetime: %s: must be positive", prefix, s.MaxConnLifetime)
		return err
	case s.MaxConnIdleTime <= 0:
		err := fmt.Errorf("%smax_conn_idle_time: %s: must be positive", prefix, s.MaxConnIdleTime)
		return err
	case s.HealthCheckPeriod <= 0:
		err := fmt.Errorf("%shealth_check_period: %s: must be positive", prefix, s.HealthCheckPeriod)
		return err
	case s.ConnectTimeout <= 0:
		err := fmt.Errorf("%sconnect_timeout: %s: must be positive", prefix, s.ConnectTimeout)
		return err
	}
	return nil
}

// ReaderPrefix is the configuration key a reader's settings sit under, as
// their refusals name them.
const ReaderPrefix = "reader."

// PoolConfig is the pool configuration for dsn, a connection string pgx
// reads, with settings as the pool's limits, each named in a refusal by its
// configuration key under prefix ("" for the writer's, ReaderPrefix for a
// reader's). It refuses a limit out of its range and a DSN that sets the
// pool's limits itself (pool_max_conns and the other pool_* parameters),
// so the settings are the one place they are set. A DSN pgx cannot read
// is refused without pgx's error, which quotes it.
func PoolConfig(dsn string, settings quarryconfig.PoolSettings, prefix string) (*pgxpool.Config, error) {
	err := checkPool(settings, prefix)
	if err != nil {
		return nil, err
	}
	errUnread := fmt.Errorf("%sdsn: not a PostgreSQL connection string pgx reads", prefix)
	connConfig, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errUnread
	}
	for param := range connConfig.RuntimeParams {
		if strings.HasPrefix(param, "pool_") {
			err = fmt.Errorf("%sdsn: %s: the pool is set by the %smax_conns, %smin_conns and other pool settings", prefix, param, prefix, prefix)
			return nil, err
		}
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errUnread
	}
	poolConfig.MaxConns = settings.MaxConns
	poolConfig.MinConns = settings.MinConns
	poolConfig.MaxConnLifetime = settings.MaxConnLifetime
	poolConfig.MaxConnLifetimeJitter = max(settings.MaxConnLifetimeJitter, 0)
	poolConfig.MaxConnIdleTime = settings.MaxConnIdleTime
	poolConfig.HealthCheckPeriod = settings.HealthCheckPeriod
	poolConfig.ConnConfig.ConnectTimeout = settings.ConnectTimeout
	return poolConfig, nil
}
