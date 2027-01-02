# quarry/quarrycrdb

quarry's CockroachDB provider, a module of its own: `github.com/ashtonian/quarry/quarrycrdb`, which brings `github.com/jackc/pgx/v5` into the module graph of an application that requires it, and no other driver.

- `Open` opens a pgx pool on a CockroachDB cluster from `Config`, with the limits its settings give, and returns the provider on it (`Database`).
- `New` opens a `*quarry.Provider` over a `*pgxpool.Pool` the application opened itself.
- `Tx` wraps a transaction of the application's own for a resource to run in (`Resource.In`).
- `StatementsIn` sends the application's own statements in a transaction quarry writes in, or in a follower read.
- `FollowerRead` begins a read-only transaction at a snapshot a little in the past, which the replicas nearest the client serve.

Every resource built on the provider (`quarry.New`) compiles for `filtersql.Cockroach` and runs its lists, facets, queries and updates on that pool, the statements of each step in one pgx batch.

The provider's API is the one every quarry provider has: [`quarrypgx`](../quarrypgx/README.md) is PostgreSQL's, over the same pgx transport (`quarry/internal/pgxconn`), and [`quarryprovider`](../quarryprovider/README.md) opens whichever an application's configuration names among those its binary links (`Choice`). Providers are alternatives chosen at startup: quarry never moves data between them or runs one beside another. CockroachDB is the provider for horizontal scale: what it does differently from PostgreSQL, and why each difference is not a defect, is [below](../docs/reference/cockroachdb.md#differences-from-postgresql).

