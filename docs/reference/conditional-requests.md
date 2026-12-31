# Conditional requests and preferences

How the routes `exchange.Routes` builds name a row's state with an entity-tag, hold a write to the state the client read (`If-Match`, `If-None-Match`; RFC 9110 §13), and apply a request's `Prefer` (RFC 7240). Read it to write a client that does not lose updates, or to choose a tagger for a server.

- **The routes themselves** are in [HTTP routes](http-routes.md).
- **Choosing and mounting a tagger** is in [serve over HTTP](../guides/serve-over-http.md#entity-tags), and concurrent writes without HTTP in [write concurrency](../guides/write-concurrency.md).

## Conditional requests

`exchange.WithTagger` names each row's state with an `exchange.Tagger`. Without one no route sends an `ETag`, and an `If-Match` naming a tag is 412 E2094.

- **Answers.** A get, and a one-row create, replace, patch or restore, send the row's tag as a strong `ETag` (`"…"`). A get whose `If-None-Match` names it, or is `*`, is 304 with no body.
  - **A get that answers related rows** (`_relations` or `_expanded`, from `include` or `expand`) sends a tag that names them too: the row's tag, `;related=`, and a digest of what the body carries of its relations, as in `"7;related=jH17UA_5TYULzha1vbQMdg"`. It is 304 only while the row and those related rows are unchanged, whichever tagger names the row.
  - Either tag holds a write: `If-Match` and `If-None-Match` on a write read the row's part and leave the digest out, so a change to a related row alone fails no write of the row. On a get they are compared with the whole tag that get sends.
  - A tagger's own tag may not end in `;related=` and 22 base64url characters. One that does is the tagger's error, answered as the next point says.
  - A row the tagger fails to name is a 500 E2130, and the tagger's error goes to the binding's reporter. A one-row write under a tagger runs in a transaction (`quarry.Provider.Transact`, or the application's under [`exchange.WithTransaction`](../guides/serve-over-http.md#a-row-of-your-own-with-each-write)), with or without a precondition, and the row it leaves is tagged there before it commits, so the failure undoes the write. A batch sends no tag, so it writes a row whatever the tagger makes of it.
- **Writes.** A one-row replace, patch or delete under `If-Match` or `If-None-Match` runs in a transaction (`quarry.Provider.Transact`, or the application's under `exchange.WithTransaction`), which holds the row to them in one of two ways. The answers are the same.
  - **By the write's own statement,** when `If-Match` is one strong tag, no `If-None-Match` comes with it, and the tagger is an `exchange.Expecter`, as `rowtag.Version` is: the tag stands for a value of the row's columns, and the write expects it (`quarry.Expect`, [expected values](../guides/write-concurrency.md#expected-values)). Nothing is read first.
  - **By a locking read first,** for everything else: `*`, a list of tags, `If-None-Match`, or any other tagger. The row is read with `quarry.ForUpdate` and what the tagger reads, its tag compared, and only then written, as `exchange.Conditional` does.
  - No other writer changes the row between the comparison and the write: of writers that all name one state, one writes and every other is 412 E2094, nothing written.
  - A key the scope reaches no row with is 404 E2101, as without the precondition (RFC 9110 §13.2.1).
- **Required preconditions.** Under `exchange.RequirePreconditions` every write of an existing row carries `If-Match`, or is refused with 428 E2095 and nothing written. The header names the state the client read, or is `*` to write whatever state the row is in, so no client overwrites a change it has not seen without saying so. `Route.RequiresPrecondition` is true for each route below but the restore's:
  - `PUT`, `PATCH` and `DELETE {collection}/{item}` need `If-Match`: the row's tag, or `*`.
  - `PATCH` and `DELETE {collection}?id[]=…` need `If-Match: *`. One tag names one row's state, so a batch under a tag is 412 E2094; to hold a row to its state, send it to the item route, which the 428's `details.route` names.
  - `POST {collection}` with `resolution=merge` writes the existing row, and needs `If-Match: *` the same way. A plain create and `resolution=skip` write no existing row and need no `If-Match`. The field is false for a create of a resource that serves no update, which merges into none.
  - `POST {collection}/{item}/restore` needs none. No response carries a soft-deleted row's tag (a get does not reach the row, and a list's tag names its page), so a client has no tag to send.
- **Collections.** [QUERY](http-requests.md#http-query) validates the encoded page after applying the current scope.
  - A create, a batch, a restore and lists over GET or POST have no validator: `If-Match` holds for them only as `*`, and `If-None-Match: *` fails them (a GET of a list 304, anything else 412).
  - A restore those fields refuse is 404 E2101 when the scope reaches no row of the key, deleted or live, as the restore without them would be (RFC 9110 §13.2.1). The check reads the key alone (`quarry.Table.Exists` on the writer, under a scope with `IncludeDeleted`), and only for a refused restore.
- **Malformed fields.** An `If-Match` the grammar does not read is 422 E2067, `details.header` naming it, and so is an `If-None-Match` on a write: neither is read as no condition. An `If-None-Match` on a read (`GET`, `HEAD`, `QUERY`) counts the tags before the text that is none, since one that names no tag costs its client the body alone.

Preconditions are evaluated in RFC 9110 §13.2.2's order: `If-Match` by strong comparison, then `If-None-Match` by weak comparison.

[`exchange/rowtag`](../../exchange/rowtag/README.md) holds two taggers (`rowtag.Version`, `rowtag.Digest`). An application that already versions or tags its rows returns its own, so the tags its clients and caches hold stay valid.

## In a handler of your own

`exchange.Conditional` runs a one-row write of the application's under the request's `If-Match` and `If-None-Match`, in a transaction (`quarry.Provider.Transact`), with or without either field. Its function is given the transaction and the resource bound to it:

```go
written, err := exchange.Conditional(ctx, devices, key, scope, req, digest,
	func(ctx context.Context, tx *quarry.Tx, in *quarry.Resource[Device]) (retired, error) {
		result, err := in.Update(ctx, retire, quarry.ByKey(key), scope)
		if err != nil {
			return retired{}, err
		}
		if len(result.Missing) > 0 {
			return retired{}, quarry.ErrNotFound
		}
		statements, err := quarrypgx.StatementsIn(tx)
		if err != nil {
			return retired{}, err
		}
		err = insertOutbox(ctx, statements, result.Changed)
		if err != nil {
			return retired{}, err
		}
		etag, err := exchange.Tag(ctx, in, scope, digest, result.Changed[0])
		return retired{result: result, etag: etag}, err
	})
if err != nil {
	return answerError(err) // exchange.Problem, then exchange.Failure
}
answer, err := exchange.Updated(req, devices, written.result, written.etag)
```

- **What it writes commits together:** through `in`, through another resource bound to `tx` (`quarry.Resource.In`), and by the application's own statements (the provider's [`StatementsIn`](../guides/transactions.md#the-applications-own-statements)). The function's error undoes all of it.
- **It may run more than once**, each time in a new transaction, as `Transact` runs a function again after a serialization failure.
- **`exchange.Created`, `Updated` and `Deleted` answer as the routes do:** the status, `Location`, `ETag`, the rows or none under `Prefer: return=minimal`, and a batch's missing keys under `failed`.
- **`exchange.CheckPreferences(req)`** is the 400 E2102 of a preference `handling=strict` refuses. `Conditional` checks before its transaction begins. A handler that writes without it checks before it writes.

## Preferences

Every route reads `Prefer` (RFC 7240 §2: several fields, comma lists, parameters, quoted strings) and answers `Vary: Prefer`.

- `return=minimal` on a write: a create answers 201 with no body (204 for an empty array, which creates nothing), a replace, patch, delete or restore 204, the `Location` and `ETag` still sent.
  - A batch patch or delete with a key that named no row answers 200 with its failures alone, `{"failed": [...]}`, and `Preference-Applied: return=minimal`. The answer has no `updated` or `deleted` member, whatever the batch wrote. Its 204 says every key was written.
- `return=representation` on a write: the default answer.
- `handling=strict`: a preference the server does not recognise, or the route cannot apply (`return=` on a read; both `return=` values at once), is 400 E2102, `details.tokens` naming them, before anything runs. Without it they are ignored.
- `Preference-Applied` names what the answer honoured, when the request sent any preference.
