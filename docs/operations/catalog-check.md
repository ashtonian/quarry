# The catalog check

What the catalog check compares between a resource's declaration and the database's schema, when it runs, what it refuses and how to skip it. Read it when a resource fails at startup or on its first request with a declaration error.

A resource declares its columns in its struct tags, and the schema the migrations created declares its tables' columns.

- A column the table lacks fails every statement that names it (`no such column`), so every request of the resource fails.
- A column's type is declared twice too, in the tags and, on PostgreSQL and CockroachDB, in the schema. Where the two disagree a statement still runs, and answers wrongly: a database enum sorts by its labels' order, so a resource that declares no enum of the column, or other labels, orders, seeks and compares cursors by an order the database does not keep.
- A resource declares its unique constraints too (`Unique`), by which its writes name a conflict (`ErrConflict`, `*quarryerr.ConstraintError`), and a constraint holds only where the schema holds a unique index of it.
- A field's `maxlen` promises a length its column has to hold.
- Each has-many declares what a hard delete of its owner does to the related rows (`OnDelete`), which the schema's foreign key carries out.

The providers check each resource against the catalog once and keep the verdict for the resource's life:

- PostgreSQL and CockroachDB: its tables, its columns, their types and lengths, its unique constraints and its has-many rules.
- SQLite, which declares no column type a resource could contradict: its tables, its columns, its unique constraints and its has-many rules.

## Calling Provider.Check

`Provider.Check(ctx, tables...)` checks every resource built on the provider that no read has answered: one built since the last `Check`, and reads the catalog of `tables`, tables no resource names that a policy looks up (below). It reads the catalog for all of them in one round trip, bounded by the catalog timeout (`catalog_timeout`, `5s` by default; `quarrysql.CatalogTimeout`, `quarrypgx.CatalogTimeout`, `quarrycrdb.CatalogTimeout`):

- On PostgreSQL and CockroachDB, two statements in one batch:
  - The columns (`pg_attribute`, `pg_type` and `pg_enum`, each domain resolved to its base type, with the length it declares and whether the database fills the column).
  - The constraints: unique indexes (`pg_index`, `pg_class`) and foreign keys (`pg_constraint`).
- On SQLite, two statements through its pragma functions:
  - The tables, their columns, generated and hidden ones included, and unique indexes (`pragma_table_list`, `pragma_table_xinfo`, `pragma_index_list`, `pragma_index_xinfo`), then how each uniquely indexed column compares text, which no pragma says: a statement over one constant, which reads no row.
  - The foreign keys (`pragma_foreign_key_list`, with `pragma_foreign_keys`: whether the connection enforces them).

Call it in `main` once every resource is bound, and before serving, as `database/sql`'s `Ping` checks a connection, so a misdeclared resource fails startup rather than a request; the [example server](../../examples/server/README.md) does:

```go
bound, err := model.Bind(db.Provider(), quarry.WithClock(now)) // products belong to suppliers (quarry.Related)
if err != nil {
	return err
}
err = db.Provider().Check(ctx)
if err != nil {
	err = fmt.Errorf("checking the resources against the database: %w", err)
	return err
}
```

## What the check refuses

### Enum values and missing columns

The check judges the columns the resource reads from its table, but for those it computes (`ReadExpr`), and each relation's key columns in its pair table and in its target's table. It refuses a column:

- the database declares an enum, directly or through a domain, and the resource declares no enum of (`storage:"enum"`);
- the resource declares an enum of, and the database's column is none;
- whose enum's labels differ between the two, in members or order.

A column the table lacks refuses the resource with `ErrColumnNotFound`, naming it, but for one it computes (`ReadExpr`).

### Lengths above the column's

The check refuses a field whose `maxlen` is above the length its column declares (`varchar(n)`, `char(n)`, an array of either, or a domain over one), with a `*quarryerr.DeclarationError` naming the field, the column and both numbers: a value the field's bound passes would fail at the database.

