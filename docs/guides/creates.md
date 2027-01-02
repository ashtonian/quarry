# Create rows

How a resource creates rows: reading the body, where the key comes from, how the row is composed, what is refused before any statement, resolving conflicts (`OnConflict`), and the statements a create runs.

A resource's writes are declared once ([rules for writes](write-rules.md)), and each write is held to the scope a list in the same scope reads: the tenant, live rows and the policy.

A create serves `POST {collection}` in two calls: a parser validates the body into `*quarry.CreateRequest`s, and `Create` composes and inserts them under the server's scope. The create route `exchange.Routes` builds is these two calls, answered 201 with `{"created": [...]}` and, for one row, its `Location` and `ETag` (an empty array creates nothing and sends no statement: 200 with `{"created": []}`); a handler of the application's own makes them so:

```go
rows, err := devices.Table().ParseCreateRequest(r.Header.Get("Content-Type"), r.Body)
if err != nil {
	s.answer(w, r, err) // exchange.Problem: E2076, E2086, E2090, E2091, E2096, E2136, E2137, or a member's own code
	return
}
res, err := devices.Create(ctx, rows, quarry.Scope{Tenant: tenantID, Policy: policy})
if err != nil {
	/* a *quarryerr.Error (E2096, E2097, E2085) and ErrConflict (E2093, a key or unique value the
	   table holds) are the request's: exchange.Problem answers them; ErrTenantRequired, ErrTenantUnbound, ErrTenantInvalid,
	   ErrWriteScope and ErrForeign are the server's. Nothing was kept, unless ErrCommitUnknown */
}
// res.Created: the rows as stored, in the request's order. res.RelationRows: the pairs written.
```

A list body travels to the collection's `/query` ([the same request as a POST body](../reference/http-requests.md#the-same-request-as-a-post-body)), so `POST {collection}` is the create's alone.

## Reading a create body

