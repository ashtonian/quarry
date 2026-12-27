# Failure modes

What can fail and when it is found: as a resource is declared, at the catalog check, as a request is served, as a write runs, and when the database fails. Each entry names the error and where it is explained.

## When a resource is declared and bound

| Cause | What refuses it |
|---|---|
| An invalid declaration, a computed column whose expression the provider's dialect refuses included | Construction fails |
| `Global` with `TenantColumn` | `Define` |
| A relation that would make one request bind its tenant to a string or UUID column and an integer one | `NewModel` |
| An enforced belongs-to whose referenced columns are neither the target's key nor a `Unique` it declares | `NewModel` |
| A belongs-to and the has-many over its columns that disagree on whether a foreign key holds them | `NewModel` |
| A resource that declares neither `TenantColumn` nor `Global`, bound on a provider opened to require tenancy (each provider package's `RequireTenancy`) | `ErrTenancyUndeclared`, from `Bind`, `Model.Bind` and `New` |

## When the catalog contradicts a declaration

A schema behind the code fails startup rather than every request ([the catalog check](catalog-check.md)):

| Cause | Error |
|---|---|
| On PostgreSQL or CockroachDB, an enum column declared as none or with other labels | `*quarryerr.EnumMismatchError`, from `Provider.Check` or the resource's first request |
| A key (`PrimaryKey`) the table does not hold unique | `*quarryerr.DeclarationError`, on every SQL provider |
| A declared unique constraint (`Unique`) no unique index of the table holds | `*quarryerr.DeclarationError`, on every SQL provider |
| A has-many's `OnDelete` no foreign key of the related table carries out | `*quarryerr.DeclarationError`, on every SQL provider |
| A belongs-to's reference its table's foreign keys contradict (`Unenforced`) | `*quarryerr.DeclarationError`, on every SQL provider |
| A table the catalog lacks | `ErrTableNotFound` |
| A column a table lacks that the resource's statements name | `ErrColumnNotFound` |

## When a request is served

| Cause | Error |
|---|---|
| A request that fails validation | `quarryerr.Error` with its code and path (patch failures can be joined) |
| Missing tenant scope: no `Scope.Tenant`, and for a list no `Scope.Governance` | `ErrTenantRequired` |
| A tenant on a resource that declares neither `TenantColumn` nor `Global` | `ErrTenantUnbound` before any statement (500 E2122, [tenancy](../guides/tenancy.md)) |
| A tenant a reached tenant column cannot hold | `ErrTenantInvalid` |
| An operation the provider does not support | `ErrUnsupported`, an `*quarryerr.UnsupportedError` naming the provider and the operation, refused before anything runs |

## When a write runs

| Cause | Error |
|---|---|
| A write of a resource declared `UnverifiedKey` | `ErrKeyUnverified` before any statement |
| A write a unique constraint or the key refuses | `ErrConflict`, under a `*quarryerr.ConstraintError` naming the declared constraint ([unique constraints](../guides/write-rules.md#unique-constraints)) |
| A create's `OnConflict` target the resource does not declare | `ErrConflictTarget` ([resolving conflicts](../guides/creates.md#resolving-conflicts)) |
| A create's `OnConflict` target that reaches past the tenant | E2103 ([resolving conflicts](../guides/creates.md#resolving-conflicts)) |
| A create's `OnConflict` target holding a column the server fills | E2104 ([resolving conflicts](../guides/creates.md#resolving-conflicts)) |
| A create's `OnConflict` target a `DEFERRABLE` constraint holds, or no constraint is over exactly | E2131 ([refused conflict targets](../guides/creates.md#refused-conflict-targets)) |
| A hard delete a has-many's related rows restrict | `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintReference` ([deletes](../guides/deletes.md#deletes)) |
| A write naming a row a belongs-to's target lacks, or another tenant's | The same error, on every provider ([references](../guides/relations.md#references)) |
| A hard delete of a row a belongs-to names | The same error, on every provider ([references](../guides/relations.md#references)) |

## When the database fails

| Cause | Error |
|---|---|
| A statement the database fails | `*quarryerr.StatementError` naming the table and the statement |
| A `COMMIT` whose outcome is unknown | `ErrCommitUnknown`: an update's may have been applied; a one-snapshot list's wrote nothing |
| A statement that ends its whole transaction, on SQLite | `ErrTransactionRolledBack`, from it, every later request in the transaction and its `Commit`: nothing was kept |
