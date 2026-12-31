# quarry/client/quarryclient

The Go resource client of a quarry server: it sends the requests [`quarry/client`](../README.md) builds and decodes their answers, over an `*http.Client` built with [`httpx`](https://github.com/ashtonian/pkg/blob/main/httpx/README.md). A generated Go SDK emits a resource's row, create, merge-patch and catalog types and binds the resource to a `Client`; everything between a typed call and the server's answer is here, once, instead of in every SDK.

A `Client` serves the routes quarry defines for a collection ([exchange](../../docs/reference/http-routes.md)):

- a list (a GET with the query, or the same request as a JSON body, by POST or QUERY, once the URL would pass `Config.MaxURLLength`), a walk over its pages, and its facets;
- a get of one row with its includes, mask and expansions, and its `ETag`;
- a create of one row or of a batch, a replace, a merge patch or JSON Patch of one row or of a batch, a delete of one row or of a batch, and a restore;
- the resource's schema document.

A write of one row holds to the `IfMatch` it is given, the `ETag` a get or a write of the row answered, so it never writes over a state its caller did not read. `Do` sends any other route, one the application serves beside quarry's (an action) or one of quarry's with a header field the methods do not send (a `Prefer`), through the same transport, encoding and error decoding, with the header fields the call names (`Call.Header`).

It is a module of its own, `github.com/ashtonian/quarry/client/quarryclient`, released with quarry at its version and requiring `quarry/client` at that version, the released `httpx`, and nothing of the quarry server. A program that imports it links the client's wire types, httpx's transports and httpx's two dependencies (`github.com/sony/gobreaker/v2`, `golang.org/x/time`), and no quarry server package.

Its tests replay the exchanges quarry records from its handlers, and the [example server](../../examples/server/README.md) drives it on every provider ([Testing](../../docs/internals/wire.md#the-resource-clients-tests)).

## Quick start

Requires Go 1.27 or later. Install with `go get github.com/ashtonian/quarry/client/quarryclient@latest`.

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ashtonian/pkg/httpx"
	"github.com/ashtonian/pkg/httpx/auth"
	"github.com/ashtonian/pkg/httpx/retry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/client/quarryclient"
)

// Device is a row of the devices resource.
type Device struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// DeviceCreate is the devices resource's create body: the key and the
// required member, and a member the create may leave to its default.
type DeviceCreate struct {
	ID      string                `json:"id"`
	Name    string                `json:"name"`
	Enabled client.Nullable[bool] `json:"enabled,omitzero"`
}

// DevicePatch is the devices resource's merge patch: a member per patchable
// path, absent unless set.
type DevicePatch struct {
	Name    client.Nullable[string] `json:"name,omitzero"`
	Enabled client.Nullable[bool]   `json:"enabled,omitzero"`
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	cfg := quarryclient.Config{BaseURL: "https://api.example.com/api"}

	// The transport carries the credentials, retries and deadlines.
	var lifecycle httpx.Lifecycle
	defer lifecycle.Close()
	httpClient, err := httpx.NewClient(
		httpx.WithLifecycle(&lifecycle),
		httpx.WithAuth(cfg.BaseURL, auth.NewBearer(os.Getenv("API_TOKEN"))),
		httpx.WithRetry(retry.WithMaxAttempts(3)),
		httpx.WithTimeout(10*time.Second),
	)
	if err != nil {
		return err
	}
	api, err := quarryclient.NewAPI(cfg, httpClient)
	if err != nil {
		return err
	}
	devices, err := quarryclient.NewClient[Device, DeviceCreate, DevicePatch](api, "devices")
	if err != nil {
		return err
	}

	// The resource's catalog, usually generated from its schema document:
	// handles that build conditions of a Device.
	name, enabled := client.NewSortableText[Device]("name"), client.NewField[Device, bool]("enabled")

	// GET /api/devices?…, a page at a time, following each page's cursor.
	params := client.ListParams[Device]{
		Filter:   client.And(enabled.Eq(true), name.Like("pump-%")),
		Sort:     client.Sort[Device]{name.Asc()},
		PageSize: 50,
	}
	for page, err := range devices.Pages(ctx, params) {
		if err != nil {
			return err
		}
		for _, d := range page.Items {
			fmt.Println(d.ID, d.Name)
		}
	}

	// POST /api/devices with {"id":"d1","name":"pump-1"}.
	made, err := devices.Create(ctx, DeviceCreate{ID: "d1", Name: "pump-1"})
	if errors.Is(err, client.CodeConflict) {
		return fmt.Errorf("d1 exists already: %w", err)
	}
	if err != nil {
		return err
	}
	fmt.Println(made.Location)

	// GET /api/devices/d1, then PUT it back renamed, only if no one wrote it
	// since (If-Match).
	d, err := devices.Get(ctx, quarryclient.Key{"d1"}, client.GetParams{})
	if err != nil {
		return err
	}
	d.Item.Name = "pump-7"
	_, err = devices.Replace(ctx, quarryclient.Key{"d1"}, d.Item, quarryclient.IfMatch(d.ETag))
	if errors.Is(err, client.CodePreconditionFailed) {
		return fmt.Errorf("d1 changed since it was read: %w", err)
	}

	// PATCH /api/devices/d1 with {"enabled":false}.
	answer, err := devices.Patch(ctx, quarryclient.Key{"d1"}, DevicePatch{Enabled: client.Set(false)})
	refused, ok := errors.AsType[*client.Error](err)
	if ok {
		return fmt.Errorf("HTTP %d, code %s: %s", refused.Status, refused.Code, refused.Message)
	}
	if err != nil {
		return err
	}
	fmt.Println(answer.Updated)
	return nil
}
```

## Where to start

- **Reference:** the [Go resource client](../../docs/reference/go-resource-client.md): the request each call sends, lists too long for a URL, and the errors a call returns.
- **The wire types:** [`quarry/client`](../README.md), with [Go client requests and answers](../../docs/reference/go-client-wire.md) and [Go client field types](../../docs/reference/go-client-fields.md).
- **Guides:** [TypeScript and Go clients](../../docs/guides/clients.md#go-client), [generate a Go SDK](../../docs/guides/generate-a-go-sdk.md) and [handle errors](../../docs/guides/error-handling.md).
- **Operations:** [operate the Go client](../../docs/operations/go-client.md).
- **The server's routes:** [HTTP routes](../../docs/reference/http-routes.md) and [conditional requests](../../docs/reference/conditional-requests.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/client/quarryclient). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Reach a server's API | `Config`, `API`, `NewAPI`, `API.Schemas` | [Configuration](#configuration) |
| Bind one collection | `Client`, `NewClient`, `ClientOption`, `Collection`, `Client.Collection` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends) |
| List rows, walk pages and count facets | `Client.List`, `Client.Pages`, `Client.Facets`, `FacetParams`, `Client.ListInto`, `Client.PagesInto` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends), [large lists](../../docs/reference/go-resource-client.md#large-lists) |
| Read one row | `Client.Get`, `Key` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends) |
| Write a row or a batch | `Client.Create`, `Client.CreateMany`, `Client.Replace`, `Client.Delete`, `Client.DeleteMany`, `Client.Restore` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends) |
| Patch a row or a batch | `Client.Patch`, `Client.PatchOps`, `Client.PatchMany`, `Client.PatchManyOps` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends) |
| Write only over the state that was read | `WriteOption`, `IfMatch`, `ErrNoETag` | [Conditional requests](../../docs/reference/conditional-requests.md) |
| Resolve a create that conflicts | `CreateOption`, `OnConflict`, `KeyConflict`, `Resolution`, `Merge`, `Skip`, `ErrConflictTarget` | [Create rows](../../docs/guides/creates.md) |
| Refuse a write before it is sent | `WithWriteChecks` | [Configuration](#configuration) |
| Read the schema document | `Collection.Schema`, `WithSchemaName`, `SchemaResourceError` | [Schema discovery](../../docs/guides/schema-discovery.md) |
| Send any other route | `Collection.Do`, `API.Do`, `Call`, `ErrCallHeader` | [The request each call sends](../../docs/reference/go-resource-client.md#the-request-each-call-sends) |
| Tell an answer the call cannot read from a refusal | `ResponseError` | [The errors a call returns](../../docs/reference/go-resource-client.md#the-errors-a-call-returns) |

## Configuration

`Config` carries the `config` tags [`pkg/config`](https://github.com/ashtonian/pkg/blob/main/config/README.md) reads (v0.19.0 or later), so an application loads it with the rest of its settings, from files, the environment and Kong flags ([`config/kongprovider`](https://github.com/ashtonian/pkg/blob/main/config/kongprovider/README.md)): `API quarryclient.Config \`config:"api"\`` in its settings struct is the `api.*` keys below. A zero member is its default, so a `Config` built in code needs only `BaseURL`.

| Key | Type | Default | Description |
|---|---|---|---|
| `base_url` | string | required | The quarry server's API: an `http` or `https` origin and path prefix (`https://api.example.com/api`), with no query, fragment or credentials; every collection's path is below it |
| `schema_prefix` | string | `""` | Path below `base_url` of the schema routes (`{prefix}/schemas/{name}`, `{prefix}/schemas`); empty, they are beside the collections |
| `max_url_length` | int | `8000` | Longest list URL, in bytes, sent as a GET; a longer list is sent as a JSON body by `list_body_method`. `1` sends every list as a body, a negative value every list as a GET, and `0` is the default |
| `list_body_method` | string | `POST` | Method of a list past `max_url_length`: `POST`, to `{collection}/query`, or `QUERY` ([RFC 10008](https://www.rfc-editor.org/rfc/rfc10008.html)), to the collection itself; `exchange.Routes` serves both |
| `max_response_bytes` | int64 | `10485760` | Largest answer body a call reads, error bodies included; `0` is `httpx.DefaultMaxResponseBytes` (10 MiB) |

`NewAPI` refuses:

- a nil `*http.Client`;
- a base URL that is not an absolute `http` or `https` URL or that holds credentials, a query or a fragment;
- a schema prefix with a query, a fragment, an empty segment, a `.` or `..` segment (spelt with dots or escaped, `%2e`) or a control character;
- a list body method other than `POST` and `QUERY`;
- a negative bound.

The timeouts, retries, connection limits, credentials, metrics and logging are the `*http.Client`'s ([`httpx`](https://github.com/ashtonian/pkg/blob/main/httpx/README.md)); a call's context bounds it as well.

`NewClient` takes these options:

| Option | Default | Effect |
|---|---|---|
| `WithSchemaName(name)` | The collection path's last segment, unescaped | The registry name `Schema` asks the schema route for and checks the document against; one path segment |
| `WithWriteChecks()` | Off | Checks each create, replace and patch against the resource's schema document before it is sent ([checking a write](../../docs/reference/go-client-wire.md#checking-a-write)), and returns the refusal without a request. `Collection.Do` is not checked |

More on `WithWriteChecks`:

- The first write fetches the document (`Schema`), which writes at the same moment share and the `Client` keeps, one per collection; that fetch failing fails the write.
- A write the kept document refuses is checked once more against the document as the server then serves it, one fetch per refused write, and is sent where that fetch fails, since the server checks it again.

## When it fails

- **`*client.Error` with a code.** The server refused the request, or failed it: the code says which ([when a call fails](../../docs/operations/go-client.md#when-a-call-fails)). Its `RetryAfter` is how long the answer asks to wait before another try, nil when it does not ask.
- **`*client.Error` with a code and no `Status`.** The client refused the write before sending it, under `WithWriteChecks`.
- **`*client.Error` without a code, or a `*ResponseError`.** Something other than a quarry route answered: check `base_url`, `schema_prefix` and the collection path.
- **A 405 or 501 on a long list alone.** Something on the way does not take QUERY: set `list_body_method` to `POST`.
- **A context deadline or an httpx error.** The transport stopped the request.

Each of these, with the rest, is in [when a call fails](../../docs/operations/go-client.md#when-a-call-fails); what is retried is in [state, retries and telemetry](../../docs/operations/go-client.md#state-retries-and-telemetry).

## Security

- Credentials are the transport's: `httpx.WithAuth` binds a provider to the API's origin, so they never travel to another host on a redirect. `NewAPI` refuses credentials in the base URL, since every error naming the URL would repeat them.
- Errors name a request's URL without its query, which holds filter and search text, whether the request failed to be built or to be sent: the `*url.Error` net/http returns, which repeats the whole URL, is replaced by the error it wraps.
- Every answer body is read through `httpx.ReadAtMost` to `max_response_bytes`, an error body included, and a call that reads no answer drains at most 64 KiB before closing it.
- Values are encoded with encoding/json and query parameters with `net/url`, and each key value is escaped as one path segment, so a value never changes a request's structure.
- A collection path, `SchemaPrefix` or `Call.Path` with a query, a fragment, a `.` or `..` segment, spelt with dots or escaped (`%2e`), a backslash, a space at the end or an ASCII control character is refused before anything is sent, as the TypeScript SDK refuses the same paths. Escape the last three (`%5C`, `%20`, `%0A`).
- The server validates every request; this module's refusals are a convenience, not a control.
- Do not show a `*client.Error`'s `Message` or `Details` to end users as-is.

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package overview |
| `api.go` | `Config`, `API`, `NewAPI`, `Call`, `ErrCallHeader`, `API.Do`, `API.Schemas`: the base URL, its validation, sending a request and reading its answer within the bound |
| `check.go` | `WithWriteChecks`' schema document: fetched on the first write, shared, and fetched again for a write it refuses |
| `client.go` | `Client`, `NewClient`, `ClientOption`, `WithSchemaName`, `WithWriteChecks`, `FacetParams`: lists, by URL or by body, and their projections (`ListInto`, `PagesInto`), the page walk, facets; `Collection`, a client apart from its row types, which builds and checks every request: the schema document, `Collection.Do` |
| `write.go` | `Client.Get`, `Client.Create`, `Client.CreateMany`, `Client.Replace`, `Client.Delete`, `Client.DeleteMany`, `Client.Restore`, `WriteOption`, `IfMatch`, `ErrNoETag`, `CreateOption`, `OnConflict`, `KeyConflict`, `Resolution`, `ErrConflictTarget`: a row's reads and writes, their preconditions, a create's conflict handling and the header fields their answers carry |
| `patch.go` | `Key`, `Client.Patch`, `Client.PatchOps`, `Client.PatchMany`, `Client.PatchManyOps`: a row's or a batch's merge patch or JSON Patch; the `id[]` query of a batch |
| `shape.go` | The members each answer must hold before it decodes: a row, a page, a create, patch or delete answer, a facets answer, a schema list |
| `errors.go` | `ResponseError`, `SchemaResourceError` |
| `internal/stencilprobe/` | A client held as an SDK holds one, from a package that holds one resource's (`one`) and one that holds two (`two`): the difference between their archives' instantiated functions is what one more resource costs to compile, which `TestStencilsPerRowType` bounds |
| `../../tools/check-quarryclient-release.sh` | The candidate archive in a fresh consumer against the released requirements: module graph, linked modules, tests, the quick start and tidiness |

### Dependencies

- [`github.com/ashtonian/quarry/client`](../README.md), at this module's version: the request builders and answer types. The two release together, and release-please moves the requirement as it releases them.
- [`github.com/ashtonian/pkg/httpx`](https://github.com/ashtonian/pkg/blob/main/httpx/README.md) v0.11.0: bounded body reads (`httpx.ReadAtMost`, `httpx.DrainAndClose`), the replay declaration of the list POST (`retry.WithReplaySafe`, of its `retry` package), the redirects of a QUERY (`httpx.CheckQueryRedirect`), and the transports the caller builds its `*http.Client` with; through it `github.com/sony/gobreaker/v2` and `golang.org/x/time`.

httpx is required at its released version, not the working tree: inside the repository's Go workspace the build uses the workspace's copy, and the release check builds the module against the released one, so a use of an httpx API not yet released fails there. The release check archives `quarry/client` from the working tree beside this module, as the two are released.

The tests use the standard library alone, since a test dependency would be listed in every consumer's module graph.

### Tests

From this module directory:

```sh
GOWORK=off go test -tags=unit -race -count=1 ./...
GOWORK=off go vet -tags=unit ./...
GOWORK=off go mod tidy -diff
```

From the repository root:

- `make test-quarry-client` runs this module's tests with `quarry/client`'s in the workspace, never from the test cache, which checks no file outside a test's module, such as the `../../testdata` these tests read.
- `make quarryclient-release-check` installs a candidate module ZIP into a fresh consumer without the workspace, resolving `quarry/client` and `httpx` at the versions `go.mod` requires. It runs the tests, checks that no module beyond these and httpx's two dependencies supplies a package the client links and that the quarry server module is not in the module graph, builds the quick start above and checks `go.mod` is tidy.
- `make quarry-example-check` runs the example server's tests, this client's among them.

What each test file holds is in [the resource client's tests](../../docs/internals/wire.md#the-resource-clients-tests).

## License

[MIT](LICENSE).
