# Concurrency and ownership

What is safe to share between goroutines, which values belong to a request, and how concurrent writes of one row are ordered.

## Sharing a resource

Construct a resource once and share it.

- Its schemas are fixed when `New` returns: customize them in `quarry.CustomizeSchemas`, which runs before the read-set and column checks, so a customized field over a column `ReadColumns` withholds fails construction as a generated one does.
- `FilterSchema`, `SortSchema`, `SearchSchema`, `PatchSchema` and `ServerPatchSchema` return deep copies, as do the registry's `FilterSchema`, `PatchSchema` and `SortSchema`; changing a copy changes nothing the resource parses.
- Nothing changes a resource once it is bound: a model declares its relations before binding them ([declare relations](../guides/relations.md)).
- Registry `SchemaFor` discovery responses are independent metadata snapshots.
- The field walks schemas are built from (`core.StructFieldsOf`, `core.JSONFieldsOf`, `SchemaGenerator.StructFields`), and the document shapes stored documents are checked against, are shared by the whole process and read-only. Their accessors return shared handles or copies the caller owns, so nothing a caller does with them reaches another generator, resource or stored-document check.
- `ListQuery.WithFilterConfig` and `WithSearchSchema` configure a builder: do not mutate a shared builder while requests are using it.

## Requests belong to the resource that parsed them

A resource compiles and applies only what it parsed itself.

