# Get, count and check rows

How to read rows by key, count the rows a filter matches and check that one exists, without listing: `Get`, `GetMany`, `GetPartial`, `Count` and `Exists`.

## Gets

A get reads rows by key in exactly the scope a list reads them in, and runs on the list executor: the list of a filter on the keys under the floor a list in the same scope takes, its page the number of keys. It serves an item endpoint in two calls, `ParseGet` and `Get`.

1. `ParseGet(url.Values)` reads `fields`, `include`, `expand` and each expanded relation's `fields[relation]` as `ParseList` reads them, with the same codes: an unknown field is E2071, a relation that is not includable or expandable E2083, a mask of a relation not expanded E2067.
   - A get reads one row by its key, so any other parameter, a list's (`filter`, `sort`, `cursor`, `page_size`, `include_total`, `include_deleted`, `search`, `facets`, `group_by`, `aggregate`, `group_sort`, `group_limit`) or a flat field filter, is E2067 naming it, as is a get parameter given twice.
   - The parameters `AcceptParams` names are the endpoint's own and are skipped.
   - Off HTTP, build a `GetInput` and call `ParseGetInput`.
   - A nil `*GetRequest` reads the row alone, every field and no relations.
2. `Get(ctx, req, key, scope)` reads the row whose key is `key` (one value per key column, in key order) under the scope a list takes: the tenant, or the governance in its place; live rows unless `Scope.IncludeDeleted`; the policy.
   - A key the scope reaches no row for is `quarry.ErrNotFound`, whether no row has it or the scope hides it, and the error does not tell the two apart, so a caller outside the scope learns nothing of the row.
   - A key its columns cannot hold is `ErrKeyInvalid`, the server's mistake.
   - An item route's key text that no key column can hold is `ErrNoSuchKey` from `ParseKey`, which the item routes read each key with, before any read.
   - Answer `ErrNotFound` and `ErrNoSuchKey` as the row not found (404).
3. The row comes back as a `quarry.Row[T]`: `Item`, and what the request includes and expands of it, as a page carries them of its items.
   - `Relations` holds each included or expanded relation's related keys.
   - `Truncated` names the relations cut at their cap (`filtersql.WithMaxIncludePerRelation`, `ExpandLimit`).
   - `Expanded` holds each expanded relation's rows by the related key's text, which `quarry.ExpandedRowsOf[U](row.Expanded, relation)` decodes as `Partial[U]` rows.
   - A row encodes as `Item` alone when it carries none of them, and otherwise as `Item`'s JSON object, its members as `Item`'s encoding wrote them, followed by `_relations`, `_truncated` and `_expanded`, each only when not empty: `GET /devices/d1?include=tags` answers `{"id":"d1","name":"core","_relations":{"tags":["t1","t2"]}}`.
   - `Define` refuses a type with a field that encodes under one of those three members, so a row never holds a member twice, and an `Item` that does not encode as a JSON object cannot carry them.
4. `Get` reads every column whatever the mask names, as `List` does, and the service applies the mask when it writes the response. `GetPartial(ctx, req, key, scope)` reads the row under the mask, as `ListPartial` reads a page: it can select extra key and sort columns internally. The `Partial[T]` in `Row[Partial[T]]` encodes only the fields named by the mask.
5. `GetMany(ctx, req, keys, scope)` reads the rows of any number of keys and answers as one read.
   - `GetResult.Found` holds the rows the scope reaches, in the order their keys were first named, each once.
   - `Missing` holds the keys, as given and each once, that name no row the scope reaches.
   - Two keys the database holds equal, a timestamp's at its precision among them, are one row's.
   - `Relations`, `Truncated` and `Expanded` are the page's, by relation and then the owner's key text.
   - Each statement reads at most the resource's maximum page size of keys (`PageSize`): 2,500 keys of a resource whose maximum is 1,000 are three `page` statements. PostgreSQL and CockroachDB take them in one round trip when the request neither includes nor expands.
   - For a request that expands, a statement also reads no more keys than the expansions' share of `MaxExpandRows` holds one related row each for, and its owners share the rows of that statement alone. An owner in a short last statement may therefore carry more related rows than one in a full statement; `Truncated` names every owner that was cut.
   - Each statement reads the database as it finds it, unless the get asks for `quarry.OneSnapshot()`, which every one of them then reads.
   - Under `quarry.ForUpdate()` each statement locks its rows before the next runs, in the order of the keys. Transactions that lock overlapping sets larger than a page name their keys in one order, or they can deadlock.
   - No keys read nothing.

Where a get reads:

- A get takes `quarry.OneSnapshot()` as a list does, so its row, includes and expansions describe one state of the database ([Providers](integrate.md#providers)).
- On a provider opened with a reader, a get and a list outside a transaction read there, which on a replica may not hold the caller's last write yet; `quarry.Primary()` reads them on the writer ([reader handles](../reference/providers.md#reader-handles)).
- In a transaction (`Resource.In`) it reads the transaction's own writes.
- An observer sees the list's stages (`page`, `include <relation>`, `expand <relation>`) under `OperationGet` ([observe stages](../operations/observability.md)).

### Building a get's statements

`quarryplan.Get(res.Table(), req, keys, scope, opts...)` composes a get or a get of many keys as `Get` and `GetMany` compose it and returns the `*quarryplan.GetPlan` they run, for an application that runs the statements itself. A plan is one statement, so more distinct keys than the resource's maximum page size is `ErrTooManyRows`: plan each page of them, or read them with `GetMany`.

1. `Rows` selects the rows of `Keys` the scope reaches, each at most once, under the floor a list in the scope reads, as the resource's `Columns`; scan them with the resource's `quarryplan.RowScanner` (`quarryplan.NewRowScanner`). `Keys` are the distinct keys as the database holds them, in the order first named, so a key whose row `Rows` does not return is one the scope reaches no row of (`ErrNotFound`, `GetResult.Missing`). A get of no keys has no `Rows` and reads nothing.
2. `quarryplan.IncludeQueries(res.Table(), plan, keys)`, for the keys (`Key`) of the rows `Rows` returned, reads the related keys of each relation in `Include`, the request's includes and `IncludeKeys'`, tenant-scoped as the get was. `quarryplan.IncludeQueries` takes a list's plan or a get's (`quarryplan.ReadPlan`).

More on the plan:

- `Rows` reads every column whatever the request's mask names, as `Get` does.
- Under `quarry.ForUpdate()` it carries the dialect's row lock (`FOR UPDATE` on PostgreSQL and CockroachDB, none on SQLite, whose writer transaction holds other writers off), which holds the rows until the transaction the application runs it in ends.
- A request that expands relations is refused, as `quarryplan.List` refuses one: `Get` reads an expansion's rows itself.
- The other refusals are `Get`'s, before anything is compiled: `ErrTooManyRows`, `ErrKeyInvalid`, `ErrTenantRequired`, `ErrForeign`.
- `quarryplan.Exists(res.Table(), key, scope)` compiles `Exists` the same way: a `quarryplan.GetPlan` whose `Rows` selects the key's columns alone and which includes nothing, described under `observe.OperationExists`.

`Describe` lists the stages in that order, `page` and then an `include` for each relation, under `OperationGet`. On CockroachDB the builders refuse a resource no catalog read has found yet (`ErrCatalogUnchecked`, [the catalog check](../operations/catalog-check.md)).

## Counts and existence

A caller that needs a number or a yes reads no row for it.

- **`Count(ctx, req, scope)`** is the number of rows a list of `req` under `scope` matches: its filter and search, the tenant or governance, live rows unless `Scope.IncludeDeleted`, the policy.
  - It runs the list's count statement (`quarryplan.ListPlan.Count`) without fetching the row page. Even with no filter or search, an exact count still queries the rows visible under the scope.
  - It ignores the request's cursor, sort, page size, facets, groups, field mask, includes and expansions, so `Count` of a page's request equals that page's `total_count`; a nil request counts every row the scope reaches.
  - It returns a `quarry.RowCount`: `N`, `Estimated` and `AtLeast`.
  - `Estimated` is set when a request for `include_total=estimated` is answered with PostgreSQL's estimate as a list's total is ([totals](lists.md#totals)). `quarry.ExactBelow(n)` sets that threshold for one count as for one list, and any other request is counted exactly.
  - `AtLeast` is set when the count stopped at its bound, as the page's `total_count_at_least` is.
  - A parsed request's count reads at most the resource's `TotalsUpTo` rows, 10,000 by default; a nil request's counts every row.
- **`quarry.UpTo(n)`** bounds a count: `Count(ctx, req, scope, quarry.UpTo(n))` reads at most n of the matching rows and returns `min(population, n)`, with `AtLeast` set when it reads n.
  - So a capacity check (does the scope hold n rows yet) costs at most n rows however many it holds and reads `AtLeast`.
  - The count is `SELECT COUNT(*) FROM (SELECT 1 FROM <table> WHERE … LIMIT n) AS bounded`.
  - A bounded count is counted, never estimated, whatever total the request asks for, and an n below 1 is an error before anything runs.
  - `UpTo` replaces the resource's `TotalsUpTo` for this count. `UpTo(math.MaxInt64)` counts every row a parsed request matches.
- **`Exists(ctx, key, scope)`** reports whether `Get` would find the row: false exactly where `Get` is `ErrNotFound`, whether no row has the key or the scope hides it, and `ErrKeyInvalid` and `ErrTenantRequired` as `Get` returns them. It selects the key's columns alone (`SELECT <key columns> FROM <table> WHERE <floor> AND <key>`) and decodes no row. It takes no lock: a guard that must hold the row until its transaction commits reads it with `Get` and `quarry.ForUpdate()`.

Both run where a list and a get run: on the provider's reader outside a transaction, unless `quarry.Primary()` asks for the writer, and in the caller's transaction through `Resource.In`, where they see its own writes.

- `quarryplan.Count` compiles a count, bounded or not, into the `quarryplan.ListPlan` it runs: a plan for no rows whose `Count` (and `Estimate`) are its statements.
- An observer sees a count's `count` stage (and `estimate`) under `observe.OperationCount`, and an existence check's `page` stage of at most one row under `observe.OperationExists` ([observe stages](../operations/observability.md)).
- The list route answers `page_size=0` with a total alone through `Count` ([exchange](../../exchange/README.md)).
