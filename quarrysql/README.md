# quarry/quarrysql

quarry's SQLite provider, a module of its own: `github.com/ashtonian/quarry/quarrysql`, which brings `modernc.org/sqlite` into the module graph of an application that requires it, and no other driver.

- `Open` opens a SQLite database from `Config` through modernc.org/sqlite, with the SQL functions quarry's SQLite plans call registered, and returns the provider on it (`Database`).
- `New` opens a `quarry.Provider` over a `*sql.DB` the application opened itself, on any SQLite driver that has the functions.
- `Tx` wraps a transaction of the application's own for a resource to run in (`quarry.Resource.In`).
- `StatementsIn` sends the application's own statements in a transaction quarry writes in.

Every resource built on the provider (`quarry.New(p, …)`) compiles its statements for `filtersql.SQLite` and runs its lists, facets, queries and updates on that database, scanning rows into the resource's type through its row contract (`quarryplan.RowScanner`).

The provider's API is the one every quarry provider has: [`quarrypgx`](../quarrypgx/README.md) is PostgreSQL's, and [`quarryprovider`](../quarryprovider/README.md) opens whichever an application's configuration names among those its binary links (`Choice`). Providers are alternatives chosen at startup: quarry never moves data between them or runs one beside another.

quarry's SQLite statements need **SQLite 3.47.0** or later (`MinSQLiteVersion`), which `New` checks ([supported SQLite](../docs/reference/sqlite.md#supported-sqlite)).

## Quick start

```sh
go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrysql@latest
```

```go
db, err := quarrysql.Open(ctx, cfg) // cfg quarrysql.Config: DSN "./app.db", or the default ":memory:"
defer db.Close()
devices, err := quarry.New[Device](db.Provider(), "devices", quarry.TenantColumn("tenant_id"))

page, err := devices.List(ctx, req, quarry.Scope{Tenant: tenantID})
res, err := devices.Update(ctx, patch, quarry.ByID(id), scope, quarry.SkipUnchanged())
// res.Changed: written, stamped, counted — emit events for these.
// res.Unchanged: matched and left as they were. Neither: not found.

// Several operations, with the application's own SQL, in one transaction:
tx, err := db.DB().BeginTx(ctx, nil)
scoped, err := devices.In(quarrysql.Tx(tx))
_, err = scoped.Update(ctx, patch, quarry.ByID(id), scope) // under a savepoint of tx
err = tx.Commit()
```

