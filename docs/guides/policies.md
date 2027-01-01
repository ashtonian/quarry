# Server policies

How a server restricts what a request reads and writes beyond the request's own filter: the fields a policy may name, the constraints it ANDs into a scope, and the paths and values a patch policy admits.

## Policy fields

A server policy (`Scope.Policy`, `Scope.Governance`, `Scope.Related`, `ListPolicy`) can name fields a request cannot. A constraint's `Field` that names a system field, the key, tenant or soft-delete column the resource declares, resolves to it. Any other name must designate exactly one of:

- a request field (`quarry:"filter"`), by its name;
- a field without the filter capability, by its external name;
- any field with a column, by that column, hidden fields (`json:"-"`) and request fields included.

A relation field has no column, and neither has a field whose column tag is `-`. Requests still reach only request fields, and the schema document advertises nothing more. A policy's operator must apply to the field's type, but need not be one of its request operators.

A name that designates more than one field is refused with `filter.ErrAmbiguousPolicyField` whichever field is declared first, and the error names each field and column. Such a name is one of:

- One field's name and another field's column (a visible `region` stored in `region_code` beside a hidden field stored in `region`).
- The name of two fields.
- A column two fields hold that is neither's name.

Each of those fields stays reachable by its other name (`region_code` above), if it has one.

Other names:

- A field whose type a filter field could not take (a `storage` tag on an array, a malformed `geo` tag) does not stop the resource from building; a policy that names it returns that field's error.
- A name no field has is E2071.
- `ResourceSchema.PolicyField(name)` resolves a name as a policy does, so a server can check its policies' fields at startup, and `NewModel` refuses a relation name a policy already resolves.

## Policy constraints

A policy is built from constructors, one for each constraint and three that combine policies:

```go
policy := filter.PolicyAll(
	filter.PolicyNe("status", "archived"),
	filter.PolicyAny(
		filter.PolicyEq("owner_id", caller.ID),
		filter.PolicyMember("id", &filter.Lookup{Table: "grants", Project: "document_id", Where: filter.WhereEq("person_id", caller.ID)}),
	),
)
documents, err := resource.List(ctx, req, quarry.Scope{Tenant: tenant, Policy: policy})
```

