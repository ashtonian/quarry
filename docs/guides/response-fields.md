# Choose response fields

How a request chooses the fields of each row it gets back (`fields`), and how a server adds columns to a resource's rows that its table does not hold.

## Field mask

`fields` (`ListRequest.Fields()`) names the members each item of the page returns, by name under the field-name tag (`json` by default). `ParseList`, `ParseListInput` and `ParseListBody` refuse a name that is no field of the response with E2071 and `{"field": name}` in the details, as they refuse an unknown facet, so `?fields=nmae` fails instead of returning items without the member the client expects.

What a mask may name:

- A field of the response is a field whose column the resource reads, a [computed column](#computed-columns) included, or a field with no column (`db:"-"`, a relation field), which the service fills itself.
- A field the field-name tag hides (`json:"-"`) is no field of the response, and neither is a field whose column `ReadColumns` leaves out, query-only columns included: it is zero in every item.
- The error for either reads as it does for a name the type lacks, so it does not tell a client which fields the server withholds.
- A mask names top-level members; a path into a document is no field.
- `*` alone (`filter.EveryField`) names every field: the request reads and answers as one without a mask, and `ListRequest.EveryField` and `GetRequest.EveryField` report it. A name beside it is E2067. A server that leaves out of its answers the fields a caller may not read refuses this request instead of leaving one out, so a client that sends it can rely on every member. quarry hides no field by caller, so its own routes always answer it.
- An expanded relation's rows take a mask of their own, `fields[<relation>]`, naming the target resource's response fields, which the list's `fields` does not narrow. Its rows read only those columns and the target's key, under `List` and `ListPartial` alike ([expand related rows](related-rows.md#expand-related-rows)).

`ListPartial(ctx, req, scope)` reads the page under the mask.

What it reads:

- Its `SELECT` reads the columns of the fields the mask names and the ones the page needs whatever the mask names: the key, which the includes are read for, and the sort's columns, which the cursors are minted from. Of the sort's columns it reads a computed column through its expression, as `Columns` reads it, and a document whose member the sort orders by whole.
- A field with no column adds none.
- Without a mask every column is read and every field carried.

What it returns:

- It returns `*filter.Page[quarry.Partial[T]]`, whose cursors, total, includes, expanded rows and facets are the ones `List` returns for the request.
- Each item's `Item` is the row as its selected columns hold it, and the item carries the fields the mask names: `Has(field)` reports one, and `Fields()` lists them.
- The item encodes (`MarshalJSONTo`, and `MarshalJSON` for an encoder that calls only that) as `Item` does under `encoding/json`, narrowed to the members those fields encode as.
- A field the mask leaves out is absent rather than a zero value the row does not hold: its column is not read, so `Item` holds its zero value, which the item does not carry.
- `Item` holds the key and the sort's columns too, read for the page; they are carried only when the mask names them.

The list route (`exchange.Routes`) lists a request with a mask this way, and the binding writes the partial page as it encodes; quarry's tests hold its bytes to the `List` page of the same request with each item narrowed to the mask. A wide row read under a narrow mask is several times cheaper, and an unmasked `ListPartial` costs what `List` does, since each item encodes straight into the page's encoder ([cost](../operations/indexes.md)).

`List` reads every column the resource reads whatever the mask names, and the plan's `Page` statement selects them all: `Page(rows, plan)` returns whole items, and the service applies the mask, dropping the members it leaves out when it writes the response. An empty mask returns every field.

- A service that answers a `List` page under the request's mask keeps, of each item, the members `encoding/json` writes for the masked fields, as its encoder wrote them, and the cursors, total, includes, expanded rows and facets of the unmasked page, which is what `ListPartial`'s page encodes as.
- `ListRequest.FieldMembers` names those members: the mask itself under the default `json` field-name tag, and under another tag the `json` names of the same struct fields, without a field `encoding/json` does not write.
- A service that encodes its response another way narrows its items by `Fields()` or `Partial.Has` itself.

The schema document lists the names a mask may hold (`mask.fields`), sorted, so a client checks a mask before it sends it; the TypeScript client's `validateBeforeSend` refuses any other with E2071, as the server does.

## Computed columns

A row often carries a value no column of its table holds: a count of related rows, a many-to-many's keys as an array, a nullable column read as text.

Declare it with `quarry.ReadExpr(column, expr)`, where `expr` is a `quarry.ColumnExpr` — `func(filtersql.Dialect) (string, error)` — returning the column's trusted SQL for one dialect, or an error for a dialect it cannot serve. `quarry.SQL(sql)` is the expression every dialect reads alike. A resource is declared once, before any dialect is known, and serves each dialect through that dialect's expression:

```go
var accounts = quarry.MustNew[Account](provider, "accounts",
	quarry.TenantColumn("tenant_id"),
	quarry.ReadExpr("member_count", quarry.SQL("SELECT count(*) FROM memberships m WHERE m.account_id = accounts.id")),
	quarry.ReadExpr("group_ids", func(d filtersql.Dialect) (string, error) {
		kind := filtersql.KindOf(d)
		switch kind {
		case filtersql.KindPostgres:
			return "array(SELECT g.group_id FROM account_groups g WHERE g.account_id = accounts.id ORDER BY g.group_id)", nil
		case filtersql.KindSQLite:
			return "SELECT json_group_array(group_id) FROM (SELECT g.group_id FROM account_groups g WHERE g.account_id = accounts.id ORDER BY g.group_id)", nil
		}
		return "", filtersql.ErrUnsupportedDialect
	}),
)
```

- `Columns()` selects the column as `(sql) AS column`, composed with a declared `ColumnType` read cast, so `plan.Page`, an update's `RETURNING` and `quarryplan.QueryStatement` scan it into the column's field by name.
- The column's `filter`, `sort`, `facet` and `search` tags compile against the expression in `quarryplan.List`, `quarryplan.Update` and `quarryplan.UpdateBatch`.
  - So does a server policy that names the column ([policy fields](policies.md#policy-fields)), on the resource's own statements and as a relation's target (`Scope.Related`), a hidden or unfilterable column included.
  - A cursor reads a computed sort key's value from the column's field.
  - Every other part of the statement, such as a sort's collation, follows the provider's dialect.
- An update that changes relations runs `Owner` before the relation statements, so a computed column over a relation's pairs reads them as they were; `Update` reads the rows again once the statements have run.
- `New` refuses a provider whose dialect an expression refuses, or answers with empty SQL, so no statement of the resource can fail on it later. The error names the table, the column and the dialect, and wraps the expression's own error, as the example after this list shows.
- `New` refuses, whatever the dialect, a computed column that is not a column of T or not read (`ReadColumns`), that is the key, tenant or deleted column, that a patch path writes, or that declares document paths or element members, and a `relation` tag correlating on one.
  - `NewModel` refuses a relation correlating on one.
  - `Resource.WithPaths` refuses a request's path into one.
  - `quarryplan.Update` and `quarryplan.UpdateBatch` refuse a `Stamp`, `StampSQL` or `Increment` of one.
- A relation to the resource filters by its computed columns too.
  - The owner's build compiles the relation's filter, at any depth, the target's policy (`Scope.Related`) and the relation's facets, includes and membership changes against each target's expressions.
  - A model binds the target on the owner's provider, so its expressions are that provider's dialect's, and one the dialect refuses fails `Model.Bind`.
  - Where the statement reads the target under an alias of its own, an expression naming the table cannot follow, and the build fails instead of reading a column the table lacks. That is a relation back to a table already in the statement, as in a cycle, and a policy-scoped relation's includes, facets and membership changes.
- `FilterSchema`, `SortSchema`, `SearchSchema`, the schema document and discovery name the column. The filter schema carries the expressions resolved for the provider's dialect (`filter.ResourceSchema.Computed`), which every statement reads, `ListQuery`'s included. `CustomizeSchemas` cannot declare one; `ReadExpr` does.

An expression that serves PostgreSQL only, `group_ids` above without its SQLite case, selects as `(sql) AS column` on a PostgreSQL provider, and `New` refuses it on a SQLite one:

<!-- output of ExampleReadExpr -->
```text
"accounts"."id", "accounts"."tenant_id", (array(SELECT g.group_id FROM account_groups g WHERE g.account_id = accounts.id ORDER BY g.group_id)) AS "group_ids"
quarry: accounts: computed column "group_ids" for dialect sqlite: unsupported SQL dialect
```

`New` calls `expr` once, with its provider's dialect, and the resource keeps the SQL it returns, so a build reads each expression without calling application code and concurrent builds share the resolved schemas without a lock. One declaration serves whichever provider the configuration opens: the same `ReadExpr` option on a resource built on a SQLite provider and on one built on a PostgreSQL provider resolves for each. Declare relations before serving.
