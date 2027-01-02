# quarry/quarryprom

Measures what a quarry provider runs with Prometheus: how long each stage took, and the rows it read or changed.

```sh
go get github.com/ashtonian/quarry/quarryprom@latest
```

```go
stages, err := quarryprom.New(registry)
if err != nil {
	return err
}
db, err := quarrypgx.Open(ctx, cfg.Postgres, quarrypgx.Observer(stages))
```

- **`quarry_stage_duration_seconds`** is a histogram and **`quarry_stage_rows_total`** a counter, both by provider, table, operation, stage, relation, reader and outcome.
- **Labels are bounded.** Each takes its values from the application's schema or a closed set, so requests add no series.
- **`Buckets`** sets the histogram's bounds, ascending, and `Clock` what a stage is timed by.
- **A prefix or labels of the application's own** come from the registerer: `prometheus.WrapRegistererWithPrefix`, `prometheus.WrapRegistererWith`. A label also [tells two databases of one kind apart](../docs/operations/observability.md#prometheus).

## Where to start

- **Each label's values**, and what the metrics leave to the application: [observe stages](../docs/operations/observability.md#prometheus).
- **Pool saturation**, with the queries that show it: [the example server's metrics](../docs/operations/example-server.md#metrics).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryprom). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## When it fails

- **`New` returns `duplicate metrics collector registration attempted`:** the registry already holds an observer's metrics. Give one observer to every provider, or, for two databases of one kind, [label each one's](../docs/operations/observability.md#prometheus).
- **`quarry_stage_rows_total` grows and the histogram does not:** another observer returned a context that does not derive from the one it was given, so the stage's start was lost.

## Security

The labels name the application's tables and relations. None holds a value, a key, a tenant or an error's text.

## Code map

| File | Responsibility |
|------|----------------|
| [`quarryprom.go`](quarryprom.go) | The observer, its options, and the names of the metrics and labels |
| [`quarryprom_test.go`](quarryprom_test.go) | The exposition of measured stages, and what `New` refuses |

[`internal/observertest`](../internal/observertest/) holds the metrics to the stages SQLite and PostgreSQL report, and the labels to sets that do not grow with the requests.
