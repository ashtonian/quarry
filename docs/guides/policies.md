# Server policies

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

A `filter.PolicyConstraints` is a group: its `Constraints` and `And` groups are ANDed, its `Or` groups are ORed and ANDed with them, and `Not` negates the whole group. A group with nothing in it constrains nothing and is dropped. A negated group is never empty (`IsEmpty`), so one with nothing to negate is refused with E2072 wherever it stands, alone, merged (`Merge`) or composed (`ComposeConstraints`), instead of admitting every row. One constraint is one of:

| Constraint | Compiles to |
|---|---|
| `Field`, `Operator`, `Value` | The comparison the filter grammar writes, the value normalized as a request value is, after a Go value is read as the database holds it (`corevalue.StoredValue`) |
| … with `UnknownIfInvalid` | The same, except that a value the field's type or the operator cannot take is SQL's unknown instead of an error |
| `filter.UnknownConstraint()` | SQL's unknown (`filter.OpUnknown`, `NULL`): no row satisfies it, nor its negation. `BuildBaseConstraints` writes it for a tenant floor without a tenant |
| `Member` | `Field` among the values a `Lookup` projects, a subquery in SQL (`Unknown` to [`filtermem.Evaluate`](filter-outside-sql.md)); every constraint sharing one lookup tests its own field |
| `RawSQL`, `RawArgs` | The fragment in parentheses, so `a OR b` stays one operand of the floor, the cursor, a search or a relation's correlation; its `$N` placeholders are renumbered |

More on three of those constraints:

- `Field`, `Operator`, `Value`:
  - The Go value read is the operand, each member of a set, and each position of a `Fields` key.
  - A `driver.Valuer` stands for the value it writes, so a codec that stores `"AB"` for `"ab"` compares as `"AB"`, negated or not.
  - `OpNull` and `OpNotNull` take no value or a boolean, which means what it means in `$null` and `$not_null` (`OpNull` with `false` is `IS NOT NULL`); `OpExists` takes a boolean; any other value is E2073.
