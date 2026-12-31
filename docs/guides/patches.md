# Patch rows

How to patch rows: which operation to use, patches built in code, patches inside a JSON document, and the options of the SQL a patch compiles to.

## Choose the operation

```go
parsed, err := products.Table().ParsePatch(body)                      // RFC 6902 JSON Patch
parsed, err := products.Table().ParseMergePatch(body)                 // RFC 7396 JSON Merge Patch
updated, err := products.ApplyValidatedPatch(parsed, current) // apply to a Go value (patch.Applier)
set, err := patch.BuildPatchSQL(parsed, filtersql.Postgres(filtersql.PostgresConfig{}))
update, err := patch.ComposePatch(parsed)                     // the update for any store: SQL, or Apply to stored values
res, err := products.Update(ctx, parsed, quarry.ByID(id), scope)  // the scoped UPDATE, run on the provider
plan, err := quarryplan.Update(products.Table(), parsed, quarry.ByID(id), scope)   // its statements, not run
```

A field tagged `quarry:"server"` is a column only the server sets — a credential's fingerprint, a flag the issuer flips. `ParseMergePatch` refuses it, so no request body reaches it; `products.Table().ParseServerMergePatch(body)` admits it alongside the patchable fields, for the server's own writes, and the result applies through `ApplyValidatedPatch` and `BuildPatchSQL` like any patch. A server field the field-name tag hides (`json:"-"`) is addressed by its column.

`BuildPatchSQL` folds each column's ordered operations into one expression:

- Merge-patch objects merge into the stored document (nested nulls delete keys, siblings survive).
- `add`, `replace` and `remove` on a member of a JSON document write that member of the stored document (siblings survive) under RFC 6902's preconditions.
- `array_append`, and an `add` at a native array's end (`/tags/-`), append atomically.

Operations SQL cannot express — `move`, `copy`, `test`, any other write of an array element — fail with E2068 / E2070 and apply through `ApplyValidatedPatch`. See [How a patch compiles to SQL](../reference/patch-sql.md).

