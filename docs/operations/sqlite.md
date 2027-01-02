# Operate quarry on SQLite

What a SQLite database needs to serve quarry in production and how to run it: its connection settings, the reader pool, the statement cache, backups, timeouts, health, cost and indexes. For whoever sets the database up and whoever is on call for it.

- **Error messages and symptoms** are in [SQLite errors](sqlite-errors.md).
- **What each request does to the database** is in the [SQLite provider reference](../reference/sqlite.md).

## Database settings

What a SQLite database needs to serve quarry, whether `quarrysql.Open` opens it or the application opens it for `quarrysql.New`, and how to back it up. Each setting names the test that holds it: the on-disk tests (`ondisk_integration_test.go`) run in the integration lane on a database file in the test's temporary directory, `Open`'s refusals (`open_test.go`) in the unit lane.

```go
// Open: WAL mode is a setting; the busy timeout, IMMEDIATE transactions and foreign keys have their defaults, and a DSN that sets any of them is refused.
db, err := quarrysql.Open(ctx, quarrysql.Config{DSN: "./app.db", JournalMode: quarrysql.JournalModeWAL, MaxOpenConns: 4})

// New: all four in the DSN of a database the application opens (modernc.org/sqlite's names; mattn/go-sqlite3 reads _foreign_keys=1).
sqlDB, err := sql.Open("sqlite", "./app.db?_journal_mode=WAL&_txlock=immediate&_busy_timeout=5000&_pragma=foreign_keys(1)")
```

