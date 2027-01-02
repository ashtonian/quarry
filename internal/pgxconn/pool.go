package pgxconn

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
	defaultPingIdleTime          = time.Second
)

// The execution settings' defaults, as their default tags give them: pgx's own.
const (
	defaultQueryExecMode            = quarryconfig.QueryExecModeCacheStatement
	defaultStatementCacheCapacity   = 512
	defaultDescriptionCacheCapacity = 512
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
	if s.PingIdleTime == 0 {
		s.PingIdleTime = defaultPingIdleTime
	}
	return s
}

// ExecutionDefaults is s with each zero setting at its default, as PoolDefaults
// is a pool's.
func ExecutionDefaults(s quarryconfig.ExecutionSettings) quarryconfig.ExecutionSettings {
	if s.DefaultQueryExecMode == "" {
		s.DefaultQueryExecMode = defaultQueryExecMode
	}
	if s.StatementCacheCapacity == 0 {
		s.StatementCacheCapacity = defaultStatementCacheCapacity
	}
	if s.DescriptionCacheCapacity == 0 {
		s.DescriptionCacheCapacity = defaultDescriptionCacheCapacity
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
	case s.MinIdleConns < 0 || s.MinIdleConns > s.MaxConns:
		err := fmt.Errorf("%smin_idle_conns: %d: must be from 0 to %smax_conns (%d)", prefix, s.MinIdleConns, prefix, s.MaxConns)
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
	case s.PingIdleTime <= 0:
		err := fmt.Errorf("%sping_idle_time: %s: must be positive", prefix, s.PingIdleTime)
		return err
	case s.PingTimeout < 0:
		err := fmt.Errorf("%sping_timeout: %s: must not be negative", prefix, s.PingTimeout)
		return err
	}
	return nil
}

// checkCaches refuses a cache capacity of s out of its range, naming it by its
// configuration key. The settings' zeros hold their defaults by then
// (ExecutionDefaults).
func checkCaches(s quarryconfig.ExecutionSettings) error {
	switch {
	case s.StatementCacheCapacity < 1:
		err := fmt.Errorf("statement_cache_capacity: %d: must be at least 1", s.StatementCacheCapacity)
		return err
	case s.DescriptionCacheCapacity < 1:
		err := fmt.Errorf("description_cache_capacity: %d: must be at least 1", s.DescriptionCacheCapacity)
		return err
	}
	return nil
}

// execMode is pgx's execution mode of name, and refuses a name of none.
func execMode(name quarryconfig.QueryExecMode) (pgx.QueryExecMode, error) {
	switch name {
	case quarryconfig.QueryExecModeCacheStatement:
		return pgx.QueryExecModeCacheStatement, nil
	case quarryconfig.QueryExecModeCacheDescribe:
		return pgx.QueryExecModeCacheDescribe, nil
	case quarryconfig.QueryExecModeDescribeExec:
		return pgx.QueryExecModeDescribeExec, nil
	case quarryconfig.QueryExecModeExec:
		return pgx.QueryExecModeExec, nil
	case quarryconfig.QueryExecModeSimpleProtocol:
		return pgx.QueryExecModeSimpleProtocol, nil
	}
	err := fmt.Errorf("default_query_exec_mode: %q: must be cache_statement, cache_describe, describe_exec, exec or simple_protocol", name)
	return 0, err
}

// ReaderPrefix is the configuration key a reader's settings sit under, as
// their refusals name them.
const ReaderPrefix = "reader."

// sessionTimeout is a bound the server keeps on a session, 0 for its own
// default. Its setting's configuration key is its parameter's name.
type sessionTimeout struct {
	parameter string
	bound     time.Duration
}

