//go:build integration

package kit

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/filter/filtertest"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/patch"
)

// Kind is the database an Engine is.
type Kind string

const (
	// SQLite is an in-memory SQLite database.
	SQLite Kind = "sqlite"
	// Postgres is a fresh schema of the PostgreSQL test server.
	Postgres Kind = "postgres"
	// Cockroach is a fresh schema of the CockroachDB test server, which
	// reads PostgreSQL's SQL with the differences filtersql.Cockroach
	// renders.
	Cockroach Kind = "cockroachdb"
)

// Kinds are the kinds of engine Run takes, each a column of the capability
// matrix.
func Kinds() []Kind {
	all := []Kind{SQLite, Postgres, Cockroach}
	return all
}

// Engine is a database a provider package runs the corpus on: what kind of
// database it is, and how a case opens one. The corpus imports no provider
// and no driver; the provider's TestCorpus supplies the functions, Open and
// CallerTx among them. A provider is opened as its parts
// (sqlexec.Config), which the corpus builds the provider its resources run
// on from (engine.NewProvider), as the provider package's own constructor
// does, so a case can run a request through the executor itself (Seam).
type Engine struct {
	Kind Kind
	// Open opens a fresh database for one case, as v asks: the parts of
	// the provider resources run on there, and a handle on the same
	// database for the case's own statements. A variant the engine cannot
	// honor fails t. Cases run in parallel (corpus.Run), so no case's statements
	// may reach another's database or abort its transactions.
	Open func(t testing.TB, v Variant) (sqlexec.Config, *sql.DB)
	// Provider, when set, opens the provider itself in place of its parts, as
	// an application does (quarrysql.Open, quarrypgx.New): how a module that
	// uses the providers runs a case on one. A case that runs a request through
	// the executor (Seam) needs Open.
	Provider func(t testing.TB, v Variant) (*quarry.Provider, *sql.DB)
	// CallerTx runs fn in a transaction of the application's own begun on
	// conn, as the provider takes one (quarrysql.Tx, quarrypgx.Tx), whose
	// statements are reported to dbtest.OnStatement's hook. query reads the
	// first column of a statement's rows as text in that transaction. The
	// transaction is rolled back after fn unless fn settled it, and fn's
	// error is returned.
	CallerTx func(ctx context.Context, conn *sql.Conn, fn func(tx *quarry.Tx, query func(stmt string) ([]string, error)) error) error
	// Exec runs a statement of the application's own in tx, whichever of
	// the provider's transactions it is (quarrysql.StatementsIn,
	// quarrypgx.StatementsIn, quarrycrdb.StatementsIn).
	Exec func(ctx context.Context, tx *quarry.Tx, stmt string) error
	// SimpleQuery runs query over PostgreSQL's simple protocol on conn and
	// returns the first column of each row as text: args written into the
	// text as literals by the driver, or, with none, the text as written,
	// its placeholders left to the server. The workload reads plans through
	// it on PostgreSQL and CockroachDB: a prepared statement's, and on
	// CockroachDB every plan, its EXPLAIN taking no parameter.
	SimpleQuery func(ctx context.Context, conn *sql.Conn, query string, args []any) ([]string, error)
	// ReadCatalog reads on conn what the database's catalog declares of
	// the columns of every table conn's schema holds
	// (quarrycrdb.ReadCatalog), which types the dialect a case compiles its
	// own statements for (SQLBackend.Typed). Nil for an engine whose
	// dialect needs no catalog.
	ReadCatalog func(ctx context.Context, conn *sql.Conn) (core.Catalog, error)
}

// Variant is what one case asks of the database an Engine opens.
type Variant struct {
	// Settle bounds each statement that settles an update's transaction.
	Settle time.Duration
	// Hooked, on SQLite, reports each statement the database runs to the
	// hook dbtest.OnStatement puts in its context.
	Hooked bool
	// ContainmentMaxValues configures the PostgreSQL and CockroachDB
	// providers' dialects.
	ContainmentMaxValues int
	// PostGIS opens PostgreSQL on the QUARRY_POSTGIS_DSN server, PostGIS
	// enabled.
	PostGIS bool
	// SessionParams are PostgreSQL or CockroachDB runtime parameters, such
	// as TimeZone, every connection starts with.
	SessionParams map[string]string
	// QueryExecMode selects pgx's parameter protocol; empty keeps its default.
	QueryExecMode string
	// Observer is told of every stage the provider runs (quarrysql.Observer,
	// quarrypgx.Observer, quarrycrdb.Observer); nil for none.
	Observer observe.Observer
	// MaxConns caps the PostgreSQL provider's pool at that many
	// connections; 0 for the pool's default. SQLite's in-memory database
	// is one connection whatever it says.
	MaxConns int32
	// Wire, when set, opens PostgreSQL's and CockroachDB's connections
	// through it, which counts their round trips.
	Wire *dbtest.Wire
	// PingIdle is the idle time past which PostgreSQL's and CockroachDB's pools
	// ping a connection before they hand it out; 0 for the pool's default.
	PingIdle time.Duration
	// CatalogTimeout bounds each read of the catalog by the SQL providers
	// (quarrysql.CatalogTimeout, quarrypgx.CatalogTimeout,
	// quarrycrdb.CatalogTimeout); 0 for their default.
	CatalogTimeout time.Duration
	// SkipCatalogCheck opens a SQL provider that reads no constraint
	// (quarrysql.SkipCatalogCheck, quarrypgx.SkipCatalogCheck,
	// quarrycrdb.SkipCatalogCheck).
	SkipCatalogCheck bool
	// Retries opens PostgreSQL's provider with a policy that runs a
	// transaction again (quarrypgx.Retries), as CockroachDB's has by
	// default.
	Retries bool
	// RequireTenancy opens a provider that refuses a resource declaring
	// neither TenantColumn nor Global (quarrysql.RequireTenancy,
	// quarrypgx.RequireTenancy, quarrycrdb.RequireTenancy).
	RequireTenancy bool
	// Reader opens a SQL provider with a reader handle on the same
	// database, one that refuses every write (quarrysql.Reader on a
	// query_only pool of a WAL file, quarrypgx.Reader and quarrycrdb.Reader
	// on a pool of default_transaction_read_only sessions).
	Reader bool
	// Meter, on PostgreSQL and CockroachDB, reads the traffic of the pool
	// the provider runs on (Metered); nil leaves the pool unmetered.
	Meter *TrafficMeter
}