| Setting | Set it to | Default | Without it | Test |
|---|---|---|---|---|
| Journal mode: `Open`'s `journal_mode`, `_journal_mode` in the DSN | `wal` on a file database | The file's own: `delete`, a rollback journal, for a new file | A reader's transaction holds a writer's `COMMIT` until the reader ends ([journal mode](#journal-mode)) | `TestOnDisk_AWriterBesideAReader`, `TestOnDisk_AReopenKeepsRowsStoredResultsAndCursors`, `TestOpen_LeavesAFileItsJournalMode` |
| Synchronous: `Open`'s `synchronous`, `_synchronous` in the DSN | `full`, or `normal` in WAL mode where a power loss may take the last commits | `full` | Each commit waits for the disk, which is most of what it costs; below `normal`, a power loss can leave the database corrupt ([synchronous](#synchronous)) | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |
| Busy timeout: `Open`'s `busy_timeout`, `_busy_timeout` (ms) in the DSN | How long a writer may wait for another's write lock | `Open`: `5s`; modernc.org/sqlite: `0`; mattn/go-sqlite3: `5000` | A writer that finds the lock held fails at once with `SQLITE_BUSY` | `TestOnDisk_AWriterWaitsForTheWriteLockUpToTheBusyTimeout`, `TestOpenPool_SetsItsConnectionsOverTheDSN` |
| Transaction mode: `_txlock` in the DSN | `immediate` | `Open`: `immediate`; both drivers: `deferred` | A write in the application's own `*sql.Tx` that reads before it writes fails with `SQLITE_BUSY_SNAPSHOT` once another writer commits between | `TestOnDisk_UpdatesHoldTheWriteLockFromTheirReadToTheirWrite`, `TestOnDisk_AnUpdateInADeferredTransactionFailsWhenAnotherWriterCommitsBetweenItsReadAndWrite` |
| Connections: `max_open_conns`, `SetMaxOpenConns` | `1` for `:memory:`; more for a file in WAL mode, or for a shared in-memory database (`file::memory:?cache=shared`) | `Open`: `1` | Each connection to `:memory:` is a database of its own | `TestOpen_RefusesNamingTheSetting`, `TestOpen_SharedInMemoryOnSeveralConnections` |
| Reader pool: `Open`'s `reader_max_open_conns`, `quarrysql.Reader` | Above 0 on a file database in WAL mode, for reads beside a writer | none | Every read outside a transaction takes one of the database's own connections, which a writer's transaction holds while it writes | `TestOpen_ReaderReadsTheFileAndWritesNothing`, `TestOpenPool_SetsItsConnectionsOverTheDSN`, `TestNew_RefusesAReaderOfAnotherDatabase`, `TestCorpus/Reader_ServesReadsOutsideATransaction` |
| Statement cache: `Open`'s `statement_cache_size`, `NewConnector(dsn, size)` | The default, `128` (`DefaultStatementCacheSize`) | `Open`: `128`; `sql.Open`: none | SQLite compiles every statement each time it runs | `TestConnector_*` (`statements_internal_test.go`), `TestOpen_KeepsTheStatementsOfBothPools` |
| Foreign keys: `Open`'s `no_foreign_keys`, `_pragma=foreign_keys(1)` in the DSN | On | `Open`: on; SQLite: off | The schema's foreign keys are not enforced, so a has-many's `OnDelete` is not carried out, and the catalog check refuses every rule but `Orphan` | `TestOpen_EnforcesForeignKeys`, `TestOpenPool_SetsItsConnectionsOverTheDSN`, `TestCorpus/CatalogCheck_HoldsTheDeleteRules` |
| Page cache: `Open`'s `cache_size`, `_pragma=cache_size(-2000)` in the DSN | More where the pages a request reads exceed it | `-2000`: 2,000 KiB for each connection | A page the cache dropped is read from the operating system again | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |
| Memory map: `Open`'s `mmap_size`, `_pragma=mmap_size(268435456)` in the DSN | Bytes of the file to read without copying, for large reads | `0`: none | Each page read is copied into the cache. With it, an I/O error on a mapped page is a signal that ends the process ([memory-mapped I/O](https://www.sqlite.org/mmap.html)) | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |
| Temporary tables: `Open`'s `temp_store`, `_pragma=temp_store(memory)` in the DSN | `memory` where the temporary directory is small, slow or read-only | `default`, which is files | A sort too large for memory writes files to the system's temporary directory. In memory, its size is the process's | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |
| Checkpoint interval: `Open`'s `wal_autocheckpoint`, `_pragma=wal_autocheckpoint(1000)` in the DSN | The default | `1000` pages | At a negative value (`0` in the DSN) no commit checkpoints, and the log grows until the application does ([write-ahead log size](#write-ahead-log-size)) | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |
| Size kept by the log: `Open`'s `journal_size_limit`, `_pragma=journal_size_limit(67108864)` in the DSN | A few times what the checkpoint interval holds | `-1`: no limit | The log's file keeps the size of the largest backlog it ever held ([write-ahead log size](#write-ahead-log-size)) | `TestOpen_SetsHowSQLiteKeepsTheFileOnBothPools` |

The defaults of `Open`'s settings from `journal_mode` to `journal_size_limit` are SQLite's own, so a database opened with none of them given runs as SQLite runs it. `_journal_mode` and `_synchronous` are modernc.org/sqlite's and mattn/go-sqlite3's names; the `_pragma` forms are modernc.org/sqlite's alone. An application on another driver runs the PRAGMAs on each connection it opens.

### DSN parameters `Open` refuses

`Open` sets these itself, on every connection and after the driver has applied the DSN, so that each is set in one place, checked as the provider opens and listed with the rest of the configuration. quarry relies on some of them: foreign keys carry out a has-many's `OnDelete`, and the reader pool writes nothing. A DSN that sets one too would be overridden without a word, so `Open` refuses it and names the parameter and what sets it instead (`quarrysql: dsn: _fk: Open sets it (the no_foreign_keys setting)`).

| DSN parameter | What sets it |
|---|---|
| `_busy_timeout`, `_timeout`, `_pragma=busy_timeout(…)` | `busy_timeout` |
| `_foreign_keys`, `_fk`, `_pragma=foreign_keys(…)` | `no_foreign_keys` |
| `_query_only`, `_pragma=query_only(…)` | On for the connections of `reader_max_open_conns`, off for the database's own |
| `_journal_mode`, `_journal`, `_pragma=journal_mode(…)` | `journal_mode` |
| `_synchronous`, `_sync`, `_pragma=synchronous(…)` | `synchronous` |
| `_pragma=` of `cache_size`, `mmap_size`, `temp_store`, `wal_autocheckpoint` or `journal_size_limit` | The setting of the same name |
| `_txlock` | `immediate` for the database's own connections, `deferred` for the reader's |

- A `_pragma` is refused as `name(value)` and as `name=value`, with or without a schema or quotes. In a spelling `Open` does not know, such as one with a comment in it, the DSN opens and the value `Open` sets still holds.
- **A `_pragma` value with a `;` in it.** modernc.org/sqlite runs the value as SQL text, so what follows the `;` would run as a statement of its own, which can create a file. Give each PRAGMA a `_pragma` of its own.
- **`cache=shared` with `max_open_conns` above 1, outside a `file:` URI.** `cache`, `mode` and SQLite's other URI parameters take effect only in a `file:` URI; the driver cuts them off any other name. `:memory:?cache=shared` is a database for each connection, and `file::memory:?cache=shared` one database for them all.

Held by `TestOpen_RefusesNamingTheSetting`, `TestOpenPool_SetsItsConnectionsOverTheDSN`, `TestOpen_HoldsItsSettingsInASpellingItDoesNotKnow`, `TestOpen_RefusesASecondStatementInAPragma` and `TestOpen_SharedInMemoryOnSeveralConnections`.

### Journal mode

In SQLite's default rollback-journal mode a writer commits only once no reader holds the database. While a reader's transaction is open, a write's `COMMIT` waits up to the busy timeout and then fails (`quarry: devices: commit: database is locked (5)`), keeping nothing, and its connection is left outside any transaction for the next.

- In WAL mode readers and one writer run at once: a reader's transaction keeps the snapshot its first read took while the writer commits, without waiting.
- WAL is a property of the database file, set once and kept across a close and reopen. `Open` without `journal_mode` leaves a file in the mode it has; `journal_mode: delete`, or another rollback mode, turns one in WAL mode back, which needs every other connection to the file closed.
- **SQLite can keep another mode than the one asked for, without an error.** `Open` reads the mode back and refuses to start on a difference (`PRAGMA journal_mode = wal: SQLite keeps this database in delete`), as on a temporary database.
- **The other modes are rollback journals** and differ in how a commit ends its journal: `delete` deletes the file, `truncate` empties it, `persist` overwrites its header, and `memory` never writes one, so a process that ends in the middle of a transaction very likely leaves the database corrupt.
- **`Open` refuses `off`.** It keeps nothing to undo a write with, and quarry undoes each one it refuses.
- It keeps a `-wal` and a `-shm` file beside the database, and every process that opens the database shares the `-shm` file's memory, so they run on one host, never over a network filesystem.
- An in-memory database has no WAL, and `Open` refuses a `journal_mode` for one.

**A reader pool outside WAL mode** opens and reads, and makes the wait above likelier. Each list, facet or get on it holds the writer's next `COMMIT` until its rows are read, and a transaction of the application's on `Reader()` holds it for as long as it is open. Past `busy_timeout` the write fails and keeps nothing. Open a reader pool in WAL mode.

Held by:

- `TestOnDisk_AWriterBesideAReader` — both modes, with a busy timeout of 0, so any wait fails.
- `TestOpen_ReaderReadsTheFileAndWritesNothing` and `TestOpen_AReaderInARollbackJournalModeHoldsTheWritersCommit` — the same of `Open`'s reader pool.
- `TestOnDisk_AReopenKeepsRowsStoredResultsAndCursors` and `TestOpen_LeavesAFileItsJournalMode` — the mode kept across a reopen.
- `TestOpen_RefusesAJournalModeSQLiteDoesNotTake` — the mode read back.

### Synchronous

`synchronous` is when SQLite waits for the disk to hold what it wrote. It decides what a commit costs and what a power loss, or a crash of the operating system, can take. A crash of the process alone takes no commit at any level, and every level relies on a disk that holds what it reports as written.

| `synchronous` | In WAL mode | With a rollback journal |
|---|---|---|
| `full`, the default | No commit is lost | The last commit can be lost, depending on the filesystem |
| `normal` | The last commits can be lost; the database stays whole | The last commit can be lost; on an older filesystem, a very small chance of a corrupt database |
| `extra` | As `full` | No commit is lost |
| `off` | The database can be left corrupt | The database can be left corrupt |

SQLite's documentation has the [full statement of each level](https://www.sqlite.org/pragma.html#pragma_synchronous).

**What a commit costs is how often it waits.** For a one-row insert in a transaction of its own, the disk syncs it makes and its median time:

| `journal_mode` | `off` | `normal` | `full` | `extra` |
|---|---|---|---|---|
| `wal` | 0, 0.01 ms | 0.003, 0.01 ms | 1, 0.9 ms | 1, 0.7 ms |
| `delete` | 0, 0.02 ms | 3, 1.9 ms | 4, 3.0 ms | 5, 3.6 ms |
| `truncate` | 0, 0.02 ms | 3, 1.8 ms | 5, 2.8 ms | 5, 3.3 ms |
| `persist` | 0, 0.02 ms | 4, 2.0 ms | 5, 3.1 ms | 5, 2.7 ms |
| `memory` | 0, 0.01 ms | 1, 0.5 ms | 1, 0.5 ms | 1, 0.4 ms |

- **The syncs are SQLite's** and hold on any Linux disk. In WAL mode at `normal` only a checkpoint syncs, once in several hundred of these commits.
- **The times are one disk's.** A sync of it took 0.7 ms at the median and from 0.4 to 1.1 ms in the middle half of the runs, so two times less than a sync apart, such as `full` and `extra` in WAL mode, are the same. For another disk, multiply the syncs by what one takes there: `dd if=/dev/zero of=probe bs=4k count=1000 oflag=dsync` writes 1,000.
- **How they were measured** (2027-01-01): `BenchmarkCommit` in `quarrysql/bench_test.go`, each combination 100 commits at a time in 16 rounds, in a new order each round, and the syncs counted with `strace` over 2,000 commits. Linux 7.3 on arm64 in a virtual machine, btrfs, modernc.org/sqlite v1.64.0.

### Write-ahead log size

In WAL mode a commit appends the pages it changed to the `-wal` file, and a checkpoint copies them back into the database. Two settings bound the file:

- **`wal_autocheckpoint`** is how many pages it holds before a commit checkpoints it: 1,000, about 4 MiB at SQLite's page size of 4,096 bytes. A reader's transaction holds back a checkpoint at the snapshot it reads, so a long one lets the log grow past the interval. A larger interval makes fewer, longer checkpoints, and a longer log that each read searches.
- **`journal_size_limit`** is how many bytes of the file stay once a checkpoint has copied its content back and the log starts again. Without a limit the file is never cut, so one large write or one long read leaves it large for good. SQLite's own `0`, the least it can keep, is `1` in `Open`'s setting, whose `0` is its default.

With `wal_autocheckpoint` negative no commit checkpoints. The application then runs `PRAGMA wal_checkpoint(TRUNCATE)` on `DB()` itself, or the log grows without bound.

### Busy timeout

SQLite has one write lock per database. A transaction that finds it held waits up to its connection's busy timeout, then fails with `SQLITE_BUSY` (`database is locked (5)`): `quarry: devices: begin: database is locked (5)` for an update. `Open` sets it from `busy_timeout`; a database the application opens sets `_busy_timeout`, since modernc.org/sqlite's default, 0, fails at once (mattn/go-sqlite3's is 5000). Keep write transactions short: every other writer waits behind one.

Held by `TestOnDisk_AWriterWaitsForTheWriteLockUpToTheBusyTimeout`: with no timeout the update fails at once, having written nothing; with one it writes once the other writer commits.

### Transaction mode

A write that reads before it writes needs the write lock from its read to its write.

- The provider begins the transactions it settles itself — a write's own, and `Provider.Begin`'s — with `BEGIN IMMEDIATE`, which takes the lock as the transaction begins, whatever `_txlock` the DSN names.
- `database/sql` begins the application's own `*sql.Tx`, the one `Tx` wraps, in the DSN's mode: `_txlock=immediate` makes it a write transaction from its start (`Open` sets it).
- Begun `DEFERRED`, the drivers' default, it holds only a read snapshot once a write in it has read. When another writer commits before the write writes, it fails at once, whatever the busy timeout, with `database is locked (517)` (`SQLITE_BUSY_SNAPSHOT`): the write keeps nothing, and the application rolls the transaction back and retries it.
- An update that writes without reading first (no `SkipUnchanged`, no batch) waits for the lock as any writer does.

Held by:

- `TestOnDisk_UpdatesHoldTheWriteLockFromTheirReadToTheirWrite` — an update skipping unchanged rows, a batch, and an update in `Provider.Begin`'s transaction, on a DSN without `_txlock`, and one in the application's transaction begun `IMMEDIATE`: another writer, with no busy timeout, fails at the update's write.
- `TestOnDisk_AnUpdateInADeferredTransactionFailsWhenAnotherWriterCommitsBetweenItsReadAndWrite`.

### Connections

Each connection to `:memory:` is a database of its own, so it takes one connection, and `Open` refuses more; `file::memory:?cache=shared` and `file:<name>?mode=memory&cache=shared` are one database on several. A file database takes several: in WAL mode they read at once, and their writes take turns on the write lock. Every connection stays open (no lifetime or idle timeout): a connection is an in-process handle with nothing to refresh.

### Reader pool

A provider opened with a reader (`Reader`, or `reader_max_open_conns` through `Open`) runs every read outside a transaction on the reader's connections: `List`, `ListPartial`, `Facets`, `Get`, `GetPartial` and `GetMany`, their includes and expansions, and a one-snapshot list's deferred read transaction (`quarry.OneSnapshot`).

Everything else runs on the database `New` was given:

- Every write.
- Every request in a transaction the resource runs in (`In`, `Provider.Transact`).
- The application's own statements (`quarryplan.QueryStatement`).
- The catalog check.
- A read that asks for the writer with `quarry.Primary()`.

More on the reader:

- The reader reads the same file, so it sees every write the database committed; unlike a replica's, its reads never miss one.
- In WAL mode its reads and the database's one writer run at once, neither waiting for the other, so a single writer connection (`max_open_conns` 1, which keeps every write transaction strictly ordered) serves beside several readers.
- In rollback-journal mode a reader's open transaction holds off the writer's `COMMIT`, as any reader's does, so a reader pool pays off in WAL mode alone.
- A database the application opens for `Reader` takes quarry's functions (`Register`), `_pragma=query_only(1)` so nothing writes on it, `_txlock=deferred` so a read transaction takes no write lock, and the busy timeout.
- A reader that keeps a transaction open holds back the WAL's checkpoint, so the `-wal` file grows until it ends: keep read transactions short.
- Every stage run on the reader reports `observe.Stage.Reader` ([observe stages](observability.md)).

## Statement cache

modernc.org/sqlite prepares, runs and finalizes a statement for every `QueryContext` and `ExecContext`, so SQLite compiles its text every time it runs, and every statement quarry sends runs that way. A connection a `Connector` opens (`NewConnector(dsn, size)`; both of `Open`'s pools, of `statement_cache_size`) keeps the statements those calls prepare, by their SQL, up to its size, finalizing the least recently run to keep another, and runs a statement it keeps again by binding the new arguments:

- A statement belongs to its connection: nothing is shared between connections, and closing a connection finalizes the statements it kept. `database/sql` hands a connection to one goroutine at a time, so a kept statement never runs on two at once.
- A kept statement serves one run at a time. The same SQL run again on the connection while the first run's rows are open, such as a nested read in a transaction, gets a statement of its own, finalized when its rows close (`Busy`).
- A statement evicted while its rows are open serves them and is finalized when they close. A run that fails, its statement's or its rows', finalizes the statement, and the next run of its SQL prepares it again.
- Memory: each kept statement holds its compiled program, so a connection holds at most `size` of them.
  - The corpus workload's 76 statements, lists, facets, includes and updates of a few joins and JSON paths each, held 1.5 MiB once kept (`DBStatusStmtUsed`), about 21 KiB a statement, so a connection whose cache is full of such statements holds about 2.6 MiB at the default 128.
  - SQLite allocates it through modernc.org/sqlite's C heap, so it shows in the process's RSS and not in a Go heap profile.
  - The connector prepares through the driver's `PrepareContext`, which modernc.org/sqlite (from v1.64.0) prepares with `SQLITE_PREPARE_PERSISTENT`: a kept statement takes none of its connection's lookaside memory, which stays free for the small allocations of the statements it runs.
- With STAT4 statistics (after `ANALYZE`), SQLite estimates some plans from the values bound to their parameters, and compiles such a statement again when a run binds a value that could change its plan; the cache saves the first compile only.
- Effect: on the corpus workload (`BenchmarkWorkload`, Linux arm64, eight interleaved rounds each way), SQLite's compiles took 30.5 µs of quarry's CPU per request without the cache and 4.1 µs with it, the second compiles STAT4 asks for being the rest, and the requests' geometric mean time fell 17.6%. Cases that read thousands of rows a request gain within noise.
- `Statements()` (`Database`, across both pools; `Connector`) counts the runs since the connector was made: `Hits` ran a kept statement, `Misses` prepared one that was then kept, `Busy` prepared one of their own beside a running kept one, `Evictions` stopped keeping the least recently run. `Misses` and `Evictions` that keep rising together mean the statements a connection runs outnumber the size.
- A connection the connector opens with a size above zero wraps the driver's own and forwards `database/sql`'s optional interfaces, column scanning (`driver.RowsColumnScanner`) included. The driver's interfaces beyond `database/sql`'s (`NewBackup`, `Serialize`, `FileControl`, `DBStatus`) are on the connection its `Unwrap() driver.Conn` returns; `sqlite.Limit` unwraps it itself. With size 0 the connections are the driver's own.

Held by `TestConnector_*` (`statements_internal_test.go`, under `-race`):

- A run again on the kept statement and the close that finalizes it.
- The same SQL beside its open rows.
- An eviction while its rows are open.
- A failed insert and a failed select.
- Sixteen goroutines on two connections of a file database.
- The driver's interfaces through `Unwrap`.

And by `TestOpen_KeepsTheStatementsOfBothPools`, the writer's and the reader's counted together. The corpus and the workload run with the cache on; `QUARRY_SQLITE_STATEMENT_CACHE_SIZE=0` runs this module's tests without it.

## Backup

Copy a live database with `VACUUM INTO` or SQLite's online backup API, not by copying its file: in WAL mode committed transactions sit in the `-wal` file until a checkpoint moves them into the database file. Either runs beside a writer in WAL mode and copies what is committed: the rows, and index entries that agree with quarry's functions. Open the copy as the original was opened, with the functions registered; it resumes the original's keyset cursors.

- `VACUUM INTO 'path'` (on `quarrysql.Database.DB()`, or a database the application opened) writes a compacted copy in rollback-journal mode, rebuilding every index, so an index on quarry's functions needs them on the connection that runs it: on a connection without them it fails with `no such function: parse_decimal_key`. Open the copy with `_journal_mode=WAL` to serve it in WAL mode.
- The online backup API copies the database page by page, WAL mode included, and calls no function. modernc.org/sqlite offers it on its connection, through `sql.Conn.Raw`, behind the connection a `Connector` wraps it in (`Unwrap`):

  ```go
  conn, err := db.DB().Conn(ctx)
  defer conn.Close()
  err = conn.Raw(func(driverConn any) error {
  	wrapper, wraps := driverConn.(interface{ Unwrap() driver.Conn })
  	if wraps {
  		driverConn = wrapper.Unwrap()
  	}
  	source := driverConn.(interface{ NewBackup(string) (*sqlite.Backup, error) })
  	backup, err := source.NewBackup("/backups/app.db")
  	if err != nil {
  		return err
  	}
  	_, err = backup.Step(-1) // every page in one step
  	return errors.Join(err, backup.Finish())
  })
  ```

  The copy holds the connection, one of the pool's, while it runs. mattn/go-sqlite3 offers the API on the destination's connection: `(*SQLiteConn).Backup("main", source, "main")`.

Held by `TestOnDisk_ABackupCopiesRowsStoredResultsAndCursors` (each way, beside a writer holding an uncommitted change, the online backup also on a connection without the functions) and `TestOnDisk_VacuumIntoNeedsQuarrysFunctions`.

## Timeouts

Every statement of a list, and of a write up to its settle, takes the caller's context, as does a write's or `Provider.Begin`'s wait for a connection; give the request a deadline. The `BEGIN IMMEDIATE`, a one-snapshot list's `BEGIN DEFERRED`, and the settle run past the caller's cancellation:

- In a scoped transaction each settling statement is bounded by `SettleTimeout` (default `10s`).
- The `COMMIT` or `ROLLBACK` of a transaction the provider began takes no deadline, and the busy timeout bounds its wait for a lock.

## Transactions

A write holds a write transaction from its first statement (an update's `Current` or `Owner`, a delete's `lock`, a create's first `insert`) to its last; a batch holds one for every chunk. Keep batches bounded (`quarry.WriteLimits`, `quarry.WithLimits`) so the write lock is short. A one-snapshot list (`quarry.OneSnapshot`) holds a read transaction and a connection from its page to its last include; in rollback-journal mode every writer's `COMMIT` waits for it ([lists](../reference/sqlite.md#lists)).

## Health

`Database.Ping(ctx)` answers a readiness probe, pinging the reader too when one is open (`quarrysql: pinging the reader: …`). An explicit `quarrysql.Reader` overrides `reader_max_open_conns`. `Open` still validates the configuration and skips opening the configured reader. `Database.Reader` returns the pool used for reads. `Database.Close` closes only the pools it opened. Close a supplied reader yourself after draining requests.

## Observability

The package emits no metrics or logs of its own.

- `quarrysql.Database.Statements()` (`Connector.Statements()` for a database opened through `NewConnector`) counts the statement cache's hits, misses, busy runs and evictions for the pools it opened. It excludes an application-supplied reader.
- `Observer` reports each statement as a stage, under its name and relation, whose `Statement()` is the name its failure carries (`quarryerr.StatementError.Statement`), with its parameters' types, the rows it read or changed and its error ([observe stages](observability.md)).
- It reports every statement of a resource's requests (a create's `insert` and a delete's `lock` and `delete` among them) and the catalog check's `catalog`. It reports the `begin` (taking a connection and its `BEGIN` together), `commit`, `rollback`, `savepoint`, `release savepoint` and `rollback to savepoint` that hold them, and the `begin`, `commit` and `rollback` of a transaction `Provider.Begin` began.
- The `COMMIT` and `ROLLBACK` of the application's own transaction (`Tx`) are its own, and are not reported.
- Without an observer a stage costs one nil check and no allocation.
- A missing function registration surfaces as the statement error under [functions](../reference/sqlite-functions.md).

## Cost

One Go call per row for each decimal expression a statement evaluates, and for each number a facet keys.

- An update that skips unchanged rows makes two `parse_canonical` calls per row for each by-value column whose stored text differs from the written one, and none for a row that holds that text. A merge, a member write and an append make one more per row they write.
- A `parse_canonical` call is linear in its text. It is one pass over a document already in [the form quarry stores](../reference/sqlite.md#stored-documents-and-arrays), and a decode and re-encode of an array and of a document spelled otherwise, such as one a merge added a member to out of name order, or one whose strings hold escapes.
- On 4,096 rows of 250-byte documents a merge's one call costs about 1 µs a row, and 8 µs where it decodes (`BenchmarkWriteDocuments`).
- A decimal's key is one byte for zero; otherwise the value's significant digits plus three bytes, and one more for a negative, which ends with a terminator.
- A list of a resource keyed by an inet or cidr makes one `parse_network_key` call per row it orders or seeks over, each parsing the key's text, unless an index on the key serves it. The key is 10 bytes for an IPv4 value and 34 for an IPv6 one.
- An interval filter makes one `parse_interval_key` call per row it compares, each parsing the stored text, unless an index on the key serves it, and one per operand or set member. The key is 16 bytes.
- A geo filter is one call per row, which decodes the point's JSON text: a distance then iterates a handful of times (more near the antipode), a polygon test is linear in its points (at most 100).

## Indexes

No index serves a geo filter, a search or an `$ilike` filter on SQLite; each reads every row its other predicates leave, calling `quarry_fold` once per row for each searched or matched field, so it costs O(rows × text). SQLite indexes an expression of deterministic functions.

- `CREATE INDEX … ON t (parse_decimal_key(amount), id)`, the key and then the keyset's tiebreaker, serves decimal equality, sets, ranges, sorts and keyset seeks.
- Beside it, `CREATE INDEX … ON t (parse_interval_key(retention))` serves an interval column's `$eq` and `$in`, which compare `parse_interval_key` of the column ([plan](../../internal/corpus/plans/intervals.go)); an interval array is JSON text, which no index reads.
- A resource keyed by an inet or cidr column orders and seeks its pages by `parse_network_key(key)`, which the primary key's own index on the text does not hold. `CREATE INDEX … ON t (parse_network_key(key))` serves its pages, forwards and backwards, without a sort ([plan](../../internal/corpus/plans/plans.go)); equality on the key still uses the primary key.
- An index on them needs the functions on every connection that writes the table, the `sqlite3` shell included, since its maintenance calls them.
- A [database enum](../reference/value-types.md#database-enums) column holds its label as text and orders and seeks by its label's position, a `CASE` naming the labels in the tag's order from 0, which no index on the text holds.
- `CREATE INDEX … ON t (CASE level WHEN 'low' THEN 0 WHEN 'medium' THEN 1 WHEN 'high' THEN 2 END, id)` is the `CASE` as quarry writes it and then the keyset's tiebreaker. It serves the enum column's sorts and keyset seeks without a sort ([plan](../../internal/corpus/plans/plans.go)), and an enum key's pages take the `CASE` alone. Equality and sets compare the text, which an index on the column serves.
- The `CASE` calls no function. Recreate the index when the tag's labels change, since the `CASE` changes with them.
- A text that is no label orders as NULL: `CHECK (level IN ('low', 'medium', 'high'))` keeps it out of the column.

A read or a write that lists its rows by key looks each one up, whatever other indexes the table has and whether or not `ANALYZE` has run ([plan](../../internal/corpus/plans/key_lists.go)):

- That covers `GetMany`, a write by keys, an `OnConflict` create's read of the rows it met, and a filter with `$in` on the key, or on the column a `quarry.Unique` or `quarry.LiveUnique` holds beside the tenant's.
- An owner's related rows and pairs are found by the relation's index the same way, so index a pair table's owner columns even where another index leads with the tenant.
- SQLite does not see how long a bound list is and, until `ANALYZE` has run, takes any index that is not unique for ten rows a value, a whole tenant's included. quarry's statements say which condition finds the rows: `likelihood("docs"."id" IN (…), 0.000001)` is the one to search by, `likely("docs"."tenant_id" = ?2)` one that most rows meet, and `+(…)` one checked of the rows found. None of them changes what the statement selects. A resource or a relation keyed by a decimal, which SQLite compares by `parse_decimal_key`, takes no hint.
- Every other filter is left to SQLite's planner. Run `ANALYZE` after a bulk load, so that it can tell a selective index from one on a status.

## Stored results

What `parse_canonical` returns for a document or an array is the text quarry stores, so a change in it is a breaking change, after which [stored rows are rewritten](#rewriting-documents-and-arrays). No index needs it: index the column, whose text is that form.

- What `parse_decimal`, `parse_decimal_key`, `parse_decimal_float32`, `parse_network_key` and `parse_interval_key` return for a stored value is a persisted format, held by every index on them.
- So are the order of `quarry_decimal`, held by every index on a column that declares it, and what the `quarry_decimal_*` functions return, held by stored generated columns and partial indexes.
- The bytes of `parse_decimal_key` are pinned by golden vectors in `internal/decimals`, those of `parse_network_key` in `core` (`network_key_test.go`), and those of `parse_interval_key` in `core` (`interval_key_test.go`).
- Any change in what one of them returns for a value already stored is a breaking change, whether it changes a key's bytes or which values have a result at all: 0.15.0 reads a BLOB as no decimal (NULL), where 0.14.0 read the decimal text a BLOB held.
- SQLite trusts a deterministic function to return what it returned when an index entry was written, so after such a release an index built before it answers equality, ranges, sorts and keyset seeks with other rows than a scan finds, without an error, until it is rebuilt. See [upgrading across a change in results](#upgrading-across-a-change-in-results).

## Rewriting documents and arrays

A document or an array stored by an earlier release or another writer can hold [another spelling than quarry stores](../reference/sqlite.md#stored-documents-and-arrays).

Run these through the application's driver, on a connection with the functions registered, for each document column `doc` of a table `t`; for an array column pass its kind, such as `'array:uuid'`. Leave out a column whose type writes its own text (a `driver.Valuer`, the column declared neither a JSON type nor a native array), since text such as `1.10` would be rewritten as a number:

1. Find text that is not JSON, which `parse_canonical` refuses, and repair it: `SELECT … FROM t WHERE json_valid(doc) = 0`.
2. Under a unique index, find the rows that hold one document and decide which to keep, since the rewrite of the second fails with `UNIQUE constraint failed`: `SELECT parse_canonical(doc, 'document'), count(*) FROM t WHERE doc IS NOT NULL GROUP BY 1 HAVING count(*) > 1`. An index of several columns groups by those too.
3. Rewrite the rest: `UPDATE t SET doc = parse_canonical(doc, 'document') WHERE doc IS NOT parse_canonical(doc, 'document')`. It writes only the rows it changes, so running it again writes none. It holds the write lock throughout; on a large table, add a key range to its WHERE and run it range by range.

It moves no version or update stamp, since the documents' values stay. A row's state token (`rowtag.Digest`) is of the value, so it stays too.

## Upgrading across a change in results

Run these on a connection with the functions registered, through the application's driver: maintaining an index on them calls them, and the `sqlite3` shell has none of them. For each table `t` with an index on a decimal function of a column `amount`:

1. Find the values whose result changed; for 0.15.0, BLOBs: `SELECT count(*) FROM t WHERE typeof(amount) = 'blob'`. quarry writes a decimal as canonical TEXT, so only rows the application wrote itself, from a Go `[]byte`, hold one.
2. Convert them to TEXT: `UPDATE t SET amount = CAST(amount AS TEXT) WHERE typeof(amount) = 'blob'`.
3. Rebuild the indexes: `REINDEX t`, or each index by name. A value left unconverted is then NULL in the index as in a scan.
4. Check: `PRAGMA integrity_check(t)` returns `ok`. Before the rebuild it names each index that disagrees with its rows: `row 1 missing from index t_amount`.

Converting before the upgrade, on the release that wrote the BLOBs, keeps the indexes consistent throughout, since that release reads the converted text as it read the BLOB; steps 3 and 4 after the upgrade cost a rebuild and confirm it.
