# quarry/observe

What a quarry provider reports of each stage it runs: every statement a request sends, and every statement that begins or settles a transaction or a savepoint. quarry writes no logs or metrics of its own; an application gives the provider it opens an `Observer`.

Three ship, each a module of its own, and `Multi` makes several one:

```go
o := observe.Multi(quarryotel.New(tracerProvider), quarryslog.New(logger))
db, err := quarrysql.Open(ctx, cfg.SQLite, quarrysql.Observer(o))
```

- **[`quarryslog`](../quarryslog/README.md)** logs each stage, **[`quarryprom`](../quarryprom/README.md)** measures it, and **[`quarryotel`](../quarryotel/README.md)** traces it.
- **Each provider takes its observer when it is opened:** `quarrysql.Observer`, `quarrypgx.Observer` and `quarrycrdb.Observer`. A provider opened without one reports nothing.
- **It reports the stages of every resource on it**, in a transaction (`quarry.Resource.In`) or not, and of every transaction it begins (`quarry.Provider.Begin`).
- **[Observe stages](../docs/operations/observability.md)** lists the stages each provider runs for each operation, when a pipelined batch's stages overlap, and what a stage's failure holds.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/observe). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## Write an observer

An application writes its own for what the three do not keep, such as the failures of one table:

```go
type failures struct {
	table  string
	logger *slog.Logger
}

func (f failures) StageStart(ctx context.Context, _ observe.Stage) context.Context { return ctx }

func (f failures) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	if s.Table != f.table || end.Outcome() != observe.OutcomeError {
		return
	}
	f.logger.WarnContext(ctx, "stage failed", slog.String("stage", s.Statement()), slog.Any("error", end.Err))
}
```


`Observer` (`StageStart`, `StageEnd`) is told of each stage a provider runs, as it starts and once as it ends, whether it succeeds, fails or panics.

- **Return the stage's context.** `StageStart` returns the context the stage runs under (`ctx`, or `ctx` with a span or a start time); `StageEnd` gets that context back.
- **Be safe for concurrent use.** Both methods run on the request's goroutine, but for the catalog check's read (`OperationCheck`), which runs on a goroutine of its own.
- **Neither block nor panic.** An observer that panics panics the request, and the provider still leaves nothing held.
- **A nil `Observer` is none.** A typed nil pointer is an observer whose methods are called.

A transaction the application began and wrapped (`quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`), or a follower read (`quarrycrdb.FollowerRead`), settles without the provider, so its commit and rollback are not reported.

## What a stage holds

No field holds a value the request binds.

| Type | Holds |
|---|---|
| `Stage` | `Provider` (`sqlite`, `postgres`, `cockroachdb`), `Table` (empty for a transaction's own begin, commit or rollback), `Operation`, `Attempt` (1, and 2 on for each retry under `core.RetryPolicy`), `Reader` (the stage ran on the provider's reader handle), and its `StageDescription` |
| `StageDescription` | `Name`; `Relation`, the relation field of an include or an expansion; `Params`, the Go types of the values it binds, never the values; `Statement()`, the name a failure of the stage carries |
| `StageEnd` | `Rows` and `Err`: how a stage ended. `Err` is the cause, never the `*quarryerr.StatementError` that names the stage. `Outcome()` is which of a closed set it was |

- **`Operation`** is the request a stage is part of.
  - The verbs a resource serves a client: `OperationList`, `OperationFacets`, `OperationGet`, `OperationCreate`, `OperationReplace`, `OperationUpdate`, `OperationDelete` and `OperationRestore`. The root package re-exports `Operation` and these eight (`quarry.OperationList` … `quarry.OperationRestore`), which `quarry.Operations` takes.
  - Requests only a stage reports: `OperationQuery`, `OperationUpdateBatch`, `OperationCount`, `OperationExists`, `OperationTransaction` and `OperationCheck`.
- **`StageName`** is a closed set, `StagePage` … `StageConstraints`, tabled per provider in the [guide](../docs/operations/observability.md): `StageAcquire` (the wait for a PostgreSQL pool connection), `StageEstimate`, `StageFacets`, `StageGroups`, `StageInclude`, `StageExpand`, `StageQuery`, `StageCount`, `StageCurrent`, `StageConflict`, `StageLock`, `StageOwner`, `StageRelations`, `StageTouch`, `StageReread`, `StageInsert`, `StageDelete`, `StageKeys`, `StageBegin`, `StageSnapshot`, `StageSavepoint`, `StageReleaseSavepoint`, `StageRollbackToSavepoint`, `StageRollback`, `StageCommit`, `StageCatalog` and `StageConstraints`.
- **`DescribeStage`** builds a `StageDescription` from the values a statement binds, each by its type with struct tags left out, `"nil"` for a nil value or a nil pointer.
- **`StatementName`** is the name a failure of a stage carries (`quarryerr.StatementError.Statement`): its name, then its relation (`include tags`).
- **`Outcome`** is a closed set a metric's label can take: `OutcomeOK`, `OutcomeError`, `OutcomeCanceled`, `OutcomeTimeout`, `OutcomeNotRun` and `OutcomePanicked`. A stage's `Err` is text of the driver's, which no label should.
- **`ErrStageNotRun`** is a stage of a pipelined batch whose result was never read because another stage of it failed.
- **`ErrStagePanicked`** is a stage a panic unwound. The panic goes on to the caller.

## When it fails

- **Requests stall:** an `Observer` that blocks holds the request, and in a transaction its connection. Make both methods return at once; hand slow work to a buffered channel that drops when full.
- **A request panics in `StageStart` or `StageEnd`:** the observer panicked. The provider rolled back and released what the request held; fix the observer.
- **A stage's `Err` is `ErrStageNotRun`:** an earlier statement of the same pipelined batch failed, and the request's error names that one.

## Security

`Stage` and `StageDescription` hold no bound value and no SQL. `Params` are Go types written without struct tags, which can hold a secret such as a default. The one bit of a request's values a description discloses is that a nullable value bound was NULL (`"nil"`).

`StageEnd.Err` is the driver's error, which can quote a value the database refused. Redact it before logging it where the values are sensitive.

## Code map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`observe.go`](observe.go) | `Observer`, `Stage`, `Operation` and its constants, `StageName` and its constants, `StageDescription`, `DescribeStage`, `StatementName`, `StageEnd`, `ErrStageNotRun`, `ErrStagePanicked` |
| [`outcome.go`](outcome.go) | `Outcome`, its constants and `StageEnd.Outcome` |
| [`multi.go`](multi.go) | `Multi` |
| [`multi_test.go`](multi_test.go) | The order `Multi` tells its observers in, and each error's outcome |
| [`observe_test.go`](observe_test.go) | `DescribeStage`'s parameter types and a stage's `Statement()` |

- **Dependencies.** The package depends on no other quarry package, so the provider contract (`internal/backend`), the providers and the root package share its types. Its one import is `github.com/ashtonian/pkg/gowalker`, which writes a parameter's Go type without its struct tags (`DescribeStage`).
- **Tests elsewhere.** The providers' reporting of their stages is tested against a recording observer in `quarrysql/observe_test.go`, `quarrypgx/observe_integration_test.go`, `quarrycrdb`'s retry, snapshot and ambiguous-commit integration tests and `internal/apitest/build/observe_test.go`. The shipped observers are held to it in [`internal/observertest`](../internal/observertest/).
