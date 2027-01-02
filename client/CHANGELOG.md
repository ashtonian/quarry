# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/client/v0.43.0...client/v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* client.ListSchema.DeletedRows is a bool. In the TypeScript SDK, ListSchema.deleted_rows, ListSchema.totals and WriteSchema.max_pairs are required.
* on PostgreSQL and CockroachDB a write of a timestamp that its column would round past the year 9999, or of a time of day that its column would round to 24:00:00, fails with E2138 (422). The timestamp was stored before, and every later answer that held its row was a 500.
* **core:** declaring a resource fails for a tag that had no effect. Remove the tag, or move it to the field that reads it. This covers the members of stored documents and hidden, embedded and unexported fields, `filter_ops` without `filter`, `patch_ops` without a write capability, `relation_name` without `relation`, and `geo_*` without `geo`. Name a key that another library reads with core.WithForeignTagKeys. A struct used both as a row and as the type of a document in another row is refused there for its row tags: give the document a type of its own, or tag the field that holds it `quarry:"-"`.
* **patch:** an array_append, an add or a replace at an array's index, and a copy or a move below a field are refused with E2077 for a value the destination's enum, bounds or required tags refuse. A refused member of an appended element is at /steps/-/name, which was /steps/name, and a refused copy or move reads "invalid value for path", as an add's refusal does. A move to a location below its source is refused with E2075.
* a field a patch writes whose type holds, in a map by value, a type that writes its JSON through a method of its pointer (map[string]big.Int) fails New. Hold a pointer, or declare the method on the value. A document's missing member of a type that cannot read what such a method writes for its zero value is E2077, as it is for a method of the value.

### Features