| Need | Use | Execution |
|---|---|---|
| Update a resource's rows, scoped to the tenant, live rows and policy | `ParseMergePatch` / `ParsePatch`, then `quarryplan.Update` | One `UPDATE … RETURNING` (plus relation statements in its transaction) |
| Update selected fields or recursively merge object members | `ParseMergePatch` | SQL or typed apply, within supported typed-document shapes |
| Replace a complete JSON document | JSON Patch `replace` | SQL or typed apply |
| Append one native array element atomically | JSON Patch `array_append`, or an `add` at the array's end (`/tags/-`) on an element path the schema allows (`/tags/*`) ([appending](patch-validation.md#appending-to-an-array)) | SQL or typed apply |
| Add, replace or remove one member of a JSON document, siblings kept | JSON Patch on a path pattern the schema allows (`/attrs/*`) | SQL, failing as RFC 6902 does where the stored document lacks the member ([document members](../reference/patch-sql.md#document-members)), or typed apply |
| Test a value, copy/move a value, or insert, replace or remove an array element | `ParsePatch` then `ApplyValidatedPatch` | Go application; persist with appropriate concurrency control |
| Set server-owned fields | `ParseServerMergePatch` | Trusted server code only |

### Reading a patch request

`Table.ParsePatchRequest(contentType, body, opts...)` reads a `PATCH` request's body in the grammar its `Content-Type` names, as the patch routes (`exchange.Routes`) read it:

- `application/merge-patch+json` (`quarry.MediaTypeMergePatch`) or `application/json`, which the SDK sends, is a merge patch.
- `application/json-patch+json` (`quarry.MediaTypeJSONPatch`) is a JSON Patch.
- Any other media type, or none, is 415 E2123, its `details.accept` the three types ([body media types](../reference/http-requests.md#body-media-types)).

The body is read no further than `MaxInputSize`, the size the patch parsers hold a body to, or 1 MiB when `MaxInputSize` is unlimited (`(*core.ParserConfig).PatchBodyLimit`); a longer one is 413 E2136. A binding that speaks another encoding carries the body to JSON text first, its media type with it (`application/merge-patch+msgpack` to `application/merge-patch+json`: [encodings](../reference/http-encodings.md)).

A body that cannot be read to its end, because the client went away or sent less than its `Content-Length`, is a `*quarryerr.BodyReadError` wrapping the reader's error, for a patch and a list body alike.

- It is not a `quarryerr.Error`, so `exchange.Problem` returns it as it is and a route returns it unanswered.
- It is not a server fault: the binding answers it 400 E2125 ([failures](../operations/http-binding.md#failures-no-route-answers)) and hands it to the reporter under that code, to log at `WARN`, as the [example server](../../examples/server/server.go) does, without an `ERROR` entry.

## Patches built in code

A server that builds a patch need not encode JSON to parse it back.

- `MergePatchMap(map[string]any{...})` validates a merge patch given as a map exactly as `ParseMergePatch` validates its body:
  - A nested `map[string]any` merges into a document.
  - Any other value (a Go value of the path's type, such as a `time.Time` or a struct, which replaces the document whole) replaces.
  - Null removes, null being what encoding/json writes as null: `nil` or a nil pointer, map or slice, at any depth.
- `ValidateOperations([]patch.RawPatchOp{...})` validates JSON Patch operations as `ParsePatch` does.
- `ServerMergePatchMap` and `ValidateServerOperations` do the same against the server patch schema, for the server's own writes.
- `ServerPatchMap(map[string]any{...})` is the server's patch that writes each member it names whole and leaves the rest:
  - A nested map replaces the document its field holds, where `ServerMergePatchMap` merges it in. Over a stored `{"a":0,"b":2}`, `{"spec": {"a": 1}}` stores `{"a":1}` through `ServerPatchMap` and `{"a":1,"b":2}` through `ServerMergePatchMap`.
  - `nil` clears the field, as a patch's null does, and ends a relation's memberships.
  - Each value is held to what a JSON Patch `replace` of its field is, and a refusal names the member's path with no index.

A `patch.ParsedPatch` holds what its parser validated and nothing changes it afterwards. `Operations()` and `AffectedPaths()` return copies, so changing one changes nothing the patch writes: to write something else, parse another patch.

Only a parser makes one that writes. `BuildPatchSQL` and `ApplyPolicy` return `patch.ErrUnparsed` for a zero `ParsedPatch`. A resource goes further and takes only the patches its own patch schemas validated (`ParsedPatch.ParsedFor`): `ApplyValidatedPatch`, `quarryplan.Update` and `quarryplan.UpdateBatch` return `quarry.ErrForeign` for a zero one or one parsed by another resource.

## JSON documents

A `map[string]any` or `json.RawMessage` field is a JSON document (`jsonb` on PostgreSQL, JSON text on SQLite, [one text per value](../reference/sqlite.md#stored-documents-and-arrays)); a struct field is too, once given `filter_ops`. Filtering one, whole or by its declared members, is in [queries](json-documents.md#json-documents) and [JSON paths](json-documents.md#json-paths). Patching one:

- Updates:
  - A merge patch merges recursively in SQL on every dialect and in `ApplyValidatedPatch` — siblings survive, nested `null` deletes.
  - Into a struct document column that holds no document, such as NULL, it writes the merged object whole, as its type writes it ([typed document behavior](typed-documents.md)); a map, typed or not, merges into `{}`, as RFC 7396 does, which for a typed map is the object its type writes.
  - A JSON Patch to `/attrs/color` is refused (E2076). With a `/attrs/*` path pattern it parses, and its `add`, `replace` and `remove` compile to SQL on both dialects, siblings kept, failing with E2077 where RFC 6902 does ([document members](../reference/patch-sql.md#document-members)).
- Typed documents have additional canonicalization and merge limits; see [typed document behavior](typed-documents.md).
- Empty JSON Pointer tokens address empty object keys, including intermediate keys, when the path schema allows them.

## Configuration

`PatchSQLOption`s for `BuildPatchSQL`. `ComposePatch` takes the ones that decide what the update writes (`WithAutoTimestamp`, `WithAutoTimestampAt`, `WithMonotonicTimestamp`, `WithAutoTimestampSQL`, `WithIncrement`, `WithSetTimestamp`, `WithSetNull`, `WithFindingsJudged`, `WithTimeFunc`, `WithCatalogColumns`) and `ComposedPatch.SQL` the ones that decide how its SQL reads (`WithStartParam`, `WithTable`, `WithChangePredicate`); each refuses the other's ([composed updates](../reference/patch-sql.md#composed-updates)):

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithStartParam(n)` | int | `0` | Placeholder offset: the first is `n+1`, as with `filtersql.WithStartParam` |
| `WithTable(table)` | string | none | The table the SET clause writes: each value written whole binds through the dialect's `AssignedParam(table, column, param)`. `quarryplan.Update` and `Resource.Update` pass the resource's table |
| `WithCatalogColumns(columns)` | `map[string]core.CatalogColumn` | none | The written table's columns as the catalog declares them, by name: a list type that writes itself (`driver.Valuer`) binds its elements to a column the catalog has as a native array, and what it writes to any other. A resource passes what its catalog check read |
| `WithAutoTimestamp(col)` | string | none | Also set `col` to the current time (once, even if the patch sets it) |
| `WithAutoTimestampSQL(col, expr)` | string, string | none | `WithAutoTimestamp` with `col` set to the SQL expression `expr` (the database's clock, `NOW()`) instead of a bound time — for a repository whose other writes stamp the database's clock |
| `WithAutoTimestampAt(col, at)` | string, `time.Time` | none | `WithAutoTimestamp` with `col` set to `at` rather than the clock's time |
| `WithMonotonicTimestamp(col, at, step)` | string, `time.Time`, `time.Duration` | none | `WithAutoTimestampAt` with `col` set to the later of `at` and the stamp the row holds plus `step`, `at` for a NULL one, evaluated on the row the update writes. `quarry.UpdatedAt` stamps so ([update stamps](lifecycle-columns.md#update-stamps)) |
| `WithIncrement(col)` | string | none | Also set `col` to `col + 1` (once, even if the patch sets it); repeat for each counter. `col` must be an identifier and differ from the timestamp column |
| `WithSetTimestamp(col, at)` | string, `time.Time` | none | Also set `col` to `at` as a change the update makes itself. A soft delete writes its deleted column so. Each column is named once among the sets, stamps and counters |
| `WithSetNull(col)` | string | none | `WithSetTimestamp` with `col` set to NULL: a restore clears its deleted column so |
| `WithFindingsJudged()` | — | off: `ErrUnjudged` | Compose a patch with [findings](patch-validation.md#keeping-broken-constraints), which the caller has judged against the row it leaves, refusing a `Null` and a `Member` itself; `ComposePatch` and `BuildPatchSQL` alone |
| `WithTimeFunc(fn)` | `func() time.Time` | `time.Now().UTC` | Clock for `WithAutoTimestamp` |
| `WithChangePredicate()` | — | off | Also render `PatchSQLResult.ChangePredicate`: true for a row the patch's columns change, over the SET clause's own placeholders and without the timestamp or increments; [Skipping unchanged rows](updates.md#skipping-unchanged-rows) defines its comparisons, each the dialect's `ChangedCondition`, or `ChangedDocumentCondition` for a document whose members the patch writes |

More on four of those options:

- `WithTable(table)`:
  - `AssignedParam` is what a dialect typed by its database's catalog (`filtersql.Dialect.WithCatalog`) casts where the database cannot type the parameter itself, as CockroachDB cannot a domain-typed or a `CITEXT[]` column's in some pgx execution modes ([CockroachDB's differences](../reference/cockroachdb.md#differences-from-postgresql)).
  - Without it each value binds as the database types it, and `filtersql.Cockroach`, which must be told each written column's type, refuses the write with `quarry.ErrCatalogUnchecked`, as it does a table its catalog lacks (`quarrycrdb.ReadCatalog`).
- `WithCatalogColumns(columns)`: without it, a native array of a list type that writes itself must be declared (`quarry.ColumnType`).
- `WithMonotonicTimestamp(col, at, step)`:
  - The dialect's `MonotonicStamp` (`GREATEST($n, col + INTERVAL 'n microseconds')`, SQLite's `quarry_stamp`) evaluates it, and `ComposedPatch.Apply` alike (`corevalue.StampAfter`).
  - `step` is a positive whole number of microseconds, else `ComposePatch` refuses it; a column coarser than that steps by its resolution.
- `WithSetTimestamp(col, at)`: unlike a stamp, written only beside a column the patch assigns, it is a column the update assigns. So an update whose patch assigns none still writes, stamps and counts its rows, and `WithChangePredicate` compares it.

Parsers take a `*core.ParserConfig` (see [schema/configuration](declare-a-resource.md)):

- `MaxDepth` — pointer segments, and merge-patch nesting.
- `MaxDocumentDepth` — the nesting of the document a value leaves at its field.
- `MaxInputSize`.
- The JSON decoder.

Two bounds are the patch schema's:

- `PatchSchema.MaxOperations` (default `50`) bounds operations per patch, merge patches counted as above (E2066).
- `PatchSchema.MaxRelationValues` (default `1000`) bounds the keys of one relation operation (E2119).
