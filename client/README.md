# quarry/client

## Overview

The Go side of quarry's wire, for SDKs that call a quarry server. It builds requests in quarry's grammar: filters and sort orders typed by the resource's row, list parameters, a row's item path, merge-patch members and JSON Patch operations. It decodes the answers: a list's page with its page info, includes, expanded related rows and facets, a facets answer, a patch answer, a refused request's error with its code, and the schema document.

It is a module of its own, `github.com/ashtonian/quarry/client`, and requires nothing beyond the standard library: a program that imports it lists it alone in its module graph, and links no quarry server package and no `net/http`. It is held to the same filter and patch corpora as the TypeScript SDK, and to the exchanges quarry records from its handlers ([Testing](#testing)).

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

## Field types

A catalog field's type follows the operators its value type can declare on the server, so a misspelt field or an operand of the wrong type does not compile. The server still refuses an operator a field does not allow (E2072).

Every handle carries the row type `T` of the resource it belongs to, the row as the SDK declares it, and builds conditions of that row, a `Cond[T]`. `And`, `Or` and `Not` combine conditions of one row, and a list of `T`'s rows (`ListParams[T]`) takes `T`'s conditions and sort keys, so a condition on another resource's field does not compile where `T`'s is asked for.

A relation's and a reference's handle carries its target's row `R` as well: its `Some`, `None`, `Is` and `IsNot` take conditions of `R`.

| Type | Value | Filter methods |
|------|-------|----------------|
| `Field[T, V]` | key, enum, boolean | `Eq`, `Ne`, `In`, `Nin`, `Null`, `NotNull` |
| `Ordered[T, V]` | number, decimal (`Ordered[T, decimal.Decimal]`: any type that marshals its exact text) | `Field`'s, `Gt`, `Gte`, `Lt`, `Lte` |
| `Text[T]` | string | `Ordered`'s, `Like`, `ILike`, `Contains` |
| `Time[T]` (`Ordered[T, Moment]`) | timestamp | `Ordered`'s, with `At(t)`, `Now()`, `Ago(d)` or `FromNow(d)` operands |
| `Ordered[T, Quoted[V]]`, `Field[T, Quoted[V]]` | a bool, integer or float the server declares `json:",string"` (schema `"wire": "string"`) | as for `V`, with `Quote(v)` operands sent as JSON strings (`"9007199254740993"`) |
| `Document[T, V]` | JSON document | `Eq`, `Ne`, `Contains`, `HasKey`, `Null`, `NotNull` |
| `Array[T, E]`, `OrderedArray[T, E]`, `TextArray[T]` | array of keys / numbers, decimals, timestamps / strings: a column or a declared document member | `Contains`, `Null`, `NotNull`, `Some`, `None`, `Every` (a condition on one element); `Element()` is a `Field`, `Ordered` or `Text` of `ArrayElement[E]` whose comparisons, combined by `And`, `Or` and `Not`, build that condition; `Append(e)`, an `array_append` operation on an array column |
| `Elements[T, E, V]` | JSON array of objects of type `E` | `Document`'s, `Some`, `None`, `Every` (a condition of `E`, over the element's members) |
| `Relation[T, R, K]` | has-many or many-to-many, to `R`'s rows with keys of type `K` | `Field`'s on target keys, `Some`, `None`, `Every` (a condition of `R`; `Every` fails on a related row the condition is unknown on, and holds for a row with none); `Replace`, `Add`, `Remove` membership operations |
| `Reference[T, R, K]` | belongs-to | `Field`'s on the target key, `Is`, `IsNot` (a condition of `R`) |
| `Geo[T]` | geographic | `Near(point, meters)` (meters positive and finite), `Within(shape)`, `Intersects(shape)`, `Null`, `NotNull` |

`SortableField[T, V]`, `SortableOrdered[T, V]`, `SortableText[T]` and `SortableTime[T]` add `Asc` and `Desc`, an `Order[T]`; a sort-only field is a `SortKey[T]`. A `Sort[T]` is a list's order.

A handle is held by pointer: the constructors return one (`NewText[T]` a `*Text[T]`), and a catalog's struct declares its fields so. A handle built where it is used does not reach the heap (`TestHandles_BuiltInPlaceAreNotAllocated`).

### What a row type costs to compile

Go compiles a generic type's whole method set again for each type argument, in every package that names the type, whether the methods are called or not. A handle type therefore costs each row type that has a field of it two compiled functions a method: `Text[T]` 28, `SortableOrdered[T, V]` 26 for each `V`.

A catalog written by hand with one handle of every type costs a row type 359 functions (`TestStencilsPerRowType` in `internal/apitest/build` bounds it) and the compiler about 13 MiB of memory, in every package that names the catalog's type.

- **A catalog [quarrygen](../quarrygen/README.md) writes costs none of this.** Its fields are types of its own, not generic, whose methods build each condition through the functions below: they compile once, in the catalog's package, and not again in each package that uses the catalog. Generate the catalogs of an application with many resources.
- **The functions of no row type** build what the handles build: `Compare`, `CompareList`, `Nested`, `Near`, `AllOf`, `AnyOf` and `Negate` return a `Filter`, `Asc` and `Desc` an `Ordering`, and `ListQuery` is a list request of them. `Cond[T]` is a `Filter` and `Order[T]` an `Ordering` marked with a row type, each converting to the other for free: `client.Cond[Device](client.Compare("name", client.OpEq, "pump-1"))`. A catalog built on them names its row once, in the conversion.
- **The handle types embed nothing.** Each declares every method it has, on a pointer: embedding one handle in another would compile the embedded type's methods a second time for each row type, and a value receiver doubles a method's functions. `TestHandles_ExtendTheirBases` holds each type to the methods of the types it extends.

The value types are the caller's: an operand is encoded with encoding/json and its own `MarshalJSON`, so a date, an interval, a MAC address or a UUID is whatever type marshals the text the server reads (a `string` will do), an address a `netip.Addr` and a network a `netip.Prefix`.

An element condition names no field: `tags.Some(client.Or(tag.Like("a%"), tag.Eq("b")))`, with `tag := tags.Element()`, encodes `{"tags":{"$some":{"$or":[{"$like":"a%"},{"$eq":"b"}]}}}`. Its row type is `ArrayElement[E]`, which only its array's `Some` and `None` take, so an element condition at the top of a filter, beside a field's or inside a relation, and a field's condition inside an array's `Some`, do not compile. The empty filter is any element: `tags.Some(client.Cond[client.ArrayElement[string]]{})`.

Server code builds its conditions and sorts with these types too (`quarry.Resource.Query`), so a condition it builds is the value this client sends.

A relative `Moment` is sent as the server's token (`now-1d`) and resolved by the server's clock, so the client's clock never skews it.

A `Quoted[T]` travels as encoding/json writes a `json:",string"` field: its JSON text inside a JSON string. Use it for operands, merge-patch members (`client.Nullable[client.Quoted[int64]]`) and JSON Patch values (`client.Replace("/id", client.Quote(int64(42)))`) of such a field, and to decode its responses, so a 64-bit integer stays exact end to end.

## Encoding

- **Cond** encodes every condition in operator form (`{"name":{"$eq":"a"}}`), so a document value whose members start with `$` is never read as operators. `And` and `Or` flatten nested groups, so a filter built up in a loop stays within the server's nesting depth. The zero `Cond` matches every row and encodes as `{}`.
- **ListParams** encodes the list parameters the server's `ParseList` reads (`filter`, `sort`, `cursor`, `offset`, `page_size`, `include_total`, `include_deleted`, `search`, `facets`, `group_by`, `aggregate`, `group_sort`, `group_limit`, `include`, `fields`, `expand`, and `fields[<relation>]` for each relation in `ExpandFields`) and leaves zero members out.
  - `Values` encodes them as a query string, `Body` as the JSON document the server's `ParseListBody` reads from a POST to the collection's `/query` or a QUERY of the collection, for a request too large for a URL.
  - The query joins a name list's elements by commas and the server splits them, so an element listing names apart by commas (`Expand: []string{"a,b"}`) is those names. `Body` sends them split, and `Schema.ExpandPerItem` checks them split, so every transport carries the same request and gets the same verdict.
  - `IncludeTotal` is a `Total`: `TotalExact` counts the matching rows, and `TotalEstimated` takes the server's estimate of a large population where it has one (PostgreSQL), which the page flags in `PageInfo.TotalCountEstimated`.
  - `GroupBy`, `Aggregate`, `GroupSort` and `GroupLimit` ask for [groups and aggregates](../docs/queries.md#groups-and-aggregates), answered as `Page.Groups`: `Groups{Items []Group, Truncated bool}`, each `Group` its `Key` by term, its `Count` and its `Values` by aggregate, canonical text or nil.
  - `NoRows` asks for no rows, only the facets, the groups or the total, as `page_size=0`.
  - `Values` and `Body` refuse a list for no rows as the server refuses it, returning the `*Error` it answers (E2067, its `Details` naming the `parameter`, no `Status`). They refuse one beside a `PageSize`, `Cursor`, `Offset`, `Sort`, `Include`, `Fields`, `Expand` or `ExpandFields`, each of which shapes rows, the first in that order, and then one with none of `Facets`, `GroupBy`, `Aggregate` and `IncludeTotal`, on `page_size`.
  - A name list whose names join to nothing (`[]string{""}`) is sent on neither transport, so it names nothing.
- **Nullable[T]** is a merge-patch (RFC 7396) member: with the `omitzero` tag option the zero value is absent, `Null[T]()` clears the field, `Set(v)` writes it.
  - Tag every `Nullable` member `omitzero`: `omitempty` does not omit a struct, so an absent member under it (or under no option) would encode as `null` and clear its column; encoding one is `ErrAbsentMember` instead.
  - `Set` of a nil slice or map writes the empty one, and `Set` of a nil pointer is `Null`, since that is what it encodes.
- **Operation** is a JSON Patch (RFC 6902) operation; a `[]Operation` is the document. `Append(path, element)` and `Array[E].Append(e)` write quarry's `array_append` extension, which appends one element to an array column atomically. `Pointer(tokens...)` escapes member names into a JSON Pointer.
- **GetParams** encodes a get's parameters, what the server's `ParseGet` reads: `include`, `fields`, `expand` and `fields[<relation>]`, each as `ListParams` encodes it, zero members left out.
- **ItemPath(key...)** is the path of one row below its collection's path, the item route the server registers: a segment per key value, in key order, each escaped on its own (`url.PathEscape`), so `ItemPath("w1", "a/b")` is `w1/a%2Fb`.
  - A value is written as the server's `ParseKey` reads its column. That is a string as itself, an integer in decimal, a float as its JSON number, a bool as `true` or `false`, a `Quoted` value as its value, and a `MarshalText` value (a UUID, a decimal, a `time.Time`) as its text.

## Decoding

The answer types mirror the JSON the server writes, member for member, so each decodes the recorded answer and encodes back to it.

| Type | Answer | Members |
|------|--------|---------|
| `Page[T]` | a list (a GET of the collection, or a POST of its `/query`) | `Items` (never null), `PageInfo`, `Relations` (`_relations`: related keys by relation or expanded path, then by the owner's key text), `Truncated` (`_truncated`: the owners whose related keys were cut at the server's cap), `Expanded` (`_expanded`: each expanded relation's or path's rows by key text, as JSON; `ExpandedRows[U](page, relation)` decodes them), `Facets` |
| `PageInfo` | a page's position | `HasNextPage`, `HasPrevPage`, `StartCursor`, `EndCursor` (send one back as `ListParams.Cursor`), `TotalCount` (with `IncludeTotal`), `TotalCountEstimated` (a total the server estimated: `TotalEstimated` on PostgreSQL, at or above the resource's threshold), `TotalCountAtLeast` (a count the resource's bound, `ListSchema.TotalsUpTo`, stopped at: the list matches `TotalCount` rows or more) |
| `FacetsAnswer` | the facets of a list for no rows (`NoRows`, `page_size=0`) | `Facets`: a `[]FacetBucket` (`Key`, `Count`) by field |
| `Row[T]` | a get of one row | `Item` (the row's members), `Relations` (`_relations`: the related keys by relation), `Truncated` (`_truncated`: the relations whose keys were cut at the server's cap), `PathRelations` (`_path_relations`), `PathTruncated` (`_path_truncated`), `Expanded` (`_expanded`: each expanded relation's or path's rows by key text; `ExpandedRowsOf[U](row.Expanded, relation)` decodes them), `ETag` (the answer's header, not its body) |
| `CreateAnswer[T]` | a create of one row or of a batch | `Created` (the rows as the create wrote them, in the request's order); `ETag` and `Location`, the answer's header fields of a one-row create; `Updated`, `Existing` and `Indexes` for a create that names a conflict target (`on_conflict`) |
| `PatchAnswer[T]` | a patch, replace or restore of one row or of a batch | `Updated` (the rows as the write left them), `Failed` (`[]Failure`: `ID`, `Code`, `Error` of each batch key that matched no row, E2101); `ETag`, the answer's header field of a one-row write |
| `DeleteAnswer[T]` | a delete of one row or of a batch | `Deleted` (the rows as they were before the delete), `Failed` (`[]Failure`) |
| `Error` | a refused request (`DecodeErrorResponse`, `DecodeError`) | `Status`, `Code`, `Message`, `Path`, `Index` (a JSON Patch operation's position), `Details`; `Problem` (`Problem`: an RFC 9457 document's `Type`, `Title`, `Status`, `Detail`, `Instance` and `Extensions`) and `FieldErrors` (`FieldError`: `Pointer`, `Detail`, `Code` of each entry of its `errors` extension) |
| `Schema`, `SchemaList` | the schema routes | the document's `Revision` (its identity with `Resource`, and the schema route's `ETag`), `Key`, the writes it states (`Operations`, `KeySource`), the `Filter`, `Patch`, `Create`, `Replace`, `Sort`, `Search`, `Mask`, `List` and `Write` sections, and `Unique` |

More on three of those answers:

- `Row[T]`: `PathRelations` holds an expanded path's keys by path, then by owner, and `PathTruncated` the owners cut, by path.
- `CreateAnswer[T]`: a create that names a conflict target (`on_conflict`) also answers `Updated` (the existing rows its merge changed, as it left them), `Existing` (those it left as they stood) and `Indexes` (`CreateIndexes`: each part's positions among the request's rows); `Location` only for a row it created.
- `Schema`, `SchemaList`: what the document's members hold:
  - The writes it states (`Operations`, the verbs the server serves; `KeySource`, where a created row's key comes from).
  - `Filter` (`FilterSchema`, `FilterFieldSchema` with each field's `Writable` verbs, `RelationSchema`, `GeoConfigSchema`).
  - `Patch` (`PatchSchema`, `PatchPathSchema`, whose `Required` marks a field a patch may neither remove nor set to null, `ValueSchema`, `RelationKeySchema`).
  - `Create` and `Replace` (`BodySchema`, `BodyFieldSchema`: a member's `ValueSchema`, `Required` and constant `Default`, the `Refused` members and `MaxRelationValues`; `ReplaceSchema`'s `Held` members).
  - In every section, a typed document's `ValueSchema` lists its `Members` that hold a rule on the section's write, at any depth, through a list's `Element` and a map's `Values`, `Repeats` naming the value above that states a type's rules where the type recurs.
  - Each member is a `BodyFieldSchema` with its value's constraints, `Required` and `Default` as its type writes it, `RequiredAt`, the members a refusal of it left out names, and `RefusesEmpty`, whether an empty value is held to its constraints.
  - A `ValueSchema` that is a fixed-size array states how many elements it holds (`ExactItems`).
  - `Sort` (`SortSchema`, `SortFieldSchema`).
  - `Search` (`SearchSchema`: the searched fields, the parameter and body member, and `Mode`, `substring` or `language` with its `Language`).
  - `Mask` (`MaskSchema`: the names a field mask may name).
  - `List` (`ListSchema`: the page sizes, `MaxExpandRows`, `DeletedRows`, whether a list may set `IncludeDeleted`, E2067 otherwise, nil from a server that predates the member, the `Totals` the resource answers and `TotalsUpTo`, the most rows a total's count reads).
  - `Write` (`WriteSchema`: `MaxRows` and `MaxPairs`).
  - `Unique` (`UniqueSchema`: each declared unique constraint's `Name` and `Fields`, a create's conflict targets).

`T` is the type the items decode into: the row type, a narrower struct for a field mask (`ListParams.Fields`, `GetParams.Fields`), whose items hold the masked members only, or `json.RawMessage` to keep each item as sent. A list stays a list of the row's rows, typed by its conditions, whatever its items decode into: `quarryclient`'s `ListInto` and `PagesInto` decode a `ListParams[Row]`'s page into another type.

A `Row`'s object carries the row's members and its own (`_path_relations`, `_path_truncated`, `_relations`, `_truncated`, `_expanded`) side by side; decoding splits them, so `Item` holds the row's members alone, in the order sent, and encoding writes them back after the item's. The `ETag` and `Location` members are `json:"-"`: the server sends them as header fields, which the body does not carry, and `quarryclient` fills them from the answer.

An expansion (`ListParams.Expand`, a relation the schema field marks `Expandable`) returns the relation's rows one hop away beside the page. `Relations[relation][owner]` names an item's related keys, and `ExpandedRows[U](page, relation)[key]` is that row as `U`, the target's row type or a narrower one for the relation's mask (`ListParams.ExpandFields`). Each row comes once however many items name it.

The server caps the rows:

- Per item: the relation's `ExpandLimit`, 20 by default; an item cut there is in `Truncated`.
- Per page: `MaxExpandRows`, 500 by default, shared among the expansions over the page size. A page too large to carry one row per item is E2067 on `page_size`.

The schema document states both caps (`FilterFieldSchema.ExpandLimit`, `Schema.List`), and `Schema.ExpandPerItem(relation, params)` computes from them the most rows of `relation` each item of the page carries:

- It reads `params.PageSize` under the resource's page sizes; an endpoint may set its own (`quarry.PageBounds`), which the document does not state, so pass the rows of the page the endpoint reads.
- `quarryclient` holds no request to it: a page too large is the server's to refuse.
- `ExpandPerItem` returns the refusal of `params.Expand` as an `*Error` without a `Status`, in the server's order: a name of no field (E2071) or of no expandable relation (E2083), then a page too large (E2067 on `page_size`).
- It counts neither `ExpandFields` nor `Include`: a mask of a relation not expanded and more than three relations included and expanded together are the server's to refuse, which it does before a page too large.
- A document whose `list` bounds no page, a page size or `max_expand_rows` that is not positive or a default page size past the maximum, is refused as it is decoded, and a `Schema` built by hand with one makes `ExpandPerItem` return an error.

`Page`, `CreateAnswer`, `PatchAnswer`, `DeleteAnswer` and `FacetsAnswer` encode a nil `Items`, `Created`, `Updated`, `Deleted` or `Facets` as `[]` or `{}`, as the server does, so a test server built on them answers what a real one does.

### Numbers in an answer

A number an `any` receives, at any depth of a `map[string]any`, a `[]any`, an `any` or a struct's member of one of these, decodes as a `json.Number` of the digits sent, not a `float64`, which would round `9007199254740993` and `0.1234567890123456789`. So a row read, changed and sent back keeps the document's numbers, and it holds what the same row holds on [the server](../docs/schema-configuration.md#numbers-in-a-stored-document).

A member whose Go type is a number is that number: declare a struct field of the type the application computes with, or read a `json.Number` with its `Int64` or `Float64`.

`Page`, `Row`, `CreateAnswer`, `PatchAnswer`, `DeleteAnswer`, `Nullable`, `ExpandedRows` and an `Error`'s `Details` decode so with `json.Unmarshal`, a `json.Decoder` and `encoding/json/v2` alike. `Unmarshal(data, &v)` decodes any other type that way: rows an application reads as `json.RawMessage`, or a type defined over an answer's (`type Devices client.Page[Device]`), which has none of its methods. A type whose own `UnmarshalJSON` decodes with `json.Unmarshal` reads a `float64` inside it.

A struct that embeds an answer takes its methods, so encoding/json reads and writes it as that answer and leaves the struct's own members alone. Hold the answer in a named field, or decode the body into the answer and then into a struct of the members beside it.

`DecodeErrorResponse(ErrorResponse{Status, ContentType, URL, Body})` reads any non-2xx answer:

- A body in quarry's shape (a JSON object whose `code` and `message` are strings) fills the `*Error`'s `Code`, `Message`, `Path`, `Index` and `Details`. `path`, `index` and `details` are read one by one, so a member of another JSON type is left out and the code and message are kept.
- An RFC 9457 problem document is kept as `Problem`, with the object entries of its `errors` extension as `FieldErrors`:
  - It is a body sent as `application/problem+json` (`ProblemMediaType`, in any case and with any parameters), or a JSON object whose `type` is an absolute URI or whose `title` is a string beside an integer HTTP `status`; a lone `status` or a bare-word `type` belongs to other error envelopes.
  - Its `Type` and `Instance` resolve against `URL` without its credentials, query and fragment. The query is left out because a fragment-only reference resolved against the whole URL keeps it, and that URI becomes the `Code`, carrying a list's filter and search text.
  - `Type` is `about:blank` when absent or empty, a standard member of the wrong JSON type is dropped, as RFC 9457 requires, and every other member is kept in `Extensions` as sent.
  - `Problem.Status` is advisory and never replaces `Error.Status`.
  - A problem not also in quarry's shape takes `Code` from its `code` extension, else its `Type` (none for `about:blank`), and `Message` from its `detail`, else its `title`.
- Anything else (a proxy's page, an empty body, other JSON) leaves the `*Error` the status alone, with no `Code`.

`DecodeError(status, body)` is `DecodeErrorResponse` of an answer whose `Content-Type` and URL are unknown: a problem is recognized by its members and its URIs stay as sent. The TypeScript SDK reads every body alike, and both replay [`testdata/error_bodies.json`](../testdata/error_bodies.json) ([RFC 9457 problem details](../docs/http-errors.md#rfc-9457-problem-details)).

Match the `*Error` with `errors.As`, and its code with `errors.Is`: a `Code` is an `errors.Is` target. The `Code*` constants are the codes quarry answers ([error catalog](../docs/http-errors.md#error-codes)), named as quarry's core package names them; an application answers codes of its own beside them, which arrive as a `Code` with no constant. A batch's `Failure.Code` from quarry's routes is `CodeNotFound` (E2101).

Decoding a `Schema`, alone or in a `SchemaList`, refuses a document whose `version` is not `SchemaVersion` with a `*SchemaVersionError`: the server raises the version when a member is removed, renamed or redefined, so a client that reads another version would misread it.

`Schema.Revision` is a hash of the document's content, so a cache keys a document by `Resource` and `Revision`: two documents with both equal are one document. A server whose grammar differs per request (quarry/exchange's `RegisterResourceViews`, a tenant's declared fields) serves each request its view's document, with its own revision.

`GET schemas/{resource}` sends the revision as the `ETag`; a request with `If-None-Match: "<revision>"` is answered 304 with no body while the document is unchanged, which a cache sends to revalidate the document it holds.

## Checking a write

`Schema` checks a write as the server's parser does, against what the document states, so a caller holding a document refuses a write without a request:

| Method | Checks |
|---|---|
| `CheckCreate(body)` | A create body, or a batch of them where `body` encodes as an array. A batch is refused for its first refused row, its `Index` |
| `CheckReplace(body)` | A replace body, by the `Replace` section. A held member's value is the server's to compare |
| `CheckMergePatch(patch)` | A merge patch: each path (E2076), its operations (E2064), its value and a typed document's member rules (E2077), the patch's `MaxOperations` |
| `CheckJSONPatch(ops)` | A JSON Patch, each operation on its own, its `Index` on the refusal |

`CheckCreate` checks:

- A member the create requires (E2090).
- A member it does not write (E2091) or the resource does not have (E2076).
- Each value's type and constraints, a typed document's member rules and a fixed-size array's length (`ExactItems`) (E2077).
- A batch past `Write.MaxRows` (E2096).

A body is anything encoding/json encodes: a generated struct, a map, or a `json.RawMessage`. A refusal is an `*Error` with the server's `Code`, `Path`, `Index` and `Details` and no `Status`, or several joined, which `errors.AsType[*Error]` finds the first of and `Unwrap() []error` lists. A `nil` is not the server's acceptance: it validates every write itself, and [some refusals the document does not state](../docs/patches.md#checking-a-write-before-it-is-sent). No default is filled in. `quarryclient.WithWriteChecks` makes these checks for every write a `quarryclient.Client` sends.

```go
err := schema.CheckCreate(DeviceCreate{Name: ""})
refused, ok := errors.AsType[*client.Error](err)
if ok {
	fmt.Println(refused.Code, refused.Path) // E2077 /name
}
```

## Errors

The client refuses what the grammar cannot express and a list for no rows the server refuses (`ListParams.NoRows`), which needs no schema; the server judges everything else (an operator a field does not allow, a value out of bounds, a distance past the Earth's circumference). A filter is refused where it is built: it carries its error (`Filter.Err`, of the `Filter` a `Cond[T]` is) from then on, and encoding it, `ListQuery.Values` or `ListQuery.Body` returns it.

Operands are encoded when their condition is built, by encoding/json with their own `MarshalJSON` and tag options, so a built filter's wire value is fixed. Changing a document, a slice, a pointer's target, raw JSON or the state a marshaler reads changes neither `ListQuery.Values` nor `Body` afterwards, in a filter alone or shared by several, and a number keeps the text it was encoded with.

A patch `Operation` is held to the same rule: its value is encoded when the operation is built (`Add`, `Replace`, `Test`, `Append`, an `Array`'s or a `Relation`'s methods), it carries `ErrOperand` for a value encoding/json refuses (`Operation.Err`), and marshaling a document holding it returns that error.

| Sentinel or type | When |
|----------|------|
| `ErrEmptyOr` | `Or()` of no filters, which would match no row |
| `ErrNegatedEmpty` | `Not` of the empty filter, which would match no row |
| `ErrEmptyEvery` | `Every` of the empty filter, which would match every row; the server refuses it (E2086) |
| `ErrOperand` | An operand with no spelling in the grammar: a non-finite number (`NaN`, `±Inf`, also inside a `Quoted`, a `Point` or a document), a `Near` distance that is not positive, a value encoding/json cannot encode. It wraps the cause |
| `ErrSubSecond` | A relative `Moment` that is not a whole number of seconds; in a filter, wrapped by `ErrOperand` |
| `ErrAbsentMember` | An absent `Nullable` encoded: its struct member is not tagged `omitzero` |
| `ErrKeyValue` | A key `ItemPath` cannot write. It wraps the cause |
| `*Error` | The server refused the request: its status and quarry's error body or RFC 9457 problem document (`DecodeErrorResponse`). With no `Status`, the client answered as the server would |
| `*SchemaVersionError` | A schema document in a format version this client does not read |

More on two of those errors:

- `ErrKeyValue`: the key has no value, a value of a type with no text (a struct, nil), a pointer (nil or not, whatever it points to: pass the value), a non-finite float, or a value whose text is `""`, `.` or `..`, which URL parsing drops from a path.
- `*Error` with no `Status`: the client refused, before anything was sent, a list for no rows (`ListParams.NoRows`) beside a parameter that shapes rows or asking for nothing, a caller asked `Schema.ExpandPerItem` about expansions the server refuses, or a [check of a write](#checking-a-write) refused it.

## For generated SDKs

A generator emits, per resource, from its schema document (`Schema`):

- **A catalog** of fields, one per `filter.fields` entry, each of the resource's row type (`NewField[Row, V]`):
  - A `relation` is a `Relation` (`has_many`, `many_to_many`) or a `Reference` (`belongs_to`) to its target resource's row type (`Relation[Row, Target, K]`).
  - A `data_type` of `geo` is a `Geo`, of `array` one of the array types by its `element`, of `json` or `object` a `Document`, or an `Elements` when the entry lists `elements`, with an element type whose catalog holds the element members (`Elements[Row, Element, V]`).
  - Otherwise `gt`…`lte` among its `operators` make it `Ordered`, `like` makes it `Text`, and the rest are a `Field`.
  - `wire: "string"` wraps the value type in `Quoted`.
  - A `sort.fields` entry makes the field its `Sortable` variant, or a `SortKey` when it sorts and does not filter.
- **The row type** the get, list and write answers decode into (`Row[Row]`, `Page[Row]`, `CreateAnswer[Row]`, `PatchAnswer[Row]`, `DeleteAnswer[Row]`), with `json:",string"` on the members the schema marks `wire: "string"`; a replace sends it whole.
- **A create struct** of the `create` section's members:
  - A `required` member as its value, the key's members among them when `key_source` is `client`.
  - Every other one a `Nullable` tagged `omitzero`, so a member left out takes its `default`. Under `client_or_generated` the key's members are so too, a create that leaves them out taking the key the server makes.
- **A merge-patch struct** of `Nullable` members tagged `omitzero`, one per `patch.paths` entry; `Relation.Add`, `Remove` and `Replace` for membership paths (`relation: true`), with `Quoted` keys where `key` or `wire` says `string`.
- **The key**: `ItemPath` takes a value per `key` column, in order.

The routes are those `quarry/exchange` builds ([routes](../exchange/README.md#routes)). Send:

- `ListQuery.Values` (a list's `ListParams.Untyped` is its `ListQuery`) on a GET of the collection's path, or `ListQuery.Body` as a POST to the collection's `/query` or a [QUERY](../docs/http-errors.md#http-query) of the collection's path when the URL would be too long.
- The facets as a list with `NoRows`.
- A one-row get (with `GetParams.Values`), replace, patch, delete or restore to the collection's path, a slash and `ItemPath`.
- A create to the collection's path.

Decode a 2xx answer into its type and any other with `DecodeErrorResponse`, given the answer's `Content-Type` and URL.

[`quarry/client/quarryclient`](quarryclient/README.md) does all of that over an httpx client, so a generated SDK binds each resource to a `quarryclient.Client` instead of sending requests itself ([its generator notes](quarryclient/README.md#for-generated-sdks)). The generated code then re-declares no wire type and imports no quarry server package.

The module releases with quarry, at quarry's version, as `quarry/client/quarryclient` does: a client and the server it was generated against share a release. What holds them together across releases is the wire, which both sides' tests pin to the exchanges quarry records, and the schema document's `version`: regenerate when it changes.

The generator reads `RangeFacet` to distinguish range labels from terms, and `NumberKind` to preserve integer widths and unsigned values. Catalogs expose a `FacetField`, `IncludeField` or `ExpandField` only where the schema declares that capability.

A groupable field's handle has `Group`, its term of `ListParams.GroupBy`, and `Bucket` for a number's width (`Bucket("100")`) or a timestamp's or date's `TimeUnit` (`Bucket(client.UnitDay)`). A field has `Count`, `Sum`, `Avg`, `Min` and `Max` where its schema lists the function, each its member of `Aggregate` and, `-` before it for descending, of `GroupSort`:

```go
params := client.ListParams[model.Sale]{
	NoRows:    true,
	GroupBy:   []string{salesq.SoldAt.Bucket(client.UnitMonth)},
	Aggregate: []string{salesq.Price.Sum()},
	GroupSort: []string{"-" + salesq.Price.Sum()},
}
```

## API reference

- `NewField[T, V]`, `NewOrdered[T, V]`, `NewText[T]`, `NewTime[T]`, `NewArray[T, E]`, `NewOrderedArray[T, E]`, `NewTextArray[T]`, `NewDocument[T, V]`, `NewElements[T, E, V]`, `NewRelation[T, R, K]`, `NewReference[T, R, K]`, `NewGeo[T]`, `NewSortKey[T]`, `NewSortable*` — catalog fields of `T` by name
- `Cond[T]` — a condition on `T`'s rows, a `Filter` marked with the row type; `And`, `Or`, `Not` combine conditions of one row; `Cond.MarshalJSON`
- `Filter`, `Compare`, `CompareList`, `Nested`, `Near`, `AllOf`, `AnyOf`, `Negate` — a condition of no row type and the functions that build one; `Filter.IsZero`, `Filter.Err`, `Filter.MarshalJSON`
- `FilterOp` — the operator `Compare`, `CompareList` and `Nested` take: `OpEq`, `OpNe`, `OpGt`, `OpGte`, `OpLt`, `OpLte`, `OpIn`, `OpNin`, `OpLike`, `OpILike`, `OpContains`, `OpHasKey`, `OpNull`, `OpNotNull`, `OpSome`, `OpNone`, `OpEvery`, `OpIs`, `OpIsNot`, `OpNear`, `OpWithin`, `OpIntersects`
- `ArrayElement[E]` — the row type of an array element's conditions
- `TimeUnit` — the calendar bucket a catalog's `Bucket` takes: `UnitHour`, `UnitDay`, `UnitWeek`, `UnitMonth`, `UnitQuarter`, `UnitYear`
- `At`, `Now`, `Ago`, `FromNow` — timestamp operands
- `Point`, `Box`, `Polygon` — geographic operands
- `Order[T]`, `Sort[T]` — sort orders of `T`'s rows; `Ordering`, `Asc`, `Desc` — an order of no row type, which `Order[T]` marks; `Ordering.String` is its sort key
- `ListParams[T]` — a list request of `T`'s rows; `ListParams.Untyped` is the request apart from its row type, a `ListQuery`
- `ListQuery`, `ListQuery.Values`, `ListQuery.Body` — a list request of no row type, its query parameters, and the same request as the JSON body of a POST or a QUERY
- `GetParams.Values` — a get's query parameters
- `Nullable[T]`, `Null[T]`, `Set` — merge-patch members; `ErrAbsentMember`
- `Operation` (`Err`), `Add`, `Remove`, `Replace`, `Move`, `Copy`, `Test`, `Append`, `Pointer` — JSON Patch
- `AddMembers`, `ReplaceMembers`, `RemoveMembers` — a relation's membership operations by the relation's name, which a `Relation`'s `Add`, `Replace` and `Remove` build
- `ItemPath`, `ErrKeyValue` — the path of one row, a segment per key value
- `ErrEmptyOr`, `ErrNegatedEmpty`, `ErrEmptyEvery`, `ErrOperand`, `ErrSubSecond` — what the grammar cannot express
- `Page[T]`, `PageInfo`, `FacetBucket`, `FacetsAnswer`, `Row[T]`, `CreateAnswer[T]`, `CreateIndexes`, `PatchAnswer[T]`, `DeleteAnswer[T]`, `Failure` — the answers
- `ExpandedRows[U, T]`, `ExpandedRowsOf[U]` — an expanded relation's rows of a page or of a row, decoded by key text
- `Unmarshal` — decodes as encoding/json does, a number an `any` receives as a `json.Number` of the digits sent; `ExactNumbers`, the `encoding/json/v2` unmarshalers it reads them with for a type
- `Error`, `ErrorResponse`, `DecodeErrorResponse`, `DecodeError`, `Code` and its `Code*` constants — a refused request
- `Problem`, `FieldError`, `ProblemMediaType` — an RFC 9457 problem document a refused request was answered with, and its `errors` entries
- `Schema`, `SchemaList`, `SchemaVersion`, `SchemaVersionError` and the section types — the schema document, which quarry's registry builds as these types too
  - `ListSchema.ExpandPaths` (`ExpandPathSchema`: the kind, target and `ExpandLimit` of each path a list may expand, up to `ListSchema.ExpandDepth` relations)
  - `Schema.ExpandPerItem` — the rows an expansion of a relation or path carries per owner under the resource's page sizes, or the E2067 a page too large is refused with
  - `Schema.CheckCreate`, `CheckReplace`, `CheckMergePatch`, `CheckJSONPatch` — a write checked as the server does ([checking a write](#checking-a-write))

## Configuration

| Setting | Type | Default | Description |
|---|---|---|---|
| None | — | — | No environment variables, global settings or runtime options. |

## External dependencies

None: the module requires nothing, and its tests use the standard library alone, since a test dependency would be listed in every consumer's module graph.

## Build, run and test

From this module directory:

```sh
GOWORK=off go test -tags=unit -race -count=1 ./...
GOWORK=off go vet -tags=unit ./...
GOWORK=off go mod tidy -diff
```

From the repository root, `make test-quarry-client` runs the tests in the workspace, never from the test cache: they read `../testdata`, outside this module, and `go test` checks no file outside a test's module before it replays a passing result. A direct `go test` without `-count=1` can replay a pass after a corpus changes.

`make quarry-client-release-check` installs a candidate module ZIP into a fresh consumer, runs its tests, checks that its module graph holds this module alone, that it links only the standard library and no `net/http`, and runs the quick start above.

## Testing

The module's tests read quarry's recorded wire and corpora from `../testdata`, beside it in the repository; a module ZIP does not carry them, so outside the repository those tests skip.

- `wire_test.go` replays `testdata/sdk_wire.json`, the exchanges quarry records from its handlers on every engine (regenerated from quarry with `go test -tags=integration -run 'TestCorpus/SDKWire' ./quarrysql -update`):
  - Every answer decodes into its type, refusing a member the type does not hold, and encodes back to the recorded JSON.
  - Every request the client builds (the list parameters, the body of a POST and of a QUERY, a keyset walk following the decoded cursors, the item paths and patch bodies, a list through a request's view) is the recorded one.
  - A schema document's revision is its `ETag`, a view's document has its own, and the conditional GET by the revision is answered 304 with no body.
  - The list parameter names are the server's.
- `error_test.go`:
  - It holds the `Code*` constants to the server's catalog (`testdata/error_codes.json`) and to quarry's core declarations, so a code the server adds fails until it is mirrored.
  - It reads every answer of `testdata/error_bodies.json` (quarry's error body, RFC 9457 problems by media type and by their members, bodies in neither shape) as the file says: its code, message, quarry members, problem document and field errors. The TypeScript SDK replays the same file. The file is written by hand: add a case when either client's reading of an error body changes.
- `schema_test.go`:
  - Round-trips every schema document quarry records: `testdata/schema_document.json` and the schemas the filter, patch, create and replace corpora are judged against, so a member the server adds fails to decode until the types hold it.
  - Reads a document's member rules at every depth.
  - Holds `ExpandPerItem`, given the rows of the page the server reads, to its verdict on every case of `testdata/expand_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitExpandConformance ./internal/engine/ -update`), which the TypeScript client reads too.
  - Refuses list bounds no server sends, decoded or built by hand.
- `client_test.go` holds `ListQuery.Values` and `Body` to the server's verdict on every case of `testdata/no_rows_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitNoRowsConformance ./internal/apitest/wire -update`). The cases are a list for no rows beside each parameter that shapes rows, with nothing to answer, and the lists it takes, each refusal with the server's code, message and parameter. The TypeScript client reads it too.
- `conformance_test.go` classifies every case of `testdata/filter_conformance.json` and `testdata/patch_conformance.json`: the client builds it, refuses it itself, or cannot express it because its types rule it out. A new corpus case fails until it is classified, and a classification that names no corpus case fails too. A merge patch the client builds equals the corpus input.
- `write_conformance_test.go` does the same for `testdata/create_conformance.json` and `testdata/replace_conformance.json` (regenerated from quarry with `go test -tags=unit -run TestEmitWriteConformance ./internal/apitest/wire -update`). Each create body a generated create struct encodes, and each replace of the row type whole, equals the corpus input, so the server's verdict on it is the corpus's; a body the types cannot say is classified so.
- `check_test.go` holds `CheckCreate`, `CheckReplace`, `CheckMergePatch` and `CheckJSONPatch` to the server's verdict on every case of those corpora and of `testdata/json_patch_conformance.json` (regenerated with `go test -tags=unit -run TestEmitJSONPatchConformance ./internal/apitest/wire -update`): the first refusal's code and index, and the path of each. A case marked `clientJudges: false` is one the schema document does not state.
- `rowtype_test.go` type-checks snippets against the package with `go/types`. It holds the compiler to the guarantee the row types give.
  - Conditions of one row combined, a relation's and a reference's target conditions and an array's element conditions in its `Some` compile.
  - Another row's condition beside them or as a list's filter, another row's sort key, a row's own condition in a relation, and an element condition anywhere but its array's `Some` and `None`, do not.
- `TestClientRequests` records what the client builds in `testdata/client_requests.json` and fails when it builds anything else. Regenerate it after an intentional change to what the client sends: `go test -tags=unit -run TestClientRequests -update ./`.
  - quarry's `internal/apitest/wire/conformance_test.go` reads that file as the server: each filter means what its corpus case means (verdict, code, AST and SQL), the list parameters and body are `ParseList`'s request, every `Operation` constructor's document parses and `quarryplan.Update` compiles or answers its documented code, and the geo filters parse.

This module imports nothing of quarry, which imports its wire types and its decoding (`ExactNumbers`): each side checks the other through those files, in the same commit.

## Operations

The module builds requests and decodes answers, and sends nothing ([`quarry/client/quarryclient`](quarryclient/README.md) sends them): the caller's `http.Client` carries the timeouts, retries and connection limits, so give it a `Timeout` or each request a context deadline. A request the server refuses answers its E-code ([error catalog](../docs/http-errors.md#error-codes)); `DecodeErrorResponse` reads it. When the client and a server disagree:

- A request the server refuses that it should take: compare the request the client built with `testdata/sdk_wire.json`'s record of the same request.
- An answer that fails to decode: a `*SchemaVersionError` means the server serves another schema document version (upgrade the client); a JSON type error names the member whose shape changed, so compare the answer with the recorded one.
- An `*Error` with no `Code`: the body was neither quarry's nor a coded problem (a proxy, a load balancer, an application handler of its own, an `about:blank` problem without a `code` extension); its `Status` is the HTTP status, and `Problem`, when set, holds the document.
- An `*Error` whose `Code` is a URI: the server answered a problem without a `code` extension, so its `Type` is the code. Branch on it, or have the server send quarry's code in the extension ([RFC 9457 problem details](../docs/http-errors.md#rfc-9457-problem-details)).

## Security

- The client encodes values with encoding/json and query parameters with `net/url`, so a value never changes a request's structure.
- Credentials are the caller's: set them on the `http.Request` the client's parameters are sent with.
- The server validates every request; the client's own refusals are a convenience, not a control.
- `DecodeErrorResponse`, `DecodeError` and the answer types decode whatever the server sends: bound the body you read (`http.MaxBytesReader`, `io.LimitReader`) before decoding an answer from a server you do not trust, and do not show an `Error`'s `Message`, `Details`, `Problem` or `FieldErrors` to end users as-is.

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package overview |
| `filter.go` | `Filter` and the functions of no row type that build one (`Compare`, `CompareList`, `Nested`, `AllOf`, `AnyOf`, `Negate`), `FilterOp`, `Cond` (a `Filter` marked with a row type), `And`, `Or`, `Not`, encoding, `ErrEmptyOr`, `ErrNegatedEmpty`, `ErrEmptyEvery`, `ErrOperand` |
| `query_fields.go` | Typed facet and relation capabilities |
| `group.go` | `TimeUnit`, the calendar buckets of a group term |
| `conformance_filters.go` | `ConformanceFilters`, the typed expressions shared by the client and server corpus tests under the unit build tag |
| `field.go` | `Field`, `Ordered`, `Text`, `Time`, `SortKey` and the sortable variants: each a name with its whole method set on a pointer, embedding none of the others |
| `moment.go` | `Moment` (`At`, `Now`, `Ago`, `FromNow`), `ErrSubSecond` |
| `quoted.go` | `Quoted[T]`, `Quote`, `QuotedScalar`: values of `json:",string"` fields |
| `array.go` | `Array`, `OrderedArray`, `TextArray` and their element conditions (`ArrayElement`) |
| `document.go` | `Document`, `Elements`, `Relation`, `Reference` |
| `geo.go` | `Geo`, `Point`, `Shape` (`Box`, `Polygon`) |
| `sort.go` | `Ordering`, `Asc`, `Desc`, and `Order` and `Sort`, an ordering and a list of them marked with a row type |
| `list.go` | `ListParams`, a list request of a row type, and `ListQuery`, the request apart from it: its encodings and the no-rows rule they refuse by |
| `patch.go` | `Nullable`, `ErrAbsentMember`, `Operation`, `Append`, `Pointer` |
| `item.go` | `ItemPath`, `ErrKeyValue`: a row's path below its collection, a segment per key value |
| `page.go` | `Page`, `PageInfo`, `FacetBucket`, `ExpandedRows`, `ExpandedRowsOf`: a list's answer |
| `row.go` | `GetParams`, `Row`: a get's request and answer |
| `numbers.go` | `Unmarshal`, `ExactNumbers`: the decode every answer shares, which keeps the digits of a number an `any` receives |
| `answer.go` | `FacetsAnswer`, `CreateAnswer`, `CreateIndexes`, `PatchAnswer`, `DeleteAnswer`, `Failure`: the facets and write answers |
| `error.go` | `Code` and the `Code*` constants, `Error`, `ErrorResponse`, `DecodeErrorResponse`, `DecodeError`: a refused request |
| `problem.go` | `Problem`, `FieldError`, `ProblemMediaType`: an RFC 9457 problem document, the rule that recognizes one and how it is read |
| `schema.go` | `Schema`, `SchemaList`, `SchemaVersion`, `SchemaVersionError` and the section types (`UniqueSchema` among them): the schema document; `Schema.ExpandPerItem` |
| `check.go` | `Schema.CheckCreate`, `CheckReplace`, `CheckMergePatch`, `CheckJSONPatch`: a write's members and operations in the server's order |
| `check_document.go` | A typed document held to its member rules, and the value a JSON Patch path names in one |
| `check_value.go` | One value's type and constraints, its decimals exact, and a relation's keys |
| `pattern.go` | A patch path resolved to its own rules or its most specific pattern's |
| `../tools/check-quarry-client-release.sh` | The candidate archive in a fresh consumer: module graph, dependencies, tests and the quick start |

## References

- [quarry](../README.md) · [Queries](../docs/queries.md) · [Patches](../docs/patches.md) · [HTTP contract and errors](../docs/http-errors.md) · [Client integration](../docs/integrations.md#go-client)

## License

[MIT](LICENSE).
