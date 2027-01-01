# Go client requests and answers

How [`quarry/client`](../../client/README.md) encodes a request and decodes an answer: conditions, list and get parameters, item paths, patches, the answer types, exact numbers, writes checked against the schema document, and what the client refuses itself. For people writing or generating a Go SDK.

The handles that build conditions are in [Go client field types](go-client-fields.md). Sending the requests is [`quarryclient`'s](go-resource-client.md).

## Encoding

- **Cond** encodes every condition in operator form (`{"name":{"$eq":"a"}}`), so a document value whose members start with `$` is never read as operators. `And` and `Or` flatten nested groups, so a filter built up in a loop stays within the server's nesting depth. The zero `Cond` matches every row and encodes as `{}`.
- **ListParams** encodes the list parameters the server's `ParseList` reads (`filter`, `sort`, `cursor`, `offset`, `page_size`, `include_total`, `include_deleted`, `search`, `facets`, `group_by`, `aggregate`, `group_sort`, `group_limit`, `include`, `fields`, `expand`, and `fields[<relation>]` for each relation in `ExpandFields`) and leaves zero members out.
  - `Values` encodes them as a query string, `Body` as the JSON document the server's `ParseListBody` reads from a POST to the collection's `/query` or a QUERY of the collection, for a request too large for a URL.
  - The query joins a name list's elements by commas and the server splits them, so an element listing names apart by commas (`Expand: []string{"a,b"}`) is those names. `Body` sends them split, and `client.Schema.ExpandPerItem` checks them split, so every transport carries the same request and gets the same verdict.
  - `IncludeTotal` is a `Total`: `TotalExact` counts the matching rows, and `TotalEstimated` takes the server's estimate of a large population where it has one (PostgreSQL), which the page flags in `PageInfo.TotalCountEstimated`.
  - `GroupBy`, `Aggregate`, `GroupSort` and `GroupLimit` ask for [groups and aggregates](../guides/groups-and-aggregates.md), answered as `Page.Groups`: `Groups{Items []Group, Truncated bool}`, each `Group` its `Key` by term, its `Count` and its `Values` by aggregate, canonical text or nil.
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
| `PatchAnswer[T]` | a patch, replace or restore of one row or of a batch | `Updated` (the rows as the write left them), `Failed` (`[]Failure`: `ID`, `Code`, `Message` of each batch key that matched no row, E2101); `ETag`, the answer's header field of a one-row write |
| `DeleteAnswer[T]` | a delete of one row or of a batch | `Deleted` (the rows as they were before the delete), `Failed` (`[]Failure`) |
| `Error` | a refused request (`DecodeErrorResponse`, `DecodeError`) | `Status`, `Code`, `Message`, `Path`, `Index` (a JSON Patch operation's position), `Details`; `Problem` (`Problem`: an RFC 9457 document's `Type`, `Title`, `Status`, `Detail`, `Instance` and `Extensions`) and `FieldErrors` (`FieldError`: `Pointer`, `Detail`, `Code` of each entry of its `errors` extension) |
| `Schema`, `SchemaList` | the schema routes | the document's `Revision` (its identity with `Resource`, and the schema route's `ETag`), `Key`, the writes it states (`Operations`, `KeySource`), the `Filter`, `Patch`, `Create`, `Replace`, `Sort`, `Search`, `Mask`, `List` and `Write` sections, and `Unique` |

### Row, create and schema answers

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
  - `List` (`ListSchema`: the page sizes, `MaxExpandRows`, `DeletedRows`, whether a list may set `IncludeDeleted`, E2067 otherwise, nil from a server that predates the member, the `Totals` the resource answers `TotalsUpTo`, the most rows a total's count reads, and `MaxAggregatedRows`, the most a list's facets and groups aggregate).
  - `Write` (`WriteSchema`: `MaxRows` and `MaxPairs`).
  - `Unique` (`UniqueSchema`: each declared unique constraint's `Name` and `Fields`, a create's conflict targets).

### Item types and expanded rows

`T` is the type the items decode into: the row type, a narrower struct for a field mask (`ListParams.Fields`, `GetParams.Fields`), whose items hold the masked members only, or `json.RawMessage` to keep each item as sent. A list stays a list of the row's rows, typed by its conditions, whatever its items decode into: `quarryclient`'s `ListInto` and `PagesInto` decode a `ListParams[Row]`'s page into another type.

