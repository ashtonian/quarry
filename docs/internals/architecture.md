# Architecture

How a request flows through quarry's packages, and the calls an application enters and leaves by. For a contributor finding their way around.

```mermaid
flowchart LR
    app["Application"] -->|"Open(config)"| selector["quarry/quarryprovider"]
    selector -->|"quarrysql.New / quarrypgx.New / quarrycrdb.New"| provider["quarry.Provider"]
    app -->|"ParseList / List / Get / Create / Replace / Update / Delete / Restore / In(tx)"| resource["quarry.Resource"]
    app -->|"Routes / SchemaRoutes"| exchange["quarry/exchange"]
    binding["quarry/quarryhttp"] -->|"Read, Serve, Send"| exchange
    openapi["quarry/quarryopenapi"] -->|"route tables, schema documents"| exchange
    exchange -->|"Parse*, verbs, Tag"| resource
    resource -->|"Composed requests, row sinks"| provider
    provider -->|"SQL executor: compile, send, hand rows back"| db[("SQLite, PostgreSQL or CockroachDB")]
    resource -->|"Walk fields"| core["quarry/core"]
    resource -->|"Normalize, compare and key values"| corevalue["quarry/core/corevalue"]
    resource -->|"Compose lists / cursors"| filter["quarry/filter"]
    resource -->|"Validate patches"| patch["quarry/patch"]
```

## Entry points

- **A provider:** `quarryprovider.Open`, or `quarrysql.New` / `quarrypgx.New` / `quarrycrdb.New` on a database the application opened.
- **A resource:** `Define` declares a resource with no provider and `Definition.Bind` builds it on one, `New` doing both.
- **Related resources:** a `Model` relates definitions and `Model.Bind` builds them together.
- **Requests:** `ParseList`, `List`, `ListPartial`, `Facets`, `ParseGet`, `Get`, `GetPartial`, `GetMany`, `ParseCreateRequest`, `ServerCreate`, `Create`, `ParseReplaceRequest`, `ServerReplace`, `Replace`, `ParsePatchRequest`, `Update`, `UpdateBatch`, `Delete`, `Restore`, `quarryplan.QueryStatement` and the filter/patch methods serve requests.
- **Transactions:** `In` runs a resource in a transaction (`Provider.Begin`, or the application's own through `quarrysql.Tx` / `quarrypgx.Tx` / `quarrycrdb.Tx`), and each provider's `StatementsIn` sends the application's statements in it. A route's write runs in the application's transaction under `exchange.WithTransaction`.
- **HTTP:** `exchange.Routes` and `exchange.SchemaRoutes` build a resource's route table and the discovery routes, which a binding (`quarryhttp` on `net/http`) mounts ([HTTP routes](../reference/http-routes.md)).

## Exit points

- Pages, rows, create, update and delete results and parsed values.
- The plans behind them, for an application that composes their SQL with its own. There is one for every verb a SQL provider runs: `quarryplan.List`, `quarryplan.Facets`, `quarryplan.Get`, `quarryplan.Count`, `quarryplan.Exists`, `quarryplan.Create`, `quarryplan.Replace`, `quarryplan.Update`, `quarryplan.UpdateBatch`, `quarryplan.Delete`, `quarryplan.Restore`.

## Dependencies

- `Resource` composes each request through `core`, `filter` and `patch`, with the floor, policy, keyset, cursor and target merged in, at one instant. It hands the request to the executor of the provider it was built on, and scans the rows the executor hands back into `T`.
- The providers share one executor, which compiles the composed request to the provider's dialect and sends the statements. The public builders (`quarryplan.List`, `quarryplan.Update`, …) return the same compiled statements.
- `Resource` keeps the statements that depend on its declaration alone: a get of one key, the condition of a write of one key, and a create's insert (`internal/engine/kept.go`, `internal/sqlplan/kept.go`). Each is compiled once by the compiler that would compile it for the call, for values that stand for the call's. It is kept only when every argument is one of those values, and composed on every call otherwise. The set is fixed and [its bound stated](../operations/limits.md#what-a-resource-keeps); nothing a client chooses is a key of it.
- The compiler packages import no application code. The application owns the database handle under the provider, its schema, authorization and scope.
