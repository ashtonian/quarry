# quarry/internal

The packages under `internal/` are quarry's implementation. No code outside the module imports them, so none has a README of its own: each is documented by its package comment (`go doc ./internal/<name>`), and this page maps them for a contributor. `pgxconn` is a module of its own, which the provider modules import, and has [its own README](pgxconn/README.md).

The root package forwards to `engine` everything that does not depend on a row type; [its files](#engine-code-map) are mapped below. The [package overview](../README.md#packages) lists the public packages, and its [code map](../README.md#code-map) the root package's files. Everything else is in the [documentation index](../docs/README.md).

## Code map

| Package | Responsibility |
|---|---|
| [`engine/`](#engine-code-map) | Everything of the root package that does not depend on a row type, which the root forwards to and Go compiles once: declarations and binding, request parsing and composition, the catalog check, scans, sinks, models, relations, schema documents and the registry |
| `backend/` | The contract between the engine (`internal/engine`) and the SQL executor the providers share (`internal/sqlexec`), which imports `filter`, `patch`, `core`, `quarryerr` and `observe` alone |
| [`violation/`](#violation) | What a constraint a database refused a write for is named by: the declaration, the members of the body and the row, told by what the statement wrote |
| `sqlplan/` | Composed requests compiled to SQL for a dialect, each statement in this one place. The root package's SQL builders and the SQL executor both call it |
| `sqlwrite/` | The SQL a write renders whose form differs between databases, the contract `patch/patchsql` and `internal/sqlplan` consume and the `filter` dialects implement beside their read-side SQL |
| `sqlexec/` | The executor the providers share (`quarrysql`, `quarrypgx`, `quarrycrdb`): each request compiled through `internal/sqlplan` and its statements sent in their order and round trips, their rows handed to the request's sink |
| [`pgxconn/`](pgxconn/README.md) | A module of its own: the pgx transport `quarrypgx` and `quarrycrdb` share |
| `modeltest/device/`, `modeltest/tag/` | Two definitions in two packages, neither importing the other, that a model in `internal/apitest/model`'s tests relates both ways (`TestModel_RelatesDefinitionsOfPackagesThatImportNeither`) |
| `providertest/` | What every provider's tests share without a database |
| `corpus/` | The database-backed corpus every provider is held to — `corpus.Run(t, engine)`, which `quarrysql`'s, `quarrypgx`'s and `quarrycrdb`'s `TestCorpus` run on SQLite, PostgreSQL and CockroachDB, each case on a fresh database and asserting the rows read and stored |
| `observertest/` | A module of its own, never published: the observers (`quarryslog`, `quarryprom`, `quarryotel`) held to what SQLite and PostgreSQL report of the corpus' observed cases, through the providers' public API |
| `quarrytest/` | The fixtures `internal/apitest`'s tests and the corpus share (model types, the resources built on them, the calls that run them), and `AssertRequestTerms`, which holds a refusal's message to the request's terms: no Go type and no struct tag |
| `routebench/` | The benchmark of a resource's HTTP routes on a provider, from each request to its answer, which the provider modules run on their databases |
| `pairkeys/` | The keys a membership change names, read as the keys a relation's pair table holds: the rule `patch` applies to a row in memory and `patch/patchsql` binds |
| `patchplan/` | A composed patch as data, with no SQL: what `patch` decides and applies, and `patch/patchsql` renders |
| `patchtest/` | The patch schemas and row types patch's tests and the corpus share, and `Render`, a patch composed and rendered in one call |
| `stencilprobe/` | Quarry's generic API used for a row type as an application uses it (`Use`), from a package that binds one row type (`one`) and one that binds two (`two`) |
| `alloctest/` | The bytes a call allocates (`Bytes`), which a test holds to a budget |
| `apitest/declare/`, `apitest/resource/`, `apitest/model/`, `apitest/read/`, `apitest/write/`, `apitest/wire/`, `apitest/build/`, `apitest/fixture/` | The root package's black-box tests, by topic, each package holding only `_test.go` files that import `quarry` as an application does. `fixture` holds the row types, resources, providers and assertions more than one topic shares |
| `doctable/` | A guide's table rendered from the code that determines it, kept prose cells and all, and checked or rewritten by a test (`-update`): `internal/apitest/wire`'s `TestDocTables` and the corpus's `TestCapabilityMatrix` |
| `coretext/` | What the parts of `core` share below its type model: RFC 6901 JSON Pointer syntax, the JSON number grammar, the JSON text of a Go value, the check that refuses request text no backend compares as written and the enum tag's writer |
| `corebase/` | What the parts of `core` share below its type model: decimal text arithmetic, and the reflection helpers and limits the type model (`core`) and the rules for values (`core/corevalue`) both use |
| `jsondoc/` | What the filter grammar and its backends share below the grammar, naming none of its types: it reads a JSON document column. Of quarry it imports `core`, `core/corevalue`, `decimals` and `geo` |
| `filterbase/` | What the filter grammar and its backends share below the grammar, naming none of its types. Of quarry it imports `core`, `core/corevalue` and `quarryerr` |
| `filterkit/` | What the filter grammar's two backends, `filter/filtersql` and `filter/filtermem`, share above the grammar, which the grammar itself does not use. Of quarry it imports `filter`, `core/corevalue`, `filterbase` and `geo` |
| `dialect/` | Dialect primitives and their names, the contracts of an insert's and an update's rows (`InsertRows`, `UpdateRows`), an array of UUIDs, dates, times or intervals any driver binds (`ArrayParam`), SQL string literals (an escape string on PostgreSQL for text holding a backslash, so it reads as itself whatever `standard_conforming_strings` is) and SQLite JSON paths that read every label as itself |
| `shapes/` | The gowalker engines and checks core and the internal packages share (encoding/json's member naming, a stored document's compiled shape, an unwritable field's refusal), so core's API names no gowalker type |
| `exactjson/` | The decode a request's and a row's documents share, as encoding/json decodes but for a number in an `any`, a `json.Number` of its text, its options compiled once per type so a type with no `any` pays nothing (`exactjson.For`); an `any`, a `map[string]any` and a `[]any` are read by a walk of the document's tokens rather than by reflection |
| `jsonkeys/` | A stored document's member spelling against its Go type, compiled once per type and read only for a type whose decode a spelling can change (`ValidatorFor`), and whether encoding/json can decode every member it writes (`CheckDecodable`) |
| `jsonmerge/` | RFC 7396 merge |
| `jsonmask/` | The one masked encoding, a value encoded and narrowed to the members a field mask keeps as its encoder wrote them, which `Partial` and the corpus's masked `List` pages both write through |
| `cursor/` | The bounded MessagePack cursor envelope |
| `decimals/` | Decimals as documents and SQLite hold them with their order-preserving key |
| `canonical/` | The form a stored value is compared in when an update skips unchanged rows (SQLite's `parse_canonical` and `ComposedPatch.Apply`) |
| `geo/` | The WGS 84 geodesic distance and planar point-in-polygon test geo filters use outside PostGIS |
| `httpjson/` | The JSON media type and response encoding, without the transport, that a list body is read and `quarryhttp` answers with |
| `reqbody/` | The bounded read of a request body (to its limit, one byte past it telling a body over it, whatever the limit) and the refusals of one over it (E2136), one that does not parse (E2137) and one of another shape (E2086), which quarry's body parsers and `quarryhttp`'s codec bodies share |
| `dbtest/` | A database whose connections report each statement to a hook its context carries, over whichever connector a provider's tests pass (`Hooked`, `OnStatement`), the rows a test reads back (`QueryRows`, `Exec`), and the network between the two, which counts round trips, lengthens them and loses answers (`Wire`), importing no driver |
| `ordertest/` | The canonical order of every scalar type that comparators, canonical text, filters, keysets, keys, policies, facets and both dialects' ORDER BY are held to |
| `intervalgrid/` | A grid of mixed-sign intervals with PostgreSQL's exact comparison of them and the pairs CockroachDB's own `=` miscalls, which `corevalue.IntervalKey` and every provider's interval filters are held to |

## What each package holds

What a package above holds beyond its one line.

### `engine/`

- Each root type an application reads is declared in the root with its documentation. The engine's counterpart is an identical struct the root's converts to, a type the root's is defined over, or the target of a root alias (`TestSurface_DeclaresWhatACallerReads` holds the root to that).
- A generic root type embeds a `Handle`, which only quarry's packages make (`Wrap`) or open (`Of`).
- It imports neither the root package nor any package that does.

### `backend/`

It holds:

- The errors the executor and the transports raise (`ErrCommitUnknown`, `ErrSerialization`, `ErrSnapshotIsolation`, and `StatementFailed`, which builds a `*quarryerr.StatementError`), so a transport raises them without importing the engine, which aliases the three sentinels.
- The catalog a provider reads for the check (`CatalogReader`, `CatalogRead`: the columns of each table found, its unique indexes and foreign keys, and whether the connection enforces foreign keys, `TableConstraints`, `UniqueIndex`, `ForeignKey`).
- A constraint a statement violated (`Violation`, classified by the provider), which [`violation/`](#violation) tells as the error the write returns.
- The requests the executor runs:
  - `ListRequest`, `QueryRequest`, `UpdateRequest`, `UpdateBatchRequest`, `InsertRequest`, `DeleteRequest` (with `Pairs`: the many-to-many pairs a hard delete removes).
  - Each write with the constraints the root's catalog found of the tables it writes (`Constraints`): the name of its table's key constraint, and the columns of each named unique constraint and foreign key.
  - Each request with the resource's descriptor `Resource` (`Relations` and `Tables`: the relations and tables its statements reach, which its catalog check reads and its statements must be typed for; `SQL`, its `SQLResource`: the projection and its terms, rendered for the provider's dialect).
  - A list's `Columns`, the subset of the resource's columns a field mask's list reads, nil for all.
- The sinks the engine implements (`ListSink`, `QuerySink`, `UpdateSink`, `BatchSink`, `InsertSink`, `DeleteSink`) and the rows handed to them (`Rows`).
- The update checks every executor makes before it writes:
  - `UpdateOptions.Compose`: the update's sets, stamp and counters as `patch.ComposePatch` options.
  - `Resource.CheckUpdate` and `CheckBatchRow`: an identity column a composed update writes, and a batch row's relation operations and stored-row preconditions, which the SQL plans refuse before they compile the update.
- The request a provider runs and the stages it reports to the provider's observer:
  - `Observing`, held once per provider and nil without an observer.
  - `Request`, whose `Attempt` a provider that retries a transaction advances, which runs a stage (`Run`, `RunSpan`) and settles what a stage took (`Settle`: the end as a stage, and the undo when the observer panics before the end runs, so nothing is left held).
  - `StageSpan`, an observed stage's state, the zero span reporting nothing.
- The release of quarry the contract is part of (`ReleaseMajor`, `ReleaseMinor`, `ReleasePatch`), which each provider module's `contract.go` requires at compile time.

### `violation/`

`Error` tells a `backend.Violation` as the `*quarryerr.ConstraintError` the write returns. The executor calls it for a statement that failed, and the engine for a create's conflict it finds itself. It stands on the contract and the dialect's rounding (`sqlwrite`), and holds:

- What a statement wrote (`Written`, [`written.go`](violation/written.go)): each row's columns with the members a body gave them by, and the constraints of the tables it wrote. `OfInsert`, `OfUpdate`, `OfUpdateBatch`, `OfInsertRelations` and `OfUpdateRelations` read it off the request, once a statement has failed or a value overflows.
- The constraint's name and columns ([`violation.go`](violation/violation.go)): the descriptor's declared `Unique` or key, or the catalog's unique constraint or foreign key of the name the database reports.
- The value a column cannot hold ([`fit.go`](violation/fit.go)), found by holding each written value to its column's type, since PostgreSQL and CockroachDB name neither the column nor the row.
- The value a database would store as one no answer carries ([`overflow.go`](violation/overflow.go)): a timestamp rounded past the year 9999, a time of day to `24:00:00`, or an infinity for a number past CockroachDB's `REAL`. The database raises nothing, so the executor asks `Overflows` before a write's first statement.

### `sqlplan/`

It compiles:

- A list's page, fragment, count, facets and includes, and each expansion's statement, each owner's first pairs joined to the related rows.
- An update's `Current`, `Conflict`, `Lock` and `Owner`, then its relation statements and rereads for its owners' keys.
- An update batch's reads, in chunks bounded by the parameters each statement binds, and its writes, a statement for the rows that assign the same columns alike and one for each other row. For an upsert's merges, the statements that replace the pairs of all its rows too (`sqlplan/batch_pairs.go`).
- An insert's chunks, as many rows a statement as the dialect's parameter budget holds (`InsertRows`: one array per column on PostgreSQL and CockroachDB).
- A delete's `Lock`, a target of several rows in key order and a filter target counted to one row past its bound, and its `DELETE … RETURNING`.

Each entry point compiles for the dialect the request's catalog types and refuses a resource whose tables that dialect cannot type (`Typed`: CockroachDB's before a read has found them, `ErrCatalogUnchecked`).

### `sqlwrite/`

`sqlwrite/` is internal so that no write method is part of `filtersql.Dialect`'s or `patch`'s exported contract. The contract (`Dialect`, `Of`):

- A patch's SET expressions, change predicate and document member writes and tests.
- A membership insert's rows without a target table.
- An insert's rows and parameter budget, and whether `RETURNING` keeps their order.
- A timestamp as its column holds it (`HeldTimestamp`), by the database's rounding and the precision the column declares.

### `sqlexec/`

`sqlexec/` sends each request's statements in their order and round trips:

- A list's page, count and facets, then its includes and expansions.
- An update's `Current`, `Conflict`, `Lock` and `Owner`, its relation statements, its touch and its reread.
- A batch's every `Current`, then every `Owner`, with the statements that replace its rows' pairs, their touch and their reread.

It also holds:

- What a provider module implements (`Conn`, `DB`, `Tx`, `Step`):
  - Every statement is a stage of the request's `backend.Request`, which `Conn.Transact` and `Conn.Snapshot` hand back to the work they run, per attempt, and `DB.Begin` takes for its connection and `BEGIN`, naming a failure by its stage.
  - A `Tx`'s `Commit` and `Rollback` return the cause, which `quarry.Tx` names.
- The settle bound (`Settle`).
- What a provider package hands the engine (`Config`): its name, dialect, database, reader handle, settle and catalog timeouts, which `Validate` refuses unless positive, observer, catalog readers, `RequireTenancy`, and `OnBind`, which only tests set to keep each descriptor the root package builds.
- The database the root package opens from that `Config` and runs every request on (`Open`, `Database`):
  - `Writer` and `Reader`, the executors outside a transaction.
  - `Begin`, `Attempts` and `Join`, which joins a `Transaction`, one it began or an application's a provider wrapped, `NewTransaction`.
  - `Catalog`, the check's reader, each read a request of operation `check` bounded by the catalog timeout.
  - `Bound`, told of each resource bound, which it hands `OnBind`.
- The executor itself (`Executor`): `List`, `Facets`, `Query`, `Update`, `UpdateBatch`, `Insert`, `Delete`, `Atomic`, and `TxCatalog`, the catalog reader of a transaction the provider reads its catalog in. The commit and rollback of a transaction the provider began are reported as the `transaction` operation's stages.
- `sqlexectest.NoDatabase`, a transport that sends nothing, for tests of what a resource compiles.

### `pgxconn/`

It holds, with the transport:

- Its batches and the stages they report.
- The acquire stage.
- Transactions and savepoints.
- The one-snapshot read and its isolation check.
- Which failures are `ErrSerialization` and `ErrCommitUnknown`.
- A provider's retry of its own transactions.
- The pool configuration and the server's product.

### `providertest/`

It holds:

- A provider that compiles statements for a dialect and runs none (`Compile`; a statement it would send fails with `ErrNoDatabase`) and a transaction of it (`Tx`).
- A provider whose database answers every statement with a verdict the test names (`Refusing`).
- A configuration struct's tag defaults (`Defaults`).
- The savepoint cases of a transport that takes the savepoint by a statement of its own (`SavepointStages`), which `quarrysql`'s is.

### `corpus/`

`corpus/` covers the executor contract, lists, keysets, facets, filters, keys, values, updates, policies, relations, tenancy and reserved identifiers. It also covers SQLite's query plans, filter's builders run on the database, patch's SQL and its agreement with the applier and with `ComposedPatch.Apply` over the stored row, string literals and the geo measures against PostGIS.

More on the corpus:

- The cases live in a package for each topic under `corpus/` (`documents`, `plans`, `provider`, `reads`, `relations`, `rules`, `tenancy`, `updates`, `valuers`, `values`, `walks`, `wire`, `writes`), each listing its own in `Cases` (`cases.go`), over `corpus/kit`.
- `corpus/kit` holds the engine a provider's tests supply (`kit.Engine`), the backend a case opens on it (`kit.SQLBackend`), `kit.Case`, and the fixtures and assertions more than one topic shares.
- A topic imports `kit` alone, and `corpus` holds `Run` and the list of every topic's cases (`cases.go`), so each topic compiles on its own, within the bound `make compile-memory` holds every compile to ([compile memory](../docs/internals/compile-memory.md#compile-memory)).
- Its database workload (`plans.RunWorkload`, `plans.BenchWorkload`, which `TestWorkload` and `BenchmarkWorkload` run on every provider): a seeded catalog's requests answered against `testdata/workload.json` and hand-written SQL, every statement's plan held to a structural budget, and every request to one of allocations and of round trips ([database workload](../docs/internals/database-workload.md)).
- The executor seam (`kit/seam.go`): the provider a provider's `sqlexec.Config` opens, with the descriptors its resources declared through `OnBind` and a `sqlexec.Database` opened from the same config, for the cases that drive `Insert` and `Delete` no verb sends yet.
- The seam's write cases (`updates/writes.go`): inserts and deletes, their chunks, stages and conflicts, an update's unique conflicts, and the catalog's refusal of a unique constraint the schema lacks.
- The capability matrix (`kit/capabilities.go`: each row and the engines that refuse it, each case naming the rows it covers, the cases asserting a refusal asking the declaration), which `TestCapabilityMatrix` renders into [the capability matrix](../docs/reference/capabilities.md) through `corpus.CheckCapabilityMatrix`.
- The tests of the corpus's packages are external packages (`TestTestsAreExternal`), since a test file in a package of the corpus makes every load of that package with its tests (`go test`, `go vet`, staticcheck, golangci-lint) compile it twice at once.

### `stencilprobe/`

In `stencilprobe/`, the difference between `one`'s and `two`'s archives' instantiated quarry functions is what one more row type costs to compile, which `TestStencilsPerRowType` bounds. `stencilprobe/handles/` is the same probe of a catalog written by hand, one handle of every type `quarry/client` has. The SDK client's is in its module (`client/quarryclient/internal/stencilprobe`).

### `apitest/`

Its topics:

- `declare`: definitions, options, enums, keys, the capability declarations.
- `resource`: a bound resource's schemas, plans and builders, and the declarations `quarry.New` refuses.
- `model`: models, relations, tenancy.
- `read`: lists, gets, expansions, scans, read expressions, execution, plans.
- `write`: creates, updates, patches, bodies, unverified keys.
- `wire`: the conformance corpora in `testdata/` and the generators that rewrite them with `-update`, wire envelopes, the schema registry and its document, coded errors, the guides' examples and rendered tables, `TestDocTables`.
- `build`: sources, stencils, concurrency under `-tags=concurrency`, observers, retries, benchmarks.

The root directory keeps only its examples (`example_test.go`, `example_guides_test.go`) and its internal tests, and each topic compiles as a test binary of its own, within `make compile-memory`'s bound.

### `coretext/`

`coretext` imports the standard library only. `core` forwards to it (`ParsePointer`, `FormatPointer`, `EscapePointerToken`, `FormatEnumTag`) and so does `core/corevalue` (`CheckText`, `ErrInvalidText`), and `quarryerr` reads a path and describes an enum by it without the type model. It also holds the JSON number grammar (`ScanNumber`, the one reader of number text) and the writer of a Go value's JSON (`Marshal`, `EncodeJSON`).

### `corebase/`

It holds:

- Decimal text arithmetic (`ParseDecimal`, `RenderDecimal`, `FloatDecimal`, the digit bound).
- The reflection helpers and limits, among them:
  - `HeldAsIs` (a value of a type every provider holds as it is: a builtin scalar, a `json.Number`, a `time.Time` or one of `rowtype`'s).
  - `Follow` (the value a chain of pointers and interfaces leads to, refused past `MaxDerefDepth`, 32, so one that holds itself is an error and no loop: the one bound `core.Deref` and every reader in `core/corevalue` follow a chain by).
  - `JSONKind` (the JSON kind a refusal names a value by, `a string` or `an object`, in place of its Go type: the one namer `core`, `core/corevalue`, `patch` and `filter` share).

Of quarry `corebase` imports `rowtype` and `coretext` alone, and nothing in it names a type of the model.

### `jsondoc/`

It holds:

- `Document`: the document's text and an index of its values in fixed-size, pointer-free entries, a member found by binary search over its object's sorted members, decoded to Go values on demand.
- The parser, which accepts and reads what encoding/json's Decoder does through a pooled parser of bounded retention.
- jsonb's `=`, `@>` and `?` on a document, decoded or on a `Document`'s entries.
- The reading of a path's member as a value of its declared type.

`filtermem.Document` is an alias of `jsondoc`'s `Document`, so the type's fields and methods stay unexported and what the grammar and the evaluator need of one is a function that takes it (`filtermem`'s `TestDocument_AliasCarriesNothingExported` holds it to that).

### `filterbase/`

It holds:

- The LIKE pattern syntax of `$like` and `$ilike` (the check, the escape, the match and the translation to GLOB).
- Quarry's own state on a field schema and on a JSON path (`Field`, `Path`), which `filter.FieldSchema` and `filter.JSONPath` embed unexported (`FieldState`, `PathState`) so that it is no part of their API, and which the module's packages read and set through `OfField` and `OfPath`.
- `WrittenText`, the column whose Go type writes its own text.
- The errors of a refusal that names a field, a lookup or a relation, with the two sentinels `filter` exports as its own (`ErrPolicyInvalid`, `ErrRelationUnresolvable`).
- The reading of a lookup's stored value, a path member's type, a distance and a tenant value.

### `filterkit/`

It holds:

- The refusals of a filter no statement renders and no plan evaluates (`ErrNilNode`, `NoChildren`, `CheckOneChild`, `NoFieldSchema`, `NoElements`, `NotElementPath`, `UnsupportedOperator`, `CheckKeySet`), so both refuse one with the same error.
- The reading of a `$in` list and a text operand (`MemberList`, `TextValue`).
- A point's members, a bounding box and a polygon as `internal/geo` reads them (`GeoKeys`, `GeoBox`, `GeoRing`).

## Engine code map

`engine`'s files. A name of the root API or of `quarryplan` in a description is API the file implements, which that package forwards to it.

| File | Responsibility |
|---|---|
| [`engine/handle.go`](engine/handle.go) | `Handle`, `Wrap`, `Holder` and `Of`: the engine value a generic root type embeds, which only quarry's packages can make or open. `Handle`'s one method has a pointer receiver, so only `*Resource[T]` compiles its promoted wrapper per row type |
| [`engine/definition.go`](engine/definition.go) | `Declared`, a resource's declaration apart from `T`, any provider and any dependency, checked without a database and immutable; `Define`'s phases; `Definition`; `Declared.Bind` |
| [`engine/bind.go`](engine/bind.go) | What `Bind` takes beside a definition: the binding options, the instant a write's `DefaultFunc` and `KeyGenerator` calls read from their context (`WriteTime`), `New`'s options split into a definition's and a binding's, and the check that holds the options to what the definition declares (`ErrBindOptionMissing`, `ErrBindOptionUndeclared`) |
| [`engine/model.go`](engine/model.go) | A model's relations over definitions with no provider, checked as declared, each member's document and filter schema with its relations, and its binding: every member on one provider, with each member's own options (`For`), into complete `Resources` |
| [`engine/resource.go`](engine/resource.go) | `Resource`, the engine value a `Resource[T]` holds, and `Core`, everything of a resource that does not depend on `T` |
| [`engine/check.go`](engine/check.go) | `Provider.Check` and a resource's check on its first request ([the catalog check](../docs/operations/catalog-check.md)) |
| [`engine/verdict.go`](engine/verdict.go) | The verdict a read of the catalog gives a resource's check, in pure functions of the two |
| [`engine/state.go`](engine/state.go) | What a transport reads of a resource's declaration and rows (`Operations`, `ListBodyLimit`, `WriteBodyLimit`, `WritableRelations`, `KeyTexts`), and a row's state as one encoding, which a digest tag hashes (`AppendState` with its `StateConfig`) |
| [`engine/declare.go`](engine/declare.go) | The write declaration and its checks: the timestamps, the tenancy (whose rows a resource holds, as the document names it), the key sources and generators, the defaults, the unique constraints, the write limits and the operations served |
| [`engine/write.go`](engine/write.go) | A call's write options (`Stamp`, `StampSQL`, `WithLimits`, `Increment`, `SkipUnchanged`) checked against the resource and composed beside its lifecycle columns |
| [`engine/options.go`](engine/options.go) | The resource options as `Define` applies them, each option that takes one value refused when given twice |
| [`engine/key.go`](engine/key.go) | How keys are checked against the key columns, normalized, compared and ordered for targets, batches and relation statements; a key read from its columns' texts, as an item route's path segments carry them (`Table.ParseKey`; `exchange.Routes` reads each key with it) |
| [`engine/query.go`](engine/query.go) | A typed query's request checked as its list would be under its scope |
| [`engine/projection.go`](engine/projection.go) | The field mask an `Into` projection reads: the names of the target type's JSON members |
| [`engine/list.go`](engine/list.go) | Lists: `ListRequest` and its parse from a `ListInput` (`PageBounds`, a facets request, the filter and sort entry points) |
| [`engine/get.go`](engine/get.go) | Gets: `GetRequest` (a list's parameters refused, E2067); `quarryplan.GetPlan`, the statement a get runs and the includes to read for its rows' keys |
| [`engine/row.go`](engine/row.go) | `Row`'s encoding: the item alone, or its object's members followed by `_relations`, `_truncated` and `_expanded`; the check that refuses a field encoding under one of them at `Define` |
| [`engine/members.go`](engine/members.go) | What a write reads of the patch schemas for every row, worked out once at bind: each body member's path, the members a create requires, those a response carries, and the pairs a hard delete removes |
| [`engine/create_request.go`](engine/create_request.go) | `CreateRequest` and its parse: a create body's members each written whole and held to what a replace of its field takes, E2090 and E2091; a batch past `MaxRows` refused (E2096); the members a server create takes from a row |
| [`engine/delete.go`](engine/delete.go) | Deletes: a soft delete and a restore composed as updates that stamp or clear the deleted column; a hard delete's request, with the pairs of each `Writable` many-to-many; `quarryplan.DeletePlan` |
| [`engine/replace.go`](engine/replace.go) | `ReplaceRequest` and replaces: a row written whole by key as one patch run as an update runs it; the update plan a replace runs, and the comparison between `Current` and `Owner` |
| [`engine/create.go`](engine/create.go) | Creates: a row composed from its request, defaults, key source, tenant and stamps; `quarryplan.CreatePlan` (`Inserts`, `quarryplan.CreateChunk`, `Relations`, `Reread`, `HasRelations`, `Admits`); the sink that places each returned row at its request |
| [`engine/upsert.go`](engine/upsert.go) | A create's conflict target resolved and refused before any statement (E2103, E2104, E2131), each row's merge composed as its members written whole with its held members, and the run in one transaction |
| [`engine/refused_row.go`](engine/refused_row.go) | The row of a create's batch a unique constraint refused: the constraint's columns of the rows stored under the create's values, read once its insert is rolled back, and compared as the column compares |
| [`engine/body.go`](engine/body.go) | Request bodies, bounded before they are read: a patch request's body in the grammar its media type names; a list request as one JSON document, for QUERY and POST |
| [`engine/relate.go`](engine/relate.go) | Relations as declared, and the checks a model runs of each relation, and of each belongs-to against the has-many over its columns: key columns, junctions, includes, expansions, facets, writes, policies, references and delete rules |
| [`engine/scan.go`](engine/scan.go) | The per-column rules a scan runs by, built once per resource (`RowRules`), which `quarryplan.RowScanner` and `quarryplan.KeyScanner` scan through, and the scan state a result's rows reuse (`RowScan`, which a `quarryplan.RowScanner` pools with the row it scans into) |
| [`engine/read_expr.go`](engine/read_expr.go) | Computed columns (`ReadExpr`, `ColumnExpr`, `SQL`), declared on the filter schema (`filter.ResourceSchema.Computed`) and resolved for each statement's dialect |
| [`engine/tenant.go`](engine/tenant.go) | The tenant key: the one value every statement binds `Scope.Tenant` as, checked against every tenant column a resource reaches through its relations at any depth, and the relation graph a model builds it in, shared read-only by every resource the model binds |
| [`engine/update.go`](engine/update.go) | Updates: `Target` and its keys, an update's and a batch's composition, `quarryplan.UpdatePlan`, and `quarryplan.UpdateBatchPlan` with its chunks and owners: bounded varied column updates with exact preimage checks |
| [`engine/count.go`](engine/count.go) | Counts and existence checks: a list's total alone, composed as a list for no rows of the request's filter and search, bounded by `UpTo`; a get of one key reading the key's columns alone; their sinks |
| [`engine/execute.go`](engine/execute.go) | What a resource runs on its provider: each read's options (`ExactBelow`, `OneSnapshot`, `Primary`, `ForUpdate`, `IncludeKeys`) and where it reads (the provider's reader or its writer, or a transaction's view, `In`) |
| [`engine/partial.go`](engine/partial.go) | `FieldMask`, the field mask every item of a partial page shares, and the columns a mask's list reads (the mask's, the key, the keyset's) |
| [`engine/expand.go`](engine/expand.go) | Expansions: an `Expandable` relation's declaration checks and the include it reads (a belongs-to through the owner's table), a list's `expand` and `fields[relation]` parsed against the caps, the target rows scanned under their mask, `_relations` and `_expanded` held to each other, each owner's share of the rows a read expands |
| [`engine/rows.go`](engine/rows.go) | `RowSlice`, a result's rows as a `[]T` held in a `reflect.Value`, so the code that scans, keys, splits and pages rows compiles once for every row type; `RowsPage`, a page as the core builds it, its rows in presentation order |
| [`engine/sink.go`](engine/sink.go) | The sinks a request carries to the executor |
| [`engine/moved_rows.go`](engine/moved_rows.go) | What an update's and an update batch's sink keep of their relation changes: the owners of the pairs moved, and the rows read again |
| [`engine/patch.go`](engine/patch.go) | Patches parsed and validated against the resource's patch schemas, a patch neither schema owns refused, and the patch options (`PatchOption`) |
| [`engine/registry.go`](engine/registry.go) | `SchemaRegistry` and `EncodedSchema`; the versioned schema document, built as [`quarry/client`](../client/README.md)'s `Schema`, the type a Go client reads it into (`client.SchemaVersion`, its content-hash `Revision`) |
| [`engine/schemacache.go`](engine/schemacache.go) | Each schema document built, hashed and encoded once per resource, view or model member, shared by a resource and its `In` views |
| [`engine/observe.go`](engine/observe.go) | `quarryplan.Description` and each plan's `Describe`: a plan's stages in the order a provider runs them, each with the Go types of what it binds, never the values or the SQL |
| [`engine/judge.go`](engine/judge.go) | `Judge` and `JudgedRow` as the core runs them: each target row as it stands and as its patch leaves it (`patch.RowApplier`), handed to the judges by the sink between the locking read and the write |
| [`engine/errors.go`](engine/errors.go) | The sentinels the root's errors are, and the internal errors behind them |
| [`engine/provider.go`](engine/provider.go) | `Provider` and `Tx`: `NewProvider` (refusing a provider with no dialect or no database) and `NewTx`, which quarry's provider packages call with the internal `sqlexec` types, and `Transact`'s run again after a serialization failure under the provider's retry policy |

### What the longer files hold

- `engine/definition.go`:
  - `Define`'s phases, in order (the options, the generated schemas, T's columns, the shaped schemas, the reads, the storage, the query fields, the writes), each refusing within the resource whose table `Define` names once.
  - `Definition`, what the root's `Definition[T]` hands the engine: the declaration, the root value a model hands back, and `ResourceOf`, the one function that makes a `*Resource[T]` from a core.
  - `Declared.Bind`, a resource core on a provider: the declaration copied with schemas of its own, its node in the tenant graph, its dependencies checked against what it declares, and the checks the provider decides.
- `engine/resource.go`: `Core` holds schema generation and access (deep copies), identity, the role columns, system fields, projection, a row's key and a column's value (`ColumnValue`), its views (`WithPaths`, `In`, `IsViewOf`), and the descriptor every request carries (`backend.Resource`), handed to the provider's database as the resource binds.
- `engine/check.go`:
  - The columns and tables each resource's statements name.
  - One shared read of the catalog for every pending resource.
  - The verdict cached once read (one atomic load a request after it).
  - The read a request in a transaction makes in it where the provider reads its catalog there (SQLite, on a pool of one connection).
  - The on-demand read of a policy's lookup tables no resource names (`Check`'s tables, and a request's before it compiles).
  - The columns the reads found, which type every request's statements (`core.Catalog`, `filtersql.Dialect.WithCatalog`).
  - Each table's constraints the reads found, which every write request carries (`backend.UpdateRequest.Constraints`), so a violation the database names by constraint is told a violation of the key and names the constraint's columns.
  - A read's panic (`quarryerr.CatalogPanicError`), raised in the caller that started the read and returned to every other caller waiting on it, or held for the next caller to claim the read once the starter has stopped waiting.
- `engine/verdict.go`:
  - What the check reads (the tables its statements name, their columns but for the computed ones, its key, its declared unique constraints, its has-many relations and its references).
  - The refusals it judges (`quarryerr.EnumMismatchError`, `quarryerr.DeclarationError` for a key the table does not hold unique, a declared unique constraint no unique index holds, a has-many's `OnDelete` no foreign key carries out, or a belongs-to's reference the foreign keys contradict).
  - Why it gives none yet (`ErrTableNotFound`, `ErrColumnNotFound`).
- `engine/declare.go` also holds the writability tag words refused on the columns quarry writes, and what the schema document states of the writes.
- `engine/key.go` reads a key from its columns' texts: an integer as decimal digits, a float as a JSON number, a bool as `strconv.ParseBool` reads it, any other column its value's text, normalized as `ByKey` normalizes.
- `engine/list.go` also holds:
  - Each request composed with its filter, sort, search, page, facets, includes and expansions over the scope's floor and policy.
  - The plans (`quarryplan.ListPlan`, `quarryplan.ReadPlan`, the include and facet statements).
  - The page built from a list's rows in presentation order, with its cursors.
- `engine/get.go`: `GetRequest`, a list of a filter on the keys under a list's floor, its page the number of distinct keys, bounded by the maximum page size and the expansions' share, split back into the get's keys in their order.
- `engine/delete.go` also holds the keys the scope reached no row of (`Missing`) and their refusal under `RequireAll`.
- `engine/replace.go`: in a replace the members a body leaves out are reset, the members it carries that a replace does not write are compared with the stored row under its lock (E2092), and it is never a create (`ErrNotFound`).
- `engine/create.go` also holds:
  - A batch's bounds and duplicates refused before any statement (E2096, E2097), and relation members past `MaxPairs` (E2098).
  - Its pairs, and its rows read back under the scope's policy (E2085).
- `engine/upsert.go` runs in one transaction:
  - The insert that skips conflicting rows in the target's order.
  - The locked read of their existing rows under the scope.
  - The retry of a row that read misses.
  - The merge's update batch.
- `engine/body.go`:
  - A patch request's body is bounded by `MaxInputSize`, or 1 MiB when it is unlimited.
  - `quarryerr.CodeUnsupportedMediaType` is the one refusal of a body in a media type its parser does not read, which the create and replace bodies share.
- `engine/scan.go`:
  - The rules are the row contract every provider's rows are scanned through: each column into the field the resource compiled it from, stored documents decoded with presence and key checks, and the JSON and timestamp text a dialect stores (`filtersql.Dialect.StoresAsText`, SQLite's) decoded. A dialect that reports any other type as text is refused.
  - `New` refuses a read column no scan can fill, one whose field or stored document member is promoted through an unexported embedded pointer.
  - The scan state is the driver's destinations and a buffer for each document column's text, which the row's field is decoded from in place once the driver's scan returns, so a row allocates only what decoding its values allocates.
- `engine/update.go`:
  - An update's and a batch's composition: the floor and policy filter, the options checked against the resource, a batch's keys as the database holds them, in key order.
  - `quarryplan.UpdatePlan` holds `Owner`, `Current`, `Conflict`, `Lock`: an unguarded multi-row `UPDATE`'s targets locked in key order. `MaxRows` is a filter target's bound, tightened to what `MaxPairs` admits for its relation keys. It also holds `Assigns`, and `Relations`, `Touch` (the rows whose memberships alone moved) and `Reread`, rendered for the keys of the rows `Owner` returned.
- `engine/execute.go` runs lists, partial lists, facets, queries, updates and update batches, each composed, handed to the provider's executor with a sink, and returned as the sink built it.
- `engine/rows.go` also holds the conversions `Resource[T]`'s typed methods make to and from `[]T` (`RowsOf`, `TypedRows`, `TypedPage`), which share the rows' array.
- `engine/sink.go` holds a sink for:
  - A list's page built from its rows (scanned over the columns the list selects), count, facets, includes and expanded rows, and the page's keys its includes and expansions read.
  - A query's rows.
  - An update's targets split into changed and unchanged rows, and their keys for its relation changes.
  - A batch's parts checked against their keys and split.
- In `engine/sink.go` each result is allocated, when its first row arrives, for the rows its request can read. That is a page's limit and one past it, at most the resource's default page size and one past it (a larger page grows past that as its rows arrive), a keyed update's or a batch part's keys.
- `engine/registry.go`'s schema document holds:
  - The resource's relations.
  - The names its field mask may hold.
  - Its list bounds (page sizes, `MaxExpandRows`, whether a list may ask for deleted rows, the totals a request may ask for, `TotalsUpTo` and `MaxAggregatedRows`).
  - Element paths and patch value metadata.
  - What it states of the writes: `operations`, `key_source`, the `create` and `replace` bodies, the `write` bounds, `unique` and each filter field's `writable`.
- `engine/judge.go` also holds the findings no judge can accept (`patch.Finding.Null`, `patch.Finding.Member`) refused after them, and the refusal of a judge given to a build.
