# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.43.0...quarrypgx/v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* on PostgreSQL and CockroachDB, a write in a caller's transaction that fails in Go once the database has run it now leaves that transaction aborted, where it was left usable. That is a stored value a field cannot hold, or a type's decoder or an observer that panics. Nothing the transaction wrote is kept: roll it back. A write the database refuses, and one that reaches no row, still leave it usable.
* on PostgreSQL and CockroachDB a write whose returned row cannot be read, or whose connection is lost while its last statement runs, fails with quarry.ErrCommitUnknown and may have been applied. A panic while such a row is read no longer rolls the write back.
* quarrypgx.Open, quarrycrdb.Open and each package's Choice take OpenOption, which every Option is, so a []Option no longer passes as their variadic argument. They refuse a DSN that carries connect_timeout, default_query_exec_mode, statement_cache_capacity or description_cache_capacity, and a connect_timeout from PGCONNECT_TIMEOUT or a service file: use the setting of the same name.
* quarryplan.UpdateBatchChunk has no Owner. The writes are UpdateBatchPlan.Owners, each with the keys it writes, and go after every chunk's Current.

### Features

* configure pgx's pools, execution mode and connections through Open ([#264](https://github.com/ashtonian/quarry/issues/264)) ([4320644](https://github.com/ashtonian/quarry/commit/4320644062064a42c386cdaee01517bee67aad33))


### Bug Fixes