CI runs the provider on the CockroachDB release [supported CockroachDB](../docs/reference/cockroachdb.md#supported-cockroachdb) names.

## Quick start

```sh
go get github.com/ashtonian/quarry@latest github.com/ashtonian/quarry/quarrycrdb@latest
```

```go
db, err := quarrycrdb.Open(ctx, cfg) // cfg quarrycrdb.Config: its DSN, the retry bound, the pool's limits
defer db.Close()                    // after the HTTP server has drained
devices, err := quarry.New[Device](db.Provider(), "devices", quarry.TenantColumn("tenant_id"), quarry.PageSize(25, 100))
err = db.Provider().Check(ctx) // every resource built, before serving: refuses a declaration the schema contradicts

page, err := devices.List(ctx, req, quarry.Scope{Tenant: tenant})  // req from Table.ParseList, or the list route's
res, err := devices.Update(ctx, patch, quarry.ByID(id), quarry.Scope{Tenant: tenant}) // retried on 40001 within the bound
```

The routes are the ones every provider serves (`exchange.Routes`): the [example server](../examples/server/README.md) is the complete list, facet and Merge Patch API, unchanged on this provider, whose walkthrough CI runs on CockroachDB. On a pool the application opens itself, with its own tracer or `pgxpool.Config` hooks, hand it to `New`:

```go
pool, err := pgxpool.NewWithConfig(ctx, poolConfig) // the application's pool, its limits set
p, err := quarrycrdb.New(ctx, pool)                  // checks the server is CockroachDB
```

## Where to start

- **Reference:** the [CockroachDB provider](../docs/reference/cockroachdb.md): what each request does to the cluster, transactions and retries, follower reads, the reader, and every [difference from PostgreSQL](../docs/reference/cockroachdb.md#differences-from-postgresql).
- **Operations:** [operate quarry on CockroachDB](../docs/operations/cockroachdb.md) (health, shutdown, timeouts, server-side bounds, retries, observability), [CockroachDB errors](../docs/operations/cockroachdb-errors.md), [the catalog check](../docs/operations/catalog-check.md) and [index design](../docs/operations/indexes.md).
- **Guides:** [integrate](../docs/guides/integrate.md) and [transactions](../docs/guides/transactions.md).
- **Choosing a provider:** [providers](../docs/reference/providers.md) and the [capability matrix](../docs/reference/capabilities.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarrycrdb). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Open a pool from configuration | `Open`, `Config`, `Database` | [Configuration](#configuration) |
| Serve a pool the application opened | `New`, `Option` | [Configuration](#configuration) |
| Run quarry's writes in the application's transaction | `Tx` | [Transactions and retries](../docs/reference/cockroachdb.md#transactions-and-retries) |
| Let configuration choose the provider | `Choice`, `Name` | [`quarryprovider`](../quarryprovider/README.md) |
| Bound how often an aborted transaction runs again | `Retries`, `DefaultMaxAttempts` | [Transactions and retries](../docs/reference/cockroachdb.md#transactions-and-retries) |
| Send the application's own statements, or sqlc's, in a transaction quarry writes in | `StatementsIn`, `Statements` | [The application's own statements](../docs/guides/transactions.md#the-applications-own-statements) |
| Read a snapshot a little in the past from the nearest replica | `FollowerRead`, `Database.FollowerRead` | [Follower reads](../docs/reference/cockroachdb.md#follower-reads) |
| Read on another pool | `Reader`, `reader.dsn` | [Reader](../docs/reference/cockroachdb.md#reader) |
| Compile SQL for `filtersql.Cockroach` outside a provider | `ReadCatalog`, `Querier` | [Catalog check and parameter types](../docs/reference/cockroachdb.md#catalog-check-and-parameter-types) |
| Bound the settles and the catalog reads | `SettleTimeout`, `CatalogTimeout`, `SkipCatalogCheck` | [Timeouts](../docs/operations/cockroachdb.md#timeouts), [the catalog check](../docs/operations/catalog-check.md) |
| Refuse a resource that declares no tenancy | `RequireTenancy` | [Tenancy](../docs/guides/tenancy.md) |
| Report every stage the provider runs | `Observer` | [Observability](../docs/operations/cockroachdb.md#observability) |
| Make keys that spread new rows over the cluster | `quarrybind.UUIDv4` | [Which generator fits which database](../docs/guides/write-rules.md#which-generator-fits-which-database) |
| Bound the `$in` sets a JSONB path compares in a form an inverted index serves | `ContainmentMaxValues` | [Index design](../docs/operations/indexes.md) |

## Configuration

`Config` is what `Open` opens, loaded through [`github.com/ashtonian/pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md) (v0.19.0 or later; its `config` tag names and defaults) or built in code. A setting left unset takes its default either way:

- Built in code that is a zero field, so a `Config` that names its DSN alone opens with every default below.
- Loaded, config's validation refuses a zero that a source sets for a setting that must be positive.
- `max_conn_lifetime_jitter`, whose default is not zero, takes a negative value for none.

`Open` checks every setting whichever way it was built, and refuses one out of range naming it; its errors never quote a DSN. `TestConfig_ZeroSettingsAreTheTagDefaults` holds the defaults `Open` fills in equal to the `default` tags configuration reads.

The provider settings, `settle_timeout`, `catalog_timeout`, `skip_catalog_check`, `retry_backoff`, `retry_backoff_max`, `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout` and `transaction_timeout`, the execution settings, `default_query_exec_mode`, `statement_cache_capacity` and `description_cache_capacity`, and the pool settings, `max_conns` to `ping_timeout`, are fields of three embedded structs both pgx providers share, [`quarryconfig`](../quarryconfig/README.md)'s `ProviderConfig`, `ExecutionSettings` and `PoolSettings`. Configuration reads them as keys of `Config` itself, as below, and code sets them as its own fields (`quarrycrdb.Config{DSN: dsn, MaxConns: 20}`).

The reader's, under `reader`, are its DSN and the same pool settings, its own (`quarryconfig.ReaderSettings`): they default as the pool's do, so code names the DSN and whichever of the others it wants different (`Reader: quarryconfig.ReaderSettings{DSN: replica, MaxConns: 40}`).

| Setting | Type | Default | Description |
|---|---|---|---|
| `dsn` | string (sensitive) | none | A `postgresql://`, `postgres://`, `cockroach://`, `cockroachdb://` or `crdb://` URL (the last three read as the `postgresql://` URL pgx reads) or a keyword/value string, without the keys a setting holds ([DSN keys](#dsn-keys)). Redacted in every config printout |
| `settle_timeout` | duration | `10s` (`core.DefaultSettleTimeout`) | `SettleTimeout`, below. Must be positive |
| `catalog_timeout` | duration | `5s` (`core.DefaultCatalogTimeout`) | Bounds each read of the catalog that checks the resources' declared column types or reads a policy's lookup tables, a request's or `Check`'s, its wait for a connection included; `CatalogTimeout`, below. Must be positive |
| `skip_catalog_check` | bool | `false` | Read no constraint from the catalog, for a role that may not read the schema's indexes or foreign keys: no declared unique constraint or has-many's `OnDelete` is checked; `SkipCatalogCheck`, below |
| `containment_max_values` | int | `0` | `ContainmentMaxValues`, below |
| `max_attempts` | int | `5` (`DefaultMaxAttempts`) | The most times a write or a one-snapshot list in a transaction of its own, or a `Provider.Transact` function, runs, its first attempt included; `1` never retries. At least 1 |
| `retry_backoff` | duration | `10ms` (`core.DefaultRetryBackoff`) | The bound on the random wait before a second attempt; each later bound doubles. Positive |
| `retry_backoff_max` | duration | `1s` (`core.DefaultRetryBackoffMax`) | The largest bound on a wait between attempts; at least `retry_backoff` |
| `statement_timeout` | duration | `0` (the server's own) | How long the server runs a statement before it cancels it; the session timeouts, below. 0, or at least `1ms` |
| `idle_in_transaction_session_timeout` | duration | `0` (the server's own) | How long a session may sit in an open transaction between statements before the server ends it; the session timeouts, below. 0, or at least `1ms` |
| `lock_timeout` | duration | `0` (the server's own) | How long a statement waits for one lock before the server cancels it; the session timeouts, below. 0, or at least `1ms` |
| `transaction_timeout` | duration | `0` (the server's own) | How long a transaction may last before the server ends it; the session timeouts, below. 0, or at least `1ms` |
| `default_query_exec_mode` | string (`quarryconfig.QueryExecMode`) | `cache_statement` | How pgx runs a statement on both pools: `cache_statement`, `cache_describe`, `describe_exec`, `exec` or `simple_protocol` ([choosing one](../docs/reference/postgresql.md#choosing-an-execution-mode)) |
| `statement_cache_capacity` | int | `512` | Most statements each connection keeps prepared under `cache_statement`, the least recently used leaving first; at least 1 |
| `description_cache_capacity` | int | `512` | Most statement descriptions each connection keeps under `cache_describe`, the least recently used leaving first; at least 1 |
| `follower_read_staleness` | duration | `0s` | How far in the past `Database.FollowerRead` reads: `0` is `follower_read_timestamp()`, the newest time CockroachDB expects every replica to serve (4.2s ago at the cluster's default settings); a positive value reads that long ago, truncated to whole microseconds, as CockroachDB reads an interval, and 1µs at least. Not negative |
| `max_conns` | int | `10` | Most connections the pool opens; at least 1 |
| `min_conns` | int | `0` | Connections the pool keeps open while idle; 0 to `max_conns` |
| `min_idle_conns` | int | `0` | Idle connections the pool keeps ready beside those in use, within `max_conns`, so a request in a burst does not wait for one to open; 0 to `max_conns` |
| `max_conn_lifetime` | duration | `1h` | Age at which the pool closes a connection once it is released; positive. Keep it below the load balancer's idle timeout and the cluster's drain window, so connections move to restarted nodes |
| `max_conn_lifetime_jitter` | duration | `5m` | Most time past `max_conn_lifetime` the pool adds at random to each connection's age limit, in whole seconds, so connections opened together, as after a rolling restart, do not all close and reconnect at once; `0` takes the default, and a negative value adds none |
| `max_conn_idle_time` | duration | `30m` | Idle time after which the pool closes a connection; positive |
| `health_check_period` | duration | `1m` | How often the pool checks idle connections and closes expired ones; positive |
| `connect_timeout` | duration | `5s` | Bound on opening one connection, TLS and authentication included; positive |
| `ping_idle_time` | duration | `1s` | Idle time past which the pool pings a connection, one round trip, before it gives it to a request; positive |
| `ping_timeout` | duration | `0s` | Bound on that ping, after which the pool closes the connection and takes another; `0` leaves it the request's own deadline alone. Not negative |
| `reader.dsn` | string (sensitive) | none | The DSN of another cluster serving this one's data for reads, read as `dsn` is: the [reader](../docs/reference/cockroachdb.md#reader) `Open` opens beside the pool, which lists, facets and gets outside a transaction read on. Empty opens none, and every read runs on the pool. Redacted in every config printout |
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
- `max_attempts`: it runs again after a serialization failure (`40001`), and a one-snapshot list after a `COMMIT` whose outcome is unknown (`40003`, or the connection lost while it was in flight) too.
- The session timeouts, `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout` and `transaction_timeout`, are set as each connection of the pool and of the reader's starts, in whole milliseconds; 0 sends nothing. A DSN that sets the same parameter beside its setting is refused, naming both. How to choose them, and what each does to a `COMMIT`: [server-side bounds](../docs/operations/limits.md#server-side-bounds).
- `ping_idle_time`: the ping finds a connection the cluster or a proxy closed while it sat idle, before a request fails on it. Raise it where that round trip, which every request after a quiet second pays, costs more than the rare request that finds its connection gone.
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

A key of a service file (`service`, `PGSERVICEFILE`) is the DSN's own, and refused alike. pgx reads the keys libpq defines for a connection: its address, credentials and TLS (`sslmode`, `sslrootcert`, `channel_binding`), `target_session_attrs`, and `service`. Any other key reaches the cluster as a session parameter on each connection: `search_path`, `application_name`, `default_transaction_isolation`, `results_buffer_size` ([the results buffer](../docs/reference/cockroachdb.md#the-results-buffer)).

## Options

`New` takes these options, and `Open` and `Choice` apply them after the settings `Config` gives (a `Retries` among them replaces the retry settings):

| Option | Type | Default | Description |
|---|---|---|---|
| `ContainmentMaxValues(n)` | int | `0` (`filtersql.DefaultContainmentMaxValues`, 256) | The largest `$in` set a JSONB path compares by JSON equality (`doc -> 'k' = ANY(…)`), or a `$some` of its array's elements by an `OR` of containments (`@>`), forms an inverted index on the document serves; a negative value compares none so. |
| `SettleTimeout(d)` | `time.Duration` | `10s` (`core.DefaultSettleTimeout`) | Bounds each statement that settles a write (`COMMIT`, `ROLLBACK`, `RELEASE SAVEPOINT`, `ROLLBACK TO SAVEPOINT`), the `COMMIT` and `ROLLBACK` of a transaction the provider began (`Provider.Begin`, `Provider.Transact`), and the `ROLLBACK` of a one-snapshot list that failed, each of which runs past the caller's cancellation. Must be positive. |
| `CatalogTimeout(d)` | `time.Duration` | `5s` (`core.DefaultCatalogTimeout`) | Bounds each read of the catalog (`pg_catalog.pg_attribute`, `pg_type`, `pg_enum`; `pg_index`, `pg_class`) that checks what the resources declare of their columns and unique constraints, `quarry.Provider.Check`'s or a resource's first request's, or reads a policy's lookup tables no resource names, `Check`'s or a request's before it compiles. Must be positive. |
| `SkipCatalogCheck()` | — | the check reads the unique indexes and foreign keys | Reads no constraint from the catalog (the `constraints` statement is not sent), for a role that may not read the schema's indexes. |
| `RequireTenancy()` | — | a resource may declare neither | Every resource bound on the provider declares `quarry.TenantColumn` or `quarry.Global`: `quarry.New`, `Definition.Bind` and `Model.Bind` refuse one that declares neither with `quarry.ErrTenancyUndeclared` naming its table, so a multi-tenant application fails at startup rather than at a scoped request (500 E2122). |
| `Observer(o)` | `observe.Observer` | none | Reports every stage the provider runs to `o` ([observe stages](../docs/operations/observability.md)): each statement, each that begins or settles a transaction or savepoint, each wait for a pool connection (`acquire`) and each read of the catalog (`catalog`, of operation `check`), as `quarrypgx` reports them. |
| `Retries(p)` | `core.RetryPolicy`, shared with `quarrypgx` | `DefaultMaxAttempts` attempts, `core.DefaultRetryBackoff` to `core.DefaultRetryBackoffMax` | How a write or a one-snapshot list in a transaction of its own, and an application's transaction run by `quarry.Provider.Transact`, runs again after a serialization failure, and a one-snapshot list after a `COMMIT` whose outcome is unknown too. |
| `Reader(pool)` | `*pgxpool.Pool` | none: every read runs on `New`'s pool | Runs the reads outside a transaction on `pool`, another cluster's or a gateway's ([reader](../docs/reference/cockroachdb.md#reader)), its one-snapshot lists run again under `Retries` as on the pool. `New` checks its server as its own, and refuses a nil pool and its own before any statement. `pool` stays the application's to close. |

`Open` and `Choice` take those (`OpenOption`), and these of the pools they open (`PoolOption`), which `New` cannot: its pools are built. Each holds on the pool's connections and `reader.dsn`'s alike.

| Option | Type | Default | Description |
|---|---|---|---|
| `Tracer(t)` | `pgx.QueryTracer` | none: nothing is traced | Traces what pgx does on both pools' connections, each query and, where `t` has the method for it, each batch, connect, prepare and acquire. It sees SQL and arguments, where an `Observer` is told of the provider's stages ([observability](../docs/operations/cockroachdb.md#observability)). |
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
- `SettleTimeout(d)`: the application's transaction (`Tx`) settles under the context it gives. A `COMMIT` sent with a write's last statement is bounded from the moment only the `COMMIT` is left to answer, or the caller's context ends. A `COMMIT` still in flight when it runs out is `quarry.ErrCommitUnknown`.
- `CatalogTimeout(d)` ([the catalog check](../docs/operations/catalog-check.md)):
  - It is the read's only bound, the wait for a pool connection inside it: one read answers every request waiting on it, so a caller whose context ends returns that error while the read goes on for the others.
  - A read it ends is not cached: the next `Check` or request reads again.
- `SkipCatalogCheck()`:
  - The check still reads the columns and judges the enums.
  - It judges no declared unique constraint (`quarry.Unique`), so one the migrations do not hold goes unnoticed until a write violates the index the database does hold, nor any has-many's `OnDelete` against the foreign keys.
  - A violation of the key is not told from one of another unique index: its `*quarryerr.ConstraintError` has `Key` unset and the database's name of the key's constraint.
  - A violation of a declared constraint is still named by it.
- `RequireTenancy()`: it is the application's declaration, so `Config` has no key for it. Leave it out in a single-tenant application, whose resources declare neither ([tenancy](../docs/guides/tenancy.md)).
- `Observer(o)`:
  - Each attempt `Retries` runs reports its stages anew, its number in `observe.Stage.Attempt`.
  - The begin, commit and rollback of the application's `Tx` and of a `FollowerRead` are not reported.
  - Without one a stage costs one nil check.
- `Retries(p)`:
  - `core.RetryPolicy.MaxAttempts` attempts at most, the first included.
  - Before each later one a random wait from zero to a bound that starts at `core.RetryPolicy.Backoff` and doubles up to `core.RetryPolicy.MaxBackoff` (full jitter), so conflicting writes spread out instead of meeting again.
  - `core.RetryPolicy.Jitter` picks each wait from a bound (nil: `math/rand/v2`'s uniform `N`) and `core.RetryPolicy.Sleep` waits it (nil: a timer bound to the context), so a test controls both.
  - `New` refuses fewer than one attempt, a backoff that is not positive and a maximum below it (`quarrycrdb: retry max attempts 0: must be at least 1`).

With `New`, the pool, its limits and its connections' settings belong to the application's `pgxpool.Config`; `Open` sets what `Config` and its pool options hold and leaves the rest at pgx's defaults and the DSN's.

Every argument that carries a field's value binds as on PostgreSQL, as a `string`: its canonical text, or for a set, an array, containment fragments or a polygon's edges one array literal of its elements' texts.

Every pgx `QueryExecMode` runs the plans, as on [PostgreSQL](../docs/reference/postgresql.md#execution-modes):

- The parameters CockroachDB cannot type itself in some of them, an array compared with a `CITEXT` column and a value written to a domain-typed or a `CITEXT[]` column, are cast to the types the catalog check read ([query execution modes](../docs/reference/cockroachdb.md#differences-from-postgresql)). So a statement runs in every mode once its resource is checked, which a request does first.
- A statement built with `quarryplan.List`, `quarryplan.Update` or `quarryplan.UpdateBatch` is cast only once `Provider.Check` has read the catalog: call it before building statements to run under the simple protocol, or to update a domain-typed column.

## When it fails

- **`Open` or `New` refuses to start.** A DSN of another database or one that sets the pool, a PostgreSQL server, or a setting out of range: the message names it ([CockroachDB errors](../docs/operations/cockroachdb-errors.md#troubleshooting)).
- **`quarry.ErrSerialization`.** Every attempt of a transaction of the provider's own was aborted (`40001`), or a write in the application's transaction was, which aborts that transaction: roll it back and run it again ([transactions and retries](../docs/reference/cockroachdb.md#transactions-and-retries)).
- **`quarry.ErrCommitUnknown`.** A `COMMIT` went unanswered, was ambiguous (`40003`) or was cut short by a server timeout (`57014`), so the write may or may not have been applied ([failure modes](../docs/operations/cockroachdb-errors.md#failure-modes)).
- **`quarry.ErrCatalogUnchecked`.** A SQL builder ran before `Provider.Check` read the resource's tables ([catalog check and parameter types](../docs/reference/cockroachdb.md#catalog-check-and-parameter-types)).
- **`quarry.ErrSnapshotIsolation`.** A one-snapshot list ran in a transaction at `READ COMMITTED` ([one snapshot per list](../docs/reference/cockroachdb.md#one-snapshot-per-list)).
- **A write in a follower read is refused.** `quarry.ErrUnsupported`: run the write on the pool ([follower reads](../docs/reference/cockroachdb.md#follower-reads)).
- **A resource is refused.** `quarry.ErrTableNotFound`, `quarry.ErrColumnNotFound`, a `*quarryerr.DeclarationError`, or a `float32` terms facet: the schema or the provider contradicts the declaration ([the catalog check](../docs/operations/catalog-check.md), [differences from PostgreSQL](../docs/reference/cockroachdb.md#differences-from-postgresql)).
- **A statement fails.** A `*quarryerr.StatementError` names the table and the statement ([failure modes](../docs/operations/cockroachdb-errors.md#failure-modes)).
- **The build fails at `contract.go`.** quarry and this module are at different releases ([versions](../docs/reference/providers.md#versions)).

## Security

- `Config.DSN` and `Config.Reader.DSN` are `sensitive`: config printouts, diffs and usage tables redact them, and no error `Open` returns quotes either (pgx's own parse errors, which can, are replaced).
- Give the reader a role that may only read: quarry never writes on it.
- A `Tracer` is given SQL and its arguments, tenants' values among them: keep them out of what it exports.
- TLS is the DSN's (`sslmode`, with `sslrootcert` for a secure cluster's CA), or `TLSConfig`'s, which no host is then tried without; an insecure cluster accepts any client as `root`, so run one only for tests.
- The tenant, authorization policy and deleted-row visibility come only from the `quarry.Scope` the server passes; the provider adds no predicates and takes none from the request.
- SQL text comes from the plan, never from request strings, and every value is a bound argument.
- A follower read serves data up to its staleness old: do not use one where a client must see its own just-committed write, such as an authorization check after a revocation.

## Code map

| File | Responsibility |
|------|----------------|
| `go.mod`, `contract.go` | The module, which requires quarry and pgxconn at its own release, and the compile-time check that the quarry it builds against is that release ([versions](../docs/reference/providers.md#versions)) |
| `open.go` | `Config` (the provider, execution and pool settings embedded from `quarryconfig`, and the reader's), `Open`, its checks and the options it alone takes (`OpenOption`, `PoolOption`), the pools' configuration with CockroachDB's URL schemes, `Database`, `Choice` |
| `quarrycrdb.go` | `New`, which assembles the provider through the pgx transport (`pgxconn.Assemble`) from the settings the `Option`s set (`pgxconn.Settings`) and what is CockroachDB's own; `Tx`; what every pgx handle of the provider's shares (`transportConfig`), the `57014` that leaves a `COMMIT`'s outcome unknown on CockroachDB among it |
| `export_test.go` | `NewBackend`: the provider's `sqlexec.Config`, which the corpus opens the provider from and drives below the root package |
| `imports_test.go` | No HTTP stack linked (`net/http`) |
| `follower.go` | `FollowerRead`: the `AS OF SYSTEM TIME` transaction, which refuses every write where each enters a transaction (`sqlexec.Conn`'s `Transact`) |
| `statements_in.go` | `StatementsIn`, `Statements`: the application's own statements in a transaction of the provider, a follower read included |
| `follower_test.go` | Every write verb in a follower read, a create's `OnConflict` included, refused with nothing sent, over a transport that records what the executor sends; its reads still served |
| `catalog.go` | `ReadCatalog` and `Querier`: the catalog check's read (`pgxconn.QueryCatalog`) for SQL an application compiles for `filtersql.Cockroach` itself |
| `snapshot_integration_test.go` | One-snapshot lists, the cases listed below the table |
| `constraints_integration_test.go` | The catalog check on indexes CockroachDB adds columns to, hash-sharded and implicitly partitioned, and the constraints' read naming its indexes without a lookup per index |
| `corpus_integration_test.go` | `TestCorpus`: quarry's database corpus (`internal/corpus`) on CockroachDB |
| `workload_integration_test.go` | `TestWorkload` and `BenchmarkWorkload`: the corpus's database workload on CockroachDB, its plans, custom and from the plan cache, and its requests' allocations held to their budgets ([database workload](../docs/internals/database-workload.md)) |
| `ambiguous_integration_test.go` | `COMMIT`s whose outcome is unknown: CockroachDB's ambiguous result (`40003`), injected into a `COMMIT`'s completion, stopping an update and running a one-snapshot list again; and a caller's `COMMIT` its `transaction_timeout` cut short, CockroachDB's `57014`, as `quarry.ErrCommitUnknown` |
| `retry_integration_test.go` | Writes retried on injected `40001`s and in a caller's transaction, the cases listed below the table |
| `bench_integration_test.go` | `BenchmarkTypedWrites`: creates, and updates by merge patch, of 1 to 500 rows over a column of each scalar type. `BenchmarkDistantWrites`: a create, an update and a delete of one row with a millisecond added to each round trip, and how many each takes; `BenchmarkDistantReads`: a list and a get with their related keys or rows, alike |
| `exec_mode_integration_test.go` | `CITEXT` and `CITEXT[]` columns, domain-typed ones and an enum in every pgx `QueryExecMode`, the cases listed below the table |
| `isolation_integration_test.go` | Updates and batches at `READ COMMITTED`: the session's level kept, and concurrent writers of one row losing no write |
| `open_integration_test.go` | A pool `Open` opens from a `cockroach://` URL running a resource, its pool settings applied; the reader's pool beside it, with its own limits, read-only, pinged and closed with it; follower reads' snapshot and staleness, and every write verb refused with no statement sent |
| `open_test.go` | `Config`'s defaults against the provider's, CockroachDB's URL schemes, the reader's own limits, every refusal of `Open` and `New`, the reader's and the retry policy's included, `Choice`, the refusal of an unknown product. The policy's run is the pgx transport's, tested there ([`internal/pgxconn`](../internal/pgxconn/README.md)) |
| `pool_settings_integration_test.go` | Each pool and execution setting read back from both pools `Open` opens, and the tracer, connect hooks, dialer and resolver run on both |
| `session_timeouts_integration_test.go` | The session timeouts on both pools' connections, the cluster's own where none is set, and what each does to the statement it ends |
| `internal/crossserver` | `New` and `Open` refusing a PostgreSQL server as the writer or the reader (`make test-quarry-cross-server`), apart from the other integration tests so that it builds without the corpus |
| `internal/crdbtest` | The test server's fresh schemas, and fresh databases for the corpus's parallel cases (`QUARRY_COCKROACH_DSN`, `QUARRY_REQUIRE_COCKROACH`, `QUARRY_TEST_TIMEOUT`), and the provider on one |

### What the longer files hold

- `quarrycrdb.go`: what is CockroachDB's own is its dialect, its server check on the pool and the reader's (`onlyCockroachDB`), and the default retry policy (`DefaultMaxAttempts`), which the pgx transport's jittered run (`pgxconn.Retrying`) runs each owned transaction's attempts under.
- `snapshot_integration_test.go`, one-snapshot lists:
  - On the pool beside a write committed between their batches, on sessions at `READ COMMITTED`, in a `SERIALIZABLE` transaction and a follower read.
  - Refused at `READ COMMITTED` with the transaction usable.
  - Retried on injected `40001`s, at a statement or at `COMMIT`, with the committed attempt's page and each attempt's stages, or failing once every attempt is aborted.
- `retry_integration_test.go`:
  - Owned updates, membership patches, batches, inserts and deletes retrying to success on injected `40001`s, at a statement and at `COMMIT`, each attempt counted as a `BEGIN` and observed under its number.
  - Updates and batches running out of attempts.
  - In a caller's transaction, the sentinel, the refused rollback after a read, and the recovery when the update is the first statement.
- `exec_mode_integration_test.go`:
  - `CITEXT` and `CITEXT[]` columns, domain-typed ones and an enum filtered, sought, written and appended to in every pgx `QueryExecMode`, directly, through a relation, an aliased one and a key set, and by statements built after `Provider.Check`.
  - The SQL builders refused with `quarry.ErrCatalogUnchecked` before `Provider.Check`, and again after a relation to a table it has not read.
  - `filtersql.Cockroach` compiled for directly, rendering a scalar comparison and a set of timestamps without a catalog, refusing a `CITEXT` set, a domain write and a `CITEXT[]` append, and rendering them cast once typed by `ReadCatalog`, run under the simple protocol.

### Dependencies

- *Imports*: `quarry`, `quarry/core`, `quarry/quarryerr`, `quarry/filter`, `quarry/observe` (the stages it reports), `quarry/quarryprovider`, `quarry/internal/backend`, `quarry/internal/engine` (the provider and transaction handles it constructs), `quarry/internal/sqlexec`, `quarry/internal/dialect`, `quarry/internal/pgxconn`, `github.com/jackc/pgx/v5`
- *Imported by*: applications serving quarry resources on CockroachDB, through `Open`, `Choice` or `New`
- *Module boundary*: the CockroachDB provider, released with quarry at one version ([versions](../docs/reference/providers.md#versions)); quarry's own module requires no driver

### Tests

From this module's directory (the repository's `go.work` builds it against the working tree's quarry):

```bash
go test -tags=unit ./...                                                                # without a database
QUARRY_COCKROACH_DSN=postgresql://root@127.0.0.1:56257/quarry?sslmode=disable \
  go test -tags=integration -count=1 ./...                                              # TestCorpus, retries, one-snapshot lists, follower reads
```

From the repository root ([The SQL test matrix](../docs/internals/sql-matrix.md)):

- `eval "$(make -s quarry-cockroach-up)"` starts a single insecure node, its memory bounded (`QUARRY_CRDB_MEMORY`, `4g`), and exports `QUARRY_COCKROACH_DSN`.
- `make test-quarry-cockroach` runs these tests under the race detector, and `make quarry-cockroach-down` removes the node.
- With `QUARRY_REQUIRE_COCKROACH=1` an unset DSN fails the tests instead of skipping them, as CI runs them.
- `TestNew_RefusesAPostgreSQLServer` needs a PostgreSQL server too (`QUARRY_POSTGRES_DSN`, `make quarry-postgres-up`) and skips without it unless `QUARRY_REQUIRE_PG=1`; `make test-quarry-cross-server` runs it with quarrypgx's counterpart, as CI's `quarry-example` job does with both servers up.
- Each test's deadline is `QUARRY_TEST_TIMEOUT`, a Go duration (default `30s`).
