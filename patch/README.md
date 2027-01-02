# quarry/patch

JSON Patch and Merge Patch validation, patch policy, and the update a patch makes of a row, for any store. [`patchsql`](patchsql/README.md) renders that update as SQL. Parsing checks a patch against the schema. Applying one can still fail on runtime paths, tests, copy budgets or destination constraints.

## Quick start

Validate a JSON Patch and a merge patch against a schema generated from struct tags, then compose each one and render its `SET` for a statement of your own. This is the entry point for an application that does not use `quarry.Resource`.

```go
type Device struct {
	Name   string         `json:"name"   db:"name"   quarry:"patch"`
	Tags   []string       `json:"tags"   db:"tags"   quarry:"patch"`
	Labels map[string]any `json:"labels" db:"labels" quarry:"patch"`
}
schema, err := patch.GeneratePatchSchema[Device](core.NewSchemaGenerator())
if err != nil {
	panic(err)
}

ops, err := patch.NewParser(schema, nil).Parse([]byte(
	`[{"op":"replace","path":"/name","value":"lobby"},{"op":"array_append","path":"/tags","value":"hvac"}]`))
if err != nil {
	panic(err)
}
update, err := patch.ComposePatch(ops)
if err != nil {
	panic(err)
}
set, err := patchsql.Render(update, filtersql.Postgres(filtersql.PostgresConfig{}))
if err != nil {
	panic(err)
}
fmt.Println(set.SetClause)

// Object values merge into the stored document; null deletes a key.
merge, err := patch.ParseMergePatch([]byte(`{"labels":{"floor":2,"legacy":null}}`), schema, nil)
if err != nil {
	panic(err)
}
update, err = patch.ComposePatch(merge)
if err != nil {
	panic(err)
}
set, err = patchsql.Render(update, filtersql.SQLite())
if err != nil {
	panic(err)
}
fmt.Println(set.SetClause, set.Args)
```

<!-- output of patch.Example -->
```text
"name" = $1, "tags" = array_append(COALESCE("tags", '{}'), $2)
"labels" = parse_canonical(json_patch(COALESCE("labels", '{}'), ?1), 'document') [{"floor":2,"legacy":null}]
```

The first line is the JSON Patch's `SET` on PostgreSQL. The second is the merge patch's on SQLite, with its argument. The program is this package's `Example`, checked by its unit lane.

## Where to start

