# Database workload

The corpus's workload ([`internal/corpus/plans/workload*.go`](../../internal/corpus/plans/)) holds quarry's SQL to the plans each engine runs it with, on a dataset large enough that a planner prefers an index where one serves. `TestWorkload` runs it on every provider (`quarrysql`, `quarrypgx`, `quarrycrdb`), in the integration jobs CI runs on every change to them (PostgreSQL, CockroachDB), and `BenchmarkWorkload` times it in the benchmark job.

**The catalog** ([`workload_data.go`](../../internal/corpus/plans/workload_data.go)):

- 4 tenants, each with 6,000 products, 50 suppliers and a vocabulary of 2,500 tags, of which its products carry the first 20.
- A product belongs to a supplier, has none to two of those tags through `wl_product_tags`, and carries a document of attributes (a color, a size, labels and its own sku, so every document is distinct).
- A product has a column of each [value type](../reference/value-types.md) that some engine filters, sorts or reads in a form of its own, in the column type that page names for the engine and `TEXT` on SQLite:

  | Column | Go type | PostgreSQL and CockroachDB | Holds | Index, led by the tenant |
  |---|---|---|---|---|
  | `released_on` | `rowtype.Date` | `DATE` | A day of the four years before the first creation time | `released_on, id` |
  | `cutoff` | `rowtype.LocalTime` | `TIME` | A minute of the day | `cutoff, id` |
  | `cost` | `decimal.Decimal` | `NUMERIC` | 0 to 99.9999, to four places | `cost, id`; on SQLite `parse_decimal_key(cost), id` |
  | `lead_time` | `rowtype.Interval` | `INTERVAL` | 1 to 90 days, some of 30, 60 and 90 written in months, which a filter holds equal | `lead_time, id`; on CockroachDB `(lead_time::DECIMAL), id`, on SQLite `parse_interval_key(lead_time), id` |
  | `source_ip` | `rowtype.Inet` | `INET` | A host of the blocks reserved for documentation | `source_ip, id` |
  | `external_id` | `uuid.UUID` | `UUID` | An id of its own for every product | `external_id, id` |

  Each index serves a filter on its column, and a sort where the type has one: an interval and an address have none.
- Every value derives from a hash of the row's id, so every run on every engine holds the same rows.

The indexes are those the [index guidance](../operations/indexes.md) leads to:

- A tenant-led index per sort with the key last.
- The foreign keys.
- An index for each typed column, by the expression quarry compares it by.
- The pair table both ways.
- The document's GIN (`jsonb_path_ops`, PostgreSQL) or inverted (CockroachDB) index.

PostgreSQL's text sort indexes take `pg_c_utf8` and its nullable sort indexes `NULLS LAST`. Name and rating each have a second index for the sort that turns to the newest first within them, `created_at DESC`.

Seeding ends with `ANALYZE` (`VACUUM (ANALYZE)` on PostgreSQL, so index-only scans skip the heap). On CockroachDB the workload's tables, like every table `sqlBackend.create` makes, collect no statistics of their own (`sql_stats_automatic_collection_enabled = false`), so their plans read the seed's `ANALYZE` alone. An automatic collection that finished after it once recorded the tables all but empty, and every plan judged after it read 1-row estimates.

The tag table holds a catalog's vocabulary rather than the few tags in use because a planner reads a table of a page or two whole, once for each row of a loop, where it reads a larger one by key. With 20 tags a tenant, PostgreSQL 17 and 18 scanned `wl_tags` once for each product of an include's page and SQLite once for each owner. At 2,500 both read it by its key, as they would in production.

**The cases** ([`workload_cases.go`](../../internal/corpus/plans/workload_cases.go)) are what a catalog API serves:

- Pages by creation time, by name, by rating (nullable float), by price over a range, the next page by cursor, by a supplier's country (belongs-to) and by a tag (many-to-many).
- Pages past a cursor by rating and by name or rating then newest first, near the start of the list, near its end, and among the products with no rating. Each has the budget of a first page on PostgreSQL, so a seek that reads the rows before the cursor fails it.
- Pages by a range of dates, of times of day and of costs, each in its own order, and by a lead time, an address and a set of UUIDs.
- Pages by a document member's set and an array member's elements, each a common set and one no row holds.
- The key order with its total.
- Facets by status, supplier and tag.
- The tags included on a page.
- A patch of one product and a patch of twenty.
- A patch of the tags of five hundred products chosen by a filter, and of no column of theirs.
- A create of one product and a create of ten, every column a client writes named in the body. The pgx providers bind one row and several each in a form of its own.

Lists and facets read tenant 2, patches write tenant 3, creates add to tenant 4.

For every case, on every provider:

