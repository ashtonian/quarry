# Run quarry in production

What quarry does and does not do at run time, with the page that covers each part. Start here before putting a quarry server into production.

- **Logs and metrics.** quarry is a library: it writes no logs or metrics but through the observer a provider is opened with. It ships one each for `log/slog`, Prometheus and OpenTelemetry ([observe stages](observability.md#the-shipped-observers)).
- **Goroutines.** The one goroutine it starts is the catalog check's read, one per read and bounded by the catalog timeout. It runs apart from the request that started it so that it answers every request waiting on it ([the catalog check](catalog-check.md)).
- **Stages.** A provider opened with an observer (`quarrysql.Observer`, `quarrypgx.Observer`, `quarrycrdb.Observer`) reports each statement it runs, and each that begins or settles a transaction, as a stage ([observe stages](observability.md)). A stage is reported under its operation, its name and its relation (closed sets of constants, and the schema's relation fields). Its `Statement()` is the name a failure of it carries. The report holds its parameters' types and never their values, the rows it read or changed and its error.
- **Deadlines, pools and tracing.** A provider runs on the database handle the application or the provider's `Open` opened, under the request's context, so deadlines, pool limits and tracing are the application's ([quarrysql operations](sqlite.md), [quarrypgx operations](postgresql.md), [quarrycrdb operations](cockroachdb.md), [quarryprovider operations](../../quarryprovider/README.md#operations)).

**Every request is bounded** by the [parser limits](../reference/parser-options.md), and its cost by `MaxCost` ([query costs](limits.md)).

Open the provider and build each resource on it once, at startup, and share them ([concurrency and ownership](concurrency.md)). Close the database after the server has drained.