- `ParseCreate(body)` validates one JSON object as a create of one row. Each member is named by its JSON name, written whole and held to what a replace of its field takes: type, `enum`, bounds, document schema, document depth (`MaxDocumentDepth`, E2074) and the patch policy (`WithPatchConstraints`, [validation](patch-validation.md)). A `null` member writes NULL to a nullable field, whatever its `patch_ops`: a create clears nothing stored, so it needs no `remove`.
- A typed document is stored as its type writes it, as a replace stores it ([typed document behavior](typed-documents.md)): decoded into its Go type and encoded again. So a member the body leaves out takes its zero value, and a create of `{"profile":{}}` stores the full document a replace of it stores.
  - A member sent as `null` is stored as the type writes null for it where it holds one: null for a pointer, map, slice, `any` or `json.RawMessage`.
  - A member whose type holds no null, such as a `string` or a struct, sent as `null` has no value: it is stored as one the body leaves out, at its zero value.
  - A map entry, or a list element within the document, sent as such a `null` is stored as its element's zero value, a struct's with each member at its own (`{"labels":{"k":null}}` stores `"k":""`).
  - An untyped document (`map[string]any`, `any`, `json.RawMessage`) is stored as sent, its nulls kept.
  - A struct, map or list type that writes itself (`driver.Valuer`) is stored as its `Value` writes the value decoded ([types that write themselves](../reference/struct-tags.md#types-that-write-themselves)).
  - A create's body is no merge patch: a `null` in it deletes nothing.
  - Every path that creates a row stores the same: `ParseCreate`, `ParseCreateBatch`, `ServerCreate`, `ServerCreateMap`, an upsert's insert and a column `Default`.
- A document member's tags apply as a create's ([document member rules](../reference/struct-tags.md#document-member-rules)):
  - A member the body leaves out, or sends as such a `null`, takes its `default` where `default_on` lists `create`, at any depth, and one `required` on `create` is E2077 naming it.
  - A struct held by value that the body leaves out is filled by its members' defaults, and so is each element of a fixed-size array of structs.
  - Each member is held to its constraint tags (`enum`, bounds, element counts), E2077 at the member's path.
  - `ServerCreate` writes a Go value, which takes no default.
- A create body's refusals:
  - A member the client does not write on a create is E2091 naming it. Those are a `server` or read-only field, the tenant, soft-delete or a lifecycle column, a computed column, the key under `GeneratedKeys` or `DatabaseKeys`, or a field whose `patch_ops` allow no `replace` (an append-only array's), which a body would write whole.
  - A member no field has is E2076, as in a patch.
  - A body that leaves out a member required on create (its `required` tag lists `create`, [required fields](write-rules.md#required-fields)), or a key column under `ClientKeys`, is E2090, as is one naming part of the key under `ClientOrGeneratedKeys`.
  - A key value under `ClientKeys` or `ClientOrGeneratedKeys` whose text (`KeyTexts`) is empty, `.` or `..` is E2077 on its member. URL parsing drops such a segment from a path, so no [item route](../reference/http-requests.md#one-rows-url) would reach the row, and `client.ItemPath` and the TypeScript SDK refuse the value alike. The server's own create (`ServerCreate`, `ServerCreateMap`) may name any key.
  - The refusals come in that order: E2091 for the first such member, then every member's value, then E2090, then the key's text.
- The body names each member of its schema once, so `MaxOperations` does not bound it.
- The schema document's `create` lists the members it writes, each `required` one, and the members it refuses (`refused`), and each typed document's `members` with what a create does with each left out ([schema discovery](schema-discovery.md)).
- The member of a `Writable` many-to-many names the row's related keys, as a replace of the set names them (`{"tags": ["red", "blue"]}`, [change membership](related-rows.md#change-membership)).
- `ParseCreateBatch(body)` validates a JSON array of objects, each element as `ParseCreate` validates one, an element's error carrying its index. An array of more elements than the resource's `MaxRows` is E2096, refused at the element past the bound, before the rest is read; E2096 also matches `quarry.ErrTooManyRows`.
- `ParseCreateRequest(contentType, body)` reads an HTTP body of `application/json`: an object is a create of one row and an array a batch. The body is read no further than `PatchBodyLimit` (413 E2136); another media type is 415 E2123 ([body media types](../reference/http-requests.md#body-media-types)), and a read that fails is a `*quarryerr.BodyReadError`.
- The server makes a create of its own with one of three calls:
  - `ServerCreate(row)`: every field a create body or the server writes taken from `row` as it is, none left to a default.
  - `ServerCreateMap(values)`: a body's members by their JSON names, the `server` fields among them, a member left out taking its default on create, and one required on create refused (E2090).
  - `ServerCreateStruct(members)`: the same of a struct of the application's own, each member by its JSON name. One its `omitzero` or `omitempty` leaves out is absent, and a null is a body's null ([a create from a struct](#a-create-from-a-struct)).
  - Each value is refused as a body's would be.
  - A field whose `patch_ops` allow no `replace` is written by neither: `ServerCreate` leaves it to its default, and `ServerCreateMap` and `ServerCreateStruct` refuse it (E2091).
- `CreateRequest.Members()` is the members a request's create writes, by their JSON names, as one JSON object, each as the row's JSON holds it:
  - A typed document decoded into its Go type with its members' `create` defaults filled and encoded again.
  - Any other column's value as the create stores it (normalized from any spelling `ParseCreate` reads, a quoted number a JSON string).
  - A relation's keys as given.
  - A member the request leaves out is left out, and takes its default at the create.
- A server that validates a body and runs its hooks on a type of its own decodes `Members` of `ParseCreate`'s request, or of each of `ParseCreateBatch`'s, into that type instead of the body, then writes the type's members with `ServerCreateMap`. `ParseCreate` has refused what the create refuses, with the same code and path, and the row written is the one `ParseCreate`'s request writes ([document member rules](../reference/struct-tags.md#document-member-rules)).

### A create from a struct

`ServerCreate(row)` leaves nothing to a default, and a map names its members by string. A struct whose optional members may be absent does neither. It has the shape of a [Go client's create struct](generate-a-go-sdk.md), the required members as values and the rest `client.Nullable` tagged `omitzero`, with the `server` fields the application writes beside them:

```go
type NewProduct struct {
	ID       string                  `json:"id"`
	Name     string                  `json:"name"`
	Category client.Nullable[string] `json:"category,omitzero"`
	Stock    client.Nullable[int64]  `json:"stock,omitzero"`
}

req, err := products.Table().ServerCreateStruct(NewProduct{ID: id, Name: "Drill", Category: client.Null[string]()})
// category is null, and stock, absent, takes its default.
res, err := products.Create(ctx, []*quarry.CreateRequest{req}, scope)
```

- The struct is read as `encoding/json` writes it, so its members are spelled as a create body spells them: a field a body takes as a quoted number takes a string or a `client.Quoted`.
- What `ServerCreateMap` refuses is refused with the same code and path. A value that is no struct, or a member that does not encode, text that is not UTF-8 included, is an error with no code: the server's mistake, not a client's.

For a `json.RawMessage` field declared with `ColumnType` as `core.SQLJSON` or `core.SQLJSONB`, `ServerCreateMap` distinguishes a nil member (SQL NULL) from a present `json.RawMessage("null")` (the JSON document null). An omitted member takes its declared default. A JSON null satisfies a database NOT NULL constraint.

The body parsers take `PatchOption`s, as `ParseMergePatch` does: a policy (`WithPatchConstraints`) and the request's validators (`WithPatchValidators`), each member of the body one operation ([policy](policies.md#patch-policies)). A request is its resource's: a create of another resource's request, over the same table or not, is `quarry.ErrForeign`.

## A key the client names or the server makes

`quarry.ClientOrGeneratedKeys()` lets a create body name its row's key or leave it to the server ([keys of created rows](write-rules.md#keys-of-created-rows)), for an API whose clients may keep an id of their own (an import, an idempotent retry) and otherwise get a generated one. The schema document's `key_source` is `client_or_generated`, and its `create` section lists the key's members without `required`.

- A body that names every key column but the tenant column writes that key, held as under `ClientKeys`:
  - A text no item route carries is E2077.
  - Two rows of one batch naming it are E2097.
  - A stored row holding it fails the create with `ErrConflict`, the key's `*quarryerr.ConstraintError` (`Key` true).
- A body that names none takes `KeyGenerator.NewKey(ctx)`'s key, called once for each such row in the batch's order, with the create's context (`quarry.WriteTime` included). A key the generator gives that another row of the batch holds is the server's error, not the request's; one a stored row holds is `ErrConflict`, as under `GeneratedKeys`.
- A body that names part of a key of several columns is E2090 naming the first it leaves out.
- One batch may mix rows of both.
- `ServerCreate(row)` takes the key `row` holds, and leaves it to the generator when each key field holds its type's zero value; `ServerCreateMap(values)` takes the key its values name, or the generator's when they name none.
- `OnConflict` on a target that holds the key resolves a row that names its key against the row holding it, so a client that lost a create's answer may send it again and read back what the first attempt wrote.
  - The target is `quarry.KeyConflict`, or, on a tenant-scoped resource whose key does not hold the tenant column, a `Unique` over the tenant column and the key, since `KeyConflict` there is E2103 ([resolving conflicts](#resolving-conflicts)).
  - A row whose key the generator made conflicts with no row on such a target: a stored row holding that key fails the create as a plain create's conflict does, the key's `*quarryerr.ConstraintError`.

```go
notes, err := quarry.MustDefine[Note]("notes", quarry.ClientOrGeneratedKeys()).
	Bind(provider, quarry.WithKeyGenerator(quarrybind.UUIDv7(rand.Reader)))
rows, err := notes.Table().ParseCreateBatch([]byte(`[{"id":"n-imported","text":"kept"},{"text":"new"}]`))
res, err := notes.Create(ctx, rows, scope, quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting()))
// res.Created: n-imported under its own key, the new row under a UUIDv7;
// sent again, n-imported is in res.Existing as the first create wrote it.
```

## How a row is composed

`Create(ctx, rows, scope, opts...)` composes every row before any statement runs:

1. The members its request names.
2. Each member it leaves out that has a default on create (`DefaultOn`, both a create and a replace without it): `Default`'s value, or a `GeneratedDefault` column's `DefaultFunc` (`WithDefaultFunc`), called with `ctx` carrying the create's instant (`quarry.WriteTime`, [defaults](write-rules.md#defaults)).
   - It is written whole as a member is, so a default given as a map is stored as the document's type writes it, as a replace that resets the column stores it.
   - A `DefaultFunc` error fails the create, naming the row (`quarry: devices: create row 3: …`).
3. The key:
   - Under `ClientKeys`, the request's.
   - Under `GeneratedKeys`, `KeyGenerator.NewKey(ctx)`'s (the generator `WithKeyGenerator` gave `Bind`, `ctx` carrying the same instant).
   - Under `ClientOrGeneratedKeys`, the request's, or the generator's for a request that names none ([a key the client names or the server makes](#a-key-the-client-names-or-the-server-makes)).
   - Under `DatabaseKeys`, the database's, read back with the row.
   - A generator that gives two rows one key, or a row the key another row names, is a server error, not the request's.
4. The tenant, from `Scope.Tenant`. A tenant-scoped resource needs one (`ErrTenantRequired`) that its tenant column can hold (`ErrTenantInvalid`); a global resource's row takes none, and a resource that declares neither refuses one (`ErrTenantUnbound`, [tenancy](tenancy.md)).
5. The `CreatedAt` and `UpdatedAt` columns, at the resource clock's time read once for the create, the instant steps 2 and 3 read, or a call's `Stamp` or `StampSQL` of `UpdatedAt`'s column.
6. NULL for every other column, the soft-delete column included. A database `DEFAULT` applies only through `DatabaseDefault`, whose column the create never sends and reads back, so every provider stores the same row.

A create writes its tenant's live rows, so `Scope.Governance` or `Scope.IncludeDeleted` is `quarry.ErrWriteScope`.

## Refused before any statement

A batch is refused whole, before anything is written:

- More rows than `MaxRows` (`WriteLimits`, or the call's `WithLimits`) is E2096, which matches `ErrTooManyRows`. A server that gathers rows parsed apart is held to it here.
- Relation members that name more junction rows than `MaxPairs`, counted over every row and relation, are E2098, which matches `ErrTooManyRows`: `index` is the row whose members pass it, `details.field` the relation among them that does, `details.count` the pairs the batch names and `details.limit` the bound ([write limits](write-rules.md#write-limits)).
- Two rows with one key, or with the values of one declared `Unique`, are E2097. Its `Index` is the later row, `details.rows` names both, and a unique value's adds `details.constraint`. Two NULLs are one value only where the [constraint holds them equal](write-rules.md#nulls-in-a-unique-constraint). Two spellings of one value, `abc` and `ABC` under a [case-insensitive column](keys.md#how-keys-compare), are the database's to refuse: `ErrConflict`, or E2097 where the create [resolves conflicts](#resolving-conflicts) on it.

A key or a unique value the table already holds is a `*quarryerr.ConstraintError` matching `quarry.ErrConflict`, under the `*quarryerr.StatementError` of the `insert` stage; its `Index` is the batch row and its `Members` the members that gave the held values ([what a conflict returns](write-rules.md#what-a-conflict-returns)).

## A member without a value

A create stores NULL in the column of a member its body leaves out, unless the resource declares a value for it ([how a row is composed](#how-a-row-is-composed)). The insert names the column, so a `DEFAULT` the database declares fills it only under `DatabaseDefault`.

Where the column takes no NULL, the database refuses the row; so it does a body or a patch that sets such a member to `null`, and a replace that resets one. Every provider reports the refusal alike:

- The write fails with a `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintNotNull`, under the `*quarryerr.StatementError` of the `insert` or `owner` stage. `Columns` holds the column the database reports, `Index` the batch row where the provider can tell, and nothing of the write is kept.
- `Members` holds the JSON name of the member a body of the write gives that column's value by: a member a create's body may carry, or one the patch or the replace body wrote. `exchange.Coded` answers it E2124 (`quarryerr.CodeNotNullViolated`), 422, naming the member in `details.field`, `details.members` and `path`.
- `Members` is empty for a column no body of the write fills: a `server` field, the tenant, a lifecycle column, a generated key, or a column an update did not write. That is the server's to fill, so it is not coded, and the error stays the application's to report. So does a column of another table the statement writes, such as a trigger's, on PostgreSQL and SQLite, which name the table; CockroachDB names the column alone ([providers](../reference/providers.md#capabilities)).

To refuse the body before any statement runs, declare the member `required:"create"` ([required fields](write-rules.md#required-fields), E2090), or declare the value it takes when a body leaves it out ([defaults](write-rules.md#defaults)).

## A value its column cannot hold

PostgreSQL and CockroachDB refuse a string longer than its column's length (`varchar(n)`) and a number outside its column's range (`int4`, `numeric(p,s)`, `real`), and quarry refuses on them a time their column would round out of range. SQLite holds a column to none of these, and stores the value. This is of values written: [comparing with such a number](../reference/providers.md#a-number-past-a-narrower-column) is no error.

- The write fails with a `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintRange`, under the `*quarryerr.StatementError` of the stage that wrote the value, and nothing of the write is kept. A value the database would store as another, which no answer could carry, is refused before any statement, so no `StatementError` is above it:
  - A timestamp its column would round past the year 9999, on PostgreSQL and CockroachDB: `9999-12-31T23:59:59.9999995Z` in a `TIMESTAMPTZ`, `…59.9995Z` in a `TIMESTAMPTZ(3)`.
  - A time of day its column would round to `24:00:00`, on both: `23:59:59.5` in a `TIME(0)`.
  - A number past a `REAL` on CockroachDB, which would store an infinity or zero ([CockroachDB's differences](../reference/cockroachdb.md#differences-from-postgresql)).
- The databases report neither the column nor the row. quarry finds them by holding each value the statement wrote to what the catalog declares of its column: `Columns` holds the column, `Members` the JSON name of the member whose value it is, a relation's for a key its pair table cannot hold, and `Index` the row of the create or the batch update.
- `exchange.Coded` answers it E2138 (`quarryerr.CodeValueOutOfRange`), 422, naming the member in `details.field`, `details.members` and `path`. The database's message is the error's cause and no part of the answer.
- Where every value fits its own column, a value derived from them does not, such as a generated column's. `Members` then holds every member the body gave, the answer has no `path`, and `details.members` lists them.
- `Members` is empty for a value the server filled: a default, a `server` field, a stamp, or a version or counter past its column's range. That is the server's failure, so it is not coded.

### A value past a size limit

PostgreSQL also limits the size of an index entry, a row and a text search vector, whatever length the column declares: a B-tree index takes values of about 2,700 bytes after compression, and the index of a [`SearchLanguage` search](../reference/postgresql.md#search) a text of about 110,000 distinct words. It refuses a write past one with SQLSTATE `54000`, which is the same `ConstraintRange` error and E2138.

- `Members` holds the member whose value is long enough to pass a limit alone, and `Columns` and `Index` its column and row. Where several are, `Members` holds each.
- Where none is, as when an update's text passes the limit together with a stored one, `Members` holds every member that gave text, an array or a document.
- `54000` for anything but a value's size, such as transaction IDs running out, is the server's failure: a `*quarryerr.StatementError` alone.

CockroachDB has no such limit. Its `54000` is a limit its operator sets (`transaction_rows_written_err`, `sql.guardrails.max_row_size_err`), and stays a `*quarryerr.StatementError`.

### Refuse it before the write

To refuse the string before any statement runs, declare the length on the field (`maxlen:"100"`). The [catalog check](../operations/catalog-check.md#lengths-above-the-columns) holds it to the column's.

## Statements and transaction

A create runs in one transaction, or under a savepoint of the transaction the resource runs in (`Resource.In`), which a failed create leaves usable. An error means nothing it wrote is kept, unless `errors.Is(err, quarry.ErrCommitUnknown)`: the `COMMIT`'s outcome is unknown and the create may have been applied, so read before retrying ([which commits](write-concurrency.md#transactions-run-again)).

1. **Rows.** One `INSERT … RETURNING` a chunk of at most `MaxParameters` parameters.
   - On PostgreSQL and CockroachDB one row is a `VALUES` list. Several bind one array per column, typed as the column and unnested in step, so one statement writes every row and binds as many parameters as the rows have columns. A plan built on PostgreSQL before `Provider.Check` has read the columns' types (`quarryplan.Create`) lists every row in the `VALUES`, each value a parameter.
   - On SQLite every value is a parameter, so a statement holds as many rows as the budget holds all their values: 99 rows of ten columns at the default 999, six statements for 500 rows.
   - Under `DatabaseKeys`, CockroachDB and SQLite insert one row a statement, 500 statements for 500 rows: their `RETURNING` promises no order that would tell which row took which key. PostgreSQL's does, so its chunks stay whole.
2. **Pairs.** One statement a `Writable` many-to-many whose rows name targets, binding every row's targets as one parameter. A target the scope may not relate is skipped, as a membership add skips it: another tenant's, a soft-deleted one, one the relation's `Scope.Related` policy refuses, or none at all. `CreateResult.RelationRows` counts the pairs written.
3. **Reread.** One statement that reads the rows again: under a policy (below), or for a resource whose computed columns (`ReadExpr`) may read the pairs the create wrote. `Created` holds the rows it read.

`CreateResult.Created` holds the rows as the database stored them, keys, defaults and stamps included, in the order of the requests.

## Policy

Under `Scope.Policy` a create makes only rows its scope then lists. Once the pairs are written, in the create's transaction, the rows are read back by key under the floor and the policy a list in the same scope reads. A row that read does not return is E2085, its `Index` the first such row, and nothing is kept, the rows the policy admits included.

The policy therefore judges each row as stored, whatever it reaches: a default or a column the database fills, a membership or a raw SQL predicate, and a relation predicate over the pairs the create just wrote. A policy that admits only rows tagged `red` refuses a create of an untagged row and admits one that names `red` among its tags:

```go
red := &filter.Lookup{Table: "item_tags", Project: "item_id", Where: filter.WhereEq("tag_id", "red")}
tagged := quarry.Scope{Tenant: "t1", Policy: filter.PolicyMember("id", red)}
_, err := items.Create(ctx, rows, tagged) // {"id":"c","tags":["blue"]}: E2085, index 0
_, err = items.Create(ctx, rows, tagged)  // {"id":"c","tags":["red","blue"]}: created, 2 pairs
```

The read-back is one statement, the keys bound as one parameter as a get's are. A create under no policy reads nothing back for it.

## Resolving conflicts

`quarry.OnConflict(target, resolution)` makes a create resolve a row that conflicts on `target` rather than fail: an upsert.

- `target` names a declared `Unique` or `LiveUnique` ([unique constraints](write-rules.md#unique-constraints)), or is `quarry.KeyConflict` (`"$key"`) for the key; a `LiveUnique` target conflicts with live rows alone.
- A row conflicts when a row of the table holds its values of the target's columns, as the database compares them: under a case-insensitive column `abc` conflicts with a row holding `ABC` ([how keys compare](keys.md#how-keys-compare)). A row holding NULL in one of them conflicts with none, unless the [constraint holds NULLs equal](write-rules.md#nulls-in-a-unique-constraint).
- A conflict on any other constraint fails the create as it would without the option.

### Skip and merge resolutions

`resolution` is one of:

- `quarry.SkipExisting()` leaves the existing row as it stands and reports it in `CreateResult.Existing`.
- `quarry.MergeExisting(opts...)` writes each of the row's members into the existing row whole, as a replace writes it: a typed document as its type writes it, a type that writes itself as its `Value` writes it, an untyped document as sent, a relation's memberships as exactly the keys given.
  - A member the row does not name keeps its stored value.
  - A body upsert and a `ServerCreate` upsert of the same row store the same values.
  - To merge into a stored document, update the row with a merge patch (`ParseMergePatch`, [update rows](updates.md)).
  - The write runs under the update's rules: the patch schema (the server patch schema for `ServerCreate`), the request's patch options, `UpdatedAt`'s stamp and `SkipUnchanged`.
  - A member of the target, by which the database has matched the two rows, is not compared again. One the patch does not write, such as the key, stays as the row stores it, `ABC`; one it does is written as the row spells it, `abc`, unless `MergeMembers` leaves it out.
  - Another member the patch does not write that a response carries, such as a `quarry:"create"` field, is held to the stored value, as a replace holds one (E2092). Any other member, a computed column's or one a body may not name, is E2091.
  - Every row's merge is composed before any statement, so such a member refuses the create whether or not its row conflicts.
  - A row the merge changes is reported in `Updated` as the merge left it, and one it leaves unchanged in `Existing`.
  - `quarry.MergeMembers(names...)` limits the merge to those members, by their JSON names: a member it leaves out is the create's alone, neither written into the existing row nor compared with it. A name no field has is refused.
  - `quarry.Revive()` reaches soft-deleted rows too: a deleted existing row is restored (`Restore`), then merged into, and reported in `Updated`. Without it, a soft-deleted row conflicts as a row the scope does not reach does. A resource without a `DeletedColumn` refuses it, and so does a `LiveUnique` target, on which no deleted row conflicts (`ErrUnsupported`).

```go
res, err := devices.Create(ctx, rows, scope,
	quarry.OnConflict("devices_serial", quarry.MergeExisting(quarry.MergeMembers("name", "firmware"))))
// res.Created, res.Updated, res.Existing: the rows by outcome, each in the order of rows.
// *res.Indexes: each one's position among rows. A create without OnConflict leaves Indexes nil.
```

### Refused conflict targets

Refused before any statement, beside a plain create's refusals:

- A target the resource does not declare is `quarry.ErrConflictTarget` (422 E2067 naming `on_conflict` over HTTP).
- A target that includes a key column under `GeneratedKeys` or `DatabaseKeys`, or a `DatabaseDefault` column, is E2104.
  - Under `ClientOrGeneratedKeys`, a target that includes only part of a composite key is E2104 if it respects the tenant scope and any row leaves its key to the generator. A generated value could otherwise select another row for the merge.
  - When the target includes the entire key, only rows that supply their keys can resolve a conflict. A generated key that already exists fails as it would on a plain create.
- On a tenant-scoped resource, a target that does not hold the tenant column is E2103, since another tenant's row could hold the row's values: the constraint spans tenants. This refuses `KeyConflict` too where the key does not hold the tenant column. Each error names the constraint in `details.constraint`, the key's none.
- A target the database resolves no conflict on is E2131, naming `on_conflict` in `details.parameter`. The catalog check's read tells, so a provider opened with `SkipCatalogCheck` leaves these to the database, which fails the statement:
  - A `DEFERRABLE` PostgreSQL constraint over the target's columns, which `details.constraint` names. PostgreSQL refuses it even beside a constraint that is not deferrable.
  - A key [held unique](keys.md#a-key-the-schema-holds-unique) by a constraint over fewer columns: `PRIMARY KEY (id)` under a key of `tenant_id` and `id`.
  - An index that compares a column more finely than the column does, which `details.constraint` names: `UNIQUE (email COLLATE BINARY)` over a `NOCASE` column may hold both `abc` and `ABC`, and a row to create would conflict with the two.
- Two rows with one value of the target are E2097, as two of the key or of any declared `Unique` are. Two spellings of one value are too, `abc` and `ABC` under a case-insensitive column: the database tells them, before anything is inserted.

An index that compares a column more loosely than the column does, `UNIQUE (email COLLATE NOCASE)` over a `BINARY` one, resolves a conflict only on the value as stored. Under another spelling the insert conflicts with a row the read by the column does not find, and the create is `ErrConflict` (409 E2093). Declare the collation on the column instead.

### How an upsert runs

A create with `OnConflict` runs in one transaction, or under a savepoint of `Resource.In`'s, and a transaction that fails to serialize runs again from the start where the provider runs its own transactions again (CockroachDB):

1. **Keys.** For several rows on a target with a column that may hold two texts equal, the question which of the rows' values are, and in what order the column sorts them. A column that compares byte for byte, as the catalog says, is never asked about.
2. **Insert.** The rows, ordered by their values of the target, in the chunks a plain create sends, as `INSERT … ON CONFLICT (<target columns>) DO NOTHING RETURNING`. The rows it returns are created, with their pairs and the policy's read-back as a plain create's. Two creates of overlapping rows insert them in one order, however each spells the values, so one waits for the other rather than each for the other: inserted in opposite orders, PostgreSQL detects a deadlock (40P01).
3. **Read.** One read of the existing rows holding the skipped rows' values, under the floor an update in the same scope selects its targets by: the tenant, live rows (every row under `Revive`) and the policy. It locks them (`FOR UPDATE`), in key order.
   - A skipped row whose existing row it does not find, one deleted since or that the scope does not reach (soft-deleted, or hidden by the policy), is inserted once more.
   - A row that conflicts again is the `*quarryerr.ConstraintError` matching `ErrConflict` (409 E2093) a plain create's conflict would be, so the create tells nothing of a row its scope does not reach.
4. **Merge.** Under `MergeExisting`: the restore of the revived rows, then one update batch of every row's members, with `SkipUnchanged`. It replaces the pairs of every row that names a relation in the same batch, and reports a row in `Updated` when it wrote a column of it or moved a membership ([membership writes](updates.md#membership-writes)). A merge that carries a precondition, a member of a JSON document the stored row decides, runs as an update of its own row: which operation the row's document fails is that update's to report.

Concurrent creates of the same values each resolve rather than fail: one creates the row, the others merge into it or skip it, on every provider and at PostgreSQL's and CockroachDB's `READ COMMITTED`. A resource's `quarryplan.Create` refuses `OnConflict` (`ErrUnsupported`): which rows the merge writes depends on what the insert returned. Its stages are `keys` where the target asks it, a plain create's `insert`, the read under `quarry.OperationGet` (`page`) and the update batch's ([observe stages](../operations/observability.md)).

Over HTTP the create route takes the target and the resolution as `?on_conflict=<name|$key>&resolution=merge|skip` ([exchange routes](../reference/http-routes.md)): `merge` needs the resource to serve updates (`quarry.Operations`), and `Revive` and `MergeMembers` are the Go API's alone. The answer is `{"created": [...], "updated": [...], "existing": [...], "indexes": {"created": [...], "updated": [...], "existing": [...]}}`, 201 when every row was created and 200 otherwise, and for one row its `ETag`, with its `Location` only when the row was created.

## Building a create's statements

`quarryplan.Create(ctx, res.Table(), rows, scope, opts...)` composes the create as `Create` does and returns its `*quarryplan.CreatePlan` for an application that runs the statements itself, in one transaction:

1. `Inserts`, in order: each chunk's `INSERT … RETURNING` returns the resource's `Columns` of rows `First` to `First+Rows-1`.
2. `Relations(owners)`, where `owners` are the inserted rows' keys in the create's order, as the inserts returned them: a database-filled key is known only then. `HasRelations` reports whether there are any.
3. `Reread(owners)`, nil when there is nothing to read again. When `Admits` reports a policy, it selects the rows the floor and the policy pass, and the application must refuse the create (E2085) and roll back when it returns fewer rows than `owners`.

`Describe` lists the stages in that order. On CockroachDB `quarryplan.Create` refuses a resource no catalog read has found yet (`ErrCatalogUnchecked`, [the catalog check](../operations/catalog-check.md)).

## Observing a create

A create's stages run under `quarry.OperationCreate`: `insert` for each chunk, `relations` for each relation's pairs and `reread`, each with its `*quarryerr.StatementError` name ([observe stages](../operations/observability.md)). A resource no read has answered checks itself on its first create, as on its first list.
