# Update rows

How to apply a validated patch to rows: what `Update` returns, its targets and options, the columns it stamps, membership writes, skipping unchanged rows and judging rows before they are written. The statements behind an update come last, for an application that runs them itself.

`Resource.Update(ctx, parsed, target, scope, opts...)` applies a validated patch on the resource's provider; `quarryplan.Update(res.Table(), parsed, target, scope, opts...)` returns the statements it runs, in the provider's dialect. The WHERE carries the target (`ByID`, `ByIDs`, `ByKey`, `ByKeys` or `ByFilter`), the tenant floor (`Scope.Tenant`, required on a tenant-scoped resource: `ErrTenantRequired`; normalized once to the [tenant key](relations.md#tenant-key), `ErrTenantInvalid` when a tenant column the resource reaches cannot hold it), live rows only, and `Scope.Policy`. Its placeholders continue after the SET clause's.

```go
res, err := products.Update(ctx, parsed, quarry.ByID(id),
	quarry.Scope{Tenant: tenantID, Policy: policy},
	quarry.StampSQL("updated_at", "CURRENT_TIMESTAMP"))
if err != nil {
	/* ErrNoTarget, ErrKeyInvalid, ErrWriteScope, ErrTenantRequired, ErrTenantUnbound, ErrTenantInvalid or a patch error,
	   built before any statement; or a *StatementError, the database's: the row and membership
	   changes are rolled back together */
}
if len(res.Missing) > 0 { /* not found */ }
// res.Changed: the rows the update wrote, their columns or their memberships.
// res.Unchanged: the rows it left. res.RelationRows: the junction rows it
// deleted and inserted.
```

## What Update returns

`products.Update(ctx, patch, target, scope, opts...)` runs the update on the resource's provider and returns a `quarry.UpdateResult`:

- `Changed` holds the target rows the update wrote: their columns, or their memberships ([membership writes](#membership-writes)).
- `Unchanged` holds the rows it left: every row of an empty patch, every row of a relation-only patch whose memberships it moved none of, and under `SkipUnchanged` the rows the patch already described.
- `Missing` holds the target's keys that named no row the update reaches, in the target's order: no row, or one outside the tenant, the live rows or the policy. A filter target names no key, so it has none.
- `RelationRows` counts the junction rows the relation statements deleted and inserted.
- `Indexes` ties an `UpdateBatch`'s rows to its requests. A batch returns its rows in key order, whatever order the call gave, so `res.Indexes.Changed[i]` is the position in the call's `[]RowUpdate` of the request that named `res.Changed[i]`, and `res.Indexes.Unchanged[i]` that of `res.Unchanged[i]`. It is nil for every other update, which has one target.

How it runs:

- Every update runs in one transaction — a savepoint inside the resource's, under `In` ([transactions](transactions.md)) — so its rows and memberships change together.
- An error means nothing was written, unless it is `quarry.ErrCommitUnknown`: a COMMIT sent and never answered, or on PostgreSQL and CockroachDB a returned row that could not be read, either of which may have been applied ([server errors](../operations/server-errors.md)).
- `Conflict` runs after `Current`, in `Owner`'s batch, before it: a conflicting update's write is rolled back with the rest, and the update returns the conflict's error whatever `Owner` did.
- A replace or add writes one junction row per matched owner and value: a `ByFilter` update over many rows writes as many pairs as its rows times the patch's values, so bound the target.

## Targets and update options

| Option / target | Effect |
|---|---|
| `ByID(id)`, `ByIDs(ids...)`, `ByKey(k)`, `ByKeys(ks...)`, `ByFilter(f)` | The rows to change; a zero target is `ErrNoTarget` rather than every row, and a key the key columns cannot hold is `ErrKeyInvalid`, refused as the key before any statement binds it ([keys](keys.md)) |
| `Stamp(column, at)` | Set `column` to `at` on every row the update writes; `at` must be non-zero. Stamps of several columns compose, and a later stamp of a column replaces an earlier one |
| `StampSQL(column, expr)` | `Stamp` with the trusted SQL `expr` — the database clock, such as `NOW()` |
| `Increment(column)` | Set the integer `column` to one more than it holds on every row the update writes — a counter the server moves; `RETURNING` reports the moved value. Repeat for each counter; composes with the stamps. A lifecycle column is refused |
| `WithLimits(l)` | Bound the call's rows, over the resource's `WriteLimits` limit by limit: a target naming more keys than `l.MaxRows`, or a filter matching more rows, fails with `ErrTooManyRows` and writes nothing, as does a patch whose relation operations name more junction rows over the target than `l.MaxPairs` (E2098) ([write limits](write-rules.md#write-limits)) |
| `SkipUnchanged()` | Update only the target rows the patch's columns change, so a row the patch leaves as it is keeps its stamp and counters and `RETURNING` omits it; `plan.Current` reads every target row. See [Skipping unchanged rows](#skipping-unchanged-rows) |
| `ExpectVersion(version)`, `Expect(column, value)` | Update the row of one key only while it holds the version, or the value, the caller read; one that holds another is E2094 and nothing is written ([expected values](write-concurrency.md#expected-values)) |
| `RequireAll()` | Refuse a target of keys when the scope reaches no row of one, such as another tenant's: `ErrNotFound`, naming the caller's index of the first, and nothing is written. Without it the rest are written. A filter names no key, so it is never refused. The builds refuse the option. See [Missing keys](#missing-keys) |
| `Judge(fn)` | Call `fn` with every target row, as it stands and as the patch leaves it, under the row locks and before anything is written; its error stops the update and is returned as it is. `fn` must not use the resource's provider. The builds refuse it. See [Judging rows](#judging-rows) |
| `Scope.Governance`, `Scope.IncludeDeleted` | Refused with `ErrWriteScope`: an update reaches only its own tenant's live rows |

More on two of those rows:

- The targets: `ByID` and `ByIDs` name a one-column key's values; `ByKey` and `ByKeys` name `quarry.Key`s, a value per key column, and a key of another length is `ErrKeyInvalid` naming both.
- `Stamp(column, at)`: a stamp of the resource's `UpdatedAt` column replaces its [update stamp](lifecycle-columns.md#update-stamps) for the call, an earlier time than the row's stamp included.

The options are typed by the writes they apply to: `Stamp`, `StampSQL` and `WithLimits` are `WriteOption`s, which every write takes, and `Increment` and `SkipUnchanged` are `UpdateOption`s, which `Update`, `UpdateBatch`, `quarryplan.Update` and `quarryplan.UpdateBatch` take; `RequireAll` is a `TargetOption`, which `Update`, `Restore` and `Delete` take; an `Expectation` (`Expect`, `ExpectVersion`) is an `UpdateOption` and a `DeleteOption`; a `CreateOption` or `DeleteOption` configures only its own verb. The compiler refuses an option a call does not take.

### Missing keys

A key the scope reaches no row of, since no row has it, another tenant's does or the policy hides it, is in neither `Changed` nor `Unchanged`, and the update writes the rest. `quarry.RequireAll()` refuses the update instead:

```go
res, err := products.Update(ctx, parsed, quarry.ByIDs("p1", "p2"), scope, quarry.RequireAll())
if errors.Is(err, quarry.ErrNotFound) { /* one of the two is missing, and neither was written */ }
```

- An update of one key sends nothing more: a missing key's update writes nothing, so its own statement tells.
- An update of several keys judges the keys its first statement locked, before it writes and before `Judge` runs. On SQLite, which otherwise locks nothing there, that is one more read of the keys (`lock`).
- `UpdateBatch` and `Replace` need no option: a batch of a missing key is `ErrUpdateBatchTargets`, and a replace of one `ErrNotFound`.

### Targets past the bound

`Resource.Groups` writes a filter's rows a bounded group at a time, for a target with no ceiling to put in `WriteLimits`:

```go
var last quarry.Key // nil starts at the first row
for group, err := range products.Groups().After(last).Update(ctx, parsed, quarry.ByFilter(f), scope) {
	if err != nil {
		return err // the groups before are written: start again after last
	}
	last = group.Last
	// group.Changed, group.Unchanged: this group's rows, as Update returns them.
}
```

**It is not atomic.** Each group is a write in a transaction of its own, so a failure leaves the groups before it written, and a reader sees some written and others not. A write that must be whole stays one `Update` under a `MaxRows` that holds it. In a caller's transaction ([`In`](transactions.md)) each group runs under a savepoint, and all of them are kept or lost with the transaction.

- **Its order.** The walk goes through the rows by key. A group is the next `MaxRows` rows (`WithLimits`), or fewer where `MaxPairs` bounds a patch of memberships, and the next starts after its last key. An update that leaves its rows matching therefore writes each once and ends.
- **What a group writes.** Its keys are read first (`page`, under `quarry.OperationList`, on the writer), then written under the filter, the tenant and the policy again. A row that stopped matching in between is left, so a group can be reported with fewer rows than it read, or none. A row that starts to match behind the walk is not visited.
- **What applies to each group.** The scope and the options, as to one write. `Judge` is handed each group's rows, and the clock is read again for each. `RequireAll` refuses nothing, since a filter names no key.
- **What is refused.** A target of keys, an expected value, and whatever one write of the target is refused for but its size, before anything is read.
- **An error** is the range's last value. Leaving the range stops the walk before its next group. A group that fails with `ErrCommitUnknown` may have been written: starting after the last key writes it again.

`Groups` has `Delete` and `Restore` too ([deletes](deletes.md#deletes-past-the-bound)).

## Lifecycle, key and stamp columns

A resource's [lifecycle columns](lifecycle-columns.md#lifecycle-columns) need no option. Every update stamps its `UpdatedAt` column on each row it writes at the later of the resource clock's time (`quarry.WithClock`, given to `Bind`), read once for the whole update, and a step past the stamp the row holds ([update stamps](lifecycle-columns.md#update-stamps)).

- A call's stamp or increment of a lifecycle column quarry writes itself is refused before any statement runs, naming the column and the option that declared it: `CreatedAt`, and `UpdatedAt` for an increment (`quarry: gadgets: increment: writes the UpdatedAt column "updated_at", which quarry writes`).
- So is a stamp or increment of the soft-delete column.
- A counter column, such as a version an application keeps, is data: it moves only when a call increments it (`Increment("version")`).
- The key and tenant are refused as below.

A patch never writes the key or the tenant column.

- `New` refuses a request or server patch path over either, naming the path and the column. The update's WHERE holds the scope's tenant and the row's key, so the write would move the row out of its tenant or away from every relation correlated on its key, and a tenant transfer is not a patch.
- `quarryplan.Update` and `quarryplan.UpdateBatch` refuse a stamp or increment that names one (`cannot change identity column`).
- The soft-delete column is quarry's: `Define` refuses a writability word on its field, and a call's stamp of it is refused.
- An update reaches only live rows, so restoring one is the server's own statement.

Stamps and increments follow these rules:

- Each column is stamped once: a later `Stamp` or `StampSQL` of a column replaces an earlier one, in its place.
- Each stamp column and each increment column must be one of the resource's columns, an increment column an integer one, none a [computed column](response-fields.md#computed-columns) (`quarry.ReadExpr`), which the table does not hold.
- No column may be both stamped and incremented or incremented twice.
- A patch's own write to a stamped or incremented column — a request's or the server's — is dropped: the server's value wins, and a patch writing only those columns writes nothing.

`Dialect` is a dialect both the filter and patch compilers speak; the ones `filtersql.Postgres`, `filtersql.Cockroach` and `filtersql.SQLite` return are.

## Membership writes

A membership is part of the row a read answers (an include, a relation filter, a computed column over the pairs), so a patch that adds or removes one writes its row, as a patch that writes a column does:

- The row's `UpdatedAt` moves past the stamp it held by the rule a column write follows, the later of the resource clock's time and a step past the held stamp, so a clock at or behind the held stamp still moves it ([update stamps](lifecycle-columns.md#update-stamps)).
- Its `VersionColumn` moves one up.
- The call's `Stamp` and `Increment` columns move.
- Its ETag moves with them.
- It is reported in `Changed`.

A relation operation that moves nothing writes nothing of the row: it stays `Unchanged`, its stamps and counters as they were. Such an operation is adding a membership the row holds, removing one it does not, replacing a relation with the targets it holds, or naming targets the scope may not relate.

Every provider decides it by the same rows:

- The rows whose columns `Owner` wrote are written already, whatever their memberships do.
- A relation's memberships change by one `DELETE` and one `INSERT` over every target, however many there are. The rows they affect say whether one target's memberships moved. Of several targets, some of which `Owner` left unwritten, they return the key of each pair they delete or insert, which says whose did.
  - A pair may spell its row's key as the row does not, under a collation that holds the two equal. Where a returned key is no target's text, the stage `keys` asks the database which target it equals ([how keys compare](keys.md#how-keys-compare)).
- Then one `touch` statement, `plan.Touch(owners)`, writes the rows whose did, in the update's transaction, after the relation statements: `UPDATE … SET <stamps and counters> WHERE <tenant> AND <key> = ANY(<owners>) RETURNING <columns>`. Its `SET` clause is the one `Owner` stamps and counts by (`patch.ComposedPatch.Touch`).
- In a `ByIDs`, `ByKeys` or `ByFilter` target only the rows whose memberships moved are touched; the others stay `Unchanged`.
- A resource that declares no `UpdatedAt` or `VersionColumn`, under a call with no `Stamp` or `Increment`, has nothing to touch: `plan.Touch` is nil and the moved rows are `Changed` as `Current` or `Owner` read them.

## Skipping unchanged rows

A patch that sets what a row already holds still writes it: the stamp and counters move, and a consumer that emits an event per updated row emits one for nothing. `SkipUnchanged()` ANDs the patch's change predicate into the `UPDATE`'s WHERE — null-safe comparisons of each column the patch assigns with the value it assigns, reusing the SET clause's placeholders and binding nothing of their own — so only rows that change are written, stamped, counted and returned.

A note's `{"title":"Agenda","rank":2}` with `StampSQL("updated_at", "NOW()")`, `Increment("version")` and `SkipUnchanged()`:

<!-- output of ExampleSkipUnchanged_stamped -->
```text
SELECT "notes"."id", … FROM "notes" WHERE (("notes"."tenant_id" = $1 AND "notes"."deleted_at" IS NULL) AND "notes"."id" = $2) FOR UPDATE
[t1 n1]
UPDATE "notes" SET "rank" = $1, "title" = $2, "updated_at" = NOW(), "version" = "version" + 1 WHERE (("notes"."tenant_id" = $3 AND "notes"."deleted_at" IS NULL) AND "notes"."id" = $4) AND ("rank" IS DISTINCT FROM $1 OR ("title" IS DISTINCT FROM $2 OR "title"::text COLLATE "C" IS DISTINCT FROM ($2)::text)) AND "notes"."id" = ANY($5) RETURNING "notes"."id", …
[2 Agenda t1 n1 {n1}]
```

The first statement is `plan.Current`: the same scoped WHERE without the predicate, with the dialect's row lock. The second is `plan.Owner` for the keys of the rows `Current` returned, here `n1`'s, bound last: it writes those rows and no other ([locked targets](#locked-targets)). `Update` runs `Current` first, then `Owner`, in one transaction, and splits the target rows:

```go
res, err := notes.Update(ctx, parsed, quarry.ByID(id), scope,
	quarry.StampSQL("updated_at", "CURRENT_TIMESTAMP"), quarry.Increment("version"), quarry.SkipUnchanged())
if err != nil {
	return err
}
if len(res.Changed)+len(res.Unchanged) == 0 {
	return ErrNotFound
}
// res.Changed: written, stamped and counted — emit events for these.
// res.Unchanged: matched, left as they were.
```

### Why Current runs first

`Current` goes first because its lock holds every target while `Owner` compares them, so the two split one set of rows: the unchanged rows are exactly those the update compared and left. Run the other way, under READ COMMITTED a row another transaction changes or deletes between the two statements would read as it then stands, or not at all.

- SQLite has no row lock; the transaction must hold the write lock from `Current` to `Owner` so no other writer commits between the two. The SQLite provider begins the transactions it settles itself with `BEGIN IMMEDIATE`, and an application's own transaction (`quarrysql.Tx`) needs a connection that begins transactions so, `_txlock=immediate` ([SQLite configuration](../operations/sqlite.md#database-settings)).
- The PostgreSQL provider sends `Current` and `Owner` in one batch, `Owner` reaching the rows `Current` locked ([locked targets](#locked-targets)).
- `Unchanged` is the rows `Current` read whose keys the rows `Owner` returned lack: a row the patch changed and moved out of a `ByFilter` target is in `Changed` alone.

`ExampleSkipUnchanged` prints both statements and is checked by the unit lane.

### Results by patch kind

| Patch, under `SkipUnchanged` | `plan.Owner(locked)` | `plan.Current` | What changed |
|---|---|---|---|
| Assigns a column | `UPDATE … WHERE … AND <change predicate> AND <key> = ANY(<locked>) RETURNING <columns>`: the rows it changed of those `Current` locked | `SELECT <columns> … WHERE …` plus the row lock | `Changed`: Owner's rows; `Unchanged`: the matched rows it left; neither holds a row: not found |
| Changes relations only | `SELECT <columns> … WHERE …` plus the row lock, as without the option | nil: Owner returns every target row | A target whose memberships the relation statements moved is `Changed`, stamped and counted by `plan.Touch`; every other is `Unchanged`. `RelationRows` counts the memberships removed and added (each junction pair needs a unique key, which `ON CONFLICT DO NOTHING` relies on) |
| Assigns nothing: empty, or server columns alone | `SELECT <columns> … WHERE …` | nil | `plan.Writes` is false and every target is `Unchanged`: nothing changes |

A patch with columns and relations changes the memberships of every target row, changed and unchanged: `Update` renders the relation statements for the keys of both, in the same transaction. A row whose columns the patch leaves and whose memberships it moves is written all the same, with the option or without it ([membership writes](#membership-writes)).

### How columns are compared

"Unchanged" means the write would leave the column reading as it does: the stored value is compared with the value the update assigns — the expression the SET clause computes, so a merge that sets what a document already holds is unchanged and an append never is. A false "changed" costs a write; the comparisons are built never to report a false "unchanged".

| Column | PostgreSQL | SQLite |
|---|---|---|
| Any not below | `(col IS DISTINCT FROM <value> OR col::text COLLATE "C" IS DISTINCT FROM (<value>)::text)`, one operand however a caller combines it: the text a read returns, byte for byte, NULL equal to NULL | `col COLLATE BINARY IS NOT <value>` (`IS NOT` is null-safe on every SQLite version): byte for byte whatever collation the column declares (NOCASE, RTRIM), numbers by value under the column's affinity |
| Text (string fields, enum labels) | A change of case or accents counts where the column's equality ignores it: citext, a nondeterministic collation | The same, against NOCASE and RTRIM |
| Interval (a string field) | `1 day` and `24 hours` differ: equal intervals, other text | By text |
| Float | `-0` and `0` differ | By value; a REAL column stores `-0.0` as `0.0` |
| Integer, boolean | By value, `col IS DISTINCT FROM <value>` alone: one value, one text | By value |
| Decimal | By value, `col IS DISTINCT FROM <value>` alone | By value: its canonical decimal text, as `parse_decimal` reads an INTEGER, a REAL or TEXT |
| Timestamp | One instant, whatever offset the patch wrote, `col IS DISTINCT FROM <value>` alone | By value: one instant, whatever offset and precision the stored RFC 3339 text has |
| Civil date, UUID, time | By value, `col IS DISTINCT FROM <value>` alone: one value, one text | By value: their canonical text (`corevalue.NormalizeStored`) |
| Interval, inet, cidr, macaddr | Their text: one value, one text | By value: their canonical text (`corevalue.NormalizeStored`) |
| JSON document | `col::jsonb::text COLLATE "C" IS DISTINCT FROM ((CASE WHEN false THEN col ELSE <value> END))::json::jsonb::text`, whatever the column's type, which the `CASE` gives the placeholder: jsonb's text, which is canonical | By value, as jsonb's equality compares: members sorted and unspaced, a duplicated member by its last value, and each number by its value (`1e2`, `100` and `100.0` are one, `-0` is `0`), exactly however many digits it takes |
| What a type writes itself: a struct, map or list type that is a `driver.Valuer`, or whose pointer is, such as `pgtype.Timestamptz`, in a column neither declared a JSON type nor a native array | As stored, by the text the column's type gives each: `col::text COLLATE "C" IS DISTINCT FROM ((CASE WHEN false THEN col ELSE <value> END))::text` | As stored: `col COLLATE BINARY IS NOT <value>` |
| A document a merge or a member write changes ([document members](../reference/patch-sql.md#document-members)) | Compared as `jsonb` text whatever the column's type (`jsonb`, `json` or `text`): the merge or the members are written over the stored document read as `jsonb`, whatever type wrote it | By value, as above, against the text `json_patch`, `json_set` and `json_remove` return |
| Native array | Its text: element by element, in order | By value: element by element, in order, each as its type's value (`[ "X" ]` against `["x"]` in a UUID array, a timestamp's offset, `5e-1` against `0.5` and `-0` against `0` in a float array, `P1DT0H` against `P1D`), an interval keeping its units |
| A slice of decimals (`[]decimal.Decimal`) | A document, not a `numeric[]`: its elements are strings, so `["1.50"]` and `["1.5"]` differ | The same |
| Cleared value | A slice or map field clears to empty, unchanged when already empty; others to NULL | The same |

### Type-specific comparison rules

- Any column:
  - On PostgreSQL every type quarry writes but a document and a decimal has one output text per value, so the text is the value.
  - The PostgreSQL equality types the placeholder as the column — an enum, a domain — since PostgreSQL types it at its first use and the WHERE precedes the SET clause.
  - On SQLite a column of a type whose text spells one value more than one way — the rows that say "by value" — must also differ by value: `(col COLLATE BINARY IS NOT <value> AND parse_canonical(col, '<kind>') IS NOT parse_canonical(<value>, '<kind>'))`. That is the form [`parse_canonical`](../reference/sqlite-functions.md#change-comparison) gives two values of one value, which `ComposedPatch.Apply` compares too.
- Decimal:
  - On PostgreSQL quarry binds and reads a decimal in one canonical text (`1.50` binds as `1.5`), and a `numeric(p,s)` column stores scale `s` whatever text is bound, so value equality is the read's equality.
  - The one boundary there: a scale another writer stored in an unconstrained `numeric` column (`1.50` where quarry writes `1.5`) is not part of the value, and a patch of the same number leaves it.
  - On SQLite a TEXT column holds decimals exactly, so a value another writer stored with a scale or an exponent (`1.50`, `0.15e1`) is the value `1.5` quarry writes.
  - In a SQLite NUMERIC or REAL column the stored comparison, under the column's affinity, also leaves unchanged a value past 15 significant digits that the column rounds as it stores it, which reads back rounded either way.
- Civil date, UUID, time, interval, inet, cidr, macaddr:
  - On PostgreSQL an `Interval` whose fields differ — `P1M` and `P30D`, `P1D` and `PT24H` (`1 day` and `24 hours` as PostgreSQL writes them) — counts as changed though PostgreSQL's equality, and every provider's interval filter, matches them ([interval equality](../reference/value-types.md#interval-equality)), as SQLite and `Apply` compare it.
  - On SQLite a UUID in upper case or braces, a time `10:30:00.000`, an inet `192.0.2.1/32` and a MAC address `08-00-2B-01-02-03` are the values quarry writes, and an `Interval` compares by its fields as on PostgreSQL.
  - A midnight timestamp another writer stored in a SQLite date column is no date's text: it counts as changed, and the write stores the date.
- JSON document:
  - In jsonb's text key order, whitespace and duplicate keys do not count; a number's scale (`1.0` against `1`), which a read returns, does.
  - A PostgreSQL `json` or `text` column compares as a `jsonb` one: a document whose stored text differs only in whitespace or key order counts as unchanged, although a read returns that text.
  - A PostgreSQL `text` column holding text that is not JSON fails the update (`invalid input syntax for type json`).
  - On SQLite a number's scale does not count, since SQLite stores none ([stored documents](../reference/sqlite.md#stored-documents-and-arrays)): `1.0` written over `1` is unchanged here and a change on PostgreSQL.
  - On SQLite a row another writer stored in another spelling is unchanged and keeps that spelling; an update that skips nothing stores the one text.
  - A stored document that is not JSON text, or not valid UTF-8, fails the SQLite update (`parse_canonical: document: decoding the stored document: …`).
- What a type writes itself, on PostgreSQL:
  - The value may be no JSON, and the column's type may have no equality operator, as `json` has none; the `CASE` types the placeholder as the column without one.
  - A `jsonb` column's text is one per document; in a `json` or `text` column another spelling of the same JSON is a change, and a `numeric(p,s)` column pads what it stores, so `1.5` written over `1.50` is one too.
  - Declare the column JSON (`quarry.ColumnType(column, core.SQLJSONB)`) to compare it as a document ([`SkipUnchanged_ComparesWhatATypeWrites`](../../internal/corpus/documents/document_unique.go)).
- Native array, on PostgreSQL: each element type quarry writes has one output text per value — a UUID in lower case, a timestamp in the session's zone, a date in its `DateStyle`, an inet without a host's `/32`, a macaddr with colons, an interval in its `IntervalStyle`. So the text compares each element by its value, the units of an interval and the sign of a float's zero included.

### Values at the comparison's edges

- A value the column rounds as it stores it — a timestamp finer than the column's precision, a decimal beyond a `numeric(p,s)` scale, where the field's `numeric` tag does not refuse it — is compared as the patch gave it. So sending it again counts as changed every time and writes what the column already holds.
- A document in a PostgreSQL `json` or `text` column is read as `jsonb` wherever a patch compares it, merges into it or writes its members, as a `jsonb` one is. A merge's or member write's jsonb result is stored as jsonb's text, cast to the type the dialect's catalog declares the column ([json and text columns](../reference/value-model.md#documents-in-json-and-text-columns)).
- A stored document or array that is not JSON fails an update that skips unchanged rows on every store — PostgreSQL's cast to `jsonb`, SQLite's `parse_canonical` and `Apply` refuse it alike — and the resource refuses to read it. An update that compares nothing replaces it.
- A scalar that holds no value of its column's type, which only SQLite stores — text that is no UUID or timestamp, a midnight timestamp in a date column, a BLOB — compares as stored there and in `Apply`. So it counts as changed and the write stores quarry's text; of these the resource reads only the midnight timestamp, as its date.
- A value PostgreSQL's type holds that quarry's does not (a time of `24:00:00`, an infinite timestamp or interval) never equals one quarry writes, so it counts as changed too.
- A document number outside `numeric`'s range fails a PostgreSQL update that compares it, stored or written, with `value overflows numeric format` (`22003`), as it fails a merge or member write into it. Such a number has more than 131072 digits before the point, or a display scale past 16383, such as `1e200000`; a `json` or `text` column holds it and a `jsonb` one cannot. SQLite and `Apply` compare it exactly, and an update that compares nothing writes it.
- On SQLite, a column with no affinity (an untyped or `ANY` column) compares an integer and a real of one value as equal although a read reports their storage classes apart; scanned into the field's Go type they read the same.

### Cost of the comparison

- Each assigned expression runs up to twice in the WHERE for every target row and once more in the SET clause for the rows that change, so a merge costs up to three times what it does unguarded.
- On SQLite the WHERE calls `parse_canonical` twice for each row whose by-value column's stored text differs from the written one, and not at all for a row that holds it.

## Judging rows

`quarry.Judge(fn)` calls the application's function with the rows an update is about to write, under their row locks and before anything is written:

```go
judge := quarry.Judge(func(ctx context.Context, rows []quarry.JudgedRow[Product]) error {
	for _, row := range rows {
		// row.Key names the row, row.Stored is it as it stands, row.Patched as the patch
		// leaves it, and row.Patch.Findings() the constraints the patch breaks and
		// the document members it could leave as their type never writes them.
		err := validate(row.Patched)
		if err != nil {
			return err
		}
	}
	return nil
})
res, err := products.Update(ctx, parsed, quarry.ByID(id), scope, judge)
```

### Judge calls, costs and limits

An error from `fn` stops the update, writes nothing to any row, and is returned as `fn` returned it, so `errors.As` and `==` find the application's own type. The option works on `Update` by any target, `UpdateBatch`, `Replace` and `Restore`; several `Judge`s run in the order given, and the first to refuse ends the update.

- **What it is called with.** One call holds every target row the scope admits, the ones the patch leaves as they are included, in no set order. A filter's rows and a batch's come together; each batch row's `Patch` is its own. With no target row it is not called, and the update reports none, as without it.
- **What `Patched` holds.** What the `UPDATE` returns, except for what only the database computes, which keeps its stored value: a computed column (`ReadExpr`), the `UpdatedAt` stamp and the call's `Stamp` and `StampSQL` columns, the version and the `Increment` columns.
  - Three more differ in form. A value its column's type rewrites is the patch's own (a decimal before its column's scale, a string before its padding). An untyped document in a text column is the same document in other text. A column the resource does not read (`ReadColumns`) and a relation field are empty, as in `Stored`.
  - Two updates of one row are judged one after the other, the second against what the first wrote.
- **What it costs.** No statement when the update already reads its targets before it writes them: under `SkipUnchanged`, for a filter, several keys or a batch, and for a patch that writes members of a document. An update of one key without any of these sends one more, the locking read (`Current`).
- **What it cannot accept.** A null the column cannot hold (`Finding.Null`), since there is nothing to store, and a document member the patch could leave as its type never writes it (`Finding.Member`) stay refused after `fn` accepts the rows, with the finding's E2077. `fn` still sees the document the patch leaves, a missing member at its zero value, so a validator of whole rows answers "name is required" at `/profile/name` for a patch as it does for a create.
- **It runs while rows are locked.** Keep it quick, and read what it needs from the database before the update: it must not use the resource's provider, whose pool may have no connection left for it, and on which its statement would wait for a lock this update holds. SQLite has one writer, so every other write waits for it.
- **It may be called again.** A provider that runs an update again after a serialization failure (`core.RetryPolicy`; CockroachDB's default isolation makes this ordinary) calls it with the rows the new attempt read, so it must do nothing a second call would repeat, such as sending an event. An update `fn` refused is never run again, whatever its error wraps. Inside `Provider.Transact` the application returns the error itself, under [Transact's rule](write-concurrency.md#transactions-run-again).
- **A batch is judged whole.** `UpdateBatch` reads every chunk's rows, calls `fn` once with all of them, and only then writes the first chunk, so there is nothing to undo when a row of the last chunk is refused.
- **The builds refuse it.** `quarryplan.Update`, `quarryplan.UpdateBatch`, `quarryplan.Replace` and `quarryplan.Restore` return statements for the caller to run, and nothing would call `fn`. A create takes no `UpdateOption`, so the merge of `MergeExisting` into an existing row is not judged.

The routes take both options for each request: `exchange.WithPatchOptions` the parse's and `exchange.WithUpdateOptions` the update's ([exchange configuration](../../exchange/README.md#configuration)).

## Statements in an update plan

`quarryplan.Update` returns the plan `Update` runs, for an application that runs the statements in a transaction of its own.

| Patch | `plan.Owner(locked)` | `plan.Writes` | `plan.Assigns` |
|---|---|---|---|
| Writes a column | `UPDATE … SET … WHERE … RETURNING <columns>` | true | true |
| Changes relations only | `SELECT <columns> … WHERE …` plus the dialect's row lock (`FOR UPDATE` on PostgreSQL), so two replacements of one relation cannot interleave their delete and insert | true | false |
| Empty | `SELECT <columns> … WHERE …` — a scoped read | false | false |

For a successful single-key update, check both `Changed` and `Unchanged`, or pass [`RequireAll`](#missing-keys). If both are empty, the scope reached no row. An unchanged match is a success. For example, setting the current price with `SkipUnchanged` can return no row from `Owner` even though `Current` found the product. If the same patch adds a new tag, the membership change puts the product in `Changed`.

The plan's other statements:

- A patch that writes members of a JSON document ([document members](../reference/patch-sql.md#document-members)) ANDs its `Precondition` into `Owner`'s WHERE and is planned with `Current` and `Conflict`. When a target row's stored document fails an operation's precondition, the executor returns that precondition's error, E2077 or a [patch policy](policies.md#what-each-operation-is-judged-on)'s E2084 or E2085, and rolls back. It can send `Conflict` and `Owner` together, so `Owner` may already have run.
- Under `SkipUnchanged` the `UPDATE` returns only the rows it changed, and `plan.Current` tells an unchanged target from a missing one ([Skipping unchanged rows](#skipping-unchanged-rows)).
- On PostgreSQL an `UPDATE` of a target that can hold several rows (`ByIDs`, `ByKeys`, `ByFilter`) that no `Current` guards is planned with `plan.Lock`, which locks the targets in key order before `Owner` and returns their key columns. An `UPDATE` locks rows in the order its plan reads them, so two updates of overlapping rows read in opposite orders would each hold a row the other waits for (`40P01`).
- `Current` or `Lock`, whichever the plan has, decides the targets, and `Conflict` and `Owner` reach the rows it locked and no other ([locked targets](#locked-targets)).
- Relation statements run in the same transaction and tenant scope for every matched key, including unchanged rows identified by `Current`.
- `Owner` runs before them, so a [computed column](response-fields.md#computed-columns) over a relation's pairs reads the pairs as they were. When the patch changes a relation of a resource with a computed column, `Update` reads those rows' `Columns` again after the relation statements, held to the update's tenant.

## Running the plan yourself

An application that runs the plan itself runs, in one transaction:

1. `Current` or `Lock` when the plan has one, the keys (`Table.Key`) of the rows it returned being `locked` (`Lock` returns the key columns, in key order).
2. `plan.Conflict(locked)` when `HasConflict` reports one (a row is that operation's error: roll back).
3. `plan.Owner(locked)`, whose rows are the ones the update wrote when `plan.Assigns` reports an `UPDATE` and the targets it left otherwise, `Current`'s rows that `Owner` did not return being the ones `SkipUnchanged` left. `Conflict` and `Owner` are both nil when the first statement returned no row, as the update then writes nothing.
4. When `HasRelations` reports any, `plan.Relations(owners)` for the keys (`Table.Key`) of those rows, changed then unchanged, each statement's affected rows the junction rows it deleted or inserted.
5. `plan.Touch(owners)` for the unchanged rows whose memberships the relation statements moved, which the update wrote after all ([membership writes](#membership-writes)).
6. `plan.Reread(owners)`, once for the changed rows and once for the unchanged, whose rows replace the ones read before.

A plan with `Stale`, one that expects something of its row (`quarry.Expect`), runs it when its first statement, `Current` or else `Owner`, returned no row: a row `Stale` returns is the update's failure, `plan.StaleError()`, and none is a key the scope does not reach. `Describe` leaves it out, since an update whose row holds what it expects never runs it.

`Touch` and `Reread` are nil when there is nothing to run. Render each unchanged row's relation statements on their own, so their affected rows say whether its memberships moved. A filter target holding more rows than `plan.MaxRows` is refused before `Owner` runs; `MaxRows` is the call's `Limits.MaxRows`, or fewer when the patch's relation operations would pass `Limits.MaxPairs` over that many rows.

## Locked targets

An update's first statement, `Current` or `Lock`, decides its targets: it locks them, in key order on a dialect with row locks, and the statements after it reach those rows and no other.

`plan.Conflict(locked)` and `plan.Owner(locked)` are rendered for the keys of the rows it returned. The condition that a row's key is one of them is ANDed into their WHERE, its set bound last as a parameter per key column (`= ANY($n)` on PostgreSQL, `json_each(?n)` on SQLite), so the statement's text does not depend on how many rows were locked.

### Snapshots, keys and round trips

Under READ COMMITTED each statement reads its own snapshot:

- Without the binding, a row that another transaction restores, or writes to match the target, after the first statement ran would be reached by `Owner`, which would lock it after rows of higher keys. Two such updates each hold a row the other waits for (`40P01`), and a judged replace ([replaces](replaces.md)) writes a row its judge never read.
- With it, such a row is not the update's, as if it had committed just after the update's first statement.

Plans without locked rows:

- No locked row writes nothing, and `Owner(nil)` and `Conflict(nil)` are nil for a plan with a first statement.
- A plan with neither, one key's unguarded update, is `Owner` alone: `Owner(nil)` is its statement, and keys given to it are refused.

An application that runs the plan itself takes the keys from the first statement's rows:

- `Lock` returns the key columns alone, in key order, which `quarryplan.NewKeyScanner(products)` scans, its `Scan` returning each row's `quarry.Key`.
- `Current` returns the resource's `Columns`, scanned with `quarryplan.NewRowScanner(products)`, each row's key `products.Table().Key(row)`.

`Update` binds no keys on PostgreSQL and CockroachDB, where that would cost a round trip: the first statement leaves them in the transaction and the rest read them there, in the same batch. The statements that change a relation, and the `touch` after them, go in it too. Two updates still wait for the first statement's rows, and send two batches:

- One its caller judges (`quarry.Judge`, or a patch's rules that read the stored row), which decides from those rows whether to write.
- One of several keys under `quarry.RequireAll`, which refuses the update before it writes when a key named no row.

Otherwise:

- A hard delete's `Lock` binds its pair removals and its `DELETE` alike ([deletes](deletes.md#deletes)).
- An [update batch](../operations/concurrency.md#varied-native-update-batches) needs no binding: it fails unless its `Current` read every row it names, and each row's statement names its key.
