# Error codes

Every error code quarry answers a request with, its HTTP status and its message. For a client matching on a code and a server mapping one to an answer.

`exchange.Status(code)` answers each code's status, the HTTP column below, and `code.Class()` what kind of failure it is, the Class column, so a handler that writes `client.Error` itself, or answers off HTTP, needs no table of its own. A code quarry no longer raises is retired, never given to another error: [`testdata/retired_error_codes.json`](../../testdata/retired_error_codes.json) lists each with the release that last raised it.

## Which status a code has

Each code has one status, by this rule:

- **A refusal HTTP has a status for** is answered with it:
  - 401: the request is not authenticated. 403: its principal may not make it.
  - 404: no such schema, or no such row in the request's scope.
  - 409: the stored rows refuse the write, a held member, a unique value or a reference.
  - 412: a precondition fails. 428: a required one is missing.
  - 413: a request body is over its limit.
  - 415: a request body is in a media type the route does not read.
- **400** is a request that does not read as what it is sent as: a body that was not received whole or does not parse in its media type, or a value that is no UUID, coordinate, distance or polygon. A geo operator the database has none of, and a preference refused under `handling=strict`, are 400 too.
- **422** is every other refusal: the request was read, and the resource's grammar, declaration or limits refuse it. What a URL carries is held to it, so a filter over `MaxInputSize`, or one that is not JSON, is 422 where a body is 413 or 400. A body that is JSON of another shape than its request takes is 422. A code quarry does not define is 422.
- **499, 500, 503 and 504** are failures no request is to blame for ([failures no route answers](../operations/http-binding.md#failures-no-route-answers)).

## Which class a code has

`quarryerr.Code.Class` says who a failure is down to, and so what its receiver does:

- **`request`** (`ClassRequest`): the request is refused, and is refused again as it is, unless the rows it met have changed. A body its client did not finish and a request its client gave up on are the request's too. Its status is 4xx.
- **`server`** (`ClassServer`): no request is to blame, and the server's logs say what failed. It does not say whether to send the request again. A deadline (E2127) is one: quarry's own write kept nothing, but a route may have done other work before it.
- **`retry`** (`ClassRetry`): nothing was kept, and the same request may succeed. Send it again.
- **`unknown_outcome`** (`ClassUnknownOutcome`): the write may have been applied. Read before sending it again.

The last three are 5xx. A code quarry does not define has no class.

## The codes

<!-- BEGIN rendered error-codes: edit the code, then go test -tags=unit -run TestDocTables ./internal/apitest/wire -update -->

| Code | HTTP | Class | Meaning |
|---|---|---|---|
| E2061 | 422 | request | Filter cost exceeds `MaxCost`, or a list matches more rows than its facets or groups aggregate (`quarry.MaxAggregatedRows`) |
| E2062 | 422 | request | `$in` / `$nin` value is not an array |
| E2063 | 422 | request | A filter exceeds `MaxInputSize`, in a URL or as a list body's `filter`. A body over its own limit is E2136 |
| E2064 | 422 | request | Patch operation not allowed on the path, or a null that clears a field whose operations allow no `remove`: a JSON Patch `replace` or `add` of null, a merge-patch null, or a replace body's null over a stored value; and a patch that removes or nulls a field `required` on `patch`, or moves from it |
| E2065 | 422 | request | The key of the row at a page boundary too large for a cursor, or its sort values on a page built outside `List` ([long sort values](../guides/lists.md#long-sort-values)) |
| E2066 | 422 | request | Too many patch operations |
| E2067 | 422 | request | Malformed or unsupported list parameter (`include_total=exact` on a resource that answers estimated totals alone included), a list parameter given twice, a query string that does not decode, or a query parameter a write route does not read (any but a batch's `id[]` and a create's `on_conflict` and `resolution`); a create's `on_conflict` naming no declared unique constraint, or `resolution=merge` on a resource that serves no update |
| E2068 | 422 | request | `test` cannot compile to SQL |
| E2070 | 422 | request | Patch operation cannot compile to SQL (move, copy, a nested path SQL cannot address, a native array's element other than an `add` at its end, `array_append` on a document, or what the dialect refuses to write, test or compare) |
| E2071 | 422 | request | Unknown filter field |
| E2072 | 422 | request | Operator not allowed |
| E2073 | 422 | request | Value does not fit the field |
| E2074 | 422 | request | `MaxDepth` or `MaxDocumentDepth` exceeded |
| E2075 | 422 | request | Invalid JSON Patch operation or pointer |
| E2076 | 422 | request | Patch path not in the schema: a field the resource does not declare, or a path below one that no pattern allows |
| E2077 | 422 | request | Patch value invalid. A member a typed document's type does not declare is one, at the member's path, in a value or below a path the schema allows: the schema holds the path, and it is the document that the type does not take |
| E2078 | 404 | request | Schema not found |
| E2079 | 422 | request | Sort field not allowed |
| E2081 | 422 | request | Too many sort fields |
| E2082 | 422 | request | Invalid cursor |
| E2083 | 422 | request | Invalid relation |
| E2084 | 422 | request | Patch path forbidden by policy |
| E2085 | 422 | request | Patch value violates policy, or a created row the scope's policy does not admit (`Index`: the first) |
| E2086 | 422 | request | A filter in a URL that is not JSON (a member named twice, invalid UTF-8 or data after the document included), a malformed `$and` / `$or` / `$not`, or a body that is JSON of another shape than its request takes. A body that is not JSON is E2137 |
| E2087 | 422 | request | Value not in the enum |
| E2088 | 422 | request | Array or document exceeds `MaxArraySize` |
| E2089 | 422 | request | Too many filter conditions |
| E2090 | 422 | request | A create body leaves out a member it must name: a field `required` on `create`, a key column under `ClientKeys`, or under `ClientOrGeneratedKeys` a key column when it names another; a replace body leaves out a member `required` on `replace`, or one whose field holds no NULL and declares no default on replace |
| E2091 | 422 | request | A create body names a member a create does not take from a client: a server, read-only, tenant, lifecycle or computed field, or the key under `GeneratedKeys` or `DatabaseKeys`; a replace body names a member the resource stores no column of |
| E2092 | 409 | request | A replace body carries a member the replace does not write (the key, the tenant, a lifecycle, `create`, `server`, computed or read-only field) with a value other than the stored one, or, for the key, the one the replace is addressed by; nothing is written |
| E2093 | 409 | request | A write the key or a declared `Unique` refuses: the value is held by another row (`quarry.ErrConflict`). `details.key` or `details.constraint` names which, `details.members` the members that gave its values, and `index` the row of a create's batch; for one member, `details.field` and `path` name it too |
| E2094 | 412 | request | `If-Match` names no tag the row has, or `If-None-Match: *` names a row that exists ([conditional requests](conditional-requests.md)); or a store verb's row does not hold what `quarry.Expect` or `quarry.ExpectVersion` states, a batch's `details.rows` naming each by position ([expected values](../guides/write-concurrency.md#expected-values)). Nothing is written |
| E2095 | 428 | request | A write of an existing row without `If-Match` on routes built with `exchange.RequirePreconditions`: a replace, patch or delete, a batch among them, or a create with `resolution=merge`. `details.header` is `If-Match`, and a batch's or a merge's `details.route` the item route, which takes a row's `ETag` |
| E2096 | 422 | request | A create batch of more rows than its `MaxRows` (`WriteLimits`); also matches `quarry.ErrTooManyRows` |
| E2097 | 422 | request | Two rows of a create batch share a key, or the values of a declared `Unique` (NULLs distinct), or spell one value of the conflict target two ways; `details.rows` names both |
| E2098 | 422 | request | An update, delete or restore that reaches more rows than its `MaxRows` (`WriteLimits`), or a create or update whose relation membership changes name more junction rows than its `MaxPairs` (`details.count` and `details.limit`, and `details.field` naming the relation whose changes pass it; a create's `index` names the row past it), refused before anything is written; also matches `quarry.ErrTooManyRows` |
| E2099 | 409 | request | A reference refuses the write, the schema's foreign key's: a delete a has-many's `Restrict` or a belongs-to refuses, or a row naming a related row that does not exist or is another tenant's ([references](../guides/relations.md#references)). On PostgreSQL and CockroachDB `details.constraint` names the foreign key, and `details.members`, with `details.field` and `path` for one, the members that gave its columns; SQLite reports neither |
| E2100 | 422 | request | A check constraint refuses the row; the constraint is not named |
| E2101 | 404 | request | The scope reaches no row with this key: none is stored, it is outside the scope, or no key column holds the text; in a batch, a `failed` entry |
| E2102 | 400 | request | `Prefer: handling=strict` with a preference the route does not apply; `details.tokens` names them ([preferences](conditional-requests.md#preferences)) |
| E2103 | 422 | request | A create's `on_conflict` target of a tenant-scoped resource does not hold the tenant column, so another tenant's row could conflict; `details.constraint` names the target, the key's none ([resolving conflicts](../guides/creates.md#resolving-conflicts)) |
| E2104 | 422 | request | A create's `on_conflict` target holds a column the server or the database fills (a generated or database key, part of a generated composite key under `ClientOrGeneratedKeys`, or a `DatabaseDefault` column). `details.constraint` names the unique constraint when the target is a named constraint ([resolving conflicts](../guides/creates.md#resolving-conflicts)) |
| E2112 | 400 | request | Invalid geo coordinates or box |
| E2113 | 400 | request | Invalid geo distance |
| E2114 | 400 | request | Invalid geo polygon |
| E2115 | 400 | request | Geo operator or shape not supported by the dialect |
| E2116 | 400 | request | Invalid UUID |
| E2117 | 422 | request | `move`, `copy` or `test` on a relation path, refused by `BuildPatchSQL` when a hand-built schema allows it; a generated schema allows none of them, so the parser refuses them as E2064 |
| E2118 | 422 | request | Relation patch value is not a set of keys: an `add` or `remove` naming none, or a null key (a value that is not a list, or a key of the wrong type, is E2077) |
| E2119 | 422 | request | Relation patch exceeds its maximum: more keys in one relation operation than `PatchSchema.MaxRelationValues`; `Details` holds `count` and `limit` |
| E2120 | 500 | server | A schema discovery handler could not encode its document |
| E2121 | 500 | server | A schema discovery handler's view function failed (`exchange.RegisterResourceViews`) |
| E2122 | 500 | server | A scope names a tenant on a resource that declares neither `quarry.TenantColumn` nor `quarry.Global` (`quarry.ErrTenantUnbound`): the server's configuration, answered with the catalog message alone and the error going to the binding's reporter |
| E2123 | 415 | request | A request body whose `Content-Type` names a media type its route does not read, or names none: a create's, a replace's or a list query's other than `application/json`, a patch's other than `application/merge-patch+json`, `application/json-patch+json` or `application/json`. `details.accept` lists the types the route reads, and the answer sends them as `Accept`, and as `Accept-Patch` to a `PATCH` or `Accept-Post` to a `POST` ([body media types](http-requests.md#body-media-types)) |
| E2124 | 422 | request | A write leaves a member without a value where its column takes no NULL: a create's body leaves it out and no default fills it, or a body or a patch sets it to `null`. `details.field`, `details.members` and `path` name the member, and `index` the batch row where the provider can tell. A column no body of the write fills (a server field, the tenant, a lifecycle column) is the server's to fill, and stays the store's error |
| E2125 | 400 | request | A request body the server did not receive whole: the client sent less than it declared, or left (`*quarryerr.BodyReadError`). A [failure](../guides/error-handling.md#failures), as E2126 to E2130 are: the binding's answer to an error no route answers, with the catalog message alone and the error going to its reporter |
| E2126 | 499 | request | A request whose context was cancelled before it finished, as when its client left, which then reads no answer: the status is for the request log and an intermediary |
| E2127 | 504 | server | A request that did not finish within its context's deadline |
| E2128 | 503 | retry | A transaction the database aborted to keep transactions serializable or to break a deadlock (`quarry.ErrSerialization`). Nothing was kept, and `Retry-After` says when to send the request again |
| E2129 | 500 | unknown_outcome | A `COMMIT` whose outcome is unknown (`quarry.ErrCommitUnknown`): what the request wrote may have been applied, so read before sending a write again |
| E2130 | 500 | server | Any other failure of the server that no request is to blame for |
| E2131 | 422 | request | A create's `on_conflict` target the database resolves no conflict on: a `DEFERRABLE` constraint holds it, which `details.constraint` names, an index holds it that compares a column more finely than the column does, or the key is held unique by a constraint over fewer columns. `details.parameter` is `on_conflict` ([refused conflict targets](../guides/creates.md#refused-conflict-targets)) |
| E2136 | 413 | request | A request body over its limit: a create, replace or patch over `MaxInputSize` (1 MiB when that is unlimited), or a list body over `MaxListBodySize` |
| E2137 | 400 | request | A request body that does not parse in its media type: text that is not JSON, a member named twice, invalid UTF-8, data after the document, or nothing at all; or a body its codec does not decode |
| E2138 | 422 | request | A write gives a column a value it cannot hold: a string longer than its length, a number outside its range, or a time it would round past the year 9999 or the end of the day, on PostgreSQL and CockroachDB, or a value too long for an index, a row or a text search on PostgreSQL. `details.members` names the members that gave it; for one, `details.field` and `path` do too. `index` is the batch row where the provider can tell. A value the server fills a column with is the server's, and stays the store's error |
| E2139 | 401 | request | The request is not authenticated |
| E2140 | 403 | request | The request is not allowed |

<!-- END rendered error-codes -->

`ErrorCode()` and `ErrorMessage()` support structural error introspection without a framework dependency; `errors.Is(err, quarryerr.CodeUnknownField)` holds through wrapping, and the original cause remains reachable.

See [the TypeScript client](typescript-sdk-errors.md#the-errors-a-call-throws) for `ApiError` and client-side schema-validation errors.