* remove what only an earlier release, server or cursor needs ([#262](https://github.com/ashtonian/quarry/issues/262)) ([9378799](https://github.com/ashtonian/quarry/commit/9378799954ee5fe0aa20450fb897ee0abd3e0729))


### Bug Fixes

* **core:** refuse a tag that is not read where it is written ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#208](https://github.com/ashtonian/quarry/issues/208)
* **patch:** hold a value appended, written at an index or copied to its tags ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#211](https://github.com/ashtonian/quarry/issues/211)
* refuse writes no answer can carry, and tags quarry does not read ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#198](https://github.com/ashtonian/quarry/issues/198) [#200](https://github.com/ashtonian/quarry/issues/200) [#210](https://github.com/ashtonian/quarry/issues/210)
* write a value by the method of its pointer wherever it is encoded ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#209](https://github.com/ashtonian/quarry/issues/209)


### Performance Improvements

* a first pass over every package for the easy allocation and CPU savings ([#228](https://github.com/ashtonian/quarry/issues/228)) ([3368412](https://github.com/ashtonian/quarry/commit/336841203144820d9f063aece1bc595a24361919))
* read documents in place, and change many rows' memberships at once ([#213](https://github.com/ashtonian/quarry/issues/213)) ([83fd45e](https://github.com/ashtonian/quarry/commit/83fd45e7f5a5dbbc800d6d1d55d3a952df3932d8)), refs [#189](https://github.com/ashtonian/quarry/issues/189)

## [0.43.0](https://github.com/ashtonian/quarry/compare/client/v0.42.0...client/v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* ConstraintError.Member is now Members, a list, since a value out of range may be one of several members'.
* the server example's 401 is E2139 with quarry's message in place of E4010 with its own, and a code of quarry's catalog can now be 401 or 403.
* client.ErrorResponse takes the answer's Header and when it was Received in place of ContentType. A list URL past 8,000 bytes is sent as a body unless the limit is set: a negative max_url_length in Go and an Infinity maxURLLength in the SDK keep it a GET. ResponseError.url holds no query.
* RequireAll returns the new TargetOption instead of a DeleteOption. A call that passes RequireAll() to Delete compiles unchanged; code that stores its result as a DeleteOption keeps compiling, and a function value of type func() DeleteOption does not.
* a resource with no TotalsUpTo counts at most 10,000 rows for a total a request asks for, and one with no MaxAggregatedRows refuses facets and groups over more than 100,000 matched rows with E2061. Declare TotalsUnbounded, or a larger TotalsUpTo or MaxAggregatedRows, to read more.

### Features

* bound what totals, facets and groups read, free the server's own reads of client limits, and give a scope's predicate to your own SQL ([#187](https://github.com/ashtonian/quarry/issues/187)) ([8549e3c](https://github.com/ashtonian/quarry/commit/8549e3c4d335f09200f4c753a00cf03f7e253c39)), refs [#182](https://github.com/ashtonian/quarry/issues/182)
* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c))
* hold a write to what was read, write large targets in groups, and take a server's writes from Go values ([#186](https://github.com/ashtonian/quarry/issues/186)) ([b88b5f3](https://github.com/ashtonian/quarry/commit/b88b5f3990d0bfadd3827c9087871d836e40774d)), refs [#180](https://github.com/ashtonian/quarry/issues/180) [#177](https://github.com/ashtonian/quarry/issues/177)
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#176](https://github.com/ashtonian/quarry/issues/176)

## [0.42.0](https://github.com/ashtonian/quarry/compare/client/v0.41.0...client/v0.42.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **exchange:** two refusals change their code and status, on every route that reads a body and in the Parse methods behind them. A create, replace or patch over MaxInputSize, or a list body over MaxListBodySize, is 413 E2136, which was 422 E2063. A body that is not JSON, names a member twice, holds invalid UTF-8 or data after the document, is empty, or that its codec does not decode is 400 E2137, which was 422 E2086. patch.Codes lists E2136 and E2137, and no longer E2063.
* **exchange:** a batch patch's or delete's failed entries carry their text in message instead of error. In Go, client.Failure.Error is client.Failure.Message; in TypeScript, BatchItemError.error is BatchItemError.message.
* a repeated flat parameter and a member of an _in or _nin list keep the space around their values. name_in=a,%20b looks for b after a space, and count_in=1,%202 is E2073. Send the values without the space.

### Features

* **exchange:** hold writes, entity-tags and refusals to the HTTP contract ([#114](https://github.com/ashtonian/quarry/issues/114)) ([a2165a3](https://github.com/ashtonian/quarry/commit/a2165a3785832009f5a440245909c857c6d0366d)), refs [#102](https://github.com/ashtonian/quarry/issues/102) [#99](https://github.com/ashtonian/quarry/issues/99) [#94](https://github.com/ashtonian/quarry/issues/94)
* **filter:** let fields=* ask for every response field ([#119](https://github.com/ashtonian/quarry/issues/119)) ([c8760db](https://github.com/ashtonian/quarry/commit/c8760db3b4f461f7469874cca04d583ad0759cd7))


### Bug Fixes

* close the lane's remaining review items in the clients, patches and guides ([#113](https://github.com/ashtonian/quarry/issues/113)) ([ef86b3a](https://github.com/ashtonian/quarry/commit/ef86b3a75f866a46ae4365f5a46b67d86f71bc66)), refs [#103](https://github.com/ashtonian/quarry/issues/103)
* correct defects in the filter, the clients, the generator and patches ([#111](https://github.com/ashtonian/quarry/issues/111)) ([1ca1980](https://github.com/ashtonian/quarry/commit/1ca1980c97ae28a7e6499fdaacb0846db16532fb)), refs [#96](https://github.com/ashtonian/quarry/issues/96) [#100](https://github.com/ashtonian/quarry/issues/100)
* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#109](https://github.com/ashtonian/quarry/issues/109)

## [0.41.0](https://github.com/ashtonian/quarry/compare/client/v0.40.0...client/v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* a whole write that names a typed document's members in another case than declared has its refusals in the order of the names declared, where they followed the names sent. A member sent under two names is refused with E2077 at the member's path, "/profile/name", once, where it was refused at the field in the decoder's words; neither value is judged, and the document is held to no constraint. The Go and TypeScript clients refuse such a write at that path before they send it, where they sent it.
* a create, a replace, an upsert and a JSON Patch add or replace that leave out a fixed-size array of structs held by value inside a typed document, or send null for it or for a list element or map value of that type, are refused with E2077 at each member its elements require (/pair/0/sku), where they were accepted and stored with zero elements; and each element takes its members' defaults, where it was stored with their zero values.
* a create, a replace, an upsert and a JSON Patch add or replace that give a fixed-size array inside a typed document another number of elements than its type holds are refused with E2077 at the array's path, where they were accepted and stored truncated or zero-filled; and the E2077 of a value a typed document's type does not take names each member on its path as the type declares it (/profile/span), where a whole write that sent the name in another case had it as sent (/profile/Span).
* group_by, aggregate, group_sort and group_limit are list parameters of every resource. A flat query parameter of one of these names is no longer read as a field filter, and QueryParamAccept refuses them.

### Features

* declare fields in code, page by offset, expand paths and group rows ([#77](https://github.com/ashtonian/quarry/issues/77)) ([c1f12c9](https://github.com/ashtonian/quarry/commit/c1f12c9cc7108aa1fcc0fac44ddb33a0142c4414)), refs [#3](https://github.com/ashtonian/quarry/issues/3) [#4](https://github.com/ashtonian/quarry/issues/4) [#5](https://github.com/ashtonian/quarry/issues/5)
* describe application types as components, and check documents before a write is sent ([#72](https://github.com/ashtonian/quarry/issues/72)) ([0ceff71](https://github.com/ashtonian/quarry/commit/0ceff712bdad52f99fd578263c7b47bad08fe098)), refs [#14](https://github.com/ashtonian/quarry/issues/14)


### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))
* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/client/v0.39.0...client/v0.40.0) (2026-12-24)


### Miscellaneous Chores

* **client:** Synchronize quarry versions

## [0.39.0](https://github.com/ashtonian/quarry/compare/client/v0.38.0...client/v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* the handle constructors (NewField, NewOrdered, NewText and the rest) return pointers, and a variable or struct field that names a handle type holds a pointer: *client.Text[Row] where it was client.Text[Row].
* Cond[T]'s IsZero and Err, Order[T]'s and Sort[T]'s String, and ListParams[T]'s Values and Body move to the types of no row type: client.Filter(cond).IsZero() and .Err(), client.Ordering(order).String(), params.Untyped().Values() and params.Untyped().Body().
* Resource[T]'s methods that name no row type move to Table, which Resource.Table returns: a call of res.ParseList(q) becomes one of res.Table().ParseList(q). The methods are Accepts, Count, Exists, Facets, Key, KeyTexts, MergePatchMap, Operations, every Parse method, FilterSchema, PatchSchema, ServerPatchSchema, SortSchema, SearchSchema, PrimaryKeyColumns, Provider, ServerCreateMap, ServerReplaceMap, ServerMergePatchMap, ValidateOperations, ValidateServerOperations and the role columns (TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName). Resource.Table returns the *Table where it returned the table's name, which is Table.Name. quarryplan.Resource is removed: List, Count, Facets, Get, Exists, Create, Update, UpdateBatch, Restore, Delete, IncludeQueries, Columns, ColumnNames, ColumnSQLType and ListQuery take the resource's Table.
* **core:** quarry's errors and their codes move from quarry/core to quarry/quarryerr under the names they had; spell core.X as quarryerr.X for each of: Code, Codes, Error, NewError, ErrorOption, WithPath, WithIndex, WithField, WithParameter, WithDetail, WithCause, DetailField, DetailParameter, DetailRows, DetailConstraint, DetailAccept, DetailCount, DetailLimit, ConstraintError, ConstraintKind, ConstraintUnique, ConstraintReference, ConstraintCheck, ConstraintNotNull, ErrConflict, StatementError, UnsupportedError, ErrUnsupported, CatalogPanicError, DeclarationError, EnumMismatchError, BodyReadError, and the code constants CodeArrayTooLarge, CodeBodyIncomplete, CodeCheckViolated, CodeCommitUnknown, CodeConflict, CodeConflictTargetFilled, CodeConflictTargetUnscoped, CodeCursorTooLarge, CodeDeadlineExceeded, CodeDepthExceeded, CodeDuplicateBatchRows, CodeGeoNotSupported, CodeInputTooLarge, CodeInternal, CodeInvalidArray, CodeInvalidCursor, CodeInvalidDistance, CodeInvalidEnumValue, CodeInvalidGeoCoords, CodeInvalidGeoPolygon, CodeInvalidJSON, CodeInvalidListParam, CodeInvalidOperator, CodeInvalidPatchOp, CodeInvalidRelation, CodeInvalidUUID, CodeMaxConditions, CodeMemberNotWritable, CodeNotFound, CodeNotNullViolated, CodeOpNotAllowed, CodeOpNotSQLCompilable, CodePatchFieldNotFound, CodePatchPolicyForbidden, CodePatchPolicyValue, CodePatchValueInvalid, CodePreconditionFailed, CodePreconditionRequired, CodePreferenceRefused, CodeQueryTooExpensive, CodeReferenceViolated, CodeRelationPatchTooLarge, CodeRelationValueInvalid, CodeRelationVerbNotAllowed, CodeRequestCanceled, CodeRequiredMember, CodeSchemaEncodingFailed, CodeSchemaNotFound, CodeSchemaViewFailed, CodeSortFieldLimit, CodeSortFieldNotAllowed, CodeStoredValueDiffers, CodeTenantUnbound, CodeTestOpSQL, CodeTooManyCreateRows, CodeTooManyOps, CodeTooManyRows, CodeTransactionAborted, CodeUnknownField, CodeUnsupportedMediaType, CodeValueTypeMismatch. Their values, messages, HTTP statuses and wire forms do not change.

### Code Refactoring

* build conditions, queries, clients and field handles on cores of no row type ([#68](https://github.com/ashtonian/quarry/issues/68)) ([245b2bc](https://github.com/ashtonian/quarry/commit/245b2bcbaec030f74ea6b8a359bdaacc0333c155)), refs [#13](https://github.com/ashtonian/quarry/issues/13)
* **core:** split the type model from its errors, row value types and value rules ([#56](https://github.com/ashtonian/quarry/issues/56)) ([5da6010](https://github.com/ashtonian/quarry/commit/5da60105995b28d48df9e181028a6724c53e02c6))
* thin the generic layer so each row type compiles little ([#62](https://github.com/ashtonian/quarry/issues/62)) ([469781e](https://github.com/ashtonian/quarry/commit/469781ec3c3eb09e455982c96372c08ac11eb4d7)), refs [#13](https://github.com/ashtonian/quarry/issues/13)

## [0.38.0](https://github.com/ashtonian/quarry/compare/client/v0.37.0...client/v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** quarryhttp.WithErrorHandler takes a function that returns bool: true once it wrote the response, false for an error that is not its own, which the binding then answers. A binding with no error handler answers a coded failure where it answered a 500 with no body, and a request whose context was cancelled is answered 499 E2126. The reporter receives every failure the binding answers. The catalog gains E2125 to E2130, and exchange.ResponseHeader gains RetryAfter.
* **quarry:** a NOT NULL violation is a *core.ConstraintError of kind core.ConstraintNotNull under the statement's *core.StatementError, where it was the driver's error alone, and a route answers one that names a member with 422 E2124 instead of leaving it to the application's error handler. The driver's error is still under it for errors.As. A handler that answered SQLSTATE 23502 or SQLITE_CONSTRAINT_NOTNULL itself no longer receives those a body can correct.
* **quarry:** a []byte field's data type is "bytes", not "any", in core.TypeOf, the schema document and the SDKs. A patch operation's value, and what its validators receive, is the decoded []byte rather than its base64 string. A byte column refuses any value that is not base64 text, an array of numbers included. Rows an earlier patch or create wrote through patch_ops:"replace" hold base64 text, which has to be rewritten as the bytes it encodes.

### Features

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951))


### Bug Fixes

* **quarry:** store the bytes a byte column's base64 text encodes ([#52](https://github.com/ashtonian/quarry/issues/52)) ([f841791](https://github.com/ashtonian/quarry/commit/f84179101681d116024f140eefd143ad299e5d1c))

## [0.37.0](https://github.com/ashtonian/quarry/compare/client/v0.36.0...client/v0.37.0) (2026-12-23)


### Features

* exact decimals in a SQLite table's own SQL, and a numeric bound on writes ([#51](https://github.com/ashtonian/quarry/issues/51)) ([92526b1](https://github.com/ashtonian/quarry/commit/92526b159531e0162d91d6dd9efb2c249a6a80e4))

## [0.36.0](https://github.com/ashtonian/quarry/compare/client/v0.35.0...client/v0.36.0) (2026-12-21)


### Miscellaneous Chores

* **client:** Synchronize quarry versions

## [0.35.0](https://github.com/ashtonian/quarry/compare/client/v0.34.0...client/v0.35.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* SchemaRegistry, EncodedSchema, NewSchemaRegistry, RegisterResource, RegisterResources, RegisterResourceViews and ErrRegistered leave the root for exchange, and RegisterResourceViews takes an exchange.ViewFunc[T]; exchange.SchemaRoutes and quarryopenapi.Build take an *exchange.SchemaRegistry. Resource.AppendState, ColumnValue, IsViewOf, ListBodyLimit, WriteBodyLimit, WritableRelations and CheckIncludeKeys, and StateOption and OmitServerFields, are removed: rowtag.Digest names a row's state, exchange.Routes states each route's body limit (Route.BodyLimit), and IncludeKeys refuses a relation it cannot read.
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
* move the schema registry to exchange and drop exchange-only methods ([#30](https://github.com/ashtonian/quarry/issues/30)) ([1013cb3](https://github.com/ashtonian/quarry/commit/1013cb3bcabf93196cc700ea59670efbe842c692))

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...client/v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.32.0...quarry/client/v0.33.0) (2026-12-18)


### Features

* **quarry:** one rule for what each write stores, with document member defaults, required fields and constraints ([#638](https://github.com/ashtonian/pkg/issues/638)) ([6f319ba](https://github.com/ashtonian/pkg/commit/6f319ba7a6a7cc03b21fdd525eea782e9fb4b32d))

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.31.0...quarry/client/v0.32.0) (2026-12-17)


### Miscellaneous Chores

* **quarry/client:** Synchronize quarry versions

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.30.0...quarry/client/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** a number an any receives in an answer quarry/client or quarryclient decodes is a json.Number, not a float64: in a row's map[string]any, []any or any, in a Nullable's value, in an Error's Details and in what quarryclient's Do decodes. Assert v.(json.Number) and call Float64 or Int64 where v.(float64) was asserted, add a json.Number case to a type switch, or declare the member in a struct field of its type. A struct that embeds Page, CreateAnswer, PatchAnswer, DeleteAnswer or Error now decodes as that answer alone, as it already encoded for all but Error, and the members it declares beside the answer are left unset with no error: hold the answer in a named field, or decode the body into the answer and then into a struct of the other members.

### Features

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608)

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.29.0...quarry/client/v0.30.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **quarry:** SchemaValidator.validateExpand in the TypeScript client takes no page size and refuses none: drop its third argument, and handle the server's E2067 on page_size as an ApiError, or call expandPerItem for the rows per item of a page.
* **quarry:** use the types of github.com/ashtonian/pkg/quarry/client for the schema document: quarry.SchemaResponse is client.Schema, each quarry.XSchemaResponse and quarry.XResponse section is client.XSchema (GeoFieldConfigResponse is client.GeoConfigSchema), quarry.SchemaVersion is client.SchemaVersion, and a data type, operator or verb in them is a string.
* **quarry:** check the error of RegisterResource, RegisterResources and RegisterResourceViews in place of the MustRegister functions, register a resource in place of Register[T], call NewSchemaRegistry without options, and import github.com/ashtonian/pkg/quarry/client for Cond, And, Or, Not, the field handles and the sorts.

### Bug Fixes

* **quarry:** let an endpoint's default page exceed its resource's, and leave page size checks to the server ([#605](https://github.com/ashtonian/pkg/issues/605)) ([1870e67](https://github.com/ashtonian/pkg/commit/1870e67acae19988cf9dcf2ec6a1b164d4a6e934))


### Code Refactoring

* **quarry:** check keys at startup, name related rows within the tenant, split the JSON codec ([#603](https://github.com/ashtonian/pkg/issues/603)) ([65ff02c](https://github.com/ashtonian/pkg/commit/65ff02c025089f1ae95d2ba4f01f2647c68cb9d8))

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.28.0...quarry/client/v0.29.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** Query.Count returns RowCount (N, AtLeast) instead of int64, so a count the resource's bound stopped at is told apart from an exact one. quarry.ListSchemaResponse and client.ListSchema gain Totals []Total and are no longer comparable with ==.
* **quarry:** a write whose membership changes name more junction rows than Limits.MaxPairs, 10,000 by default (DefaultMaxPairs), is refused with ErrTooManyRows, 422 E2098, before any statement runs: a create batch by its rows' relation members, a key target by its keys times the keys its patch's relation operations name, and an update by filter that matches more rows than MaxPairs over those keys. Raise the bound for a resource with quarry.WriteLimits or for one call with quarry.WithLimits, setting Limits.MaxPairs.

### Features

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.27.0...quarry/client/v0.28.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/client:** Synchronize quarry versions

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.26.1...quarry/client/v0.27.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/client:** Synchronize quarry versions

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/client/v0.26.0...quarry/client/v0.26.1) (2026-12-14)


### Miscellaneous Chores

* **quarry/client:** Synchronize quarry versions

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.25.0...quarry/client/v0.26.0) (2026-12-13)


### Features

* **quarry:** nine gaps a resource layer found running on quarry ([#546](https://github.com/ashtonian/pkg/issues/546)–[#554](https://github.com/ashtonian/pkg/issues/554)) ([#561](https://github.com/ashtonian/pkg/issues/561)) ([6a37d5c](https://github.com/ashtonian/pkg/commit/6a37d5ce949235040d6e9ee4b196c1fb4444fea3)), refs [#550](https://github.com/ashtonian/pkg/issues/550)

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.24.1...quarry/client/v0.25.0) (2026-12-04)


### Features

* **quarry:** typed query catalogs, a SQLite statement cache and $every ([#541](https://github.com/ashtonian/pkg/issues/541)) ([75c0080](https://github.com/ashtonian/pkg/commit/75c00809b7b61cd4b62702df969d7e979a8005af)), refs [#505](https://github.com/ashtonian/pkg/issues/505) [#508](https://github.com/ashtonian/pkg/issues/508)
* **quarry:** upsert, a create that merges or skips the rows that conflict ([#543](https://github.com/ashtonian/pkg/issues/543)) ([d9e003e](https://github.com/ashtonian/pkg/commit/d9e003ec9220f6e2cdcce29b6276e875b0e26c52)), refs [#501](https://github.com/ashtonian/pkg/issues/501)


### Bug Fixes

* **quarry:** quarryopenapi, the routes as an OpenAPI 3.1 document ([#544](https://github.com/ashtonian/pkg/issues/544)) ([1112974](https://github.com/ashtonian/pkg/commit/1112974add37b99d9c672c2ee6838849b66d2b35))

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/client/v0.24.0...quarry/client/v0.24.1) (2026-12-03)


### Bug Fixes

* **quarry:** relation writes, set binding, statement names and client name lists ([#538](https://github.com/ashtonian/pkg/issues/538)) ([29ab68c](https://github.com/ashtonian/pkg/commit/29ab68c422896400625a4b92bffb6fd2350da126)), refs [#490](https://github.com/ashtonian/pkg/issues/490)

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/client/v0.23.0...quarry/client/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** the group and order struct tags are refused at schema generation, and filter.FieldSchema, the schema document, client.FieldSchema and the TypeScript SDK's FilterFieldSchema carry no group or order. SchemaValidator.fieldsByGroup is removed, and fieldMeta returns label and description. An application that lays out its fields reads a tag key of its own and names it with core.WithForeignTagKeys.
* **quarry:** a resource with neither TenantColumn nor Global refuses a Scope.Tenant with ErrTenantUnbound (500 E2122). Declare TenantColumn for a table whose rows are each a tenant's, Global() for a shared table, or leave Scope.Tenant empty in a single-tenant application. exchange.Problem returns the error beside a coded 5xx answer: a caller tells an answer by a non-zero Response.Status.
* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** include_total takes exact or estimated, in a query string and a list body alike; true, or a JSON boolean, is E2067. filter.ListWithCount(bool) is filter.ListWithTotal(filter.Total); quarry.ListInput.IncludeTotal and client.ListParams.IncludeTotal are a total, and ListRequest.IncludeTotal() is Total(). The TypeScript SDK's includeTotal is "exact" or "estimated". filter.Dialect gains EstimateRows, which a Dialect implemented outside quarry adds.
* **quarry:** quarryclient.Client and NewClient take a third type parameter, the create body: Client[T, C, P], NewClient[T, C, P].
* **quarry:** quarryhttp keeps only the binding (New, Mount, Read, Send, WithCodec, WithErrorHandler, WithReporter); its parsers, writers, item helpers, schema handlers and Status are removed. WithErrorHandler takes the ResponseWriter and answers the error the route returned, and WithReporter observes what the binding could not write. A list's POST body moves to {collection}/query, facets to a list with page_size=0, and PatchFailure is client.Failure, whose missing-key code is E2101.
* **quarry:** The schema document's operations list replace by default, which changes every resource's revision and ETag. Status answers E2092 with 409, a status no code had. E2090 and E2091 also mean a replace body's member left out or not stored.
* **quarry:** patch.RelationDialect gains RelationPairRows, which filter.Dialect implements; a relation dialect the application implements adds it. ErrWriteScope (ErrUpdateScope) reads "a write reaches only its tenant's live rows", which read "an update reaches only its tenant's live rows". The schema document's operations list create by default, which changes every resource's revision and ETag. E2085 also means a created row the scope's policy does not admit.
* **quarry:** UpdateBatch and BuildUpdateBatch no longer take UpdateBatchLimits, which is removed: the resource's WriteLimits and a call's WithLimits bound them, through Limits. An update by keys or by a filter is now bounded too, to 500 rows unless the limits say otherwise, and fails with ErrTooManyRows past it. UpdateOption is an interface, and Stamp, StampSQL and WithLimits return WriteOption. A Stamp of another column no longer replaces an earlier one: each column is stamped. The immutable struct tag key is retired, and schema generation refuses it; the schema document's version is 2, with each field's immutable member replaced by writable (quarry.SchemaVersion, client.SchemaVersion and the SDK's SCHEMA_VERSION are 2, client.FilterFieldSchema.Immutable and the SDK's FilterFieldSchema.immutable are removed, and client.PatchPathSchema embeds client.ValueSchema). Define refuses quarry:"patch", "create" or "server" on the key, tenant, soft-delete and lifecycle columns, so a request no longer soft-deletes a row by patching its deleted column, and refuses a Stamp of the soft-delete column. The server patch schema admits quarry:"create" fields.

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c)), refs [#503](https://github.com/ashtonian/pkg/issues/503)

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/client/v0.3.1...quarry/client/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9))

## [0.3.1](https://github.com/ashtonian/pkg/compare/parse/client/v0.3.0...parse/client/v0.3.1) (2026-12-02)


### Bug Fixes

* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)

## [0.3.0](https://github.com/ashtonian/pkg/compare/parse/client/v0.2.0...parse/client/v0.3.0) (2026-11-29)


### Features

* **parse:** bound includes and expansions per owner, and bind values as their columns compare them ([#481](https://github.com/ashtonian/pkg/issues/481)) ([4804724](https://github.com/ashtonian/pkg/commit/480472404c43341036bb5d2672ae55fa1c43b8df))

## [0.2.0](https://github.com/ashtonian/pkg/compare/parse/client/v0.1.0...parse/client/v0.2.0) (2026-11-28)


### Features

* **parse:** a Go resource client, per-request schema views and capability-typed TypeScript builders ([#474](https://github.com/ashtonian/pkg/issues/474)) ([6e9594a](https://github.com/ashtonian/pkg/commit/6e9594a6c96f272f448d262d39019f052574e757)), refs [#388](https://github.com/ashtonian/pkg/issues/388) [#378](https://github.com/ashtonian/pkg/issues/378)
* **parse:** one-snapshot lists, field masks, one-hop expansion and a provider stage observer ([#472](https://github.com/ashtonian/pkg/issues/472)) ([3573a77](https://github.com/ashtonian/pkg/commit/3573a77e9d829a0bc6ac1afae36f28ee545332ab))

## 0.1.0 (2026-11-28)


### ⚠ BREAKING CHANGES

* **parse:** ItemPath refuses a pointer to a TextMarshaler (such as *time.Time) that it accepted before; pass the value. A patch value encoding/json refuses is ErrOperand where the Operation is built.
* **parse/client:** parse/client is the module github.com/ashtonian/pkg/parse/client and the parse module no longer contains it. Importers add the module (go get github.com/ashtonian/pkg/parse/client, or go mod tidy) and require parse at this release or later if they also require parse; an earlier parse still holds the package, and the import is then ambiguous.

### Features

* **parse/client:** its own standard-library module, with the decode side of the wire ([707e3f2](https://github.com/ashtonian/pkg/commit/707e3f242ef0c7342920d405746d4d825c2ee7a1)), refs [#377](https://github.com/ashtonian/pkg/issues/377)


### Bug Fixes

* **parse:** wave 6, the review's bugs: update transactions and locks, request text and keys, policies, patches, filters and the clients ([#458](https://github.com/ashtonian/pkg/issues/458)) ([fb9cf6d](https://github.com/ashtonian/pkg/commit/fb9cf6da1d35a0d9bb104ddef6ce49f0233c4cef)), refs [#396](https://github.com/ashtonian/pkg/issues/396)
