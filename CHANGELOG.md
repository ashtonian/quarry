# Changelog

## [0.44.0](https://github.com/ashtonian/quarry/compare/v0.43.0...v0.44.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* on PostgreSQL and CockroachDB, a write in a caller's transaction that fails in Go once the database has run it now leaves that transaction aborted, where it was left usable. That is a stored value a field cannot hold, or a type's decoder or an observer that panics. Nothing the transaction wrote is kept: roll it back. A write the database refuses, and one that reaches no row, still leave it usable.
* **quarrysql:** NewDriver takes the place of RegisterOn. A caller that used RegisterOn ignores the first result. Open and Choice take an OpenOption, which an Option is, so only a []Option spread into them has to become a []OpenOption.
* **quarrysql:** Open refuses a DSN that sets one of these, such as _journal_mode or _pragma=synchronous(1). Use the Config setting of the same name. journal_mode takes no "off", which keeps nothing to undo a refused write with. NewConnector and a database given to New still take them in the DSN.
* on PostgreSQL and CockroachDB a write whose returned row cannot be read, or whose connection is lost while its last statement runs, fails with quarry.ErrCommitUnknown and may have been applied. A panic while such a row is read no longer rolls the write back.
* NewSQLBuilder, BuildFacetQuery, BuildIncludeQuery, BuildExpandQuery and VisibleRelated return an error for a RelationScope with Related policies and a zero Now. Set Now to the request's instant.
* quarrypgx.Open, quarrycrdb.Open and each package's Choice take OpenOption, which every Option is, so a []Option no longer passes as their variadic argument. They refuse a DSN that carries connect_timeout, default_query_exec_mode, statement_cache_capacity or description_cache_capacity, and a connect_timeout from PGCONNECT_TIMEOUT or a service file: use the setting of the same name.
* **quarrysql:** quarrysql.Open refuses a DSN that carries _foreign_keys, _fk, _query_only, or a _pragma of busy_timeout, foreign_keys or query_only in either form, a _pragma value with a ; in it, and cache=shared with max_open_conns above 1 on a name that is not a file: URI. Use the busy_timeout, no_foreign_keys and reader_max_open_conns settings, one _pragma for each PRAGMA, and file::memory:?cache=shared.
* core.SQLDate is removed. Drop a ColumnType that declares it; a rowtype.Date's column needs none. quarryplan.ColumnSQLType reports no type for such a column.
* client.ListSchema.DeletedRows is a bool. In the TypeScript SDK, ListSchema.deleted_rows, ListSchema.totals and WriteSchema.max_pairs are required.
* a cursor minted by an earlier release is E2082 "unsupported cursor version". The client starts again from the first page.
* Table.ParseListPost is removed. Call Table.ParseListRequest, which takes the same arguments and answers the same.
* the tag keys immutable, group and order are no longer refused on a row's field.
* quarryplan.UpdateBatchChunk has no Owner. The writes are UpdateBatchPlan.Owners, each with the keys it writes, and go after every chunk's Current.
* **patch:** patch.BuildPatchSQL and ComposedPatch.SQL are replaced by patch.ComposePatch followed by patchsql.Render, in the new package github.com/ashtonian/quarry/patch/patchsql. WithStartParam, WithTable, WithChangePredicate, ColumnAssignment, RelationOwner, RenderRelationOp, RenderRelationPairs and RenderPreconditions move there under the same names. PatchSQLResult is patchsql.Result, without RelationOps and Preconditions, which are methods of the composed update, and without Empty, which is an empty SetClause and no RelationOps. RenderRelationOpOptions is patchsql.RelationOptions, RenderedRelationStatement is patchsql.RelationStatement, and PatchSQLOption is patch.ComposeOption or patchsql.Option.
* under a patch policy that forbids or constrains a member a document's type always writes, a merge that would write that document or object whole is refused for the row with E2084 or E2085, and for every row of an update batch with E2070: update those rows one at a time. ApplyValidatedPatch refuses an array index spelled with a sign or a leading zero with E2077.
* on PostgreSQL and CockroachDB a write of a timestamp that its column would round past the year 9999, or of a time of day that its column would round to 24:00:00, fails with E2138 (422). The timestamp was stored before, and every later answer that held its row was a 500.
* **core:** declaring a resource fails for a tag that had no effect. Remove the tag, or move it to the field that reads it. This covers the members of stored documents and hidden, embedded and unexported fields, `filter_ops` without `filter`, `patch_ops` without a write capability, `relation_name` without `relation`, and `geo_*` without `geo`. Name a key that another library reads with core.WithForeignTagKeys. A struct used both as a row and as the type of a document in another row is refused there for its row tags: give the document a type of its own, or tag the field that holds it `quarry:"-"`.
* **patch:** an array_append, an add or a replace at an array's index, and a copy or a move below a field are refused with E2077 for a value the destination's enum, bounds or required tags refuse. A refused member of an appended element is at /steps/-/name, which was /steps/name, and a refused copy or move reads "invalid value for path", as an add's refusal does. A move to a location below its source is refused with E2075.
* a field a patch writes whose type holds, in a map by value, a type that writes its JSON through a method of its pointer (map[string]big.Int) fails New. Hold a pointer, or declare the method on the value. A document's missing member of a type that cannot read what such a method writes for its zero value is E2077, as it is for a method of the value.
* a patch, create or filter given a Go value with text that is not valid UTF-8 inside a document, and quarry.Merge given any, is an error where that text was stored or compared as U+FFFD.

### Features

