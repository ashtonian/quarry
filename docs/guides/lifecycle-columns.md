# Lifecycle and role columns

The columns quarry writes for a resource by itself (creation and update stamps, the version, the soft-delete marker), and how a layer built on a resource reads which column plays each role.

## Lifecycle columns

Quarry writes the lifecycle columns a resource declares, and no request or write option does:

| Option | Field type | Create | Update |
|---|---|---|---|
| `quarry.CreatedAt(column)` | timestamp | The resource clock's time | Never changed |
| `quarry.UpdatedAt(column)` | timestamp | The resource clock's time | Stamped on every row an update, batch row, replace, soft delete or restore writes, its columns or its memberships ([membership writes](updates.md#membership-writes)), at the later of the resource clock's time, read once for the whole write, and one step past the stamp the row holds ([update stamps](#update-stamps)) |
| `quarry.VersionColumn(column)` | integer, never NULL | 1 | One more on every row an update, batch row or replace writes, its columns or its memberships ([membership writes](updates.md#membership-writes)); once for a write that does both ([version columns](write-concurrency.md#version-columns)) |

A call's `Stamp` or `StampSQL` of the `UpdatedAt` column stamps that call's rows instead (`StampSQL("updated_at", "now()")`: the database's clock).

A timestamp field is a `time.Time`, or a pointer to or nullable wrapper of one; a version field is an integer type that holds no NULL (`int64`, not `*int64`). The resource clock is `Bind`'s `quarry.WithClock(fn)`, `time.Now().UTC` by default, so each binding of a definition can have its own.

An update batch writes them as an update does, and a row a `SkipUnchanged` update leaves unchanged keeps its stamp, which says it did not change.

`Define` refuses a lifecycle column:

- That is not a column of T.
- That is the key, tenant, soft-delete or a computed column.
- That two lifecycle options name.
- Whose field has the wrong type, or whose field a writability word writes.

A call's `Stamp`, `StampSQL` or `Increment` of a lifecycle column other than `UpdatedAt`'s stamp, or of the soft-delete column, is refused before anything runs, as one of the key or tenant is ([update rows](updates.md)): `quarry: gadgets: increment: writes the UpdatedAt column "updated_at", which quarry writes`.

A counter column the application keeps without `VersionColumn` is an ordinary column: it moves only when a call increments it (`quarry.Increment("hits")`).

### Update stamps

A row's `UpdatedAt` stamp strictly increases with each write of it, whatever order the writers read their clocks in. So a validator built from it (an ETag over the key and the stamp, `If-Unmodified-Since`) never repeats for two states of the row, and a reader that syncs by `updated_at > last seen` never loses a write stamped below its cursor.

Each write of a row stamps `max(now, stored + step)`, `now` for a row that holds no stamp:

- `now` is the resource clock's reading (`quarry.WithClock`), bound as a parameter, so one injected clock still stamps and filters and tests stay deterministic. The order comes from the stored stamp under the row's lock, not from whose clock is read.
- `step` is a microsecond on every provider, so the four store the same rows, and the column's resolution where it is coarser.
  - The catalog check (`Provider.Check`, or a resource's first request) reads a `TIMESTAMPTZ(3)` column's, through any domain over it, and that column steps by a millisecond, since the database rounds a microsecond step back to the stamp the row holds.
  - A statement built before the check has read the catalog steps by a microsecond.
- Each database evaluates it on the row the write holds: PostgreSQL and CockroachDB as `GREATEST($n, "updated_at" + INTERVAL '1 microseconds')`, which an `UPDATE` that waited for the row's lock evaluates on the version it then locks; SQLite through `quarry_stamp($n, "updated_at", 1)`, which `quarrysql` registers, under its write lock. `quarryplan.Update`'s statement shows the expression.
- A batch steps each row from its own stored stamp. A create stamps the clock's reading; it has no stored stamp.
- A write that moves a row's memberships and none of its columns stamps it by the same expression, in the update's `touch` statement ([membership writes](updates.md#membership-writes)); one that moves none leaves the stamp.
- The row a write returns carries the stamp written, as `RETURNING` reads it back.
- A call's `Stamp` or `StampSQL` of the column replaces the rule for its call, an earlier stamp than the stored one included, for an import that keeps its source's stamps.

For example:

- With the clock frozen at `t`, a create stamps `t` and three updates `t+1µs`, `t+2µs` and `t+3µs`.
- With the clock behind the stored stamp, the next write stamps the stored stamp plus a microsecond.
- With the clock ahead, the clock's reading.

A stored stamp the SQLite provider cannot read as RFC 3339 text, such as a row another program wrote as `2026-12-01 12:00:00`, fails the write (`quarry_stamp: stored stamp: invalid timestamp, expected RFC 3339`) rather than stamp it out of order.

## Role columns

A definition's declaration and the table of every resource bound from it name the column each scoping and lifecycle role is declared on, as its option named it, and `""` for a role the declaration leaves out; a declared column is a SQL identifier, never empty.

A layer built on a resource, such as one that derives an ETag from the update stamp, reads a row's version, or decides whether deleted rows exist, reads them there rather than being configured with them again, so the two cannot disagree:

| Option | `Declaration` and `Table` method |
|---|---|
| `quarry.TenantColumn(column)` | `TenantColumnName` |
| `quarry.DeletedColumn(column)` | `DeletedColumnName` |
| `quarry.CreatedAt(column)` | `CreatedAtColumnName` |
| `quarry.UpdatedAt(column)` | `UpdatedAtColumnName` |
| `quarry.VersionColumn(column)` | `VersionColumnName` |

Each returns a string `Define` fixed and allocates nothing, so a request path may call it freely. The table is `Declaration.Table`, and a resource's key columns are `Table.PrimaryKeyColumns`, a copy.

```go
updated := devices.Table().UpdatedAtColumnName() // "updated_at"
version := devices.Table().VersionColumnName()   // "": Devices declares no VersionColumn
```