`Example_quickStart` (`example_test.go`) is the quarry README's complete program, `Example_updateMembership` a membership update, and `Example_configuredProvider` the program the quarry package documentation opens with, its provider named by configuration; all run in the unit lane. On a database the application opens itself, open it through a `Connector`, which registers the functions and keeps each connection's statements, with the settings [SQLite configuration](../docs/operations/sqlite.md#database-settings) lists, and hand it to `New`:

```go
connector, err := quarrysql.NewConnector("./app.db?_journal_mode=WAL&_txlock=immediate&_busy_timeout=5000", quarrysql.DefaultStatementCacheSize)
sqlDB := sql.OpenDB(connector)
p, err := quarrysql.New(ctx, sqlDB) // refuses a SQLite older than MinSQLiteVersion
```

`sql.Open("sqlite", dsn)` after `quarrysql.Register()` opens the same database without the statement cache; another SQLite driver needs the functions registered on it ([another SQLite driver](../docs/reference/sqlite-functions.md#another-sqlite-driver)).

## Where to start

- **Reference:** the [SQLite provider](../docs/reference/sqlite.md) (what each request does to the database, and what a write stores) and the [SQLite functions](../docs/reference/sqlite-functions.md) its statements call.
- **Operations:** [operate quarry on SQLite](../docs/operations/sqlite.md) (database settings, reader pool, statement cache, backups, indexes), [SQLite errors](../docs/operations/sqlite-errors.md) and [the catalog check](../docs/operations/catalog-check.md).
- **Guides:** [integrate](../docs/guides/integrate.md) and [transactions](../docs/guides/transactions.md).
- **Choosing a provider:** [providers](../docs/reference/providers.md) and the [capability matrix](../docs/reference/capabilities.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarrysql). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Open a database from configuration | `Open`, `Config`, `Database` | [Configuration](#configuration) |
| Serve a `*sql.DB` the application opened | `New`, `NewConnector`, `Register` | [Database settings](../docs/operations/sqlite.md#database-settings) |
| Run quarry's writes in the application's transaction | `Tx` | [Transactions](../docs/guides/transactions.md) |
| Send the application's own statements, or sqlc's, in a transaction quarry writes in | `StatementsIn`, `Statements` | [The application's own statements](../docs/guides/transactions.md#the-applications-own-statements) |
| Let configuration choose the provider | `Choice`, `Name` | [`quarryprovider`](../quarryprovider/README.md) |
| Read beside a writer | `Reader` | [Reader pool](../docs/operations/sqlite.md#reader-pool) |
| Index, constrain or compute a decimal column | `DecimalCollation` | [Exact decimals](../docs/reference/sqlite-functions.md#exact-decimals) |
| Keep functions, collations and connection hooks to one database of the process | `NewDriver`, `OnDriver` | [A driver of the application's own](../docs/reference/sqlite-functions.md#a-driver-of-the-applications-own) |
| Register the functions on another driver | `Functions`, `AggregateFunctions`, `CompareDecimals` | [Another SQLite driver](../docs/reference/sqlite-functions.md#another-sqlite-driver) |
| Check the SQLite release | `MinSQLiteVersion`, `CheckVersion`, `VersionError` | [Supported SQLite](../docs/reference/sqlite.md#supported-sqlite) |
| Watch the statement cache | `Database.Statements`, `StatementStats` | [Statement cache](../docs/operations/sqlite.md#statement-cache) |

## Configuration

`Config` is what `Open` opens, loaded through [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md) (v0.19.0 or later; its `config` tag names and defaults) or built in code. A setting left unset takes its default either way:

- Built in code that is a zero field, so `quarrysql.Config{DSN: "./app.db"}` opens with every default below and `quarrysql.Config{}` opens an in-memory database.
- Loaded, config's validation refuses a zero that a source sets for a setting that must be positive.
- `busy_timeout`, `statement_cache_size`, `wal_autocheckpoint` and `journal_size_limit`, whose defaults are not zero, take a negative value for none.

`Open` checks every setting whichever way it was built, and refuses one out of range naming it (`quarrysql: max_open_conns: -1: must be at least 1`); its errors never quote the DSN. `TestConfig_ZeroSettingsAreTheTagDefaults` holds the defaults `Open` fills in equal to the `default` tags configuration reads.

| Setting | Type | Default | Description |
|---|---|---|---|
| `dsn` | string (sensitive) | `:memory:` | The database: a file path (absolute, `./` or `../`, ending `.db`, `.sqlite` or `.sqlite3`), a `file:` URI, or `:memory:`, with any parameter of modernc.org/sqlite but the ones `Open` sets |
| `max_open_conns` | int | `1` | Connections the database holds open, all kept idle and never recycled (an in-memory database lives only while a connection to it is open). An in-memory database is a database per connection unless a `file:` URI shares it (`file::memory:?cache=shared`): `Open` refuses more than 1 for one. A file database in WAL mode reads concurrently on more |
| `busy_timeout` | duration | `5s` | How long a statement waits for another connection's write lock before failing with `SQLITE_BUSY` (`PRAGMA busy_timeout`); `0` takes the default, and a negative value fails at once |
| `settle_timeout` | duration | `10s` (`core.DefaultSettleTimeout`) | Bounds each statement that settles a write in a transaction the resource is scoped to (`RELEASE SAVEPOINT`, `ROLLBACK TO SAVEPOINT`), which runs past the caller's cancellation. Must be positive |
| `catalog_timeout` | duration | `5s` (`core.DefaultCatalogTimeout`) | Bounds each read of the catalog that checks the resources' tables, unique constraints and has-many rules (`Provider.Check`, or a resource's first request). Must be positive |
| `skip_catalog_check` | bool | `false` | Read no catalog, for a database whose schema the connection cannot inspect: no table, declared unique constraint, has-many's `OnDelete` or column left to the database (`DatabaseDefault`, `DatabaseKeys`) is checked, and `Provider.Check` returns nil (`SkipCatalogCheck`) |
| `reader_max_open_conns` | int | `0` | Connections of a read-only pool on the database's file that lists, facets and gets outside a transaction read on ([reader pool](../docs/operations/sqlite.md#reader-pool)), all kept idle and never recycled; `0` opens none, and every read runs on the database's own connections |
| `statement_cache_size` | int | `128` (`DefaultStatementCacheSize`) | Prepared statements each connection keeps for the next run of the same SQL, the writer's and the reader's alike, the least recently run finalized to keep another ([statement cache](../docs/operations/sqlite.md#statement-cache)); `0` takes the default, and a negative value keeps none. A connection holds at most this many compiled programs |
| `no_foreign_keys` | bool | `false` | Open connections that enforce no foreign key (`PRAGMA foreign_keys` off), for a schema whose foreign keys the application does not want enforced. The catalog check then refuses every has-many whose `OnDelete` is not `Orphan`, since no rule would be carried out |
| `journal_mode` | `JournalMode`: `wal`, `delete`, `truncate`, `persist` or `memory` | none: the file keeps its mode, `delete` for a new one | Where SQLite keeps what undoes a transaction (`PRAGMA journal_mode`). In `wal` readers and the writer never wait for each other; in the others a reader's transaction holds a writer's commit ([journal mode](../docs/operations/sqlite.md#journal-mode)) |
| `synchronous` | `Synchronous`: `off`, `normal`, `full` or `extra` | `full` | When SQLite waits for the disk, which decides what a commit costs and what a power loss can take ([synchronous](../docs/operations/sqlite.md#synchronous)) |
| `cache_size` | int | `-2000` | Page cache of each connection (`PRAGMA cache_size`): KiB where negative, pages where positive; `0` takes the default, 2,000 KiB |
| `mmap_size` | int64 | `0` | Most bytes of the file each connection reads through a memory map (`PRAGMA mmap_size`), at most `2147418112`; `0` maps none. No effect on an in-memory database |
| `temp_store` | `TempStore`: `default`, `file` or `memory` | `default` | Where temporary tables and indexes are kept, a large sort's among them (`PRAGMA temp_store`); `default` is the driver's choice, files |
| `wal_autocheckpoint` | int | `1000` | Pages the write-ahead log holds before a commit copies them back into the database (`PRAGMA wal_autocheckpoint`); `0` takes the default, and a negative value never does, which leaves it to the application ([write-ahead log size](../docs/operations/sqlite.md#write-ahead-log-size)) |
| `journal_size_limit` | int64 | `-1` | Most bytes the file of the write-ahead log, or of a persisted rollback journal, keeps once its content is no longer needed (`PRAGMA journal_size_limit`); `0` takes the default, and a negative value sets no limit, so the file stays as large as it ever was |

More on five of those settings:

- `dsn` refuses:
  - A connection string of another database.
  - A `sqlite://` URL (the driver would open it as a file name).
  - An extended-length path (`\\?\`, which the driver splits at its `?`).
  - A parameter that sets what `Open` sets, since it would be overridden: the transaction mode (`_txlock`), the busy timeout (`_busy_timeout`, `_timeout`), foreign keys (`_foreign_keys`, `_fk`), a connection's read-only mode (`_query_only`), the journal mode (`_journal_mode`, `_journal`), `synchronous` (`_synchronous`, `_sync`), and a `_pragma` of any of them or of `cache_size`, `mmap_size`, `temp_store`, `wal_autocheckpoint` or `journal_size_limit` ([what sets each instead](../docs/operations/sqlite.md#dsn-parameters-open-refuses)).
  - A `_pragma` value with a `;` in it, which the driver would run as more than one statement.
  - `cache=shared` with `max_open_conns` above 1 on a name that is not a `file:` URI, where it has no effect.
- `settle_timeout`: the `COMMIT` or `ROLLBACK` of a transaction the provider begins itself takes no deadline, since an interrupted `COMMIT` could have taken effect; SQLite runs it in process, and its wait for a lock is the busy timeout's.
- `catalog_timeout` is the read's only bound outside a transaction, since the read answers every request waiting on it; in a transaction the request's context bounds it too.
- `reader_max_open_conns` is refused above 0 for an in-memory database, which no other pool shares as a file, and below 0.
- `journal_mode` is refused for an in-memory database, which has no journal file, and as `off`, which keeps nothing to undo a write with. `Open` reads the mode back, since SQLite keeps another without an error where it cannot take the one given.

What `Open` sets on the database:

- Every transaction on its database begins `IMMEDIATE` (`_txlock=immediate`), the application's own on `DB()` included.
- Every connection, the reader's included, waits for a lock up to `busy_timeout` and enforces the schema's foreign keys unless `no_foreign_keys` is set. `Open` sets both on a connection after the driver has applied the DSN, so they hold whatever the DSN says.
- Every connection of both pools has the settings from `journal_mode` to `journal_size_limit`, set the same way. Their defaults are SQLite's own ([SQLite configuration](../docs/operations/sqlite.md#database-settings)).
- With `reader_max_open_conns` above 0, `Open` opens a second pool on the same file, its [reader](../docs/operations/sqlite.md#reader-pool): its connections take the DSN's parameters, begin their transactions `DEFERRED` and are `query_only`, so they never take the write lock and refuse every write.
- `Open` opens each pool through a `Connector` of `statement_cache_size`, so `DB()`'s and `Reader()`'s connections, the application's own statements on them included, keep their statements too.

`New` takes these options:

| Option | Type | Default | Description |
|---|---|---|---|
| `SettleTimeout(d)` | `time.Duration` | `10s` (`core.DefaultSettleTimeout`) | As `settle_timeout` above. Must be positive. |
| `CatalogTimeout(d)` | `time.Duration` | `5s` (`core.DefaultCatalogTimeout`) | As `catalog_timeout` above. Must be positive. |
| `SkipCatalogCheck()` | — | the check reads the catalog | As `skip_catalog_check` above. |
| `Reader(db)` | `*sql.DB` | none: every read runs on `New`'s database | Runs the reads outside a transaction on `db`, a read-only pool of `New`'s database file ([reader pool](../docs/operations/sqlite.md#reader-pool)). `db` stays the caller's to close. |
| `RequireTenancy()` | — | a resource may declare neither | Every resource bound on the provider declares `quarry.TenantColumn` or `quarry.Global`: `quarry.New`, `Definition.Bind` and `Model.Bind` refuse one that declares neither with `quarry.ErrTenancyUndeclared` naming its table, so a multi-tenant application fails at startup rather than at a scoped request (500 E2122). |
| `Observer(o)` | `observe.Observer` | none: nothing is reported | Reports each stage the provider runs to `o`: every statement of a resource's requests and every one that begins or settles their transaction or savepoint ([observe stages](../docs/operations/observability.md)). |

More on four of those options:

- `SkipCatalogCheck()`:
  - A table the database lacks then fails the statements that name it (`no such table`) rather than the check.
  - A declared unique constraint no index holds goes unnoticed until a write violates the index the database does hold.
  - No has-many's `OnDelete` is held to the foreign keys.
  - A column left to the database that it does not fill stores NULL or fails its `NOT NULL`.
  - Violations are named alike either way.
- `Reader(db)`: `New` reads `db`'s SQLite version as its own and refuses a nil `db` and its own database, before any statement; a pool whose main database is not `New`'s file; and any beside a database in memory.
- `RequireTenancy()`: it is the application's declaration, so `Config` has no key for it. Leave it out in a single-tenant application, whose resources declare neither ([tenancy](../docs/guides/tenancy.md)).
- `Observer(o)`:
  - The `COMMIT` and `ROLLBACK` of a transaction the application began and wrapped (`Tx`) are the application's and are not reported; the requests run in it are.
  - `o`'s methods must not panic; a typed nil pointer is an observer whose methods are called.

`Open` and `Choice` take those (`OpenOption`), applied after the settle timeout, catalog timeout and catalog check `Config` sets, and this one of the pools they open (`PoolOption`), which `New` cannot, since its database is open:

| Option | Type | Default | Description |
|---|---|---|---|
| `OnDriver(d)` | `*Driver` | modernc.org/sqlite's package-level driver, which every database of the process shares | Opens both pools' connections on `d`, a driver of the application's own (`NewDriver`), so that its functions, collations and connection hooks reach this database alone ([a driver of the application's own](../docs/reference/sqlite-functions.md#a-driver-of-the-applications-own)). `Open` refuses a nil `d` |

On a database given to `New`, the connection, its pool limits, its journal mode, its transaction mode and its statement cache belong to the caller's `*sql.DB`, set as [SQLite configuration](../docs/operations/sqlite.md#database-settings) lists: `New` has no option for the cache, since only the connector a `*sql.DB` is opened through reaches its connections (`NewConnector(dsn, size)`). The functions take no configuration: they are pure and deterministic.

## When it fails

- **`Open` or `New` refuses to start.** A setting out of range, an older SQLite, or a reader on another file: the message names the setting ([SQLite errors](../docs/operations/sqlite-errors.md#troubleshooting)).
- **`database is locked`.** Another writer held the write lock past the busy timeout (5), or a deferred transaction lost its snapshot (517): see the [busy timeout](../docs/operations/sqlite.md#busy-timeout), the [journal mode](../docs/operations/sqlite.md#journal-mode) and the [transaction mode](../docs/operations/sqlite.md#transaction-mode).
- **`no such function: parse_decimal`**, or another of quarry's functions. The connection opened before `Register` ran ([when a function fails](../docs/operations/sqlite-errors.md#when-a-function-fails)).
- **A resource is refused.** `quarry.ErrTableNotFound`, `quarry.ErrColumnNotFound` or a `*quarryerr.DeclarationError`: the schema contradicts the declaration ([the catalog check](../docs/operations/catalog-check.md)).
- **A statement fails.** A `*quarryerr.StatementError` names the table and the statement ([statement names](../docs/operations/sqlite-errors.md#statement-names)).
- **The build fails at `contract.go`.** quarry and this module are at different releases ([versions](../docs/reference/providers.md#versions)).

## Security

- SQL text comes from the resource's compiled plans, never from request strings, and every value is a bound argument.
- The tenant, policy and deleted-row visibility come only from the `quarry.Scope` the call is given; the provider adds no predicate.
- Relation statements are keyed by the rows the owner statement returned, never by the keys the request named, so a request cannot change memberships of rows its scope does not admit.
- A stored document's member names are checked against its Go type when it is decoded, so a row whose document does not match is never returned.
- The DSN is a secret (`sensitive`): `Open`'s errors never quote it.
- The functions read only their arguments and have no side effects.
- The decimal functions allocate at most the value's digits (bounded by `core.MaxDecimalDigits`); `parse_canonical` allocates in proportion to the stored text, and pads a document number's scale only within that bound.
- A decimal string member longer than 1000 characters is NULL before it is parsed.
- A polygon blob must hold exactly the points its header counts, at least four of them with the last repeating the first, and its points must be finite, before it is read.

## Code map

| File | Responsibility |
|------|----------------|
| [`open.go`](open.go) | `Config`, `Open`, `Database`, `Choice`, and the options `Open` alone takes (`OpenOption`, `PoolOption`, `OnDriver`): the database opened from configuration, its DSN checked (`refuseOwned`), its connection limits set, and the reader's pool and DSN, both through a `Connector` |
| [`pragmas.go`](pragmas.go) | `JournalMode`, `Synchronous`, `TempStore`: how SQLite keeps the file. The checks of those settings (`checkPragmas`) and the statements that set up each connection (`connectionPragmas`), the journal mode read back |
| [`driver.go`](driver.go) | `Driver`, `NewDriver`: a modernc.org/sqlite driver of the application's own with quarry's functions on it, and its connector |
| [`statements.go`](statements.go) | `Connector`, `NewConnector`, `StatementStats`, `DefaultStatementCacheSize`: the connections that keep their prepared statements, a least-recently-run list per connection (`statementCache`), each statement's run from acquire to release, the statements that set up a connection of `Open`'s, and the driver's interfaces behind `Unwrap` |
| [`quarrysql.go`](quarrysql.go) | `New`, `Tx`, `Name`, `SettleTimeout`, `Observer`, `Reader` and its checks of the reader's file; the database and transactions the SQL executor's steps run on (`internal/sqlexec`'s `Conn`, `DB` and `Tx`), each statement a stage of the request's operation |
| [`statements_in.go`](statements_in.go) | `StatementsIn`, `Statements`: the application's own statements in a transaction of the provider |
| [`functions.go`](functions.go) | `Function` and the `Functions` table, `Register`, `Decimal`, `DecimalKey`, `DecimalFloat32`, `IntervalKey`, `GeoNear`, `GeoInBox`, `GeoCoveredBy`, `Canonical`, `Fold` and the function names |
| [`exact.go`](exact.go) | The [exact decimal](../docs/reference/sqlite-functions.md#exact-decimals) functions' names and argument checks, `DecimalCollation`, `CompareDecimals` |
| [`catalog.go`](catalog.go) | The catalog the root package's check reads (`internal/sqlexec`'s `Catalog`): tables, columns, unique indexes and foreign keys from SQLite's pragma functions, and partial index predicates from the table schema's `sqlite_schema` |
| [`violation.go`](violation.go) | A statement's constraint violation as the executor names it (`backend.Violation`): its kind by the extended result code, its columns or name by SQLite's message |
| [`version.go`](version.go) | `MinSQLiteVersion`, `CheckVersion`, `VersionError`, and the `sqlite_version()` read `New` checks |
| [`contract.go`](contract.go) | The compile-time check that quarry is at this module's release ([versions](../docs/reference/providers.md#versions)) |
| [`../internal/decimals`](../internal/decimals/decimals.go) | `Value` (a SQLite value as a decimal), `Float32Value` (as a float32), `Member` (a document member as a decimal), `Key`, the exact arithmetic (`Add` … `Fits`) and the collation's order (`Compare`), the function names |
| [`../internal/canonical`](../internal/canonical/canonical.go) | `Kind`, `KindOf`, `ParseKind`, `Text` (a stored value's comparison form, which `ComposedPatch.Apply` compares), `Value` (the form, or a value that holds none as itself), `Decode`, the function name |
| [`../internal/geo`](../internal/geo/geo.go) | `Distance` (WGS 84 geodesic, ported from GeographicLib), `Geodetic`, `Box`, `CoveredBy`, `Near`, `ReadPoint` / `ReadPointJSON` and `Coordinate` (a stored point, its members read as float8), the polygon WKB, the function names |
| [`example_test.go`](example_test.go) | The quarry README's quick start, a membership update and the package documentation's opening, run with their output checked |
| [`corpus_integration_test.go`](corpus_integration_test.go) | `TestCorpus`: quarry's database corpus on SQLite |
| [`workload_integration_test.go`](workload_integration_test.go) | `TestWorkload` and `BenchmarkWorkload`: the corpus's database workload on SQLite, its query plans and its requests' allocations held to their budgets ([database workload](../docs/internals/database-workload.md)) |
| [`sqlite_test.go`](sqlite_test.go) | `MemoryDB`, `HookedMemoryDB`, `HookedFileDB`, `ReaderFileDB`: the in-memory and file databases this module's tests open, the last a WAL file with a `query_only` reader, each through a `Connector` of `QUARRY_SQLITE_STATEMENT_CACHE_SIZE` |
| [`statements_internal_test.go`](statements_internal_test.go) | `TestConnector_*`: the statement cache's runs, nested runs, evictions, failures, closes and goroutines, its statements counted from prepare to finalize |
| [`ondisk_integration_test.go`](ondisk_integration_test.go) | The on-disk tests that hold [SQLite configuration](../docs/operations/sqlite.md#database-settings), and a one-snapshot list beside another writer |
| [`partial_integration_test.go`](partial_integration_test.go) | A list under a field mask (`ListPartial`) selecting only the mask's columns and the page's own, in the statement text, and its partial items |
| [`bench_test.go`](bench_test.go) | `BenchmarkListPartial`, `BenchmarkListExpand`, `BenchmarkStages` and `BenchmarkTypedWrites` |
| [`statements_in_integration_test.go`](statements_in_integration_test.go) | The application's statements in both kinds of transaction: what it leaves unread closed by the commit, one that ends the transaction reported by it and by everything after it, none taken once settled |
| [`connection_integration_test.go`](connection_integration_test.go) | A connection wait under the caller's context, and a connection left usable by a statement that ended its transaction |
| [`drivers_test.go`](drivers_test.go) | The [supported SQLite](../docs/reference/sqlite.md#supported-sqlite) check: the required driver's release and the constructs the minimum is for |
| [`savepoint_internal_test.go`](savepoint_internal_test.go) | `TestOpenTx_SavepointStages`: the statements a write's savepoint in a transaction sends as the write succeeds, fails or panics, the database refuses a statement, or the observer panics at each of the savepoint's stages, held to the same cases as `pgxconn`'s (`providertest.SavepointStages`) |
| [`violation_internal_test.go`](violation_internal_test.go) | The violations `modernc.org/sqlite`'s errors report, and SQLite's messages without a result code, classified |
| [`export_test.go`](export_test.go) | `NewBackend`: the provider's `sqlexec.Config`, which the corpus opens the provider from and drives below the root package |
| [`imports_test.go`](imports_test.go) | No HTTP stack linked (`net/http`) |

### What the longer files hold

- `quarrysql.go`'s database and transactions:
  - Statements one after another.
  - The write transactions the provider begins (`BEGIN IMMEDIATE`) on a connection taken under the caller's context and settles itself.
  - A one-snapshot list's read transaction (`BEGIN DEFERRED`).
  - The application's transaction (`Tx`).
  - The savepoint in a scoped transaction (`sqlexec.UnderSavepoint`, which `pgxconn` takes too).
  - Their settle.
- `bench_test.go`'s benchmarks:
  - `BenchmarkListPartial`: a 100-row page of wide rows from an in-memory database through `List` and `ListPartial`, whole and under a two-field mask, encoded ([field mask](../docs/guides/response-fields.md#field-mask)).
  - `BenchmarkListExpand`: a page of owners with their children as keys, as a second list, and expanded, whole and under a mask.
  - `BenchmarkStages`: a list and an update on a provider without an observer and on one observed by a counter, the cost of reporting stages.
  - `BenchmarkTypedWrites`: creates, and updates by merge patch, of 1 to 500 rows over a column of each scalar type.

### Dependencies

- `modernc.org/sqlite`, the driver `Open` opens databases through and `Register` registers the functions with, at the version this module's `go.mod` requires (a pure-Go SQLite; no cgo).
- `github.com/ashtonian/quarry` at this module's own version: quarry and its provider modules release together at one version ([versions](../docs/reference/providers.md#versions)).
- For `New` on another driver: `database/sql` and that driver, running at least `MinSQLiteVersion`, with every function `Functions()` lists registered. Statements that compare decimals, filter, sort or facet an int or float path, decide geo predicates, or skip unchanged rows need them.

### Tests

From this module's directory (the repository's `go.work` builds it against the working tree's quarry):

```sh
go test -tags=unit -race ./...           # the version check, Open's settings, the functions, the examples
go test -tags=integration ./...          # TestCorpus: quarry's database corpus on SQLite; the on-disk tests
go test -tags=integration -run 'TestCorpus/ExecutorContract' .   # one case
go test -tags=unit -run '^$' -bench BenchmarkListPartial -benchmem .   # a wide row's page, whole and under a field mask
QUARRY_SQLITE_STATEMENT_CACHE_SIZE=0 go test -tags=integration -run '^$' -bench BenchmarkWorkload -benchmem .   # the workload without the statement cache
```

The test databases (`MemoryDB`, `HookedMemoryDB`, `HookedFileDB`, `ReaderFileDB`) open through a `Connector` of `QUARRY_SQLITE_STATEMENT_CACHE_SIZE` statements, `DefaultStatementCacheSize` while it is unset, so one test binary times the workload with and without the cache for an A/B.

`make test-quarry-unit` and `make test-quarry-integration` run them with quarry's other modules.

`TestCorpus` (`corpus_integration_test.go`) runs quarry's database corpus (`internal/corpus`) on SQLite through this package, as `quarrypgx`'s runs it on PostgreSQL:

- The executor contract (changed and unchanged rows, junction counts, rollback, savepoints, batches, pages, transactions).
- The row contract over every row shape.
- The list, filter, patch, key, value, update, policy, relation and tenancy cases, the decimal and geo matrices among them (`TestCorpus/(DecimalMatrix|NumberKeys|GeoMatrix|FilterMatrix)$`).

This package's own tests cover `Open`'s settings, the version check, transactions and savepoints, a connection wait under the caller's context, and the functions.

The on-disk tests (`TestOnDisk_*`, `ondisk_integration_test.go`) run on a database file in the test's temporary directory and hold each setting of [SQLite configuration](../docs/operations/sqlite.md#database-settings): a reopen, a reader beside a writer in each journal mode, the busy timeout, the write lock each update path takes, and backups. They coordinate the connections through channels, a statement hook (`HookedFileDB`, `dbtest.OnStatement`) and SQLite's own locks, never sleeps, so they are deterministic under `-race`.

Of the functions:

- `TestDecimalKey_EqualExactlyWhereTextIsEqual` compares every pair of stored forms in SQL (INTEGER, REAL, TEXT in plain and exponent notation, a member's JSON string, either zero, BLOB, NULL and text that is no number), and each with the canonical text a filter binds. Two keys are equal exactly where `parse_decimal`'s texts are, and NULL together.
- `TestDecimalKey_AgreesWithDecimal` holds `Decimal` and `DecimalKey`, called directly, to the same rule over Go values a driver hands them (zero of either sign, an integer and a REAL around 2^63, REALs that are not finite), and pins each one's text.
- `TestCanonical` calls `parse_canonical` in SQL over each kind's stored forms, a BLOB, NULL and the kinds it refuses.
- `internal/canonical` checks that two stored forms share a form exactly where they are one value, and that a form's form is itself.
- `TestCorpus/ComposedPatch_ApplyAgreesWithTheDatabase` checks that SQLite's change predicate reaches `Apply`'s verdict over values another writer stored in other forms.
- `internal/decimals` checks over generated literals that the key orders as `core.CompareDecimals` does.
- `internal/geo` checks the distance against GeographicLib's test set, and with PostGIS (`QUARRY_POSTGIS_DSN`) thousands of seeded distances and points on polygons' vertices and edges against PostGIS.
