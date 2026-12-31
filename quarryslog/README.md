# quarry/quarryslog

Logs what a quarry provider runs through `log/slog`: one record a stage, with its table, operation, statement, attempt, duration, rows and error.

```sh
go get github.com/ashtonian/quarry/quarryslog@latest
```

```go
db, err := quarrysql.Open(ctx, cfg.SQLite, quarrysql.Observer(quarryslog.New(logger)))
```

```text
level=DEBUG msg="quarry stage" provider=sqlite table=devices operation=list stage=page attempt=1 reader=false params=1 param_types=[string] duration=412µs rows=25 outcome=ok
```

A stage that succeeded is logged at `Debug` and one that failed at `Warn`; `SuccessLevel` and `FailureLevel` set each. `Clock` sets what a stage is timed by.

## Where to start

- **What a record holds**, and how to log beside metrics and traces: [observe stages](../docs/operations/observability.md#logs).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryslog). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## When it fails

- **No records:** the logger's level is above the observer's. A success needs a handler enabled at `Debug`, or `SuccessLevel(slog.LevelInfo)`.
- **Requests slow down as logging is turned up:** the request waits for its record to be written. Give the logger a handler that buffers.

## Security

A record names tables, relations and the Go types of what a statement binds, never the values. Its `error` is the driver's, which can quote a value the database refused: redact the attribute in the handler (`slog.HandlerOptions.ReplaceAttr`) where the values are sensitive.

## Code map

| File | Responsibility |
|------|----------------|
| [`quarryslog.go`](quarryslog.go) | The observer, its options and the names of a record's attributes |
| [`quarryslog_test.go`](quarryslog_test.go) | What each kind of stage writes, and at which level |
| [`example_test.go`](example_test.go) | The runnable example of the API reference |

[`internal/observertest`](../internal/observertest/) holds the records to the stages SQLite and PostgreSQL report.