// sessionTimeouts are the bounds c sets on every session.
func sessionTimeouts(c quarryconfig.ProviderConfig) []sessionTimeout {
	timeouts := []sessionTimeout{
		{parameter: "statement_timeout", bound: c.StatementTimeout},
		{parameter: "idle_in_transaction_session_timeout", bound: c.IdleInTransactionSessionTimeout},
		{parameter: "lock_timeout", bound: c.LockTimeout},
		{parameter: "transaction_timeout", bound: c.TransactionTimeout},
	}
	return timeouts
}

// optionParameter is a session parameter set among a connection's
// command-line options, the startup parameter options: -c name=value or
// --name=value.
var optionParameter = regexp.MustCompile(`(?:^|\s)(?:-c\s*|--)([\w-]+)=`)

// sets reports whether startup, a connection's startup parameters, sets the
// session parameter name, itself or among its options. The server reads a
// parameter's name whatever its case, and a dash among the options' as an
// underscore.
func sets(startup map[string]string, name string) bool {
	for parameter, value := range startup {
		if strings.EqualFold(parameter, name) {
			return true
		}
		if parameter != "options" {
			continue
		}
		for _, option := range optionParameter.FindAllStringSubmatch(value, -1) {
			given := strings.ReplaceAll(option[1], "-", "_")
			if strings.EqualFold(given, name) {
				return true
			}
		}
	}
	return false
}

// poolKeyPrefix starts every DSN key pgxpool reads.
const poolKeyPrefix = "pool_"

// settingOf is the setting that holds what a DSN's key sets, a pool's own under
// prefix, and "" for a key no setting holds.
func settingOf(key, prefix string) string {
	switch key {
	case "default_query_exec_mode", "statement_cache_capacity", "description_cache_capacity":
		return key
	case "pool_max_conns", "pool_min_conns", "pool_min_idle_conns",
		"pool_max_conn_lifetime", "pool_max_conn_lifetime_jitter", "pool_max_conn_idle_time",
		"pool_health_check_period", "pool_ping_timeout":
		setting := prefix + strings.TrimPrefix(key, poolKeyPrefix)
		return setting
	}
	return ""
}

// refuseOwned refuses a DSN that sets what a setting does, naming the setting,
// so each is set in one place. given is the DSN as pgconn reads it: with the
// service file it names and the PG* variables behind it, and with the keys pgx
// and pgxpool read still among its session parameters.
func refuseOwned(given *pgconn.Config, prefix string) error {
	if given.ConnectTimeout != 0 {
		err := fmt.Errorf("%sdsn: connect_timeout: set it with the %sconnect_timeout setting, not in the DSN, its service file or PGCONNECT_TIMEOUT", prefix, prefix)
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(given.RuntimeParams)) {
		setting := settingOf(key, prefix)
		if setting != "" {
			err := fmt.Errorf("%sdsn: %s: set it with the %s setting", prefix, key, setting)
			return err
		}
		// The server would refuse it as a session parameter, or ignore it.
		if strings.HasPrefix(key, poolKeyPrefix) {
			err := fmt.Errorf("%sdsn: %s: a pool parameter pgx does not know", prefix, key)
			return err
		}
	}
	return nil
}

