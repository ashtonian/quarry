# quarry/quarryplan

A resource's requests compiled into the statements its provider would run, without running them, and the scanners for rows of statements an application runs itself. A resource's own methods (`List`, `Get`, `Create`, `Update`, …) compile and run a request in one call. This package is for an application that:

- runs the statements on a connection or in a transaction of its own, beside statements of its own;
- reads its own projection of the resource's table (`ListPlan.Fragment`, `Columns`, `RowScanner`); or
- logs and traces a plan's stages (`Describe`).

```go
plan, err := quarryplan.List(items.Table(), req, scope)
if err != nil {
	return err
}
rows, err := tx.Query(ctx, plan.Page.SQL, plan.Page.Args...)
if err != nil {
	return err
}
defer rows.Close()
scanner, err := quarryplan.NewRowScanner(items)
if err != nil {
	return err
}
var fetched []Item
for rows.Next() {
	item, scanErr := scanner.Scan(rows.Scan)
	if scanErr != nil {
		return scanErr
	}
	fetched = append(fetched, item)
}
err = rows.Err()
if err != nil {
	return err
}
page, err := quarryplan.Page(items, fetched, plan)
```

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryplan). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What a plan is

A plan composes a request as the resource's method composes it: the tenant floor (or governance), soft-delete masking and policy ANDed with the request's filter, the keyset, search, relations and the write's preconditions.

- **Its SQL** is the provider's dialect's, its parameters typed by the catalog the provider's checks have read (`quarry.Provider.Check`).
- **A write plan's statements** run in one transaction, in the order its type documents.
- **Its exported fields** are what the functions and methods that take it back read. A plan whose `Limit`, `Keyset` or `Include` a caller changes pages and includes by the changed values, and a plan a caller builds itself starts from nothing the resource compiled.

Each function takes the resource first, after `ctx` where there is one: `quarryplan.List(items.Table(), req, s)` compiles what `items.List(ctx, req, s)` runs.

- **Functions that read or return rows of `T`** (`Replace`, `Page`, `PagePointers`, `QueryStatement`, `NewRowScanner`, `NewKeyScanner`) take a `*quarry.Resource[T]`.
- **Every other** takes the resource's `*quarry.Table` (`Resource.Table`), which names no row type, so an application holds the tables of several row types together and hands any of them to these functions.

## The plans

