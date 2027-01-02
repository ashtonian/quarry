# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.43.0...internal/pgxconn/v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* on PostgreSQL and CockroachDB, a write in a caller's transaction that fails in Go once the database has run it now leaves that transaction aborted, where it was left usable. That is a stored value a field cannot hold, or a type's decoder or an observer that panics. Nothing the transaction wrote is kept: roll it back. A write the database refuses, and one that reaches no row, still leave it usable.
* on PostgreSQL and CockroachDB a write whose returned row cannot be read, or whose connection is lost while its last statement runs, fails with quarry.ErrCommitUnknown and may have been applied. A panic while such a row is read no longer rolls the write back.
* quarrypgx.Open, quarrycrdb.Open and each package's Choice take OpenOption, which every Option is, so a []Option no longer passes as their variadic argument. They refuse a DSN that carries connect_timeout, default_query_exec_mode, statement_cache_capacity or description_cache_capacity, and a connect_timeout from PGCONNECT_TIMEOUT or a service file: use the setting of the same name.
* quarryplan.UpdateBatchChunk has no Owner. The writes are UpdateBatchPlan.Owners, each with the keys it writes, and go after every chunk's Current.
* on PostgreSQL and CockroachDB a write of a timestamp that its column would round past the year 9999, or of a time of day that its column would round to 24:00:00, fails with E2138 (422). The timestamp was stored before, and every later answer that held its row was a 500.
* **core:** declaring a resource fails for a tag that had no effect. Remove the tag, or move it to the field that reads it. This covers the members of stored documents and hidden, embedded and unexported fields, `filter_ops` without `filter`, `patch_ops` without a write capability, `relation_name` without `relation`, and `geo_*` without `geo`. Name a key that another library reads with core.WithForeignTagKeys. A struct used both as a row and as the type of a document in another row is refused there for its row tags: give the document a type of its own, or tag the field that holds it `quarry:"-"`.
* **patch:** an array_append, an add or a replace at an array's index, and a copy or a move below a field are refused with E2077 for a value the destination's enum, bounds or required tags refuse. A refused member of an appended element is at /steps/-/name, which was /steps/name, and a refused copy or move reads "invalid value for path", as an add's refusal does. A move to a location below its source is refused with E2075.
* a field a patch writes whose type holds, in a map by value, a type that writes its JSON through a method of its pointer (map[string]big.Int) fails New. Hold a pointer, or declare the method on the value. A document's missing member of a type that cannot read what such a method writes for its zero value is E2077, as it is for a method of the value.

### Features

* configure pgx's pools, execution mode and connections through Open ([#264](https://github.com/ashtonian/quarry/issues/264)) ([4320644](https://github.com/ashtonian/quarry/commit/4320644062064a42c386cdaee01517bee67aad33))


### Bug Fixes

* **core:** refuse a tag that is not read where it is written ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#208](https://github.com/ashtonian/quarry/issues/208)
* **patch:** hold a value appended, written at an index or copied to its tags ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#211](https://github.com/ashtonian/quarry/issues/211)
* refuse writes no answer can carry, and tags quarry does not read ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#198](https://github.com/ashtonian/quarry/issues/198) [#200](https://github.com/ashtonian/quarry/issues/200) [#210](https://github.com/ashtonian/quarry/issues/210)
* resolve upserts on conflicting NULLs, and answer values past PostgreSQL's size limits ([#214](https://github.com/ashtonian/quarry/issues/214)) ([9c330a0](https://github.com/ashtonian/quarry/commit/9c330a0ecc8aa1b1fb839c27d6a2e59760b31f15)), refs [#202](https://github.com/ashtonian/quarry/issues/202) [#203](https://github.com/ashtonian/quarry/issues/203)
* write a value by the method of its pointer wherever it is encoded ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#209](https://github.com/ashtonian/quarry/issues/209)


### Performance Improvements