// SQLStateError is a database error that carries its SQLSTATE code, as
// pgx's *pgconn.PgError does.
type SQLStateError interface {
	error
	SQLState() string
}

// SQLDialect compiles a backend's reads and its writes, patches and
// inserts among them, and binds a value as its provider does.
type SQLDialect = sqlwrite.Dialect

// SQLBackend is one database every family runs on: the engine that opens
// it, the dialect that compiles for it, what a case asks of it, and how a
// table there declares, binds and holds each kind of value, following
// core.TypeOf's storage model. A family's own variants (a collation, the
// PostGIS server, another column type for a kind) are sqlBackendOptions.
type SQLBackend struct {
	Engine  Kind
	Opener  Engine
	Dialect SQLDialect
	Variant Variant
	// storage replaces the engine's column type for a field type.
	storage map[core.FieldType]string
}

// writing is d with the SQL its writes render, which every dialect
// filtersql constructs has (sqlwrite.Of).
func writing(d filtersql.Dialect) SQLDialect {
	w, err := sqlwrite.Of(d)
	if err != nil {
		panic("corpus: " + err.Error())
	}
	return w
}

// SQLBackendOption is a family's variant of a backend.
type SQLBackendOption func(*SQLBackend)

// SQLBackendOf is engine's backend with opts applied.
func SQLBackendOf(engine Engine, opts ...SQLBackendOption) SQLBackend {
	b := SQLBackend{Engine: engine.Kind, Opener: engine}
	switch engine.Kind {
	case SQLite:
		b.Dialect = writing(filtersql.SQLite())
	case Postgres:
		b.Dialect = writing(filtersql.Postgres(filtersql.PostgresConfig{}))
	case Cockroach:
		b.Dialect = writing(filtersql.Cockroach(filtersql.CockroachConfig{}))
	default:
		panic("corpus: no engine " + string(engine.Kind))
	}
	backendOf := b.With(opts...)
	return backendOf
}

// RunOn runs fn on engine's backend with opts applied.
func RunOn(t *testing.T, engine Engine, fn func(t *testing.T, b SQLBackend), opts ...SQLBackendOption) {
	t.Helper()
	fn(t, SQLBackendOf(engine, opts...))
}

// RunInExecModes holds parameter-sensitive cases to every pgx protocol.
func RunInExecModes(t *testing.T, engine Engine, fn func(t *testing.T, b SQLBackend)) {
	t.Helper()
	if engine.Kind != Postgres && engine.Kind != Cockroach {
		RunOn(t, engine, fn)
		return
	}
	for _, mode := range []string{"cache_statement", "cache_describe", "describe_exec", "exec", "simple_protocol"} {
		t.Run(mode, func(t *testing.T) {
			RunOn(t, engine, fn, func(b *SQLBackend) { b.Variant.QueryExecMode = mode })
		})
	}
}

// Open opens a fresh database on b: the provider resources run on there,
// compiling for b's dialect, and a handle for the test's own statements.
func (b SQLBackend) Open(t testing.TB) (*quarry.Provider, *sql.DB) {
	t.Helper()
	settling, bSettling := b.OpenSettling(t, core.DefaultSettleTimeout)
	return settling, bSettling
}

// OpenSettling is open with each statement that settles an update bounded
// by settle (quarrysql.SettleTimeout, quarrypgx.SettleTimeout).
func (b SQLBackend) OpenSettling(t testing.TB, settle time.Duration) (*quarry.Provider, *sql.DB) {
	t.Helper()
	if b.Opener.Provider != nil {
		v := b.Variant
		v.Settle = settle
		provider, db := b.Opener.Provider(t, v)
		return provider, db
	}
	s := b.OpenSeam(t, settle)
	return s.Provider, s.DB
}

