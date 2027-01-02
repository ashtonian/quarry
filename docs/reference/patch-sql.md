# How a patch compiles to SQL

How a validated patch becomes SQL: what each operation compiles to, how members of a JSON document are addressed and guarded, how values bind, relation operations, and applying the same update to a row in memory. For whoever calls `patchsql.Render` or reads an update's statement.

## What each operation compiles to

`patch.ComposePatch(parsed, opts...)` folds each column's ordered operations into one change, and `patchsql.Render(update, dialect, opts...)` writes each as one expression, so repeated operations on a column compose instead of overwriting each other:

| Operations on a column | SQL |
|---|---|
| replace / add | `col = $n` (documents bound as JSON) |
| remove, or a null value | `col = NULL`; a slice or map field stores its empty value — slice and map columns are usually NOT NULL with an empty default |
| array_append, or add at a native array's end (`/tags/-`) | `array_append(COALESCE(col, '{}'), $n)` (PostgreSQL, and CockroachDB but for a `CITEXT[]` column), `parse_canonical(json_insert(COALESCE(col, '[]'), '$[#]', json(?n)), 'array:<type>')` with the element bound as JSON (SQLite); after a replace the result binds as one array |
| merge-patch object | SQLite `parse_canonical(json_patch(COALESCE(col, '{}'), ?n), 'document')`; PostgreSQL a merge per object level, set out below. A merge patch writes its column with one operation, so nothing else folds with it |
| add / replace / remove on a member of a JSON document | PostgreSQL `jsonb_set(col::jsonb, $p::text[], $v::jsonb, true)` / `(col::jsonb #- $p::text[])`, SQLite `json_set(col, ?p, json(?v))` / `json_remove(col, ?p)`, one call per operation, nested in patch order, the last within one `parse_canonical(…, 'document')` |
| move, copy, a native array's element other than an add at its end (`/tags/0`, `replace` or `remove` of `/tags/0`), an array element in a JSON document, `array_append` below a field or on a JSON document | E2070 |
| test | E2068 |

More on three of those rows:

- array_append, or add at a native array's end:
  - CockroachDB appends to a `CITEXT[]` column through no function: `array_append(COALESCE(col::STRING[], '{}'), $n)::CITEXT[]`, the column told apart by the catalog check's read, `WithTable` naming its table.
  - On SQLite the element is bound as JSON, so booleans, numbers and strings keep their JSON types.
- merge-patch object:
  - PostgreSQL, per object level: the target as an object (else `{}`) `- $deleted::text[] || $members::jsonb` plus one two-argument `jsonb_build_object($key, …)` per nested object that merges.
  - An object that replaces a value whole (a type that codes itself) is among `$members`, and set by `json_set` after SQLite's `json_patch`.
  - A level with nested objects names its target once in a scalar subquery that its children read, so the SQL and its arguments grow linearly with the patch and no call nears PostgreSQL's 100-argument limit.
  - A `json` column (declared `core.SQLJSON`) is read as `jsonb` and the result stored back.
  - Into a struct document column (a struct type that is no `core.CustomJSON` and no `driver.Valuer`) the merge is one branch of `CASE WHEN <the column holds an object> THEN <the merge> ELSE <the merged object written whole, bound as its JSON text> END`. So a column holding NULL stores the document a write of the object whole stores, spelled as a merge's is.
- add / replace / remove on a member of a JSON document:
  - After a whole-field replace, add or remove in the same patch, the members apply in Go to the value it leaves (a map field's cleared value is `{}`, so `remove /meta` then `add /meta/x` stores `{"x":…}`, as Apply does) and one document binds.
  - Each operation's RFC 6902 precondition the patch does not settle itself goes into `Precondition` ([document members](#document-members)).

## Document members

An operation below a JSON document field (`/attrs/color` under a `/attrs/*` or `/attrs/**` pattern) compiles against the stored document, so the members it does not name survive. RFC 6902 makes a `replace` or `remove` of a missing member, and an `add` whose parent is not an object, fail the whole patch; `jsonb_set` and `json_set` set a member whether it exists or not, so the composed update states each operation's requirement as a `patch.Precondition`:

| Operation | Requires of the document as the earlier operations leave it |
|---|---|
| replace, remove | the member exists |
| add | the member's parent is an object (a NULL or non-object document fails an add of a top-level member) |
| merge, whose object written whole where the column holds no document is refused, by the type ([typed document behavior](../guides/typed-documents.md)) or by the [patch policy](../guides/policies.md#what-each-operation-is-judged-on) | the document is an object; the precondition names no member, and its `Err` is that refusal |
| merge into an object below the column, a pointer's target, a map's entry or a member left out when empty, whose whole write is refused | the stored document holds an object there; the precondition's `Member` names it, and its `Err` is that refusal |

### When preconditions are checked

What the patch's own earlier operations decide is settled when it is composed: a `remove` of a member the patch added holds, a second `remove` of one member fails, and after a whole-field `replace` the rest apply to its value in Go. One settled as failing is E2077 from `ComposePatch`, with the operation's `Index`, as `ApplyValidatedPatch` reports it.

The rest depend on the stored row:

- `ComposedPatch.Preconditions()` lists them.
- `patchsql.Result.Precondition` is their conjunction over the stored columns, sharing the SET clause's placeholders and counted in `ParamCount`, and the `UPDATE` must AND it into its WHERE.
- `patchsql.RenderPreconditions` renders the conjunction and a `CASE` naming the first of them a row fails, by its position in that list, for a statement of its own. One merge can have several, and that precondition's `Op` is the operation and its `Err` the failure.

The single statement enforces the preconditions as a WHERE guard: a row that fails one is not written. A row that is not written cannot say why, so:

- `quarryplan.Update` adds `quarryplan.UpdatePlan.Conflict`, a read of the rows `Current` locked that returns the position of the first failing precondition, which `quarryplan.UpdatePlan.ConflictError` turns into that precondition's `Err`.
- `Update` runs it with `Owner`, after `Current`, and returns that error, E2077 or the policy's E2084 or E2085, with the operation's `Index` and `Path`, keeping nothing ([Update rows](../guides/updates.md)).
- A caller running the `UPDATE` itself treats a target row its guarded `UPDATE` did not return as that failure.

### Which members can be addressed

A member is addressed by object keys only.

- PostgreSQL's `#>` and `jsonb_set` read a token that looks like an integer as an array index, so a member whose name reads as an index (`/attrs/0`, `/attrs/-`) is E2070 unless the field's Go type makes its parent an object (a struct or a map, `map[int]T` included).
- A member of an array is E2070 always.
- A member whose name holds `"` or `\` is written as any other. SQLite's JSON path quotes the label with its escapes, which every SQLite `quarrysql.New` opens a provider on reads as the member ([supported SQLite](sqlite.md#supported-sqlite)), and PostgreSQL binds the names as text.
- A member below a type that codes itself as JSON is E2070, since only its decoder can judge the stored document. Such a type is a `core.CustomJSON`: `MarshalJSON` or `UnmarshalJSON`, or encoding/json/v2's `MarshalJSONTo` or `UnmarshalJSONFrom`, on the value or its pointer.

Below any other declared Go type, `ParsePatch` holds the member to it, for SQL and `ApplyValidatedPatch` alike:

- A struct member by its exact JSON name.
- A map key as encoding/json writes it (`/sizes/07` for `map[int]T` is refused; name it `/sizes/7`).
- An added or replacing value that decodes as the member, its tag options applied.
- A `remove` only of a struct member the type leaves out at its zero value (`omitempty` or `omitzero`). SQL deletes the member, which the type would write again, so `remove /dims/w` of a plain `W int` is refused, as a merge patch's `{"dims":{"w":null}}` is; replace it with `0`.
- A `remove` of a fixed-size array's element is refused too, which changes how many elements it holds.

Each is E2077, and each remove a finding under `WithPatchFindings`.

### Removing the last map entry

A `remove` of an entry of a map or a list the type leaves out when it is empty (`omitempty`) works whatever the row holds:

- Where it leaves the map or the list empty, the same statement drops the member, which the type writes nothing for, so `remove /profile/labels/a` of the last label stores the profile without `labels`, not `"labels":{}`.
- The drop comes after the patch's last operation on the field, so a later `add` to the map keeps it, and removing the last two keys in one patch drops it.
- `ComposedPatch.Apply`, the rows a `Judge` is shown and `ApplyValidatedPatch` drop it alike.
- SQL writes no element of an array, so a list's element is removed by `ApplyValidatedPatch` alone.

### What add and replace store

An `add` or a `replace` writes its member whole, as a whole write of the field writes it ([typed document behavior](../guides/typed-documents.md)), so the row stores what a replace of the document it leaves would:

- A part of an object is filled with its members' `patch` defaults or zero values (`add /profile/home {"city":"Oslo"}` stores `{"city":"Oslo","zip":""}`), and refused where it leaves out a member `required:"patch"` ([document member rules](struct-tags.md#document-member-rules)).
- A null the member holds none of is its `patch` default or its zero value (`replace /profile/name null` stores `""`).
- A typed number takes its type's one spelling (`replace /profile/ratio 1.50` stores `1.5` for a `float64`, where PostgreSQL's jsonb would keep `1.50` and CockroachDB's `1E+2` for `1e2`).
- A member or a map key within the value named otherwise than its type writes it takes the name its type writes, as a whole write's decode reads it (`add /profile/home {"City":"Oslo"}` stores `{"city":"Oslo","zip":""}`).
- The path itself names a stored member exactly, so `replace /profile/home/City` is refused.
- Below an interface, a `json.RawMessage` or a type that codes itself the value is stored as sent.

An `add` or a `replace` whose document the type writes by no value is E2077, and a finding under `WithPatchFindings`:

- An empty value of a member the type leaves out when it is empty (`add /profile/limit 0` for `omitempty`; remove the member instead).
- An `add` to a fixed-size array, which changes how many elements it holds.

## How values bind

Values bind through the dialect's `MarshalValue(value, core.TypeInfo)` (`filtersql.Dialect`):

- Documents as JSON text.
- On PostgreSQL:
  - A scalar as its canonical text (`corevalue.CanonicalText`; a float as the shortest text that reads back as the same float64, NaN and the infinities as `float8` spells them).
  - An array as one array literal of its elements' texts, written as PostgreSQL writes an array (`{a,"b c"}`).
  - The column's own type reads each, so pgx sends each in every query mode and the column stores what its input reads, whatever type it has (a date a text column holds as `2026-01-02`).
- A [byte column's](value-types.md#bytes) value as its bytes, or for a PostgreSQL column of text or JSON as the text that column holds.
- On SQLite an array as JSON text and a timestamp as its canonical text ([timestamps](value-types.md#timestamps)).
- A `driver.Valuer` read as the value it writes and one that writes nil as NULL (`corevalue.StoredScalar`).
- A document's that writes bytes binds them as a string for a column the dialect's catalog declares one of text, since pgx writes bytes to a parameter it does not know as text in `bytea`'s hex.

An integer above int64, which no provider stores ([integer storage](providers.md#integer-storage)), is E2077 naming the path before any statement runs. A hand-built `PathSchema` naming no Go type binds an array typed by its elements.

SQLite's `MarshalValue` is `corevalue.StorageValue`, the form [composed updates](#composed-updates) read and write, with a document or an array in [the one text of its value](sqlite.md#stored-documents-and-arrays), which the in-place writes above store through `parse_canonical`.

## Declared column types

`quarry.ColumnType` / `core.WithColumnTypes` carries the physical storage profile into patch paths and binding.

- A declared JSON string, byte slice or scalar slice binds its Go JSON encoding; native SQL arrays keep their array representation.
- Declared JSON, by `ColumnType` or by a storage tag written out on the field (`storage:"jsonb"`, `"json"` or `"text"`), uses this encoding, and a native array its elements, even when the Go value implements `driver.Valuer`.
- Any other column of such a type takes the value it writes of the whole list, map or struct the patch's operations make ([types that write themselves](struct-tags.md#types-that-write-themselves)), and elements or members the type refuses are E2077.
- The database cannot reach inside the text such a column holds, so a merge patch's object for it, an operation below it and an append to its stored list are E2077 unless an earlier operation of the patch writes it whole.

A path that is neither a relation nor has a `SQLColumn` fails with `patch.ErrSQLColumnMissing`, a plain error: the schema is the server's, and the request's path text is never used as an identifier.

## Relation operations and the UPDATE

Relation paths go to `ComposedPatch.RelationOps()`. `patchsql.RenderRelationOp(op, dialect, ownerPKs, opts)` renders their junction statements for the caller's transaction:

- It fails closed on a tenant-scoped junction without `RelationOptions.TenantValue` (or explicit `Unscoped`).
- The owners and the values each bind as one array parameter — `col = ANY($n)` / `col <> ALL($n)` on PostgreSQL, `col IN (SELECT value FROM json_each(?n))` on SQLite — so a statement's parameter count does not depend on how many there are ([pair tables](../guides/pair-tables.md#update-membership)).
- Without a target table, the insert reads the owners and the values as the rows the dialect renders for them.
- `RelationOptions.OwnerRows` names the owners by a query instead of `ownerPKs`, and giving both is an error ([pair tables](../guides/pair-tables.md#update-membership)).
- It refuses an operation it cannot render: an `add` or `remove` with no values, a null key, or keys of two types.

`patchsql.Result.Assignments` exposes each folded `ColumnAssignment{Column, Expression}` before rendering the comma-separated `SetClause`. Both forms share `Args` and placeholder numbering. `quarryplan.UpdateBatch` composes these expressions for distinct per-key column patches; its [transaction and exact-preimage contract](../operations/concurrency.md#varied-native-update-batches) applies to every chunk. A row patch with a document-member precondition the stored row decides is E2070 there: update that row with `quarryplan.Update`, whose `Conflict` reports the operation it fails.

`patchsql.RenderRows(rows, table, dialect, opts...)` renders the updates of several rows together. The rows whose patches assign the same columns in the same way share one `RowsStatement`, which reads each row's key and values from a `FROM` item (`From`) and binds at most `RowsTable.MaxParameters`. The statement starts with `With`, the clause that holds the rows on SQLite, and `Args` are its first parameters. A row it returns in no statement, one no other shares a form with or one the database cannot write so, is the caller's to write with its own `patchsql.Render`. A row's [relation operations](#relation-operations-and-the-update) are in no statement either, and a patch with a document-member precondition is an error.

A SET clause is not a complete UPDATE. `quarryplan.Update` builds the complete statement ([Update rows](../guides/updates.md)); without a resource, add a trusted table/column projection, scoped WHERE, and correctly offset placeholders, and reject or deliberately handle an empty patch before executing SQL. The [example server](../../examples/server/server.go) runs every update through `Resource.Update`. With `WithChangePredicate()`, `ChangePredicate` ANDed into that WHERE writes only the rows the patch changes; it uses the SET clause's placeholders, so the WHERE's own still start after `ParamCount`.

## Composed updates

An update is composed once for every store. `patchsql.Render` writes it as SQL, and a store that is not a SQL database applies it.

`patch.ComposePatch(parsed, opts...)` decides what the update writes:

- Each column's operations folded as [above](#what-each-operation-compiles-to).
- Columns in the order the patch first touches them.
- The server's stamped and counted columns dropped from the patch.
- The stamp and counters.
- The [document-member preconditions](#document-members) the stored row decides.
- The relation operations.

It refuses what no store writes, so a patch is refused with one error whatever applies it. What one database alone cannot write, test or compare, `patchsql.Render` refuses for its dialect.

Each step takes its own options ([configuration](../guides/patches.md#configuration)).

### Applying to a stored row

`ComposedPatch.Apply(row)` applies the update to one row's stored values:

```go
update, err := patch.ComposePatch(parsed, patch.WithAutoTimestamp("updated_at"), patch.WithIncrement("version"))
if err != nil {
	return err // the patch is one no store writes
}
write, err := update.Apply(func(column string) (any, bool) {
	v, ok := stored[column]
	return v, ok
})
if err != nil {
	return err // a member precondition's E2077, as Update reports it
}
if skipUnchanged && !write.Changed {
	return nil // neither written, stamped nor counted
}
for i, column := range update.Columns() {
	stored[column] = write.Values[i]
}
```

A row's values are in the form a row stores them, `corevalue.StorageValue`'s:

- NULL for nil, a nil pointer or a nil array.
- A date and a timestamp as their canonical text.
- A document, a geo shape or an array as its JSON text.
- Anything else as its `driver.Value`.

A SQLite column holds the same, a document or an array [respelled in the one text of its value](sqlite.md#stored-documents-and-arrays); a store that compares documents as text, for a unique index say, keeps `quarrysql.Canonical(value, "document")` too.

### What Apply writes per column

`Columns` names the columns the SET clause assigns, in its order, and `RowWrite.Values` what each becomes, as the database writes it:

| Column | Written |
|---|---|
| A value, or a clear | The value in that form for the type its path declares; NULL, or the path's empty value for a slice or map field |
| A merge patch | RFC 7396 over the stored document, a NULL or non-object one as `{}` |
| `array_append`, or an add at the array's end, with no earlier whole write | The elements after the stored array's, a NULL one as `[]` |
| Members of a document | Each add, replace and remove over the stored document, in patch order |
| The stamp | Its instant's canonical text (`corevalue.FormatTimestamp`) |
| A counter | One more than it holds; NULL stays NULL |

A patch that assigns no column of its own writes nothing, stamp and counters included. A row whose memberships such a patch's relation operations move is written all the same ([membership writes](../guides/updates.md#membership-writes)). `ComposedPatch.Touch()` is that write, the patch's stamps and counters alone, which `Columns` and `Apply` give as they give a column write's, so a store that is not a SQL database stamps and counts it by the same rule.

A row that fails a precondition writes nothing, and `Apply` returns the first failing operation's `Precondition.Err`, the E2077 `Update` returns.

### What Apply refuses

`Apply` also refuses what it cannot write as a database does:

- A stamp of a SQL expression (`WithAutoTimestampSQL`), which only a database evaluates.
- A counter at `math.MaxInt64`, which PostgreSQL refuses as out of range and SQLite turns into a REAL the row then cannot scan, so the update fails on both.
- A stored document or array that is not JSON text, which both databases refuse too, or a counter that is not an integer.

### How changed rows are detected

`RowWrite.Changed` is `WithChangePredicate`'s verdict over the patch's columns, the stamp and counters left out, compared as each engine's SQL compares them ([skipping unchanged rows](../guides/updates.md#skipping-unchanged-rows)), but for a document number's scale and the sign of a float array's zero, which only PostgreSQL's and CockroachDB's columns keep:

| Column | `Apply` compares |
|---|---|
| Text, enum labels | Byte for byte |
| Integer, decimal | By value |
| Float | By value, `-0` apart from `0`; SQLite's REAL stores `-0.0` as `0.0`, so a SQLite row holds no `-0` |
| Timestamp | By instant |
| Date, time, interval, inet, cidr, macaddr, UUID | By canonical text |
| Bytes | Byte for byte |
| Document | As `jsonb`'s equality compares it: key order and spacing aside, a number by its value (`1.0` is `1`, `1e2` is `100`, `-0` is `0`). A stored document that is not JSON text is an error, as on both databases |
| Native array | Element by element, in order, each by its type's value, `-0` as `0` in a float array and an interval keeping its units. PostgreSQL's and CockroachDB's updates write `-0` over `0`, since a read returns the sign. A stored array that is not JSON text is an error |
| A scalar that holds no value of its column's type, which only SQLite stores | As stored, as SQLite compares it: it counts as changed |

A document's number compares exactly and at a cost linear in its literal, however many digits its value takes (`1e100000` costs what its seven characters do). PostgreSQL's and CockroachDB's updates write `1.0` over `1`, since a read returns the scale.

A document and an array compare through one implementation, `internal/canonical`, which SQLite's `parse_canonical` runs, so `Apply` and SQLite reach one verdict on any stored text. PostgreSQL compares a document as `jsonb` text whatever its column's type, and every other type by the one output text it has per value.

### Agreement with the databases

A test in each provider's corpus (`ComposedPatch_ApplyAgreesWithTheDatabase`) runs every patch the corpus's other patch cases use, and more, on SQLite and PostgreSQL and through `Apply` over the row's stored values. Among them are values another writer stored in other forms:

- A decimal's scale in a TEXT column.
- A UUID in upper case or braces.
- A timestamp's offset.
- The value types' other spellings.
- An interval in hours.
- A document's key order, spacing and number forms in a `jsonb`, `json` and `text` column.
- Document numbers of more than a thousand digits in other exponents, notations and scales.
- An array's spacing and its elements' forms for every element type.
- A slice of decimals.

What the test holds:

- The rows match in `filtermem.ColumnValue`'s terms.
- The verdicts match on every case but a document's number written at another scale alone and an array's float zero written with the other sign, which PostgreSQL's and CockroachDB's updates write.
- The refusals match code, message, path and index.

It also runs:

- A `text` column's document that is not JSON, which every engine and `Apply` refuse.
- A document number outside `numeric`'s range, which SQLite and `Apply` compare and PostgreSQL refuses.
- On SQLite the scalars that hold no value of their type, which SQLite and `Apply` count as changed.
