# quarry/exchange/rowtag

The taggers [`quarry/exchange`](../README.md) names rows' states with, for `ETag`, conditional GETs and conditional writes (`exchange.WithTagger`). `Version` tags from the column that counts a row's writes, and `Digest` from a hash of everything the row's state holds. An application that already versions or tags its rows writes its own `exchange.Tagger` instead, so the tags its clients and caches hold stay valid.

```go
products := quarry.MustDefine[Product]("products", quarry.VersionColumn("version"))
res, err := products.Bind(provider)
// …
byVersion, err := rowtag.Version(res) // reads nothing beside the row
// …
byDigest, err := rowtag.Digest(res) // reads each Writable relation's keys too
// …
routes, err := exchange.Routes(res, scopeOf, exchange.WithTagger(byVersion))
```

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/exchange/rowtag). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## Choose a tagger

| | `Version` | `Digest` |
|---|---|---|
| Names a row by | Its version column (`quarry.VersionColumn`), in decimal | SHA-256, cut to 128 bits and written in unpadded base64url |
| Needs | A version column, a field of any integer type, named or not | Nothing |
| Reads beside the row | Nothing | Each `Writable` relation's keys (`quarry.IncludeKeys`), for every tag it gives |
| A key deleted and created again | Starts again at 1, so a tag of the row the key held before matches the new row's | Told from its predecessor |

- **`Version`:** every write that changes the row, its memberships of `Writable` relations included, moves the version. A write's answer is tagged from the row it returned, with no read, and a one-row write under an `If-Match` of one tag compares the version in its own statement, with no read before it (`exchange.Expecter`). Where keys are reused, tag with `Digest`.
- **`Digest`:** the hash is of every column a get answers and of the sorted related keys of each `Writable` many-to-many the scope may relate.
  - Server fields are included unless `ExcludeServerFields`. Each column is hashed as the column holds it, so values it holds equal digest alike.
  - Two reads of one state name it alike on every provider.
  - The encoding the digest covers may change in any release, which changes every tag once: clients holding a tag read the row again.

Neither names the related rows a get includes or expands. `exchange`'s get route adds a digest of those to the tag it sends ([answers](../../docs/reference/conditional-requests.md#conditional-requests)).

## Options

`Digest` takes `...DigestOption`; `Version` takes none.

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithMaxKeys(n)` | `int` | `DefaultMaxKeys` (10000) | The related keys of each `Writable` relation `Digest` reads for one row, which bounds what tagging one row costs. A row that relates more has no tag (`exchange.ErrNoTag`): its answers send no `ETag`, and `If-Match` holds for it only as `*`. Below 1 is refused |
| `ExcludeServerFields()` | — | off: server fields are digested | Leaves the fields tagged `quarry:"server"` out of the digest, so a change confined to them keeps the tag. Only for responses that leave those fields out ([security](#security)) |

## What a tagger refuses and reads

- **`Version(res)`** refuses a resource without a version column. `quarry.New` refuses a version column whose field is no integer or holds NULL.
- **`Digest(res, opts...)`** refuses a `Writable` relation `quarry.IncludeKeys` cannot read: one that does not correlate on the owner's key. A relation clients may not include (`Includable`) is read all the same.
- **`Reads`**, on `VersionTagger` and `DigestTagger`, is the get options a row is read with for `Tag`: none for `Version`, `quarry.IncludeKeys` of each `Writable` relation for `Digest`.
- **`Tag`** is a row's tag: text an entity-tag holds, which exchange quotes. `Digest`'s is `exchange.ErrNoTag` for a row a relation's keys were cut from at the cap.

## When tags misbehave

- **Every `If-Match` fails after an upgrade:** `Digest`'s encoding changed with the release, so every tag changed once. Clients read the row again; nothing is lost, since a refused write wrote nothing.
- **A row's answers carry no `ETag`:** it relates more keys of a `Writable` relation than `WithMaxKeys`. Raise the cap, or tag with `Version`.
- **A `Version` tag matches a row the client never read:** the key was deleted and created again, and the new row's version reached the old one's. Tag with `Digest` where keys are reused.
- **A client keeps a stale value after the server changed a field:** the tagger was built with `ExcludeServerFields` and the field is tagged `quarry:"server"`, so the change kept the tag and the client's revalidation got 304. Drop the option where responses carry server fields.
- **Tagging is slow on rows with large memberships:** `Digest` reads every related key of each `Writable` relation per tag. Lower `WithMaxKeys`, or tag with `Version`, which reads nothing.

## Security

- **A tag is a digest or a counter.** It reveals nothing of the row's content beyond whether two states are equal.
- **`Digest` covers server fields by default**, since `quarry/exchange` sends them in every body. A change to one still changes the tag, so a revalidating client gets the new body and a client never writes over a state it did not read.
- **`ExcludeServerFields` gives up both for those fields.** Behind `quarry/exchange`'s routes, which send the server fields, a client revalidating after a change confined to them gets 304 for a body that changed, and a write under that tag's `If-Match` passes. Use it only where the application's responses leave those fields out; where they don't, tag with `Digest` as it is or with `Version`.

## Code map

| File | Responsibility |
|------|----------------|
| `rowtag.go` | `Version`, `Digest`, their taggers, `WithMaxKeys`, `ExcludeServerFields`, `DefaultMaxKeys`: the state each covers, its encoding, the key cap |

- **Imports:** `quarry`, `quarry/exchange`, `quarry/internal/engine` (the engine a resource holds, which reads a row's column values and state) and the standard library (`crypto/sha256`). Nothing else at runtime.
- **Imported by:** the corpus (`internal/corpus`).
- **Tests.** The corpus holds both taggers to the state they name on every engine (`internal/corpus/updates/conditional.go`):

  ```sh
  go test -tags=integration -run 'TestCorpus/(RowTags|Conditional|SDKWire)' ./quarrysql   # and ./quarrypgx, ./quarrycrdb
  ```

  - A column write and a membership change each give another tag, a read of one state the same one, and a row past `WithMaxKeys` none.
  - One stored state has one digest on every engine (`g1Digest`).
  - A row changed and changed back has its first digest again, unless it keeps a version column, which is part of its state.
  - Scopes whose policies admit different targets of a policy-scoped relation give one row different digests, and a scope with no policy for those targets gets none.
  - The recorded exchanges of `testdata/sdk_wire.json` are tagged by `Digest`, so every engine gives the same tags byte for byte.
- **References:** RFC 9110 §8.8.3 (ETag), §13 (conditional requests).