// OpenSeam opens a fresh database on b, each statement that settles an
// update bounded by settle: the provider resources run on there, built
// from the engine's backend, the executor under it, and a handle for the
// test's own statements.
func (b SQLBackend) OpenSeam(t testing.TB, settle time.Duration) *Seam {
	t.Helper()
	require.NotNil(t, b.Opener.Open, "the case runs requests through the executor, so its engine opens a provider's parts (Engine.Open)")
	v := b.Variant
	v.Settle = settle
	p, db := b.Opener.Open(t, v)
	s := newSeam(t, p, db)
	return s
}

// Typed is b compiling for its dialect typed by the catalog of every table
// in db, which holds the case's fixtures, as a provider's check types it
// (filtersql.Dialect.WithCatalog): what a case that renders its own
// statements compiles for once its tables exist. An engine that reads no
// catalog (Engine.ReadCatalog) compiles for b's dialect as it is.
func (b SQLBackend) Typed(t testing.TB, db *sql.DB) SQLBackend {
	t.Helper()
	if b.Opener.ReadCatalog == nil {
		return b
	}
	catalog := b.Catalog(t, db)
	d, ok := b.Dialect.WithCatalog(catalog).(SQLDialect)
	require.True(t, ok, "%T typed by a catalog marshals values", b.Dialect)
	b.Dialect = d
	return b
}

// Catalog is the catalog of every table in db, as the engine reads it
// (Engine.ReadCatalog), which types a request a case hands an executor
// itself (backend.ListRequest.Catalog); nil for an engine whose dialect
// needs none.
func (b SQLBackend) Catalog(t testing.TB, db *sql.DB) core.Catalog {
	t.Helper()
	if b.Opener.ReadCatalog == nil {
		return nil
	}
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	catalog, err := b.Opener.ReadCatalog(ctx, conn)
	require.NoError(t, err)
	return catalog
}

// PostgresFamily reports whether b reads PostgreSQL's SQL and holds each
// value in a type of its own: PostgreSQL and CockroachDB.
func (b SQLBackend) PostgresFamily() bool {
	postgresFamily := b.Engine == Postgres || b.Engine == Cockroach
	return postgresFamily
}

// DB opens a fresh database on b for statements the case writes itself.
func (b SQLBackend) DB(t *testing.T) *sql.DB {
	t.Helper()
	_, db := b.Open(t)
	return db
}

// With is b with opts applied.
func (b SQLBackend) With(opts ...SQLBackendOption) SQLBackend {
	b.storage = maps.Clone(b.storage)
	b.Variant.SessionParams = maps.Clone(b.Variant.SessionParams)
	for _, opt := range opts {
		opt(&b)
	}
	return b
}

// On applies opts to engine's backend alone.
func On(engine Kind, opts ...SQLBackendOption) SQLBackendOption {
	backendOption := func(b *SQLBackend) {
		if b.Engine != engine {
			return
		}
		for _, opt := range opts {
			opt(b)
		}
	}
	return backendOption
}

// Storing declares the columns holding values of ft as columnType.
func Storing(ft core.FieldType, columnType string) SQLBackendOption {
	backendOption := func(b *SQLBackend) {
		if b.storage == nil {
			b.storage = map[core.FieldType]string{}
		}
		b.storage[ft] = columnType
	}
	return backendOption
}

// OnPostGIS opens PostgreSQL on the QUARRY_POSTGIS_DSN server, PostGIS
// enabled.
func OnPostGIS() SQLBackendOption {
	backendOption := On(Postgres, func(b *SQLBackend) { b.Variant.PostGIS = true })
	return backendOption
}

// TextCollation declares PostgreSQL's text columns with collation, a
// collation's SQL name: ILIKE folds by the column's.
func TextCollation(collation string) SQLBackendOption {
	backendOption := On(Postgres, Storing(core.FieldTypeString, "TEXT COLLATE "+collation))
	return backendOption
}

// SessionParams opens engine's connections with params, runtime parameters
// such as TimeZone, set as startup parameters so every connection the pool
// opens has them.
func SessionParams(engine Kind, params map[string]string) SQLBackendOption {
	backendOption := On(engine, func(b *SQLBackend) {
		if b.Variant.SessionParams == nil {
			b.Variant.SessionParams = map[string]string{}
		}
		maps.Copy(b.Variant.SessionParams, params)
	})
	return backendOption
}

// Observing reports every stage of the provider b opens to o.
func Observing(o observe.Observer) SQLBackendOption {
	backendOption := func(b *SQLBackend) { b.Variant.Observer = o }
	return backendOption
}

// Injected opens CockroachDB's provider for r, which observes it: on one
// connection, whose session holds no results, since CockroachDB runs an aborted
// transaction again itself while it holds all of them.
func Injected(r *RetryInjector) SQLBackendOption {
	observing := Observing(r)
	holdingNone := SessionParams(Cockroach, map[string]string{"results_buffer_size": "0"})
	onePooled := OnePooledConnection()
	option := func(b *SQLBackend) {
		observing(b)
		holdingNone(b)
		onePooled(b)
	}
	return option
}

// Wired opens the provider's connections through w (Variant.Wire).
func Wired(w *dbtest.Wire) SQLBackendOption {
	backendOption := func(b *SQLBackend) { b.Variant.Wire = w }
	return backendOption
}

