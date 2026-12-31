# Typed queries in Go

Generate field handles from your definitions with [quarrygen](../../quarrygen/README.md). A resource's Query builds immutable requests with those handles.

A query is refined by:

- **Where** combines conditions.
- **OrderBy** appends sort keys.
- **Take** sets the page size.
- **After** advances a cursor.
- **Offset** skips rows of a resource that offers [offset paging](lists.md#offset-paging).
- **Include** and **Expand** take generated relation handles.

It is read by:

- **Request** calls the resource's list parser on the client vocabulary's encoded values.
- **Page** executes the sealed request under the supplied scope. It is the read that carries what the query includes and expands.
- **First** returns a row, a found flag and an error. It reads the row alone, with no include or expansion.
- **All** yields rows and errors through a cursor iterator, the rows alone as First does. Each iteration resolves relative filter operands once, and each page rechecks time-dependent scope policies.
- **Count** counts the full matching population with an exact total and a zero-row page. It returns a `RowCount` whose `AtLeast` reports a count the resource's `TotalsUpTo` (10,000 rows by default) stopped at; `Table.Count` with [`UpTo`](gets.md#counts-and-existence) counts past it.
- **Facet** takes a facetable handle and returns typed buckets in the provider's order. The handle's key type is a string, a type that reads its text (`time.Time`, `uuid.UUID`), or one the key decodes into as JSON, such as a number; a key it does not take is an error that names both.
- **Into** takes a projection struct type and selects the columns for its JSON members through the resource's field mask.

What the reads share:

- First, Count and Facet validate any supplied page size and cursor before narrowing or counting the query.
- Typed reads accept list options, including Primary for read-after-write consistency and OneSnapshot for a consistent page with its related rows. A walk opens a snapshot per page when requested.
- Typed reads and their totals follow the resource's tenant declaration, including Global and ErrTenantUnbound.

It writes through:

- **Matching** uses a nonempty query filter as a write target. It refuses a cursor, offset or page size, since filter writes affect the full scoped population. The resource's write limits still apply.
- **Merge** encodes the generated Patch value for the destination's merge-patch parser.

## Keep the catalogs current

Write the catalogs from a small command of the application's own, over the model the server binds, and have the same command check them in CI:

```go
func generate(dir string, check bool) error {
	defs, err := catalogmodel.Define()
	if err != nil {
		return err
	}
	if check {
		err = quarrygen.CheckModel(dir, defs.Model)
		return err
	}
	options := quarrygen.Options{Prune: true}
	err = options.WriteModel(dir, defs.Model)
	return err
}
```

- **The check** changes no file. Its error names each catalog that is stale, missing or orphaned, the last being one whose resource has left the model.
- **`Prune`** has a write remove the orphans, which would otherwise break the build once their row type is gone.

The [server example's generator](../../examples/server/cmd/generate/main.go) is this function behind a `-check` flag. An SDK generated from schema JSON uses the command's `-check` and `-prune` ([check and prune](../../quarrygen/README.md#check-and-prune)).

## Limits

A typed query is the server's own list: `Request`, every read and `Matching` hold it to the schema, but to no set size, condition count, cost or input size ([the server's own lists](lists.md#the-servers-own-lists) names what does hold). An `In` of any number of values, or an `Or` of any number of conditions, runs on a resource with the [default parser limits](../reference/parser-options.md#parser-limits):

```go
page, err := pumps.Query().Where(id.In(ids...)).Take(500).Page(ctx, scope)
```

- The page size is still the resource's at most: `All` walks past it, and [`GetMany`](gets.md#gets) reads rows by their keys whole.
- A handler that builds a query from values a client sent bounds them itself: how many go into an `In`, and how many conditions. A client's filter document goes through `ParseList` or `ParseListInput`, which hold it to the request's limits.
