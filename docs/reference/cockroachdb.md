# CockroachDB provider

How [`quarrycrdb`](../../quarrycrdb/README.md) runs a resource's requests on CockroachDB: the transactions each request takes and when one runs again, follower reads, where reads go with a reader, and each place CockroachDB answers differently from PostgreSQL with how quarry renders or refuses it. Read it to know what a request does to the cluster.

- **Settings** are in [`quarrycrdb`'s configuration](../../quarrycrdb/README.md#configuration).
- **Running it** is in [Operate quarry on CockroachDB](../operations/cockroachdb.md), and its errors in [CockroachDB errors](../operations/cockroachdb-errors.md).
- **PostgreSQL** runs over the same pgx transport: the [PostgreSQL provider](postgresql.md).

## How a request runs

```mermaid
sequenceDiagram
    participant H as HTTP handler
    participant R as quarry.Resource (on the provider)
    participant D as quarrycrdb database (retry policy)
    participant E as SQL executor (quarry/internal/sqlexec)
    participant C as pgx transport (quarry/internal/pgxconn)
    participant DB as CockroachDB (pgx pool)
    H->>R: Update(ctx, patch, target, Scope), or List(…, OneSnapshot())
    R->>E: the composed update or list, with its sink
    E->>C: Transact or Snapshot
    loop until it commits, fails otherwise, or runs out of attempts
        C->>D: an attempt (pgxconn.Config.Retry), its number in each stage
        D->>C: acquire, BEGIN, the batches, COMMIT
        C->>DB: statements
        DB-->>C: rows, or 40001 (restart transaction)
        C-->>D: ErrSerialization: jittered wait, the next attempt's sink reset
    end
    R-->>H: UpdateResult[T] (Changed, Unchanged, RelationRows), or the page
```

### Statements and rows

- Statements over the pgx transport (`quarry/internal/pgxconn`), which `quarrypgx` shares. Statement text and arguments come only from the resource's plans.
  - A connection taken from the pool (`Acquire`, the `acquire` stage) for each batch sent outside a transaction, and once per attempt of a write or a one-snapshot list.
  - Batches through `SendBatch`.
  - A write's `Begin` (a transaction of its own, once per attempt) or `Exec` of a savepoint (in a transaction the resource runs in).
  - A one-snapshot list's `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY` leading its first batch and its `COMMIT` ending its last.
- Rows scan through the resource's row contract (`quarryplan.RowScanner`), as on PostgreSQL ([quarrypgx's exit points](postgresql.md#how-a-request-runs)); a `JSONB` result column decodes through the checked JSON decoder.

## Supported CockroachDB

The CI job `quarry-cockroach` runs the integration tests and the corpus on CockroachDB v26.4.3, the release `make quarry-cockroach-up` pins by digest.

## Transactions and retries

The provider's transactions run at the session's isolation level, `default_transaction_isolation`, as quarrypgx's do on PostgreSQL: it sets none of its own. That is `SERIALIZABLE` unless the application chooses `READ COMMITTED`, which CockroachDB has enabled by default since v24.1 (`sql.txn.read_committed_isolation.enabled`), in the DSN (`default_transaction_isolation=read%20committed`, which pgx sends as a session parameter), the pool's `RuntimeParams`, or the role's or database's defaults.

An update keeps its guarantees at either level, so concurrent updates of one row lose no write:

- Its `Current` and `Lock` reads lock the rows they read (`FOR UPDATE`).
- Its counters and change predicate are evaluated in the `UPDATE` itself, against the row it writes.

Tested by [`TestUpdate_ReadCommittedKeepsEveryWrite`](../../quarrycrdb/isolation_integration_test.go), which also stamps the update's own `transaction_isolation` to show it is not raised.

### Retrying serialization failures

When CockroachDB cannot order a transaction among concurrent ones it aborts it with `40001` (`restart transaction`), at a statement or at `COMMIT`, and running the whole transaction again usually succeeds. Under `READ COMMITTED` it retries a conflicting statement itself, up to `max_retries_for_read_committed` times (100 by default), so `40001` reaches the provider rarely.

CockroachDB also runs a whole transaction again itself while it still holds all of its results. A write that quarry sends as one batch, its `BEGIN` and `COMMIT` in it, lets it do so as long as what the write returns fits `results_buffer_size` (16 KiB by default), and no abort reaches the provider ([`TestUpdate_OfOneBatchIsRetriedByCockroachDB`](../../quarrycrdb/retry_integration_test.go)).

quarry marks that failure `quarry.ErrSerialization`, on both pgx providers (PostgreSQL's `40001` and `40P01` too), and this provider retries on it alone, but for a one-snapshot list's `COMMIT` whose outcome is unknown, which it retries too.

| Where the write runs | On `40001` | What is kept | Tested by |
|---|---|---|---|
| A transaction of its own (`Create`, `Replace`, `Update`, `UpdateBatch`, `Delete`, `Restore`, on a pool) | Run again from its `acquire`, on a connection and in a transaction of its own, up to `max_attempts`, after a jittered wait | Nothing of an aborted attempt | [`TestUpdate_RetriesSerializationFailuresToSuccess`, `TestInsertAndDelete_RetrySerializationFailuresToSuccess`, `TestUpdate_RetriesRelationMembershipPatches`, `TestUpdateBatch_RetriesSerializationFailuresToSuccess`, `TestUpdate_RetriesReportEachAttemptsStages`, `TestUpdate_StopsAtItsAttempts`, `TestUpdateBatch_StopsAtItsAttempts`](../../quarrycrdb/retry_integration_test.go) |
| A one-snapshot list on a pool (`List` with `quarry.OneSnapshot`) | Run again as a write is, after `40001` at any statement, its `COMMIT` included, and after a `COMMIT` whose outcome is unknown, which a write never runs again; its page, total, facets and includes are the committed attempt's, read at that attempt's timestamp | Nothing: the list writes nothing, and the next attempt reads into an empty page | [`TestList_OneSnapshotRetriesSerializationFailures`, `TestList_OneSnapshotStopsAtItsAttempts`](../../quarrycrdb/snapshot_integration_test.go) |
| An application's transaction run by `quarry.Provider.Transact` | The whole function run again from its `begin`, in a new transaction, under the same policy and attempts, after `40001` at any statement, the application's own (`quarrycrdb.StatementsIn`) included, or its `COMMIT`; never after a `COMMIT` whose outcome is unknown. Each run's stages, its `begin` and every request in it, report its number | Nothing of an aborted run: the function must do nothing outside its transaction that another run would repeat | [`Transact_RunsAgainAfterALostRace`](../../internal/corpus/updates/concurrency.go) |
| A transaction the resource runs in (`Tx`, `Provider.Begin`) that has read or written before the write | Returned at once as `quarry.ErrSerialization`; never retried | Nothing of the transaction: CockroachDB aborted it whole, and refuses `ROLLBACK TO SAVEPOINT` after a restart, so the transaction is unusable (`25P02`) and its `COMMIT` rolls back | [`TestUpdate_InTheCallersTransactionReturnsTheSentinel`](../../quarrycrdb/retry_integration_test.go) |
| A transaction the resource runs in, the write its first statement | Returned at once as `quarry.ErrSerialization`; never retried | The transaction, usable: CockroachDB restarts it at the savepoint the write took before anything was read or written, so the rollback to it succeeds and the write's changes are undone | [`TestUpdate_FirstInTheCallersTransactionRecoversAtItsSavepoint`](../../quarrycrdb/retry_integration_test.go) |

On the first row the result is the committed attempt's, its `RelationRows` included, a create's or a delete's rows those the committed attempt wrote or removed, and an observer sees each attempt's stages under its number.

The fourth row is where CockroachDB departs from the savepoint contract the other providers keep (a write's error leaves the transaction it ran in usable, its own changes undone). Of the errors the database gives, only `ErrSerialization` breaks it, and the error says so, joining the refused `ROLLBACK TO SAVEPOINT`. The fifth row shows the contract holding where CockroachDB can keep it; session settings (`SET`) before the write do not count as reads.

On both rows the caller owns its transaction, so only the caller can run it again: roll it back and rerun it from its start, its reads included, under a bounded retry of its own. On the fifth, running the write again in the same transaction is also sound, since nothing in it was read before.

A `40003` at a write's `COMMIT` (`result is ambiguous`) is `quarry.ErrCommitUnknown` and never retried, on any row: the write may have been applied, so read the rows back before running a write that is not idempotent again. A one-snapshot list's unknown `COMMIT` is the exception, retried on the second row: a read-only transaction has nothing to apply twice. A `40003` before `COMMIT` leaves nothing kept, since the rollback that follows settles it.

The retry runs the whole composed write again, its locking reads (`Current`, `Lock`) and membership changes included, so its result describes the attempt that committed: an update's `Changed` and `Unchanged`, a create's or a delete's rows. A `StampSQL` stamp and an `Increment` counter are evaluated by the committed attempt alone. A list in a transaction the resource runs in is never retried, as a write there is not.

### The results buffer

CockroachDB holds a connection's results back in a buffer until it fills, and retries a statement, or a transaction sent as one batch, by itself only while none of its results have left it ([automatic retries](https://www.cockroachlabs.com/docs/stable/transactions#automatic-retries)). Past that size a conflict reaches the provider as `40001`, and costs an attempt of its own where the provider retries at all.

`results_buffer_size` sets it for a connection, in the DSN alone: `results_buffer_size=1MiB` in `dsn` or `reader.dsn`, each pool its own. The cluster reads it as a connection opens, and refuses a `SET` and an `ALTER ROLE … SET` of it with `55P02`. Without one a connection takes the cluster setting `sql.defaults.results_buffer.size`, 512 KiB on v26.4.3.

Measured on v26.4.3, a transaction sent as one batch with a retry forced after its result (`crdb_internal.force_retry`):

| `results_buffer_size` | 1 KB result | 200 KB result | 700 KB result |
|---|---|---|---|
| `16KiB` | Retried by the cluster | `40001` | `40001` |
| unset (512 KiB) | Retried by the cluster | Retried by the cluster | `40001` |
| `1MiB` | Retried by the cluster | Retried by the cluster | Retried by the cluster |

Raise it where pages larger than the buffer meet contention. Each connection's gateway node can hold that much for it, and the first row of a larger result waits until the buffer fills.

### One snapshot per list

A list that asks for one snapshot (`quarry.OneSnapshot`) reads its page, total, facets and includes at one timestamp, so a write committed between its batches is in none of them ([`TestList_OneSnapshot`](../../quarrycrdb/snapshot_integration_test.go)).

On the pool it sends the `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY` `quarrypgx` sends, in its first batch, and its `COMMIT` in its last. CockroachDB runs that `BEGIN` `SERIALIZABLE`, whatever isolation the session defaults to, unless the cluster enables `REPEATABLE READ` (`sql.txn.repeatable_read_isolation.enabled`), which reads at one timestamp too; either way the read-only transaction can still fail with `40001`, so the list is retried as an owned update is.

In a transaction the resource runs in, the list's first batch begins with an isolation check (the `snapshot` stage, `current_setting('transaction_isolation')`), which costs no round trip. A `SERIALIZABLE` transaction, the default, and a follower read, which CockroachDB reports as `serializable`, are served; one at `READ COMMITTED`, the application's or `Provider.Begin`'s on sessions that default to it, is refused with `quarry.ErrSnapshotIsolation` before any row reaches the page, and stays usable ([`TestList_OneSnapshotRefusedAtReadCommitted`](../../quarrycrdb/snapshot_integration_test.go)).

## Follower reads

`FollowerRead(ctx, pool, staleness)` begins a read-only transaction `AS OF SYSTEM TIME`, for resources to list, count, facet and include in (`Resource.In`): every statement in it reads one snapshot, `staleness` in the past, so a row written since is not seen. `quarrycrdb.Database.FollowerRead(ctx)` begins one at `follower_read_staleness`.

Which replica serves it:

- Once the snapshot is older than the cluster's closed timestamp (`kv.closed_timestamp.target_duration`, 3s by default), the replica nearest the client serves it, without a round trip to the range's leaseholder.
- A staleness of `0` reads at `follower_read_timestamp()`, the newest time every replica is expected to serve (4.2s ago at the default settings).
- A positive staleness shorter than the closed timestamp is served by the leaseholder.

In the transaction:

- A write in it (a create, replace, update, delete or restore, or a batch) is refused before anything is sent, with a `*quarryerr.UnsupportedError` naming the capability (`writes in a follower read`); CockroachDB itself refuses every write and locking read in it (`25006`).
- Lists take no locks, and a one-snapshot list (`quarry.OneSnapshot`) is served in it ([one snapshot per list](#one-snapshot-per-list)).
- The application's own statements read the same snapshot (`quarrycrdb.StatementsIn`), and CockroachDB refuses one that writes.
- A table created since the snapshot is not there (`42P01`), nor a database (`3D000`).
- The transaction is not bound to `ctx`'s cancellation: roll it back, or commit it, when the reads are done.

Tested by [`TestFollowerRead_ReadsOneSnapshot`, `TestFollowerRead_RefusesWrites`, `TestStatementsIn_AFollowerRead`, `TestDatabase_FollowerReadReadsAtTheConfiguredStaleness`](../../quarrycrdb/open_integration_test.go), and with nothing sent for any write verb by [`TestFollowerRead_RefusesEveryWriteBeforeSendingAnything`](../../quarrycrdb/follower_test.go).

## Reader

A provider opened with a reader (`Reader`, or `reader.dsn` through `quarrycrdb.Open`) runs every read outside a transaction on the reader's pool, and everything else on the pool `quarrycrdb.New` was given. [Reader handles](providers.md#reader-handles) lists which request goes where.

- A one-snapshot list's transaction (`quarry.OneSnapshot`) is read-only, and is run again under `Retries` on a serialization failure as on the pool.
- A write is never sent to the reader, whose sessions may refuse every write (`default_transaction_read_only`).

The reader is another cluster that serves this one's data for reads, such as a physical cluster replication standby opened for reads, or a gateway the application reads through.

- It applies the primary's commits after they return, so a read there may miss a write committed a moment before, the caller's own included: read what must follow a write with `quarry.Primary()`, or in the write's transaction.
- Reads of the cluster itself that may be a little stale need no reader: a [follower read](#follower-reads) is served by the replicas nearest the client.
- Every stage run on the reader reports `observe.Stage.Reader`, its `acquire` included ([observe stages](../operations/observability.md)).

`TestCorpus/Reader_ServesReadsOutsideATransaction` holds the split on a reader whose sessions refuse every write; `TestOpen_OpensTheReadersPool`, `Open`'s pools and their limits.

## Catalog check and parameter types

- `Provider.Check(ctx, tables...)` — the resources' declared column types and unique constraints against CockroachDB's catalog, its `pg_catalog` read as on [PostgreSQL](postgresql.md#how-a-request-runs), and the catalog of `tables`, a policy's lookup tables no resource names (`filter.PolicyConstraints.LookupTables`) ([the catalog check](../operations/catalog-check.md)).
  - What it reads also types the provider's statements, so a SQL builder (`quarryplan.List`, `quarryplan.Facets`, `quarryplan.IncludeQueries`, `quarryplan.ListQuery`, `quarryplan.Create`, `quarryplan.Update`, `quarryplan.UpdateBatch`) called before it has read the resource's tables, or a lookup table of the scope's policy, is refused with `quarry.ErrCatalogUnchecked`.
  - A request checks its resource, and reads its lookup tables' catalog, itself.
- `ReadCatalog(ctx, q, tables...)` — the same read of CockroachDB's catalog, sent on the application's pool, connection or transaction, for SQL it compiles for `filtersql.Cockroach` itself: the dialect it types (`WithCatalog`) casts what CockroachDB cannot type, and refuses those renders without it.

## Differences from PostgreSQL

The corpus (`internal/corpus`) runs every case on CockroachDB as on PostgreSQL ([`TestCorpus`](../../quarrycrdb/corpus_integration_test.go)), with the same assertions. Where CockroachDB's own answer differs, `filtersql.Cockroach` renders SQL that gives PostgreSQL's (and `filtermem.Evaluate`'s), or refuses the request. What remains different is listed here; [choosing a provider](providers.md#capabilities) puts it beside the other providers.

| Area | CockroachDB | How quarry renders or refuses it, and why it is not a defect |
|---|---|---|
| String order | No `pg_c_utf8` collation; a `STRING` orders by its UTF-8 bytes, so by code point | Sorts, keyset seeks and string ranges walk by code point, as every provider's do: over the column itself where the catalog declares a `STRING`, a `VARCHAR` or a domain over one, of any length and of the default collation, and over the column cast to a plain `STRING` otherwise (`filtersql.Cockroach`'s `CodePointOrder`) |
| `$ilike` and substring search | `ILIKE` folds case as Unicode does (`ſ` matches `s`), and no trigram index serves it (`index … is inverted and cannot be used for this query`) | Both sides are lower-cased as `filtermem.MatchLike` folds them, `lower(("products"."name")::STRING) LIKE $1 ESCAPE '\'`, so it matches what the other providers match ([search folds](capabilities.md#search-folds)); a trigram index on the lowered column serves it ([search](#search)) |
| `$like` and `$contains` on text | No `LIKE … ESCAPE` of a `CITEXT` column or a domain over one (`unknown signature: like_escape(citext, string, string)`) | The clause is left out: `LIKE` escapes by backslash without it, as the clause says on PostgreSQL. A `CITEXT` column matches in any case on both |
| Case-insensitive columns | No nondeterministic collation | Declare `STRING COLLATE "und-u-ks-level2"`, the ICU strength PostgreSQL's nondeterministic `ci` collation is created with: an update's change predicate compares it case-insensitively, as on PostgreSQL ([change predicate cases](../../internal/corpus/updates/patch.go)) |
| Case-insensitive relation keys | `CITEXT` equality merges spellings that a plain `STRING` keeps apart | Includes and expansions use the catalog-typed junction column for DISTINCT before the cap, while returning each row's canonical key text ([target keys compared case-insensitively](../guides/related-rows.md#target-keys-compared-case-insensitively), [`RelationReads_TargetKeySpellings`](../../internal/corpus/relations/target_spelling.go)) |
| Includes and expansions per owner | Decorrelates a multi-owner `LATERAL` limit into a window over all of the owners' pairs | A correlated array reads each owner's first pairs, capped before materialization. Native SQL tuples retain the selected columns' types and ordinality marks truncation. Key arrays and scope parameters are shared, and statement text is independent of owner count; [read bounds and costs](#capped-relation-reads) describes the schema requirements |
| NaN | A float's and a decimal's NaN orders before every number | Sorts and keyset seeks order by `(x = 'NaN', x)`, ranges add the NaN clause, so NaN is greater than `+Infinity` as on PostgreSQL. A list's page reads the numbers and the NaNs as separate index segments ([sort indexes](#differences-from-postgresql), below) ([`NonFiniteWalk`, `NonFiniteFilterAndFacet`](../../internal/corpus/walks/walks.go), [`SegmentedWalks`](../../internal/corpus/walks/sort_segments.go)) |
| Query execution modes | pgx's simple protocol writes an array as an untyped literal (`'{bob,CAROL}'`), which CockroachDB types as `STRING`. In the other modes it types a parameter written to a domain-typed column (`SET code = $1`), or compared with a column of a domain over `CITEXT`, as the domain | Each statement is compiled for the dialect the catalog check's read types (`filtersql.Dialect.WithCatalog`); the casts are listed below the table |
| `CITEXT` keys equated with `STRING` ones | No comparison of a `CITEXT` with a `STRING` (`unsupported comparison operator: <citext> = <string>`, `22023`), which PostgreSQL resolves as `text = text`, byte for byte: `'ABC'::citext = 'abc'::text` is false there | Where a statement equates two key columns, a `CITEXT` column equated with a column the catalog declares of another type is read as a `STRING` (`filtersql.Dialect.EquatedKey`) ([`Relation_CitextTargetOverATextJunction`](../../internal/corpus/relations/citext_junction.go)) |
| `CITEXT[]` appends | No `array_append` or `\|\|` for `CITEXT[]`, in any mode (`unknown signature: array_append(citext[], citext)`) | A JSON Patch `array_append` to a column the catalog declares `CITEXT[]` appends to it as `STRING[]` and casts the result back, `array_append(COALESCE(col::STRING[], '{}'), $1)::CITEXT[]`, so its values still compare case-insensitively |
| A `NOT NULL` violation | The error (`23502`) carries no column or table field, as PostgreSQL's does; its message alone quotes the column (`null value in column "note" violates not-null constraint`) | The column is read from the message, and names the member a body of the write gives its value by (`quarryerr.ConstraintError.Members`, E2124) as on PostgreSQL ([`NotNull_NamesTheMember`](../../internal/corpus/values/not_null.go)) |
| Values longer than their column | An array or bit string literal and `array_append` cut a value to the length its column declares (`VARCHAR(5)[]`, `VARBIT(5)`), silently, where an assignment refuses it (`22001`) | A write gives a column that declares a length its value as the type without it, `$1::character varying[]`, so the assignment refuses one too long on every path ([`ColumnRange_RefusesTheRequestsValue`](../../internal/corpus/values/column_range.go)) |
| Numbers past a `REAL` | A number is rounded to a `FLOAT4` without a check: `1e300` is stored as `+Inf`, which JSON cannot carry, and `1e-300` as `0`, where PostgreSQL refuses both (`22003`) | A write that gives a `REAL` or `REAL[]` column such a number is refused before any statement, as PostgreSQL's refusal is answered (E2138). A provider that skips the catalog check does not know the column's type, and stores it ([`ColumnRange_OfAReal`](../../internal/corpus/values/column_range.go)) |
| Hash-sharded and implicitly partitioned indexes | The catalog lists a column CockroachDB added before the ones the index was declared over: the shard of a `USING HASH` index, the partitioning column of a `REGIONAL BY ROW` or `PARTITION ALL BY` table's | The catalog check reads the declared columns alone (`information_schema.statistics` says which are implicit), since the constraint is over them: CockroachDB computes the shard from them and checks uniqueness in every partition. Declare `quarry.Unique` and `quarry.PrimaryKey` over the columns the migration names ([`TestCheck_ReadsAUniqueIndexAsItWasDeclared`](../../quarrycrdb/constraints_integration_test.go)) |
| `float32` terms facets | A `FLOAT4` is a `FLOAT8` in every expression, cast and text, rounded only on the wire | Refused: `New` refuses a schema declaring one, and `BuildFacetQuery` one requested (`filtersql.ErrUnsupportedDialect`), since no key would match the other providers' `0.1` for `0.1f`. A `float32` field filters and sorts as elsewhere; declare it `float64` to facet it ([`NumberKeys`](../../internal/corpus/reads/facets.go)) |
| JSON documents | `JSON` is `JSONB`; numbers keep the spelling they were written in (`1E+2`, `-0`); exponents are bounded to ±100000 | A change predicate (`SkipUnchanged`) compares documents in PostgreSQL's canonical form, each number's value and display scale, so `100` and `1E+2` are one value as on PostgreSQL ([`ComposedPatch_ApplyAgreesWithTheDatabase`](../../internal/corpus/updates/patch_storage.go)) |
| JSONB containment | No `jsonb_path_ops` GIN index; no index serves `doc @> ANY(fragments)`, and a semi-join of `@>` over an unnested set plans as an inverted join whatever the set's selectivity | An inverted index (`CREATE INVERTED INDEX … (doc)`) serves `$eq`, `$in` and `$some` on a path, in the forms listed below the table ([database workload](../internals/database-workload.md)) |
| MAC addresses | No `MACADDR` type | Store a `STRING`: quarry writes the canonical `08:00:2b:01:02:03`, filters compare that text, and a change predicate compares the canonical form, so another spelling of one address is unchanged ([change predicate cases](../../internal/corpus/updates/patch.go)) |
| CIDR | No `CIDR` type | Store an `INET`; a network value reads back as its text |
| Network keys | An `INET` orders by family, then prefix length, then address (`10.0.0.0/8` before `9.255.0.0/16`, every /31 before every host), where PostgreSQL orders by the network address before the prefix length; no `network()` function to order by | Refused: `New` refuses a resource keyed by an inet or cidr column, and `filtersql.NewListQuery` such a key, with `filtersql.ErrUnsupportedDialect` naming the column, since its pages would walk another order than the other providers' ([`KeyTypeWalks`](../../internal/corpus/walks/key_walks.go), [`CanonicalOrder`](../../internal/corpus/walks/order.go), [network keys](../guides/keys.md#network-keys)) |
| Intervals | No infinite interval. Its own `=`, and so an index on the bare column, disagrees with PostgreSQL's on fields of mixed signs: on a grid of 56,862 values it called 42,534 pairs unequal that PostgreSQL calls equal (`P-1Y-1M-33DT7H` and `P-1Y-61DT-41H`, one value), and none the other way | Read as canonical ISO 8601 text, its seconds exact. `$eq`, `$ne`, `$in`, `$nin` and an array's `$contains` and element conditions compare the value as an exact `DECIMAL` of seconds, which gives PostgreSQL's answer whatever the plan; index the expression, not the column ([intervals](#intervals)) ([`IntervalGridSQL`](../../internal/corpus/plans/intervals.go), [interval equality](value-types.md#interval-equality)) |
| Timestamps | Rounds nanoseconds to the microsecond half up (PostgreSQL rounds half to even) | Key values are held as CockroachDB stores them (`filtersql.Cockroach`'s `StoredKeyValue`), so a cursor resumes at the stored instant |
| Geo filters | Its `ST_CoveredBy` and `ST_Intersects` miss points on some polygon vertices; its geography refuses a latitude beyond a pole | `$within`, `$intersects` and `$near` on a JSONB point are decided in SQL arithmetic CockroachDB evaluates exactly, giving PostGIS's answers and `filtermem.Evaluate`'s ([`GeoFilters_CockroachDecidesAsGo`](../../internal/corpus/reads/geo.go)). Native `geometry` / `geography` storage is refused (E2115) |
| Sort indexes | An index serves `ORDER BY` only over plain columns: no index takes `NULLS LAST` (`CREATE INDEX … (x ASC NULLS LAST)` is unimplemented), and the optimizer takes no ordering from an expression index or an index on a virtual computed column ([cockroachdb/cockroach#98681](https://github.com/cockroachdb/cockroach/issues/98681)) | quarry orders as every provider does, and a list whose sort keys are the table's columns reads its page as segments an index does order. Give each sort an index on its columns and the key, as on PostgreSQL (the workload's `list/rating`, `list/price-range`, `list/name` and `list/name-next`, [database workload](../internals/database-workload.md)) |
| Transactions | `SERIALIZABLE` by default, `READ COMMITTED` where the session chooses it; aborts with `40001`, after which a savepoint recovers a transaction only if nothing was read or written before it; `40003` for an ambiguous commit | Transactions run at the session's level, as on PostgreSQL. Owned updates and one-snapshot lists retry on `40001`; a caller's transaction gets `quarry.ErrSerialization` and is aborted, unless the update was its first statement ([transactions](#transactions-and-retries)). A one-snapshot list's `REPEATABLE READ` runs `SERIALIZABLE`, at one timestamp ([one snapshot per list](#one-snapshot-per-list)) |
| Estimated totals | `EXPLAIN` has no JSON form, and its text plan carries no format promise | `include_total=estimated` counts exactly, and the page leaves `total_count_estimated` out ([totals](../guides/lists.md#totals)) |
| Follower reads | `AS OF SYSTEM TIME` | `FollowerRead`; one-snapshot lists served in one, writes refused ([follower reads](#follower-reads)) |

### Rendering rules by area

- String order: a column of a linguistic collation (`STRING COLLATE de`), a `CITEXT` and a `CHAR(n)` column are read by code point too, so their index serves neither the sort nor a range. Declare a sorted column `STRING` or `VARCHAR`, with no collation ([`KeysetWalk_LinguisticCollationWalksByCodePoint`](../../internal/corpus/walks/keyset.go)).
- Case-insensitive relation keys: `ABC` and `Abc` in a `CITEXT` junction spend one place on `abc`, as on PostgreSQL. A `STRING` junction still joins a `CITEXT` target byte for byte, and a junction with an explicit case-insensitive collation counts spellings as PostgreSQL's nondeterministic collation does.
- Query execution modes, on CockroachDB:
  - Under the simple protocol no `CITEXT` column compares `= ANY` an untyped array literal, nor a `CITEXT[]` column `@>` one, nor does a `CITEXT[]` column take one (`22023`, `42804`).
  - In the other modes it reads a domain parameter in no format pgx sends (`XX000`, `unsupported OID … with format code FormatText`).
  - It types a value compared with a column (`code = $1`) as the domain where the domain is over `CITEXT`, and as the base type where it is over any other.
- Query execution modes, as quarry renders them:
  - An array compared with a `CITEXT` column's values, directly or through a domain over `CITEXT` — a `$in`, a `$nin`, a key set, a relation's, an aliased relation's or an array element's set — or with a `CITEXT[]` column (`$contains`) is cast to `CITEXT[]`.
  - A value written whole to a domain-typed column, the stamp and a batch's `CASE` included, is cast to the domain's base type, and one written to a `CITEXT[]` column to `CITEXT[]`.
  - A merge's or a member write's document is cast to text for a column of text ([json and text columns](value-model.md#documents-in-json-and-text-columns)).
  - One value compared with a column of a domain over `CITEXT` is cast to `CITEXT`: a key, a tenant, a filter's `$eq`, `$ne`, `$like` and `$contains`, a lookup condition's value.
  - An array of integers compared with an `INT2` or `INT4` column's values, a key set's and an include's owners among them, is cast to `INT8[]`, since CockroachDB parses an array as the column's.
  - An equality with an integer past such a column's range is written `>` or `<`, which no row satisfies either ([a number past a narrower column](providers.md#a-number-past-a-narrower-column)). Under the simple protocol CockroachDB replaces a column that equals a constant by the constant in the other conditions on it, cast to the column's type, and fails the statement (`22003`).
  - No other compared value is cast. Compared with an enum, a `STRING` or a `CITEXT` column, or one of a domain over any other type, a value types itself, and a cast to `STRING` would refuse an enum's.
  - A first request is checked before it compiles, so it runs in every mode.
  - A SQL builder called before any check, and each of these renders by a `filtersql.Cockroach` dialect an application compiles for without the table's catalog (`ReadCatalog`), is refused with `quarry.ErrCatalogUnchecked` rather than bind untyped ([`TestEveryExecMode_CitextAndDomainColumns`, `TestCockroachDialect_RendersWhatNeedsAColumnsTypeOnlyByACatalog`](../../quarrycrdb/exec_mode_integration_test.go)).
  - Key arrays for includes, expansions, key sets and relation inserts infer the column's base type through `AssignedParam` too, including a pair's tenant value; the destination column still enforces its domain.
  - [`IncludeReads_KeyColumnsAlone`](../../internal/corpus/plans/pair_reads.go) and [`RenderRelationOp_WritesThePairColumnsAlone`](../../internal/corpus/updates/patch_relation.go) run on both providers in every execution mode, including add, replace and remove on a domain-typed junction.
- `CITEXT` keys equated with `STRING` ones:
  - The statements that equate two key columns: a relation's junction with its owner or its target, an include's or an expansion's pairs, a relation facet's join, a membership or nested policy lookup (including tuple keys), a membership change's delete and its check for a pair held under another spelling.
  - So a `CITEXT` target over a `STRING` junction pairs `abc` with `abc` and not `ABC`, as on PostgreSQL; two `CITEXT` columns still compare case-insensitively.
  - A text key's join over a table the catalog lacks is refused with `quarry.ErrCatalogUnchecked`, since its catalog decides the cast.
- `CITEXT[]` appends: without the table's catalog the append is refused with `quarry.ErrCatalogUnchecked`, whether `quarryplan.Update` compiles it before any check or an application compiles it for the dialect itself ([`TestEveryExecMode_CitextAndDomainColumns`, `TestCockroachDialect_RendersWhatNeedsAColumnsTypeOnlyByACatalog`](../../quarrycrdb/exec_mode_integration_test.go)).
- A `NOT NULL` violation: with no table named, a column of that name in another table the statement writes, such as a trigger's, is taken for the resource's own, where PostgreSQL's table field tells them apart.
- JSON documents: the walk costs one recursive pass over each compared document. A document number outside ±100000 fails the predicate with `exponent out of range`, as PostgreSQL's outside `numeric`'s range fails it.
- Documents a create inserts: a column only the catalog declares JSON leaves a JSON null out, so it is SQL NULL, as every other write stores it.
- JSONB containment:
  - `$eq` on a path compares by `doc @> fragment` as on PostgreSQL.
  - `$in` compares by JSON equality of the member with one bound array of values, `doc -> 'k' = ANY($1::JSONB[])`, which on a scalar member holds exactly where containment does.
  - An array path's `$some` of elements `$in` a set compares by `doc @> ($1::JSONB[])[1] OR … OR doc @> ($1::JSONB[])[n]`, one bound array of fragments.
  - CockroachDB estimates all three from its statistics, so a rare set reads the index and a common one walks the sort's index.
- Network keys: filters on a network column, and a network column that is not the key, run as elsewhere; key such a table by another column.
- Sort indexes:
  - quarry orders as every provider does: a nullable key's NULLs last ascending and first descending, a float's or decimal's NaN after `+Infinity`, an expression key (a `ColumnMapper`, a computed `CursorKey.Expr`, a document member) by its expression.
  - The segments are a nullable key's values (`IS NOT NULL`) apart from its NULLs, and a float's or decimal's numbers (`>= '-Infinity'`) apart from its NaNs. There is one segment per combination of the keys' classes, each the first page of its rows in index order, seeking past the cursor within it.
  - The page is the first of those rows in the walk's order: `ListResult.Fragment` holds them by key, `(key) IN (SELECT key FROM (… LIMIT n UNION ALL …) ORDER BY … LIMIT n)`, and `From` reads the table through it, since an index finds keys and each row is one more read. So `EXPLAIN` shows a `top-k` of at most a page of keys per segment over limited index spans, then a lookup join that reads the page's rows by the primary key.
  - A sort past nine segments (three nullable float keys), or with an expression key, sorts the rows its filter selects on every page (`EXPLAIN` shows a `top-k` over a scan), and its seek bounds no index span.
  - A sort of non-nullable columns of other types (a string's as [String order](#differences-from-postgresql) says) is served by an index on its columns and the key, and its seek is an index span.

### Capped relation reads

An include or expansion reads its owners from the page, in the statement that reads it ([a page and its relations](../internals/pgx-transport.md#a-page-and-its-relations)), or from one array per owner-key column. Each owner's ordered, distinct pairs are read by a correlated `ARRAY` subquery, to the cap plus one, as native SQL tuples, and unpacked with ordinality: the related rows within the cap, and a flag on the last one when another follows.

- **A relation with a target table** reads each owner's pairs from the junction alone, and then joins the target rows of every owner's pairs at once, by the target's key. An owner whose pairs were cut at the limit, and lost some because the request may not read their rows (a tenant, a soft delete, a policy), is then read again by itself, its pairs joined to their rows under the limit. No other owner is.
- **A has-many** reads the related table alone, each owner's rows by themselves.

No JSON encoding changes a selected column's SQL type, and statement text is independent of the number of owners, so different page sizes reuse the same prepared statement.

The correlated array keeps the limit inside each owner's read, as an apply join. CockroachDB plans an apply join's query again for each owner, which takes most of the statement's time where that query is itself a join, and little where it reads one table: hence the join outside it. The other ways to limit the pairs read an owner's whole range:

- A `LATERAL` limit decorrelates into an unbounded window.
- One limit over every owner's pairs decodes no more rows than it allows, and fetches each owner's range before it stops.
- A scalar array subscript used directly as a predicate cannot seek its index in a generic plan. Materialized as a row, it can produce an indexed lookup whose streamer still fetches the owner's full range.

The workload therefore checks both the plan's total decoded rows, including apply-join inner reads absent from the node tree, and its fetched-KV counter when it reports one.

Give the junction an index on its owner columns followed by its target key in the include's order. A non-null foreign key to the target lets CockroachDB push the limit through an unfiltered target join. Visibility predicates or duplicate stored spellings can require more candidates to find the cap's visible distinct rows. The cap bounds the answer; a strict decoded-row and fetched-KV bound also depends on those schema and visibility properties.

`IncludeReads_WorkBudget` seeds 200,000 ordinary pairs and an owner of 2,000 pairs, with a cap of three and an indexed non-null foreign key. It checks ordinary pages of 50 and 200 owners and skewed pages of 5, 50 and 200, holds the answers and expansion payloads to the same PostgreSQL case, and budgets at most one pair plus its target lookup for each of cap+1, under both custom and forced-generic plans.

`RelationReads_TargetKeySpellings`, `IncludeReads_CitextHasManyOrder` and `IncludeReads_KeyColumnsAlone` also run include and expansion statements through every pgx execution mode.

Three quiet-host runs used a single-node arm64 CockroachDB v26.4.1 container with 2 GiB memory, cache and SQL memory each set to 25%, and vectorization enabled. Each ordinary owner had five pairs; the cap was three. Expansions selected a non-key label to require target reads. Generic plans were forced and warmed five times; the client ran without the race detector. The ranges below are the statement's `EXPLAIN ANALYZE` planning and execution times across those runs.

| Owners | Read | Decoded rows | Planning ms (custom / generic) | Execution ms (custom / generic) |
|---|---|---|---|---|
| 50 | Keys | 200 | 0.389–0.461 / 0.043–0.053 | 10–11 / 10 |
| 50 | Rows and labels | 400 | 0.485–0.579 / 0.055–0.078 | 17–18 / 17 |
| 200 | Keys | 800 | 0.640–1.000 / 0.062–0.090 | 40–47 / 37–40 |
| 200 | Rows and labels | 1,600 | 0.691–0.770 / 0.072–0.076 | 64–84 / 62–64 |

For the skewed five-owner page, both plan modes decoded 20 rows for keys and 40 for expansions. The previous lateral query decoded 4,020 and 4,040 respectively on the same fixture. These local timings are not distributed latency guarantees. CPU, heap, allocation, mutex and block profiles were inspected, but include fixture setup; they do not establish a per-statement CPU or memory reduction.

### Intervals

An interval filter compares by value as PostgreSQL does, a month as 30 days and a day as 24 hours ([interval equality](value-types.md#interval-equality)). CockroachDB's own interval `=` does not: it calls `P-1Y-1M-33DT7H` and `P-1Y-61DT-41H` unequal, which are one value. So `filtersql.Cockroach` compares an interval as a `DECIMAL` of seconds, which CockroachDB computes exactly from the same total, and its sets and arrays the same way:

```sql
-- $eq, $ne
("retention")::DECIMAL = $1::INTERVAL::DECIMAL
-- $in, $nin
("retention")::DECIMAL = ANY($1::STRING[]::INTERVAL[]::DECIMAL[])
-- $contains on an INTERVAL[] column
("spans")::DECIMAL[] @> $1::STRING[]::INTERVAL[]::DECIMAL[]
```

An index on the bare column serves none of these, and would return CockroachDB's answer if it did; index the expression the filter compares:

```sql
CREATE INDEX events_retention ON events ((retention::DECIMAL));
CREATE INVERTED INDEX events_spans ON events ((spans::DECIMAL[]));
```

Under the default `plan_cache_mode` (`auto`), `$eq`, `$in` and `$contains` read through those indexes in the custom plan and in the plan the cache keeps. Under `plan_cache_mode = force_generic_plan`, `$eq` still does, but the generic plan of `$in` and `$contains` constrains no index span by a parameter's `= ANY` or `@>` and reads the table whole (`spans: FULL SCAN` under a `filter`); leave `plan_cache_mode` at `auto` where those filters run on large tables.

[`IntervalPlans`](../../internal/corpus/plans/intervals.go) holds these plans, and [`IntervalGridSQL`](../../internal/corpus/plans/intervals.go) the answers, read through the expression indexes, through indexes on the bare columns and by a scan, to PostgreSQL's.

## Search

A resource searches its `quarry:"search"` fields by substring unless it is built with `quarry.SearchLanguage` ([search and facets](../guides/search-and-facets.md)).

- **Substring**, the default: each field compiles as `$ilike` compiles, `lower(("products"."name")::STRING) LIKE $1 ESCAPE '\'` with the query lower-cased and escaped between `%` signs, the fields ORed. A trigram index on the lowered column serves a search of one field:

  ```sql
  CREATE INDEX products_name_trgm ON products USING GIN (lower(name) gin_trgm_ops);
  ```

  A search of several fields ORs their predicates, and CockroachDB's optimizer serves that OR from none of the fields' inverted indexes: it reads every row the filter leaves (`spans: FULL SCAN` in `EXPLAIN`).
- **Stemmed full text**, `quarry.SearchLanguage("english")`: `to_tsvector('english', coalesce("products"."name", '') || ' ' || coalesce("products"."description", '')) @@ plainto_tsquery('english', $1)`, the fields in the order the struct declares them, served by one GIN index on that expression, written with the configuration and the fields in that order:

  ```sql
  CREATE INDEX products_search ON products USING GIN (to_tsvector('english', coalesce(name, '') || ' ' || coalesce(description, '')));
  ```