// PingingIdle has the provider's pool ping a connection idle for longer than d
// (Variant.PingIdle).
func PingingIdle(d time.Duration) SQLBackendOption {
	backendOption := func(b *SQLBackend) { b.Variant.PingIdle = d }
	return backendOption
}

// Reading opens a SQL provider with a read-only reader handle (Variant.Reader).
func Reading() SQLBackendOption {
	backendOption := func(b *SQLBackend) { b.Variant.Reader = true }
	return backendOption
}

// OneConnection opens PostgreSQL's pool with one connection, as SQLite's
// in-memory database has, so a connection a request keeps from the pool
// wedges the next request.
func OneConnection() SQLBackendOption {
	connection := On(Postgres, func(b *SQLBackend) { b.Variant.MaxConns = 1 })
	return connection
}

// OnePooledConnection opens PostgreSQL's and CockroachDB's pools with one
// connection, which the test's own handle shares, so a connection it holds
// leaves the provider none.
func OnePooledConnection() SQLBackendOption {
	option := func(b *SQLBackend) {
		if b.PostgresFamily() {
			b.Variant.MaxConns = 1
		}
	}
	return option
}

// CatalogTimeout bounds each read of the catalog by the PostgreSQL and
// CockroachDB providers by d.
func CatalogTimeout(d time.Duration) SQLBackendOption {
	option := func(b *SQLBackend) { b.Variant.CatalogTimeout = d }
	return option
}

// Retries opens PostgreSQL's provider with a policy that runs a transaction
// again after a serialization failure (Variant.Retries).
func Retries() SQLBackendOption {
	retries := On(Postgres, func(b *SQLBackend) { b.Variant.Retries = true })
	return retries
}

// Hooked opens SQLite through the driver that reports each statement to the
// hook dbtest.OnStatement puts in its context.
func Hooked() SQLBackendOption {
	backendOption := On(SQLite, func(b *SQLBackend) { b.Variant.Hooked = true })
	return backendOption
}

// ColumnType is the column type b declares a column of kind with: SQLite
// holds integers and booleans as INTEGER, floats as REAL and every other
// value as text (decimals exactly, timestamps as their canonical text,
// documents and arrays as JSON); PostgreSQL holds each in its native type,
// and CockroachDB in PostgreSQL's but for the two it lacks: a network
// prefix in INET, which holds prefixes too, and a MAC address as its text.
func (b SQLBackend) ColumnType(kind core.TypeInfo) string {
	declared, ok := b.storage[kind.Type]
	if ok {
		return declared
	}
	if b.Engine == SQLite {
		switch kind.Type {
		case core.FieldTypeInt, core.FieldTypeBool:
			return "INTEGER"
		case core.FieldTypeFloat:
			return "REAL"
		case core.FieldTypeBytes:
			return "BLOB"
		}
		return "TEXT"
	}
	switch kind.Type {
	case core.FieldTypeArray:
		columnType := b.ColumnType(core.TypeInfo{Type: kind.Elem, NumberKind: kind.NumberKind}) + "[]"
		return columnType
	case core.FieldTypeJSON, core.FieldTypeObject, core.FieldTypeGeo:
		return "JSONB"
	case core.FieldTypeInt:
		return "BIGINT"
	case core.FieldTypeFloat:
		if kind.NumberKind == reflect.Float32 {
			return "REAL"
		}
		return "DOUBLE PRECISION"
	case core.FieldTypeBool:
		return "BOOLEAN"
	case core.FieldTypeDecimal:
		return "NUMERIC"
	case core.FieldTypeTimestamp:
		return "TIMESTAMPTZ"
	case core.FieldTypeString:
		return "TEXT"
	case core.FieldTypeBytes:
		return "BYTEA"
	}
	if b.Engine == Cockroach {
		switch kind.Type {
		case core.FieldTypeCIDR:
			return "INET"
		case core.FieldTypeMACAddr:
			return "TEXT"
		}
	}
	// date, time, interval, inet, cidr, macaddr, uuid: PostgreSQL's type
	// of the name.
	columnType := strings.ToUpper(string(kind.Type))
	return columnType
}

// Clock is the SQL expression for the database's current time, as a
// timestamp column on b holds it: on SQLite quarry's canonical text, UTC.
func (b SQLBackend) Clock() string {
	if b.Engine == SQLite {
		return `strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`
	}
	return "now()"
}

// arg is v as a column of kind on b binds it: NULL for nil, a document's
// JSON text (raw JSON and strings as written, so a fixture keeps its key
// order and spacing), a decimal as its text at its own scale (a decimal's
// driver value drops trailing zeros), an array on PostgreSQL as the slice
// itself (a fixture's NULL elements included, which the executor's typed
// slices refuse), and anything else as the dialect's executor writes it: a
// timestamp as SQLite's canonical text, an array as JSON text on SQLite.
func (b SQLBackend) arg(t testing.TB, kind core.TypeInfo, v any) any {
	t.Helper()
	v, err := core.Deref(v)
	require.NoError(t, err)
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	matched := (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map) && rv.IsNil()
	if matched {
		return nil
	}
	if core.IsDocument(kind.Type) || kind.Type == core.FieldTypeGeo {
		arg := documentText(t, v)
		return arg
	}
	if kind.Type == core.FieldTypeArray && b.PostgresFamily() {
		return v
	}
	d, isDecimal := v.(interface {
		StringFixed(places int32) string
		Exponent() int32
	})
	if isDecimal && kind.Type == core.FieldTypeDecimal {
		arg := d.StringFixed(max(0, -d.Exponent()))
		return arg
	}
	out, err := b.Dialect.MarshalValue(v, kind)
	require.NoError(t, err, "a %s value %v", kind.Type, v)
	return out
}

