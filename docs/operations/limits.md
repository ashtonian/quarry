# Query costs and limits

How a request's cost is bounded: the parser's cost heuristic, what totals and facets cost, and the limits and timeouts the server sets.

## Parser cost

Parser cost is a rejection heuristic, not a database execution-time estimate. The default `MaxCost` is 50; an indexed relation condition costs 8, an unindexed one 80.

It prices a filter's conditions alone ([what totals and facets cost](../guides/lists.md#totals)):

- A total's count reads at most 10,000 rows (`quarry.DefaultTotalsUpTo`); `quarry.TotalsUpTo` sets another bound, and `quarry.TotalsUnbounded` counts every matching row.
- `quarry.EstimatedTotalsOnly` refuses exact totals.
- A request's facets, and its groups, each read at most 100,000 matched rows and one more (`quarry.DefaultMaxAggregatedRows`, or `quarry.MaxAggregatedRows`). One that matches more is refused with E2061, so the client narrows its filter. Within the bound the rows are read once and aggregated once per facet.

A condition costs as indexed on a field whose column an index quarry knows of serves. The schema document's `indexed` says the same of each filter field, so a client can price a filter before it sends one. These fields count:

- **Every column of the key**, however its field is tagged, since a primary key is an index.
- **The first column of a declared `quarry.Unique`**, or its first beside the tenant column on a resource that has one, since a list there binds the tenant. The constraint's later columns count as they did before it.
- **A field tagged `indexed:"true"`**, which describes an index you created and quarry is told of no other way. The tag creates no index and makes no scan cheap.

These need the tag, where you created an index that serves them:

- **A column of a `quarry.LiveUnique`.** Its index holds the live rows alone, so it serves no request with `include_deleted`, and a filter is priced the same whether or not its request reads deleted rows. Tag the field where an index serves the requests you take.
- **A field a column mapper reads through an expression**, which an index on the column may not serve.

Set limits deliberately for your endpoint. [Parser and generator options](../reference/parser-options.md) covers nesting, input size, filter condition/array sizes, pattern and search term length, written document depth, and cumulative copied-source bytes. List limits default to 50 with a maximum of 1000; patch schemas default to 50 operations. Keep database deadlines and resource limits independently of parser limits.

## A list in a URL

The HTTP server's header limit bounds a list request sent as a `GET`: the request line, and so its URL, counts among the headers. No parser option holds the length of the URL. `MaxInputSize` bounds the `filter` parameter, `MaxArraySize` a set and `MaxPatternLength` a search term; the lists of names (`fields`, `sort`, `facets`, `group_by`, `aggregate`, `group_sort`, `include`, `expand`) are read in time proportional to their length and refused at the first name the resource does not take.