A `Row`'s object carries the row's members and its own (`_path_relations`, `_path_truncated`, `_relations`, `_truncated`, `_expanded`) side by side; decoding splits them, so `Item` holds the row's members alone, in the order sent, and encoding writes them back after the item's. The `ETag` and `Location` members are `json:"-"`: the server sends them as header fields, which the body does not carry, and `quarryclient` fills them from the answer.

An expansion (`ListParams.Expand`, a relation the schema field marks `Expandable`) returns the relation's rows one hop away beside the page. `Relations[relation][owner]` names an item's related keys, and `ExpandedRows[U](page, relation)[key]` is that row as `U`, the target's row type or a narrower one for the relation's mask (`ListParams.ExpandFields`). Each row comes once however many items name it.

The server caps the rows:

- Per item: the relation's `ExpandLimit`, 20 by default; an item cut there is in `Truncated`.
- Per page: `MaxExpandRows`, 500 by default, shared among the expansions over the page size. A page too large to carry one row per item is E2067 on `page_size`.

The schema document states both caps (`FilterFieldSchema.ExpandLimit`, `client.Schema.List`), and `client.Schema.ExpandPerItem(relation, params)` computes from them the most rows of `relation` each item of the page carries:

- It reads `params.PageSize` under the resource's page sizes; an endpoint may set its own (`quarry.PageBounds`), which the document does not state, so pass the rows of the page the endpoint reads.
- `quarryclient` holds no request to it: a page too large is the server's to refuse.
- `ExpandPerItem` returns the refusal of `params.Expand` as an `*Error` without a `Status`, in the server's order: a name of no field (E2071) or of no expandable relation (E2083), then a page too large (E2067 on `page_size`).
- It counts neither `ExpandFields` nor `Include`: a mask of a relation not expanded and more than three relations included and expanded together are the server's to refuse, which it does before a page too large.
- A document whose `list` bounds no page, a page size or `max_expand_rows` that is not positive or a default page size past the maximum, is refused as it is decoded, and a `Schema` built by hand with one makes `ExpandPerItem` return an error.

`Page`, `CreateAnswer`, `PatchAnswer`, `DeleteAnswer` and `FacetsAnswer` encode a nil `Items`, `Created`, `Updated`, `Deleted` or `Facets` as `[]` or `{}`, as the server does, so a test server built on them answers what a real one does.

### Numbers in an answer