- `ListRequest` and `filter.ParsedFilter` hold their fields behind methods and carry the schema that parsed them; `patch.ParsedPatch` carries its patch schema.
- `quarryplan.List`, `Create` and `quarryplan.Create` (each row's request), `quarryplan.Update` (its patch and a `ByFilter` target), `quarryplan.UpdateBatch` and `ApplyValidatedPatch` return `quarry.ErrForeign` for a value another resource parsed, over the same table or not, and for one assembled by hand.
- A `WithPaths` view has its own filter schema, so a view and its base each refuse the other's list requests and filters; they share patch schemas, so each accepts the other's patches.
- Server code that makes a request without a transport parses it with the typed entry points: `ParseListInput`, `ParseFilterMap`, `MergePatchMap`, `ValidateOperations`.
- To compile a request under another filter its resource parsed, use `ListRequest.WithFilter`; to read a page under another field mask, use `ListRequest.WithFields`.

## Request-owned values

Treat parsed filters, patch operations, policies, and user-supplied maps as request-owned values. Do not mutate them during compilation/application. Custom JSON decoders and encoders, clocks, validators, and column mappers must be safe for the concurrency with which the caller uses them.

`ApplyValidatedPatch` does not mutate the input. That does not make the result a general deep-clone API; unchanged reference-valued fields can remain shared. Synchronize access to shared application state separately.

## Ordering concurrent writes

A row's `UpdatedAt` stamp orders its writes by the row, not by the writers' clocks: each write stamps the later of its clock and a step past the stored stamp, evaluated under the row's lock. So two writers whose clocks read in one order and who write in the other leave the second writer's stamp the greater ([update stamps](../guides/lifecycle-columns.md#update-stamps)). It is no version: use `VersionColumn` to count writes.

A rule over the row an update leaves, which a check of the request alone cannot decide, belongs in `quarry.Judge`: it sees the stored and the patched row under the row's lock, so two updates of one row are judged one after the other ([judging rows](../guides/updates.md#judging-rows)).

For read/modify/write patches (`test`, `copy`, `move`, nested pointers), protect the read and subsequent persistence with a transaction/lock or optimistic version check. A successful test against a Go value does not establish that the database row is still unchanged. Relation replacements likewise require transaction-level serialization where concurrent updates can conflict.

## Varied native update batches

`Resource.UpdateBatch(ctx, []RowUpdate, scope, options...)` applies distinct column patches to unique primary keys.

- Each `RowUpdate` has `Key`, `Patch`, an optional narrowing `Policy` for its authorization predicate, and in `Expect` the version or the values its caller read ([expected values](../guides/write-concurrency.md#expected-values)).
- The common scope's tenant, live-row and policy floors apply to every item.
- The scope is checked before any item: a missing tenant (`ErrTenantRequired`) or one the resource's tenant columns cannot hold (`ErrTenantInvalid`) refuses the batch, empty or not, and the tenant is normalized once for every item. It grants no authority.
- `quarryplan.UpdateBatch` returns the statements without running them.

The batch runs in one transaction (a savepoint inside the resource's, under `In`): every chunk's `Current` first, each required to hold exactly its chunk's keys, then every one of `Owners`.

- A target that is missing, inaccessible or invalid returns `ErrUpdateBatchTargets` and writes nothing.
- When every target is there and some do not hold what their `Expect` states, the batch returns E2094, whose `Details[quarryerr.DetailRows]` are their positions in the call, and writes nothing.
- With `quarry.Judge` the application's function is called once, between the last `Current` and the first of `Owners`, with every chunk's rows, so a refused row of any chunk leaves nothing to undo ([judging rows](../guides/updates.md#judging-rows)).
- PostgreSQL locks the targets in key order. On SQLite the batch's transaction holds the write lock from its start (`BEGIN IMMEDIATE`; an application's own transaction needs `_txlock=immediate`, see [SQLite configuration](sqlite.md#database-settings)).
- The returned `UpdateResult` holds the owners' changed postimages in `Changed` and, with `SkipUnchanged`, the targets they left — which keep their stamps and counters — in `Unchanged`.
- Both are in key order. `Indexes` holds each one's position in the call, so a row is matched to its request without comparing keys, which the database may hold in another spelling than the request's:

  ```go
  res, err := devices.UpdateBatch(ctx, rows, scope, quarry.SkipUnchanged())
  for i, device := range res.Changed {
  	request := rows[res.Indexes.Changed[i]] // the RowUpdate that changed device
  }
  ```

`quarryplan.UpdateBatchPlan` is what `UpdateBatch` runs, in order, for a log or a
review of a batch before it runs:

- `Chunks` are the reads: each chunk's canonical `Keys` and its `Current`
  statement, which locks them. One `Current` reads every row by its key and, for
  rows with an `Expect`, by what each expects, as many as its parameters allow;
  a row with a `Policy` of its own adds a condition of its own. A chunk's
  `Stale` reads the keys of its rows with an `Expect`, and runs only when
  `Current` missed one.
- `Owners` are the writes, each with the `Keys` it writes. Rows whose patches
  assign the same columns in the same way share one `UPDATE … FROM`, which reads
  their values from arrays on PostgreSQL and CockroachDB and from a `VALUES` list
  on SQLite. A row no other shares a form with has an `UPDATE` of its own, and a
  row whose patch assigns nothing has none.

The batch is bounded by the resource's `quarry.WriteLimits`, overridden limit by limit by the call's `quarry.WithLimits` ([write limits](../guides/write-rules.md#write-limits)): 500 rows (`quarry.DefaultMaxRows`) and a parameter budget of 999 for SQLite or 65535 for PostgreSQL and CockroachDB unless either sets them.

- A batch of more rows than `MaxRows` fails with `ErrTooManyRows` before any statement runs; a negative limit refuses.
- A batch's rows change no relation membership, so `MaxPairs` does not bound it. It bounds a create's members and an update's relation operations over its target ([write limits](../guides/write-rules.md#write-limits)). An E2098 with `details.count`, `details.limit` and `details.field`, the relation whose changes pass it, is that bound: split the write, or raise `MaxPairs`.
- Give the rows of a batch patches of one shape where you can: rows that assign the same columns are one statement, and each other shape is another.
- A single item exceeding the parameter budget refuses the whole plan.
- Empty input has no statements.
- Keys normalize by the one key rule (`corevalue.NormalizeKey`), each value as its column's type; duplicate normalized keys refuse.
- `UpdateBatch` pairs the rows `Current` returns with its keys as the database compares them ([how keys compare](../guides/keys.md#how-keys-compare)), and refuses two keys that name one row with `ErrUpdateBatchTargets`.
- All validation finishes before any statement runs.

A batch takes the column patches the ordinary SQL compiler takes. It refuses
relation mutations and primary-key/tenant-column assignments. Typed JSON, arrays, nulls, change predicates, timestamps and increments
use the same canonical patch expression builder. `patch.PatchSQLResult.Assignments`
exposes those structured column expressions alongside its rendered SET
fragment; consumers never split SQL strings to recover them.
