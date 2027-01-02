# quarry/quarryconfig

The settings [`quarrypgx`](../quarrypgx/README.md)'s and [`quarrycrdb`](../quarrycrdb/README.md)'s `Config` share, for an application that sets a provider up in code and names their types: a function that returns one service's pool limits, a field that holds them, a `Config` written whole.

```go
limits := func(most int32) quarryconfig.PoolSettings {
	return quarryconfig.PoolSettings{MaxConns: most, MinConns: 2}
}
db, err := quarrypgx.Open(ctx, quarrypgx.Config{
	DSN:          dsn,
	PoolSettings: limits(20),
	Reader:       quarryconfig.ReaderSettings{DSN: replica, PoolSettings: limits(40)},
})
```

- **`ProviderConfig`** is how a provider settles a transaction, reads the catalog, bounds what the server runs for it and waits between attempts. Each `Config` embeds it.
- **`ExecutionSettings`** are how pgx runs a statement (`QueryExecMode`) and how many it keeps prepared or described on a connection. Each `Config` embeds one, for both pools.
- **`PoolSettings`** are a pool's limits, and when it pings a connection. Each `Config` embeds the writer's, and `ReaderSettings` its own.
- **`ReaderSettings`** are the reader handle's pool: the replica's DSN and its limits.

The types are data alone, with no function of their own and no driver behind them: each provider's `Open` fills in the defaults and refuses a setting out of its range. An embedded struct's fields are the `Config`'s own, in code and in configuration, so `quarrypgx.Config{DSN: dsn, MaxConns: 20}` sets the same limit without naming a type of this package.

## Where to start

- **Every setting**, with its key, default and range: the configuration tables of [`quarrypgx`](../quarrypgx/README.md#configuration) and [`quarrycrdb`](../quarrycrdb/README.md#configuration).
- **A reader handle**, and which reads run on it: [reader handles](../docs/reference/providers.md#reader-handles).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryconfig). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## Code map

| File | Responsibility |
|------|----------------|
| [`quarryconfig.go`](quarryconfig.go) | `ProviderConfig`, `ExecutionSettings`, `PoolSettings` and `ReaderSettings`, with each setting's configuration tags |

The defaults and ranges the tags name are applied by the transport the two providers share ([`internal/pgxconn`](../internal/pgxconn/README.md)), whose tests hold them equal to the tags.