- `Member`:
  - A `WhereIn` list binds as one [set](../reference/filter-grammar.md#sets) of its values' Go type (`core.TypeOf`): one scalar type per list, anything else `ErrPolicyInvalid`.
  - A value in `WhereEq` or `WhereIn` compares its column as a field of the value's type does. A decimal compares by value, `1.5` selecting a stored `1.50` through `parse_decimal_key` on SQLite (a `NUMERIC` column on PostgreSQL), a timestamp at its instant whether stored as a time or as its text, a UUID in either case, a date by its day.
  - A condition with `Types` compares its column (or a `WhereKeyMember` condition's columns) as those types compare, whatever Go types hold the values.
  - The lookup a constraint tests projects one column (`Project`); `ProjectKey` projects a key of several columns, which only a `WhereKeyMember` condition tests.
- `RawSQL`, `RawArgs`: only SQL evaluates it. The memory evaluator reads it as Unknown, and a target read under an alias (a relation back to its own table, a policy-scoped relation's include or facet) refuses it.

`Negate` negates one constraint.

Underneath, `NewListQuery(filterSchema, sortSchema, dialect)` returns a `*ListQuery` (or the [key](lists.md#configuration) error), whose `Build(opts...)` returns a `*ListResult`:

| Field | Content |
|---|---|
| `Fragment` | `WHERE … ORDER BY … LIMIT n` to append to `SELECT … FROM <table>`, the schema's `Name` |
| `Where`, `OrderBy`, `Args` | The parts, for custom composition: the page's predicate and order alone, on every dialect, so on CockroachDB a statement composed from them sorts every row `Where` selects where `Fragment` reads segments. `Args` bind both |
| `FetchLimit` / `Limit` | Rows to fetch (limit + 1) / the requested page size |
| `Cursor` | The keyset plan `NewPage` needs |
| `CountSQL`, `CountArgs` | `SELECT COUNT(*)` with the same WHERE (`ListWithTotal`); under `ListCountUpTo(n)`, `SELECT COUNT(*) FROM (SELECT 1 … LIMIT n) AS bounded` |
| `EstimateSQL`, `EstimateArgs` | `EXPLAIN (FORMAT JSON) SELECT 1` with the same WHERE and arguments, for `ListWithTotal(TotalEstimated)` on a dialect that estimates (`Dialect.EstimateRows`: PostgreSQL); scan with `ScanEstimate` |
| `Facets` | One `WITH quarry__base AS … UNION ALL` facet query (`ListFacets`); scan with `ScanFacetUnion` |
| `Sort` | The parsed sort |

On CockroachDB, for a sort no index orders as the walk does (a nullable, float or decimal key), `Fragment` also selects the rows whose key is among the first page of each segment an index does order ([sort indexes](../reference/cockroachdb.md#differences-from-postgresql)). So the page reads a page of rows per segment rather than every row the filter selects.

`NewPage(rows, res.Limit, res.Cursor, value)` truncates the fetched rows, restores presentation order after a backward seek, sets `has_next_page` / `has_prev_page`, and mints `start_cursor` / `end_cursor` (only toward pages that exist): a flag is set exactly when its cursor is.

- An empty page, whether the query returned nil rows or none, has `items` `[]`, never `null`, and sets neither flag, even after a seek. A cursor replayed after the rows on its side were deleted, or under another filter, has no row to mint a cursor from, so the client starts again from the first page.
- A limit below 1 is an error, whatever the rows.
- `value(row, column)` resolves a key column; `CursorValueByTag(row, "db", column)` does it by struct tag.
- A key of a scalar type reads the value as its column's stored value (`corevalue.StoredScalar`), whatever Go value the driver scanned: a DATE that pgx scans into a `time.Time` mints its date, a numeric's text its number, SQLite's 0 or 1 a boolean. So the next request accepts every cursor a page mints.

The keys:

- Keys are the sort fields plus the primary key declared on the resource; NULL sorts greatest (`NULLS LAST` ascending, `NULLS FIRST` descending) and seeks are NULL-aware.
- A sort key is nullable when its field's type holds NULL (`core.IsNullableType`): a pointer, slice, map or interface, or a type whose zero value scans NULL and writes it back, such as `sql.NullInt64`, `sql.NullTime`, `sql.Null[T]`, `uuid.NullUUID` or `decimal.NullDecimal`.
- A UUID or decimal type is not, though it is an `sql.Scanner`: it scans NULL as a value it writes (the nil UUID) or refuses it, so its keyset carries no NULL branches.
- Cursors carry a generation and are capped at 4 KiB; a token from another sort or generation fails with E2082.

A release reads cursors of its own generation only.

- A token of another generation is E2082 with the message `unsupported cursor version`, whatever it holds.
- A malformed one, including a token of this generation with a member the format does not define, is E2082 `invalid cursor data`.
- Any change to a token's members comes with a new generation, so during a rolling deploy across two generations each replica answers the other release's cursors with `unsupported cursor version`, and the client starts again from the first page.
- A value of a member an older release refuses changes no member and keeps the generation: that release answers such a token with E2082, and the client starts again just as it would, while every other cursor still resumes.
- A NaN or infinite float key ([non-finite floats](lists.md#non-finite-numbers)), which a release that predates carrying them refuses to decode, is `invalid cursor data`.
- An int or float path key's decimal text ([JSON paths](json-documents.md#json-paths)), which a release that predates it refuses for the key, is `invalid cursor value for field`.

A statement the list builder does not write, such as a search ordered by a computed rank, pages the same way from its own keys. Each `filter.CursorKey` names the key, what it orders by (`Column` of `Table`, which the dialect quotes, a computed `Expr`, or a document member's `Path`), the result column a token reads it from (`Column`), its type and direction, and whether it can be NULL.

- `filtersql.OrderByKeys(dialect, keys, reverse)` renders the `ORDER BY`.
- `filtersql.SeekPredicate(dialect, keys, token, bind)` checks the token against the keys (`ValidateCursor`, E2082 for a token minted under other keys), normalizes its values and renders the rows strictly after it, binding every value through `bind`.
- `CursorPlan{Keys: keys}.Token` mints the next token from a page's last row.
- `filter.EncodeCursor` turns a token into the opaque cursor a client sends back, and `filter.DecodeCursor` reads that cursor into the token `SeekPredicate` takes.

Keys may mix directions; NULL placement and seeks follow the rules above.

Facets, search and array arguments:

- Facets name facetable fields; any other name is E2071, like an unknown filter field.
- `New` and `WithPaths` refuse a facet, as they refuse a sort key, over a column `quarry.ReadColumns` leaves out: its buckets would carry the withheld values.
- A filter, search or relation correlation over such a column is refused too (by `NewModel` for a relation a model declares), since which rows match discloses the values, unless `quarry.QueryOnlyColumns` names the column.
- A relation facet counts distinct owners per target, and `BuildIncludeQuery` returns distinct `(owner, target)` pairs, at most `WithMaxIncludePerRelation` per owner, so two junction rows pairing the same rows (typed edges) count once.
- Search covers string fields; schema generation refuses `search` on any other type unless a `ColumnMapper` supplies the expression.
- On PostgreSQL an array argument binds as its elements' canonical text (`[]string`), which the column's array type reads, so pgx sends it in every query mode, including `QueryExecModeExec` and the simple protocol.

## Policy

A policy restricts the paths a patch may write and the values it may write there. It holds for every request it is given to, so it is built once, at startup:

```go
pc, err := patch.NewPatchPolicyConstraints(
	patch.ForbidPaths("/tenant_id", "/internal/**"),
	patch.ConstrainValues("/status", patch.ValueConstraint{AllowedValues: []any{"active", "inactive"}}),
	patch.ValidateWith(noControlCharacters),
)
```

A check that depends on who is asking is the request's own: a `patch.PatchValidator` (`func(op *patch.PatchOperation) error`) that closes over the application's identity of the caller, given to the parse with `quarry.WithPatchValidators`. quarry defines no identity and reads none:

```go
maintainer := caller.IsMaintainer() // caller: the application's own identity of the request's caller
closer := func(op *patch.PatchOperation) error {
	closing := op.Path == "/state" && op.Value == "closed"
	if closing && !maintainer {
		return errors.New("only a maintainer closes an issue")
	}
	return nil
}
parsed, err := issues.Table().ParseMergePatch(body, quarry.WithPatchConstraints(pc), quarry.WithPatchValidators(closer))
```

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

The policy is immutable. Enforcing it:

- `patch.ApplyPolicy(parsed, pc, validators...)` enforces it, then the request's validators, operation by operation, and records the policy on the patch (`AuditInfo`); a nil `pc` holds the patch to the validators alone.
- `quarry.WithPatchConstraints(pc)` and `quarry.WithPatchValidators(validators...)` apply both inside a `Resource`'s `ParsePatch`, `ParseMergePatch`, `MergePatchMap`, `ValidateOperations`, `ApplyPatch` and create parsers ([creates](creates.md#reading-a-create-body)).
- A validator's error refuses the patch with E2077, naming the operation's path, the error its cause (`errors.Is`); a nil validator is the server's error, before any operation is judged.
- A merge patch and a create body reach a validator as one operation per member.

A refusal, the policy's or a validator's, is framed as a parse failure is:

- A JSON Patch operation's names its index.
- A member of a merge patch, a create body or a replace body its path alone.
- A batch create's row its index in the batch.

`AllowedValues` and `DeniedValues` compare as the path's scalar type orders it (`corevalue.CompareCanonical`):

- Numbers by value, a decimal path's exactly.
- A UUID in any spelling.
- A timestamp at its instant.
- An array path's elements as its element type.

A document path, or one no schema types, compares as JSON (`corevalue.JSONEqual`).

`DeniedValues` also refuses a timestamp in the same microsecond as a listed one, as PostgreSQL rounds both (`corevalue.MicrosecondTimestamp`), since a `TIMESTAMPTZ` column would hold the write as the denied value: `…05.0000004Z` is denied by `…05Z`, and is allowed only by itself.

`PatchPolicyFromWritableFields` builds a policy forbidding every path a writable-field set leaves out.

Policy judges what each operation writes, not its envelope. A whole value writes every path below its own, a merge object writes the members it names, a `remove` writes null whatever `value` it carries, a `move` writes its source as well as its destination, and a `test` writes nothing.

- **Forbidden paths (E2084).** An operation is refused when a pattern matches its path.
  - One that writes or reads a path whole is also refused when a pattern can match a path below it, so `{"op":"replace","path":"/attrs","value":{}}` is refused under `/attrs/secret`. Those are `replace`, `add`, `remove`, `array_append`, a relation's membership, a `move`'s or `copy`'s destination and source, a `test`'s path, and a merge member whose value is not an object.
  - A merge object is refused when it names a member chain a pattern matches, null included: `{"attrs":{"secret":null}}`.
  - A pattern forbids the paths it matches and nothing inside them: `/attrs/secret` leaves `/attrs/secret/x` writable, `/attrs/secret/**` does not.
- **Value constraints (E2085).** Each path an operation writes is judged by its constraint: the path's own key, else the most specific pattern that matches it.
  - A constraint below the operation's path judges the member at that sub-path of the written value: for a whole-value write an absent member reads as null, for a merge an absent member is untouched.
  - On an array path (a schema path whose `DataType` is `array`, at a field or inside a document) a constraint judges each element, whichever operation writes them: a whole array, an `array_append`, and an element added or replaced by its own path (`/tags/-`, `/tags/0`).
  - An array cleared, left absent, or an element removed writes no element.
  - A write it cannot judge as an element is refused: a `move` or `copy` into an element, and any write inside one (`/tags/0/name`).
  - `AllowedValues` and `DeniedValues` compare values as a filter compares the path's type: a number by value, a UUID in any spelling, a timestamp at its instant, an interval by value as PostgreSQL compares it ([interval equality](../reference/value-types.md#interval-equality)).
  - A respelling evades no denial: denying `P1M` denies `P30D` and `PT720H`, the same value, and allowing `P1M` allows them.
  - Null is judged by `AllowedValues` and `DeniedValues`; `Pattern` judges strings and `Min` / `Max` numbers, and each refuses any other value.
  - A `move` or `copy` into a path that has a constraint, or a constraint below it, is refused, since its value is read only as the patch applies; so is a merge into a path with a constraint of its own.
- **Affected paths.** `ParsedPatch.AffectedPaths`, and `AuditInfo`'s `affected_paths`, list every path the operations write: a `move`'s source included, a `test`'s path not.

`copy` / `move` validate the resolved source against destination nullability, normalization, and validators after preceding operations run. Copy budgets count every serialized source, including overwrites. These checks complement authorization; the application still decides who may modify the resource.

[Error catalog](../reference/error-codes.md) · [Relations](related-rows.md#change-membership) · [Pair tables](pair-tables.md#update-membership)