* configure pgx's pools, execution mode and connections through Open ([#264](https://github.com/ashtonian/quarry/issues/264)) ([4320644](https://github.com/ashtonian/quarry/commit/4320644062064a42c386cdaee01517bee67aad33))
* let a codec write values in its encoding's own form ([#225](https://github.com/ashtonian/quarry/issues/225)) ([f97e050](https://github.com/ashtonian/quarry/commit/f97e050bad879dd6c458cccaaa516a8d0fba00f1)), refs [#184](https://github.com/ashtonian/quarry/issues/184) [#173](https://github.com/ashtonian/quarry/issues/173)
* **patch:** render a patch's SQL in a package of its own ([#227](https://github.com/ashtonian/quarry/issues/227)) ([43899a9](https://github.com/ashtonian/quarry/commit/43899a999d3a69f8ba41a2e30c245c0d2c0f05c4)), refs [#166](https://github.com/ashtonian/quarry/issues/166)
* **patchsql:** read a relation's owners from a query ([#289](https://github.com/ashtonian/quarry/issues/289)) ([ef6e1ac](https://github.com/ashtonian/quarry/commit/ef6e1ac20dfe09ae3bc9a017d6b324e6bbba625b)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* **patchsql:** replace the pairs of owners that each have their own ([#290](https://github.com/ashtonian/quarry/issues/290)) ([ccb67c1](https://github.com/ashtonian/quarry/commit/ccb67c18aa1496dfae9ed503976341c93db76a64)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* **quarrybind:** generate random UUIDv4 keys, for CockroachDB ([#274](https://github.com/ashtonian/quarry/issues/274)) ([be709fa](https://github.com/ashtonian/quarry/commit/be709fae560b03901dd3d695bd73731a5024445b))
* **quarrysql:** open a database on a driver of the application's own ([#285](https://github.com/ashtonian/quarry/issues/285)) ([85961d1](https://github.com/ashtonian/quarry/commit/85961d14977a88d83dabe4a1ef3cf13baed064d2))
* **quarrysql:** set the journal mode, synchronous and the caches through Open ([#283](https://github.com/ashtonian/quarry/issues/283)) ([9f5ff98](https://github.com/ashtonian/quarry/commit/9f5ff98b4337e89e52d5a3a9eec86d906d6ca4d5))
* read UUIDs, dates, times, intervals, addresses and decimals from their binary values ([#277](https://github.com/ashtonian/quarry/issues/277)) ([f2e0c3c](https://github.com/ashtonian/quarry/commit/f2e0c3c08fdc40437bf9286327d0c949e130db73)), refs [#238](https://github.com/ashtonian/quarry/issues/238)
* remove what only an earlier release, server or cursor needs ([#262](https://github.com/ashtonian/quarry/issues/262)) ([9378799](https://github.com/ashtonian/quarry/commit/9378799954ee5fe0aa20450fb897ee0abd3e0729)), refs [#235](https://github.com/ashtonian/quarry/issues/235)


### Bug Fixes

* answer geo filters over bad points, and leave NULL keys out of facets and includes ([#212](https://github.com/ashtonian/quarry/issues/212)) ([47a96b0](https://github.com/ashtonian/quarry/commit/47a96b03f02851a58c6e4cae07c9936f2c18944a)), refs [#206](https://github.com/ashtonian/quarry/issues/206) [#199](https://github.com/ashtonian/quarry/issues/199) [#207](https://github.com/ashtonian/quarry/issues/207)
* answer numbers past a column's range alike, and refuse text that is not UTF-8 in Go values ([#195](https://github.com/ashtonian/quarry/issues/195)) ([9ade55d](https://github.com/ashtonian/quarry/commit/9ade55d6c1ae67893fed1484075e7666461334be)), refs [#191](https://github.com/ashtonian/quarry/issues/191) [#190](https://github.com/ashtonian/quarry/issues/190)
* bound what a write costs to read, and hold every path it writes to the patch policy ([236e1c1](https://github.com/ashtonian/quarry/commit/236e1c18818777a8893dc7cff21c4a6a8849081f))
* **core:** refuse a tag that is not read where it is written ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#208](https://github.com/ashtonian/quarry/issues/208)
* include the relations of an owner whose key has a collation on CockroachDB ([#288](https://github.com/ashtonian/quarry/issues/288)) ([abd9bb7](https://github.com/ashtonian/quarry/commit/abd9bb73529aaeeca586527114060094a10a6207)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* **patch:** hold a value appended, written at an index or copied to its tags ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#211](https://github.com/ashtonian/quarry/issues/211)
* **patchsql:** render the columns of rows that also change a relation ([#291](https://github.com/ashtonian/quarry/issues/291)) ([09d4df5](https://github.com/ashtonian/quarry/commit/09d4df567d7401eeb7513cb97c0f17f11ea6b60b)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* **quarrycrdb:** refuse a number past a REAL instead of storing an infinity ([#196](https://github.com/ashtonian/quarry/issues/196)) ([2b68971](https://github.com/ashtonian/quarry/commit/2b68971d841bbe03cf696d37fbba23d197e622f5))
* **quarrysql:** hold what Open sets against every spelling in the DSN ([#254](https://github.com/ashtonian/quarry/issues/254)) ([0b846a6](https://github.com/ashtonian/quarry/commit/0b846a6724ee4c2736abe7a4fcb781259c51b3d4))
* refuse nil values where they are given, and bound what the key validator pools ([#273](https://github.com/ashtonian/quarry/issues/273)) ([5fb8d17](https://github.com/ashtonian/quarry/commit/5fb8d1778e4906734113df0268bd50d02f39340e))
* refuse related policies without an instant, and a negative patch offset ([#281](https://github.com/ashtonian/quarry/issues/281)) ([32304d3](https://github.com/ashtonian/quarry/commit/32304d338f27f6c12e5a9bb6c514825f2c270f78)), refs [#267](https://github.com/ashtonian/quarry/issues/267)
* refuse writes no answer can carry, and tags quarry does not read ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#198](https://github.com/ashtonian/quarry/issues/198) [#200](https://github.com/ashtonian/quarry/issues/200) [#210](https://github.com/ashtonian/quarry/issues/210)
* resolve upserts on conflicting NULLs, and answer values past PostgreSQL's size limits ([#214](https://github.com/ashtonian/quarry/issues/214)) ([9c330a0](https://github.com/ashtonian/quarry/commit/9c330a0ecc8aa1b1fb839c27d6a2e59760b31f15)), refs [#202](https://github.com/ashtonian/quarry/issues/202) [#203](https://github.com/ashtonian/quarry/issues/203) [#204](https://github.com/ashtonian/quarry/issues/204)
* write a value by the method of its pointer wherever it is encoded ([#216](https://github.com/ashtonian/quarry/issues/216)) ([45bdcba](https://github.com/ashtonian/quarry/commit/45bdcba493d530cbbcb59d98011ef0a28557933a)), refs [#209](https://github.com/ashtonian/quarry/issues/209)


### Performance Improvements

* a first pass over every package for the easy allocation and CPU savings ([#228](https://github.com/ashtonian/quarry/issues/228)) ([3368412](https://github.com/ashtonian/quarry/commit/336841203144820d9f063aece1bc595a24361919))
* find SQLite's rows and pairs by the keys a statement names ([#218](https://github.com/ashtonian/quarry/issues/218)) ([4cea84f](https://github.com/ashtonian/quarry/commit/4cea84fd3bcf5fe980c2edebbd9fe9731332b587)), refs [#215](https://github.com/ashtonian/quarry/issues/215) [#217](https://github.com/ashtonian/quarry/issues/217)
* join an include's rows once a page on CockroachDB, not once an owner ([#286](https://github.com/ashtonian/quarry/issues/286)) ([d1aa301](https://github.com/ashtonian/quarry/commit/d1aa301987156514b093ec5cd9b5632c5f84a0f0)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* **patch:** parse and compose a create by its members' names ([#272](https://github.com/ashtonian/quarry/issues/272)) ([e3a0c73](https://github.com/ashtonian/quarry/commit/e3a0c735cc227382dc3799c7f60dedcb94b0a5b9)), refs [#253](https://github.com/ashtonian/quarry/issues/253)
* **patch:** write a typed document by its type's rules ([#280](https://github.com/ashtonian/quarry/issues/280)) ([dba0e5f](https://github.com/ashtonian/quarry/commit/dba0e5f4226adf695adb3ac1a60874957a144a69)), refs [#230](https://github.com/ashtonian/quarry/issues/230)
* read a page and its relations in one round trip ([#287](https://github.com/ashtonian/quarry/issues/287)) ([e34a6ac](https://github.com/ashtonian/quarry/commit/e34a6ac341921dc347b014c18e8d7f409f8f7126)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* read a page past a cursor by the ranges of its index ([#275](https://github.com/ashtonian/quarry/issues/275)) ([adabfd9](https://github.com/ashtonian/quarry/commit/adabfd9c84c36db6d184e37f10f40a2b950475cd)), refs [#236](https://github.com/ashtonian/quarry/issues/236)
* read documents in place, and change many rows' memberships at once ([#213](https://github.com/ashtonian/quarry/issues/213)) ([83fd45e](https://github.com/ashtonian/quarry/commit/83fd45e7f5a5dbbc800d6d1d55d3a952df3932d8)), refs [#201](https://github.com/ashtonian/quarry/issues/201) [#205](https://github.com/ashtonian/quarry/issues/205) [#189](https://github.com/ashtonian/quarry/issues/189)
* send a batch's dates, times and intervals in binary on PostgreSQL ([#252](https://github.com/ashtonian/quarry/issues/252)) ([108edf0](https://github.com/ashtonian/quarry/commit/108edf0c1f3640292fb3329ea5c9bd22bb83a81d)), refs [#232](https://github.com/ashtonian/quarry/issues/232)
* send a write's COMMIT with its last statement on PostgreSQL and CockroachDB ([#263](https://github.com/ashtonian/quarry/issues/263)) ([23b39a3](https://github.com/ashtonian/quarry/commit/23b39a38e8481013ce78e2ed458782b11496d6d9)), refs [#233](https://github.com/ashtonian/quarry/issues/233)
* send a write's statements in one round trip ([#292](https://github.com/ashtonian/quarry/issues/292)) ([42a5bbe](https://github.com/ashtonian/quarry/commit/42a5bbe79ae0b564469c8d04c314ac32d101bd55)), refs [#237](https://github.com/ashtonian/quarry/issues/237)
* write a decoded JSON document without reflection ([#256](https://github.com/ashtonian/quarry/issues/256)) ([41d9fe5](https://github.com/ashtonian/quarry/commit/41d9fe5a835d3b6ab41dbdc5553b7e28b6695793)), refs [#229](https://github.com/ashtonian/quarry/issues/229)
* write batches from typed values, and read by a column's own type ([#234](https://github.com/ashtonian/quarry/issues/234)) ([54d0d09](https://github.com/ashtonian/quarry/commit/54d0d09300f5f1988a3c28e4fad2cdbbe4f0033a)), refs [#231](https://github.com/ashtonian/quarry/issues/231) [#232](https://github.com/ashtonian/quarry/issues/232)

## [0.43.0](https://github.com/ashtonian/quarry/compare/v0.42.0...v0.43.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* the fields PoolSettings, Reader and ProviderConfig of quarrypgx.Config and quarrycrdb.Config are of quarryconfig's types.
* ConstraintError.Member is now Members, a list, since a value out of range may be one of several members'.
* the function `exchange.Conditional` runs takes the transaction between its context and its resource, `func(ctx context.Context, tx *quarry.Tx, in *quarry.Resource[T]) (R, error)`, runs in a transaction whether or not the request carries a precondition, and is not called for a request whose `Prefer: handling=strict` a write cannot honour.
* the server example's 401 is E2139 with quarry's message in place of E4010 with its own, and a code of quarry's catalog can now be 401 or 403.
* client.ErrorResponse takes the answer's Header and when it was Received in place of ContentType. A list URL past 8,000 bytes is sent as a body unless the limit is set: a negative max_url_length in Go and an Infinity maxURLLength in the SDK keep it a GET. ResponseError.url holds no query.
* RequireAll returns the new TargetOption instead of a DeleteOption. A call that passes RequireAll() to Delete compiles unchanged; code that stores its result as a DeleteOption keeps compiling, and a function value of type func() DeleteOption does not.
* a resource with no TotalsUpTo counts at most 10,000 rows for a total a request asks for, and one with no MaxAggregatedRows refuses facets and groups over more than 100,000 matched rows with E2061. Declare TotalsUnbounded, or a larger TotalsUpTo or MaxAggregatedRows, to read more.
* ParsedPatch.Operations and ParsedPatch.AffectedPaths are methods that return copies. Add the parentheses to read them, and parse another patch to write something else.
* New and Define refuse ParserOptions that carry WithSQLTableName or WithColumnTypes, which had no effect. Name the table in the call and declare each column with quarry.ColumnType.
* the TypeScript client throws InexactNumberError for a response holding a number a JavaScript number would round, where it returned the rounded one. Set exactIntegers to read 64-bit integers as bigints, or declare the server's field json:",string".
* the TypeScript client refuses a redirect to another origin, and in a browser any redirect, with a ResponseError where fetch followed it. Set baseURL to the API's final URL.
* a replace parsed under a patch policy no longer resets a member the policy forbids, and refuses a reset the policy's value constraints or validators refuse. Table.ServerReplaceMap takes PatchOptions, so its function type changed; calls compile unchanged.

### Features

* bound what totals, facets and groups read, free the server's own reads of client limits, and give a scope's predicate to your own SQL ([#187](https://github.com/ashtonian/quarry/issues/187)) ([8549e3c](https://github.com/ashtonian/quarry/commit/8549e3c4d335f09200f4c753a00cf03f7e253c39)), refs [#179](https://github.com/ashtonian/quarry/issues/179) [#160](https://github.com/ashtonian/quarry/issues/160) [#159](https://github.com/ashtonian/quarry/issues/159) [#182](https://github.com/ashtonian/quarry/issues/182) [#169](https://github.com/ashtonian/quarry/issues/169)
* commit an application's own rows with a route's write, tell a scope function its operation, and compile a row's statements once ([#188](https://github.com/ashtonian/quarry/issues/188)) ([da3dda2](https://github.com/ashtonian/quarry/commit/da3dda24acd566ccbfd43c660f7a4a7f6bd0005c)), refs [#183](https://github.com/ashtonian/quarry/issues/183) [#181](https://github.com/ashtonian/quarry/issues/181) [#157](https://github.com/ashtonian/quarry/issues/157)
* hold a write to what was read, write large targets in groups, and take a server's writes from Go values ([#186](https://github.com/ashtonian/quarry/issues/186)) ([b88b5f3](https://github.com/ashtonian/quarry/commit/b88b5f3990d0bfadd3827c9087871d836e40774d)), refs [#168](https://github.com/ashtonian/quarry/issues/168) [#180](https://github.com/ashtonian/quarry/issues/180) [#178](https://github.com/ashtonian/quarry/issues/178) [#177](https://github.com/ashtonian/quarry/issues/177) [#158](https://github.com/ashtonian/quarry/issues/158)
* keep numbers exact in the TypeScript SDK, allocate less per document and write, and check generated catalogs ([#185](https://github.com/ashtonian/quarry/issues/185)) ([9ec04a2](https://github.com/ashtonian/quarry/commit/9ec04a28654e1ea5d3ad1d2d1caa2590bb444207)), refs [#170](https://github.com/ashtonian/quarry/issues/170) [#183](https://github.com/ashtonian/quarry/issues/183) [#163](https://github.com/ashtonian/quarry/issues/163)
* name what a refused write is about, set the server's timeouts, and ship observers for slog, Prometheus and OpenTelemetry ([#192](https://github.com/ashtonian/quarry/issues/192)) ([519ff32](https://github.com/ashtonian/quarry/commit/519ff329b81ef1848f126d89cb674202430e16cb)), refs [#167](https://github.com/ashtonian/quarry/issues/167) [#162](https://github.com/ashtonian/quarry/issues/162) [#165](https://github.com/ashtonian/quarry/issues/165) [#175](https://github.com/ashtonian/quarry/issues/175) [#176](https://github.com/ashtonian/quarry/issues/176)
* read a page under another field mask ([#194](https://github.com/ashtonian/quarry/issues/194)) ([b97fcf3](https://github.com/ashtonian/quarry/commit/b97fcf327bbb0f20c384b34ebbe47be29b98165c)), refs [#193](https://github.com/ashtonian/quarry/issues/193)


### Bug Fixes

* bound request costs, hold replaces to policy, and keep client requests at their origin ([#155](https://github.com/ashtonian/quarry/issues/155)) ([5e490ae](https://github.com/ashtonian/quarry/commit/5e490ae973674db2c779fb46c92975fd75fc8de2))
* **clients:** preserve list requests through validation and redirects ([#153](https://github.com/ashtonian/quarry/issues/153)) ([7248d8f](https://github.com/ashtonian/quarry/commit/7248d8fbe484d2c3058049b751bb94d3d38848b2)), refs [#136](https://github.com/ashtonian/quarry/issues/136) [#138](https://github.com/ashtonian/quarry/issues/138) [#141](https://github.com/ashtonian/quarry/issues/141)
* **examples:** preserve device history across audit pruning and page the reports ([#154](https://github.com/ashtonian/quarry/issues/154)) ([3d8125d](https://github.com/ashtonian/quarry/commit/3d8125dc42fa35c93c00da6e999388b1b8b60d9d)), refs [#144](https://github.com/ashtonian/quarry/issues/144)
* **filter:** filter a lookup's table that is named with its schema ([#133](https://github.com/ashtonian/quarry/issues/133)) ([c639e44](https://github.com/ashtonian/quarry/commit/c639e44ebbd40000ac1ad72bebfece3ac6649585)), refs [#132](https://github.com/ashtonian/quarry/issues/132)
* **providers:** check the reader that serves queries and preserve its ownership ([#148](https://github.com/ashtonian/quarry/issues/148)) ([6c75469](https://github.com/ashtonian/quarry/commit/6c75469783fd2b1b1ce8bc1e28ae8a65ff7a5d7e)), refs [#139](https://github.com/ashtonian/quarry/issues/139)
* **quarryclient:** validate single creates and explicit conflict options before sending ([#149](https://github.com/ashtonian/quarry/issues/149)) ([613cf2c](https://github.com/ashtonian/quarry/commit/613cf2c40c2ce309c0cc0433f7393a2fa08c9405)), refs [#140](https://github.com/ashtonian/quarry/issues/140)
* **quarrycrdb:** let an index serve the order of a VARCHAR column ([#135](https://github.com/ashtonian/quarry/issues/135)) ([98eba97](https://github.com/ashtonian/quarry/commit/98eba971baebdd7105d52da448b485ff8eb97baf)), refs [#134](https://github.com/ashtonian/quarry/issues/134)
* **quarrygen:** stage all catalogs before replacing any destination ([#150](https://github.com/ashtonian/quarry/issues/150)) ([8ddc243](https://github.com/ashtonian/quarry/commit/8ddc2439a082a143647eeee0022e9f21005c61b1)), refs [#143](https://github.com/ashtonian/quarry/issues/143)
* **quarryopenapi:** require valid batch results and upsert indexes ([#151](https://github.com/ashtonian/quarry/issues/151)) ([3b26e43](https://github.com/ashtonian/quarry/commit/3b26e43206c15ae488523015bb4734a5b256a88c)), refs [#142](https://github.com/ashtonian/quarry/issues/142)

## [0.42.0](https://github.com/ashtonian/quarry/compare/v0.41.0...v0.42.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **exchange:** two refusals change their code and status, on every route that reads a body and in the Parse methods behind them. A create, replace or patch over MaxInputSize, or a list body over MaxListBodySize, is 413 E2136, which was 422 E2063. A body that is not JSON, names a member twice, holds invalid UTF-8 or data after the document, is empty, or that its codec does not decode is 400 E2137, which was 422 E2086. patch.Codes lists E2136 and E2137, and no longer E2063.
* **exchange:** a create, replace, patch, delete or restore with an If-None-Match that is neither * nor a list of entity-tags is 422 E2067 and writes nothing.
* **exchange:** a batch patch's or delete's failed entries carry their text in message instead of error. In Go, client.Failure.Error is client.Failure.Message; in TypeScript, BatchItemError.error is BatchItemError.message.
* **exchange:** on routes built with exchange.RequirePreconditions, PATCH and DELETE of a collection by id[] and a POST with resolution=merge answer 428 E2095 without If-Match. Send If-Match: * to write the rows whatever their state, or write each row on its item route with its ETag.
* quarryfield.FilterOps() and quarryfield.PatchOps() with no argument fail Define. Leave the option out for the type's defaults.
* a repeated flat parameter and a member of an _in or _nin list keep the space around their values. name_in=a,%20b looks for b after a space, and count_in=1,%202 is E2073. Send the values without the space.
* quarry targets PostgreSQL 19 alone. PostgreSQL 17 and 18 are no longer tested or documented, and 14 to 16 cannot open the provider, which compiles string order under pg_c_utf8 alone. Removed with the "C" collation: quarrypgx.Collation, quarrypgx.Config.Collation and its collation setting, filtersql.PostgresCollation, filtersql.CollationPgCUTF8, filtersql.CollationC, filtersql.PostgresConfig.Collation and the example server's db.postgres.collation, QUARRY_SERVER_DB_POSTGRES_COLLATION in its environment. An index that orders a sorted text column under "C" for quarry is declared under pg_c_utf8 instead.

### Features

* **exchange:** hold writes, entity-tags and refusals to the HTTP contract ([#114](https://github.com/ashtonian/quarry/issues/114)) ([a2165a3](https://github.com/ashtonian/quarry/commit/a2165a3785832009f5a440245909c857c6d0366d)), refs [#97](https://github.com/ashtonian/quarry/issues/97) [#98](https://github.com/ashtonian/quarry/issues/98) [#102](https://github.com/ashtonian/quarry/issues/102) [#99](https://github.com/ashtonian/quarry/issues/99) [#94](https://github.com/ashtonian/quarry/issues/94)
* **filter:** key memberships and document numbers in policies, and domains over CITEXT on CockroachDB ([#128](https://github.com/ashtonian/quarry/issues/128)) ([bd99930](https://github.com/ashtonian/quarry/commit/bd9993061c7bf70292d50c759695108a0c94edfa)), refs [#121](https://github.com/ashtonian/quarry/issues/121) [#117](https://github.com/ashtonian/quarry/issues/117) [#122](https://github.com/ashtonian/quarry/issues/122)
* **filter:** let fields=* ask for every response field ([#119](https://github.com/ashtonian/quarry/issues/119)) ([c8760db](https://github.com/ashtonian/quarry/commit/c8760db3b4f461f7469874cca04d583ad0759cd7))
* target PostgreSQL 19 alone ([#105](https://github.com/ashtonian/quarry/issues/105)) ([e8f0901](https://github.com/ashtonian/quarry/commit/e8f09012d2e1c4727aac7a0541f469d610cd3f84))


### Bug Fixes

* close the lane's remaining review items in the clients, patches and guides ([#113](https://github.com/ashtonian/quarry/issues/113)) ([ef86b3a](https://github.com/ashtonian/quarry/commit/ef86b3a75f866a46ae4365f5a46b67d86f71bc66)), refs [#103](https://github.com/ashtonian/quarry/issues/103)
* **core:** take a Go number behind a pointer for a quoted field ([#116](https://github.com/ashtonian/quarry/issues/116)) ([16dc87b](https://github.com/ashtonian/quarry/commit/16dc87b3ea08eab517d76d986188613895d723ed)), refs [#115](https://github.com/ashtonian/quarry/issues/115)
* correct defects in the filter, the clients, the generator and patches ([#111](https://github.com/ashtonian/quarry/issues/111)) ([1ca1980](https://github.com/ashtonian/quarry/commit/1ca1980c97ae28a7e6499fdaacb0846db16532fb)), refs [#96](https://github.com/ashtonian/quarry/issues/96) [#110](https://github.com/ashtonian/quarry/issues/110) [#100](https://github.com/ashtonian/quarry/issues/100) [#95](https://github.com/ashtonian/quarry/issues/95) [#92](https://github.com/ashtonian/quarry/issues/92)
* create, upsert and replace a row as its columns compare ([#127](https://github.com/ashtonian/quarry/issues/127)) ([e931a77](https://github.com/ashtonian/quarry/commit/e931a77101d71f6c4d6eb76ee25292510954046a)), refs [#125](https://github.com/ashtonian/quarry/issues/125) [#123](https://github.com/ashtonian/quarry/issues/123) [#126](https://github.com/ashtonian/quarry/issues/126)
* delete the rows a membership selects, and refuse statements in a transaction SQLite has ended ([#112](https://github.com/ashtonian/quarry/issues/112)) ([c806b54](https://github.com/ashtonian/quarry/commit/c806b5467ef50f2a8975dfdf11634fc9c7a25c58)), refs [#90](https://github.com/ashtonian/quarry/issues/90) [#91](https://github.com/ashtonian/quarry/issues/91)
* **filter:** page past a row whose sort values are too long for a cursor ([#124](https://github.com/ashtonian/quarry/issues/124)) ([29b5b5e](https://github.com/ashtonian/quarry/commit/29b5b5e2b906f15d323c77e951ba93ac95d0f48c)), refs [#101](https://github.com/ashtonian/quarry/issues/101)
* pair rows with their keys as the database compares them, and hold the catalog check to what a constraint does ([#118](https://github.com/ashtonian/quarry/issues/118)) ([6eda017](https://github.com/ashtonian/quarry/commit/6eda01788ab451341b22739bdec707bd38e2c7d3)), refs [#109](https://github.com/ashtonian/quarry/issues/109) [#103](https://github.com/ashtonian/quarry/issues/103) [#108](https://github.com/ashtonian/quarry/issues/108) [#107](https://github.com/ashtonian/quarry/issues/107) [#93](https://github.com/ashtonian/quarry/issues/93)

## [0.41.0](https://github.com/ashtonian/quarry/compare/v0.40.0...v0.41.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* exchange.Found, and so quarryopenapi.Handler, answers 400 E2102 to a request that sends Prefer: handling=strict with a preference a read does not apply. It answered 200, 304 or 412, as the request's preconditions decided.
* quarryclient requires github.com/ashtonian/pkg/httpx v0.11.0, so a caller that builds its *http.Client with httpx names each transport by its package: httpx.NewRetryTransport is retry.New, httpx.WithMaxAttempts is retry.WithMaxAttempts, httpx.WithReplaySafe is retry.WithReplaySafe, httpx.NewBearerTokenProvider is auth.NewBearer and httpx.ErrCircuitOpen is breaker.ErrOpen. The release notes of httpx v0.11.0 list every name.
* applying a copy or a move that leaves a typed document's member holding a value its type does not take is refused with one E2077 for each such member, at the member's path, as "invalid value for path '/dims/w': expected an integer, got a string". It was one E2077 in the decoder's words, "setting field dims: json: cannot unmarshal string into Go struct field ApplyDims.w of type int".
* a whole write that names a typed document's members in another case than declared has its refusals in the order of the names declared, where they followed the names sent. A member sent under two names is refused with E2077 at the member's path, "/profile/name", once, where it was refused at the field in the decoder's words; neither value is judged, and the document is held to no constraint. The Go and TypeScript clients refuse such a write at that path before they send it, where they sent it.
* the text of a refusal that names a member left without a value changed for a JSON Patch operation and a merge patch; its path, code and details did not. Each names the member by its pointer below the field's document, "member sku at /by_key/k/1/sku", where a JSON Patch operation gave the pointer below the value it wrote and a merge patch the one below the object it merged into.
* the text of three refusals changed; their codes, paths and details did not. A filter, a sort or a facet that reads inside a field whose column holds the text its type writes, a merge patch's object for such a field and an append to such a list say that the field is stored as that text, where each named the column.
* a create, a replace, an upsert and a JSON Patch add or replace that leave out a fixed-size array of structs held by value inside a typed document, or send null for it or for a list element or map value of that type, are refused with E2077 at each member its elements require (/pair/0/sku), where they were accepted and stored with zero elements; and each element takes its members' defaults, where it was stored with their zero values.
* the Config of quarrysql, quarrypgx, quarrycrdb and quarryclient names its settings in the struct tag config:"..." where it had koanf:"...". Load them with github.com/ashtonian/pkg/config v0.19.0 or later: an earlier release does not read the tag.
* the text of refusal messages changed, their codes, paths and details did not. A value is named by its JSON kind where its Go type was ("expected a string, got a number" for "expected string, got int"), in writes, filters and keys alike. Refusals of a write no longer name the document's Go type, and the refusals of a column whose type writes its own text no longer name the declaration that would let the database read inside it. Match a refusal by its code and path, not by its message.
* a create, a replace, an upsert and a JSON Patch add or replace that give a fixed-size array inside a typed document another number of elements than its type holds are refused with E2077 at the array's path, where they were accepted and stored truncated or zero-filled; and the E2077 of a value a typed document's type does not take names each member on its path as the type declares it (/profile/span), where a whole write that sent the name in another case had it as sent (/profile/Span).
* group_by, aggregate, group_sort and group_limit are list parameters of every resource. A flat query parameter of one of these names is no longer read as a field filter, and QueryParamAccept refuses them.
* **patch:** the E2077 of a value a typed document's type does not take has the value's path (/dims/h) where it had the document's (/dims), its message names no Go type, and one operation is refused for each such value, up to ten, where it was refused for the first alone.
* a typed document's schemas move from inline objects to components, so a client generated from the OpenAPI document gets new type names. Build fails where two types, or a type and a resource, would take one component name, and names both; TypeName gives one of them another.

### Features

* declare fields in code, page by offset, expand paths and group rows ([#77](https://github.com/ashtonian/quarry/issues/77)) ([c1f12c9](https://github.com/ashtonian/quarry/commit/c1f12c9cc7108aa1fcc0fac44ddb33a0142c4414)), refs [#3](https://github.com/ashtonian/quarry/issues/3) [#4](https://github.com/ashtonian/quarry/issues/4) [#5](https://github.com/ashtonian/quarry/issues/5) [#2](https://github.com/ashtonian/quarry/issues/2)
* describe application types as components, and check documents before a write is sent ([#72](https://github.com/ashtonian/quarry/issues/72)) ([0ceff71](https://github.com/ashtonian/quarry/commit/0ceff712bdad52f99fd578263c7b47bad08fe098)), refs [#14](https://github.com/ashtonian/quarry/issues/14)
* **filter:** project a lookup's columns as text ([#84](https://github.com/ashtonian/quarry/issues/84)) ([f25fb63](https://github.com/ashtonian/quarry/commit/f25fb63ec4ec0fc42596ad4219d2f8275dc827ef))


### Bug Fixes

* hold fixed-size arrays to their type, name refusals in JSON terms, and tag settings for pkg/config v0.19 ([#85](https://github.com/ashtonian/quarry/issues/85)) ([d554da1](https://github.com/ashtonian/quarry/commit/d554da19b008cc917eeca9e3da4f4af8fc559f75))
* hold Found's requests to handling=strict, and pack the SDK's README with absolute links ([#89](https://github.com/ashtonian/quarry/issues/89)) ([8900b1e](https://github.com/ashtonian/quarry/commit/8900b1ea18ba3b4a7dc28a48c4b2fc6aa1a8a891))
* **patch:** refuse what a document's type does not take at its path, and let a null delete a list left out when empty ([#79](https://github.com/ashtonian/quarry/issues/79)) ([ed75a52](https://github.com/ashtonian/quarry/commit/ed75a525ae72707f7a00df66e8965d6f7eab7625))
* refuse a typed document's members at their own paths in JSON's terms, and require pgx v5.14.0 and httpx v0.11.0 ([#88](https://github.com/ashtonian/quarry/issues/88)) ([9aca4f1](https://github.com/ashtonian/quarry/commit/9aca4f1e4c5ada496756331a7cfa18f581b0a797))

## [0.40.0](https://github.com/ashtonian/quarry/compare/v0.39.0...v0.40.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **patch:** the E2077 of a member a typed document is left without has the member's path (/profile/name) where it had the document's (/profile), Finding.Err included, and one operation is refused for every such member, up to ten, where it was refused for the first alone.

### Bug Fixes

* **patch:** refuse each member a document lacks, at the member's path ([#69](https://github.com/ashtonian/quarry/issues/69)) ([2a2c91f](https://github.com/ashtonian/quarry/commit/2a2c91f50b153980590032535a316d893c35f16b))

## [0.39.0](https://github.com/ashtonian/quarry/compare/v0.38.0...v0.39.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* Page's SetInclude and SetExpanded are functions: filter.SetInclude(page, field, rows) and filter.SetExpanded(page, field, rows).
* Resource.Query and Query's refining methods return a *Query[T], and Matching takes one: a Query held by value is held as a *Query[T].
* Cond[T]'s IsZero and Err, Order[T]'s and Sort[T]'s String, and ListParams[T]'s Values and Body move to the types of no row type: client.Filter(cond).IsZero() and .Err(), client.Ordering(order).String(), params.Untyped().Values() and params.Untyped().Body().
* Definition[T]'s RowType, StructFields, Table, TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName, Schema and FilterSchema move to Declaration, which Definition.Declaration returns: def.Schema() becomes def.Declaration().Schema(). Model.Definitions is Model.Declarations and returns []*Declaration. AnyDefinition's methods are Declaration alone. quarrygen.Write takes a definition's Declaration.
* the answers of exchange.Routes hold their rows without the row type. A Response's Body is a *filter.Page[any], a quarry.Row[any], a client.CreateAnswer[any], a client.PatchAnswer[any] or a client.DeleteAnswer[any], each row a *T, or a *quarry.Partial[T] under a field mask, where it held values of T. Its JSON is unchanged, so only code that asserts a Body's Go type changes. exchange.Conditional returns the zero value beside every error, where a write it ran outside a transaction had its own value returned.
* Resource[T]'s methods that name no row type move to Table, which Resource.Table returns: a call of res.ParseList(q) becomes one of res.Table().ParseList(q). The methods are Accepts, Count, Exists, Facets, Key, KeyTexts, MergePatchMap, Operations, every Parse method, FilterSchema, PatchSchema, ServerPatchSchema, SortSchema, SearchSchema, PrimaryKeyColumns, Provider, ServerCreateMap, ServerReplaceMap, ServerMergePatchMap, ValidateOperations, ValidateServerOperations and the role columns (TenantColumnName, DeletedColumnName, CreatedAtColumnName, UpdatedAtColumnName, VersionColumnName). Resource.Table returns the *Table where it returned the table's name, which is Table.Name. quarryplan.Resource is removed: List, Count, Facets, Get, Exists, Create, Update, UpdateBatch, Restore, Delete, IncludeQueries, Columns, ColumnNames, ColumnSQLType and ListQuery take the resource's Table.
* **filter:** filter.ErrUnsupportedDialect is filtersql.ErrUnsupportedDialect. Spell errors.Is(err, filter.ErrUnsupportedDialect) as errors.Is(err, filtersql.ErrUnsupportedDialect), and return filtersql.ErrUnsupportedDialect from a ColumnExpr or a ReadExpr for a dialect it does not serve.
* **filter:** the ECode constants of quarry/filter are deleted; each was an alias of the quarryerr constant of the same name without the E. Spell filter.ECodeNAME as quarryerr.CodeNAME for each NAME of: ArrayTooLarge, CursorTooLarge, DepthExceeded, GeoNotSupported, InputTooLarge, InvalidArray, InvalidCursor, InvalidDistance, InvalidEnumValue, InvalidGeoCoords, InvalidGeoPolygon, InvalidJSON, InvalidListParam, InvalidOperator, InvalidRelation, InvalidUUID, MaxConditions, QueryTooExpensive, SortFieldLimit, SortFieldNotAllowed, UnknownField, ValueTypeMismatch.
* **filter:** the dialect structs of quarry/filter/filtersql are unexported, and constructors return each as a filtersql.Dialect. Spell filtersql.PostgresDialect{} as filtersql.Postgres(filtersql.PostgresConfig{}), with the Collation and ContainmentMaxValues the literal set as fields of the PostgresConfig; filtersql.CockroachDialect{} as filtersql.Cockroach(filtersql.CockroachConfig{}), with ContainmentMaxValues as a field of the CockroachConfig; and filtersql.SQLiteDialect{} as filtersql.SQLite(). A type assertion or type switch on PostgresDialect, CockroachDialect or SQLiteDialect is a comparison of filtersql.KindOf with filtersql.KindPostgres, filtersql.KindCockroach or filtersql.KindSQLite. The write methods the structs exported are methods of unexported types, which filtersql.Dialect does not name and the godoc lists no method of: AssignedParam, AssignedValue, AssignedDocument, ChangedCondition, ChangedDocumentCondition, MergePatch, ArrayAppend, MemberDocument, SetMember, RemoveMember, HasMember, IsObject, DropEmptyMember, MonotonicStamp, RelationRows, RelationPairRows, InsertRows, InsertParams and ReturnsInsertOrder, and SQLiteDialect's FoldIdent with them. A dialect does not expose the configuration it was built with: keep the PostgresConfig or CockroachConfig handed to the constructor where code read Collation or ContainmentMaxValues off the struct. A type that embedded a dialect struct embeds the filtersql.Dialect a constructor returns and renders no write: patch.BuildPatchSQL, patch.ComposedPatch.SQL, patch.RenderPreconditions, patch.RenderRelationOp and patch.RenderRelationPairs refuse it.
* **filter:** the SQL builders move from quarry/filter to quarry/filter/filtersql and the row evaluator to quarry/filter/filtermem, under the names they had. Spell filter.X as filtersql.X for each of: BuildExpandQuery, BuildFacetQuery, BuildFacetQueryOption, BuildIncludeQuery, CheckFacets, CheckKeys, CockroachDialect, CollationC, CollationPgCUTF8, ComposedList, ComputedColumnPrefix, DecimalColumn, DecimalMember, DecimalOperand, DecimalParam, DefaultContainmentMaxValues, DefaultListLimit, DefaultMaxIncludePerRelation, DefaultTermsLimit, Dialect, ErrDecimalOperandInvalid, ErrRelatedPolicyRequired, ErrRelationTenantRequired, ExpandColumn, ExpandPairs, ExpandQuery, FacetRequest, FieldExpr, IncludeQuery, IncludeQueryOption, KeyOrder, ListCountUpTo, ListCursor, ListFacets, ListFilter, ListFilterAST, ListLimit, ListMaxLimit, ListNow, ListOption, ListPolicy, ListQuery, ListRelationScope, ListResult, ListSearch, ListSort, ListSortResult, ListStartParam, ListWithTotal, MaxIncludes, MaxListLimit, NewListQuery, NewSQLBuilder, OrderByKeys, ParseIncludeNames, ParseIncludes, PostgresCollation, PostgresDialect, RelationScope, Rows, SQLBuilder, SQLBuilderOption, SQLiteDecimalAbsFunc, SQLiteDecimalAddFunc, SQLiteDecimalCeilFunc, SQLiteDecimalCollation, SQLiteDecimalDivFunc, SQLiteDecimalFitsFunc, SQLiteDecimalFloatFunc, SQLiteDecimalFloorFunc, SQLiteDecimalFunc, SQLiteDecimalKeyFunc, SQLiteDecimalMulFunc, SQLiteDecimalRoundFunc, SQLiteDecimalSubFunc, SQLiteDecimalTruncFunc, SQLiteDialect, ScanEstimate, ScanFacetUnion, SearchesLanguage, SeekPredicate, VisibleRelated, WithFacetFrom, WithFacetRelationScope, WithIncludeOwner, WithIncludeRelationScope, WithMaxIncludePerRelation, WithRelationScope, WithStartParam. SortResult.ToSQL is the function filtersql.OrderBy, which takes the sort result and the dialect. Spell filter.X as filtermem.X for each of: ColumnRow, ColumnValue, CompileFilter, CompiledFilter, DecodeDocument, DecodeDocumentString, Document, ElementRow, Evaluate, FacetKeys, False, JSONContains, JSONHasKey, MatchLike, Row, RowFunc, True, Truth, Unknown.
* **core:** the rules for values move from quarry/core to quarry/core/corevalue under the names they had; spell core.X as corevalue.X for each of: AnySlice, BoolScalar, CanonicalText, CanonicalValue, CheckText, CheckValueText, CompareCanonical, CompareCanonicalTexts, CompareNumbers, CompareScalars, DecimalScalar, ErrDocumentBeyondStorage, ErrIntegerBeyondStorage, ErrInvalidText, FloatScalar, FoldText, FormatTimestamp, IntScalar, IntervalKey, IsNaN, IsNetworkType, IsNumber, JSONEqual, KeyText, KeyTextOf, KeyValueError, MicrosecondTimestamp, NetworkKey, NetworkScalar, NonFinite, NormalizeFloat, NormalizeInt, NormalizeJSON, NormalizeKey, NormalizeScalar, NormalizeStored, NormalizeUint, NormalizedKeyText, OrderScalars, PortableDecimal, Scalar, ScalarOf, ScalarSet, StampAfter, StorageValue, StoredInteger, StoredScalar, StoredScalarOf, StoredValue, TextOrdered, TextScalar, TimestampLayout, UintScalar. core gains IsTypedScalar.
* **core:** the row value types move from quarry/core to quarry/rowtype under the names they had; spell core.X as rowtype.X for each of: CIDR, CIDRFromPrefix, Date, Inet, InetFromAddr, InetFromPrefix, Interval, LocalTime, MACAddr, ParseCIDR, ParseDate, ParseInet, ParseInterval, ParseLocalTime, ParseMACAddr. The error for a column that declares a civil date over another Go type now says to use rowtype.Date.
* **core:** quarry's errors and their codes move from quarry/core to quarry/quarryerr under the names they had; spell core.X as quarryerr.X for each of: Code, Codes, Error, NewError, ErrorOption, WithPath, WithIndex, WithField, WithParameter, WithDetail, WithCause, DetailField, DetailParameter, DetailRows, DetailConstraint, DetailAccept, DetailCount, DetailLimit, ConstraintError, ConstraintKind, ConstraintUnique, ConstraintReference, ConstraintCheck, ConstraintNotNull, ErrConflict, StatementError, UnsupportedError, ErrUnsupported, CatalogPanicError, DeclarationError, EnumMismatchError, BodyReadError, and the code constants CodeArrayTooLarge, CodeBodyIncomplete, CodeCheckViolated, CodeCommitUnknown, CodeConflict, CodeConflictTargetFilled, CodeConflictTargetUnscoped, CodeCursorTooLarge, CodeDeadlineExceeded, CodeDepthExceeded, CodeDuplicateBatchRows, CodeGeoNotSupported, CodeInputTooLarge, CodeInternal, CodeInvalidArray, CodeInvalidCursor, CodeInvalidDistance, CodeInvalidEnumValue, CodeInvalidGeoCoords, CodeInvalidGeoPolygon, CodeInvalidJSON, CodeInvalidListParam, CodeInvalidOperator, CodeInvalidPatchOp, CodeInvalidRelation, CodeInvalidUUID, CodeMaxConditions, CodeMemberNotWritable, CodeNotFound, CodeNotNullViolated, CodeOpNotAllowed, CodeOpNotSQLCompilable, CodePatchFieldNotFound, CodePatchPolicyForbidden, CodePatchPolicyValue, CodePatchValueInvalid, CodePreconditionFailed, CodePreconditionRequired, CodePreferenceRefused, CodeQueryTooExpensive, CodeReferenceViolated, CodeRelationPatchTooLarge, CodeRelationValueInvalid, CodeRelationVerbNotAllowed, CodeRequestCanceled, CodeRequiredMember, CodeSchemaEncodingFailed, CodeSchemaNotFound, CodeSchemaViewFailed, CodeSortFieldLimit, CodeSortFieldNotAllowed, CodeStoredValueDiffers, CodeTenantUnbound, CodeTestOpSQL, CodeTooManyCreateRows, CodeTooManyOps, CodeTooManyRows, CodeTransactionAborted, CodeUnknownField, CodeUnsupportedMediaType, CodeValueTypeMismatch. Their values, messages, HTTP statuses and wire forms do not change.

### Features

* **filter:** split filter into the grammar, filtersql and filtermem ([#59](https://github.com/ashtonian/quarry/issues/59)) ([f213b08](https://github.com/ashtonian/quarry/commit/f213b089694fc4fdd2c29a2cd32457833332cff5))
* **patch:** replace a value that codes itself with a merge patch's object ([#67](https://github.com/ashtonian/quarry/issues/67)) ([f3a8d0f](https://github.com/ashtonian/quarry/commit/f3a8d0f1043cc54ae18ee4837699eb69e12d3cc6)), refs [#66](https://github.com/ashtonian/quarry/issues/66)
* **quarry:** report whether a resource is a view of another ([#58](https://github.com/ashtonian/quarry/issues/58)) ([ab2a75b](https://github.com/ashtonian/quarry/commit/ab2a75b907bada26e38c7736528ebfd832b23164)), refs [#55](https://github.com/ashtonian/quarry/issues/55)


### Bug Fixes

* **core:** split the type model from its errors, row value types and value rules ([#56](https://github.com/ashtonian/quarry/issues/56)) ([5da6010](https://github.com/ashtonian/quarry/commit/5da60105995b28d48df9e181028a6724c53e02c6))


### Code Refactoring

* build conditions, queries, clients and field handles on cores of no row type ([#68](https://github.com/ashtonian/quarry/issues/68)) ([245b2bc](https://github.com/ashtonian/quarry/commit/245b2bcbaec030f74ea6b8a359bdaacc0333c155)), refs [#13](https://github.com/ashtonian/quarry/issues/13)
* **filter:** move ErrUnsupportedDialect to filtersql, and hold the API and compile memory in CI ([#60](https://github.com/ashtonian/quarry/issues/60)) ([7fde96c](https://github.com/ashtonian/quarry/commit/7fde96cd522de33b9b541961c51e110a1ddda49a))
* thin the generic layer so each row type compiles little ([#62](https://github.com/ashtonian/quarry/issues/62)) ([469781e](https://github.com/ashtonian/quarry/commit/469781ec3c3eb09e455982c96372c08ac11eb4d7)), refs [#13](https://github.com/ashtonian/quarry/issues/13)

## [0.38.0](https://github.com/ashtonian/quarry/compare/v0.37.0...v0.38.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** the ECode constants of patch and exchange are removed. Name each by the core constant it aliased, which is core.Code followed by the alias's name without its ECode, except patch.ECodePathTooDeep, which is core.CodeDepthExceeded.
* **quarry:** quarryhttp.WithErrorHandler takes a function that returns bool: true once it wrote the response, false for an error that is not its own, which the binding then answers. A binding with no error handler answers a coded failure where it answered a 500 with no body, and a request whose context was cancelled is answered 499 E2126. The reporter receives every failure the binding answers. The catalog gains E2125 to E2130, and exchange.ResponseHeader gains RetryAfter.
* **quarry:** a NOT NULL violation is a *core.ConstraintError of kind core.ConstraintNotNull under the statement's *core.StatementError, where it was the driver's error alone, and a route answers one that names a member with 422 E2124 instead of leaving it to the application's error handler. The driver's error is still under it for errors.As. A handler that answered SQLSTATE 23502 or SQLITE_CONSTRAINT_NOTNULL itself no longer receives those a body can correct.
* **quarry:** quarrysql's busy_timeout and statement_cache_size, and the max_conn_lifetime_jitter of quarrypgx's and quarrycrdb's pools and reader pools, read 0 as their default and a negative value as none, where 0 was none and a negative value was refused. Set one negative to keep what 0 gave: a statement that fails at once on another connection's lock, no statement cache, no jitter. A Config built in code that leaves any other setting zero opens with that setting's default, where Open refused it.
* **quarry:** a []byte field's data type is "bytes", not "any", in core.TypeOf, the schema document and the SDKs. A patch operation's value, and what its validators receive, is the decoded []byte rather than its base64 string. A byte column refuses any value that is not base64 text, an array of numbers included. Rows an earlier patch or create wrote through patch_ops:"replace" hold base64 text, which has to be rewritten as the bytes it encodes.

### Features

* **quarry:** answer the errors no route answers by catalog codes, and fix the v0.36.0 review's defects ([#50](https://github.com/ashtonian/quarry/issues/50)) ([078db60](https://github.com/ashtonian/quarry/commit/078db60688f85880af199477fee97016e4eed951)), refs [#46](https://github.com/ashtonian/quarry/issues/46)


### Bug Fixes

* **quarry:** read wrapped and listed timestamps back in UTC ([#53](https://github.com/ashtonian/quarry/issues/53)) ([3dae661](https://github.com/ashtonian/quarry/commit/3dae661f41e78c5ac0b328b622442feb3227e3cf))
* **quarry:** store the bytes a byte column's base64 text encodes ([#52](https://github.com/ashtonian/quarry/issues/52)) ([f841791](https://github.com/ashtonian/quarry/commit/f84179101681d116024f140eefd143ad299e5d1c))

## [0.37.0](https://github.com/ashtonian/quarry/compare/v0.36.0...v0.37.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **quarry:** the CASE patch.RenderPreconditions renders, and the row quarryplan.UpdatePlan.Conflict selects, name the position of the first failing precondition in PatchSQLResult.Preconditions, not the operation's index: read that precondition's Op for the operation and its Err for the failure, or pass the position to the new quarryplan.UpdatePlan.ConflictError. A merge's precondition may name the object it merges into in Member. ParseMergePatch accepts a merge into a nullable struct member or a map's struct entry that leaves members out, which it refused with E2077.

### Features

* exact decimals in a SQLite table's own SQL, and a numeric bound on writes ([#51](https://github.com/ashtonian/quarry/issues/51)) ([92526b1](https://github.com/ashtonian/quarry/commit/92526b159531e0162d91d6dd9efb2c249a6a80e4))


### Bug Fixes

* **quarry:** write an object a merge finds absent whole, by the patch's member rules ([#38](https://github.com/ashtonian/quarry/issues/38)) ([9b8dad7](https://github.com/ashtonian/quarry/commit/9b8dad75a7dc504b64508f3c0e79984e412f0e21))

## [0.36.0](https://github.com/ashtonian/quarry/compare/v0.35.0...v0.36.0) (2026-12-21)


### Features

* let a server read a write's members as the write resolves them ([#39](https://github.com/ashtonian/quarry/issues/39)) ([0f8fb12](https://github.com/ashtonian/quarry/commit/0f8fb126cf9247a86d601441c315aa176b95116f)), refs [#24](https://github.com/ashtonian/quarry/issues/24)

## [0.35.0](https://github.com/ashtonian/quarry/compare/v0.34.0...v0.35.0) (2026-12-21)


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

## [0.34.0](https://github.com/ashtonian/quarry/compare/fc5b694d03ad1c417bc61d043ec69ebe5e3d519c...v0.34.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* the module path is github.com/ashtonian/quarry. Replace github.com/ashtonian/pkg/quarry with it in imports and go.mod files.

### Build System

* move the modules to github.com/ashtonian/quarry ([878936f](https://github.com/ashtonian/quarry/commit/878936fd59d533ffcdad606bfda70b663717f5e5))

## [0.33.0](https://github.com/ashtonian/pkg/compare/quarry/v0.32.0...quarry/v0.33.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **quarry:** core.Bounds.Check takes the field's Go type beside its TypeInfo: pass the type its column holds, its pointers stripped and a nullable wrapper's value taken.
* **quarry:** a client generated from quarryopenapi's document names the schema document's section types (oapi-codegen's SchemaDocumentValueSchema, SchemaDocumentBodyFieldSchema, ...) where it nested anonymous types, and types a member's members, element and values below their first level where it held a map of any value; regenerate the client and use the named types.
* **quarry:** a JSON Patch move from a member of a typed document that a remove of it would refuse is now E2077 at parse (a finding with Finding.Member, the source, under WithPatchFindings), where it stored a document the type never writes: a move from a member the type writes again, such as a string or a struct held by value, and from an element of a fixed-size array. Copy the member and replace it instead. A move from a member required on patch is now such a finding, where it was refused with no finding.
* **quarry:** the quarry tag's required capability is gone, and Define refuses it, naming the replacement: write quarry:"patch" required:"create,replace" for quarry:"patch,required", and quarry:"create" required:"create" for quarry:"create,required". A row field's default or default_on tag, which quarry ignored, now fails Define: declare the column's default with quarry.Default or quarry.GeneratedDefault. patch.PathSchema.Required is a core.WriteOperations, the writes that require the path (test it with Has(core.WriteCreate) and the like), and core.Capabilities.Required and core.CapabilityRequired are removed.
* **quarry:** a typed document member's constraint tags (enum, minlen, maxlen, min, max, minitems, maxitems) are now enforced on every write that sets the member, including a whole write's zero value for a member left out, so a write of a document that breaks them, such as one v0.32.0 stored, is refused with E2077; remove or loosen the tags your data does not meet, or give such members a default. Define now refuses a member constraint tag it cannot read or whose type cannot hold it, and reads a member's default, default_on and required tags, so another library's use of those keys on a document type must move to keys quarry does not read. A whole write that leaves out a member whose type writes no zero value, such as core.Date, is refused as needing a value instead of with the encoder's error: give it a default or make it a pointer.
* **quarry:** a struct, map or list type with its own Value method whose field is tagged storage:"jsonb", "json" or "text" is now stored as its encoding/json JSON and read by decoding it, as under quarry.ColumnType(column, core.SQLJSONB); its Value and Scan are no longer called for that column. Drop the tag to keep them, which keeps the column opaque.
* **quarry:** a filter, a sort or a facet that reads inside a column of a struct, map or list type that writes itself (driver.Valuer) is refused unless the column is declared JSON or a list's column is a native array. Requests that returned rows on v0.32.0 are refused: $eq, $ne, $contains, $has_key, member paths and element conditions on such a struct, map or list of documents in a json or jsonb column on PostgreSQL and CockroachDB, or holding the JSON its type writes on SQLite, and element conditions and facets on such a list of scalars holding JSON on SQLite. Declare the column JSON with quarry.ColumnType(column, core.SQLJSONB), or tag a text or json column's field storage:"text" or storage:"json", to keep them, or keep a list of scalars in a native array (quarry.ColumnType(column, core.SQLTextArray) for text). A filter_ops tag naming an operator but the NULL tests, a paths tag or an elements tag on such a column not declared JSON now fails quarry.New with the same remedy.
* **quarry:** a JSON Patch remove of an element of a fixed-size array below a typed document is now E2077 (a Finding.Member under WithPatchFindings), where it stored an array of another length; replace the array whole.
* **quarry:** a JSON Patch add or replace below a typed document of an empty value its member's type leaves out, such as add /profile/limit 0 for an omitempty member or replace /profile/office null for an omitempty pointer, and an add to an element of a fixed-size array, are now E2077 (a Finding.Member under WithPatchFindings) where they stored a document the type never writes: remove the member instead, or replace the array whole.
* **quarry:** Provider.Check and a resource's first request refuse a DatabaseDefault column, or a key column under DatabaseKeys, that has no default in the schema, which a create used to fill with NULL or fail on. Give the column its DEFAULT, or make the key an identity, in a migration.
* **quarry:** a merge patch into, or a JSON Patch operation below, a column of a struct or map type with its own Value method (or whose pointer has one), and an append to such a list type, are E2077 unless the column is declared JSON or, for a list, is a native array. Where Value wrote JSON these worked on v0.32.0; otherwise the database failed them. To keep merging into such a column or writing below it, declare it JSON with quarry.ColumnType(column, core.SQLJSONB), or tag a text or json column's field storage:"text" or storage:"json", after which its rows must hold JSON; to keep appending to such a list, keep it in a native array (quarry.ColumnType(column, core.SQLTextArray), or an array column the catalog reads); otherwise write the field whole.
* **quarry:** patch.ParseMergeMembers is renamed patch.ParseCreateMembers, with the same signature and behaviour. Call patch.ParseCreateMembers instead.
* **quarry:** an upsert under OnConflict(..., MergeExisting()) now replaces each document field it names with the document it sends, where it merged into the stored document. To merge into a stored document, update the row with a merge patch (ParseMergePatch and Update) instead of upserting it. Relation memberships are unchanged: the upsert replaces the stored set with the keys it names, as before; to add or remove single memberships, update the row with a JSON Patch add or remove on the relation path.

### Features

* **quarry:** one rule for what each write stores, with document member defaults, required fields and constraints ([#638](https://github.com/ashtonian/pkg/issues/638)) ([6f319ba](https://github.com/ashtonian/pkg/commit/6f319ba7a6a7cc03b21fdd525eea782e9fb4b32d))

## [0.32.0](https://github.com/ashtonian/pkg/compare/quarry/v0.31.0...quarry/v0.32.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** a column of a list type that is a driver.Valuer, or whose pointer is, holds what the type's Value writes, and its Scan reads it, unless the column is declared core.SQLJSON or core.SQLJSONB or is a native array. The rows quarry wrote to such a column earlier need one of two changes. They hold the list's elements, not the type's text: on SQLite as JSON (["x","y"]); on PostgreSQL and CockroachDB as JSON after a create, with each number and boolean a string (["1","2"]), and as an array literal ({x,y}) after an update. On PostgreSQL and CockroachDB first make every row JSON: UPDATE t SET c = array_to_json(c::text[])::text WHERE c LIKE '{%' for a list of strings, and UPDATE t SET c = array_to_json(translate(c, '[]', '{}')::bigint[])::text for one of integers (boolean[] or float8[] for those); a list of structs or maps is JSON already. Then either declare the column JSON, quarry.ColumnType("c", core.SQLJSONB), and rewrite nothing, or rewrite the rows: read each through a resource that declares the column JSON and write it through one that does not, in one Provider.Transact. On SQLite an element filter, a facet and array_append on such a column fail unless the type writes JSON, and a type with a Value and no Scan is not read: declare the column JSON, or core.SQLTextArray for a list of strings, which both read SQLite's rows as they are.

### Features

* **quarry:** store what list types write, let Judge decide incomplete documents, and deprecate jsonvalue ([#619](https://github.com/ashtonian/pkg/issues/619)) ([d0d7f94](https://github.com/ashtonian/pkg/commit/d0d7f949928a716fbde5e25c7dadc5ccf90bc855)), refs [#617](https://github.com/ashtonian/pkg/issues/617)

## [0.31.0](https://github.com/ashtonian/pkg/compare/quarry/v0.30.0...quarry/v0.31.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* **quarry:** on PostgreSQL and CockroachDB a create, and the insert of an upsert, stores in a text, varchar, char or citext column the text an update stores there: a document that is a JSON string with its quotes, and exactly the text a struct or map type that is a driver.Valuer writes, so the text null is no longer SQL NULL. A column declared core.SQLJSON or core.SQLJSONB over text stores a JSON null as the text null on CockroachDB too. Rows created earlier keep what they hold: write them again, or update the column in SQL, where a query, a unique constraint or the type's Scan expects the exact text. A jsonb or json column stores what it did.
* **quarry:** on SQLite a float array's -0 is stored as 0 and reads back as 0. SkipUnchanged on SQLite, and on every database patch.ComposedPatch.Apply and a replace's check of held values, take -0 and 0 in a float array for one value, and Resource.AppendState gives them one state, so a token made before the upgrade from a row whose float array holds -0 no longer matches. parse_canonical(x, 'array:float') and quarrysql.Canonical return 0 for -0: rebuild an index or a stored result made from them. A row stored earlier keeps [-0] until its column is next written, and a UNIQUE index holds it apart from [0]: rewrite such rows as quarrysql's README describes, with UPDATE t SET col = parse_canonical(col, 'array:float') WHERE col IS NOT parse_canonical(col, 'array:float').
* **quarry:** on PostgreSQL and CockroachDB an update that skips unchanged rows, and an upsert that merges into the existing row, compare a column whose type writes its own value (driver.Valuer, the column declared no JSON type) as stored and no longer as a JSON document. In a text column, and in a json column on PostgreSQL, another spelling of the JSON the column holds, such as other spacing or member order, is now a change: the row is written, stamped and reported changed. A jsonb column compares as before. To compare such a column as a document, declare it one with quarry.ColumnType(column, core.SQLJSONB), or core.SQLJSON; quarry then writes the value with encoding/json and not with the type's Value method.
* **quarry:** on SQLite a document or array column now holds one text per value, with members sorted and numbers by value, so a number's scale is not stored: 1.50 reads back as 1.5. Rows written earlier, by a patch or otherwise, can hold another spelling, which a UNIQUE index still holds apart from the new one. Rewrite them once, through the application's driver on a connection with quarry's functions: find duplicates with SELECT parse_canonical(doc, 'document'), count(*) FROM t WHERE doc IS NOT NULL GROUP BY 1 HAVING count(*) &gt; 1, decide which row to keep, then run UPDATE t SET doc = parse_canonical(doc, 'document') WHERE doc IS NOT parse_canonical(doc, 'document'). For an array column pass its kind, such as 'array:uuid'. Leave out a column whose type writes its own text. quarrysql's README has the steps. An update that merges into a document, writes its members or appends to an array now calls parse_canonical, so it fails with "no such function: parse_canonical" on a database opened without quarrysql.Open or quarrysql.Register. parse_canonical and quarrysql.Canonical return another text for a document's numbers (100, not 1e2): rebuild an index or a stored result made from them. 1 and 1.0 in a document are now one value to SkipUnchanged on SQLite, to patch.ComposedPatch.Apply, to a replace's check of held values and to Resource.AppendState, whose state changes once for a row whose document holds numbers, so a token made from it before the upgrade no longer matches.
* **quarry:** a number an any receives in an answer quarry/client or quarryclient decodes is a json.Number, not a float64: in a row's map[string]any, []any or any, in a Nullable's value, in an Error's Details and in what quarryclient's Do decodes. Assert v.(json.Number) and call Float64 or Int64 where v.(float64) was asserted, add a json.Number case to a type switch, or declare the member in a struct field of its type. A struct that embeds Page, CreateAnswer, PatchAnswer, DeleteAnswer or Error now decodes as that answer alone, as it already encoded for all but Error, and the members it declares beside the answer are left unset with no error: hold the answer in a named field, or decode the body into the answer and then into a struct of the other members.
* **quarry:** a number in an untyped JSON column (map[string]any, []any, any, or one nested in a struct) reads as a json.Number, not a float64. Code that asserts v.(float64) on such a member now panics, or gets false with the second result: assert v.(json.Number) and call Float64 or Int64, add a json.Number case to a type switch, or declare the member in a struct field of its type. An expected document in a test holds json.Number("2"), not float64(2). A row whose document holds a number float64 rounds, or one stored with trailing zeros (1.50), gets another rowtag.Digest tag, so an ETag a client kept for it no longer matches. An answer asked for in MessagePack is in JSON, by its Content-Type, where its document holds an integer beyond 64 bits or a number beyond float64's range, the first of which was sent rounded before: decode answers by their Content-Type, accept application/json too on a QUERY (406 without it), or store such a number as a string.

### Features

* **quarry:** keep a document's numbers exact, judge patched rows and send lists by QUERY ([#612](https://github.com/ashtonian/pkg/issues/612)) ([17899a2](https://github.com/ashtonian/pkg/commit/17899a25179c6de5481d8f43dcb6cf2b9a2b4138)), refs [#608](https://github.com/ashtonian/pkg/issues/608) [#604](https://github.com/ashtonian/pkg/issues/604)


### Bug Fixes

* **quarry:** read and write documents in text and json columns as in jsonb ([#615](https://github.com/ashtonian/pkg/issues/615)) ([72e5ca9](https://github.com/ashtonian/pkg/commit/72e5ca9bee8d1121e922d01399e25abba4ed44ca))

## [0.30.0](https://github.com/ashtonian/pkg/compare/quarry/v0.29.0...quarry/v0.30.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **quarry:** a client generated from the OpenAPI document gets optional members that are not nullable for an answer's pointers, slices and maps with omitempty or omitzero: regenerate it, and test such a member for absence in place of null.
* **quarry:** SchemaValidator.validateExpand in the TypeScript client takes no page size and refuses none: drop its third argument, and handle the server's E2067 on page_size as an ApiError, or call expandPerItem for the rows per item of a page.
* **quarry:** ParseList, ParseListInput, ParseListBody, ParseListRequest and ParseListPost take ...quarry.ListParseOption last. Calls compile as they are; an interface that lists one of them, or a func value of its type, adds the parameter.
* **quarry:** a relation to a resource keyed by (tenant, id) that binds the scope's tenant takes and returns "id" where it took and returned ["tenant","id"]: send {"tags":["red"]} for {"tags":[["t1","red"]]}, and read _relations, _expanded and facet keys without the tenant; a list with Scope.Governance still returns whole keys. A filter on the tenant column of a key that has other columns is E2071: tag the field quarry:"filter" to keep it. The catalog check refuses OnDelete(SetNull) over a foreign key that also clears the tenant column: declare ON DELETE SET NULL (site_id), or another rule where the database has no column list (SQLite, CockroachDB, PostgreSQL 14).
* **quarry:** NewModel refuses a Writable many-to-many, and Define a patchable relation tag, whose pair table names one column for two of the owner's key, the related row's key and the tenant, unless each key that names it holds its own table's tenant column there: give each a column. patch.RenderRelationOp holds a pair table to the same rule: set RenderRelationOpOptions.Owner.Tenant where the owner's key shares its tenant column.
* **quarry:** Get, GetPartial and GetMany return quarry.ErrKeyRepeated for a key more than one row has, and NewModel refuses Expandable on a relation whose target is declared UnverifiedKey: declare a key that names one row, or read the rows with List.
* **quarry:** write core.WithJSONDecoder(d) for core.WithCodec(c); core.Codec is core.JSONDecoder, with Decode alone, and ParserConfig's Codec and GetCodec are JSONDecoder and Decoder. Define refuses a decoder that accepts repeated members, invalid UTF-8 or trailing text, changes a value, reads a document nested past 10,000 levels, or cannot read one nested 1,000 deep; core.CheckJSONDecoder runs the same check in a test.
* **quarry:** use the types of github.com/ashtonian/pkg/quarry/client for the schema document: quarry.SchemaResponse is client.Schema, each quarry.XSchemaResponse and quarry.XResponse section is client.XSchema (GeoFieldConfigResponse is client.GeoConfigSchema), quarry.SchemaVersion is client.SchemaVersion, and a data type, operator or verb in them is a string.
* **quarry:** check the error of RegisterResource, RegisterResources and RegisterResourceViews in place of the MustRegister functions, register a resource in place of Register[T], call NewSchemaRegistry without options, and import github.com/ashtonian/pkg/quarry/client for Cond, And, Or, Not, the field handles and the sorts.
* **quarry:** a resource whose key its table does not hold unique fails Provider.Check and its first request; declare the columns of the primary key or of a NOT NULL unique constraint with quarry.PrimaryKey, add the constraint in a migration, or declare quarry.UnverifiedKey() on a resource that only reads.
* **quarry:** quarry.Define, quarry.New and quarry.NewModel refuse an option that sets one value, such as TenantColumn, PrimaryKey, PageSize, WriteLimits or OnDelete, when it is given twice, the same value included; declare each once, with the value that used to come last.
* **quarry:** filter.QueryParamLenient is removed.
* **quarry:** filter.Dialect loses AssignedParam, ChangedCondition, ChangedDocumentCondition, MergePatch, ArrayAppend, MemberDocument, SetMember, RemoveMember, HasMember, IsObject, MonotonicStamp, RelationRows, RelationPairRows, InsertRows, InsertParams and ReturnsInsertOrder. patch.SQLDialect and patch.RelationDialect are removed: patch.BuildPatchSQL, patch.ComposedPatch.SQL and patch.RenderPreconditions take a filter.Dialect where they took a patch.SQLDialect, and patch.RenderRelationOp and patch.RenderRelationPairs one where they took a patch.RelationDialect.
* **quarry:** these are unexported: in filter, AndSearch, CursorValue, IsValidOperator, ParseDistance, ParseFacetTag, ParseOperator, ResolveRelativeTime, ReverseDirection, SubstringPattern, ValidateGeoBoundingBox, ValidateGeoPoint, ValidateGeoPolygon, Document.Text, FacetRequest.TermsLimit, FieldSchema.AllowsOperator and ResourceSchema.FlatParamField; in patch, NewConstraintError, ComposedPatch.Empty, RelationPatchOp.Check and RelationPatchOp.TargetKeys; in exchange, Listed, Created, Updated, Deleted, Preferences, Preference and PreferenceParam. FieldSchema.EffectiveOperators lists the operators a field takes, OperatorKeys the grammar's operator keys, and a composed update's SQL reports Empty.
* **quarry:** the SettleTimeout, CatalogTimeout, SkipCatalogCheck, RetryBackoff and RetryBackoffMax fields of quarrypgx.Config and quarrycrdb.Config move into an embedded struct the two share. They are still read and set as cfg.SettleTimeout, and their configuration keys are unchanged, but a composite literal can no longer name them, as it cannot name the pool settings.
* **quarry:** quarry.NewProvider takes the internal sqlexec.Config in place of the internal backend.Provider, and quarry.NewTx takes the provider's name and the internal sqlexec.Tx in place of the internal backend.Transaction. Only quarry's provider packages could call either, and quarrysql, quarrypgx and quarrycrdb call the new forms.
* **quarry:** quarry.StatementFailed is removed; the provider packages call internal/backend's. quarry.RetryPolicy is an alias of core.RetryPolicy, and quarry.StatementError and quarry.UnsupportedError are aliases of internal/backend's types, with the same fields and methods, so quarrypgx.Retries and quarrycrdb.Retries take the alias. quarrypgx.Database and quarrycrdb.Database embed pgxconn.Pools where they embedded pgxconn.Database, so their Database field is gone; Provider, Pool, Reader, Ping and Close are unchanged.

### Features

* **quarry:** check keys at startup, name related rows within the tenant, split the JSON codec ([#603](https://github.com/ashtonian/pkg/issues/603)) ([65ff02c](https://github.com/ashtonian/pkg/commit/65ff02c025089f1ae95d2ba4f01f2647c68cb9d8))
* **quarry:** support HTTP QUERY on list routes ([#602](https://github.com/ashtonian/pkg/issues/602)) ([ef4fac4](https://github.com/ashtonian/pkg/commit/ef4fac4784fc3e04fe67829835ec79088f56c734)), refs [#593](https://github.com/ashtonian/pkg/issues/593)


### Bug Fixes

* **quarry:** describe the members an answer leaves out as optional, not nullable, in OpenAPI ([#606](https://github.com/ashtonian/pkg/issues/606)) ([e64d548](https://github.com/ashtonian/pkg/commit/e64d54855733e1d586415572c8616cea1738ae2c))
* **quarry:** let an endpoint's default page exceed its resource's, and leave page size checks to the server ([#605](https://github.com/ashtonian/pkg/issues/605)) ([1870e67](https://github.com/ashtonian/pkg/commit/1870e67acae19988cf9dcf2ec6a1b164d4a6e934))


### Code Refactoring

* **quarry:** land the review's structural refactors and API pruning ([#595](https://github.com/ashtonian/pkg/issues/595)) ([8500faf](https://github.com/ashtonian/pkg/commit/8500faf01e921b7d8ab3fd36f534d8f9f234b360))

## [0.29.0](https://github.com/ashtonian/pkg/compare/quarry/v0.28.0...quarry/v0.29.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** Query.Count returns RowCount (N, AtLeast) instead of int64, so a count the resource's bound stopped at is told apart from an exact one. quarry.ListSchemaResponse and client.ListSchema gain Totals []Total and are no longer comparable with ==.
* **quarry:** a write whose membership changes name more junction rows than Limits.MaxPairs, 10,000 by default (DefaultMaxPairs), is refused with ErrTooManyRows, 422 E2098, before any statement runs: a create batch by its rows' relation members, a key target by its keys times the keys its patch's relation operations name, and an update by filter that matches more rows than MaxPairs over those keys. Raise the bound for a resource with quarry.WriteLimits or for one call with quarry.WithLimits, setting Limits.MaxPairs.
* **quarry:** Dialect.DecimalValue and Dialect.DecimalOrder, and the PostgresDialect, CockroachDialect and SQLiteDialect methods that implement them, return (string, error) instead of string, and refuse an operand no constructor built with ErrDecimalOperandInvalid. A Dialect implemented outside quarry/filter changes both methods to match.
* **quarry:** a filter.RelationScope whose Tenant is an empty string, of type string or of any named string type, binds no tenant: a filter's SQL or an include that reads a tenant-scoped relation table under it returns filter.ErrRelationTenantRequired, unless RowTenant or Unscoped is set, instead of matching the rows stored under the empty tenant. filter.BuildBaseConstraints reads a named string type's empty value as no tenant, as it reads nil and "", so its tenant floor admits no row.
* **quarry:** a $like or $ilike pattern or a string $contains operand longer than MaxPatternLength, 1,024 characters by default, is refused with 422 E2073 naming the field, and a search term longer than it with 422 E2073 naming the search parameter, where before only MaxInputSize bounded them. A server raises the bound with core.WithMaxPatternLength through quarry.ParserOptions, up to 12,500; quarry.New refuses more. Server policies' own operands stay unbounded.
* **quarry:** a written JSON document nested deeper than MaxDocumentDepth, 64 levels by default, is refused at parse with 422 E2074 naming the path, where before only the decoder's 10,000 levels bounded it: a create or replace body member, a merge patch member, or a JSON Patch add, replace, test or array_append value. A server that stores deeper documents raises the bound with core.WithMaxDocumentDepth through quarry.ParserOptions, up to 1,000; quarry.New refuses more.

### Features

* **quarry:** land the review's defect fixes: transactions, HTTP, clients and request bounds ([#590](https://github.com/ashtonian/pkg/issues/590)) ([6d6da26](https://github.com/ashtonian/pkg/commit/6d6da2661f2dc5233f91c686f685cac4ae269523))

## [0.28.0](https://github.com/ashtonian/pkg/compare/quarry/v0.27.0...quarry/v0.28.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* **quarry:** removed from quarry/filter: CompileFilterAt, CompiledFilter.EvaluateAt, ColumnPositions, PositionRow, CompileLookup, CompileLookupAt, ColumnTypes, ResolveMemberships, MembershipLookup, RelationLookup, MatchLookupRow, ResolveOption, ResolveRelationScope, ResolveInclude, ResolveExpansion, ResolveRelationFacet, IncludeLookup, IncludePair, VisibleTargets, DocumentElements, DecodeArray, NewFacetCounts, FacetCount (Add, Merge, Result), CompareKeyValues, CheckStoredOperand, SortValue.Scalar, WhereKeyIn, WhereNotNull, LookupOpKeyIn, LookupOpNotNull and LookupCond.Keys; from quarry/filter/filtertest: Lookups; from quarry/core: IntervalScalar and CompareDecimalTexts. A store outside SQL evaluates a filter with Evaluate, compares keys with KeyValueOrder or core.CompareCanonical, and counts facets with FacetKeys and FacetBuckets.
* **quarry:** core.ConstraintError (quarry.ConstraintError) has no Relation field.
* **quarry:** github.com/ashtonian/pkg/quarry/quarrymem gets no release past its deprecated one. Use quarrysql with the default :memory: DSN, or a WAL database file where reads must run beside a write.

### Features

* **quarry:** remove the quarrymem provider ([#576](https://github.com/ashtonian/pkg/issues/576)) ([68c95a1](https://github.com/ashtonian/pkg/commit/68c95a194366d98d3d51bfbcfc0ab651f7fa1514))

## [0.27.0](https://github.com/ashtonian/pkg/compare/quarry/v0.26.1...quarry/v0.27.0) (2026-12-14)


### Features

* **quarry:** let rowtag.Digest leave server fields out on request ([#573](https://github.com/ashtonian/pkg/issues/573)) ([c1bc782](https://github.com/ashtonian/pkg/commit/c1bc78207052911c86ad7d8eb62c16238c112470)), refs [#565](https://github.com/ashtonian/pkg/issues/565)

## [0.26.1](https://github.com/ashtonian/pkg/compare/quarry/v0.26.0...quarry/v0.26.1) (2026-12-14)


### Bug Fixes

* **quarry:** preserve JSON documents on insert and validate constant defaults ([#570](https://github.com/ashtonian/pkg/issues/570)) ([a7c7d8a](https://github.com/ashtonian/pkg/commit/a7c7d8aa0e011a6620dd268c550e0749d3c23b55))

## [0.26.0](https://github.com/ashtonian/pkg/compare/quarry/v0.25.0...quarry/v0.26.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **quarry:** a field tagged facet or include without filter, which Define accepted, now fails it; add filter to the tag.
* **quarry:** UpdatePlan.Bump is UpdatePlan.Touch, and StageVersion is StageTouch: a StatementError and a Stage name the statement "touch", which was "version". It now runs on any resource whose updates stamp or count, not only one with a VersionColumn, and an application running the plan itself renders each unchanged row's relation statements on their own whatever the resource declares. A relation-only patch that moves a membership reports the row in UpdateResult.Changed, where it was Unchanged, and an upsert's merge that only moves a membership stamps and counts the row it reports Updated.

### Features

* **quarry:** nine gaps a resource layer found running on quarry ([#546](https://github.com/ashtonian/pkg/issues/546)–[#554](https://github.com/ashtonian/pkg/issues/554)) ([#561](https://github.com/ashtonian/pkg/issues/561)) ([6a37d5c](https://github.com/ashtonian/pkg/commit/6a37d5ce949235040d6e9ee4b196c1fb4444fea3)), refs [#562](https://github.com/ashtonian/pkg/issues/562) [#550](https://github.com/ashtonian/pkg/issues/550) [#548](https://github.com/ashtonian/pkg/issues/548) [#549](https://github.com/ashtonian/pkg/issues/549) [#551](https://github.com/ashtonian/pkg/issues/551) [#547](https://github.com/ashtonian/pkg/issues/547) [#553](https://github.com/ashtonian/pkg/issues/553) [#552](https://github.com/ashtonian/pkg/issues/552)

## [0.25.0](https://github.com/ashtonian/pkg/compare/quarry/v0.24.1...quarry/v0.25.0) (2026-12-04)


### ⚠ BREAKING CHANGES

* **quarry:** The connections of Open's database are the statement cache's, wrapping the driver's. A type assertion on sql.Conn.Raw's connection for one of modernc.org/sqlite's own interfaces (NewBackup, Serialize, FileControl, DBStatus) takes the driver's connection from its Unwrap() driver.Conn first; sqlite.Limit unwraps it itself.

### Features

* **quarry:** quarryopenapi, the routes as an OpenAPI 3.1 document ([#544](https://github.com/ashtonian/pkg/issues/544)) ([1112974](https://github.com/ashtonian/pkg/commit/1112974add37b99d9c672c2ee6838849b66d2b35)), refs [#499](https://github.com/ashtonian/pkg/issues/499)
* **quarry:** sqlc and quarry in one transaction, a guide and a runnable example ([#556](https://github.com/ashtonian/pkg/issues/556)) ([4b0ee80](https://github.com/ashtonian/pkg/commit/4b0ee80af7ea3b36a9500b0b5f230866412eedad)), refs [#500](https://github.com/ashtonian/pkg/issues/500)
* **quarry:** typed query catalogs, a SQLite statement cache and $every ([#541](https://github.com/ashtonian/pkg/issues/541)) ([75c0080](https://github.com/ashtonian/pkg/commit/75c00809b7b61cd4b62702df969d7e979a8005af)), refs [#505](https://github.com/ashtonian/pkg/issues/505) [#480](https://github.com/ashtonian/pkg/issues/480) [#508](https://github.com/ashtonian/pkg/issues/508)
* **quarry:** upsert, a create that merges or skips the rows that conflict ([#543](https://github.com/ashtonian/pkg/issues/543)) ([d9e003e](https://github.com/ashtonian/pkg/commit/d9e003ec9220f6e2cdcce29b6276e875b0e26c52)), refs [#501](https://github.com/ashtonian/pkg/issues/501)


### Performance Improvements

* **quarry:** compile only what needs T for each row type; compile the corpus once ([#555](https://github.com/ashtonian/pkg/issues/555)) ([f287d23](https://github.com/ashtonian/pkg/commit/f287d23e4094e850b50f7f965590157069c390cd))

## [0.24.1](https://github.com/ashtonian/pkg/compare/quarry/v0.24.0...quarry/v0.24.1) (2026-12-03)


### Bug Fixes

* **quarry:** relation writes, set binding, statement names and client name lists ([#538](https://github.com/ashtonian/pkg/issues/538)) ([29ab68c](https://github.com/ashtonian/pkg/commit/29ab68c422896400625a4b92bffb6fd2350da126)), refs [#489](https://github.com/ashtonian/pkg/issues/489) [#490](https://github.com/ashtonian/pkg/issues/490) [#488](https://github.com/ashtonian/pkg/issues/488) [#487](https://github.com/ashtonian/pkg/issues/487) [#486](https://github.com/ashtonian/pkg/issues/486)

## [0.24.0](https://github.com/ashtonian/pkg/compare/quarry/v0.23.0...quarry/v0.24.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* **quarry:** the group and order struct tags are refused at schema generation, and filter.FieldSchema, the schema document, client.FieldSchema and the TypeScript SDK's FilterFieldSchema carry no group or order. SchemaValidator.fieldsByGroup is removed, and fieldMeta returns label and description. An application that lays out its fields reads a tag key of its own and names it with core.WithForeignTagKeys.
* **quarry:** a resource with neither TenantColumn nor Global refuses a Scope.Tenant with ErrTenantUnbound (500 E2122). Declare TenantColumn for a table whose rows are each a tenant's, Global() for a shared table, or leave Scope.Tenant empty in a single-tenant application. exchange.Problem returns the error beside a coded 5xx answer: a caller tells an answer by a non-zero Response.Status.
* **quarry:** Resource.Relate, Resource.MustRelate and RelatedResource are removed. HasMany, BelongsTo and ManyToMany take a definition (AnyDefinition). Declare relations in a model, built as the call NewModel(Related(owner, name, rel), ...), and bind them with Model.Bind and Of. ErrProviderMismatch is a transaction's alone.
* **quarry:** GenerateKeys(g) is GeneratedKeys() at Define and then Bind(p, WithKeyGenerator(g)). DefaultFunc(column, fn) is likewise the pair GeneratedDefault(column) and Bind(p, WithDefaultFunc(column, fn)). The clock moves from ParserOptions(core.WithClock(fn)) to a binding option, Bind(p, WithClock(fn)), and core.WithClock is removed. Definition.Bind takes BindOptions, and New takes Options, so a []ResourceOption passed to New is a []Option.
* **quarry:** core.ParseError is core.Error, and the root package's quarry.ParseError alias is quarry.Error. ErrorOption, NewError, the codes and the wire problem document are unchanged.
* **quarry:** quarry/client's handle types and constructors take the row type first (NewField[T, V], NewText[T], NewRelation[T, R, K], NewReference[T, R, K], NewElements[T, E, V] and the rest); Filter is Cond[T], ListParams, Sort, Order and SortKey take the row type, and an empty condition names its row (Cond[T]{}, Or[T]()). ErrElementCondition is gone: such a condition does not compile. quarryclient.FacetParams is FacetParams[T]. Resource.Query is Resource.QueryStatement.
* **quarry:** include_total takes exact or estimated, in a query string and a list body alike; true, or a JSON boolean, is E2067. filter.ListWithCount(bool) is filter.ListWithTotal(filter.Total); quarry.ListInput.IncludeTotal and client.ListParams.IncludeTotal are a total, and ListRequest.IncludeTotal() is Total(). The TypeScript SDK's includeTotal is "exact" or "estimated". filter.Dialect gains EstimateRows, which a Dialect implemented outside quarry adds.
* **quarry:** quarryclient.Client and NewClient take a third type parameter, the create body: Client[T, C, P], NewClient[T, C, P].
* **quarry:** quarryhttp keeps only the binding (New, Mount, Read, Send, WithCodec, WithErrorHandler, WithReporter); its parsers, writers, item helpers, schema handlers and Status are removed. WithErrorHandler takes the ResponseWriter and answers the error the route returned, and WithReporter observes what the binding could not write. A list's POST body moves to {collection}/query, facets to a list with page_size=0, and PatchFailure is client.Failure, whose missing-key code is E2101.
* **quarry:** The schema document's operations list delete, and restore on a resource with a DeletedColumn, by default, which changes every resource's revision and ETag; Operations refuses restore without a deleted column. DeletedColumn must be a timestamp that holds NULL (*time.Time, sql.NullTime). The catalog check refuses a has-many whose related table holds no enforced foreign key to its owner, under the default rule too: declare quarry.OnDelete(quarry.Orphan) for rows meant to outlive their owner, or add the foreign key. quarrysql.Open enforces foreign keys on every connection (no_foreign_keys turns it off) and refuses a DSN that sets _pragma=foreign_keys; a database opened for quarrysql.New needs _pragma=foreign_keys(1) for any rule but Orphan. SQLite's catalog read reports a constraints stage after catalog. ErrWriteScope's message names any write's scope.
* **quarry:** These names are removed; use their replacements:
    - core.Code.ErrorHTTPStatus and core.ParseError.ErrorHTTPStatus:
      quarryhttp.Status(code), which WriteError answers with.
    - quarry.ErrUpdateScope: quarry.ErrWriteScope, the same error, which a
      create returns too.
    - quarry.WithPatchPolicy(pc, subject): quarry.WithPatchConstraints(pc),
      and quarry.WithPatchValidators for a request's own checks.
    - patch.ApplyPatchPolicyConstraints(p, pc, subject):
      patch.ApplyPolicy(p, pc, validators...).
    - patch.PolicySubject: none. quarry never read it; a PatchValidator
      closes over the application's own identity of the caller.
* **quarry:** The schema document's operations list replace by default, which changes every resource's revision and ETag. Status answers E2092 with 409, a status no code had. E2090 and E2091 also mean a replace body's member left out or not stored.
* **quarry:** patch.PatchValidator takes the operation alone, func(op *PatchOperation) error, where it took a *PolicySubject too; a validator that read the subject closes over the caller's identity and is given per request with quarry.WithPatchValidators.
* **quarry:** patch.RelationDialect gains RelationPairRows, which filter.Dialect implements; a relation dialect the application implements adds it. ErrWriteScope (ErrUpdateScope) reads "a write reaches only its tenant's live rows", which read "an update reaches only its tenant's live rows". The schema document's operations list create by default, which changes every resource's revision and ETag. E2085 also means a created row the scope's policy does not admit.
* **quarry:** ListOption is an interface, and OneSnapshot returns ReadOption, which both List and the gets take; passing OneSnapshot() to List is unchanged. ErrTooManyRows reads "more rows than the call's bound", which read "more rows than the write's MaxRows". The schema document's operations list get by default, which changes every resource's revision and ETag.
* **quarry:** a SQLite provider now reads its catalog: Provider.Check and a resource's first request refuse a table no schema holds with ErrTableNotFound, and a declared Unique no unique index holds with a *DeclarationError, where they returned nil; a request's first statement is preceded by the catalog stage, and an observer sees it. A declared Unique is now enforced by the memory provider, whose Put and updates refuse a value another row holds with ErrConflict. A write in a CockroachDB follower read is refused as the capability "writes in a follower read", which was "updates in a follower read".
* **quarry:** UpdateBatch and BuildUpdateBatch no longer take UpdateBatchLimits, which is removed: the resource's WriteLimits and a call's WithLimits bound them, through Limits. An update by keys or by a filter is now bounded too, to 500 rows unless the limits say otherwise, and fails with ErrTooManyRows past it. UpdateOption is an interface, and Stamp, StampSQL and WithLimits return WriteOption. A Stamp of another column no longer replaces an earlier one: each column is stamped. The immutable struct tag key is retired, and schema generation refuses it; the schema document's version is 2, with each field's immutable member replaced by writable (quarry.SchemaVersion, client.SchemaVersion and the SDK's SCHEMA_VERSION are 2, client.FilterFieldSchema.Immutable and the SDK's FilterFieldSchema.immutable are removed, and client.PatchPathSchema embeds client.ValueSchema). Define refuses quarry:"patch", "create" or "server" on the key, tenant, soft-delete and lifecycle columns, so a request no longer soft-deletes a row by patching its deleted column, and refuses a Stamp of the soft-delete column. The server patch schema admits quarry:"create" fields.
* **quarry:** a resource that declares no search mode searches by substring on every provider. On PostgreSQL and CockroachDB, drills no longer finds "drill" and rill now does; build the resource with quarry.SearchLanguage("english") to keep stemmed search. SQLite folds non-ASCII letters in a search, and needs quarry_fold registered (quarrysql.Register, or quarrysql.Functions on another driver). The memory provider answers a search instead of refusing it, and New refuses SearchLanguage on SQLite and the memory provider. core.WithSearchLanguage and SchemaGenerator.SearchLanguage are removed: use quarry.SearchLanguage, or set filter.SearchSchema.Language. A refusal of stemmed search names the capability "language search" (UnsupportedError.Capability), and filter.Dialect gains the unexported languageSearch method.

### Features

* **quarry:** the write verbs, the HTTP contract and typed clients ([#533](https://github.com/ashtonian/pkg/issues/533)) ([c5903b3](https://github.com/ashtonian/pkg/commit/c5903b369c243d77a47411de576750729334d32c)), refs [#503](https://github.com/ashtonian/pkg/issues/503)

## [0.23.0](https://github.com/ashtonian/pkg/compare/parse/v0.22.0...quarry/v0.23.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **quarry:** import github.com/ashtonian/pkg/quarry in place of github.com/ashtonian/pkg/parse. parsehttp is quarryhttp, parseprovider is quarryprovider, parsesql is quarrysql, parsepgx is quarrypgx, parsememory is quarrymem, parsecrdb is quarrycrdb, and parse/client/resource is quarry/client/quarryclient. parse.NewResource and parse.MustResource are quarry.New and quarry.MustNew. The struct tag key is quarry, the reserved column prefix quarry__, an error's text starts "quarry: ", and core.Tags.Parse is core.Tags.Quarry. The example server's environment variables start QUARRY_, and the TypeScript SDK is @ashtonian/quarry.

### Features

* **quarry:** rename parse to quarry ([#517](https://github.com/ashtonian/pkg/issues/517)) ([ecd6287](https://github.com/ashtonian/pkg/commit/ecd62876b0848795bc8e89ce8d4a4373bc9d4cd9)), refs [#494](https://github.com/ashtonian/pkg/issues/494) [#495](https://github.com/ashtonian/pkg/issues/495) [#497](https://github.com/ashtonian/pkg/issues/497) [#496](https://github.com/ashtonian/pkg/issues/496) [#509](https://github.com/ashtonian/pkg/issues/509)

## [0.22.0](https://github.com/ashtonian/pkg/compare/parse/v0.21.0...parse/v0.22.0) (2026-12-02)


### ⚠ BREAKING CHANGES

* **parse:** filter.Dialect and patch.RelationDialect gain EquatedKey(c, other core.KeyColumn, t core.TypeInfo) (string, error); a patch.RelationDialect implemented outside parse must add it. A filter.CockroachDialect without the catalog of a relation's tables refuses a join of text keys with ErrCatalogUnchecked; type it with WithCatalog and parsecrdb.ReadCatalog.
* **parse:** Provider.Check is Check(ctx, tables ...string), so a method value or an interface naming Check(context.Context) error no longer matches. ErrCatalogUnchecked's message reads "not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements". parsecrdb.ReadCatalog reads a dotted name as schema.table.
* **parse:** interval filters compare by value on every provider: {"retention":"P30D"} matches stored 1 mon, 30 days and 720:00:00, and $ne and $nin exclude them. filter.Dialect gains the unexported intervalOrder method. core.IntervalKey is new, and an interval's core.Scalar holds it, so Scalar.Value and Scalar.CanonicalText have none for an interval, and filter.NewKeyValueOrder refuses an interval key (core.ErrIntervalKey). SQLite's interval filters call parse_interval_key: parsesql.Register installs it, and an application on another SQLite driver must register it from parsesql.Functions(), or each fails with "no such function: parse_interval_key". A patch policy's AllowedValues and DeniedValues compare intervals by value: denying P1M denies P30D and PT720H, which a respelling used to evade, and allowing P1M allows them.
* **parse:** filter.Dialect.AssignedParam and patch.SQLDialect.AssignedParam return (string, error). filter.CockroachDialect refuses, with an error wrapping parse.ErrCatalogUnchecked, a `$in`, `$nin` or key set and an array `$contains` that may hold text, a value written whole and an array append over a table its catalog lacks, and a patch rendered without patch.WithTable. Read the tables' catalog with parsecrdb.ReadCatalog and compile for dialect.WithCatalog(catalog).
* **parse:** filter.Dialect gains Typed. core gains ErrCatalogUnchecked, which parse re-exports. On CockroachDB, BuildList, BuildFacets, IncludeQueries, ListQuery, BuildUpdate and BuildUpdateBatch return ErrCatalogUnchecked until Provider.Check has read every table the resource's statements name. backend.Resource gains Relations and Tables.
* **parse:** filter.Dialect gains WithCatalog and AssignedParam, and its ArrayAppend, like patch.SQLDialect's, takes the table and column appended to. patch.SQLDialect gains AssignedParam, and ComposePatch refuses WithTable, a rendering option. core gains Catalog and CatalogColumn. A resource's request now awaits its catalog check before it is composed, so a request that fails both reports the check's error.
* **parse:** on PostgreSQL and CockroachDB a resource whose enum declaration the catalog contradicts is refused by its first request, and by Check, with *parse.EnumMismatchError, where its statements ran before; declare the type's labels in its order. Each resource's first request reads the catalog first, reported to an observer as acquire and catalog stages of the new operation check.
* **parse:** filter.KeyOperators takes the key column's core.TypeInfo instead of its core.FieldType, so an enum key's operators come from its labels: call filter.KeyOperators(core.TypeInfo{Type: ft}) where a FieldType was passed.
* **parse:** on SQLite and the memory provider a key of inet or cidr values pages, and CompareCanonical orders such values, in PostgreSQL's network order instead of by canonical text, so a walk in progress across the upgrade may skip or repeat rows. SQLite needs parse_network_key (parsesql.Register installs it; another driver registers it from parsesql.Functions()) on every connection that lists such a resource, and an index on parse_network_key(key) to serve its pages. On CockroachDB, NewResource and filter.NewListQuery refuse a resource keyed by an inet or cidr column.
* **parse:** a resource keyed by an interval column, alone or in a composite key, and a filter.ListQuery whose key is an interval, are refused when built (errors.Is(err, core.ErrIntervalKey)). Key such a table by another column.
* **parse:** filter.KeyValue is removed: read a key through filter.NewKeyValueOrder, which now returns an error for a key of no order, and KeyValueOrder.Read, Value and Compare; SortValue.Value is KeyValueOrder.Value. filter.CompileFilter returns (CompiledFilter, error), a value, refusing what the SQL builders refuse. filter.CompileLookupCond and CompiledLookupCond are replaced by CompileLookup and CompileLookupAt, which compile a Lookup into a CompiledFilter. filter.FacetKeys refuses a field whose values have no facet key every backend reads alike whatever the value, NULL included.
* **parse:** filter.Document.Root is removed; decode the document's text (Document.Text) where a Go value tree is needed.
* **parse:** on PostgreSQL a plan's argument for a set, a key set column, an array column's value, a merge's deleted members or a document member's path is a string holding one PostgreSQL array literal (`{a,"b c"}`) where it was a []string. Code that reads, rewrites or logs a plan's Args sees the literal; binding the arguments as given is unchanged.

### Features

* **parse:** add the CockroachDB provider and hold every provider to a seeded workload ([#510](https://github.com/ashtonian/pkg/issues/510)) ([4ab633e](https://github.com/ashtonian/pkg/commit/4ab633e2e31139d3699188c5510fbc26699a4cb7))
* **parse:** check key and enum columns against the catalog, and compare intervals by value ([#514](https://github.com/ashtonian/pkg/issues/514)) ([25f85e3](https://github.com/ashtonian/pkg/commit/25f85e30ed60bd3c404d5bb3130987de6db26784)), refs [#479](https://github.com/ashtonian/pkg/issues/479)


### Bug Fixes

* adopt the pinned Go lint release and apply its statement rules ([#482](https://github.com/ashtonian/pkg/issues/482)) ([40358e5](https://github.com/ashtonian/pkg/commit/40358e57f80defa57627d77fa05a102fe56d6a42))
* **parse/filter:** read SQLite's listed pairs once an owner, then their rows by key ([#515](https://github.com/ashtonian/pkg/issues/515)) ([cfacd4e](https://github.com/ashtonian/pkg/commit/cfacd4ea9bc4b1bba790df87a4c005c187840f2b))
* **parse:** bind every PostgreSQL array as one array literal ([#491](https://github.com/ashtonian/pkg/issues/491)) ([a16cc8c](https://github.com/ashtonian/pkg/commit/a16cc8c364648b7eae485bf2e72f117dfd007d6f))
* **parse:** point the parse modules to quarry, their new name ([#516](https://github.com/ashtonian/pkg/issues/516)) ([acee5c6](https://github.com/ashtonian/pkg/commit/acee5c60a441d2a30dbaf7b02854b4f398574111)), refs [#493](https://github.com/ashtonian/pkg/issues/493)

## [0.21.0](https://github.com/ashtonian/pkg/compare/parse/v0.20.0...parse/v0.21.0) (2026-11-29)


### ⚠ BREAKING CHANGES

* **parse:** integers past int64 are refused on every provider. A uint64 field over a PostgreSQL numeric(20) column, which filtered and wrote values above math.MaxInt64, now refuses them: E2073 for a filter operand, E2077 for a write, and parse.ErrKeyInvalid, parse.ErrNoSuchKey or parse.ErrTenantInvalid for a key or tenant above int64. Declare such a column bigint; docs/providers.md states the contract. The ArrayAppend method of patch.SQLDialect, filter.PostgresDialect and filter.SQLiteDialect takes the array's element type, a core.TypeInfo after the element, so an implementation of patch.SQLDialect outside parse adds the parameter.
* **parse:** core.PairTenant has no Record. The tenant a relation insert writes its pairs for binds through Value alone, as a parameter, and PostgreSQL's insert names the pair table's key and tenant columns alone, so every other column takes its default. A dialect outside parse implementing RelationRows of filter.Dialect or patch.RelationDialect binds Value where it read Record.
* **parse:** filter.BuildExpandQuery takes the columns the expansion reads after the owner keys, a []filter.ExpandColumn of a name and an SQL term each, and ExpandQuery.SQL is a field holding the statement, where it was a method building one around a projection. A caller passes the columns its projection read as ExpandColumns and reads q.SQL; no columns, a column without a name or a term, and a name beginning with parse__ are refused.
* **parse:** column names beginning with parse__, in any case, are reserved for the columns includes and expansions compute, and NewResource refuses a field whose column begins with the prefix, naming the field and the column. Rename such a column, or map the field to another column through its column tag.

### Features

* **parse:** bound includes and expansions per owner, and bind values as their columns compare them ([#481](https://github.com/ashtonian/pkg/issues/481)) ([4804724](https://github.com/ashtonian/pkg/commit/480472404c43341036bb5d2672ae55fa1c43b8df))

## [0.20.0](https://github.com/ashtonian/pkg/compare/parse/v0.19.0...parse/v0.20.0) (2026-11-28)


### ⚠ BREAKING CHANGES

* **parse:** in code generic over X, FilterBuilder.where takes its operand as FilterValue&lt;X, K&gt; for a field K extends FilterField&lt;X&gt;, since whether X is a declaration is unknown there. A generic helper that passes a value typed from the row type, filter&lt;T&gt;().where(field, value) with value: T[K] and K extends keyof T & string, no longer compiles: type the value FilterValue&lt;T, K&gt;. Calls on a concrete row type, and a FilterExpression&lt;X&gt; parameter given an object literal, compile as before.
* **parse:** parse.PlanDescription.Resource is now Table, and its JSON key is "table" instead of "resource".
* **parse:** parse.StatementFailed takes (table, name StageName, relation, err) instead of (table, statement string, err).

### Features

* **parse:** a Go resource client, per-request schema views and capability-typed TypeScript builders ([#474](https://github.com/ashtonian/pkg/issues/474)) ([6e9594a](https://github.com/ashtonian/pkg/commit/6e9594a6c96f272f448d262d39019f052574e757)), refs [#387](https://github.com/ashtonian/pkg/issues/387) [#388](https://github.com/ashtonian/pkg/issues/388) [#378](https://github.com/ashtonian/pkg/issues/378)
* **parse:** one-snapshot lists, field masks, one-hop expansion and a provider stage observer ([#472](https://github.com/ashtonian/pkg/issues/472)) ([3573a77](https://github.com/ashtonian/pkg/commit/3573a77e9d829a0bc6ac1afae36f28ee545332ab))

## [0.19.0](https://github.com/ashtonian/pkg/compare/parse/v0.18.0...parse/v0.19.0) (2026-11-28)


### ⚠ BREAKING CHANGES

* **parse:** parse/parsesqlite is gone: its Register, RegisterOn, Functions and function names are parsesql's. parsesql and parsepgx are modules: require them beside parse, at parse's version. parseprovider's Config, SQLiteConfig and PostgresConfig are gone: hold the provider's name and each linked provider's Config (parsesql.Config, parsepgx.Config, whose dsn and settle_timeout are each its own), and call parseprovider.Open(ctx, name, parsesql.Choice(cfg.SQLite), parsepgx.Choice(cfg.Postgres)). It returns the parseprovider.Database interface; the handle is the opened provider's (*parsesql.Database).DB or (*parsepgx.Database).Pool.
* **parse:** a resource is built on a provider and runs its own statements.
    - parse: NewResource and MustResource take a *Provider first.
    - parse: BuildList, BuildFacets, BuildUpdate and BuildUpdateBatch take no
      dialect; Columns() returns []string with no error; RowScanner and
      ListQuery take no dialect.
    - parse: removed CheckPlan, ErrDialect, Plan, Dialect, the plans' Dialect
      methods, UpdatePlan.ConflictError, UpdateBatchChunk.CheckCurrent,
      ListPage, ListRows, FollowUp, UpdateFollowUp, RelationStatements,
      Reread, UpdatedRows, Unchanged, CheckBatchCurrent, BatchResult,
      ExecConfig, ExecOption, NewExecConfig and WithSettleTimeout. Run plans
      through the resource's List, Facets, Query, Update and UpdateBatch.
    - parse: StatementFailed takes the table first, and StatementError has a
      Table field; its message is "parse: &lt;table&gt;: &lt;statement&gt;: &lt;cause&gt;".
    - parse: added Provider, Tx, ErrProviderMismatch, Resource.In,
      Resource.Provider and RelatedResource's Provider method.
    - parsesql: removed QueryPage, Query, Update, UpdateBatch, Queryer, DB
      and ErrNoTransaction; added New, Option, SettleTimeout, Tx and Name.
      MinSQLiteVersion, CheckVersion and VersionError moved here from
      parsesqlite.
    - parsepgx: removed QueryPage, Query, Update, UpdateBatch, Querier and
      DB; added New, Option, Collation, ContainmentMaxValues, SettleTimeout,
      Tx and Name.
    - filter: removed DialectFromDSN, ErrUnknownDSN and ComputedExpr;
      ComputedColumn holds resolved SQL, and ResourceSchema.ComputedSQL takes
      no dialect and returns no error.
    - filter: SQLiteDialect no longer refuses a JSON Patch member whose name
      holds a quote or a backslash.
    - parsesqlite: no longer checks the SQLite version on each connection.
* **parse:** ParseError.Kind, ParseErrorKind and its constants are removed; build a ParseError with core.NewError and its options. Error responses carry details.field wherever an error is about one field, and the facet E2071 no longer sets path.
* **parse:** a parse:"sort" field of a struct type now needs
* **parse:** parse's SQLite plans need SQLite 3.47.0 or later, and parsesqlite.Register and RegisterOn refuse a connection to an older library. On SQLite a JSON Patch operation on a document member whose name holds " or \ is E2070; apply it with ApplyValidatedPatch, or write it with a merge patch.
* **parse:** filter.PathValue returns an int or float path's member as a json.Number of its canonical decimal text, not an int64 or float64, and a JSON number beyond core.MaxDecimalDigits digits in plain notation is absent there, in cursors and in the SQL. Evaluate compares such members exactly. On SQLite a statement on an int or float path calls parse_decimal, so it needs the parsesqlite functions registered.
* **parse:** filter.Dialect, SQLiteDialect and PostgresDialect no longer have a NativeRowCompare method.
* **parse:** NewResource accepts a DeletedColumn field that is a slice, map or interface, and refuses an sql.Scanner with no Value method and one whose zero value writes a value rather than NULL, as it refuses uuid.UUID and the decimal types.
* **parse:** a field of a nullable wrapper type is its value's type, not an object document: it takes its value's filter operators (filter_ops naming document operators such as contains or has_key is refused), sorts with its value's numeric range, and defaults to the replace and remove patch operations. core.TypeOf no longer types a document member; use core.MemberTypeOf for one.
* **parse:** filter.NewQueryParamParser returns (*QueryParamParser, error); it refuses a nil schema and a QueryParamAccept name that is a list parameter or a flat filter on a field, suffix forms included, and Resource.ParseRequestFilter returns that error.
* **parse:** a boolean, interval, inet, cidr or macaddr key takes eq and in alone; a range on it is E2072, and the schema document lists only those two.
* **parse:** NewResource refuses a DeletedColumn whose type cannot hold NULL as its field sees it (uuid.UUID, decimal.Decimal, core's value types), and a patch relation refuses a key type that holds NULL, such as sql.NullString. A sort key or patch path of an sql.Null type is nullable: its cursor carries null, and its path takes remove and a null merge.
* **parse:** filter.KeyValue returns an int or float path key's member as its canonical decimal text (a string), not an int64 or float64, and a cursor carries that text.
* **parse:** filter.CompareKeyValues returns (int, error) and refuses values its key's type cannot order instead of ordering them by their text; core.KeyValueText is core.CanonicalText.
* **parse:** parsesql.Update and UpdateBatch refuse a DB that is neither a *sql.Tx nor has BeginTx (parsesql.ErrNoTransaction), and both executors' Update and UpdateBatch take trailing parse.ExecOption arguments.
* **parse:** a sort naming a field twice, such as sort=a,-a, is refused with E2079.
* **parse:** a patch body read from a request is refused with E2063 past 1 MiB when MaxInputSize is unlimited.
* **parse:** changing a PathSchema that PatchSchema.Path or Paths returns no longer changes the schema; use PatchSchema.UpdatePath.
* **parse:** parsepgx.ErrDialect and parsesql.ErrDialect are removed; both executors refuse a plan compiled for another dialect with parse.ErrDialect, so test for that instead.
* **parse:** NewResource, Relate and WithPaths refuse an AcceptParams name that is a list parameter or a flat filter on a field.
* **parse:** NewPatchSchema, AddPath, ForbidPaths and ConstrainValues refuse a key or pattern that does not begin with /.
* **parse:** these relation failures are no longer *core.ParseError E2083; match filter.ErrRelationUnresolvable with errors.Is.
* **parse:** Resource.ParseKey, and so parsehttp.ItemKey, return ErrNoSuchKey, not ErrKeyInvalid, for a text a key column cannot hold.
* **parse:** core.CheckNUL and core.ErrNUL are replaced by core.CheckText, core.CheckValueText and core.ErrInvalidText.
* **parse:** filter.VisibleRelated takes a RelationScope (its Tenant, Related and Now) in place of the tenant and related-policy arguments.
* **parse:** a payload holding an invalid Date, a toJSON that returns null, or undefined, a function or a symbol in an array throws UnencodableValueError where it was sent as null. A 2xx answer without the members a call reads is a ResponseError. A cached schema document is frozen. listAll throws ResponseError for a next page without a cursor.
* **parse/client:** parse/client is the module github.com/ashtonian/pkg/parse/client and the parse module no longer contains it. Importers add the module (go get github.com/ashtonian/pkg/parse/client, or go mod tidy) and require parse at this release or later if they also require parse; an earlier parse still holds the package, and the import is then ambiguous.
* **parse/filter:** a list page with no rows encodes "items":[] instead of "items":null. A client that tested items for null tests for an empty array.
* **parse:** NewResource fails for a search parameter that is a list parameter, an AcceptParams name or a flat filter on one of the resource's fields, and Relate and WithPaths fail for a relation or path such a parameter would filter. Rename the parameter with core.WithSearchParam.
* **parse/patch:** a field with parse:"patch", or with parse:"server" in the server patch schema, that is promoted through an unexported embedded pointer fails GeneratePatchSchema and GenerateServerPatchSchema, and so NewResource and Register; export the embedded type or embed it by value. NewResource also refuses a customized patch path that reaches such a field, and Applier.CheckSchema refuses one in a schema completed by hand. Apply refuses an unchecked one with an error that is not a core.ParseError, which the HTTP layer answers 500 rather than E2076 (422). Apply never writes the caller's row or a parent it embeds by pointer, on success or on a failure part-way.
* **parse:** NewResource refuses a column it reads, a computed column included, whose field is promoted through an unexported embedded pointer, and a read column holding a stored document whose type has, at any depth, a member promoted that way. RowScanner refuses ScanJSON on an sql.Scanner column whose type has such a member, and GeneratePatchSchema and GenerateServerPatchSchema refuse a patch or server field whose type has one. Export the embedded type or embed it by value, or leave the column out of ReadColumns.
* **parse/core:** the fields of core.StructFields and core.Field are now methods, and core.Tags no longer has Enum and Bounds. Write walk.Fields() to range over the fields, collect it with slices.Collect for a slice, and use walk.Len() for its length; walk.Type, f.GoName, f.Type, f.Route, f.External and f.Tags become calls, and the field's enum and bounds come from its Enum and Bounds methods. Route, Enum and Bounds return copies, so changing what they return no longer changes the walk.
* **parse/sdk:** a patch, patchMany, list, listAll or facets call whose payload holds NaN, Infinity or -Infinity now rejects with NonFiniteNumberError and sends nothing, where it used to send null (or, under validateBeforeSend, rejected a top-level float with SchemaValidationError E2077). Send null where a removal is meant, and catch NonFiniteNumberError, or RangeError, for the refusal.
* **parse/sdk:** PatchInput's value for a JSON object field is a MergeDocument of the field's type rather than the type itself, so code that reads a patch's field back as the row's type must take the merge document type; and a document literal holding null for a member its type always carries, a call the server refused with E2077, no longer compiles. Send that member's value, or leave it out.

### Features

* **parse/client:** its own standard-library module, with the decode side of the wire ([707e3f2](https://github.com/ashtonian/pkg/commit/707e3f242ef0c7342920d405746d4d825c2ee7a1)), refs [#377](https://github.com/ashtonian/pkg/issues/377)
* **parse/parsehttp:** WriteList and MaskPage answer a list page under its field mask ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/sdk:** a request method for a server's other routes ([8171b87](https://github.com/ashtonian/pkg/commit/8171b876e8e8dec66b4a32fd630cb4628ec9fb87)), refs [#379](https://github.com/ashtonian/pkg/issues/379)
* **parse:** an in-memory provider over one executor per provider ([#467](https://github.com/ashtonian/pkg/issues/467)) ([786ddf8](https://github.com/ashtonian/pkg/commit/786ddf8d0fd4c9e3d01d39b966d32ff70fe88208))
* **parse:** each provider opens and runs its own resources ([#461](https://github.com/ashtonian/pkg/issues/461)) ([237414c](https://github.com/ashtonian/pkg/commit/237414c12c27f0b26a91d910467c8ec5076d5745))
* **parse:** wave 6, the review's bugs: update transactions and locks, request text and keys, policies, patches, filters and the clients ([#458](https://github.com/ashtonian/pkg/issues/458)) ([fb9cf6d](https://github.com/ashtonian/pkg/commit/fb9cf6da1d35a0d9bb104ddef6ce49f0233c4cef)), refs [#441](https://github.com/ashtonian/pkg/issues/441) [#440](https://github.com/ashtonian/pkg/issues/440) [#433](https://github.com/ashtonian/pkg/issues/433) [#431](https://github.com/ashtonian/pkg/issues/431) [#429](https://github.com/ashtonian/pkg/issues/429) [#438](https://github.com/ashtonian/pkg/issues/438) [#436](https://github.com/ashtonian/pkg/issues/436) [#435](https://github.com/ashtonian/pkg/issues/435) [#439](https://github.com/ashtonian/pkg/issues/439) [#437](https://github.com/ashtonian/pkg/issues/437) [#434](https://github.com/ashtonian/pkg/issues/434) [#432](https://github.com/ashtonian/pkg/issues/432) [#426](https://github.com/ashtonian/pkg/issues/426) [#430](https://github.com/ashtonian/pkg/issues/430) [#428](https://github.com/ashtonian/pkg/issues/428) [#425](https://github.com/ashtonian/pkg/issues/425) [#424](https://github.com/ashtonian/pkg/issues/424) [#423](https://github.com/ashtonian/pkg/issues/423) [#422](https://github.com/ashtonian/pkg/issues/422) [#421](https://github.com/ashtonian/pkg/issues/421) [#420](https://github.com/ashtonian/pkg/issues/420) [#419](https://github.com/ashtonian/pkg/issues/419) [#418](https://github.com/ashtonian/pkg/issues/418) [#417](https://github.com/ashtonian/pkg/issues/417) [#413](https://github.com/ashtonian/pkg/issues/413) [#412](https://github.com/ashtonian/pkg/issues/412) [#411](https://github.com/ashtonian/pkg/issues/411) [#410](https://github.com/ashtonian/pkg/issues/410) [#409](https://github.com/ashtonian/pkg/issues/409) [#408](https://github.com/ashtonian/pkg/issues/408) [#407](https://github.com/ashtonian/pkg/issues/407) [#406](https://github.com/ashtonian/pkg/issues/406) [#404](https://github.com/ashtonian/pkg/issues/404) [#403](https://github.com/ashtonian/pkg/issues/403) [#401](https://github.com/ashtonian/pkg/issues/401) [#402](https://github.com/ashtonian/pkg/issues/402) [#400](https://github.com/ashtonian/pkg/issues/400) [#399](https://github.com/ashtonian/pkg/issues/399) [#398](https://github.com/ashtonian/pkg/issues/398) [#397](https://github.com/ashtonian/pkg/issues/397)


### Bug Fixes

* **parse/core:** the shared field walks are read-only ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/filter:** a cursor of another generation is E2082 "unsupported cursor version" whatever its payload holds ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/filter:** a list that matches nothing answers an empty items array ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/patch:** a patch never writes the caller's row, nor a parent it embeds by pointer ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/sdk:** PatchInput types a document field as a merge document, any subset of its members at every depth ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/sdk:** resource methods work destructured and as callbacks ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse/sdk:** the SDK refuses NaN and infinities in a payload rather than send null ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse:** a resource reads the search from the query parameter discovery advertises ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse:** a resource refuses a read column no row scan can fill ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse:** error text names a type without its struct tags ([19e5c03](https://github.com/ashtonian/pkg/commit/19e5c037e06e3627f58c812a0ef55d739802e7ab))
* **parse:** wave 7, the review's remaining bugs and the deduplication they needed ([#459](https://github.com/ashtonian/pkg/issues/459)) ([59aa60f](https://github.com/ashtonian/pkg/commit/59aa60f35076d38d428f4eca93d2b5dd87192aa7)), refs [#454](https://github.com/ashtonian/pkg/issues/454) [#446](https://github.com/ashtonian/pkg/issues/446) [#453](https://github.com/ashtonian/pkg/issues/453) [#455](https://github.com/ashtonian/pkg/issues/455) [#443](https://github.com/ashtonian/pkg/issues/443) [#448](https://github.com/ashtonian/pkg/issues/448) [#452](https://github.com/ashtonian/pkg/issues/452) [#445](https://github.com/ashtonian/pkg/issues/445) [#447](https://github.com/ashtonian/pkg/issues/447) [#449](https://github.com/ashtonian/pkg/issues/449) [#456](https://github.com/ashtonian/pkg/issues/456) [#444](https://github.com/ashtonian/pkg/issues/444) [#451](https://github.com/ashtonian/pkg/issues/451)


### Performance Improvements

* **parse:** give each provider its own module, and require no driver in parse ([#465](https://github.com/ashtonian/pkg/issues/465)) ([abe3f93](https://github.com/ashtonian/pkg/commit/abe3f9363d6196c39728635deedecf3ae43ed132)), refs [#450](https://github.com/ashtonian/pkg/issues/450)

## [0.18.0](https://github.com/ashtonian/pkg/compare/parse/v0.17.1...parse/v0.18.0) (2026-11-23)


### ⚠ BREAKING CHANGES

* **parse:** PrimaryKey takes one or more columns, and NewResource refuses a key column of no scalar type (a document, array, geometry or opaque column). Resource.Key returns parse.Key (core.Key, a value per key column); PrimaryKeyColumn is PrimaryKeyColumns; RowUpdate.Key, UpdateBatchChunk.Keys, CheckCurrent, IncludeQueries, RelationStatements and Reread take parse.Key values. filter.ResourceSchema.PrimaryKey is a []string, and filter.Keyset takes its tie-breakers variadically: Keyset(sort, keys...).
* **parse:** HasMany and BelongsTo are generic over KeyColumns, References is variadic, Junction.Source and Junction.Target are []string, and Through is generic. core.RelationSchema replaces SourceColumn, TargetColumn, PrimaryKey, TargetKey and OwnerKey() with SourceColumns, TargetColumns, OwnerKey, TargetKeys and OwnerColumns(), and its Check refuses a schema without SourceTypes and TargetTypes, one scalar type per column. filter.FieldSchema.RelatedBy is a list. BuildIncludeQuery, ResolveInclude and patch.RenderRelationOp take owner keys as []core.Key, and patch.RenderRelationOp takes a patch.RelationDialect. patch.RelationOwner.Key is a column list, and patch.RelationPath takes the target key's columns as RelationKey values. A relation:"…" tag needs each owner key column as a field of its struct, and the tagged field must be a slice of target keys.
* **parse:** core.IsKeyType reports every scalar type. Relation joins, key sets, include and facet grouping, membership lookups and update batches compare a key as a filter's $eq compares its type: a decimal by value on both backends, so a stored 1.50 matches 1.5.
* **parse/filter:** IncludeLookup.LookupPairs takes the owner's key columns, and a pair's Owner and Target are a core.Key when the key has several columns. A membership's lookup projects one column. A store answering MembershipLookup, RelationLookup or IncludeLookup answers ProjectKey lookups with a core.Key per row and evaluates LookupOpKeyIn and typed conditions, as filter.MatchLookupRow does.
* **parse/filter:** SQLite decimal $eq, $ne, $in and $nin compare parse_decimal_key, so an expression index on parse_decimal(c) no longer serves them. Index parse_decimal_key(c), followed by the keyset's tie-breaker; it serves ranges, sorts and seeks too.
* **parse/filter:** a terms facet on a json, object, geo, interval, inet or cidr field, a range facet on anything but a scalar number field, a facet tag without the facet capability, and a malformed facet configuration (no ranges, an empty or inverted or non-finite or overlapping range, a terms limit below 1) now fail schema generation, WithPaths or BuildFacetQuery.
* **parse:** an enum on a field or struct member whose values are not strings, an empty plain enum value, and a plain value beginning with a single quote now fail schema generation or read as the quoted form.
* **parse/filter:** a struct with a non-integer order, a sort_default other than asc or desc, more than one sort_default, or a sort_default on an unsortable field no longer generates a schema.
* **parse/filter:** an empty page after a seek reports has_next_page and has_prev_page false where one of them was true.
* **parse/filter:** a WhereIn list binds as one array parameter (PostgreSQL) or JSON array (SQLite), so statement text and arguments change, and a list mixing value types is refused.
* **parse/filter:** a key comparison on a relation two predicates deep is E2074 where it was accepted.
* **parse/filter:** a filter value, search term or cursor key holding U+0000 is E2073 (E2082 for a cursor) where it was accepted.
* **parse/filter:** filter.MatchLike and the memory evaluator no longer match a character with another its Unicode case folding equates but its lower-case does not (ſ and s, ς and σ, µ and μ), and match İ with i.
* **parse/filter:** PostgreSQL path SQL is doc -> 'a' ->> 'b' where it was doc #>> '{a,b}'. An expression index built on the old expression no longer matches the emitted one; rebuild it on filter.FieldExpr.
* **parse:** schema documents list the resource's key and the implied NULL tests; include=&lt;key&gt; is E2083.
* **parse:** SchemaValidator answers a filter, patch or sort on a schema document without that section with E2071, E2076 or E2079 instead of E2078. testdata/filter_conformance.json is an object, and testdata/sdk_wire.json records exchanges.
* **parse:** the example's facets route answers a page parameter with E2067.
* **parse:** a list body's read error is a *parse.BodyReadError. The example's patch routes refuse a body without a JSON patch media type.
* **parse:** a repeated list parameter (filter, sort, cursor, page_size, include_total, include_deleted, search, facets, fields, include) is E2067 instead of reading the first value.
* **parse:** E2078 answers 404. filter.ECodeSchemaNotFound is parse.ECodeSchemaNotFound and leaves filter.Codes(). E2069, core.CodeSQLColumnMissing and patch.ECodeSQLColumnMissing are removed; match patch.ErrSQLColumnMissing. parse.Codes() is sorted.
* **parse:** E2080 and filter.ECodeSQLGenerationFailed / core.CodeSQLGenerationFailed are removed. Invalid policy constraints and membership lookups are no longer *core.ParseError; match filter.ErrPolicyInvalid. filtertest.PolicyCase.Err is an error, not a core.Code.
* **parse:** SchemaRegistry.SchemaHandler, SchemaListHandler, parse.WithErrorHandler and parse.SchemaHandlerOption are removed; use parsehttp.SchemaHandler(reg, ...), parsehttp.SchemaListHandler(reg, ...) and parsehttp.WithErrorHandler. parsehttp.WriteError takes the request, WriteError(w, r, err, opts...), and its hook is func(*http.Request, error). parsehttp.Body is a struct, no longer an alias. A marshalled core.ParseError has no kind member.
* **parse:** a zero MaxDepth, MaxCost, MaxConditions or MaxArraySize selects the default instead of refusing everything (filters) or removing the depth bound (patches). NewResource refuses a negative limit. WithGeneratorOptions adds to earlier generator options instead of replacing them.
* **parse:** error text changes throughout the root package, and the sentinels' own text loses its "parse: " prefix; errors.Is holds for every sentinel. A target key of the wrong type is ErrKeyInvalid instead of a core.ParseError.
* **parse:** RegisterResource returns an error. Registering a name a second time, by type or by resource, is ErrRegistered instead of replacing the first registration. MustRegister panics with an error value.
* **parse:** Resource.Relate returns an error when the resource or the relation's target is a WithPaths view.
* **parse:** filter.ResourceSchema gains Computed; a schema that declares it reads those columns through their expressions in every builder. Resource.ListQuery compiles computed columns as their expressions instead of the stored columns they name.
* **parse:** ListRequest's fields and filter.ParsedFilter's AST, EstimatedCost and ConditionCount are methods, and core.SchemaGenerator.Opts is gone. Schema accessors return copies: customize with CustomizeSchemas. ApplyValidatedPatch, BuildUpdate and BuildUpdateBatch report a hand-built patch as parse.ErrForeign instead of patch.ErrUnparsed.
* **parse:** parsepgx.Update returns parse.UpdateResult[T] instead of []T; read Changed and Unchanged in place of the concatenated rows.

### Features

* **parse/examples/server:** serve schemas(), and log a startup entry at a runtime level ([8b12676](https://github.com/ashtonian/pkg/commit/8b12676a0a1c54c1d3f9c31ab8d6f7994b941098)), refs [#280](https://github.com/ashtonian/pkg/issues/280)
* **parse/filter:** lookups resolved outside SQL take keys of several columns ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse/filter:** SQLite compares decimals by key, so one index serves every decimal predicate ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse/patch:** JSON Patch add, replace and remove on a declared document member compile to SQL ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse/patch:** merge patches into integer- and text-keyed maps ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** a client addresses a row by one path segment per key column, each escaped on its own ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** a facets request is parsed as one ([c8081c6](https://github.com/ashtonian/pkg/commit/c8081c62ac1047e366d63c4cd5797a176c77b06d))
* **parse:** a resource's key is one or more columns of any scalar type ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** enum declares quoted values and holds only on strings, struct-member paths included ([d728270](https://github.com/ashtonian/pkg/commit/d728270359f0def57ef58d0a60688fd8920a3327))
* **parse:** executors for every plan on both backends; Update reports what changed ([1d023cf](https://github.com/ashtonian/pkg/commit/1d023cf1c5483eddd149563c9ab6adfd4df2a731))
* **parse:** keys compare as a filter compares their type ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** patch bodies are read by the package, bounded and by media type ([19a7f4e](https://github.com/ashtonian/pkg/commit/19a7f4e7530692172747b84f5f9f4648ae0e3636))
* **parse:** relations correlate keys of several columns of any scalar type ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** the wire contract is recorded from the handlers, and the corpora are complete ([0d87165](https://github.com/ashtonian/pkg/commit/0d871659708c6be07f3c4fa770c901601d36443e))


### Bug Fixes

* **parse/core:** stored-document members matched by gowalker's Shape.Match; on gowalker v0.9.0 ([#353](https://github.com/ashtonian/pkg/issues/353)) ([8b9b032](https://github.com/ashtonian/pkg/commit/8b9b032c8e23b3c71a377cd480368c45eb1536c1)), refs [#326](https://github.com/ashtonian/pkg/issues/326)
* **parse/examples/server:** a request that runs out of time is 504, one whose client left is not answered ([606a84f](https://github.com/ashtonian/pkg/commit/606a84f34dfc72c324f193cee03435fd1e42162b)), refs [#280](https://github.com/ashtonian/pkg/issues/280)
* **parse/filter:** $ilike's reference lower-cases, as PostgreSQL does ([6f346d1](https://github.com/ashtonian/pkg/commit/6f346d1d6a6ecb6e6e74c32ee44b58b930d55aaf))
* **parse/filter:** a facet is refused where no backend counts it alike ([2d71387](https://github.com/ashtonian/pkg/commit/2d71387f33fd6957d9d58060f1b6651cb854b847))
* **parse/filter:** a lookup's WhereIn list binds as one set parameter ([4988135](https://github.com/ashtonian/pkg/commit/4988135d4b4163fd7fa7c3df20462c985602168c))
* **parse/filter:** a negative start parameter is a build error, not a panic ([add84de](https://github.com/ashtonian/pkg/commit/add84de16b29e700dde0b36c3f2b914427464760)), refs [#281](https://github.com/ashtonian/pkg/issues/281)
* **parse/filter:** a path member's length cap is one constant the pattern, error and guide state ([2c373ab](https://github.com/ashtonian/pkg/commit/2c373ab35f4c9bf8ad1cd0a673e54606365954fb)), refs [#281](https://github.com/ashtonian/pkg/issues/281)
* **parse/filter:** a relation key comparison counts toward MaxRelationDepth ([b2eee29](https://github.com/ashtonian/pkg/commit/b2eee2934d1f304f65c4e73163c86e4e0e09d222))
* **parse/filter:** a request string holding U+0000 is refused at parse ([fa1fdef](https://github.com/ashtonian/pkg/commit/fa1fdef5868175cda033d34f9b569c8db9ec7211))
* **parse/filter:** an empty page reports no direction ([1efd9eb](https://github.com/ashtonian/pkg/commit/1efd9ebb5ca1832db6f4f12a26bda643b383d485))
* **parse/filter:** each relation facet joins on its own relation's owner key ([a8db96d](https://github.com/ashtonian/pkg/commit/a8db96daedbd1f7b9620a17f6681f213cc8d910d)), refs [#281](https://github.com/ashtonian/pkg/issues/281)
* **parse/filter:** every relative-time token of a request resolves at one instant ([9e3fdfc](https://github.com/ashtonian/pkg/commit/9e3fdfc46f2401a8e7cb936a6d2725251cc6c856)), refs [#281](https://github.com/ashtonian/pkg/issues/281)
* **parse/filter:** PostgreSQL reads every path segment as an object key ([115e06d](https://github.com/ashtonian/pkg/commit/115e06dcf40f2a27181457db79a7cb03aa1bb650))
* **parse/filter:** schema generation refuses an order or sort_default it would ignore ([ae275d6](https://github.com/ashtonian/pkg/commit/ae275d632d8d98cab9d36ad7f12cd3961c5e8dc3))
* **parse:** a ParseError is only ever the request's fault ([cebf6cf](https://github.com/ashtonian/pkg/commit/cebf6cf40324d76c9df1c1fdf22d8f1dafcedd7d))
* **parse:** a query string that does not decode, or a list parameter given twice, is refused ([c7ec7e8](https://github.com/ashtonian/pkg/commit/c7ec7e8e28db586da789c5bbd94690e2a4d1d08f))
* **parse:** a WithPaths view declares no relations and is no relation's target ([ec220fd](https://github.com/ashtonian/pkg/commit/ec220fd2b857df8a0ce5ea5ac95c06095bf1cd28))
* **parse:** lookups resolved outside SQL compare decimals by value, as SQL does ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** one error prefix shape; a target key of the wrong type is a key error ([3eef892](https://github.com/ashtonian/pkg/commit/3eef8922319a96b33dfeb480be811a40efde6e1b))
* **parse:** parser limits have one rule, read alike by filters and patches ([8b313fe](https://github.com/ashtonian/pkg/commit/8b313fe479c0948cc5bf952573200fd2ab1b0a5e))
* **parse:** register each name once; Register[T] is for schema-only types ([ab55f2a](https://github.com/ashtonian/pkg/commit/ab55f2a0d5d451fac0f8911dd9a4347d41cf187e))
* **parse:** seal request values to the resource that parsed them; schemas are fixed at construction ([ad220ab](https://github.com/ashtonian/pkg/commit/ad220ab7d9986d8b69346c76f012c1bc289cb801))
* **parse:** the code table is the catalog, and every code answers its own status ([b56d2ec](https://github.com/ashtonian/pkg/commit/b56d2ec45885602fa5c5214def4e138f23f94bb3))
* **parse:** the parse module requires no CLI or config module; the example server is a module of its own ([93f6612](https://github.com/ashtonian/pkg/commit/93f6612344bd50a28f38e42f48ba83ed96f0f8b1))
* **parse:** the schema document lists exactly what the filter parser accepts ([bff37e2](https://github.com/ashtonian/pkg/commit/bff37e25fde537cc38482438311eac22afe137cc))


### Code Refactoring

* **parse:** parsehttp is the one net/http adapter ([3b6aa4a](https://github.com/ashtonian/pkg/commit/3b6aa4a0f5033e94aa1195bd04d35bd435d9752e))
* **parse:** resolve computed columns when SQL is built ([7333813](https://github.com/ashtonian/pkg/commit/7333813b5849d693baf3df8e4adcac01c31d8eeb))

## [0.17.1](https://github.com/ashtonian/pkg/compare/parse/v0.17.0...parse/v0.17.1) (2026-11-22)


### Bug Fixes

* **config, parse:** error text leaves tag values out; config compiles a type once and checks reload tags on gowalker's declared-view walk; on gowalker v0.8.0 ([#349](https://github.com/ashtonian/pkg/issues/349)) ([f6a39ca](https://github.com/ashtonian/pkg/commit/f6a39ca1c551cfeeeeb625851c58161e700fd48d)), refs [#302](https://github.com/ashtonian/pkg/issues/302) [#303](https://github.com/ashtonian/pkg/issues/303) [#304](https://github.com/ashtonian/pkg/issues/304) [#305](https://github.com/ashtonian/pkg/issues/305) [#315](https://github.com/ashtonian/pkg/issues/315)

## [0.17.0](https://github.com/ashtonian/pkg/compare/parse/v0.16.0...parse/v0.17.0) (2026-11-22)


### ⚠ BREAKING CHANGES

* **parse:** raw OR policies held to the tenant floor, patch policy judged by what is written, SDK or() disjoins and reaches the schema routes ([#345](https://github.com/ashtonian/pkg/issues/345))
* **parse:** schema generation, and so NewResource, refuses a struct whose walked fields carry such a key, such as filter_op, minItems or a router's path beside paths. Correct the key, or name another library's with core.WithForeignTagKeys.
* **parse:** a document type with a struct tag reflect cannot read whole, or one that repeats a key, is refused by JSONFieldsOf, and validating a stored document of that type returns the error, as a row type with such a tag already is refused.

### Features

* **parse:** document members on gowalker's WithJSONFields and misspelt tag keys refused; config on gowalker's matcher ([#300](https://github.com/ashtonian/pkg/issues/300)) ([35cc7f0](https://github.com/ashtonian/pkg/commit/35cc7f0911b70804f2db1960441780db1138cf63))


### Bug Fixes

* **parse:** raw OR policies held to the tenant floor, patch policy judged by what is written, SDK or() disjoins and reaches the schema routes ([#345](https://github.com/ashtonian/pkg/issues/345)) ([b479e85](https://github.com/ashtonian/pkg/commit/b479e85321d58fb619820dca3a56ee97ac2b1320))

## [0.16.0](https://github.com/ashtonian/pkg/compare/parse/v0.15.0...parse/v0.16.0) (2026-11-22)


### ⚠ BREAKING CHANGES

* two fields the field-name tag hides that share a column are refused as two fields with one column at any depth. Before, one declared alike deeper than the other was dropped from the walk without a word, and two at one depth failed with a message about hidden fields.
* **parse/core:** one number grammar, document naming as encoding/json does, core.go split, and the defects on those seams ([#296](https://github.com/ashtonian/pkg/issues/296))

### Features

* gowalker names every member encoding/json writes and checks tag-key spelling; parse and config on gowalker v0.6.0 ([#298](https://github.com/ashtonian/pkg/issues/298)) ([b505c00](https://github.com/ashtonian/pkg/commit/b505c0025d65e5fb7299f6faee7acbbd3bb26781)), refs [#288](https://github.com/ashtonian/pkg/issues/288)


### Bug Fixes

* **parse/core:** one number grammar, document naming as encoding/json does, core.go split, and the defects on those seams ([#296](https://github.com/ashtonian/pkg/issues/296)) ([27e34f3](https://github.com/ashtonian/pkg/commit/27e34f30d4082e32488244084fc9a8860a9f5141))

## [0.15.0](https://github.com/ashtonian/pkg/compare/parse/v0.14.0...parse/v0.15.0) (2026-11-22)


### ⚠ BREAKING CHANGES

* **parse:** parse_decimal, parse_decimal_key and parse_decimal_float32 read a BLOB as NULL, so a filter treats a decimal stored as a BLOB (bound from a Go []byte) as missing. Store decimals as TEXT. On SQLite, an index on any of the three over a column holding BLOBs answers with other rows than a scan until it is rebuilt: [convert the BLOBs and REINDEX](https://github.com/ashtonian/pkg/blob/main/parse/parsesqlite/README.md#upgrading-across-a-change-in-results).
* **parse:** parse requires pgx v5.13.0, whose pgx.BatchResults has a Tx() method; a test double of parsepgx.Querier must return a BatchResults that implements it.
* **parse:** a field tagged json:",string" takes its filter operands, merge-patch members and JSON Patch values as JSON strings holding the value. Clients that sent bare numbers or booleans for such a field are refused (E2073 for filters, E2077 for patches). A json:",string" member of a struct document can no longer be declared a filter, element or sort path; drop the option or declare the member a string.
* **parse:** a PostgreSQL timestamp facet bucket is keyed by the canonical text (2026-01-02T01:04:05.500000000Z) instead of the session's timestamptz text. SQLiteDialect.MarshalValue returns a timestamp's canonical text instead of the time.Time, and SQLite rows the application writes itself must store that text (core.FormatTimestamp).
* **parse:** filter.PathValue returns an error for an element path (a field of FieldSchema.Elements). Read it on a decoded element with filter.ElementRow{Element: e}.Value(field), or evaluate the condition with filter.Evaluate(condition, filter.ElementRow{Element: e}).
* **parse:** SQLite geo filters call parsesqlite's functions. A connection without them fails with "no such function: parse_geo_distance" (or parse_geo_in_box, parse_geo_covered_by). Register them with parsesqlite.Register, or with another driver through GeoDistance, GeoInBox and GeoCoveredBy. SQLite $near now measures the ellipsoid and no longer agrees with the spherical distance to within 0.5%.
* **parse:** filter.DialectFromDSN returns ErrUnknownDSN for a bare SQLite name (app.db, data/app.db), for //host/… and for a one-segment /name.db, where it returned SQLiteDialect. Write the path as ./app.db, an absolute path or a file: URI.
* **parse:** filter.DialectFromDSN returns ErrUnknownDSN for a DSN without a URL scheme whose name holds = or @, where it returned SQLiteDialect when the name ended in .db. Construct filter.SQLiteDialect{} for such a path.
* **parse:** a governed list's relation predicates, counts, facets and includes read each row's own tenant's related rows instead of Scope.Tenant's, and Scope.Tenant is ignored when Governance is set on a resource with a tenant column.
* **parse:** filter.DialectFromDSN returns ErrUnknownDSN for cockroach://, crdb:// and any non-SQLite scheme whose path ends in .db, where it returned PostgresDialect or SQLiteDialect. Construct the dialect directly to keep compiling for such a connection; CockroachDB is not supported.
* **parse:** a list request whose fields names no field of the response is E2071 instead of being accepted.
* **parse:** a resource that facets, filters, searches or relates by a column ReadColumns leaves out, or filters by a db:"-" field, now fails at construction. Read the column, or name it in QueryOnlyColumns for filters, search and relations that only filter.
* **parse:** @ashtonian/parse requires Node.js 22.13 or later.
* **parse:** Resource.Columns returns ([]string, error) instead of []string: a dialect a computed column's expression refuses is an error. ReadExpr takes a ColumnExpr, func(filter.Dialect) (string, error), instead of an SQL string; parse.SQL(sql) wraps a string every dialect reads alike.
* **parse:** SQLColumnMapper.MapColumn receives the field's column (display_name for `json:"displayName"`, or the db tag's name) instead of its external name, and the column tag and ColumnConvention apply before the mapper rather than being ignored.
* **parse:** a policy naming a request field whose name is another field's column is refused with filter.ErrAmbiguousPolicyField instead of resolving to the request field; name the request field's column instead. Resource.Relate refuses a relation named like a column of the owner or like a field without the filter capability.
* **parse:** filter.RepositoryScope.TenantID and the tenantID parameter of filter.BuildBaseConstraints are now any, the tenant key in its column's type. NewResource refuses a TenantColumn whose field is not a string, a UUID or an integer.

### Features

* **parse:** accept a list request as a POST JSON body ([#202](https://github.com/ashtonian/pkg/issues/202)) ([68a7ed3](https://github.com/ashtonian/pkg/commit/68a7ed3072ccd158f395cae4c3bfef63b6a5bae2)), refs [#201](https://github.com/ashtonian/pkg/issues/201)
* **parse:** answer parse errors whole, without details JSON cannot hold ([#265](https://github.com/ashtonian/pkg/issues/265)) ([a4f1e18](https://github.com/ashtonian/pkg/commit/a4f1e18d1b990202c64b26f57f6502823d2ded5f)), refs [#264](https://github.com/ashtonian/pkg/issues/264)
* **parse:** bind Scope.Tenant as the tenant column's type ([#198](https://github.com/ashtonian/pkg/issues/198)) ([f2fb1a1](https://github.com/ashtonian/pkg/commit/f2fb1a1281793143ccec45a229e842c40562de83)), refs [#196](https://github.com/ashtonian/pkg/issues/196)
* **parse:** evaluate geo filters in memory and on SQLite as PostGIS does ([#258](https://github.com/ashtonian/pkg/issues/258)) ([bd36d29](https://github.com/ashtonian/pkg/commit/bd36d290ba78fef1f1f20eccf9a745b16b2e748b)), refs [#219](https://github.com/ashtonian/pkg/issues/219) [#220](https://github.com/ashtonian/pkg/issues/220)
* **parse:** let policy constraints name columns requests cannot filter ([#199](https://github.com/ashtonian/pkg/issues/199)) ([008ebee](https://github.com/ashtonian/pkg/commit/008ebeea21d8acec748ec0f36f83b71fc345b6e3)), refs [#197](https://github.com/ashtonian/pkg/issues/197)
* **parse:** read computed columns through declared SQL expressions ([#200](https://github.com/ashtonian/pkg/issues/200)) ([9217002](https://github.com/ashtonian/pkg/commit/92170020b5cbff41f8e7b31c0c71fdc381d5c049)), refs [#195](https://github.com/ashtonian/pkg/issues/195)
* **parse:** read RFC 9457 errors, scope schema aborts per caller and test the SDK's Node floor ([#245](https://github.com/ashtonian/pkg/issues/245)) ([43a50d7](https://github.com/ashtonian/pkg/commit/43a50d7966f0faabd53fdb4b2e0ba8892d451997)), refs [#225](https://github.com/ashtonian/pkg/issues/225) [#223](https://github.com/ashtonian/pkg/issues/223) [#222](https://github.com/ashtonian/pkg/issues/222)
* **parse:** refuse repeated cursor members, require pgx v5.13.0, DSN-only PostgreSQL tests and parsesqlite's function table ([#287](https://github.com/ashtonian/pkg/issues/287)) ([d1953fb](https://github.com/ashtonian/pkg/commit/d1953fb8e24954116f83c855eef85ab18fd30251)), refs [#276](https://github.com/ashtonian/pkg/issues/276) [#213](https://github.com/ashtonian/pkg/issues/213)
* **parse:** report schema discovery encoding and write errors ([#255](https://github.com/ashtonian/pkg/issues/255)) ([ed9ebae](https://github.com/ashtonian/pkg/commit/ed9ebaee23bb54da92127e2c5d54e45a54aba16f)), refs [#215](https://github.com/ashtonian/pkg/issues/215)
* **parse:** take json:",string" fields in their wire form, with schema, Go client and TS SDK parity ([#262](https://github.com/ashtonian/pkg/issues/262)) ([c6b2466](https://github.com/ashtonian/pkg/commit/c6b246605a98bd12b36aad962e1194316d207a62)), refs [#205](https://github.com/ashtonian/pkg/issues/205)


### Bug Fixes

* **parse:** describe parse through this repository's code and refuse private references ([#257](https://github.com/ashtonian/pkg/issues/257)) ([f8e8ee7](https://github.com/ashtonian/pkg/commit/f8e8ee7513b96575b9d45a623578f5d9424bcf7b))
* **parse:** fail an Unsupported conformance case on any error but its refusal ([#250](https://github.com/ashtonian/pkg/issues/250)) ([09b2507](https://github.com/ashtonian/pkg/commit/09b2507273e25314aae0a473f7705e16b81c0cc1)), refs [#211](https://github.com/ashtonian/pkg/issues/211)
* **parse:** hold a governed list's relations to each row's tenant ([#254](https://github.com/ashtonian/pkg/issues/254)) ([9fe6cd0](https://github.com/ashtonian/pkg/commit/9fe6cd003fac3fc2c16844018ba48dda9038c048)), refs [#204](https://github.com/ashtonian/pkg/issues/204)
* **parse:** hold facets, filters, search and relations to the read set ([#248](https://github.com/ashtonian/pkg/issues/248)) ([cc1525e](https://github.com/ashtonian/pkg/commit/cc1525e11a1209949633785ab44362df9ba867a7)), refs [#203](https://github.com/ashtonian/pkg/issues/203)
* **parse:** key timestamp facets by the canonical instant on every backend ([#259](https://github.com/ashtonian/pkg/issues/259)) ([93aa206](https://github.com/ashtonian/pkg/commit/93aa2061b8727805ae876e16e8d0e4876c755d80))
* **parse:** one definition per repeated literal; mark element fields structurally ([#272](https://github.com/ashtonian/pkg/issues/272)) ([1bb94c1](https://github.com/ashtonian/pkg/commit/1bb94c1205df3285b76a10fed7735b84802c9f1b))
* **parse:** read a DSN as SQLite only in a form no other driver takes ([#256](https://github.com/ashtonian/pkg/issues/256)) ([6dd5d32](https://github.com/ashtonian/pkg/commit/6dd5d329ceffda3b1bfcf4a73ae4ee68855d1547))
* **parse:** read array elements through filter.ElementRow, not PathValue ([#253](https://github.com/ashtonian/pkg/issues/253)) ([bc94aa8](https://github.com/ashtonian/pkg/commit/bc94aa826e0ab4bf9d2a115ea12bb69d8149927c))
* **parse:** refuse CockroachDB DSNs and keep DSNs out of their errors ([#251](https://github.com/ashtonian/pkg/issues/251)) ([25e291b](https://github.com/ashtonian/pkg/commit/25e291b514279a582a37030256598a47915c74e6)), refs [#208](https://github.com/ashtonian/pkg/issues/208)
* **parse:** refuse unknown fields names and document the field mask ([#252](https://github.com/ashtonian/pkg/issues/252)) ([1142f78](https://github.com/ashtonian/pkg/commit/1142f78e64d4868f36cf5f5001ecc6b90920f28a))

## [0.14.0](https://github.com/ashtonian/pkg/compare/parse/v0.13.0...parse/v0.14.0) (2026-11-17)


### ⚠ BREAKING CHANGES

* **parse:** canonical value types for TIME, INTERVAL, INET, CIDR and MACADDR ([#187](https://github.com/ashtonian/pkg/issues/187)): a column declared core.SQLInterval or core.SQLIntervalArray reads as ISO 8601 text (P1DT2H) where it read the session's IntervalStyle text (1 day 02:00:00).

### Features

* **parse:** canonical value types for TIME, INTERVAL, INET, CIDR and MACADDR ([#187](https://github.com/ashtonian/pkg/issues/187)) ([35bda0a](https://github.com/ashtonian/pkg/commit/35bda0a620357e371b3d68c36844edef74506cd3)): core.LocalTime, core.Interval, core.Inet, core.CIDR and core.MACAddr, one canonical text each on SQLite and PostgreSQL; an interval filter compares canonical text, so P30D does not match P1M; interval, inet and cidr fields cannot be facets

## [0.13.0](https://github.com/ashtonian/pkg/compare/parse/v0.12.0...parse/v0.13.0) (2026-11-09)


### ⚠ BREAKING CHANGES

* **parse:** order terms facet ties on numbers by value ([#154](https://github.com/ashtonian/pkg/issues/154)): FacetBuckets takes the facet's *FieldSchema instead of its *FacetSchema; pass the field (nil is a terms facet of strings).
* **parse:** key numeric facet terms by canonical decimal text ([#157](https://github.com/ashtonian/pkg/issues/157)): numeric facet keys change text (10.0 is 10, 1e+21 is 1000000000000000000000). SQLite facets of float fields call parse_decimal_float32, which parsesqlite.Register now registers; a driver registering parse's functions itself must add DecimalFloat32.

### Features

* **parse:** export keyset ORDER BY and seek rendering ([#161](https://github.com/ashtonian/pkg/issues/161)) ([276f48a](https://github.com/ashtonian/pkg/commit/276f48ae66e0fb4495474ac817617176147cfcbb)), closes [#160](https://github.com/ashtonian/pkg/issues/160)
* **parse:** facet the rows of a caller FROM clause (WithFacetFrom) ([#159](https://github.com/ashtonian/pkg/issues/159)) ([b091770](https://github.com/ashtonian/pkg/commit/b091770e7b1c1cd14435bc9dad01763f4d823c79)), closes [#158](https://github.com/ashtonian/pkg/issues/158)
* **parse:** read a document decoded once with filter.Document ([#164](https://github.com/ashtonian/pkg/issues/164)) ([098bb0d](https://github.com/ashtonian/pkg/commit/098bb0d04a741f7a90aa4caf10bd69f57b5fdfe0)), closes [#163](https://github.com/ashtonian/pkg/issues/163)

### Bug Fixes

* **parse:** bind an array $contains list as one set ([#152](https://github.com/ashtonian/pkg/issues/152)) ([e3093f7](https://github.com/ashtonian/pkg/commit/e3093f725d671d98d0d83cedd37b91a53b890675)), closes [#151](https://github.com/ashtonian/pkg/issues/151)
* **parse:** key numeric facet terms by canonical decimal text ([#157](https://github.com/ashtonian/pkg/issues/157)) ([f957fef](https://github.com/ashtonian/pkg/commit/f957fef5fcc1c365053f6b84048b6b39a8eab112)), closes [#155](https://github.com/ashtonian/pkg/issues/155)
* **parse:** order terms facet ties on numbers by value ([#154](https://github.com/ashtonian/pkg/issues/154)) ([05f3d54](https://github.com/ashtonian/pkg/commit/05f3d540ba3947c9a80fa442c046146549b1f639)), closes [#153](https://github.com/ashtonian/pkg/issues/153)

## [0.12.0](https://github.com/ashtonian/pkg/compare/parse/v0.11.0...parse/v0.12.0) (2026-11-09)


### ⚠ BREAKING CHANGES

* **parse:** compare SQLite decimals exactly through registered functions ([#149](https://github.com/ashtonian/pkg/issues/149)): a SQLite database that filters, sorts or facets a decimal field must call parsesqlite.Register before it opens a connection; otherwise the statement fails with "no such function: parse_decimal". Declare decimal columns TEXT to hold every decimal exactly. Dialect has two new methods.

### Features

* **parse:** bind $in / $nin as one parameter and compare jsonb paths by containment where exact ([#148](https://github.com/ashtonian/pkg/issues/148)) ([89f7bdd](https://github.com/ashtonian/pkg/commit/89f7bddb844386c02ace9335e9ac401030d5e36d)), closes [#142](https://github.com/ashtonian/pkg/issues/142)
* **parse:** compare SQLite decimals exactly through registered functions ([#149](https://github.com/ashtonian/pkg/issues/149)) ([1392480](https://github.com/ashtonian/pkg/commit/13924801dcbbd9a1dfdf0459bddf339aa8add2ca)), closes [#144](https://github.com/ashtonian/pkg/issues/144)
* **parse:** evaluate filters outside SQL with the reference evaluator ([#146](https://github.com/ashtonian/pkg/issues/146)) ([6e99df1](https://github.com/ashtonian/pkg/commit/6e99df191e950094d717ade9bd09a7aad8835723)), closes [#145](https://github.com/ashtonian/pkg/issues/145)
* **parse:** filter scalar arrays by element conditions and declare array paths ([#150](https://github.com/ashtonian/pkg/issues/150)) ([bf7e70b](https://github.com/ashtonian/pkg/commit/bf7e70b67debb3f011571f8076b6fb74e6509b70)), closes [#143](https://github.com/ashtonian/pkg/issues/143)

## [0.11.0](https://github.com/ashtonian/pkg/compare/parse/v0.10.1...parse/v0.11.0) (2026-11-08)


### Features

* **parse:** compile bounded varied row update batches ([#139](https://github.com/ashtonian/pkg/issues/139)) ([eb1f4eb](https://github.com/ashtonian/pkg/commit/eb1f4eb7c65ffb8e265c475b98a45fe6094a5f32))

## [0.10.1](https://github.com/ashtonian/pkg/compare/parse/v0.10.0...parse/v0.10.1) (2026-11-06)


### Bug Fixes

* Publish SDK artifacts using an explicit local path so npm 12 does not interpret them as GitHub package references ([#116](https://github.com/ashtonian/pkg/issues/116)).

## [0.10.0](https://github.com/ashtonian/pkg/compare/parse/v0.9.0...parse/v0.10.0) (2026-11-06)

### Features

* Name declared constraints and aggregate independent patch failures in Go and TypeScript while retaining first-error access ([#109](https://github.com/ashtonian/pkg/pull/109)).
* Publish verified SDK packages from immutable releases through GitHub OIDC, with package integrity and fresh registry-consumer checks ([#111](https://github.com/ashtonian/pkg/pull/111)).

## [0.9.0](https://github.com/ashtonian/pkg/compare/parse/v0.8.0...parse/v0.9.0) (2026-11-04)


### Features

* **parse:** expose the default patch operation bound ([dda8ca6](https://github.com/ashtonian/pkg/commit/dda8ca621696dc1955cbe41702a5325e78bb52d0))

## [0.8.0](https://github.com/ashtonian/pkg/compare/parse/v0.7.0...parse/v0.8.0) (2026-11-02)


### Features

* **parse:** SkipUnchanged updates only the rows a patch changes ([2fc0ed9](https://github.com/ashtonian/pkg/commit/2fc0ed98e51c8c9d328a2d805af6df83b9756d0d))

## [0.7.0](https://github.com/ashtonian/pkg/compare/parse/v0.6.0...parse/v0.7.0) (2026-10-29)


### Features

* **parse:** minitems and maxitems bound an array's element count ([646cc80](https://github.com/ashtonian/pkg/commit/646cc804dfb4dc05939c558186a67ed30b3e9305))

## [0.6.0](https://github.com/ashtonian/pkg/compare/parse/v0.5.0...parse/v0.6.0) (2026-10-29)


### Features

* **parse:** Increment moves a version column in the update itself ([8b1187d](https://github.com/ashtonian/pkg/commit/8b1187d601a2ed6c3a53b9a19c5210008e361250))

## [0.5.0](https://github.com/ashtonian/pkg/compare/parse/v0.4.0...parse/v0.5.0) (2026-10-29)


### Features

* **parse:** minlen, maxlen, min and max bound patch values ([0afef95](https://github.com/ashtonian/pkg/commit/0afef9508f532a105c35c3c745006d6b53e215cc))


### Bug Fixes

* **parse:** a null clears a nullable enum field ([59c2f9c](https://github.com/ashtonian/pkg/commit/59c2f9ce0a45847bf0f97c42e0c27e2d4abe4df1))

## [0.4.0](https://github.com/ashtonian/pkg/compare/parse/v0.3.0...parse/v0.4.0) (2026-10-29)


### Features

* **parse:** decimal scalar type ([b9978c7](https://github.com/ashtonian/pkg/commit/b9978c74e95e5ed690e2d58de669f11b20134402))

## [0.3.0](https://github.com/ashtonian/pkg/compare/parse/v0.2.0...parse/v0.3.0) (2026-10-27)


### Features

* **parse:** name each projected column with Resource.ColumnNames ([cc35af3](https://github.com/ashtonian/pkg/commit/cc35af3008ff9437d4708783dfac478a7bfc7fbc))

## [0.2.0](https://github.com/ashtonian/pkg/compare/parse/v0.1.0...parse/v0.2.0) (2026-10-26)


### Features

* **parse:** preserve civil dates across query and SQL boundaries ([f898f6a](https://github.com/ashtonian/pkg/commit/f898f6af9bbccada60c45c2382d15157cd948c90))


### Bug Fixes

* **parse:** preserve nullable civil-date storage and legacy SQLite reads ([e1d6b4b](https://github.com/ashtonian/pkg/commit/e1d6b4b3a3e92fb284d6ab25dc925c32917c2030))

## 0.1.0 (2026-10-25)

### Added

- Strict Resource-based filters, sorting, keyset pages, facets and includes with tenant and policy constraints, typed JSON paths and per-call filter cost budgets.
- Validated merge patches and JSON Patch, explicit JSON/native-array storage, and PostgreSQL/SQLite query and update plans.
- Optional pgx execution with native field mapping, fresh typed JSON decoding, canonical-key validation, SQL NULL handling and transactional relation updates.
- Native error codes and HTTP mapping, versioned schema documents, standard-library-only Go request builders and TypeScript builders with shared conformance corpora.
- PostgreSQL 17/18 and SQLite acceptance, standalone Go module/archive consumers and packed TypeScript package checks.

Go requires 1.27 or later. Pre-1.0 minor releases may change APIs. npm publication is tracked separately from the Go module release.