* refuse nil values where they are given, and bound what the key validator pools ([#273](https://github.com/ashtonian/quarry/issues/273)) ([5fb8d17](https://github.com/ashtonian/quarry/commit/5fb8d1778e4906734113df0268bd50d02f39340e))


### Performance Improvements

* read a page and its relations in one round trip ([#287](https://github.com/ashtonian/quarry/issues/287)) ([e34a6ac](https://github.com/ashtonian/quarry/commit/e34a6ac341921dc347b014c18e8d7f409f8f7126)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* read UUIDs, dates, times, intervals, addresses and decimals from their binary values ([#277](https://github.com/ashtonian/quarry/issues/277)) ([f2e0c3c](https://github.com/ashtonian/quarry/commit/f2e0c3c08fdc40437bf9286327d0c949e130db73)), refs [#238](https://github.com/ashtonian/quarry/issues/238)
* send a batch's dates, times and intervals in binary on PostgreSQL ([#252](https://github.com/ashtonian/quarry/issues/252)) ([108edf0](https://github.com/ashtonian/quarry/commit/108edf0c1f3640292fb3329ea5c9bd22bb83a81d)), refs [#232](https://github.com/ashtonian/quarry/issues/232)
* send a write's COMMIT with its last statement on PostgreSQL and CockroachDB ([#263](https://github.com/ashtonian/quarry/issues/263)) ([23b39a3](https://github.com/ashtonian/quarry/commit/23b39a38e8481013ce78e2ed458782b11496d6d9)), refs [#233](https://github.com/ashtonian/quarry/issues/233)
* send a write's statements in one round trip ([#292](https://github.com/ashtonian/quarry/issues/292)) ([42a5bbe](https://github.com/ashtonian/quarry/commit/42a5bbe79ae0b564469c8d04c314ac32d101bd55)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* write batches from typed values, and read by a column's own type ([#234](https://github.com/ashtonian/quarry/issues/234)) ([54d0d09](https://github.com/ashtonian/quarry/commit/54d0d09300f5f1988a3c28e4fad2cdbbe4f0033a)), refs [#231](https://github.com/ashtonian/quarry/issues/231) [#232](https://github.com/ashtonian/quarry/issues/232)

## [0.43.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.42.0...quarrypgx/v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* the fields PoolSettings, Reader and ProviderConfig of quarrypgx.Config and quarrycrdb.Config are of quarryconfig's types.

### Features

* bound what totals, facets and groups read, free the server's own reads of client limits, and give a scope's predicate to your own SQL ([#187](https://github.com/ashtonian/quarry/issues/187)) ([8549e3c](https://github.com/ashtonian/quarry/commit/8549e3c4d335f09200f4c753a00cf03f7e253c39)), refs [#159](https://github.com/ashtonian/quarry/issues/159)
* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c)), refs [#157](https://github.com/ashtonian/quarry/issues/157)
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#162](https://github.com/ashtonian/quarry/issues/162) [#165](https://github.com/ashtonian/quarry/issues/165)


### Bug Fixes

* **providers:** check the reader that serves queries and preserve its ownership ([#148](https://github.com/ashtonian/quarry/issues/148)) ([6c75469](https://github.com/ashtonian/quarry/commit/6c75469783fd2b1b1ce8bc1e28ae8a65ff7a5d7e)), refs [#139](https://github.com/ashtonian/quarry/issues/139)

## [0.42.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.41.0...quarrypgx/v0.42.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* quarry targets PostgreSQL 19 alone. PostgreSQL 17 and 18 are no longer tested or documented, and 14 to 16 cannot open the provider, which compiles string order under pg_c_utf8 alone. Removed with the "C" collation: quarrypgx.Collation, quarrypgx.Config.Collation and its collation setting, filtersql.PostgresCollation, filtersql.CollationPgCUTF8, filtersql.CollationC, filtersql.PostgresConfig.Collation and the example server's db.postgres.collation, QUARRY_SERVER_DB_POSTGRES_COLLATION in its environment. An index that orders a sorted text column under "C" for quarry is declared under pg_c_utf8 instead.

### Features

* target PostgreSQL 19 alone ([#105](https://github.com/ashtonian/quarry/issues/105)) ([e8f0901](https://github.com/ashtonian/quarry/commit/e8f09012d2e1c4727aac7a0541f469d610cd3f84))


### Bug Fixes

* delete the rows a membership selects, and refuse statements in a transaction SQLite has ended ([#112](https://github.com/ashtonian/quarry/issues/112)) ([c806b54](https://github.com/ashtonian/quarry/commit/c806b5467ef50f2a8975dfdf11634fc9c7a25c58)), refs [#90](https://github.com/ashtonian/quarry/issues/90)
* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#109](https://github.com/ashtonian/quarry/issues/109) [#103](https://github.com/ashtonian/quarry/issues/103) [#107](https://github.com/ashtonian/quarry/issues/107) [#93](https://github.com/ashtonian/quarry/issues/93)

## [0.41.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.40.0...quarrypgx/v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* the Config of quarrysql, quarrypgx, quarrycrdb and quarryclient names its settings in the struct tag config:"..." where it had koanf:"...". Load them with github.com/ashtonian/pkg/config v0.19.0 or later: an earlier release does not read the tag.
* group_by, aggregate, group_sort and group_limit are list parameters of every resource. A flat query parameter of one of these names is no longer read as a field filter, and QueryParamAccept refuses them.

### Features

* declare fields in code, page by offset, expand paths and group rows ([#77](https://github.com/ashtonian/quarry/issues/77)) ([c1f12c9](https://github.com/ashtonian/quarry/commit/c1f12c9cc7108aa1fcc0fac44ddb33a0142c4414)), refs [#3](https://github.com/ashtonian/quarry/issues/3)


### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))
* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.39.0...quarrypgx/v0.40.0) (2026-12-24)


### Miscellaneous Chores

* **quarrypgx:** Synchronize quarry versions

## [0.39.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.38.0...quarrypgx/v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* Resource[T]'s methods that name no row type move to Table, which Resource.Table returns: a call of res.ParseList(q) becomes one of res.Table().ParseList(q). The methods are Accepts, Count, Exists, Facets, Key, KeyTexts, MergePatchMap, Operations, every Parse method, FilterSchema, PatchSchema, ServerPatchSchema, SortSchema, SearchSchema, PrimaryKeyColumns, Provider, ServerCreateMap, ServerReplaceMap, ServerMergePatchMap, ValidateOperations, ValidateServerOperations and the role columns (TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName). Resource.Table returns the *Table where it returned the table's name, which is Table.Name. quarryplan.Resource is removed: List, Count, Facets, Get, Exists, Create, Update, UpdateBatch, Restore, Delete, IncludeQueries, Columns, ColumnNames, ColumnSQLType and ListQuery take the resource's Table.
* **filter:** the dialect structs of quarry/filter/filtersql are unexported, and constructors return each as a filtersql.Dialect. Spell filtersql.PostgresDialect{} as filtersql.Postgres(filtersql.PostgresConfig{}), with the Collation and ContainmentMaxValues the literal set as fields of the PostgresConfig; filtersql.CockroachDialect{} as filtersql.Cockroach(filtersql.CockroachConfig{}), with ContainmentMaxValues as a field of the CockroachConfig; and filtersql.SQLiteDialect{} as filtersql.SQLite(). A type assertion or type switch on PostgresDialect, CockroachDialect or SQLiteDialect is a comparison of filtersql.KindOf with filtersql.KindPostgres, filtersql.KindCockroach or filtersql.KindSQLite. The write methods the structs exported are methods of unexported types, which filtersql.Dialect does not name and the godoc lists no method of: AssignedParam, AssignedValue, AssignedDocument, ChangedCondition, ChangedDocumentCondition, MergePatch, ArrayAppend, MemberDocument, SetMember, RemoveMember, HasMember, IsObject, DropEmptyMember, MonotonicStamp, RelationRows, RelationPairRows, InsertRows, InsertParams and ReturnsInsertOrder, and SQLiteDialect's FoldIdent with them. A dialect does not expose the configuration it was built with: keep the PostgresConfig or CockroachConfig handed to the constructor where code read Collation or ContainmentMaxValues off the struct. A type that embedded a dialect struct embeds the filtersql.Dialect a constructor returns and renders no write: patch.BuildPatchSQL, patch.ComposedPatch.SQL, patch.RenderPreconditions, patch.RenderRelationOp and patch.RenderRelationPairs refuse it.
* **filter:** the SQL builders move from quarry/filter to quarry/filter/filtersql and the row evaluator to quarry/filter/filtermem, under the names they had. Spell filter.X as filtersql.X for each of: BuildExpandQuery, BuildFacetQuery, BuildFacetQueryOption, BuildIncludeQuery, CheckFacets, CheckKeys, CockroachDialect, CollationC, CollationPgCUTF8, ComposedList, ComputedColumnPrefix, DecimalColumn, DecimalMember, DecimalOperand, DecimalParam, DefaultContainmentMaxValues, DefaultListLimit, DefaultMaxIncludePerRelation, DefaultTermsLimit, Dialect, ErrDecimalOperandInvalid, ErrRelatedPolicyRequired, ErrRelationTenantRequired, ExpandColumn, ExpandPairs, ExpandQuery, FacetRequest, FieldExpr, IncludeQuery, IncludeQueryOption, KeyOrder, ListCountUpTo, ListCursor, ListFacets, ListFilter, ListFilterAST, ListLimit, ListMaxLimit, ListNow, ListOption, ListPolicy, ListQuery, ListRelationScope, ListResult, ListSearch, ListSort, ListSortResult, ListStartParam, ListWithTotal, MaxIncludes, MaxListLimit, NewListQuery, NewSQLBuilder, OrderByKeys, ParseIncludeNames, ParseIncludes, PostgresCollation, PostgresDialect, RelationScope, Rows, SQLBuilder, SQLBuilderOption, SQLiteDecimalAbsFunc, SQLiteDecimalAddFunc, SQLiteDecimalCeilFunc, SQLiteDecimalCollation, SQLiteDecimalDivFunc, SQLiteDecimalFitsFunc, SQLiteDecimalFloatFunc, SQLiteDecimalFloorFunc, SQLiteDecimalFunc, SQLiteDecimalKeyFunc, SQLiteDecimalMulFunc, SQLiteDecimalRoundFunc, SQLiteDecimalSubFunc, SQLiteDecimalTruncFunc, SQLiteDialect, ScanEstimate, ScanFacetUnion, SearchesLanguage, SeekPredicate, VisibleRelated, WithFacetFrom, WithFacetRelationScope, WithIncludeOwner, WithIncludeRelationScope, WithMaxIncludePerRelation, WithRelationScope, WithStartParam. SortResult.ToSQL is the function filtersql.OrderBy, which takes the sort result and the dialect. Spell filter.X as filtermem.X for each of: ColumnRow, ColumnValue, CompileFilter, CompiledFilter, DecodeDocument, DecodeDocumentString, Document, ElementRow, Evaluate, FacetKeys, False, JSONContains, JSONHasKey, MatchLike, Row, RowFunc, True, Truth, Unknown.
* **core:** the rules for values move from quarry/core to quarry/core/corevalue under the names they had; spell core.X as corevalue.X for each of: AnySlice, BoolScalar, CanonicalText, CanonicalValue, CheckText, CheckValueText, CompareCanonical, CompareCanonicalTexts, CompareNumbers, CompareScalars, DecimalScalar, ErrDocumentBeyondStorage, ErrIntegerBeyondStorage, ErrInvalidText, FloatScalar, FoldText, FormatTimestamp, IntScalar, IntervalKey, IsNaN, IsNetworkType, IsNumber, JSONEqual, KeyText, KeyTextOf, KeyValueError, MicrosecondTimestamp, NetworkKey, NetworkScalar, NonFinite, NormalizeFloat, NormalizeInt, NormalizeJSON, NormalizeKey, NormalizeScalar, NormalizeStored, NormalizeUint, NormalizedKeyText, OrderScalars, PortableDecimal, Scalar, ScalarOf, ScalarSet, StampAfter, StorageValue, StoredInteger, StoredScalar, StoredScalarOf, StoredValue, TextOrdered, TextScalar, TimestampLayout, UintScalar. core gains IsTypedScalar.
* **core:** the row value types move from quarry/core to quarry/rowtype under the names they had; spell core.X as rowtype.X for each of: CIDR, CIDRFromPrefix, Date, Inet, InetFromAddr, InetFromPrefix, Interval, LocalTime, MACAddr, ParseCIDR, ParseDate, ParseInet, ParseInterval, ParseLocalTime, ParseMACAddr. The error for a column that declares a civil date over another Go type now says to use rowtype.Date.
* **core:** quarry's errors and their codes move from quarry/core to quarry/quarryerr under the names they had; spell core.X as quarryerr.X for each of: Code, Codes, Error, NewError, ErrorOption, WithPath, WithIndex, WithField, WithParameter, WithDetail, WithCause, DetailField, DetailParameter, DetailRows, DetailConstraint, DetailAccept, DetailCount, DetailLimit, ConstraintError, ConstraintKind, ConstraintUnique, ConstraintReference, ConstraintCheck, ConstraintNotNull, ErrConflict, StatementError, UnsupportedError, ErrUnsupported, CatalogPanicError, DeclarationError, EnumMismatchError, BodyReadError, and the code constants CodeArrayTooLarge, CodeBodyIncomplete, CodeCheckViolated, CodeCommitUnknown, CodeConflict, CodeConflictTargetFilled, CodeConflictTargetUnscoped, CodeCursorTooLarge, CodeDeadlineExceeded, CodeDepthExceeded, CodeDuplicateBatchRows, CodeGeoNotSupported, CodeInputTooLarge, CodeInternal, CodeInvalidArray, CodeInvalidCursor, CodeInvalidDistance, CodeInvalidEnumValue, CodeInvalidGeoCoords, CodeInvalidGeoPolygon, CodeInvalidJSON, CodeInvalidListParam, CodeInvalidOperator, CodeInvalidPatchOp, CodeInvalidRelation, CodeInvalidUUID, CodeMaxConditions, CodeMemberNotWritable, CodeNotFound, CodeNotNullViolated, CodeOpNotAllowed, CodeOpNotSQLCompilable, CodePatchFieldNotFound, CodePatchPolicyForbidden, CodePatchPolicyValue, CodePatchValueInvalid, CodePreconditionFailed, CodePreconditionRequired, CodePreferenceRefused, CodeQueryTooExpensive, CodeReferenceViolated, CodeRelationPatchTooLarge, CodeRelationValueInvalid, CodeRelationVerbNotAllowed, CodeRequestCanceled, CodeRequiredMember, CodeSchemaEncodingFailed, CodeSchemaNotFound, CodeSchemaViewFailed, CodeSortFieldLimit, CodeSortFieldNotAllowed, CodeStoredValueDiffers, CodeTenantUnbound, CodeTestOpSQL, CodeTooManyCreateRows, CodeTooManyOps, CodeTooManyRows, CodeTransactionAborted, CodeUnknownField, CodeUnsupportedMediaType, CodeValueTypeMismatch. Their values, messages, HTTP statuses and wire forms do not change.

### Code Refactoring

* **core:** split the type model from its errors, row value types and value rules ([#56](https://github.com/ashtonian/quarry/issues/56)) ([5da6010](https://github.com/ashtonian/quarry/commit/5da60105995b28d48df9e181028a6724c53e02c6))
* **filter:** split filter into the grammar, filtersql and filtermem ([#59](https://github.com/ashtonian/quarry/issues/59)) ([f213b08](https://github.com/ashtonian/quarry/commit/f213b089694fc4fdd2c29a2cd32457833332cff5))
* thin the generic layer so each row type compiles little ([#62](https://github.com/ashtonian/quarry/issues/62)) ([469781e](https://github.com/ashtonian/quarry/commit/469781ec3c3eb09e455982c96372c08ac11eb4d7))

## [0.38.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.37.0...quarrypgx/v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** quarryhttp.WithErrorHandler takes a function that returns bool: true once it wrote the response, false for an error that is not its own, which the binding then answers. A binding with no error handler answers a coded failure where it answered a 500 with no body, and a request whose context was cancelled is answered 499 E2126. The reporter receives every failure the binding answers. The catalog gains E2125 to E2130, and exchange.ResponseHeader gains RetryAfter.
* **quarry:** a NOT NULL violation is a *core.ConstraintError of kind core.ConstraintNotNull under the statement's *core.StatementError, where it was the driver's error alone, and a route answers one that names a member with 422 E2124 instead of leaving it to the application's error handler. The driver's error is still under it for errors.As. A handler that answered SQLSTATE 23502 or SQLITE_CONSTRAINT_NOTNULL itself no longer receives those a body can correct.
* **quarry:** quarrysql's busy_timeout and statement_cache_size, and the max_conn_lifetime_jitter of quarrypgx's and quarrycrdb's pools and reader pools, read 0 as their default and a negative value as none, where 0 was none and a negative value was refused. Set one negative to keep what 0 gave: a statement that fails at once on another connection's lock, no statement cache, no jitter. A Config built in code that leaves any other setting zero opens with that setting's default, where Open refused it.
* **quarry:** a []byte field's data type is "bytes", not "any", in core.TypeOf, the schema document and the SDKs. A patch operation's value, and what its validators receive, is the decoded []byte rather than its base64 string. A byte column refuses any value that is not base64 text, an array of numbers included. Rows an earlier patch or create wrote through patch_ops:"replace" hold base64 text, which has to be rewritten as the bytes it encodes.

### Features

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951))


### Bug Fixes

* **quarry:** read wrapped and listed timestamps back in UTC ([#53](https://github.com/ashtonian/quarry/issues/53)) ([3dae661](https://github.com/ashtonian/quarry/commit/3dae661f41e78c5ac0b328b622442feb3227e3cf))
* **quarry:** store the bytes a byte column's base64 text encodes ([#52](https://github.com/ashtonian/quarry/issues/52)) ([f841791](https://github.com/ashtonian/quarry/commit/f84179101681d116024f140eefd143ad299e5d1c))

## [0.37.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.36.0...quarrypgx/v0.37.0) (2026-12-23)


### Miscellaneous Chores

* **quarrypgx:** Synchronize quarry versions

## [0.36.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.35.0...quarrypgx/v0.36.0) (2026-12-21)


### Miscellaneous Chores

* **quarrypgx:** Synchronize quarry versions

## [0.35.0](https://github.com/ashtonian/quarry/compare/quarrypgx/v0.34.0...quarrypgx/v0.35.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* the plan types (ListPlan, GetPlan, CreatePlan, CreateChunk, UpdatePlan, UpdateBatchPlan, UpdateBatchChunk, DeletePlan, ReplacePlan, ReadPlan, Statement, PlanDescription, now quarryplan.Description), the scanners (RowScanner, KeyScanner, ScanOption, ScanJSON) and Resource's Build methods, Page, PagePointers, QueryStatement, RowScanner, KeyScanner, IncludeQueries, ListQuery, Columns, ColumnNames and ColumnSQLType leave the root for quarryplan. res.BuildList(req, s) is quarryplan.List(res, req, s), and likewise for each verb; res.RowScanner(opts...) is quarryplan.NewRowScanner(res, opts...).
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
* move the plan types, scanners and Build methods to quarryplan ([#28](https://github.com/ashtonian/quarry/issues/28)) ([c9dacf6](https://github.com/ashtonian/quarry/commit/c9dacf633ff7cb96e0c7f5461e571c5e60e9d0bd))

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...quarrypgx/v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.32.0...quarry/quarrypgx/v0.33.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **quarry:** Provider.Check and a resource's first request refuse a DatabaseDefault column, or a key column under DatabaseKeys, that has no default in the schema, which a create used to fill with NULL or fail on. Give the column its DEFAULT, or make the key an identity, in a migration.

### Bug Fixes

* **quarry:** one rule for what each write stores, with document member defaults, required fields and constraints ([#638](https://github.com/ashtonian/pkg/issues/638)) ([6f319ba](https://github.com/ashtonian/pkg/commit/6f319ba7a6a7cc03b21fdd525eea782e9fb4b32d))

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.31.0...quarry/quarrypgx/v0.32.0) (2026-12-17)


### Miscellaneous Chores

* **quarry/quarrypgx:** Synchronize quarry versions

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.30.0...quarry/quarrypgx/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** on PostgreSQL and CockroachDB an update that skips unchanged rows, and an upsert that merges into the existing row, compare a column whose type writes its own value (driver.Valuer, the column declared no JSON type) as stored and no longer as a JSON document. In a text column, and in a json column on PostgreSQL, another spelling of the JSON the column holds, such as other spacing or member order, is now a change: the row is written, stamped and reported changed. A jsonb column compares as before. To compare such a column as a document, declare it one with quarry.ColumnType(column, core.SQLJSONB), or core.SQLJSON; quarry then writes the value with encoding/json and not with the type's Value method.
* **quarry:** on SQLite a document or array column now holds one text per value, with members sorted and numbers by value, so a number's scale is not stored: 1.50 reads back as 1.5. Rows written earlier, by a patch or otherwise, can hold another spelling, which a UNIQUE index still holds apart from the new one. Rewrite them once, through the application's driver on a connection with quarry's functions: find duplicates with SELECT parse_canonical(doc, 'document'), count(*) FROM t WHERE doc IS NOT NULL GROUP BY 1 HAVING count(*) &gt; 1, decide which row to keep, then run UPDATE t SET doc = parse_canonical(doc, 'document') WHERE doc IS NOT parse_canonical(doc, 'document'). For an array column pass its kind, such as 'array:uuid'. Leave out a column whose type writes its own text. quarrysql's README has the steps. An update that merges into a document, writes its members or appends to an array now calls parse_canonical, so it fails with "no such function: parse_canonical" on a database opened without quarrysql.Open or quarrysql.Register. parse_canonical and quarrysql.Canonical return another text for a document's numbers (100, not 1e2): rebuild an index or a stored result made from them. 1 and 1.0 in a document are now one value to SkipUnchanged on SQLite, to patch.ComposedPatch.Apply, to a replace's check of held values and to Resource.AppendState, whose state changes once for a row whose document holds numbers, so a token made from it before the upgrade no longer matches.
* **quarry:** a number in an untyped JSON column (map[string]any, []any, any, or one nested in a struct) reads as a json.Number, not a float64. Code that asserts v.(float64) on such a member now panics, or gets false with the second result: assert v.(json.Number) and call Float64 or Int64, add a json.Number case to a type switch, or declare the member in a struct field of its type. An expected document in a test holds json.Number("2"), not float64(2). A row whose document holds a number float64 rounds, or one stored with trailing zeros (1.50), gets another rowtag.Digest tag, so an ETag a client kept for it no longer matches. An answer asked for in MessagePack is in JSON, by its Content-Type, where its document holds an integer beyond 64 bits or a number beyond float64's range, the first of which was sent rounded before: decode answers by their Content-Type, accept application/json too on a QUERY (406 without it), or store such a number as a string.

### Bug Fixes

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608)
* **quarry:** read and write documents in text and json columns as in jsonb ([#615](https://github.com/ashtonian/pkg/issues/615)) ([72e5ca9](https://github.com/ashtonian/pkg/commit/72e5ca9bee8d1121e922d01399e25abba4ed44ca))

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.29.0...quarry/quarrypgx/v0.30.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **quarry:** a resource whose key its table does not hold unique fails Provider.Check and its first request; declare the columns of the primary key or of a NOT NULL unique constraint with quarry.PrimaryKey, add the constraint in a migration, or declare quarry.UnverifiedKey() on a resource that only reads.
* **quarry:** the SettleTimeout, CatalogTimeout, SkipCatalogCheck, RetryBackoff and RetryBackoffMax fields of quarrypgx.Config and quarrycrdb.Config move into an embedded struct the two share. They are still read and set as cfg.SettleTimeout, and their configuration keys are unchanged, but a composite literal can no longer name them, as it cannot name the pool settings.
* **quarry:** quarry.NewProvider takes the internal sqlexec.Config in place of the internal backend.Provider, and quarry.NewTx takes the provider's name and the internal sqlexec.Tx in place of the internal backend.Transaction. Only quarry's provider packages could call either, and quarrysql, quarrypgx and quarrycrdb call the new forms.
* **quarry:** quarry.StatementFailed is removed; the provider packages call internal/backend's. quarry.RetryPolicy is an alias of core.RetryPolicy, and quarry.StatementError and quarry.UnsupportedError are aliases of internal/backend's types, with the same fields and methods, so quarrypgx.Retries and quarrycrdb.Retries take the alias. quarrypgx.Database and quarrycrdb.Database embed pgxconn.Pools where they embedded pgxconn.Database, so their Database field is gone; Provider, Pool, Reader, Ping and Close are unchanged.

### Features

* **quarry:** check keys at startup, name related rows within the tenant, split the JSON codec ([#603](https://github.com/ashtonian/pkg/issues/603)) ([65ff02c](https://github.com/ashtonian/pkg/commit/65ff02c025089f1ae95d2ba4f01f2647c68cb9d8))


### Code Refactoring

* **quarry:** land the review's structural refactors and API pruning ([#595](https://github.com/ashtonian/pkg/issues/595)) ([8500faf](https://github.com/ashtonian/pkg/commit/8500faf01e921b7d8ab3fd36f534d8f9f234b360))

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.28.0...quarry/quarrypgx/v0.29.0) (2026-12-14)


### Bug Fixes

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.27.0...quarry/quarrypgx/v0.28.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/quarrypgx:** Synchronize quarry versions

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.26.1...quarry/quarrypgx/v0.27.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/quarrypgx:** Synchronize quarry versions

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.26.0...quarry/quarrypgx/v0.26.1) (2026-12-14)


### Miscellaneous Chores

* **quarry/quarrypgx:** Synchronize quarry versions

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.25.0...quarry/quarrypgx/v0.26.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **quarry:** UpdatePlan.Bump is UpdatePlan.Touch, and StageVersion is StageTouch: a StatementError and a Stage name the statement "touch", which was "version". It now runs on any resource whose updates stamp or count, not only one with a VersionColumn, and an application running the plan itself renders each unchanged row's relation statements on their own whatever the resource declares. A relation-only patch that moves a membership reports the row in UpdateResult.Changed, where it was Unchanged, and an upsert's merge that only moves a membership stamps and counts the row it reports Updated.

### Bug Fixes

* **quarry:** nine gaps a resource layer found running on quarry ([#546](https://github.com/ashtonian/pkg/issues/546)–[#554](https://github.com/ashtonian/pkg/issues/554)) ([#561](https://github.com/ashtonian/pkg/issues/561)) ([6a37d5c](https://github.com/ashtonian/pkg/commit/6a37d5ce949235040d6e9ee4b196c1fb4444fea3)), refs [#547](https://github.com/ashtonian/pkg/issues/547)

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.24.1...quarry/quarrypgx/v0.25.0) (2026-12-04)


### Features

* **quarry:** sqlc and quarry in one transaction, a guide and a runnable example ([#556](https://github.com/ashtonian/pkg/issues/556)) ([4b0ee80](https://github.com/ashtonian/pkg/commit/4b0ee80af7ea3b36a9500b0b5f230866412eedad)), refs [#500](https://github.com/ashtonian/pkg/issues/500)

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.24.0...quarry/quarrypgx/v0.24.1) (2026-12-03)


### Miscellaneous Chores

* **quarry/quarrypgx:** Synchronize quarry versions

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/quarrypgx/v0.23.0...quarry/quarrypgx/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** Resource.Relate, Resource.MustRelate and RelatedResource are removed. HasMany, BelongsTo and ManyToMany take a definition (AnyDefinition). Declare relations in a model, built as the call NewModel(Related(owner, name, rel), ...), and bind them with Model.Bind and Of. ErrProviderMismatch is a transaction's alone.
* **quarry:** GenerateKeys(g) is GeneratedKeys() at Define and then Bind(p, WithKeyGenerator(g)). DefaultFunc(column, fn) is likewise the pair GeneratedDefault(column) and Bind(p, WithDefaultFunc(column, fn)). The clock moves from ParserOptions(core.WithClock(fn)) to a binding option, Bind(p, WithClock(fn)), and core.WithClock is removed. Definition.Bind takes BindOptions, and New takes Options, so a []ResourceOption passed to New is a []Option.
* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** include_total takes exact or estimated, in a query string and a list body alike; true, or a JSON boolean, is E2067. filter.ListWithCount(bool) is filter.ListWithTotal(filter.Total); quarry.ListInput.IncludeTotal and client.ListParams.IncludeTotal are a total, and ListRequest.IncludeTotal() is Total(). The TypeScript SDK's includeTotal is "exact" or "estimated". filter.Dialect gains EstimateRows, which a Dialect implemented outside quarry adds.
* **quarry:** quarryhttp keeps only the binding (New, Mount, Read, Send, WithCodec, WithErrorHandler, WithReporter); its parsers, writers, item helpers, schema handlers and Status are removed. WithErrorHandler takes the ResponseWriter and answers the error the route returned, and WithReporter observes what the binding could not write. A list's POST body moves to {collection}/query, facets to a list with page_size=0, and PatchFailure is client.Failure, whose missing-key code is E2101.
* **quarry:** The schema document's operations list delete, and restore on a resource with a DeletedColumn, by default, which changes every resource's revision and ETag; Operations refuses restore without a deleted column. DeletedColumn must be a timestamp that holds NULL (*time.Time, sql.NullTime). The catalog check refuses a has-many whose related table holds no enforced foreign key to its owner, under the default rule too: declare quarry.OnDelete(quarry.Orphan) for rows meant to outlive their owner, or add the foreign key. quarrysql.Open enforces foreign keys on every connection (no_foreign_keys turns it off) and refuses a DSN that sets _pragma=foreign_keys; a database opened for quarrysql.New needs _pragma=foreign_keys(1) for any rule but Orphan. SQLite's catalog read reports a constraints stage after catalog. ErrWriteScope's message names any write's scope.
* **quarry:** patch.RelationDialect gains RelationPairRows, which filter.Dialect implements; a relation dialect the application implements adds it. ErrWriteScope (ErrUpdateScope) reads "a write reaches only its tenant's live rows", which read "an update reaches only its tenant's live rows". The schema document's operations list create by default, which changes every resource's revision and ETag. E2085 also means a created row the scope's policy does not admit.
* **quarry:** a SQLite provider now reads its catalog: Provider.Check and a resource's first request refuse a table no schema holds with ErrTableNotFound, and a declared Unique no unique index holds with a *DeclarationError, where they returned nil; a request's first statement is preceded by the catalog stage, and an observer sees it. A declared Unique is now enforced by the memory provider, whose Put and updates refuse a value another row holds with ErrConflict. A write in a CockroachDB follower read is refused as the capability "writes in a follower read", which was "updates in a follower read".
* **quarry:** a resource that declares no search mode searches by substring on every provider. On PostgreSQL and CockroachDB, drills no longer finds "drill" and rill now does; build the resource with quarry.SearchLanguage("english") to keep stemmed search. SQLite folds non-ASCII letters in a search, and needs quarry_fold registered (quarrysql.Register, or quarrysql.Functions on another driver). The memory provider answers a search instead of refusing it, and New refuses SearchLanguage on SQLite and the memory provider. core.WithSearchLanguage and SchemaGenerator.SearchLanguage are removed: use quarry.SearchLanguage, or set filter.SearchSchema.Language. A refusal of stemmed search names the capability "language search" (UnsupportedError.Capability), and filter.Dialect gains the unexported languageSearch method.

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c)), refs [#503](https://github.com/ashtonian/pkg/issues/503)

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/parsepgx/v0.22.0...quarry/quarrypgx/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9)), refs [#496](https://github.com/ashtonian/pkg/issues/496)

## [0.22.0](https://github.com/ashtonian/pkg/compare/parse/parsepgx/v0.21.0...parse/parsepgx/v0.22.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **parse:** Provider.Check is Check(ctx, tables ...string), so a method value or an interface naming Check(context.Context) error no longer matches. ErrCatalogUnchecked's message reads "not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements". parsecrdb.ReadCatalog reads a dotted name as schema.table.
* **parse:** on PostgreSQL and CockroachDB a resource whose enum declaration the catalog contradicts is refused by its first request, and by Check, with *parse.EnumMismatchError, where its statements ran before; declare the type's labels in its order. Each resource's first request reads the catalog first, reported to an observer as acquire and catalog stages of the new operation check.
* **parse:** filter.KeyOperators takes the key column's core.TypeInfo instead of its core.FieldType, so an enum key's operators come from its labels: call filter.KeyOperators(core.TypeInfo{Type: ft}) where a FieldType was passed.
* **parse:** on SQLite and the memory provider a key of inet or cidr values pages, and CompareCanonical orders such values, in PostgreSQL's network order instead of by canonical text, so a walk in progress across the upgrade may skip or repeat rows. SQLite needs parse_network_key (parsesql.Register installs it; another driver registers it from parsesql.Functions()) on every connection that lists such a resource, and an index on parse_network_key(key) to serve its pages. On CockroachDB, NewResource and filter.NewListQuery refuse a resource keyed by an inet or cidr column.
* **parse:** on PostgreSQL a plan's argument for a set, a key set column, an array column's value, a merge's deleted members or a document member's path is a string holding one PostgreSQL array literal (`{a,"b c"}`) where it was a []string. Code that reads, rewrites or logs a plan's Args sees the literal; binding the arguments as given is unchanged.

### Features

* **parse:** add the CockroachDB provider and hold every provider to a seeded workload ([#510](https://github.com/ashtonian/pkg/issues/510)) ([4ab633e](https://github.com/ashtonian/pkg/commit/4ab633e2e31139d3699188c5510fbc26699a4cb7))
* **parse:** check key and enum columns against the catalog, and compare intervals by value ([#514](https://github.com/ashtonian/pkg/issues/514)) ([25f85e3](https://github.com/ashtonian/pkg/commit/25f85e30ed60bd3c404d5bb3130987de6db26784))


### Bug Fixes

* **parse:** bind every PostgreSQL array as one array literal ([#491](https://github.com/ashtonian/pkg/issues/491)) ([a16cc8c](https://github.com/ashtonian/pkg/commit/a16cc8c364648b7eae485bf2e72f117dfd007d6f))
* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)

## [0.21.0](https://github.com/ashtonian/pkg/compare/parse/parsepgx/v0.20.0...parse/parsepgx/v0.21.0) (2026-11-29)


### ⚠ BREAKING CHANGES

* **parse:** integers past int64 are refused on every provider. A uint64 field over a PostgreSQL numeric(20) column, which filtered and wrote values above math.MaxInt64, now refuses them: E2073 for a filter operand, E2077 for a write, and parse.ErrKeyInvalid, parse.ErrNoSuchKey or parse.ErrTenantInvalid for a key or tenant above int64. Declare such a column bigint; docs/providers.md states the contract. The ArrayAppend method of patch.SQLDialect, filter.PostgresDialect and filter.SQLiteDialect takes the array's element type, a core.TypeInfo after the element, so an implementation of patch.SQLDialect outside parse adds the parameter.

### Bug Fixes

* **parse:** bound includes and expansions per owner, and bind values as their columns compare them ([#481](https://github.com/ashtonian/pkg/issues/481)) ([4804724](https://github.com/ashtonian/pkg/commit/480472404c43341036bb5d2672ae55fa1c43b8df))

## [0.20.0](https://github.com/ashtonian/pkg/compare/parse/parsepgx/v0.19.0...parse/parsepgx/v0.20.0) (2026-11-28)


### ⚠ BREAKING CHANGES

* **parse:** parse.PlanDescription.Resource is now Table, and its JSON key is "table" instead of "resource".
* **parse:** parse.StatementFailed takes (table, name StageName, relation, err) instead of (table, statement string, err).

### Features

* **parse:** one-snapshot lists, field masks, one-hop expansion and a provider stage observer ([#472](https://github.com/ashtonian/pkg/issues/472)) ([3573a77](https://github.com/ashtonian/pkg/commit/3573a77e9d829a0bc6ac1afae36f28ee545332ab))

## [0.19.0](https://github.com/ashtonian/pkg/compare/parse/parsepgx/v0.18.0...parse/parsepgx/v0.19.0) (2026-11-28)


### ⚠ BREAKING CHANGES

* **parse:** parse/parsesqlite is gone: its Register, RegisterOn, Functions and function names are parsesql's. parsesql and parsepgx are modules: require them beside parse, at parse's version. parseprovider's Config, SQLiteConfig and PostgresConfig are gone: hold the provider's name and each linked provider's Config (parsesql.Config, parsepgx.Config, whose dsn and settle_timeout are each its own), and call parseprovider.Open(ctx, name, parsesql.Choice(cfg.SQLite), parsepgx.Choice(cfg.Postgres)). It returns the parseprovider.Database interface; the handle is the opened provider's (*parsesql.Database).DB or (*parsepgx.Database).Pool.

### Bug Fixes

* **parse:** an in-memory provider over one executor per provider ([#467](https://github.com/ashtonian/pkg/issues/467)) ([786ddf8](https://github.com/ashtonian/pkg/commit/786ddf8d0fd4c9e3d01d39b966d32ff70fe88208))


### Code Refactoring

* **parse:** give each provider its own module, and require no driver in parse ([#465](https://github.com/ashtonian/pkg/issues/465)) ([abe3f93](https://github.com/ashtonian/pkg/commit/abe3f9363d6196c39728635deedecf3ae43ed132))