// documentText is a document's JSON text: raw JSON as written, anything
// else as encoding/json writes it.
func documentText(t testing.TB, v any) string {
	t.Helper()
	switch doc := v.(type) {
	case json.RawMessage:
		text := string(doc)
		return text
	case string:
		return doc
	}
	b, err := json.Marshal(v)
	require.NoError(t, err)
	text := string(b)
	return text
}

// SQLColumn is a column of a fixture table and the kind of value it holds,
// from which a backend declares it, binds its values and reads them.
type SQLColumn struct {
	Name    string
	Kind    core.TypeInfo
	NotNull bool
	// as replaces the column type on the engines it names: a fixture that
	// holds this column's kind otherwise than its other columns.
	as map[Kind]string
}

// Column is a column holding values of Go type T, classified by
// core.TypeOf.
func Column[T any](name string) SQLColumn {
	c := SQLColumn{Name: name, Kind: core.TypeOf(reflect.TypeFor[T]())}
	return c
}

// Holding is c declared as columnType on engine.
func (c SQLColumn) Holding(engine Kind, columnType string) SQLColumn {
	c.as = maps.Clone(c.as)
	if c.as == nil {
		c.as = map[Kind]string{}
	}
	c.as[engine] = columnType
	return c
}

// Required is c declared NOT NULL.
func (c SQLColumn) Required() SQLColumn {
	c.NotNull = true
	return c
}

// SQLTable is a fixture table: its name, its columns and its primary key's
// columns, none for a table without one.
type SQLTable struct {
	Name    string
	Columns []SQLColumn
	Key     []string
	// Unique are the table's unique constraints (CONSTRAINT name UNIQUE,
	// or a partial unique index for one among the live rows alone).
	Unique []SQLUnique
	// Foreign are the table's foreign keys (CONSTRAINT name FOREIGN KEY).
	Foreign []SQLForeign
}

// SQLUnique is a unique constraint of a fixture table; LiveOn is the
// deleted column of one among the live rows alone, whose unique index is
// partial on it being NULL, and NullsConflict one that holds two NULLs equal
// (NULLS NOT DISTINCT), which PostgreSQL alone has.
type SQLUnique struct {
	Name          string
	Columns       []string
	LiveOn        string
	NullsConflict bool
}

// SQLForeign is a foreign key of a fixture table: its Columns reference
// the Referenced columns of References, paired in order, and OnDelete is
// its ON DELETE action, the SQL words.
type SQLForeign struct {
	Name       string
	Columns    []string
	References string
	Referenced []string
	OnDelete   string
}

// Holding is table with its column name declared as columnType on engine.
func (table SQLTable) Holding(name string, engine Kind, columnType string) SQLTable {
	i := slices.IndexFunc(table.Columns, func(c SQLColumn) bool {
		ok := c.Name == name
		return ok
	})
	if i < 0 {
		panic("table " + table.Name + " has no column " + name)
	}
	table.Columns = slices.Clone(table.Columns)
	table.Columns[i] = table.Columns[i].Holding(engine, columnType)
	return table
}

// SchemaTable is the table schema's fields read: a column per field that
// reads a column of its own, keyed by schema's primary key or by id. A
// document declared held as json or text is a JSON or TEXT column on
// PostgreSQL.
func SchemaTable(schema *filter.ResourceSchema) SQLTable {
	table := SQLTable{Name: schema.Name, Key: schema.PrimaryKey}
	if len(table.Key) == 0 {
		table.Key = []string{"id"}
	}
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(schema.Fields)) {
		f := schema.Fields[name]
		if f.Path != nil || f.Relation != nil || f.Expr != "" || f.Column == "" || seen[f.Column] {
			continue
		}
		seen[f.Column] = true
		c := SQLColumn{Name: f.Column, Kind: core.TypeInfo{Type: f.DataType, Elem: f.Elem, NumberKind: f.NumberKind}}
		switch f.Storage {
		case filter.StorageJSON:
			c = c.Holding(Postgres, "JSON")
		case filter.StorageText:
			c = c.Holding(Postgres, "TEXT")
		}
		table.Columns = append(table.Columns, c)
	}
	return table
}