| Constructor | Admits the rows |
|---|---|
| `PolicyEq`, `PolicyNe`, `PolicyGt`, `PolicyGte`, `PolicyLt`, `PolicyLte` | whose field compares so with a value |
| `PolicyIn`, `PolicyNin` | whose field is among a slice's values, or holds a value that is not; a relation by its keys |
| `PolicyLike`, `PolicyILike` | whose field matches a pattern |
| `PolicyNull`, `PolicyNotNull` | whose field is NULL, or is not |
| `PolicyContains`, `PolicyHasKey` | whose field contains a value, or whose document has a member |
| `PolicySome`, `PolicyNone`, `PolicyEvery` | whose array's elements compare so with a value ([below](#an-arrays-elements)) |
| `PolicyNumber` | whose document holds such a number under a key ([below](#a-number-under-a-documents-key)) |
| `PolicyNear`, `PolicyWithin`, `PolicyIntersects` | whose geographic field is near a point, or in or across an area |
| `PolicyMember` | whose field is among the values a lookup projects |
| `PolicyKeyEq`, `PolicyKeyIn`, `PolicyKeyMember` | whose fields, together, are a key, one of several, or among those a lookup projects ([below](#a-key-among-a-lookups-keys)) |
| `PolicySQL` | an SQL condition of the application's own holds for |
| `PolicyAll`, `PolicyAny`, `PolicyNot` | every policy admits, at least one admits, or the one given does not hold for |

- **`PolicyAny` of nothing admits no row,** so a policy built from a caller's grants gives a caller without any nothing. `PolicyAll` of nothing constrains nothing.
- **`PolicyNot` of a policy that constrains nothing** does not compile (`ErrPolicyInvalid`): it would admit no row, which is said with a constraint.

### What a policy is made of

Each constructor returns a `filter.PolicyConstraints`, which a server may also write out, for a constraint's `Negate` or `UnknownIfInvalid`. It is a group: its `Constraints` and `And` groups are ANDed, its `Or` groups are ORed and ANDed with them, and `Not` negates the whole group. A group with nothing in it constrains nothing and is dropped. A negated group is never empty (`IsEmpty`), so one with nothing to negate is refused with E2072 wherever it stands, alone, merged (`Merge`) or composed (`ComposeConstraints`), instead of admitting every row. One constraint is one of:

| Constraint | Compiles to |
|---|---|
| `Field`, `Operator`, `Value` | The comparison the filter grammar writes, the value normalized as a request value is, after a Go value is read as the database holds it (`corevalue.StoredValue`) |
| … with `UnknownIfInvalid` | The same, except that a value the field's type or the operator cannot take is SQL's unknown instead of an error |
| `filter.UnknownConstraint()` | SQL's unknown (`filter.OpUnknown`, `NULL`): no row satisfies it, nor its negation. `BuildBaseConstraints` writes it for a tenant floor without a tenant |
| `Field`, `Key`, `Operator`, `Value` | The number a JSON document field holds under a key no schema declares, compared with `$gt`, `$gte`, `$lt` or `$lte` ([below](#a-number-under-a-documents-key)) |
| `Member` | `Field` among the values a `Lookup` projects, or the columns `Fields` names, together, among the keys it projects ([below](#a-key-among-a-lookups-keys)); a subquery in SQL (`Unknown` to [`filtermem.Evaluate`](filter-outside-sql.md)). Every constraint sharing one lookup tests its own field |
| `RawSQL`, `RawArgs` | The fragment in parentheses, so `a OR b` stays one operand of the floor, the cursor, a search or a relation's correlation; its `$N` placeholders are renumbered, and a `$N` in quoted text or a comment is left as it is |

More on three of those constraints:

- `Field`, `Operator`, `Value`:
  - The Go value read is the operand, each member of a set, and each position of a `Fields` key.
  - A `driver.Valuer` stands for the value it writes, so a codec that stores `"AB"` for `"ab"` compares as `"AB"`, negated or not.
  - `OpNull` and `OpNotNull` take no value or a boolean, which means what it means in `$null` and `$not_null` (`OpNull` with `false` is `IS NOT NULL`); `OpExists` takes a boolean; any other value is E2073.
- `Member`:
  - A `WhereIn` list binds as one [set](../reference/filter-grammar.md#sets) of its values' Go type (`core.TypeOf`): one scalar type per list, anything else `ErrPolicyInvalid`.
  - A value in `WhereEq` or `WhereIn` compares its column as a field of the value's type does. A decimal compares by value, `1.5` selecting a stored `1.50` through `parse_decimal_key` on SQLite (a `NUMERIC` column on PostgreSQL), a timestamp at its instant whether stored as a time or as its text, a UUID in either case, a date by its day.
  - A condition with `Types` compares its column (or a `WhereKeyMember` condition's columns) as those types compare, whatever Go types hold the values.
  - The lookup that tests `Field` projects one column (`Project`). One that tests a constraint's `Fields`, or a `WhereKeyMember` condition's columns, projects as many (`ProjectKey`); another count is `ErrPolicyInvalid`.
  - `ProjectText` reads a projected column as its text where a string column is tested against it, since PostgreSQL compares no text with a UUID or an integer. The tested column stays as it is, so its index still serves. A key's column of another type compares with its projected column as it does without `ProjectText`, and a lookup that no string column tests is `ErrPolicyInvalid`.
- `RawSQL`, `RawArgs`:
  - Only SQL evaluates it. The memory evaluator reads it as Unknown, and a target read under an alias (a relation back to its own table, a policy-scoped relation's include or facet) refuses it. A set of keys another table holds is a `Member`, which every target takes.
  - `$N` is `RawArgs[N-1]` wherever the database reads SQL. Inside a string literal, a quoted name, a comment or dollar-quoted text it is text: `price = '$1' AND owner = $1` takes one argument.
  - SQL that leaves a literal, a quoted name, a comment or dollar-quoted text open is an error when the constraint compiles, and so is a block comment inside another, which SQLite ends at the first `*/`.

`Negate` negates one constraint.

A statement the application writes itself takes the whole of it, the tenant, live rows and the policy, from `quarryplan.Predicate(table, scope)` ([a statement of your own](sqlc.md#a-statement-of-your-own-held-to-a-scope)), so a report reaches the rows a list does and a policy is spelled once.

### A key among a lookup's keys

`Fields` with `Member` admits a row whose columns, together, are one of the keys the lookup projects, in the order of `ProjectKey`. This one admits the resources shared with a grantee, whichever tenant owns them:

```go
shared := filter.PolicyKeyMember([]string{"tenant_id", "id"}, &filter.Lookup{
	Table:       "shares",
	ProjectKey:  []string{"owner_id", "resource_id"},
	ProjectText: true, // id is text and resource_id a UUID; tenant_id is a UUID on both sides
	Where:       filter.WhereEq("grantee_id", grantee),
	Filter:      holdsRead, // a filter over the shares' own columns, such as {"permissions":{"$contains":["read"]}}
})
```

Shares of `(a, x)` and `(b, y)` admit those two rows, and neither `(a, y)` nor `(b, x)`, which a membership of each column on its own would.

### An array's elements

`OpSome`, `OpNone` and `OpEvery` compare each element of an array of scalars with one `Value`:

```go
scoredFive := filter.PolicySome("scores", 5)
```

| Operator | Admits a row whose array | A request writes |
|---|---|---|
| `OpSome` | has an element equal to the value | `{"scores":{"$some":{"$eq":5}}}` |
| `OpNone` | has no element equal to it | `{"scores":{"$none":{"$eq":5}}}` |
| `OpEvery` | has no element that differs from it | `{"scores":{"$every":{"$eq":5}}}` |
| `OpContains` | has every element of a list, or the one value given | `{"scores":{"$contains":[5]}}` |

- **An array with no elements**, empty or NULL, satisfies `OpNone` and `OpEvery`. To require an element too, add an `OpSome` constraint (`PolicyAll`).
- **Negation:** an array column that is NULL satisfies neither `OpContains` nor its negation. The other three are never Unknown, so `Negate` admits exactly the rows they do not.
- **What is refused:** a list, no value, and a condition such as `{"$gt": 5}`, each `ErrPolicyInvalid`. For any one of several values, write an `Or` group with a constraint per value. So is each of the three on a relation: compare its key with `OpEq` or `OpIn` instead.

### A number under a document's key

`Key` compares the number a document holds under a key, for the labels or attributes a rule names at run time and no `paths` tag declares:

```go
ranked := filter.PolicyNumber("labels", "rank", filter.OpGt, 5)
```

- **What counts as a number:** a JSON number, or a string that is exactly one decimal number in plain notation, of at most 1,000 digits or characters. `7`, `1e3`, `"7"`, `"-1"` and `"5.50"` count; `"12abc"`, `"1e3"`, `"007"`, `"+7"`, `"7 "`, `"NaN"` and `""` do not.
- **How it compares:** by value and exactly on every database, past 2^53 too.
- **Anything else under the key, or no such key:** the row does not satisfy the constraint, and does satisfy its negation. A stored value is never an error. A row whose column is NULL satisfies neither.
- **The key:** one member's name, whatever characters it holds, bound as a parameter. A dot or a `$` in it is part of the name.
- **What is refused:** another operator, a field that is not a JSON document, and a key beside `Fields` or `Member`, each `ErrPolicyInvalid`. A `Value` that is no number is too, or SQL's unknown with `UnknownIfInvalid`.

The key declares nothing: a request that filters on the same member is still refused with E2071.

## Patch policies

A policy restricts the paths a patch may write and the values it may write there. It holds for every request it is given to, so it is built once, at startup:

```go
pc, err := patch.NewPatchPolicyConstraints(
	patch.ForbidPaths("/tenant_id", "/internal/**"),
	patch.ConstrainValues("/status", patch.ValueConstraint{AllowedValues: []any{"active", "inactive"}}),
	patch.ValidateWith(noControlCharacters),
)
```

### Request validators

A check that depends on who is asking is the request's own: a `patch.PatchValidator` (`func(op *patch.PatchOperation) error`) that closes over the application's identity of the caller, given to the parse with `quarry.WithPatchValidators`. quarry defines no identity and reads none:

```go
maintainer := caller.IsMaintainer() // caller: the application's own identity of the request's caller
closer := func(op *patch.PatchOperation) error {
	for _, write := range op.WritesTo("/state") {
		// A moved or copied value is read as the patch applies.
		closing := write.Value == "closed" || write.Kind == patch.WriteFrom
		if closing && !maintainer {
			return errors.New("only a maintainer closes an issue")
		}
	}
	return nil
}
parsed, err := issues.Table().ParseMergePatch(body, quarry.WithPatchConstraints(pc), quarry.WithPatchValidators(closer))
```

`WritesTo(path)` is what an operation writes to a member, and `ParsedPatch.WritesTo(path)` what the whole patch does, in the order its operations apply; nothing for a member it leaves as it is. A check that compares `op.Path` misses a write from above the member, one below it and a `move` that takes its value away. `WritesTo` reports each, by its `Kind`:

| `Kind` | The patch |
|---|---|
| `WriteValue` | writes `Value` whole |
| `WriteMerge` | merges the object `Value` into it |
| `WriteRemove` | leaves nothing there: a removal, a null, a move from it, or a value written above it that lacks it |
| `WriteFrom` | writes what the document holds at `From` when the patch applies: a move or a copy |
| `WriteAddElements`, `WriteRemoveElements` | adds the elements of `Value` to an array or a relation, or takes them out of a relation |

`Path` is the member's own, or one below it where the patch changes part of the member.

### Policy options

| Option | Effect |
|---|---|
| `ForbidPaths(patterns...)` | Forbid writing the paths the patterns match (E2084). A pattern is a JSON Pointer whose tokens are each a literal, `*` (exactly one token) or `**` (zero or more): `/tenant_id`, `/internal/**` |
| `ConstrainValues(pattern, constraint)` | Restrict the values written at the paths `pattern` matches to a `ValueConstraint` (E2085) |
| `ValidateWith(validators...)` | `PatchValidator`s each operation must pass, in order, after the policy's paths and values: checks that hold for every request |

`NewPatchPolicyConstraints` checks the policy when it is built, so a bad pattern is a startup error and never a request's. It refuses:

- A path pattern whose token holds `*` among other characters.
- A value constraint given twice for one pattern.
- A `ValueConstraint.Pattern` that does not compile.
- A nil validator.

### Enforcing a policy

The policy is immutable. Enforcing it:

- `patch.ApplyPolicy(parsed, pc, validators...)` enforces it, then the request's validators, operation by operation, and records the policy on the patch (`AuditInfo`); a nil `pc` holds the patch to the validators alone.
- `quarry.WithPatchConstraints(pc)` and `quarry.WithPatchValidators(validators...)` apply both inside a `Resource`'s `ParsePatch`, `ParseMergePatch`, `MergePatchMap`, `ValidateOperations`, `ApplyPatch` and create parsers ([creates](creates.md#reading-a-create-body)), and its [replace parsers](#a-replace-under-a-policy).
- A validator's error refuses the patch with E2077, naming the operation's path, the error its cause (`errors.Is`); a nil validator is the server's error, before any operation is judged.
- A merge patch and a create body reach a validator as one operation per member. It is handed what the body sends, not the members a merge writes beside them where it [writes its object whole](#what-each-operation-is-judged-on).
- A validator judges and never rewrites: the operation it is handed is a copy, so assigning to it, or into its value, changes nothing the patch writes.

A refusal, the policy's or a validator's, is framed as a parse failure is:

- A JSON Patch operation's names its index.
- A member of a merge patch, a create body or a replace body its path alone.
- A batch create's row its index in the batch.

### A replace under a policy

A replace writes the members its body names and resets the ones it leaves out, so a policy holds both:

- **A forbidden member the body names** is E2084, as in a patch, whatever value it carries.
- **A forbidden member the body leaves out** keeps its stored value, also where a replace would otherwise require it (E2090). A member is forbidden whole when a pattern matches it or can match a path below it, so under `/attrs/secret` a replace keeps `attrs`. `PatchPolicyConstraints.Forbids(path)` tells which.
- **Any other member the body leaves out** is judged as a `replace` operation of the value it is reset to, its default or null: E2085 where a value constraint refuses that value, E2077 where a validator does. `Replace` judges it, before any statement runs.

A caller held to a policy therefore changes nothing with a replace that a patch would refuse, and still replaces the members it may write.

The schema document and the clients' validation know no policy: a client that validates a replace still wants a required member named. A caller forbidden one changes the row with a patch, or sends the replace without that validation.

### How allowed values compare

`AllowedValues` and `DeniedValues` compare as the path's scalar type orders it (`corevalue.CompareCanonical`):

- Numbers by value, a decimal path's exactly.
- A UUID in any spelling.
- A timestamp at its instant.
- An array path's elements as its element type.

A document path, or one no schema types, compares as JSON (`corevalue.JSONEqual`).

`DeniedValues` also refuses a timestamp in the same microsecond as a listed one, as PostgreSQL rounds both (`corevalue.MicrosecondTimestamp`), since a `TIMESTAMPTZ` column would hold the write as the denied value: `…05.0000004Z` is denied by `…05Z`, and is allowed only by itself.

`PatchPolicyFromWritableFields` builds a policy forbidding every path a writable-field set leaves out.

### What each operation is judged on

Policy judges what each operation writes, not its envelope. A whole value writes every path below its own, a merge object writes the members it names, a `remove` writes null whatever `value` it carries, a `move` writes its source as well as its destination, and a `test` writes nothing.

- **Forbidden paths (E2084).** An operation is refused when a pattern matches its path.
  - One that writes or reads a path whole is also refused when a pattern can match a path below it, so `{"op":"replace","path":"/attrs","value":{}}` is refused under `/attrs/secret`. Those are `replace`, `add`, `remove`, `array_append`, a relation's membership, a `move`'s or `copy`'s destination and source, a `test`'s path, and a merge member whose value is not an object.
  - A merge object is refused when it names a member chain a pattern matches, null included: `{"attrs":{"secret":null}}`.
  - A pattern forbids the paths it matches and nothing inside them: `/attrs/secret` leaves `/attrs/secret/x` writable, `/attrs/secret/**` does not.
  - An array index is a position, `0` or digits with no sign and no leading zero; `ApplyValidatedPatch` refuses any other spelling of one with E2077. An add or a remove moves the elements after it, so a rule meant for what an array holds names every element (`/attrs/list/*`), not one.
- **Value constraints (E2085).** Each path an operation writes is judged by its constraint: the path's own key, else the most specific pattern that matches it.
  - A constraint below the operation's path judges the member at that sub-path of the written value: for a whole-value write an absent member reads as null, for a merge an absent member is untouched.
  - On an array path (a schema path whose `DataType` is `array`, at a field or inside a document) a constraint judges each element, whichever operation writes them: a whole array, an `array_append`, and an element added or replaced by its own path (`/tags/-`, `/tags/0`).
  - An array cleared, left absent, or an element removed writes no element.
  - A write it cannot judge as an element is refused: a `move` or `copy` into an element, and any write inside one (`/tags/0/name`).
  - `AllowedValues` and `DeniedValues` compare values as a filter compares the path's type: a number by value, a UUID in any spelling, a timestamp at its instant, an interval by value as PostgreSQL compares it ([interval equality](../reference/value-types.md#interval-equality)).
  - A respelling evades no denial: denying `P1M` denies `P30D` and `PT720H`, the same value, and allowing `P1M` allows them.
  - Null is judged by `AllowedValues` and `DeniedValues`; `Pattern` judges strings and `Min` / `Max` numbers, and each refuses any other value.
  - A `move` or `copy` into a path that has a constraint, or a constraint below it, is refused, since its value is read only as the patch applies; so is a merge into a path with a constraint of its own.
- **A merge that writes its object whole.** Into a column that holds no document, or below it where the document holds no object, a merge into a struct stores every member the type writes, its defaults and zero values included ([typed document behavior](typed-documents.md)).
  - Where the policy forbids one of those members or its constraint refuses the value, the row is refused with the same E2084 or E2085 at the member, and nothing is written: under `ForbidPaths("/profile/role")`, `{"profile":{"name":"b"}}` updates a row that holds a profile and is refused for one whose `profile` is NULL.
  - Only the stored row tells, so the patch parses and the update fails, as `ApplyValidatedPatch` and `ComposedPatch.Apply` do. An update batch refuses such a merge for every row (E2070); update those rows one at a time, or send the object whole where the policy allows it.
  - A member the type leaves out when empty is not written, so the policy has nothing to refuse there.
- **Affected paths.** `ParsedPatch.AffectedPaths()`, and `AuditInfo`'s `affected_paths`, list every path the operations write: a `move`'s source included, a `test`'s path not.

`copy` / `move` validate the resolved source against destination nullability, normalization, and validators after preceding operations run. Copy budgets count every serialized source, including overwrites. These checks complement authorization; the application still decides who may modify the resource.
