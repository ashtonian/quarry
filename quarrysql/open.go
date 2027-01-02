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
// opens an in-memory database. BusyTimeout, StatementCacheSize,
// WALAutocheckpoint and JournalSizeLimit, whose defaults are not zero, take a
// negative value for none. Open checks every setting.
//
// Open begins every transaction IMMEDIATE (_txlock=immediate), the
// application's own on DB() included, the write transaction an update that
// reads before it writes needs. On every connection it sets the busy timeout,
// the enforcement of the schema's foreign keys (PRAGMA foreign_keys), which
// carry out a has-many's OnDelete, and how SQLite keeps the file: JournalMode
// to JournalSizeLimit, whose defaults are SQLite's own. ReaderMaxOpenConns
// above 0 opens a read-only pool of the same file beside the database
// (Reader), whose connections take the DSN's parameters, begin their
// transactions DEFERRED and write nothing (PRAGMA query_only). The DSN sets
// none of these: Open refuses one that does, and sets them on a connection
// after the DSN's parameters, so they hold in any spelling the driver takes.
//
// Each connection of either pool keeps up to StatementCacheSize of the
// statements it prepares for the next run of the same SQL (Connector).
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
	// JournalMode is a property of the file where it is JournalModeWAL, and of
	// each connection otherwise. Zero leaves the file in the mode it has.
	JournalMode JournalMode `config:"journal_mode" validate:"omitempty,oneof=wal delete truncate persist memory" desc:"Where SQLite keeps what undoes a transaction (PRAGMA journal_mode): wal, where readers and the writer never wait for each other, or a rollback journal, where a reader's transaction holds a writer's commit: delete, truncate, persist or memory. Unset, the file keeps its mode, delete for a new one. An in-memory database has none to set"`
	Synchronous Synchronous `config:"synchronous" default:"full" validate:"oneof=off normal full extra" desc:"When SQLite waits for the disk (PRAGMA synchronous): full, at each commit; normal, in WAL mode only at a checkpoint, so a power loss can take the last commits; extra, as full and for the directory of a deleted rollback journal; off, never, so a power loss can corrupt the file"`
	CacheSize   int         `config:"cache_size" default:"-2000" desc:"Page cache of each connection (PRAGMA cache_size): KiB where negative, pages where positive; 0 takes the default, 2000 KiB"`
	MmapSize    int64       `config:"mmap_size" default:"0" validate:"min=0,max=2147418112" desc:"Most bytes of the file each connection reads through a memory map (PRAGMA mmap_size); 0 maps none. No effect on an in-memory database"`
	TempStore   TempStore   `config:"temp_store" default:"default" validate:"oneof=default file memory" desc:"Where temporary tables and indexes are kept, a large sort's among them (PRAGMA temp_store): file, memory, or the driver's default, which is file"`
	// WALAutocheckpoint and JournalSizeLimit bound the write-ahead log: how
	// far it grows, and how much of its file stays once it was copied back.
	WALAutocheckpoint int   `config:"wal_autocheckpoint" default:"1000" desc:"Pages the write-ahead log holds before a commit copies them back into the database (PRAGMA wal_autocheckpoint); 0 takes the default and a negative value never does, leaving it to the application"`
	JournalSizeLimit  int64 `config:"journal_size_limit" default:"-1" desc:"Most bytes the write-ahead log's file, or a persisted rollback journal's, keeps once its content is no longer needed (PRAGMA journal_size_limit); 0 takes the default, and a negative value sets no limit, so the file stays as large as it ever was"`
}