1. quarry's answer (page ids, whether more follow, the total, includes, facet buckets, the rows an update left, the rows a create stored) equals the one in [`testdata/workload.json`](../../testdata/workload.json): every provider answers alike.
2. Hand-written statements for that engine, as a developer writes them against these indexes, answer the same.
3. Every statement quarry sends for it (page, count, facets, include, lock, owner) has its plan read and judged against the case's budget on that engine. A create's inserts read no table, so they have no plan to judge.
4. quarry's request makes no more allocations than the case's [allocation budget](#allocation-budgets) on that engine.
5. On PostgreSQL and CockroachDB, quarry's request makes the round trips and the pool acquires of the case's [traffic budget](#round-trip-budgets).

## Plans and budgets

| Engine | Plans read | Rows read |
|---|---|---|
| SQLite | `EXPLAIN QUERY PLAN`: `SEARCH` reads through an index, `SCAN` reads a table or index whole (a co-routine's, a materialized view's or a virtual table's reads none), `USE TEMP B-TREE` sorts | Not reported |
| PostgreSQL | `EXPLAIN (ANALYZE, BUFFERS OFF, FORMAT JSON)`, twice: `custom`, and the plan the plan cache runs, `cached` or `cached-generic` (`pg_prepared_statements.generic_plans`) | The rows each table scan produced and filtered out, times its loops, but the largest loop of a read of each lookup table |
| CockroachDB | `EXPLAIN ANALYZE`, `custom` and the plan cache's under `plan_cache_mode` `auto` (`plan type: generic` names a generic plan) | KV rows decoded, but those of a join that fetches again the rows its input read (an index join, or a generic plan's lookup join into the same table) and the largest scan of each lookup table |

More on each engine's plans:

- SQLite:
  - A read names its table's alias, which the statement's `FROM` and `JOIN` clauses resolve to the table.
  - SQLite joins by nested loops, the reads under one plan step its loops from the outermost in, so a read after another under the same step, or under a correlated subquery, is repeated for each row around it.
  - A `SCAN` or `SEARCH` the judge does not recognize fails the case.
- PostgreSQL:
  - `custom` is the plan as the statement's first runs plan it for their arguments.
  - The plan cache runs its plan once the statement has run prepared five times, as on a pgx connection that caches its statements.
  - A scan of more than one loop is repeated.
- CockroachDB:
  - Arguments are written as literals of the parameter types the prepared statement declares, since CockroachDB's `EXPLAIN` takes no placeholder.
  - A lookup join into a lookup table reads it once for each row of its input, and counts.

A budget ([`wlBudget`](../../internal/corpus/plans/workload_plans.go)) is what one statement's plan may do on one engine; CockroachDB takes PostgreSQL's unless the case names its own. The zero budget reads every table through an index, never sorts, and bounds no rows:

| Field | Meaning |
|---|---|
| `indexes` | Indexes the plan must read through |
| `seeks` | On SQLite, which reports no rows: the reads the plan must make, each an index and the terms that bound it, `wl_products_rating (tenant_id=? AND rating>?)`. A seek read as a filter still reads through the index, from the tenant's first row |
| `full` | Tables (or aliases) it may read whole, each with why |
| `sorted` | Why it may sort; empty, an index order must serve it |
| `rows` | The most rows it may read, on an engine that reports them: every table's rows, a lookup table's beyond its one read included, so a plan that reads a lookup table for each row of its input counts the table's size for each |
| `estimates` | Why a node's estimate may stray more than 10x from the rows it produced (counts under 10 compare as 10); empty, none may. Nodes a limit may stop early, and generic plans, are not judged |

Under `full`, each lookup table, `wl_suppliers` and `wl_tags`, may be read whole once a statement: its size is the catalog's, not the page's, so one read costs the same however much the request reads. A lookup table read whole again for each row of a loop is a full read the budget must name.

A budget is structural: index use, whole reads, sorts and row counts, never timings. A plan that gets worse changes one of them.

## Allocation budgets

Each case names, for every engine, the most allocations quarry's request may make (`wlCase.allocating`). They are counted with `testing.AllocsPerRun` as the fewest of five runs, each after one that warms the request's caches. CockroachDB takes PostgreSQL's unless the case names its own.

- A request allocates for what it parses and answers — its page, its count, its facet buckets — so its count is flat in the table's size. One that allocates for each row it reads, of the 6,000 a tenant holds, overruns its budget many times over.
- Each budget is the most a case allocated with and without the race detector (every integration target runs with it, and it adds allocations), plus a quarter, rounded up to 50: a request's own variation stays under it, a cost per row read never does.
- `testing.AllocsPerRun` counts the whole process's allocations, so a pool's health check or another goroutine's work that lands in a run adds to that run's count. Such work only ever adds, so the fewest of the five is the request's own, where an average would carry it.

Every run logs each case's count (`<case>: N allocations a request on <engine>`), with `-v` or on failure.

## Round-trip budgets

Each case names, for PostgreSQL and CockroachDB, the round trips quarry's request makes and the connections it acquires from the pool (`wlCase.sending`). CockroachDB takes PostgreSQL's unless the case names its own. SQLite, where a statement is a function call, has neither.

- **A round trip** is a read that follows a write on a connection: one wait for the server's answer, however many statements the write carried. It is counted on the wire, by the connection the pool dials.
- **An acquire** is counted by the pool itself (`pgxpool.Stat.AcquireCount`).
- **The count is what a request costs once its connection is warm.** It is taken on a connection just used that has prepared the request's statements. A statement's first preparation on a connection, and the pool's ping of a connection idle for a second, are each one more, and neither is in the budget.
- **It is the least of five runs**, each straight after one that warms the connection. The pool may hand out a connection it has kept idle ahead of the one just released, whose ping and preparations only add.
- **The budget is what the request takes, no more and no less.** A change that saves a round trip lowers the budget in the same commit, so the next change cannot give it back unseen.

`update/tags-filter` makes two updates a run, and its budgets are for both.

A case's pool is counted because the workload asks for it: `kit.Metered` puts a `kit.TrafficMeter` in the `kit.Variant` the provider's tests open a database from, and they dial the pool through its wire (`dbtest.Wire`). Every other corpus case leaves it nil and runs on the pool as it was.

Every run logs each case's count (`<case>: N round trips and N acquires a request on <engine>`), with `-v` or on failure.

## Running and reading

```bash
# from the repository root, for each provider (PostgreSQL and CockroachDB read their DSN variables)
go test -tags=integration -run TestWorkload ./quarrysql/
QUARRY_WORKLOAD_PLANS=/tmp/plans go test -tags=integration -run TestWorkload ./quarrypgx/   # keep every plan
go test -tags=integration -run '^$' -bench BenchmarkWorkload -benchmem ./quarrycrdb/
```

- `QUARRY_WORKLOAD_PLANS=<dir>` writes every plan judged to `<dir>/<engine>/<case>.<statement>.<kind>.txt`: a first line `rows read: N, of lookup tables: N, sorts: n, generic: bool` (rows `-1` on SQLite, which reports none), a summary a line a node, then the plan as the engine printed it. The benchmark job keeps them in its artifact under `integration/<package>/plans/`.
- `BenchmarkWorkload` judges each case as `TestWorkload` does, so a plan regression fails the benchmark job too, then times `BenchmarkWorkload/<case>/quarry` (parsing the request and answering it through the resource, as a handler does) and `BenchmarkWorkload/<case>/sql` (the hand-written statements, scanned with `database/sql`). `benchstat old/benchmarks.txt new/benchmarks.txt` compares two runs case by case; `/quarry` beside `/sql` in one run is quarry's cost over the statements a developer writes, on the same database.
- Each timed run carries the pprof labels `case` and `path`: `go tool pprof -tagfocus=path=quarry cpu.pprof` keeps quarry's requests, `-tagfocus=case=list/tag` one case, `-tagfocus=path=sql` the hand-written statements. Seeding and plan judging carry no label, so `-tagfocus` leaves them out. pprof keeps only the last of several `-tagfocus` flags: keep one case's quarry requests with `-tagfocus='case=^list/tag$' -tagignore='path=^sql$'`.
- Read CPU profiles from a Linux run. A macOS CPU profile can invent a cost: the timer wakeups each pgx flush makes, which end in a `pthread_cond_signal` syscall there and a futex wake on Linux, took 56% of quarry's labelled client CPU on PostgreSQL on macOS and 1.8% with the same code built for Linux ([ashtonian/pkg#470](https://github.com/ashtonian/pkg/issues/470)).
  - Build the test binary for Linux, from the repository root as the commands above run, for example on an arm64 host: `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -tags=integration -o /tmp/p.test ./quarrysql/`.
  - Then run it in a container over the repository with the provider's directory as its working directory: `docker run --rm -v /tmp:/bin-dir:ro -v "$(git rev-parse --show-toplevel)":/src:ro -v /tmp/out:/out -w /src/quarrysql debian:trixie-slim /bin-dir/p.test -test.run '^$' -test.bench BenchmarkWorkload -test.benchmem -test.cpuprofile /out/cpu.pprof`.
  - Allocation counts do not depend on the OS, so an allocation profile read on macOS holds.
- Allocation profiles carry no labels: `go tool pprof -sample_index=alloc_space -focus='plans\.BenchWorkload\.func' allocs.pprof` keeps the timed requests' allocations; `allocs/op` in `benchmarks.txt` is per request.
- SQLite's workload runs through `quarrysql`'s statement cache, as `Open` does. `QUARRY_SQLITE_STATEMENT_CACHE_SIZE=0` runs it without, so one binary, run alternately with each setting, is the cache's A/B ([statement cache](../operations/sqlite.md#statement-cache)).
  - SQLite's own costs read from the profile: `_sqlite3LockAndPrepare` is a statement's compile, under `Xsqlite3_prepare_v3` its first and under `_sqlite3Reprepare` its second with the values bound, and `_dbMallocRawFinish` an allocation the connection's lookaside could not serve.
  - Sum a frame over every node in focus, `go tool pprof -top -nodefraction=0 -tagfocus=path=quarry -focus=_sqlite3Reprepare cpu-*.pprof` (the `Showing nodes accounting for` total).
  - Divide by the requests the run made, the sum of the iterations `benchmarks.txt` reports: a run times each case for as long as it takes, so a faster side runs more of them.

## When it fails

- **`reads no row through <index>`, `reads <table> whole`, `sorts its rows`, `reads more rows than its budget`, or `<node> estimated N rows, produced M`**: a plan regression; the message prints the plan.
  - Check, in order, whether the SQL quarry renders for the case changed (`git log` on `filter/` and the provider's dialect), whether the engine changed (CI's image, the Makefile's `QUARRY_CRDB_IMAGE`), and whether the dataset or its statistics changed (`wlSeed`).
  - On CockroachDB, a plan whose scans are estimated at 1 row (`estimated row count: 1 (100% of the table; stats collected N seconds ago)`) read statistics other than the seed's. Check that the table was created through `sqlBackend.create`, and `SHOW CREATE TABLE` shows `sql_stats_automatic_collection_enabled = false`. `SHOW STATISTICS FOR TABLE` names the collection the plan read (`__auto__` is automatic, a null name is an `ANALYZE`).
  - A plan that is right and different takes a new budget in `workload_cases.go` with its reason (`sorted`, `full`, `estimates`).
  - A plan that is worse is a defect in what quarry renders, fixed there.
  - A plan that flips between runs sits on a cost boundary: change the case so it does not, never loosen the budget to cover both.
- **`quarry's answer`** differs: quarry's semantics changed. If intended, `go test -tags=integration -run TestWorkload ./quarrysql/ -update` rewrites `testdata/workload.json` from SQLite's answers, and every other provider must then answer alike.
- **`the hand-written statements answer otherwise than quarry`**: one of the two is wrong; find which before anything else, and never rewrite the golden answers for it.
- **`has no golden answer`**: a new case; record it with `-update` as above.
- **`quarry's allocations a request on <engine>`**: the request allocates more than its budget.
  - Profile that case alone, every allocation counted: `go test -tags=integration -run 'TestWorkload/<case>$' -memprofile mem.pprof -memprofilerate 1 -o p.test ./<provider>/`, then `go tool pprof -sample_index=alloc_objects -focus=wlAllocations -top p.test mem.pprof`.
  - An allocation in every row read (a value decoded, boxed or copied per row, a set searched by text) is a defect in that code.
  - A cost the request rightly gained (a new facet, a wider page) takes a new budget, measured with and without `-race` as above.
- **`names no allocation budget on <engine>`**: a case without `.allocating(…)`, or one without that engine's.
- **`quarry's round trips and acquires a request on <engine>`**: the request waits for the server, or for the pool, more or fewer times than its budget.
  - More: find the send that was added. [`pgx-transport.md`](pgx-transport.md) says which statements share a batch, and a batch whose answer Go needs before it can send the next is a round trip.
  - Fewer: lower the budget to the count, in the commit that saved it.
- **`names no round-trip budget on <engine>`**: a case without `.sending(…)`.
- **`the engine opened its pool without the meter`**: the provider's `openCorpusDB` does not put its pool on `Variant.Meter`.
- **`the cockroachdb engine reads plans through SimpleQuery`**: the provider's test wires no `SimpleQuery` ([`pgxtest.SimpleQuery`](../../internal/pgxconn/README.md#test-support)).

## Adding a case

Add it to `wlCases` with its quarry request, the hand-written statements for each engine, a budget per engine, an [allocation budget](#allocation-budgets) per engine and a [round-trip budget](#round-trip-budgets) for PostgreSQL and CockroachDB.

- A list or facet reads the reader tenant, which nothing writes.
- An update writes the writer tenant's rows that no other case reads or writes, since the benchmark leaves a timed update's rows as its last run wrote them.
- A create adds to the creator tenant, takes its ids from `wlNewIDs` and comes after every case with a plan budget, since each run leaves more rows in the table. Its inserts read no table, so it names no statements and no plan budget.

Run `TestWorkload` on SQLite with `-update`, then on every other provider, and read each plan (`QUARRY_WORKLOAD_PLANS`) before writing its budget: a budget records a plan someone read and accepted, with the reason for anything it allows.
