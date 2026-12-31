# Replace rows

A replace serves `PUT` on an item: its body is the row whole, what a get answers for it, and the row becomes that body. A parser validates it into a `*quarry.ReplaceRequest`, and `Replace` writes it over the row of a key under the server's scope.

```go
put, err := devices.Table().ParseReplaceRequest(r.Header.Get("Content-Type"), r.Body)
if err != nil {
	s.answer(w, r, err) // exchange.Problem: E2076, E2086, E2090, E2091, E2136, E2137, or a member's own code
	return
}
res, err := devices.Replace(ctx, put, quarry.Key{id}, quarry.Scope{Tenant: tenantID})
if err != nil {
	/* E2092 (409), ErrNotFound (E2101, a key the scope reaches no row of) and ErrConflict (E2093, a
	   unique value another row holds) are the request's: exchange.Problem answers them. Nothing was
	   kept, unless ErrCommitUnknown */
}
// res.Changed: the row as stored, or res.Unchanged under SkipUnchanged when nothing changed.
```

## Reading a replace body

- `ParseReplace(body)` validates one JSON object, every member by its JSON name. Each member a patch may replace (`quarry:"patch"`, the memberships of `Writable` relations, unless `patch_ops` allow no `replace`) is held to what a patch of its field takes, as a `replace` operation of the whole member:
  - A document is replaced, not merged.
  - A relation's memberships become exactly the keys given, none for `null`, which a get answers for a relation field it does not fill.