// RecordRows are records as rows of table: a row per record, its value per
// column the record's field of that db name.
func RecordRows[T any](t testing.TB, table SQLTable, records []T) [][]any {
	t.Helper()
	fields := map[string]int{}
	rt := reflect.TypeFor[T]()
	for i := range rt.NumField() {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("db"), ",")
		fields[name] = i
	}
	rows := make([][]any, len(records))
	for r, record := range records {
		rv := reflect.ValueOf(record)
		row := make([]any, len(table.Columns))
		for i, c := range table.Columns {
			index, ok := fields[c.Name]
			require.True(t, ok, "%s has no field for column %s", rt, c.Name)
			row[i] = rv.Field(index).Interface()
		}
		rows[r] = row
	}
	return rows
}

// Declared is c's column type on b. CockroachDB declares a column as
// PostgreSQL does unless the fixture names a type of its own there.
func (b SQLBackend) Declared(c SQLColumn) string {
	declared, ok := OnEngine(c.as, b.Engine)
	if ok {
		return declared
	}
	columnType := b.ColumnType(c.Kind)
	return columnType
}

// OnEngine is m's entry for engine, an engine-keyed fixture: CockroachDB
// takes PostgreSQL's unless m names one of its own, as it reads
// PostgreSQL's SQL.
func OnEngine[T any](m map[Kind]T, engine Kind) (T, bool) {
	v, ok := m[engine]
	if !ok && engine == Cockroach {
		v, ok = m[Postgres]
	}
	return v, ok
}

// Placeholder is the nth parameter's placeholder in a value of c: on
// PostgreSQL and CockroachDB a document's casts to its json or jsonb
// column.
func (b SQLBackend) Placeholder(n int, c SQLColumn) string {
	ph := b.Dialect.Placeholder(n)
	declared := b.Declared(c)
	if b.PostgresFamily() && (declared == "JSONB" || declared == "JSON") {
		placeholder := ph + "::" + strings.ToLower(declared)
		return placeholder
	}
	return ph
}

// Create creates tables in db. A CockroachDB table gathers no statistics
// of its own (cockroachManualStatistics).
func (b SQLBackend) Create(t testing.TB, db *sql.DB, tables ...SQLTable) {
	t.Helper()
	for _, table := range tables {
		defs := make([]string, 0, len(table.Columns)+1)
		for _, c := range table.Columns {
			def := b.Dialect.QuoteIdent(c.Name) + " " + b.Declared(c)
			if c.NotNull {
				def += " NOT NULL"
			}
			defs = append(defs, def)
		}
		if len(table.Key) > 0 {
			defs = append(defs, "PRIMARY KEY ("+b.quoteIdents(table.Key)+")")
		}
		var partial []string
		for _, u := range table.Unique {
			nulls := ""
			if u.NullsConflict {
				nulls = " NULLS NOT DISTINCT"
			}
			if u.LiveOn != "" {
				partial = append(partial, "CREATE UNIQUE INDEX "+b.Dialect.QuoteIdent(u.Name)+" ON "+b.Dialect.QuoteIdent(table.Name)+
					" ("+b.quoteIdents(u.Columns)+")"+nulls+" WHERE "+b.Dialect.QuoteIdent(u.LiveOn)+" IS NULL")
				continue
			}
			defs = append(defs, "CONSTRAINT "+b.Dialect.QuoteIdent(u.Name)+" UNIQUE"+nulls+" ("+b.quoteIdents(u.Columns)+")")
		}
		for _, fk := range table.Foreign {
			defs = append(defs, "CONSTRAINT "+b.Dialect.QuoteIdent(fk.Name)+" FOREIGN KEY ("+b.quoteIdents(fk.Columns)+") REFERENCES "+
				b.Dialect.QuoteIdent(fk.References)+" ("+b.quoteIdents(fk.Referenced)+") ON DELETE "+fk.OnDelete)
		}
		stmt := "CREATE TABLE " + b.Dialect.QuoteIdent(table.Name) + " (" + strings.Join(defs, ", ") + ")"
		if b.Engine == Cockroach {
			stmt += cockroachManualStatistics
		}
		dbtest.Exec(t, db, stmt)
		for _, index := range partial {
			dbtest.Exec(t, db, index)
		}
	}
}

// cockroachManualStatistics is the storage parameters of a CockroachDB
// fixture table: no automatic statistics collection, full or partial, so
// its statistics are those its fixture gathers with ANALYZE. CockroachDB
// also collects them in the background, and the newest collection wins: one
// that finishes after a fixture's ANALYZE can record the table as all but
// empty, and the plans a fixture judges after it read 1-row estimates.
const cockroachManualStatistics = " WITH (sql_stats_automatic_collection_enabled = false, sql_stats_automatic_partial_collection_enabled = false)"

// quoteIdents is names, each quoted, separated by commas.
func (b SQLBackend) quoteIdents(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = b.Dialect.QuoteIdent(name)
	}
	quoteIdents := strings.Join(quoted, ", ")
	return quoteIdents
}