// PoolConfig is the pool configuration for dsn, a connection string pgx
// reads, with settings as the pool's limits, each named in a refusal by its
// configuration key under prefix ("" for the writer's, ReaderPrefix for a
// reader's), and its connections opened as connection has them. It refuses a
// setting out of its range and a DSN that sets what the settings do, so each is
// set in one place (refuseOwned), and a session timeout the DSN sets beside its
// setting. A DSN pgx cannot read is refused without pgx's error, which quotes
// it.
func PoolConfig(dsn string, connection Connection, settings quarryconfig.PoolSettings, prefix string) (*pgxpool.Config, error) {
	err := checkPool(settings, prefix)
	if err != nil {
		return nil, err
	}
	mode, err := execMode(connection.Execution.DefaultQueryExecMode)
	if err != nil {
		return nil, err
	}
	err = checkCaches(connection.Execution)
	if err != nil {
		return nil, err
	}
	errUnread := fmt.Errorf("%sdsn: not a PostgreSQL connection string pgx reads", prefix)
	given, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return nil, errUnread
	}
	err = refuseOwned(given, prefix)
	if err != nil {
		return nil, err
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errUnread
	}
	poolConfig.MaxConns = settings.MaxConns
	poolConfig.MinConns = settings.MinConns
	poolConfig.MinIdleConns = settings.MinIdleConns
	poolConfig.MaxConnLifetime = settings.MaxConnLifetime
	poolConfig.MaxConnLifetimeJitter = max(settings.MaxConnLifetimeJitter, 0)
	poolConfig.MaxConnIdleTime = settings.MaxConnIdleTime
	poolConfig.HealthCheckPeriod = settings.HealthCheckPeriod
	poolConfig.PingTimeout = settings.PingTimeout
	poolConfig.ShouldPing = func(_ context.Context, acquired pgxpool.ShouldPingParams) bool {
		idled := acquired.IdleDuration > settings.PingIdleTime
		return idled
	}
	conn := poolConfig.ConnConfig
	conn.ConnectTimeout = settings.ConnectTimeout
	conn.DefaultQueryExecMode = mode
	conn.StatementCacheCapacity = connection.Execution.StatementCacheCapacity
	conn.DescriptionCacheCapacity = connection.Execution.DescriptionCacheCapacity
	for _, timeout := range sessionTimeouts(connection.Provider) {
		if timeout.bound == 0 {
			continue
		}
		if sets(conn.RuntimeParams, timeout.parameter) {
			err = fmt.Errorf("%sdsn: %s: the %s setting sets it too; set it in one of them", prefix, timeout.parameter, timeout.parameter)
			return nil, err
		}
		// Both databases read a bare number as milliseconds.
		conn.RuntimeParams[timeout.parameter] = strconv.FormatInt(timeout.bound.Milliseconds(), 10)
	}
	err = connection.hook(poolConfig, prefix)
	if err != nil {
		return nil, err
	}
	return poolConfig, nil
}

// Hooks are what an application gives the connections of the pools Open opens
// that neither a setting nor a DSN carries, which each provider package's
// PoolOption functions set. A nil one leaves what the DSN has.
type Hooks struct {
	Tracer        pgx.QueryTracer
	BeforeConnect func(ctx context.Context, config *pgx.ConnConfig) error
	AfterConnect  func(ctx context.Context, conn *pgx.Conn) error
	TLS           *tls.Config
	Dial          pgconn.DialFunc
	Lookup        pgconn.LookupFunc
}

// Connection is what the connections of both pools Open opens share: the
// session timeouts among the provider's settings, how pgx runs a statement, and
// the application's hooks.
type Connection struct {
	Provider  quarryconfig.ProviderConfig
	Execution quarryconfig.ExecutionSettings
	Hooks     Hooks
}

// hook sets c's hooks on config, which holds its settings by then. prefix
// starts the names of the pool's own settings and of its DSN.
//
// BeforeConnect and AfterConnect each run within connect_timeout: pgxpool opens
// a connection under no deadline of the request that waits for it, so one that
// never returned would hold its place in the pool for good.
func (c Connection) hook(config *pgxpool.Config, prefix string) error {
	conn := config.ConnConfig
	conn.Tracer = c.Hooks.Tracer
	if c.Hooks.Dial != nil {
		conn.DialFunc = c.Hooks.Dial
	}
	if c.Hooks.Lookup != nil {
		conn.LookupFunc = c.Hooks.Lookup
	}
	if c.Hooks.TLS != nil {
		err := requireTLS(conn, c.Hooks.TLS)
		if err != nil {
			err = fmt.Errorf("%sdsn: %w", prefix, err)
			return err
		}
	}
	if c.Hooks.AfterConnect != nil {
		config.AfterConnect = func(ctx context.Context, opened *pgx.Conn) error {
			ctx, cancel := context.WithTimeout(ctx, conn.ConnectTimeout)
			defer cancel()
			err := c.Hooks.AfterConnect(ctx, opened)
			return err
		}
	}
	if c.Hooks.BeforeConnect != nil {
		config.BeforeConnect = c.beforeConnect(conn.Copy(), prefix)
	}
	return nil
}

