# quarry/patch

JSON Patch and Merge Patch validation, SQL SET compilation, relation membership statements, and patch policy. Parsing checks the schema. Application can still fail on runtime paths, tests, copy budgets, or destination constraints.

## Quick start

Validate a JSON Patch and a merge patch against a schema generated from struct tags, then build each one's `SET` for a statement of your own. This is the entry point for an application that does not use `quarry.Resource`.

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
set, err := patch.BuildPatchSQL(ops, filtersql.Postgres(filtersql.PostgresConfig{}))
if err != nil {
	panic(err)
}
fmt.Println(set.SetClause)

// Object values merge into the stored document; null deletes a key.
merge, err := patch.ParseMergePatch([]byte(`{"labels":{"floor":2,"legacy":null}}`), schema, nil)
if err != nil {
	panic(err)
}
set, err = patch.BuildPatchSQL(merge, filtersql.SQLite())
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

## Usage and configuration

| Guide | Contents |
|---|---|
| [Validation, typed documents, SQL compilation, and options](../docs/patches.md) | Consumer guide |
| [Relation membership writes](../docs/relations.md#change-membership) | Consumer guide |
| [Junction statements and transaction requirements](../docs/pair-tables.md#update-membership) | Consumer guide |
| [Error catalog](../docs/http-errors.md) | Consumer guide |

patch names no database: every piece of SQL whose form differs between databases is a method of the dialect it compiles for.

- The write SQL is an internal contract (`internal/sqlwrite`) each dialect implements beside `filtersql.Dialect`.
- `BuildPatchSQL`, `ComposedPatch.SQL`, `RenderPreconditions` and the relation renderers take a `filtersql.Dialect` and render through its write methods, and refuse a dialect that has none.
- A new SQL provider is one type in `quarry/filter` that implements both.
- The set is sealed: `filtersql.Dialect` has unexported methods, and a type outside the module that embeds a built-in dialect to override a method is not a dialect quarry supports ([dialects](../docs/queries.md#configuration)).

What configures it:

- Parsers read their limits from `core.ParserConfig`, `MaxDocumentDepth` among them. Every value a patch or a create or replace body writes leaves its field's document at most that many levels deep, arrays and objects alike (E2074), since SQLite's JSON functions read no document nested more than 1,000 levels.
- SQL compilation takes `PatchSQLOption`s ([patch configuration](../docs/patches.md#configuration)).
- A policy takes its `PolicyOption`s ([policy](../docs/patches.md#policy)).

For `quarry.Resource`, start with the [runnable package example](../README.md#quick-start). The focused [patch example](example_test.go) is compiled and output-checked in the unit suite.

## API reference

### Schemas

- `GeneratePatchSchema[T]`.
- `GenerateServerPatchSchema[T]` adds the `quarry:"create"` and `quarry:"server"` fields, for the server's own writes.
- `GenerateCreateSchema[T]`: a create body's members: the patch fields, the `quarry:"create"` fields and the key columns a client names.
- Each for a row type held as a `reflect.Type`, which the type argument's forward to: `GeneratePatchSchemaFor`, `GenerateServerPatchSchemaFor`, `GenerateCreateSchemaFor`.
- `NewPatchSchema`, `PatchSchema` (`AddPath`, `UpdatePath`, `Path` and `Paths`, which return copies, `MaxOperations`, `Clone`), `DefaultMaxOperations`.
- `PathSchema`: `AllowsOp`, `Nullable`, `RefusesClear`. `EnumValues` and `Bounds` advertise its value tags, and `Required` the writes its field's `required` tag names.
- `Validator`, `DefaultPatchOps`, `IsValidOp`, `Ops`.
- `DocumentRulesOf(t, op)`: what a whole write of `op` holds a typed document's members to, as the schema document publishes them. That is a `DocumentValue` whose `Members` and `Elem` (a list's element, a map's value) hold rules, at any depth, and whose `Length` is a fixed-size array's. A member is a `DocumentMember`: each one's value, constraints, `Required` and `Default` where the write refuses it or gives it more than its zero value.

### Parsing

- `NewParser(schema, cfg)`: `Parse`, `ParseOps`, and `ParseMembers`. `ParseMembers` gives the operations of a document written whole, a replace body's members, whose refusals name each member's path and no operation index.
- `ParseMergePatch(body, schema, cfg)`, `ParseMergePatchMap`.
- `ParseCreateMembers`: the members of a new row's document, a create body's, each written whole as `ParseMembers` writes a replace's. A null needs no `remove`, since a create clears nothing stored.
- `ParsedPatch` (`AuditInfo`; `ParsedFor`: whether a parser validated it against a schema), `PatchOperation`, `RawPatchOp`.
- `PatchOp`: its `PatchOp*` constants, one per RFC 6902 operation and `array_append`.
- `ErrUnparsed`: for a `ParsedPatch` no parser produced.
- Each patch parse takes `ParseOption`s. `WithFindings` keeps the declared constraints the patch breaks, and the document members it could leave as their type never writes them (`Finding.Member`), as `ParsedPatch.Findings` (`Finding`) rather than refuse it ([keeping broken constraints](../docs/patches.md#keeping-broken-constraints)).
- `ErrUnjudged`: for a patch with findings given to anything that writes or applies it but a composition told they were judged (`WithFindingsJudged`).

### Applying to Go values

- `NewApplier[T](gen, cfg)` is the Go-value counterpart of `BuildPatchSQL`: `Apply`, and `CheckSchema`, which refuses a schema with a path reaching a field promoted through an unexported embedded pointer, which no patch can write.
- `Applier.Rows` is a `RowApplier` that applies a composed update to a row of T held as a `reflect.Value` (`Apply`), and a parsed patch to one (`ApplyParsed`, with `CheckSchema` as the `Applier`'s).
- `NewRowApplier(gen, cfg, typ)` builds it for a row type held as a `reflect.Type`. It is not generic and so compiles once for every row type a caller has, as the store running it returns the row, `RowReads` saying how it reads.

### Composed updates

For any store ([composed updates](../docs/patches.md#composed-updates)).

- `ComposePatch(p, opts...)` refuses every patch `BuildPatchSQL` refuses, with the same error. Its composition options:
  - `WithAutoTimestamp`, `WithAutoTimestampAt`, `WithAutoTimestampSQL`, `WithIncrement`, `WithSetTimestamp`, `WithSetNull`, `WithFindingsJudged`, `WithTimeFunc`.
  - `WithMonotonicTimestamp`: the later of a time and a step past the row's stamp.
  - `WithCatalogColumns`: the table's columns as the catalog declares them, so a list type that writes itself keeps its elements in a native array.
- `ComposedPatch`:
  - `Columns`: the SET clause's columns, in order.
  - `Assigns`, `Preconditions`, `RelationOps`.
  - `Touch`: the write of a row whose memberships the patch moves, its stamps and counters alone.
  - `SQL(dialect, opts...)`: rendered for a dialect, with the rendering options `WithStartParam`, `WithTable` and `WithChangePredicate`.
  - `Apply(row)`: applied to one row's stored values, in `corevalue.StorageValue`'s form, as SQLite and PostgreSQL write them.
- `StoredRow`: a row's stored values by column.
- `RowWrite`: `Values`, one per column of `Columns`; `Changed`, `WithChangePredicate`'s verdict, compared as values, a document and an array in the forms SQLite's change predicate compares.

### SQL

- `BuildPatchSQL` is `ComposePatch`, then `ComposedPatch.SQL`, each for a `filtersql.Dialect`:
  - a SET expression per column, each value written whole bound as the table's column takes it (`WithTable` names the table);
  - a change predicate whose every column's condition is one operand a caller may AND or OR;
  - a `WithMonotonicTimestamp` stamp over the stored one.
- What the database cannot write, test or compare is refused as the operation's E2070 (`quarryerr.CodeOpNotSQLCompilable`).
- `RenderPreconditions`, `Precondition`.
- `PatchSQLResult` (`Assignments`, `ChangePredicate`), `ColumnAssignment` (`Column`, `Expression`).
- `PatchSQLOption`: `WithStartParam`, `WithTable`, `WithAutoTimestamp`, `WithAutoTimestampAt`, `WithMonotonicTimestamp`, `WithAutoTimestampSQL`, `WithIncrement`, `WithSetTimestamp`, `WithSetNull`, `WithFindingsJudged`, `WithTimeFunc`, `WithChangePredicate`.

### Relations

- `RelationPatchOp` (`Values`): a target key per value, a `core.Key` for a key of several columns.
- `RelationVerb` (`RelationVerb*`): add, remove, replace.
- `RenderRelationOp` takes the selected owner keys as `[]core.Key`, and is written for a `filtersql.Dialect`:
  - A target key above int64 is `corevalue.ErrIntegerBeyondStorage`, which `BuildPatchSQL` and `ComposePatch` answer with E2077 on the operation's path.
  - Owner and target keys bind as one set each, every column compared as a filter compares its type (`RelationSchema.SourceTypes`, `TargetTypes`).
  - A pair table's column and its target's key are read as the dialect equates them (a `CITEXT` key against a `STRING` one as a `STRING` on CockroachDB).
  - An insert skips a pair the table holds under another spelling, a decimal `"1.50"` in a text column for `1.5`.
- `RenderRelationOpOptions` (`Owner` / `RelationOwner` and `TargetVisible`): guarded statements for a relation with a target table. `RelationOwner.Key` lists the owner's key columns.
- `RelationPairs` and `RenderRelationPairs`: a create's pairs of one relation, each owner with targets of its own, written in one statement whose pairs bind as one set.
- `RenderedRelationStatement`.
- `RelationPath`: a membership path from its relation and the target key's columns.
- `RelationKey`: a target key column's Go type and wire form. A key of several columns takes each key as an array of a value per column, in key order.

### Policy

- `NewPatchPolicyConstraints`, with its `PolicyOption`s: `ForbidPaths`, `ConstrainValues`, `ValidateWith`.
- `PatchPolicyConstraints`, `ValueConstraint`.
- `PatchValidator` (`func(op *PatchOperation) error`): a check of one operation, closing over the application's identity of the caller when it is a request's.
- `ApplyPolicy`: a policy, then a request's validators.
- `PatchPolicyFromWritableFields`.

### Errors

- `Codes`: the `quarryerr.Code*` the package raises, each defined once, in `quarryerr`.
- `ErrSQLColumnMissing`: a schema path with no column, the server's: not a `quarryerr.Error`.
- `ErrRemoveNeedsNull` (`GeneratePatchSchema`): a field whose `patch_ops` name `remove` while its type holds no NULL.
- `ConstraintError` (`Constraint`, `Limit`): a declared constraint's E2077 cause.
- The `Details` keys: `DetailValueCount` and `DetailValueLimit` (E2119), and `DetailFailureCount` (an operation's failure total, on its first error when it reports only the first 10).

## Code map

| File | Responsibility |
|------|----------------|
| `doc.go` | Package documentation |
| `input.go` | `Input`, `Prepare` and `Merge` validate an encoded merge document at its destination |
| `patch.go` | `Parser` — RFC 6902 validation and value normalization; `ParseCreateMembers` and `Parser.ParseMembers`, a document's members each written whole; an add at a native array's end (`/tags/-`) held to the array's element as its `array_append` (`arrayEnd`) |
| `document.go` | The two forms an operation's value is held in, and their ownership |
| `merge.go` | `ParseMergePatch` — RFC 7396 |
| `apply.go` | `Applier`: a parsed patch applied to a Go value; `ErrUnparsed` |
| `apply_composed.go` | `RowApplier` — a composed update applied to a row of T: each written column folded in its own field, member operations held to the row with their preconditions' errors, the stamps and counters the store computes left as the row has them |
| `findings.go` | `WithFindings`, `Finding` and `ErrUnjudged`: the broken constraints and document members a parse keeps, and the refusal of a patch that has them |
| `apply_jsonpatch.go` | RFC 6902 runs through json-patch with one copy budget, and its empty-key escape |
| `schema.go` | `PatchOp` and the operation set, `PatchSchema` and its versioned path set, `PathSchema`, `PatchOperation`, `ParsedPatch` |
| `generate.go` | Schema generation from struct tags, refusing a patch or server field promoted through an unexported embedded pointer, or whose type holds a document member promoted so; default operations |
| `validate.go` | The value check both wire formats run (`valueChecker.check`); `Validator`, `ConstraintError` |
| `validators.go` | Path validators from value tags: `enum`, `minlen` / `maxlen`, `min` / `max`, `numeric`, per element on an array path (`minitems` / `maxitems` count an array set whole: `checkItems` in `patch.go`) |
| `compose.go` | `ComposePatch`, and every refusal `BuildPatchSQL` makes |
| `compose_apply.go` | `ComposedPatch.Apply` — the composed update applied to a row's stored values as the SQL writes them, its preconditions checked in patch order, and its change verdict compared as values |
| `sql.go` | `BuildPatchSQL` and `ComposedPatch.SQL`: a composed update rendered for a dialect |
| `sql_member.go` | Document members: their path checks, preconditions, reads and writes |
| `relation_sql.go` | Relation statements: one delete and one insert builder |
| `policy.go` | Patch policy and value constraints, judged by what operations write (`writes.go`) |
| `pattern.go` | Path patterns: token check, matching (`*` one token, `**` zero or more), specificity order |
| `typed_json.go` | Document values held to the Go type of the member they write |
| `unfit.go` | `unfitError`: the refusal of a document that does not decode into its Go type |
| `member_rules.go` | A typed document's member rules, compiled once per Go type (`rulesOf`, `documentRules`, `memberRule`) |
| `member_schema.go` | `DocumentRulesOf`: a typed document's member rules on one write as the schema document publishes them, each member's outcome left out resolved as a whole write resolves it (`memberRule.leftOut`), a type that holds itself described to its first recurrence |
| `writes.go` | The paths an operation writes and reads, and the members a written value holds |
| `errors.go` | E-codes |

What the longer files hold:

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
- **`sql.go`**
  - Each column's SET expression, merge and append SQL.
  - Member writes through the dialect's member methods (`jsonb_set`/`#-`, `json_set`/`json_remove`).
  - A map or a list they or a merge empty dropped (`DropEmptyMember`).
  - The change predicate (`WithChangePredicate`).
  - Each value written whole bound as the table `WithTable` names takes it (`AssignedParam`).
- **`sql_member.go`**
  - The path checks: a native array's element other than an add at its end, a name that reads as an array index, a member of a type that codes itself.
  - Their preconditions (`Precondition`, `RenderPreconditions`), and a merge's that its column hold a document where the object it would write whole is refused.
  - A member's read and write on a decoded document.
  - An emptied map or list dropped from one (`dropEmptied`).
- **`relation_sql.go`**
  - Owners and values are each one set parameter, compared by type (`filtersql.Dialect.KeyIn`) and normalized by the one key rule (`corevalue.NormalizeKey`).
  - An insert without a target table reads the rows the dialect renders (`RelationRows`).
  - The held-pair guard for columns whose stored form is not their value.
  - Junction tenancy and target visibility.
- **`typed_json.go`**
  - A merge patch's document values checked and normalized against the Go type of the member they write, map keys decoded and named as encoding/json does, and the members the merge could leave as that type never writes them (`memberError`).
  - A JSON Patch member's path held to that type and its value written whole as that type writes it, or refused where no value of it writes the document the operation leaves (`typedMember`).
  - The `omitempty` maps and lists a remove or a merge may empty, which the update drops (`PatchOperation.emptiable`).
  - What a whole write's document leaves out, resolved for its operation by the members' defaults and required tags (`resolveDocument`, `documentResolver`).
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

## Build, run and test

From the repository root:

```bash
go test -tags=unit ./patch/...           # validation, typed apply, policy, SQL compilation, Apply's edge cases; the patch example
QUARRY_POSTGRES_DSN=postgres://… go test -tags=integration -count=1 ./patch/...    # compiled patches executed on PostgreSQL
go test -tags=integration -count=1 -run 'TestCorpus/ComposedPatch' ./quarrysql/    # Apply against SQLite's UPDATE; ./quarrypgx/ with QUARRY_POSTGRES_DSN for PostgreSQL's
```

## Operations

patch validates operations and compiles them to SQL; it runs no statement and has no health check, metrics or logs of its own. Its failures:

- A `*quarryerr.Error` is the request's fault. Joined failures name each member's JSON Pointer ([errors](../docs/http-errors.md#error-codes)).
  - An invalid operation or value (E2064–E2077).
  - A policy refusal (E2084, E2085).
  - A relation value it cannot take (E2118, E2119).
  - From SQL compilation, a test or transfer it cannot render (E2068, E2070, E2117). That includes what the dialect refuses to write, test or compare (E2070, its path the operation's) or a document-member operation the patch's own operations make fail (E2077).
- `ErrUnparsed` is the server's: a `ParsedPatch` no parser produced reached a compiler.
- `ErrUnjudged` is the server's too: a patch parsed with `WithFindings` has findings, and nothing that writes it was told the findings were judged. Parse without the option, or write it under `quarry.Judge`.
- `ErrSQLColumnMissing` is the schema's: a path with no SQL column.
- `ComposedPatch.Apply` returns a precondition's E2077 for a row the patch does not apply to. Its other errors are the server's:
  - A stamp of a SQL expression. Compose with `WithAutoTimestamp` for a store that applies the patch itself.
  - A counter at `math.MaxInt64`.
  - A stored value that is not of its column's type: a document or array that is not JSON text or not valid UTF-8, or a counter that is not an integer. It means the store holds a value in a form other than `corevalue.StorageValue`'s.
- What bounds a patch ([patch configuration](../docs/patches.md#configuration)):
  - A patch is bounded by `MaxOperations` (`DefaultMaxOperations`).
  - A document's members (`ParseMembers`, `ParseCreateMembers`) by its schema alone.
  - A relation operation by `MaxRelationValues` (`DefaultMaxRelationValues`).
  - Every written value by `MaxDocumentDepth`.
  - Typed copies by `MaxPatchCopyBytes`.
- An E2074 on a value whose path is a whole field (`/attrs`) is `MaxDocumentDepth`: the value nests deeper than the bound once placed at the field. If a legitimate client hits it, raise `core.WithMaxDocumentDepth` (at most 1,000).
- An E2074 from `BuildPatchSQL` on SQLite wrapping `corevalue.ErrDocumentBeyondStorage` means a parser was built directly with a `MaxDocumentDepth` above 1,000. Build it from a validated configuration.

## Security

- A path is checked against the schema before anything compiles, and a request's path text is never used as an identifier.
- Policy (`ForbidPaths`, `ConstrainValues`, `ValidateWith`, and a request's validators through `ApplyPolicy`) judges every path an operation writes, a `move`'s source included. Forbid the system columns a client must not write, such as the tenant.
- Membership writes pair an owner only with targets the request may relate.

See [policy](../docs/patches.md#policy) and [trust boundaries](../docs/operations.md#trust-boundaries).

## Dependencies

- *Imports*: `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/filter` (the dialect a patch's SQL is rendered for), `quarry/internal/{canonical,decimals,exactjson,jsonkeys,jsonmerge,sqlwrite}` (`exactjson`: declared JSON columns decode as rows scan them; `decimals`: whether a `numeric(precision, scale)` column holds a decimal as it is), `quarry/internal/corebase` (`JSONKind`, the JSON kind a refusal names a value by), `gowalker` (type text in schema generation's errors), `github.com/evanphx/json-patch/v5` (RFC 6902 application)
- *Imported by*: `quarry`, the example server, and servers that apply patches themselves
- *Package boundary*: standalone Quarry module

## References

[Package overview](../README.md) · [Integration recipes](../docs/integrations.md)
