# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.43.0...quarrycrdb/v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* on PostgreSQL and CockroachDB a write whose returned row cannot be read, or whose connection is lost while its last statement runs, fails with quarry.ErrCommitUnknown and may have been applied. A panic while such a row is read no longer rolls the write back.
* quarrypgx.Open, quarrycrdb.Open and each package's Choice take OpenOption, which every Option is, so a []Option no longer passes as their variadic argument. They refuse a DSN that carries connect_timeout, default_query_exec_mode, statement_cache_capacity or description_cache_capacity, and a connect_timeout from PGCONNECT_TIMEOUT or a service file: use the setting of the same name.
* quarryplan.UpdateBatchChunk has no Owner. The writes are UpdateBatchPlan.Owners, each with the keys it writes, and go after every chunk's Current.
* **patch:** patch.BuildPatchSQL and ComposedPatch.SQL are replaced by patch.ComposePatch followed by patchsql.Render, in the new package github.com/ashtonian/quarry/patch/patchsql. WithStartParam, WithTable, WithChangePredicate, ColumnAssignment, RelationOwner, RenderRelationOp, RenderRelationPairs and RenderPreconditions move there under the same names. PatchSQLResult is patchsql.Result, without RelationOps and Preconditions, which are methods of the composed update, and without Empty, which is an empty SetClause and no RelationOps. RenderRelationOpOptions is patchsql.RelationOptions, RenderedRelationStatement is patchsql.RelationStatement, and PatchSQLOption is patch.ComposeOption or patchsql.Option.

### Features