- A member a response carries that the replace does not write may be left out or carry the stored value. Those are the key, the tenant, a lifecycle column, a `create`, `server`, computed or read-only field, and a `patch` field whose `patch_ops` allow no `replace` (an append-only array's), which only its patches write.
  - `Replace` compares it with the row under the row's lock, before anything is written: as its column compares values, so a timestamp at the same instant in another offset, a UUID in either case or a document with its members in another order is the stored value.
  - A key column's member may also carry the value the replace is addressed by. The database found the row by that spelling, `abc`, and the row keeps its key as stored, `ABC` ([how keys compare](keys.md#how-keys-compare)).
  - Another value is E2092, naming the member, and nothing is written.
  - A client can therefore read a row, change it and put it back without stripping members.
- A member the resource stores no column of, a field the service fills, is E2091, as in a create: there is no stored value to hold it to. So is a member no response carries whose `patch_ops` allow no `replace`. A member no field has is E2076, as in a patch.
- A `null` for a nullable field whose `patch_ops` allow no `remove` (`patch.PathSchema.RefusesClear`) would clear a value no patch may clear ([validation](patch-validation.md)), so `Replace` holds it to the stored row too, under the row's lock:
  - It passes where the stored value is NULL, so what a get answers goes back whole.
  - It is E2064 naming the member, with nothing written, where a value is stored.
  - `ServerReplace` holds a nil such field the same.
  - A `null` for a field that is not nullable is E2077 at parse, as on every other path.
- A document member's tags apply as a replace's ([document member rules](../reference/struct-tags.md#document-member-rules)): a member the document leaves out takes its `default` where `default_on` lists `replace`, and one `required` on `replace` is E2077 naming it; each member is held to its constraint tags. An upsert's update writes each member it names as a replace does, after its body was held to a create's rules.
- A writable member a response carries that the body leaves out is reset:
  - To its default on replace: `Default`, or a `GeneratedDefault` column's `DefaultFunc` called with the replace's context, which carries the instant its `UpdatedAt` stamp is taken from, `quarry.WriteTime`. A default `DefaultOn` scopes to create alone resets nothing.
  - Or to NULL, and a relation's memberships emptied.
  - A member required on replace left out is E2090 ([required fields](write-rules.md#required-fields)), and so is one that declares no default on replace and whose field holds no NULL or allows no `remove`: the replace could not reset it.
- Under a policy ([`WithPatchConstraints`](policies.md#a-replace-under-a-policy)) a left-out member the policy forbids keeps its stored value, a required one too, and each other reset is held to the policy as a patch's operation is.
- The schema document's `replace` states each of these rules, for a replace under no policy: its `fields` are the members it writes, each it requires marked `required`, each typed document's `members` with what a replace does with each left out, `held` the members it compares and `refused` those that are E2091. The body is not bounded by `MaxOperations`.
- A writable member no response carries, a `Writable` relation the row type has no field of or a patch column the resource does not read (`ReadColumns`), is not part of what the client read: leaving it out keeps it as stored, and naming it writes it.
- `ParseReplaceRequest(contentType, body)` reads an HTTP body of `application/json`, no further than `PatchBodyLimit` (413 E2136); another media type is 415 E2123 ([body media types](../reference/http-requests.md#body-media-types)), and a read that fails is a `*quarryerr.BodyReadError`.
- `ServerReplace(row)` is the server's replace: every field the server writes (`patch`, `create` and `server` fields, the memberships of `Writable` relations the row type has a field of) taken from `row` as it is, none left to a default, a nil relation field emptying its memberships. The key, the tenant, the lifecycle columns, read-only fields and fields whose `patch_ops` allow no `replace` are neither written nor compared, so `row` may be one the server read or built.
- `ServerReplaceMap(values, opts...)` is the server's replace of a body's members by their JSON names: those a replace body writes, and those only the server writes (`create` and `server` fields), each written whole as `ParseReplace` writes it. Of the members a replace body writes, it resets, holds and refuses what `ParseReplace` does:
  - A member `values` leave out is reset to its default on replace or NULL, a relation's memberships emptied (as for a nil slice).
  - One required on replace left out, or one the replace could not reset, is E2090.
  - A member it does not write that a response carries, the key, the tenant or a lifecycle column, is held to the stored row (E2092 at `Replace`).
  - One the resource stores no column of, or whose `patch_ops` allow no `replace`, is E2091.
  - One no field has is E2076.
  - A `create` or `server` field `values` leave out keeps its stored value, as a client's replace keeps it.
  - `opts` hold the members `values` leave out, as `ParseReplace`'s do. The members `values` name are the server's own writes, held to no policy.
- `ReplaceRequest.Members()` is the members the request names, by their JSON names, as one JSON object:
  - Each member the replace writes as `CreateRequest.Members` gives a create's, a typed document with its `replace` defaults filled and a relation's `null` as no keys.
  - Each member it holds to the stored row as the body gave it.
  - A member the body leaves out is left out, and the replace resets it, or keeps it where the policy forbids it.
- A server that validates a replace body and runs its hooks on a type of its own decodes `Members` of `ParseReplace`'s request into that type instead of the body, then replaces with `ServerReplaceMap` of the members `Members` names, as the type holds them ([document member rules](../reference/struct-tags.md#document-member-rules)).
  - `ParseReplace` has refused what the replace refuses.
  - Give `ServerReplaceMap` the `PatchOption`s `ParseReplace` was given. It then resets each member the body left out as `ParseReplace`'s request resets it, so the row written is the one `ParseReplace`'s request writes. Without them it resets the members the policy forbids.
  - `ServerReplace` would write a member the body left out at its zero value.

The parsers take `PatchOption`s, as `ParseMergePatch` does ([policy](policies.md#patch-policies)). A request is its resource's: a replace of another resource's request is `quarry.ErrForeign`.

## How a replace runs

`Replace(ctx, req, key, scope, opts...)` composes one patch that writes every member the request writes and every member it resets, and runs it as `Update` runs a patch by key:

- Under the floor a list in the scope reads (the tenant, live rows, `Scope.Policy`).
- In one transaction or under a savepoint of the one the resource runs in (`In`).
- With the lifecycle columns, the call's `UpdateOption`s and the resource's observer.

It needs no executor operation of its own.

- A key the scope reaches no row of, none, another tenant's or a soft-deleted one, is `quarry.ErrNotFound`: a replace never creates a row; creating is `Create`'s.
- A replace that names members it holds to the stored row reads the row first under its lock (the `current` stage), the sink compares them, and only then does the `owner` statement write, reaching that row alone. A row restored after `current` read none is not found, never written uncompared ([locked targets](updates.md#locked-targets)).
- Under `SkipUnchanged` a replace that writes the stored values reports the row `Unchanged` and leaves its `UpdatedAt` and version, so an ETag computed from the row does not move. One that writes the stored columns and moves a membership writes the row: `Changed`, stamped and counted ([membership writes](updates.md#membership-writes)).
- With `quarry.Judge` the members a replace holds are compared first, and the function then sees the row it would leave ([judging rows](updates.md#judging-rows)). The body's broken constraints are refused when it is parsed, as ever.
- Its stages run under `quarry.OperationReplace`.

A replace that holds only for the row as the client read it takes `quarry.ExpectVersion` or `quarry.Expect` ([expected values](write-concurrency.md#expected-values)). One that must read the row to decide runs in the application's own `Provider.Transact`, after a get with `ForUpdate`.

## Building a replace's statements

`quarryplan.Replace(ctx, res, req, key, scope, opts...)` composes the replace as `Replace` does, `ctx` passed to the `DefaultFunc`s of the members it resets, and returns the `*quarryplan.ReplacePlan[T]` it runs, for an application that runs the statements itself. A `quarryplan.ReplacePlan` is the `quarryplan.UpdatePlan` of the patch the replace composed ([building an update](updates.md)), with the comparison of the members its body names that it does not write:

1. `Current`, when the plan has it, reads the row as it stands and locks it. A plan that holds members (`Judges`) always has it, unless `Owner` writes no column (`Assigns`), when `Owner`'s locking `SELECT` reads the row instead.
2. `Judge(rows)` compares the held members with `Current`'s rows, before `Owner` runs, or, for a plan without `Current`, with `Owner`'s rows before the relation statements. It returns E2092, or E2064 for a null that would clear a value no patch may clear, and the application rolls back: nothing is written. A plan that holds nothing passes every row.
3. `Owner(locked)`, `locked` the key of the row `Current` returned (nil without `Current`), then `Relations`, `Touch` and `Reread` for the key of the row `Owner` returned, as an update's plan runs them ([locked targets](updates.md#locked-targets)). With `Current` and no row from it, `Owner(nil)` is nil: nothing is written.

No row from `Current` or `Owner` is `ErrNotFound`: a replace never creates a row. `Describe` lists the stages under `OperationReplace`. On CockroachDB `quarryplan.Replace` refuses a resource no catalog read has found yet (`ErrCatalogUnchecked`). Its other refusals are `Replace`'s, before anything is compiled.
