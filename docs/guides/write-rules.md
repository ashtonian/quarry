# Rules for writes

The rules a resource declares once and every write obeys: who writes each field, which fields a create requires, where a created row's key comes from, defaults, unique constraints and the limits on a write's size.

## Who writes a field

A field is written one way, named by one word of its `quarry` tag, and the schema document lists the verbs that take it from a client in the field's `writable` ([schema document](../reference/schema-routes.md)):

| Tag word | Written by | `writable` |
|---|---|---|
| `patch` | A client's create, replace and update (`ParseMergePatch`, `ParsePatch`) | `["create", "replace", "update"]` |
| `create` | A client's create alone: the value a row is created with, never changed by a request after | `["create"]` |
| `server` | The server alone (`ParseServerMergePatch`, `ServerMergePatchMap`, `ServerPatchMap`), never a request | none |
| none | No write: the database's, or quarry's (below) | none |

Two writability words on one field fail schema generation.

Quarry writes some columns itself, and `Define` refuses a writability word on any of them, naming the column and what writes it: a key column (its key source, below), the tenant column (`Scope.Tenant`), the soft-delete column (`Delete` and `Restore`, [deletes](deletes.md#deletes)) and the lifecycle columns. A patch path `CustomizeSchemas` adds over one of them is refused the same way.

## Required fields

A field's `required` tag lists the writes that must give it a value, from `create`, `replace` and `patch`, as a [document member's](../reference/struct-tags.md#document-member-rules) does:

```go
type Ticket struct {
	ID     string  `json:"id"     db:"id"`
	Title  string  `json:"title"  db:"title"  quarry:"patch" required:"create,replace"` // named by every create and replace body
	Kind   string  `json:"kind"   db:"kind"   quarry:"create" required:"create"`        // named by every create body
	Ref    *string `json:"ref"    db:"ref"    quarry:"patch" required:"patch"`          // never cleared by a patch
	Note   *string `json:"note"   db:"note"   quarry:"patch"`
}
```

- `create`: a create body, a batch's row, `ServerCreateMap` and an upsert's body must name the member, or are refused with E2090 naming it. A `null` names it, and writes NULL to a nullable field.
- `replace`: a replace body and `ServerReplaceMap` must name it (E2090). A replace body must also name a member it could not reset, required or not: one a response carries that holds no NULL, or allows no `remove`, and declares no default on replace.
- `patch`: a patch never needs to name it, but may neither remove it nor set it to `null`, by any spelling: a JSON Patch `remove`, a `replace` or an `add` of `null`, a `move` from it, a merge's `null`, and `ServerMergePatchMap`'s nil. Each is E2064, the field's operations offering no such clear on a patch. A create and a replace may still leave it out or write it `null`.

`ServerCreate` and `ServerReplace` take a Go value, which carries every member, so a required member's zero value is written.

A field names only the writes whose bodies carry it: every one for a `patch` field and `create` for a `create` field.

- A write that does not write the field, a `server` or a read-only one, fails schema generation naming it.
- So does a write the field's operations cannot write whole, a field required on `create` or `replace` whose `patch_ops` allow no `replace`.

The schema document's `create` and `replace` sections mark each member they require `required`. Its `patch` section marks a path required on patch `required`, leaving `remove` out of a column's `allowed_ops`, so a client that offers only the operations a path takes offers no clear of it; a relation's `remove` names memberships to end, and stays.

## Keys of created rows

One option says where a created row's key comes from, served as the document's `key_source`:

| Option | `key_source` | The create body |
|---|---|---|
| `quarry.ClientKeys()` (the default) | `client` (`quarry.KeySourceClient`) | Carries every key column but the tenant column, which the scope fills, each a required member: `writable` `["create"]` |
| `quarry.GeneratedKeys()` | `generated` (`quarry.KeySourceGenerated`) | Names no key column; quarry asks the `quarry.KeyGenerator` `Bind` is given (`WithKeyGenerator(g)`) for each row's `quarry.Key`, `g.NewKey(ctx)`, in key order without the tenant column |
| `quarry.ClientOrGeneratedKeys()` | `client_or_generated` (`quarry.KeySourceClientOrGenerated`) | Carries every key column but the tenant column, or none of them: each an optional member, `writable` `["create"]`, and a body naming part of the key is E2090 |
| `quarry.DatabaseKeys()` | `database` (`quarry.KeySourceDatabase`) | Names no key column; the key columns' database defaults (an identity column, `gen_random_uuid()`, SQLite's `INTEGER PRIMARY KEY`) fill the key, read back with the row. The catalog check refuses a key column but the tenant's that the database does not fill, as it refuses a `DatabaseDefault` column (below) |

More on two of those options:

- `quarry.GeneratedKeys()`: `quarrybind.UUIDv7(rand.Reader)` makes keys that order as the instants of their writes do, and `quarrybind.UUIDv4(rand.Reader)` random ones ([which generator fits which database](#which-generator-fits-which-database)). For keys of another kind the application implements the `quarry.KeyGenerator`. `Bind` refuses the definition without a generator, and a nil one.
- `quarry.ClientOrGeneratedKeys()`:
  - A key the body names is the row's, as under `ClientKeys`.
  - A row whose body names none takes the generator's, as under `GeneratedKeys`, so `Bind` needs one (`WithKeyGenerator(g)`).
  - One batch may mix both ([a key the client names or the server makes](creates.md#a-key-the-client-names-or-the-server-makes)).

### Which generator fits which database

| Database | Generator | Why |
|---|---|---|
| PostgreSQL, SQLite | `quarrybind.UUIDv7` | New rows go to the end of the key's index |
| CockroachDB | `quarrybind.UUIDv4`, or `quarry.DatabaseKeys()` with a default of `gen_random_uuid()` | New rows are spread over the key's ranges |
| CockroachDB, where the table's primary key is hash-sharded | `quarrybind.UUIDv7` | The index spreads the rows itself |

CockroachDB splits a table into ranges by key. Keys in order send every new row, or every new row of one tenant where the key starts with the tenant column, to the same range, which then takes all of those writes. CockroachDB's [unique ID best practices](https://www.cockroachlabs.com/docs/stable/performance-best-practices-overview#unique-id-best-practices) discourage such keys and recommend UUIDv4.

`UUIDv4` serves the resources `UUIDv7` does. A key is 122 bits of `entropy`: it holds no instant, orders by nothing, and needs no clock. The rules for `entropy` are those below.

### Generating UUIDv7 keys

[`quarrybind.UUIDv7(entropy)`](../../quarrybind/README.md) makes the keys of a resource whose key is one text or UUID column, beside its tenant column where it has one:

```go
events, err := quarry.MustDefine[Event]("events", quarry.GeneratedKeys()).
	Bind(provider, quarry.WithClock(clock.Now), quarry.WithKeyGenerator(quarrybind.UUIDv7(rand.Reader)))
```

- **Order.** A key holds the instant its write read the resource clock at, to 1/4096 of a millisecond, so rows order by key as their writes' instants do, and a new row goes to the end of the key's index. The rows of one batch share an instant, so among themselves they are in no order. Neither are writes within the same 1/4096 of a millisecond, nor writes of servers whose clocks differ by more than the time between them.
- **Entropy.** The other 62 bits come from `entropy`: `crypto/rand.Reader` in a service. Concurrent writes read it at once, so another reader must be safe for concurrent use.
- **Tests.** A fixed clock (`quarry.WithClock`) and a fixed `entropy` give fixed keys.
- **Failures.** An instant a UUIDv7 cannot hold, before 1970 or past the year 10889, and an `entropy` that fails or ends, fail the write before anything is stored.

## Defaults

A default fills a member a create body leaves out, and a replace resets an absent optional member to it:

| Option | Value | In the schema document |
|---|---|---|
| `quarry.Default(column, value, opts...)` | `value`, held when `Define` runs to what a server's create of the column takes: type, `enum`, bounds and document schema. A create and a replace's reset write it whole, so a default given as a map is stored as the document's type writes it | The member's `default`, in the `create` and `replace` sections of the writes it applies on |
| `quarry.GeneratedDefault(column, opts...)` | `fn(ctx)` of the `quarry.DefaultFunc` `Bind` is given (`WithDefaultFunc(column, fn)`), for each row a create fills or a replace resets, such as a value derived from the request's context, the write's instant (`quarry.WriteTime`) or a dependency; checked when the write runs | No `default` |
| `quarry.DatabaseDefault(column)` | The database's default on create, read back with the row | No member: the resource never writes the column |

### Defaults on create or replace

`quarry.DefaultOn(ops...)` scopes a `Default` or a `GeneratedDefault` to the writes it lists, as a document member's `default_on` tag scopes its default:

- `core.WriteCreate` fills the column where a create leaves its member out (a create body, a batch's row, `ServerCreateMap` and an upsert's insert).
- `core.WriteReplace` resets the column to it where a replace body leaves its member out.

Without `DefaultOn` a default applies on both. A replace that leaves out a member whose default applies on create alone resets it to NULL, or, where its field holds no NULL, refuses it (E2090) and its section marks it `required`:

```go
quarry.Default("status", "open", quarry.DefaultOn(core.WriteCreate)) // a replace restates it
quarry.GeneratedDefault("batch", quarry.DefaultOn(core.WriteReplace))  // a create leaves it NULL
```

A patch writes no row whole, so it leaves no column out for a default to fill: a patch that clears a defaulted column stores NULL, and `Define` refuses `core.WritePatch`. It refuses too a `DefaultOn` that lists no write, and a second one on a default.

For a column declared `core.SQLJSON` or `core.SQLJSONB`, `Define` checks a constant default with the same member spelling rules as the row scanner. For example, a `map[int]string` accepts `{"1":"one"}` and refuses `{"01":"one"}`. The schema publishes the literal document, so its keys must already be canonical.

### Reading the write's time

`quarry.WriteTime(ctx)` is the instant the write `ctx` belongs to read the resource clock at, and true; false for a context no write gave, such as a `DefaultFunc` an application calls itself.

A write reads the clock once and gives every `DefaultFunc` and `KeyGenerator` call it makes that instant, unrounded:

- A create's rows, a batch's every row and an upsert's inserted rows are stamped `CreatedAt` and `UpdatedAt` with it (unless the call stamps `UpdatedAt` itself).
- A replace stamps `UpdatedAt` with it, or a step past the row's stamp where that is later ([update stamps](lifecycle-columns.md#update-stamps)).

A default that stamps "now" reads it rather than a clock of its own, so a created row's `submitted_at` and `created_at` agree on every provider, at whatever precision the columns store:

```go
samples, err := quarry.MustDefine[Sample]("samples", quarry.CreatedAt("created_at"), quarry.GeneratedDefault("submitted_at")).
	Bind(provider, quarry.WithClock(clock.Now), quarry.WithDefaultFunc("submitted_at", quarrybind.WriteTime))
```

`quarrybind.WriteTime` is that default. One computed from the instant, such as a due date a week on, calls `quarry.WriteTime(ctx)` itself.

### Which columns take a default

- `Default` and `GeneratedDefault` take a field a writability word writes that is not required on a write the default applies on: a field `required:"create"` takes a default on replace alone (`DefaultOn(core.WriteReplace)`), and its create bodies always name it.
- `DatabaseDefault` takes a column the resource never writes: a field with no writability word that is not the key (see `DatabaseKeys`), tenant, soft-delete, a lifecycle or a computed column.
- A database default on a column the resource writes is never consulted, since quarry always sends that column, so every provider stores the same row.
- A column has one default; a second is refused, naming both options.

The column of a `DatabaseDefault` needs a default in the schema: `Provider.Check`, or the resource's first request, refuses one the database does not fill, with a `*quarryerr.DeclarationError` naming the table and the column ([the catalog check](../operations/catalog-check.md)), since an insert would store NULL in it or fail on its `NOT NULL`. A default of the column or of a domain it is, an identity and a generated column count, on every provider:

```
quarry: drafts: declares DatabaseDefault("state"), which table drafts does not hold: column state has no default, identity or generation expression
```

Add the column's `DEFAULT` in a migration.

## Unique constraints

`quarry.Unique(name, columns...)` declares a unique constraint the table holds, which the application's migrations create: quarry creates no constraint. Name it as the migration names its index, since a write that violates it is named by the declaration, and the catalog check holds the two to agreement.

`Define` refuses:

- A name that is no SQL identifier or that two declarations share.
- A declaration of no column.
- A column named twice.
- A column that is not one of T's or is computed (`ReadExpr`).
- A column of no scalar value (an array, a document), whose values the providers compare differently.
- The key's columns, which the key holds unique already.
- Two declarations of the same columns in any order.

### Unique documents and intervals

An index the migrations put over a document or array column refuses what its database finds equal, as one over an interval does, and the databases differ on two kinds of value:

- **A document**: declare the column `jsonb`, which PostgreSQL and CockroachDB compare by value, as SQLite compares the [one text quarry stores](../reference/sqlite.md#stored-documents-and-arrays) ([`UniqueDocuments_RefuseEqualValues`](../../internal/corpus/documents/document_unique.go)).
  - PostgreSQL puts no unique index over `json`.
  - Both compare a `text` column by its text, and one document has several there: a value written whole is stored as `encoding/json` writes it (`{"a":2,"b":1}`), what a merge or member write leaves as `jsonb` writes it (`{"a": 2, "b": 1}`), and either keeps a number's scale (`1.0` beside `1`).
  - A `UNIQUE` `text` column can therefore hold one document twice.
- **An interval**, alone or in an array: `P1M` and `P30D` are equal to every filter ([interval equality](../reference/value-types.md#interval-equality)) and to PostgreSQL's unique index, which refuses the second. SQLite's and CockroachDB's indexes compare the units stored, and take both ([`UniqueIntervals_CompareAsStored`](../../internal/corpus/documents/document_unique.go)).

### NULLs in a unique constraint

Two rows that hold NULL in one of a unique constraint's columns may hold the same values in the others: NULLs are distinct, on every provider. PostgreSQL's `UNIQUE NULLS NOT DISTINCT` holds them equal instead, as any other value:

```sql
CONSTRAINT devices_serial_key UNIQUE NULLS NOT DISTINCT (tenant_id, serial)
```

- Declare it as any other (`quarry.Unique`, or `quarry.LiveUnique` for a partial index). quarry reads from the catalog that its NULLs conflict.
- An upsert on it (`OnConflict`) skips or merges a row holding NULL whose values a stored row holds, and two such rows of one batch are E2097 ([`Create_OnConflictOnNullsThatConflict`](../../internal/corpus/writes/upsert_nulls.go)).
- A provider that [reads no constraint](../operations/catalog-check.md#skipping-the-catalog-check) takes NULLs as distinct. The database still refuses the second row, so such an upsert is an `ErrConflict`.

### Unique among live rows

`quarry.LiveUnique(name, columns...)` declares a unique constraint that holds among the live rows alone, the usual shape on a soft-deleting table: a deleted row's values are free for another row to take. The table holds it as a unique index partial on the deleted column being NULL, such as `CREATE UNIQUE INDEX devices_serial_key ON devices (tenant_id, serial) WHERE deleted_at IS NULL`.

More on a `LiveUnique`:

- `Define` refuses it on a resource without a `DeletedColumn`, whose every row is live, and refuses what it refuses of `Unique`.
- A create or an update may take a deleted row's values, a delete frees a row's, and a restore of a row whose values a live row took since fails with `quarry.ErrConflict` naming the constraint, on every provider.
- An upsert on it (`OnConflict`) conflicts with live rows alone, so `Revive`, which no deleted row could need, is refused (`ErrUnsupported`). The providers name the index's predicate in the `ON CONFLICT` target, which PostgreSQL and SQLite need to infer a partial index.
- A foreign key cannot reference a partial index, so no relation's `References` names one.
- The schema document marks it `"live": true` among `unique`.

The catalog check takes a `LiveUnique` only where a unique index of its name and columns is partial on exactly the deleted column being NULL. The predicate is as the database renders it or, on SQLite, as the migration wrote it: bare or quoted, in parentheses or not, `IS NULL` or SQLite's `ISNULL`.

It refuses one whose index holds over every row, or is partial on another column, and a plain `Unique` whose index is partial, saying which option the index needs; a partial index of any other predicate holds no constraint.

### What a conflict returns

A write that a unique constraint or the key refuses fails with `quarry.ErrConflict`, and nothing is written. `errors.As` finds a `*quarryerr.ConstraintError` under the `*quarryerr.StatementError` that names the stage:

- `Constraint` and `Columns` are the declared constraint's on every provider, found by the database's name for the index it violated or, where the database reports columns and no name (SQLite), by its columns;
- `Key` is set, with the key's columns and no name, for the key; a PostgreSQL or CockroachDB provider opened with `SkipCatalogCheck` cannot tell the key, and names the database's constraint instead;
- `Members` are the JSON names of the members whose values the write's body gave those columns, in the constraint's order: none for a column the server fills, such as the tenant or a `server` field, and none where the write has no body, such as a restore;
- `Index` is the row of a create's batch whose values another row holds, and `-1` for an update. Where one statement wrote several rows, which the database does not tell apart, quarry reads the constraint's columns of the rows stored under the create's values once the insert is rolled back, and `Index` stays `-1` where that read fails or finds no holder left;
- `Err` is the driver's error.

`exchange.Coded` answers it E2093, 409, with `details.key` or `details.constraint`, `details.members`, and `index`; one member is named by `path` and `details.field` too.

```go
_, err := gadgets.Update(ctx, patch, quarry.ByID("g2"), scope)
conflict, ok := errors.AsType[*quarryerr.ConstraintError](err)
if ok && errors.Is(err, quarry.ErrConflict) {
	// conflict.Constraint == "gadgets_sku_key", conflict.Columns == []string{"sku"},
	// conflict.Members == []string{"sku"}
}
```

A foreign key or a check constraint the database enforces is a `*quarryerr.ConstraintError` too, of kind `quarryerr.ConstraintReference` or `quarryerr.ConstraintCheck`, naming what the database reports ([references](relations.md#references)), and is no `ErrConflict`. A unique index no declaration names is a conflict named as the database names it, with its members and no row of a batch of several.

A constraint is checked row by row as each row is written, as SQLite, PostgreSQL and CockroachDB check one that is not deferred. An update that moves a unique value to a row another target holds until its own turn is refused, so a shift of every row's rank by one fails at its first row.

`Provider.Check`, or the resource's first request, refuses a declaration no unique index of the table holds, with a `*quarryerr.DeclarationError` ([the catalog check](../operations/catalog-check.md)), so a migration and a declaration that disagree fail startup.

A declared constraint is a create's conflict target (`quarry.OnConflict`, [resolving conflicts](creates.md#resolving-conflicts)), and the schema document lists each as `unique`, by name with the fields that hold its values, so a client names one that exists. `Table.UniqueConstraints` and `Declaration.UniqueConstraints` return the same to the server, with the columns, the tenant's included. On a tenant-scoped resource only a constraint that holds the tenant column can be one (E2103).

## Write limits

`quarry.Limits` bound a multi-row write: a create batch, an update by a filter or by keys, and an update batch.

`MaxRows` is the most rows it reaches:

- An update batch of more rows, a key target naming more keys, or a filter matching more rows fails with `quarry.ErrTooManyRows` and writes nothing.
- A create batch of more rows is E2096, which matches `ErrTooManyRows` ([creates](creates.md)).
- A filter's reads stop one row past the bound (`LIMIT MaxRows+1`), so the refusal costs at most that many rows. `Resource.Groups` writes such a target in groups of `MaxRows`, not atomically ([targets past the bound](updates.md#targets-past-the-bound)).

`MaxParameters` is the most parameters one statement of a create or an update batch binds, which chunks it.

`MaxPairs` is the most junction rows one write's relation membership changes name: a create batch's relation members, counted over its rows and relations, and an update's rows times the keys its patch's relation operations name, summed over the operations.

- A create batch or a key target past it is E2098, matching `ErrTooManyRows`, before any statement runs, with:
  - The pairs it names (`details.count`).
  - The limit (`details.limit`).
  - The relation whose changes take the running sum past it, in the patch's or the body's order (`details.field`).
  - For a create, the row whose members pass it (`index`).
- A filter target holds at most `MaxPairs` over its patch's keys rows, a tighter bound than `MaxRows` when it is fewer (`quarryplan.UpdatePlan.MaxRows`): its reads stop a row past it and a filter that matches more is E2098 before anything is written.
- A patch whose keys alone pass `MaxPairs` is refused for any target.
- A replace's removal of the members it leaves out is not counted: the pairs stored bound it, not the request.
- The default, `quarry.DefaultMaxPairs` (10,000), is ten owners at `patch.DefaultMaxRelationValues` (1,000) keys each, or every row of a `DefaultMaxRows` batch at 20, where the two factors alone would admit 500,000 junction rows per operation.

Setting the limits:

- `quarry.WriteLimits(l)` sets the resource's limits; a call's `quarry.WithLimits(l)` overrides them limit by limit.
- A limit neither sets takes its default: `quarry.DefaultMaxRows` (500) rows, `quarry.DefaultMaxPairs` (10,000) pairs, and the dialect's parameter budget (SQLite `999`, PostgreSQL and CockroachDB `65535`).
- A negative limit is refused, by `Define` or by the call.
- The schema document states the resource's `MaxRows` as `write.max_rows` and its `MaxPairs` as `write.max_pairs`, which a client holds a batch to before it sends.
