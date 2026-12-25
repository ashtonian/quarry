# Integrate quarry into an application

What quarry owns in an application and what the application keeps: the provider it opens, the contract a row type holds to, and where custom schemas and SQL expressions go. Read it before wiring quarry into a service.

## Ownership

quarry validates requests, compiles them under the server's scope, and runs them on the provider the application opened. It does not create tables, migrations or indexes, authenticate callers, retry writes (but for the CockroachDB provider, which runs a write in a transaction of its own again after a serialization failure: [CockroachDB](#cockroachdb)), or emit audit events. Choose the smallest entry point your application needs.

| Existing application | Use |
|---|---|
| A resource API: lists, gets and writes | A provider (`quarrysql.Open`, `quarrypgx.Open` or `quarrycrdb.Open`, or `quarryprovider.Open` to choose one by configuration), `quarry.New[T](provider, table)`, then `exchange.Routes` mounted by `quarryhttp`, or `List`, `Get`, `Create`, `Replace`, `Update`, `Delete` and `Restore` from handlers of its own ([Serve over HTTP](serve-over-http.md)) |
| A router other than `net/http`'s, or an encoding beside JSON | A binding of its own over `exchange.Routes`, or `quarryhttp.WithCodec`, held to the contract by `exchangetest.Check` ([Another router](serve-over-http.md#another-router), [Another encoding](serve-over-http.md#another-encoding)) |
| Entity-tags and conditional writes | `exchange.WithTagger` with `rowtag.Version`, `rowtag.Digest` or a tagger of its own ([Entity-tags](serve-over-http.md#entity-tags)) |
| A typed repository with its own statements | `quarryplan.QueryStatement` with `quarryplan.Columns`, or `quarryplan.ListQuery` / `quarryplan.ListPlan.Fragment` to compose the request into its SQL |
| Writes of its own that must commit with quarry's | `Provider.Begin`, or its own transaction through `quarrysql.Tx` / `quarrypgx.Tx` / `quarrycrdb.Tx`, then `Resource.In` ([Transactions](transactions.md)) |
| A read-modify-write that runs again when the database aborts it | `Provider.Transact`, with `ForUpdate` reads ([Concurrent writes](write-concurrency.md)) |
| An existing SELECT or UPDATE builder | `filtersql.NewSQLBuilder` and placeholder offsets |
| Rows held in the process, with no database server, for tests or development | `quarrysql.Open` on its default DSN, `:memory:`: SQLite in memory on one connection ([SQLite](#sqlite)) |
| A non-SQL store of its own | Parsed filters with `filtermem.Evaluate` ([evaluating outside SQL](filter-outside-sql.md)); typed patch application where supported |
| A generated API | Generate tags/schemas once, then call the same public parser APIs |
| A UI that builds filters dynamically | Schema registry plus the TypeScript validator/client |
| A generated client SDK | Its types and a thin binding over the TypeScript SDK or `quarry/client` ([generated SDKs](generate-a-typescript-sdk.md)) |

## Providers

A provider is the database every resource built on it runs on: SQLite, PostgreSQL or CockroachDB, one API on each, chosen once at startup. They are alternatives for different runtime requirements — an embedded file or in-memory database, a server or a distributed cluster — never layered or run side by side, and nothing moves data between them ([choosing a provider](../reference/providers.md)).

Each provider is a module of its own, released with quarry at one version, that owns its settings and how it opens:

- [`quarrysql`](../../quarrysql/README.md): `quarrysql.Config`, `quarrysql.Open`.
- [`quarrypgx`](../../quarrypgx/README.md): `quarrypgx.Config`, `quarrypgx.Open`.
- [`quarrycrdb`](../../quarrycrdb/README.md): `quarrycrdb.Config`, `quarrycrdb.Open`.

An application requires the module of each provider it runs on, so a binary carries only those drivers. One that runs on any of them, chosen by its configuration, links each and opens the one named through [`quarryprovider`](../../quarryprovider/README.md):

```go
// settings loaded with github.com/ashtonian/pkg/config: the provider's name,
// and each provider's own settings.
db, err := quarryprovider.Open(ctx, settings.DB.Provider,
	quarrysql.Choice(settings.DB.SQLite), quarrypgx.Choice(settings.DB.Postgres),
	quarrycrdb.Choice(settings.DB.CockroachDB))
defer db.Close()
devices, err := quarry.New[Device](db.Provider(), "devices", quarry.TenantColumn("tenant_id"))
```

An application that opens its database itself hands it to the provider package instead: `quarrysql.New(ctx, *sql.DB, opts...)`, `quarrypgx.New(ctx, *pgxpool.Pool, opts...)` or `quarrycrdb.New(ctx, *pgxpool.Pool, opts...)`. Each checks the database once as it opens — SQLite's release (`quarrysql.MinSQLiteVersion`), PostgreSQL's product and collation, CockroachDB's product — so a database a plan cannot run on fails at startup rather than on the first request.

### PostgreSQL

[`quarrypgx`](../../quarrypgx/README.md) is the PostgreSQL provider on a `*pgxpool.Pool`. The [example server](../../examples/server/README.md) is the complete recipe on `net/http`, its resources declared once and served on PostgreSQL as on every provider; its walkthrough runs there in CI.

Its options:

- The string collation (`quarrypgx.Collation`, `pg_c_utf8` by default, `filtersql.CollationC` on PostgreSQL 14–16).
- The largest `$in` set a jsonb path compares by containment (`quarrypgx.ContainmentMaxValues`).
- The settle timeout (`quarrypgx.SettleTimeout`).
- The bound on a read of the catalog (`quarrypgx.CatalogTimeout`). `Provider.Check`, called in `main` once the resources are built, runs that read to hold each resource's declared column types to the schema ([the catalog check](../operations/catalog-check.md)).
- The retry policy (`quarrypgx.Retries`, `max_attempts`).

By default a transaction PostgreSQL aborts (`40001` under `REPEATABLE READ` or `SERIALIZABLE`, or a deadlock's `40P01`) returns `quarry.ErrSerialization` at once. A policy of more than one attempt runs a write in a transaction of its own, a one-snapshot list and a `Provider.Transact` function again from its start, as `quarrycrdb` does by default ([retries](../reference/postgresql.md#retries)).

Every plan argument that carries a field's value is a `string`:

- A value binds as its canonical text, but a float as the shortest text that reads back as the same float64 (a `float32`'s widened value).
- A set or an array binds as one array literal of its elements' texts, each as the value alone binds, written as PostgreSQL writes an array (`{a,"b c","d\"e"}`).

PostgreSQL reads it as the type of the column it is compared with or written to, or as the cast the statement gives it where no column types it (`::jsonb`, `::numeric`, `::double precision`). So every pgx `QueryExecMode` the pool's configuration selects — including `QueryExecModeExec` and the simple protocol — runs them, and the column's own input reads each value, whatever type the column has (a date or an integer a text column holds).

Arguments the application writes with its own SQL (a policy's `RawArgs`, `quarryplan.QueryStatement`'s) bind as given. Interpolating values into SQL defeats parameterization; `pgx.NamedArgs` rewrites whole statements and is not a replacement for the plans' positional arguments.

### CockroachDB

[`quarrycrdb`](../../quarrycrdb/README.md) is the CockroachDB provider on a `*pgxpool.Pool`, over the pgx transport `quarrypgx` uses; the example server's handlers serve on it unchanged.

Its options:

- The largest `$in` set a JSONB path compares by containment (`quarrycrdb.ContainmentMaxValues`).
- The settle timeout (`quarrycrdb.SettleTimeout`).
- The bound on a read of the catalog (`quarrycrdb.CatalogTimeout`, as on PostgreSQL).
- The retry policy (`quarrycrdb.Retries`).

CockroachDB runs every transaction `SERIALIZABLE` and aborts one it cannot order with `40001`:

- A write in a transaction of its own (a create, replace, update, delete or restore, or a batch) runs again from its start, up to `max_attempts` attempts with a jittered wait between them, and its result is the attempt that committed.
- A write in the application's transaction returns `quarry.ErrSerialization` at once, with the transaction aborted ([Transactions](transactions.md)).

`quarrycrdb.FollowerRead` begins a read-only transaction at a snapshot in the past that the nearest replica serves, for lists; a write in it is refused. Where CockroachDB answers differently from PostgreSQL, the dialect renders PostgreSQL's answer or refuses the request ([differences](../reference/cockroachdb.md#differences-from-postgresql)). Its plan arguments are PostgreSQL's: each field value a `string`, a set or an array one array literal.

### SQLite

[`quarrysql`](../../quarrysql/README.md) is the SQLite provider on a `*sql.DB` of `modernc.org/sqlite`. The [example server](../../examples/server/) runs on it by default: its [handlers](../../examples/server/server.go) demonstrate combined and relation filters, list pages, schema discovery, facets, and merge patches under an authenticated tenant scope, and its tests execute the requests against SQLite and every other provider.

SQLite has no row lock, so a write that reads before it writes holds its targets only while it holds the write lock from its read to its write.

- The provider begins the transactions it settles itself with `BEGIN IMMEDIATE`.
- `database/sql` begins the application's own in the mode the connection string names.

`quarrysql.Open` opens the database with `_txlock=immediate` and a busy timeout, so a second writer waits for the first rather than failing with `SQLITE_BUSY`. It also opens it with foreign keys enforced (`_pragma=foreign_keys(1)`), which carry out a has-many's `OnDelete` and which SQLite leaves off.

A database opened by hand needs all three. It also needs:

- WAL mode for a file database (`sql.Open("sqlite", "./app.db?_journal_mode=WAL&_txlock=immediate&_busy_timeout=5000&_pragma=foreign_keys(1)")`).
- One connection for `:memory:`, which is a database per connection.
- `quarrysql.Register()` before it opens one: SQLite plans compare decimals, bound an int or float path's number members and decide geo filters through the functions it registers ([`quarrysql` functions](../reference/sqlite-functions.md)).

[SQLite configuration](../operations/sqlite.md#database-settings) covers the journal mode, the busy timeout, the transaction mode, foreign keys and backups, each with the test that holds it.

For tests and development, `quarrysql.Open` on its default DSN, `:memory:`, opens SQLite in memory on one connection: no file and no server, and nothing outlives the process. Where reads must run beside a write, open a database file in WAL mode instead, on a memory-backed volume where it must not touch disk.

Each provider has its own capabilities as well as its own SQL. Read [choosing a provider](../reference/providers.md) and [backend semantics](../reference/filter-grammar.md#type-capabilities), especially case folding ([search folds](../reference/capabilities.md#search-folds)), stemmed search, and geo differences. A custom SQL expression must be appropriate for the provider's database.

## Row contract

A row scans into the resource's type by column, never by position or by a driver's name mapping, which can disagree with the column a field compiles to:

- Each column scans into the field the resource compiled it from.
- A stored document is decoded with presence and key checks.
- A number in an `any` is a `json.Number` of its stored digits ([numbers in a stored document](../reference/value-model.md#numbers-in-a-stored-document)).
- SQLite's JSON and timestamp text is decoded.
- Fields of columns `quarry.ReadColumns` leaves out stay zero.
- A `quarry.ReadExpr` column scans its expression's value.

A statement of the application's own over the table selects `quarryplan.Columns(devices.Table())`, in that order, and reads its rows through `quarryplan.QueryStatement(ctx, devices, quarryplan.Statement{SQL: …, Args: …})`. One it runs on its own driver scans each row through `quarryplan.NewRowScanner(devices)`.

## Custom schemas and SQL expressions

Use `core.WithGeneratorOptions` to change table/column conventions or supply a `core.SQLColumnMapper`. For lower-level control, build `filter.ResourceSchema`, sort/search schemas, and patch paths explicitly. SQL expressions supplied by your mapper are trusted application code, never request text.

Declare a value the table holds in no column with `quarry.ReadExpr`, one SQL expression per dialect, rather than a hand-written projection ([computed columns](response-fields.md#computed-columns)). Declare typed document paths with `Resource.WithPaths` / `filter.PathDecl` to share filter, sort, facet and cursor semantics. A manual `FieldSchema.Expr` remains trusted application code and needs a matching type and backend interpretation. Prefer an indexed column when that is the intended storage model.