* configure pgx's pools, execution mode and connections through Open ([#264](https://github.com/ashtonian/quarry/issues/264)) ([4320644](https://github.com/ashtonian/quarry/commit/4320644062064a42c386cdaee01517bee67aad33))
* **patch:** render a patch's SQL in a package of its own ([#227](https://github.com/ashtonian/quarry/issues/227)) ([43899a9](https://github.com/ashtonian/quarry/commit/43899a999d3a69f8ba41a2e30c245c0d2c0f05c4)), refs [#166](https://github.com/ashtonian/quarry/issues/166)
* **quarrybind:** generate random UUIDv4 keys, for CockroachDB ([#274](https://github.com/ashtonian/quarry/issues/274)) ([be709fa](https://github.com/ashtonian/quarry/commit/be709fae560b03901dd3d695bd73731a5024445b))


### Bug Fixes

* refuse nil values where they are given, and bound what the key validator pools ([#273](https://github.com/ashtonian/quarry/issues/273)) ([5fb8d17](https://github.com/ashtonian/quarry/commit/5fb8d1778e4906734113df0268bd50d02f39340e))


### Performance Improvements

* read a page and its relations in one round trip ([#287](https://github.com/ashtonian/quarry/issues/287)) ([e34a6ac](https://github.com/ashtonian/quarry/commit/e34a6ac341921dc347b014c18e8d7f409f8f7126)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* read UUIDs, dates, times, intervals, addresses and decimals from their binary values ([#277](https://github.com/ashtonian/quarry/issues/277)) ([f2e0c3c](https://github.com/ashtonian/quarry/commit/f2e0c3c08fdc40437bf9286327d0c949e130db73)), refs [#238](https://github.com/ashtonian/quarry/issues/238)
* send a write's COMMIT with its last statement on PostgreSQL and CockroachDB ([#263](https://github.com/ashtonian/quarry/issues/263)) ([23b39a3](https://github.com/ashtonian/quarry/commit/23b39a38e8481013ce78e2ed458782b11496d6d9)), refs [#233](https://github.com/ashtonian/quarry/issues/233)
* send a write's statements in one round trip ([#292](https://github.com/ashtonian/quarry/issues/292)) ([42a5bbe](https://github.com/ashtonian/quarry/commit/42a5bbe79ae0b564469c8d04c314ac32d101bd55)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* write batches from typed values, and read by a column's own type ([#234](https://github.com/ashtonian/quarry/issues/234)) ([54d0d09](https://github.com/ashtonian/quarry/commit/54d0d09300f5f1988a3c28e4fad2cdbbe4f0033a)), refs [#231](https://github.com/ashtonian/quarry/issues/231) [#232](https://github.com/ashtonian/quarry/issues/232)

## [0.43.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.42.0...quarrycrdb/v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* the fields PoolSettings, Reader and ProviderConfig of quarrypgx.Config and quarrycrdb.Config are of quarryconfig's types.

### Features

* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c)), refs [#183](https://github.com/ashtonian/quarry/issues/183) [#157](https://github.com/ashtonian/quarry/issues/157)
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#162](https://github.com/ashtonian/quarry/issues/162) [#165](https://github.com/ashtonian/quarry/issues/165)


### Bug Fixes

* **filter:** filter a lookup's table that is named with its schema ([#133](https://github.com/ashtonian/quarry/issues/133)) ([c639e44](https://github.com/ashtonian/quarry/commit/c639e44ebbd40000ac1ad72bebfece3ac6649585)), refs [#132](https://github.com/ashtonian/quarry/issues/132)
* **providers:** check the reader that serves queries and preserve its ownership ([#148](https://github.com/ashtonian/quarry/issues/148)) ([6c75469](https://github.com/ashtonian/quarry/commit/6c75469783fd2b1b1ce8bc1e28ae8a65ff7a5d7e)), refs [#139](https://github.com/ashtonian/quarry/issues/139)
* **quarrycrdb:** let an index serve the order of a VARCHAR column ([#135](https://github.com/ashtonian/quarry/issues/135)) ([98eba97](https://github.com/ashtonian/quarry/commit/98eba971baebdd7105d52da448b485ff8eb97baf)), refs [#134](https://github.com/ashtonian/quarry/issues/134)

## [0.42.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.41.0...quarrycrdb/v0.42.0) (2026-12-27)


### Bug Fixes

* **filter:** key memberships and document numbers in policies, and domains over CITEXT on CockroachDB ([#128](https://github.com/ashtonian/quarry/issues/128)) ([bd99930](https://github.com/ashtonian/quarry/commit/bd9993061c7bf70292d50c759695108a0c94edfa)), refs [#122](https://github.com/ashtonian/quarry/issues/122)
* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#103](https://github.com/ashtonian/quarry/issues/103) [#109](https://github.com/ashtonian/quarry/issues/109) [#93](https://github.com/ashtonian/quarry/issues/93)

## [0.41.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.40.0...quarrycrdb/v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* the Config of quarrysql, quarrypgx, quarrycrdb and quarryclient names its settings in the struct tag config:"..." where it had koanf:"...". Load them with github.com/ashtonian/pkg/config v0.19.0 or later: an earlier release does not read the tag.

### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))
* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.39.0...quarrycrdb/v0.40.0) (2026-12-24)


### Miscellaneous Chores

* **quarrycrdb:** Synchronize quarry versions

## [0.39.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.38.0...quarrycrdb/v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* Resource[T]'s methods that name no row type move to Table, which Resource.Table returns: a call of res.ParseList(q) becomes one of res.Table().ParseList(q). The methods are Accepts, Count, Exists, Facets, Key, KeyTexts, MergePatchMap, Operations, every Parse method, FilterSchema, PatchSchema, ServerPatchSchema, SortSchema, SearchSchema, PrimaryKeyColumns, Provider, ServerCreateMap, ServerReplaceMap, ServerMergePatchMap, ValidateOperations, ValidateServerOperations and the role columns (TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName). Resource.Table returns the *Table where it returned the table's name, which is Table.Name. quarryplan.Resource is removed: List, Count, Facets, Get, Exists, Create, Update, UpdateBatch, Restore, Delete, IncludeQueries, Columns, ColumnNames, ColumnSQLType and ListQuery take the resource's Table.
* **filter:** filter.ErrUnsupportedDialect is filtersql.ErrUnsupportedDialect. Spell errors.Is(err, filter.ErrUnsupportedDialect) as errors.Is(err, filtersql.ErrUnsupportedDialect), and return filtersql.ErrUnsupportedDialect from a ColumnExpr or a ReadExpr for a dialect it does not serve.
* **filter:** the dialect structs of quarry/filter/filtersql are unexported, and constructors return each as a filtersql.Dialect. Spell filtersql.PostgresDialect{} as filtersql.Postgres(filtersql.PostgresConfig{}), with the Collation and ContainmentMaxValues the literal set as fields of the PostgresConfig; filtersql.CockroachDialect{} as filtersql.Cockroach(filtersql.CockroachConfig{}), with ContainmentMaxValues as a field of the CockroachConfig; and filtersql.SQLiteDialect{} as filtersql.SQLite(). A type assertion or type switch on PostgresDialect, CockroachDialect or SQLiteDialect is a comparison of filtersql.KindOf with filtersql.KindPostgres, filtersql.KindCockroach or filtersql.KindSQLite. The write methods the structs exported are methods of unexported types, which filtersql.Dialect does not name and the godoc lists no method of: AssignedParam, AssignedValue, AssignedDocument, ChangedCondition, ChangedDocumentCondition, MergePatch, ArrayAppend, MemberDocument, SetMember, RemoveMember, HasMember, IsObject, DropEmptyMember, MonotonicStamp, RelationRows, RelationPairRows, InsertRows, InsertParams and ReturnsInsertOrder, and SQLiteDialect's FoldIdent with them. A dialect does not expose the configuration it was built with: keep the PostgresConfig or CockroachConfig handed to the constructor where code read Collation or ContainmentMaxValues off the struct. A type that embedded a dialect struct embeds the filtersql.Dialect a constructor returns and renders no write: patch.BuildPatchSQL, patch.ComposedPatch.SQL, patch.RenderPreconditions, patch.RenderRelationOp and patch.RenderRelationPairs refuse it.
* **filter:** the SQL builders move from quarry/filter to quarry/filter/filtersql and the row evaluator to quarry/filter/filtermem, under the names they had. Spell filter.X as filtersql.X for each of: BuildExpandQuery, BuildFacetQuery, BuildFacetQueryOption, BuildIncludeQuery, CheckFacets, CheckKeys, CockroachDialect, CollationC, CollationPgCUTF8, ComposedList, ComputedColumnPrefix, DecimalColumn, DecimalMember, DecimalOperand, DecimalParam, DefaultContainmentMaxValues, DefaultListLimit, DefaultMaxIncludePerRelation, DefaultTermsLimit, Dialect, ErrDecimalOperandInvalid, ErrRelatedPolicyRequired, ErrRelationTenantRequired, ExpandColumn, ExpandPairs, ExpandQuery, FacetRequest, FieldExpr, IncludeQuery, IncludeQueryOption, KeyOrder, ListCountUpTo, ListCursor, ListFacets, ListFilter, ListFilterAST, ListLimit, ListMaxLimit, ListNow, ListOption, ListPolicy, ListQuery, ListRelationScope, ListResult, ListSearch, ListSort, ListSortResult, ListStartParam, ListWithTotal, MaxIncludes, MaxListLimit, NewListQuery, NewSQLBuilder, OrderByKeys, ParseIncludeNames, ParseIncludes, PostgresCollation, PostgresDialect, RelationScope, Rows, SQLBuilder, SQLBuilderOption, SQLiteDecimalAbsFunc, SQLiteDecimalAddFunc, SQLiteDecimalCeilFunc, SQLiteDecimalCollation, SQLiteDecimalDivFunc, SQLiteDecimalFitsFunc, SQLiteDecimalFloatFunc, SQLiteDecimalFloorFunc, SQLiteDecimalFunc, SQLiteDecimalKeyFunc, SQLiteDecimalMulFunc, SQLiteDecimalRoundFunc, SQLiteDecimalSubFunc, SQLiteDecimalTruncFunc, SQLiteDialect, ScanEstimate, ScanFacetUnion, SearchesLanguage, SeekPredicate, VisibleRelated, WithFacetFrom, WithFacetRelationScope, WithIncludeOwner, WithIncludeRelationScope, WithMaxIncludePerRelation, WithRelationScope, WithStartParam. SortResult.ToSQL is the function filtersql.OrderBy, which takes the sort result and the dialect. Spell filter.X as filtermem.X for each of: ColumnRow, ColumnValue, CompileFilter, CompiledFilter, DecodeDocument, DecodeDocumentString, Document, ElementRow, Evaluate, FacetKeys, False, JSONContains, JSONHasKey, MatchLike, Row, RowFunc, True, Truth, Unknown.
* **core:** quarry's errors and their codes move from quarry/core to quarry/quarryerr under the names they had; spell core.X as quarryerr.X for each of: Code, Codes, Error, NewError, ErrorOption, WithPath, WithIndex, WithField, WithParameter, WithDetail, WithCause, DetailField, DetailParameter, DetailRows, DetailConstraint, DetailAccept, DetailCount, DetailLimit, ConstraintError, ConstraintKind, ConstraintUnique, ConstraintReference, ConstraintCheck, ConstraintNotNull, ErrConflict, StatementError, UnsupportedError, ErrUnsupported, CatalogPanicError, DeclarationError, EnumMismatchError, BodyReadError, and the code constants CodeArrayTooLarge, CodeBodyIncomplete, CodeCheckViolated, CodeCommitUnknown, CodeConflict, CodeConflictTargetFilled, CodeConflictTargetUnscoped, CodeCursorTooLarge, CodeDeadlineExceeded, CodeDepthExceeded, CodeDuplicateBatchRows, CodeGeoNotSupported, CodeInputTooLarge, CodeInternal, CodeInvalidArray, CodeInvalidCursor, CodeInvalidDistance, CodeInvalidEnumValue, CodeInvalidGeoCoords, CodeInvalidGeoPolygon, CodeInvalidJSON, CodeInvalidListParam, CodeInvalidOperator, CodeInvalidPatchOp, CodeInvalidRelation, CodeInvalidUUID, CodeMaxConditions, CodeMemberNotWritable, CodeNotFound, CodeNotNullViolated, CodeOpNotAllowed, CodeOpNotSQLCompilable, CodePatchFieldNotFound, CodePatchPolicyForbidden, CodePatchPolicyValue, CodePatchValueInvalid, CodePreconditionFailed, CodePreconditionRequired, CodePreferenceRefused, CodeQueryTooExpensive, CodeReferenceViolated, CodeRelationPatchTooLarge, CodeRelationValueInvalid, CodeRelationVerbNotAllowed, CodeRequestCanceled, CodeRequiredMember, CodeSchemaEncodingFailed, CodeSchemaNotFound, CodeSchemaViewFailed, CodeSortFieldLimit, CodeSortFieldNotAllowed, CodeStoredValueDiffers, CodeTenantUnbound, CodeTestOpSQL, CodeTooManyCreateRows, CodeTooManyOps, CodeTooManyRows, CodeTransactionAborted, CodeUnknownField, CodeUnsupportedMediaType, CodeValueTypeMismatch. Their values, messages, HTTP statuses and wire forms do not change.

### Code Refactoring

* **core:** split the type model from its errors, row value types and value rules ([#56](https://github.com/ashtonian/quarry/issues/56)) ([5da6010](https://github.com/ashtonian/quarry/commit/5da60105995b28d48df9e181028a6724c53e02c6))
* **filter:** move ErrUnsupportedDialect to filtersql, and hold the API and compile memory in CI ([#60](https://github.com/ashtonian/quarry/issues/60)) ([7fde96c](https://github.com/ashtonian/quarry/commit/7fde96cd522de33b9b541961c51e110a1ddda49a))
* **filter:** split filter into the grammar, filtersql and filtermem ([#59](https://github.com/ashtonian/quarry/issues/59)) ([f213b08](https://github.com/ashtonian/quarry/commit/f213b089694fc4fdd2c29a2cd32457833332cff5))
* thin the generic layer so each row type compiles little ([#62](https://github.com/ashtonian/quarry/issues/62)) ([469781e](https://github.com/ashtonian/quarry/commit/469781ec3c3eb09e455982c96372c08ac11eb4d7))

## [0.38.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.37.0...quarrycrdb/v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** a NOT NULL violation is a *core.ConstraintError of kind core.ConstraintNotNull under the statement's *core.StatementError, where it was the driver's error alone, and a route answers one that names a member with 422 E2124 instead of leaving it to the application's error handler. The driver's error is still under it for errors.As. A handler that answered SQLSTATE 23502 or SQLITE_CONSTRAINT_NOTNULL itself no longer receives those a body can correct.
* **quarry:** quarrysql's busy_timeout and statement_cache_size, and the max_conn_lifetime_jitter of quarrypgx's and quarrycrdb's pools and reader pools, read 0 as their default and a negative value as none, where 0 was none and a negative value was refused. Set one negative to keep what 0 gave: a statement that fails at once on another connection's lock, no statement cache, no jitter. A Config built in code that leaves any other setting zero opens with that setting's default, where Open refused it.

### Bug Fixes

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951))

## [0.37.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.36.0...quarrycrdb/v0.37.0) (2026-12-23)


### Miscellaneous Chores

* **quarrycrdb:** Synchronize quarry versions

## [0.36.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.35.0...quarrycrdb/v0.36.0) (2026-12-21)


### Miscellaneous Chores

* **quarrycrdb:** Synchronize quarry versions

## [0.35.0](https://github.com/ashtonian/quarry/compare/quarrycrdb/v0.34.0...quarrycrdb/v0.35.0) (2026-12-21)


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

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...quarrycrdb/v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.32.0...quarry/quarrycrdb/v0.33.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **quarry:** Provider.Check and a resource's first request refuse a DatabaseDefault column, or a key column under DatabaseKeys, that has no default in the schema, which a create used to fill with NULL or fail on. Give the column its DEFAULT, or make the key an identity, in a migration.

### Bug Fixes

* **quarry:** one rule for what each write stores, with document member defaults, required fields and constraints ([#638](https://github.com/ashtonian/pkg/issues/638)) ([6f319ba](https://github.com/ashtonian/pkg/commit/6f319ba7a6a7cc03b21fdd525eea782e9fb4b32d))

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.31.0...quarry/quarrycrdb/v0.32.0) (2026-12-17)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.30.0...quarry/quarrycrdb/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** a number in an untyped JSON column (map[string]any, []any, any, or one nested in a struct) reads as a json.Number, not a float64. Code that asserts v.(float64) on such a member now panics, or gets false with the second result: assert v.(json.Number) and call Float64 or Int64, add a json.Number case to a type switch, or declare the member in a struct field of its type. An expected document in a test holds json.Number("2"), not float64(2). A row whose document holds a number float64 rounds, or one stored with trailing zeros (1.50), gets another rowtag.Digest tag, so an ETag a client kept for it no longer matches. An answer asked for in MessagePack is in JSON, by its Content-Type, where its document holds an integer beyond 64 bits or a number beyond float64's range, the first of which was sent rounded before: decode answers by their Content-Type, accept application/json too on a QUERY (406 without it), or store such a number as a string.

### Bug Fixes

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608)
* **quarry:** read and write documents in text and json columns as in jsonb ([#615](https://github.com/ashtonian/pkg/issues/615)) ([72e5ca9](https://github.com/ashtonian/pkg/commit/72e5ca9bee8d1121e922d01399e25abba4ed44ca))

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.29.0...quarry/quarrycrdb/v0.30.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **quarry:** a resource whose key its table does not hold unique fails Provider.Check and its first request; declare the columns of the primary key or of a NOT NULL unique constraint with quarry.PrimaryKey, add the constraint in a migration, or declare quarry.UnverifiedKey() on a resource that only reads.
* **quarry:** filter.Dialect loses AssignedParam, ChangedCondition, ChangedDocumentCondition, MergePatch, ArrayAppend, MemberDocument, SetMember, RemoveMember, HasMember, IsObject, MonotonicStamp, RelationRows, RelationPairRows, InsertRows, InsertParams and ReturnsInsertOrder. patch.SQLDialect and patch.RelationDialect are removed: patch.BuildPatchSQL, patch.ComposedPatch.SQL and patch.RenderPreconditions take a filter.Dialect where they took a patch.SQLDialect, and patch.RenderRelationOp and patch.RenderRelationPairs one where they took a patch.RelationDialect.
* **quarry:** the SettleTimeout, CatalogTimeout, SkipCatalogCheck, RetryBackoff and RetryBackoffMax fields of quarrypgx.Config and quarrycrdb.Config move into an embedded struct the two share. They are still read and set as cfg.SettleTimeout, and their configuration keys are unchanged, but a composite literal can no longer name them, as it cannot name the pool settings.
* **quarry:** quarry.NewProvider takes the internal sqlexec.Config in place of the internal backend.Provider, and quarry.NewTx takes the provider's name and the internal sqlexec.Tx in place of the internal backend.Transaction. Only quarry's provider packages could call either, and quarrysql, quarrypgx and quarrycrdb call the new forms.
* **quarry:** quarry.StatementFailed is removed; the provider packages call internal/backend's. quarry.RetryPolicy is an alias of core.RetryPolicy, and quarry.StatementError and quarry.UnsupportedError are aliases of internal/backend's types, with the same fields and methods, so quarrypgx.Retries and quarrycrdb.Retries take the alias. quarrypgx.Database and quarrycrdb.Database embed pgxconn.Pools where they embedded pgxconn.Database, so their Database field is gone; Provider, Pool, Reader, Ping and Close are unchanged.

### Features

* **quarry:** check keys at startup, name related rows within the tenant, split the JSON codec ([#603](https://github.com/ashtonian/pkg/issues/603)) ([65ff02c](https://github.com/ashtonian/pkg/commit/65ff02c025089f1ae95d2ba4f01f2647c68cb9d8))


### Code Refactoring

* **quarry:** land the review's structural refactors and API pruning ([#595](https://github.com/ashtonian/pkg/issues/595)) ([8500faf](https://github.com/ashtonian/pkg/commit/8500faf01e921b7d8ab3fd36f534d8f9f234b360))

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.28.0...quarry/quarrycrdb/v0.29.0) (2026-12-14)


### Bug Fixes

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.27.0...quarry/quarrycrdb/v0.28.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** core.ConstraintError (quarry.ConstraintError) has no Relation field.
* **quarry:** github.com/ashtonian/pkg/quarry/quarrymem gets no release past its deprecated one. Use quarrysql with the default :memory: DSN, or a WAL database file where reads must run beside a write.

### Features

* **quarry:** remove the quarrymem provider ([#576](https://github.com/ashtonian/pkg/issues/576)) ([68c95a1](https://github.com/ashtonian/pkg/commit/68c95a194366d98d3d51bfbcfc0ab651f7fa1514))

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.26.1...quarry/quarrycrdb/v0.27.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.26.0...quarry/quarrycrdb/v0.26.1) (2026-12-14)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.25.0...quarry/quarrycrdb/v0.26.0) (2026-12-13)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.24.1...quarry/quarrycrdb/v0.25.0) (2026-12-04)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.24.0...quarry/quarrycrdb/v0.24.1) (2026-12-03)


### Miscellaneous Chores

* **quarry/quarrycrdb:** Synchronize quarry versions

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/quarrycrdb/v0.23.0...quarry/quarrycrdb/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** Resource.Relate, Resource.MustRelate and RelatedResource are removed. HasMany, BelongsTo and ManyToMany take a definition (AnyDefinition). Declare relations in a model, built as the call NewModel(Related(owner, name, rel), ...), and bind them with Model.Bind and Of. ErrProviderMismatch is a transaction's alone.
* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** include_total takes exact or estimated, in a query string and a list body alike; true, or a JSON boolean, is E2067. filter.ListWithCount(bool) is filter.ListWithTotal(filter.Total); quarry.ListInput.IncludeTotal and client.ListParams.IncludeTotal are a total, and ListRequest.IncludeTotal() is Total(). The TypeScript SDK's includeTotal is "exact" or "estimated". filter.Dialect gains EstimateRows, which a Dialect implemented outside quarry adds.
* **quarry:** quarryhttp keeps only the binding (New, Mount, Read, Send, WithCodec, WithErrorHandler, WithReporter); its parsers, writers, item helpers, schema handlers and Status are removed. WithErrorHandler takes the ResponseWriter and answers the error the route returned, and WithReporter observes what the binding could not write. A list's POST body moves to {collection}/query, facets to a list with page_size=0, and PatchFailure is client.Failure, whose missing-key code is E2101.
* **quarry:** The schema document's operations list delete, and restore on a resource with a DeletedColumn, by default, which changes every resource's revision and ETag; Operations refuses restore without a deleted column. DeletedColumn must be a timestamp that holds NULL (*time.Time, sql.NullTime). The catalog check refuses a has-many whose related table holds no enforced foreign key to its owner, under the default rule too: declare quarry.OnDelete(quarry.Orphan) for rows meant to outlive their owner, or add the foreign key. quarrysql.Open enforces foreign keys on every connection (no_foreign_keys turns it off) and refuses a DSN that sets _pragma=foreign_keys; a database opened for quarrysql.New needs _pragma=foreign_keys(1) for any rule but Orphan. SQLite's catalog read reports a constraints stage after catalog. ErrWriteScope's message names any write's scope.
* **quarry:** The schema document's operations list replace by default, which changes every resource's revision and ETag. Status answers E2092 with 409, a status no code had. E2090 and E2091 also mean a replace body's member left out or not stored.
* **quarry:** patch.RelationDialect gains RelationPairRows, which filter.Dialect implements; a relation dialect the application implements adds it. ErrWriteScope (ErrUpdateScope) reads "a write reaches only its tenant's live rows", which read "an update reaches only its tenant's live rows". The schema document's operations list create by default, which changes every resource's revision and ETag. E2085 also means a created row the scope's policy does not admit.
* **quarry:** a SQLite provider now reads its catalog: Provider.Check and a resource's first request refuse a table no schema holds with ErrTableNotFound, and a declared Unique no unique index holds with a *DeclarationError, where they returned nil; a request's first statement is preceded by the catalog stage, and an observer sees it. A declared Unique is now enforced by the memory provider, whose Put and updates refuse a value another row holds with ErrConflict. A write in a CockroachDB follower read is refused as the capability "writes in a follower read", which was "updates in a follower read".
* **quarry:** UpdateBatch and BuildUpdateBatch no longer take UpdateBatchLimits, which is removed: the resource's WriteLimits and a call's WithLimits bound them, through Limits. An update by keys or by a filter is now bounded too, to 500 rows unless the limits say otherwise, and fails with ErrTooManyRows past it. UpdateOption is an interface, and Stamp, StampSQL and WithLimits return WriteOption. A Stamp of another column no longer replaces an earlier one: each column is stamped. The immutable struct tag key is retired, and schema generation refuses it; the schema document's version is 2, with each field's immutable member replaced by writable (quarry.SchemaVersion, client.SchemaVersion and the SDK's SCHEMA_VERSION are 2, client.FilterFieldSchema.Immutable and the SDK's FilterFieldSchema.immutable are removed, and client.PatchPathSchema embeds client.ValueSchema). Define refuses quarry:"patch", "create" or "server" on the key, tenant, soft-delete and lifecycle columns, so a request no longer soft-deletes a row by patching its deleted column, and refuses a Stamp of the soft-delete column. The server patch schema admits quarry:"create" fields.
* **quarry:** a resource that declares no search mode searches by substring on every provider. On PostgreSQL and CockroachDB, drills no longer finds "drill" and rill now does; build the resource with quarry.SearchLanguage("english") to keep stemmed search. SQLite folds non-ASCII letters in a search, and needs quarry_fold registered (quarrysql.Register, or quarrysql.Functions on another driver). The memory provider answers a search instead of refusing it, and New refuses SearchLanguage on SQLite and the memory provider. core.WithSearchLanguage and SchemaGenerator.SearchLanguage are removed: use quarry.SearchLanguage, or set filter.SearchSchema.Language. A refusal of stemmed search names the capability "language search" (UnsupportedError.Capability), and filter.Dialect gains the unexported languageSearch method.

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c)), refs [#503](https://github.com/ashtonian/pkg/issues/503)

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/parsecrdb/v0.22.0...quarry/quarrycrdb/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9)), refs [#494](https://github.com/ashtonian/pkg/issues/494) [#495](https://github.com/ashtonian/pkg/issues/495) [#497](https://github.com/ashtonian/pkg/issues/497) [#496](https://github.com/ashtonian/pkg/issues/496)

## [0.22.0](https://github.com/ashtonian/pkg/compare/parse/parsecrdb/v0.21.0...parse/parsecrdb/v0.22.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **parse:** filter.Dialect and patch.RelationDialect gain EquatedKey(c, other core.KeyColumn, t core.TypeInfo) (string, error); a patch.RelationDialect implemented outside parse must add it. A filter.CockroachDialect without the catalog of a relation's tables refuses a join of text keys with ErrCatalogUnchecked; type it with WithCatalog and parsecrdb.ReadCatalog.
* **parse:** Provider.Check is Check(ctx, tables ...string), so a method value or an interface naming Check(context.Context) error no longer matches. ErrCatalogUnchecked's message reads "not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements". parsecrdb.ReadCatalog reads a dotted name as schema.table.
* **parse:** interval filters compare by value on every provider: {"retention":"P30D"} matches stored 1 mon, 30 days and 720:00:00, and $ne and $nin exclude them. filter.Dialect gains the unexported intervalOrder method. core.IntervalKey is new, and an interval's core.Scalar holds it, so Scalar.Value and Scalar.CanonicalText have none for an interval, and filter.NewKeyValueOrder refuses an interval key (core.ErrIntervalKey). SQLite's interval filters call parse_interval_key: parsesql.Register installs it, and an application on another SQLite driver must register it from parsesql.Functions(), or each fails with "no such function: parse_interval_key". A patch policy's AllowedValues and DeniedValues compare intervals by value: denying P1M denies P30D and PT720H, which a respelling used to evade, and allowing P1M allows them.
* **parse:** filter.Dialect.AssignedParam and patch.SQLDialect.AssignedParam return (string, error). filter.CockroachDialect refuses, with an error wrapping parse.ErrCatalogUnchecked, a `$in`, `$nin` or key set and an array `$contains` that may hold text, a value written whole and an array append over a table its catalog lacks, and a patch rendered without patch.WithTable. Read the tables' catalog with parsecrdb.ReadCatalog and compile for dialect.WithCatalog(catalog).
* **parse:** filter.Dialect gains Typed. core gains ErrCatalogUnchecked, which parse re-exports. On CockroachDB, BuildList, BuildFacets, IncludeQueries, ListQuery, BuildUpdate and BuildUpdateBatch return ErrCatalogUnchecked until Provider.Check has read every table the resource's statements name. backend.Resource gains Relations and Tables.
* **parse:** filter.Dialect gains WithCatalog and AssignedParam, and its ArrayAppend, like patch.SQLDialect's, takes the table and column appended to. patch.SQLDialect gains AssignedParam, and ComposePatch refuses WithTable, a rendering option. core gains Catalog and CatalogColumn. A resource's request now awaits its catalog check before it is composed, so a request that fails both reports the check's error.
* **parse:** on PostgreSQL and CockroachDB a resource whose enum declaration the catalog contradicts is refused by its first request, and by Check, with *parse.EnumMismatchError, where its statements ran before; declare the type's labels in its order. Each resource's first request reads the catalog first, reported to an observer as acquire and catalog stages of the new operation check.
* **parse:** on SQLite and the memory provider a key of inet or cidr values pages, and CompareCanonical orders such values, in PostgreSQL's network order instead of by canonical text, so a walk in progress across the upgrade may skip or repeat rows. SQLite needs parse_network_key (parsesql.Register installs it; another driver registers it from parsesql.Functions()) on every connection that lists such a resource, and an index on parse_network_key(key) to serve its pages. On CockroachDB, NewResource and filter.NewListQuery refuse a resource keyed by an inet or cidr column.

### Features

* **parse:** add the CockroachDB provider and hold every provider to a seeded workload ([#510](https://github.com/ashtonian/pkg/issues/510)) ([4ab633e](https://github.com/ashtonian/pkg/commit/4ab633e2e31139d3699188c5510fbc26699a4cb7))
* **parse:** check key and enum columns against the catalog, and compare intervals by value ([#514](https://github.com/ashtonian/pkg/issues/514)) ([25f85e3](https://github.com/ashtonian/pkg/commit/25f85e30ed60bd3c404d5bb3130987de6db26784)), refs [#479](https://github.com/ashtonian/pkg/issues/479)


### Bug Fixes

* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)
