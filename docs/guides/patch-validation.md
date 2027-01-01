# Validate a patch

What a patch must satisfy before it is written: the shape of its body, its limits, the paths a schema admits, how each value is judged, and what a failed parse returns. Also how to keep a row whose stored value already breaks a constraint, and how a client checks a write before sending it.

JSON Patch bodies must be arrays of operations; resource Merge Patch bodies must be objects. A root `null` is rejected rather than treated as an empty update. An operation carries only the value it writes: a `remove` of a field, a `move` and a `copy` have no `PatchOperation.Value`, whatever `value` member the client sent. A `remove`, a merge-patch null and a `move`'s source are null writes, so the path's validators run with null.

## Operation limits

Every patch schema — generated, or built with `patch.NewPatchSchema` — has `PatchSchema.MaxOperations` `patch.DefaultMaxOperations` (50) unless it is set (0 is unlimited).

- It bounds the operations a patch counts, never a create or a replace body, which names each member of its schema once however many there are (`ParseCreateMembers`, `Parser.ParseMembers`), nor a server's patch of whole members (`ParsePatchMembers`).
- Code generators can read this constant without constructing a resource.
- JSON Patch may repeat an operation on one field up to this count; a body budget must account for each operation's path and value envelope.
- The parser's raw-input byte limit and declared field-value bounds remain independent limits.

## Relation keys and their limits

A relation operation's value is a list of target keys, decided when it parses so that nothing the parser accepts is refused later for its shape.

- A key is never null (E2118), so a relation's membership type cannot be nullable (`[]*string` fails schema generation and `patch.RelationPath`).
- A merge-patch `null`, like a JSON Patch `replace` with `null`, is the clear — the same operation as `[]` — since RFC 7396 reads null as removing the member and the member is the membership. The schema document's `nullable` for a relation path says so.
- An `add` or `remove` names at least one key (E2118), and a value that is not a list, or a key of the wrong type, is E2077.
- Each key takes its target key's wire form: a JSON string for a key tagged `json:",string"` (`patch.RelationPath`'s `wire`).

`ApplyValidatedPatch` changes the field that holds the relation (`Tags []string` tagged `relation:"…"`) as the update changes its pair rows: an `add` joins the keys it names to those the row holds, a `remove` takes them out, a `replace` leaves just those it names, and each key is there once.

- Keys are compared by their canonical values, as Go holds them. A pair table whose key column compares text case-insensitively holds one key where the field holds `"a"` and `"A"`.
- A relation declared between resources (`quarry.Related`) has no field in the row, so a patch of its membership is refused in memory (E2076) and applies through an update.

The keys of one operation are bounded:

- The parsers keep each key once, in the order first named.
- They refuse more than `PatchSchema.MaxRelationValues` (`patch.DefaultMaxRelationValues`, 1000; 0 is unlimited) with E2119 (422), before any SQL exists. Its `Details` hold the count (`patch.DetailValueCount`, `"count"`) and the limit (`patch.DetailValueLimit`, `"limit"`).
- The schema document serves it as `max_relation_values`.

