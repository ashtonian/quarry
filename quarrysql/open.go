package quarrysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/quarryprovider"
)

// Config sets up the SQLite database Open opens. Its tags are
// github.com/ashtonian/pkg/config's. A zero setting takes its default
// whichever way the Config was built, loaded through config or written in
// code, so Config{DSN: "./app.db"} opens with every default and Config{}
// opens an in-memory database. BusyTimeout and StatementCacheSize, whose
// defaults are not zero, take a negative value for none. Open checks every
// setting. Open begins every transaction IMMEDIATE (_txlock=immediate),
// the application's own on DB() included, the write transaction an update
// that reads before it writes needs, and sets the busy timeout and the
// enforcement of the schema's foreign keys (PRAGMA foreign_keys), which
// carry out a has-many's OnDelete, on every connection. ReaderMaxOpenConns
// above 0 opens a read-only pool of the same file beside the database
// (Reader), whose connections take the DSN's parameters, begin their
// transactions DEFERRED and write nothing (PRAGMA query_only). The DSN sets
// none of these: Open refuses one that does, and sets them on a connection
// after the DSN's parameters, so they hold in any spelling the driver
// takes. Each connection of either pool keeps up to StatementCacheSize of
// the statements it prepares for the next run of the same SQL (Connector).
type Config struct {
	DSN              string        `config:"dsn" default:":memory:" validate:"required" sensitive:"true" desc:"SQLite database: a file path (absolute, ./ or ../, ending .db, .sqlite or .sqlite3), a file: URI or :memory:"`
	MaxOpenConns     int           `config:"max_open_conns" default:"1" validate:"min=1" desc:"Connections the database holds open, all kept idle and never recycled; an in-memory database without cache=shared is one database per connection and needs 1"`
	BusyTimeout      time.Duration `config:"busy_timeout" default:"5s" desc:"How long a statement waits for another connection's write lock before failing with SQLITE_BUSY; 0 takes the default and a negative value fails at once"`
	SettleTimeout    time.Duration `config:"settle_timeout" default:"10s" validate:"gt=0" desc:"Bound on each statement that settles a write in a transaction the application holds (savepoint release and rollback)"`
	CatalogTimeout   time.Duration `config:"catalog_timeout" default:"5s" validate:"gt=0" desc:"Bound on each read of the database's catalog that checks the tables, unique constraints and has-many rules the resources declare (Provider.Check, or a resource's first request), and its only bound: the read answers every request waiting on it"`
	SkipCatalogCheck bool          `config:"skip_catalog_check" default:"false" desc:"Read no catalog, for a database whose schema the connection cannot inspect: no table, declared unique constraint or has-many rule is checked (SkipCatalogCheck)"`
	NoForeignKeys    bool          `config:"no_foreign_keys" default:"false" desc:"Open connections that enforce no foreign key (PRAGMA foreign_keys off); the catalog check then refuses every has-many whose OnDelete is not Orphan"`
	// ReaderMaxOpenConns sizes the read-only pool Open opens on the
	// database's file for reads outside a transaction (Reader).
	ReaderMaxOpenConns int `config:"reader_max_open_conns" default:"0" validate:"min=0" desc:"Connections of a read-only pool on the database's file that lists, facets and gets outside a transaction read on, all kept idle and never recycled; 0 opens none and every read runs on the writer. Pays off on a file in WAL mode, where reads and the writer never wait for each other"`
	// StatementCacheSize bounds the prepared statements each connection
	// keeps, the writer's and the reader's (Connector).
	StatementCacheSize int `config:"statement_cache_size" default:"128" desc:"Prepared statements each connection, the writer's and the reader's, keeps for the next run of the same SQL, the least recently run finalized to keep another; 0 takes the default and a negative value keeps none"`
}

// The defaults of the settings no exported constant holds, as their default
// tags give them.
const (
	defaultDSN          = ":memory:"
	defaultMaxOpenConns = 1
	defaultBusyTimeout  = 5 * time.Second
)

// withDefaults is cfg with each zero setting at its default: the Config
// github.com/ashtonian/pkg/config loads from the same settings.
func (cfg Config) withDefaults() Config {
	if cfg.DSN == "" {
		cfg.DSN = defaultDSN
	}
	if cfg.MaxOpenConns == 0 {
		cfg.MaxOpenConns = defaultMaxOpenConns
	}
	if cfg.BusyTimeout == 0 {
		cfg.BusyTimeout = defaultBusyTimeout
	}
	if cfg.SettleTimeout == 0 {
		cfg.SettleTimeout = core.DefaultSettleTimeout
	}
	if cfg.CatalogTimeout == 0 {
		cfg.CatalogTimeout = core.DefaultCatalogTimeout
	}
	if cfg.StatementCacheSize == 0 {
		cfg.StatementCacheSize = DefaultStatementCacheSize
	}
	return cfg
}

