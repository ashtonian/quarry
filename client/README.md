# quarry/client

The Go side of quarry's wire, for SDKs that call a quarry server. It builds requests in quarry's grammar: filters and sort orders typed by the resource's row, list parameters, a row's item path, merge-patch members and JSON Patch operations. It decodes the answers: a list's page with its page info, includes, expanded related rows and facets, a facets answer, a patch answer, a refused request's error with its code, and the schema document.

It is a module of its own, `github.com/ashtonian/quarry/client`, and requires nothing beyond the standard library: a program that imports it lists it alone in its module graph, and links no quarry server package and no `net/http`. It is held to the same filter and patch corpora as the TypeScript SDK, and to the exchanges quarry records from its handlers ([Testing](../docs/internals/wire.md#the-go-clients-tests)).

## Quick start

Requires Go 1.27 or later. Install with `go get github.com/ashtonian/quarry/client@latest`.

```go
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ashtonian/quarry/client"
)

// Device is a row of the devices resource.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func main() {
	// The resource's catalog, usually generated from its schema document.
	// Each handle builds conditions of a Device.
	devices := struct {
		Name     *client.SortableText[Device]
		Enabled  *client.Field[Device, bool]
		LastSeen *client.SortableTime[Device]
	}{client.NewSortableText[Device]("name"), client.NewField[Device, bool]("enabled"), client.NewSortableTime[Device]("last_seen")}

	// GET /devices?…: the list request.
	q, err := client.ListParams[Device]{
		Filter:   client.And(devices.Name.Like("pump-%"), devices.Enabled.Eq(true), devices.LastSeen.Gte(client.Ago(24*time.Hour))),
		Sort:     client.Sort[Device]{devices.LastSeen.Desc(), devices.Name.Asc()},
		PageSize: 50,
	}.Untyped().Values()
	if err != nil {
		panic(err)
	}
	fmt.Println(q.Get("filter"))
	fmt.Println(q.Get("sort"))

	// Its answer.
	var page client.Page[Device]
	answer := `{"items":[{"id":"d1","name":"pump-1"}],"page_info":{"has_next_page":true,"has_prev_page":false,"end_cursor":"c1"}}`
	err = json.Unmarshal([]byte(answer), &page)
	if err != nil {
		panic(err)
	}
	fmt.Println(page.Items[0].Name, page.PageInfo.HasNextPage, page.PageInfo.EndCursor)

	// A refused request's answer.
	err = client.DecodeError(http.StatusUnprocessableEntity, []byte(`{"code":"E2071","message":"field 'colour' is not filterable"}`))
	fmt.Println(errors.Is(err, client.CodeUnknownField))
	fmt.Println(err)
}
```

```text
{"$and":[{"name":{"$like":"pump-%"}},{"enabled":{"$eq":true}},{"last_seen":{"$gte":"now-1d"}}]}
-last_seen,name
pump-1 true c1
true
client: E2071 (HTTP 422): field 'colour' is not filterable
```

`example_test.go` runs this request, a merge patch, a JSON Patch document, a page walk and a decoded error with checked output.

## Where to start

- **Reference:** [Go client field types](../docs/reference/go-client-fields.md) (the handle each value type takes and its filter methods) and [Go client requests and answers](../docs/reference/go-client-wire.md) (encoding, decoding, exact numbers, checking a write, what the client refuses).
- **Sending the requests:** [`quarryclient`](quarryclient/README.md), the resource client over this module.
- **Guides:** [TypeScript and Go clients](../docs/guides/clients.md#go-client), [generate a Go SDK](../docs/guides/generate-a-go-sdk.md) and [handle errors](../docs/guides/error-handling.md).
- **Operations:** [operate the Go client](../docs/operations/go-client.md).
- **How it is held to the server:** [the client and the wire](../docs/internals/wire.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/client). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Declare the fields of a row | `NewField`, `NewOrdered`, `NewText`, `NewTime`, `NewArray`, `NewOrderedArray`, `NewTextArray`, `NewDocument`, `NewElements`, `NewRelation`, `NewReference`, `NewGeo`, `NewSortKey`, `NewSortable*` | [Field types](../docs/reference/go-client-fields.md#field-types) |
| Combine conditions of one row | `Cond`, `And`, `Or`, `Not`, `ArrayElement` | [Field types](../docs/reference/go-client-fields.md#field-types) |
| Build conditions and orders of no row type | `Filter`, `FilterOp`, `Compare`, `CompareList`, `Nested`, `Near`, `AllOf`, `AnyOf`, `Negate`, `Ordering`, `Asc`, `Desc` | [What a row type costs to compile](../docs/reference/go-client-fields.md#what-a-row-type-costs-to-compile) |
| Give a timestamp or a geographic operand | `At`, `Now`, `Ago`, `FromNow`, `Point`, `Box`, `Polygon` | [Field types](../docs/reference/go-client-fields.md#field-types) |
| Send a number the server reads as a JSON string | `Quoted`, `Quote` | [Field types](../docs/reference/go-client-fields.md#field-types) |
| Build a list or a get request | `ListParams`, `ListQuery`, `GetParams`, `Order`, `Sort`, `TimeUnit`, `ItemPath` | [Encoding](../docs/reference/go-client-wire.md#encoding) |
| Build a merge patch | `Nullable`, `Null`, `Set` | [Encoding](../docs/reference/go-client-wire.md#encoding) |
| Build a JSON Patch document | `Operation`, `Add`, `Remove`, `Replace`, `Move`, `Copy`, `Test`, `Append`, `Pointer`, `AddMembers`, `ReplaceMembers`, `RemoveMembers` | [Encoding](../docs/reference/go-client-wire.md#encoding) |
| Decode an answer | `Page`, `PageInfo`, `FacetBucket`, `FacetsAnswer`, `Row`, `CreateAnswer`, `CreateIndexes`, `PatchAnswer`, `DeleteAnswer`, `Failure`, `ExpandedRows`, `ExpandedRowsOf` | [Decoding](../docs/reference/go-client-wire.md#decoding) |
| Keep an answer's numbers exact | `Unmarshal`, `ExactNumbers` | [Numbers in an answer](../docs/reference/go-client-wire.md#numbers-in-an-answer) |
| Read a refused request | `Error`, `ErrorResponse`, `DecodeErrorResponse`, `DecodeError`, `Code`, `Problem`, `FieldError`, `ProblemMediaType` | [Decoding](../docs/reference/go-client-wire.md#decoding) |
| Read the schema document | `Schema`, `SchemaList`, `SchemaVersion`, `SchemaVersionError`, `Schema.ExpandPerItem` | [Schema discovery](../docs/guides/schema-discovery.md) |
| Check a write before it is sent | `Schema.CheckCreate`, `Schema.CheckReplace`, `Schema.CheckMergePatch`, `Schema.CheckJSONPatch` | [Checking a write](../docs/reference/go-client-wire.md#checking-a-write) |
| Tell what the client refuses itself | `ErrEmptyOr`, `ErrNegatedEmpty`, `ErrEmptyEvery`, `ErrOperand`, `ErrSubSecond`, `ErrKeyValue`, `ErrAbsentMember` | [What the client refuses](../docs/reference/go-client-wire.md#what-the-client-refuses) |

## Configuration

None. The module reads no environment variable and has no global setting or runtime option.

## When it fails

The module builds requests and decodes answers; it sends nothing, so timeouts and retries are the caller's `http.Client`'s.

- **The server refuses a request it should take, or an answer fails to decode.** Compare with the recorded wire ([when the client and the server disagree](../docs/operations/go-client.md#when-the-client-and-the-server-disagree)).
- **A `*SchemaVersionError`.** The server serves another schema document version: upgrade the client.
- **An `*Error` with no `Code`.** The body was neither quarry's nor a coded problem: a proxy, a load balancer or another handler answered.

## Security

- The client encodes values with encoding/json and query parameters with `net/url`, so a value never changes a request's structure.
- Credentials are the caller's: set them on the `http.Request` the client's parameters are sent with.
- The server validates every request; the client's own refusals are a convenience, not a control.
- `DecodeErrorResponse`, `DecodeError` and the answer types decode whatever the server sends: bound the body you read (`http.MaxBytesReader`, `io.LimitReader`) before decoding an answer from a server you do not trust, and do not show an `Error`'s `Message`, `Details`, `Problem` or `FieldErrors` to end users as-is.

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package overview |
| `filter.go` | `Filter` and the functions of no row type that build one (`Compare`, `CompareList`, `Nested`, `AllOf`, `AnyOf`, `Negate`), `FilterOp` and its `Op*` operators, `Cond` (a `Filter` marked with a row type), `And`, `Or`, `Not`, encoding, `ErrEmptyOr`, `ErrNegatedEmpty`, `ErrEmptyEvery`, `ErrOperand` |
| `query_fields.go` | `FacetField`, `IncludeField`, `ExpandField`: a catalog's typed facet, include and expansion capabilities |
| `group.go` | `TimeUnit` and its `Unit*` values, the calendar buckets of a group term |
| `conformance_filters.go` | `ConformanceFilters`, the typed expressions shared by the client and server corpus tests under the unit build tag |
| `field.go` | `Field`, `Ordered`, `Text`, `Time`, `SortKey` and the sortable variants (`SortableField`, `SortableOrdered`, `SortableText`, `SortableTime`): each a name with its whole method set on a pointer, embedding none of the others |
| `moment.go` | `Moment` (`At`, `Now`, `Ago`, `FromNow`), `ErrSubSecond` |
| `quoted.go` | `Quoted[T]`, `Quote`, `QuotedScalar`: values of `json:",string"` fields |
| `array.go` | `Array`, `OrderedArray`, `TextArray` and their element conditions (`ArrayElement`) |
| `document.go` | `Document`, `Elements`, `Relation`, `Reference` |
| `geo.go` | `Geo`, `Point`, `Shape` (`Box`, `Polygon`) |
| `sort.go` | `Ordering`, `Asc`, `Desc`, and `Order` and `Sort`, an ordering and a list of them marked with a row type |
| `list.go` | `ListParams`, a list request of a row type, `ListQuery`, the request apart from it, and `Total` (`TotalExact`, `TotalEstimated`), the total it asks for: its encodings and the no-rows rule they refuse by |
| `patch.go` | `Nullable`, `ErrAbsentMember`, `Operation`, `Append`, `Pointer` |
| `item.go` | `ItemPath`, `ErrKeyValue`: a row's path below its collection, a segment per key value |
| `page.go` | `Page`, `PageInfo`, `FacetBucket`, `Group`, `Groups`, `ExpandedRows`, `ExpandedRowsOf`: a list's answer |
| `row.go` | `GetParams`, `Row`: a get's request and answer |
| `numbers.go` | `Unmarshal`, `ExactNumbers`: the decode every answer shares, which keeps the digits of a number an `any` receives |
| `encode.go` | `encoded`: a value given by its own type, written by the methods of its pointer too |
| `answer.go` | `FacetsAnswer`, `CreateAnswer`, `CreateIndexes`, `PatchAnswer`, `DeleteAnswer`, `Failure`: the facets and write answers |
| `error.go` | `Code` and the `Code*` constants, `Error`, `ErrorResponse`, `DecodeErrorResponse`, `DecodeError`: a refused request |
| `retry_after.go` | `Error.RetryAfter`: how a refused request's `Retry-After` is read |
| `problem.go` | `Problem`, `FieldError`, `ProblemMediaType`: an RFC 9457 problem document, the rule that recognizes one and how it is read |
| `schema.go` | `Schema`, `SchemaList`, `SchemaVersion`, `SchemaVersionError` and the section types: the schema document; `Schema.ExpandPerItem` |
| `check.go` | `Schema.CheckCreate`, `CheckReplace`, `CheckMergePatch`, `CheckJSONPatch`: a write's members and operations in the server's order |
| `check_document.go` | A typed document held to its member rules, and the value a JSON Patch path names in one |
| `check_value.go` | One value's type and constraints, its decimals exact, and a relation's keys |
| `pattern.go` | A patch path resolved to its own rules or its most specific pattern's |
| `../tools/check-quarry-client-release.sh` | The candidate archive in a fresh consumer: module graph, dependencies, tests and the quick start |

### The schema document's section types

`schema.go` declares a type for each section of the schema document: `ListSchema`, `FilterSchema`, `FilterFieldSchema`, `SortSchema`, `SortFieldSchema`, `SearchSchema`, `MaskSchema`, `GeoConfigSchema`, `ExpandPathSchema`, `RelationSchema`, `RelationKeySchema`, `WriteSchema`, `BodySchema`, `BodyFieldSchema`, `ReplaceSchema`, `PatchSchema`, `PatchPathSchema`, `ValueSchema` and `UniqueSchema`.

### Dependencies

None: the module requires nothing, and its tests use the standard library alone, since a test dependency would be listed in every consumer's module graph.

### Tests

From this module directory:

```sh
GOWORK=off go test -tags=unit -race -count=1 ./...
GOWORK=off go vet -tags=unit ./...
GOWORK=off go mod tidy -diff
```

From the repository root, `make test-quarry-client` runs the tests in the workspace, never from the test cache: they read `../testdata`, outside this module, and `go test` checks no file outside a test's module before it replays a passing result. A direct `go test` without `-count=1` can replay a pass after a corpus changes.

`make quarry-client-release-check` installs a candidate module ZIP into a fresh consumer, runs its tests, checks that its module graph holds this module alone, that it links only the standard library and no `net/http`, and runs the quick start above.

What each test file holds is in [the Go client's tests](../docs/internals/wire.md#the-go-clients-tests).

## License

[MIT](LICENSE).