A number an `any` receives, at any depth of a `map[string]any`, a `[]any`, an `any` or a struct's member of one of these, decodes as a `json.Number` of the digits sent, not a `float64`, which would round `9007199254740993` and `0.1234567890123456789`. So a row read, changed and sent back keeps the document's numbers, and it holds what the same row holds on [the server](value-model.md#numbers-in-a-stored-document).

A member whose Go type is a number is that number: declare a struct field of the type the application computes with, or read a `json.Number` with its `Int64` or `Float64`.

`Page`, `Row`, `CreateAnswer`, `PatchAnswer`, `DeleteAnswer`, `Nullable`, `ExpandedRows` and an `Error`'s `Details` decode so with `json.Unmarshal`, a `json.Decoder` and `encoding/json/v2` alike. `Unmarshal(data, &v)` decodes any other type that way: rows an application reads as `json.RawMessage`, or a type defined over an answer's (`type Devices client.Page[Device]`), which has none of its methods. A type whose own `UnmarshalJSON` decodes with `json.Unmarshal` reads a `float64` inside it.

A struct that embeds an answer takes its methods, so encoding/json reads and writes it as that answer and leaves the struct's own members alone. Hold the answer in a named field, or decode the body into the answer and then into a struct of the members beside it.

`DecodeErrorResponse(ErrorResponse{Status, Header, Received, URL, Body})` reads any non-2xx answer:

- A body in quarry's shape (a JSON object whose `code` and `message` are strings) fills the `*Error`'s `Code`, `Message`, `Path`, `Index` and `Details`. `path`, `index` and `details` are read one by one, so a member of another JSON type is left out and the code and message are kept.
- An RFC 9457 problem document is kept as `Problem`, with the object entries of its `errors` extension as `FieldErrors`:
  - It is a body sent as `application/problem+json` (`ProblemMediaType`, in any case and with any parameters), or a JSON object whose `type` is an absolute URI or whose `title` is a string beside an integer HTTP `status`; a lone `status` or a bare-word `type` belongs to other error envelopes.
  - Its `Type` and `Instance` resolve against `URL` without its credentials, query and fragment. The query is left out because a fragment-only reference resolved against the whole URL keeps it, and that URI becomes the `Code`, carrying a list's filter and search text.
  - `Type` is `about:blank` when absent or empty, a standard member of the wrong JSON type is dropped, as RFC 9457 requires, and every other member is kept in `Extensions` as sent.
  - `Problem.Status` is advisory and never replaces `client.Error.Status`.
  - A problem not also in quarry's shape takes `Code` from its `code` extension, else its `Type` (none for `about:blank`), and `Message` from its `detail`, else its `title`.
- Anything else (a proxy's page, an empty body, other JSON) leaves the `*Error` no `Code` and no message.
- `Retry-After`, whatever the body is, becomes `RetryAfter`: its seconds, or the time from the answer to its date, 0 for one already past. The answer's time is `Date` in `Header`, else `Received`. A field that is missing, repeated or neither form leaves it nil.

`DecodeError(status, body)` is `DecodeErrorResponse` of an answer whose header and URL are unknown: a problem is recognized by its members, its URIs stay as sent and `RetryAfter` is nil. The TypeScript SDK reads every answer alike, and both replay [`testdata/error_bodies.json`](../../testdata/error_bodies.json) ([RFC 9457 problem details](../guides/error-handling.md#rfc-9457-problem-details)).

Match the `*Error` with `errors.As`, and its code with `errors.Is`: a `Code` is an `errors.Is` target. The `Code*` constants are the codes quarry answers ([error codes](error-codes.md)), named as quarry's core package names them; an application answers codes of its own beside them, which arrive as a `Code` with no constant. A batch's `Failure.Code` from quarry's routes is `CodeNotFound` (E2101).

Decoding a `Schema`, alone or in a `SchemaList`, refuses a document whose `version` is not `SchemaVersion` with a `*SchemaVersionError`: the server raises the version when a member is removed, renamed or redefined, so a client that reads another version would misread it.

`client.Schema.Revision` is a hash of the document's content, so a cache keys a document by `Resource` and `Revision`: two documents with both equal are one document. A server whose grammar differs per request (quarry/exchange's `RegisterResourceViews`, a tenant's declared fields) serves each request its view's document, with its own revision.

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

A body is anything encoding/json encodes: a generated struct, a map, or a `json.RawMessage`. A refusal is an `*Error` with the server's `Code`, `Path`, `Index` and `Details` and no `Status`, or several joined, which `errors.AsType[*Error]` finds the first of and `Unwrap() []error` lists. A `nil` is not the server's acceptance: it validates every write itself, and [some refusals the document does not state](../guides/patch-validation.md#checking-a-write-before-it-is-sent). No default is filled in. `quarryclient.WithWriteChecks` makes these checks for every write a `quarryclient.Client` sends.

```go
err := schema.CheckCreate(DeviceCreate{Name: ""})
refused, ok := errors.AsType[*client.Error](err)
if ok {
	fmt.Println(refused.Code, refused.Path) // E2077 /name
}
```

## What the client refuses

The client refuses what the grammar cannot express and a list for no rows the server refuses (`ListParams.NoRows`), which needs no schema; the server judges everything else (an operator a field does not allow, a value out of bounds, a distance past the Earth's circumference). A filter is refused where it is built: it carries its error (`Filter.Err`, of the `Filter` a `Cond[T]` is) from then on, and encoding it, `client.ListQuery.Values` or `client.ListQuery.Body` returns it.

Operands are encoded when their condition is built, by encoding/json with their own `MarshalJSON`, one declared on the pointer included, and tag options, so a built filter's wire value is fixed. Changing a document, a slice, a pointer's target, raw JSON or the state a marshaler reads changes neither `client.ListQuery.Values` nor `Body` afterwards, in a filter alone or shared by several, and a number keeps the text it was encoded with.

A patch `Operation` is held to the same rule: its value is encoded when the operation is built (`Add`, `Replace`, `Test`, `Append`, an `Array`'s or a `Relation`'s methods), it carries `ErrOperand` for a value encoding/json refuses (`client.Operation.Err`), and marshaling a document holding it returns that error.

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
- `*Error` with no `Status`: the client refused, before anything was sent, a list for no rows (`ListParams.NoRows`) beside a parameter that shapes rows or asking for nothing, a caller asked `client.Schema.ExpandPerItem` about expansions the server refuses, or a [check of a write](#checking-a-write) refused it.
