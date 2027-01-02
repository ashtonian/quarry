# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.43.0...client/quarryclient/v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* on PostgreSQL and CockroachDB a write of a timestamp that its column would round past the year 9999, or of a time of day that its column would round to 24:00:00, fails with E2138 (422). The timestamp was stored before, and every later answer that held its row was a 500.
* **core:** declaring a resource fails for a tag that had no effect. Remove the tag, or move it to the field that reads it. This covers the members of stored documents and hidden, embedded and unexported fields, `filter_ops` without `filter`, `patch_ops` without a write capability, `relation_name` without `relation`, and `geo_*` without `geo`. Name a key that another library reads with core.WithForeignTagKeys. A struct used both as a row and as the type of a document in another row is refused there for its row tags: give the document a type of its own, or tag the field that holds it `quarry:"-"`.
* **patch:** an array_append, an add or a replace at an array's index, and a copy or a move below a field are refused with E2077 for a value the destination's enum, bounds or required tags refuse. A refused member of an appended element is at /steps/-/name, which was /steps/name, and a refused copy or move reads "invalid value for path", as an add's refusal does. A move to a location below its source is refused with E2075.
* a field a patch writes whose type holds, in a map by value, a type that writes its JSON through a method of its pointer (map[string]big.Int) fails New. Hold a pointer, or declare the method on the value. A document's missing member of a type that cannot read what such a method writes for its zero value is E2077, as it is for a method of the value.

### Bug Fixes

* **core:** refuse a tag that is not read where it is written ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#208](https://github.com/ashtonian/quarry/issues/208)
* **patch:** hold a value appended, written at an index or copied to its tags ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#211](https://github.com/ashtonian/quarry/issues/211)
* refuse writes no answer can carry, and tags quarry does not read ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#198](https://github.com/ashtonian/quarry/issues/198) [#200](https://github.com/ashtonian/quarry/issues/200) [#210](https://github.com/ashtonian/quarry/issues/210)
* write a value by the method of its pointer wherever it is encoded ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#209](https://github.com/ashtonian/quarry/issues/209)

## [0.43.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.42.0...client/quarryclient/v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* client.ErrorResponse takes the answer's Header and when it was Received in place of ContentType. A list URL past 8,000 bytes is sent as a body unless the limit is set: a negative max_url_length in Go and an Infinity maxURLLength in the SDK keep it a GET. ResponseError.url holds no query.

### Features

* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c))
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#175](https://github.com/ashtonian/quarry/issues/175)


### Bug Fixes

