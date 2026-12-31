# Observe stages

How to log, trace and time what quarry runs: the observer a provider reports each stage to, what a stage carries, the stage names of each provider, and a Prometheus example.

quarry writes no logs or metrics of its own. A provider opened with an observer reports to it each stage it runs: every statement a provider sends, and every statement that begins or settles a transaction or a savepoint. The observer belongs to the provider, so every resource on it, every transaction it begins (`Provider.Begin`) and every request run in a transaction (`In`) is reported; no resource can be left out.

```go
p, err := quarrypgx.New(ctx, pool, quarrypgx.Observer(o))
db, err := quarrycrdb.Open(ctx, cfg.Cockroach, quarrycrdb.Observer(o))
db, err := quarrysql.Open(ctx, cfg.SQLite, quarrysql.Observer(o))
```

## Observer methods

`observe.Observer` has two methods:

- `StageStart(ctx, stage)` runs before the stage and returns the context it runs under: `ctx`, or `ctx` holding a span or a start time.
- `StageEnd(ctx, stage, end)` runs once, with that context, whether the stage succeeded, failed or panicked.

Both run on the request's goroutine, but for the catalog check's read (operation `check`). That read runs on a goroutine of its own, since it answers every request waiting on it ([the catalog check](catalog-check.md)), unless SQLite reads it in the request's transaction. The stages of concurrent requests are reported concurrently, so an observer must be safe for concurrent use and must not block: the request waits for it.

## Contexts statements run under

The context a statement runs under:

- A statement a provider sends alone runs under its stage's context, so a span the observer starts there is the parent of whatever the driver traces for it (a pgx tracer, a hooked `database/sql` driver).
- The pool's wait for a connection runs under the `acquire` stage's.
- A stage of a PostgreSQL batch of several statements starts when the batch is sent and ends as its result is read, so the stages of one batch overlap, and their statements run under the request's context rather than each stage's.
- A batch of one statement runs under its stage's.

## When an observer panics

Neither method may panic. One that does panics the request, as a panic in a row's decoder would, and the provider still leaves nothing held:

- A transaction the request began is rolled back.
- A write in a transaction the resource runs in (`In`) rolls back to its savepoint unless the savepoint's release has run, so a caller that recovers and commits keeps nothing of it.
- A connection or a transaction's lock goes back as the panic unwinds, so the next request proceeds.

A panic in the catalog check's read is a `*quarryerr.CatalogPanicError`, which holds the panic's value and the read's stack and matches `observe.ErrStagePanicked`.

- Every request waiting on the read returns it as soon as the read ends.
- Nothing is cached, so the next request reads again.
- The request that started the read panics with it.
- Once that request has stopped waiting, its context ended, the read keeps the error for the next request to claim it, which returns it, and the request after that reads again.
- The read's own goroutine never raises it.

A nil observer is none. A typed nil pointer, such as `quarrypgx.Observer((*tracer)(nil))`, is an observer whose methods are called, which is a programming error unless they are written for a nil receiver.

## What a stage carries

An `observe.Stage` carries:

- The provider's name (`sqlite`, `postgres`, `cockroachdb`).
- The resource's table.
- The operation (`observe.OperationCount` for `Table.Count`'s `count` and `estimate`, `observe.OperationExists` for `Table.Exists`'s `page`, a get's of the key's columns alone).
  - `quarry.Groups` reads each group's keys as a `list` of one `page`, then reports the group's write under its own operation.
- The attempt, which starts at 1:
  - `quarrycrdb`, and `quarrypgx` under a retry policy (`quarrypgx.Retries`), run a write or a one-snapshot list in a transaction of its own again after a serialization failure, and the list after a `COMMIT` whose outcome is unknown too. They report each retry's stages, its `acquire` and `begin` included, with the next attempt, so the stages of an aborted attempt end with its failure and the next attempt's start afresh.
  - A run of `Provider.Transact` reports its number on its `acquire`, `begin`, `commit` and `rollback` and on the stages of every request made in its transaction.
- The stage's name.
- The relation an include or an expansion reads.
- Its `Params`: the Go type of each value the statement binds (`string`, `[]string`, `int64`, `nil`), never the value.

`Reader` is set on each stage that ran on the provider's reader (`quarrysql.Reader`, `quarrypgx.Reader`, `quarrycrdb.Reader`; [reader handles](../reference/providers.md#reader-handles)). That is every stage of a read outside a transaction on a provider opened with one, its `acquire` included, so a label taken from it tells the reader's load, latency and failures from the writer's.

