# quarry/quarryotel

Traces what a quarry provider runs with OpenTelemetry: a span for each stage, under the span of the request's context.

```sh
go get github.com/ashtonian/quarry/quarryotel@latest
```

```go
db, err := quarrypgx.Open(ctx, cfg.Postgres, quarrypgx.Observer(quarryotel.New(tracerProvider)))
```

A list with an included relation, in one snapshot on SQLite, traces as:

```text
GET /api/devices
├── list begin
├── list page
├── list include tags
└── list commit
```

Each span carries the stage's fields as `quarry.*` attributes, and a failed stage's error as its status. The tracer provider sets the sampling, the clock and the exporter.

## Where to start

- **What a span holds**, why a batch's spans overlap, and how a driver's spans nest: [observe stages](../docs/operations/observability.md#traces).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryotel). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## When it fails

- **Stage spans are root spans:** the context the request was given holds no span. Pass the handler's own context to `List`, `Update` and the rest, not one of `context.Background()`.
- **No spans at all:** the tracer provider samples none, or is OpenTelemetry's no-op.

## Security

A span names tables, relations and the Go types of what a statement binds, never the values. A failed stage's status is the driver's error, which can quote a value the database refused: redact it in the exporter where the values are sensitive.

## Code map

| File | Responsibility |
|------|----------------|
| [`quarryotel.go`](quarryotel.go) | The observer, and the names of the tracer and a span's attributes |
| [`release.go`](release.go) | The module's version, which its spans' instrumentation scope carries |
| [`quarryotel_test.go`](quarryotel_test.go) | The span of each kind of stage, its parent and its status |

[`internal/observertest`](../internal/observertest/) holds the spans to the stages SQLite and PostgreSQL report.