- **With `quarry.Resource`:** start from the [runnable package example](../README.md#quick-start); a resource parses, composes and runs its patches itself ([patch rows](../docs/guides/patches.md)).
- **Guides:** [validation, typed documents, SQL compilation and options](../docs/guides/patches.md), [relation membership writes](../docs/guides/related-rows.md#change-membership), [junction statements and transaction requirements](../docs/guides/pair-tables.md#update-membership).
- **Reference:** [the SQL a patch compiles to](../docs/reference/patch-sql.md), [error codes](../docs/reference/error-codes.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/patch). Every exported name's rules are in its doc comment.
- **The [patch example](example_test.go)** is compiled and output-checked in the unit suite.
- **Everything else:** the [documentation index](../docs/README.md).

## What it does

| To | Start from | Covered in |
|---|---|---|
| Generate a patch schema from struct tags | `GeneratePatchSchema`, `GenerateServerPatchSchema`, `GenerateCreateSchema`, or `NewPatchSchema` by hand | [Patch rows](../docs/guides/patches.md) |
| Validate a JSON Patch (RFC 6902) | `NewParser`, then `Parse`, `ParseOps` or `ParseMembers` | [Patch rows](../docs/guides/patches.md#choose-the-operation) |
| Validate a Merge Patch (RFC 7396), a create body, or a patch that writes each member whole | `ParseMergePatch`, `ParseMergePatchMap`, `ParseCreateMembers`, `ParsePatchMembers` | [Patch rows](../docs/guides/patches.md#choose-the-operation) |
| Keep the constraints a patch breaks, for the server to judge | `WithFindings`, `Finding`, `ErrUnjudged` | [Keeping broken constraints](../docs/guides/patch-validation.md#keeping-broken-constraints) |
| Apply a patch to a Go value | `NewApplier`, `NewRowApplier` | [Patches built in code](../docs/guides/patches.md#patches-built-in-code) |
| Compose an update for any store | `ComposePatch`, `ComposedPatch` | [Composed updates](../docs/reference/patch-sql.md#composed-updates) |
| Compose a new row's stored values | `ParseCreateMembers`, `ComposeRow` | [Patch rows](../docs/guides/patches.md#choose-the-operation) |
| Render an update, or its membership changes, as SQL | [`patchsql`](patchsql/README.md) | [Patch SQL](../docs/reference/patch-sql.md) |
| Hold a patch to a server policy | `NewPatchPolicyConstraints`, `ApplyPolicy`, `PatchPolicyFromWritableFields` | [Policy](../docs/guides/policies.md#patch-policies) |

## Configuration

- **Limits.** Parsers read their limits from `core.ParserConfig`, `MaxDocumentDepth` among them. Every value a patch or a create or replace body writes leaves its field's document at most that many levels deep, arrays and objects alike (E2074), since SQLite's JSON functions read no document nested more than 1,000 levels.
- **Composition** takes `ComposeOption`s ([patch configuration](../docs/guides/patches.md#configuration)).
- **A policy** takes its `PolicyOption`s ([policy](../docs/guides/policies.md#patch-policies)).

What bounds a patch ([patch configuration](../docs/guides/patches.md#configuration)):

- A patch by `MaxOperations` (`DefaultMaxOperations`).
- A document's members (`ParseMembers`, `ParseCreateMembers`, `ParsePatchMembers`) by its schema alone.
- A relation operation by `MaxRelationValues` (`DefaultMaxRelationValues`).
- Every written value by `MaxDocumentDepth`, one a `move` or `copy` places included.
- Typed copies by `MaxPatchCopyBytes`.

## When it fails

patch validates operations and composes updates. It runs no statement and has no health check, metrics or logs of its own.

- **A `*quarryerr.Error` is the request's fault.** Joined failures name each member's JSON Pointer ([error codes](../docs/reference/error-codes.md)).
  - An invalid operation or value (E2064–E2077).
  - A policy refusal (E2084, E2085).
  - A relation value it cannot take (E2118, E2119).
  - From composition, a test or transfer no store writes (E2068, E2070, E2117), or a document-member operation the patch's own operations make fail (E2077).
- **`ErrUnparsed` is the server's:** a `ParsedPatch` no parser produced reached what would write it.
- **`ErrUnjudged` is the server's too:** a patch parsed with `WithFindings` has findings, and nothing that writes it was told the findings were judged. Parse without the option, or write it under `quarry.Judge`.
- **`ErrSQLColumnMissing` is the schema's:** a path with no SQL column.
- **`ErrRemoveNeedsNull` is the schema's too** (`GeneratePatchSchema`): a field whose `patch_ops` name `remove` while its type holds no NULL.
- **`ComposedPatch.Apply`** returns a precondition's E2077 for a row the patch does not apply to. Its other errors are the server's:
  - A stamp of a SQL expression. Compose with `WithAutoTimestamp` for a store that applies the patch itself.
  - A counter at `math.MaxInt64`.
  - A stored value that is not of its column's type: a document or array that is not JSON text or not valid UTF-8, or a counter that is not an integer. It means the store holds a value in a form other than `corevalue.StorageValue`'s.
- **An E2074 on a value whose path is a whole field** (`/attrs`) is `MaxDocumentDepth`: the value nests deeper than the bound once placed at the field. If a legitimate client hits it, raise `core.WithMaxDocumentDepth` (at most 1,000).

## Security

- **Paths.** A path is checked against the schema before anything compiles, and a request's path text is never used as an identifier.
- **Policy** (`ForbidPaths`, `ConstrainValues`, `ValidateWith`, and a request's validators through `ApplyPolicy`) judges every path an operation writes, a `move`'s source included. Forbid the system columns a client must not write, such as the tenant.
- **Membership writes** pair an owner only with targets the request may relate.

See [policy](../docs/guides/policies.md#patch-policies) and [trust boundaries](../docs/operations/trust-boundaries.md).

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package documentation |
| `input.go` | `Input`, `Prepare` and `Merge` validate an encoded merge document at its destination |
| `patch.go` | `Parser` — RFC 6902 validation and value normalization; `ParsePatchMembers` and `Parser.ParseMembers`, a document's members each written whole; an add at a native array's end (`/tags/-`) held to the array's element as its `array_append` (`arrayEnd`) |
| `row.go` | A new row: `ParseCreateMembers`, its members checked by name, and `ComposeRow`, their stored values and relations |
| `document.go` | The two forms an operation's value is held in, and their ownership |
| `merge.go` | `ParseMergePatch` — RFC 7396 |
| `apply.go` | `Applier`: a parsed patch applied to a Go value; `ErrUnparsed` |
| `membership.go` | the keys a patch adds to a relation, takes from it or sets, applied to the Go field that holds them |
| `apply_composed.go` | `RowApplier`, `NewRowApplier`, `RowReads` — a composed update applied to a row of T: each written column folded in its own field, member operations held to the row with their preconditions' errors, the stamps and counters the store computes left as the row has them |
| `findings.go` | `ParseOption`, `WithFindings`, `Finding` and `ErrUnjudged`: the broken constraints and document members a parse keeps, and the refusal of a patch that has them |
| `apply_jsonpatch.go` | RFC 6902 runs through json-patch with one copy budget, and its empty-key escape |
| `schema.go` | `PatchOp` and the operation set (the `PatchOp*` constants `PatchOpAdd`, `PatchOpRemove`, `PatchOpReplace`, `PatchOpMove`, `PatchOpCopy`, `PatchOpTest` and `PatchOpArrayAppend`; `IsValidOp`, `Ops`), `PatchSchema` and its versioned path set, `PathSchema`, `PatchOperation`, `ParsedPatch`, `RelationKey` |
| `generate.go` | Schema generation from struct tags (`GeneratePatchSchema`, `GenerateServerPatchSchema`, `GenerateCreateSchema`, and each for a row type held as a `reflect.Type`: `GeneratePatchSchemaFor`, `GenerateServerPatchSchemaFor`, `GenerateCreateSchemaFor`), `RelationPath`, refusing a patch or server field promoted through an unexported embedded pointer, or whose type holds a document member promoted so; default operations |
| `validate.go` | The value check both wire formats run (`valueChecker.check`); `Validator`, `ConstraintError` |
| `validators.go` | Path validators from value tags: `enum`, `minlen` / `maxlen`, `min` / `max`, `numeric`, per element on an array path (`minitems` / `maxitems` count an array set whole: `checkItems` in `patch.go`) |
| `compose.go` | `ComposePatch`, and every refusal it makes |
| `compose_options.go` | The `ComposeOption`s, and the columns the server owns among them |
| `compose_apply.go` | `ComposedPatch.Apply`, `StoredRow`, `RowWrite` — the composed update applied to a row's stored values as the SQL writes them, its preconditions checked in patch order, and its change verdict compared as values |
| `relation_change.go` | A relation operation, `RelationPatchOp`, and its `RelationVerb` (`RelationVerbAdd`, `RelationVerbRemove`, `RelationVerbReplace`); `RelationPairs`, the pairs a create writes |
| `member_path.go` | Document members: their path checks, preconditions, and reads and writes in memory |
| `policy.go` | Patch policy and value constraints, judged by what operations write (`writes.go`) |
| `pattern.go` | Path patterns: token check, matching (`*` one token, `**` zero or more), specificity order |
| `typed_json.go` | Document values held to the Go type of the member they write |
| `written.go` | A document as its Go type writes it, from the type's compiled rules (`writing`, `documentRules.object`) |
| `unfit.go` | `unfitError`: the refusal of a document that does not decode into its Go type |
| `member_rules.go` | A typed document's member rules, compiled once per Go type (`rulesOf`, `documentRules`, `memberRule`) |
| `member_schema.go` | `DocumentRulesOf`, `DocumentValue`, `DocumentMember`: a typed document's member rules on one write as the schema document publishes them, a fixed-size array's `Length` among them, each member's outcome left out resolved as a whole write resolves it (`memberRule.leftOut`), a type that holds itself described to its first recurrence |
| `member_writes.go` | What a patch or an operation writes to one member: `WritesTo`, `MemberWrite`, `WriteKind` (`Write*`) |
| `writes.go` | The paths an operation writes and reads, and the members a written value holds |
| `value_path.go` | `valuePath`: where a walk of a value stands, as a link to what holds it, written as text for a refusal alone; `memberSet`: the members a write is refused for, looked up by place |
| `errors.go` | E-codes |

### What the longer files hold

- **`document.go`**
  - The two forms: normalized to its Go type, or the decoded JSON document.
  - Their ownership: a value is the operation's own, copied from the caller's and bounded at `maxDocumentDepth`.
  - An untyped array path's elements.
  - A value's nesting as JSON writes it (`documentWithin`).
- **`apply.go`**
  - A patch is applied as direct field sets, or as T's JSON document.
  - It is applied over a `reflect.Value` by the non-generic `applier`, so each patched type compiles only the conversion from and to `T`.
  - It is written to a working copy that copies each embedded parent before writing through it.
  - `CheckSchema` refuses a path through an unexported embedded pointer, whose parent the copy can neither allocate nor copy.
- **`validate.go`**
  - The check covers operation, nullability, normalization, document depth (`documentDepth`, `core.ParserConfig.MaxDocumentDepth`), validators, a typed document's member constraints (`memberViolations`) and element counts.
  - Past the operation (`checkValue`), the check an appended element passes (`appendedElement`).
- **`compose.go`**
  - Each column's operations folded in first-touched order: the last whole write the base and later appends onto it (an add at a native array's end among them), a merge, and member writes over the stored document. Then the `omitempty` maps and lists they may empty, dropped where empty.
  - The member writes' RFC 6902 preconditions are settled from the patch's own operations or left to the row.
  - Server columns dropped, relation operations, the stamp and counters.
- **`member_path.go`**
  - The path checks: a native array's element other than an add at its end, a name that reads as an array index, a member of a type that codes itself.
  - Their preconditions (`Precondition`), and a merge's that its column hold a document where the object it would write whole is refused.
  - A member's read and write on a decoded document.
  - An emptied map or list dropped from one (`dropEmptied`).
- **`typed_json.go`**
  - A merge patch's document values checked and normalized against the Go type of the member they write, map keys decoded and named as encoding/json does, and the members the merge could leave as that type never writes them (`memberError`).
  - A JSON Patch member's path held to that type and its value written whole as that type writes it, or refused where no value of it writes the document the operation leaves (`typedMember`).
  - The `omitempty` maps and lists a remove or a merge may empty, which the update drops (`PatchOperation.emptiable`).
  - What a whole write's document leaves out, resolved for its operation by the members' defaults and required tags (`resolveDocument`, `documentResolver`).
- **`written.go`**
  - What decoding a document into its type and encoding it again would leave, given by the type's rules without doing either: a member left out as its zero value, `omitempty`, `omitzero` and `,string` as tagged, and a number in its type's one spelling.
  - A value whose type codes itself takes the round trip, for that value alone.
  - A document its type refuses takes the round trip whole, so the decode words the refusal, as does one holding by value a type that only its pointer encodes.
- **`unfit.go`**
  - The refusal as each value in the document that the type does not take (`misfitsOf`): a member no field takes, a name that is no key of its map, a value of another JSON type.
  - Each by its pointer below the document and in JSON's terms, never the type's name.
  - encoding/json stays the judge, and the locator runs only once a decode has refused.
  - `checkArrayLengths` refuses the one value a type does not take that its decode does not refuse, a fixed-size array of another length, in a walk of its own over the members that hold one, which runs for no other type.
  - `encodeJSON` writes the JSON of every value the package encodes. A Go value its type does not write is refused in the type's own words, without the Go type encoding/json's error names (`encodeRefusal`).
  - `withinMember` and `withinElement` move a refusal below what holds its document, and `invalidValue` turns each into an operation's E2077 at the value.
- **`member_rules.go`**
  - Defaults decoded and held to their members at `Define`.
  - The members a whole write fills or requires, those of a struct or a fixed-size array held by value that it leaves out among them (`memberRule.opens`).
  - Each member's `enum`, bounds and element counts, held on every write that sets the member (`documentRules.violations`).
  - Whether a type holds a fixed-size array at any depth (`sized`), and each one's `length`.

### Dependencies and tests

- **Imports:** `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/{canonical,decimals,exactjson,jsonkeys,jsonmerge,pairkeys,patchplan}` (`exactjson`: declared JSON columns decode as rows scan them; `decimals`: whether a `numeric(precision, scale)` column holds a decimal as it is), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in schema generation's errors), `github.com/evanphx/json-patch/v5` (RFC 6902 application). No SQL: a layout test holds `patch` off `patchsql` and `filter/filtersql`.
- **Imported by:** `quarry`, the example server, and servers that apply patches themselves.
- **Tests:**

  ```bash
  go test -tags=unit ./patch/...           # validation, typed apply, policy, composition, its SQL, Apply's edge cases; the examples
  go test -tags=integration -count=1 -run 'TestCorpus/ComposedPatch' ./quarrysql/   # Apply against SQLite's UPDATE; ./quarrypgx/ with QUARRY_POSTGRES_DSN for PostgreSQL's
  ```