## Operation names

The operation is a `quarry.Operation`, one of `OperationList`, `OperationFacets`, `observe.OperationQuery`, `OperationGet`, `OperationUpdate`, `observe.OperationUpdateBatch`, `OperationCreate`, `OperationReplace`, `OperationDelete`, `OperationRestore`, `observe.OperationTransaction` and `observe.OperationCheck` (`list` … `check`):

- `get` for a get's list stages (`Get`, `GetPartial`, `GetMany`), and for the row a list reads back for a cursor that carries [long sort values](../guides/lists.md#long-sort-values) short.
- `replace` for a replace's, which are an update's ([replaces](../guides/replaces.md#how-a-replace-runs)).
- `delete` for a delete's, a soft delete's an update's.
- `restore` for a restore's, an update's too ([deletes](../guides/deletes.md#deletes)).
- `transaction` for the begin, commit and rollback of a transaction `Provider.Begin` or `Provider.Transact` began, whose table is empty.
- `check` for a read of the catalog ([the catalog check](catalog-check.md)), whose table is empty when it checks several resources.

## Stage names

The name is an `observe.StageName`, which the table below sets out per provider. It is one of:

| Constant | Name |
|---|---|
| `observe.StagePage` | `page` |
| `observe.StageCount` | `count` |
| `observe.StageEstimate` | `estimate` |
| `observe.StageFacets` | `facets` |
| `observe.StageGroups` | `groups` |
| `observe.StageInclude` | `include` |
| `observe.StageExpand` | `expand` |
| `observe.StageQuery` | `query` |
| `observe.StageCurrent` | `current` |
| `observe.StageConflict` | `conflict` |
| `observe.StageLock` | `lock` |
| `observe.StageOwner` | `owner` |
| `observe.StageStale` | `stale` |
| `observe.StageRelations` | `relations` |
| `observe.StageTouch` | `touch` |
| `observe.StageReread` | `reread` |
| `observe.StageInsert` | `insert` |
| `observe.StageDelete` | `delete` |
| `observe.StageKeys` | `keys` |
| `observe.StageAcquire` | `acquire` |
| `observe.StageBegin` | `begin` |
| `observe.StageSnapshot` | `snapshot` |
| `observe.StageSavepoint` | `savepoint` |
| `observe.StageReleaseSavepoint` | `release savepoint` |
| `observe.StageRollbackToSavepoint` | `rollback to savepoint` |
| `observe.StageRollback` | `rollback` |
| `observe.StageCommit` | `commit` |
| `observe.StageCatalog` | `catalog` |
| `observe.StageConstraints` | `constraints` |

`Relation` is the relation field of a `observe.StageInclude` or `observe.StageExpand` stage and empty on every other, so each label an observer takes from a stage has a bounded set of values.

## Row counts and stage errors

An `observe.StageEnd` carries the rows the stage read (a query) or changed (an `INSERT`, `UPDATE` or `DELETE` sent without `RETURNING`), and its failure. The failure is the cause, never the `*quarryerr.StatementError` the request's failure names the stage with, and the request's error wraps it, so `errors.Is(requestErr, end.Err)` holds. It is one of:

- the driver's or the store's error, or a row that did not scan;
- for a `COMMIT` whose outcome is unknown, such as a connection lost as it was sent, that error wrapped with `quarry.ErrCommitUnknown` inside the stage, so the stage and the caller agree whether the commit may have taken;
- `observe.ErrStageNotRun` for a statement of a PostgreSQL batch whose result was never read because another statement of the batch failed: one sent after the statement that failed or panicked, or any statement of a batch pgx refused before sending any of it. After the database's failure the batch ran none of its later statements; after the request's own, such as a row that did not scan, it may have, and an update's transaction rolls them back;
- `observe.ErrStagePanicked` for the stage a panic unwound, such as a row's decoder panicking, or for every stage of a batch a panic unwound before any of its results was read, such as a parameter's `driver.Valuer` panicking as pgx sent it. The panic goes on to the caller.

A batch pgx refuses before sending it (`pgx.ErrPreprocessingBatch`: a statement that did not prepare, or a value that did not encode) fails at the statement whose SQL the refusal names (`SQL()`), not at the batch's first; where several of the batch's statements share that SQL, at the first of them. The request's `*quarryerr.StatementError` names that statement too.

## Stages by provider

CockroachDB's stages are PostgreSQL's (the column below): both providers send their statements over one pgx transport (`internal/pgxconn`), in the same batches. CockroachDB runs a one-snapshot list's `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY` as `SERIALIZABLE` unless `sql.txn.repeatable_read_isolation.enabled` is set, reading at one timestamp either way, and its isolation check in a transaction passes for `SERIALIZABLE`, a follower read's included, and refuses `READ COMMITTED`.

| Stage | SQLite | PostgreSQL |
|---|---|---|
| `page`, `count`, `facets`, `groups`, `include`, `expand`, `query` | One statement each; an include and an expansion one for each relation | One statement each, a list's first four in one batch and its includes and expansions in a second |
| `estimate` | None: an estimated total is counted (`count`) | `EXPLAIN (FORMAT JSON)` of the count's rows, in the first batch in the count's place; `count` follows in the second batch, with the includes and expansions, only for an estimate below the threshold ([estimated totals](../reference/postgresql.md#estimated-totals)). CockroachDB counts |
| `current`, `conflict`, `lock`, `owner` | One statement each; no `lock` of an update but a bounded filter's count and the keys of several under `quarry.RequireAll`, since the write transaction holds every row (a delete's `lock` is below) | One statement each; `current` or `lock` in a batch of its own, then `conflict` and `owner` in one batch over the rows it locked, and nothing more when it locked none ([locked targets](../guides/updates.md#locked-targets)) |
| `stale` | The key of a row a write expected a value of and did not reach, read again to tell a row that holds something else (E2094) from a key of no row ([expected values](../guides/write-concurrency.md#expected-values)): after `current`, `lock`, `owner` or `delete` returned no row, and never for a write whose row matched. One statement, or one for each chunk of a batch | As SQLite's, in a batch of its own |
| `relations`, `touch`, `reread` | A statement each: a relation change is often a `DELETE` and an `INSERT` | As SQLite's, in one batch; when `owner` left rows, `touch` and `reread` in a second batch, once the first's row counts say whose memberships moved |
| `insert` | A create's rows, as many a statement as its parameter budget holds (999 by default, `MaxParameters`), the statements sent in one transaction, or under a savepoint in one it runs in | One statement of every row, bound as one JSON document; where the database fills the keys and its `RETURNING` keeps no order (CockroachDB), one statement a row; in one transaction, or under a savepoint |
| `delete` | A hard delete's `DELETE … RETURNING` of the target, after a `lock` that decides a filter target's rows, counted to one row past its bound, or those of a target with pairs, and the `relations` statements that remove their pairs; in one transaction, or under a savepoint | As SQLite's; the `lock` takes a target of several rows, or of rows with pairs, in key order too, in a batch of its own |
| `keys` | The question which texts of a key or conflict target column the database holds equal, for a request of several keys one of which has no row under its exact text ([how keys compare](../guides/keys.md#how-keys-compare)); it reads no row. After the `page` of a get, and within the transaction of an update, after its `current` or `owner`, or of a delete. A create of several rows asks it after its `insert`, when a row comes back under another text than its request gave; one with `OnConflict` asks it before its `insert`, and again after the read of the rows that conflicted, where one is stored under another text | As SQLite's |
| `acquire` | — | The wait for a pool connection: one for each batch a request sends outside a transaction, and one for the life of a write, a one-snapshot list or a transaction `Provider.Begin` begins. Pool saturation shows here and in no other stage |
| `begin`, `commit`, `rollback` | Taking a connection and its `BEGIN IMMEDIATE` (a write) or `BEGIN DEFERRED` (a one-snapshot list) together, and its `COMMIT` or `ROLLBACK` | A write's or a `Provider.Begin` transaction's `BEGIN`, `COMMIT` and `ROLLBACK`, each sent alone on the connection `acquire` took; a one-snapshot list's `BEGIN` and `COMMIT` ride in its first and last batches, and a `ROLLBACK` after a failure is sent alone |
| `savepoint`, `release savepoint`, `rollback to savepoint` | A write's savepoint in a transaction it runs in (`In`) | As SQLite's |
| `snapshot` | — | The isolation check of a one-snapshot list in a transaction |
| `catalog` | The read of the catalog that checks the resources (`Provider.Check`, or a resource's first request): one statement of the tables and their unique indexes, in the request's transaction when that holds the pool's only connection | The read of the columns of the catalog that checks the resources, sent with `constraints` in one batch after its own `acquire` |
| `constraints` | The read of the checked tables' foreign keys and whether the connection enforces them, sent with `catalog`; then how each uniquely indexed column compares text, a statement for each, sent together | The read of the checked tables' unique indexes and foreign keys, in the batch of `catalog`; not sent under `SkipCatalogCheck` |

More on two of those rows:

- `current`, `conflict`, `lock`, `owner` on SQLite: a replace that holds members to the stored row reads it in `current` before `owner` writes. `conflict` and `owner` reach the rows `current` or `lock` returned alone ([locked targets](../guides/updates.md#locked-targets)).
- `current`, `conflict`, `lock`, `owner` on PostgreSQL: the `owner` of a patch that changes only memberships is a `SELECT … FOR UPDATE` of the owners, so the owner row is locked before its pairs change.
- `relations`, `touch`, `reread` on SQLite, and PostgreSQL's as SQLite's:
  - A create writes one `relations` statement for each relation its rows name targets of, then one `reread` under a policy, or of computed columns once it wrote pairs.
  - A hard delete's `relations` and `delete` reach the rows `lock` returned alone, after a `reread` of them for a resource with computed columns. They run again, after another `lock`, for rows another transaction paired in between ([deletes](../guides/deletes.md#statements-and-transaction)).
  - An update's membership changes of the rows `owner` left run owner by owner, and one `touch` statement stamps and counts the owners whose memberships alone moved ([membership writes](../guides/updates.md#membership-writes)).

A stage's `Statement()` is the name its failure carries (`quarryerr.StatementError.Statement`): its name, then its relation (`include tags`), so a log line can name a stage that failed as the error the request returned does. The commit and rollback of a transaction the application began and wrapped (`quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`), and of a follower read (`quarrycrdb.FollowerRead`), are the application's, and no provider reports them; the requests run in it are reported.

## Timing stages with Prometheus

An observer that times each stage by provider, table, operation, stage name and relation, each label a bounded set, since a relation is a field of the schema:

```go
type stageTimer struct{ seconds *prometheus.HistogramVec }

type stageStartKey struct{}

func (o stageTimer) StageStart(ctx context.Context, _ observe.Stage) context.Context {
	return context.WithValue(ctx, stageStartKey{}, time.Now())
}

func (o stageTimer) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	start, _ := ctx.Value(stageStartKey{}).(time.Time)
	outcome := "ok"
	if end.Err != nil {
		outcome = "error"
	}
	o.seconds.WithLabelValues(s.Provider, s.Table, string(s.Operation), string(s.Name), s.Relation, outcome).Observe(time.Since(start).Seconds())
}
```

[The example server](example-server.md#metrics) wires such an observer, with its pools' statistics beside it, and serves them on `GET /metrics`: what to read for pool saturation on each provider is there.

## Describing a plan's stages

A plan describes itself for a log line or a trace attribute without its SQL or its values. `quarryplan.ListPlan.Describe`, `quarryplan.UpdatePlan.Describe`, `quarryplan.UpdateBatchPlan.Describe` and `quarryplan.DeletePlan.Describe` return a `quarryplan.Description`:

- Its operation.
- Its `Table` (as a `Stage` names it).
- Its stages in the order the provider runs them, each a `observe.StageDescription` (`Name`, `Relation`, `Params`) as the observer sees it.

What a description holds and leaves out:

- A list's `count` after its `estimate` is described whether it runs or not.
- An include, a relation change and a reread are compiled once the owners' keys are known, so a plan names each once, without parameters.
- The SQL is left out because it inlines numbers taken from the request, such as a page's `LIMIT`.

<!-- output of quarryplan.ExampleListPlan_Describe -->
```json
{"operation":"list","table":"devices","stages":[{"name":"page","params":["string","string"]},{"name":"estimate","params":["string","string"]},{"name":"count","params":["string","string"]}]}
```

## Observer overhead

Without an observer a stage costs one nil check and no allocation. With one, each stage allocates:

- Its state (160 bytes).
- The slice of its parameters' types when it binds any.
- The wrapper that counts the rows it reads, when it reads rows.

Beside whatever the observer does, that measured 0.1 to 0.25 µs a stage with an observer that only counts (`BenchmarkStages` in each provider).