// The defaults of the settings no exported constant holds, as their default
// tags give them.
const (
	defaultDSN          = ":memory:"
	defaultMaxOpenConns = 1
	defaultBusyTimeout  = 5 * time.Second

	defaultCacheSize         = -2000
	defaultWALAutocheckpoint = 1000
	defaultJournalSizeLimit  = -1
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
	if cfg.Synchronous == "" {
		cfg.Synchronous = SynchronousFull
	}
	if cfg.CacheSize == 0 {
		cfg.CacheSize = defaultCacheSize
	}
	if cfg.TempStore == "" {
		cfg.TempStore = TempStoreDefault
	}
	if cfg.WALAutocheckpoint == 0 {
		cfg.WALAutocheckpoint = defaultWALAutocheckpoint
	}
	if cfg.JournalSizeLimit == 0 {
		cfg.JournalSizeLimit = defaultJournalSizeLimit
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
// alone takes, since New is given a database that is open.
type OpenOption interface {
	open(to *opening)
}

// opening is what Open's options make of it: New's options, and the driver the
// pools' connections are of.
type opening struct {
	options []Option
	// driver is OnDriver's, driverSet whether OnDriver was given.
	driver    *Driver
	driverSet bool
}

func (o Option) open(to *opening) { to.options = append(to.options, o) }

// PoolOption gives the connections of the pools Open opens, the database's own
// and the reader's alike, what neither a setting nor the DSN carries. The pool
// an application hands to Reader is its own, and takes none.
type PoolOption func(*opening)

func (o PoolOption) open(to *opening) { o(to) }

// OnDriver opens the connections on d, a driver of the application's own, in
// place of the package-level driver, which every database of the process
// shares. Its connection hooks run as a connection opens, before Open's
// settings are set on it, so those hold whatever a hook sets. Databases may
// share d. Open refuses a nil d.
func OnDriver(d *Driver) PoolOption {
	option := func(to *opening) { to.driver, to.driverSet = d, true }
	return option
}

// ownedSetting is what Open sets and a DSN may not: the driver's parameters
// that set it, none for a PRAGMA alone, the PRAGMA a _pragma parameter sets it
// by, "" for none, and what sets it instead.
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
		{params: []string{"_journal_mode", "_journal"}, pragma: "journal_mode", setBy: "the journal_mode setting"},
		{params: []string{"_synchronous", "_sync"}, pragma: "synchronous", setBy: "the synchronous setting"},
		{pragma: "cache_size", setBy: "the cache_size setting"},
		{pragma: "mmap_size", setBy: "the mmap_size setting"},
		{pragma: "temp_store", setBy: "the temp_store setting"},
		{pragma: "wal_autocheckpoint", setBy: "the wal_autocheckpoint setting"},
		{pragma: "journal_size_limit", setBy: "the journal_size_limit setting"},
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

// Open opens the SQLite database cfg.DSN names through a Connector, with
// quarry's SQL functions registered (Register, or OnDriver's driver), and the
// connection limits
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
func Open(ctx context.Context, cfg Config, opts ...OpenOption) (*Database, error) {
	cfg = cfg.withDefaults()
	chosen := opening{options: []Option{SettleTimeout(cfg.SettleTimeout), CatalogTimeout(cfg.CatalogTimeout)}}
	if cfg.SkipCatalogCheck {
		chosen.options = append(chosen.options, SkipCatalogCheck())
	}
	for _, opt := range opts {
		opt.open(&chosen)
	}
	if chosen.driverSet && chosen.driver == nil {
		err := errors.New("quarrysql: OnDriver: nil driver")
		return nil, err
	}
	dsns, err := cfg.dsn()
	if err != nil {
		return nil, err
	}
	db, connector, err := openPool(dsns.writer, cfg.MaxOpenConns, cfg.statementCache(), chosen.driver, cfg.connectionPragmas(false))
	if err != nil {
		err = fmt.Errorf("quarrysql: opening the database: %w", err)
		return nil, err
	}
	resolved := resolveOptions(chosen.options)
	var reader *sql.DB
	var readerConnector *Connector
	if dsns.reader != "" && !resolved.readerSet {
		reader, readerConnector, err = openPool(dsns.reader, cfg.ReaderMaxOpenConns, cfg.statementCache(), chosen.driver, cfg.connectionPragmas(true))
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

// openPool opens dsn through a Connector with conns connections of d, nil for
// the package-level driver, each set up by pragmas and keeping up to cacheSize
// statements. SQLite's
// connections are in-process handles on a file, with no server session or
// network path to refresh, and an in-memory database lives only while a
// connection to it is open: every connection stays.
func openPool(dsn string, conns, cacheSize int, d *Driver, pragmas []connectionPragma) (*sql.DB, *Connector, error) {
	connector, err := newConnector(dsn, cacheSize, d, pragmas)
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
	err := cfg.checkPragmas()
	if err != nil {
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
	if memory && cfg.JournalMode != "" && cfg.JournalMode != JournalModeMemory {
		err = fmt.Errorf("quarrysql: journal_mode: %s: the DSN names an in-memory database, which keeps its journal in memory; leave it unset", cfg.JournalMode)
		return openDSNs{}, err
	}
	// The busy timeout is a connection's PRAGMA too (connectionPragmas). The
	// DSN carries it for the DSN's own PRAGMAs, which the driver runs first
	// and which can wait for a lock, as one that reads the schema does.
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
