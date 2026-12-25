# quarry/observe

## Overview

What a quarry provider reports of each stage it runs: every statement a request sends, and every statement that begins or settles a transaction or a savepoint. quarry writes no logs or metrics of its own. An application implements `Observer` for its logs, metrics and traces and gives it to the provider it opens, which reports to it the stages of every resource on it, in a transaction (`quarry.Resource.In`) or not, and of every transaction it begins (`quarry.Provider.Begin`).

```go
type logObserver struct{ logger *slog.Logger }

func (o logObserver) StageStart(ctx context.Context, s observe.Stage) context.Context {
	return ctx
}

func (o logObserver) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	if end.Err == nil {
		return
	}
	o.logger.WarnContext(ctx, "stage failed",
		slog.String("table", s.Table),
		slog.String("operation", string(s.Operation)),
		slog.String("stage", s.Statement()),
		slog.Any("error", end.Err))
}

db, err := quarrysql.Open(ctx, cfg.SQLite, quarrysql.Observer(logObserver{logger}))
```

The [observing stages guide](../docs/operations.md#observing-stages) lists the stages each provider runs for each operation, when a pipelined batch's stages overlap, and what a stage's failure holds. The [example server](../examples/server/metrics.go) counts and times every stage with Prometheus.

The package depends on no other quarry package, so the provider contract (`internal/backend`), the providers and the root package share its types. The root package re-exports `Operation` and the eight operations a resource serves a client (`quarry.OperationList` … `quarry.OperationRestore`), which `quarry.Operations` takes; every other name is this package's.

## Configuration

None. A provider takes its observer when it is opened: `quarrysql.Observer`, `quarrypgx.Observer` and `quarrycrdb.Observer`. A provider opened without one reports nothing.

## External Dependencies

`github.com/ashtonian/pkg/gowalker`, which writes a parameter's Go type without its struct tags (`DescribeStage`).

## API

- `Observer` (`StageStart`, `StageEnd`): told of each stage a provider runs, as it starts and once as it ends, whether it succeeds, fails or panics.
  - `StageStart` returns the context the stage runs under (`ctx`, or `ctx` with a span or a start time); `StageEnd` gets that context back.
  - Both run on the request's goroutine, but for the catalog check's read (`OperationCheck`), which runs on a goroutine of its own.
  - An `Observer` must be safe for concurrent use and must neither block nor panic; one that panics panics the request, and the provider still leaves nothing held.
  - A nil `Observer` is none; a typed nil pointer is an observer whose methods are called.
  - A transaction the application began and wrapped (`quarrysql.Tx`, `quarrypgx.Tx`, `quarrycrdb.Tx`), or a follower read (`quarrycrdb.FollowerRead`), settles without the provider, so its commit and rollback are not reported.
- `Stage`: `Provider` (`sqlite`, `postgres`, `cockroachdb`), `Table` (empty for a transaction's own begin, commit or rollback), `Operation`, `Attempt` (1, and 2 on for each retry under `core.RetryPolicy`), `Reader` (the stage ran on the provider's reader handle), and its `StageDescription`. No field holds a value the request binds.
- `Operation`: the request a stage is part of. `OperationList`, `OperationFacets`, `OperationGet`, `OperationCreate`, `OperationReplace`, `OperationUpdate`, `OperationDelete` and `OperationRestore` are the verbs a resource serves a client; `OperationQuery`, `OperationUpdateBatch`, `OperationCount`, `OperationExists`, `OperationTransaction` and `OperationCheck` are requests only a stage reports.
- `StageName`: a closed set, `StagePage` … `StageConstraints`. `StageAcquire` is the wait for a PostgreSQL pool connection; `StageEstimate`, `StageFacets`, `StageGroups`, `StageInclude`, `StageExpand`, `StageQuery`, `StageCount`, `StageCurrent`, `StageConflict`, `StageLock`, `StageOwner`, `StageRelations`, `StageTouch`, `StageReread`, `StageInsert`, `StageDelete`, `StageBegin`, `StageSnapshot`, `StageSavepoint`, `StageReleaseSavepoint`, `StageRollbackToSavepoint`, `StageRollback`, `StageCommit`, `StageCatalog` and `StageConstraints` are tabled per provider in the [guide](../docs/operations.md#observing-stages).
- `StageDescription`:
  - `Name`.
  - `Relation`, the relation field of an include or an expansion.
  - `Params`, the Go types of the values it binds, never the values.
  - `Statement()`, the name a failure of the stage carries.
- `DescribeStage` builds a `StageDescription` from the values a statement binds, each by its type with struct tags left out, `"nil"` for a nil value or a nil pointer.
- `StatementName`: the name a failure of a stage carries (`quarryerr.StatementError.Statement`): its name, then its relation (`include tags`).
- `StageEnd` (`Rows`, `Err`): how a stage ended. `Err` is the cause, never the `*quarryerr.StatementError` that names the stage.
- `ErrStageNotRun`: a stage of a pipelined batch whose result was never read because another stage of it failed.
- `ErrStagePanicked`: a stage a panic unwound. The panic goes on to the caller.

## Build and test

From the quarry module directory:

```sh
go test -tags unit ./observe/
```

The tests cover `DescribeStage`'s parameter types (struct tags left out, `"nil"` for a nil value or pointer) and the name a stage's failure carries. The providers' reporting of their stages is tested against a recording observer in `quarrysql/observe_test.go`, `quarrypgx/observe_integration_test.go`, `quarrycrdb`'s retry, snapshot and ambiguous-commit integration tests and `internal/apitest/build/observe_test.go`.

## Operations

- *Health*: nothing to probe; the package holds no state.
- *Metrics and logs*: none of its own. An `Observer` is where an application's come from: count and time each `StageEnd` by `Stage.Provider`, `Stage.Operation` and `StageDescription.Name`, all bounded sets, never by `Table` alone if tables are many. `StageAcquire` is where PostgreSQL pool saturation shows.
- *Failure modes*:
  - Requests stall: an `Observer` that blocks holds the request, and in a transaction its connection. Make both methods return at once; hand slow work to a buffered channel that drops when full.
  - A request panics in `StageStart` or `StageEnd`: the observer panicked. The provider rolled back and released what the request held; fix the observer.
  - A stage's `Err` is `ErrStageNotRun`: an earlier statement of the same pipelined batch failed, and the request's error names that one.

## Security

`Stage` and `StageDescription` hold no bound value and no SQL: `Params` are Go types written without struct tags, which can hold a secret such as a default. The one bit of a request's values a description discloses is that a nullable value bound was NULL (`"nil"`). `StageEnd.Err` is the driver's error, which can quote a value the database refused; redact it before logging it where the values are sensitive.

## Code Map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`observe.go`](observe.go) | `Observer`, `Stage`, `Operation` and its constants, `StageName` and its constants, `StageDescription`, `DescribeStage`, `StatementName`, `StageEnd`, `ErrStageNotRun`, `ErrStagePanicked` |
| [`observe_test.go`](observe_test.go) | `DescribeStage`'s parameter types and a stage's `Statement()` |
