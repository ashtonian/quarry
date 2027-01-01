# Handle errors

How a server answers the errors quarry returns: which are the request's and which the server's, what an error body carries, how to match an error by its code, and how failures and retries are answered.

Every route answers an error quarry codes (`exchange.Coded`) with its problem: its code's status (`exchange.Status`) and `client.Error`. That is a parse error anywhere in the error's chain, and every refusal of the store:

- A key no row has (E2101).
- A unique value or key held already (E2093), naming the members whose values are held and the row of a batch ([what a conflict returns](write-rules.md#what-a-conflict-returns)).
- A reference or check constraint (E2099, E2100).
- A member left without a value where its column takes no NULL (E2124).
- A value its column cannot hold: a string past its length, a number outside its range, a time it would round out of range, or a value too long for an index (E2138).
- A request that reaches too many rows (E2098).

Any other error the route returns unanswered, for the binding to answer (`quarryhttp`'s `Fail`): the application's error handler (`quarryhttp.WithErrorHandler`) first, for the errors that are its own, such as its scope function's, and then the binding, as the failure it is ([failures](#failures)).

An application's own handler answers an error the same way: `exchange.Problem(err)` returns the problem answer, or the error itself when quarry does not code it, to send through its binding (`quarryhttp`'s `Send`), and `Fail` answers either.

## What a refused write names

An answer to a write a constraint refuses names the part of the request it is about, wherever the database and the declarations tell it:

- `details.constraint`: the unique constraint or foreign key; `details.key` is `true` instead for the key.
- `details.members`: the JSON names of the members that gave the constraint's columns their values. A column the server fills names none, so an answer without them is about no member the client sent.
- `path` and `details.field`: that member, where there is one alone.
- `index`: the row of a create's batch.

For example, the third row of a batch repeating a stored serial:

```
POST /api/devices  [{"serial":"A1"},{"serial":"A2"},{"serial":"S7"}]
409 {"code":"E2093","message":"a unique constraint holds the value already","path":"/serial","index":2,"details":{"constraint":"devices_serial_key","field":"serial","members":["serial"]}}
```

A server that words its own message for each constraint reads the names from the declaration (`Table.UniqueConstraints`) rather than repeating them.

## What a patch error names

A patch error names what it is about, so a client binds it to a form field or an operation without reading the message:

- `path`: the member it is about, its JSON Pointer.
- `details.field`: the resource field that pointer's first token names.
- `index`: from a JSON Patch, the operation, counting from 0 (from a batch create, the row). A merge patch's or a replace's refusal has none, since its body holds no operations.

For example:

```
PATCH /api/products/p01  {"category":"nope"}
422 {"code":"E2077","message":"invalid value for path '/category': value \"nope\" is not one of: electronics, clothing, books, home","path":"/category","details":{"field":"category"}}
```

## How error bodies are written

A `*quarryerr.Error` marshalled by a server itself writes the same members. `quarryhttp` encodes the body before writing anything and sends it with its `Content-Length`; middleware that rewrites the body, such as compression, must drop that header, as it must for `http.ServeContent`.

A `Details` entry an encoding cannot hold, such as a `NaN` from `strconv.ParseFloat`, is left out. The client still gets the status, code, message and the entries that encode, and the reporter (`quarryhttp.WithReporter`) receives an error matching `quarryhttp.ErrUnencodableDetails` that names each dropped entry and wraps its encoding error. The reporter also receives a `Write` that fails once the status is sent, on the same best-effort terms as the [schema routes](../reference/schema-routes.md). Without one, both are dropped.

`Send(w, r, exchange.Response{Status: status, Body: v})` answers a handler's own value the same way, in the encoding the request accepts: encoded whole before a header field is set or anything is written, then sent with its `Content-Length`, a failed `Write` going to the reporter.

A value that cannot be encoded, and an answer with no HTTP status, are answered as a fault of the server ([failures](#failures): the error handler first, then 500 E2130). Nothing is written and the header is as the application left it, so that answer carries no `ETag` of a row the client does not receive. Streaming a `json.Encoder` into the `ResponseWriter` instead sends the status before the encoder can fail, so the client receives a 200 with a truncated body.

## Request faults and server faults

A `*quarryerr.Error` a route returns means the request is at fault, and nothing else is one, but for the three coded 500s: E2120 and E2121 from the [schema routes](../reference/schema-routes.md), and E2122, a scope naming a tenant on a resource that declares no tenancy (`quarry.ErrTenantUnbound`, [tenancy](tenancy.md)). Each is answered with the catalog message alone, and `exchange.Problem` returns the error beside the answer for the binding's reporter, since it is the server's and may name what a client should not learn.

The codes of the [failures](#failures) (E2125 to E2130) are never a route's: `exchange.Failure` gives one to an error quarry does not code.

What the server supplied and cannot build is a plain error wrapping a sentinel, which quarry does not code. So a route returns it unanswered and the binding answers it 500 E2130, the error going to its reporter:

- A policy that does not compile (`filter.ErrPolicyInvalid`): a field the resource lacks, an operator or value the field's type does not take, a negated empty group, a membership lookup that does not apply.
- A policy-scoped relation built without the target's policy (`filtersql.ErrRelatedPolicyRequired`).
- A tenant-scoped relation table joined or looked up without a tenant (`filtersql.ErrRelationTenantRequired`).
- A relation declared or wired so it cannot be evaluated, such as one resolved outside SQL without a lookup (`filter.ErrRelationUnresolvable`).
- A missing tenant (`quarry.ErrTenantRequired`).
- A write's widened scope (`quarry.ErrWriteScope`).
- A patch schema path with no column (`patch.ErrSQLColumnMissing`).
- A computed column's expression refusing the dialect.
- A raw SQL fragment or a hand-built AST that does not build.

## Integers no provider stores

A request value no provider stores is the request's, refused before any statement runs:

- An integer above the int64 every provider stores ([integer storage](../reference/providers.md#integer-storage)) is E2073 as a filter operand, alone, in a set or in an array's `$contains`, as a typed field whose Go kind cannot hold it is.
- It is E2077 as a patch value or a key a membership change names.
- A cursor bound beyond it is E2082, since quarry mints no such cursor.

The same integer as a target key is the caller's `quarry.ErrKeyInvalid`, and as `Scope.Tenant` the server's `quarry.ErrTenantInvalid`.

## Reading a coded error

`exchange.Coded(err)` returns the coded error a client is answered with: a `*quarryerr.Error` anywhere in the chain, or a store refusal coded as above, which wraps the store's error so `errors.Is` and `errors.As` still find it.

- `exchange.Status(quarryerr.Code(pe.Code))` is its status; expose `Code`, `Message`, and appropriate `Details` in the error envelope.
- `Details` is keyed by `quarryerr.DetailField` (`"field"`, the request field a refusal is about, as the request named it: [the field rule](../../quarryerr/README.md#which-field-an-error-names)) and `quarryerr.DetailParameter` (`"parameter"`, the list parameter).
- Treat unrelated database/internal errors through your normal server error handling rather than labeling every failure a bad request.
- Do not leak underlying SQL or credentials through error details.

### What a refusal says

A refusal's message is written for whoever sent the request, in the terms the schema document uses:

- A value is named by its JSON kind (`a string`, `a number`, `a boolean`, `an object`, `an array`, `null`): `expected a boolean, got a string`.
- A document's member is named by its name and, where it is nested below another member, by its JSON Pointer below the field (`member "sku" at /by_key/k/1/sku is required on patch`). A whole write, a merge patch and a JSON Patch operation name it alike, however deep each reached. A field's type is named by its `data_type`.
- quarry's own text for a refused create, replace or patch names no Go type and no SQL column, and holds no struct tag: none is part of the API, and a client can act on none of them. The write corpora hold every refusal they produce to it (`quarrytest.AssertRequestTerms`).
- A Go value the server gives that its type does not write as JSON is refused in the type's own words (`invalid civil date "": expected YYYY-MM-DD`), without the type encoding/json's error names.
- What only the server's author can change, such as a column to declare JSON, is named by this documentation and by the errors of schema generation, not by a request's message.

Where quarry's own text does name a Go type, as schema generation's errors and a row's scan do, it writes the type as `gowalker.TypeText` does, an unnamed struct type's fields without their tags, so no tag value (a `description`, a `label`, anything an application keeps there) reaches a message. The module's source is checked for any other way of printing a type. Text quarry wraps from encoding/json's decoder or a driver is that library's own and can still print such a type with its tags.

## Joined patch errors

Patch validation can return joined parse errors.

- `errors.As` returns the first; applications needing all failures traverse the joined errors.
- An operation reports at most its first 10 failures, and the first carries the total in `details.failures` (`patch.DetailFailureCount`) when there were more.
- Declared enum/bounds failures expose `patch.ConstraintError{Constraint, Limit}` through each E2077's cause; [patch validation](patch-validation.md) defines the vocabulary and ordering.
- The application still owns its HTTP envelope and any translation of these typed causes into client details.

## Error codes and code tables

`errors.Is(err, quarryerr.CodeUnknownField)` matches a specific code through wrapping. `quarryerr.Codes()` returns every `quarryerr.Code`, sorted; each provides its wire string and default message, and `exchange.Status(code)` its HTTP status, which exchange's routes answer.

Each code is defined once, as a row of the `quarryerr.Code` table (`quarryerr.CodeUnknownField`) holding its message, and `quarryerr.Codes()` is that table. A status is the transport's, so the grammar packages hold none. Together these are the table:

- `filter.Codes()` and `patch.Codes()`, which list the codes their grammars raise.
- The verbs' refusals (E2090–E2093, E2096–E2101: `quarryerr.CodeConflict` and the others `exchange.Coded` answers).
- Schema discovery's E2078, E2120 and E2121 (`quarryerr.CodeSchemaNotFound`, `quarryerr.CodeSchemaEncodingFailed`, `quarryerr.CodeSchemaViewFailed`).
- E2094 (`quarryerr.CodePreconditionFailed`): a write whose row is not in the state its `If-Match` names, or a store verb's `quarry.Expect` or `quarry.ExpectVersion` states ([expected values](write-concurrency.md#expected-values)).
- The contract's E2095 and E2102 (`quarryerr.CodePreconditionRequired`, `quarryerr.CodePreferenceRefused`).

A limit both grammars enforce, such as E2074, is one value. The package imports no application error catalog. Consumers can map these values when registering their own catalog.

## Failures

A request can fail with no fault in it: the database aborts its transaction, its deadline passes, the server breaks. A route returns such an error unanswered, and the binding answers it with a problem like any other, whose message is its code's catalog text and says nothing of the error (`exchange.Failure`). [`quarryhttp` failures](../operations/http-binding.md#failures-no-route-answers) covers the server's side: the error handler, the reporter and what to log.

| Answer | The failure | What a client does |
|--------|-------------|--------------------|
| 503 E2128, with `Retry-After` | The database aborted the request's transaction to keep transactions serializable, or to break a deadlock (`quarry.ErrSerialization`) | Nothing was kept: send the request again after the wait |
| 500 E2129 | The `COMMIT`'s outcome is unknown (`quarry.ErrCommitUnknown`) | What the request wrote may have been applied: read the rows before sending a write again. A list or a get wrote nothing and may be sent again |
| 504 E2127 | The request did not finish within its deadline on the server | Send a read again; narrow a request that is too slow to finish |
| 499 E2126 | The request was cancelled before it finished | Nothing: its client left. One still connected reads it only from a server that cancels requests itself |
| 400 E2125 | The request body was not received whole | Send the whole body |
| 500 E2130 | Any other failure of the server | Report it; the server's log holds the cause |

The database's verdict on the transaction is read first, so a 500 E2129 or a 503 E2128 is answered even when the request's deadline has passed. A `COMMIT` settles past the deadline, and answering an unknown outcome as a timeout would invite a client to repeat a write that may have been applied. An application answers its own errors before these, such as an unauthenticated request's 401, with codes of its own.

`quarryclient` behind httpx's `retry.Transport` sends again the requests it may replay after a 503, waiting its `Retry-After`, and after a 504 ([retries](../operations/go-client.md#state-retries-and-telemetry)); the TypeScript SDK does not retry, and a caller's `fetch` wrapper decides. A caller that sends a refused request again itself waits the error's `RetryAfter` (`client.Error`) or `retryAfter` (`ApiError`, in milliseconds), which is absent when the answer asks for no wait.

## RFC 9457 problem details

Both clients read RFC 9457 problem documents (`application/problem+json`) as well as quarry's body, and ask for them (`Accept: application/json, application/problem+json`), so a server whose envelope is one keeps quarry's codes and per-member failures by mapping a `*quarryerr.Error` onto it:

| Problem member | From |
|---|---|
| `status` | `exchange.Status(quarryerr.Code(pe.Code))` |
| `detail` | `Message` |
| `code` (extension) | `Code` |
| `errors` (extension) | One `{"pointer": Path, "detail": Message, "code": Code}` per joined patch failure; `Path` is the member's JSON Pointer |

`type` names the server's own problem type; `about:blank`, with `title` set to the status phrase, is valid when it has none.

- A body is a problem when it is sent as `application/problem+json`, or when it is a JSON object whose `type` is an absolute URI or whose `title` is a string beside an integer HTTP `status`.
- A problem not also in quarry's shape takes its code from the `code` extension, else from `type` (none for `about:blank`), and its message from `detail`, else `title`. The `errors` entries are its field errors.
- The Go client keeps them as `client.Error`'s `Code`, `Message`, `Problem` and `FieldErrors` (`client.DecodeErrorResponse`, which `quarryclient` uses; [Go client errors](../reference/go-client-wire.md#decoding)).
- The TypeScript SDK keeps them as `ApiError`'s `code`, `message`, `problem` and `errors` ([client errors](../reference/typescript-sdk-errors.md#the-errors-a-call-throws)).

Both replay [`testdata/error_bodies.json`](../../testdata/error_bodies.json), which holds answers of each kind and what each reads as. httpx's `DecodeProblem`, accepting `application/json` problems, replays it too and recognises the same problems ([httpx problem details](https://github.com/ashtonian/pkg/blob/main/httpx/docs/requests.md#problem-details)).

exchange's routes answer quarry's own body, `client.Error`, for servers that have no envelope. A server that answers RFC 9457 has a problem writer for all its errors, not only quarry's: authentication, not-found and internal failures share its `type` URIs, `instance` and extension members.

It serves each route with its binding's `Read`, then `Route.Serve`, and writes an answer whose body is a `client.Error` through that writer with the mapping above, every other answer through the binding's `Send`. A quarry-specific problem writer would answer in a second, inconsistent dialect.