// busyWait is how long a connection waits for the write lock: cfg's busy
// timeout, none for a negative one.
func (cfg Config) busyWait() time.Duration {
	wait := max(cfg.BusyTimeout, 0)
	return wait
}

// statementCache is how many statements a connection keeps: cfg's
// statement cache size, none for a negative one.
func (cfg Config) statementCache() int {
	size := max(cfg.StatementCacheSize, 0)
	return size
}

// Database is the provider Open opened and the SQLite database under it,
// with the reader handle's pool when one was opened.
type Database struct {
	provider *quarry.Provider
	db       *sql.DB
	// connector opened db's connections.
	connector *Connector
	// Only a reader opened here has a connector and is ours to close.
	reader          *sql.DB
	readerConnector *Connector
}

// Provider is the provider to build resources on (quarry.New).
func (d *Database) Provider() *quarry.Provider { return d.provider }

// DB is the database, for the application's own SQL on it: its schema, its
// own statements, a transaction it shares with quarry (Tx). Its
// connections are a Connector's.
func (d *Database) DB() *sql.DB { return d.db }

// Reader is the reader handle's pool, for the application's own reads on
// it. It returns the supplied Reader if any, or nil without a reader.
func (d *Database) Reader() *sql.DB { return d.reader }

// Statements counts how the statements run on the database's connections,
// including a reader opened here but excluding a supplied Reader, were served
// (Connector.Statements).
func (d *Database) Statements() StatementStats {
	stats := d.connector.Statements()
	if d.readerConnector == nil {
		return stats
	}
	readerStats := d.readerConnector.Statements()
	stats = stats.add(readerStats)
	return stats
}

// Ping checks that the database answers, and its reader when one was
// opened, for a readiness probe.
func (d *Database) Ping(ctx context.Context) error {
	err := d.db.PingContext(ctx)
	if err != nil {
		err = fmt.Errorf("quarrysql: pinging the database: %w", err)
		return err
	}
	if d.reader == nil {
		return nil
	}
	err = d.reader.PingContext(ctx)
	if err != nil {
		err = fmt.Errorf("quarrysql: pinging the reader: %w", err)
		return err
	}
	return nil
}

// Close closes only the pools opened by Open.
func (d *Database) Close() error {
	var owned *sql.DB
	if d.readerConnector != nil {
		owned = d.reader
	}
	err := closeAll(d.db, owned)
	return err
}

// closeAll closes db and reader, nil for none.
func closeAll(db, reader *sql.DB) error {
	err := db.Close()
	if err != nil {
		err = fmt.Errorf("quarrysql: closing the database: %w", err)
	}
	if reader == nil {
		return err
	}
	readerErr := reader.Close()
	if readerErr != nil {
		readerErr = fmt.Errorf("quarrysql: closing the reader: %w", readerErr)
	}
	joined := errors.Join(err, readerErr)
	return joined
}

// Choice is the SQLite provider opened from cfg and opts (Open), for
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

// ownedSetting is what Open sets and a DSN may not: the driver's parameters
// that set it, the PRAGMA a _pragma parameter sets it by, "" for none, and
// what sets it instead.
type ownedSetting struct {
	params []string
	pragma string
	setBy  string
}

// ownedSettings are what Open sets, in the order it refuses them.
func ownedSettings() []ownedSetting {
	settings := []ownedSetting{
		{params: []string{"_txlock"}, setBy: "every transaction begins IMMEDIATE"},
		{params: []string{"_busy_timeout", "_timeout"}, pragma: "busy_timeout", setBy: "the busy_timeout setting"},
		{params: []string{"_foreign_keys", "_fk"}, pragma: "foreign_keys", setBy: "the no_foreign_keys setting"},
		{params: []string{"_query_only"}, pragma: "query_only", setBy: "reader_max_open_conns opens the connections that write nothing"},
	}
	return settings
}

// refuseOwned refuses a DSN's parameters that set what Open sets, and a
// _pragma value that is more than one PRAGMA, for the operator to be told
// rather than overridden: a spelling it does not know is overridden all the
// same (connectionPragmas).
func refuseOwned(params url.Values) error {
	settings := ownedSettings()
	for _, setting := range settings {
		for _, param := range setting.params {
			if params.Has(param) {
				err := fmt.Errorf("quarrysql: dsn: %s: Open sets it (%s)", param, setting.setBy)
				return err
			}
		}
	}
	for _, value := range params["_pragma"] {
		// The driver runs the value as SQL text, and only a ; starts
		// another statement in it. No PRAGMA worth setting holds one.
		if strings.Contains(value, ";") {
			err := errors.New("quarrysql: dsn: _pragma: a value holds a ;, after which the SQLite driver would run another statement; write one PRAGMA in each _pragma, without a ;")
			return err
		}
		name := pragmaName(value)
		for _, setting := range settings {
			if setting.pragma != "" && setting.pragma == name {
				err := fmt.Errorf("quarrysql: dsn: _pragma=%s: Open sets it (%s)", name, setting.setBy)
				return err
			}
		}
	}
	return nil
}

