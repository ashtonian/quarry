# Delete and restore rows

How a resource deletes rows and restores the ones it soft-deleted: `Delete` and `Restore`, the rows each targets, what happens to related rows, and the statements each runs.

## Deletes

A delete serves `DELETE` on an item or on a collection's keys. `Delete` removes the rows a target names under the server's scope: by key (`ByID`, `ByIDs`, `ByKey`, `ByKeys`) or by filter (`ByFilter`), as an update's target names them.

```go
res, err := devices.Delete(ctx, quarry.ByIDs("d1", "d2"), quarry.Scope{Tenant: tenantID})
if err != nil {
	/* ErrTooManyRows is a filter matching more than MaxRows; a *ConstraintError of kind
	   ConstraintReference a has-many row that restricts it. Nothing was kept, unless ErrCommitUnknown */
}
// res.Deleted: the rows deleted. res.Missing: the keys the scope reaches no row of.
// res.RelationRows: the pairs a hard delete removed.
```

### Soft and hard

- **Soft.** On a resource that declares `DeletedColumn`, a delete is an update:
  - It stamps the deleted column with the resource clock's instant, read once for the call, and `UpdatedAt` with the later of that instant and a step past the row's stamp ([update stamps](lifecycle-columns.md#update-stamps)), and counts the version.
  - A call's `Stamp` of `UpdatedAt`'s column replaces the clock's time for it, and `Stamp` or `StampSQL` of another column writes that column too.
  - The row keeps its memberships and the rows that reference it, so a restore brings it back whole.
  - `Deleted` holds the rows as the delete left them.
- **Hard.** `quarry.Hard()`, or a resource without a deleted column, removes the rows. `Deleted` holds them as they stood. A hard delete writes no column, so a `Stamp` or `StampSQL` is refused.
- **Purge.** A hard delete under `Scope.IncludeDeleted` reaches the target's soft-deleted rows as well as its live ones.

A delete is held to the scope a list in the same scope reads: the tenant, live rows and `Scope.Policy`. A soft delete therefore finds a row deleted already missing, and `Scope.IncludeDeleted` on a soft delete is `quarry.ErrWriteScope`, as is `Scope.Governance` on any delete. A tenant-scoped resource needs `Scope.Tenant` (`ErrTenantRequired`).

### Targets and missing keys

- A key target's keys the scope reaches no row of are `Missing`, each once, as the call named it: another tenant's, one the policy refuses, one a soft delete finds deleted, or none. The rest are deleted.
- `quarry.RequireAll()` refuses a delete with a missing key: `quarry.ErrNotFound`, naming the caller's index of the first, and nothing is deleted. A soft delete is judged as an update is ([missing keys](updates.md#missing-keys)), and a hard delete judges the rows it deleted before it commits.
- `quarry.ExpectVersion(version)` and `quarry.Expect(column, value)` delete the row of one key only while it holds what the caller read. A row that holds something else is E2094, and nothing is deleted; a key the scope reaches no row of is `Missing`, or `ErrNotFound` under `RequireAll`, as without them ([expected values](write-concurrency.md#expected-values)).
- A target naming more keys than `MaxRows` (`WriteLimits`, or the call's `WithLimits`) is `ErrTooManyRows` before anything runs. A `ByFilter` target that matches more rows than `MaxRows` is `ErrTooManyRows` too, and nothing is deleted: a hard delete counts the target under its lock to one row past the bound before it deletes, and a soft delete counts it as an update does.
- The zero `Target` is `quarry.ErrNoTarget`, and a filter another resource parsed `quarry.ErrForeign`.

### Deletes past the bound

A filter that matches more rows than `MaxRows` is `ErrTooManyRows`, and nothing is deleted. `Resource.Groups` deletes such a target a group at a time, each group in a transaction of its own:

```go
for group, err := range devices.Groups().Delete(ctx, quarry.ByFilter(f), scope) {
	if err != nil {
		return err // the groups before are deleted
	}
	// group.Deleted: this group's rows. group.Last: where a walk that stops here goes on (After).
}
```

It is not atomic: a failure leaves the groups before it deleted. It takes `Hard()` and the other delete options, and its order, its limits and how to resume it are an update's ([targets past the bound](updates.md#targets-past-the-bound)). `Groups().Restore` brings rows back the same way. It walks the live rows the filter matches as well, each `Unchanged`.

### Pairs and the rows that reference a row

A hard delete removes the pairs of each `Writable` many-to-many first, in the same transaction, then the rows; `RelationRows` counts the pairs. The target may be chosen by those very pairs, by a filter over the relation or a `Scope.Policy` that admits rows by a membership: the rows are decided before the first pair goes, so the rows the target selected are deleted with their pairs and every other row keeps its own. The pairs of a many-to-many that is not `Writable` are the schema's: a pair table's foreign key decides.

A has-many relation declares what a hard delete of its owner does to the related rows, its `OnDelete`:

- **`quarry.Restrict`**, the default: a related row refuses the delete. It fails with a `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintReference`, its `Table` the resource's, under the `*quarryerr.StatementError` of the `delete` stage, and nothing is deleted.
- **`quarry.Cascade`**: the related rows are deleted too, and their own has-many rules apply in turn, to any depth, a self-referencing tree included.
- **`quarry.SetNull`**: the related rows stay, their foreign key columns set to NULL but the tenant column, which a row keeps.
- **`quarry.Orphan`**: the related rows stay as they are, still naming the deleted owner: a relation the schema enforces no foreign key of, such as a history kept after its subject goes.

```go
quarry.Related(owners, "devices", quarry.HasMany(devices, "owner_id", quarry.OnDelete(quarry.Cascade)))
```

- The providers leave each rule to the schema, which the [catalog check](../operations/catalog-check.md) holds to it, the default as a declared rule.
  - `Restrict`, `Cascade` and `SetNull` need a foreign key from the relation's columns to the owner's whose `ON DELETE` carries the rule out (`RESTRICT` or `NO ACTION`, `CASCADE`, `SET NULL`), and which is enforced; `Orphan` needs none that is.
  - A has-many over a table with no such foreign key is therefore refused until it declares `OnDelete(quarry.Orphan)` or the migration adds the key, so a delete does the same on every provider.
  - On PostgreSQL a foreign key is enforced unless it is declared `NOT ENFORCED`: the database then records it and never acts on it, so it carries out no rule. CockroachDB enforces every one.
  - `quarrysql.Open` has every SQLite connection enforce foreign keys (`PRAGMA foreign_keys`), which SQLite leaves off; a database the application opens for `quarrysql.New` sets `_pragma=foreign_keys(1)` itself.
  - A row a cascade reaches loses its `Writable` pairs through the pair table's foreign key.
  - The `quarryerr.ConstraintError` of a refused delete names the foreign key on PostgreSQL and CockroachDB, and nothing on SQLite.
- `OnDelete` is a has-many's alone: a belongs-to's owner is the row holding the foreign key, and a hard delete removes a `Writable` many-to-many's pairs itself.
- `SetNull` needs a foreign key column that holds NULL, the tenant column aside, and a foreign key that clears no other. One that pairs the tenant columns names the columns to clear, `ON DELETE SET NULL (site_id)`, which PostgreSQL has, and SQLite and CockroachDB do not ([keys that hold the tenant](relations.md#keys-that-hold-the-tenant)).
- A belongs-to restricts a hard delete of the row it names on its own, as its foreign key does, unless a has-many over the same columns declares the rule ([references](relations.md#references)).
- A soft delete applies no rule: the row is still there.

### Statements and transaction

A delete runs in one transaction, or under a savepoint of the transaction the resource runs in (`Resource.In`), which a failed delete leaves usable. An error means nothing it wrote is kept, unless `errors.Is(err, quarry.ErrCommitUnknown)`.

- A soft delete runs as an update ([update rows](updates.md)): it locks a filter's or several keys' rows in key order first (`lock`). Then one `UPDATE … RETURNING` writes the rows that statement locked (`owner`).
- A hard delete of a filter target or of rows with pairs reads the target's keys first (`lock`), and so does one of several keys on PostgreSQL and CockroachDB, where the statement locks the rows in key order (`SELECT <key columns> … ORDER BY … FOR UPDATE`). So two deletes over overlapping rows lock them in one order, and a filter is counted before anything is deleted. SQLite's write transaction already holds every other writer off, so there it locks nothing.
  - `lock` decides the delete's rows. What follows reaches the rows it returned and no other ([locked targets](updates.md#locked-targets)), and does not test the filter or the policy again.
  - A resource with computed columns then has the rows read whole (`reread`), so that `Deleted` holds a column computed over the pairs as it stood.
  - One `DELETE` per `Writable` many-to-many removes the rows' pairs (`relations`), and one `DELETE … RETURNING` removes the rows that hold no pair (`delete`).
  - A write that does not lock the row, from the relation's other side without a foreign key, may pair one of the rows in between. The delete then runs `relations` and `delete` again for the rows left.
  - A row the database itself keeps, as a trigger or a row security policy may, fails a delete that removed pairs, and nothing is deleted. A delete that removed none names the row's key in `Missing`.
  - A row that comes to match the target after `lock` ran is not the delete's: the owner row stays the lock unit of its memberships ([locking reads](write-concurrency.md#locking-reads)).
  - No row from `lock` deletes nothing.

### Building a delete's statements

`quarryplan.Delete(res.Table(), target, scope, opts...)` composes the delete as `Delete` does and returns its `*quarryplan.DeletePlan` for an application that runs the statements itself, in one transaction:

- A soft delete is `Soft`, the `*quarryplan.UpdatePlan` it runs.
- A hard delete is `Lock`, when set, which returns the key columns of the rows it locked; then `Reread(locked)` when it is not nil, `Pairs(locked)` in order and `Owner(locked)`, `locked` the keys `Lock` returned, or nil without `Lock`. They reach those rows alone, and are nil when `Lock` returned no row: nothing is deleted. A row of `locked` still there after `Owner` was paired by another transaction since: run `Pairs` and `Owner` again for it, or roll back. When `MaxRows` is set, the application refuses the delete (`ErrTooManyRows`) and rolls back when `Lock` returns more than `MaxRows` rows.

`quarryplan.Delete` refuses `quarry.RequireAll()` (`quarry.ErrUnsupported`): whether a key selected no row is known only once the statements have run. Compare the rows they return with the keys you named, and roll back when one is missing.

`Describe` lists the stages under `OperationDelete`. On CockroachDB `quarryplan.Delete` refuses a resource no catalog read has found yet (`ErrCatalogUnchecked`).

### Observing a delete

A delete's stages run under `quarry.OperationDelete`: a soft delete's are its update's (`current` or `lock`, then `owner`), and a hard delete's `lock`, `reread`, `relations` for each relation's pairs and `delete`, each with its `*quarryerr.StatementError` name ([observe stages](../operations/observability.md)).

## Restores

`Restore(ctx, target, scope, opts...)` brings a soft-deleted row back: the update that clears the deleted column, stamps `UpdatedAt` past the row's stamp ([update stamps](lifecycle-columns.md#update-stamps)) and counts the version, under the call's `UpdateOption`s (`Stamp`, `Increment`, `WithLimits`, `Expect`).

```go
res, err := devices.Restore(ctx, quarry.ByID(id), quarry.Scope{Tenant: tenantID})
// res.Changed: the rows restored. res.Unchanged: target rows that were live already.
```

- It reaches the target's rows deleted or not, as `Scope.IncludeDeleted` would, and is held to the rest of the scope: the tenant and `Scope.Policy`, which judges each row as it stands. The rows its relations reach stay live rows.
- A live target row is `Unchanged` and keeps its stamps and version, as under `SkipUnchanged`. A key the scope reaches no row of is in neither list, and `quarry.RequireAll()` refuses the restore for it ([missing keys](updates.md#missing-keys)).
- A `ByFilter` target that matches more rows than `MaxRows` is `ErrTooManyRows`, and nothing is restored ([a group at a time](#deletes-past-the-bound)). The zero `Target` is `ErrNoTarget`, and `Scope.Governance` `ErrWriteScope`.
- A resource without a deleted column refuses it (`quarry.ErrUnsupported`) and serves no restore route: its `Operations` list `restore` only with a `DeletedColumn`.
- It runs in one transaction, or under a savepoint of the one the resource runs in, as an update under `SkipUnchanged`: `current` reads the target's rows under their lock, and `owner` writes those it restores. Its stages run under `quarry.OperationRestore`, and it needs no executor operation of its own.

`quarryplan.Restore(res.Table(), target, scope, opts...)` composes the restore as `Restore` does and returns the `*quarryplan.UpdatePlan` it runs, for an application that runs the statements itself ([building an update](updates.md)): `Current`, then `Owner`, in one transaction. `Describe` lists its stages under `OperationRestore`. On CockroachDB it refuses a resource no catalog read has found yet (`ErrCatalogUnchecked`). Its other refusals are `Restore`'s.