* read a page and its relations in one round trip ([#287](https://github.com/ashtonian/quarry/issues/287)) ([e34a6ac](https://github.com/ashtonian/quarry/commit/e34a6ac341921dc347b014c18e8d7f409f8f7126)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* read UUIDs, dates, times, intervals, addresses and decimals from their binary values ([#277](https://github.com/ashtonian/quarry/issues/277)) ([f2e0c3c](https://github.com/ashtonian/quarry/commit/f2e0c3c08fdc40437bf9286327d0c949e130db73)), refs [#238](https://github.com/ashtonian/quarry/issues/238)
* send a batch's dates, times and intervals in binary on PostgreSQL ([#252](https://github.com/ashtonian/quarry/issues/252)) ([108edf0](https://github.com/ashtonian/quarry/commit/108edf0c1f3640292fb3329ea5c9bd22bb83a81d)), refs [#232](https://github.com/ashtonian/quarry/issues/232)
* send a write's COMMIT with its last statement on PostgreSQL and CockroachDB ([#263](https://github.com/ashtonian/quarry/issues/263)) ([23b39a3](https://github.com/ashtonian/quarry/commit/23b39a38e8481013ce78e2ed458782b11496d6d9)), refs [#233](https://github.com/ashtonian/quarry/issues/233)
* send a write's statements in one round trip ([#292](https://github.com/ashtonian/quarry/issues/292)) ([42a5bbe](https://github.com/ashtonian/quarry/commit/42a5bbe79ae0b564469c8d04c314ac32d101bd55)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* write batches from typed values, and read by a column's own type ([#234](https://github.com/ashtonian/quarry/issues/234)) ([54d0d09](https://github.com/ashtonian/quarry/commit/54d0d09300f5f1988a3c28e4fad2cdbbe4f0033a)), refs [#231](https://github.com/ashtonian/quarry/issues/231) [#232](https://github.com/ashtonian/quarry/issues/232)

## [0.43.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.42.0...internal/pgxconn/v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* the fields PoolSettings, Reader and ProviderConfig of quarrypgx.Config and quarrycrdb.Config are of quarryconfig's types.
* ConstraintError.Member is now Members, a list, since a value out of range may be one of several members'.

### Features

* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c)), refs [#157](https://github.com/ashtonian/quarry/issues/157)
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#162](https://github.com/ashtonian/quarry/issues/162) [#165](https://github.com/ashtonian/quarry/issues/165) [#176](https://github.com/ashtonian/quarry/issues/176)


### Bug Fixes

* **providers:** check the reader that serves queries and preserve its ownership ([#148](https://github.com/ashtonian/quarry/issues/148)) ([6c75469](https://github.com/ashtonian/quarry/commit/6c75469783fd2b1b1ce8bc1e28ae8a65ff7a5d7e)), refs [#139](https://github.com/ashtonian/quarry/issues/139)

## [0.42.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.41.0...internal/pgxconn/v0.42.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* quarry targets PostgreSQL 19 alone. PostgreSQL 17 and 18 are no longer tested or documented, and 14 to 16 cannot open the provider, which compiles string order under pg_c_utf8 alone. Removed with the "C" collation: quarrypgx.Collation, quarrypgx.Config.Collation and its collation setting, filtersql.PostgresCollation, filtersql.CollationPgCUTF8, filtersql.CollationC, filtersql.PostgresConfig.Collation and the example server's db.postgres.collation, QUARRY_SERVER_DB_POSTGRES_COLLATION in its environment. An index that orders a sorted text column under "C" for quarry is declared under pg_c_utf8 instead.

### Features

* target PostgreSQL 19 alone ([#105](https://github.com/ashtonian/quarry/issues/105)) ([e8f0901](https://github.com/ashtonian/quarry/commit/e8f09012d2e1c4727aac7a0541f469d610cd3f84))


### Bug Fixes

* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#109](https://github.com/ashtonian/quarry/issues/109) [#107](https://github.com/ashtonian/quarry/issues/107) [#93](https://github.com/ashtonian/quarry/issues/93)

## [0.41.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.40.0...internal/pgxconn/v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* the Config of quarrysql, quarrypgx, quarrycrdb and quarryclient names its settings in the struct tag config:"..." where it had koanf:"...". Load them with github.com/ashtonian/pkg/config v0.19.0 or later: an earlier release does not read the tag.

### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))
* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.39.0...internal/pgxconn/v0.40.0) (2026-12-24)


### Miscellaneous Chores

* **internal/pgxconn:** Synchronize quarry versions

## [0.39.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.38.0...internal/pgxconn/v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **filter:** the SQL builders move from quarry/filter to quarry/filter/filtersql and the row evaluator to quarry/filter/filtermem, under the names they had. Spell filter.X as filtersql.X for each of: BuildExpandQuery, BuildFacetQuery, BuildFacetQueryOption, BuildIncludeQuery, CheckFacets, CheckKeys, CockroachDialect, CollationC, CollationPgCUTF8, ComposedList, ComputedColumnPrefix, DecimalColumn, DecimalMember, DecimalOperand, DecimalParam, DefaultContainmentMaxValues, DefaultListLimit, DefaultMaxIncludePerRelation, DefaultTermsLimit, Dialect, ErrDecimalOperandInvalid, ErrRelatedPolicyRequired, ErrRelationTenantRequired, ExpandColumn, ExpandPairs, ExpandQuery, FacetRequest, FieldExpr, IncludeQuery, IncludeQueryOption, KeyOrder, ListCountUpTo, ListCursor, ListFacets, ListFilter, ListFilterAST, ListLimit, ListMaxLimit, ListNow, ListOption, ListPolicy, ListQuery, ListRelationScope, ListResult, ListSearch, ListSort, ListSortResult, ListStartParam, ListWithTotal, MaxIncludes, MaxListLimit, NewListQuery, NewSQLBuilder, OrderByKeys, ParseIncludeNames, ParseIncludes, PostgresCollation, PostgresDialect, RelationScope, Rows, SQLBuilder, SQLBuilderOption, SQLiteDecimalAbsFunc, SQLiteDecimalAddFunc, SQLiteDecimalCeilFunc, SQLiteDecimalCollation, SQLiteDecimalDivFunc, SQLiteDecimalFitsFunc, SQLiteDecimalFloatFunc, SQLiteDecimalFloorFunc, SQLiteDecimalFunc, SQLiteDecimalKeyFunc, SQLiteDecimalMulFunc, SQLiteDecimalRoundFunc, SQLiteDecimalSubFunc, SQLiteDecimalTruncFunc, SQLiteDialect, ScanEstimate, ScanFacetUnion, SearchesLanguage, SeekPredicate, VisibleRelated, WithFacetFrom, WithFacetRelationScope, WithIncludeOwner, WithIncludeRelationScope, WithMaxIncludePerRelation, WithRelationScope, WithStartParam. SortResult.ToSQL is the function filtersql.OrderBy, which takes the sort result and the dialect. Spell filter.X as filtermem.X for each of: ColumnRow, ColumnValue, CompileFilter, CompiledFilter, DecodeDocument, DecodeDocumentString, Document, ElementRow, Evaluate, FacetKeys, False, JSONContains, JSONHasKey, MatchLike, Row, RowFunc, True, Truth, Unknown.
* **core:** quarry's errors and their codes move from quarry/core to quarry/quarryerr under the names they had; spell core.X as quarryerr.X for each of: Code, Codes, Error, NewError, ErrorOption, WithPath, WithIndex, WithField, WithParameter, WithDetail, WithCause, DetailField, DetailParameter, DetailRows, DetailConstraint, DetailAccept, DetailCount, DetailLimit, ConstraintError, ConstraintKind, ConstraintUnique, ConstraintReference, ConstraintCheck, ConstraintNotNull, ErrConflict, StatementError, UnsupportedError, ErrUnsupported, CatalogPanicError, DeclarationError, EnumMismatchError, BodyReadError, and the code constants CodeArrayTooLarge, CodeBodyIncomplete, CodeCheckViolated, CodeCommitUnknown, CodeConflict, CodeConflictTargetFilled, CodeConflictTargetUnscoped, CodeCursorTooLarge, CodeDeadlineExceeded, CodeDepthExceeded, CodeDuplicateBatchRows, CodeGeoNotSupported, CodeInputTooLarge, CodeInternal, CodeInvalidArray, CodeInvalidCursor, CodeInvalidDistance, CodeInvalidEnumValue, CodeInvalidGeoCoords, CodeInvalidGeoPolygon, CodeInvalidJSON, CodeInvalidListParam, CodeInvalidOperator, CodeInvalidPatchOp, CodeInvalidRelation, CodeInvalidUUID, CodeMaxConditions, CodeMemberNotWritable, CodeNotFound, CodeNotNullViolated, CodeOpNotAllowed, CodeOpNotSQLCompilable, CodePatchFieldNotFound, CodePatchPolicyForbidden, CodePatchPolicyValue, CodePatchValueInvalid, CodePreconditionFailed, CodePreconditionRequired, CodePreferenceRefused, CodeQueryTooExpensive, CodeReferenceViolated, CodeRelationPatchTooLarge, CodeRelationValueInvalid, CodeRelationVerbNotAllowed, CodeRequestCanceled, CodeRequiredMember, CodeSchemaEncodingFailed, CodeSchemaNotFound, CodeSchemaViewFailed, CodeSortFieldLimit, CodeSortFieldNotAllowed, CodeStoredValueDiffers, CodeTenantUnbound, CodeTestOpSQL, CodeTooManyCreateRows, CodeTooManyOps, CodeTooManyRows, CodeTransactionAborted, CodeUnknownField, CodeUnsupportedMediaType, CodeValueTypeMismatch. Their values, messages, HTTP statuses and wire forms do not change.

### Bug Fixes

* classify a delete ON DELETE RESTRICT refuses as a reference violation ([#64](https://github.com/ashtonian/quarry/issues/64)) ([d98c931](https://github.com/ashtonian/quarry/commit/d98c931735a457187befbfce1ec051c559b796c0))


### Code Refactoring

* **core:** split the type model from its errors, row value types and value rules ([#56](https://github.com/ashtonian/quarry/issues/56)) ([5da6010](https://github.com/ashtonian/quarry/commit/5da60105995b28d48df9e181028a6724c53e02c6))
* **filter:** split filter into the grammar, filtersql and filtermem ([#59](https://github.com/ashtonian/quarry/issues/59)) ([f213b08](https://github.com/ashtonian/quarry/commit/f213b089694fc4fdd2c29a2cd32457833332cff5))

## [0.38.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.37.0...internal/pgxconn/v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** a NOT NULL violation is a *core.ConstraintError of kind core.ConstraintNotNull under the statement's *core.StatementError, where it was the driver's error alone, and a route answers one that names a member with 422 E2124 instead of leaving it to the application's error handler. The driver's error is still under it for errors.As. A handler that answered SQLSTATE 23502 or SQLITE_CONSTRAINT_NOTNULL itself no longer receives those a body can correct.
* **quarry:** quarrysql's busy_timeout and statement_cache_size, and the max_conn_lifetime_jitter of quarrypgx's and quarrycrdb's pools and reader pools, read 0 as their default and a negative value as none, where 0 was none and a negative value was refused. Set one negative to keep what 0 gave: a statement that fails at once on another connection's lock, no statement cache, no jitter. A Config built in code that leaves any other setting zero opens with that setting's default, where Open refused it.

### Bug Fixes

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951))

## [0.37.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.36.0...internal/pgxconn/v0.37.0) (2026-12-23)


### Miscellaneous Chores

* **internal/pgxconn:** Synchronize quarry versions

## [0.36.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.35.0...internal/pgxconn/v0.36.0) (2026-12-21)


### Miscellaneous Chores

* **internal/pgxconn:** Synchronize quarry versions

## [0.35.0](https://github.com/ashtonian/quarry/compare/internal/pgxconn/v0.34.0...internal/pgxconn/v0.35.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* quarry.NewProvider and quarry.NewTx leave the API. They took internal/sqlexec types, so only quarry's provider packages could call them; those now call the engine's and convert the result.
* identifiers leave the root package and core, keeping their values and behaviour:
    - quarry.Observer, Stage, StageDescription, StageEnd, StageName, the 26
      Stage… constants (StagePage … StageConstraints), ErrStageNotRun,
      ErrStagePanicked, OperationQuery, OperationUpdateBatch,
      OperationCount, OperationExists, OperationTransaction and
      OperationCheck are now observe's, under the same names.
      quarry.Operation and OperationList, OperationFacets, OperationGet,
      OperationCreate, OperationReplace, OperationUpdate, OperationDelete
      and OperationRestore stay, declared from observe's.
    - core.Observer, Stage, StageDescription, StageEnd, StageName,
      DescribeStage, StatementName, Operation, every Operation… and Stage…
      constant, ErrStageNotRun and ErrStagePanicked are now observe's, under
      the same names.
    - quarry.BodyReadError, CatalogPanicError, DeclarationError,
      EnumMismatchError, StatementError and UnsupportedError are now core's,
      under the same names. quarry.ErrUnsupported stays, declared from the
      new core.ErrUnsupported.
    - quarry.Code, Error, Codes, ConstraintError, ConstraintKind,
      ConstraintUnique, ConstraintReference, ConstraintCheck and RetryPolicy
      are removed; use core's, which they aliased.
    - The 17 quarry.ECode… constants are removed; use core's Code…
      constants, which they aliased (quarry.ECodeConflict is
      core.CodeConflict).
    - quarry.DefaultRetryBackoff, DefaultRetryBackoffMax,
      DefaultSettleTimeout and DefaultCatalogTimeout are now core's.
    - quarry.Coded is now exchange.Coded.

### Code Refactoring

* move everything that needs no row type to internal/engine ([#27](https://github.com/ashtonian/quarry/issues/27)) ([15c5475](https://github.com/ashtonian/quarry/commit/15c5475cbb6f16d1adee9d0e0a5f3dc94469273f))
* move the observer names, error types, codes and provider defaults out of the root package ([#23](https://github.com/ashtonian/quarry/issues/23)) ([e403b41](https://github.com/ashtonian/quarry/commit/e403b41166f66ddff727d97f14c8cd35e52e99d3))

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...internal/pgxconn/v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.32.0...quarry/internal/pgxconn/v0.33.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **quarry:** Provider.Check and a resource's first request refuse a DatabaseDefault column, or a key column under DatabaseKeys, that has no default in the schema, which a create used to fill with NULL or fail on. Give the column its DEFAULT, or make the key an identity, in a migration.

### Bug Fixes

* **quarry:** one rule for what each write stores, with document member defaults, required fields and constraints ([#638](https://github.com/ashtonian/pkg/issues/638)) ([6f319ba](https://github.com/ashtonian/pkg/commit/6f319ba7a6a7cc03b21fdd525eea782e9fb4b32d))

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.31.0...quarry/internal/pgxconn/v0.32.0) (2026-12-17)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.30.0...quarry/internal/pgxconn/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** a number in an untyped JSON column (map[string]any, []any, any, or one nested in a struct) reads as a json.Number, not a float64. Code that asserts v.(float64) on such a member now panics, or gets false with the second result: assert v.(json.Number) and call Float64 or Int64, add a json.Number case to a type switch, or declare the member in a struct field of its type. An expected document in a test holds json.Number("2"), not float64(2). A row whose document holds a number float64 rounds, or one stored with trailing zeros (1.50), gets another rowtag.Digest tag, so an ETag a client kept for it no longer matches. An answer asked for in MessagePack is in JSON, by its Content-Type, where its document holds an integer beyond 64 bits or a number beyond float64's range, the first of which was sent rounded before: decode answers by their Content-Type, accept application/json too on a QUERY (406 without it), or store such a number as a string.

### Features

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608) [#604](https://github.com/ashtonian/pkg/issues/604)


### Bug Fixes

* **quarry:** read and write documents in text and json columns as in jsonb ([#615](https://github.com/ashtonian/pkg/issues/615)) ([72e5ca9](https://github.com/ashtonian/pkg/commit/72e5ca9bee8d1121e922d01399e25abba4ed44ca))

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.29.0...quarry/internal/pgxconn/v0.30.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **quarry:** a relation to a resource keyed by (tenant, id) that binds the scope's tenant takes and returns "id" where it took and returned ["tenant","id"]: send {"tags":["red"]} for {"tags":[["t1","red"]]}, and read _relations, _expanded and facet keys without the tenant; a list with Scope.Governance still returns whole keys. A filter on the tenant column of a key that has other columns is E2071: tag the field quarry:"filter" to keep it. The catalog check refuses OnDelete(SetNull) over a foreign key that also clears the tenant column: declare ON DELETE SET NULL (site_id), or another rule where the database has no column list (SQLite, CockroachDB, PostgreSQL 14).
* **quarry:** a resource whose key its table does not hold unique fails Provider.Check and its first request; declare the columns of the primary key or of a NOT NULL unique constraint with quarry.PrimaryKey, add the constraint in a migration, or declare quarry.UnverifiedKey() on a resource that only reads.
* **quarry:** the SettleTimeout, CatalogTimeout, SkipCatalogCheck, RetryBackoff and RetryBackoffMax fields of quarrypgx.Config and quarrycrdb.Config move into an embedded struct the two share. They are still read and set as cfg.SettleTimeout, and their configuration keys are unchanged, but a composite literal can no longer name them, as it cannot name the pool settings.
* **quarry:** quarry.StatementFailed is removed; the provider packages call internal/backend's. quarry.RetryPolicy is an alias of core.RetryPolicy, and quarry.StatementError and quarry.UnsupportedError are aliases of internal/backend's types, with the same fields and methods, so quarrypgx.Retries and quarrycrdb.Retries take the alias. quarrypgx.Database and quarrycrdb.Database embed pgxconn.Pools where they embedded pgxconn.Database, so their Database field is gone; Provider, Pool, Reader, Ping and Close are unchanged.

### Features

* **quarry:** check keys at startup, name related rows within the tenant, split the JSON codec ([#603](https://github.com/ashtonian/pkg/issues/603)) ([65ff02c](https://github.com/ashtonian/pkg/commit/65ff02c025089f1ae95d2ba4f01f2647c68cb9d8))


### Code Refactoring

* **quarry:** land the review's structural refactors and API pruning ([#595](https://github.com/ashtonian/pkg/issues/595)) ([8500faf](https://github.com/ashtonian/pkg/commit/8500faf01e921b7d8ab3fd36f534d8f9f234b360))

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.28.0...quarry/internal/pgxconn/v0.29.0) (2026-12-14)


### Bug Fixes

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.27.0...quarry/internal/pgxconn/v0.28.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.26.1...quarry/internal/pgxconn/v0.27.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.26.0...quarry/internal/pgxconn/v0.26.1) (2026-12-14)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.25.0...quarry/internal/pgxconn/v0.26.0) (2026-12-13)


### Features

* **quarry:** nine gaps a resource layer found running on quarry ([#546](https://github.com/ashtonian/pkg/issues/546)–[#554](https://github.com/ashtonian/pkg/issues/554)) ([#561](https://github.com/ashtonian/pkg/issues/561)) ([6a37d5c](https://github.com/ashtonian/pkg/commit/6a37d5ce949235040d6e9ee4b196c1fb4444fea3))

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.24.1...quarry/internal/pgxconn/v0.25.0) (2026-12-04)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.24.0...quarry/internal/pgxconn/v0.24.1) (2026-12-03)


### Miscellaneous Chores

* **quarry/internal/pgxconn:** Synchronize quarry versions

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/internal/pgxconn/v0.23.0...quarry/internal/pgxconn/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** The schema document's operations list delete, and restore on a resource with a DeletedColumn, by default, which changes every resource's revision and ETag; Operations refuses restore without a deleted column. DeletedColumn must be a timestamp that holds NULL (*time.Time, sql.NullTime). The catalog check refuses a has-many whose related table holds no enforced foreign key to its owner, under the default rule too: declare quarry.OnDelete(quarry.Orphan) for rows meant to outlive their owner, or add the foreign key. quarrysql.Open enforces foreign keys on every connection (no_foreign_keys turns it off) and refuses a DSN that sets _pragma=foreign_keys; a database opened for quarrysql.New needs _pragma=foreign_keys(1) for any rule but Orphan. SQLite's catalog read reports a constraints stage after catalog. ErrWriteScope's message names any write's scope.
* **quarry:** The schema document's operations list replace by default, which changes every resource's revision and ETag. Status answers E2092 with 409, a status no code had. E2090 and E2091 also mean a replace body's member left out or not stored.
* **quarry:** a SQLite provider now reads its catalog: Provider.Check and a resource's first request refuse a table no schema holds with ErrTableNotFound, and a declared Unique no unique index holds with a *DeclarationError, where they returned nil; a request's first statement is preceded by the catalog stage, and an observer sees it. A declared Unique is now enforced by the memory provider, whose Put and updates refuse a value another row holds with ErrConflict. A write in a CockroachDB follower read is refused as the capability "writes in a follower read", which was "updates in a follower read".

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c))

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/internal/pgxconn/v0.22.0...quarry/internal/pgxconn/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9))

## [0.22.0](https://github.com/ashtonian/pkg/compare/parse/internal/pgxconn/v0.21.0...parse/internal/pgxconn/v0.22.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **parse:** Provider.Check is Check(ctx, tables ...string), so a method value or an interface naming Check(context.Context) error no longer matches. ErrCatalogUnchecked's message reads "not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements". parsecrdb.ReadCatalog reads a dotted name as schema.table.
* **parse:** filter.Dialect.AssignedParam and patch.SQLDialect.AssignedParam return (string, error). filter.CockroachDialect refuses, with an error wrapping parse.ErrCatalogUnchecked, a `$in`, `$nin` or key set and an array `$contains` that may hold text, a value written whole and an array append over a table its catalog lacks, and a patch rendered without patch.WithTable. Read the tables' catalog with parsecrdb.ReadCatalog and compile for dialect.WithCatalog(catalog).
* **parse:** filter.Dialect gains WithCatalog and AssignedParam, and its ArrayAppend, like patch.SQLDialect's, takes the table and column appended to. patch.SQLDialect gains AssignedParam, and ComposePatch refuses WithTable, a rendering option. core gains Catalog and CatalogColumn. A resource's request now awaits its catalog check before it is composed, so a request that fails both reports the check's error.
* **parse:** on PostgreSQL and CockroachDB a resource whose enum declaration the catalog contradicts is refused by its first request, and by Check, with *parse.EnumMismatchError, where its statements ran before; declare the type's labels in its order. Each resource's first request reads the catalog first, reported to an observer as acquire and catalog stages of the new operation check.

### Features

* **parse:** add the CockroachDB provider and hold every provider to a seeded workload ([#510](https://github.com/ashtonian/pkg/issues/510)) ([4ab633e](https://github.com/ashtonian/pkg/commit/4ab633e2e31139d3699188c5510fbc26699a4cb7))
* **parse:** check key and enum columns against the catalog, and compare intervals by value ([#514](https://github.com/ashtonian/pkg/issues/514)) ([25f85e3](https://github.com/ashtonian/pkg/commit/25f85e30ed60bd3c404d5bb3130987de6db26784))


### Bug Fixes

* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)