// pragmaName is the PRAGMA a _pragma value names, in lower case: what
// precedes its (value) or =value, without the schema or the quotes SQLite
// takes around it.
func pragmaName(value string) string {
	end := strings.IndexAny(value, "(=")
	if end >= 0 {
		value = value[:end]
	}
	schemaEnd := strings.LastIndex(value, ".")
	name := value[schemaEnd+1:]
	name = strings.TrimSpace(name)
	name = strings.Trim(name, "\"'`[]")
	name = strings.ToLower(name)
	return name
}

// connectionPragmas are the statements that set what Open sets on a
// connection, a reader's writing nothing. A Connector runs them once the
// driver has applied the DSN, whose parameters therefore override none.
func (cfg Config) connectionPragmas(reader bool) []string {
	busyTimeout := fmt.Sprintf("PRAGMA busy_timeout = %d", cfg.busyWait().Milliseconds())
	foreignKeys := fmt.Sprintf("PRAGMA foreign_keys = %t", !cfg.NoForeignKeys)
	queryOnly := fmt.Sprintf("PRAGMA query_only = %t", reader)
	pragmas := []string{busyTimeout, foreignKeys, queryOnly}
	return pragmas
}

// Open opens the SQLite database cfg.DSN names through a Connector, with
// quarry's SQL functions registered (Register), and the connection limits
// and statement cache cfg sets, a read-only pool of its file when
// cfg.ReaderMaxOpenConns is above 0, and the provider on them (New,
// Reader) under ctx, configured by cfg and then by opts, such as
// Observer. It refuses, naming the setting, a DSN of another database or
// of a form the driver does not open, a DSN that sets what Open sets or
// whose _pragma holds more than one statement, a reader of an in-memory
// database, and a setting out of its range. A zero setting is its default
// (Config). Errors never quote the DSN. A failure closes what Open opened.
// An explicit Reader takes precedence over ReaderMaxOpenConns. Open
// validates the configuration but opens no additional reader and leaves the
// supplied pool to the caller.
func Open(ctx context.Context, cfg Config, opts ...Option) (*Database, error) {
	cfg = cfg.withDefaults()
	dsns, err := cfg.dsn()
	if err != nil {
		return nil, err
	}
	err = Register()
	if err != nil {
		return nil, err
	}
	db, connector, err := openPool(dsns.writer, cfg.MaxOpenConns, cfg.statementCache(), cfg.connectionPragmas(false))
	if err != nil {
		err = fmt.Errorf("quarrysql: opening the database: %w", err)
		return nil, err
	}
	configured := []Option{SettleTimeout(cfg.SettleTimeout), CatalogTimeout(cfg.CatalogTimeout)}
	if cfg.SkipCatalogCheck {
		configured = append(configured, SkipCatalogCheck())
	}
	resolved := resolveOptions(append(configured, opts...))
	var reader *sql.DB
	var readerConnector *Connector
	if dsns.reader != "" && !resolved.readerSet {
		reader, readerConnector, err = openPool(dsns.reader, cfg.ReaderMaxOpenConns, cfg.statementCache(), cfg.connectionPragmas(true))
		if err != nil {
			err = fmt.Errorf("quarrysql: opening the reader: %w", err)
			err = errors.Join(err, closeAll(db, nil))
			return nil, err
		}
		resolved.reader, resolved.readerSet = reader, true
	}
	p, err := resolved.newProvider(ctx, db, MinSQLiteVersion)
	if err != nil {
		err = errors.Join(err, closeAll(db, reader))
		return nil, err
	}
	opened := &Database{provider: p, db: db, connector: connector, reader: resolved.reader, readerConnector: readerConnector}
	return opened, nil
}

