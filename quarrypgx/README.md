# quarry/quarrypgx

quarry's PostgreSQL provider, a module of its own: `github.com/ashtonian/quarry/quarrypgx`, which brings `github.com/jackc/pgx/v5` into the module graph of an application that requires it, and no other driver.

- `Open` opens a pgx pool from `Config`, with the limits its settings give, and returns the provider on it (`Database`).
- `New` opens a `*quarry.Provider` over a `*pgxpool.Pool` the application opened itself.
- `Tx` wraps a transaction of the application's own for a resource to run in (`Resource.In`).
- `StatementsIn` sends the application's own statements in a transaction quarry writes in.

Every resource built on the provider (`quarry.New`) compiles for `filtersql.Postgres` and runs its lists, facets, queries and updates on that pool, the statements of each step in one pgx batch.

The provider's API is the one every quarry provider has: [`quarrysql`](../quarrysql/README.md) is SQLite's, and [`quarryprovider`](../quarryprovider/README.md) opens whichever an application's configuration names among those its binary links (`Choice`). Providers are alternatives chosen at startup: quarry never moves data between them or runs one beside another.

The provider runs on **PostgreSQL 19**, in a database encoded UTF8 ([supported PostgreSQL](../docs/reference/postgresql.md#supported-postgresql)).

## Quick start

```sh
go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrypgx@latest
```

```go
db, err := quarrypgx.Open(ctx, cfg) // cfg quarrypgx.Config: its DSN, and the pool's limits
defer db.Close()                   // after the HTTP server has drained
products, err := quarry.New[Product](db.Provider(), "products", quarry.TenantColumn("tenant_id"), quarry.PageSize(25, 100),
	quarry.Operations(quarry.OperationList, quarry.OperationFacets, quarry.OperationUpdate))
err = db.Provider().Check(ctx) // every resource built, before serving: refuses a declaration the schema contradicts

// scopeOf scopes each request to the tenant its verified credential names, never the request's own.
routes, err := exchange.Routes(products, scopeOf)
binding, err := quarryhttp.New(quarryhttp.WithErrorHandler(s.unauthenticated)) // the application's own errors: a 401
err = binding.Mount(mux, "/api/products", routes) // GET /api/products, POST /api/products/query, PATCH /api/products/{id}, …
```

The complete recipe — the resources' declaration, an authenticated tenant scope, the list, facet and Merge Patch routes, their error handling — is the [example server](../examples/server/README.md), which serves it on PostgreSQL through `Open` (`quarrypgx.Choice`) and runs its walkthrough there in CI. On a pool the application opens itself, with its own tracer or `pgxpool.Config` hooks, hand it to `New`:

```go
pool, err := pgxpool.NewWithConfig(ctx, poolConfig) // the application's pool, its limits set
p, err := quarrypgx.New(ctx, pool)                   // checks the database has pg_c_utf8
```

## Where to start

- **Reference:** the [PostgreSQL provider](../docs/reference/postgresql.md): what each request does to the database, list consistency, retries, read replicas, execution modes, JSON storage, search and estimated totals.
- **Operations:** [operate quarry on PostgreSQL](../docs/operations/postgresql.md) (health, shutdown, timeouts, server-side bounds, locks, observability), [PostgreSQL errors](../docs/operations/postgresql-errors.md), [the catalog check](../docs/operations/catalog-check.md) and [index design](../docs/operations/indexes.md).
- **Guides:** [integrate](../docs/guides/integrate.md#postgresql) and [transactions](../docs/guides/transactions.md).
- **Choosing a provider:** [providers](../docs/reference/providers.md) and the [capability matrix](../docs/reference/capabilities.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarrypgx). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Open a pool from configuration | `Open`, `Config`, `Database` | [Configuration](#configuration) |
| Serve a pool the application opened | `New`, `Option` | [Configuration](#configuration) |
| Run quarry's writes in the application's transaction | `Tx` | [Transactions](../docs/guides/transactions.md) |
| Send the application's own statements, or sqlc's, in a transaction quarry writes in | `StatementsIn`, `Statements` | [The application's own statements](../docs/guides/transactions.md#the-applications-own-statements) |
| Let configuration choose the provider | `Choice`, `Name` | [`quarryprovider`](../quarryprovider/README.md) |
| Read on a replica | `Reader`, `reader.dsn` | [Read replicas](../docs/reference/postgresql.md#read-replicas) |
| Run an aborted transaction again | `Retries`, `DefaultMaxAttempts` | [Retries](../docs/reference/postgresql.md#retries) |
| Run behind a pooler, or in another pgx execution mode | The pool's `DefaultQueryExecMode` | [Execution modes](../docs/reference/postgresql.md#execution-modes) |
| Bound the settles and the catalog reads | `SettleTimeout`, `CatalogTimeout`, `SkipCatalogCheck` | [Timeouts](../docs/operations/postgresql.md#timeouts), [the catalog check](../docs/operations/catalog-check.md) |
| Refuse a resource that declares no tenancy | `RequireTenancy` | [Tenancy](../docs/guides/tenancy.md) |
| Report every stage the provider runs | `Observer` | [Observability](../docs/operations/postgresql.md#observability) |
| Bound the `$in` sets a jsonb path compares by containment | `ContainmentMaxValues` | [Index design](../docs/operations/indexes.md) |

## Configuration

`Config` is what `Open` opens, loaded through [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md) (v0.19.0 or later; its `config` tag names and defaults) or built in code. A setting left unset takes its default either way:

- Built in code that is a zero field, so a `Config` that names its DSN alone opens with every default below.
- Loaded, config's validation refuses a zero that a source sets for a setting that must be positive.
- `max_conn_lifetime_jitter`, whose default is not zero, takes a negative value for none.

`Open` checks every setting whichever way it was built, and refuses one out of range naming it; its errors never quote a DSN. `TestConfig_ZeroSettingsAreTheTagDefaults` holds the defaults `Open` fills in equal to the `default` tags configuration reads.

The provider settings, `settle_timeout`, `catalog_timeout`, `skip_catalog_check`, `retry_backoff`, `retry_backoff_max`, `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout` and `transaction_timeout`, the execution settings, `default_query_exec_mode`, `statement_cache_capacity` and `description_cache_capacity`, and the pool settings, `max_conns` to `ping_timeout`, are fields of three embedded structs both pgx providers share, [`quarryconfig`](../quarryconfig/README.md)'s `ProviderConfig`, `ExecutionSettings` and `PoolSettings`. Configuration reads them as keys of `Config` itself, as below, and code sets them as its own fields (`quarrypgx.Config{DSN: dsn, MaxConns: 20}`).

The reader's, under `reader`, are its DSN and the same pool settings, its own (`quarryconfig.ReaderSettings`): they default as the pool's do, so code names the DSN and whichever of the others it wants different (`Reader: quarryconfig.ReaderSettings{DSN: replica, MaxConns: 40}`).

| Setting | Type | Default | Description |
|---|---|---|---|
| `dsn` | string (sensitive) | none | A `postgres://` or `postgresql://` URL or a keyword/value string, without the keys a setting holds ([DSN keys](#dsn-keys)). Redacted in every config printout |
| `settle_timeout` | duration | `10s` (`core.DefaultSettleTimeout`) | Bounds each statement that settles a write or a transaction the provider began, and the `ROLLBACK` of a one-snapshot list that failed; `SettleTimeout`, below. Must be positive |
| `catalog_timeout` | duration | `5s` (`core.DefaultCatalogTimeout`) | Bounds each read of the catalog that checks the resources' declared column types or reads the lookup tables `Check` names, its wait for a connection included; `CatalogTimeout`, below. Must be positive |
| `skip_catalog_check` | bool | `false` | Read no constraint from the catalog, for a role that may not read `pg_index`, `pg_class` or `pg_constraint`: no declared unique constraint or has-many's `OnDelete` is checked; `SkipCatalogCheck`, below |
| `containment_max_values` | int | `0` | `ContainmentMaxValues`, below |
| `max_attempts` | int | `1` (`DefaultMaxAttempts`) | The most times a write or a one-snapshot list in a transaction of its own, or a `Provider.Transact` function, runs, its first attempt included; `1` never runs anything again. Set more only where a `Provider.Transact` function can run again from its start ([retries](../docs/reference/postgresql.md#retries)). At least 1 |
| `retry_backoff` | duration | `10ms` (`core.DefaultRetryBackoff`) | The bound on the random wait before a second attempt; each later bound doubles. Positive |
| `retry_backoff_max` | duration | `1s` (`core.DefaultRetryBackoffMax`) | The largest bound on a wait between attempts; at least `retry_backoff` |
| `statement_timeout` | duration | `0` (the server's own) | How long the server runs a statement before it cancels it; the session timeouts, below. 0, or at least `1ms` |
| `idle_in_transaction_session_timeout` | duration | `0` (the server's own) | How long a session may sit in an open transaction between statements before the server ends it; the session timeouts, below. 0, or at least `1ms` |
| `lock_timeout` | duration | `0` (the server's own) | How long a statement waits for one lock before the server cancels it; the session timeouts, below. 0, or at least `1ms` |
| `transaction_timeout` | duration | `0` (the server's own) | How long a transaction may last before the server ends it; the session timeouts, below. 0, or at least `1ms` |
| `default_query_exec_mode` | string (`quarryconfig.QueryExecMode`) | `cache_statement` | How pgx runs a statement on both pools: `cache_statement`, `cache_describe`, `describe_exec`, `exec` or `simple_protocol` ([choosing one](../docs/reference/postgresql.md#choosing-an-execution-mode)) |
| `statement_cache_capacity` | int | `512` | Most statements each connection keeps prepared under `cache_statement`, the least recently used leaving first; at least 1 |
| `description_cache_capacity` | int | `512` | Most statement descriptions each connection keeps under `cache_describe`, the least recently used leaving first; at least 1 |
| `max_conns` | int | `10` | Most connections the pool opens; at least 1 |
| `min_conns` | int | `0` | Connections the pool keeps open while idle; 0 to `max_conns` |
| `min_idle_conns` | int | `0` | Idle connections the pool keeps ready beside those in use, within `max_conns`, so a request in a burst does not wait for one to open; 0 to `max_conns` |
| `max_conn_lifetime` | duration | `1h` | Age at which the pool closes a connection once it is released; positive |
| `max_conn_lifetime_jitter` | duration | `5m` | Most time past `max_conn_lifetime` the pool adds at random to each connection's age limit, in whole seconds, so connections opened together, as after a restart or failover, do not all close and reconnect at once; `0` takes the default, and a negative value adds none |
| `max_conn_idle_time` | duration | `30m` | Idle time after which the pool closes a connection; positive |
| `health_check_period` | duration | `1m` | How often the pool checks idle connections and closes expired ones; positive |
| `connect_timeout` | duration | `5s` | Bound on opening one connection, TLS and authentication included; positive |
| `ping_idle_time` | duration | `1s` | Idle time past which the pool pings a connection, one round trip, before it gives it to a request; positive |
| `ping_timeout` | duration | `0s` | Bound on that ping, after which the pool closes the connection and takes another; `0` leaves it the request's own deadline alone. Not negative |
| `reader.dsn` | string (sensitive) | none | A read replica's DSN, or a pooler's that routes to one, read as `dsn` is: the [reader](../docs/reference/postgresql.md#read-replicas) `Open` opens beside the pool, which lists, facets and gets outside a transaction read on. Empty opens none, and every read runs on the pool. Redacted in every config printout |
| `reader.max_conns` | int | `10` | Most connections the reader's pool opens; at least 1 |
| `reader.min_conns` | int | `0` | Connections the reader's pool keeps open while idle; 0 to `reader.max_conns` |
| `reader.min_idle_conns` | int | `0` | As `min_idle_conns`, for the reader's pool |
| `reader.max_conn_lifetime` | duration | `1h` | As `max_conn_lifetime`, for the reader's pool |
| `reader.max_conn_lifetime_jitter` | duration | `5m` | As `max_conn_lifetime_jitter`, for the reader's pool |
| `reader.max_conn_idle_time` | duration | `30m` | As `max_conn_idle_time`, for the reader's pool |
| `reader.health_check_period` | duration | `1m` | As `health_check_period`, for the reader's pool |
| `reader.connect_timeout` | duration | `5s` | As `connect_timeout`, for the reader's pool |
| `reader.ping_idle_time` | duration | `1s` | As `ping_idle_time`, for the reader's pool |
| `reader.ping_timeout` | duration | `0s` | As `ping_timeout`, for the reader's pool |

More on some of those settings:

- `dsn`: it has no default and no `validate` tag, so an application that links this provider beside another loads its settings without one while configuration chooses the other; `Open` refuses it empty.
- `max_attempts`: it runs again after a serialization failure (`40001`) or a deadlock (`40P01`), and a list after a `COMMIT` whose outcome is unknown too.
- The session timeouts, `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout` and `transaction_timeout`, are set as each connection of the pool and of the reader's starts, in whole milliseconds; 0 sends nothing. A DSN that sets the same parameter beside its setting is refused, naming both. Behind PgBouncer, which refuses a startup parameter it neither tracks nor ignores, leave them unset and set them on the role. How to choose them, and what each does to a `COMMIT`: [server-side bounds](../docs/operations/limits.md#server-side-bounds).
- `ping_idle_time`: the ping finds a connection the server or a proxy closed while it sat idle, before a request fails on it. Raise it where that round trip, which every request after a quiet second pays, costs more than the rare request that finds its connection gone.
- `ping_timeout`: without one, a connection whose network went silent holds the request that was given it until the request's own deadline.

### DSN keys

Each thing is set in one place, so `Open` refuses a DSN that carries what a setting holds, `dsn` or `reader.dsn`, and names the setting. Under `reader.dsn` a pool's setting is the one under `reader`, and the execution settings are the one set both pools share.

| DSN key | Set it with |
|---|---|
| `pool_max_conns`, `pool_min_conns`, `pool_min_idle_conns` | `max_conns`, `min_conns`, `min_idle_conns` |
| `pool_max_conn_lifetime`, `pool_max_conn_lifetime_jitter`, `pool_max_conn_idle_time` | `max_conn_lifetime`, `max_conn_lifetime_jitter`, `max_conn_idle_time` |
| `pool_health_check_period`, `pool_ping_timeout` | `health_check_period`, `ping_timeout` |
| `connect_timeout`, and `PGCONNECT_TIMEOUT` | `connect_timeout` |
| `default_query_exec_mode`, `statement_cache_capacity`, `description_cache_capacity` | the setting of the same name |
| `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout`, `transaction_timeout` | the setting of the same name, or the DSN: refused only where both set it |

A key of a service file (`service`, `PGSERVICEFILE`) is the DSN's own, and refused alike. pgx reads the keys libpq defines for a connection: its address, credentials and TLS (`sslmode`, `sslrootcert`, `channel_binding`), `target_session_attrs`, and `service`. Any other key reaches the server as a session parameter on each connection: `search_path`, `application_name`, `client_connection_check_interval`.

## Options

`New` takes these options:

| Option | Type | Default | Description |
|---|---|---|---|
| `ContainmentMaxValues(n)` | int | `0` (`filtersql.DefaultContainmentMaxValues`, 256) | The largest `$in` set a jsonb path compares by containment, which `GIN (doc jsonb_path_ops)` serves; a negative value compares none so. |
| `SettleTimeout(d)` | `time.Duration` | `10s` (`core.DefaultSettleTimeout`) | Bounds each statement that settles a write, the `COMMIT` and `ROLLBACK` of a transaction the provider began (`Provider.Begin`, `Provider.Transact`), and the `ROLLBACK` of a one-snapshot list (`quarry.OneSnapshot`) that failed with its transaction still open, each of which runs past the caller's cancellation. Must be positive. |
| `CatalogTimeout(d)` | `time.Duration` | `5s` (`core.DefaultCatalogTimeout`) | Bounds each read of the catalog (`pg_attribute`, `pg_type`, `pg_enum`; `pg_index`, `pg_class`) that checks what the resources declare of their columns and unique constraints, `quarry.Provider.Check`'s or a resource's first request's, or reads the lookup tables `Check` names ([the catalog check](../docs/operations/catalog-check.md)). Must be positive. |
| `SkipCatalogCheck()` | — | the check reads the unique indexes and foreign keys | Reads no constraint from the catalog (the `constraints` statement is not sent), for a role that may not read the schema's indexes. |
| `RequireTenancy()` | — | a resource may declare neither | Every resource bound on the provider declares `quarry.TenantColumn` or `quarry.Global`: `quarry.New`, `Definition.Bind` and `Model.Bind` refuse one that declares neither with `quarry.ErrTenancyUndeclared` naming its table, so a multi-tenant application fails at startup rather than at a scoped request (500 E2122). |
| `Retries(p)` | `core.RetryPolicy` | `DefaultMaxAttempts` (1) attempt, `core.DefaultRetryBackoff` to `core.DefaultRetryBackoffMax` | How a write or a one-snapshot list in a transaction of its own, and an application's function run by `quarry.Provider.Transact`, runs again after `40001` or `40P01`, and a one-snapshot list after a `COMMIT` whose outcome is unknown too ([retries](../docs/reference/postgresql.md#retries)). |
| `Observer(o)` | `observe.Observer` | none: nothing is reported | Reports each stage the provider runs to `o`: every wait for a pool connection (`acquire`), every statement of a resource's requests and every one that begins or settles their transaction or savepoint, and each read of the catalog (`catalog` and `constraints`, of operation `check`) ([observe stages](../docs/operations/observability.md)). |
| `Reader(pool)` | `*pgxpool.Pool` | none: every read runs on `New`'s pool | Runs the reads outside a transaction on `pool`, a read replica's or a pooler's that routes to one ([read replicas](../docs/reference/postgresql.md#read-replicas)). `New` checks its server and database as its own, and refuses a nil pool and its own before any statement. `pool` stays the application's to close. |

`Open` and `Choice` take those (`OpenOption`), and these of the pools they open (`PoolOption`), which `New` cannot: its pools are built. Each holds on the pool's connections and `reader.dsn`'s alike.

| Option | Type | Default | Description |
|---|---|---|---|
| `Tracer(t)` | `pgx.QueryTracer` | none: nothing is traced | Traces what pgx does on both pools' connections, each query and, where `t` has the method for it, each batch, connect, prepare and acquire. It sees SQL and arguments, where an `Observer` is told of the provider's stages ([observability](../docs/operations/postgresql.md#observability)). |
| `BeforeConnect(f)` | `func(context.Context, *pgx.ConnConfig) error` | none | Runs `f` before each connection opens, on a copy of its configuration that `f` may change: a password or token that rotates, a client certificate. |
| `AfterConnect(f)` | `func(context.Context, *pgx.Conn) error` | none | Runs `f` on each connection once it opens, before a request is given it: a type registered, a role set. |
| `TLSConfig(c)` | `*tls.Config` | the DSN's `sslmode`, `sslrootcert`, `sslcert` and `sslkey` | Reaches every host by TLS under `c`, for roots or certificates no file holds. |
| `DialFunc(f)` | `pgconn.DialFunc` | the system's dialer | Opens the network connection under each of the pools', and each cancel request's: a tunnel, a proxy, a cloud provider's connector. |
| `LookupFunc(f)` | `pgconn.LookupFunc` | the system's resolver | Resolves the DSN's hosts, for names only the far side of `DialFunc` can. |

### Option details

- `BeforeConnect(f)`:
  - `f` tells the pool's connections from the reader's by the configuration's `Host`.
  - It has `connect_timeout` to return in, and the connection `connect_timeout` after it.
  - Its error is the error of the request that waits for the connection, and so is a change to what a setting holds: `BeforeConnect: changed what the connect_timeout setting sets; set it there`.
- `AfterConnect(f)`: `f` has `connect_timeout` to return in, and its error closes the connection and fails the request that waits for it. What `f` sets on the session holds over a setting's value, and nothing checks it.
- `TLSConfig(c)`:
  - It takes the place of the DSN's ssl parameters: no host is tried without TLS, as `sslmode=prefer`, the default, would try one. `Open` refuses `sslmode=disable` beside it.
  - Each host's certificate is verified against its own name, unless `c` names a `ServerName`. A Unix socket stays as it is.
- pgxpool's `PrepareConn`, `AfterRelease` and `BeforeClose` have no option, since they change which connection the provider's statements run on. Build the pool and hand it to `New` for one of them.
- `SettleTimeout(d)`:
  - The statements that settle a write are `COMMIT`, `ROLLBACK`, `RELEASE SAVEPOINT` and `ROLLBACK TO SAVEPOINT`.
  - The application's transaction (`Tx`) settles under the context it gives.
  - A `COMMIT` sent with a write's last statement is bounded from the moment only the `COMMIT` is left to answer, or the caller's context ends.
  - A `COMMIT` still in flight when it runs out is `quarry.ErrCommitUnknown`; a list whose `ROLLBACK` runs out leaves its connection in the transaction, and the pool discards it.
- `CatalogTimeout(d)`:
  - It is the read's only bound, the wait for a pool connection inside it: one read answers every request waiting on it, so a caller whose context ends returns that error while the read goes on for the others.
  - A read it ends is not cached: the next `Check` or request reads again.
- `SkipCatalogCheck()`:
  - The check still reads the columns and judges the enums.
  - It judges no declared unique constraint (`quarry.Unique`), so one the migrations do not hold goes unnoticed until a write violates the index the database does hold, nor any has-many's `OnDelete` against the foreign keys.
  - A violation of the key is not told from one of another unique index: its `*quarryerr.ConstraintError` has `Key` unset and the database's name of the key's constraint.
  - A violation of a declared constraint is still named by it.
- `RequireTenancy()`: it is the application's declaration, so `Config` has no key for it. Leave it out in a single-tenant application, whose resources declare neither ([tenancy](../docs/guides/tenancy.md)).
- `Retries(p)`:
  - `core.RetryPolicy.MaxAttempts` attempts at most, the first included.
  - Before each later one a random wait from zero to a bound that starts at `core.RetryPolicy.Backoff` and doubles up to `core.RetryPolicy.MaxBackoff` (full jitter).
  - `core.RetryPolicy.Jitter` and `core.RetryPolicy.Sleep` let a test control the waits.
  - `New` refuses a policy out of range before any statement (`quarrypgx: retry max attempts 0: must be at least 1`).
- `Observer(o)`:
  - Each attempt of a transaction the provider runs again (`Retries`) reports its stages anew under its number (`observe.Stage.Attempt`).
  - The `COMMIT` and `ROLLBACK` of a transaction the application began and wrapped (`Tx`) are the application's and are not reported; the requests run in it are.
  - `o`'s methods must not panic; a typed nil pointer is an observer whose methods are called.

`Open` and `Choice` take the same options after `Config`, applied after the containment bound, settle timeout and catalog timeout `Config` sets, and the reader `reader.dsn` opens.

With `New`, the pool, its limits and its connections' settings (`MaxConns`, `MaxConnLifetime`, `MaxConnIdleTime`, `ConnConfig.ConnectTimeout`, `DefaultQueryExecMode`) belong to the application's `pgxpool.Config`; `Open` sets what `Config` and its pool options hold and leaves the rest at pgx's defaults and the DSN's.

## When it fails

- **`Open` or `New` refuses to start.** A DSN of another database or one that sets the pool, a CockroachDB server, a database without `pg_c_utf8`, or a setting out of range: the message names it ([PostgreSQL errors](../docs/operations/postgresql-errors.md#troubleshooting)).
- **A read misses a write the caller just made.** The reader is a replica behind the primary: read it with `quarry.Primary()` ([read replicas](../docs/reference/postgresql.md#read-replicas)).
- **`quarry.ErrCommitUnknown`.** A `COMMIT` went unanswered, so the write may or may not have been applied ([failure modes](../docs/operations/postgresql-errors.md#failure-modes)).
- **`quarry.ErrSerialization`.** PostgreSQL aborted the transaction (`40001`, `40P01`), which kept nothing. It is returned at once unless `max_attempts` allows another run ([retries](../docs/reference/postgresql.md#retries)).
- **An update waits on a lock, or fails with `55P03`.** Another transaction holds the target rows ([concurrent updates](../docs/operations/postgresql.md#concurrent-updates)).
- **A resource is refused.** `quarry.ErrTableNotFound`, `quarry.ErrColumnNotFound` or a `*quarryerr.DeclarationError`: the schema contradicts the declaration ([the catalog check](../docs/operations/catalog-check.md)).
- **A statement fails.** A `*quarryerr.StatementError` names the table and the statement ([failure modes](../docs/operations/postgresql-errors.md#failure-modes)).
- **The build fails at `contract.go`.** quarry and this module are at different releases ([versions](../docs/reference/providers.md#versions)).

## Security

- `Config.DSN` and `Config.Reader.DSN` are `sensitive`: config printouts, diffs and usage tables redact them, and no error `Open` returns quotes either (pgx's own parse errors, which can, are replaced).
- Give the reader a role that may only read: quarry never writes on it.
- TLS is the DSN's (`sslmode`), or `TLSConfig`'s, which no host is then tried without.
- A `Tracer` is given SQL and its arguments, tenants' values among them: keep them out of what it exports.
- The tenant, authorization policy and deleted-row visibility come only from the `quarry.Scope` the server passes; the provider adds no predicates and takes none from the request.
- Includes read junction rows in the plan's tenant.
- SQL text comes from the plan, never from request strings, and every value is a bound argument.

## Code map

| File | Responsibility |
|------|----------------|
| `go.mod`, `contract.go` | The module, which requires quarry at its own release, and the compile-time check that the quarry it builds against is that release ([versions](../docs/reference/providers.md#versions)) |
| `open.go` | `Config` (the provider, execution and pool settings embedded from `quarryconfig`, and the reader's), `Open`, its checks and the options it alone takes (`OpenOption`, `PoolOption`), the pools' configuration, the reader's included, `Database`, `Choice` |
| `quarrypgx.go` | `New`, which assembles the provider through the pgx transport ([`internal/pgxconn`](../internal/pgxconn/README.md), `pgxconn.Assemble`) from the settings the `Option`s set (`pgxconn.Settings`) and what is PostgreSQL's own; `Tx` |
| `statements_in.go` | `StatementsIn`, `Statements`: the application's own statements in a transaction of the provider |
| `export_test.go` | `NewBackend`: the provider's `sqlexec.Config`, which the corpus opens the provider from and drives below the root package |
| `imports_test.go` | No HTTP stack linked (`net/http`) |
| `corpus_integration_test.go` | `TestCorpus`: quarry's database corpus (`internal/corpus`) on PostgreSQL, as `quarrysql`'s runs it on SQLite |
| `workload_integration_test.go` | `TestWorkload` and `BenchmarkWorkload`: the corpus's database workload on PostgreSQL, its plans, custom and from the plan cache, and its requests' allocations held to their budgets ([database workload](../docs/internals/database-workload.md)) |
| `statements_in_integration_test.go` | A statement sent each way `pgx.Tx` sends one, kept or undone with quarry's write |
| `new_test.go` | What `New` refuses before any statement, a retry policy out of range, a nil reader and one on its own pool included |
| `retry_integration_test.go` | Writes and `Transact` functions PostgreSQL aborts: run once by default, run again to success under a policy, each attempt's stages numbered, stopped at the bound, a write in the application's transaction never run again, and `Open` taking the policy from `max_attempts` |
| `open_test.go`, `open_integration_test.go` | `Config`'s defaults against the provider's, every refusal of `Open` naming its setting, the reader's included, `Choice`; a pool `Open` opens on the test server, and the reader's pool beside it |
| `pool_settings_integration_test.go` | Each pool and execution setting read back from both pools `Open` opens, and the tracer, connect hooks, dialer and resolver run on both |
| `session_timeouts_integration_test.go` | The session timeouts on both pools' connections, the server's own where none is set, and what each does to the statement it ends |
| `internal/crossserver` | `New` and `Open` refusing a CockroachDB server as the writer or the reader (`make test-quarry-cross-server`), apart from the other integration tests so that it builds without the corpus |
| `internal/pgtest` | The test servers' fresh schemas (`QUARRY_POSTGRES_DSN`, `QUARRY_POSTGIS_DSN`, `QUARRY_REQUIRE_PG`, `QUARRY_TEST_TIMEOUT`), the servers' citext and PostGIS created once per process before any test; a fresh database reached directly and through PgBouncer (`PgBouncer`: `QUARRY_PGBOUNCER_TRANSACTION_DSN`, `QUARRY_PGBOUNCER_STATEMENT_DSN`, `QUARRY_REQUIRE_PGBOUNCER`) |
| `pgbouncer_integration_test.go` | Every path in every execution mode behind PgBouncer in transaction mode; in statement mode plain lists served, a one-snapshot list and an update refused up front with nothing sent |
| `plans_integration_test.go` | The plans PostgreSQL gives the set renderings the builder chooses, custom and generic: a GIN index or the column's index serves them |
| `partial_integration_test.go` | A list under a field mask (`ListPartial`) selecting only the mask's columns and the page's own, read off a pgx tracer, in every exec mode, and its partial items |
| `bench_integration_test.go` | `BenchmarkListPartial`, `BenchmarkListExpand`, `BenchmarkStages`, `BenchmarkTypedWrites`, `BenchmarkDistantWrites` and `BenchmarkDistantReads` |
| `include_integration_test.go` | An include of a native UUID key reads it back as its canonical text |
| `key_catalog_integration_test.go` | The key the catalog check takes by PostgreSQL's unique indexes: one with an `INCLUDE` column and a deferrable one taken; an index that is not valid, a `NOT NULL` that is not validated and a materialized view's refused |
| `key_types_integration_test.go` | Keys of uuid, a uuid NOT NULL domain, enum, citext, varchar and int2 columns in every exec mode, and every statement sent replayed through database/sql |
| `batch_types_integration_test.go` | Dates, times, timestamps, intervals and lists a batch writes stored as single creates store them, in every exec mode |
| `typed_values_integration_test.go` | Values of bigint, double precision, numeric, timestamptz, date, uuid and boolean columns, and a date and an integer text columns hold, in every exec mode, and every statement sent replayed through database/sql |
| `json_integration_test.go` | Typed JSON lists/updates, nulls, projections and failure isolation in every execution mode |
| `quarrypgx_integration_test.go` | Page walks, tenancy, every exec mode, snapshots, one-snapshot lists, updates (guarded ones, on the pool and in a transaction, with relations and rereads), rollback, `Provider.Begin` and `Tx` |
| `cancel_integration_test.go` | Concurrent relation replaces of one owner; `Current`'s locks held through an update's later sends; a list, an update and a `COMMIT` cancelled or past a deadline |
| `civil_date_integration_test.go`, `column_type_integration_test.go`, `sql_text_values_integration_test.go` | Native date, network, interval and text values read back through the row contract and cursors |

### What the longer files hold

- `quarrypgx.go`: what is PostgreSQL's own is the dialect, the check that the pool's database and the reader's have its collation (`checkCollation`), and what every pgx handle of the provider's shares (`transportConfig`).
- `retry_integration_test.go`: the aborts are `40001` and `40P01`, from triggers at the statement and at `COMMIT`.
- `open_test.go`, `open_integration_test.go`: the pool `Open` opens is one with the configured limits, running a resource, and with the session parameters its DSN names (`statement_timeout`, `idle_in_transaction_session_timeout`); the reader's pool is one with its own limits, read-only, pinged and closed with it.
- `bench_integration_test.go`:
  - `BenchmarkListPartial`: a 100-row page of wide rows through `List` and `ListPartial`, whole and under a two-field mask, encoded ([field mask](../docs/guides/response-fields.md#field-mask)).
  - `BenchmarkListExpand`: a page of owners with their children as keys, as a second list, and expanded, whole and under a mask.
  - `BenchmarkStages`: a list and an update on a provider without an observer and on one observed by a counter, the cost of reporting stages.
  - `BenchmarkDistantWrites`: a create, an update and a delete of one row with a millisecond added to each round trip, and how many each takes.
  - `BenchmarkDistantReads`: a list and a get with their related keys, or their related rows, measured alike.
  - `BenchmarkTypedWrites`: creates, and updates by merge patch, of 1 to 500 rows over bigint, double precision, numeric, timestamptz, date, uuid and boolean columns.
- `key_types_integration_test.go`: each relation kind's include and expansion, pair writes beside a NOT NULL domain column left to its default, and an update by keys of two columns writing and including their pairs.
- `typed_values_integration_test.go`: an update writing each, `$eq` and `$in` finding each, and a walk over a float key holding NaN and the infinities.
- `quarrypgx_integration_test.go`: the one-snapshot lists run beside a committing writer, in each isolation, after a failed first, last or only batch and after a rollback that goes unconfirmed.
- `cancel_integration_test.go`:
  - A list and an update cancelled mid-statement, a one-snapshot list cancelled while its includes wait under either cancellation handler, and an update past its deadline in a policy subquery: the error, the rollback and the pool's next call.
  - A `Provider.Begin` transaction's `Commit` and `Rollback`, and `Provider.Transact`'s commit, past the caller's cancellation, and the settle timeout bounding that `COMMIT`.
  - A caller's `COMMIT` cancelled in its deferred triggers, a refusal (`57014`) that kept nothing.

### Dependencies

- *Imports*: `quarry`, `quarry/core`, `quarry/filter`, `quarry/observe` (the stages it reports), `quarry/quarryprovider`, `quarry/internal/backend`, `quarry/internal/engine` (the provider and transaction handles it constructs), `quarry/internal/sqlexec`, `quarry/internal/dialect`, `quarry/internal/pgxconn` (the pgx transport it shares with `quarrycrdb`), `github.com/jackc/pgx/v5`
- *Imported by*: applications serving quarry resources on PostgreSQL, through `Open`, `Choice` or `New`
- *Module boundary*: the PostgreSQL provider, released with quarry at one version ([versions](../docs/reference/providers.md#versions)); quarry's own module requires no driver

### Tests

From this module's directory (the repository's `go.work` builds it against the working tree's quarry):

```bash
go test -tags=unit ./...                                                     # without a database
QUARRY_POSTGRES_DSN=postgres://… go test -tags=integration -count=1 ./...     # TestCorpus and every pgx execution mode, against PostgreSQL
QUARRY_POSTGRES_DSN=postgres://… go test -tags=integration -run '^$' -bench BenchmarkListPartial -benchmem .   # a wide row's page, whole and under a field mask
QUARRY_POSTGRES_DSN=postgres://… QUARRY_PGBOUNCER_TRANSACTION_DSN=postgres://… QUARRY_PGBOUNCER_STATEMENT_DSN=postgres://… \
  go test -tags=integration -count=1 -run TestPgBouncer .                      # every path behind PgBouncer in each pool mode
```

`make test-quarry-unit` and `make test-quarry-integration` run them with quarry's other modules. `TestNew_RefusesACockroachDBServer` needs a CockroachDB server too (`QUARRY_COCKROACH_DSN`, `make quarry-cockroach-up`) and skips without it unless `QUARRY_REQUIRE_COCKROACH=1`; `make test-quarry-cross-server` runs it with quarrycrdb's counterpart, as CI's `quarry-example` job does with both servers up.

`make quarry-postgres-up` starts the PostGIS server the integration suite uses, and a PgBouncer in transaction and one in statement pool mode in front of it, and prints the exports of all four variables ([verification](../docs/internals/verification.md)). Each PostgreSQL test's deadline is `QUARRY_TEST_TIMEOUT`, a Go duration (default `30s`); raise it on a contended host.

A PgBouncer DSN names a PgBouncer that pools `QUARRY_POSTGRES_DSN`'s server and serves every database of it under its own name (a `*` entry in `[databases]`): each PgBouncer test creates a database of its own and connects to it both directly and through the PgBouncer, replacing the DSN's database. A PgBouncer test skips while its variable is unset, unless `QUARRY_REQUIRE_PGBOUNCER=1`, which CI's `quarry-postgres` job sets.