// Insert writes rows into table, each a value per column in table's order.
func (b SQLBackend) Insert(t testing.TB, db *sql.DB, table SQLTable, rows ...[]any) {
	t.Helper()
	b = b.Typed(t, db)
	names := make([]string, len(table.Columns))
	phs := make([]string, len(table.Columns))
	for i, c := range table.Columns {
		names[i] = c.Name
		phs[i] = b.Placeholder(i+1, c)
		var err error
		phs[i], err = b.Dialect.AssignedParam(table.Name, c.Name, phs[i])
		require.NoError(t, err)
	}
	insert := "INSERT INTO " + b.Dialect.QuoteIdent(table.Name) + " (" + b.quoteIdents(names) + ") VALUES (" + strings.Join(phs, ", ") + ")"
	for _, row := range rows {
		require.Len(t, row, len(table.Columns), "a row of %s", table.Name)
		args := make([]any, len(row))
		for i, v := range row {
			args[i] = b.arg(t, table.Columns[i].Kind, v)
		}
		_, err := db.ExecContext(t.Context(), insert, args...)
		require.NoError(t, err, "%s %v", insert, row)
	}
}

// FilterIDs is a filtertest backend over schema's table in db: the ids of
// the rows each filter's WHERE selects there, compiled with opts for b's
// dialect typed by db's tables as they stand (SQLBackend.Typed).
func (b SQLBackend) FilterIDs(t testing.TB, db *sql.DB, schema *filter.ResourceSchema, opts ...filtersql.SQLBuilderOption) filtertest.Backend {
	t.Helper()
	typed := b.Typed(t, db)
	selectedIDs := func(t *testing.T, f *filter.ParsedFilter) ([]string, error) {
		res, err := filtersql.NewSQLBuilder(schema, typed.Dialect, opts...).Build(f.AST())
		if err != nil {
			return nil, err
		}
		ids := dbtest.QueryRows[string](t, db, "SELECT id FROM "+schema.Name+" WHERE "+res.Where, res.Args...)
		return ids, nil
	}
	return selectedIDs
}

// ScopedIDs is filterIDs with schema's relations held to scope.
func (b SQLBackend) ScopedIDs(t testing.TB, db *sql.DB, schema *filter.ResourceSchema, scope filtersql.RelationScope) filtertest.Backend {
	t.Helper()
	scopedIDs := b.FilterIDs(t, db, schema, filtersql.WithRelationScope(scope))
	return scopedIDs
}

// SelectedInts is the integer column of each row of schema's table ast
// selects in db, in ascending order, nil for none, under the WHERE the SQL
// builder compiles from it.
func (b SQLBackend) SelectedInts(t *testing.T, db *sql.DB, schema *filter.ResourceSchema, ast *filter.FilterAST, column string) []int64 {
	t.Helper()
	typed := b.Typed(t, db)
	res, err := filtersql.NewSQLBuilder(schema, typed.Dialect).Build(ast)
	require.NoError(t, err)
	selectedInts := dbtest.QueryRows[int64](t, db, "SELECT "+column+" FROM "+schema.Name+" WHERE "+res.Where+" ORDER BY "+column, res.Args...)
	return selectedInts
}

// IncludeOf is the targets field's relation pairs owners with on db: the
// rows of the include statement.
func (b SQLBackend) IncludeOf(t *testing.T, db *sql.DB, field *filter.FieldSchema, owners []core.Key, opts ...filtersql.IncludeQueryOption) filter.IncludeRows {
	t.Helper()
	typed := b.Typed(t, db)
	q, err := filtersql.BuildIncludeQuery(field, typed.Dialect, owners, opts...)
	require.NoError(t, err)
	includeOf := IncludeRows(t, db, q)
	return includeOf
}

// TableRows are the named columns of each of table's rows in db, in the
// order of the columns, as a SELECT of them reads them. Their order is the
// engine's: a caller compares them as a set.
func (b SQLBackend) TableRows(t *testing.T, db *sql.DB, table string, columns ...string) [][]any {
	t.Helper()
	tableRows := dbtest.QueryRows[[]any](t, db, "SELECT "+b.quoteIdents(columns)+" FROM "+b.Dialect.QuoteIdent(table))
	return tableRows
}

// ColumnOf is column, as text, of table's rows whose by column holds key
// on db, in text order.
func ColumnOf(t *testing.T, b SQLBackend, db *sql.DB, table, column, by, key string) []string {
	t.Helper()
	var out []string
	for _, row := range b.TableRows(t, db, table, by, column) {
		text := ColumnText(t, row[0])
		if text == key {
			out = append(out, ColumnText(t, row[1]))
		}
	}
	slices.Sort(out)
	return out
}

// ColumnText is a text or integer column's value, as a driver returns it,
// as text.
func ColumnText(t *testing.T, v any) string {
	t.Helper()
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		text := string(s)
		return text
	case int64:
		text := strconv.FormatInt(s, 10)
		return text
	}
	require.Fail(t, fmt.Sprintf("not text: %T %v", v, v))
	return ""
}

// RowIDs is each row's first column, the id a statement selects first,
// which must be text.
func RowIDs(t testing.TB, rows [][]any) []string {
	t.Helper()
	iDs := quarrytest.ItemIDs(rows, func(row []any) string {
		id, ok := row[0].(string)
		require.True(t, ok, "an id is text: %T %v", row[0], row[0])
		return id
	})
	return iDs
}

// Load creates table in db and writes rows into it.
func (b SQLBackend) Load(t testing.TB, db *sql.DB, table SQLTable, rows [][]any) {
	t.Helper()
	b.Create(t, db, table)
	b.Insert(t, db, table, rows...)
}

