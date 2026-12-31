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
- **Page** executes the sealed request under the supplied scope.
- **First** returns a row, a found flag and an error.
- **All** yields rows and errors through a cursor iterator. Each iteration resolves relative filter operands once, and each page rechecks time-dependent scope policies.
- **Count** counts the full matching population with an exact total and a zero-row page. It returns a `RowCount` whose `AtLeast` reports a count the resource's `TotalsUpTo` stopped at.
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

A typed query is read under the limits of a client's request, since `Request` seals it through the same parser. At the [defaults](../reference/parser-options.md), an `Or` of five equalities on an unindexed field is E2061 (its cost is 100, over 50), and a filter of more than 20 conditions is E2089. An `In` costs one condition whatever its size.

Server code that needs a wider filter parses it with `Table.ParseFilterWithCost`, under a budget the server chooses, and gives it to the request:

```go
wide, err := json.Marshal(client.Or(name.Eq("a"), name.Eq("b"), name.Eq("c"), name.Eq("d"), name.Eq("e")))
// …
parsed, err := pumps.Table().ParseFilterWithCost(string(wide), 200)
// …
request, err := pumps.Query().Take(20).Request()
// …
request, err = request.WithFilter(parsed)
// …
page, err := pumps.List(ctx, request, scope)
```

- The budget replaces `WithMaxCost` for that parse alone. The other limits hold, so a filter of more conditions needs the resource's `WithMaxConditions`, which its clients' requests are read under too.
- A write takes the same filter as its target: `quarry.ByFilter(parsed)`.
- Never take the budget from a request.