Every key is a junction row written or removed per owner, the rows the update targets, so one write's membership changes are bounded as a product too. `quarry.Limits.MaxPairs` (`quarry.DefaultMaxPairs`, 10,000) bounds the target's rows times the keys its relation operations name, summed over the operations ([write limits](write-rules.md#write-limits)).

- A key target past it is E2098, matching `quarry.ErrTooManyRows`, with the pairs it names (`details.count`) and the limit (`details.limit`), before any statement runs.
- A filter target holds at most `MaxPairs` over those keys rows (`quarryplan.UpdatePlan.MaxRows`), so one that matches more is refused as one past `MaxRows` is, before anything is written.
- A replace's removal of the members it leaves out is not counted: the pairs stored bound it, not the request.
- The schema document serves the bound as `write.max_pairs`.

## Schema paths

A schema's paths are its own:

- `NewPatchSchema(resource, paths)` checks every key as a policy checks its patterns, every path schema and its operations. A key is checked as a JSON Pointer, its leading `/` included, whose tokens are each a literal, `*` or `**`; `name` or `attrs/*` is refused, since a request path would never match it.
- `NewPatchSchema` keeps copies of the path schemas, so changing one after the call changes nothing the schema parses.
- `AddPath` adds a copy of a path — refusing one the schema already has — which every parse that starts after it sees.
- A resource's patch schemas take theirs in `quarry.CustomizeSchemas`, while it is built.
- `Clone` copies a schema deeply.
- `Path(key)` returns a copy of a key's path schema and `Paths()` yields copies in key order, so changing one changes nothing the schema parses.
- `UpdatePath(key, update)` changes a declared path (a validator, a narrower operation set), checked as `NewPatchSchema` checks one, for every parse that starts after it.

An exact key is matched before a pattern, and patterns most specific first. `patch.IsValidOp` and `patch.Ops` name the recognized operations.

## How each value is judged

A field tagged `json:",string"` takes its value as a JSON string holding it (`{"id":"9007199254740993"}`), as it reads in responses; a bare JSON number is E2077, while a Go number passed in code, or a pointer to one, is the value. A `test` compares canonical text, and a `copy` or `move` between a quoted and an unquoted field is refused ([quoted values](../reference/struct-tags.md#quoted-values)).

Both wire formats judge each value by one rule:

- The operation is allowed on the path.
- A clear is nullable and takes `remove`.
- The value normalizes.
- Its validators pass.
- An array set whole holds the element counts.

They frame failures their own way: a JSON Patch failure names its operation's index (`at index 0`, `Error.Index`), a merge patch's names only the path. A merge null on a field that cannot hold null reports that it is not nullable rather than that `remove` is not allowed.

## What a failed parse returns

- A parse with a nil schema is an error.
- A rejected patch returns no executable `ParsedPatch`.
- Independent member/operation failures are collected with `errors.Join`: merge members are ordered by name and JSON Patch operations by input order.
- Each invalid value remains a `*quarryerr.Error` with its path, operation index where applicable, and E2077.
- `errors.As(err, &pe)` still selects the first parse failure.
- Malformed document syntax and document-wide size/count/depth limits fail before value validation.

Declared constraints carry a `*patch.ConstraintError` as the parse error's cause. `Constraint` is `enum`, `minlen`, `maxlen`, `min`, `max`, `numeric`, `minitems` or `maxitems`; `Limit` is the schema's bound text or comma-separated enum allowlist. Value-specific messages are retained. Each invalid array element has its own parse failure; element-count failures are reported alongside value-tag failures. Type/shape failures do not invent a declared constraint.

```go
var pe *quarryerr.Error
if errors.As(err, &pe) {
    var constraint *patch.ConstraintError
    if errors.As(pe.Cause, &constraint) {
        // pe.Path identifies the member; constraint.Constraint and Limit
        // identify its declared rule without parsing the message.
    }
}
```

Traverse joined errors through `Unwrap() []error` to collect every parse failure. One operation reports at most its first 10, an array failing once per element and a typed document once per member at fault included; when it fails for more, its first error's `Details` holds how many (`patch.DetailFailureCount`, `"failures"`). The TypeScript SDK mirrors the constraint names and limits; multiple merge-patch failures throw `SchemaValidationErrors`, whose `errors` contains the individual failures and whose inherited field/code identify the first.

## Paths and patterns

Paths are RFC 6901 JSON Pointers: `/labels/a~1b` addresses the key `a/b`, and `~0` escapes a tilde. Patterns match tokens:

- `*` matches exactly one token and `**` zero or more, wherever it stands, so `/labels/**` matches `/labels` itself.
- A token is a literal, `*` or `**`: a policy refuses a pattern whose token holds `*` among other characters (`/internal_*`) when it is built.
- An empty key is a token, so `/labels/*` admits `/labels/` but not `/labels//x`.
- Among overlapping patterns the most specific decides: more leading literal tokens, then fewer `**`, then fewer `*`.

## Checks on each operation

| Check | Behavior |
|---|---|
| Allowed path and operation | Reject undeclared paths (E2076) and disallowed operations (E2064) |
| Clearing takes `remove` | A clear of a field is a `remove` by every spelling: a merge-patch null, and a JSON Patch `replace` or `add` of null at the field itself, are E2064 where the field's operations allow no `remove`, the latter saying why |
| A field `required:"patch"` is never cleared | A patch neither removes nor nulls a field whose `required` tag lists `patch` ([required fields](write-rules.md#required-fields)): a JSON Patch `remove`, a `replace` or an `add` of null at the field, a `move` from it, a merge-patch null and `ServerMergePatchMap`'s nil are E2064, whatever its operations allow |
| Required value | `add`, `replace`, `test`, and `array_append` require a `value` member; missing is E2075 |
| Explicit null | A value, not an omitted member; `ParseOps` callers set `RawPatchOp.HasValue` to distinguish it |
| Nullability | Top-level null/remove requires a type that holds NULL (`core.IsNullableType`). A null for a field that holds none is E2077 on every path: a create, a replace, a merge patch and a JSON Patch alike |
| Nullable wrappers | A column of a nullable wrapper (`core.NullWrapperOf`: `sql.NullInt64`, `sql.NullTime`, `sql.Null[T]`, `uuid.NullUUID`, `decimal.NullDecimal`) takes its value's type, operations and values |
| Field value | Normalize exact integers, canonical decimal text, canonical UUIDs/timestamps, array elements, and typed documents; invalid values are E2077 |
| Value ownership | A parsed patch owns its values: changing what was passed to `ParseOps` or `ParseMergePatchMap` after the parse changes nothing it holds |
| Fixed arrays | Replacement must have exactly the Go array's length; `array_append` cannot grow it |
| Enum, bounds and policy | Enforce the `enum`, `minlen` / `maxlen`, `min` / `max` and `numeric` validators (per element on an array path; null passes, as nullability decides it) and caller-supplied path/value policy; a value outside them is E2077 |
| Element counts | An array a top-level `replace` or `add` sets whole holds the path's `minitems` / `maxitems` (E2077). An element added, appended or removed, and an array moved or copied in, change an array the parser does not see: the store's constraint counts those |
| Transfer source | A `move` removes its source, so its source is held to what a `remove` of it is held to. Typed source/destination kinds must be compatible, pointers aside. A `move` from a location into one below it is malformed (E2075, [RFC 6902 §4.4](https://www.rfc-editor.org/rfc/rfc6902#section-4.4)); a `copy` into one is not |
| Runtime transfer destination | The value read, after preceding operations run, is held to what an `add` of it there is held to, and refused as one: nullability, validators, and below a field the tags and required members of the document's type |
| `test` | Exact JSON comparison; `1.0` equals `1`, but missing paths or different document members fail E2077 |

### Clearing, nullability and value rules

- Clearing takes `remove`:
  - A null within a document is a JSON value of the document, and a relation's null is its clear (a `replace` with no keys).
  - A create body's null clears nothing stored and needs no `remove`.
  - A replace body's null for a nullable field is held to the stored NULL ([replace](replaces.md#reading-a-replace-body)).
- A field `required:"patch"` is never cleared:
  - A relation's `remove` of some keys leaves the field, and is taken.
  - A create and a replace are not patches, so each may leave the field out or write it null.
- Nullability:
  - A type that holds NULL is a pointer, slice, map or interface, or a type whose zero value writes NULL and scans NULL back (`sql.NullInt64`, `sql.Null[T]`), which a clear sets to that zero value.
  - It is not a slice whose `minitems` is above zero, which a clear would empty (E2077).
  - Schema generation refuses `patch_ops` naming `remove` on any other type with an error wrapping `patch.ErrRemoveNeedsNull`.
  - Inside a document an element or member takes null where encoding/json writes one: a pointer, slice, map or interface, or a type whose own JSON writes its zero value as null (`decimal.NullDecimal`, `uuid.NullUUID`); not `sql.NullString`, which it writes as its fields.
- Nullable wrappers:
  - `replace` with `7` writes 7 and applies `{Int64: 7, Valid: true}`, a clear writes NULL and applies the zero value, and `test`, `copy` and `move` read the value or null.
  - A Go value the server writes may be the wrapper itself: it is the value it holds, or null while it is not `Valid`.
  - Inside a document a wrapper is the object encoding/json writes for it.
- Field value:
  - A value with no Go type to shape it — a member below a field, an interface field, a path with no `GoType` — is held as its decoded JSON document (`map[string]any`, `[]any`, `json.Number`). So a `ParseOps` or `ParseMergePatchMap` caller's typed Go value (a `map[string]string`, a struct) is judged by policy as SQL stores it; one JSON cannot hold (`NaN`) is E2077.
  - Every string in the value, a document's member names included, is valid UTF-8 without U+0000 (`corevalue.CheckText`), or E2077; a path or `from` that is not is E2075, and a merge patch member name E2076.
  - That holds for a typed Go value (a struct, a `map[string]string`, what `quarry.Merge` takes) too, at any depth. E2077 names the member that holds the text, or the object whose member name it is.
- Value ownership:
  - Each `ApplyValidatedPatch` (`Applier.Apply`) result holds values of its own, so a handler may adjust one result and still build the UPDATE from the same patch.
  - A field typed as an interface with methods keeps the value it was given.
  - A Go value that holds itself is refused: E2077 in a JSON Patch, E2074 in a merge patch, as an object nested past `MaxDepth`.
- Transfer source, held as a `remove` of it is:
  - The path allows `remove`.
  - A top-level source is nullable, not `required:"patch"` and its validators accept null.
  - A member of a typed document is one a `remove` may take ([document members](../reference/patch-sql.md#document-members)).
  - Each failure names the source's path, and a finding stays on the move under `WithPatchFindings`.

Integral decimal/exponent values remain exact through the supported integer range. Fractional JSON literals that would change on float64 decimal round-trip are rejected rather than rounded. A [decimal field](../reference/value-types.md#decimals) takes any JSON number or numeric string exactly, as its canonical text. A [byte column](../reference/value-types.md#bytes) takes base64 text and holds the bytes it encodes. A `test` operand preserves its supplied shape rather than filling missing struct members.


## Default operations per type

Default operations per type. `remove` follows nullability: it is dropped for non-nullable fields (and rejected in `patch_ops` on them) and added for nullable scalars such as `*bool` or `*uuid.UUID`. `GeneratorOptions.DefaultPatchOps` replaces a type's defaults as given:

<!-- BEGIN rendered patch-operations: edit the code, then go test -tags=unit -run TestDocTables ./internal/apitest/wire -update -->

| Type | Default operations |
|---|---|
| string | replace |
| int | replace |
| float | replace |
| decimal | replace |
| bool | replace |
| timestamp | replace |
| date | replace |
| time | replace |
| interval | replace |
| inet | replace |
| cidr | replace |
| macaddr | replace |
| uuid | replace |
| bytes | replace |
| json | replace add remove |
| array | replace add remove array_append |
| object | replace add remove |
| any | none |
| geo | none |
| relation | replace add remove (junction rows) |

<!-- END rendered patch-operations -->

## Nesting depth limits

A merge patch is bounded like the JSON Patch it stands for: a member nested `d` objects deep is a `d`-segment pointer (`MaxDepth`, E2074), and each top-level member and each nested object that merges counts as one operation against `MaxOperations` (E2066). Scalar and array members count toward neither — however many an object holds, they compile to one bound value, and an array replaces whole rather than merging.

Every value a patch or a body writes is also bounded by `MaxDocumentDepth` (default 64, at most 1,000). The document it leaves at its field nests at most that many levels, arrays and objects alike, or the operation is refused with E2074 naming its path before any SQL is built. That covers:

- A merge patch member (an array inside a merging object counts here, at the depth the merge places it).
- A JSON Patch `add`, `replace`, `test` and `array_append` value.
- What a JSON Patch `move` or `copy` places at its destination, judged as the patch applies, since only then is its value read.
- Each member of a create or replace body.

A value starts as many levels below its field as its path names members (`/attrs/a/b` starts two down), and an appended element one further.

A value a request sends is measured before anything else reads it, so a body nested past the bound is refused for that alone, whatever else is wrong in it, and what it costs to read grows with its length. A `move`'s or `copy`'s value, which the document holds, is measured where the patch applies.

SQLite's JSON functions read no document nested more than 1,000 levels, so a deeper one stored would fail every filter, `$contains`, path sort, path facet and merge that reads the column, for every tenant whose list scans the row.

As a second line, the value a SQLite update binds whole and every created row's value are held to 1,000 levels in their stored form (`corevalue.ErrDocumentBeyondStorage`, the same E2074). That matters only to a parser built directly with a `MaxDocumentDepth` that `Validate` would refuse.

## Keeping broken constraints

A parser refuses a patch at the first declared constraint it breaks. An application that validates whole rows, reports every broken rule at once and words the messages itself parses with `quarry.WithPatchFindings()` instead: the constraints the patch breaks stay on it as `parsed.Findings()`, in patch order, and the function of the update's [`Judge`](updates.md#judging-rows) decides the rows.

```go
parsed, err := products.Table().ParsePatchRequest(contentType, body, quarry.WithPatchFindings())
for _, finding := range parsed.Findings() {
	// finding.Path "/state", finding.Constraint core.ConstraintEnum, finding.Limit the enum's values;
	// finding.Null for a null the column cannot hold; finding.Member "/profile/name" for a document member
	// left as its type never writes it; finding.Err the E2077 a parse without the option returns
}
```

### What becomes a finding

A finding is one of:

- A broken `enum`, `min`, `max`, `numeric`, `minlen`, `maxlen`, `minitems` or `maxitems`, a typed document member's among them ([document member rules](../reference/struct-tags.md#document-member-rules)), whose `Err` names the member's path (`/profile/mode`) where `Path` names the operation's.
- A validator's `*patch.ConstraintError`.
- A null for a field whose column holds none.
- A member of a typed document that the patch could leave as the document's type never writes it, or without a value the patch requires of it, whose `Err` names `Member`.

A value that breaks several has one for each, up to the first ten of one operation.

Everything else is refused with the error a parse without the option returns:

- The grammar.
- An unknown path.
- A member a typed document's type does not declare.
- An operation the field does not allow.
- A value of another type, a document member's included.
- A merge into a type with JSON methods of its own.
- A relation's keys.
- The [policy](policies.md#patch-policies) and the request's validators.

### Document member findings

SQL writes a document without decoding it, so a merge patch is held to the Go type of the document it merges into. Three merges are that last kind of finding, each naming the member in `Finding.Member` by its path in the row:

| Merge patch | `Finding.Member` | What the row would hold |
|---|---|---|
| `{"profile":{"name":null}}`, where the type always writes `name` | `/profile/name` | A profile without its name |
| `{"profile":{"address":{"city":"Oslo"}}}`, where the profile may have no address | `/profile/address/zip` | An address without its zip, unless the row holds one |
| `{"profile":{"limit":0}}`, where `limit` is `omitempty` | `/profile/limit` | A zero the type leaves out |

More of that kind:

- A member `required:"patch"` is one too, by every spelling that removes it or sets it to `null`: a merge's `null` (`{"profile":{"name":null}}`), a JSON Patch `remove` or a `move` from it, and a `replace` or an `add` of `null`.
- So is a member that a JSON Patch's object, written whole at the column or below it, leaves out where the patch requires it, or where its type writes no zero value (`rowtype.Date`), each `Member` the path of the member left out (`/profile/home/city`).
- A JSON Patch `remove` of a member the type always writes is the first one, and an `add` or a `replace` of an empty value the type leaves out (`add /profile/limit 0`) the third, each `Member` the operation's `Path`.
- An `add` to a fixed-size array names the array, and so does a `remove` of one's element.
- A JSON Patch `move` from a member is held as a `remove` of it, which it makes: each of these findings of the remove is one of the move, its `Path` and `Member` the source's.

What is no finding:

- A merge null or a JSON Patch `remove` of an entry of an `omitempty` map or list, or a `move` from one: an update drops the map or the list it empties ([document members](../reference/patch-sql.md#document-members)).
- A JSON Patch `add` or `replace` of part of an object: it writes the member whole ([document members](../reference/patch-sql.md#document-members)).

`Path` is the field for a merge (`/profile`), as for every other finding. An operation that leaves several such members has a finding for each, and a parse without the option refuses each, at the member's own path. The parse reads no row, so a partial object is a finding even where the row holds the rest of it.

### Writing a patch with findings

A patch with findings is written by an update with a `Judge` and by nothing else.

- An update without one, `ApplyValidatedPatch`, `patch.Applier.Apply`, `patch.ComposePatch`, `patch.BuildPatchSQL` and the builds return `quarry.ErrUnjudged` (`patch.ErrUnjudged`) and write nothing: the handler forgot the option, so answer it as the server's own failure.
- An application that writes the patch to a store of its own judges it itself, refuses one with a `Null` or a `Member` finding, which no judgment can accept, and composes it with `patch.WithFindingsJudged()` ([composed updates](../reference/patch-sql.md#composed-updates)).
- The option changes a patch's parse alone; a create's and a replace's body are refused as ever.

## Appending to an array

`array_append` is an extension operation: it appends one element to an array, initializing a missing or null array. A Go fixed-size array (`[2]int`) cannot grow, so it is not given `array_append` and declaring it in `patch_ops` fails schema generation. A null appended element is valid only when the element type is nullable: `[]*int` can contain null, `[]int` cannot. Nullable pointer elements are also preserved during whole-array replacement.

An appended element is written as an element of a whole array is: a struct's members take their defaults, and one a patch requires, or one that breaks its tags, is E2077 at the member, `/steps/-/name` for `array_append` at `/steps`.

RFC 6902's own append, an `add` at the end of a native array field (`/tags/-`), is that `array_append`. The schema allows it as it allows any path below a field, by a path for the elements (`/tags/*`, added with `AddPath` or in `quarry.CustomizeSchemas`), whose operations and validators it passes.

It is then the array's `array_append` of its value, whatever operations the array's own path allows:

- The value normalizes as the array's element and the array's validators judge it, E2077 otherwise.
- It compiles to the same SQL and folds with the column's other operations as an `array_append` does.
- It starts a missing or null array empty, where RFC 6902 would fail an add to null, in SQL, in a [composed update](../reference/patch-sql.md#composed-updates) and in `ApplyValidatedPatch` alike.
- An element no provider stores, an integer above int64 for a `[]uint64`, is E2077 naming the `add` ([integer storage](../reference/providers.md#integer-storage)).

An append to a document field (`any`, a `json.RawMessage`) that holds something other than an array is E2077 in `ApplyValidatedPatch`; SQL appends to no document (E2070).

Other array writes:

- Any other write of a native array's element — an `add` at an index (`/tags/0`, `/tags/3`), a `replace` or `remove` of one — is E2070 in SQL and applies through `ApplyValidatedPatch`.
- So is an `add` at the end of an array inside a document (`/attrs/list/-`) or of a slice the field stores as a document (`[]decimal.Decimal`).
- An append to a list type that writes itself (`driver.Valuer`) in a column that is no native array, which holds the text `Value` writes, is E2077 when the update is composed, unless an earlier operation writes the list whole ([types that write themselves](../reference/struct-tags.md#types-that-write-themselves)).

## Checking a write before it is sent

Both clients check a write against the resource's [schema document](../reference/schema-routes.md) when asked to, and refuse it with the code, the path and the operation or batch row (`index`) the server would answer:

- the Go client with `client.Schema`'s `CheckCreate`, `CheckReplace`, `CheckMergePatch` and `CheckJSONPatch`, or for every write of a resource with [`quarryclient.WithWriteChecks`](../../client/quarryclient/README.md#configuration);
- the TypeScript SDK with [`validateBeforeSend`](typescript-validation.md#read-a-resources-schema).

They hold a value to its field's type and constraints, and a typed document to its [member rules](../reference/struct-tags.md#document-member-rules) at any depth, through lists, maps and a type that holds itself: a member the write requires and the document leaves out, a fixed-size array of another length than the document states (`exact_items`), a member sent under two names that differ only in case, and a member's constraints. A document at fault for several members is refused for each, as the server refuses it, its first 10.

A client judges what the schema document states and leaves the rest to the server, so it refuses nothing the server takes. Left to the server are:

- a value inside a document that is not of its member's type, and a member the type does not have, which the server refuses at the field;
- a merge patch's null of a member whose type writes it again when it is deleted, unless its `required` tag lists `patch`;
- an empty value its type leaves out of the document, in a create or a replace, where it breaks the member's constraint, and the contents of an empty struct held by value;
- the spelling of a timestamp, a time of day, an interval, an address, a UUID or bytes, and the value a JSON Patch `test` compares;
- how deep a patch's path or a document nests (E2074).

Defaults are the server's to apply: a client reads a member with a default as one that may be left out, and fills in nothing.

`testdata/create_conformance.json`, `replace_conformance.json`, `patch_conformance.json` and `json_patch_conformance.json` hold bodies and patches with the server's verdict on each: its code, `errorIndex` and `errorPaths`, the path of every failure. The server's parser writes them, and both clients are held to them (the TypeScript SDK, which sends merge patches, to the first three). `clientJudges: false` marks a refusal the schema document does not state.