```
quarry: items: declares maxlen 200 on field Name, which table items does not hold: column name is character varying of length 100
```

Lower the field's `maxlen`, or widen the column in a migration. A field that declares no `maxlen` over such a column is not refused. A longer value of it fails its statement, [answered E2138](../guides/creates.md#a-value-its-column-cannot-hold).

### Columns a create leaves unfilled

The check refuses a column a create leaves to the database, a `DatabaseDefault` column or, under `DatabaseKeys`, a key column but the tenant's, that the database does not fill, with a `*quarryerr.DeclarationError` naming the column. The database fills:

- A column with a default of its own (a serial's `nextval`, `gen_random_uuid()`) or of a domain it is.
- An identity or a generated column.
- On SQLite the rowid, an `INTEGER PRIMARY KEY` of a rowid table not declared `DESC`.

An insert would store NULL in any other, or fail on its `NOT NULL`:

```
quarry: drafts: declares DatabaseDefault("state"), which table drafts does not hold: column state has no default, identity or generation expression
quarry: serials: declares DatabaseKeys(), which table serials does not hold: column id has no default, identity or generation expression
```

Give the column its `DEFAULT`, or make the key an identity, in a migration; or declare the column one the resource writes, without the option.

### Keys not held unique

The check refuses a key (`PrimaryKey`, `"id"` by default) that does not hold every column of the table's primary key, or of a unique index over every row whose columns are all `NOT NULL` ([a key the schema holds unique](../guides/keys.md#a-key-the-schema-holds-unique)). The refusal is a `*quarryerr.DeclarationError` naming the unique indexes it found and what keeps each from proving a key:

```
quarry: events: declares PrimaryKey("id") (the default), which table events does not hold: no primary key or unique constraint of its holds (id) unique; it holds events_pkey (id, at), the key; declare a key it holds unique, or UnverifiedKey for a resource that only reads
quarry: items: declares PrimaryKey("sku"), which table items does not hold: no primary key or unique constraint of its holds (sku) unique; it holds items_pkey (id), the key, items_sku (sku) (sku may be NULL); declare a key it holds unique, or UnverifiedKey for a resource that only reads
```

Declare every column of a listed index as the key, add the constraint or its columns' `NOT NULL` in a migration, or, for a view or another relation the schema holds no key of, declare `quarry.UnverifiedKey()`, which only reads.

A key column that compares as quarry pairs no key with its row, one under `RTRIM` or an application's collation on SQLite, is refused by name ([how keys compare](../guides/keys.md#how-keys-compare)). Declare it `BINARY` (the default) or `NOCASE`:

```text
quarry: items: declares PrimaryKey("sku"), which table items does not hold: its key column is declared sku COLLATE RTRIM, under which quarry does not pair a key with its row: declare the column BINARY (the default) or NOCASE
```

An index that compares a column by a collation of its own, and more finely, is listed with that reason. Create it in the column's collation.

### Missing unique constraints

The check refuses a unique constraint the resource declares (`Unique`) that no unique index of its table holds. Such an index is:

- Over the constraint's columns, in any order.
- With no predicate and over no expression.
- Named as the constraint is, or with no name where the database keeps none (SQLite keeps no name of a `UNIQUE` clause's index, nor of the key's).

A `LiveUnique` requires a partial unique index over the declared columns whose predicate holds exactly when the deleted column is NULL. A mismatch raises a `*quarryerr.DeclarationError` naming what the table holds:

```
quarry: items: declares Unique("items_sku", "sku"), which table items does not hold: no unique index of its holds it; it holds items_pkey (id), the key
```

A constraint whose name the database holds over other columns is refused as such (`its unique index items_sku is over (sku, name)`), and one of a table with no unique index as `it holds no unique index`. Fix the migration, or the declaration, to agree.

### Mismatched OnDelete rules

The check refuses a has-many's `OnDelete`, declared or the default `Restrict`, that the related table's foreign keys do not carry out ([deletes](../guides/deletes.md#pairs-and-the-rows-that-reference-a-row)). A foreign key counts when it references the owner's columns from the relation's, paired in any order. It is enforced unless PostgreSQL holds it as `NOT ENFORCED`, or the SQLite connection enforces none (`PRAGMA foreign_keys`).

| Rule | The foreign key it needs |
|---|---|
| `Restrict` | An enforced one whose `ON DELETE` is `NO ACTION` or `RESTRICT` |
| `Cascade` | An enforced one of `CASCADE` |
| `SetNull` | An enforced one of `SET NULL` that clears neither the rows' tenant column nor one that holds no NULL |
| `Orphan` | None that is enforced |

The refusal is a `*quarryerr.DeclarationError` whose `Table` is the related table, naming its foreign keys, where the database keeps their names (not SQLite):

```
quarry: owners: declares OnDelete(Restrict) of relation "kids" (the default), which table kids does not hold: its foreign key kids_owner_id (owner_id) REFERENCES owners (id) ON DELETE CASCADE
quarry: owners: declares OnDelete(Restrict) of relation "kids" (the default), which table kids does not hold: no foreign key of its references owners (id) from (owner_id); OnDelete(Orphan) declares a relation the schema enforces none of
quarry: owners: declares OnDelete(Cascade) of relation "kids", which table kids does not hold: its foreign key kids_owner_id (owner_id) REFERENCES owners (id) ON DELETE CASCADE NOT ENFORCED; the database acts on no foreign key that is NOT ENFORCED
quarry: owners: declares OnDelete(Cascade) of relation "kids", which table kids does not hold: the connection enforces no foreign key (PRAGMA foreign_keys is off)
```

A `SET NULL` that clears a column the rule keeps is refused with both, `… ON DELETE SET NULL; SetNull clears (site_id) alone, and the key clears (tenant_id) too`.

To fix it, do one of:

- Declare the rule the foreign key carries out.
- Change the key's `ON DELETE` in a migration (`ON DELETE SET NULL (site_id)` for a key that clears the tenant column too, [on PostgreSQL](../guides/relations.md#keys-that-hold-the-tenant)).
- Have PostgreSQL enforce the key: `ALTER TABLE kids ALTER CONSTRAINT kids_owner_id ENFORCED`, which first checks every row the table holds.
- For rows meant to outlive their owner over a table with no enforced foreign key, declare `quarry.OnDelete(quarry.Orphan)`.

On SQLite open the database with foreign keys enforced (`quarrysql.Open` does; `_pragma=foreign_keys(1)` for `quarrysql.New`).

### Mismatched belongs-to references

The check refuses a belongs-to the table's foreign keys contradict ([references](../guides/relations.md#references)).

- An enforced one needs a foreign key from its columns to the columns it references, paired in any order, that is enforced, as for a delete rule. The tenant columns are paired too when both tables are tenant-scoped and the relation is not `PolicyScoped`.
- Its `ON DELETE` must restrict unless a has-many over the same columns declares the rule, which the has-many's own check then holds.
- An `Unenforced` one must have no enforced foreign key covering its columns.

The refusal is a `*quarryerr.DeclarationError` whose `Table` is the belongs-to's table:

```
quarry: products: declares BelongsTo(suppliers, "supplier_id") of relation "supplier", which table products does not hold: no foreign key of it references suppliers (id, tenant_id) from (supplier_id, tenant_id); its foreign key products_supplier (supplier_id) REFERENCES suppliers (id) ON DELETE NO ACTION
quarry: readings: declares BelongsTo(sensors, "sensor_id", Unenforced()) of relation "sensor", which table readings does not hold: its foreign key readings_sensor (sensor_id) REFERENCES sensors (id) ON DELETE NO ACTION; Unenforced declares a relation the schema enforces no foreign key of
quarry: products: declares BelongsTo(suppliers, "supplier_id") of relation "supplier", which table products does not hold: its foreign key products_supplier (tenant_id, supplier_id) REFERENCES suppliers (tenant_id, id) ON DELETE CASCADE; a delete of a row it names is restricted unless a has-many over its columns declares the OnDelete the key carries out
```

Add the foreign key in a migration, pairing the tenant columns, which needs a unique constraint over the target's `(tenant_id, id)`; declare the has-many whose `OnDelete` the key's `ON DELETE` carries out; or, for a reference the schema does not hold, declare `quarry.Unenforced()`.

## Errors and verdict caching

| Outcome | Error | Cached | The next `Check` or request |
|---|---|---|---|
| The resource agrees | none | Yes | Reads nothing: a request's check is one atomic load |
| A column's type refused | `*quarryerr.EnumMismatchError`, one per column, joined | Yes, for the resource's life | Refused without a read |
| A key, a unique constraint, a relation's rule or a column the database does not fill refused | `*quarryerr.DeclarationError`, one per key, constraint, relation or column, joined | Yes, for the resource's life | Refused without a read |
| A table the catalog lacks | `ErrTableNotFound` | No | Reads again |
| A column the table lacks | `ErrColumnNotFound`, one per column, joined | No | Reads again |
| The read failed | the `catalog`, `constraints` or `acquire` stage's `*quarryerr.StatementError` | No | Reads again |
| The read panicked, an observer's panic | `*quarryerr.CatalogPanicError`; the request that started the read panics with it, and once it has stopped waiting the next request to claim the read returns it | No | Reads again, after the request that returns a held panic |

`Check` returns every refusal the provider holds, an earlier `Check`'s included, so a second call fails as the first did.

## The check on a first request

A resource no read has answered checks itself on its first request (`List`, `Facets`, `Get`, `quarryplan.QueryStatement`, `Create`, `Update`, `UpdateBatch`, and a list's expansion checks its target), before any of the request's statements, so an application that never calls `Check` is held to the same verdict.

- The requests that arrive while that read runs share it: one statement, whose failure each of them returns.
- The catalog timeout is its only bound: the read runs under the context of the request that started it without that context's cancellation (`context.WithoutCancel`), keeping its values, so the observer sees its ids and trace.
- Each request waits as long as its own context allows and returns that context's error once it ends (`quarry: devices: awaiting the catalog check: context canceled`), while the read goes on and answers the others, which start no read of their own.
- The read is reported to the provider's observer as stages of the operation `check`, each naming the resource's table, or no table when the read covers several resources ([observe stages](observability.md)). On PostgreSQL and CockroachDB those are its wait for a connection (`acquire`), then `catalog` and `constraints`; on SQLite `catalog` and `constraints`.

### SQLite reads inside transactions

On SQLite a request run in a transaction (`In`) whose resource no read has answered reads the catalog in that transaction when the transaction holds the pool's only connection (`max_open_conns` 1, the default). It reads under its own context, and shares the read with no other request: a read on the pool would wait for the connection the transaction holds until the catalog timeout.

- Its verdict is kept as any read's is, and is what the transaction saw: a table or an index the transaction created and then rolled back stays in the verdict until a restart.
- The read is the transaction's first, unless it read before: a transaction begun `DEFERRED` takes its read snapshot there, so in WAL mode a write-only update after it fails with `SQLITE_BUSY_SNAPSHOT` (517) if another process committed in between.
- Call `Provider.Check` before serving and no request reads the catalog.
- On a larger pool the read takes another connection, as on PostgreSQL and CockroachDB, and the transaction is left to its own statements ([`TestOnDisk_AnUpdateInADeferredTransactionFailsWhenAnotherWriterCommitsBetweenItsReadAndWrite`](../../quarrysql/ondisk_integration_test.go)).

PostgreSQL and CockroachDB always read on another of the pool's connections, since a statement that fails in a transaction there aborts it.

## Skipping the catalog check

`SkipCatalogCheck` (`skip_catalog_check`) reads less, for a role that cannot inspect the schema.

- On PostgreSQL and CockroachDB it reads no constraint:
  - The `constraints` statement is not sent.
  - The columns, their enums and the columns a create leaves to the database are still judged.
  - No declared unique constraint or has-many rule is.
  - A violation of the key is not told from one of another unique index (its `*quarryerr.ConstraintError` has `Key` unset and names the database's constraint).
- On SQLite it reads no catalog at all:
  - `Check` returns nil.
  - A table or a column the database lacks fails the statements that name it (`no such table`, `no such column`) instead of `ErrTableNotFound` or `ErrColumnNotFound`.
  - No declared unique constraint or has-many rule is judged.
  - A column a create leaves to the database that it does not fill stores NULL or fails its `NOT NULL`.

A violation of a declared constraint is still named by it on every provider.

## Statement types from the catalog

What a read finds types the provider's statements too: the provider keeps the columns of every table its reads found, each table as its latest read found it, and compiles each request for the dialect they type (`filtersql.Dialect.WithCatalog`).

- PostgreSQL types every parameter itself, and takes two things from the catalog: which columns hold a document as `json` or text ([json and text columns](../reference/value-model.md#documents-in-json-and-text-columns)), and which number columns are narrower than their fields ([a number past a narrower column](../reference/providers.md#a-number-past-a-narrower-column)).
- On CockroachDB an array compared with a `CITEXT` column, and a value written to a domain-typed or a `CITEXT[]` column, are cast to the catalog's type, so every pgx execution mode runs them. A `CITEXT` key equated with a `STRING` one is read as a `STRING` ([CockroachDB's differences](../reference/cockroachdb.md#differences-from-postgresql)).

A request is checked before it is compiled, so it is always typed.

## Policy lookup tables

A scope's policy may look up a table no resource names (a membership's `filter.Lookup`, at any depth: `filter.PolicyConstraints.LookupTables`), whose columns its comparisons need on CockroachDB just as a resource's. A request whose dialect lacks one reads its catalog on demand, before it compiles, with the same machinery as a resource's check:

- One read of the tables no read is reading, shared by every request that needs one of them while it runs.
- It runs under the context of the request that started it without its cancellation, and is bounded by the catalog timeout (`catalog_timeout`) alone.
- Each request waits as long as its own context allows (`quarry: devices: awaiting the catalog of tables grants: context canceled`).
- The read is the `catalog` stage of operation `check`, naming the table when it reads one.

What is kept:

- A table it finds is kept for the provider's life, so the next request reads nothing.
- A table the database lacks (`quarry: devices: table grants: the database has no such table`, `ErrTableNotFound`) and a read that fails are not kept, and the request fails with that error while the next one reads again.
- What the provider keeps is bounded by the tables the database has: its resources', and the lookup tables requests named that the database holds.

A lookup may name its table's schema (`authz.grants`), which the read resolves as the statement does. PostgreSQL's dialect needs no column's type, so its requests read no lookup table.

## SQL builders before a check

A SQL builder compiles for what the reads so far found. The builders are `quarryplan.List`, `quarryplan.Facets`, `quarryplan.Get`, `quarryplan.Count`, `quarryplan.Exists`, `quarryplan.IncludeQueries`, `quarryplan.ListQuery`, `quarryplan.Create`, `quarryplan.Replace`, `quarryplan.Update`, `quarryplan.UpdateBatch`, `quarryplan.Delete` and `quarryplan.Restore`.

- On CockroachDB a builder refuses, with `ErrCatalogUnchecked`, a resource whose tables, its own or a relation's, no read has found yet, rather than build a statement binding parameters CockroachDB types itself. Call `Check` once every resource is bound, then build.
- A builder does no I/O, so it reads no lookup table either: on CockroachDB it refuses one no read has found the same way. Name the policies' lookup tables to `Check`, which reads them as it checks the resources (`Provider.Check(ctx, policy.LookupTables()...)`); a table `Check` names that the database lacks is `ErrTableNotFound`.
- PostgreSQL and SQLite type every parameter themselves, so their builders need no check.

The verdict is the catalog as it was read. A schema change the resources must see, such as an enum label added or reordered or a column retyped to or from an enum, or to or from a domain or `CITEXT`, takes a restart, as a change of provider does.

## When the catalog read fails

- **It timed out.** `quarry: devices: acquire: context deadline exceeded`, `quarry: devices: catalog: context deadline exceeded` or `quarry: devices: constraints: …`; from a `Check` covering several resources, `quarry: postgres: catalog: …`.
  - `acquire` means no pool connection came free within the catalog timeout: check the `acquire` stage's duration in the observer and `max_conns`.
  - On PostgreSQL and CockroachDB a request run in a transaction (`In`) reads the catalog on another of the pool's connections, not the transaction's, so while transactions hold every connection the read waits out its timeout: call `Check` before serving, or raise `max_conns` above the transactions held at once.
  - `catalog` or `constraints` means the statement itself ran past the bound: check the database's load, and raise `catalog_timeout` if it is slow to answer.
  - On SQLite a `catalog` timeout means transactions held every connection the read could take: outside a transaction on a pool of one, or on a larger pool in one too. Check `max_open_conns` against the transactions held at once, or call `Check` before serving.
  - Each request the read failed returns the failure, and the next one reads again.
- **It was denied.** The database's permission error (SQLSTATE `42501`) under the `catalog` or `constraints` stage. PostgreSQL lets every role read `pg_catalog` unless that grant was revoked: grant the provider's role `SELECT` on `pg_catalog.pg_attribute`, `pg_catalog.pg_type` and `pg_catalog.pg_enum` (`catalog`), and on `pg_catalog.pg_index`, `pg_catalog.pg_class` and `pg_catalog.pg_constraint` (`constraints`), or open the provider with `SkipCatalogCheck` where the role may not read the indexes, giving up what it judges. Until then every first request of a resource fails the same way.
- **A table is not found.** `ErrTableNotFound` ([server errors](server-errors.md)): the catalog has no table of that name on the role's search path.
- **A column is not found.** `ErrColumnNotFound` ([server errors](server-errors.md)): the migration that adds it has not run, or the struct tag misnames it. On PostgreSQL `\d <table>` lists the columns, on SQLite `PRAGMA table_xinfo(<table>)`.
- **A column is refused.** `*quarryerr.EnumMismatchError` ([server errors](server-errors.md)): correct the declaration or migrate the type, then restart.
- **It panicked.** `quarry: postgres: reading the catalog: panicked: <value>` followed by the read's stack. It comes as a `*quarryerr.CatalogPanicError` from every request that waited on the read, or from the next request to claim it once the request that started it had stopped waiting, and as the panic of the one that started it.
  - If the stack's panicking frame is the provider's observer, it panicked in the read's `acquire`, `catalog` or `constraints` stage: fix it ([observe stages](observability.md)).
  - Any other frame is a quarry defect to report with the stack.
  - Nothing was cached, so the next request reads again.

## How the check reads SQLite's catalog

SQLite declares no column type a resource could contradict, so the check compares no types there. The refusals above apply as they do on the other providers, and these are the differences in how it reads:

- **Column names**, a foreign key's included, are compared as SQLite compares them, ignoring ASCII case.
- **The key** is read from the columns' own key flags (`pragma_table_xinfo`), since an `INTEGER PRIMARY KEY` has no index.
- **A foreign key** has no name, so a refusal names it by its columns. A connection that enforces no foreign key carries out no rule, so every rule but `Orphan` is refused on one.
- **An expression index** satisfies neither `quarry.Unique` nor `quarry.LiveUnique`.
- **An unqualified table's schema** is resolved once, and the check reads the index columns and predicate there, even if another schema has an index of the same name.
- **Partial index predicates** add one query per schema containing those indexes, under the same catalog deadline.
