# Typed documents in patches

How a whole write and a merge patch treat a JSON column whose Go type is a struct: which inputs are written and which are refused, what each refusal suggests instead, and how the document is decoded.

## What each input does

For a document with required integer members `w` and `h`:

| Input | Behavior |
|---|---|
| A whole write of `{"w":9}`: a create (`ParseCreate`, a batch, `ServerCreateMap`, an upsert), a replace, or a JSON Patch `add` or `replace` at the column | Canonical whole value `{"w":9,"h":0}`, the same on every path |
| `{"w":null}` in a whole write | No value, as if `w` were left out: `{"w":0,"h":0}`. A map entry, or a list element within the document, sent as such a null is its element's zero value |
| Merge patch `{"w":9}` into an existing document, nullable or not | Updates `w`; preserves `h`. The merge decodes and writes only the members it names, so one it leaves out keeps its stored value, one whose zero value no document holds (`rowtype.Date`, `rowtype.Inet`) included |
| JSON Patch `add` or `replace` of a member below the column (`/dims/w` under a `/dims/*` pattern) | Writes the member whole, as a whole write of the field writes it: `replace /dims/w null` stores `0`, and a part of an object member is filled with its members' `patch` defaults or zero values ([document members](../reference/patch-sql.md#document-members)) |
| Merge patch `{"w":9}` into a column that holds no document (SQL NULL, or JSON that is no object) | Writes the merged object whole, as its type writes it, with the `patch` defaults: `{"w":9,"h":0}`, the document a whole write of it stores; on every provider, in `ComposedPatch.Apply` and in `ApplyValidatedPatch` |
| A member's `default`, `default_on` and `required` tags ([document member rules](../reference/struct-tags.md#document-member-rules)) | A create, a replace and a patch each apply their own, where they write an object whole. A patch never fills, nor requires, a member of a stored object it merges into |
| A patch that removes a member `required:"patch"`, or sets it to `null`: a JSON Patch `remove`, `replace` or `add` of `null`, a `move` from it, a merge's `null` | E2077, a finding with `Finding.Member` under `WithPatchFindings` |
| Merge patch into a column that holds no document, whose merged object leaves out a member `required:"patch"` or breaks a member's constraint | E2077 from the update, at the path of the first such member (`/doc/title`), for a row whose column holds no document: the parse reads no row, and a row that holds one is merged into, as any merge |
| A member's constraint tag (`enum`, bounds, element counts) broken by a whole write, a merge's member or a JSON Patch value below the column | E2077 at the member's path, its cause a `*patch.ConstraintError`, a finding of the constraint under `WithPatchFindings` |
| A member the document's type does not declare, at any depth: in a whole write, a merge patch, or a JSON Patch value or path below the column | E2077 at the member's path (`/dims/depth`, `/lines/1/skuu`), `unknown member "depth"`, rather than silently losing it on Go decode |
| A value its member's type does not take: a string for a number, a number outside the type's range, a name that is no key of its map | E2077 at the member's path, saying what was expected in JSON's terms (`expected an integer, got a string`; `the number 300 is out of range`), or in the words of a type that decodes itself. No message names the Go type ([what a refusal says](error-handling.md#what-a-refusal-says)) |
| A fixed-size array (`[2]int`) of another length than its type's, at any depth: a member, a list's element or a map's value, in a whole write, a merge patch, or a JSON Patch value at the column or below it | E2077 at the array's path (`/dims/pair`), `expected exactly 2 elements, got 3`, rather than a Go decode dropping the elements past its length or writing the missing ones as zero |
| A member a whole write sends under two names, as `"w"` and `"W"` are both the member `w` | E2077 at the member's path (`/dims/w`), `member "w" is sent more than once, as "W" and "w"`. Neither value is judged |
| A `null` for a list the type leaves out when empty (`omitempty`, `omitzero`), whatever its `minitems` | A whole write leaves the member out and a merge deletes it, as a JSON Patch `remove` does. Refused (E2077) where the type writes the member again, where it is `required:"patch"`, and for an empty list (`[]`), which the type never writes |
| Merge deletes required `h` with `null` | E2077 because Go serialization would recreate `h` |
| Merge patch into an object below the column that the stored document does not hold, at any depth: a pointer's target, a map's entry, or a struct member its type leaves out when empty | Writes that object whole, as a whole write of it writes it, with the `patch` defaults, and merges the rest. Where the stored document holds the object, the merge merges into it |
| Merge into such an object whose whole write leaves out a member `required:"patch"` or one whose type writes no zero value (`rowtype.Date`) with no default, or breaks a member's constraint | E2077 from the update, for a row whose document does not hold the object, at the path of the first such member. A row that holds it is merged into |
| Partial merge into a column of a nullable struct type that writes its own column (`driver.Valuer`), declared JSON | Must supply every member its type writes, since the column may hold no document and a merge never writes such a type whole; otherwise E2077 for each member left out, at its path |
| Merge patch object, or a JSON Patch operation below the column, for a struct or map type that writes itself (`driver.Valuer`, or its pointer is) in a column not declared JSON | E2077 when the patch parses, `WithPatchFindings` included: the column holds whatever text `Value` writes, which need not be JSON |
| Merge patch into a map keyed by an integer or by a type with text methods (`map[int]T`, `map[netip.Addr]T`) | Each member names the key encoding/json decodes it to (`"01"` is key 1, `"0:0:0:0:0:0:0:1"` is `::1`) and is stored under the name encoding/json writes for it; a name no key decodes from, or two names of one key, is E2077 |

### Rules for individual inputs

- A JSON Patch `add` or `replace` of a member below the column: an empty value of a member the type leaves out when empty, a `null` included, is E2077, since no value writes that document: `remove` deletes the member.
- A member's `default`, `default_on` and `required` tags: a patch applies its own where it writes the column, an object below it or an element, or merges into a column that holds no document or into an object below it that the stored document does not hold.
- A merge patch into a column that holds no document, whose merged object leaves out a member `required:"patch"` or breaks a member's constraint: a judged update, `ComposedPatch.Apply` and `ApplyValidatedPatch` refuse alike. The row is held to it by a `patch.Precondition` with no member, so an update batch refuses such a merge (E2070).
- A member the document's type does not declare:
  - Each such member of a document is refused, up to the first ten of an operation, beside the members the write requires and leaves out.
  - `WithPatchFindings` refuses alike, since it is no finding.
  - A merge names a member as its type writes it: another case of the name is refused with the name the member has.
- A value its member's type does not take: the path names each member as its type declares it, whatever case a whole write sent the name in. A document's refusals come in the order of the names its type declares, the order both clients report them in.
- A fixed-size array of another length than its type's:
  - Each such array of a document is refused, up to the first ten of an operation, after the members the write requires and leaves out.
  - A document refused for one is held to no constraint, and `WithPatchFindings` refuses alike, since it is no finding.
  - The schema document states the count (`exact_items`), and both clients hold a write to it before they send it.
- A member sent under two names: refused as a fixed-size array of another length is. It is reported after the members the write requires and leaves out, the document is held to no constraint, `WithPatchFindings` refuses alike, and both clients refuse the write before they send it.
- A `null` for a list the type leaves out when empty, whatever its `minitems`: the element counts bound a list that is there.
- A merge patch into an object below the column that the stored document does not hold:
  - For a member `in` of type `*Inner`, whose members are `title`, `mode` with `default:"auto"`, and `note`, `{"in":{"title":"t"}}` into `{}` stores `{"in":{"title":"t","mode":"auto","note":""}}`.
  - It is so on every provider, which chooses per row whether the stored member is an object, in `ComposedPatch.Apply` and in `ApplyValidatedPatch`.
- A merge into such an object whose whole write leaves out a member, breaks a member's constraint, or writes a member the [patch policy](policies.md#what-each-operation-is-judged-on) refuses (E2084, E2085):
  - The E2077, at the path of the first such member: `the document holds no object at /in, so the merge writes it whole: member "title" at /in/title is required on patch`.
  - A judged update, `ComposedPatch.Apply` and `ApplyValidatedPatch` refuse alike. The row is held to it by a `patch.Precondition` naming the object, so an update batch refuses such a merge (E2070).
- A merge patch object, or a JSON Patch operation below the column, for a type that writes itself in a column not declared JSON:
  - The message says to write the field whole, and names no declaration. Declared JSON (`quarry.ColumnType(column, core.SQLJSONB)`, or `storage:"text"` or `storage:"json"` for a column of text or json), the column holds the type's JSON and takes both.
  - An operation after one that writes the column whole applies to the value written ([types that write themselves](../reference/struct-tags.md#types-that-write-themselves)).

## Values of self-encoding types

An object sent for a value whose type codes itself as JSON (`core.CustomJSON`, either encoding/json version's methods), the field itself, a member at any depth or a map's entry, replaces that value whole, as a JSON Patch `add` of it does:

- The client sends the complete value.
- Members the stored one holds and the object leaves out are gone.
- A null inside it is a null it stores rather than a member to delete.
- The type's own decoder judges it, refusing what it does not read with E2077, which names the member.
- The document around it still merges, and policy judges the value as written whole, so a forbidden or constrained path below it applies whether or not the object names it.
- A Go value of such a type (`MergePatchMap`) does the same, as does any Go value but a `map[string]any`.

## Raw JSON and map merges

- A `json.RawMessage`, at the top level or as a member of a declared or undeclared document, merges as a generic document.
- A struct's embedded fields merge as the fields encoding/json promotes; a name it resolves by depth is refused.
- A merge that deletes keys of a map the type leaves out when it is empty (`omitempty`), at any depth, drops the map where it leaves it empty, in the same statement, on every provider, in `ComposedPatch.Apply` and in `ApplyValidatedPatch`. So `{"profile":{"labels":{"a":null}}}` of the last label stores the profile without `labels`, and into a profile without labels stores none, where RFC 7396 alone would leave `{}`.
- A map the type writes as `{}` when empty keeps it.

## What a refusal suggests

Each refusal names what makes the change on its own path:

- A merge deleting a member the type writes again is told the zero value to send, or, where that value is null, which a merge cannot send, the JSON Patch `replace` of null.
- An empty member the type leaves out is deleted with null.
- A JSON Patch is told the `remove` or the `replace` that works.

Use whole-document replacement for shapes whose merge cannot be represented consistently.

## How documents are decoded

For declared JSON columns, replacement validates a fresh typed Go JSON decode before writing. Custom-codec subtrees retain their supplied JSON representation; ordinary typed objects still fill required members and honor field omission and `,string`. Integer/text map keys use their canonical JSON names, in a replacement and a merge alike, and colliding key forms are rejected. The stored result is one fresh decode of the actual SQL-bound JSON; validation never stores a custom decoder's transformed value by encoding it again.

A non-SQL-NULL document that decodes to a nil map, slice, pointer or interface is rejected before assignment; use `json.RawMessage` when explicit JSON null must be preserved. Top-level typed nil values follow the same clear semantics as nil input. An undeclared typed document is decoded into its Go type with encoding/json's rules, whatever decoder read the request (`core.WithJSONDecoder`), and a member the type does not declare is E2077 at the member's path rather than dropped.

Keep undeclared document codecs stable across round trips. Do not use top-level `omitempty` / `omitzero` as storage metadata; that enclosing-field omission metadata is not a complete storage schema.

## Fields omitted from JSON

A top-level schema field exists for every operation even when its current JSON encoding omits it through `omitempty` or `omitzero`:

- Replace and remove write it as direct typed application does.
- Test, copy and move read the value it holds, written as the field's tag writes it without the omit option (`""`, `null`, `"0"` for a `,string` zero).

Nested JSON Pointers keep strict existence rules. A nil pointer target is an application error.

## Applying a patch in Go

`ApplyValidatedPatch` writes a copy of the value it is given, never the value or anything it points to. Before it writes a field promoted from an embedded pointer, the copy gets its own copy of that parent, allocated when the pointer is nil, as encoding/json allocates it; later writes through the same parent land in that copy. The caller's row, and any pointer it kept to an embedded parent, keep their values whether the patch succeeds or fails part-way.

A patch never writes a field promoted through an unexported embedded pointer: reflection can neither allocate that pointer while it is nil nor point it at a copy while it is shared, so the copy could only be written by writing the caller's parent. Such a path is refused where it is declared, never offered to a request:

- `quarry:"patch"` on such a field, and `quarry:"server"` in the server patch schema, fail schema generation (`GeneratePatchSchema`, `GenerateServerPatchSchema`, and so `New`), naming the field and the embedded type.
  - A document column reached that way is refused the same way.
  - So is a patch field whose document type holds, at any depth, a member promoted through an unexported embedded pointer: every value decodes into that type, which encoding/json cannot decode the member into ([fields and embedding](../reference/struct-tags.md#fields-and-embedding)).
  - A row scan has the same limit, so `New` refuses such a column it reads too.
- A path a `CustomizeSchemas` function adds that reaches such a field (an exact key, a member pattern such as `/attrs/*` on a document column reached that way, or a wildcard such as `/*`) fails `New`.
- A schema completed by hand for a standalone `patch.Applier` is checked with `Applier.CheckSchema`. Unchecked, `Apply` refuses the write with an error that is not a `quarryerr.Error` — the server's composition fault, not the request's, so `exchange.Problem` leaves it to the caller's 500.

Export the embedded type, or embed it by value: reflection sets the exported fields an unexported struct embedded by value promotes, as encoding/json does.

Document fallback encodes only the top-level fields the operations name, each under its patch name, and decodes only those they changed. Untouched values retain their hidden/private state and invoke no custom encoder or decoder. Touched composite fields are reconstructed from their JSON, so custom nonserialized state in a modified document is not a storage contract.

JSON Patch `test` checks the supplied document shape; missing struct members are not filled in to make a test succeed. A parsed operation is not a guarantee of application success: tests, missing runtime paths, copy budgets, and destination validation can still reject it. A `copy` or a `move` into a typed document's member writes a value no parse sees, so the apply judges it where the patched document decodes: E2077 at each member left holding a value its type does not take (`/dims/w`), in JSON's terms (`expected an integer, got a string`), as a parse refuses one. Persist read/modify/write results under a transaction, row lock, or version predicate appropriate to your storage.