| Request | Function | Plan | Guide |
|---|---|---|---|
| List, count | `List`, `Count` | `*ListPlan` | [Lists](../docs/guides/lists.md) |
| Get, exists | `Get`, `Exists` | `*GetPlan` | [Gets](../docs/guides/gets.md#building-a-gets-statements) |
| Create | `Create` | `*CreatePlan` | [Creates](../docs/guides/creates.md#building-a-creates-statements) |
| Update, restore | `Update`, `Restore` | `*UpdatePlan` | [Updates](../docs/guides/updates.md), [patches](../docs/guides/patches.md) |
| Replace | `Replace` | `*ReplacePlan[T]` | [Replaces](../docs/guides/replaces.md#building-a-replaces-statements) |
| Batch update | `UpdateBatch` | `*UpdateBatchPlan` | [Updates](../docs/guides/updates.md) |
| Delete | `Delete` | `*DeletePlan` | [Deletes](../docs/guides/deletes.md#building-a-deletes-statements) |

[Capabilities](../docs/reference/capabilities.md) says which provider compiles each.

### Reads

- **`*ListPlan`** holds `Page`, the `WHERE … ORDER BY … LIMIT` that selects its rows (`Fragment`), `Count`, `Estimate` and `EstimateThreshold`, `Facets`, `Groups`, `Include`, `NoRows`, `Keyset` and `Limit`. `Page` and `PagePointers` turn the rows `Page` fetched into a `*filter.Page`.
- **`*GetPlan`** holds `Rows`, `Keys` and `Include`.
- **`IncludeQueries`** returns the statements that read the related keys a `ReadPlan` (a `*ListPlan` or a `*GetPlan`) includes, for the owner keys of its rows. A nil plan is an error.
- **`Facets`** compiles a facets request into its `*filter.FacetQuery`.
- **`Predicate`** returns the condition every list in a scope filters by, and its arguments, for a statement of the application's own: the tenant or the governance, live rows and the policies, exactly as `List` composes them. Its options (`PredicateOption`) place it: `PredicateStartParam` numbers its placeholders after the statement's own and `PredicateAlias` names the table as the statement does ([a statement of your own](../docs/guides/sqlc.md#a-statement-of-your-own-held-to-a-scope)).
- **`ListQuery`** returns a `*filtersql.ListQuery` builder over the resource's schemas. It takes no `quarry.Scope`, so its statements carry no tenant, no live-rows condition and no policy: add them to the statement yourself ([list query options](../docs/reference/list-query.md#list-query-options)), or use `List` or `Predicate`, which compose them.

### Writes

- **`*CreatePlan`:** `Inserts` (`CreateChunk`), then `Relations` and `Reread` once the inserted keys are known. `HasRelations` and `Admits` say whether those run.
- **`*UpdatePlan`:** `Current` or `Lock`, then `Conflict`, `Owner`, `Relations`, `Touch` and `Reread`, each rendered for the keys the statement before returned. `Writes`, `Assigns`, `MaxRows`, `HasConflict` and `HasRelations` describe it.
- **`*ReplacePlan[T]`:** an `*UpdatePlan` and `Judge`, the check of the members the body named that it does not write against the rows `Current` or `Owner` returned.
- **`*UpdateBatchPlan`:** `Chunks`, each `UpdateBatchChunk`'s `Keys`, `Current` and `Stale`, and `Owners`, each `UpdateBatchOwner`'s `Keys` and statement.
- **`*DeletePlan`:** a soft delete's `Soft` update, or a hard delete's `Lock`, `Pairs` and `Owner`. `Delete` refuses `quarry.RequireAll()` (`quarry.ErrUnsupported`), which only the rows the statements return can answer.

### Describe

`Describe` on each plan returns its `Description`: the operation, the table and the stages in the order the provider runs them, with the Go types of their parameters and never a value or the SQL. Its JSON is `{"operation", "table", "stages"}` ([observe stages](../docs/operations/observability.md)).

## Rows

- **`Columns`, `ColumnNames` and `ColumnSQLType`** are the projection every statement over the resource reads, and the SQL type of each column.
- **`NewRowScanner`** builds a `*RowScanner[T]`, which scans a row of `Columns` into `T` through the resource's row contract.
- **`NewKeyScanner`** builds a `*KeyScanner[T]` for the key columns a write plan's `Lock` returns.
- **`QueryStatement`** runs an application's own `Statement` over `Columns` and returns its rows as `T`.

## Options

A plan takes its dialect, catalog and limits from the resource and its provider. Each function takes the resource's own options (`quarry.CountOption`, `quarry.GetOption`, `quarry.CreateOption`, `quarry.UpdateOption`, `quarry.DeleteOption`), which the [options reference](../docs/reference/options.md) describes. A scanner takes one option of this package's:

| Option | Type | Default | Description |
|---|---|---|---|
| `ScanJSON(columns...)` | `ScanOption` | the resource's declared JSON columns | Columns a `RowScanner` decodes as stored JSON documents where the resource declares none, for a driver that learns them from the result, as the PostgreSQL provider names the columns PostgreSQL reports as json or jsonb |

An `sql.Scanner` column whose type holds a member encoding/json cannot decode (promoted through an unexported embedded pointer) is refused.

## When it fails

- **`quarry.ErrCatalogUnchecked` from a build on CockroachDB:** no `quarry.Provider.Check` has read the resource's tables yet. Call it once every resource is bound, before building.
- **`quarry.ErrForeign`:** the request, patch or filter was parsed by another resource, or by a `WithPaths` view of this one.
- **Rows written that the plan did not judge:** a write plan's statements ran out of order, or outside one transaction. Run them as the plan's type documents, in one transaction, and refuse when `Current` or `Lock` returns more than `MaxRows` rows.

**Metrics and logs:** the package writes none. Log or trace a plan with `Describe`, whose operation and stage names are bounded sets.

## Security

A plan's `Args` are the request's values, bound as parameters, never formatted into its SQL. `Description` holds no bound value and no SQL, so it is safe to log. `Statement` and its `Args` are not, where the values are sensitive.

## Code map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`predicate.go`](predicate.go) | `Predicate`, `PredicateStartParam` and `PredicateAlias` |
| [`resource.go`](resource.go) | `Columns`, `ColumnNames`, `ColumnSQLType` and `ListQuery` |
| [`statement.go`](statement.go) | `Statement` and `Description`, and the conversion of the engine's statements |
| [`list.go`](list.go) | `ListPlan`, `List`, `Count`, `Facets`, `Page`, `PagePointers`, `ReadPlan` and `IncludeQueries` |
| [`get.go`](get.go) | `GetPlan`, `Get` and `Exists` |
| [`create.go`](create.go) | `CreatePlan`, `CreateChunk` and `Create` |
| [`update.go`](update.go) | `UpdatePlan`, `Update`, `Restore`, `UpdateBatchPlan`, `UpdateBatchChunk`, `UpdateBatchOwner` and `UpdateBatch` |
| [`replace.go`](replace.go) | `ReplacePlan` and `Replace` |
| [`delete.go`](delete.go) | `DeletePlan` and `Delete` |
| [`scan.go`](scan.go) | `RowScanner`, `NewRowScanner`, `ScanOption`, `ScanJSON`, `KeyScanner`, `NewKeyScanner` and `QueryStatement` |
| [`plan_test.go`](plan_test.go) | Edits to a plan's exported fields reach the engine; a plan made by hand |
| [`list_internal_test.go`](list_internal_test.go) | `Page` allocates only what the engine's page does |
| [`scan_test.go`](scan_test.go), [`concurrency_test.go`](concurrency_test.go) | A `RowScanner`'s allocations, and its concurrent scans under the race detector |
| [`example_test.go`](example_test.go) | The package's examples, of which the guides quote `ExampleList` and `ExampleListPlan_Describe` |

- **Dependencies.** None beyond the quarry module's own packages. The package holds no state of its own beyond a `RowScanner`'s pool of scan slots.
- **Its own tests** hold what it adds over the engine:

  ```sh
  go test -tags unit ./quarryplan/ ./internal/apitest/...
  go test -race -tags concurrency ./quarryplan/
  ```

  - An edit to a plan's exported fields reaches what the engine reads back (`Describe`, `Page`, `IncludeQueries`).
  - A plan made by hand is refused as another resource's.
  - `Page` allocates nothing beyond the engine's page of the plan it wraps.
  - A `RowScanner` allocates only a row's decoded values.
  - Under the race detector, concurrent scans through one `RowScanner` share no state.
  - The allocation tests build only without the race detector, whose instrumentation allocates.
- **Tests elsewhere.** The plans are compiled, with no database, against each dialect by `internal/apitest` (read, write, wire and build). They are run end to end on SQLite, PostgreSQL and CockroachDB by `internal/corpus`, which each provider's integration tests run (`quarrysql`, `quarrypgx`, `quarrycrdb`), and by `quarrypgx`'s and `quarrycrdb`'s own integration tests. `internal/apitest/build`'s `TestSurface_DeclaresWhatACallerReads` holds each plan type's exported fields to the engine's, by name, order, tag and type.