// SortedIDs is quarrytest.ItemIDs sorted: the rows a statement returned, compared as a
// set whatever order they came back in.
func SortedIDs[T any, K cmp.Ordered](items []T, id func(T) K) []K {
	out := quarrytest.ItemIDs(items, id)
	slices.Sort(out)
	return out
}

// ListPage lists req under s on r's provider (Resource.List). A page that
// carries its total is held to Count of the same request under the same
// scope, which is the list's total alone.
func ListPage[T any](t testing.TB, r *quarry.Resource[T], req *quarry.ListRequest, s quarry.Scope) *filter.Page[T] {
	t.Helper()
	page, err := r.List(t.Context(), req, s)
	require.NoError(t, err)
	if page.PageInfo.TotalCount == nil {
		return page
	}
	count, err := r.Table().Count(t.Context(), req, s)
	require.NoError(t, err)
	total := quarry.RowCount{N: *page.PageInfo.TotalCount, Estimated: page.PageInfo.TotalCountEstimated, AtLeast: page.PageInfo.TotalCountAtLeast}
	assert.Equal(t, total, count, "Count of the list's request is its total")
	return page
}

// ApplyUpdate applies p to target under s on r's provider (Resource.Update),
// or with inTx in a transaction it rolls back after the call, the update
// under a savepoint of it (Resource.In).
func ApplyUpdate[T any](t testing.TB, r *quarry.Resource[T], inTx bool, p *patch.ParsedPatch, target quarry.Target, s quarry.Scope, opts ...quarry.UpdateOption) (quarry.UpdateResult[T], error) {
	t.Helper()
	if !inTx {
		updateResult, err := r.Update(t.Context(), p, target, s, opts...)
		return updateResult, err
	}
	tx, err := r.Table().Provider().Begin(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(t.Context())) }()
	scoped, err := r.In(tx)
	require.NoError(t, err)
	updateResult, err := scoped.Update(t.Context(), p, target, s, opts...)
	return updateResult, err
}

// CaseInsensitiveText is a text column type comparing case-insensitively on
// b: NOCASE on SQLite, a nondeterministic ICU collation PostgreSQL creates
// in db's schema, CockroachDB's collated STRING.
func CaseInsensitiveText(t *testing.T, b SQLBackend, db *sql.DB) string {
	t.Helper()
	switch b.Engine {
	case SQLite:
		return "TEXT COLLATE NOCASE"
	case Cockroach:
		return CaseInsensitiveCockroach
	}
	dbtest.Exec(t, db, `CREATE COLLATION case_insensitive (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`)
	return "TEXT COLLATE case_insensitive"
}

// The cases of a patch's SQL (patchsql.Render), each statement executed on
// the engine and the row it leaves read back.

// PatchDialectOn is b's dialect as patch compiles a write of db's tables
// for it, typed by their catalog (SQLBackend.Typed) as a provider's update
// is: the tables must exist, and each patch rendered for it names the one
// it writes (patchsql.WithTable).
func PatchDialectOn(t testing.TB, b SQLBackend, db *sql.DB) SQLDialect {
	t.Helper()
	typed := b.Typed(t, db)
	return typed.Dialect
}

// CaseInsensitiveCockroach is CockroachDB's case-insensitive text column
// type: a STRING of the root locale compared at ICU strength 2, the
// collation PostgreSQL's nondeterministic ci is created with.
const CaseInsensitiveCockroach = `STRING COLLATE "und-u-ks-level2"`

// insertRowsAtOnce is how many rows InsertMany writes a statement.
const insertRowsAtOnce = 500

// InsertMany writes rows into table as Insert does, insertRowsAtOnce
// rows a statement.
func (b SQLBackend) InsertMany(t testing.TB, db *sql.DB, table SQLTable, rows [][]any) {
	t.Helper()
	names := make([]string, len(table.Columns))
	for i, c := range table.Columns {
		names[i] = c.Name
	}
	head := "INSERT INTO " + b.Dialect.QuoteIdent(table.Name) + " (" + b.quoteIdents(names) + ") VALUES "
	for start := 0; start < len(rows); start += insertRowsAtOnce {
		chunk := rows[start:min(start+insertRowsAtOnce, len(rows))]
		tuples := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*len(table.Columns))
		for r, row := range chunk {
			require.Len(t, row, len(table.Columns), "a row of %s", table.Name)
			phs := make([]string, len(row))
			for i, v := range row {
				args = append(args, b.arg(t, table.Columns[i].Kind, v))
				phs[i] = b.Placeholder(len(args), table.Columns[i])
			}
			tuples[r] = "(" + strings.Join(phs, ", ") + ")"
		}
		_, err := db.ExecContext(t.Context(), head+strings.Join(tuples, ", "), args...)
		require.NoError(t, err, "writing %s", table.Name)
	}
}

// SkipCatalogCheck opens a SQL provider that reads no constraint
// (Variant.SkipCatalogCheck).
func SkipCatalogCheck() SQLBackendOption {
	option := func(b *SQLBackend) { b.Variant.SkipCatalogCheck = true }
	return option
}