// beforeConnect runs the application's BeforeConnect and refuses a change it
// makes to what a setting holds on settled, which no configuration would show.
func (c Connection) beforeConnect(settled *pgx.ConnConfig, prefix string) func(context.Context, *pgx.ConnConfig) error {
	checked := func(ctx context.Context, opening *pgx.ConnConfig) error {
		ctx, cancel := context.WithTimeout(ctx, settled.ConnectTimeout)
		defer cancel()
		err := c.Hooks.BeforeConnect(ctx, opening)
		if err != nil {
			return err
		}
		setting := c.changedSetting(settled, opening, prefix)
		if setting != "" {
			err = fmt.Errorf("BeforeConnect: changed what the %s setting sets; set it there", setting)
			return err
		}
		return nil
	}
	return checked
}

// changedSetting is the setting whose value opening no longer has as settled
// does, a pool's own under prefix, and "" for none.
func (c Connection) changedSetting(settled, opening *pgx.ConnConfig, prefix string) string {
	switch {
	case opening.DefaultQueryExecMode != settled.DefaultQueryExecMode:
		return "default_query_exec_mode"
	case opening.StatementCacheCapacity != settled.StatementCacheCapacity:
		return "statement_cache_capacity"
	case opening.DescriptionCacheCapacity != settled.DescriptionCacheCapacity:
		return "description_cache_capacity"
	case opening.ConnectTimeout != settled.ConnectTimeout:
		setting := prefix + "connect_timeout"
		return setting
	}
	for _, timeout := range sessionTimeouts(c.Provider) {
		isSet := timeout.bound != 0
		if isSet && opening.RuntimeParams[timeout.parameter] != settled.RuntimeParams[timeout.parameter] {
			return timeout.parameter
		}
	}
	return ""
}

// requireTLS has conn reach every host it names over TCP under config alone: in
// place of what the DSN's ssl parameters ask for, and with no attempt without
// TLS, which sslmode prefer, pgx's default, and allow make. A host is verified
// as itself unless config names a ServerName, and one reached by direct
// negotiation offers the protocol that needs. A socket stays as it is. It
// refuses a DSN that turns TLS off.
func requireTLS(conn *pgx.ConnConfig, config *tls.Config) error {
	attempts := []*pgconn.FallbackConfig{{Host: conn.Host, Port: conn.Port, TLSConfig: conn.TLSConfig}}
	attempts = append(attempts, conn.Fallbacks...)
	kept := []*pgconn.FallbackConfig{}
	plain, secured := false, false
	for _, attempt := range attempts {
		network, _ := pgconn.NetworkAddress(attempt.Host, attempt.Port)
		switch {
		case network == "unix":
			kept = append(kept, attempt)
		case attempt.TLSConfig == nil:
			plain = true
		default:
			secured = true
			own := config.Clone()
			if own.ServerName == "" {
				own.ServerName = attempt.Host
			}
			if len(own.NextProtos) == 0 {
				own.NextProtos = attempt.TLSConfig.NextProtos
			}
			kept = append(kept, &pgconn.FallbackConfig{Host: attempt.Host, Port: attempt.Port, TLSConfig: own})
		}
	}
	// One sslmode holds for every host, so a DSN that turns TLS off makes no
	// attempt with it.
	if plain && !secured {
		err := errors.New("sslmode: disable, where TLSConfig requires TLS; set it in one of them")
		return err
	}
	conn.Host, conn.Port, conn.TLSConfig = kept[0].Host, kept[0].Port, kept[0].TLSConfig
	conn.Fallbacks = kept[1:]
	return nil
}
