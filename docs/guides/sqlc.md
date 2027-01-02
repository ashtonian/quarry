# Use quarry beside sqlc

How to use sqlc and quarry on one database: which queries each owns, how they share a pool and a transaction, and how sqlc's usual workarounds map to quarry requests.

sqlc generates type-checked Go from SQL written in advance. quarry builds the SQL a request asks for at run time, held to the schema and scope the server declares. One application uses both on one database: sqlc for the queries the application fixes, quarry for the ones its clients shape, and one transaction where a write needs both.

The [sqlc example](../../examples/sqlc/README.md) is this page as a runnable module: a tenant's devices, which quarry serves, and an audit trail of who changed them, which sqlc writes and reports on. Its tests run on PostgreSQL and SQLite. This page was checked against sqlc v1.32.0, pgx v5.14.0 and PostgreSQL 19.

## Who owns which query

- **sqlc owns what the application fixes:** reports, joins a resource does not model, maintenance, and the application's own writes beside quarry's. In the example these are each actor's recent activity, devices still at their registration version, and the audit entry and its [retention limit](../../examples/sqlc/README.md#what-bounds-each-fixed-query). sqlc checks each query against the schema when it generates, and the compiler checks the callers.
- **quarry owns what a client shapes:** lists with the client's filters, sorts, cursors, facets and field masks, and creates, patches, replaces and deletes held to the scope. Where sqlc would need a query per combination, quarry needs one resource.
- **Each layer enforces only its own scope.** quarry holds every statement to the scope's tenant, live rows and policy. A sqlc query holds only what its SQL says. Name the tenant in its `WHERE` clause, add `deleted_at IS NULL` where the resource has a `quarry.DeletedColumn`, and refuse a scope without a tenant before calling it, as quarry does (`quarry.ErrTenantRequired`). Every fixed query in the example takes the tenant as its first parameter.
- **A statement that must follow the policy takes quarry's predicate.** A policy is built per request, so no fixed query can spell it: write that statement by hand and [hold it to the scope](#a-statement-of-your-own-held-to-a-scope).

The [grammar mapping](../reference/grammar-mapping.md) sets each quarry operator, list parameter, sort, page and patch form against the SQL a fixed sqlc query writes for it.

## One pool, one transaction

Open the database once in `main` and hand the same handle to both layers:

- **PostgreSQL:** `quarrypgx.New(ctx, pool)` and sqlc's `New(pool)`.
- **SQLite:** `quarrysql.New(ctx, db)` and sqlc's `New(db)`.

A write that needs both runs in one transaction, which either layer's handle begins:

- **One quarry began** (`Provider.Begin`, `Provider.Transact`, or a route's under [`exchange.WithTransaction`](serve-over-http.md#a-row-of-your-own-with-each-write)): sqlc's `New` takes the provider's `StatementsIn(tx)`, on PostgreSQL its batches and copies included. `Transact` commits, rolls back and runs the whole function again after a serialization failure.
- **One the application began on the handle:** sqlc takes it through its `New(tx)` or `Queries.WithTx(tx)`, quarry through the provider's wrapper and `Resource.In`. Commit through quarry's `Tx`:

```go
tx, err := pool.Begin(ctx)
if err != nil {
	return err
}
shared := quarrypgx.Tx(tx)
// A rollback after the commit does nothing, so this one settles only a
// transaction that failed or panicked.
defer shared.Rollback(context.WithoutCancel(ctx))

devices, err := devicesResource.In(shared)
if err != nil {
	return err
}
created, err := devices.Create(ctx, []*quarry.CreateRequest{create}, scope)
if err != nil {
	return err
}
entry := pgdb.InsertAuditParams{TenantID: scope.Tenant, DeviceID: created.Created[0].ID, Action: "registered", Actor: actor, At: created.Created[0].CreatedAt}
err = pgdb.New(tx).InsertAudit(ctx, entry)
if err != nil {
	return err
}
err = shared.Commit(ctx)
```

- **Both layers share one connection.** Their statements run on the transaction's connection, in the order the code calls them, and each sees the other's earlier writes.
- **A failed quarry write leaves the transaction usable.** It runs under a savepoint, so the application decides whether to go on or roll back ([the exceptions](transactions.md)). A failed sqlc statement aborts a PostgreSQL transaction, as any failed statement does, so roll back after it.
  - The example rolls back after any failure, so the device and its audit entry are kept together or not at all.
  - Its tests prove it in both directions: a `CHECK` that refuses the audit entry rolls back the device quarry created, and a device quarry refuses writes no entry.
- **Commit through quarry's `Tx`.** On PostgreSQL its `Commit` reports a COMMIT that went unanswered as `quarry.ErrCommitUnknown`: the connection failed, or the context `Commit` was given ended, while the database was committing. `tx.Commit` returns pgx's error alone. After `ErrCommitUnknown` the device and its entry may both be stored, so read the device back before registering it again. SQLite's commit never leaves its outcome unknown.
- **Classify errors by code.** quarry returns its own errors (`quarry.ErrConflict`, `*quarryerr.StatementError`). sqlc returns the driver's: `*pgconn.PgError` with its SQLSTATE, or `*sqlite.Error` with its result code. Classify those with `errors.As` and the code, as the example's tests do for a `CHECK` violation (`23514`, `SQLITE_CONSTRAINT_CHECK`).
- **CockroachDB.** In a transaction wrapped with `quarrycrdb.Tx`, a serialization failure can abort the whole transaction. Run it again from its start ([transactions](transactions.md)).

## A statement of your own held to a scope

`quarryplan.Predicate(table, scope)` returns the condition every list in the scope filters by, for a statement quarry does not write: the tenant or the governance, live rows unless `IncludeDeleted`, the policy, and the policies of the related tables it reaches. A report over the devices a caller may list:

```go
scoped, err := quarryplan.Predicate(devices.Table(), scope,
	quarryplan.PredicateStartParam(1), // $1 is the statement's own
	quarryplan.PredicateAlias("d"))
if err != nil {
	return err
}
rows, err := pool.Query(ctx, `
	SELECT d.status, count(*)
	FROM devices AS d
	JOIN sites AS s ON s.id = d.site_id
	WHERE s.region = $1 AND `+scoped.Where+`
	GROUP BY d.status`,
	append([]any{region}, scoped.Args...)...)
```

- **One condition.** AND `Where` into the statement as it stands. A scope that holds the table to nothing is `1=1`.
- **Parameters.** `Args` are in placeholder order. `PredicateStartParam(n)` leaves the first n placeholders to the statement, and a parameter after the predicate is number n + `ParamCount` + 1.
- **Alias.** `PredicateAlias("d")` qualifies the columns with the alias, quoted, so spell one PostgreSQL folds in lower case. A policy of raw SQL or on a computed column (`quarry.ReadExpr`) names the table's columns itself and is refused under an alias.
- **Refusals are a list's.** A scope with no tenant on a tenant-scoped resource is `quarry.ErrTenantRequired`. On CockroachDB, `quarry.ErrCatalogUnchecked` until `Provider.Check` has read the resource's tables.
- **It holds the resource's table alone.** Scope the other tables of the statement (`sites` above) as you would in any query.

## Types

### Two structs (recommended)

The resource's type is the application's own and carries quarry's tags. sqlc's generated model stays inside the fixed queries. Where a fixed query returns rows of the resource, one function maps sqlc's model to the resource type (`deviceFromPostgres` and `deviceFromSQLite` in the example).

- **The API contract lives beside its fields.** What a client may filter, sort, facet, create and patch is in the Go struct a reviewer reads, not in YAML overrides a column at a time.
- **A migration changes the API only when someone decides it should.** A new column regenerates sqlc's model, not the resource.
- **sqlc's types stay out of the API.** In sqlc's models:
  - a nullable `timestamptz` is `pgtype.Timestamptz` and a `jsonb` column `[]byte` under pgx;
  - a nullable `TEXT` is `sql.NullString` under `database/sql`;
  - SQLite's model holds a boolean as `int64` and a timestamp as `string`.

The cost is one mapping function per resource a fixed query returns rows of. The example's tests hold its output to quarry's: a device a fixed query returns encodes to the same JSON as the one quarry lists.

### One struct

sqlc's model is the resource's type. `emit_json_tags` and `emit_db_tags` give it the JSON names and columns quarry reads, and [`quarry.Fields`](declare-a-resource.md#declaring-fields-in-code) declares the rest in Go, where the compiler checks each field it names:

```go
var d onestructdb.Device
quarry.Define[onestructdb.Device]("devices",
	quarry.TenantColumn("tenant_id"),
	quarry.Fields(&d,
		quarryfield.Of(&d.Name, quarryfield.Filter(), quarryfield.Sort(), quarryfield.Patch(),
			quarryfield.FilterOps(filter.OpEq, filter.OpILike, filter.OpContains)),
	),
)
```

One thing stays in `sqlc.yaml`: what `encoding/json` writes is the `json` tag's, so a column no response carries takes an override.

```yaml
emit_json_tags: true
emit_db_tags: true
overrides:
  - column: devices.tenant_id
    go_struct_tag: json:"-"
```

An override's `json` tag replaces the one `emit_json_tags` writes: sqlc v1.32.0 generates `db:"tenant_id" json:"-"`, so the tenant stays out of the API.

This suits a small application whose tables are its API. It has two costs:

- a regeneration can change the API: a new column is served read-only until it is declared, and a renamed one no longer compiles where it is declared;
- sqlc's types become the API's types.

The example's `fleet.DefineModel` declares this form, and `TestOneStruct_SqlcModelIsTheResourceType` holds it to the tagged `Device`'s schema document and runs it.

## Timestamps

- **Override `timestamptz` under its bare name.** On PostgreSQL, a `db_type` override makes a `timestamptz` column `time.Time` in sqlc's model, as quarry reads it, instead of `pgtype.Timestamptz`:

  ```yaml
  overrides:
    go:
      overrides:
        - db_type: timestamptz
          engine: postgresql
          go_type: time.Time
  ```

  sqlc's documentation spells the type `pg_catalog.timestamptz`, but under sqlc v1.32.0 that name matches only a column declared `timestamp with time zone`. A column declared `timestamptz` takes the bare name. A `db_type` override applies only to non-nullable columns unless it sets `nullable: true`, so a nullable column takes a second override.
- **Decode `timestamptz` in UTC on the pool.** quarry reads every timestamp in UTC on every provider. pgx decodes `timestamptz` in `time.Local`. On a host whose zone is not UTC, the same row encodes as `2026-11-30T09:00:00Z` through quarry and as `2026-11-30T03:00:00-06:00` through sqlc. Register pgx's codec with a UTC scan location on every connection the pool opens:

  ```go
  config, err := pgxpool.ParseConfig(dsn)
  if err != nil {
  	return err
  }
  config.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
  	codec := &pgtype.TimestamptzCodec{ScanLocation: time.UTC}
  	conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: codec})
  	return nil
  }
  pool, err := pgxpool.NewWithConfig(ctx, config)
  ```

  The example's `NewPostgres` reads a `timestamptz` through the pool and refuses one without this hook (`fleet.ErrLocalTimestamps`). A host whose zone is UTC is refused too, since the pool would diverge on the next host whose zone is not. On such a host the two encodings agree, so a test of the encodings alone would pass there; the check is what catches the misconfiguration.
- **Use quarry's timestamp text on SQLite.** quarry stores a timestamp as text in its canonical form (`corevalue.TimestampLayout`), and sqlc's model reads it as a `string`. Write a fixed query's timestamps with `corevalue.FormatTimestamp(t)`, so they order and compare as quarry's do. Read them with `time.Parse(corevalue.TimestampLayout, text)`.

## Mapping sqlc's workarounds

sqlc fixes each query when it generates the code. Its open requests for dynamic queries ([sqlc#3414](https://github.com/sqlc-dev/sqlc/issues/3414)) and a dynamic `ORDER BY` ([sqlc#2061](https://github.com/sqlc-dev/sqlc/issues/2061)) are still open, and the discussion asking for them since 2020 ([sqlc#364](https://github.com/sqlc-dev/sqlc/discussions/364)) is unanswered. These are the workarounds sqlc users write, and what replaces each in quarry.

### Optional filters

**sqlc workaround:** `WHERE (sqlc.narg('name')::text IS NULL OR name = sqlc.narg('name'))`, one clause per field and operator a client may use. Because NULL means "no condition", the same parameter cannot ask for `name IS NULL`.

**quarry:** a flat filter (`name=…`, `price_gte=…`) or the `filter` document, compiled to the conditions the request names and no others.

**What the workaround costs at plan time.** pgx prepares and caches each statement by default, so PostgreSQL's plan cache applies. Measured on PostgreSQL 19.0, over 200,000 rows with an index on `name`:

- A custom plan, made for the arguments of one execution, folds the clause away and scans the index.
- The generic plan PostgreSQL caches for reuse scans the table: `Seq Scan … Filter: (($1 IS NULL) OR (name = $1))`.
- Under the default `plan_cache_mode`, PostgreSQL therefore never adopts that generic plan and plans the statement again on every execution. Over seven executions, `pg_prepared_statements` counted 7 custom plans and no generic one. `WHERE name = $1` switched to its cached index plan after five.
- With `plan_cache_mode = force_generic_plan`, the workaround scans the table every time.

### Sorts

**sqlc workaround:** `ORDER BY CASE WHEN @name_asc::bool THEN name END ASC, CASE WHEN NOT @name_asc::bool THEN name END DESC`, a pair per sortable field.

**quarry:** `sort=-name`, checked against the fields tagged `quarry:"sort"`, with the key appended so every sort is a total order a cursor can resume.

**What the workaround costs at plan time.** The `CASE` form's generic plan sorts the whole table: a `Sort` on `(CASE WHEN $1 THEN name …)` over a sequential scan. `ORDER BY name LIMIT 20` reads 20 index entries under either plan.

### Keyset pages

**sqlc workaround:** a `WHERE (price, id) > (@price, @id) ORDER BY price, id LIMIT @n` for each sort order, with a cursor format the application defines.

**quarry:** `cursor`, which is opaque, works under any allowed sort in both directions, and is refused under another sort (E2082).

### Partial updates

**sqlc workaround:** `SET name = coalesce(sqlc.narg('name'), name)` per column, which cannot set a column to NULL because NULL means keep. sqlc's alternative, `CASE WHEN @set_name::bool THEN @name ELSE name END`, takes two parameters per column.

**quarry:** a merge patch, checked against the fields tagged `quarry:"patch"`. A member present sets its field, `null` clears a nullable one, and an absent member keeps its value. A JSON Patch also works ([patches](patches.md)).

### IN lists

**sqlc workaround:** `= ANY(@ids::text[])` on PostgreSQL. On SQLite and MySQL, `sqlc.slice` rewrites the statement's text on each call, one `?` per element, so each length of the list is a statement of its own to the driver's statement cache. An empty list becomes `IN (NULL)`, which matches no row, and `NOT IN (NULL)` matches none either.

**quarry:** `$in`, which binds the set as one parameter whatever its size ([sets](../reference/filter-grammar.md#sets)).

### Totals and facets

**sqlc workaround:** a `count(*)` query, and a `GROUP BY` query per facet, each repeating the filter.

**quarry:** `include_total` and `facets` on the list request, over the same filter.

## SQLite

The composition is the same with sqlc's `sqlite` engine and `quarrysql`:

1. Open a `*sql.DB` with the `sqlite` driver after `quarrysql.Register()`.
2. Give it to `quarrysql.New` and to sqlc's `New`.
3. Begin a transaction with `db.BeginTx`.
4. Wrap it with `quarrysql.Tx(tx)` for `Resource.In`, and give it to sqlc's `New(tx)`.

- **Set `_txlock=immediate` in the DSN.** A transaction the application begins then takes SQLite's write lock at `BEGIN`, as quarry's own transactions do. Without it, an update that reads before it writes holds its targets only from its first write. Also set `_busy_timeout` and `_pragma=foreign_keys(1)`, as the example does:

  ```go
  db, err := sql.Open("sqlite", "fleet.db?_journal_mode=WAL&_txlock=immediate&_busy_timeout=5000&_pragma=foreign_keys(1)")
  ```
- **Map SQLite's storage types.**
  - The example's schema holds a boolean in an `INTEGER` column, which quarry writes as 0 or 1. sqlc reads it as an `int64`, so map it with `online != 0`.
  - Timestamps are quarry's canonical text, as [Timestamps](#timestamps) says.

## Keeping generated code current

Pin sqlc and regenerate with the pinned release. Commit the generated code, and run `sqlc diff` in CI: it fails when the committed code differs from what the SQL and configuration generate, a hand edit to the generated code included.

In the example, `make quarry-sqlc-generate` regenerates and `make quarry-sqlc-generate-check` checks. CI's `quarry-sqlc` job runs the check when the example's SQL, `sqlc.yaml` or generated code change.