`net/http` admits 1 MiB (`http.DefaultMaxHeaderBytes`) and 4096 bytes past what it is set to. Set `http.Server.MaxHeaderBytes` to the longest URL and headers your clients send; a longer request is answered 431 before any handler runs. The [example server](../../examples/server/README.md#configuration) sets 64 KiB.

A client with longer lists sends them [as a body](../reference/http-requests.md#the-same-request-as-a-post-body), which `MaxListBodySize` bounds apart from the headers.

## A write of many rows

One write reaches at most `MaxRows` rows, 500 unless the resource (`quarry.WriteLimits`) or the call (`quarry.WithLimits`) sets another, and runs in one transaction ([write limits](../guides/write-rules.md#write-limits)). Raising the bound holds that many row locks, and that much undo and replication work, until the one commit.

For a target with no ceiling, such as every row of a closed account, `Resource.Groups` commits every `MaxRows` rows and holds one group's locks at a time. It is not atomic ([targets past the bound](../guides/updates.md#targets-past-the-bound)):

- Give the walk a context that outlasts all its groups, or give each run of it a deadline and resume after the last key it reported. A deadline that ends a group rolls that group back and leaves the ones before.
- A walk reads each group's keys by the filter in key order, so an index that holds the filter's columns and then the key keeps a group's read at the group's size. Without one, each group reads from the last key on until it has found `MaxRows` rows that match.

## What a resource keeps

A bound resource keeps the SQL that depends on its declaration alone, so that a request binds its values and compiles nothing. The set is fixed, at most 13 statements for a resource, and no request adds to it:

- **A get of one key:** at most 8, by whether the scope names a tenant, whether it reads deleted rows and whether it locks the row.
- **The condition that selects a write's row:** at most 4, by whether the scope names a tenant and whether the write reaches deleted rows. An update, a soft delete and a restore of one key share them.
- **A create's insert:** 1, which serves any number of rows.

Everything else is compiled on each request, however often it repeats:

- A request with a mask, an include, an expansion or a filter, or of several keys.
- A request in a scope with governance or a policy.
- What an update writes, since a client chooses its members.
- An insert that skips conflicts or stamps a column by an expression.
- A get, or a write's condition, on a key or a tenant of an enum, or of any type but a string, a UUID and an integer.

What a resource keeps ends with the resource. A statement is compiled again when a check reads the catalog after it ([catalog check](catalog-check.md)), since CockroachDB's SQL depends on the columns' types.

## Server-side bounds

A request's context bounds the client's wait, not the server's work. When it ends while a statement runs on PostgreSQL or CockroachDB, pgx, under its default context handling, returns at once and closes the connection. It sends the server a cancel request for the statement first, on a connection of its own, and the pool opens a new connection for the next call.

The cancel request is best effort:

- A server it never reaches, because the process was killed, the network failed, or a proxy did not pass it on, runs the statement on until it ends or next writes to the client.
- So does one that refuses it (CockroachDB refuses cancel requests after too many unsuccessful ones).
- A session left in an open transaction between statements keeps its locks until the server notices the connection is gone.

A request with no deadline bounds nothing at all. Under load, each such statement holds a backend and its locks beside the new connection that replaced it.

Bound the server's side too, with the providers' settings `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout` and `transaction_timeout` ([`quarrypgx`](../../quarrypgx/README.md#configuration), [`quarrycrdb`](../../quarrycrdb/README.md#configuration)), which each connection of the pool and of the reader's sets as it starts:

```go
db, err := quarrypgx.Open(ctx, quarrypgx.Config{
	DSN:                             dsn,
	StatementTimeout:                6 * time.Second,
	IdleInTransactionSessionTimeout: 6 * time.Second,
	LockTimeout:                     2 * time.Second,
})
```

All are unset by default, which leaves the server's own. The DSN sets them too, and any other session parameter: pgx sends each key that is neither its own nor [a setting's](../../quarrypgx/README.md#dsn-keys) as a connection starts (`statement_timeout=6s` in a URL's query, or a `statement_timeout=6s` keyword). One set in both places is refused, so to give the writer's pool and the reader's different bounds, leave the setting unset and name the parameter in each DSN.


- `statement_timeout`: how long a statement may run before the server cancels it, which fails it with SQLSTATE `57014`, a `*quarryerr.StatementError` naming the statement; nothing retries it. Set it at or just above the longest deadline the application gives a request, so the server ends what the client has given up on. It bounds each statement, not a transaction, and the two databases treat a `COMMIT` differently:
  - PostgreSQL disables the timeout before it commits (`finish_xact_command` in `postgres.c`), so it never cuts a `COMMIT`'s commit work short: its deferred triggers and constraints, the commit record and a synchronous standby's acknowledgement run under the settle timeout alone.
  - A cancel request can reach a `COMMIT` too, an administrator's or the provider's own: a write's `COMMIT` is sent with its last statement, which the provider has the server cancel when the caller's context ends ([the last batch](../internals/pgx-transport.md#the-last-batch)).
  - On PostgreSQL one that reaches the server during the deferred triggers fails the `COMMIT` with `57014` and rolls it back, which the PostgreSQL provider reports as a refused commit, nothing kept.
  - One that reaches it while the commit waits for a synchronous standby commits locally and answers success with a `WARNING` (`canceling wait for synchronous replication`). pgx hands that only to a notice handler (`pgconn.Config.OnNotice`), so the write is reported applied, its replication unconfirmed.
  - CockroachDB times a `COMMIT` as it times any statement (`execStmtInOpenState` in `conn_executor_exec.go`), and answers one its timer cuts short with `57014` (`query execution canceled due to statement timeout`) whether or not the commit took effect, as it answers a `COMMIT` its `transaction_timeout` or a cancel request cuts short.
  - The CockroachDB provider reports a `COMMIT`'s `57014` as `quarry.ErrCommitUnknown`, CockroachDB's error under it, as it reports one the settle timeout cuts short: read the rows back before sending the write again.
  - On CockroachDB whichever of `statement_timeout` and the settle timeout is shorter ends a slow `COMMIT`, so neither has to sit below the other.
- `idle_in_transaction_session_timeout`: how long a session may sit in an open transaction between statements before the server ends the session, which rolls the transaction back and releases its locks; the transaction's next statement fails and the pool discards the connection. A write's own transaction sends its statements back to back; one the application holds (`Provider.Begin`, a wrapped `Tx`) waits on the handler between them, so set it above the longest such wait.
- `lock_timeout`: how long a statement may wait for one lock before the server cancels it, which fails it with `55P03`, a `*quarryerr.StatementError` naming the statement; nothing retries it. Set it below `statement_timeout` to tell a request that waited behind another's lock from a statement that is slow, and to fail it sooner. It bounds each wait, not their sum. PostgreSQL has it from 9.3 and CockroachDB from v21.2.
- `transaction_timeout`: how long a transaction may last, its statements and the waits between them together, where the two timeouts before it bound each alone. Set it above the longest transaction the application holds (`Provider.Begin`, `Provider.Transact`, a wrapped `Tx`); PostgreSQL has it from 17 and CockroachDB from v23.1, and the two enforce it differently:
  - PostgreSQL ends the session with `25P04`, so the pool discards the connection. A statement alone is a transaction too, so the shorter of this and `statement_timeout` ends it.
  - On PostgreSQL it runs through a `COMMIT`'s deferred triggers and constraints, and stops before the commit record is written. One it ends there kept nothing, but the lost session does not say so: the provider reports `quarry.ErrCommitUnknown`.
  - CockroachDB cancels the transaction with `57014` and releases its locks, and the session goes on. It times a transaction a `BEGIN` opened, and leaves a statement alone to `statement_timeout`.
- `client_connection_check_interval`: how often a running statement checks that its client is still connected, so a statement whose client went away without a cancel request ends within that interval rather than at `statement_timeout`. The DSN alone sets it. CockroachDB has no such setting.

On CockroachDB both timeouts are session variables; its cluster settings `sql.defaults.statement_timeout` and `sql.defaults.idle_in_transaction_session_timeout` set the defaults a connection's own value overrides. PgBouncer refuses a startup parameter it does not track (`track_extra_parameters`) or ignore (`ignore_startup_parameters`), so behind it leave the settings unset and set the timeouts on the role instead (`ALTER ROLE app SET statement_timeout = '6s'`), which the server applies to each session the pooler opens. The [example server](../../examples/server/README.md#configuration) sets both bounds just above its request timeout.