// openPool opens dsn through a Connector with conns connections, each set
// up by pragmas and keeping up to cacheSize statements. SQLite's
// connections are in-process handles on a file, with no server session or
// network path to refresh, and an in-memory database lives only while a
// connection to it is open: every connection stays.
func openPool(dsn string, conns, cacheSize int, pragmas []string) (*sql.DB, *Connector, error) {
	connector, err := newConnector(dsn, cacheSize, pragmas)
	if err != nil {
		return nil, nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, connector, nil
}

// openDSNs are the DSNs Open opens: the writer's, and the reader's, ""
// for no reader.
type openDSNs struct {
	writer, reader string
}

// dsn checks cfg, whose zero settings hold their defaults (withDefaults),
// and returns the DSNs the driver opens: cfg.DSN with the busy timeout and
// IMMEDIATE transactions, and, when cfg.ReaderMaxOpenConns is above 0,
// cfg.DSN with the busy timeout and DEFERRED transactions.
func (cfg Config) dsn() (openDSNs, error) {
	switch {
	case cfg.MaxOpenConns < 1:
		err := fmt.Errorf("quarrysql: max_open_conns: %d: must be at least 1", cfg.MaxOpenConns)
		return openDSNs{}, err
	case cfg.SettleTimeout <= 0:
		err := fmt.Errorf("quarrysql: settle_timeout: %s: must be positive", cfg.SettleTimeout)
		return openDSNs{}, err
	case cfg.CatalogTimeout <= 0:
		err := fmt.Errorf("quarrysql: catalog_timeout: %s: must be positive", cfg.CatalogTimeout)
		return openDSNs{}, err
	case cfg.ReaderMaxOpenConns < 0:
		err := fmt.Errorf("quarrysql: reader_max_open_conns: %d: must not be negative", cfg.ReaderMaxOpenConns)
		return openDSNs{}, err
	}
	kind, err := dialect.KindOfDSN(cfg.DSN)
	if err != nil {
		err = fmt.Errorf("quarrysql: dsn: %w", err)
		return openDSNs{}, err
	}
	if kind != dialect.KindSQLite {
		err = fmt.Errorf("quarrysql: dsn: a %s connection string", kind)
		return openDSNs{}, err
	}
	// The driver splits the name from its parameters at the first ?, and
	// opens anything but a file: URI as a file name.
	if strings.HasPrefix(cfg.DSN, `\\?\`) {
		err = errors.New(`quarrysql: dsn: an extended-length path (\\?\), which the SQLite driver splits at its ?; write the path without the prefix`)
		return openDSNs{}, err
	}
	name, query, _ := strings.Cut(cfg.DSN, "?")
	scheme, _, isURL := strings.Cut(name, "://")
	if isURL && (strings.EqualFold(scheme, "sqlite") || strings.EqualFold(scheme, "sqlite3")) {
		err = fmt.Errorf("quarrysql: dsn: a %s:// URL, which the SQLite driver opens as a file name; write the path or a file: URI", scheme)
		return openDSNs{}, err
	}
	params, err := url.ParseQuery(query)
	if err != nil {
		err = errors.New("quarrysql: dsn: its parameters are no URL query")
		return openDSNs{}, err
	}
	err = refuseOwned(params)
	if err != nil {
		return openDSNs{}, err
	}
	memory := inMemory(name, params)
	sharedCache := params.Get("cache") == "shared"
	// The driver cuts the parameters off any other name before SQLite, whose
	// own cache=shared is, reads it.
	isURI := strings.HasPrefix(name, "file:")
	if cfg.MaxOpenConns > 1 && sharedCache && !isURI {
		err = fmt.Errorf("quarrysql: max_open_conns: %d: the DSN's cache=shared takes effect only in a file: URI; write file::memory:?cache=shared, or file:<path>?cache=shared for a file", cfg.MaxOpenConns)
		return openDSNs{}, err
	}
	if cfg.MaxOpenConns > 1 && memory && !sharedCache {
		err = fmt.Errorf("quarrysql: max_open_conns: %d: the DSN names an in-memory database without cache=shared, a database per connection; keep 1", cfg.MaxOpenConns)
		return openDSNs{}, err
	}
	if cfg.ReaderMaxOpenConns > 0 && memory {
		err = fmt.Errorf("quarrysql: reader_max_open_conns: %d: the DSN names an in-memory database, which no other pool shares as a file; keep 0", cfg.ReaderMaxOpenConns)
		return openDSNs{}, err
	}
	// The busy timeout is a connection's PRAGMA too (connectionPragmas). The
	// DSN carries it for the DSN's own PRAGMAs, which the driver runs first
	// and which can wait for a lock, as a change of journal mode does.
	busyTimeout := strconv.FormatInt(cfg.busyWait().Milliseconds(), 10)
	params.Set("_busy_timeout", busyTimeout)
	var dsns openDSNs
	if cfg.ReaderMaxOpenConns > 0 {
		params.Set("_txlock", "deferred")
		dsns.reader = name + "?" + params.Encode()
	}
	params.Set("_txlock", "immediate")
	dsns.writer = name + "?" + params.Encode()
	return dsns, nil
}

// inMemory reports whether a SQLite DSN, split into its name and its
// parameters, names an in-memory database: :memory:, or a file: URI of it
// or with mode=memory (SQLite's in-memory databases). Without
// cache=shared, each connection opens a database of its own.
func inMemory(name string, params url.Values) bool {
	memory := name == ":memory:" || name == "file::memory:" ||
		(strings.HasPrefix(name, "file:") && params.Get("mode") == "memory")
	return memory
}