* bound request costs, hold replaces to policy, and keep client requests at their origin ([#155](https://github.com/ashtonian/quarry/issues/155)) ([5e490ae](https://github.com/ashtonian/quarry/commit/5e490ae973674db2c779fb46c92975fd75fc8de2))
* **clients:** preserve list requests through validation and redirects ([#153](https://github.com/ashtonian/quarry/issues/153)) ([7248d8f](https://github.com/ashtonian/quarry/commit/7248d8fbe484d2c3058049b751bb94d3d38848b2)), refs [#136](https://github.com/ashtonian/quarry/issues/136) [#138](https://github.com/ashtonian/quarry/issues/138) [#141](https://github.com/ashtonian/quarry/issues/141)
* **quarryclient:** validate single creates and explicit conflict options before sending ([#149](https://github.com/ashtonian/quarry/issues/149)) ([613cf2c](https://github.com/ashtonian/quarry/commit/613cf2c40c2ce309c0cc0433f7393a2fa08c9405)), refs [#140](https://github.com/ashtonian/quarry/issues/140)
* **quarryopenapi:** require valid batch results and upsert indexes ([#151](https://github.com/ashtonian/quarry/issues/151)) ([3b26e43](https://github.com/ashtonian/quarry/commit/3b26e43206c15ae488523015bb4734a5b256a88c)), refs [#142](https://github.com/ashtonian/quarry/issues/142)

## [0.42.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.41.0...client/quarryclient/v0.42.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **exchange:** a batch patch's or delete's failed entries carry their text in message instead of error. In Go, client.Failure.Error is client.Failure.Message; in TypeScript, BatchItemError.error is BatchItemError.message.
* **exchange:** on routes built with exchange.RequirePreconditions, PATCH and DELETE of a collection by id[] and a POST with resolution=merge answer 428 E2095 without If-Match. Send If-Match: * to write the rows whatever their state, or write each row on its item route with its ETag.

### Bug Fixes

* **exchange:** hold writes, entity-tags and refusals to the HTTP contract ([#114](https://github.com/ashtonian/quarry/issues/114)) ([a2165a3](https://github.com/ashtonian/quarry/commit/a2165a3785832009f5a440245909c857c6d0366d)), refs [#97](https://github.com/ashtonian/quarry/issues/97) [#99](https://github.com/ashtonian/quarry/issues/99) [#94](https://github.com/ashtonian/quarry/issues/94)
* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#109](https://github.com/ashtonian/quarry/issues/109)

## [0.41.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.40.0...client/quarryclient/v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* quarryclient requires github.com/ashtonian/pkg/httpx v0.11.0, so a caller that builds its *http.Client with httpx names each transport by its package: httpx.NewRetryTransport is retry.New, httpx.WithMaxAttempts is retry.WithMaxAttempts, httpx.WithReplaySafe is retry.WithReplaySafe, httpx.NewBearerTokenProvider is auth.NewBearer and httpx.ErrCircuitOpen is breaker.ErrOpen. The release notes of httpx v0.11.0 list every name.
* the Config of quarrysql, quarrypgx, quarrycrdb and quarryclient names its settings in the struct tag config:"..." where it had koanf:"...". Load them with github.com/ashtonian/pkg/config v0.19.0 or later: an earlier release does not read the tag.
* group_by, aggregate, group_sort and group_limit are list parameters of every resource. A flat query parameter of one of these names is no longer read as a field filter, and QueryParamAccept refuses them.

### Features

* declare fields in code, page by offset, expand paths and group rows ([#77](https://github.com/ashtonian/quarry/issues/77)) ([c1f12c9](https://github.com/ashtonian/quarry/commit/c1f12c9cc7108aa1fcc0fac44ddb33a0142c4414)), refs [#3](https://github.com/ashtonian/quarry/issues/3) [#4](https://github.com/ashtonian/quarry/issues/4) [#5](https://github.com/ashtonian/quarry/issues/5)
* describe application types as components, and check documents before a write is sent ([#72](https://github.com/ashtonian/quarry/issues/72)) ([0ceff71](https://github.com/ashtonian/quarry/commit/0ceff712bdad52f99fd578263c7b47bad08fe098)), refs [#14](https://github.com/ashtonian/quarry/issues/14)


### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))


### Miscellaneous Chores

* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.39.0...client/quarryclient/v0.40.0) (2026-12-24)


### Miscellaneous Chores

* **client/quarryclient:** Synchronize quarry versions

## [0.39.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.38.0...client/quarryclient/v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* Client's Schema and Do move to the Collection it holds: c.Collection().Schema(ctx) and c.Collection().Do(ctx, method, key, call, out).
* Cond[T]'s IsZero and Err, Order[T]'s and Sort[T]'s String, and ListParams[T]'s Values and Body move to the types of no row type: client.Filter(cond).IsZero() and .Err(), client.Ordering(order).String(), params.Untyped().Values() and params.Untyped().Body().
* Resource[T]'s methods that name no row type move to Table, which Resource.Table returns: a call of res.ParseList(q) becomes one of res.Table().ParseList(q). The methods are Accepts, Count, Exists, Facets, Key, KeyTexts, MergePatchMap, Operations, every Parse method, FilterSchema, PatchSchema, ServerPatchSchema, SortSchema, SearchSchema, PrimaryKeyColumns, Provider, ServerCreateMap, ServerReplaceMap, ServerMergePatchMap, ValidateOperations, ValidateServerOperations and the role columns (TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName). Resource.Table returns the *Table where it returned the table's name, which is Table.Name. quarryplan.Resource is removed: List, Count, Facets, Get, Exists, Create, Update, UpdateBatch, Restore, Delete, IncludeQueries, Columns, ColumnNames, ColumnSQLType and ListQuery take the resource's Table.

### Code Refactoring

* build conditions, queries, clients and field handles on cores of no row type ([#68](https://github.com/ashtonian/quarry/issues/68)) ([245b2bc](https://github.com/ashtonian/quarry/commit/245b2bcbaec030f74ea6b8a359bdaacc0333c155)), refs [#13](https://github.com/ashtonian/quarry/issues/13)
* thin the generic layer so each row type compiles little ([#62](https://github.com/ashtonian/quarry/issues/62)) ([469781e](https://github.com/ashtonian/quarry/commit/469781ec3c3eb09e455982c96372c08ac11eb4d7))

## [0.38.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.37.0...client/quarryclient/v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** quarryhttp.WithErrorHandler takes a function that returns bool: true once it wrote the response, false for an error that is not its own, which the binding then answers. A binding with no error handler answers a coded failure where it answered a 500 with no body, and a request whose context was cancelled is answered 499 E2126. The reporter receives every failure the binding answers. The catalog gains E2125 to E2130, and exchange.ResponseHeader gains RetryAfter.

### Features

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951))

## [0.37.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.36.0...client/quarryclient/v0.37.0) (2026-12-23)


### Miscellaneous Chores

* **client/quarryclient:** Synchronize quarry versions

## [0.36.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.35.0...client/quarryclient/v0.36.0) (2026-12-21)


### Miscellaneous Chores

* **client/quarryclient:** Synchronize quarry versions

## [0.35.0](https://github.com/ashtonian/quarry/compare/client/quarryclient/v0.34.0...client/quarryclient/v0.35.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* SchemaRegistry, EncodedSchema, NewSchemaRegistry, RegisterResource, RegisterResources, RegisterResourceViews and ErrRegistered leave the root for exchange, and RegisterResourceViews takes an exchange.ViewFunc[T]; exchange.SchemaRoutes and quarryopenapi.Build take an *exchange.SchemaRegistry. Resource.AppendState, ColumnValue, IsViewOf, ListBodyLimit, WriteBodyLimit, WritableRelations and CheckIncludeKeys, and StateOption and OmitServerFields, are removed: rowtag.Digest names a row's state, exchange.Routes states each route's body limit (Route.BodyLimit), and IncludeKeys refuses a relation it cannot read.

### Code Refactoring

* move the schema registry to exchange and drop exchange-only methods ([#30](https://github.com/ashtonian/quarry/issues/30)) ([1013cb3](https://github.com/ashtonian/quarry/commit/1013cb3bcabf93196cc700ea59670efbe842c692))

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...client/quarryclient/v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.32.0...quarry/client/quarryclient/v0.33.0) (2026-12-18)


### Miscellaneous Chores

* **quarry/client/quarryclient:** Synchronize quarry versions

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.31.0...quarry/client/quarryclient/v0.32.0) (2026-12-17)


### Miscellaneous Chores

* **quarry/client/quarryclient:** Synchronize quarry versions

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.30.0...quarry/client/quarryclient/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** a number an any receives in an answer quarry/client or quarryclient decodes is a json.Number, not a float64: in a row's map[string]any, []any or any, in a Nullable's value, in an Error's Details and in what quarryclient's Do decodes. Assert v.(json.Number) and call Float64 or Int64 where v.(float64) was asserted, add a json.Number case to a type switch, or declare the member in a struct field of its type. A struct that embeds Page, CreateAnswer, PatchAnswer, DeleteAnswer or Error now decodes as that answer alone, as it already encoded for all but Error, and the members it declares beside the answer are left unset with no error: hold the answer in a named field, or decode the body into the answer and then into a struct of the other members.

### Features

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608)

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.29.0...quarry/client/quarryclient/v0.30.0) (2026-12-16)


### Miscellaneous Chores

* **quarry/client/quarryclient:** Synchronize quarry versions

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.28.0...quarry/client/quarryclient/v0.29.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** Query.Count returns RowCount (N, AtLeast) instead of int64, so a count the resource's bound stopped at is told apart from an exact one. quarry.ListSchemaResponse and client.ListSchema gain Totals []Total and are no longer comparable with ==.

### Features

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.27.0...quarry/client/quarryclient/v0.28.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** github.com/ashtonian/pkg/quarry/quarrymem gets no release past its deprecated one. Use quarrysql with the default :memory: DSN, or a WAL database file where reads must run beside a write.

### Features

* **quarry:** remove the quarrymem provider ([#576](https://github.com/ashtonian/pkg/issues/576)) ([68c95a1](https://github.com/ashtonian/pkg/commit/68c95a194366d98d3d51bfbcfc0ab651f7fa1514))

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.26.1...quarry/client/quarryclient/v0.27.0) (2026-12-14)


### Miscellaneous Chores

* **quarry/client/quarryclient:** Synchronize quarry versions

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.26.0...quarry/client/quarryclient/v0.26.1) (2026-12-14)


### Miscellaneous Chores

* **quarry/client/quarryclient:** Synchronize quarry versions

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.25.0...quarry/client/quarryclient/v0.26.0) (2026-12-13)


### Features

* **quarry:** nine gaps a resource layer found running on quarry ([#546](https://github.com/ashtonian/pkg/issues/546)–[#554](https://github.com/ashtonian/pkg/issues/554)) ([#561](https://github.com/ashtonian/pkg/issues/561)) ([6a37d5c](https://github.com/ashtonian/pkg/commit/6a37d5ce949235040d6e9ee4b196c1fb4444fea3)), refs [#550](https://github.com/ashtonian/pkg/issues/550)

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.24.1...quarry/client/quarryclient/v0.25.0) (2026-12-04)


### Features

* **quarry:** upsert, a create that merges or skips the rows that conflict ([#543](https://github.com/ashtonian/pkg/issues/543)) ([d9e003e](https://github.com/ashtonian/pkg/commit/d9e003ec9220f6e2cdcce29b6276e875b0e26c52)), refs [#501](https://github.com/ashtonian/pkg/issues/501)

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.24.0...quarry/client/quarryclient/v0.24.1) (2026-12-03)


### Bug Fixes

* **quarry:** relation writes, set binding, statement names and client name lists ([#538](https://github.com/ashtonian/pkg/issues/538)) ([29ab68c](https://github.com/ashtonian/pkg/commit/29ab68c422896400625a4b92bffb6fd2350da126)), refs [#490](https://github.com/ashtonian/pkg/issues/490)

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/client/quarryclient/v0.23.0...quarry/client/quarryclient/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** include_total takes exact or estimated, in a query string and a list body alike; true, or a JSON boolean, is E2067. filter.ListWithCount(bool) is filter.ListWithTotal(filter.Total); quarry.ListInput.IncludeTotal and client.ListParams.IncludeTotal are a total, and ListRequest.IncludeTotal() is Total(). The TypeScript SDK's includeTotal is "exact" or "estimated". filter.Dialect gains EstimateRows, which a Dialect implemented outside quarry adds.
* **quarry:** quarryclient.Client and NewClient take a third type parameter, the create body: Client[T, C, P], NewClient[T, C, P].
* **quarry:** quarryhttp keeps only the binding (New, Mount, Read, Send, WithCodec, WithErrorHandler, WithReporter); its parsers, writers, item helpers, schema handlers and Status are removed. WithErrorHandler takes the ResponseWriter and answers the error the route returned, and WithReporter observes what the binding could not write. A list's POST body moves to {collection}/query, facets to a list with page_size=0, and PatchFailure is client.Failure, whose missing-key code is E2101.
* **quarry:** UpdateBatch and BuildUpdateBatch no longer take UpdateBatchLimits, which is removed: the resource's WriteLimits and a call's WithLimits bound them, through Limits. An update by keys or by a filter is now bounded too, to 500 rows unless the limits say otherwise, and fails with ErrTooManyRows past it. UpdateOption is an interface, and Stamp, StampSQL and WithLimits return WriteOption. A Stamp of another column no longer replaces an earlier one: each column is stamped. The immutable struct tag key is retired, and schema generation refuses it; the schema document's version is 2, with each field's immutable member replaced by writable (quarry.SchemaVersion, client.SchemaVersion and the SDK's SCHEMA_VERSION are 2, client.FilterFieldSchema.Immutable and the SDK's FilterFieldSchema.immutable are removed, and client.PatchPathSchema embeds client.ValueSchema). Define refuses quarry:"patch", "create" or "server" on the key, tenant, soft-delete and lifecycle columns, so a request no longer soft-deletes a row by patching its deleted column, and refuses a Stamp of the soft-delete column. The server patch schema admits quarry:"create" fields.

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c))

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/client/resource/v0.2.1...quarry/client/quarryclient/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9))

## [0.2.1](https://github.com/ashtonian/pkg/compare/parse/client/resource/v0.2.0...parse/client/resource/v0.2.1) (2026-12-02)


### Bug Fixes

* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)

## [0.2.0](https://github.com/ashtonian/pkg/compare/parse/client/resource/v0.1.0...parse/client/resource/v0.2.0) (2026-11-29)


### Features

* **parse:** a capability matrix, resource client expansions and checked release commits ([#475](https://github.com/ashtonian/pkg/issues/475)) ([722181a](https://github.com/ashtonian/pkg/commit/722181a10c7ca5fbdee25b25d70c51b3d09685ee))

## 0.1.0 (2026-11-28)


### Features

* **parse:** a Go resource client, per-request schema views and capability-typed TypeScript builders ([#474](https://github.com/ashtonian/pkg/issues/474)) ([6e9594a](https://github.com/ashtonian/pkg/commit/6e9594a6c96f272f448d262d39019f052574e757)), refs [#388](https://github.com/ashtonian/pkg/issues/388) [#378](https://github.com/ashtonian/pkg/issues/378)
