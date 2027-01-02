# quarry/patch/patchsql

The SQL of a patch's update: the `SET` clause and its guards for an update [`patch`](../README.md) composed, and the statements that change its relation memberships, on PostgreSQL, CockroachDB and SQLite.

A `quarry.Resource` renders and runs its updates through this package. Use it directly for a statement of your own.

## Quick start

Compose a validated patch with what the server writes beside it, then render its `SET` and build the `UPDATE`.

```go
type Device struct {
	Name   string         `json:"name"   db:"name"   quarry:"patch"`
	Labels map[string]any `json:"labels" db:"labels" quarry:"patch"`
}
schema, err := patch.GeneratePatchSchema[Device](core.NewSchemaGenerator())
if err != nil {
	panic(err)
}
parsed, err := patch.ParseMergePatch([]byte(`{"name":"lobby","labels":{"floor":2}}`), schema, nil)
if err != nil {
	panic(err)
}
update, err := patch.ComposePatch(parsed, patch.WithIncrement("version"))
if err != nil {
	panic(err)
}

dialect := filtersql.SQLite()
set, err := patchsql.Render(update, dialect)
if err != nil {
	panic(err)
}
// The WHERE's placeholders follow the SET clause's.
where := `"id" = ` + dialect.Placeholder(set.ParamCount+1)
if set.Precondition != "" {
	where += " AND " + set.Precondition
}
fmt.Println(`UPDATE "devices" SET ` + set.SetClause)
fmt.Println("WHERE " + where)
fmt.Println(append(set.Args, 7))
```

<!-- output of patch/patchsql.Example -->
```text
UPDATE "devices" SET "labels" = parse_canonical(json_patch(COALESCE("labels", '{}'), ?1), 'document'), "name" = ?2, "version" = "version" + 1
WHERE "id" = ?3
[{"floor":2} lobby 7]
```

The program is this package's `Example`, checked by its unit lane. SQLite's `parse_canonical` is a function [`quarrysql`](../../quarrysql/README.md) registers.

## Where to start

- **With `quarry.Resource`:** start from the [runnable package example](../../README.md#quick-start); a resource renders and runs its updates itself ([patch rows](../../docs/guides/patches.md)).
- **Guides:** [patch rows and the options](../../docs/guides/patches.md#configuration), [junction statements and transaction requirements](../../docs/guides/pair-tables.md#update-membership).
- **Reference:** [the SQL a patch compiles to](../../docs/reference/patch-sql.md), [providers and their dialects](../../docs/reference/providers.md#sql-dialects), [error codes](../../docs/reference/error-codes.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/patch/patchsql). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## What it renders

| To | Start from | Covered in |
|---|---|---|
| Render a composed update's `SET` and its guards | `Render`, `Option`, `Result` | [Patch SQL](../../docs/reference/patch-sql.md) |
| Render the updates of several rows together | `RenderRows`, `KeyedPatch`, `RowsTable` | [Patch SQL](../../docs/reference/patch-sql.md) |
| Find which precondition a row fails | `RenderPreconditions` | [When preconditions are checked](../../docs/reference/patch-sql.md#when-preconditions-are-checked) |
| Change the memberships of rows the update wrote | `RenderRelationOp`, `RelationOptions` | [Update membership](../../docs/guides/pair-tables.md#update-membership) |
| Write the pairs of rows a create inserted | `RenderRelationPairs` | [Update membership](../../docs/guides/pair-tables.md#update-membership) |
| Replace the pairs of many rows, each with its own targets | `RenderRelationReplacePairs` | [Update membership](../../docs/guides/pair-tables.md#update-membership) |

## Dialects

patchsql names no database: every piece of SQL whose form differs between databases is a method of the dialect it renders for.

- **The write SQL is an internal contract** (`internal/sqlwrite`) each dialect implements beside `filtersql.Dialect`.
- **The renderers take a `filtersql.Dialect`,** render through its write methods, and refuse a dialect that has none.
- **A new SQL provider** is one type in `quarry/filter` that implements both.
- **The set is sealed.** `filtersql.Dialect` has unexported methods, and a type outside the module that embeds a built-in dialect to override a method is not a dialect quarry supports ([dialects](../../docs/reference/providers.md#sql-dialects)).

## When it fails

patchsql builds SQL text and arguments. It runs no statement and has no health check, metrics or logs of its own. What no store writes, `patch.ComposePatch` has refused already ([when it fails](../README.md#when-it-fails)).

- **E2070** is what the dialect refuses to write, test or compare, its path the operation's.
- **E2077** is a value no column holds, such as an integer above int64.
- **An E2074 from `Render` on SQLite wrapping `corevalue.ErrDocumentBeyondStorage`** means a parser was built directly with a `MaxDocumentDepth` above 1,000. Build it from a validated configuration.
- **`core.ErrCatalogUnchecked`** comes from a dialect that must be told each written column's type, `filtersql.Cockroach`, without `WithTable` or for a table its catalog lacks ([server errors](../../docs/operations/server-errors.md)).

## Security

- **Identifiers** are the schema's columns, quoted by the dialect. A request's path text is never one.
- **Values** bind as arguments, a document member's name among them.
- **A SQL expression** reaches the statement as given in one place, `patch.WithAutoTimestampSQL`: never build it from a request.
- **Membership statements** fail closed on a tenant-scoped pair table without a tenant, and pair an owner only with targets the request may relate.

See [trust boundaries](../../docs/operations/trust-boundaries.md).

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package documentation |
| `patchsql.go` | `Render` and its `Option`s (`WithStartParam`, `WithTable`, `WithChangePredicate`), `Result` and `ColumnAssignment` |
| `precondition.go` | `RenderPreconditions`: what the stored row must hold, as one condition and as the first one it fails |
| `rows.go` | `RenderRows`: the updates of several rows (`KeyedPatch`) of a table (`RowsTable`) as one statement for the rows that assign the same columns in the same way (`RowsStatement`) |
| `relation.go` | Relation statements, one delete and one insert builder: `RenderRelationOp`, `RenderRelationPairs`, `RenderRelationReplacePairs`, `RelationOptions`, `RelationOwner`, `RelationStatement` |

### What the longer files hold

- **`patchsql.go`**
  - Each column's SET expression, merge and append SQL.
  - Member writes through the dialect's member methods (`jsonb_set`/`#-`, `json_set`/`json_remove`).
  - A map or a list they or a merge empty dropped (`DropEmptyMember`).
  - The change predicate.
  - Each value written whole bound as the table `WithTable` names takes it (`AssignedParam`).
- **`relation.go`**
  - Owners and values are each one set parameter, compared by type (`filtersql.Dialect.KeyIn`) and normalized by the one key rule (`corevalue.NormalizeKey`).
  - An insert without a target table reads the rows the dialect renders (`RelationRows`).
  - The held-pair guard for columns whose stored form is not their value.
  - Junction tenancy and target visibility.

### Dependencies and tests

- **Imports:** `quarry/patch`, `quarry/filter/filtersql` (the dialect), `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/{pairkeys,patchplan,sqlwrite}` (`patchplan`: the composed update as data), `gowalker` (type text in an error).
- **Imported by:** `quarry`'s statement plans (`internal/sqlplan`), and servers that write their own statements.
- **Tests:**

  ```bash
  go test -tags=unit ./patch/patchsql/                                              # the SQL of each dialect, and of a provider of its own
  go test -tags=integration -count=1 -run 'TestCorpus/RenderPatch' ./quarrysql/     # each statement run on SQLite; ./quarrypgx/ with QUARRY_POSTGRES_DSN for PostgreSQL
  ```
