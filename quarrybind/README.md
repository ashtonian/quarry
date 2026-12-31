# quarry/quarrybind

What most applications give `Bind` alike: a generator of UUIDv7 keys and a default of the write's instant. Use it for a resource whose server makes its keys (`quarry.GeneratedKeys`, `quarry.ClientOrGeneratedKeys`) or stamps a column with the time of the write (`quarry.GeneratedDefault`).

```go
events, err := quarry.MustDefine[Event]("events",
	quarry.GeneratedKeys(), quarry.GeneratedDefault("submitted_at"),
).Bind(provider,
	quarry.WithKeyGenerator(quarrybind.UUIDv7(rand.Reader)), // crypto/rand
	quarry.WithDefaultFunc("submitted_at", quarrybind.WriteTime),
)
```

[Generating UUIDv7 keys](../docs/guides/write-rules.md#generating-uuidv7-keys) says how the keys order and what a test fixes. The package reads no environment, configuration or clock, and imports only `quarry`.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarrybind). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## When a write fails

Each fails the write before anything is stored, and is the server's error, never the request's:

- **`a UUIDv7 holds no instant at …`.** The resource's clock (`quarry.WithClock`) reads before 1970 or past the year 10889. Correct the clock.
- **`reading a UUIDv7's entropy: …`.** The `io.Reader` given to `UUIDv7` failed or ended. `crypto/rand.Reader` does neither; give a test's reader eight bytes a key.
- **`ErrNoWriteTime`.** `NewKey` or `WriteTime` was called outside a write, with a context that holds no write's instant.

## Security

A UUIDv7 states when its row was written, to a fraction of a millisecond, to anyone who sees the key. Its other 62 bits are as hard to guess as the entropy it is given, so give a service `crypto/rand.Reader`. A key is no authorization: a request is held to its scope whatever key it names.

## Code map

| File | Responsibility |
|---|---|
| [`quarrybind.go`](quarrybind.go) | `UUIDv7`, `WriteTime` and `ErrNoWriteTime` |

Its behaviour is held on every provider by [`internal/corpus/writes/uuidv7_keys.go`](../internal/corpus/writes/uuidv7_keys.go).
