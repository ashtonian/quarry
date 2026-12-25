# Server errors

Errors the root package returns read `quarry: <table>: <operation or field>: <cause>`, naming the package and the table once. A sentinel carries no prefix of its own, so branch on it with `errors.Is`:

`ErrTenantRequired`, `ErrTenantUnbound`, `ErrTenancyUndeclared`, `ErrTenantInvalid`, `ErrKeyInvalid`, `ErrKeyUnverified`, `ErrKeyRepeated`, `ErrNoTarget`, `ErrWriteScope`, `ErrForeign`, `ErrUnjudged`, `ErrUpdateBatchTargets`, `ErrUnsupported`, `ErrSerialization`, `ErrSnapshotIsolation`, `ErrTableNotFound`, `ErrColumnNotFound`.

These are the server's mistakes, never the request's: none is a `quarryerr.Error`, and none should reach a client as a 4xx. Two are the exception, the request's:

- `ErrNoSuchKey`: `ParseKey` read an item route's segment that no key column can hold (`quarry: devices: no key of the key columns has this text: key column id: "abc" is not a decimal integer`), so no row has that key; answer it 404.
- `ErrNotFound`: a get (`Get`, `GetPartial`) whose scope reaches no row with the key, which it does not tell from a key no row has ([gets](../guides/gets.md#gets)).

The server's:

- `ErrCommitUnknown`, `quarry: devices: commit: commit outcome unknown: …`: the PostgreSQL or CockroachDB provider sent a write's `COMMIT`, or a transaction's, and one of these happened:
  - The connection failed, or the settle timeout (`quarrypgx.SettleTimeout`, `quarrycrdb.SettleTimeout`, each `Config`'s `settle_timeout`) ran out, or for the application's transaction (`quarrypgx.Tx`, `quarrycrdb.Tx`) the context of its `Commit` ended, before the database answered.
  - The database answered with a `FATAL` that ended the session, or with `40003` (statement completion unknown, CockroachDB's ambiguous result).
  - On CockroachDB, the database answered with `57014`, which it answers whether or not the commit took when its `statement_timeout` or `transaction_timeout` cuts a `COMMIT` short ([server-side bounds](limits.md#server-side-bounds)).

  The update may have been applied: read the rows back before retrying a write that is not idempotent. Every other update error means nothing was written. SQLite's commit never leaves its outcome unknown. A request that ends with it is answered 500 E2129 ([failures](http-binding.md#failures-no-route-answers)).

  A one-snapshot list's (`quarry.OneSnapshot()`) unknown `COMMIT` wrote nothing and leaves only its reads unconfirmed. CockroachDB's provider runs the list again on it, as on `ErrSerialization`, so it reaches the caller under `quarrycrdb: <n> attempts:` once they run out. PostgreSQL's returns it, after which the list may be run again as it is.
- `ErrSerialization`, for example `quarry: devices: owner: transaction aborted to keep transactions serializable: … (SQLSTATE 40001)`: the database aborted the write's transaction because it could not order it among concurrent ones (`40001`), or to break a deadlock (`40P01`). Nothing was kept, and running the whole transaction again may succeed.
  - On CockroachDB a write or a one-snapshot list in a transaction of its own has already run again up to `max_attempts` times (`quarrycrdb: 5 attempts: …`), the list after a failure at any of its statements or at its `COMMIT`. Look for hot rows or long transactions writing the same keys.
  - On PostgreSQL it is returned after one attempt unless the provider was given a retry policy (`quarrypgx.Retries`, `max_attempts` above 1), which runs it again the same way (`quarrypgx: 3 attempts: …`). A `40P01` there involves a writer that locks rows in its own order, as quarry's own lock theirs in key order ([`quarrypgx` retries](../reference/postgresql.md#retries)).
  - In the application's transaction it is returned at once; on CockroachDB the transaction is aborted and must be rolled back and run again from its start ([`quarrycrdb` transactions](../reference/cockroachdb.md#transactions-and-retries)).
  - A request that ends with it is answered 503 E2128 with `Retry-After` ([failures](http-binding.md#failures-no-route-answers)).
- `*quarryerr.StatementError`, for example `quarry: devices: page: context deadline exceeded` or `quarry: devices: owner: column name: …`: a statement the database failed, or whose rows did not scan.
  - `Table` and `Statement` name it for a log attribute or a metric label, and the cause is the driver's error: check the request's deadline, the pool, and that the table's columns are the ones the resource reads.
  - An expansion's statement (`expand <name>`) failing with `column reference "quarry__more" is ambiguous` (or another `quarry__` name) means a computed column (`ReadExpr`) of the related resource reads a table column whose name begins with the reserved `quarry__` by its bare name: rename the column ([reserved column names](../reference/providers.md#reserved-column-names)).
- `*quarryerr.EnumMismatchError`, for example `quarry: devices.level: enum labels (low, high) differ from the database's device_level (low, medium, high) in members or order`: the resource and the database's catalog declare a column's enum differently, and `Provider.Check` or the resource's first request refused it.
  - The resource is refused for the process's life, with no further catalog read.
  - Correct the struct tag to the labels the error lists, in their order (where the resource declares none, the error gives the whole tag), or migrate the type, then restart ([the catalog check](catalog-check.md)).
- `ErrCatalogUnchecked`, for example `quarry: devices: tables commands, devices: not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements`: a SQL builder on CockroachDB was called before a catalog read found the tables named.
  - The builders are `quarryplan.List`, `quarryplan.Facets`, `quarryplan.IncludeQueries`, `quarryplan.ListQuery`, `quarryplan.Create`, `quarryplan.Update` and `quarryplan.UpdateBatch`.
  - The tables are the resource's own or a relation's, or a table the scope's policy looks up that no resource names, which the error names (`… table grants: not yet read by a catalog check: …`).
  - Call `Provider.Check` in `main` once every resource is bound, before building, naming the policies' lookup tables (`Provider.Check(ctx, policy.LookupTables()...)`, `filter.PolicyConstraints.LookupTables`) ([the catalog check](catalog-check.md)).
  - A request never returns it: it checks its resource, and reads its lookup tables' catalog, before it compiles.
  - From SQL the application compiles for `filtersql.Cockroach` itself, it reads, for example, `field name: table people: not yet read by a catalog check: …` or `write for /code: column code: table people: …`.
  - There it is a render that may need the column's type, for a dialect without the table's catalog: a set of text (which a `CITEXT` column's values may be), a value written whole (to what may be a domain-typed or `CITEXT[]` column) or an array append.
  - Read the table's catalog with `quarrycrdb.ReadCatalog(ctx, pool, tables...)` and compile for `dialect.WithCatalog(catalog)`, and name the table of a patch with `patch.WithTable`.
- `*quarryerr.CatalogPanicError`, `quarry: postgres: reading the catalog: panicked: <value>` and the read's stack: the catalog check's read panicked, as an observer's panic in it does. Every request waiting on the read returns it, and the one that started the read panics with it; once that one has stopped waiting, the next request to claim the read returns it ([when the catalog read fails](catalog-check.md#when-the-catalog-read-fails)). `errors.Is` matches `observe.ErrStagePanicked` under it.
- `ErrTableNotFound`, for example `quarry: devices: table devices: the database has no such table` or `quarry: devices: relation tags: table device_tags: …`: the catalog has no table of that name on the connection's search path. Check the DSN's database, the role's `search_path` and its `USAGE` on the table's schema, and that the migration ran; it is not cached, so the next `Check` or request finds a table created since.
- `ErrColumnNotFound`, for example `quarry: products: table products: column version: the table has no such column` or `quarry: devices: relation tags: table device_tags: column tag_id: …`: the table has no column of a name the resource's statements name. That is one of its own table's (a computed `ReadExpr` column aside) or a relation's key column.
  - Every statement naming it would fail, so the resource serves no request until a migration adds the column, or the struct tag names the column the table has.
  - PostgreSQL and CockroachDB compare the name exactly, as the statements quote it; SQLite ignores ASCII case, as it does in statements.
  - It is not cached, so the next `Check` or request finds a column added since.
- `ErrSnapshotIsolation`, `quarry: devices: snapshot: the transaction takes a snapshot per statement, not one for the list (READ COMMITTED)`: a list that asks for one snapshot (`quarry.OneSnapshot()`) ran in a PostgreSQL transaction at `READ COMMITTED`, the isolation `Provider.Begin` and pgx's `Begin` give, where its statements would each read their own. It is refused before any row returns, and the transaction stays usable. Run the list outside the transaction, or begin the transaction with `pgx.TxOptions{IsoLevel: pgx.RepeatableRead}` and wrap it with `quarrypgx.Tx`.
- `ErrProviderMismatch`, `quarry: devices: sqlite transaction for a resource on postgres: …`: `In` was given a transaction of another provider. Build every resource of one database on its one provider.
- `ErrUnsupported`, for example `quarry: devices: the sqlite provider does not support language search`: the resource's provider, or its declaration, does not support the operation. It is refused before anything runs and never approximated. Where the provider refuses it, `*quarryerr.UnsupportedError` names the provider and the operation:
  - SQLite building a resource that searches by stemmed full text (`language search`, `quarry.SearchLanguage`): search by substring or serve it on PostgreSQL or CockroachDB.
  - A resource whose key or facets the dialect cannot compare as the other dialects do: key or facet the resource by another type. The operations are `the key the schema declares`, such as an `inet` or `cidr` key on CockroachDB, and `the facets the schema declares`, such as a terms facet on float32 values on CockroachDB, each wrapping `filtersql.ErrUnsupportedDialect`.
  - A write in a CockroachDB follower read (`writes in a follower read`): write in a transaction of its own ([follower reads](../reference/cockroachdb.md#follower-reads)).
  - A one-snapshot list on PostgreSQL through PgBouncer in statement pooling mode, which holds no transaction (`one snapshot (quarry.OneSnapshot) behind PgBouncer in statement pooling mode`): connect directly or through transaction mode, or list without `OneSnapshot` ([poolers](../reference/postgresql.md#execution-modes)).
- `ErrUnsupported` from the declaration carries no `*quarryerr.UnsupportedError`:
  - A `Restore`, or `OnConflict`'s `Revive`, on a resource without a `DeletedColumn`.
  - A `Revive` on a `LiveUnique` conflict target, which no deleted row conflicts on.
  - `quarryplan.Create` under `OnConflict`, whose statements each read the last one's rows, so run the create with `Create`.
- `ErrTenantRequired`, `quarry: devices: a tenant-scoped resource needs Scope.Tenant`: a list or a get (without `Scope.Governance` either), or a write, of a resource with a tenant column was built without the server's tenant. Check the middleware that sets `Scope.Tenant`.
- `ErrTenantUnbound`, `quarry: devices: a resource that declares neither TenantColumn nor Global serves no Scope.Tenant`: a request named a tenant on a resource that declares no tenancy, so it was refused before any statement rather than reach every tenant's rows.
  - `exchange.Coded` codes it 500 E2122, and `exchange`'s routes answer that with the catalog message alone and hand the error to the binding's reporter.
  - If the table's rows are each one tenant's, declare its `TenantColumn`.
  - If they belong to no tenant (a shared catalog), declare `Global()`.
  - If the application is single-tenant, have the middleware leave `Scope.Tenant` empty.
  - The schema document's `tenancy` says which a deployed resource declares ([tenancy](../guides/tenancy.md)).
  - A multi-tenant application that opens its provider with `RequireTenancy()` meets this at startup instead, as `ErrTenancyUndeclared`.
- `ErrTenancyUndeclared`, `quarry: devices: declares neither TenantColumn nor Global, and the provider requires tenancy`: startup bound a resource that declares no tenancy on a provider opened with `RequireTenancy()`, and `Bind`, `Model.Bind` or `New` refused it, so it served nothing. If the table's rows are each one tenant's, declare its `TenantColumn`; if they belong to no tenant, declare `Global()`. If the application is single-tenant, open the provider without `RequireTenancy()` ([tenancy](../guides/tenancy.md)).
- `ErrKeyInvalid`, for example `quarry: devices: target key: not a value of the key column's type: expected string, got int`, or `update batch row 2 key: …` from `quarryplan.UpdateBatch`. One of these holds of the key `ByID`, `ByIDs`, `ByKey`, `ByKeys` or a batch row named:
  - It is not of the key column's Go type.
  - It is not a UUID for a UUID key.
  - A `quarry.Key` has another number of values than the resource has key columns (`… 1 values for the 2 key columns (warehouse_id, sku)`).

  Convert the route parameter to the key's type before building; nothing was sent to the database.
- An update of a resource that declares `UpdatedAt` failing with `stored stamp: invalid timestamp, expected RFC 3339` (SQLite's `quarry_stamp: …` under a `*quarryerr.StatementError`): the row's stamp is not text quarry wrote, so quarry cannot stamp it past the stored one ([update stamps](../guides/lifecycle-columns.md#update-stamps)). An example is SQLite's `CURRENT_TIMESTAMP` form `2026-12-01 12:00:00` from another program or a column default.
  - Rewrite the column's values as RFC 3339 UTC text (`strftime('%Y-%m-%dT%H:%M:%fZ', updated_at)` holds them to milliseconds), and drop such a default.
  - Nothing was written.

- `filter.ErrPolicyInvalid`, for example `filter: invalid policy constraint: field "owner_org" is not a field of devices`: a `Scope.Policy`, `Scope.Related` or `Scope.Governance` constraint does not compile against the schema. It is the server's policy, so the list fails closed and the binding answers 500 E2130, the error going to its reporter; fix the policy builder for the field, operator or value it names.
- `filtersql.ErrRelatedPolicyRequired`, `relation type on device_types: filter: a policy-scoped relation is built without the target's policy`: the request used a `PolicyScoped()` relation and `Scope.Related` has no entry for the target table. Add the target's policy to the scope the handler builds.
- `filtersql.ErrRelationTenantRequired`, `relation table board_labels (tenant column tenant_id): filter: a tenant-scoped pair table is joined without a tenant…`: a resource without a tenant column joined or looked up a pair table with one, and the scope named no tenant. That is `RelationScope.Tenant` nil or an empty string, such as a missing header read as `""`. Set `Scope.Tenant`, or `RelationScope.Unscoped` for platform tooling only.

## Tenant key errors

- `ErrTenantInvalid`, for example `quarry: devices: Scope.Tenant is not a value of the tenant column's type: commands.tenant_id: 3000000000 overflows int32`: the server's tenant does not fit the named column, which the resource reaches through a relation (a bare column name is the resource's own). Check where the server reads the tenant. If the tenant is right, the named field is narrower than the tenant keys: widen it in Go and in the database. Nothing was sent to the database.
- A `NewModel` error naming two tenant columns that "hold different types": one request would bind its tenant to a string or UUID column and an integer one. Give them one type (strings and UUIDs agree, as do integers of any width). The error names the resource that reaches both when it is not the one being related.
- A pair table's tenant column binds the tenant as the type of the typed tenant columns its resource reaches ([Tenant key](../guides/relations.md#tenant-key)). A driver error comparing it means the database column is of another type.

## Sentinel errors

`errors.go` holds every sentinel a caller branches on:

| Sentinel | Cause |
|---|---|
| `ErrNoSuchKey` | A key text no key column can hold, the request's |
| `ErrTenantUnbound` | A tenant on a resource that declares no tenancy, coded 500 E2122 |
| `ErrTenancyUndeclared` | A resource that declares no tenancy, bound on a provider that requires tenancy |
| `ErrKeyInvalid` | A target key of another length than the key, or one a key column cannot hold, the server's |
| `ErrKeyUnverified` | A write of a resource declared `UnverifiedKey` |
| `ErrKeyRepeated` | A get of a key more than one row has |
| `ErrNotFound` | A get's key the scope reaches no row for, the request's |
| `ErrForeign` | A request value another resource parsed, or one built by hand |
| `ErrUnjudged` | patch's: a patch with findings given to a write without `Judge` |
| `ErrWriteScope` | A write's scope that reaches past the rows it writes: `Governance`, or `IncludeDeleted` on a create, an update or a soft delete |
| `ErrTooManyRows` | A multi-row write that reaches more rows than its `Limits.MaxRows` |
| `ErrConflictTarget` | An `OnConflict` target that names neither the key nor a declared `Unique` |
| `ErrCommitUnknown` | The one update error after which its writes may have been applied; a one-snapshot list's, which wrote nothing, may be run again |
| `ErrSerialization` | A transaction the database aborted for a concurrent one, which may be run again whole |
| `ErrNoTransaction` | A get with `ForUpdate` outside a transaction |
| `ErrBindOptionMissing` and `ErrBindOptionUndeclared` | A `Bind` not given a dependency its definition needs, or given one it does not declare |
| `ErrUnsupported` | quarryerr's: an operation the provider does not support, under a `*quarryerr.UnsupportedError` naming the provider and the operation |
| `ErrSnapshotIsolation` | A one-snapshot list in a transaction that takes a snapshot per statement |
| `ErrTableNotFound` | A table the database's catalog lacks |
| `ErrColumnNotFound` | A column a resource's statements name that its table lacks |
| `ErrConflict` | quarryerr's: a write a unique constraint or the key refused, under a `*quarryerr.ConstraintError` |
| `ErrCatalogUnchecked` | core's: a SQL builder called on CockroachDB before `Provider.Check` has read the resource's tables |

It holds `ErrTenantRequired`, `ErrTenantInvalid`, `ErrNoTarget`, `ErrUpdateBatchTargets` and `ErrProviderMismatch` too, whose causes [Operations](overview.md) gives.

- Each is the engine's value, so `errors.Is` matches what the engine returns.
- `ErrCommitUnknown`, `ErrSerialization` and `ErrSnapshotIsolation` are `internal/backend`'s, where the transports raise them.
- The error types these come under (`quarryerr.StatementError`, `quarryerr.ConstraintError`, `quarryerr.DeclarationError`, `quarryerr.EnumMismatchError`, `quarryerr.CatalogPanicError`, `quarryerr.UnsupportedError`, `quarryerr.BodyReadError`) and the error catalog (`quarryerr.Code`, `quarryerr.Error`, `quarryerr.Codes`) are `quarryerr`'s.

Patch parsers collect independent invalid values in order. Each declared enum/bounds failure carries `*patch.ConstraintError` with `Constraint` and `Limit`. `errors.As` still finds the first `*quarryerr.Error`. See [the complete patch error contract](../guides/patch-validation.md).

`quarryerr.Codes() []quarryerr.Code` exposes the application-independent error catalog, sorted, as [the error table](../reference/error-codes.md) lists it. Among its codes:

- E2067 is a malformed list parameter.
- E2078 is an unregistered resource answered 404.
- E2120 is a schema document that could not be encoded.
- E2121 is a view function that failed.

`*quarryerr.Error` carries the string code, path/index context, cause and HTTP status. A `Code` is an `errors.Is` target. Consumers map catalog metadata into their own error conventions. [Error handling and complete catalog](../reference/error-codes.md)

## Whose failure it is

A provider's errors say whose fault a failure is.

**A `*quarryerr.Error` is the request's**, and so are the store's refusals `exchange.Coded` codes (E2093, E2098–E2101). Answer its code's status (`exchange.Status`) with its body ([error catalog](../reference/error-codes.md)). `exchange.Problem` does, and every route of `exchange.Routes` answers through it.

`ErrTenantUnbound` is coded too, as the server's failure: 500 E2122 with the catalog message alone. `exchange.Problem` answers it while returning the error beside the answer for the binding's reporter.

**A sentinel error is the server's.** Match them with `errors.Is`. None is the client's to fix, so a server answers them as its own failures.

| Sentinel | Cause |
|---|---|
| `ErrTenantRequired` | A tenant-scoped resource's plan built without `Scope.Tenant` |
| `ErrTenantUnbound` | A `Scope.Tenant` on a resource that declares neither `TenantColumn` nor `Global` |
| `ErrTenancyUndeclared` | A resource that declares neither, bound on a provider opened with `RequireTenancy` |
| `ErrTenantInvalid` | A `Scope.Tenant` the tenant column cannot hold |
| `ErrNoTarget` and `ErrKeyInvalid` | An update, a delete or a restore whose target names no key and no filter, or a key the key column cannot hold |
| `ErrKeyUnverified` | A write of a resource declared `UnverifiedKey` |
| `ErrKeyRepeated` | A get of a key more than one row has, where nothing holds the key unique |
| `ErrWriteScope` | An update or a create built with `Governance` or `IncludeDeleted` |
| `ErrForeign` | A request another resource parsed |
| `ErrUnjudged` | A patch parsed with `WithPatchFindings` that breaks constraints, given to a write without `Judge` |
| `ErrUpdateBatchTargets` | A batch whose locked rows did not match every key |
| `ErrCommitUnknown` | A `COMMIT` whose outcome is unknown. An update's may have been applied, so read before retrying. A one-snapshot list's wrote nothing, so the list may be run again as it is |
| `ErrSerialization` | A transaction the database aborted to keep transactions serializable. Nothing was kept, and the whole transaction may be run again |
| `ErrProviderMismatch` | A transaction or relation target of another provider |
| `exchange.ErrRegistered` | A schema name registered twice |
| `ErrUnsupported` | An operation the provider, or the resource's declaration, does not support. A `*quarryerr.UnsupportedError` names the provider and the operation where the provider is what refuses it |
| `ErrSnapshotIsolation` | A list that asks for one snapshot, `OneSnapshot`, in a transaction at `READ COMMITTED` |
| `ErrNoTransaction` | A locking get, `ForUpdate`, outside a transaction |

The sentinels of [filter](../../filter/README.md#when-it-fails) and [patch](../../patch/README.md#when-it-fails) are the server's too.

`exchange.Failure`, which a `quarryhttp` binding answers every error no route answers by, reads each as an answer with its catalog message alone ([failures](../guides/error-handling.md#failures)):

| Sentinel | Answer |
|---|---|
| `ErrCommitUnknown` | 500 E2129 |
| `ErrSerialization` | 503 E2128 with `Retry-After` |
| The rest | 500 E2130 |

**Two sentinels are the request's**, and each answers 404:

- `ErrNoSuchKey` is an item route's text that no key column can hold, which `ParseKey` read, so no row has that key.
- `ErrNotFound` is a get whose scope reaches no row with the key, which it does not tell from a key no row has.

**A `*quarryerr.StatementError` is a statement the database failed, or whose rows did not scan.** `Table` and `Statement` name it, for a log attribute or a metric label. The driver's error is its cause. `Statement` is one of:

- `page`, `count`, `facets`, `include <field>`, `expand <field>`, `query`, `current`, `conflict`, `lock`, `owner`, `relations`, `touch`, `reread`, `insert`, `delete`.
- The reads of the catalog: `catalog` and `constraints`.
- The wait for a pool's connection: `acquire`.
- `begin`, `snapshot`, `savepoint`, `release savepoint`, `rollback to savepoint`, `rollback`, `commit`.

`snapshot` is the check a one-snapshot list (`OneSnapshot`) makes that the transaction it runs in holds one snapshot.
